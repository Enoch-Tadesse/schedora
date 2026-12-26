package http_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	deliveryhttp "github.com/schedora/schedora/internal/delivery/http"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/repository"
)

// memStore stands in for the object store; storage has its own test on MinIO.
type memStore struct {
	mu      sync.Mutex
	objects map[string][]byte
	types   map[string]string
	down    bool
}

func newMemStore() *memStore {
	return &memStore{objects: map[string][]byte{}, types: map[string]string{}}
}

func (s *memStore) Put(_ context.Context, key, contentType string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.down {
		return errors.New("store is down")
	}
	s.objects[key], s.types[key] = slices.Clone(data), contentType
	return nil
}

func (s *memStore) PresignGet(key string) (string, error) {
	return "https://files.test/" + key + "?signed", nil
}

func (s *memStore) Get(_ context.Context, key string, _ int64) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.objects[key]
	if !ok || s.down {
		return nil, errors.New("no such object")
	}
	return slices.Clone(data), nil
}

func disputePath(bookingID string) string { return "/v1/bookings/" + bookingID + "/disputes" }

func reportPath(bookingID string) string {
	return "/v1/bookings/" + bookingID + "/provider-failure-reports"
}

func disputeBody(claim string, files ...string) map[string]any {
	return map[string]any{"claim_type": claim, "reason": "I was there on time", "attachment_ids": append([]string{}, files...)}
}

func reportBody(files ...string) map[string]any {
	return map[string]any{"description": "The shop was closed", "attachment_ids": append([]string{}, files...)}
}

type caseJSON struct {
	ID            string   `json:"id"`
	BookingID     string   `json:"booking_id"`
	ClaimType     string   `json:"claim_type"`
	AttachmentIDs []string `json:"attachment_ids"`
	Status        string   `json:"status"`
}

func (h *providerHarness) mustOpen(t *testing.T, c caller, path string, body map[string]any) caseJSON {
	t.Helper()
	status, env := h.write(t, c, path, body)
	if status != http.StatusCreated {
		t.Fatalf("POST %s = %d %+v", path, status, env.Error)
	}
	var out caseJSON
	if err := json.Unmarshal(env.Data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func pngFile(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// withGPS adds an Exif chunk with a position after the PNG header.
func withGPS(file []byte) []byte {
	payload := []byte("eXIfMM\x00\x2A GPS 9.0108 38.7613")
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(payload)-4))
	chunk = append(chunk, payload...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(payload))
	return slices.Insert(slices.Clone(file), 33, chunk...)
}

// send makes a request that doKey cannot: a form, or one whose redirect matters.
func (h *providerHarness) send(t *testing.T, c caller, method, path, contentType string, body []byte) (*http.Response, envelope) {
	t.Helper()
	req, err := http.NewRequest(method, h.apiSrv.URL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Schedora-Client", "web")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.userID != "" {
		now := h.clock.Now()
		var mfaAt *time.Time
		if c.mfa {
			at := now.Add(-time.Minute)
			mfaAt = &at
		}
		token, err := h.jwt.SignAccess(c.userID, id.NewUUID(), "customer", mfaAt, now)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(&http.Cookie{Name: "sch_at", Value: token})
	}
	resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var env envelope
	_ = json.NewDecoder(resp.Body).Decode(&env) // a redirect has no body
	return resp, env
}

func (h *providerHarness) upload(t *testing.T, c caller, purpose, name string, file []byte) (int, envelope) {
	t.Helper()
	var b bytes.Buffer
	form := multipart.NewWriter(&b)
	part, err := form.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(file)
	_ = form.WriteField("purpose", purpose)
	_ = form.Close()
	resp, env := h.send(t, c, http.MethodPost, "/v1/attachments", form.FormDataContentType(), b.Bytes())
	return resp.StatusCode, env
}

func (h *providerHarness) mustUpload(t *testing.T, c caller, purpose string) string {
	t.Helper()
	status, env := h.upload(t, c, purpose, "photo.png", pngFile(t))
	var out idOnly
	if status != http.StatusCreated || json.Unmarshal(env.Data, &out) != nil {
		t.Fatalf("upload = %d %+v", status, env.Error)
	}
	return out.ID
}

// S10-AC4: the content decides, and positions in photos are not kept.
func TestAttachments_AreCheckedByContentAndStrippedOfMetadata(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	c, _ := h.newCustomer(t, "Selam")
	clean := pngFile(t)

	status, env := h.upload(t, c, "evidence", "holiday.exe", withGPS(clean))
	var got struct {
		ID          string `json:"id"`
		ContentType string `json:"content_type"`
		SizeBytes   int    `json:"size_bytes"`
	}
	if status != http.StatusCreated || json.Unmarshal(env.Data, &got) != nil || got.ContentType != "image/png" || got.SizeBytes != len(clean) {
		t.Fatalf("upload = %d %+v %+v", status, got, env.Error)
	}
	key := h.scan1(t, `SELECT object_key FROM attachments WHERE id = $1 AND owner_user_id = $2`, got.ID, c.userID)
	if !bytes.Equal(h.files.objects[key], clean) || h.files.types[key] != "image/png" {
		t.Error("the stored file is not the clean one")
	}
	if strings.Contains(key, "holiday") || strings.Contains(key, c.userID) {
		t.Errorf("object key %s says too much", key)
	}

	big := make([]byte, 5<<20+1)
	copy(big, "%PDF-1.7")
	for _, tt := range []struct {
		name, purpose string
		file          []byte
		status        int
		code          string
	}{
		{"a renamed program", "evidence", []byte("MZ\x90\x00 This program cannot be run in DOS mode"), 415, "UNSUPPORTED_MEDIA_TYPE"},
		{"nothing", "evidence", nil, 400, "VALIDATION_FAILED"},
		{"unknown purpose", "avatar", clean, 400, "VALIDATION_FAILED"},
		{"one byte too many", "evidence", big, 413, "PAYLOAD_TOO_LARGE"},
		{"far too many", "evidence", make([]byte, 6<<20), 413, "PAYLOAD_TOO_LARGE"},
	} {
		status, env := h.upload(t, c, tt.purpose, "photo.png", tt.file)
		expectError(t, tt.name, status, env, tt.status, tt.code)
	}
	if status, env := h.upload(t, c, "evidence", "statement.pdf", big[:5<<20]); status != http.StatusCreated {
		t.Errorf("exactly 5 MB = %d %+v", status, env.Error)
	}
	resp, env := h.send(t, c, http.MethodPost, "/v1/attachments", "application/json", []byte(`{}`))
	expectError(t, "not a form", resp.StatusCode, env, http.StatusBadRequest, "VALIDATION_FAILED")
	status, env = h.upload(t, anonymous, "evidence", "photo.png", clean)
	expectError(t, "signed out", status, env, http.StatusUnauthorized, "UNAUTHENTICATED")

	before := h.count(t, `SELECT count(*) FROM attachments`)
	h.files.down = true
	if status, _ := h.upload(t, c, "evidence", "photo.png", clean); status != http.StatusInternalServerError {
		t.Errorf("with the store down = %d", status)
	}
	if n := h.count(t, `SELECT count(*) FROM attachments`); n != before {
		t.Error("a file that was not stored has a row")
	}
}

func TestAttachments_OpenForThoseTheyConcern(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "files-a")
	rival := h.bookableTenant(t, "files-b")
	receptionist, _ := h.addMember(t, tn, "receptionist")
	c, att := h.newCustomer(t, "Selam")
	b := h.missed(t, tn, c, att, "10:00")
	used, unused, proof := h.mustUpload(t, c, "evidence"), h.mustUpload(t, c, "evidence"), h.mustUpload(t, c, "payment_proof")
	h.mustOpen(t, c, disputePath(b.ID), disputeBody("attended_served", used))
	admin := caller{userID: h.newUser(t, "Admin", true), mfa: true}
	h.exec(t, `UPDATE users SET platform_role = 'admin' WHERE id = $1`, admin.userID)
	other, _ := h.newCustomer(t, "Hana")

	ownerNoMFA, adminNoMFA := caller{userID: tn.owner.userID}, caller{userID: admin.userID}
	for _, tt := range []struct {
		name string
		who  caller
		file string
		want int
	}{
		{"uploader", c, used, 302}, {"uploader, unused", c, unused, 302}, {"uploader, proof", c, proof, 302},
		{"owner", tn.owner, used, 302}, {"owner without two-step", ownerNoMFA, used, 401},
		{"owner, unused", tn.owner, unused, 404}, {"owner, proof", tn.owner, proof, 404},
		{"receptionist", receptionist, used, 404}, {"owner of another business", rival.owner, used, 404},
		{"admin", admin, used, 302}, {"admin without two-step", adminNoMFA, used, 401},
		{"another customer", other, used, 404}, {"signed out", anonymous, used, 401},
		{"unknown file", c, id.New(id.Attachment), 404},
	} {
		resp, env := h.send(t, tt.who, http.MethodGet, "/v1/attachments/"+tt.file, "", nil)
		if resp.StatusCode != tt.want {
			t.Errorf("%s = %d %+v, want %d", tt.name, resp.StatusCode, env.Error, tt.want)
		}
		if tt.want == 302 && (!strings.HasPrefix(resp.Header.Get("Location"), "https://files.test/") || resp.Header.Get("Cache-Control") != "no-store") {
			t.Errorf("%s: headers = %v", tt.name, resp.Header)
		}
	}
	h.exec(t, `UPDATE attachments SET deleted_at = now() WHERE id = $1`, used)
	if resp, _ := h.send(t, c, http.MethodGet, "/v1/attachments/"+used, "", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("deleted file = %d", resp.StatusCode)
	}
}

// S10-T07, S10-AC1.
func TestDispute_OpensOnceWithinFortyEightHours(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "dispute")
	c, att := h.newCustomer(t, "Selam")
	upcoming := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	b := h.missed(t, tn, c, att, "10:00")
	closes := h.clock.Now().Add(48 * time.Hour)
	file, proof := h.mustUpload(t, c, "evidence"), h.mustUpload(t, c, "payment_proof")
	other, _ := h.newCustomer(t, "Hana")
	foreign := h.mustUpload(t, other, "evidence")
	path := disputePath(b.ID)

	for name, body := range map[string]map[string]any{
		"unknown claim":       disputeBody("it rained"),
		"short reason":        {"claim_type": "attended_served", "reason": "  too short"},
		"long reason":         {"claim_type": "attended_served", "reason": strings.Repeat("a", 2001)},
		"another user's file": disputeBody("attended_served", foreign),
		"a payment proof":     disputeBody("attended_served", proof),
		"unknown file":        disputeBody("attended_served", id.New(id.Attachment)),
		"six files":           disputeBody("attended_served", "a", "b", "c", "d", "e", "f"),
	} {
		status, env := h.write(t, c, path, body)
		expectError(t, name, status, env, http.StatusBadRequest, "VALIDATION_FAILED")
	}
	status, env := h.write(t, c, disputePath(upcoming.ID), disputeBody("penalty_incorrect"))
	expectError(t, "no penalty", status, env, http.StatusConflict, "INVALID_TRANSITION")
	for name, who := range map[string]caller{"another customer": other, "the business": tn.owner} {
		status, env := h.write(t, who, path, disputeBody("attended_served"))
		expectError(t, name, status, env, http.StatusNotFound, "NOT_FOUND")
		status, env = h.do(t, who, http.MethodGet, path, nil)
		expectError(t, name+" reading", status, env, http.StatusNotFound, "NOT_FOUND")
	}
	h.clock.Set(closes)
	status, env = h.write(t, c, path, disputeBody("attended_served", file))
	expectError(t, "after 48 hours", status, env, http.StatusUnprocessableEntity, "DISPUTE_WINDOW_CLOSED")

	h.clock.Set(closes.Add(-time.Second))
	opened := h.mustOpen(t, c, path, disputeBody("attended_served", file, file))
	if opened.Status != "open" || opened.ClaimType != "attended_served" || !slices.Equal(opened.AttachmentIDs, []string{file}) {
		t.Errorf("dispute = %+v", opened)
	}
	status, env = h.write(t, c, path, disputeBody("attended_served"))
	expectError(t, "second dispute", status, env, http.StatusConflict, "DISPUTE_EXISTS")
	var list items[caseJSON]
	h.must(t, c, http.MethodGet, path, nil, &list)
	if len(list.Items) != 1 || list.Items[0].ID != opened.ID || !h.view(t, c, b.ID).OpenDispute {
		t.Errorf("disputes = %+v", list)
	}
	if n := h.count(t, `SELECT count(*) FROM disputes WHERE strike_id = (SELECT id FROM strikes WHERE booking_id = $1)`, b.ID); n != 1 {
		t.Error("the dispute is not tied to its strike")
	}
	if n := h.count(t, `SELECT count(*) FROM booking_history WHERE booking_id = $1 AND action = 'dispute_opened' AND after::text NOT LIKE '%on time%'`, b.ID); n != 1 {
		t.Errorf("dispute history rows = %d", n)
	}
}

func TestDispute_LateCancellationOnlyAsAWrongPenalty(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "dispute-cancel")
	c, att := h.newCustomer(t, "Selam")
	free := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	h.mustWrite(t, c, cancelPath(free.ID), cancelBody(1, false))
	late := h.mustBook(t, c, bookBody(tn, att, tue(t, "10:00"), nil))
	h.mustWrite(t, c, cancelPath(late.ID), cancelBody(1, true))

	status, env := h.write(t, c, disputePath(free.ID), disputeBody("penalty_incorrect"))
	expectError(t, "free cancellation", status, env, http.StatusConflict, "INVALID_TRANSITION")
	status, env = h.write(t, c, disputePath(late.ID), disputeBody("attended_served"))
	expectError(t, "attended a cancelled booking", status, env, http.StatusBadRequest, "VALIDATION_FAILED")
	h.mustOpen(t, c, disputePath(late.ID), disputeBody("penalty_incorrect"))
}

// S10-T08, AC-054.
func TestFailureReport_BlocksANoShowWhileOpen(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "report")
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, tue(t, "10:00"), nil))
	path := reportPath(b.ID)
	other, _ := h.newCustomer(t, "Hana")

	h.clock.Set(b.Appointment.Start.Add(-time.Second))
	status, env := h.write(t, c, path, reportBody())
	expectError(t, "before the start", status, env, http.StatusUnprocessableEntity, "REPORT_WINDOW_CLOSED")
	h.clock.Set(b.Appointment.End.Add(24 * time.Hour))
	status, env = h.write(t, c, path, reportBody())
	expectError(t, "a day after the end", status, env, http.StatusUnprocessableEntity, "REPORT_WINDOW_CLOSED")
	h.clock.Set(b.Appointment.Start.Add(20 * time.Minute))
	status, env = h.write(t, c, path, map[string]any{"description": "closed"})
	expectError(t, "short description", status, env, http.StatusBadRequest, "VALIDATION_FAILED")
	status, env = h.write(t, other, path, reportBody())
	expectError(t, "another customer", status, env, http.StatusNotFound, "NOT_FOUND")

	h.mustOpen(t, c, path, reportBody(h.mustUpload(t, c, "evidence")))
	status, env = h.write(t, c, path, reportBody())
	expectError(t, "second report", status, env, http.StatusConflict, "REPORT_EXISTS")
	h.mustWrite(t, tn.owner, deskPath(tn, b.ID, "arrival"), version(1))
	status, env = h.write(t, tn.owner, deskPath(tn, b.ID, "no-show"), reasoned(2, "Did not come"))
	expectError(t, "no-show", status, env, http.StatusConflict, "REPORT_OPEN")
	status, env = h.write(t, tn.owner, deskPath(tn, b.ID, "late-outcome"), map[string]any{"expected_version": 2, "outcome": "no_show", "reason": "Too late"})
	expectError(t, "late no-show", status, env, http.StatusConflict, "REPORT_OPEN")
	if got := h.view(t, c, b.ID); !got.OpenReport || got.Status != "confirmed" {
		t.Errorf("booking = %+v", got)
	}
	h.exec(t, `UPDATE provider_failure_reports SET status = 'rejected', resolved_at = created_at, resolution_note = 'It was open'`)
	h.mustWrite(t, tn.owner, deskPath(tn, b.ID, "no-show"), reasoned(2, "Did not come"))
	status, env = h.write(t, c, path, reportBody())
	expectError(t, "after its report was rejected", status, env, http.StatusConflict, "REPORT_EXISTS")

	cancelled := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	h.mustWrite(t, c, cancelPath(cancelled.ID), cancelBody(1, true))
	h.clock.Set(cancelled.Appointment.Start.Add(time.Minute))
	status, env = h.write(t, c, reportPath(cancelled.ID), reportBody())
	expectError(t, "cancelled booking", status, env, http.StatusConflict, "INVALID_TRANSITION")
}

// The database refuses what the API should never try.
func TestCases_RowSecurity(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "case-rls")
	c, att := h.newCustomer(t, "Selam")
	b := h.missed(t, tn, c, att, "10:00")
	file := h.mustUpload(t, c, "evidence")
	h.mustOpen(t, c, disputePath(b.ID), disputeBody("attended_served", file))
	other, _ := h.newCustomer(t, "Hana")
	as := func(scope repository.Scope, sql string, args ...any) (int64, error) {
		var n int64
		err := h.db.InTx(context.Background(), scope, func(ctx context.Context, tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, sql, args...)
			n = tag.RowsAffected()
			return err
		})
		return n, err
	}
	stranger := repository.Scope{Kind: repository.ScopeCustomer, UserID: other.userID}
	customer := repository.Scope{Kind: repository.ScopeCustomer, UserID: c.userID}
	for _, table := range []string{"disputes", "attachments"} {
		if n, err := as(stranger, `SELECT 1 FROM `+table); err != nil || n != 0 {
			t.Errorf("a stranger reads %d %s (%v)", n, table, err)
		}
		if n, err := as(customer, `SELECT 1 FROM `+table); err != nil || n != 1 {
			t.Errorf("the customer reads %d %s (%v)", n, table, err)
		}
	}
	if _, err := as(stranger, `INSERT INTO provider_failure_reports (id, booking_id, user_id, description, attachment_ids, status, created_at)
		VALUES ($1, $2, $3, 'Someone else wrote this', '{}', 'open', now())`, id.New(id.ProviderFailureReport), b.ID, other.userID); err == nil {
		t.Error("a stranger reported someone else's booking")
	}
	if n, err := as(customer, `UPDATE strikes SET status = 'voided' WHERE booking_id = $1`, b.ID); err == nil && n != 0 {
		t.Error("a customer voided a strike")
	}
	if n, err := as(repository.Scope{Kind: repository.ScopeProvider, UserID: tn.owner.userID, ProviderID: tn.providerID},
		`DELETE FROM reliability_events`); err == nil && n != 0 {
		t.Error("a business deleted its reliability events")
	}
}

func TestCaseRateLimits_NameRealRoutes(t *testing.T) {
	t.Parallel()
	limits := deliveryhttp.CaseRateLimits()
	if l := limits["POST /v1/attachments"].Limit; l.Capacity != 20 || l.Window != time.Hour {
		t.Errorf("upload limit = %+v", l)
	}
	// Disputes and reports share one daily allowance (TSP §6.3).
	dispute, report := limits["POST /v1/bookings/{booking_id}/disputes"], limits["POST /v1/bookings/{booking_id}/provider-failure-reports"]
	if l := dispute.Limit; l.Capacity != 5 || l.Window != 24*time.Hour || l != report.Limit || dispute.Subject == nil || report.Subject == nil {
		t.Errorf("case limits = %+v and %+v", dispute.Limit, report.Limit)
	}
	if len(limits) != 3 {
		t.Errorf("%d limits, want 3", len(limits))
	}
}
