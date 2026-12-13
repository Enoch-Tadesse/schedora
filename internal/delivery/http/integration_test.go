package http_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	deliveryhttp "github.com/schedora/schedora/internal/delivery/http"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/platform/ratelimit"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/testutil"
)

// S01-AC6: a rate-limited route returns 429 with Retry-After after the
// configured count.
func TestRateLimit_Returns429WithRetryAfterAfterConfiguredCount(t *testing.T) {
	t.Parallel()
	rdb := redis.NewClient(&redis.Options{Addr: testutil.RedisAddr(t)})
	t.Cleanup(func() { _ = rdb.Close() })
	c := clock.NewFixed(time.Date(2027, 1, 15, 6, 0, 0, 0, time.UTC))
	limiter := ratelimit.New(rdb, c, slog.New(slog.DiscardHandler), nil, "test:"+id.NewUUID()+":")

	router := testRouter(deliveryhttp.RouterOptions{
		Limiter: limiter,
		RouteLimits: deliveryhttp.RouteLimits{
			"GET /v1/test/search": {Limit: ratelimit.Limit{Name: "search", Capacity: 3, Window: time.Minute}},
		},
	}, func(r chi.Router) {
		ok := func(w http.ResponseWriter, req *http.Request) {
			deliveryhttp.WriteSuccess(w, req, nil, 200, map[string]string{})
		}
		r.Get("/v1/test/search", ok)
		r.Get("/v1/test/unlimited", ok)
	})
	get := func(path, ip string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = ip + ":40000"
		return serve(router, req)
	}

	for i := range 3 {
		rec := get("/v1/test/search", "203.0.113.5")
		if rec.Code != 200 || rec.Header().Get("X-RateLimit-Limit") != "3" ||
			rec.Header().Get("X-RateLimit-Remaining") != string(rune('2'-i)) {
			t.Fatalf("request %d: %d %v", i+1, rec.Code, rec.Header())
		}
	}
	rec := get("/v1/test/search", "203.0.113.5")
	if rec.Code != 429 || decode(t, rec).Error.Code != "RATE_LIMITED" {
		t.Fatalf("4th request: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") != "20" || rec.Header().Get("X-RateLimit-Remaining") != "0" {
		t.Errorf("429 headers: %v", rec.Header())
	}
	if rec := get("/v1/test/search", "203.0.113.6"); rec.Code != 200 {
		t.Errorf("other IP limited: %d", rec.Code)
	}
	if rec := get("/v1/test/unlimited", "203.0.113.5"); rec.Code != 200 || rec.Header().Get("X-RateLimit-Limit") != "" {
		t.Errorf("unconfigured route limited: %d %v", rec.Code, rec.Header())
	}
}

func TestIdempotencyRunner_OverHTTP(t *testing.T) {
	t.Parallel()
	tdb := testutil.NewTestDB(t)
	db := repository.NewDB(tdb.PoolAs(t, "schedora_app"), clock.System{}, nil)
	runner := deliveryhttp.NewIdempotencyRunner(repository.NewIdempotencyStore(db), nil)
	runs := 0
	router := testRouter(deliveryhttp.RouterOptions{}, func(r chi.Router) {
		r.Post("/v1/test/bookings/{booking_id}/cancel", func(w http.ResponseWriter, req *http.Request) {
			scope := repository.Scope{Kind: repository.ScopeCustomer, UserID: "usr_a"}
			runner.Serve(w, req, "usr_a", scope, func(ctx context.Context, tx pgx.Tx, body []byte) (int, any, error) {
				runs++
				if strings.Contains(string(body), `"stale"`) {
					return 0, nil, errs.New(errs.BookingChanged).WithDetails(map[string]any{"current": map[string]int{"version": 4}})
				}
				return 200, map[string]any{"id": chi.URLParam(req, "booking_id"), "status": "cancelled"}, nil
			})
		})
	})
	post := func(path, key, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("X-Schedora-Client", "web")
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		return serve(router, req)
	}

	if rec := post("/v1/test/bookings/bkg_a/cancel", "", `{}`); rec.Code != 400 || decode(t, rec).Error.Code != "IDEMPOTENCY_KEY_REQUIRED" {
		t.Errorf("missing key: %d %s", rec.Code, rec.Body.String())
	}

	first := post("/v1/test/bookings/bkg_a/cancel", "key-aaaa-0001", `{"expected_version":3}`)
	again := post("/v1/test/bookings/bkg_a/cancel", "key-aaaa-0001", `{"expected_version":3}`)
	if first.Code != 200 || again.Code != 200 || first.Body.String() != again.Body.String() {
		t.Fatalf("replay: %d %s / %d %s", first.Code, first.Body.String(), again.Code, again.Body.String())
	}
	if again.Header().Get("Idempotent-Replayed") != "true" || first.Header().Get("Idempotent-Replayed") != "" {
		t.Errorf("replay header: first %q again %q", first.Header().Get("Idempotent-Replayed"), again.Header().Get("Idempotent-Replayed"))
	}
	if rec := post("/v1/test/bookings/bkg_b/cancel", "key-aaaa-0001", `{"expected_version":3}`); rec.Code != 422 ||
		decode(t, rec).Error.Code != "IDEMPOTENCY_KEY_REUSED" {
		t.Errorf("same key on another booking: %d %s", rec.Code, rec.Body.String())
	}

	c1 := post("/v1/test/bookings/bkg_c/cancel", "key-aaaa-0002", `{"stale":true}`)
	c2 := post("/v1/test/bookings/bkg_c/cancel", "key-aaaa-0002", `{"stale":true}`)
	if c1.Code != 409 || c2.Code != 409 || decode(t, c2).Error.Code != "BOOKING_CHANGED" {
		t.Errorf("stored 409: %d %s / %d %s", c1.Code, c1.Body.String(), c2.Code, c2.Body.String())
	}
	if runs != 2 {
		t.Errorf("handler runs = %d, want 2", runs)
	}
}
