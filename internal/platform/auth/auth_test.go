package auth_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	domainauth "github.com/schedora/schedora/internal/domain/auth"
	"github.com/schedora/schedora/internal/platform/auth"
)

func TestJWTManagerSignVerifyAndRotation(t *testing.T) {
	t.Parallel()
	pubOld, privOld, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, privNew, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	oldMgr, err := auth.NewJWTManager(privOld)
	if err != nil {
		t.Fatal(err)
	}
	rotatedMgr, err := auth.NewJWTManager(privNew, pubOld)
	if err != nil {
		t.Fatal(err)
	}
	newOnlyMgr, err := auth.NewJWTManager(privNew)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	mfaAt := now.Add(-5 * time.Minute)
	tok, err := oldMgr.SignAccess("usr_1", "sess_1", "customer", &mfaAt, now)
	if err != nil {
		t.Fatalf("SignAccess: %v", err)
	}

	claims, err := rotatedMgr.VerifyAccess(tok, now.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("VerifyAccess with previous key: %v", err)
	}
	if claims.Sub != "usr_1" || claims.Sid != "sess_1" || claims.Role != "customer" {
		t.Fatalf("unexpected claims: %+v", claims)
	}
	if claims.MFATime() == nil || !claims.MFATime().Equal(mfaAt) {
		t.Fatalf("MFA timestamp = %v, want %v", claims.MFATime(), mfaAt)
	}

	if _, err := rotatedMgr.VerifyAccess(tok, now.Add(domainauth.AccessTokenTTL+time.Second)); err == nil {
		t.Fatal("expected expired JWT to fail")
	}
	if _, err := newOnlyMgr.VerifyAccess(tok, now); err == nil {
		t.Fatal("expected old key token to fail without previous public key")
	}
}

func TestCryptoHelpers(t *testing.T) {
	t.Parallel()
	tok1, hash1, err := auth.GenerateOpaqueToken()
	if err != nil {
		t.Fatal(err)
	}
	tok2, hash2, err := auth.GenerateOpaqueToken()
	if err != nil {
		t.Fatal(err)
	}
	if tok1 == tok2 || bytes.Equal(hash1, hash2) {
		t.Fatal("expected distinct random tokens")
	}
	if !bytes.Equal(hash1, auth.HashToken(tok1)) {
		t.Fatal("HashToken mismatch")
	}

	plain, hashes, salts, err := auth.GenerateRecoveryCodes(domainauth.RecoveryCodeCount)
	if err != nil {
		t.Fatal(err)
	}
	if len(plain) != 10 || len(hashes) != 10 || len(salts) != 10 {
		t.Fatalf("unexpected recovery counts: %d %d %d", len(plain), len(hashes), len(salts))
	}
	if !auth.MatchSaltedCode(salts[0], hashes[0], plain[0]) {
		t.Fatal("expected recovery code to verify")
	}
	if auth.MatchSaltedCode(salts[0], hashes[0], "WRONG00000") {
		t.Fatal("expected wrong recovery code to fail")
	}

	encKey := make([]byte, 32)
	_, _ = rand.Read(encKey)
	ct, err := auth.EncryptSecret(encKey, []byte("JBSWY3DPEHPK3PXP"))
	if err != nil {
		t.Fatal(err)
	}
	pt, err := auth.DecryptSecret(encKey, ct)
	if err != nil || string(pt) != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("DecryptSecret = (%q, %v)", pt, err)
	}
	ct[len(ct)-1] ^= 0xff
	if _, err := auth.DecryptSecret(encKey, ct); err == nil {
		t.Fatal("expected tampered ciphertext to fail")
	}
}

func TestValidateTOTPCodeDriftAndMatchedStep(t *testing.T) {
	t.Parallel()
	key, err := auth.GenerateTOTPKey("owner@example.com")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 6, 1, 12, 0, 15, 0, time.UTC)

	codePrev, err := totp.GenerateCode(key.SecretBase32, now.Add(-30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	step, ok := auth.ValidateTOTPCode(codePrev, key.SecretBase32, now)
	if !ok {
		t.Fatal("expected -1 step TOTP code to validate")
	}
	if wantStep := now.Unix()/30 - 1; step != wantStep {
		t.Fatalf("matchedStep = %d, want %d", step, wantStep)
	}

	codeTooOld, err := totp.GenerateCode(key.SecretBase32, now.Add(-60*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := auth.ValidateTOTPCode(codeTooOld, key.SecretBase32, now); ok {
		t.Fatal("expected -2 step TOTP code to be rejected")
	}
}
