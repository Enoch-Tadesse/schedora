package http_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pquerna/otp/totp"
	"github.com/redis/go-redis/v9"

	deliveryhttp "github.com/schedora/schedora/internal/delivery/http"
	domainauth "github.com/schedora/schedora/internal/domain/auth"
	"github.com/schedora/schedora/internal/platform"
	"github.com/schedora/schedora/internal/platform/auth"
	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/cursor"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/platform/metrics"
	"github.com/schedora/schedora/internal/platform/oidc"
	"github.com/schedora/schedora/internal/platform/ratelimit"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/testutil"
	oidcserver "github.com/schedora/schedora/internal/testutil/fakeoidc/server"
	"github.com/schedora/schedora/internal/usecase"
)

type authHarness struct {
	tdb          *testutil.TestDB
	ownerPool    *pgxpool.Pool
	fakeOIDC     *oidcserver.Provider
	oidcSrv      *httptest.Server
	apiSrv       *httptest.Server
	clock        *clock.Fixed
	tombstoneKey []byte
}

func newAuthHarness(t *testing.T, change ...func(*usecase.AuthDeps)) *authHarness {
	t.Helper()
	tdb := testutil.NewTestDB(t)
	appPool := tdb.PoolAs(t, "schedora_app")
	ownerPool, err := pgxpool.New(context.Background(), tdb.DSN)
	if err != nil {
		t.Fatalf("owner pool: %v", err)
	}
	t.Cleanup(ownerPool.Close)

	rdb := redis.NewClient(&redis.Options{Addr: testutil.RedisAddr(t)})
	t.Cleanup(func() { _ = rdb.Close() })

	prov, err := oidcserver.New(oidcserver.Config{AutoApprove: true})
	if err != nil {
		t.Fatalf("fakeoidc: %v", err)
	}
	oidcSrv := httptest.NewServer(prov.Handler())
	t.Cleanup(oidcSrv.Close)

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
	totpEncKey := make([]byte, 32)
	tombstoneKey := make([]byte, 32)
	_, _ = rand.Read(cursorKey)
	_, _ = rand.Read(totpEncKey)
	_, _ = rand.Read(tombstoneKey)

	cursorSigner, err := cursor.NewSigner(cursorKey, clk)
	if err != nil {
		t.Fatal(err)
	}

	oidcClient := oidc.NewClient(
		platform.OIDCClient{ClientID: "schedora-telegram", ClientSecret: "dev", IssuerURL: oidcSrv.URL},
		platform.OIDCClient{ClientID: "schedora-google", ClientSecret: "dev", IssuerURL: oidcSrv.URL},
	)

	deps := usecase.AuthDeps{
		DB:               db,
		Clock:            clk,
		Logger:           logger,
		OIDC:             oidcClient,
		JWT:              jwtMgr,
		Cursors:          cursorSigner,
		Outbox:           repository.NewOutboxWriter(clk),
		TOTPEncKey:       totpEncKey,
		TombstoneHMACKey: tombstoneKey,
	}
	for _, c := range change {
		c(&deps)
	}
	authSvc := usecase.NewAuthService(deps)

	limiter := ratelimit.New(rdb, clk, logger, m, "authtest:"+id.NewUUID()+":")

	srv := deliveryhttp.NewServer(deliveryhttp.ServerDeps{
		Logger:       logger,
		Postgres:     deliveryhttp.PingFunc(appPool.Ping),
		Redis:        deliveryhttp.PingFunc(func(ctx context.Context) error { return rdb.Ping(ctx).Err() }),
		Auth:         authSvc,
		CookieSecure: false,
	})

	router := deliveryhttp.NewRouter(srv, deliveryhttp.RouterOptions{
		Logger:      logger,
		Metrics:     m,
		Limiter:     limiter,
		RouteLimits: deliveryhttp.AuthRateLimits(),
		JWT:         jwtMgr,
		Clock:       clk,
		TouchActive: authSvc.TouchLastActive,
		Extra: func(r chi.Router) {
			r.With(deliveryhttp.RequireAuth(logger), deliveryhttp.RequireMFA(authSvc, clk, logger)).
				Get("/v1/test/owner-area", func(w http.ResponseWriter, req *http.Request) {
					deliveryhttp.WriteSuccess(w, req, logger, http.StatusOK, map[string]string{"area": "owner"})
				})
		},
	})

	apiSrv := httptest.NewServer(router)
	t.Cleanup(apiSrv.Close)

	return &authHarness{
		tdb:          tdb,
		ownerPool:    ownerPool,
		fakeOIDC:     prov,
		oidcSrv:      oidcSrv,
		apiSrv:       apiSrv,
		clock:        clk,
		tombstoneKey: tombstoneKey,
	}
}

func (h *authHarness) newClient(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar}
}

func (h *authHarness) newNoRedirectClient(t *testing.T, jar http.CookieJar) *http.Client {
	t.Helper()
	return &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (h *authHarness) doAPI(t *testing.T, client *http.Client, method, path, body string, headers ...[2]string) (*http.Response, envelope) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, h.apiSrv.URL+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "application/json")
	if method != http.MethodGet {
		req.Header.Set("X-Schedora-Client", "web")
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, kv := range headers {
		req.Header.Set(kv[0], kv[1])
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var env envelope
	if len(raw) > 0 && raw[0] == '{' {
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatalf("unmarshal %q: %v", raw, err)
		}
	}
	return resp, env
}

func (h *authHarness) signInWith(t *testing.T, client *http.Client, provider, ua, ip string) {
	t.Helper()
	// Follow redirects across apiSrv <-> oidcSrv preserving cookies & headers manually.
	req, err := http.NewRequest(http.MethodGet, h.apiSrv.URL+"/v1/auth/"+provider+"/start?return_to=/bookings", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	if ip != "" {
		req.Header.Set("X-Forwarded-For", ip)
	}
	noRedir := h.newNoRedirectClient(t, client.Jar)
	for range 6 {
		resp, err := noRedir.Do(req)
		if err != nil {
			t.Fatalf("oauth hop %s: %v", req.URL, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusFound {
			t.Fatalf("unexpected status %d at %s", resp.StatusCode, req.URL)
		}
		loc := resp.Header.Get("Location")
		nextURL, err := req.URL.Parse(loc)
		if err != nil {
			t.Fatal(err)
		}
		if nextURL.Path == "/bookings" {
			return
		}
		req, err = http.NewRequest(http.MethodGet, nextURL.String(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if ua != "" {
			req.Header.Set("User-Agent", ua)
		}
		if ip != "" {
			req.Header.Set("X-Forwarded-For", ip)
		}
	}
	t.Fatal("too many OIDC redirects")
}

func TestAuth_TelegramSignInRefreshReuseAndCookies_AC003_AC006_S02AC3_S02AC6(t *testing.T) {
	t.Parallel()
	h := newAuthHarness(t)
	client := h.newClient(t)

	// Step through OIDC manually so we inspect cookie attributes on callback response (S02-AC6).
	noRedir := h.newNoRedirectClient(t, client.Jar)
	r1, err := noRedir.Get(h.apiSrv.URL + "/v1/auth/telegram/start?return_to=/account")
	if err != nil {
		t.Fatal(err)
	}
	_ = r1.Body.Close()
	r2, err := noRedir.Get(r1.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	_ = r2.Body.Close()
	r3, err := noRedir.Get(r2.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	_ = r3.Body.Close()
	if r3.StatusCode != http.StatusFound || r3.Header.Get("Location") != "/account" {
		t.Fatalf("callback redirect = %d %q", r3.StatusCode, r3.Header.Get("Location"))
	}

	var atCookie, rtCookie *http.Cookie
	for _, c := range r3.Cookies() {
		switch c.Name {
		case "sch_at":
			atCookie = c
		case "sch_rt":
			rtCookie = c
		}
	}
	if atCookie == nil || rtCookie == nil {
		t.Fatalf("missing cookies: at=%v rt=%v", atCookie, rtCookie)
	}
	if atCookie.Domain != "" || rtCookie.Domain != "" {
		t.Errorf("expected host-only cookies, got domains %q / %q", atCookie.Domain, rtCookie.Domain)
	}
	if atCookie.Path != "/" || rtCookie.Path != "/v1/auth/refresh" {
		t.Errorf("unexpected paths: at=%q rt=%q", atCookie.Path, rtCookie.Path)
	}
	if !atCookie.HttpOnly || !rtCookie.HttpOnly || atCookie.SameSite != http.SameSiteLaxMode || rtCookie.SameSite != http.SameSiteLaxMode {
		t.Errorf("cookie flags invalid: at=%+v rt=%+v", atCookie, rtCookie)
	}
	if atCookie.MaxAge != int(domainauth.AccessTokenTTL.Seconds()) {
		t.Errorf("sch_at MaxAge = %d, want %d", atCookie.MaxAge, int(domainauth.AccessTokenTTL.Seconds()))
	}

	// Verify GET /v1/me shows verified Telegram phone.
	resp, env := h.doAPI(t, client, http.MethodGet, "/v1/me", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/me = %d %v", resp.StatusCode, env.Error)
	}
	var me deliveryhttp.User
	if err := json.Unmarshal(env.Data, &me); err != nil {
		t.Fatal(err)
	}
	if !me.PhoneVerified || me.PhoneE164 == nil || *me.PhoneE164 != "+251911234567" {
		t.Fatalf("unexpected user: %+v", me)
	}

	// Advance clock past 10m access TTL -> /v1/me returns 401 UNAUTHENTICATED.
	h.clock.Advance(domainauth.AccessTokenTTL + time.Second)
	resp, env = h.doAPI(t, client, http.MethodGet, "/v1/me", "")
	if resp.StatusCode != http.StatusUnauthorized || env.Error.Code != "UNAUTHENTICATED" {
		t.Fatalf("expired token: %d %+v", resp.StatusCode, env.Error)
	}

	// Capture original refresh cookie before rotating so we can test reuse detection (S02-AC3).
	oldRefresh := rtCookie.Value

	// Refresh rotates token and restores access.
	resp, _ = h.doAPI(t, client, http.MethodPost, "/v1/auth/refresh", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /v1/auth/refresh = %d", resp.StatusCode)
	}
	resp, _ = h.doAPI(t, client, http.MethodGet, "/v1/me", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/me after refresh = %d", resp.StatusCode)
	}

	// Replaying the old refresh token revokes the entire session and returns SESSION_REVOKED.
	replayReq, _ := http.NewRequest(http.MethodPost, h.apiSrv.URL+"/v1/auth/refresh", nil)
	replayReq.Header.Set("X-Schedora-Client", "web")
	replayReq.AddCookie(&http.Cookie{Name: "sch_rt", Value: oldRefresh, Path: "/v1/auth/refresh"})
	replayResp, err := http.DefaultClient.Do(replayReq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = replayResp.Body.Close() }()
	if replayResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("replayed refresh status = %d, want 401", replayResp.StatusCode)
	}
	// Session is now dead: legitimate client's newest refresh cookie is also rejected.
	resp, env = h.doAPI(t, client, http.MethodPost, "/v1/auth/refresh", "")
	if resp.StatusCode != http.StatusUnauthorized || env.Error.Code != "SESSION_REVOKED" {
		t.Fatalf("after reuse, expected SESSION_REVOKED, got %d %+v", resp.StatusCode, env.Error)
	}
}

func TestAuth_GoogleSeparateAccountsLinkingAndUnlink_AC004_AC047(t *testing.T) {
	t.Parallel()
	h := newAuthHarness(t)

	clientA := h.newClient(t)
	h.signInWith(t, clientA, "telegram", "Chrome/120", "196.188.10.2")

	clientB := h.newClient(t)
	h.signInWith(t, clientB, "google", "Firefox/120", "196.188.10.3")

	// User B enters User A's phone number on profile -> stays unverified and does NOT merge accounts.
	resp, env := h.doAPI(t, clientB, http.MethodPatch, "/v1/me", `{"phone_e164":"0911234567"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH /v1/me = %d %+v", resp.StatusCode, env.Error)
	}
	var userB deliveryhttp.User
	_ = json.Unmarshal(env.Data, &userB)
	if userB.PhoneVerified || userB.PhoneE164 == nil || *userB.PhoneE164 != "+251911234567" {
		t.Fatalf("unexpected userB after phone edit: %+v", userB)
	}

	// Attempt to link Telegram persona belonging to User A -> 409 IDENTITY_IN_USE.
	noRedir := h.newNoRedirectClient(t, clientB.Jar)
	l1, err := noRedir.Get(h.apiSrv.URL + "/v1/me/identities/telegram/link?return_to=/account")
	if err != nil {
		t.Fatal(err)
	}
	_ = l1.Body.Close()
	l2, err := noRedir.Get(l1.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	_ = l2.Body.Close()
	l3Req, _ := http.NewRequest(http.MethodGet, l2.Header.Get("Location"), nil)
	l3Req.Header.Set("Accept", "application/json")
	l3, err := noRedir.Do(l3Req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l3.Body.Close() }()
	if l3.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 IDENTITY_IN_USE, got %d", l3.StatusCode)
	}

	// Switch fake Telegram persona to an unused one and link successfully.
	h.fakeOIDC.SetTelegramPersona(oidcserver.Persona{
		Subject:       "tg_999999",
		Name:          "Sara Tadesse",
		PhoneE164:     "+251922334455",
		PhoneVerified: true,
	})
	resp, err = clientB.Get(h.apiSrv.URL + "/v1/me/identities/telegram/link?return_to=/account")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	resp, env = h.doAPI(t, clientB, http.MethodGet, "/v1/me", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatal(resp.StatusCode)
	}
	_ = json.Unmarshal(env.Data, &userB)
	if len(userB.Identities) != 2 || !userB.PhoneVerified || *userB.PhoneE164 != "+251922334455" {
		t.Fatalf("expected 2 identities and verified phone, got %+v", userB)
	}

	// Unlink Google -> ok, then unlink remaining Telegram -> 409 LAST_IDENTITY.
	var googleID, telegramID string
	for _, ident := range userB.Identities {
		if ident.Idp == "google" {
			googleID = ident.Id
		} else {
			telegramID = ident.Id
		}
	}
	resp, _ = h.doAPI(t, clientB, http.MethodDelete, "/v1/me/identities/"+googleID, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unlink google = %d", resp.StatusCode)
	}
	resp, env = h.doAPI(t, clientB, http.MethodDelete, "/v1/me/identities/"+telegramID, "")
	if resp.StatusCode != http.StatusConflict || env.Error.Code != "LAST_IDENTITY" {
		t.Fatalf("unlink last identity = %d %+v", resp.StatusCode, env.Error)
	}
}

func TestAuth_TOTPMFARouteAndRecoveryCodes_AC053_S02AC2_S02AC4(t *testing.T) {
	t.Parallel()
	h := newAuthHarness(t)
	client := h.newClient(t)
	h.signInWith(t, client, "telegram", "Chrome/120", "196.188.10.2")

	// Owner area rejects before TOTP setup with MFA_REQUIRED enrolled=false.
	resp, env := h.doAPI(t, client, http.MethodGet, "/v1/test/owner-area", "")
	if resp.StatusCode != http.StatusUnauthorized || env.Error.Code != "MFA_REQUIRED" {
		t.Fatalf("expected MFA_REQUIRED, got %d %+v", resp.StatusCode, env.Error)
	}
	if enrolled, _ := env.Error.Details["enrolled"].(bool); enrolled {
		t.Fatalf("expected enrolled=false, got %v", env.Error.Details)
	}

	// Enroll returns stable pending secret across repeat calls.
	resp, env = h.doAPI(t, client, http.MethodPost, "/v1/auth/totp/enroll", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("second enroll = %d %+v", resp.StatusCode, env.Error)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("enroll = %d %+v", resp.StatusCode, env.Error)
	}
	var enroll1, enroll2 deliveryhttp.TOTPEnrollData
	_ = json.Unmarshal(env.Data, &enroll1)
	resp, env = h.doAPI(t, client, http.MethodPost, "/v1/auth/totp/enroll", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("second enroll = %d %+v", resp.StatusCode, env.Error)
	}
	_ = json.Unmarshal(env.Data, &enroll2)
	if enroll1.SecretBase32 == "" || enroll1.SecretBase32 != enroll2.SecretBase32 {
		t.Fatalf("expected stable secret, got %q vs %q", enroll1.SecretBase32, enroll2.SecretBase32)
	}

	// Wrong code -> 422 TOTP_INVALID.
	resp, env = h.doAPI(t, client, http.MethodPost, "/v1/auth/totp/verify", `{"code":"000000"}`)
	if resp.StatusCode != http.StatusUnprocessableEntity || env.Error.Code != "TOTP_INVALID" {
		t.Fatalf("wrong totp = %d %+v", resp.StatusCode, env.Error)
	}

	// Valid code -> 200 + 10 recovery codes + owner area now accessible (AC-053).
	code, err := totp.GenerateCode(enroll1.SecretBase32, h.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	resp, env = h.doAPI(t, client, http.MethodPost, "/v1/auth/totp/verify", `{"code":"`+code+`"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("verify totp = %d %+v", resp.StatusCode, env.Error)
	}
	var verifyData deliveryhttp.TOTPVerifyData
	_ = json.Unmarshal(env.Data, &verifyData)
	if verifyData.RecoveryCodes == nil || len(*verifyData.RecoveryCodes) != 10 {
		t.Fatalf("expected 10 recovery codes, got %+v", verifyData)
	}

	resp, _ = h.doAPI(t, client, http.MethodGet, "/v1/test/owner-area", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("owner area after TOTP verify = %d", resp.StatusCode)
	}

	// Reusing same 30s step TOTP code immediately -> 422 TOTP_INVALID.
	resp, env = h.doAPI(t, client, http.MethodPost, "/v1/auth/totp/verify", `{"code":"`+code+`"}`)
	if resp.StatusCode != http.StatusUnprocessableEntity || env.Error.Code != "TOTP_INVALID" {
		t.Fatalf("same step TOTP replay = %d %+v", resp.StatusCode, env.Error)
	}

	// Advance clock past 12h MFA window -> enrolled=true MFA_REQUIRED.
	h.clock.Advance(domainauth.MFARecencyWindow + time.Second)
	resp, _ = h.doAPI(t, client, http.MethodPost, "/v1/auth/refresh", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("refresh after 12h = %d", resp.StatusCode)
	}
	resp, env = h.doAPI(t, client, http.MethodGet, "/v1/test/owner-area", "")
	if resp.StatusCode != http.StatusUnauthorized || env.Error.Code != "MFA_REQUIRED" {
		t.Fatalf("expected MFA_REQUIRED after 12h, got %d %+v", resp.StatusCode, env.Error)
	}
	if enrolled, _ := env.Error.Details["enrolled"].(bool); !enrolled {
		t.Fatalf("expected enrolled=true")
	}

	// Single-use recovery code works and satisfies MFA.
	usedCode := (*verifyData.RecoveryCodes)[0]
	resp, env = h.doAPI(t, client, http.MethodPost, "/v1/auth/totp/recover", `{"recovery_code":"`+usedCode+`"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("recover = %d %+v", resp.StatusCode, env.Error)
	}
	var recoverData deliveryhttp.TOTPRecoverData
	_ = json.Unmarshal(env.Data, &recoverData)
	if recoverData.RemainingCodes != 9 {
		t.Fatalf("remaining codes = %d, want 9", recoverData.RemainingCodes)
	}
	// Reusing same recovery code fails.
	resp, env = h.doAPI(t, client, http.MethodPost, "/v1/auth/totp/recover", `{"recovery_code":"`+usedCode+`"}`)
	if resp.StatusCode != http.StatusUnprocessableEntity || env.Error.Code != "TOTP_INVALID" {
		t.Fatalf("reused recovery code = %d %+v", resp.StatusCode, env.Error)
	}

	// Regenerate recovery codes invalidates unused previous codes.
	resp, env = h.doAPI(t, client, http.MethodPost, "/v1/auth/totp/recovery-codes", "")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("regenerate codes = %d %+v", resp.StatusCode, env.Error)
	}
	resp, env = h.doAPI(t, client, http.MethodPost, "/v1/auth/totp/recover", `{"recovery_code":"`+(*verifyData.RecoveryCodes)[1]+`"}`)
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected old recovery code invalidated, got %d", resp.StatusCode)
	}
}

func TestAuth_SessionsNewDeviceOutboxAndRLSIsolation_AC006_S02G(t *testing.T) {
	t.Parallel()
	h := newAuthHarness(t)

	c1 := h.newClient(t)
	h.signInWith(t, c1, "telegram", "Mozilla/5.0 Chrome/120.0.0.0 Safari/537.36", "196.188.10.2")
	c2 := h.newClient(t)
	h.signInWith(t, c2, "telegram", "Mozilla/5.0 Firefox/124.0 Linux", "196.188.99.2")

	other := h.newClient(t)
	h.signInWith(t, other, "google", "Safari/604.1", "196.188.20.2")

	// Check new_device outbox row emitted for second login on new /24 network.
	var newDeviceEvents int
	if err := h.ownerPool.QueryRow(context.Background(),
		`SELECT count(*) FROM outbox_events WHERE event_type = 'account.new_device'`).Scan(&newDeviceEvents); err != nil {
		t.Fatal(err)
	}
	if newDeviceEvents != 1 {
		t.Fatalf("new_device outbox count = %d, want 1", newDeviceEvents)
	}

	// c1 sees its 2 sessions; c2's session can be revoked by c1.
	resp, env := h.doAPI(t, c1, http.MethodGet, "/v1/me/sessions", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatal(resp.StatusCode)
	}
	var page deliveryhttp.SessionsPageData
	_ = json.Unmarshal(env.Data, &page)
	if len(page.Items) != 2 {
		t.Fatalf("sessions count = %d, want 2", len(page.Items))
	}
	var otherSessID string
	for _, s := range page.Items {
		if !s.Current {
			otherSessID = s.Id.String()
		}
	}
	resp, _ = h.doAPI(t, c1, http.MethodDelete, "/v1/me/sessions/"+otherSessID, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke session = %d", resp.StatusCode)
	}

	// RLS prevents `other` from deleting c1's session (404 NOT_FOUND).
	var c1SessID string
	for _, s := range page.Items {
		if s.Current {
			c1SessID = s.Id.String()
		}
	}
	resp, _ = h.doAPI(t, other, http.MethodDelete, "/v1/me/sessions/"+c1SessID, "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-user session delete = %d, want 404", resp.StatusCode)
	}
}

func TestAuth_RateLimitsNonceMismatchAndStateReplay_AC005_S02G(t *testing.T) {
	t.Parallel()
	h := newAuthHarness(t)

	// Replay OIDC callback state/code -> 400 OAUTH_STATE_INVALID.
	noRedir := h.newNoRedirectClient(t, nil)
	r1, _ := noRedir.Get(h.apiSrv.URL + "/v1/auth/telegram/start")
	_ = r1.Body.Close()
	r2, _ := noRedir.Get(r1.Header.Get("Location"))
	_ = r2.Body.Close()
	cbURL := r2.Header.Get("Location")
	r3Req, _ := http.NewRequest(http.MethodGet, cbURL, nil)
	r3Req.Header.Set("Accept", "application/json")
	r3, _ := noRedir.Do(r3Req)
	_ = r3.Body.Close()
	if r3.StatusCode != http.StatusFound {
		t.Fatalf("first callback = %d", r3.StatusCode)
	}
	r3Replay, _ := noRedir.Do(r3Req)
	_ = r3Replay.Body.Close()
	if r3Replay.StatusCode != http.StatusBadRequest {
		t.Fatalf("replayed callback = %d, want 400", r3Replay.StatusCode)
	}

	// Tampered nonce -> rejected before creating a session.
	h.fakeOIDC.SetTamperNonce(true)
	n1, _ := noRedir.Get(h.apiSrv.URL + "/v1/auth/telegram/start")
	_ = n1.Body.Close()
	n2, _ := noRedir.Get(n1.Header.Get("Location"))
	_ = n2.Body.Close()
	n3Req, _ := http.NewRequest(http.MethodGet, n2.Header.Get("Location"), nil)
	n3Req.Header.Set("Accept", "application/json")
	n3, _ := noRedir.Do(n3Req)
	_ = n3.Body.Close()
	if n3.StatusCode != http.StatusBadRequest {
		t.Fatalf("tampered nonce callback = %d, want 400", n3.StatusCode)
	}
	h.fakeOIDC.SetTamperNonce(false)

	// Auth start rate limit: 10 requests per 60s per IP; 11th returns 429 RATE_LIMITED (AC-005).
	hRL := newAuthHarness(t)
	noRedirRL := hRL.newNoRedirectClient(t, nil)
	for i := range 10 {
		resp, err := noRedirRL.Get(hRL.apiSrv.URL + "/v1/auth/telegram/start")
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusFound {
			t.Fatalf("req %d status = %d", i+1, resp.StatusCode)
		}
	}
	resp11, err := noRedirRL.Get(hRL.apiSrv.URL + "/v1/auth/telegram/start")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp11.Body.Close()
	if resp11.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("11th start request = %d, want 429", resp11.StatusCode)
	}

	// TOTP verify (5 per 5m per session) and recover (5 per 1h per account) rate limits.
	cRL := hRL.newClient(t)
	hRL.clock.Advance(2 * time.Minute)
	hRL.signInWith(t, cRL, "telegram", "Chrome/120", "196.188.10.2")
	_, _ = hRL.doAPI(t, cRL, http.MethodPost, "/v1/auth/totp/enroll", "")
	for i := range 5 {
		resp, _ := hRL.doAPI(t, cRL, http.MethodPost, "/v1/auth/totp/verify", `{"code":"000000"}`)
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("totp verify attempt %d = %d, want 422", i+1, resp.StatusCode)
		}
	}
	resp, _ := hRL.doAPI(t, cRL, http.MethodPost, "/v1/auth/totp/verify", `{"code":"000000"}`)
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("6th totp verify attempt = %d, want 429", resp.StatusCode)
	}
}

func TestAuth_IdentityTombstoneDetection_S02AC5(t *testing.T) {
	t.Parallel()
	h := newAuthHarness(t)

	subject := oidcserver.DefaultTelegramPersona.Subject
	identHMAC := auth.ComputeHMAC(h.tombstoneKey, auth.IdentityHMACValue(domainauth.ProviderTelegram, subject))
	phoneHMAC := auth.ComputeHMAC(h.tombstoneKey, oidcserver.DefaultTelegramPersona.PhoneE164)

	_, err := h.ownerPool.Exec(context.Background(), `
		INSERT INTO identity_tombstones (id, identity_hmac, phone_hmac, active_strikes, was_under_review, expires_at)
		VALUES ($1, $2, $3, 5, true, $4)`,
		id.NewUUID(), identHMAC, phoneHMAC, h.clock.Now().Add(30*24*time.Hour),
	)
	if err != nil {
		t.Fatal(err)
	}

	client := h.newClient(t)
	h.signInWith(t, client, "telegram", "Chrome/120", "196.188.10.2")

	// Sign-in succeeds, and the recreated user inherits account_status = under_review (AC-048 / S02-AC5).
	resp, env := h.doAPI(t, client, http.MethodGet, "/v1/me", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/me = %d %+v", resp.StatusCode, env.Error)
	}
	var me deliveryhttp.User
	_ = json.Unmarshal(env.Data, &me)
	if me.AccountStatus != "under_review" {
		t.Fatalf("AccountStatus = %q, want under_review", me.AccountStatus)
	}

	// The strikes come back active, with their original expiry (S06-AC7), and
	// the new account has a self profile to book with (S06-T02).
	var strikes, attendees int
	if err := h.ownerPool.QueryRow(context.Background(), `
		SELECT (SELECT count(*) FROM strikes WHERE user_id = $1 AND status = 'active' AND carried_over AND expires_at = $2),
		       (SELECT count(*) FROM attendee_profiles WHERE owner_user_id = $1 AND kind = 'self' AND phone_verified)`,
		me.Id, h.clock.Now().Add(30*24*time.Hour)).Scan(&strikes, &attendees); err != nil {
		t.Fatal(err)
	}
	if strikes != 5 || attendees != 1 {
		t.Fatalf("restored strikes = %d, self profiles = %d, want 5 and 1", strikes, attendees)
	}
	_ = url.Values{}
}
