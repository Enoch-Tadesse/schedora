package http_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	deliveryhttp "github.com/schedora/schedora/internal/delivery/http"
)

func TestGetHealthz_ReturnsSuccessEnvelope(t *testing.T) {
	t.Parallel()

	router := deliveryhttp.NewRouter(deliveryhttp.NewServer())
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	var body struct {
		Success bool `json:"success"`
		Data    struct {
			Status string `json:"status"`
		} `json:"data"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response body: %v", err)
	}
	if !body.Success {
		t.Fatalf("expected success=true, got false")
	}
	if body.Data.Status != "ok" {
		t.Fatalf("expected data.status=ok, got %q", body.Data.Status)
	}
}
