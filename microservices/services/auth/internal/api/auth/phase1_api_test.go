package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/auth/internal/api/verify"
	"github.com/go-admin-kit/services/auth/internal/middleware"
	localmodel "github.com/go-admin-kit/services/auth/internal/model"
	authsvc "github.com/go-admin-kit/services/auth/internal/service/auth"
	systemsvc "github.com/go-admin-kit/services/auth/internal/service/system"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-admin-kit/services/shared/pkg/response"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
	goredis "github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func openPhase1APITestDB(t *testing.T, models ...any) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return db
}

func TestPATAuditLoggingAndHighSensitivityRouteBlocking(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := openPhase1APITestDB(t, &model.User{}, &model.PersonalAccessToken{}, &localmodel.AuditLog{})
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	user := model.User{TenantID: 1, Username: "alice", Password: "x", Status: 1, IsPlatformAdmin: true}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}

	patSvc := authsvc.NewPATServiceWithDeps(db, rdb).WithSyncLastUsed(true)
	auditSvc := systemsvc.NewAuditLogServiceWithDB(db)
	patAPI := NewPATAPI(patSvc).WithAuditService(auditSvc)

	// 1. Create and revoke PAT as interactive user -> verify audit logs emitted without secret leakage.
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_id", user.ID)
		c.Set("tenant_id", uint(1))
		c.Set("username", user.Username)
		c.Set("audit_actor_id", user.Username)
		c.Next()
	})
	r.POST("/api/v1/user/tokens", middleware.RejectPATMiddleware(), patAPI.Create)
	r.DELETE("/api/v1/user/tokens/:id", middleware.RejectPATMiddleware(), patAPI.Revoke)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/user/tokens",
		bytes.NewBufferString(`{"name":"ops-ci","scopes":["ticket:read"],"expires_in_days":14}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /user/tokens = %d: %s", w.Code, w.Body.String())
	}
	var created struct {
		Data struct {
			Plain string `json:"plain_token"`
			Token struct {
				ID uint64 `json:"id"`
			} `json:"token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal create: %v", err)
	}

	// Verify pat.create audit log recorded and does NOT contain plaintext token.
	var createLogs []localmodel.AuditLog
	if err := db.Where("action = ?", "pat.create").Find(&createLogs).Error; err != nil || len(createLogs) != 1 {
		t.Fatalf("expected 1 pat.create audit log, got %d err=%v", len(createLogs), err)
	}
	afterBytes, _ := json.Marshal(createLogs[0].AfterJSON)
	if strings.Contains(string(afterBytes), created.Data.Plain) {
		t.Fatal("pat.create audit log must never contain plaintext token")
	}

	// 2. Verify PAT is blocked (403) on ALL high-sensitivity account security routes in BOTH
	// ForwardAuth (/internal/verify), InProcessAuthMiddleware, and middleware.RejectPATMiddleware().
	vh := verify.NewHandler(nil, nil, nil).WithPATService(patSvc)
	vr := gin.New()
	vr.GET("/internal/verify", vh.Verify)

	sensitiveCases := []struct {
		method string
		uri    string
	}{
		{http.MethodPut, "/api/v1/user/password"},
		{http.MethodPut, "/api/v1/user/../user/password"}, // traversal normalization
		{http.MethodPost, "/api/v1/user/2fa/setup"},
		{http.MethodPost, "/api/v1/user/2fa/enable"},
		{http.MethodPost, "/api/v1/user/2fa/disable"},
		{http.MethodPost, "/api/v1/user/2fa/recovery-codes"},
		{http.MethodGet, "/api/v1/user/tokens"},
		{http.MethodPost, "/api/v1/user/tokens"},
		{http.MethodDelete, "/api/v1/user/tokens/1"},
		{http.MethodDelete, "/api/v1/user/sessions/tok-1"},
		{http.MethodPost, "/api/v1/user/sessions/revoke-others"},
		{http.MethodPost, "/api/v1/oauth/bind"},
		{http.MethodPost, "/api/v1/oauth/unbind"},
		{http.MethodPost, "/api/v1/auth/step-up/edge-cert-export"},
		{http.MethodPost, "/api/v1/oauth2/clients/7/reset-secret"},
		{http.MethodPost, "/api/v1/oauth2/jwks/rotate"},
		{http.MethodPost, "/api/v1/oauth2/authorize"},
		{http.MethodPost, "/api/v1/users/9/reset-password"},
	}

	for _, tc := range sensitiveCases {
		vreq := httptest.NewRequest(http.MethodGet, "/internal/verify", nil)
		vreq.Header.Set("Authorization", "Bearer "+created.Data.Plain)
		vreq.Header.Set("X-Forwarded-Method", tc.method)
		vreq.Header.Set("X-Forwarded-Uri", tc.uri)
		vw := httptest.NewRecorder()
		vr.ServeHTTP(vw, vreq)
		if vw.Code != http.StatusForbidden {
			t.Fatalf("ForwardAuth PAT %s %s = %d, want 403", tc.method, tc.uri, vw.Code)
		}
	}

	// Normal API route via ForwardAuth succeeds and emits X-Auth-Token-Type: pat.
	okReq := httptest.NewRequest(http.MethodGet, "/internal/verify", nil)
	okReq.Header.Set("Authorization", "Bearer "+created.Data.Plain)
	okReq.Header.Set("X-Forwarded-Method", http.MethodGet)
	okReq.Header.Set("X-Forwarded-Uri", "/api/v1/tickets")
	okW := httptest.NewRecorder()
	vr.ServeHTTP(okW, okReq)
	if okW.Code != http.StatusOK {
		t.Fatalf("ForwardAuth PAT /api/v1/tickets = %d, want 200", okW.Code)
	}
	if got := okW.Header().Get(verify.HeaderTokenType); got != gatewayauth.TokenTypePAT {
		t.Fatalf("X-Auth-Token-Type = %q, want %q", got, gatewayauth.TokenTypePAT)
	}

	// InProcessAuthMiddleware also rejects PAT on sensitive path with 403 and allows normal paths with X-Auth-Token-Type: pat.
	inProc := gin.New()
	inProc.Use(vh.InProcessAuthMiddleware())
	inProc.PUT("/api/v1/user/password", func(c *gin.Context) { c.Status(http.StatusOK) })
	inProc.GET("/api/v1/tickets", func(c *gin.Context) {
		c.String(http.StatusOK, c.GetHeader(verify.HeaderTokenType))
	})
	ipDenyW := httptest.NewRecorder()
	ipDenyReq := httptest.NewRequest(http.MethodPut, "/api/v1/user/password", nil)
	ipDenyReq.Header.Set("Authorization", "Bearer "+created.Data.Plain)
	inProc.ServeHTTP(ipDenyW, ipDenyReq)
	if ipDenyW.Code != http.StatusForbidden {
		t.Fatalf("InProcessAuthMiddleware PAT PUT /user/password = %d, want 403", ipDenyW.Code)
	}
	ipAllowW := httptest.NewRecorder()
	ipAllowReq := httptest.NewRequest(http.MethodGet, "/api/v1/tickets", nil)
	ipAllowReq.Header.Set("Authorization", "Bearer "+created.Data.Plain)
	inProc.ServeHTTP(ipAllowW, ipAllowReq)
	if ipAllowW.Code != http.StatusOK || ipAllowW.Body.String() != gatewayauth.TokenTypePAT {
		t.Fatalf("InProcessAuthMiddleware PAT GET /tickets = %d %q, want 200 pat", ipAllowW.Code, ipAllowW.Body.String())
	}

	// Direct RejectPATMiddleware blocks when X-Auth-Token-Type=pat or Bearer gf_pat_*.
	wGuard := httptest.NewRecorder()
	guardReq := httptest.NewRequest(http.MethodPost, "/api/v1/user/tokens", bytes.NewBufferString(`{"name":"nested"}`))
	guardReq.Header.Set("Content-Type", "application/json")
	guardReq.Header.Set(gatewayauth.HeaderTokenType, gatewayauth.TokenTypePAT)
	r.ServeHTTP(wGuard, guardReq)
	if wGuard.Code != http.StatusForbidden {
		t.Fatalf("RejectPATMiddleware POST /user/tokens with X-Auth-Token-Type=pat = %d, want 403", wGuard.Code)
	}

	// 3. Revoke PAT as interactive user -> emits pat.revoke audit log.
	dw := httptest.NewRecorder()
	r.ServeHTTP(dw, httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/v1/user/tokens/%d", created.Data.Token.ID), nil))
	if dw.Code != http.StatusOK {
		t.Fatalf("DELETE /user/tokens/:id = %d: %s", dw.Code, dw.Body.String())
	}
	var revokeLogs []localmodel.AuditLog
	if err := db.Where("action = ?", "pat.revoke").Find(&revokeLogs).Error; err != nil || len(revokeLogs) != 1 {
		t.Fatalf("expected 1 pat.revoke audit log, got %d err=%v", len(revokeLogs), err)
	}
}

func TestRefreshTokenEndpointReplayRevokesEntireFamilyAndAudits(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Cleanup(jwt.SetConfig(jwt.JWTConfig{
		Secret:               "refresh-replay-e2e-secret-at-least-32-chars",
		Issuer:               "phase1-test",
		AccessTokenExpire:    3600,
		RefreshTokenExpire:   7200,
		RefreshTokenRotation: true,
	}))
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	jwt.SetRedis(rdb)
	t.Cleanup(func() {
		jwt.SetRedis(nil)
		_ = rdb.Close()
	})

	db := openPhase1APITestDB(t, &localmodel.Tenant{}, &model.User{}, &localmodel.AuditLog{})
	_ = db.Create(&localmodel.Tenant{ID: 1, Code: "default", Name: "Default", Status: 1}).Error
	user := model.User{ID: 88, TenantID: 1, Username: "replay-victim", Status: 1}
	_ = db.Create(&user).Error

	_, refresh1, err := jwt.GenerateTokenWithTenantPlatformAndAccessTTL(user.ID, user.Username, 1, false, time.Hour)
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}

	api := NewUserAPIWithServices(
		authsvc.NewUserServiceWithDB(db),
		authsvc.NewConsoleRouteServiceWithDB(db),
		authsvc.NewConsoleSessionServiceWithDB(db),
		systemsvc.NewOnlineUserServiceWithClient(rdb),
		systemsvc.NewAuditLogServiceWithDB(db),
	)
	r := gin.New()
	r.POST("/api/v1/refresh", api.RefreshToken)

	// 1. Legitimate refresh rotates refresh1 -> (access2, refresh2).
	w1 := httptest.NewRecorder()
	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/refresh", strings.NewReader(`{"refresh_token":"`+refresh1+`"}`))
	req1.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w1, req1)
	if w1.Code != http.StatusOK {
		t.Fatalf("first refresh = %d: %s", w1.Code, w1.Body.String())
	}
	var firstResp struct {
		Data struct {
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w1.Body.Bytes(), &firstResp)
	if firstResp.Data.AccessToken == "" || firstResp.Data.RefreshToken == "" {
		t.Fatalf("missing rotated token pair: %s", w1.Body.String())
	}

	// 2. Attacker replays consumed refresh1 against POST /api/v1/refresh.
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/refresh", strings.NewReader(`{"refresh_token":"`+refresh1+`"}`))
	req2.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusUnauthorized {
		t.Fatalf("replayed refresh = %d, want 401", w2.Code)
	}
	var errResp struct {
		ErrorCode response.ErrorCode `json:"error_code"`
	}
	_ = json.Unmarshal(w2.Body.Bytes(), &errResp)
	if errResp.ErrorCode != response.ErrorCodeAuthTokenRevoked {
		t.Fatalf("error_code = %q, want AUTH_TOKEN_REVOKED", errResp.ErrorCode)
	}

	// 3. Entire family must now be revoked: both access2 and refresh2 are rejected!
	if _, err := jwt.ParseTokenContext(context.Background(), firstResp.Data.AccessToken); !errors.Is(err, jwt.ErrRevokedToken) {
		t.Fatalf("access2 after HTTP replay error = %v, want ErrRevokedToken", err)
	}
	if _, err := jwt.ParseRefreshClaimsContext(context.Background(), firstResp.Data.RefreshToken); !errors.Is(err, jwt.ErrRevokedToken) {
		t.Fatalf("refresh2 after HTTP replay error = %v, want ErrRevokedToken", err)
	}

	// 4. Security audit log must record the replay event.
	var replayLogs []localmodel.AuditLog
	if err := db.Where("action = ?", "auth.refresh_token.replay_detected").Find(&replayLogs).Error; err != nil || len(replayLogs) != 1 {
		t.Fatalf("expected 1 replay audit log, got %d err=%v", len(replayLogs), err)
	}
}

func TestChangePasswordRevokesOtherSessionsAndFamiliesWhileKeepingCurrentValid(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Cleanup(jwt.SetConfig(jwt.JWTConfig{
		Secret:               "change-pwd-session-secret-at-least-32-chars",
		Issuer:               "phase1-test",
		AccessTokenExpire:    3600,
		RefreshTokenExpire:   7200,
		RefreshTokenRotation: true,
	}))
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	jwt.SetRedis(rdb)
	t.Cleanup(func() {
		jwt.SetRedis(nil)
		_ = rdb.Close()
	})

	db := openPhase1APITestDB(t, &model.User{}, &model.PasswordHistory{}, &model.ConsoleSession{})
	oldHashBytes, err := bcrypt.GenerateFromPassword([]byte("OldPass123!"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}
	user := model.User{TenantID: 1, Username: "alice", Password: string(oldHashBytes), Status: 1}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}

	// Create two distinct login sessions (Device A = caller, Device B = other device).
	accessA, refreshA, err := jwt.GenerateTokenWithTenantPlatformAndAccessTTL(user.ID, user.Username, 1, false, time.Hour)
	if err != nil {
		t.Fatalf("GenerateToken A: %v", err)
	}
	accessB, refreshB, err := jwt.GenerateTokenWithTenantPlatformAndAccessTTL(user.ID, user.Username, 1, false, time.Hour)
	if err != nil {
		t.Fatalf("GenerateToken B: %v", err)
	}
	claimsA, _ := jwt.ParseTokenContext(context.Background(), accessA)
	claimsB, _ := jwt.ParseTokenContext(context.Background(), accessB)

	onlineSvc := systemsvc.NewOnlineUserServiceWithClient(rdb)
	consoleSvc := authsvc.NewConsoleSessionServiceWithDB(db)
	ctx := context.Background()
	_ = onlineSvc.SetOnlineUserContext(ctx, systemsvc.OnlineUser{
		TenantID: 1, UserID: user.ID, Username: user.Username, TokenID: claimsA.ID, FamilyID: claimsA.FamilyID,
		AccessTokenExpiresAt: claimsA.ExpiresAt.Time, LoginTime: time.Now(),
	}, time.Hour)
	_ = onlineSvc.SetOnlineUserContext(ctx, systemsvc.OnlineUser{
		TenantID: 1, UserID: user.ID, Username: user.Username, TokenID: claimsB.ID, FamilyID: claimsB.FamilyID,
		AccessTokenExpiresAt: claimsB.ExpiresAt.Time, LoginTime: time.Now(),
	}, time.Hour)
	if _, err := consoleSvc.CreateFromTokenContext(ctx, accessA, "10.0.0.1", "UA-A"); err != nil {
		t.Fatalf("CreateFromToken A: %v", err)
	}
	if _, err := consoleSvc.CreateFromTokenContext(ctx, accessB, "10.0.0.2", "UA-B"); err != nil {
		t.Fatalf("CreateFromToken B: %v", err)
	}

	api := NewUserAPIWithServices(
		authsvc.NewUserServiceWithDB(db),
		authsvc.NewConsoleRouteServiceWithDB(db),
		consoleSvc,
		onlineSvc,
		systemsvc.NewAuditLogServiceWithDB(db),
	)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_id", user.ID)
		c.Set("session_id", claimsA.ID)
		c.Next()
	})
	r.PUT("/api/v1/user/password", api.ChangePassword)

	// Change password to a 100-char Argon2id secret from Device A.
	newLongPassword := "NewLongPass9!" + strings.Repeat("Z", 87)
	body, _ := json.Marshal(map[string]string{
		"old_password": "OldPass123!",
		"new_password": newLongPassword,
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/user/password", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessA)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT /user/password = %d: %s", w.Code, w.Body.String())
	}

	// Verify password hash upgraded to Argon2id and matches the 100-char password.
	var updated model.User
	_ = db.First(&updated, user.ID).Error
	if !strings.HasPrefix(updated.Password, "$argon2id$") || authsvc.VerifyPasswordHash(updated.Password, newLongPassword) != nil {
		t.Fatalf("expected updated Argon2id password hash matching 100-char secret")
	}

	// Device A (caller) remains usable (accessA, refreshA, console session A).
	if _, err := jwt.ParseTokenContext(ctx, accessA); err != nil {
		t.Fatalf("current session accessA should remain valid, got %v", err)
	}
	if _, err := jwt.ParseRefreshClaimsContext(ctx, refreshA); err != nil {
		t.Fatalf("current session refreshA should remain valid, got %v", err)
	}
	if _, err := consoleSvc.ValidateActiveSessionContext(ctx, claimsA.ID, user.Username); err != nil {
		t.Fatalf("current console session A should remain active, got %v", err)
	}

	// Device B (other session) is completely revoked (accessB, refreshB family, console session B).
	if _, err := jwt.ParseTokenContext(ctx, accessB); !errors.Is(err, jwt.ErrRevokedToken) {
		t.Fatalf("other session accessB error = %v, want ErrRevokedToken", err)
	}
	if _, err := jwt.ParseRefreshClaimsContext(ctx, refreshB); !errors.Is(err, jwt.ErrRevokedToken) {
		t.Fatalf("other session refreshB error = %v, want ErrRevokedToken", err)
	}
	if _, err := consoleSvc.ValidateActiveSessionContext(ctx, claimsB.ID, user.Username); err == nil {
		t.Fatal("other console session B should be revoked")
	}
}

func TestLogoutRevokesOwnTokenFamilyWithoutAffectingOtherDevice(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Cleanup(jwt.SetConfig(jwt.JWTConfig{
		Secret:               "logout-family-test-secret-at-least-32-chars",
		Issuer:               "phase1-test",
		AccessTokenExpire:    3600,
		RefreshTokenExpire:   7200,
		RefreshTokenRotation: true,
	}))
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	jwt.SetRedis(rdb)
	t.Cleanup(func() {
		jwt.SetRedis(nil)
		_ = rdb.Close()
	})

	access1, refresh1, _ := jwt.GenerateTokenWithTenantPlatformAndAccessTTL(10, "dave", 1, false, time.Hour)
	access2, refresh2, _ := jwt.GenerateTokenWithTenantPlatformAndAccessTTL(10, "dave", 1, false, time.Hour)

	api := &UserAPI{onlineUserService: systemsvc.NewOnlineUserServiceWithClient(rdb)}
	r := gin.New()
	r.POST("/api/v1/logout", api.Logout)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/logout", nil)
	req.Header.Set("Authorization", "Bearer "+access1)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /logout = %d: %s", w.Code, w.Body.String())
	}

	ctx := context.Background()
	if _, err := jwt.ParseTokenContext(ctx, access1); !errors.Is(err, jwt.ErrRevokedToken) {
		t.Fatalf("access1 after logout = %v, want ErrRevokedToken", err)
	}
	if _, err := jwt.ParseRefreshClaimsContext(ctx, refresh1); !errors.Is(err, jwt.ErrRevokedToken) {
		t.Fatalf("refresh1 after logout = %v, want ErrRevokedToken", err)
	}
	if _, err := jwt.ParseTokenContext(ctx, access2); err != nil {
		t.Fatalf("other device access2 should remain valid, got %v", err)
	}
	if _, err := jwt.ParseRefreshClaimsContext(ctx, refresh2); err != nil {
		t.Fatalf("other device refresh2 should remain valid, got %v", err)
	}
}

func TestRotateJWKSEndpointUpdatesPublicJWKSAndAudits(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := openPhase1APITestDB(t, &model.SystemSetting{}, &localmodel.AuditLog{})
	deps := sharedapi.Dependencies{DB: db}

	pubRouter := gin.New()
	RegisterOAuth2PublicRoutes(pubRouter.Group("/api/v1"), deps)

	adminRouter := gin.New()
	adminGroup := adminRouter.Group("/api/v1")
	adminGroup.Use(func(c *gin.Context) {
		c.Set("user_id", uint(1))
		c.Set("username", "root")
		c.Set("tenant_id", uint(1))
		c.Set("platform_admin", true)
		c.Set("audit_actor_id", "root")
		c.Next()
	})
	adminServer := newOAuth2ServerAPIFromDeps(deps).WithAuditService(systemsvc.NewAuditLogServiceWithDB(db))
	adminGroup.POST("/oauth2/jwks/rotate", middleware.RejectPATMiddleware(), middleware.PlatformAdminMiddleware(), adminServer.RotateJWKS)

	// Initial JWKS has 1 key.
	w1 := httptest.NewRecorder()
	pubRouter.ServeHTTP(w1, httptest.NewRequest(http.MethodGet, "/api/v1/oauth2/jwks", nil))
	if w1.Code != http.StatusOK {
		t.Fatalf("GET /jwks #1 = %d: %s", w1.Code, w1.Body.String())
	}
	var jwks1 struct {
		Keys []map[string]any `json:"keys"`
	}
	_ = json.Unmarshal(w1.Body.Bytes(), &jwks1)
	if len(jwks1.Keys) != 1 {
		t.Fatalf("expected 1 initial JWKS key, got %d", len(jwks1.Keys))
	}

	// Rotate via admin endpoint.
	wRot := httptest.NewRecorder()
	adminRouter.ServeHTTP(wRot, httptest.NewRequest(http.MethodPost, "/api/v1/oauth2/jwks/rotate", nil))
	if wRot.Code != http.StatusOK {
		t.Fatalf("POST /jwks/rotate = %d: %s", wRot.Code, wRot.Body.String())
	}

	// Immediately query public JWKS on sibling router -> must expose 2 keys!
	w2 := httptest.NewRecorder()
	pubRouter.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/api/v1/oauth2/jwks", nil))
	if w2.Code != http.StatusOK {
		t.Fatalf("GET /jwks #2 = %d: %s", w2.Code, w2.Body.String())
	}
	var jwks2 struct {
		Keys []map[string]any `json:"keys"`
	}
	_ = json.Unmarshal(w2.Body.Bytes(), &jwks2)
	if len(jwks2.Keys) != 2 {
		t.Fatalf("expected 2 JWKS keys immediately after rotation, got %d", len(jwks2.Keys))
	}

	// Verify audit log emitted.
	var rotLogs []localmodel.AuditLog
	if err := db.Where("action = ?", "oauth2_jwks.rotate").Find(&rotLogs).Error; err != nil || len(rotLogs) != 1 {
		t.Fatalf("expected 1 oauth2_jwks.rotate audit log, got %d err=%v", len(rotLogs), err)
	}
}
