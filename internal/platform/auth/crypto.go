package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math/big"

	domainauth "github.com/schedora/schedora/internal/domain/auth"
)

const crockfordUpper = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// GenerateOpaqueToken returns a 32-byte random base64url token and its SHA-256 hash.
func GenerateOpaqueToken() (token string, hash []byte, err error) {
	var raw [32]byte
	if _, err := io.ReadFull(rand.Reader, raw[:]); err != nil {
		return "", nil, fmt.Errorf("generate token: %w", err)
	}
	token = base64.RawURLEncoding.EncodeToString(raw[:])
	return token, HashToken(token), nil
}

// NextOpaqueToken derives the token that replaces current when the request
// with this idempotency key succeeds, and its hash. A replayed request can
// return the same token again although only hashes are stored; without the
// current token nobody can derive it.
func NextOpaqueToken(current, idempotencyKey string) (token string, hash []byte) {
	mac := hmac.New(sha256.New, []byte(current))
	_, _ = mac.Write([]byte("next-token:" + idempotencyKey))
	token = base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return token, HashToken(token)
}

// HashToken computes the SHA-256 digest of an opaque token string.
func HashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// GenerateRecoveryCodes creates n single-use recovery codes with per-row salts and SHA-256 hashes.
func GenerateRecoveryCodes(n int) (plain []string, hashes [][]byte, salts [][]byte, err error) {
	plain = make([]string, n)
	hashes = make([][]byte, n)
	salts = make([][]byte, n)
	for i := range n {
		var codeBytes [domainauth.RecoveryCodeLength]byte
		if _, err := io.ReadFull(rand.Reader, codeBytes[:]); err != nil {
			return nil, nil, nil, fmt.Errorf("generate recovery code: %w", err)
		}
		buf := make([]byte, domainauth.RecoveryCodeLength)
		for j, b := range codeBytes {
			buf[j] = crockfordUpper[b&31]
		}
		code := string(buf)
		salt := make([]byte, 16)
		if _, err := io.ReadFull(rand.Reader, salt); err != nil {
			return nil, nil, nil, fmt.Errorf("generate recovery salt: %w", err)
		}
		plain[i] = code
		salts[i] = salt
		hashes[i] = HashSaltedCode(salt, code)
	}
	return plain, hashes, salts, nil
}

// GenerateClaimCode returns a random 6-digit code with its salt and hash.
func GenerateClaimCode() (code string, salt, hash []byte, err error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", nil, nil, fmt.Errorf("generate claim code: %w", err)
	}
	salt = make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", nil, nil, fmt.Errorf("generate claim code salt: %w", err)
	}
	code = fmt.Sprintf("%06d", n.Int64())
	return code, salt, HashSaltedCode(salt, code), nil
}

// HashSaltedCode computes SHA-256(salt || normalizedCode).
func HashSaltedCode(salt []byte, code string) []byte {
	h := sha256.New()
	_, _ = h.Write(salt)
	_, _ = h.Write([]byte(code))
	return h.Sum(nil)
}

// MatchSaltedCode checks whether normalizedCode matches codeHash with salt in constant time.
func MatchSaltedCode(salt, codeHash []byte, normalizedCode string) bool {
	got := HashSaltedCode(salt, normalizedCode)
	return subtle.ConstantTimeCompare(got, codeHash) == 1
}

// ComputeHMAC returns HMAC-SHA256(key, data) for identity tombstones.
func ComputeHMAC(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(data))
	return mac.Sum(nil)
}

// IdentityHMACValue formats the canonical key string for an identity tombstone.
func IdentityHMACValue(provider domainauth.Provider, subject string) string {
	return string(provider) + ":" + subject
}

// EncryptSecret encrypts plaintext with AES-256-GCM (nonce prepended).
func EncryptSecret(key, plaintext []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, errors.New("auth: encryption key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("new aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("new gcm: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}
	return gcm.Seal(nonce, nonce, plaintext, nil), nil
}

// DecryptSecret decrypts an AES-256-GCM ciphertext created by EncryptSecret.
func DecryptSecret(key, ciphertext []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, errors.New("auth: encryption key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("new aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("new gcm: %w", err)
	}
	if len(ciphertext) < gcm.NonceSize() {
		return nil, errors.New("auth: ciphertext too short")
	}
	nonce, data := ciphertext[:gcm.NonceSize()], ciphertext[gcm.NonceSize():]
	pt, err := gcm.Open(nil, nonce, data, nil)
	if err != nil {
		return nil, fmt.Errorf("decrypt secret: %w", err)
	}
	return pt, nil
}
