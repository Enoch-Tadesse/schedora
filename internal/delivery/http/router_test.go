package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	deliveryhttp "github.com/schedora/schedora/internal/delivery/http"
)

type envelope struct {
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
	Error   *struct {
		Code    string         `json:"code"`
		Message string         `json:"message"`
		Details map[string]any `json:"details"`
	} `json:"error"`
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) envelope {
	t.Helper()
	var e envelope
	if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return e
}

func serve(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestGetHealthz_ReturnsSuccessEnvelope(t *testing.T) {
	t.Parallel()
	router := deliveryhttp.NewRouter(deliveryhttp.NewServer(deliveryhttp.ServerDeps{}), deliveryhttp.RouterOptions{})
	rec := serve(router, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if got := rec.Body.String(); got != `{"success":true,"data":{"status":"ok"}}` {
		t.Fatalf("body %s", got)
	}
}

func TestGetReadyz(t *testing.T) {
	t.Parallel()
	up := deliveryhttp.PingFunc(func(context.Context) error { return nil })
	down := deliveryhttp.PingFunc(func(context.Context) error { return errors.New("connection refused") })
	tests := []struct {
		name     string
		pg, rdb  deliveryhttp.Pinger
		status   int
		wantBody string
	}{
		{"all up", up, up, 200, `{"success":true,"data":{"checks":{"postgres":"ok","redis":"ok"},"status":"ok"}}`},
		{"postgres down", down, up, 503, `{"success":false,"error":{"code":"SERVICE_UNAVAILABLE","message":"internal server error"}}`},
		{"redis down", up, down, 503, `{"success":false,"error":{"code":"SERVICE_UNAVAILABLE","message":"internal server error"}}`},
	}
	for _, tc := range tests {
		router := deliveryhttp.NewRouter(deliveryhttp.NewServer(deliveryhttp.ServerDeps{Postgres: tc.pg, Redis: tc.rdb}), deliveryhttp.RouterOptions{})
		rec := serve(router, httptest.NewRequest(http.MethodGet, "/readyz", nil))
		if rec.Code != tc.status || rec.Body.String() != tc.wantBody {
			t.Errorf("%s: %d %s", tc.name, rec.Code, rec.Body.String())
		}
	}
}

func TestUnknownRouteAndMethodReturnNotFoundEnvelope(t *testing.T) {
	t.Parallel()
	router := deliveryhttp.NewRouter(deliveryhttp.NewServer(deliveryhttp.ServerDeps{}), deliveryhttp.RouterOptions{})
	for _, req := range []*http.Request{
		httptest.NewRequest(http.MethodGet, "/v1/nothing", nil),
		httptest.NewRequest(http.MethodDelete, "/healthz", nil),
	} {
		rec := serve(router, req)
		if rec.Code != 404 || decode(t, rec).Error.Code != "NOT_FOUND" {
			t.Errorf("%s %s: %d %s", req.Method, req.URL.Path, rec.Code, rec.Body.String())
		}
	}
}

func TestSwagger_ServesUIAndContract(t *testing.T) {
	t.Parallel()
	router := deliveryhttp.NewRouter(deliveryhttp.NewServer(deliveryhttp.ServerDeps{}), deliveryhttp.RouterOptions{Swagger: true})

	rec := serve(router, httptest.NewRequest(http.MethodGet, "/swagger/index.html", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `id="swagger-ui"`) {
		t.Fatalf("index: %d %s", rec.Code, rec.Body.String())
	}
	rec = serve(router, httptest.NewRequest(http.MethodGet, "/swagger/openapi.yaml", nil))
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/yaml" {
		t.Fatalf("openapi.yaml: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	source, err := os.ReadFile(filepath.Join("..", "..", "..", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if body, _ := io.ReadAll(rec.Body); !bytes.Equal(body, source) {
		t.Fatal("served contract differs from api/openapi.yaml")
	}
	rec = serve(router, httptest.NewRequest(http.MethodGet, "/swagger", nil))
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/swagger/index.html" {
		t.Fatalf("redirect: %d %s", rec.Code, rec.Header().Get("Location"))
	}
}

func TestSecurityHeaders_OnEveryAnswer(t *testing.T) {
	t.Parallel()
	router := deliveryhttp.NewRouter(deliveryhttp.NewServer(deliveryhttp.ServerDeps{}), deliveryhttp.RouterOptions{Swagger: true})
	for path, policy := range map[string]string{
		"/healthz":            "default-src 'none'; base-uri 'none'; frame-ancestors 'none'",
		"/v1/bookings":        "default-src 'none'; base-uri 'none'; frame-ancestors 'none'",
		"/unknown":            "default-src 'none'; base-uri 'none'; frame-ancestors 'none'",
		"/swagger/index.html": "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; base-uri 'none'; frame-ancestors 'none'",
	} {
		h := serve(router, httptest.NewRequest(http.MethodGet, path, nil)).Header()
		for name, want := range map[string]string{
			"Content-Security-Policy":   policy,
			"Strict-Transport-Security": "max-age=31536000; includeSubDomains",
			"X-Content-Type-Options":    "nosniff",
			"Referrer-Policy":           "strict-origin-when-cross-origin",
			"Permissions-Policy":        "camera=(), microphone=(), payment=()",
		} {
			if got := h.Get(name); got != want {
				t.Errorf("%s: %s = %q, want %q", path, name, got, want)
			}
		}
	}
}
