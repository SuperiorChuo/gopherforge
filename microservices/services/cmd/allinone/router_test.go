package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	authmod "github.com/go-admin-kit/services/auth/module"
	monitormod "github.com/go-admin-kit/services/monitor/module"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
)

type noopBlacklistStore struct{}

func (noopBlacklistStore) SetTokenID(context.Context, string, time.Duration) error { return nil }
func (noopBlacklistStore) HasTokenID(context.Context, string) (bool, error)        { return false, nil }

func TestParseModules(t *testing.T) {
	mods, err := ParseModules("core")
	if err != nil {
		t.Fatalf("ParseModules(core) failed: %v", err)
	}
	if len(mods) != 6 {
		t.Fatalf("expected 6 core modules, got %v", mods)
	}

	subset, err := ParseModules("auth, identity, auth")
	if err != nil {
		t.Fatalf("ParseModules subset failed: %v", err)
	}
	if len(subset) != 2 || subset[0] != "auth" || subset[1] != "identity" {
		t.Fatalf("unexpected subset: %v", subset)
	}

	if _, err := ParseModules("unknown"); err == nil {
		t.Fatal("expected error for unknown module")
	}
}

func TestParseCompatPorts(t *testing.T) {
	ports, err := parseCompatPorts("8081, 8082, 8080, 8082, 8083", 8080)
	if err != nil {
		t.Fatalf("parseCompatPorts failed: %v", err)
	}
	if len(ports) != 3 || ports[0] != 8081 || ports[1] != 8082 || ports[2] != 8083 {
		t.Fatalf("unexpected ports: %v", ports)
	}
	if _, err := parseCompatPorts("8081,notaport", 8080); err == nil {
		t.Fatal("expected error for invalid port")
	}
}

func TestAllInOneMountsAllCoreModulesWithoutPanic(t *testing.T) {
	gin.SetMode(gin.TestMode)
	restoreCfg := jwt.SetConfig(jwt.JWTConfig{
		Secret:            "test-allinone-secret-key-at-least-32-chars",
		Issuer:            "go-admin-kit",
		AccessTokenExpire: 3600,
	})
	defer restoreCfg()
	restoreStore := jwt.SetTokenBlacklistStore(noopBlacklistStore{})
	defer restoreStore()

	router := gin.New()
	mods, err := ParseModules("core")
	if err != nil {
		t.Fatalf("ParseModules: %v", err)
	}
	authmod.RegisterBeforeRateLimit(router, sharedapi.Dependencies{})
	monitormod.RegisterBeforeRateLimit(router, sharedapi.Dependencies{})
	if err := MountModules(router, sharedapi.Dependencies{}, mods); err != nil {
		t.Fatalf("MountModules failed: %v", err)
	}

	// Register a diagnostic route after MountModules to inspect in-process injected headers.
	router.GET("/api/v1/_test/whoami", func(c *gin.Context) {
		id, ok := gatewayauth.IdentityFromGinContext(c)
		if !ok {
			c.Status(http.StatusUnauthorized)
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"user_id":   id.UserID,
			"username":  id.Username,
			"tenant_id": id.TenantID,
		})
	})

	// 1. Unified health route answers 200.
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/health/live", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/v1/health/live, got %d", w.Code)
	}

	// 2. Spoofed X-Auth-* headers without a real token MUST be stripped (security parity with ForwardAuth).
	spoofReq := httptest.NewRequest(http.MethodGet, "/api/v1/_test/whoami", nil)
	spoofReq.Header.Set(gatewayauth.HeaderUserID, "1")
	spoofReq.Header.Set(gatewayauth.HeaderPermissions, "*")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, spoofReq)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected spoofed headers stripped -> 401, got %d", w.Code)
	}

	// 3. Valid Bearer JWT is verified in-process and populates X-Auth-* headers with zero HTTP hops.
	accessToken, _, err := jwt.GenerateTokenWithTenant(7, "alice", 3)
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}
	authReq := httptest.NewRequest(http.MethodGet, "/api/v1/_test/whoami", nil)
	authReq.Header.Set("Authorization", "Bearer "+accessToken)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, authReq)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid Bearer token, got %d body=%s", w.Code, w.Body.String())
	}

	// 4. External ForwardAuth compatibility endpoint (/internal/verify) works for remaining microservices.
	verifyReq := httptest.NewRequest(http.MethodGet, "/internal/verify", nil)
	verifyReq.Header.Set("Authorization", "Bearer "+accessToken)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, verifyReq)
	if w.Code != http.StatusOK || w.Header().Get(gatewayauth.HeaderUserID) != "7" {
		t.Fatalf("expected 200 + X-Auth-User-ID=7 on /internal/verify, got %d user=%q", w.Code, w.Header().Get(gatewayauth.HeaderUserID))
	}
}

func BenchmarkAllInOneInProcessAuth(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	restoreCfg := jwt.SetConfig(jwt.JWTConfig{
		Secret:            "bench-allinone-secret-key-at-least-32-chars",
		Issuer:            "go-admin-kit",
		AccessTokenExpire: 3600,
	})
	defer restoreCfg()
	restoreStore := jwt.SetTokenBlacklistStore(noopBlacklistStore{})
	defer restoreStore()

	router := gin.New()
	mods, err := ParseModules("core")
	if err != nil {
		b.Fatal(err)
	}
	if err := MountModules(router, sharedapi.Dependencies{}, mods); err != nil {
		b.Fatal(err)
	}
	router.GET("/api/v1/_bench/ping", func(c *gin.Context) {
		if _, ok := gatewayauth.IdentityFromGinContext(c); !ok {
			c.Status(http.StatusUnauthorized)
			return
		}
		c.Status(http.StatusOK)
	})

	accessToken, _, err := jwt.GenerateTokenWithTenant(1, "admin", 1)
	if err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/_bench/ping", nil)
			req.Header.Set("Authorization", "Bearer "+accessToken)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				b.Fatalf("unexpected status %d", w.Code)
			}
		}
	})
}
