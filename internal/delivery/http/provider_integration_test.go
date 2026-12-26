package http_test

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	deliveryhttp "github.com/schedora/schedora/internal/delivery/http"
	"github.com/schedora/schedora/internal/platform/auth"
	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/cursor"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/platform/metrics"
	"github.com/schedora/schedora/internal/platform/push"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/testutil"
	"github.com/schedora/schedora/internal/usecase"
)

// providerHarness runs the API with the provider service against a fresh
// database. Callers are minted as access tokens directly: the session flow is
// covered by the auth tests.
type providerHarness struct {
	tdb       *testutil.TestDB
	ownerPool *pgxpool.Pool
	db        *repository.DB
	providers *usecase.ProviderService
	bookings  *usecase.BookingService
	files     *memStore
	logger    *slog.Logger
	metrics   *metrics.App
	jwt       *auth.JWTManager
	clock     *clock.Fixed
	apiSrv    *httptest.Server
}

// caller is one signed-in user; mfa marks a fresh TOTP check in the token.
type caller struct {
	userID string
	mfa    bool
	// session is the session in the token; a made-up one when empty.
	session string
}

var anonymous = caller{}

func newProviderHarness(t *testing.T) *providerHarness {
	t.Helper()
	tdb := testutil.NewTestDB(t)
	appPool := tdb.PoolAs(t, "schedora_app")
	ownerPool, err := pgxpool.New(context.Background(), tdb.DSN)
	if err != nil {
		t.Fatalf("owner pool: %v", err)
	}
	t.Cleanup(ownerPool.Close)

	clk := clock.NewFixed(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	logger := slog.New(slog.DiscardHandler)
	m := metrics.NewApp()
	db := repository.NewDB(appPool, clk, m)

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	jwtMgr, err := auth.NewJWTManager(priv)
	if err != nil {
		t.Fatal(err)
	}
	cursorKey := make([]byte, 32)
	_, _ = rand.Read(cursorKey)
	cursorSigner, err := cursor.NewSigner(cursorKey, clk)
	if err != nil {
		t.Fatal(err)
	}

	providers := usecase.NewProviderService(usecase.ProviderDeps{
		DB:         db,
		Clock:      clk,
		Logger:     logger,
		Settings:   repository.NewSettingsReader(db),
		Cursors:    cursorSigner,
		WebBaseURL: "https://schedora.test",
	})
	bookings := usecase.NewBookingService(usecase.BookingDeps{
		DB: db, Clock: clk, Logger: logger, Settings: repository.NewSettingsReader(db), Cursors: cursorSigner,
		APIBaseURL: "https://api.schedora.test", WebBaseURL: "https://schedora.test", VerifiedPhoneAvailable: true,
	})
	files := newMemStore()
	srv := deliveryhttp.NewServer(deliveryhttp.ServerDeps{
		Logger:      logger,
		Attachments: usecase.NewAttachmentService(db, clk, files),
		Search:      usecase.NewSearchService(db, clk, cursorSigner),
		Admin:       usecase.NewAdminService(usecase.AdminDeps{DB: db, Clock: clk, Cursors: cursorSigner}),
		Notifications: usecase.NewNotificationService(usecase.NotificationDeps{
			DB: db, Clock: clk, Cursors: cursorSigner, Signer: pushSigner(t), PublicKey: "test-key",
			Endpoints: push.Endpoints{AllowFake: true}, Bookings: bookings,
		}),
		Postgres:     deliveryhttp.PingFunc(appPool.Ping),
		Providers:    providers,
		Availability: usecase.NewAvailabilityService(usecase.AvailabilityDeps{DB: db, Clock: clk, Logger: logger}),
		Bookings:     bookings,
		Idempotency:  deliveryhttp.NewIdempotencyRunner(repository.NewIdempotencyStore(db), logger),
	})
	router := deliveryhttp.NewRouter(srv, deliveryhttp.RouterOptions{
		Logger:  logger,
		Metrics: m,
		JWT:     jwtMgr,
		Clock:   clk,
	})
	apiSrv := httptest.NewServer(router)
	t.Cleanup(apiSrv.Close)

	return &providerHarness{
		tdb: tdb, ownerPool: ownerPool, db: db, providers: providers, bookings: bookings, files: files, logger: logger, metrics: m,
		jwt: jwtMgr, clock: clk, apiSrv: apiSrv,
	}
}

// newUser inserts a user; enrolled marks TOTP as set up.
func (h *providerHarness) newUser(t *testing.T, name string, enrolled bool) string {
	t.Helper()
	userID := id.New(id.User)
	var enrolledAt *time.Time
	if enrolled {
		at := h.clock.Now().Add(-24 * time.Hour)
		enrolledAt = &at
	}
	if _, err := h.ownerPool.Exec(context.Background(),
		`INSERT INTO users (id, display_name, totp_enrolled_at) VALUES ($1, $2, $3)`,
		userID, name, enrolledAt); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if _, err := h.ownerPool.Exec(context.Background(),
		`INSERT INTO attendee_profiles (id, kind, display_name, owner_user_id) VALUES ($1, 'self', $2, $3)`,
		id.New(id.AttendeeProfile), name, userID); err != nil {
		t.Fatalf("insert self attendee: %v", err)
	}
	return userID
}

func (h *providerHarness) do(t *testing.T, c caller, method, path string, body any) (int, envelope) {
	t.Helper()
	return h.doKey(t, c, method, path, "", body)
}

// doKey is do with an Idempotency-Key header.
func (h *providerHarness) doKey(t *testing.T, c caller, method, path, key string, body any) (int, envelope) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = strings.NewReader(string(raw))
	}
	req, err := http.NewRequest(method, h.apiSrv.URL+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Schedora-Client", "web")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	if c.userID != "" {
		now := h.clock.Now()
		var mfaAt *time.Time
		if c.mfa {
			at := now.Add(-time.Minute)
			mfaAt = &at
		}
		token, err := h.jwt.SignAccess(c.userID, cmp.Or(c.session, id.NewUUID()), "customer", mfaAt, now)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(&http.Cookie{Name: "sch_at", Value: token})
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var env envelope
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatalf("%s %s: unmarshal %q: %v", method, path, raw, err)
		}
	}
	return resp.StatusCode, env
}

// items decodes a {"items": [...]} payload.
type items[T any] struct {
	Items []T `json:"items"`
}

// must runs a request that has to succeed and decodes data into out.
func (h *providerHarness) must(t *testing.T, c caller, method, path string, body, out any) {
	t.Helper()
	status, env := h.do(t, c, method, path, body)
	if status >= 300 {
		t.Fatalf("%s %s = %d %+v", method, path, status, env.Error)
	}
	if out != nil {
		if err := json.Unmarshal(env.Data, out); err != nil {
			t.Fatalf("%s %s: decode data: %v", method, path, err)
		}
	}
}

func expectError(t *testing.T, label string, status int, env envelope, wantStatus int, wantCode string) {
	t.Helper()
	if status != wantStatus || env.Error == nil || env.Error.Code != wantCode {
		got := ""
		if env.Error != nil {
			got = env.Error.Code
		}
		t.Fatalf("%s = %d %s, want %d %s (details %v)", label, status, got, wantStatus, wantCode, errDetails(env))
	}
}

func errDetails(env envelope) map[string]any {
	if env.Error == nil {
		return nil
	}
	return env.Error.Details
}

func fieldsOf(t *testing.T, env envelope) map[string]any {
	t.Helper()
	f, _ := errDetails(env)["fields"].(map[string]any)
	if f == nil {
		t.Fatalf("no details.fields in %+v", env.Error)
	}
	return f
}

type memberRow struct {
	MembershipID string `json:"membership_id"`
	Role         string `json:"role"`
}

type idOnly struct {
	ID string `json:"id"`
}

func providerBody(name, slug string) map[string]any {
	return map[string]any{
		"name":                name,
		"slug":                slug,
		"category":            "salon",
		"business_phone_e164": "+251911000111",
		"location":            map[string]any{"lat": 9.0108, "lng": 38.7613},
		"landmark":            "Next to the Bole post office",
		"sub_city":            "Bole",
		"region":              "Addis Ababa",
	}
}

// tenant is one business with an owner, a staff calendar, a service with an
// option and a default policy.
type tenant struct {
	owner      caller
	providerID string
	staffID    string
	serviceID  string
	optionID   string
	policyID   string
}

func (h *providerHarness) setupTenant(t *testing.T, slug string) tenant {
	t.Helper()
	tn := tenant{owner: caller{userID: h.newUser(t, "Owner "+slug, true), mfa: true}}
	var p idOnly
	h.must(t, tn.owner, http.MethodPost, "/v1/providers", providerBody("Business "+slug, slug), &p)
	tn.providerID = p.ID
	base := "/v1/providers/" + p.ID

	var s idOnly
	h.must(t, tn.owner, http.MethodPost, base+"/staff", map[string]any{"display_name": "Hana"}, &s)
	tn.staffID = s.ID

	var svc idOnly
	h.must(t, tn.owner, http.MethodPost, base+"/services", map[string]any{
		"name": "Haircut", "duration_minutes": 45, "price_minor": 50000,
	}, &svc)
	tn.serviceID = svc.ID

	var opt idOnly
	h.must(t, tn.owner, http.MethodPost, base+"/services/"+svc.ID+"/options", map[string]any{
		"name": "Wash", "extra_minutes": 15, "extra_price_minor": 10000,
	}, &opt)
	tn.optionID = opt.ID

	h.setEligible(t, tn, svc.ID, s.ID)

	var pol idOnly
	h.must(t, tn.owner, http.MethodPost, base+"/policies", map[string]any{
		"cancellation_cutoff_hours": 24, "late_cancel_consequence": "strike",
		"reschedule_limit": 2, "deposit_type": "none", "deposit_value": 0,
	}, &pol)
	tn.policyID = pol.ID
	h.must(t, tn.owner, http.MethodPut, base+"/default-policy", map[string]any{"policy_version_id": pol.ID}, nil)
	return tn
}

// addMember invites a new user with role and accepts the invite.
func (h *providerHarness) addMember(t *testing.T, tn tenant, role string) (caller, string) {
	t.Helper()
	body := map[string]any{"role": role}
	if role == "staff" {
		body["staff_id"] = tn.staffID
	}
	var inv struct {
		InviteURL string `json:"invite_url"`
	}
	h.must(t, tn.owner, http.MethodPost, "/v1/providers/"+tn.providerID+"/member-invites", body, &inv)
	token := inv.InviteURL[strings.LastIndex(inv.InviteURL, "/")+1:]
	member := caller{userID: h.newUser(t, "Member "+role, false)}
	var m idOnly
	h.must(t, member, http.MethodPost, "/v1/member-invites/"+token+"/accept", nil, &m)
	if m.ID == "" {
		t.Fatalf("accept returned no membership id")
	}
	return member, m.ID
}

func TestProviderSetup_OwnerBuildsABookableService(t *testing.T) {
	h := newProviderHarness(t)
	tn := h.setupTenant(t, "hana-salon")

	var servicesPage items[struct {
		ID                 string   `json:"id"`
		EligibleStaffIDs   []string `json:"eligible_staff_ids"`
		NotBookableReasons []string `json:"not_bookable_reasons"`
		Options            []idOnly `json:"options"`
		Sensitive          bool     `json:"sensitive"`
	}]
	h.must(t, tn.owner, http.MethodGet, "/v1/providers/"+tn.providerID+"/services", nil, &servicesPage)
	services := servicesPage.Items
	if len(services) != 1 {
		t.Fatalf("services = %d, want 1", len(services))
	}
	got := services[0]
	if len(got.NotBookableReasons) != 0 || len(got.EligibleStaffIDs) != 1 || len(got.Options) != 1 {
		t.Fatalf("service = %+v, want bookable with 1 staff and 1 option", got)
	}

	var prv struct {
		Status                 string  `json:"status"`
		DefaultPolicyVersionID *string `json:"default_policy_version_id"`
	}
	h.must(t, tn.owner, http.MethodGet, "/v1/providers/"+tn.providerID, nil, &prv)
	if prv.DefaultPolicyVersionID == nil || *prv.DefaultPolicyVersionID != tn.policyID {
		t.Fatalf("default policy = %v, want %s", prv.DefaultPolicyVersionID, tn.policyID)
	}

	var minePage items[struct {
		Provider idOnly `json:"provider"`
		Role     string `json:"role"`
	}]
	h.must(t, tn.owner, http.MethodGet, "/v1/me/memberships", nil, &minePage)
	mine := minePage.Items
	if len(mine) != 1 || mine[0].Provider.ID != tn.providerID || mine[0].Role != "owner" {
		t.Fatalf("memberships = %+v", mine)
	}

	var audits int
	if err := h.ownerPool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_log WHERE provider_id = $1`, tn.providerID).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if audits < 6 {
		t.Fatalf("audit rows = %d, want at least 6", audits)
	}
}

func TestProviderSetup_ServiceWithoutStaffIsNotBookable(t *testing.T) {
	h := newProviderHarness(t)
	tn := h.setupTenant(t, "no-staff")
	var svc struct {
		NotBookableReasons []string `json:"not_bookable_reasons"`
	}
	h.must(t, tn.owner, http.MethodPost, "/v1/providers/"+tn.providerID+"/services", map[string]any{
		"name": "Beard trim", "duration_minutes": 20, "price_minor": 20000,
	}, &svc)
	if len(svc.NotBookableReasons) != 1 || svc.NotBookableReasons[0] != "no_staff" {
		t.Fatalf("reasons = %v, want [no_staff]", svc.NotBookableReasons)
	}
}

func TestProviderCreate_RejectsTakenSlug(t *testing.T) {
	h := newProviderHarness(t)
	h.setupTenant(t, "taken-slug")
	other := caller{userID: h.newUser(t, "Other", true), mfa: true}
	status, env := h.do(t, other, http.MethodPost, "/v1/providers", providerBody("Another", "taken-slug"))
	expectError(t, "create with taken slug", status, env, http.StatusConflict, "SLUG_TAKEN")
	if _, ok := fieldsOf(t, env)["slug"]; !ok {
		t.Fatalf("SLUG_TAKEN without fields.slug: %v", errDetails(env))
	}
}

// S04-AC4 and AC-056/AC-057: values above platform limits return 400 with
// the field and the limit.
func TestProviderSetup_RejectsValuesAbovePlatformLimits(t *testing.T) {
	h := newProviderHarness(t)
	tn := h.setupTenant(t, "limits")
	base := "/v1/providers/" + tn.providerID

	cases := []struct {
		name   string
		method string
		path   string
		body   map[string]any
		field  string
		limit  any
	}{
		{"future bookings above platform cap", http.MethodPatch, base,
			map[string]any{"max_future_bookings_per_customer": 3}, "max_future_bookings_per_customer", float64(2)},
		{"cancellation cutoff above 72 hours", http.MethodPost, base + "/policies",
			map[string]any{"cancellation_cutoff_hours": 73, "late_cancel_consequence": "none", "reschedule_limit": 0, "deposit_type": "none", "deposit_value": 0},
			"cancellation_cutoff_hours", float64(72)},
		{"deposit above 50 percent", http.MethodPost, base + "/policies",
			map[string]any{"cancellation_cutoff_hours": 24, "late_cancel_consequence": "deposit_forfeited", "reschedule_limit": 0, "deposit_type": "percent", "deposit_value": 5001},
			"deposit_value", float64(5000)},
		{"duration above 480 minutes", http.MethodPost, base + "/services",
			map[string]any{"name": "Marathon", "duration_minutes": 481, "price_minor": 1000}, "duration_minutes", float64(480)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, env := h.do(t, tn.owner, tc.method, tc.path, tc.body)
			expectError(t, tc.name, status, env, http.StatusBadRequest, "VALIDATION_FAILED")
			if _, ok := fieldsOf(t, env)[tc.field]; !ok {
				t.Fatalf("fields = %v, want %s", fieldsOf(t, env), tc.field)
			}
			limits, _ := errDetails(env)["limits"].(map[string]any)
			if limits[tc.field] != tc.limit {
				t.Fatalf("limits = %v, want %s: %v", limits, tc.field, tc.limit)
			}
		})
	}

	t.Run("zero duration and negative price", func(t *testing.T) {
		status, env := h.do(t, tn.owner, http.MethodPost, base+"/services",
			map[string]any{"name": "Free", "duration_minutes": 0, "price_minor": -1})
		expectError(t, "invalid service", status, env, http.StatusBadRequest, "VALIDATION_FAILED")
		f := fieldsOf(t, env)
		if f["duration_minutes"] == nil || f["price_minor"] == nil {
			t.Fatalf("fields = %v", f)
		}
	})

	t.Run("fixed deposit above the price", func(t *testing.T) {
		var pol idOnly
		h.must(t, tn.owner, http.MethodPost, base+"/policies", map[string]any{
			"cancellation_cutoff_hours": 24, "late_cancel_consequence": "deposit_forfeited",
			"reschedule_limit": 1, "deposit_type": "fixed", "deposit_value": 60000,
		}, &pol)
		status, env := h.do(t, tn.owner, http.MethodPatch, base+"/services/"+tn.serviceID,
			map[string]any{"policy_version_id": pol.ID})
		expectError(t, "deposit above price", status, env, http.StatusBadRequest, "VALIDATION_FAILED")
		status, env = h.do(t, tn.owner, http.MethodPut, base+"/default-policy", map[string]any{"policy_version_id": pol.ID})
		expectError(t, "default deposit above price", status, env, http.StatusBadRequest, "VALIDATION_FAILED")
	})
}

// A valid policy edit is a new version; the old one stays (AC-057).
func TestProviderPolicies_EditCreatesNewVersion(t *testing.T) {
	h := newProviderHarness(t)
	tn := h.setupTenant(t, "versions")
	base := "/v1/providers/" + tn.providerID
	h.clock.Advance(time.Minute)
	var pol idOnly
	h.must(t, tn.owner, http.MethodPost, base+"/policies", map[string]any{
		"cancellation_cutoff_hours": 48, "late_cancel_consequence": "none",
		"reschedule_limit": 1, "deposit_type": "none", "deposit_value": 0,
	}, &pol)
	if pol.ID == tn.policyID {
		t.Fatal("new policy reused the old id")
	}
	var page struct {
		Items []idOnly `json:"items"`
	}
	h.must(t, tn.owner, http.MethodGet, base+"/policies?limit=1", nil, &page)
	if len(page.Items) != 1 || page.Items[0].ID != pol.ID {
		t.Fatalf("first page = %+v, want newest %s", page.Items, pol.ID)
	}
	err := h.db.InTx(context.Background(), repository.Scope{Kind: repository.ScopeProvider, UserID: tn.owner.userID, ProviderID: tn.providerID},
		func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE policy_versions SET reschedule_limit = 3 WHERE id = $1`, tn.policyID)
			return err
		})
	if err == nil {
		t.Fatal("UPDATE on append-only policy_versions succeeded")
	}
}

// S04-AC3: the last owner cannot leave.
func TestProviderTeam_LastOwnerCannotBeRemoved(t *testing.T) {
	h := newProviderHarness(t)
	tn := h.setupTenant(t, "last-owner")
	var membersPage items[memberRow]
	h.must(t, tn.owner, http.MethodGet, "/v1/providers/"+tn.providerID+"/members", nil, &membersPage)
	members := membersPage.Items
	if len(members) != 1 {
		t.Fatalf("members = %d", len(members))
	}
	status, env := h.do(t, tn.owner, http.MethodDelete, "/v1/providers/"+tn.providerID+"/members/"+members[0].MembershipID, nil)
	expectError(t, "remove last owner", status, env, http.StatusConflict, "LAST_OWNER")
}

// Two owners removing each other at once leave exactly one owner.
func TestConcurrencyProviderTeam_TwoOwnersRemovingEachOther(t *testing.T) {
	h := newProviderHarness(t)
	tn := h.setupTenant(t, "two-owners")
	second, secondID := h.addMember(t, tn, "owner")
	second.mfa = true
	var membersPage items[memberRow]
	h.must(t, tn.owner, http.MethodGet, "/v1/providers/"+tn.providerID+"/members", nil, &membersPage)
	members := membersPage.Items
	firstID := ""
	for _, m := range members {
		if m.MembershipID != secondID {
			firstID = m.MembershipID
		}
	}
	var wg sync.WaitGroup
	statuses := make([]int, 2)
	for i, pair := range []struct {
		c      caller
		target string
	}{{tn.owner, secondID}, {second, firstID}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses[i], _ = h.do(t, pair.c, http.MethodDelete, "/v1/providers/"+tn.providerID+"/members/"+pair.target, nil)
		}()
	}
	wg.Wait()
	var owners int
	if err := h.ownerPool.QueryRow(context.Background(),
		`SELECT count(*) FROM memberships WHERE provider_id = $1 AND role = 'owner' AND removed_at IS NULL`,
		tn.providerID).Scan(&owners); err != nil {
		t.Fatal(err)
	}
	if owners != 1 {
		t.Fatalf("owners left = %d (statuses %v), want 1", owners, statuses)
	}
}

func TestMemberInvite_SingleUseExpiringAndNoDuplicates(t *testing.T) {
	h := newProviderHarness(t)
	tn := h.setupTenant(t, "invites")
	base := "/v1/providers/" + tn.providerID
	invite := func() string {
		var inv struct {
			InviteURL string `json:"invite_url"`
		}
		h.must(t, tn.owner, http.MethodPost, base+"/member-invites", map[string]any{"role": "receptionist"}, &inv)
		return inv.InviteURL[strings.LastIndex(inv.InviteURL, "/")+1:]
	}

	token := invite()
	joiner := caller{userID: h.newUser(t, "Meron", false)}
	var view struct {
		ProviderName string `json:"provider_name"`
		Role         string `json:"role"`
	}
	h.must(t, joiner, http.MethodGet, "/v1/member-invites/"+token, nil, &view)
	if view.ProviderName != "Business invites" || view.Role != "receptionist" {
		t.Fatalf("invite view = %+v", view)
	}
	h.must(t, joiner, http.MethodPost, "/v1/member-invites/"+token+"/accept", nil, nil)

	// A receptionist reaches the provider area without TOTP (S04-AC6).
	h.must(t, joiner, http.MethodGet, base, nil, nil)

	someone := caller{userID: h.newUser(t, "Late", false)}
	status, env := h.do(t, someone, http.MethodPost, "/v1/member-invites/"+token+"/accept", nil)
	expectError(t, "reuse accepted invite", status, env, http.StatusNotFound, "NOT_FOUND")

	status, env = h.do(t, joiner, http.MethodPost, "/v1/member-invites/"+invite()+"/accept", nil)
	expectError(t, "accept as existing member", status, env, http.StatusConflict, "ALREADY_MEMBER")

	expiring := invite()
	h.clock.Advance(7*24*time.Hour + time.Second)
	status, env = h.do(t, someone, http.MethodGet, "/v1/member-invites/"+expiring, nil)
	expectError(t, "view expired invite", status, env, http.StatusNotFound, "NOT_FOUND")
	status, env = h.do(t, someone, http.MethodPost, "/v1/member-invites/"+expiring+"/accept", nil)
	expectError(t, "accept expired invite", status, env, http.StatusNotFound, "NOT_FOUND")

	status, env = h.do(t, someone, http.MethodGet, "/v1/member-invites/not-a-real-token", nil)
	expectError(t, "unknown invite", status, env, http.StatusNotFound, "NOT_FOUND")
}

func TestProviderAccess_OwnerWithoutRecentTOTPGetsMFARequired(t *testing.T) {
	h := newProviderHarness(t)
	tn := h.setupTenant(t, "mfa-check")
	stale := caller{userID: tn.owner.userID}
	status, env := h.do(t, stale, http.MethodGet, "/v1/providers/"+tn.providerID, nil)
	expectError(t, "owner without fresh MFA", status, env, http.StatusUnauthorized, "MFA_REQUIRED")
	if errDetails(env)["enrolled"] != true {
		t.Fatalf("details = %v, want enrolled true", errDetails(env))
	}

	newOwner := caller{userID: h.newUser(t, "Fresh", false)}
	var p idOnly
	h.must(t, newOwner, http.MethodPost, "/v1/providers", providerBody("Fresh", "fresh-owner"), &p)
	status, env = h.do(t, newOwner, http.MethodGet, "/v1/providers/"+p.ID, nil)
	expectError(t, "owner not enrolled", status, env, http.StatusUnauthorized, "MFA_REQUIRED")
	if errDetails(env)["enrolled"] != false {
		t.Fatalf("details = %v, want enrolled false", errDetails(env))
	}
}

// FR-004 / AC-075: staff_services cannot pair one provider's staff with
// another provider's service.
func TestStaffServices_CompositeKeyRejectsCrossTenantStaff(t *testing.T) {
	h := newProviderHarness(t)
	a := h.setupTenant(t, "tenant-a")
	b := h.setupTenant(t, "tenant-b")
	_, err := h.ownerPool.Exec(context.Background(),
		`INSERT INTO staff_services (id, provider_id, staff_id, service_id) VALUES ($1, $2, $3, $4)`,
		id.NewUUID(), a.providerID, b.staffID, a.serviceID)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23503" {
		t.Fatalf("cross-tenant staff_services insert err = %v, want 23503", err)
	}

	status, env := h.preview(t, a.owner, a, change("set_service_eligibility", b.staffID, map[string]any{"service_ids": []string{a.serviceID}}), nil)
	expectError(t, "eligible staff from another tenant", status, env, http.StatusBadRequest, "VALIDATION_FAILED")
}

// S04-AC5: RLS hides every S04 table's rows from another tenant's scope.
func TestProviderRLS_IsolatesEveryS04Table(t *testing.T) {
	h := newProviderHarness(t)
	a := h.setupTenant(t, "rls-a")
	b := h.setupTenant(t, "rls-b")
	h.addMember(t, a, "receptionist")
	var inv struct {
		InviteURL string `json:"invite_url"`
	}
	for _, tn := range []tenant{a, b} {
		h.must(t, tn.owner, http.MethodPost, "/v1/providers/"+tn.providerID+"/member-invites", map[string]any{"role": "receptionist"}, &inv)
	}

	tables := map[string]string{
		"providers":       "id",
		"staff":           "provider_id",
		"memberships":     "provider_id",
		"member_invites":  "provider_id",
		"policy_versions": "provider_id",
		"services":        "provider_id",
		"service_options": "provider_id",
		"staff_services":  "provider_id",
	}
	ctx := context.Background()
	for table, col := range tables {
		t.Run(table, func(t *testing.T) {
			q := fmt.Sprintf(`SELECT count(*) FROM %s WHERE %s = $1`, table, col)
			var own, foreign int
			err := h.db.InTx(ctx, repository.Scope{Kind: repository.ScopeProvider, UserID: b.owner.userID, ProviderID: b.providerID},
				func(ctx context.Context, tx pgx.Tx) error {
					if err := tx.QueryRow(ctx, q, b.providerID).Scan(&own); err != nil {
						return err
					}
					return tx.QueryRow(ctx, q, a.providerID).Scan(&foreign)
				})
			if err != nil {
				t.Fatal(err)
			}
			if own == 0 {
				t.Fatalf("%s: own rows = 0; the fixture or the policy is wrong", table)
			}
			if foreign != 0 {
				t.Fatalf("%s: tenant b sees %d rows of tenant a", table, foreign)
			}
		})
	}
}

// S04-AC2 / AC-075: the authorization matrix is generated from the
// x-schedora-access marks in api/openapi.yaml.
func TestProviderAuthorizationMatrix(t *testing.T) {
	h := newProviderHarness(t)
	a := h.bookableTenant(t, "matrix-a")
	b := h.setupTenant(t, "matrix-b")
	receptionist, _ := h.addMember(t, a, "receptionist")
	staff, _ := h.addMember(t, a, "staff")
	removed, removedID := h.addMember(t, a, "receptionist")
	h.must(t, a.owner, http.MethodDelete, "/v1/providers/"+a.providerID+"/members/"+removedID, nil, nil)
	outsider := caller{userID: h.newUser(t, "Outsider", false)}

	var membersPage items[memberRow]
	h.must(t, a.owner, http.MethodGet, "/v1/providers/"+a.providerID+"/members", nil, &membersPage)
	members := membersPage.Items
	customer, attendee := h.newCustomer(t, "Customer")
	walkIn := h.mustDeskBook(t, receptionist, a, deskBody(a, nextTue(t, "11:00"), map[string]any{"attendee": map[string]any{"display_name": "Walk-in"}}))
	params := map[string]string{
		"attendee_id":   walkIn.Booking.Attendee.ID,
		"booking_id":    h.mustBook(t, customer, bookBody(a, attendee, nextTue(t, "10:00"), nil)).ID,
		"provider_id":   a.providerID,
		"staff_id":      a.staffID,
		"service_id":    a.serviceID,
		"option_id":     a.optionID,
		"membership_id": members[len(members)-1].MembershipID,
	}

	query := map[string]string{"from": tuesday, "to": tuesday, "q": "walk"}

	_, file, _, _ := runtime.Caller(0)
	spec, err := openapi3.NewLoader().LoadFromFile(filepath.Join(filepath.Dir(file), "..", "..", "..", "api", "openapi.yaml"))
	if err != nil {
		t.Fatalf("load openapi: %v", err)
	}

	routes := 0
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			access, _ := op.Extensions["x-schedora-access"].(string)
			if access != "member" && access != "owner" && access != "desk" && access != "owner-or-self" {
				continue
			}
			routes++
			url := path
			for k, v := range params {
				url = strings.ReplaceAll(url, "{"+k+"}", v)
			}
			if strings.Contains(url, "{") {
				t.Fatalf("%s %s: no fixture for a path parameter", method, path)
			}
			// Without its required query a request is a 400 for everyone.
			sep := "?"
			for _, p := range op.Parameters {
				if p.Value.In != "query" || !p.Value.Required {
					continue
				}
				v, ok := query[p.Value.Name]
				if !ok {
					t.Fatalf("%s %s: no fixture for query parameter %s", method, path, p.Value.Name)
				}
				url += sep + p.Value.Name + "=" + v
				sep = "&"
			}
			var body any
			if method != http.MethodGet && method != http.MethodDelete {
				body = map[string]any{}
			}
			t.Run(method+" "+path, func(t *testing.T) {
				check := func(who string, c caller, want int) {
					t.Helper()
					status, env := h.doKey(t, c, method, url, id.NewUUID(), body)
					if status != want {
						t.Errorf("%s: %d %+v, want %d", who, status, env.Error, want)
					}
				}
				check("anonymous", anonymous, http.StatusUnauthorized)
				check("customer outside the business", outsider, http.StatusNotFound)
				check("owner of another business", b.owner, http.StatusNotFound)
				check("removed member", removed, http.StatusNotFound)
				check("customer of the business", customer, http.StatusNotFound)
				if access == "owner" {
					check("receptionist", receptionist, http.StatusNotFound)
					check("staff", staff, http.StatusNotFound)
					return
				}
				allowed := map[string]caller{"receptionist": receptionist, "staff": staff}
				if access == "desk" {
					check("staff", staff, http.StatusNotFound)
					delete(allowed, "staff")
				}
				if access == "owner-or-self" {
					check("receptionist", receptionist, http.StatusNotFound)
					delete(allowed, "receptionist")
				}
				for who, c := range allowed {
					if status, env := h.doKey(t, c, method, url, id.NewUUID(), body); status == http.StatusNotFound || status == http.StatusUnauthorized {
						t.Errorf("%s on a member route: %d %+v", who, status, env.Error)
					}
				}
			})
		}
	}
	if routes < 15 {
		t.Fatalf("matrix covered %d routes; x-schedora-access marks are missing", routes)
	}
}
