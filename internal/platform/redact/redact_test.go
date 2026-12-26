package redact_test

import (
	"reflect"
	"testing"

	"github.com/schedora/schedora/internal/platform/redact"
)

func TestMaskPhones(t *testing.T) {
	t.Parallel()
	tests := []struct{ in, want string }{
		{"+251911234567", "***567"},
		{"call +251 91 123 4567 now", "call ***567 now"},
		{"+251-91-123-4567", "***567"},
		{"0911234567", "***567"},
		{"2125550123", "***123"},
		{"call (212) 555-0123 or 1 212 555 0199", "call ***123 or ***199"},
		{"at 1766707200, 2026-12-26 07:12:10", "at 1766707200, 2026-12-26 07:12:10"},
		{"0711234567", "***567"},
		{"251911234567", "***567"},
		{"phone=0911234567&x=1", "phone=***567&x=1"},
		{"bkg_7m2q9x4k1c8v3h6t0r5w", "bkg_7m2q9x4k1c8v3h6t0r5w"},
		{"2027-01-15T06:00:00Z", "2027-01-15T06:00:00Z"},
		{"order 12345", "order 12345"},
		{"0811234567", "0811234567"},
	}
	for _, tc := range tests {
		if got := redact.MaskPhones(tc.in); got != tc.want {
			t.Errorf("MaskPhones(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestValue_DropsCredentialsAndMasksPhonesRecursively(t *testing.T) {
	t.Parallel()
	in := map[string]any{
		"name":          "Abebe",
		"phone":         "+251911234567",
		"refresh_token": "abc",
		"nested":        map[string]any{"client_secret": "s", "notes": []any{"0911234567", 3.0}},
	}
	want := map[string]any{
		"name":          "Abebe",
		"phone":         "***567",
		"refresh_token": redact.Redacted,
		"nested":        map[string]any{"client_secret": redact.Redacted, "notes": []any{"***567", 3.0}},
	}
	if got := redact.Value(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
}

func TestPath_RedactsTokenSegments(t *testing.T) {
	t.Parallel()
	tok := "dGhpcy1pcy1hLTMyLWJ5dGUtcmFuZG9tLXRva2VuLXZhbHVl"
	tests := []struct{ in, want string }{
		{"/v1/manage/" + tok + "/cancel", "/v1/manage/[redacted]/cancel"},
		{"/v1/bookings/bkg_7m2q9x4k1c8v3h6t0r5w", "/v1/bookings/bkg_7m2q9x4k1c8v3h6t0r5w"},
		{"/v1/lookup/0911234567", "/v1/lookup/***567"},
	}
	for _, tc := range tests {
		if got := redact.Path(tc.in); got != tc.want {
			t.Errorf("Path(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
