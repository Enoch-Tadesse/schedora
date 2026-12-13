// Package idempotency holds the pure rules of Idempotency-Key handling (TSP §5.6).
package idempotency

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// Key length bounds and lifetime.
const (
	MinKeyLength = 8
	MaxKeyLength = 128
	TTL          = 24 * time.Hour
)

// ErrInvalidBody is returned when a non-empty body is not a single JSON value.
var ErrInvalidBody = errors.New("idempotency: body is not valid JSON")

// ValidKey reports whether a client key has an allowed length.
func ValidKey(key string) bool {
	return len(key) >= MinKeyLength && len(key) <= MaxKeyLength
}

// Storable reports whether a response with this status is stored and replayed:
// 2xx, 409 and 422. Every other outcome rolls the key back.
func Storable(status int) bool {
	return (status >= 200 && status < 300) || status == 409 || status == 422
}

// PayloadHash is SHA-256 over the method, the full request path (with path IDs
// and query) and the canonical JSON body, separated by newlines.
func PayloadHash(method, path string, body []byte) ([]byte, error) {
	canon, err := CanonicalJSON(body)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	h.Write([]byte(method))
	h.Write([]byte{'\n'})
	h.Write([]byte(path))
	h.Write([]byte{'\n'})
	h.Write(canon)
	return h.Sum(nil), nil
}

// CanonicalJSON re-encodes body with sorted object keys and no insignificant
// whitespace. Numbers keep their literal form. An empty or all-whitespace body
// canonicalizes to nothing.
func CanonicalJSON(body []byte) ([]byte, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidBody, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, ErrInvalidBody
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	// encoding/json writes map keys in sorted order.
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("idempotency: encode canonical body: %w", err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte{'\n'}), nil
}
