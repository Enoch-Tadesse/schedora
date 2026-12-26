// Package redact removes tokens and masks phone numbers before data reaches
// logs or audit rows (TSP §6.2).
package redact

import (
	"regexp"
	"strings"
)

// Redacted replaces dropped values that must keep their key.
const Redacted = "[redacted]"

var phonePattern = regexp.MustCompile(
	// International numbers with a leading +, optionally spaced or dashed,
	// US numbers with their area code, and Ethiopian ones written as 09/07...
	// or 2519/2517...
	`\+\d[\d \-]{7,17}\d|\(?\b(?:1[ \-]?)?[2-9]\d{2}\)?[ \-]?[2-9]\d{2}[ \-]?\d{4}\b|\b(?:251|0)[79]\d{8}\b`,
)

var sensitiveKeyParts = []string{
	"token", "cookie", "authorization", "secret", "password", "passwd",
	"otp", "totp", "recovery_code", "api_key", "apikey", "jwt",
	"private_key", "signature",
}

// MaskPhones replaces every phone number in s with *** and its last 3 digits.
func MaskPhones(s string) string {
	return phonePattern.ReplaceAllStringFunc(s, func(m string) string {
		digits := make([]byte, 0, len(m))
		for i := 0; i < len(m); i++ {
			if m[i] >= '0' && m[i] <= '9' {
				digits = append(digits, m[i])
			}
		}
		if len(digits) < 3 {
			return "***"
		}
		return "***" + string(digits[len(digits)-3:])
	})
}

// IsSensitiveKey reports whether a field with this name holds a credential.
func IsSensitiveKey(key string) bool {
	k := strings.ToLower(key)
	for _, part := range sensitiveKeyParts {
		if strings.Contains(k, part) {
			return true
		}
	}
	return false
}

// Value returns a copy of v with credential fields replaced and phone numbers
// masked, recursing into maps and slices decoded from JSON.
func Value(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			if IsSensitiveKey(k) {
				out[k] = Redacted
				continue
			}
			out[k] = Value(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = Value(val)
		}
		return out
	case string:
		return MaskPhones(t)
	default:
		return v
	}
}

// Path hides credential segments of a URL path. Tokens are 32 random bytes
// (43 base64url characters); IDs are 24 characters, so any segment of 32 or
// more characters is treated as a token.
func Path(p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		if len(s) >= 32 {
			segs[i] = Redacted
			continue
		}
		segs[i] = MaskPhones(s)
	}
	return strings.Join(segs, "/")
}
