// Package auth holds pure authentication, session, phone, and MFA domain rules.
package auth

import (
	"net/netip"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Provider identifies an external OIDC sign-in provider.
type Provider string

// Supported identity providers (TSP §4.2).
const (
	ProviderTelegram Provider = "telegram"
	ProviderGoogle   Provider = "google"
)

// Session lifetimes and MFA windows (TSP §4.1, §4.2, §6.1).
const (
	AccessTokenTTL     = 10 * time.Minute
	RefreshTokenTTL    = 30 * 24 * time.Hour
	OIDCStateTTL       = 10 * time.Minute
	MFARecencyWindow   = 12 * time.Hour
	NewDeviceLookback  = 90 * 24 * time.Hour
	LastActiveThrottle = 15 * time.Minute
	RecoveryCodeCount  = 10
	RecoveryCodeLength = 10
)

// usPhonePattern is a national number: neither the area code nor the exchange
// starts with 0 or 1.
var usPhonePattern = regexp.MustCompile(`^[2-9]\d{2}[2-9]\d{6}$`)

var e164Pattern = regexp.MustCompile(`^\+[1-9]\d{6,14}$`)

// ParseProvider validates idp against the supported providers.
func ParseProvider(raw string) (Provider, bool) {
	switch Provider(raw) {
	case ProviderTelegram, ProviderGoogle:
		return Provider(raw), true
	default:
		return "", false
	}
}

// ValidateReturnTo checks that returnTo is a safe relative app path (or empty,
// which defaults to "/"). Rejects scheme-relative ("//") and absolute URLs.
func ValidateReturnTo(raw string) (string, bool) {
	if raw == "" {
		return "/", true
	}
	if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.ContainsAny(raw, "\r\n\\") {
		return "", false
	}
	return raw, true
}

// ValidateDisplayName trims and checks that name has 1 to 80 characters.
func ValidateDisplayName(raw string) (string, bool) {
	name := strings.TrimSpace(raw)
	n := utf8.RuneCountInString(name)
	if n < 1 || n > 80 {
		return "", false
	}
	return name, true
}

// NormalizePhoneE164 converts US numbers with their area code, with or
// without the leading 1, and international numbers into strict E.164 (+...).
func NormalizePhoneE164(raw string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case c >= '0' && c <= '9':
			b.WriteByte(c)
		case c == '+' && b.Len() == 0:
			b.WriteByte(c)
		case c == ' ' || c == '-' || c == '(' || c == ')':
		default:
			return "", false
		}
	}
	cleaned := b.String()
	switch {
	case usPhonePattern.MatchString(cleaned):
		cleaned = "+1" + cleaned
	case strings.HasPrefix(cleaned, "1") && usPhonePattern.MatchString(cleaned[1:]):
		cleaned = "+" + cleaned
	}
	if !e164Pattern.MatchString(cleaned) {
		return "", false
	}
	return cleaned, true
}

// NormalizeRecoveryCode strips separators and uppercases user-entered recovery codes.
func NormalizeRecoveryCode(raw string) string {
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == '-' || c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			continue
		}
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		b.WriteByte(c)
	}
	return b.String()
}

// IPPrefix truncates an IP address to /24 (IPv4) or /48 (IPv6) for session
// tracking and new-device detection (TSP §3.2).
func IPPrefix(rawIP string) netip.Prefix {
	addr, err := netip.ParseAddr(strings.TrimSpace(rawIP))
	if err != nil {
		return netip.MustParsePrefix("0.0.0.0/24")
	}
	addr = addr.Unmap()
	if addr.Is4() {
		p, _ := addr.Prefix(24)
		return p.Masked()
	}
	p, _ := addr.Prefix(48)
	return p.Masked()
}

// DeviceLabel derives a short "Browser on OS" label from a User-Agent header.
func DeviceLabel(userAgent string) string {
	ua := strings.ToLower(userAgent)
	browser := "Browser"
	switch {
	case strings.Contains(ua, "edg/"):
		browser = "Edge"
	case strings.Contains(ua, "firefox/"):
		browser = "Firefox"
	case strings.Contains(ua, "chrome/") || strings.Contains(ua, "crios/"):
		browser = "Chrome"
	case strings.Contains(ua, "safari/"):
		browser = "Safari"
	}

	osName := ""
	switch {
	case strings.Contains(ua, "iphone") || strings.Contains(ua, "ipad"):
		osName = "iOS"
	case strings.Contains(ua, "android"):
		osName = "Android"
	case strings.Contains(ua, "windows"):
		osName = "Windows"
	case strings.Contains(ua, "mac os x") || strings.Contains(ua, "macintosh"):
		osName = "macOS"
	case strings.Contains(ua, "linux"):
		osName = "Linux"
	}
	if osName == "" {
		return browser
	}
	return browser + " on " + osName
}

// IsMFAFresh reports whether mfaVerifiedAt falls within the 12-hour MFA window.
func IsMFAFresh(mfaVerifiedAt *time.Time, now time.Time) bool {
	if mfaVerifiedAt == nil {
		return false
	}
	age := now.Sub(*mfaVerifiedAt)
	return age >= 0 && age <= MFARecencyWindow
}
