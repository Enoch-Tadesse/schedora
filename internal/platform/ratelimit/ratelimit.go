// Package ratelimit implements token-bucket rate limits in Redis, with the
// Redis-down behavior of plan decision OD-05: limits that name a local
// fallback switch to per-process counters, every other limit fails open.
package ratelimit

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/metrics"
)

// RedisTimeout bounds each Redis call, so an outage costs little latency
// before the fallback applies.
const RedisTimeout = 200 * time.Millisecond

// Limit is a bucket of Capacity requests refilled evenly over Window.
type Limit struct {
	Name     string
	Capacity int
	Window   time.Duration
	// LocalFallback, when set, is enforced in process while Redis is down.
	// When nil the limit fails open while Redis is down.
	LocalFallback *Limit
}

// Decision is the outcome of one request against a limit.
type Decision struct {
	Allowed    bool
	Limit      int
	Remaining  int
	RetryAfter time.Duration // zero when allowed
	// Enforced is false when Redis was down and the limit failed open.
	Enforced bool
}

// Limiter checks limits. It is safe for concurrent use.
type Limiter struct {
	redis   redis.UniversalClient
	clock   clock.Clock
	logger  *slog.Logger
	metrics *metrics.App
	prefix  string

	mu    sync.Mutex
	local map[string]*bucket
}

// New returns a limiter. Keys are stored under prefix in Redis.
func New(rdb redis.UniversalClient, c clock.Clock, logger *slog.Logger, m *metrics.App, prefix string) *Limiter {
	return &Limiter{redis: rdb, clock: c, logger: logger, metrics: metrics.OrNoop(m), prefix: prefix, local: map[string]*bucket{}}
}

// tokenBucket keeps tokens (float) and the last refill time (ms) in a hash.
// It takes the time from the caller so tests can drive it with a fixed clock.
var tokenBucket = redis.NewScript(`
local capacity = tonumber(ARGV[1])
local window_ms = tonumber(ARGV[2])
local now = tonumber(ARGV[3])
local rate = capacity / window_ms
local data = redis.call('HMGET', KEYS[1], 't', 'ts')
local tokens = tonumber(data[1])
local ts = tonumber(data[2])
if tokens == nil or ts == nil then
  tokens = capacity
  ts = now
end
if now > ts then
  tokens = math.min(capacity, tokens + (now - ts) * rate)
  ts = now
end
local allowed = 0
local retry_ms = 0
if tokens >= 1 then
  tokens = tokens - 1
  allowed = 1
else
  retry_ms = math.ceil((1 - tokens) / rate)
end
redis.call('HSET', KEYS[1], 't', tostring(tokens), 'ts', tostring(ts))
redis.call('PEXPIRE', KEYS[1], window_ms * 2)
return {allowed, math.floor(tokens), retry_ms}
`)

// Allow takes one token for subject (an IP, account or session ID) from limit.
func (l *Limiter) Allow(ctx context.Context, limit Limit, subject string) (Decision, error) {
	if limit.Capacity < 1 || limit.Window <= 0 {
		return Decision{}, fmt.Errorf("ratelimit: invalid limit %q", limit.Name)
	}
	key := l.prefix + limit.Name + ":" + subject
	nowMS := l.clock.Now().UnixMilli()
	rctx, cancel := context.WithTimeout(ctx, RedisTimeout)
	res, err := tokenBucket.Run(rctx, l.redis, []string{key},
		limit.Capacity, limit.Window.Milliseconds(), nowMS).Int64Slice()
	cancel()
	if err == nil && len(res) == 3 {
		return Decision{
			Allowed:    res[0] == 1,
			Limit:      limit.Capacity,
			Remaining:  int(res[1]),
			RetryAfter: time.Duration(res[2]) * time.Millisecond,
			Enforced:   true,
		}, nil
	}
	if err == nil {
		err = fmt.Errorf("ratelimit: unexpected script result %v", res)
	}
	if ctx.Err() != nil {
		return Decision{}, fmt.Errorf("ratelimit: %w", ctx.Err())
	}

	if limit.LocalFallback != nil {
		l.metrics.RedisFallback.Inc(limit.Name, "local")
		l.logger.WarnContext(ctx, "rate limiter using local fallback, redis unavailable",
			"limit", limit.Name, "error", err)
		return l.allowLocal(*limit.LocalFallback, subject, nowMS), nil
	}
	l.metrics.RedisFallback.Inc(limit.Name, "fail_open")
	l.logger.WarnContext(ctx, "rate limiter failing open, redis unavailable",
		"limit", limit.Name, "error", err)
	return Decision{Allowed: true, Limit: limit.Capacity, Remaining: limit.Capacity}, nil
}

// giveBack returns one token to a bucket that still exists, up to its capacity.
var giveBack = redis.NewScript(`
local tokens = tonumber(redis.call('HGET', KEYS[1], 't'))
if tokens ~= nil then
  redis.call('HSET', KEYS[1], 't', tostring(math.min(tonumber(ARGV[1]), tokens + 1)))
end
return 0
`)

// GiveBack undoes one Allow, for limits that count only what succeeded. While
// Redis is down there is nothing to undo.
func (l *Limiter) GiveBack(ctx context.Context, limit Limit, subject string) {
	ctx, cancel := context.WithTimeout(ctx, RedisTimeout)
	defer cancel()
	if err := giveBack.Run(ctx, l.redis, []string{l.prefix + limit.Name + ":" + subject}, limit.Capacity).Err(); err != nil {
		l.logger.WarnContext(ctx, "rate limit not given back", "limit", limit.Name, "error", err)
	}
}

type bucket struct {
	tokens float64
	ts     int64
}

func (l *Limiter) allowLocal(limit Limit, subject string, nowMS int64) Decision {
	key := limit.Name + ":" + subject
	rate := float64(limit.Capacity) / float64(limit.Window.Milliseconds())

	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.local[key]
	if !ok {
		b = &bucket{tokens: float64(limit.Capacity), ts: nowMS}
		l.local[key] = b
		l.evictLocked(nowMS, limit.Window)
	}
	if nowMS > b.ts {
		b.tokens = math.Min(float64(limit.Capacity), b.tokens+float64(nowMS-b.ts)*rate)
		b.ts = nowMS
	}
	d := Decision{Limit: limit.Capacity, Enforced: true}
	if b.tokens >= 1 {
		b.tokens--
		d.Allowed = true
	} else {
		d.RetryAfter = time.Duration(math.Ceil((1-b.tokens)/rate)) * time.Millisecond
	}
	d.Remaining = int(math.Floor(b.tokens))
	return d
}

// evictLocked drops idle local buckets so memory stays bounded during an outage.
func (l *Limiter) evictLocked(nowMS int64, window time.Duration) {
	if len(l.local) < 10000 {
		return
	}
	for k, b := range l.local {
		if nowMS-b.ts > 2*window.Milliseconds() {
			delete(l.local, k)
		}
	}
}
