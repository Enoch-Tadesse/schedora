package storage_test

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/storage"
	"github.com/schedora/schedora/internal/testutil"
)

// The example from the AWS SigV4 documentation, "Authenticating Requests:
// Using Query Parameters".
func TestPresign_MatchesAWSDocumentedExample(t *testing.T) {
	t.Parallel()
	p, err := storage.NewPresigner(storage.Options{
		PublicURL:     "https://s3.amazonaws.com",
		Region:        "us-east-1",
		Bucket:        "examplebucket",
		AccessKey:     "AKIAIOSFODNN7EXAMPLE",
		SecretKey:     "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		VirtualHosted: true,
	}, clock.NewFixed(time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.Presign("GET", "test.txt", 86400*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	const want = "https://examplebucket.s3.amazonaws.com/test.txt" +
		"?X-Amz-Algorithm=AWS4-HMAC-SHA256" +
		"&X-Amz-Credential=AKIAIOSFODNN7EXAMPLE%2F20130524%2Fus-east-1%2Fs3%2Faws4_request" +
		"&X-Amz-Date=20130524T000000Z&X-Amz-Expires=86400&X-Amz-SignedHeaders=host" +
		"&X-Amz-Signature=aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestPresignGet_ValidForFiveMinutes(t *testing.T) {
	t.Parallel()
	p, err := storage.NewPresigner(storage.Options{
		PublicURL: "http://localhost:9000", Bucket: "b", AccessKey: "a", SecretKey: "s",
	}, clock.NewFixed(time.Date(2027, 1, 15, 6, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := p.PresignGet("evidence/atc_1.jpg")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if u.Path != "/b/evidence/atc_1.jpg" {
		t.Errorf("path %q, want path-style /b/evidence/atc_1.jpg", u.Path)
	}
	if got := u.Query().Get("X-Amz-Expires"); got != "300" {
		t.Errorf("X-Amz-Expires = %s, want 300", got)
	}
}

func TestPresign_WorksAgainstMinIO(t *testing.T) {
	t.Parallel()
	endpoint := testutil.MinIOEndpoint(t)
	p, err := storage.NewPresigner(storage.Options{
		PublicURL: endpoint, Bucket: "presign-test", AccessKey: testutil.MinIOAccessKey, SecretKey: testutil.MinIOSecretKey,
	}, clock.System{})
	if err != nil {
		t.Fatal(err)
	}
	do := func(method, key, body string) *http.Response {
		t.Helper()
		u, err := p.Presign(method, key, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(method, u, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		return resp
	}
	if resp := do("PUT", "", ""); resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("create bucket: %d %s", resp.StatusCode, b)
	}
	if resp := do("PUT", "photos/a b.txt", "hello"); resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("upload: %d %s", resp.StatusCode, b)
	}
	get, err := p.PresignGet("photos/a b.txt")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(get) // #nosec G107 -- test URL
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != "hello" {
		t.Fatalf("download: %d %q", resp.StatusCode, body)
	}
}
