package availcache_test

import (
	"context"
	"testing"

	"github.com/redis/go-redis/v9"

	"github.com/schedora/schedora/internal/platform/availcache"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/testutil"
)

func TestOptionsHash_IgnoresOrderAndDuplicates(t *testing.T) {
	a := availcache.OptionsHash([]string{"opt_b", "opt_a"})
	if b := availcache.OptionsHash([]string{"opt_a", "opt_b", "opt_a"}); a != b {
		t.Fatalf("hash depends on order: %s %s", a, b)
	}
	if availcache.OptionsHash(nil) != "none" || availcache.OptionsHash([]string{"opt_a"}) == a {
		t.Fatal("distinct option sets share a hash")
	}
}

func TestCache_BumpMakesOldKeysUnreachable(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{Addr: testutil.RedisAddr(t)})
	t.Cleanup(func() { _ = rdb.Close() })
	c := availcache.New(rdb, "t"+id.NewUUID()+":")
	ctx := context.Background()

	v, err := c.Versions(ctx, []string{"stf_a", "stf_b"})
	if err != nil || v["stf_a"] != 0 || v["stf_b"] != 0 {
		t.Fatalf("initial versions = %v, %v", v, err)
	}
	key := c.Key("stf_a", v["stf_a"], "svc_a", "none", "2026-06-02")
	if err := c.SetMany(ctx, map[string][]byte{key: []byte("[]")}); err != nil {
		t.Fatal(err)
	}
	if ttl := rdb.TTL(ctx, key).Val(); ttl <= 0 || ttl > availcache.TTL {
		t.Fatalf("ttl = %v, want at most %v", ttl, availcache.TTL)
	}
	if got, err := c.GetMany(ctx, []string{key}); err != nil || string(got[key]) != "[]" {
		t.Fatalf("GetMany = %v, %v", got, err)
	}

	if err := c.Bump(ctx, []string{"stf_a"}); err != nil {
		t.Fatal(err)
	}
	v, err = c.Versions(ctx, []string{"stf_a", "stf_b"})
	if err != nil || v["stf_a"] != 1 || v["stf_b"] != 0 {
		t.Fatalf("versions after bump = %v, %v", v, err)
	}
	if fresh := c.Key("stf_a", v["stf_a"], "svc_a", "none", "2026-06-02"); fresh == key {
		t.Fatal("bumped key equals the old one")
	} else if got, _ := c.GetMany(ctx, []string{fresh}); len(got) != 0 {
		t.Fatalf("new version already has an entry: %v", got)
	}
	if err := c.Bump(ctx, nil); err != nil {
		t.Fatal(err)
	}
}

func TestCache_ReturnsErrorsWhenRedisIsDown(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", DialerRetries: 1, MaxRetries: -1})
	t.Cleanup(func() { _ = rdb.Close() })
	c := availcache.New(rdb, "")
	ctx := context.Background()
	if _, err := c.Versions(ctx, []string{"stf_a"}); err == nil {
		t.Fatal("Versions must fail")
	}
	if _, err := c.GetMany(ctx, []string{"k"}); err == nil {
		t.Fatal("GetMany must fail")
	}
	if err := c.SetMany(ctx, map[string][]byte{"k": nil}); err == nil {
		t.Fatal("SetMany must fail")
	}
	if err := c.Bump(ctx, []string{"stf_a"}); err == nil {
		t.Fatal("Bump must fail")
	}
}
