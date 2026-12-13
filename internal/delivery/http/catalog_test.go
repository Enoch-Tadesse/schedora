package http_test

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	deliveryhttp "github.com/schedora/schedora/internal/delivery/http"
	"github.com/schedora/schedora/internal/domain/errs"
)

// specCodes is TSP §4.14 (generic and domain tables), code to HTTP status.
// Update it together with the spec when a code is added.
var specCodes = map[string]int{
	"VALIDATION_FAILED":            400,
	"IDEMPOTENCY_KEY_REQUIRED":     400,
	"CSRF_CHECK_FAILED":            400,
	"OAUTH_STATE_INVALID":          400,
	"UNAUTHENTICATED":              401,
	"SESSION_REVOKED":              401,
	"MFA_REQUIRED":                 401,
	"NOT_FOUND":                    404,
	"PAYLOAD_TOO_LARGE":            413,
	"UNSUPPORTED_MEDIA_TYPE":       415,
	"IDEMPOTENCY_KEY_REUSED":       422,
	"CLIENT_VERSION_UNSUPPORTED":   426,
	"RATE_LIMITED":                 429,
	"INTERNAL_ERROR":               500,
	"SERVICE_UNAVAILABLE":          503,
	"SLOT_UNAVAILABLE":             409,
	"ATTENDEE_OVERLAP":             409,
	"BOOKING_CHANGED":              409,
	"INVALID_TRANSITION":           409,
	"POLICY_CHANGED":               409,
	"PRICE_CHANGED":                409,
	"PROVIDER_NOT_BOOKABLE":        409,
	"REFERENCE_ALREADY_CONFIRMED":  409,
	"REPORT_OPEN":                  409,
	"REPORT_EXISTS":                409,
	"DISPUTE_EXISTS":               409,
	"CLAIM_PENDING":                409,
	"REVIEW_EXISTS":                409,
	"REPLY_EXISTS":                 409,
	"FLAG_EXISTS":                  409,
	"APPEAL_EXISTS":                409,
	"FUTURE_BOOKINGS_EXIST":        409,
	"OPEN_CASES_EXIST":             409,
	"SETUP_INCOMPLETE":             409,
	"SCHEDULE_PREVIEW_STALE":       409,
	"SLUG_TAKEN":                   409,
	"APPLICATION_PENDING":          409,
	"IDENTITY_IN_USE":              409,
	"IDENTITY_ALREADY_LINKED":      409,
	"LAST_IDENTITY":                409,
	"ALREADY_GUARDIAN":             409,
	"ALREADY_MEMBER":               409,
	"LAST_OWNER":                   409,
	"TOTP_ALREADY_ENROLLED":        409,
	"MANAGE_LINK_EXPIRED":          410,
	"ACTION_LINK_EXPIRED":          410,
	"OUTSIDE_WORKING_HOURS":        422,
	"NOTICE_TOO_SHORT":             422,
	"BEYOND_MAX_ADVANCE":           422,
	"SERVICE_NOT_BOOKABLE":         422,
	"STAFF_NOT_ELIGIBLE":           422,
	"PENDING_LIMIT_REACHED":        422,
	"BOOKING_CAP_REACHED":          422,
	"DEPOSIT_REQUIRED":             422,
	"VERIFIED_PHONE_REQUIRED":      422,
	"ACCOUNT_UNDER_REVIEW":         422,
	"RESCHEDULE_LIMIT_REACHED":     422,
	"RESCHEDULE_CUTOFF_PASSED":     422,
	"CONSEQUENCE_NOT_ACKNOWLEDGED": 422,
	"WINDOW_CLOSED":                422,
	"DISPUTE_WINDOW_CLOSED":        422,
	"REPORT_WINDOW_CLOSED":         422,
	"REVIEW_NOT_ALLOWED":           422,
	"REVIEW_WINDOW_CLOSED":         422,
	"REVIEW_LOCKED":                422,
	"APPEAL_WINDOW_CLOSED":         422,
	"AMOUNT_EXCEEDS_DUE":           422,
	"UNRESOLVED_BOOKINGS":          422,
	"INCIDENT_TOO_LONG":            422,
	"TOTP_INVALID":                 422,
}

func TestErrorCatalog_MatchesSpecExactly(t *testing.T) {
	t.Parallel()
	for code, status := range specCodes {
		entry, ok := deliveryhttp.Catalog[errs.Code(code)]
		if !ok {
			t.Errorf("%s missing from the catalog", code)
			continue
		}
		if entry.Status != status {
			t.Errorf("%s: catalog status %d, spec %d", code, entry.Status, status)
		}
	}
	for code, entry := range deliveryhttp.Catalog {
		if _, ok := specCodes[string(code)]; !ok {
			t.Errorf("%s is in the catalog but not in TSP §4.14", code)
		}
		if entry.Message == "" {
			t.Errorf("%s has no default message", code)
		}
		if entry.Status >= 500 && entry.Message != "internal server error" {
			t.Errorf("%s: 5xx message must be 'internal server error'", code)
		}
	}
}

func TestErrorCatalog_MatchesOpenAPIErrorCodeEnum(t *testing.T) {
	t.Parallel()
	_, thisFile, _, _ := runtime.Caller(0)
	doc, err := openapi3.NewLoader().LoadFromFile(filepath.Join(filepath.Dir(thisFile), "..", "..", "..", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	schema := doc.Components.Schemas["ErrorCode"]
	if schema == nil || schema.Value == nil {
		t.Fatal("components.schemas.ErrorCode missing")
	}
	inSpec := map[string]bool{}
	for _, v := range schema.Value.Enum {
		s, _ := v.(string)
		inSpec[s] = true
		if _, ok := deliveryhttp.Catalog[errs.Code(s)]; !ok {
			t.Errorf("%s in openapi.yaml but not in the catalog", s)
		}
	}
	for code := range deliveryhttp.Catalog {
		if !inSpec[string(code)] {
			t.Errorf("%s in the catalog but not in openapi.yaml ErrorCode", code)
		}
	}
}
