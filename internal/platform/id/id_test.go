package id_test

import (
	"regexp"
	"testing"

	"github.com/schedora/schedora/internal/platform/id"
)

func TestNew_FormatIsPrefixUnderscoreAnd20CrockfordChars(t *testing.T) {
	t.Parallel()
	pattern := regexp.MustCompile(`^bkg_[0-9abcdefghjkmnpqrstvwxyz]{20}$`)
	seen := make(map[string]bool, 10000)
	for range 10000 {
		v := id.New(id.Booking)
		if !pattern.MatchString(v) {
			t.Fatalf("id %q does not match %s", v, pattern)
		}
		if seen[v] {
			t.Fatalf("duplicate id %q", v)
		}
		seen[v] = true
	}
}

func TestNew_PanicsOnInvalidPrefix(t *testing.T) {
	t.Parallel()
	for _, p := range []id.Prefix{"", "bk", "bkgx", "BKG", "b1g"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("prefix %q: expected panic", p)
				}
			}()
			id.New(p)
		}()
	}
}

func TestValid(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		prefix id.Prefix
		in     string
		want   bool
	}{
		{"generated", id.Provider, id.New(id.Provider), true},
		{"spec example", id.Booking, "bkg_7m2q9x4k1c8v3h6t0r5w", true},
		{"wrong prefix", id.Staff, "bkg_7m2q9x4k1c8v3h6t0r5w", false},
		{"excluded letter u", id.Booking, "bkg_7m2q9x4k1c8v3h6t0r5u", false},
		{"too short", id.Booking, "bkg_7m2q9x4k1c8v3h6t0r5", false},
		{"upper case", id.Booking, "bkg_7M2Q9X4K1C8V3H6T0R5W", false},
	}
	for _, tc := range tests {
		if got := id.Valid(tc.prefix, tc.in); got != tc.want {
			t.Errorf("%s: Valid(%q, %q) = %v, want %v", tc.name, tc.prefix, tc.in, got, tc.want)
		}
	}
}

func TestNewUUID_IsVersion4Variant1(t *testing.T) {
	t.Parallel()
	pattern := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	for range 1000 {
		if u := id.NewUUID(); !pattern.MatchString(u) {
			t.Fatalf("uuid %q is not v4", u)
		}
	}
}
