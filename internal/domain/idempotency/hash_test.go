package idempotency_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/schedora/schedora/internal/domain/idempotency"
)

func TestCanonicalJSON(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty body", "", ""},
		{"whitespace only", " \n\t", ""},
		{"sorted keys", `{"b":1,"a":2}`, `{"a":2,"b":1}`},
		{"nested and whitespace", "{ \"z\": { \"y\": [1, 2], \"x\": null }, \"a\": true }", `{"a":true,"z":{"x":null,"y":[1,2]}}`},
		{"numbers keep literal form", `{"n":1.50,"m":35000}`, `{"m":35000,"n":1.50}`},
		{"html not escaped", `{"s":"<a&b>"}`, `{"s":"<a&b>"}`},
		{"unicode kept", `{"s":"አዲስ"}`, `{"s":"አዲስ"}`},
	}
	for _, tc := range tests {
		got, err := idempotency.CanonicalJSON([]byte(tc.in))
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if string(got) != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestCanonicalJSON_RejectsInvalidBodies(t *testing.T) {
	t.Parallel()
	for _, in := range []string{`{`, `{"a":1} {"b":2}`, `not json`, `{"a":1}x`} {
		if _, err := idempotency.CanonicalJSON([]byte(in)); !errors.Is(err, idempotency.ErrInvalidBody) {
			t.Errorf("CanonicalJSON(%q) err = %v, want ErrInvalidBody", in, err)
		}
	}
}

func TestPayloadHash_SameForEquivalentBodiesDifferentForPathOrMethod(t *testing.T) {
	t.Parallel()
	hash := func(method, path, body string) []byte {
		t.Helper()
		h, err := idempotency.PayloadHash(method, path, []byte(body))
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	base := hash("POST", "/v1/bookings/bkg_a/cancel", `{"expected_version":3,"reason":"x"}`)
	if !bytes.Equal(base, hash("POST", "/v1/bookings/bkg_a/cancel", "{ \"reason\": \"x\", \"expected_version\": 3 }")) {
		t.Error("reordered keys and whitespace changed the hash")
	}
	for name, other := range map[string][]byte{
		"other booking": hash("POST", "/v1/bookings/bkg_b/cancel", `{"expected_version":3,"reason":"x"}`),
		"other method":  hash("PUT", "/v1/bookings/bkg_a/cancel", `{"expected_version":3,"reason":"x"}`),
		"other body":    hash("POST", "/v1/bookings/bkg_a/cancel", `{"expected_version":4,"reason":"x"}`),
	} {
		if bytes.Equal(base, other) {
			t.Errorf("%s: hash should differ", name)
		}
	}
	if len(base) != 32 {
		t.Errorf("hash length %d, want 32 (SHA-256)", len(base))
	}
}

func TestValidKeyAndStorable(t *testing.T) {
	t.Parallel()
	keys := map[string]bool{"1234567": false, "12345678": true, string(make([]byte, 128)): true, string(make([]byte, 129)): false}
	for k, want := range keys {
		if got := idempotency.ValidKey(k); got != want {
			t.Errorf("ValidKey(len %d) = %v, want %v", len(k), got, want)
		}
	}
	statuses := map[int]bool{200: true, 201: true, 204: true, 299: true, 400: false, 404: false, 409: true, 410: false, 422: true, 429: false, 500: false, 503: false}
	for s, want := range statuses {
		if got := idempotency.Storable(s); got != want {
			t.Errorf("Storable(%d) = %v, want %v", s, got, want)
		}
	}
}
