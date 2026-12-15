// Package availcache stores computed availability in Redis (TSP §5.3).
//
// Entries live under avail:{staff_id}:{staff_cache_version}:{service_id}:
// {options_hash}:{local_date} for 30 seconds. The outbox worker increments
// staffver:{staff_id} after every change that affects a staff member's time,
// which makes older entries unreachable. The cache is an optimization only:
// every error is returned so callers can fall back to PostgreSQL, and booking
// transactions never read it.
package availcache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// TTL is how long an entry lives.
const TTL = 30 * time.Second

// Timeout bounds each Redis round trip, so an outage costs little latency.
const Timeout = 200 * time.Millisecond

// Cache reads and writes availability entries and staff versions.
type Cache struct {
	rdb    redis.UniversalClient
	prefix string
}

// New returns a cache whose keys start with prefix (empty in production; tests
// isolate themselves with a unique prefix).
func New(rdb redis.UniversalClient, prefix string) *Cache {
	return &Cache{rdb: rdb, prefix: prefix}
}

// OptionsHash identifies a set of option IDs independent of order.
func OptionsHash(optionIDs []string) string {
	if len(optionIDs) == 0 {
		return "none"
	}
	ids := slices.Clone(optionIDs)
	slices.Sort(ids)
	sum := sha256.Sum256([]byte(strings.Join(slices.Compact(ids), ",")))
	return hex.EncodeToString(sum[:8])
}

// VersionKey is the Redis key of a staff member's cache version.
func (c *Cache) VersionKey(staffID string) string { return c.prefix + "staffver:" + staffID }

// Key is the Redis key of one staff member's slots for one service, option set
// and local date.
func (c *Cache) Key(staffID string, version int64, serviceID, optionsHash, localDate string) string {
	return c.prefix + "avail:" + staffID + ":" + strconv.FormatInt(version, 10) + ":" + serviceID + ":" + optionsHash + ":" + localDate
}

// Versions returns the cache version of each staff member; a missing version
// is 0.
func (c *Cache) Versions(ctx context.Context, staffIDs []string) (map[string]int64, error) {
	out := make(map[string]int64, len(staffIDs))
	if len(staffIDs) == 0 {
		return out, nil
	}
	keys := make([]string, len(staffIDs))
	for i, s := range staffIDs {
		keys[i] = c.VersionKey(s)
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	vals, err := c.rdb.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, fmt.Errorf("availcache: read versions: %w", err)
	}
	for i, v := range vals {
		out[staffIDs[i]] = 0
		s, ok := v.(string)
		if !ok {
			continue
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("availcache: version of %s: %w", staffIDs[i], err)
		}
		out[staffIDs[i]] = n
	}
	return out, nil
}

// GetMany returns the entries found among keys.
func (c *Cache) GetMany(ctx context.Context, keys []string) (map[string][]byte, error) {
	out := make(map[string][]byte, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	vals, err := c.rdb.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, fmt.Errorf("availcache: read entries: %w", err)
	}
	for i, v := range vals {
		if s, ok := v.(string); ok {
			out[keys[i]] = []byte(s)
		}
	}
	return out, nil
}

// SetMany writes entries with the TTL in one pipeline.
func (c *Cache) SetMany(ctx context.Context, entries map[string][]byte) error {
	if len(entries) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	_, err := c.rdb.Pipelined(ctx, func(p redis.Pipeliner) error {
		for k, v := range entries {
			p.Set(ctx, k, v, TTL)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("availcache: write entries: %w", err)
	}
	return nil
}

// Bump increments the cache version of each staff member (the cache.bump
// outbox handler).
func (c *Cache) Bump(ctx context.Context, staffIDs []string) error {
	if len(staffIDs) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	cmds, err := c.rdb.Pipelined(ctx, func(p redis.Pipeliner) error {
		for _, s := range staffIDs {
			p.Incr(ctx, c.VersionKey(s))
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("availcache: bump versions: %w", err)
	}
	var errs []error
	for _, cmd := range cmds {
		errs = append(errs, cmd.Err())
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("availcache: bump versions: %w", err)
	}
	return nil
}
