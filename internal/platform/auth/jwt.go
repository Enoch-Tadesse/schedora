// Package auth implements JWT issuance/verification, encryption, hashing, and TOTP.
package auth

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	domainauth "github.com/schedora/schedora/internal/domain/auth"
)

// AccessClaims are the claims carried in the sch_at JWT (TSP §4.1).
type AccessClaims struct {
	Sub  string `json:"sub"`
	Sid  string `json:"sid"`
	Role string `json:"role"`
	MFA  *int64 `json:"mfa,omitempty"`
	Iat  int64  `json:"iat"`
	Exp  int64  `json:"exp"`
}

// MFATime returns the MFA verification timestamp when present.
func (c AccessClaims) MFATime() *time.Time {
	if c.MFA == nil {
		return nil
	}
	t := time.Unix(*c.MFA, 0).UTC()
	return &t
}

type jwtHeader struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
	Kid string `json:"kid"`
}

// ErrInvalidToken is returned when an access JWT fails parsing, signature, or expiry checks.
var ErrInvalidToken = errors.New("auth: invalid token")

// JWTManager signs and verifies EdDSA access tokens with key rotation support (kid).
type JWTManager struct {
	activePriv ed25519.PrivateKey
	activeKid  string
	pubByKid   map[string]ed25519.PublicKey
}

// NewJWTManager creates a JWTManager with the active signing key and optional
// previous public keys still accepted during key rotation.
func NewJWTManager(active ed25519.PrivateKey, previous ...ed25519.PublicKey) (*JWTManager, error) {
	if len(active) != ed25519.PrivateKeySize {
		return nil, errors.New("auth: active Ed25519 private key is invalid")
	}
	pub := active.Public().(ed25519.PublicKey)
	activeKid := KeyID(pub)
	pubs := map[string]ed25519.PublicKey{activeKid: pub}
	for _, p := range previous {
		if len(p) == ed25519.PublicKeySize {
			pubs[KeyID(p)] = p
		}
	}
	return &JWTManager{
		activePriv: active,
		activeKid:  activeKid,
		pubByKid:   pubs,
	}, nil
}

// KeyID computes a short stable key identifier from an Ed25519 public key.
func KeyID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return base64.RawURLEncoding.EncodeToString(sum[:8])
}

// ActiveKid returns the active signing key's kid header value.
func (m *JWTManager) ActiveKid() string { return m.activeKid }

// SignAccess creates a 10-minute EdDSA JWT for the user and session.
func (m *JWTManager) SignAccess(userID, sessionID, role string, mfaVerifiedAt *time.Time, now time.Time) (string, error) {
	utc := now.UTC()
	claims := AccessClaims{
		Sub:  userID,
		Sid:  sessionID,
		Role: role,
		Iat:  utc.Unix(),
		Exp:  utc.Add(domainauth.AccessTokenTTL).Unix(),
	}
	if mfaVerifiedAt != nil {
		ts := mfaVerifiedAt.UTC().Unix()
		claims.MFA = &ts
	}
	hdrBytes, err := json.Marshal(jwtHeader{Alg: "EdDSA", Typ: "JWT", Kid: m.activeKid})
	if err != nil {
		return "", fmt.Errorf("marshal jwt header: %w", err)
	}
	clmBytes, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("marshal jwt claims: %w", err)
	}
	signingInput := base64.RawURLEncoding.EncodeToString(hdrBytes) + "." + base64.RawURLEncoding.EncodeToString(clmBytes)
	sig := ed25519.Sign(m.activePriv, []byte(signingInput))
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// VerifyAccess parses and validates a signed EdDSA JWT at now.
func (m *JWTManager) VerifyAccess(token string, now time.Time) (AccessClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return AccessClaims{}, ErrInvalidToken
	}
	hdrRaw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return AccessClaims{}, ErrInvalidToken
	}
	var hdr jwtHeader
	if err := json.Unmarshal(hdrRaw, &hdr); err != nil || hdr.Alg != "EdDSA" || hdr.Kid == "" {
		return AccessClaims{}, ErrInvalidToken
	}
	pub, ok := m.pubByKid[hdr.Kid]
	if !ok {
		return AccessClaims{}, ErrInvalidToken
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return AccessClaims{}, ErrInvalidToken
	}
	signingInput := parts[0] + "." + parts[1]
	if !ed25519.Verify(pub, []byte(signingInput), sig) {
		return AccessClaims{}, ErrInvalidToken
	}
	clmRaw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return AccessClaims{}, ErrInvalidToken
	}
	var claims AccessClaims
	if err := json.Unmarshal(clmRaw, &claims); err != nil {
		return AccessClaims{}, ErrInvalidToken
	}
	if claims.Sub == "" || claims.Sid == "" || now.UTC().Unix() >= claims.Exp {
		return AccessClaims{}, ErrInvalidToken
	}
	return claims, nil
}
