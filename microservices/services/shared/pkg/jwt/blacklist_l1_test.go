package jwt

import (
	"context"
	"testing"
	"time"
)

func TestBlacklistL1CacheLifecycle(t *testing.T) {
	t.Cleanup(func() {
		EnableBlacklistL1(false)
	})

	// Disabled by default -> always miss.
	EnableBlacklistL1(false)
	defaultBlacklistL1.set("jti-1", false, 10*time.Second)
	if _, hit := defaultBlacklistL1.get("jti-1"); hit {
		t.Fatal("expected L1 miss when disabled")
	}

	// Enabled -> negative and positive cache hits work and respect eviction/reset.
	EnableBlacklistL1(true)
	defaultBlacklistL1.set("jti-1", false, 10*time.Second)
	blacklisted, hit := defaultBlacklistL1.get("jti-1")
	if !hit || blacklisted {
		t.Fatalf("expected negative L1 hit, got blacklisted=%v hit=%v", blacklisted, hit)
	}

	MarkTokenIDBlacklistedL1("jti-1", time.Minute)
	blacklisted, hit = defaultBlacklistL1.get("jti-1")
	if !hit || !blacklisted {
		t.Fatalf("expected positive L1 hit after mark, got blacklisted=%v hit=%v", blacklisted, hit)
	}

	EvictTokenIDL1("jti-1")
	if _, hit := defaultBlacklistL1.get("jti-1"); hit {
		t.Fatal("expected L1 miss after eviction")
	}

	MarkTokenIDBlacklistedL1("jti-2", time.Minute)
	ResetBlacklistL1()
	if _, hit := defaultBlacklistL1.get("jti-2"); hit {
		t.Fatal("expected L1 miss after reset")
	}
}

func TestBlacklistL1DoesNotInterceptCustomStore(t *testing.T) {
	t.Cleanup(func() {
		EnableBlacklistL1(false)
	})
	EnableBlacklistL1(true)
	MarkTokenIDBlacklistedL1("jti-custom", time.Minute)

	// Replacing store flushes L1 and bypasses redisTokenBlacklistStore completely.
	restore := SetTokenBlacklistStore(stubBlacklistStore{has: false})
	defer restore()

	if IsTokenIDBlacklistedContext(context.Background(), "jti-custom") {
		t.Fatal("expected custom store to return false without L1 interference")
	}
}

type stubBlacklistStore struct{ has bool }

func (s stubBlacklistStore) SetTokenID(context.Context, string, time.Duration) error { return nil }
func (s stubBlacklistStore) HasTokenID(context.Context, string) (bool, error)        { return s.has, nil }
