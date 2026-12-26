package storage

import (
	"github.com/schedora/schedora/internal/platform"
	"github.com/schedora/schedora/internal/platform/clock"
)

// Open connects to the configured object store. The server writes to its
// internal address; links are signed for the one browsers use.
func Open(cfg platform.StorageConfig, clk clock.Clock) (*Client, error) {
	o := Options{
		PublicURL: cfg.Endpoint, Region: cfg.Region, Bucket: cfg.Bucket,
		AccessKey: cfg.AccessKey, SecretKey: cfg.SecretKey,
	}
	internal, err := NewPresigner(o, clk)
	if err != nil {
		return nil, err
	}
	if cfg.PublicURL != "" {
		o.PublicURL = cfg.PublicURL
	}
	public, err := NewPresigner(o, clk)
	if err != nil {
		return nil, err
	}
	return NewClient(internal, public), nil
}
