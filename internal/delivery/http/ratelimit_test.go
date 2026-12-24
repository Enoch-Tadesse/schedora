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
