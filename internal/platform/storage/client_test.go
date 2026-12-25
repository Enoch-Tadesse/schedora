package storage_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/storage"
	"github.com/schedora/schedora/internal/testutil"
)

func TestClient_StoresWithItsTypeAndSignsDownloads(t *testing.T) {
	t.Parallel()
	signer, err := storage.NewPresigner(storage.Options{
		PublicURL: testutil.MinIOEndpoint(t), Bucket: "client-test", AccessKey: testutil.MinIOAccessKey, SecretKey: testutil.MinIOSecretKey,
	}, clock.System{})
	if err != nil {
		t.Fatal(err)
	}
	c := storage.NewClient(signer, signer)
	ctx := context.Background()
	if err := c.Put(ctx, "evidence/a", "image/png", []byte("x")); err == nil {
		t.Error("stored in a missing bucket")
	}
	for range 2 { // the second finds the bucket there
		if err := c.CreateBucket(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Put(ctx, "evidence/a", "image/png", []byte("pixels")); err != nil {
		t.Fatal(err)
	}
	url, err := c.PresignGet("evidence/a")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(url) // #nosec G107 -- test URL
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "pixels" || resp.Header.Get("Content-Type") != "image/png" {
		t.Errorf("download = %q as %s", body, resp.Header.Get("Content-Type"))
	}
	if got, err := c.Get(ctx, "evidence/a", 6); err != nil || string(got) != "pixels" {
		t.Errorf("read back = %q, %v", got, err)
	}
	if _, err := c.Get(ctx, "evidence/a", 5); err == nil {
		t.Error("read more than the limit")
	}
	if _, err := c.Get(ctx, "evidence/missing", 6); err == nil || strings.Contains(err.Error(), "Signature") {
		t.Errorf("missing object = %v, want an error without the signed URL", err)
	}
	bare, err := http.Get(strings.SplitN(url, "?", 2)[0]) // #nosec G107 -- test URL
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bare.Body.Close() }()
	if bare.StatusCode != http.StatusForbidden {
		t.Errorf("unsigned download = %d, want 403", bare.StatusCode)
	}
}
