package auth

import (
	"fmt"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
)

const totpPeriodSeconds = 30

// TOTPKey holds a generated TOTP secret and its otpauth URI.
type TOTPKey struct {
	SecretBase32 string
	OTPAuthURI   string
}

// GenerateTOTPKey creates a new RFC 6238 SHA-1 6-digit 30-second TOTP secret.
func GenerateTOTPKey(accountLabel string) (TOTPKey, error) {
	if accountLabel == "" {
		accountLabel = "account"
	}
	key, err := totp.Generate(totp.GenerateOpts{
		Issuer:      "Schedora",
		AccountName: accountLabel,
		Period:      totpPeriodSeconds,
		Digits:      otp.DigitsSix,
		Algorithm:   otp.AlgorithmSHA1,
	})
	if err != nil {
		return TOTPKey{}, fmt.Errorf("generate totp key: %w", err)
	}
	return TOTPKey{
		SecretBase32: key.Secret(),
		OTPAuthURI:   key.URL(),
	}, nil
}

// TOTPAuthURI rebuilds the otpauth URI for an already-generated secret.
func TOTPAuthURI(secretBase32, accountLabel string) (string, error) {
	if accountLabel == "" {
		accountLabel = "account"
	}
	raw, err := otp.NewKeyFromURL(fmt.Sprintf("otpauth://totp/Schedora:%s?secret=%s&issuer=Schedora&period=30&digits=6&algorithm=SHA1", accountLabel, secretBase32))
	if err != nil {
		return "", fmt.Errorf("build totp uri: %w", err)
	}
	return raw.URL(), nil
}

// ValidateTOTPCode checks code against secretBase32 with ±1 step drift at now.
// When valid, it returns the matched 30-second time step so callers can prevent
// code reuse within the same window.
func ValidateTOTPCode(code, secretBase32 string, now time.Time) (matchedStep int64, valid bool) {
	utc := now.UTC()
	baseStep := utc.Unix() / totpPeriodSeconds
	// Check offsets in order (-1, 0, +1) and return the matched step.
	for _, offset := range []int64{-1, 0, 1} {
		step := baseStep + offset
		t := time.Unix(step*totpPeriodSeconds, 0).UTC()
		ok, err := totp.ValidateCustom(code, secretBase32, t, totp.ValidateOpts{
			Period:    totpPeriodSeconds,
			Skew:      0,
			Digits:    otp.DigitsSix,
			Algorithm: otp.AlgorithmSHA1,
		})
		if err == nil && ok {
			return step, true
		}
	}
	return 0, false
}
