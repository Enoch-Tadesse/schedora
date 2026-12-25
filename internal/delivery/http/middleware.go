package http

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/platform/metrics"
	"github.com/schedora/schedora/internal/platform/redact"
	"github.com/schedora/schedora/internal/usecase"
)

// Request limits (TSP §4.1).
const (
	MaxBodyBytes      = 64 << 10
	MaxUploadBytes    = usecase.MaxAttachmentBytes + 64<<10 // a file and its form
	compressThreshold = 1024
)

type ctxKey int

const requestIDKey ctxKey = iota

var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// RequestIDFrom returns the request ID stored by WithRequestID.
func RequestIDFrom(ctx context.Context) string {
	v, _ := ctx.Value(requestIDKey).(string)
	return v
}

// WithRequestID keeps a valid X-Request-ID or generates a UUID, stores it in the
// context and returns it on the response.
func WithRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rid := r.Header.Get("X-Request-ID")
		if !requestIDPattern.MatchString(rid) {
			rid = id.NewUUID()
		}
		w.Header().Set("X-Request-ID", rid)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey, rid)))
	})
}

// Recover turns a panic into 500 with "internal server error" and no details.
func Recover(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				rec := recover()
				if rec == nil {
					return
				}
				if rec == http.ErrAbortHandler { //nolint:errorlint // sentinel compared as panic value
					panic(rec)
				}
				logger.ErrorContext(r.Context(), "panic in handler",
					"panic", fmt.Sprint(rec), "stack", string(debug.Stack()),
					"request_id", RequestIDFrom(r.Context()))
				status, body := RenderError(errs.New(errs.InternalError))
				WriteJSON(w, status, body)
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// statusRecorder captures the status and size written by later handlers.
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	n, err := s.ResponseWriter.Write(b)
	s.bytes += n
	return n, err
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// apiPolicy lets a response do nothing if a browser opens it as a page.
const apiPolicy = "default-src 'none'; base-uri 'none'; frame-ancestors 'none'"

// SecurityHeaders sets the headers of TSP §6.4. The app shell is a page of its
// own, and its server sends the policy in web/security-headers.conf.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", apiPolicy)
		h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), payment=()")
		next.ServeHTTP(w, r)
	})
}

// AccessLog writes one redacted line per request and records its duration.
// It never logs headers, cookies, bodies or query values; token-like path
// segments are replaced and phone numbers are masked.
func AccessLog(logger *slog.Logger, m *metrics.App) func(http.Handler) http.Handler {
	m = metrics.OrNoop(m)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w}
			next.ServeHTTP(rec, r)
			if rec.status == 0 {
				rec.status = http.StatusOK
			}
			elapsed := time.Since(start)
			route := chi.RouteContext(r.Context()).RoutePattern()
			if route == "" {
				route = "unmatched"
			}
			m.HTTPRequestDuration.Observe(elapsed.Seconds(), r.Method, route, strconv.Itoa(rec.status))

			attrs := []any{
				"method", r.Method,
				"route", route,
				"path", redact.Path(r.URL.Path),
				"status", rec.status,
				"bytes", rec.bytes,
				"duration_ms", elapsed.Milliseconds(),
				"request_id", RequestIDFrom(r.Context()),
			}
			if keys := queryKeys(r); keys != "" {
				attrs = append(attrs, "query_keys", keys)
			}
			level := slog.LevelInfo
			if rec.status >= 500 {
				level = slog.LevelError
			}
			logger.Log(r.Context(), level, "http request", attrs...)
		})
	}
}

func queryKeys(r *http.Request) string {
	q := r.URL.Query()
	if len(q) == 0 {
		return ""
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return strings.Join(keys, ",")
}

// CORS allows the configured origins with credentials (TSP §6.4). Preflights
// are answered here; other origins get no CORS headers.
func CORS(origins []string) func(http.Handler) http.Handler {
	allowed := make(map[string]bool, len(origins))
	for _, o := range origins {
		allowed[o] = true
	}
	const (
		allowHeaders  = "Content-Type, Idempotency-Key, X-App-Version, X-Request-ID, X-Schedora-Client"
		exposeHeaders = "X-Request-ID, X-RateLimit-Limit, X-RateLimit-Remaining, Retry-After"
		allowMethods  = "GET, POST, PUT, PATCH, DELETE"
	)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if origin == "" {
				next.ServeHTTP(w, r)
				return
			}
			h := w.Header()
			h.Add("Vary", "Origin")
			ok := allowed[origin]
			if ok {
				h.Set("Access-Control-Allow-Origin", origin)
				h.Set("Access-Control-Allow-Credentials", "true")
				h.Set("Access-Control-Expose-Headers", exposeHeaders)
			}
			if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
				if ok {
					h.Set("Access-Control-Allow-Methods", allowMethods)
					h.Set("Access-Control-Allow-Headers", allowHeaders)
					h.Set("Access-Control-Max-Age", "600")
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// BodyLimit rejects bodies above limit with 413 PAYLOAD_TOO_LARGE. Bodies
// without Content-Length are capped while being read.
func BodyLimit(limit int64, logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.ContentLength > limit {
				WriteError(w, r, logger, errs.New(errs.PayloadTooLarge))
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
			next.ServeHTTP(w, r)
		})
	}
}

// bodyLimits gives file uploads room for the largest file and everything else
// MaxBodyBytes.
func bodyLimits(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		small, large := BodyLimit(MaxBodyBytes, logger)(next), BodyLimit(MaxUploadBytes, logger)(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && r.URL.Path == attachmentsPath {
				large.ServeHTTP(w, r)
				return
			}
			small.ServeHTTP(w, r)
		})
	}
}

// IsBodyTooLarge reports whether err came from reading past BodyLimit.
func IsBodyTooLarge(err error) bool {
	var mbe *http.MaxBytesError
	return errors.As(err, &mbe)
}

// Compress gzips responses larger than 1 KB when the client accepts gzip.
// Brotli is not offered: it would need a third-party package.
func Compress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead || !acceptsGzip(r.Header.Get("Accept-Encoding")) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Add("Vary", "Accept-Encoding")
		gw := &gzipWriter{ResponseWriter: w}
		defer gw.finish()
		next.ServeHTTP(gw, r)
	})
}

func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") && strings.TrimSpace(name) != "*" {
			continue
		}
		if q, ok := strings.CutPrefix(strings.TrimSpace(params), "q="); ok {
			if f, err := strconv.ParseFloat(q, 64); err == nil && f == 0 {
				return false
			}
		}
		return true
	}
	return false
}

// gzipWriter buffers the first 1 KB to decide whether compression pays off.
type gzipWriter struct {
	http.ResponseWriter
	status  int
	buf     []byte
	decided bool
	gz      *gzip.Writer
}

func (g *gzipWriter) WriteHeader(code int) {
	if g.status == 0 {
		g.status = code
	}
}

func (g *gzipWriter) Write(b []byte) (int, error) {
	if g.status == 0 {
		g.status = http.StatusOK
	}
	if g.decided {
		if g.gz != nil {
			return g.gz.Write(b)
		}
		return g.ResponseWriter.Write(b)
	}
	g.buf = append(g.buf, b...)
	if len(g.buf) > compressThreshold {
		if err := g.start(true); err != nil {
			return 0, err
		}
	}
	return len(b), nil
}

func (g *gzipWriter) start(compress bool) error {
	g.decided = true
	h := g.Header()
	if compress && h.Get("Content-Encoding") == "" && bodyAllowed(g.status) {
		h.Del("Content-Length")
		h.Set("Content-Encoding", "gzip")
		g.ResponseWriter.WriteHeader(g.status)
		g.gz = gzip.NewWriter(g.ResponseWriter)
		_, err := g.gz.Write(g.buf)
		g.buf = nil
		return err
	}
	g.ResponseWriter.WriteHeader(g.status)
	_, err := g.ResponseWriter.Write(g.buf) // #nosec G705 -- passes through the handler's own response
	g.buf = nil
	return err
}

func (g *gzipWriter) finish() {
	if !g.decided {
		if g.status == 0 {
			return // handler wrote nothing; net/http sends 200
		}
		_ = g.start(false)
		return
	}
	if g.gz != nil {
		_ = g.gz.Close()
	}
}

func (g *gzipWriter) Unwrap() http.ResponseWriter { return g.ResponseWriter }

// Hijack lets protocol upgrades bypass compression.
func (g *gzipWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hj, ok := g.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("hijack not supported")
	}
	return hj.Hijack()
}

func bodyAllowed(status int) bool {
	return status >= 200 && status != http.StatusNoContent && status != http.StatusNotModified
}

// MinVersionFunc returns the minimum supported client version.
type MinVersionFunc func(ctx context.Context) (string, error)

// ClientVersion returns 426 CLIENT_VERSION_UNSUPPORTED when a /v1 request
// carries an X-App-Version below the minimum. Requests without the header
// pass (health checks, scripts); a malformed version counts as unsupported.
// If the minimum cannot be read the request passes and a warning is logged.
func ClientVersion(minVersion MinVersionFunc, logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			v := r.Header.Get("X-App-Version")
			if v == "" || !isAPIPath(r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}
			want, err := minVersion(r.Context())
			if err != nil {
				logger.WarnContext(r.Context(), "minimum app version unavailable, skipping check", "error", err)
				next.ServeHTTP(w, r)
				return
			}
			if cmp, ok := compareVersions(v, want); !ok || cmp < 0 {
				WriteError(w, r, logger, errs.New(errs.ClientVersionUnsupported).WithDetails(map[string]any{
					"min_supported_app_version": want,
				}))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// compareVersions compares MAJOR.MINOR.PATCH, ignoring pre-release and build
// suffixes. ok is false when either version is malformed.
func compareVersions(a, b string) (int, bool) {
	pa, okA := parseVersion(a)
	pb, okB := parseVersion(b)
	if !okA || !okB {
		return 0, false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	core, _, _ := strings.Cut(v, "+")
	core, _, _ = strings.Cut(core, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// CSRFExemptFunc reports routes authenticated by a token in the path or body
// (manage, action, receipt), which carry no cookie authority.
type CSRFExemptFunc func(r *http.Request) bool

// CSRF requires X-Schedora-Client: web on every state-changing /v1 request
// unless exempt says otherwise (400 CSRF_CHECK_FAILED).
func CSRF(exempt CSRFExemptFunc, logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			default:
				next.ServeHTTP(w, r)
				return
			}
			if !isAPIPath(r.URL.Path) || (exempt != nil && exempt(r)) {
				next.ServeHTTP(w, r)
				return
			}
			if r.Header.Get("X-Schedora-Client") != "web" {
				WriteError(w, r, logger, errs.New(errs.CSRFCheckFailed))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func isAPIPath(p string) bool { return p == "/v1" || strings.HasPrefix(p, "/v1/") }
