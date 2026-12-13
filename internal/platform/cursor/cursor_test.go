package cursor_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/cursor"
)

type position struct {
	StartsAt string `json:"starts_at"`
	ID       string `json:"id"`
}

var key = []byte("0123456789abcdef0123456789abcdef")

func newSigner(t *testing.T, c clock.Clock) *cursor.Signer {
	t.Helper()
	s, err := cursor.NewSigner(key, c)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSigner_RoundTrip(t *testing.T) {
	t.Parallel()
	s := newSigner(t, clock.NewFixed(time.Date(2027, 1, 15, 6, 0, 0, 0, time.UTC)))
	in := position{StartsAt: "2027-01-15T06:00:00Z", ID: "bkg_7m2q9x4k1c8v3h6t0r5w"}
	tok, err := s.Encode(in)
	if err != nil {
		t.Fatal(err)
	}
	var out position
	if err := s.Decode(tok, &out); err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Fatalf("got %+v, want %+v", out, in)
	}
}

func TestSigner_ExpiresAfter24Hours(t *testing.T) {
	t.Parallel()
	start := time.Date(2027, 1, 15, 6, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		elapsed time.Duration
		want    error
	}{
		{"just issued", 0, nil},
		{"one second before expiry", cursor.TTL - time.Second, nil},
		{"exactly at expiry", cursor.TTL, cursor.ErrExpired},
		{"after expiry", cursor.TTL + time.Hour, cursor.ErrExpired},
	}
	for _, tc := range tests {
		c := clock.NewFixed(start)
		s := newSigner(t, c)
		tok, err := s.Encode(position{ID: "x"})
		if err != nil {
			t.Fatal(err)
		}
		c.Advance(tc.elapsed)
		var out position
		if err := s.Decode(tok, &out); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestSigner_RejectsTamperedOrForeignCursors(t *testing.T) {
	t.Parallel()
	c := clock.NewFixed(time.Date(2027, 1, 15, 6, 0, 0, 0, time.UTC))
	s := newSigner(t, c)
	tok, err := s.Encode(position{ID: "a"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := cursor.NewSigner([]byte("ffffffffffffffffffffffffffffffff"), c)
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := other.Encode(position{ID: "a"})
	if err != nil {
		t.Fatal(err)
	}
	payload, sig, _ := strings.Cut(tok, ".")
	tampered := payload[:len(payload)-2] + "AA." + sig

	for name, in := range map[string]string{
		"empty": "", "no separator": "abc", "garbage": "a.b",
		"tampered payload": tampered, "signed with another key": foreign,
	} {
		var out position
		if err := s.Decode(in, &out); !errors.Is(err, cursor.ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

func TestNewSigner_RejectsShortKey(t *testing.T) {
	t.Parallel()
	if _, err := cursor.NewSigner(make([]byte, 31), clock.System{}); err == nil {
		t.Fatal("expected error for 31-byte key")
	}
}

func TestParseLimit(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in      string
		want    int
		wantErr bool
	}{
		{"", 20, false},
		{"1", 1, false},
		{"50", 50, false},
		{"51", 50, false},
		{"1000", 50, false},
		{"0", 0, true},
		{"-1", 0, true},
		{"abc", 0, true},
		{"2.5", 0, true},
	}
	for _, tc := range tests {
		got, err := cursor.ParseLimit(tc.in)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("ParseLimit(%q) = %d, %v; want %d, err %v", tc.in, got, err, tc.want, tc.wantErr)
		}
	}
}
