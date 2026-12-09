package cache

import (
	"testing"
	"time"

	jwtpkg "github.com/go-admin-kit/services/shared/pkg/jwt"
)

func TestAuthL1CacheAndInvalidationMessages(t *testing.T) {
	t.Cleanup(func() {
		EnableL1AuthCache(false)
		jwtpkg.EnableBlacklistL1(false)
	})

	EnableL1AuthCache(true)
	jwtpkg.EnableBlacklistL1(true)

	defaultAuthL1.setPermHeader(42, "system:user:list,system:role:list")
	defaultAuthL1.setRoles(42, []string{"admin"})
	defaultAuthL1.setPermHeader(99, "*")

	if h, ok := defaultAuthL1.getPermHeader(42); !ok || h != "system:user:list,system:role:list" {
		t.Fatalf("unexpected perm header hit: ok=%v header=%q", ok, h)
	}
	if roles, ok := defaultAuthL1.getRoles(42); !ok || len(roles) != 1 || roles[0] != "admin" {
		t.Fatalf("unexpected roles hit: ok=%v roles=%v", ok, roles)
	}

	// Targeted user invalidation evicts only user 42, preserving user 99.
	applyAuthInvalidationMessage("perm:42")
	if _, ok := defaultAuthL1.getPermHeader(42); ok {
		t.Fatal("expected user 42 perm header evicted")
	}
	if _, ok := defaultAuthL1.getRoles(42); ok {
		t.Fatal("expected user 42 roles evicted")
	}
	if h, ok := defaultAuthL1.getPermHeader(99); !ok || h != "*" {
		t.Fatalf("expected user 99 preserved, got ok=%v header=%q", ok, h)
	}

	// Broadcast perm-all flushes remaining entries.
	applyAuthInvalidationMessage("perm-all")
	if _, ok := defaultAuthL1.getPermHeader(99); ok {
		t.Fatal("expected perm-all to flush user 99")
	}

	// JTI invalidation marks token blacklisted and jti-del removes it.
	jwtpkg.MarkTokenIDBlacklistedL1("tok-a", time.Minute)
	applyAuthInvalidationMessage("jti:tok-b")
	applyAuthInvalidationMessage("jti-del:tok-a")
	applyAuthInvalidationMessage("clear")
}
