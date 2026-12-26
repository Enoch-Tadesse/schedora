package ratelimit_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/platform/metrics"
	"github.com/schedora/schedora/internal/platform/ratelimit"
	"github.com/schedora/schedora/internal/testutil"
)

var start = time.Date(2027, 1, 15, 6, 0, 0, 0, time.UTC)

// availability is the TSP §6.3 availability limit with its OD-05 fallback.
var availability = ratelimit.Limit{
	Name: "availability", Capacity: 120, Window: time.Minute,
	LocalFallback: &ratelimit.Limit{Name: "availability", Capacity: 10, Window: time.Minute},
}

var search = ratelimit.Limit{Name: "search", Capacity: 60, Window: time.Minute}

func newLimiter(t *testing.T, rdb redis.UniversalClient, c clock.Clock, m *metrics.App) *ratelimit.Limiter {
	t.Helper()
	return ratelimit.New(rdb, c, slog.New(slog.DiscardHandler), m, "test:"+id.NewUUID()+":")
}

func TestLimiter_AllowsCapacityThenDeniesWithRetryAfter(t *testing.T) {
	t.Parallel()
	rdb := redis.NewClient(&redis.Options{Addr: testutil.RedisAddr(t)})
	t.Cleanup(func() { _ = rdb.Close() })
	c := clock.NewFixed(start)
	l := newLimiter(t, rdb, c, nil)
	limit := ratelimit.Limit{Name: "walk_in", Capacity: 3, Window: 60 * time.Second}
	ctx := context.Background()

	for i := range 3 {
		d, err := l.Allow(ctx, limit, "prv_a")
		if err != nil {
			t.Fatal(err)
		}
		if !d.Allowed || d.Remaining != 2-i || d.Limit != 3 || !d.Enforced {
			t.Fatalf("request %d: %+v", i+1, d)
		}
	}
	d, err := l.Allow(ctx, limit, "prv_a")
	if err != nil {
		t.Fatal(err)
	}
	if d.Allowed || d.RetryAfter != 20*time.Second {
		t.Fatalf("4th request: %+v, want denied with RetryAfter 20s (one token per 20s)", d)
	}
	other, err := l.Allow(ctx, limit, "prv_b")
	if err != nil || !other.Allowed {
		t.Fatalf("other subject should have its own bucket: %+v %v", other, err)
	}

	c.Advance(20 * time.Second)
	if d, err := l.Allow(ctx, limit, "prv_a"); err != nil || !d.Allowed {
		t.Fatalf("after refill: %+v %v", d, err)
	}
	if d, err := l.Allow(ctx, limit, "prv_a"); err != nil || d.Allowed {
		t.Fatalf("refill should add exactly one token: %+v %v", d, err)
	}
}

func TestLimiter_GiveBackReturnsOneTokenAndNeverMoreThanTheCapacity(t *testing.T) {
	t.Parallel()
	rdb := redis.NewClient(&redis.Options{Addr: testutil.RedisAddr(t)})
	t.Cleanup(func() { _ = rdb.Close() })
	l := newLimiter(t, rdb, clock.NewFixed(start), nil)
	limit := ratelimit.Limit{Name: "create", Capacity: 1, Window: time.Hour}
	ctx := context.Background()
	allowed := func() bool {
		t.Helper()
		d, err := l.Allow(ctx, limit, "usr_a")
		if err != nil {
			t.Fatal(err)
		}
		return d.Allowed
	}

	l.GiveBack(ctx, limit, "usr_a") // nothing was taken yet
	if !allowed() || allowed() {
		t.Fatal("want exactly one request")
	}
	l.GiveBack(ctx, limit, "usr_a")
	l.GiveBack(ctx, limit, "usr_a")
	if !allowed() || allowed() {
		t.Fatal("want exactly one request after giving back twice")
	}
}

// OD-05 default: with Redis down, availability falls back to 10 per minute
// per IP in process; every other limit fails open with a warning.
func TestLimiter_RedisDownFollowsOD05(t *testing.T) {
	t.Parallel()
	rdb := redis.NewClient(&redis.Options{
		Addr: "127.0.0.1:1", DialTimeout: 100 * time.Millisecond, DialerRetries: 1, MaxRetries: -1,
	})
	t.Cleanup(func() { _ = rdb.Close() })
	m := metrics.NewApp()
	l := newLimiter(t, rdb, clock.NewFixed(start), m)
	ctx := context.Background()

	for i := range 10 {
		d, err := l.Allow(ctx, availability, "203.0.113.9")
		if err != nil || !d.Allowed {
			t.Fatalf("availability request %d: %+v %v", i+1, d, err)
		}
	}
	d, err := l.Allow(ctx, availability, "203.0.113.9")
	if err != nil {
		t.Fatal(err)
	}
	if d.Allowed || d.Limit != 10 || d.RetryAfter != 6*time.Second {
		t.Fatalf("11th availability request: %+v, want denied by the 10/min local fallback", d)
	}

	for i := range 100 {
		d, err := l.Allow(ctx, search, "203.0.113.9")
		if err != nil || !d.Allowed || d.Enforced {
			t.Fatalf("search request %d should fail open: %+v %v", i+1, d, err)
		}
	}
	if got := m.RedisFallback.Value("availability", "local"); got != 11 {
		t.Errorf("local fallback count = %v, want 11", got)
	}
	if got := m.RedisFallback.Value("search", "fail_open"); got != 100 {
		t.Errorf("fail-open count = %v, want 100", got)
	}
}
