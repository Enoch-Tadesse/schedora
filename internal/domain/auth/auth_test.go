package auth_test

import (
	"testing"
	"time"

	domainauth "github.com/schedora/schedora/internal/domain/auth"
)

func TestParseProvider(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want domainauth.Provider
		ok   bool
	}{
		{"telegram", domainauth.ProviderTelegram, true},
		{"google", domainauth.ProviderGoogle, true},
		{"github", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, ok := domainauth.ParseProvider(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("ParseProvider(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestValidateReturnTo(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"", "/", true},
		{"/account", "/account", true},
		{"/b/selam?step=confirm", "/b/selam?step=confirm", true},
		{"//evil.com", "", false},
		{"https://evil.com", "", false},
		{"/foo\r\nbar", "", false},
		{"/\\evil.com", "", false},
		{"relative", "", false},
	}
	for _, tc := range cases {
		got, ok := domainauth.ValidateReturnTo(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("ValidateReturnTo(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestNormalizePhoneE164(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"212 555 0123", "+12125550123", true},
		{"1-212-555-0123", "+12125550123", true},
		{"0911234567", "", false},
		{"+251 91-123-4567", "+251911234567", true},
		{"+1 (415) 555-0100", "+14155550100", true},
		{"112 555 0123", "", false},
		{"123", "", false},
		{"+01234567", "", false},
		{"abc", "", false},
	}
	for _, tc := range cases {
		got, ok := domainauth.NormalizePhoneE164(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("NormalizePhoneE164(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestValidateDisplayName(t *testing.T) {
	t.Parallel()
	if got, ok := domainauth.ValidateDisplayName("  Abebe Kebede  "); !ok || got != "Abebe Kebede" {
		t.Errorf("ValidateDisplayName trim = (%q, %v)", got, ok)
	}
	if _, ok := domainauth.ValidateDisplayName("   "); ok {
		t.Error("expected blank display name to be rejected")
	}
	long := make([]byte, 81)
	for i := range long {
		long[i] = 'a'
	}
	if _, ok := domainauth.ValidateDisplayName(string(long)); ok {
		t.Error("expected 81-char display name to be rejected")
	}
}

func TestNormalizeRecoveryCode(t *testing.T) {
	t.Parallel()
	got := domainauth.NormalizeRecoveryCode("abcd-ef 1234")
	if got != "ABCDEF1234" {
		t.Fatalf("NormalizeRecoveryCode = %q, want ABCDEF1234", got)
	}
}

func TestIPPrefix(t *testing.T) {
	t.Parallel()
	if got := domainauth.IPPrefix("196.188.42.99").String(); got != "196.188.42.0/24" {
		t.Errorf("IPv4 prefix = %q, want 196.188.42.0/24", got)
	}
	if got := domainauth.IPPrefix("2001:db8:1234:5678::1").String(); got != "2001:db8:1234::/48" {
		t.Errorf("IPv6 prefix = %q, want 2001:db8:1234::/48", got)
	}
	if got := domainauth.IPPrefix("not-an-ip").String(); got != "0.0.0.0/24" {
		t.Errorf("invalid IP prefix = %q, want 0.0.0.0/24", got)
	}
}

func TestDeviceLabel(t *testing.T) {
	t.Parallel()
	cases := []struct {
		ua   string
		want string
	}{
		{"Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 Chrome/120.0.0.0 Mobile Safari/537.36", "Chrome on Android"},
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Version/17.0 Mobile/15E148 Safari/604.1", "Safari on iOS"},
		{"Mozilla/5.0 (X11; Ubuntu; Linux x86_64; rv:124.0) Gecko/20100101 Firefox/124.0", "Firefox on Linux"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/124.0.0.0 Safari/537.36 Edg/124.0.0.0", "Edge on Windows"},
		{"curl/8.5.0", "Browser"},
	}
	for _, tc := range cases {
		if got := domainauth.DeviceLabel(tc.ua); got != tc.want {
			t.Errorf("DeviceLabel(%q) = %q, want %q", tc.ua, got, tc.want)
		}
	}
}

func TestIsMFAFresh(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	if domainauth.IsMFAFresh(nil, now) {
		t.Error("expected nil MFA timestamp to be stale")
	}
	fresh := now.Add(-11 * time.Hour)
	if !domainauth.IsMFAFresh(&fresh, now) {
		t.Error("expected 11h ago to be fresh")
	}
	stale := now.Add(-12*time.Hour - time.Second)
	if domainauth.IsMFAFresh(&stale, now) {
		t.Error("expected 12h+1s ago to be stale")
	}
}
