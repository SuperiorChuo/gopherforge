package verify

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/auth/internal/config"
	authsvc "github.com/go-admin-kit/services/auth/internal/service/auth"
	"github.com/go-admin-kit/services/shared/pkg/cache"
	"github.com/go-admin-kit/services/shared/pkg/consoleauth"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	jwtpkg "github.com/go-admin-kit/services/shared/pkg/jwt"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	redisstore "github.com/go-admin-kit/services/shared/pkg/redis"
	goredis "github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

func setVerifyJWTConfig(t *testing.T) {
	t.Helper()

	oldConfig := jwtpkg.JWTConfig{Secret: config.Cfg.JWT.Secret, Issuer: config.Cfg.JWT.Issuer, AccessTokenExpire: config.Cfg.JWT.AccessTokenExpire, RefreshTokenExpire: config.Cfg.JWT.RefreshTokenExpire, RefreshTokenRotation: config.Cfg.JWT.RefreshTokenRotation}
	jwtpkg.SetConfig(jwtpkg.JWTConfig{
		Secret:               "unit-test-secret-at-least-32-characters",
		AccessTokenExpire:    3600,
		RefreshTokenExpire:   7200,
		RefreshTokenRotation: true,
		Issuer:               "unit-test",
	})
	t.Cleanup(func() {
		jwtpkg.SetConfig(oldConfig)
	})
}

func setupVerifyTestRedis(t *testing.T) {
	t.Helper()

	store, err := miniredis.Run()
	if err != nil {
		t.Fatalf("start miniredis: %v", err)
	}
	oldClient := redisstore.Client
	client := goredis.NewClient(&goredis.Options{Addr: store.Addr()})
	redisstore.Client = client
	jwtpkg.SetRedis(client)
	t.Cleanup(func() {
		_ = client.Close()
		redisstore.Client = oldClient
		store.Close()
	})
}

type fakeSessionValidator struct {
	err error
}

func (f *fakeSessionValidator) ValidateActiveSessionContext(ctx context.Context, sessionID, username string) (*model.ConsoleSession, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &model.ConsoleSession{SessionID: sessionID, Username: username}, nil
}

type fakeUserStore struct {
	user  *model.User
	err   error
	calls int
}

type fakePermissionStore struct {
	codes []string
	err   error
	calls int
}

func (f *fakePermissionStore) GetUserPermissionsContext(context.Context, uint) ([]string, error) {
	f.calls++
	return f.codes, f.err
}

func (f *fakeUserStore) GetUserWithRolesContext(ctx context.Context, id uint) (*model.User, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return f.user, nil
}

func performVerify(t *testing.T, handler *Handler, mutate func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/internal/verify", handler.Verify)

	req := httptest.NewRequest(http.MethodGet, "/internal/verify", nil)
	if mutate != nil {
		mutate(req)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	return recorder
}

func TestVerifyAnonymousRequestPassesThrough(t *testing.T) {
	recorder := performVerify(t, NewHandler(nil, nil, nil), nil)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	if got := recorder.Header().Get(HeaderUserID); got != "" {
		t.Fatalf("X-Auth-User-ID = %q, want empty for anonymous request", got)
	}
}

func TestVerifyValidBearerTokenInjectsIdentityHeaders(t *testing.T) {
	setVerifyJWTConfig(t)
	setupVerifyTestRedis(t)

	accessToken, _, err := jwtpkg.GenerateToken(42, "alice")
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	recorder := performVerify(t, NewHandler(nil, nil, nil), func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer "+accessToken)
	})

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body = %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if got := recorder.Header().Get(HeaderUserID); got != "42" {
		t.Fatalf("X-Auth-User-ID = %q, want 42", got)
	}
	if got := recorder.Header().Get(HeaderUsername); got != "alice" {
		t.Fatalf("X-Auth-Username = %q, want alice", got)
	}
}

func TestVerifyInvalidBearerTokenIsRejected(t *testing.T) {
	setVerifyJWTConfig(t)

	recorder := performVerify(t, NewHandler(nil, nil, nil), func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer not-a-jwt")
	})

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
}

func TestVerifyMalformedAuthorizationHeaderIsRejected(t *testing.T) {
	setVerifyJWTConfig(t)

	recorder := performVerify(t, NewHandler(nil, nil, nil), func(req *http.Request) {
		req.Header.Set("Authorization", "Basic abc")
	})

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
}

func TestVerifyRevokedTokenIsRejected(t *testing.T) {
	setVerifyJWTConfig(t)
	setupVerifyTestRedis(t)

	accessToken, _, err := jwtpkg.GenerateToken(42, "alice")
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}
	claims, err := jwtpkg.ParseTokenContext(context.Background(), accessToken)
	if err != nil {
		t.Fatalf("parse token: %v", err)
	}
	if err := jwtpkg.RevokeTokenContext(context.Background(), accessToken, claims); err != nil {
		t.Fatalf("revoke token: %v", err)
	}

	recorder := performVerify(t, NewHandler(nil, nil, nil), func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer "+accessToken)
	})

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
}

func TestVerifyCookieTokenValidatesConsoleSession(t *testing.T) {
	setVerifyJWTConfig(t)
	setupVerifyTestRedis(t)

	accessToken, _, err := jwtpkg.GenerateToken(42, "alice")
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	activeUser := &model.User{Username: "alice", Status: 1}
	activeUser.ID = 42

	recorder := performVerify(t,
		NewHandler(&fakeSessionValidator{}, &fakeUserStore{user: activeUser}, nil),
		func(req *http.Request) {
			req.AddCookie(&http.Cookie{Name: consoleauth.SessionCookieName, Value: accessToken})
		})

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body = %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if got := recorder.Header().Get(HeaderUsername); got != "alice" {
		t.Fatalf("X-Auth-Username = %q, want alice", got)
	}
}

func TestVerifyCookieTokenWithRevokedSessionIsRejected(t *testing.T) {
	setVerifyJWTConfig(t)
	setupVerifyTestRedis(t)

	accessToken, _, err := jwtpkg.GenerateToken(42, "alice")
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	recorder := performVerify(t,
		NewHandler(&fakeSessionValidator{err: errors.New("session revoked")}, &fakeUserStore{}, nil),
		func(req *http.Request) {
			req.AddCookie(&http.Cookie{Name: consoleauth.SessionCookieName, Value: accessToken})
		})

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
}

func TestVerifyInjectsSortedPermissionsHeader(t *testing.T) {
	setVerifyJWTConfig(t)
	setupVerifyTestRedis(t)

	accessToken, _, err := jwtpkg.GenerateToken(42, "alice")
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}
	activeUser := &model.User{Username: "alice", Status: 1}
	activeUser.ID = 42

	recorder := performVerify(t,
		NewHandler(nil, &fakeUserStore{user: activeUser}, &fakePermissionStore{codes: []string{"crm:write", "crm:read", "crm:read"}}),
		func(req *http.Request) { req.Header.Set("Authorization", "Bearer "+accessToken) },
	)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body = %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if got := recorder.Header().Get(HeaderPermissions); got != "crm:read,crm:write" {
		t.Fatalf("%s = %q, want sorted unique permissions", HeaderPermissions, got)
	}
}

func TestVerifyCompressesSuperAdminPermissions(t *testing.T) {
	setVerifyJWTConfig(t)
	setupVerifyTestRedis(t)

	accessToken, _, err := jwtpkg.GenerateToken(42, "root")
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}
	activeUser := &model.User{Username: "root", Status: 1, Roles: []model.Role{{Code: "super_admin"}}}
	activeUser.ID = 42

	recorder := performVerify(t,
		NewHandler(nil, &fakeUserStore{user: activeUser}, &fakePermissionStore{}),
		func(req *http.Request) { req.Header.Set("Authorization", "Bearer "+accessToken) },
	)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body = %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if got := recorder.Header().Get(HeaderPermissions); got != "*" {
		t.Fatalf("%s = %q, want wildcard", HeaderPermissions, got)
	}
}

// A cached normalized permissions header must not touch the user/permission stores (ForwardAuth hot path collapses to a single GET).
func TestVerifyPermissionsHeaderCacheHitSkipsStores(t *testing.T) {
	setVerifyJWTConfig(t)
	setupVerifyTestRedis(t)

	accessToken, _, err := jwtpkg.GenerateToken(42, "alice")
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}
	if err := cache.NewCacheService().SetUserPermHeaderContext(context.Background(), 42, "crm:read"); err != nil {
		t.Fatalf("seed perm header cache: %v", err)
	}

	users := &fakeUserStore{err: errors.New("user store must not be hit on cache hit")}
	permissions := &fakePermissionStore{err: errors.New("permission store must not be hit on cache hit")}
	recorder := performVerify(t, NewHandler(nil, users, permissions), func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer "+accessToken)
	})

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body = %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if got := recorder.Header().Get(HeaderPermissions); got != "crm:read" {
		t.Fatalf("%s = %q, want cached header", HeaderPermissions, got)
	}
	if users.calls != 0 || permissions.calls != 0 {
		t.Fatalf("stores hit on cache hit: users=%d permissions=%d, want 0/0", users.calls, permissions.calls)
	}
}

// Users with zero roles/permissions must also hit the cache for an empty header: SET could not represent an empty set, so these users used to hit the DB per request.
func TestVerifyCachesEmptyPermissionsHeader(t *testing.T) {
	setVerifyJWTConfig(t)
	setupVerifyTestRedis(t)

	accessToken, _, err := jwtpkg.GenerateToken(42, "alice")
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}
	noRoleUser := &model.User{Username: "alice", Status: 1}
	noRoleUser.ID = 42
	users := &fakeUserStore{user: noRoleUser}
	permissions := &fakePermissionStore{}
	handler := NewHandler(nil, users, permissions)

	for i := 0; i < 2; i++ {
		recorder := performVerify(t, handler, func(req *http.Request) {
			req.Header.Set("Authorization", "Bearer "+accessToken)
		})
		if recorder.Code != http.StatusOK {
			t.Fatalf("request %d status = %d, want %d, body = %s", i+1, recorder.Code, http.StatusOK, recorder.Body.String())
		}
		if got := recorder.Header().Get(HeaderPermissions); got != "" {
			t.Fatalf("request %d %s = %q, want empty", i+1, HeaderPermissions, got)
		}
	}

	// The second request must hit the empty-header cache: the store is read only on the first request
	if users.calls != 1 || permissions.calls != 1 {
		t.Fatalf("stores hit = users %d / permissions %d, want 1/1 (second request must hit empty-header cache)", users.calls, permissions.calls)
	}
}

func TestIsPATRestrictedRequestBlocksPhase2SecurityRoutes(t *testing.T) {
	restricted := []struct {
		method string
		uri    string
	}{
		{http.MethodGet, "/api/v1/auth/sso/admin/providers"},
		{http.MethodPost, "/api/v1/auth/sso/admin/providers"},
		{http.MethodPost, "/api/v1/auth/sso/admin/providers/discover"},
		{http.MethodGet, "/api/v1/oauth2/device?user_code=ABCD-EFGH"},
		{http.MethodPost, "/api/v1/oauth2/device/decision"},
		{http.MethodDelete, "/api/v1/auth/oauth2/consents/gak_app_1"},
		{http.MethodGet, "/api/v1/auth/passkeys"},
		{http.MethodPost, "/api/v1/auth/passkeys/register/begin"},
		{http.MethodDelete, "/api/v1/auth/passkeys/1"},
		{http.MethodGet, "/api/v1/auth/step-up/methods"},
		{http.MethodPost, "/api/v1/auth/step-up/verify"},
	}
	for _, tc := range restricted {
		if !isPATRestrictedRequest(tc.method, tc.uri) {
			t.Errorf("isPATRestrictedRequest(%s, %s) = false, want true", tc.method, tc.uri)
		}
	}
	if isPATRestrictedRequest(http.MethodGet, "/api/v1/auth/oauth2/consents") {
		t.Error("GET /api/v1/auth/oauth2/consents should be readable")
	}
	if isPATRestrictedRequest(http.MethodGet, "/api/v1/auth/sso/providers") {
		t.Error("GET /api/v1/auth/sso/providers is public and must not be flagged")
	}
	for _, tc := range []struct {
		method string
		uri    string
	}{
		{http.MethodPut, "/api/v1/users/9/password"},
		{http.MethodPut, "/api/v1/users/9/password/"},
		{http.MethodPut, "/api/v1/users/../users/9/password"},
		{http.MethodPost, "/api/v1/users/9/reset-password"},
	} {
		if !isPATRestrictedRequest(tc.method, tc.uri) {
			t.Errorf("isPATRestrictedRequest(%s, %s) = false, want true", tc.method, tc.uri)
		}
	}
}

func TestVerifyPATScopedPlatformAdminAndPasswordResetBlocking(t *testing.T) {
	setupVerifyTestRedis(t)

	db, err := gorm.Open(sqlite.Open("file:verify-pat-security?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.PersonalAccessToken{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	root := model.User{TenantID: 1, Username: "platform-root", Password: "x", Status: 1, IsPlatformAdmin: true}
	if err := db.Create(&root).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}

	patSvc := authsvc.NewPATServiceWithDB(db).WithSyncLastUsed(true)
	scopedPAT, err := patSvc.CreateContext(context.Background(), 1, root.ID, authsvc.CreatePATRequest{
		Name:   "scoped-read-test",
		Scopes: []string{"ticket:read"},
	})
	if err != nil {
		t.Fatalf("create scoped PAT: %v", err)
	}
	wildcardPAT, err := patSvc.CreateContext(context.Background(), 1, root.ID, authsvc.CreatePATRequest{
		Name:   "wildcard-admin-test",
		Scopes: []string{"*"},
	})
	if err != nil {
		t.Fatalf("create wildcard PAT: %v", err)
	}

	rootWithRole := &model.User{Username: "platform-root", Status: 1, IsPlatformAdmin: true, Roles: []model.Role{{Code: "super_admin"}}}
	rootWithRole.ID = root.ID
	handler := NewHandler(nil, &fakeUserStore{user: rootWithRole}, &fakePermissionStore{}).WithPATService(patSvc)

	// 1. ForwardAuth: scoped PAT of a platform admin MUST emit X-Auth-Platform-Admin: 0 and narrowed permissions.
	recScoped := performVerify(t, handler, func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer "+scopedPAT.Plain)
		req.Header.Set("X-Forwarded-Method", http.MethodGet)
		req.Header.Set("X-Forwarded-Uri", "/api/v1/tickets")
	})
	if recScoped.Code != http.StatusOK {
		t.Fatalf("scoped PAT verify = %d, want 200; body=%s", recScoped.Code, recScoped.Body.String())
	}
	if got := recScoped.Header().Get(HeaderPlatformAdmin); got != "0" {
		t.Fatalf("scoped PAT %s = %q, want 0", HeaderPlatformAdmin, got)
	}
	if got := recScoped.Header().Get(HeaderPermissions); got != "ticket:read" {
		t.Fatalf("scoped PAT %s = %q, want ticket:read", HeaderPermissions, got)
	}
	if got := recScoped.Header().Get(HeaderTokenType); got != gatewayauth.TokenTypePAT {
		t.Fatalf("scoped PAT %s = %q, want %q", HeaderTokenType, got, gatewayauth.TokenTypePAT)
	}

	// 2. ForwardAuth: wildcard PAT of a platform admin keeps X-Auth-Platform-Admin: 1 and wildcard permissions.
	recWildcard := performVerify(t, handler, func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer "+wildcardPAT.Plain)
		req.Header.Set("X-Forwarded-Method", http.MethodGet)
		req.Header.Set("X-Forwarded-Uri", "/api/v1/tickets")
	})
	if recWildcard.Code != http.StatusOK {
		t.Fatalf("wildcard PAT verify = %d, want 200; body=%s", recWildcard.Code, recWildcard.Body.String())
	}
	if got := recWildcard.Header().Get(HeaderPlatformAdmin); got != "1" {
		t.Fatalf("wildcard PAT %s = %q, want 1", HeaderPlatformAdmin, got)
	}
	if got := recWildcard.Header().Get(HeaderPermissions); got != "*" {
		t.Fatalf("wildcard PAT %s = %q, want *", HeaderPermissions, got)
	}

	// 3. ForwardAuth: BOTH scoped and wildcard PATs are blocked on PUT /api/v1/users/:id/password.
	for _, token := range []string{scopedPAT.Plain, wildcardPAT.Plain} {
		recPwd := performVerify(t, handler, func(req *http.Request) {
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("X-Forwarded-Method", http.MethodPut)
			req.Header.Set("X-Forwarded-Uri", "/api/v1/users/9/password")
		})
		if recPwd.Code != http.StatusForbidden {
			t.Fatalf("ForwardAuth PAT PUT /api/v1/users/9/password = %d, want 403", recPwd.Code)
		}
	}

	// 4. InProcessAuthMiddleware enforces identical scoped PAT platform-admin stripping and password-reset blocking.
	gin.SetMode(gin.TestMode)
	inProc := gin.New()
	inProc.Use(handler.InProcessAuthMiddleware())
	inProc.GET("/api/v1/tickets", func(c *gin.Context) {
		c.String(http.StatusOK, c.GetHeader(HeaderPlatformAdmin)+"|"+c.GetHeader(HeaderPermissions))
	})
	inProc.PUT("/api/v1/users/:id/password", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	wInScoped := httptest.NewRecorder()
	reqInScoped := httptest.NewRequest(http.MethodGet, "/api/v1/tickets", nil)
	reqInScoped.Header.Set("Authorization", "Bearer "+scopedPAT.Plain)
	inProc.ServeHTTP(wInScoped, reqInScoped)
	if wInScoped.Code != http.StatusOK || wInScoped.Body.String() != "0|ticket:read" {
		t.Fatalf("InProcess scoped PAT = %d %q, want 200 0|ticket:read", wInScoped.Code, wInScoped.Body.String())
	}

	wInPwd := httptest.NewRecorder()
	reqInPwd := httptest.NewRequest(http.MethodPut, "/api/v1/users/9/password", nil)
	reqInPwd.Header.Set("Authorization", "Bearer "+wildcardPAT.Plain)
	inProc.ServeHTTP(wInPwd, reqInPwd)
	if wInPwd.Code != http.StatusForbidden {
		t.Fatalf("InProcess PAT PUT /api/v1/users/9/password = %d, want 403", wInPwd.Code)
	}
}
