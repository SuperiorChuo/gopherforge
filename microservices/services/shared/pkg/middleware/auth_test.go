package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	jwtpkg "github.com/go-admin-kit/services/shared/pkg/jwt"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	redisstore "github.com/go-admin-kit/services/shared/pkg/redis"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	goredis "github.com/redis/go-redis/v9"
)

func setupSharedAuthTestEnv(t *testing.T) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("start miniredis: %v", err)
	}
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	prevRedis := redisstore.Client
	redisstore.Client = client
	t.Cleanup(func() {
		_ = client.Close()
		redisstore.Client = prevRedis
		jwtpkg.SetRedis(prevRedis)
		mr.Close()
	})

	jwtpkg.SetConfig(jwtpkg.JWTConfig{
		Secret:             "unit-test-shared-auth-secret-32chars!",
		Issuer:             "go-admin-kit-test",
		AccessTokenExpire:  3600,
		RefreshTokenExpire: 86400,
	})
	jwtpkg.SetRedis(client)
}

type stubAuthUsers struct {
	user  *model.User
	calls int
}

func (s *stubAuthUsers) GetUserWithRolesContext(_ context.Context, _ uint) (*model.User, error) {
	s.calls++
	return s.user, nil
}

func TestSharedAuthMiddlewareForwardAuthFastPathAndPermissionGate(t *testing.T) {
	setupSharedAuthTestEnv(t)

	users := &stubAuthUsers{user: &model.User{Status: 1}}
	var memoizedRoles []string
	var auditActor string

	opts := AuthOptions{
		TrustForwardAuth: true,
		TenantContextKey: tenant.ContextKey,
		PlatformAdminKey: tenant.PlatformAdminContextKey,
		Deps:             func() AuthDependencies { return AuthDependencies{Users: users} },
		OnAuthenticated:  func(_ *gin.Context, username string) { auditActor = username },
		OnRoleCodes:      func(_ *gin.Context, codes []string) { memoizedRoles = codes },
	}

	r := gin.New()
	r.GET("/protected",
		NewAuthMiddleware(opts),
		PlatformAdminMiddleware(),
		NewPermissionMiddleware(opts, "system:user:list"),
		func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{
				"user_id":   c.GetUint("user_id"),
				"tenant_id": tenant.FromContext(c.Request.Context()),
				"trusted":   c.GetBool(gatewayauth.ContextKeyTrusted),
			})
		},
	)

	// Non-platform admin must be blocked even with wildcard tenant permissions.
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set(gatewayauth.HeaderUserID, "12")
	req.Header.Set(gatewayauth.HeaderUsername, "tenant-admin")
	req.Header.Set(gatewayauth.HeaderTenantID, "4")
	req.Header.Set(gatewayauth.HeaderPlatformAdmin, "false")
	req.Header.Set(gatewayauth.HeaderPermissions, "*")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("non-platform status = %d, want 403", w.Code)
	}

	// Valid ForwardAuth headers with act-as tenant succeed without touching DB user store.
	req2 := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req2.Header.Set(gatewayauth.HeaderUserID, "1")
	req2.Header.Set(gatewayauth.HeaderUsername, "root")
	req2.Header.Set(gatewayauth.HeaderTenantID, "1")
	req2.Header.Set(gatewayauth.HeaderPlatformAdmin, "true")
	req2.Header.Set(gatewayauth.HeaderActTenantID, "9")
	req2.Header.Set(gatewayauth.HeaderPermissions, "*:*:*")
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("platform forwardauth status = %d, want 200; body=%s", w2.Code, w2.Body.String())
	}
	if users.calls != 0 {
		t.Fatalf("ForwardAuth fast-path hit DB user store %d times, want 0", users.calls)
	}
	if auditActor != "root" {
		t.Fatalf("auditActor = %q, want root", auditActor)
	}
	if len(memoizedRoles) != 1 || memoizedRoles[0] != "super_admin" {
		t.Fatalf("memoizedRoles = %v, want [super_admin]", memoizedRoles)
	}
}

func TestSharedAuthMiddlewareIgnoresForwardAuthHeadersWhenUntrusted(t *testing.T) {
	setupSharedAuthTestEnv(t)

	opts := AuthOptions{
		TrustForwardAuth: false,
		TenantContextKey: tenant.ContextKey,
		PlatformAdminKey: tenant.PlatformAdminContextKey,
	}

	r := gin.New()
	r.GET("/direct", NewAuthMiddleware(opts), func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	req := httptest.NewRequest(http.MethodGet, "/direct", nil)
	req.Header.Set(gatewayauth.HeaderUserID, "99")
	req.Header.Set(gatewayauth.HeaderUsername, "forged")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("untrusted forwardauth status = %d, want 401", w.Code)
	}

	token, _, err := jwtpkg.GenerateTokenWithTenantPlatformAndAccessTTL(42, "direct-user", 3, false, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	reqJWT := httptest.NewRequest(http.MethodGet, "/direct", nil)
	reqJWT.Header.Set("Authorization", "Bearer "+token)
	reqJWT.Header.Set(gatewayauth.HeaderPlatformAdmin, "true")
	wJWT := httptest.NewRecorder()
	r.ServeHTTP(wJWT, reqJWT)
	if wJWT.Code != http.StatusNoContent {
		t.Fatalf("valid JWT status = %d, want 204", wJWT.Code)
	}
}

func TestScopedPATCannotInheritPlatformAdminOrBypassRoleMiddleware(t *testing.T) {
	setupSharedAuthTestEnv(t)

	users := &stubAuthUsers{
		user: &model.User{
			Status:          1,
			IsPlatformAdmin: true,
			Roles:           []model.Role{{Code: "admin"}, {Code: "super_admin"}},
		},
	}
	opts := AuthOptions{
		TrustForwardAuth: true,
		TenantContextKey: tenant.ContextKey,
		PlatformAdminKey: tenant.PlatformAdminContextKey,
		Deps:             func() AuthDependencies { return AuthDependencies{Users: users} },
	}

	r := gin.New()
	r.GET("/whoami", NewAuthMiddleware(opts), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"platform_admin": c.GetBool("platform_admin"),
			"tenant_id":      tenant.FromContext(c.Request.Context()),
		})
	})
	r.GET("/platform", NewAuthMiddleware(opts), PlatformAdminMiddleware(), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	r.GET("/role-admin", NewAuthMiddleware(opts), NewRoleMiddleware(opts, "admin", "super_admin"), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	r.GET("/ticket-read", NewAuthMiddleware(opts), NewPermissionMiddleware(opts, "ticket:read"), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	attachScopedPAT := func(req *http.Request) {
		req.Header.Set(gatewayauth.HeaderUserID, "1")
		req.Header.Set(gatewayauth.HeaderUsername, "root")
		req.Header.Set(gatewayauth.HeaderTenantID, "1")
		req.Header.Set(gatewayauth.HeaderPlatformAdmin, "1")
		req.Header.Set(gatewayauth.HeaderActTenantID, "9")
		req.Header.Set(gatewayauth.HeaderTokenType, gatewayauth.TokenTypePAT)
		req.Header.Set(gatewayauth.HeaderPermissions, "ticket:read")
	}

	// 1. Scoped PAT must not inherit platform_admin or X-Act-Tenant-ID switching.
	wWho := httptest.NewRecorder()
	reqWho := httptest.NewRequest(http.MethodGet, "/whoami", nil)
	attachScopedPAT(reqWho)
	r.ServeHTTP(wWho, reqWho)
	if wWho.Code != http.StatusOK || wWho.Body.String() != `{"platform_admin":false,"tenant_id":1}` {
		t.Fatalf("scoped PAT /whoami = %d %s, want platform_admin=false tenant_id=1", wWho.Code, wWho.Body.String())
	}

	// 2. Scoped PAT must be rejected by PlatformAdminMiddleware.
	wPlat := httptest.NewRecorder()
	reqPlat := httptest.NewRequest(http.MethodGet, "/platform", nil)
	attachScopedPAT(reqPlat)
	r.ServeHTTP(wPlat, reqPlat)
	if wPlat.Code != http.StatusForbidden {
		t.Fatalf("scoped PAT /platform = %d, want 403", wPlat.Code)
	}

	// 2b. PlatformAdminMiddleware independently blocks scoped PAT even if platform_admin was pre-populated in context.
	rDirect := gin.New()
	rDirect.GET("/platform-direct", func(c *gin.Context) {
		c.Set("platform_admin", true)
		c.Set(gatewayauth.ContextKeyTokenType, gatewayauth.TokenTypePAT)
		c.Next()
	}, PlatformAdminMiddleware(), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	wDirect := httptest.NewRecorder()
	reqDirect := httptest.NewRequest(http.MethodGet, "/platform-direct", nil)
	reqDirect.Header.Set(gatewayauth.HeaderPermissions, "ticket:read")
	rDirect.ServeHTTP(wDirect, reqDirect)
	if wDirect.Code != http.StatusForbidden {
		t.Fatalf("direct PlatformAdminMiddleware scoped PAT = %d, want 403", wDirect.Code)
	}

	// 3. Scoped PAT must be rejected by NewRoleMiddleware without consulting DB roles.
	wRole := httptest.NewRecorder()
	reqRole := httptest.NewRequest(http.MethodGet, "/role-admin", nil)
	attachScopedPAT(reqRole)
	r.ServeHTTP(wRole, reqRole)
	if wRole.Code != http.StatusForbidden {
		t.Fatalf("scoped PAT /role-admin = %d, want 403", wRole.Code)
	}
	if users.calls != 0 {
		t.Fatalf("scoped PAT hit DB user store %d times in RoleMiddleware, want 0", users.calls)
	}

	// 4. Scoped PAT still accesses its explicitly granted permission.
	wPerm := httptest.NewRecorder()
	reqPerm := httptest.NewRequest(http.MethodGet, "/ticket-read", nil)
	attachScopedPAT(reqPerm)
	r.ServeHTTP(wPerm, reqPerm)
	if wPerm.Code != http.StatusOK {
		t.Fatalf("scoped PAT /ticket-read = %d, want 200", wPerm.Code)
	}

	// 5. Wildcard PAT of a platform admin keeps platform_admin and super_admin role access.
	wWild := httptest.NewRecorder()
	reqWild := httptest.NewRequest(http.MethodGet, "/platform", nil)
	reqWild.Header.Set(gatewayauth.HeaderUserID, "1")
	reqWild.Header.Set(gatewayauth.HeaderUsername, "root")
	reqWild.Header.Set(gatewayauth.HeaderTenantID, "1")
	reqWild.Header.Set(gatewayauth.HeaderPlatformAdmin, "1")
	reqWild.Header.Set(gatewayauth.HeaderTokenType, gatewayauth.TokenTypePAT)
	reqWild.Header.Set(gatewayauth.HeaderPermissions, "*")
	r.ServeHTTP(wWild, reqWild)
	if wWild.Code != http.StatusOK {
		t.Fatalf("wildcard PAT /platform = %d, want 200", wWild.Code)
	}

	// 6. Regular JWT user still passes NewRoleMiddleware via DB role lookup.
	wJWTAdmin := httptest.NewRecorder()
	reqJWTAdmin := httptest.NewRequest(http.MethodGet, "/role-admin", nil)
	reqJWTAdmin.Header.Set(gatewayauth.HeaderUserID, "1")
	reqJWTAdmin.Header.Set(gatewayauth.HeaderUsername, "root")
	reqJWTAdmin.Header.Set(gatewayauth.HeaderTenantID, "1")
	reqJWTAdmin.Header.Set(gatewayauth.HeaderTokenType, gatewayauth.TokenTypeJWT)
	reqJWTAdmin.Header.Set(gatewayauth.HeaderPermissions, "ticket:read")
	r.ServeHTTP(wJWTAdmin, reqJWTAdmin)
	if wJWTAdmin.Code != http.StatusOK {
		t.Fatalf("JWT /role-admin = %d, want 200", wJWTAdmin.Code)
	}
}
