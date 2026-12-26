// Package push sends Web Push messages (RFC 8030, RFC 8291, VAPID) to the
// push services of browsers.
package push

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
)

const (
	// MaxPayload is the largest message sent (TSP §4.11).
	MaxPayload = 3 * 1024
	// Timeout is how long a push service may take to answer (TSP §6.3).
	Timeout = 10 * time.Second
	// FakeHost is the push service of development and tests. Requests to it go
	// to the configured fake; it is on no other environment's allowlist.
	FakeHost = "push.localhost"
)

// hosts are the push services of Chrome and Edge on Android, Firefox, Safari
// and Edge on Windows. The worker calls nothing else, so a made-up
// subscription cannot point it at an internal address (TSP §6.3). An entry
// that starts with a dot allows every name below it.
var hosts = []string{"fcm.googleapis.com", ".push.services.mozilla.com", ".push.apple.com", ".notify.windows.com"}

// ErrEndpoint is returned for an endpoint outside the allowlist.
var ErrEndpoint = errors.New("push: endpoint is not a known push service")

// Endpoints decides which endpoints are acceptable.
type Endpoints struct {
	// AllowFake admits FakeHost, in development and tests only.
	AllowFake bool
}

// Check returns ErrEndpoint unless raw is an https address of a push service.
func (e Endpoints) Check(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.Fragment != "" {
		return ErrEndpoint
	}
	host := strings.ToLower(u.Hostname())
	if e.AllowFake && host == FakeHost {
		return nil
	}
	for _, h := range hosts {
		if host == h || (strings.HasPrefix(h, ".") && strings.HasSuffix(host, h)) {
			return nil
		}
	}
	return ErrEndpoint
}

// CheckKeys returns an error unless the two keys of a subscription can be
// encrypted to: a P-256 point and a 16 byte secret, base64url.
func CheckKeys(p256dh, authSecret string) error {
	point, err := decode(p256dh)
	if err != nil {
		return fmt.Errorf("push: p256dh: %w", err)
	}
	if _, err := ecdh.P256().NewPublicKey(point); err != nil {
		return fmt.Errorf("push: p256dh: %w", err)
	}
	secret, err := decode(authSecret)
	if err != nil {
		return fmt.Errorf("push: auth: %w", err)
	}
	if len(secret) != 16 {
		return errors.New("push: auth must be 16 bytes")
	}
	return nil
}

func decode(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

// Keys is a VAPID key pair, base64url.
type Keys struct {
	Public  string
	Private string
}

// Check returns an error unless the two keys belong together.
func (k Keys) Check() error {
	raw, err := decode(k.Private)
	if err != nil {
		return errors.New("push: VAPID private key must be base64url")
	}
	private, err := ecdh.P256().NewPrivateKey(raw)
	if err != nil {
		return errors.New("push: VAPID private key is not a P-256 key")
	}
	public, err := decode(k.Public)
	if err != nil || !bytes.Equal(public, private.PublicKey().Bytes()) {
		return errors.New("push: VAPID public key does not match the private key")
	}
	return nil
}

// DeriveKeys returns the key pair that belongs to seed. Development uses it so
// that the API and the worker agree without a key in the repository.
func DeriveKeys(seed []byte) (Keys, error) {
	for i := range byte(255) {
		mac := hmac.New(sha256.New, seed)
		_, _ = mac.Write([]byte{'v', 'a', 'p', 'i', 'd', i})
		// Almost every 32 byte value is a valid key; the rest are skipped.
		if private, err := ecdh.P256().NewPrivateKey(mac.Sum(nil)); err == nil {
			return Keys{
				Public:  base64.RawURLEncoding.EncodeToString(private.PublicKey().Bytes()),
				Private: base64.RawURLEncoding.EncodeToString(private.Bytes()),
			}, nil
		}
	}
	return Keys{}, errors.New("push: no key for this seed")
}

// Config configures a Client.
type Config struct {
	Keys Keys
	// Subject is the contact push services may use: a mailto: or https: URL.
	Subject string
	// FakeURL receives requests to FakeHost; empty outside development.
	FakeURL string
}

// Client sends pushes.
type Client struct {
	cfg       Config
	endpoints Endpoints
	http      *http.Client
}

// NewClient returns a client, or an error for keys that cannot work.
func NewClient(cfg Config) (*Client, error) {
	if err := cfg.Keys.Check(); err != nil {
		return nil, err
	}
	var transport http.RoundTripper = &http.Transport{
		ForceAttemptHTTP2: true, MaxIdleConnsPerHost: 16, IdleConnTimeout: 90 * time.Second,
		TLSHandshakeTimeout: 5 * time.Second,
	}
	if cfg.FakeURL != "" {
		fake, err := url.Parse(cfg.FakeURL)
		if err != nil {
			return nil, fmt.Errorf("push: fake URL: %w", err)
		}
		transport = fakeTransport{to: fake, next: transport}
	}
	// The library adds the scheme itself.
	cfg.Subject = strings.TrimPrefix(cfg.Subject, "mailto:")
	return &Client{
		cfg: cfg, endpoints: Endpoints{AllowFake: cfg.FakeURL != ""},
		http: &http.Client{
			Transport: transport, Timeout: Timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// Subscription is one browser.
type Subscription struct {
	Endpoint string
	P256dh   string
	Auth     string
}

// Options says how a push service should treat a message.
type Options struct {
	// Topic replaces an undelivered message with the same topic.
	Topic string
	High  bool
	TTL   time.Duration
}

// Send delivers one message and returns the push service's status, or 0 with
// an error when there was no answer. The error never names the endpoint, which
// is a secret address.
func (c *Client) Send(ctx context.Context, s Subscription, payload []byte, o Options) (int, error) {
	if len(payload) > MaxPayload {
		return http.StatusRequestEntityTooLarge, fmt.Errorf("push: payload of %d bytes", len(payload))
	}
	if err := c.endpoints.Check(s.Endpoint); err != nil {
		return http.StatusForbidden, err
	}
	urgency := webpush.UrgencyNormal
	if o.High {
		urgency = webpush.UrgencyHigh
	}
	resp, err := webpush.SendNotificationWithContext(ctx, payload,
		&webpush.Subscription{Endpoint: s.Endpoint, Keys: webpush.Keys{P256dh: s.P256dh, Auth: s.Auth}},
		&webpush.Options{
			HTTPClient: c.http, Subscriber: c.cfg.Subject, Topic: o.Topic, TTL: int(o.TTL / time.Second), Urgency: urgency,
			VAPIDPublicKey: c.cfg.Keys.Public, VAPIDPrivateKey: c.cfg.Keys.Private,
		})
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return 0, fmt.Errorf("push: no answer: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16*1024))
	return resp.StatusCode, nil
}

type fakeTransport struct {
	to   *url.URL
	next http.RoundTripper
}

func (t fakeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Hostname() == FakeHost {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host, r.Host = t.to.Scheme, t.to.Host, t.to.Host
	}
	return t.next.RoundTrip(r)
}
