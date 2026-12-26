package http_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	deliveryhttp "github.com/schedora/schedora/internal/delivery/http"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/usecase"
)

// Every route that is not on this list answers a signed-out caller with 401.
// The services are empty: a handler that reached one before asking who calls
// would crash with a 500.
func TestRoutes_NeedASessionUnlessListedAsPublic(t *testing.T) {
	t.Parallel()
	router := deliveryhttp.NewRouter(deliveryhttp.NewServer(deliveryhttp.ServerDeps{
		Auth: new(usecase.AuthService), Providers: new(usecase.ProviderService), Availability: new(usecase.AvailabilityService),
		Bookings: new(usecase.BookingService), Attachments: new(usecase.AttachmentService), Notifications: new(usecase.NotificationService),
		Admin: new(usecase.AdminService), Idempotency: new(deliveryhttp.IdempotencyRunner),
	}), deliveryhttp.RouterOptions{})
	public := map[string]bool{
		"GET /healthz": true, "GET /readyz": true,
		"GET /v1/auth/{idp}/start": true, "GET /v1/auth/{idp}/callback": true, "POST /v1/auth/refresh": true, "POST /v1/auth/logout": true,
		"GET /v1/auth/demo": true, "POST /v1/auth/demo": true,
		"GET /v1/providers/{provider_id}/availability": true, "GET /v1/public-holidays": true, "GET /v1/categories": true,
		"GET /v1/search/providers": true, "GET /media/{attachment_id}": true, "GET /qr/{file}": true,
		"GET /v1/public/providers/{slug}": true, "GET /v1/public/providers/{slug}/reviews": true, "GET /v1/push/vapid-public-key": true,
		"POST /v1/quotes": true,
		// These carry a key of their own in the address or the body.
		"POST /v1/push-receipts": true, "POST /v1/notification-actions/{token}": true, "GET /v1/staff/{staff_id}/calendar.ics": true,
		"GET /v1/manage/{token}": true, "GET /v1/manage/{token}/availability": true, "GET /v1/manage/{token}/cancellation-preview": true,
		"POST /v1/manage/{token}/cancel": true, "POST /v1/manage/{token}/reschedule": true,
	}
	for path, item := range contract(t).Paths.Map() {
		for method, op := range item.Operations() {
			if public[method+" "+path] {
				delete(public, method+" "+path)
				continue
			}
			query := url.Values{}
			for _, p := range op.Parameters {
				if v := p.Value; v.In == "query" && v.Required {
					query.Set(v.Name, sample(v.Schema.Value))
				}
			}
			address := strings.ReplaceAll(path, "{session_id}", id.NewUUID()) + "?" + query.Encode()
			req := httptest.NewRequest(method, address, strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Schedora-Client", "web")
			req.Header.Set("Idempotency-Key", id.NewUUID())
			rec := serve(router, req)
			if env := decode(t, rec); rec.Code != http.StatusUnauthorized || env.Error == nil || env.Error.Code != "UNAUTHENTICATED" {
				t.Errorf("%s %s = %d %+v, want 401 UNAUTHENTICATED", method, address, rec.Code, env.Error)
			}
		}
	}
	for route := range public {
		t.Errorf("%s is listed as public but does not exist", route)
	}
}

// sample returns a value that a query parameter accepts.
func sample(schema *openapi3.Schema) string {
	switch {
	case len(schema.Enum) > 0:
		return fmt.Sprint(schema.Enum[0])
	case schema.Format == "date":
		return "2026-06-02"
	case schema.Format == "date-time":
		return "2026-06-02T14:00:00Z"
	default:
		return "abc"
	}
}
