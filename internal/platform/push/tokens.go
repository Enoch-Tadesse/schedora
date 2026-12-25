package push

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Signer derives the tokens that travel inside encrypted pushes. The worker
// issues them and the API checks them, so both need the same key.
type Signer struct{ key []byte }

// NewSigner returns a signer. The key must be at least 32 bytes.
func NewSigner(key []byte) (*Signer, error) {
	if len(key) < 32 {
		return nil, errors.New("push: key must be at least 32 bytes")
	}
	return &Signer{key: append([]byte(nil), key...)}, nil
}

func (s *Signer) mac(purpose, value string) string {
	m := hmac.New(sha256.New, s.key)
	_, _ = m.Write([]byte(purpose + "\x00" + value))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// Receipt returns the token with which a device confirms that it showed a
// delivery.
func (s *Signer) Receipt(deliveryID string, expires time.Time) string {
	body := deliveryID + "." + strconv.FormatInt(expires.Unix(), 10)
	return body + "." + s.mac("receipt", body)
}

// CheckReceipt returns the delivery a live receipt token belongs to.
func (s *Signer) CheckReceipt(token string, now time.Time) (deliveryID string, ok bool) {
	i := strings.LastIndexByte(token, '.')
	if i < 0 || !hmac.Equal([]byte(token[i+1:]), []byte(s.mac("receipt", token[:i]))) {
		return "", false
	}
	deliveryID, expires, _ := strings.Cut(token[:i], ".")
	at, err := strconv.ParseInt(expires, 10, 64)
	return deliveryID, err == nil && now.Unix() < at
}

// ManageToken returns the manage-link token a reminder carries. Every device
// and every retry gets the same one, although only its hash is stored.
func (s *Signer) ManageToken(notificationID string) string { return s.mac("manage", notificationID) }
