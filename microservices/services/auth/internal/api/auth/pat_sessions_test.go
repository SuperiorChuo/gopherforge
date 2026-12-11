package auth

import (
	"bytes"
	"context"
	"encoding/json"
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
	authsvc "github.com/go-admin-kit/services/auth/internal/service/auth"
	systemsvc "github.com/go-admin-kit/services/auth/internal/service/system"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	goredis "github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

func TestPATLifecycleAndForwardAuthVerification(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	if sqlDB, err := db.DB(); err == nil {
		sqlDB.SetMaxOpenConns(1)
	}
	if err := db.AutoMigrate(&model.User{}, &model.PersonalAccessToken{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	u := model.User{TenantID: 1, Username: "alice", Password: "x", Status: 1, IsPlatformAdmin: false}
	if err := db.Create(&u).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}

	patSvc := authsvc.NewPATServiceWithDB(db)
	patAPI := NewPATAPI(patSvc)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_id", u.ID)
		c.Set("tenant_id", uint(1))
		c.Next()
	})
	r.GET("/tokens", patAPI.List)
	r.POST("/tokens", patAPI.Create)
	r.DELETE("/tokens/:id", patAPI.Revoke)

	// Create PAT with scoped permissions.
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/tokens",
		bytes.NewBufferString(`{"name":"ci-runner","scopes":["ticket:read","ai:agent:run"],"expires_in_days":30}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("Create PAT = %d: %s", w.Code, w.Body.String())
	}
	var createResp struct {
		Data struct {
			Plain string `json:"plain_token"`
			Token struct {
				ID          uint64 `json:"id"`
				TokenPrefix string `json:"token_prefix"`
			} `json:"token"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &createResp)
	if !strings.HasPrefix(createResp.Data.Plain, authsvc.PATPrefix) {
		t.Fatalf("expected gf_pat_ prefix, got %q", createResp.Data.Plain)
	}

	// Verify ForwardAuth accepts gf_pat_* token and emits trusted X-Auth-* headers.
	vh := verify.NewHandler(nil, nil, nil).WithPATService(patSvc)
	vr := gin.New()
	vr.GET("/internal/verify", vh.Verify)
	vreq := httptest.NewRequest(http.MethodGet, "/internal/verify", nil)
	vreq.Header.Set("Authorization", "Bearer "+createResp.Data.Plain)
	vw := httptest.NewRecorder()
	vr.ServeHTTP(vw, vreq)
	if vw.Code != http.StatusOK {
		t.Fatalf("ForwardAuth with PAT = %d: %s", vw.Code, vw.Body.String())
	}
	if vw.Header().Get(verify.HeaderUsername) != "alice" {
		t.Fatalf("expected X-Auth-Username=alice, got %q", vw.Header().Get(verify.HeaderUsername))
	}

	// Verify scope intersection helper.
	if got := authsvc.RestrictPermissionsHeader("ticket:read,ticket:write,system:user:list", []string{"ticket:read", "ai:agent:run"}); got != "ticket:read" {
		t.Fatalf("RestrictPermissionsHeader = %q, want ticket:read", got)
	}

	// Revoke PAT and verify ForwardAuth now rejects it with 401.
	dw := httptest.NewRecorder()
	r.ServeHTTP(dw, httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/tokens/%d", createResp.Data.Token.ID), nil))
	if dw.Code != http.StatusOK {
		t.Fatalf("Revoke PAT = %d: %s", dw.Code, dw.Body.String())
	}
	vw2 := httptest.NewRecorder()
	vr.ServeHTTP(vw2, vreq)
	if vw2.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after PAT revoke, got %d", vw2.Code)
	}
}

func TestUserSessionsListAndRevokeOthers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	defer mr.Close()
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	defer rdb.Close()

	onlineSvc := systemsvc.NewOnlineUserServiceWithClient(rdb)
	ctx := context.Background()
	_ = onlineSvc.SetOnlineUserContext(ctx, systemsvc.OnlineUser{
		TenantID: 1, UserID: 7, Username: "bob", TokenID: "tok-current", IP: "10.0.0.1", LoginTime: time.Now(),
	}, time.Hour)
	_ = onlineSvc.SetOnlineUserContext(ctx, systemsvc.OnlineUser{
		TenantID: 1, UserID: 7, Username: "bob", TokenID: "tok-other", IP: "10.0.0.2", LoginTime: time.Now().Add(-time.Minute),
	}, time.Hour)

	api := NewUserSessionsAPI(onlineSvc, authsvc.ConsoleSessionService{})
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_id", uint(7))
		c.Set("tenant_id", uint(1))
		c.Set("session_id", "tok-current")
		c.Next()
	})
	r.GET("/sessions", api.List)
	r.POST("/sessions/revoke-others", api.RevokeOthers)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/sessions", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "tok-current") || !strings.Contains(w.Body.String(), "tok-other") {
		t.Fatalf("List sessions = %d: %s", w.Code, w.Body.String())
	}

	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest(http.MethodPost, "/sessions/revoke-others", nil))
	if w2.Code != http.StatusOK {
		t.Fatalf("RevokeOthers = %d: %s", w2.Code, w2.Body.String())
	}

	remaining, err := onlineSvc.GetUserOnlineSessionsContext(ctx, 7)
	if err != nil || len(remaining) != 1 || remaining[0].TokenID != "tok-current" {
		t.Fatalf("expected only tok-current remaining, got %+v err=%v", remaining, err)
	}
}
