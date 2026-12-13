// Package cursor encodes opaque, signed, expiring keyset pagination cursors
// (TSP §4.1).
package cursor

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/schedora/schedora/internal/platform/clock"
)

// Limits for ?limit=.
const (
	DefaultLimit = 20
	MaxLimit     = 50
	// TTL is how long a cursor stays valid.
	TTL = 24 * time.Hour
)

var (
	// ErrInvalid is returned for a cursor that is malformed or not signed by us.
	ErrInvalid = errors.New("cursor: invalid")
	// ErrExpired is returned for a well-signed cursor older than TTL.
	ErrExpired = errors.New("cursor: expired")
	// ErrInvalidLimit is returned for a limit that is not a positive integer.
	ErrInvalidLimit = errors.New("cursor: invalid limit")
)

// Signer signs and verifies cursors with an HMAC-SHA256 key.
type Signer struct {
	key   []byte
	clock clock.Clock
}

// NewSigner returns a signer. The key must be at least 32 bytes.
func NewSigner(key []byte, c clock.Clock) (*Signer, error) {
	if len(key) < 32 {
		return nil, errors.New("cursor: key must be at least 32 bytes")
	}
	return &Signer{key: append([]byte(nil), key...), clock: c}, nil
}

type envelope struct {
	Position json.RawMessage `json:"p"`
	Expires  int64           `json:"e"`
}

// Encode signs position (any JSON-encodable keyset position).
func (s *Signer) Encode(position any) (string, error) {
	pos, err := json.Marshal(position)
	if err != nil {
		return "", fmt.Errorf("cursor: encode position: %w", err)
	}
	body, err := json.Marshal(envelope{Position: pos, Expires: s.clock.Now().Add(TTL).Unix()})
	if err != nil {
		return "", fmt.Errorf("cursor: encode: %w", err)
	}
	payload := base64.RawURLEncoding.EncodeToString(body)
	return payload + "." + base64.RawURLEncoding.EncodeToString(s.sign(payload)), nil
}

// Decode verifies token and unmarshals its position into dst.
func (s *Signer) Decode(token string, dst any) error {
	payload, sig, ok := strings.Cut(token, ".")
	if !ok {
		return ErrInvalid
	}
	gotSig, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(gotSig, s.sign(payload)) {
		return ErrInvalid
	}
	body, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return ErrInvalid
	}
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		return ErrInvalid
	}
	if !s.clock.Now().Before(time.Unix(env.Expires, 0)) {
		return ErrExpired
	}
	if err := json.Unmarshal(env.Position, dst); err != nil {
		return ErrInvalid
	}
	return nil
}

func (s *Signer) sign(payload string) []byte {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(payload))
	return m.Sum(nil)
}

// ParseLimit reads ?limit=: empty means DefaultLimit, values above MaxLimit
// are capped, anything else that is not a positive integer is an error.
func ParseLimit(raw string) (int, error) {
	if raw == "" {
		return DefaultLimit, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, ErrInvalidLimit
	}
	return min(n, MaxLimit), nil
}
