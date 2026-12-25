package push

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestEndpoints_AllowOnlyPushServices(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]bool{
		"https://fcm.googleapis.com/fcm/send/abc":                true,
		"https://updates.push.services.mozilla.com/wpush/v2/abc": true,
		"https://web.push.apple.com/abc":                         true,
		"https://wns2-par02p.notify.windows.com/w/?token=abc":    true,
		"https://FCM.googleapis.com/fcm/send/abc":                true,
		"http://fcm.googleapis.com/fcm/send/abc":                 false,
		"https://fcm.googleapis.com:8443/abc":                    false,
		"https://fcm.googleapis.com@127.0.0.1/abc":               false,
		"https://fcm.googleapis.com.evil.example/abc":            false,
		"https://evilpush.apple.com/abc":                         false,
		"https://push.apple.com.evil.example/abc":                false,
		"https://127.0.0.1/abc":                                  false,
		"https://[::1]/abc":                                      false,
		"https://169.254.169.254/latest/meta-data":               false,
		"https://" + FakeHost + "/abc":                           false,
		"file:///etc/passwd":                                     false,
		"":                                                       false,
	} {
		if err := (Endpoints{}).Check(raw); (err == nil) != want {
			t.Errorf("Check(%q) = %v", raw, err)
		}
	}
	if err := (Endpoints{AllowFake: true}).Check("https://" + FakeHost + "/abc"); err != nil {
		t.Errorf("the fake in development: %v", err)
	}
}

func TestKeys(t *testing.T) {
	t.Parallel()
	a, err := DeriveKeys([]byte("seed"))
	if err != nil || a.Check() != nil {
		t.Fatalf("derived keys = %v, %v", err, a.Check())
	}
	if b, _ := DeriveKeys([]byte("seed")); a != b {
		t.Error("one seed gave two pairs")
	}
	other, _ := DeriveKeys([]byte("other"))
	if (Keys{Public: other.Public, Private: a.Private}).Check() == nil || (Keys{}).Check() == nil {
		t.Error("accepted keys that do not belong together")
	}
}

func TestSigner_Receipt(t *testing.T) {
	t.Parallel()
	s, err := NewSigner(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	tok := s.Receipt("pdl_1", now.Add(time.Hour))
	if got, ok := s.CheckReceipt(tok, now); !ok || got != "pdl_1" {
		t.Errorf("own token = %q, %v", got, ok)
	}
	if _, ok := s.CheckReceipt(tok, now.Add(time.Hour)); ok {
		t.Error("accepted an expired token")
	}
	key := make([]byte, 32)
	key[0] = 1
	stranger, _ := NewSigner(key)
	for _, bad := range []string{"", ".", "..", "pdl_1", stranger.Receipt("pdl_1", now.Add(time.Hour)), strings.Replace(tok, "pdl_1", "pdl_2", 1), s.ManageToken("pdl_1")} {
		if _, ok := s.CheckReceipt(bad, now); ok {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, err := NewSigner(make([]byte, 31)); err == nil {
		t.Error("accepted a short key")
	}
}

type device struct {
	key  *ecdh.PrivateKey
	auth []byte
}

func newDevice(t *testing.T) (device, Subscription) {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	secret := make([]byte, 16)
	_, _ = rand.Read(secret)
	enc := base64.RawURLEncoding.EncodeToString
	return device{key, secret}, Subscription{
		Endpoint: "https://" + FakeHost + "/send/1", P256dh: enc(key.PublicKey().Bytes()), Auth: enc(secret),
	}
}

// open decrypts an aes128gcm body as RFC 8291 describes, on its own code path.
func (d device) open(t *testing.T, body []byte) string {
	t.Helper()
	salt, idLen := body[:16], int(body[20])
	sender, cipherText := body[21:21+idLen], body[21+idLen:]
	pub, err := ecdh.P256().NewPublicKey(sender)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := d.key.ECDH(pub)
	if err != nil {
		t.Fatal(err)
	}
	derive := func(secret, salt []byte, info string, n int) []byte {
		out, err := hkdf.Key(sha256.New, secret, salt, info, n)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	ikm := derive(shared, d.auth, "WebPush: info\x00"+string(d.key.PublicKey().Bytes())+string(sender), 32)
	block, err := aes.NewCipher(derive(ikm, salt, "Content-Encoding: aes128gcm\x00", 16))
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := gcm.Open(nil, derive(ikm, salt, "Content-Encoding: nonce\x00", 12), cipherText, nil)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(strings.TrimRight(string(plain), "\x00"), "\x02")
}

func TestClient_Send(t *testing.T) {
	t.Parallel()
	var got http.Header
	var body []byte
	status := http.StatusCreated
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		body, _ = io.ReadAll(r.Body)
		if status == http.StatusFound {
			w.Header().Set("Location", "http://127.0.0.1:1/")
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	keys, _ := DeriveKeys([]byte("seed"))
	c, err := NewClient(Config{Keys: keys, Subject: "mailto:ops@example.com", FakeURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	dev, sub := newDevice(t)
	ctx := context.Background()
	if n, err := c.Send(ctx, sub, []byte(`{"title":"ሰላም"}`), Options{Topic: "abc", High: true, TTL: 90 * time.Minute}); n != 201 || err != nil {
		t.Fatalf("Send = %d, %v", n, err)
	}
	if s := dev.open(t, body); s != `{"title":"ሰላም"}` {
		t.Errorf("the device reads %q", s)
	}
	if got.Get("Topic") != "abc" || got.Get("Urgency") != "high" || got.Get("TTL") != "5400" || got.Get("Content-Encoding") != "aes128gcm" {
		t.Errorf("headers = %v", got)
	}
	claims, _ := base64.RawURLEncoding.DecodeString(strings.Split(got.Get("Authorization"), ".")[1])
	if !strings.Contains(string(claims), `"mailto:ops@example.com"`) || !strings.Contains(string(claims), `"https://`+FakeHost+`"`) {
		t.Errorf("VAPID claims = %s", claims)
	}

	// A redirect is an answer like any other, never followed.
	status = http.StatusFound
	if n, err := c.Send(ctx, sub, []byte("x"), Options{}); n != 302 || err != nil {
		t.Errorf("redirect = %d, %v", n, err)
	}
	if n, err := c.Send(ctx, sub, make([]byte, MaxPayload+1), Options{}); n != 413 || err == nil {
		t.Errorf("large payload = %d, %v", n, err)
	}
	sub.Endpoint = srv.URL
	if _, err := c.Send(ctx, sub, []byte("x"), Options{}); !errors.Is(err, ErrEndpoint) {
		t.Errorf("internal address = %v", err)
	}
	srv.Close()
	sub.Endpoint = "https://" + FakeHost + "/send/secret-address"
	if n, err := c.Send(ctx, sub, []byte("x"), Options{}); n != 0 || err == nil || strings.Contains(err.Error(), "secret-address") {
		t.Errorf("no answer = %d, %v", n, err)
	}
}

func TestCheckKeys(t *testing.T) {
	t.Parallel()
	_, sub := newDevice(t)
	if err := CheckKeys(sub.P256dh, sub.Auth); err != nil {
		t.Error(err)
	}
	for _, bad := range [][2]string{{"", sub.Auth}, {sub.Auth, sub.Auth}, {sub.P256dh, ""}, {sub.P256dh, "abc"}, {"%%", sub.Auth}} {
		if CheckKeys(bad[0], bad[1]) == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
