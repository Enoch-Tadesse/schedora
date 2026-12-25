package storage

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"time"
)

// putTTL is how long the server gives itself to start an upload.
const putTTL = time.Minute

// Client stores objects through the internal address of the object store and
// signs downloads for the address browsers use.
type Client struct {
	internal *Presigner
	public   *Presigner
	http     *http.Client
}

// NewClient returns a Client. Both signers must name the same bucket.
func NewClient(internal, public *Presigner) *Client {
	return &Client{internal: internal, public: public, http: &http.Client{Timeout: 30 * time.Second}}
}

// Put stores data under key.
func (c *Client) Put(ctx context.Context, key, contentType string, data []byte) error {
	return c.put(ctx, key, contentType, data, http.StatusOK)
}

// Get reads the object stored under key, at most limit bytes.
func (c *Client) Get(ctx context.Context, key string, limit int64) ([]byte, error) {
	url, err := c.internal.Presign(http.MethodGet, key, putTTL)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("storage: get %q: request not built", key)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		// The URL in this error is signed and must not reach a log.
		return nil, fmt.Errorf("storage: get %q: request failed", key)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("storage: get %q: status %d", key, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("storage: get %q: %w", key, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("storage: get %q: more than %d bytes", key, limit)
	}
	return data, nil
}

// CreateBucket makes the bucket unless it exists. Production buckets are made
// by the deployment; this is for local stacks and tests.
func (c *Client) CreateBucket(ctx context.Context) error {
	return c.put(ctx, "", "", nil, http.StatusOK, http.StatusConflict)
}

// PresignGet returns a download link valid for DownloadTTL.
func (c *Client) PresignGet(key string) (string, error) { return c.public.PresignGet(key) }

func (c *Client) put(ctx context.Context, key, contentType string, data []byte, accept ...int) error {
	url, err := c.internal.Presign(http.MethodPut, key, putTTL)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, url, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("storage: put %q: %w", key, err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		// The URL in this error is signed and must not reach a log.
		return fmt.Errorf("storage: put %q: request failed", key)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	for _, status := range accept {
		if resp.StatusCode == status {
			return nil
		}
	}
	return fmt.Errorf("storage: put %q: status %d", key, resp.StatusCode)
}
