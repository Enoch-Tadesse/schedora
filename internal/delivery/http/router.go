// Package http provides the HTTP router, middleware, and OpenAPI handlers.
package http

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/auth"
	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/metrics"
	"github.com/schedora/schedora/internal/usecase"
)

// Pinger checks one dependency for /readyz.
type Pinger interface {
	Ping(ctx context.Context) error
}

// PingFunc adapts a function to Pinger.
type PingFunc func(ctx context.Context) error

// Ping calls f.
func (f PingFunc) Ping(ctx context.Context) error { return f(ctx) }

// Server implements the generated OpenAPI ServerInterface.
type Server struct {
	logger        *slog.Logger
	postgres      Pinger
	redis         Pinger
	auth          *usecase.AuthService
	providers     *usecase.ProviderService
	availability  *usecase.AvailabilityService
	bookings      *usecase.BookingService
	attachments   *usecase.AttachmentService
	search        *usecase.SearchService
	notifications *usecase.NotificationService
	admin         *usecase.AdminService
	idempotency   *IdempotencyRunner
	limiter       Limiter
	cookieSecure  bool
	webBaseURL    string
}

// ServerDeps are the dependencies of the API handlers.
type ServerDeps struct {
	Logger        *slog.Logger
	Postgres      Pinger
	Redis         Pinger
	Auth          *usecase.AuthService
	Providers     *usecase.ProviderService
	Availability  *usecase.AvailabilityService
	Bookings      *usecase.BookingService
	Attachments   *usecase.AttachmentService
	Search        *usecase.SearchService
	Notifications *usecase.NotificationService
	Admin         *usecase.AdminService
	Idempotency   *IdempotencyRunner
	// Limiter counts what only a handler can attribute; nil means no limit.
	Limiter      Limiter
	CookieSecure bool
	WebBaseURL   string
}

// NewServer constructs an HTTP Server.
func NewServer(d ServerDeps) *Server {
	logger := d.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &Server{
		logger:        logger,
		postgres:      d.Postgres,
		redis:         d.Redis,
		auth:          d.Auth,
		providers:     d.Providers,
		availability:  d.Availability,
		bookings:      d.Bookings,
		attachments:   d.Attachments,
		search:        d.Search,
		notifications: d.Notifications,
		admin:         d.Admin,
		idempotency:   d.Idempotency,
		limiter:       d.Limiter,
		cookieSecure:  d.CookieSecure,
		webBaseURL:    d.WebBaseURL,
	}
}

// GetHealthz handles GET /healthz: the process is up.
func (s *Server) GetHealthz(w http.ResponseWriter, r *http.Request) {
	WriteSuccess(w, r, s.logger, http.StatusOK, HealthData{Status: HealthDataStatusOk})
}

// GetReadyz handles GET /readyz: PostgreSQL and Redis answer within 2 seconds.
func (s *Server) GetReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	for name, p := range map[string]Pinger{"postgres": s.postgres, "redis": s.redis} {
		if p == nil {
			continue
		}
		if err := p.Ping(ctx); err != nil {
			s.logger.WarnContext(r.Context(), "readiness check failed", "dependency", name, "error", err)
			WriteError(w, r, s.logger, errs.New(errs.ServiceUnavailable).Wrap(err))
			return
		}
	}
	data := ReadyData{Status: ReadyDataStatusOk}
	data.Checks.Postgres = ReadyDataChecksPostgresOk
	data.Checks.Redis = ReadyDataChecksRedisOk
	WriteSuccess(w, r, s.logger, http.StatusOK, data)
}

// RouterOptions configure the middleware stack.
type RouterOptions struct {
	// TrustProxy is set when only a reverse proxy can reach the API.
	TrustProxy  bool
	Logger      *slog.Logger
	Metrics     *metrics.App
	CORSOrigins []string
	MinVersion  MinVersionFunc
	CSRFExempt  CSRFExemptFunc
	Limiter     Limiter
	RouteLimits RouteLimits
	JWT         *auth.JWTManager
	Clock       clock.Clock
	TouchActive func(ctx context.Context, userID string)
	// Swagger serves /swagger/* when true.
	Swagger bool
	// Extra registers additional routes on the API router (tests only).
	Extra func(r chi.Router)
}

// NewRouter builds the API router: the middleware stack, the generated
// OpenAPI routes and, optionally, Swagger UI.
func NewRouter(server ServerInterface, o RouterOptions) chi.Router {
	logger := o.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	r := chi.NewRouter()
	if o.TrustProxy {
		r.Use(TrustProxy)
	}
	r.Use(
		WithRequestID,
		AccessLog(logger, o.Metrics),
		Recover(logger),
		SecurityHeaders,
		CORS(o.CORSOrigins),
		bodyLimits(logger),
		Compress,
	)
	if o.MinVersion != nil {
		r.Use(ClientVersion(o.MinVersion, logger))
	}
	r.Use(CSRF(o.CSRFExempt, logger))
	r.NotFound(func(w http.ResponseWriter, req *http.Request) {
		WriteError(w, req, logger, errs.New(errs.NotFound))
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, req *http.Request) {
		WriteError(w, req, logger, errs.New(errs.NotFound))
	})

	// In the order they run: the limiter counts per account or session, so it
	// needs the caller that authentication finds.
	var routeMW []MiddlewareFunc
	if o.JWT != nil {
		routeMW = append(routeMW, MiddlewareFunc(OptionalAuthenticate(o.JWT, o.Clock, o.TouchActive)))
	}
	if o.Limiter != nil && len(o.RouteLimits) > 0 {
		routeMW = append(routeMW, MiddlewareFunc(RateLimit(o.Limiter, o.RouteLimits, logger)))
	}
	// The generated router wraps in list order, which runs the last one first.
	generatedMW := slices.Clone(routeMW)
	slices.Reverse(generatedMW)
	HandlerWithOptions(server, ChiServerOptions{
		BaseRouter:  r,
		Middlewares: generatedMW,
		ErrorHandlerFunc: func(w http.ResponseWriter, req *http.Request, err error) {
			var missing *RequiredHeaderError
			if errors.As(err, &missing) && missing.ParamName == "Idempotency-Key" {
				WriteError(w, req, logger, errs.New(errs.IdempotencyKeyRequired))
				return
			}
			WriteError(w, req, logger, errs.New(errs.ValidationFailed).Wrap(err))
		},
	})
	if o.Swagger {
		mountSwagger(r, logger)
	}
	if o.Extra != nil {
		r.Group(func(g chi.Router) {
			for _, mw := range routeMW {
				g.Use(mw)
			}
			o.Extra(g)
		})
	}
	return r
}
