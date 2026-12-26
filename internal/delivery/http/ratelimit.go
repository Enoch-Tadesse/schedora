package http

import (
	"context"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/ratelimit"
)

// Limiter is implemented by *ratelimit.Limiter.
type Limiter interface {
	Allow(ctx context.Context, limit ratelimit.Limit, subject string) (ratelimit.Decision, error)
	GiveBack(ctx context.Context, limit ratelimit.Limit, subject string)
}

// SubjectFunc picks what a limit counts per: IP, account, session or provider.
type SubjectFunc func(r *http.Request) string

// RouteLimit attaches a limit to one route ("METHOD /pattern").
type RouteLimit struct {
	Limit   ratelimit.Limit
	Subject SubjectFunc
	// SuccessOnly gives the request back when it was refused, for small daily
	// limits that a few typing mistakes would otherwise use up.
	SuccessOnly bool
}

// RouteLimits maps "METHOD /route/pattern" to its limit, configured per route.
type RouteLimits map[string]RouteLimit

// DefaultRouteLimits is every per-route limit of TSP §6.3. Walk-ins and
// notification answers are counted in their handlers, which know the business
// and the account.
func DefaultRouteLimits(signinPerMinute int) RouteLimits {
	return AuthRateLimitsWithSignin(signinPerMinute).
		Merge(AvailabilityRateLimits()).
		Merge(BookingRateLimits()).
		Merge(CaseRateLimits()).
		Merge(SearchRateLimits()).
		Merge(NotificationRateLimits()).
		Merge(ProviderRateLimits()).
		Merge(AdminRateLimits())
}

// TrustProxy takes the visitor's address from the last entry of
// X-Forwarded-For, the one the reverse proxy wrote. Earlier entries come from
// the visitor and can say anything. Use it only when nothing but the proxy can
// reach the API.
func TrustProxy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if values := r.Header.Values("X-Forwarded-For"); len(values) > 0 {
			hops := strings.Split(values[len(values)-1], ",")
			if ip, err := netip.ParseAddr(strings.TrimSpace(hops[len(hops)-1])); err == nil {
				r.RemoteAddr = netip.AddrPortFrom(ip, 0).String()
			}
		}
		next.ServeHTTP(w, r)
	})
}

// ClientIP counts per remote address, which is the visitor's own behind a
// proxy with TrustProxy.
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// RateLimit enforces the limit configured for the matched route. It must run
// after routing (as a route middleware) so the chi route pattern is known.
// Allowed responses carry X-RateLimit-Limit and X-RateLimit-Remaining; a 429
// also carries Retry-After in whole seconds.
func RateLimit(limiter Limiter, limits RouteLimits, logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rl, ok := limits[r.Method+" "+chi.RouteContext(r.Context()).RoutePattern()]
			if !ok {
				next.ServeHTTP(w, r)
				return
			}
			subject := ClientIP(r)
			if rl.Subject != nil {
				subject = rl.Subject(r)
			}
			if !allow(w, r, limiter, rl.Limit, subject, logger) {
				return
			}
			if !rl.SuccessOnly {
				next.ServeHTTP(w, r)
				return
			}
			rec := &statusRecorder{ResponseWriter: w}
			next.ServeHTTP(rec, r)
			if rec.status >= http.StatusBadRequest {
				limiter.GiveBack(context.WithoutCancel(r.Context()), rl.Limit, subject)
			}
		})
	}
}

// allow counts one request against limit and answers it when it is refused.
func allow(w http.ResponseWriter, r *http.Request, limiter Limiter, limit ratelimit.Limit, subject string, logger *slog.Logger) bool {
	d, err := limiter.Allow(r.Context(), limit, subject)
	if err != nil {
		WriteError(w, r, logger, errs.New(errs.ServiceUnavailable).Wrap(err))
		return false
	}
	if d.Enforced {
		w.Header().Set("X-RateLimit-Limit", strconv.Itoa(d.Limit))
		w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(max(d.Remaining, 0)))
	}
	if !d.Allowed {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds(d.RetryAfter)))
		WriteError(w, r, logger, errs.New(errs.RateLimited))
		return false
	}
	return true
}

func retryAfterSeconds(d time.Duration) int {
	return max(1, int(math.Ceil(d.Seconds())))
}
