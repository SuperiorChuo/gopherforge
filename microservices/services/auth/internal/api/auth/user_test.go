package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	localmodel "github.com/go-admin-kit/services/auth/internal/model"
	authsvc "github.com/go-admin-kit/services/auth/internal/service/auth"
	"github.com/go-admin-kit/services/auth/internal/service/system"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	"github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-admin-kit/services/shared/pkg/response"
	goredis "github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func TestRefreshTokenRequiresActiveUser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Cleanup(jwt.SetConfig(jwt.JWTConfig{
		Secret: "refresh-test-secret-at-least-32-characters", Issuer: "refresh-test",
		AccessTokenExpire: 3600, RefreshTokenExpire: 7200, RefreshTokenRotation: true,
	}))
	redis := goredis.NewClient(&goredis.Options{Addr: miniredis.RunT(t).Addr()})
	jwt.SetRedis(redis)
	t.Cleanup(func() {
		jwt.SetRedis(nil)
		_ = redis.Close()
	})

	for _, tt := range []struct {
		name          string
		platformAdmin bool
		mutate        func(*gorm.DB, *model.User) error
		wantStatus    int
	}{
		{name: "enabled", wantStatus: http.StatusOK},
		{name: "enabled platform admin", platformAdmin: true, wantStatus: http.StatusOK},
		{name: "deleted after token issuance", wantStatus: http.StatusUnauthorized, mutate: func(db *gorm.DB, user *model.User) error {
			return db.Delete(user).Error
		}},
		{name: "disabled after token issuance", wantStatus: http.StatusUnauthorized, mutate: func(db *gorm.DB, user *model.User) error {
			return db.Model(user).Update("status", 0).Error
		}},
		{name: "other non-enabled status", wantStatus: http.StatusUnauthorized, mutate: func(db *gorm.DB, user *model.User) error {
			return db.Model(user).Update("status", 2).Error
		}},
		{name: "user lookup fails", wantStatus: http.StatusUnauthorized, mutate: func(db *gorm.DB, _ *model.User) error {
			return db.Migrator().DropTable(&model.User{})
		}},
		{name: "tenant disabled", wantStatus: http.StatusUnauthorized, mutate: func(db *gorm.DB, user *model.User) error {
			return db.Model(&localmodel.Tenant{}).Where("id = ?", user.TenantID).Update("status", 0).Error
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
			if err != nil {
				t.Fatal(err)
			}
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			sqlDB.SetMaxOpenConns(1)
			t.Cleanup(func() { _ = sqlDB.Close() })
			if err := db.AutoMigrate(&model.User{}, &localmodel.Tenant{}); err != nil {
				t.Fatal(err)
			}
			user := &model.User{ID: 7, TenantID: 2, Username: "fixture", Status: 1, IsPlatformAdmin: tt.platformAdmin}
			if err := db.Create(&localmodel.Tenant{ID: user.TenantID, Code: "fixture", Name: "fixture", Status: 1}).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Create(user).Error; err != nil {
				t.Fatal(err)
			}
			_, token, err := jwt.GenerateTokenWithTenantPlatformAndAccessTTL(user.ID, user.Username, user.TenantID, tt.platformAdmin, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			if tt.mutate != nil {
				if err := tt.mutate(db, user); err != nil {
					t.Fatal(err)
				}
			}

			online := &fakeOnlineUserWriter{called: make(chan context.Context, 1)}
			api := &UserAPI{userService: authsvc.NewUserServiceWithDB(db), onlineUserService: online}
			router := gin.New()
			router.POST("/api/v1/refresh", api.RefreshToken)
			req := httptest.NewRequest(http.MethodPost, "/api/v1/refresh", strings.NewReader(`{"refresh_token":"`+token+`"}`))
			req.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, req)
			var payload struct {
				ErrorCode response.ErrorCode `json:"error_code"`
				Data      LoginResponseData  `json:"data"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; returned access token = %v", recorder.Code, tt.wantStatus, payload.Data.AccessToken != "")
			}
			if tt.wantStatus != http.StatusOK {
				if payload.ErrorCode != response.ErrorCodeAuthTokenInvalid || payload.Data.AccessToken != "" || payload.Data.RefreshToken != "" {
					t.Fatal("rejected account must receive AUTH_TOKEN_INVALID without a token pair")
				}
				if _, err := jwt.ParseRefreshClaimsContext(context.Background(), token); err != nil {
					t.Fatalf("rejected account reached token rotation: %v", err)
				}
				return
			}
			for _, minted := range []struct{ token, kind string }{
				{payload.Data.AccessToken, jwt.AccessTokenType},
				{payload.Data.RefreshToken, jwt.RefreshTokenType},
			} {
				claims, err := jwt.ParseTokenContext(context.Background(), minted.token)
				if err != nil {
					t.Fatalf("parse %s: %v", minted.kind, err)
				}
				if claims.UserID != user.ID || claims.Username != user.Username || claims.TenantID != user.TenantID || claims.PlatformAdmin != tt.platformAdmin || claims.TokenType != minted.kind {
					t.Fatalf("refreshed %s changed account identity", minted.kind)
				}
			}
			if _, err := jwt.ParseRefreshClaimsContext(context.Background(), token); !errors.Is(err, jwt.ErrRevokedToken) {
				t.Fatalf("old refresh token was not consumed: %v", err)
			}
			_ = receiveOnlineUserContext(t, online.called)
		})
	}
}

func TestUserResponsePreservesPlatformAdminFlag(t *testing.T) {
	for _, tt := range []struct {
		name          string
		platformAdmin bool
		permissions   []string
	}{
		{name: "platform admin without wildcard", platformAdmin: true, permissions: []string{"system:gateway:list"}},
		{name: "tenant admin with wildcard", permissions: []string{"*"}},
		{name: "ordinary user"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			user := &model.User{ID: 7, Username: "fixture", IsPlatformAdmin: tt.platformAdmin}
			dto := ConvertUserToResponse(user, tt.permissions)
			// Login (including TOTP) and /user/me must carry the same explicit
			// boolean; permissions must never imply platform identity.
			for name, payload := range map[string]any{
				"profile": dto,
				"login":   LoginResponseData{User: dto},
			} {
				t.Run(name, func(t *testing.T) {
					body, err := json.Marshal(payload)
					if err != nil {
						t.Fatal(err)
					}
					type identity struct {
						IsPlatformAdmin *bool `json:"is_platform_admin"`
					}
					var decoded struct {
						identity
						User identity `json:"user"`
					}
					if err := json.Unmarshal(body, &decoded); err != nil {
						t.Fatal(err)
					}
					flag := decoded.IsPlatformAdmin
					if name == "login" {
						flag = decoded.User.IsPlatformAdmin
					}
					if flag == nil {
						t.Fatal("response omitted is_platform_admin")
					}
					if *flag != tt.platformAdmin {
						t.Fatalf("is_platform_admin = %v, want %v", *flag, tt.platformAdmin)
					}
				})
			}
		})
	}
}

func TestRecordOnlineUserAsyncUsesDetachedTimeoutContext(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	cancel()

	fake := &fakeOnlineUserWriter{
		called: make(chan context.Context, 1),
		done:   make(chan struct{}),
	}
	api := &UserAPI{onlineUserService: fake}

	api.recordOnlineUserAsync(parent, system.OnlineUser{TokenID: "token-a"}, time.Hour)

	ctx := receiveOnlineUserContext(t, fake.called)
	if err := ctx.Err(); err != nil {
		t.Fatalf("online user context was canceled by parent context: %v", err)
	}

	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("online user context has no deadline")
	}
	remaining := time.Until(deadline)
	if remaining <= 0 || remaining > onlineUserWriteTimeout {
		t.Fatalf("online user context deadline = %s from now, want within %s", remaining, onlineUserWriteTimeout)
	}

	close(fake.done)
}

func TestRecordOnlineUserAsyncLogsFailureAndReturnsImmediately(t *testing.T) {
	core, logs := observer.New(zap.ErrorLevel)
	previousLogger := logger.Logger
	logger.Logger = zap.New(core)
	t.Cleanup(func() {
		logger.Logger = previousLogger
	})

	fake := &fakeOnlineUserWriter{
		err:    errors.New("redis unavailable"),
		called: make(chan context.Context, 1),
		done:   make(chan struct{}),
	}
	api := &UserAPI{onlineUserService: fake}

	returned := make(chan struct{})
	go func() {
		api.recordOnlineUserAsync(context.Background(), system.OnlineUser{TokenID: "token-a"}, time.Hour)
		close(returned)
	}()

	select {
	case <-returned:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("recordOnlineUserAsync blocked on online user write")
	}

	_ = receiveOnlineUserContext(t, fake.called)
	close(fake.done)

	deadline := time.After(time.Second)
	for logs.Len() == 0 {
		select {
		case <-deadline:
			t.Fatal("expected failure log for online user write")
		default:
			time.Sleep(10 * time.Millisecond)
		}
	}

	entry := logs.All()[0]
	if entry.Message != "failed to record online user" {
		t.Fatalf("log message = %q, want %q", entry.Message, "failed to record online user")
	}
}

func receiveOnlineUserContext(t *testing.T, ch <-chan context.Context) context.Context {
	t.Helper()

	select {
	case ctx := <-ch:
		return ctx
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for online user write")
		return nil
	}
}

type fakeOnlineUserWriter struct {
	err    error
	called chan context.Context
	done   chan struct{}
}

func (f *fakeOnlineUserWriter) SetOnlineUserContext(ctx context.Context, _ system.OnlineUser, _ time.Duration) error {
	f.called <- ctx
	if f.done != nil {
		<-f.done
	}
	return f.err
}

func (f *fakeOnlineUserWriter) RemoveOnlineUserContext(context.Context, string) error {
	return nil
}
