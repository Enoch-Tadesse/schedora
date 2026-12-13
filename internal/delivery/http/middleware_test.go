package http_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	deliveryhttp "github.com/schedora/schedora/internal/delivery/http"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform"
)

// testRouter builds the full stack with extra test-only routes.
func testRouter(o deliveryhttp.RouterOptions, extra func(r chi.Router)) http.Handler {
	o.Extra = extra
	return deliveryhttp.NewRouter(deliveryhttp.NewServer(deliveryhttp.ServerDeps{Logger: o.Logger}), o)
}

// S01-AC1: a domain error renders the §4.14 envelope with the catalog status;
// a panic returns 500 "internal server error" with no details.
func TestErrorsAndPanics(t *testing.T) {
	t.Parallel()
	router := testRouter(deliveryhttp.RouterOptions{}, func(r chi.Router) {
		r.Get("/v1/test/slot", func(w http.ResponseWriter, req *http.Request) {
			deliveryhttp.WriteError(w, req, nil, errs.New(errs.SlotUnavailable).
				WithDetails(map[string]any{"staff_id": "stf_7m2q9x4k1c8v3h6t0r5w"}))
		})
		r.Get("/v1/test/internal", func(w http.ResponseWriter, req *http.Request) {
			deliveryhttp.WriteError(w, req, nil, errs.New(errs.InternalError).
				WithMessage("leaky detail").WithDetails(map[string]any{"sql": "SELECT"}))
		})
		r.Get("/v1/test/plain-error", func(w http.ResponseWriter, req *http.Request) {
			deliveryhttp.WriteError(w, req, nil, errors.New("pq: relation bookings does not exist"))
		})
		r.Get("/v1/test/panic", func(http.ResponseWriter, *http.Request) {
			panic("secret state +251911234567")
		})
	})

	tests := []struct {
		path   string
		status int
		body   string
	}{
		{"/v1/test/slot", 409, `{"success":false,"error":{"code":"SLOT_UNAVAILABLE","message":"This time is no longer available.","details":{"staff_id":"stf_7m2q9x4k1c8v3h6t0r5w"}}}`},
		{"/v1/test/internal", 500, `{"success":false,"error":{"code":"INTERNAL_ERROR","message":"internal server error"}}`},
		{"/v1/test/plain-error", 500, `{"success":false,"error":{"code":"INTERNAL_ERROR","message":"internal server error"}}`},
		{"/v1/test/panic", 500, `{"success":false,"error":{"code":"INTERNAL_ERROR","message":"internal server error"}}`},
	}
	for _, tc := range tests {
		rec := serve(router, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != tc.status || rec.Body.String() != tc.body {
			t.Errorf("%s: %d %s", tc.path, rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Content-Type") != "application/json" {
			t.Errorf("%s: content type %q", tc.path, rec.Header().Get("Content-Type"))
		}
	}
}

func TestRequestID(t *testing.T) {
	t.Parallel()
	router := testRouter(deliveryhttp.RouterOptions{}, nil)
	tests := []struct {
		in       string
		keepsOwn bool
	}{
		{"abc-123", true},
		{strings.Repeat("a", 64), true},
		{strings.Repeat("a", 65), false},
		{"has space", false},
		{"semi;colon", false},
		{"", false},
	}
	for _, tc := range tests {
		req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		if tc.in != "" {
			req.Header.Set("X-Request-ID", tc.in)
		}
		got := serve(router, req).Header().Get("X-Request-ID")
		if tc.keepsOwn && got != tc.in {
			t.Errorf("%q: got %q, want it echoed", tc.in, got)
		}
		if !tc.keepsOwn && (got == tc.in || len(got) != 36) {
			t.Errorf("%q: got %q, want a generated UUID", tc.in, got)
		}
	}
}

// S01-AC7: CSRF header on writes and the minimum client version.
func TestCSRFAndClientVersion(t *testing.T) {
	t.Parallel()
	router := testRouter(deliveryhttp.RouterOptions{
		MinVersion: func(context.Context) (string, error) { return "1.4.0", nil },
		CSRFExempt: func(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, "/v1/manage/") },
	}, func(r chi.Router) {
		ok := func(w http.ResponseWriter, req *http.Request) {
			deliveryhttp.WriteSuccess(w, req, nil, 200, map[string]string{})
		}
		r.Post("/v1/test/write", ok)
		r.Get("/v1/test/read", ok)
		r.Post("/v1/manage/{token}/cancel", ok)
	})

	tests := []struct {
		name    string
		method  string
		path    string
		headers map[string]string
		status  int
		code    string
	}{
		{"write without client header", "POST", "/v1/test/write", nil, 400, "CSRF_CHECK_FAILED"},
		{"write with wrong client header", "POST", "/v1/test/write", map[string]string{"X-Schedora-Client": "curl"}, 400, "CSRF_CHECK_FAILED"},
		{"write with client header", "POST", "/v1/test/write", map[string]string{"X-Schedora-Client": "web"}, 200, ""},
		{"read needs no client header", "GET", "/v1/test/read", nil, 200, ""},
		{"token route is exempt", "POST", "/v1/manage/tok/cancel", nil, 200, ""},
		{"old version", "GET", "/v1/test/read", map[string]string{"X-App-Version": "1.3.9"}, 426, "CLIENT_VERSION_UNSUPPORTED"},
		{"exact minimum", "GET", "/v1/test/read", map[string]string{"X-App-Version": "1.4.0"}, 200, ""},
		{"newer version", "GET", "/v1/test/read", map[string]string{"X-App-Version": "1.10.0"}, 200, ""},
		{"pre-release of minimum", "GET", "/v1/test/read", map[string]string{"X-App-Version": "1.4.0-beta.1"}, 200, ""},
		{"malformed version", "GET", "/v1/test/read", map[string]string{"X-App-Version": "latest"}, 426, "CLIENT_VERSION_UNSUPPORTED"},
		{"health ignores version", "GET", "/healthz", map[string]string{"X-App-Version": "0.0.1"}, 200, ""},
	}
	for _, tc := range tests {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		for k, v := range tc.headers {
			req.Header.Set(k, v)
		}
		rec := serve(router, req)
		if rec.Code != tc.status {
			t.Errorf("%s: status %d, want %d (%s)", tc.name, rec.Code, tc.status, rec.Body.String())
			continue
		}
		if tc.code != "" && decode(t, rec).Error.Code != tc.code {
			t.Errorf("%s: body %s, want code %s", tc.name, rec.Body.String(), tc.code)
		}
	}
	rec := serve(router, func() *http.Request {
		r := httptest.NewRequest("GET", "/v1/test/read", nil)
		r.Header.Set("X-App-Version", "1.0.0")
		return r
	}())
	if got := decode(t, rec).Error.Details["min_supported_app_version"]; got != "1.4.0" {
		t.Errorf("426 details = %v", got)
	}
}

func TestBodyLimit(t *testing.T) {
	t.Parallel()
	router := testRouter(deliveryhttp.RouterOptions{}, func(r chi.Router) {
		r.Post("/v1/test/echo", func(w http.ResponseWriter, req *http.Request) {
			if _, err := io.ReadAll(req.Body); err != nil {
				if deliveryhttp.IsBodyTooLarge(err) {
					deliveryhttp.WriteError(w, req, nil, errs.New(errs.PayloadTooLarge))
					return
				}
				deliveryhttp.WriteError(w, req, nil, err)
				return
			}
			deliveryhttp.WriteSuccess(w, req, nil, 200, map[string]string{})
		})
	})
	for _, tc := range []struct {
		name        string
		size        int
		knownLength bool
		status      int
	}{
		{"at limit", deliveryhttp.MaxBodyBytes, true, 200},
		{"over limit with Content-Length", deliveryhttp.MaxBodyBytes + 1, true, 413},
		{"over limit chunked", deliveryhttp.MaxBodyBytes + 1, false, 413},
	} {
		var body io.Reader = bytes.NewReader(make([]byte, tc.size))
		if !tc.knownLength {
			body = io.MultiReader(body) // hides the length
		}
		req := httptest.NewRequest(http.MethodPost, "/v1/test/echo", body)
		req.Header.Set("X-Schedora-Client", "web")
		if !tc.knownLength {
			req.ContentLength = -1
		}
		rec := serve(router, req)
		if rec.Code != tc.status {
			t.Errorf("%s: status %d, want %d", tc.name, rec.Code, tc.status)
		}
	}
}

func TestCompress_GzipsOnlyAboveOneKilobyte(t *testing.T) {
	t.Parallel()
	router := testRouter(deliveryhttp.RouterOptions{}, func(r chi.Router) {
		r.Get("/v1/test/size/{n}", func(w http.ResponseWriter, req *http.Request) {
			n := map[string]int{"small": 100, "large": 5000}[chi.URLParam(req, "n")]
			deliveryhttp.WriteSuccess(w, req, nil, 200, map[string]string{"pad": strings.Repeat("x", n)})
		})
	})
	for _, tc := range []struct {
		path, accept string
		gzipped      bool
	}{
		{"/v1/test/size/large", "gzip, deflate, br", true},
		{"/v1/test/size/small", "gzip", false},
		{"/v1/test/size/large", "", false},
		{"/v1/test/size/large", "gzip;q=0", false},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		if tc.accept != "" {
			req.Header.Set("Accept-Encoding", tc.accept)
		}
		rec := serve(router, req)
		gotGzip := rec.Header().Get("Content-Encoding") == "gzip"
		if gotGzip != tc.gzipped {
			t.Errorf("%s accept %q: gzip=%v, want %v", tc.path, tc.accept, gotGzip, tc.gzipped)
			continue
		}
		body := rec.Body.Bytes()
		if gotGzip {
			zr, err := gzip.NewReader(bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			if body, err = io.ReadAll(zr); err != nil {
				t.Fatal(err)
			}
		}
		if !bytes.HasPrefix(body, []byte(`{"success":true`)) {
			t.Errorf("%s: body %.40s", tc.path, body)
		}
	}
}

func TestCORS(t *testing.T) {
	t.Parallel()
	router := testRouter(deliveryhttp.RouterOptions{CORSOrigins: []string{"https://app.schedora.et"}}, nil)

	pre := httptest.NewRequest(http.MethodOptions, "/healthz", nil)
	pre.Header.Set("Origin", "https://app.schedora.et")
	pre.Header.Set("Access-Control-Request-Method", "POST")
	rec := serve(router, pre)
	if rec.Code != 204 || rec.Header().Get("Access-Control-Allow-Origin") != "https://app.schedora.et" ||
		rec.Header().Get("Access-Control-Allow-Credentials") != "true" ||
		!strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "Idempotency-Key") ||
		rec.Header().Get("Access-Control-Max-Age") != "600" {
		t.Errorf("allowed preflight: %d %v", rec.Code, rec.Header())
	}

	evil := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	evil.Header.Set("Origin", "https://evil.example")
	rec = serve(router, evil)
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("foreign origin allowed: %v", rec.Header())
	}
}

// S01-AC9: request logs mask phone numbers and contain no tokens.
func TestAccessLog_MasksPhonesAndDropsTokens(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	logger := platform.NewLogger(slog.LevelDebug, &logs)
	router := testRouter(deliveryhttp.RouterOptions{Logger: logger}, func(r chi.Router) {
		r.Get("/v1/manage/{token}/lookup/{phone}", func(w http.ResponseWriter, req *http.Request) {
			logger.InfoContext(req.Context(), "lookup", "phone", chi.URLParam(req, "phone"),
				"manage_token", chi.URLParam(req, "token"))
			deliveryhttp.WriteSuccess(w, req, nil, 200, map[string]string{})
		})
	})
	const (
		token = "dGhpcy1pcy1hLTMyLWJ5dGUtcmFuZG9tLXRva2VuLXZhbHVl" //gitleaks:allow (synthetic)
		phone = "+251911234567"
	)
	req := httptest.NewRequest(http.MethodGet, "/v1/manage/"+token+"/lookup/"+phone+"?phone="+phone+"&key="+token, nil)
	req.Header.Set("Cookie", "sch_at=jwt-secret-value; sch_rt=refresh-secret-value")
	req.Header.Set("Authorization", "Bearer bearer-secret-value")
	if rec := serve(router, req); rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}

	out := logs.String()
	for _, secret := range []string{token, phone, "911234567", "jwt-secret-value", "refresh-secret-value", "bearer-secret-value"} {
		if strings.Contains(out, secret) {
			t.Errorf("log contains %q:\n%s", secret, out)
		}
	}
	if !strings.Contains(out, "***567") {
		t.Errorf("log does not show the masked phone:\n%s", out)
	}
	if !strings.Contains(out, `"query_keys":"key,phone"`) {
		t.Errorf("log should list query keys only:\n%s", out)
	}
}
