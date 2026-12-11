package cache

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
)

func TestPATAuthL1CacheAndInvalidationMessages(t *testing.T) {
	EnableL1AuthCache(true)
	t.Cleanup(func() {
		EnableL1AuthCache(false)
	})

	SetPATAuthL1("hash-a", PATAuthL1Entry{
		UserID:        11,
		Username:      "alice",
		TenantID:      2,
		PlatformAdmin: false,
		Scopes:        []string{"system:user:list"},
		TokenID:       101,
		TokenExpiry:   time.Now().Add(time.Hour).UnixNano(),
	})
	SetPATAuthL1("hash-b", PATAuthL1Entry{
		UserID:   11,
		Username: "alice",
		TenantID: 2,
		Scopes:   []string{"*"},
		TokenID:  102,
	})
	SetPATAuthL1("hash-c", PATAuthL1Entry{
		UserID:   22,
		Username: "bob",
		TenantID: 1,
		Scopes:   []string{"*"},
		TokenID:  103,
	})

	got, ok := GetPATAuthL1("hash-a")
	if !ok || got.UserID != 11 || got.TokenID != 101 || len(got.Scopes) != 1 || got.Scopes[0] != "system:user:list" {
		t.Fatalf("unexpected PAT L1 hit: ok=%v entry=%+v", ok, got)
	}
	// Mutating returned slice must not corrupt cached entry.
	got.Scopes[0] = "tampered"
	got2, _ := GetPATAuthL1("hash-a")
	if got2.Scopes[0] != "system:user:list" {
		t.Fatalf("expected defensive copy of scopes, got %+v", got2.Scopes)
	}

	// Single PAT invalidation message evicts only hash-a.
	applyAuthInvalidationMessage("pat:hash-a")
	if _, ok := GetPATAuthL1("hash-a"); ok {
		t.Fatal("expected hash-a to be evicted after pat: message")
	}
	if _, ok := GetPATAuthL1("hash-b"); !ok {
		t.Fatal("expected hash-b to remain cached")
	}

	// User-scoped invalidation evicts remaining PATs for user 11 without touching user 22.
	applyAuthInvalidationMessage("pat-user:11")
	if _, ok := GetPATAuthL1("hash-b"); ok {
		t.Fatal("expected hash-b to be evicted after pat-user:11")
	}
	if _, ok := GetPATAuthL1("hash-c"); !ok {
		t.Fatal("expected user 22 hash-c to remain cached")
	}

	// Expired token expiry is never served.
	SetPATAuthL1("hash-expired", PATAuthL1Entry{
		UserID:      22,
		TokenID:     104,
		TokenExpiry: time.Now().Add(-time.Second).UnixNano(),
	})
	if _, ok := GetPATAuthL1("hash-expired"); ok {
		t.Fatal("expired PAT must not be cached or served")
	}
}

func TestPATAuthRedisL2CacheInvalidationAndNilSafety(t *testing.T) {
	// Nil Redis client must never panic on cache lookup, set, or invalidation.
	nilSvc := NewCacheServiceWithClient((*goredis.Client)(nil))
	if _, ok := nilSvc.GetPATAuthContext(context.Background(), "hash-nil"); ok {
		t.Fatal("expected miss with nil Redis client")
	}
	if err := nilSvc.SetPATAuthContext(context.Background(), "hash-nil", PATAuthL1Entry{UserID: 1, TokenID: 1}); err != nil {
		t.Fatalf("SetPATAuthContext nil client error = %v", err)
	}
	nilSvc.InvalidatePATContext(context.Background(), "hash-nil")
	nilSvc.InvalidateUserPATsContext(context.Background(), 1)

	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	defer mr.Close()
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	defer rdb.Close()

	cs := NewCacheServiceWithClient(rdb)
	ctx := context.Background()

	entry1 := PATAuthL1Entry{
		UserID:      31,
		Username:    "alice",
		TenantID:    2,
		Scopes:      []string{"ticket:read"},
		TokenID:     501,
		TokenExpiry: time.Now().Add(time.Hour).UnixNano(),
	}
	entry2 := PATAuthL1Entry{
		UserID:   31,
		Username: "alice",
		TenantID: 2,
		Scopes:   []string{"*"},
		TokenID:  502,
	}
	if err := cs.SetPATAuthContext(ctx, "hash-1", entry1); err != nil {
		t.Fatalf("SetPATAuthContext hash-1: %v", err)
	}
	if err := cs.SetPATAuthContext(ctx, "hash-2", entry2); err != nil {
		t.Fatalf("SetPATAuthContext hash-2: %v", err)
	}

	got, ok := cs.GetPATAuthContext(ctx, "hash-1")
	if !ok || got.UserID != 31 || got.TokenID != 501 || len(got.Scopes) != 1 || got.Scopes[0] != "ticket:read" {
		t.Fatalf("GetPATAuthContext(hash-1) = (%+v, %v)", got, ok)
	}

	// Single PAT invalidation clears Redis L2 key for hash-1 only.
	cs.InvalidatePATContext(ctx, "hash-1")
	if _, ok := cs.GetPATAuthContext(ctx, "hash-1"); ok {
		t.Fatal("expected hash-1 to be evicted from Redis L2")
	}
	if _, ok := cs.GetPATAuthContext(ctx, "hash-2"); !ok {
		t.Fatal("expected hash-2 to remain in Redis L2")
	}

	// User-scoped invalidation clears all remaining Redis L2 keys for user 31.
	cs.InvalidateUserPATsContext(ctx, 31)
	if _, ok := cs.GetPATAuthContext(ctx, "hash-2"); ok {
		t.Fatal("expected hash-2 to be evicted after InvalidateUserPATsContext")
	}
}
