package http_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	deliveryhttp "github.com/schedora/schedora/internal/delivery/http"
	"github.com/schedora/schedora/internal/platform/auth"
	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/ratelimit"
)

// subjectLimiter records what each limit was counted per and refuses the request.
type subjectLimiter struct{ subjects []string }

func (l *subjectLimiter) Allow(_ context.Context, limit ratelimit.Limit, subject string) (ratelimit.Decision, error) {
	l.subjects = append(l.subjects, limit.Name+" "+subject)
	return ratelimit.Decision{Limit: limit.Capacity, RetryAfter: time.Second, Enforced: true}, nil
}

func (l *subjectLimiter) GiveBack(context.Context, ratelimit.Limit, string) {}

// Customers often share one address (carrier NAT), so account and session
// limits must not fall back to it.
func TestRateLimit_CountsSignedInCallersPerAccountOrSession(t *testing.T) {
	t.Parallel()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	jwt, err := auth.NewJWTManager(priv)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	token, err := jwt.SignAccess("usr_1", "session-1", "customer", nil, now)
	if err != nil {
		t.Fatal(err)
	}
	limits := deliveryhttp.AuthRateLimits()
	for route, limit := range deliveryhttp.BookingRateLimits() {
		limits[route] = limit
	}
	limits["GET /v1/test/extra"] = limits["POST /v1/bookings"]

	tests := []struct {
		name, method, path string
		signedIn           bool
		want               string
	}{
		{"booking per account", http.MethodPost, "/v1/bookings", true, "booking_write usr_1"},
		{"totp verify per session", http.MethodPost, "/v1/auth/totp/verify", true, "totp_verify session-1"},
		{"totp recover per account", http.MethodPost, "/v1/auth/totp/recover", true, "totp_recover usr_1"},
		{"route outside the contract per account", http.MethodGet, "/v1/test/extra", true, "booking_write usr_1"},
		{"public page per address", http.MethodGet, "/v1/public/providers/bole", true, "public_provider 192.0.2.1"},
		{"anonymous booking per address", http.MethodPost, "/v1/bookings", false, "booking_write 192.0.2.1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			limiter := &subjectLimiter{}
			router := deliveryhttp.NewRouter(deliveryhttp.NewServer(deliveryhttp.ServerDeps{}), deliveryhttp.RouterOptions{
				Logger: slog.New(slog.DiscardHandler), JWT: jwt, Clock: clock.NewFixed(now), Limiter: limiter, RouteLimits: limits,
				Extra: func(r chi.Router) {
					r.Get("/v1/test/extra", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
				},
			})
			req := httptest.NewRequest(tt.method, tt.path, strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Schedora-Client", "web")
			req.Header.Set("Idempotency-Key", "key-1")
			if tt.signedIn {
				req.AddCookie(&http.Cookie{Name: "sch_at", Value: token})
			}
			if rec := serve(router, req); rec.Code != http.StatusTooManyRequests {
				t.Fatalf("status = %d, want 429: %s", rec.Code, rec.Body)
			}
			if len(limiter.subjects) != 1 || limiter.subjects[0] != tt.want {
				t.Fatalf("counted per %q, want %q", limiter.subjects, tt.want)
			}
		})
	}
}

// The table of TSP §6.3, for the routes that exist. Walk-ins (120 a minute per
// business) and notification answers (30 a minute per account) are counted in
// their handlers and have tests of their own.
func TestDefaultRouteLimits_MatchTheSpecTableAndRealRoutes(t *testing.T) {
	t.Parallel()
	const day = 24 * time.Hour
	type row struct {
		capacity int
		window   time.Duration
		perIP    bool
	}
	groups := []struct {
		row
		routes []string
	}{
		{row{10, time.Minute, true}, []string{"GET /v1/auth/{idp}/start", "GET /v1/auth/{idp}/callback", "POST /v1/auth/demo"}},
		{row{10, time.Minute, true}, []string{"GET /v1/auth/{idp}/start", "POST /v1/auth/demo"}},
		{row{5, 5 * time.Minute, false}, []string{"POST /v1/auth/totp/verify"}},
		{row{5, time.Hour, false}, []string{"POST /v1/auth/totp/recover"}},
		{row{30, time.Minute, false}, []string{
			"POST /v1/bookings", "POST /v1/bookings/{booking_id}/cancel", "POST /v1/bookings/{booking_id}/reschedule",
			"GET /v1/manage/{token}", "GET /v1/manage/{token}/availability", "GET /v1/manage/{token}/cancellation-preview",
			"POST /v1/manage/{token}/cancel", "POST /v1/manage/{token}/reschedule",
		}},
		{row{120, time.Minute, false}, []string{
			"GET /v1/bookings/{booking_id}/availability",
			"GET /v1/admin/queues", "GET /v1/admin/provider-applications", "GET /v1/admin/provider-applications/{application_id}",
			"POST /v1/admin/provider-applications/{application_id}/decision", "GET /v1/admin/providers/{provider_id}",
			"PATCH /v1/admin/providers/{provider_id}", "GET /v1/admin/cases", "GET /v1/admin/cases/{case_type}/{case_id}",
			"POST /v1/admin/disputes/{dispute_id}/resolve", "POST /v1/admin/provider-failure-reports/{report_id}/resolve",
		}},
		{row{120, time.Minute, true}, []string{
			"GET /v1/providers/{provider_id}/availability", "GET /v1/public/providers/{slug}", "GET /v1/public/providers/{slug}/reviews",
			"POST /v1/notification-actions/{token}",
		}},
		{row{60, time.Minute, true}, []string{"GET /v1/search/providers", "GET /qr/{file}"}},
		{row{600, time.Minute, true}, []string{"GET /media/{attachment_id}"}},
		{row{300, time.Minute, true}, []string{"POST /v1/push-receipts"}},
		{row{20, time.Hour, false}, []string{"POST /v1/attachments", "POST /v1/attendee-claims"}},
		{row{3, day, false}, []string{"POST /v1/providers"}},
		{row{10, day, false}, []string{"POST /v1/providers/{provider_id}/member-invites"}},
		{row{5, day, false}, []string{"POST /v1/bookings/{booking_id}/disputes", "POST /v1/bookings/{booking_id}/provider-failure-reports"}},
	}
	want := map[string]row{}
	for _, g := range groups {
		for _, route := range g.routes {
			want[route] = g.row
		}
	}

	exists := map[string]bool{}
	router := deliveryhttp.NewRouter(deliveryhttp.NewServer(deliveryhttp.ServerDeps{}), deliveryhttp.RouterOptions{})
	if err := chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		exists[method+" "+route] = true
		if strings.HasPrefix(route, "/v1/admin/") {
			if _, ok := want[method+" "+route]; !ok {
				t.Errorf("%s %s has no limit", method, route)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got := deliveryhttp.DefaultRouteLimits(10)
	for route, limit := range got {
		w, ok := want[route]
		if !ok || !exists[route] {
			t.Errorf("%s: in the table %v, a real route %v", route, ok, exists[route])
		}
		if (row{limit.Limit.Capacity, limit.Limit.Window, limit.Subject == nil}) != w {
			t.Errorf("%s = %+v, want %+v", route, limit.Limit, w)
		}
	}
	for route := range want {
		if _, ok := got[route]; !ok {
			t.Errorf("%s has no limit", route)
		}
	}
}

// countingLimiter allows everything and keeps the balance.
type countingLimiter struct{ taken int }

func (l *countingLimiter) Allow(_ context.Context, limit ratelimit.Limit, _ string) (ratelimit.Decision, error) {
	l.taken++
	return ratelimit.Decision{Allowed: true, Limit: limit.Capacity}, nil
}

func (l *countingLimiter) GiveBack(context.Context, ratelimit.Limit, string) { l.taken-- }

func TestRateLimit_SuccessOnlyIgnoresRefusedRequests(t *testing.T) {
	t.Parallel()
	for status, want := range map[int]int{http.StatusCreated: 1, http.StatusBadRequest: 0, http.StatusConflict: 0, http.StatusInternalServerError: 0} {
		limiter := &countingLimiter{}
		limit := deliveryhttp.DefaultRouteLimits(10)["POST /v1/providers"]
		limit.Subject = nil
		r := chi.NewRouter()
		r.With(deliveryhttp.RateLimit(limiter, deliveryhttp.RouteLimits{"POST /v1/providers": limit}, slog.New(slog.DiscardHandler))).
			Post("/v1/providers", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/v1/providers", nil))
		if limiter.taken != want {
			t.Errorf("status %d counted %d times, want %d", status, limiter.taken, want)
		}
	}
}

func TestTrustProxy_CountsTheAddressTheProxySaw(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name    string
		trusted bool
		header  []string
		want    string
	}{
		{"behind the proxy", true, []string{"203.0.113.7"}, "203.0.113.7"},
		{"a visitor adds entries of their own", true, []string{"10.0.0.1, 198.51.100.4, 203.0.113.7"}, "203.0.113.7"},
		{"a visitor adds a header of their own", true, []string{"10.0.0.1", "203.0.113.7"}, "203.0.113.7"},
		{"IPv6", true, []string{"2001:db8::7"}, "2001:db8::7"},
		{"not an address", true, []string{"unknown"}, "192.0.2.1"},
		{"no proxy", false, []string{"203.0.113.7"}, "192.0.2.1"},
	} {
		limiter := &subjectLimiter{}
		router := deliveryhttp.NewRouter(deliveryhttp.NewServer(deliveryhttp.ServerDeps{}), deliveryhttp.RouterOptions{
			TrustProxy: tt.trusted, Limiter: limiter, RouteLimits: deliveryhttp.DefaultRouteLimits(10),
		})
		req := httptest.NewRequest(http.MethodGet, "/v1/public/providers/bole", nil)
		req.Header["X-Forwarded-For"] = tt.header
		router.ServeHTTP(httptest.NewRecorder(), req)
		if want := "public_provider " + tt.want; len(limiter.subjects) != 1 || limiter.subjects[0] != want {
			t.Errorf("%s: counted %v, want %s", tt.name, limiter.subjects, want)
		}
	}
}
