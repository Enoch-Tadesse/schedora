package http_test

import (
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	deliveryhttp "github.com/schedora/schedora/internal/delivery/http"
	"github.com/schedora/schedora/internal/platform/id"
)

type applicationJSON struct {
	ID           string     `json:"id"`
	Status       string     `json:"status"`
	Reason       *string    `json:"reason"`
	MissingItems []string   `json:"missing_items"`
	DecidedAt    *time.Time `json:"decided_at"`
}

type setupJSON []struct {
	Key  string `json:"key"`
	Done bool   `json:"done"`
}

func (s setupJSON) String() string {
	out := make([]string, len(s))
	for i, item := range s {
		out[i] = item.Key
		if item.Done {
			out[i] += "+"
		}
	}
	return strings.Join(out, " ")
}

func (h *providerHarness) newAdmin(t *testing.T) caller {
	t.Helper()
	c := caller{userID: h.newUser(t, "Admin", true), mfa: true}
	h.exec(t, `UPDATE users SET platform_role = 'admin' WHERE id = $1`, c.userID)
	return c
}

func applicationPath(tn tenant) string { return "/v1/providers/" + tn.providerID + "/application" }

func decisionPath(applicationID string) string {
	return "/v1/admin/provider-applications/" + applicationID + "/decision"
}

func (h *providerHarness) submit(t *testing.T, tn tenant) applicationJSON {
	t.Helper()
	var app applicationJSON
	h.must(t, tn.owner, http.MethodPost, applicationPath(tn), map[string]any{
		"document_attachment_ids": []string{h.mustUpload(t, tn.owner, "verification_document")},
	}, &app)
	return app
}

// S17-T02.
func TestApplication_IsSentWithDocumentsAndWaits(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.setupTenant(t, "applies")
	path := applicationPath(tn)
	licence, idCard := h.mustUpload(t, tn.owner, "verification_document"), h.mustUpload(t, tn.owner, "verification_document")
	other, _ := h.newCustomer(t, "Hana")
	foreign, photo := h.mustUpload(t, other, "verification_document"), h.mustUpload(t, tn.owner, "provider_photo")

	if status, env := h.do(t, tn.owner, http.MethodGet, path, nil); status != http.StatusNotFound {
		t.Errorf("before applying = %d %+v", status, env.Error)
	}
	for name, body := range map[string]map[string]any{
		"no documents":        {"document_attachment_ids": []string{}},
		"six documents":       {"document_attachment_ids": []string{"a", "b", "c", "d", "e", "f"}},
		"another user's file": {"document_attachment_ids": []string{foreign}},
		"a photo":             {"document_attachment_ids": []string{licence, photo}},
		"a rate above 100":    {"document_attachment_ids": []string{licence}, "baseline_no_show_rate": 100.5},
		"a negative rate":     {"document_attachment_ids": []string{licence}, "baseline_no_show_rate": -1},
	} {
		status, env := h.do(t, tn.owner, http.MethodPost, path, body)
		expectError(t, name, status, env, http.StatusBadRequest, "VALIDATION_FAILED")
	}

	var app applicationJSON
	h.must(t, tn.owner, http.MethodPost, path, map[string]any{
		"document_attachment_ids": []string{licence, idCard, licence}, "baseline_no_show_rate": 12.5,
	}, &app)
	if app.Status != "submitted" || app.DecidedAt != nil || len(app.MissingItems) != 0 {
		t.Errorf("application = %+v", app)
	}
	if got := h.scan1(t, `SELECT cardinality(a.document_attachment_ids) || '/' || p.baseline_no_show_rate
		FROM provider_applications a JOIN providers p ON p.id = a.provider_id WHERE a.id = $1`, app.ID); got != "2/12.50" {
		t.Errorf("stored = %s", got)
	}
	status, env := h.do(t, tn.owner, http.MethodPost, path, map[string]any{"document_attachment_ids": []string{licence}})
	expectError(t, "second application", status, env, http.StatusConflict, "APPLICATION_PENDING")

	verified := h.bookableTenant(t, "already-verified")
	file := h.mustUpload(t, verified.owner, "verification_document")
	status, env = h.do(t, verified.owner, http.MethodPost, applicationPath(verified), map[string]any{"document_attachment_ids": []string{file}})
	expectError(t, "verified business", status, env, http.StatusConflict, "INVALID_TRANSITION")
}

// S17-T03: each step is done once its part of the setup exists.
func TestSetupChecklist_FollowsTheSetup(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	owner := caller{userID: h.newUser(t, "Owner", true), mfa: true}
	var p idOnly
	h.must(t, owner, http.MethodPost, "/v1/providers", providerBody("Fresh", "fresh"), &p)
	base := "/v1/providers/" + p.ID
	expect := func(when, want string) {
		t.Helper()
		var out items[struct {
			Key  string `json:"key"`
			Done bool   `json:"done"`
		}]
		h.must(t, owner, http.MethodGet, base+"/setup-checklist", nil, &out)
		if got := setupJSON(out.Items).String(); got != want {
			t.Errorf("%s:\n got %s\nwant %s", when, got, want)
		}
	}
	expect("a new business", "two_step+ hours services staff_eligibility policy booking_link push")

	tn := tenant{owner: owner, providerID: p.ID}
	var s, svc, pol idOnly
	h.must(t, owner, http.MethodPost, base+"/services", map[string]any{"name": "Haircut", "duration_minutes": 45, "price_minor": 50000}, &svc)
	expect("a service that nobody gives", "two_step+ hours services+ staff_eligibility policy booking_link push")
	h.must(t, owner, http.MethodPost, base+"/staff", map[string]any{"display_name": "Hana"}, &s)
	tn.staffID = s.ID
	h.setEligible(t, tn, svc.ID, s.ID)
	h.addRule(t, tn, "", 1, "08:00", "20:00")
	expect("opening hours alone", "two_step+ hours services+ staff_eligibility+ policy booking_link push")
	h.exec(t, `DELETE FROM schedule_rules WHERE provider_id = $1`, p.ID)
	h.addRule(t, tn, s.ID, 1, "09:00", "12:00")
	expect("working hours alone", "two_step+ hours services+ staff_eligibility+ policy booking_link push")
	h.addRule(t, tn, "", 1, "08:00", "20:00")
	h.must(t, owner, http.MethodPost, base+"/policies", map[string]any{
		"cancellation_cutoff_hours": 24, "late_cancel_consequence": "none", "reschedule_limit": 2, "deposit_type": "fixed", "deposit_value": 5000,
	}, &pol)
	h.must(t, owner, http.MethodPut, base+"/default-policy", map[string]any{"policy_version_id": pol.ID}, nil)
	expect("a policy with a deposit", "two_step+ hours+ services+ staff_eligibility+ policy+ payment_instructions booking_link push")
	h.must(t, owner, http.MethodPatch, base, map[string]any{"payment_instructions": "Zelle 212 555 0123"}, nil)
	h.device(t, owner, "owner-phone")
	h.verify(t, tn)
	expect("everything", "two_step+ hours+ services+ staff_eligibility+ policy+ payment_instructions+ booking_link+ push+")
}

// S17-T04.
func TestBookingLink_OpensThePublicPage(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "shared-link")
	desk, _ := h.addMember(t, tn, "receptionist")
	var link struct {
		URL string `json:"url"`
		QR  string `json:"qr_png_url"`
	}
	h.must(t, desk, http.MethodGet, "/v1/providers/"+tn.providerID+"/booking-link", nil, &link)
	if link.URL != "https://schedora.test/p/shared-link" || link.QR != "/qr/shared-link.png" {
		t.Errorf("link = %+v", link)
	}
}

func contract(t *testing.T) *openapi3.T {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	spec, err := openapi3.NewLoader().LoadFromFile(filepath.Join(filepath.Dir(file), "..", "..", "..", "api", "openapi.yaml"))
	if err != nil {
		t.Fatalf("load openapi: %v", err)
	}
	return spec
}

// S17-AC2, S17-AC3: the admin area exists for admins only, and only with a
// recent two-step check.
func TestAdminAuthorizationMatrix(t *testing.T) {
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "admin-matrix")
	applicant := h.setupTenant(t, "admin-applicant")
	app := h.submit(t, applicant)
	c, att := h.newCustomer(t, "Selam")
	missed := h.missed(t, tn, c, att, "09:00")
	dispute := h.mustOpen(t, c, disputePath(missed.ID), disputeBody("attended_served"))
	h.exec(t, `UPDATE providers SET min_notice_minutes = 0 WHERE id = $1`, tn.providerID)
	other, otherAtt := h.newCustomer(t, "Hana")
	failed := h.mustBook(t, other, bookBody(tn, otherAtt, tue(t, "10:00"), nil))
	h.clock.Set(failed.Appointment.Start.Add(5 * time.Minute))
	report := h.mustOpen(t, other, reportPath(failed.ID), reportBody())

	admin := h.newAdmin(t)
	noCheck := caller{userID: admin.userID}
	params := map[string]string{
		"application_id": app.ID, "provider_id": tn.providerID, "case_type": "dispute", "case_id": dispute.ID,
		"dispute_id": dispute.ID, "report_id": report.ID,
	}
	limits := deliveryhttp.AdminRateLimits()
	routes := 0
	for path, item := range contract(t).Paths.Map() {
		for method, op := range item.Operations() {
			if access, _ := op.Extensions["x-schedora-access"].(string); access != "admin" {
				if strings.HasPrefix(path, "/v1/admin/") {
					t.Errorf("%s %s is not marked as an admin route", method, path)
				}
				continue
			}
			routes++
			if _, ok := limits[method+" "+path]; !ok {
				t.Errorf("%s %s has no rate limit", method, path)
			}
			url := path
			for k, v := range params {
				url = strings.ReplaceAll(url, "{"+k+"}", v)
			}
			if path == "/v1/admin/cases" {
				url += "?type=dispute"
			}
			var body any
			if method != http.MethodGet {
				body = map[string]any{}
			}
			for _, tt := range []struct {
				who  string
				c    caller
				want int
				code string
			}{
				{"signed out", anonymous, http.StatusUnauthorized, "UNAUTHENTICATED"},
				{"customer", c, http.StatusNotFound, "NOT_FOUND"},
				{"owner", tn.owner, http.StatusNotFound, "NOT_FOUND"},
				{"admin without a two-step check", noCheck, http.StatusUnauthorized, "MFA_REQUIRED"},
			} {
				status, env := h.doKey(t, tt.c, method, url, id.NewUUID(), body)
				if status != tt.want || env.Error == nil || env.Error.Code != tt.code {
					t.Errorf("%s: %s %s = %d %+v, want %d %s", tt.who, method, url, status, env.Error, tt.want, tt.code)
				}
			}
			if status, env := h.doKey(t, admin, method, url, id.NewUUID(), body); status != http.StatusOK && status != http.StatusBadRequest {
				t.Errorf("admin: %s %s = %d %+v", method, url, status, env.Error)
			}
		}
	}
	if routes != len(limits) || routes < 10 {
		t.Errorf("%d admin routes, %d limits", routes, len(limits))
	}
}

// S17-AC1 (AC-052), S17-AC4, S17-AC5.
func TestAdminDecision_VerifiesOrExplains(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	admin := r.newAdmin(t)
	tn := r.place(t, "wants-in", 1)
	r.exec(t, `UPDATE providers SET status = 'applied', verified_at = NULL, default_policy_version_id = NULL WHERE id = $1`, tn.providerID)
	r.expectInbox(t, "owner at first", tn.owner)
	app := r.submit(t, tn)
	r.work(t)
	if got := slugs(r.search(t, "").Items); got != "" {
		t.Errorf("found before the decision: %s", got)
	}

	for name, body := range map[string]map[string]any{
		"no status":              {"reason": "Fine"},
		"no reason":              {"status": "approved", "reason": "  "},
		"approved with missing":  {"status": "approved", "reason": "Fine", "missing_items": []string{"Licence"}},
		"an empty missing item":  {"status": "rejected", "reason": "No", "missing_items": []string{" "}},
		"too many missing items": {"status": "rejected", "reason": "No", "missing_items": strings.Split(strings.Repeat("x", 11), "")},
	} {
		status, env := r.do(t, admin, http.MethodPost, decisionPath(app.ID), body)
		expectError(t, name, status, env, http.StatusBadRequest, "VALIDATION_FAILED")
	}
	approve := map[string]any{"status": "approved", "reason": "Licence matches"}
	status, env := r.do(t, admin, http.MethodPost, decisionPath(app.ID), approve)
	expectError(t, "no default policy", status, env, http.StatusConflict, "SETUP_INCOMPLETE")
	status, env = r.do(t, admin, http.MethodPost, decisionPath(id.New(id.ProviderApplication)), approve)
	expectError(t, "unknown application", status, env, http.StatusNotFound, "NOT_FOUND")

	r.must(t, admin, http.MethodPost, decisionPath(app.ID), map[string]any{
		"status": "rejected", "reason": "The licence is blurred", "missing_items": []string{"Business licence", "Default policy"},
	}, nil)
	var seen applicationJSON
	r.must(t, tn.owner, http.MethodGet, applicationPath(tn), nil, &seen)
	if seen.Status != "rejected" || seen.Reason == nil || *seen.Reason != "The licence is blurred" ||
		!slices.Equal(seen.MissingItems, []string{"Business licence", "Default policy"}) || seen.DecidedAt == nil {
		t.Errorf("owner sees %+v", seen)
	}
	status, env = r.do(t, admin, http.MethodPost, decisionPath(app.ID), approve)
	expectError(t, "decided twice", status, env, http.StatusConflict, "INVALID_TRANSITION")

	r.work(t)
	r.clock.Advance(time.Hour)
	r.exec(t, `UPDATE providers SET default_policy_version_id = $2 WHERE id = $1`, tn.providerID, tn.policyID)
	again := r.submit(t, tn)
	var page struct {
		Items []struct {
			Application applicationJSON `json:"application"`
			Provider    struct {
				Slug   string `json:"slug"`
				Status string `json:"status"`
			} `json:"provider"`
		} `json:"items"`
	}
	r.must(t, admin, http.MethodGet, "/v1/admin/provider-applications", nil, &page)
	if len(page.Items) != 1 || page.Items[0].Application.ID != again.ID || page.Items[0].Provider.Slug != "wants-in" || page.Items[0].Provider.Status != "applied" {
		t.Errorf("queue = %+v", page.Items)
	}
	r.must(t, admin, http.MethodPost, decisionPath(again.ID), approve, nil)
	r.work(t)
	r.expectInbox(t, "owner", tn.owner, "application_rejected", "application_approved")
	told := r.inbox(t, tn.owner, "").Items
	if told[1].Body != "Missing: Business licence, Default policy. Reason: The licence is blurred." || told[1].DeepLink != "/business/application?business="+tn.providerID {
		t.Errorf("rejection = %+v", told[1])
	}
	if got := slugs(r.search(t, "").Items); got != "wants-in" {
		t.Errorf("search after approval = %q", got)
	}
	r.must(t, anonymous, http.MethodGet, "/v1/public/providers/wants-in", nil, nil)

	if got := r.scan1(t, `SELECT string_agg(action || ' ' || (before->>'provider_status') || '>' || (after->>'provider_status'), ', ' ORDER BY created_at, id)
		FROM audit_log WHERE actor_user_id = $1 AND actor_role = 'admin'`, admin.userID); got != "application.rejected applied>rejected, application.approved applied>verified" {
		t.Errorf("audit = %s", got)
	}
}

func TestAdminApplications_PageOldestFirstWithDetail(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	admin := h.newAdmin(t)
	want := []string{}
	var first tenant
	for _, slug := range []string{"queue-a", "queue-b", "queue-c"} {
		tn := h.setupTenant(t, slug)
		if first.providerID == "" {
			first = tn
		}
		want = append(want, h.submit(t, tn).ID)
		h.clock.Advance(time.Minute)
	}
	var got []string
	next := ""
	for {
		var page struct {
			Items []struct {
				Application idOnly `json:"application"`
			} `json:"items"`
			NextCursor *string `json:"next_cursor"`
		}
		h.must(t, admin, http.MethodGet, "/v1/admin/provider-applications?limit=2&cursor="+next, nil, &page)
		for _, it := range page.Items {
			got = append(got, it.Application.ID)
		}
		if page.NextCursor == nil {
			break
		}
		next = *page.NextCursor
	}
	if !slices.Equal(got, want) {
		t.Errorf("queue = %v, want %v", got, want)
	}
	status, env := h.do(t, admin, http.MethodGet, "/v1/admin/provider-applications?status=approved&cursor="+next, nil)
	expectError(t, "cursor of another queue", status, env, http.StatusBadRequest, "VALIDATION_FAILED")

	var detail struct {
		Provider  idOnly    `json:"provider"`
		Documents []idOnly  `json:"documents"`
		Setup     setupJSON `json:"setup"`
	}
	h.must(t, admin, http.MethodGet, "/v1/admin/provider-applications/"+want[0], nil, &detail)
	if detail.Provider.ID != first.providerID || len(detail.Documents) != 1 || detail.Setup.String() != "hours services+ staff_eligibility+ policy+" {
		t.Errorf("detail = %+v", detail)
	}
	resp, _ := h.send(t, admin, http.MethodGet, "/v1/attachments/"+detail.Documents[0].ID, "", nil)
	if resp.StatusCode != http.StatusFound {
		t.Errorf("admin opens a document = %d", resp.StatusCode)
	}
	var queues map[string]int
	h.must(t, admin, http.MethodGet, "/v1/admin/queues", nil, &queues)
	if queues["applications"] != 3 || queues["disputes"] != 0 || queues["provider_failure_reports"] != 0 {
		t.Errorf("queues = %v", queues)
	}
}

// S17-T07.
func TestAdminCorrectProvider_NeedsAReasonAndIsAudited(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	admin := h.newAdmin(t)
	tn := h.bookableTenant(t, "misfiled")
	path := "/v1/admin/providers/" + tn.providerID
	for name, body := range map[string]map[string]any{
		"no reason":        {"category": "spa"},
		"nothing to do":    {"reason": "Tidy up"},
		"unknown category": {"category": "garage", "reason": "Tidy up"},
		"empty region":     {"region": " ", "reason": "Tidy up"},
	} {
		status, env := h.do(t, admin, http.MethodPatch, path, body)
		expectError(t, name, status, env, http.StatusBadRequest, "VALIDATION_FAILED")
	}
	var out struct {
		Category string `json:"category"`
		Region   string `json:"region"`
	}
	h.must(t, admin, http.MethodPatch, path, map[string]any{"category": "spa", "region": "Oromia", "reason": "Listed wrongly"}, &out)
	if out.Category != "spa" || out.Region != "Oromia" {
		t.Errorf("corrected = %+v", out)
	}
	h.must(t, admin, http.MethodPatch, path, map[string]any{"category": "spa", "reason": "Again"}, nil)
	if got := h.scan1(t, `SELECT string_agg((before->>'category') || '>' || (after->>'category') || ' ' || (after->>'reason'), ',') FROM audit_log WHERE action = 'provider.corrected'`); got != "salon>spa Listed wrongly" {
		t.Errorf("audit = %s", got)
	}
	status, env := h.do(t, admin, http.MethodPatch, "/v1/admin/providers/"+id.New(id.Provider), map[string]any{"category": "spa", "reason": "Gone"})
	expectError(t, "unknown business", status, env, http.StatusNotFound, "NOT_FOUND")
}

// The first of several decisions stands.
func TestConcurrencyAdminDecision_OneStands(t *testing.T) {
	h := newProviderHarness(t)
	admin, second := h.newAdmin(t), h.newAdmin(t)
	app := h.submit(t, h.setupTenant(t, "contested"))
	got := tallyOK(fire(20, func(i int) (int, envelope) {
		return h.do(t, []caller{admin, second}[i%2], http.MethodPost, decisionPath(app.ID),
			map[string]any{"status": []string{"approved", "rejected"}[i/2%2], "reason": "Decided"})
	}))
	if got["ok"] != 1 || got["409 INVALID_TRANSITION"] != 19 {
		t.Errorf("decisions = %v", got)
	}
	if n := h.count(t, `SELECT count(*) FROM outbox_events WHERE event_type = 'provider.application_decided'`); n != 1 {
		t.Errorf("events = %d", n)
	}
	if got := h.scan1(t, `SELECT ((a.status = 'approved') = (p.status = 'verified'))::text FROM provider_applications a JOIN providers p ON p.id = a.provider_id`); got != "true" {
		t.Error("the application and the business disagree")
	}
}

// Two owners' taps, or one owner's two tabs, make one application.
func TestConcurrencyApplication_OneIsSubmitted(t *testing.T) {
	h := newProviderHarness(t)
	tn := h.setupTenant(t, "eager")
	file := h.mustUpload(t, tn.owner, "verification_document")
	got := tallyOK(fire(10, func(int) (int, envelope) {
		return h.do(t, tn.owner, http.MethodPost, applicationPath(tn), map[string]any{"document_attachment_ids": []string{file}})
	}))
	if got["202 "] != 1 || got["409 APPLICATION_PENDING"] != 9 {
		t.Errorf("applications = %v", got)
	}
}
