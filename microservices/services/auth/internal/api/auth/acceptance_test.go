package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/auth/internal/config"
	"github.com/go-admin-kit/services/auth/internal/events"
	localmodel "github.com/go-admin-kit/services/auth/internal/model"
	"github.com/go-admin-kit/services/auth/internal/pkg/runtimeconfig"
	authsvc "github.com/go-admin-kit/services/auth/internal/service/auth"
	"github.com/go-admin-kit/services/auth/internal/service/system"
	"github.com/go-admin-kit/services/shared/pkg/cache"
	"github.com/go-admin-kit/services/shared/pkg/captcha"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	"github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-admin-kit/services/shared/pkg/response"
	goredis "github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

const authAPITestPassword = "TestAccountPassword123"
const authAPITestTenantID = 7

// These tests own their database and cache. They must also run in a fresh test
// process with no application startup, database globals, or external services.
func TestUserAPI_Register(t *testing.T) {
	for _, tc := range []struct {
		name       string
		prepare    func(*testing.T, *authAPIFixture, map[string]string)
		wantStatus int
		wantCode   response.ErrorCode
		wantUsers  int64
	}{
		{name: "success", wantStatus: http.StatusOK, wantUsers: 1},
		{name: "missing invite", wantStatus: http.StatusBadRequest, wantCode: response.ErrorCodeBadRequest,
			prepare: func(_ *testing.T, _ *authAPIFixture, body map[string]string) { delete(body, "invite_token") }},
		{name: "invalid invite", wantStatus: http.StatusBadRequest, wantCode: response.ErrorCodeBadRequest,
			prepare: func(_ *testing.T, _ *authAPIFixture, body map[string]string) {
				body["invite_token"] = "test-unknown-invite"
			}},
		{name: "expired invite", wantStatus: http.StatusBadRequest, wantCode: response.ErrorCodeBadRequest,
			prepare: func(t *testing.T, f *authAPIFixture, _ map[string]string) {
				f.updateInvite(t, "expires_at", time.Now().Add(-time.Hour))
			}},
		{name: "revoked invite", wantStatus: http.StatusBadRequest, wantCode: response.ErrorCodeBadRequest,
			prepare: func(t *testing.T, f *authAPIFixture, _ map[string]string) {
				f.updateInvite(t, "revoked_at", time.Now())
			}},
		{name: "used invite", wantStatus: http.StatusBadRequest, wantCode: response.ErrorCodeBadRequest,
			prepare: func(t *testing.T, f *authAPIFixture, _ map[string]string) { f.updateInvite(t, "used_at", time.Now()) }},
		{name: "weak password", wantStatus: http.StatusBadRequest, wantCode: response.ErrorCodeAuthPasswordValidationFailed,
			prepare: func(_ *testing.T, _ *authAPIFixture, body map[string]string) { body["password"] = "weak" }},
		{name: "invalid email", wantStatus: http.StatusBadRequest, wantCode: response.ErrorCodeBadRequest,
			prepare: func(_ *testing.T, _ *authAPIFixture, body map[string]string) { body["email"] = "invalid" }},
		{name: "duplicate username", wantStatus: http.StatusBadRequest, wantCode: response.ErrorCodeAuthUsernameAlreadyExists, wantUsers: 1,
			prepare: func(t *testing.T, f *authAPIFixture, body map[string]string) {
				f.seedUser(t, body["username"], "other@example.test")
			}},
		{name: "duplicate email", wantStatus: http.StatusBadRequest, wantCode: response.ErrorCodeAuthEmailAlreadyExists, wantUsers: 1,
			prepare: func(t *testing.T, f *authAPIFixture, body map[string]string) { f.seedUser(t, "other", body["email"]) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAuthAPIFixture(t)
			body := map[string]string{"username": "fixture", "password": authAPITestPassword, "email": "fixture@example.test", "invite_token": f.inviteToken}
			if tc.prepare != nil {
				tc.prepare(t, f, body)
			}
			recorder, payload := f.request(t, "/api/v1/register", body)
			assertAuthAPIStatus(t, recorder, payload, tc.wantStatus, tc.wantCode)
			assertAuthAPISecretsAbsent(t, recorder.Body.Bytes(), body["password"], f.inviteToken)
			f.assertUserCount(t, tc.wantUsers)
			if tc.wantStatus != http.StatusOK {
				assertAuthAPIRejectedData(t, payload)
				return
			}
			var returned model.User
			if err := json.Unmarshal(payload.Data, &returned); err != nil {
				t.Fatal(err)
			}
			var saved model.User
			if err := f.db.First(&saved, returned.ID).Error; err != nil {
				t.Fatal(err)
			}
			if returned.ID == 0 || returned.Username != body["username"] || returned.Email != body["email"] || returned.TenantID != authAPITestTenantID || returned.Status != 1 || returned.IsPlatformAdmin {
				t.Fatal("registration response did not describe the newly persisted ordinary account")
			}
			if saved.Username != returned.Username || saved.Email != returned.Email || saved.TenantID != returned.TenantID || saved.Status != 1 || saved.IsPlatformAdmin || !saved.MustChangePassword {
				t.Fatal("persisted registration identity or initial account policy differs from the response")
			}
			if err := bcrypt.CompareHashAndPassword([]byte(saved.Password), []byte(body["password"])); err != nil {
				t.Fatal("registration did not persist a usable password hash")
			}
			cost, err := bcrypt.Cost([]byte(saved.Password))
			if err != nil || cost != bcrypt.DefaultCost {
				t.Fatal("registration password hash did not use the configured default cost")
			}
			var invite model.Invite
			if err := f.db.First(&invite, f.invite.ID).Error; err != nil {
				t.Fatal(err)
			}
			if invite.UsedAt == nil {
				t.Fatal("successful registration did not consume the invite")
			}
			// A replay must not create a second account even with a new identity.
			body["username"], body["email"] = "replay", "replay@example.test"
			replayed, replayPayload := f.request(t, "/api/v1/register", body)
			assertAuthAPIStatus(t, replayed, replayPayload, http.StatusBadRequest, response.ErrorCodeBadRequest)
			assertAuthAPIRejectedData(t, replayPayload)
			f.assertUserCount(t, 1)
		})
	}
}

func TestUserAPI_Login(t *testing.T) {
	for _, tc := range []struct {
		name       string
		prepare    func(*testing.T, *authAPIFixture, map[string]string)
		wantStatus int
		wantCode   response.ErrorCode
	}{
		{name: "success", wantStatus: http.StatusOK},
		{name: "wrong password", wantStatus: http.StatusUnauthorized, wantCode: response.ErrorCodeAuthInvalidCredentials,
			prepare: func(_ *testing.T, _ *authAPIFixture, body map[string]string) {
				body["password"] = "WrongTestPassword123"
			}},
		{name: "unknown account", wantStatus: http.StatusUnauthorized, wantCode: response.ErrorCodeAuthInvalidCredentials,
			prepare: func(_ *testing.T, _ *authAPIFixture, body map[string]string) { body["username"] = "unknown" }},
		{name: "disabled account", wantStatus: http.StatusUnauthorized, wantCode: response.ErrorCodeAuthUserDisabled,
			prepare: func(t *testing.T, f *authAPIFixture, _ map[string]string) {
				if err := f.db.Model(&model.User{}).Where("id = ?", f.user.ID).Update("status", 0).Error; err != nil {
					t.Fatal(err)
				}
			}},
		{name: "invalid captcha", wantStatus: http.StatusBadRequest, wantCode: response.ErrorCodeAuthInvalidCaptcha,
			prepare: func(_ *testing.T, _ *authAPIFixture, body map[string]string) { body["captcha_code"] = "WRONG" }},
		{name: "missing captcha", wantStatus: http.StatusBadRequest, wantCode: response.ErrorCodeBadRequest,
			prepare: func(_ *testing.T, _ *authAPIFixture, body map[string]string) { delete(body, "captcha_id") }},
		{name: "missing password", wantStatus: http.StatusBadRequest, wantCode: response.ErrorCodeBadRequest,
			prepare: func(_ *testing.T, _ *authAPIFixture, body map[string]string) { delete(body, "password") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAuthAPIFixture(t)
			f.seedUser(t, "fixture", "fixture@example.test")
			if err := f.cache.SetLoginCaptchaContext(t.Context(), "test-captcha", "A7K9"); err != nil {
				t.Fatal(err)
			}
			body := map[string]string{"username": f.user.Username, "password": authAPITestPassword, "tenant_code": "fixture", "captcha_id": "test-captcha", "captcha_code": "A7K9"}
			if tc.prepare != nil {
				tc.prepare(t, f, body)
			}
			recorder, payload := f.request(t, "/api/v1/login", body)
			assertAuthAPIStatus(t, recorder, payload, tc.wantStatus, tc.wantCode)
			assertAuthAPISecretsAbsent(t, recorder.Body.Bytes(), authAPITestPassword, body["password"], f.user.Password)
			f.assertUserCount(t, 1)
			if tc.wantStatus != http.StatusOK {
				assertAuthAPIRejectedData(t, payload)
				return
			}
			var login LoginResponseData
			if err := json.Unmarshal(payload.Data, &login); err != nil {
				t.Fatal(err)
			}
			if login.User.ID != f.user.ID || login.User.Username != f.user.Username || login.User.IsPlatformAdmin || login.RequiresTOTP || login.TOTPChallengeID != "" {
				t.Fatal("login response changed account identity or authentication mode")
			}
			ids := make(map[string]bool)
			for _, token := range []struct {
				value, kind string
				ttl         time.Duration
			}{
				{login.AccessToken, jwt.AccessTokenType, time.Hour},
				{login.RefreshToken, jwt.RefreshTokenType, 2 * time.Hour},
			} {
				claims, err := jwt.ParseTokenContext(t.Context(), token.value)
				if err != nil {
					t.Fatalf("parse issued %s token: %v", token.kind, err)
				}
				if claims.UserID != f.user.ID || claims.Username != f.user.Username || claims.TenantID != authAPITestTenantID || claims.PlatformAdmin || claims.TokenType != token.kind || claims.Issuer != "auth-api-test" || claims.ID == "" {
					t.Fatalf("issued %s token has incorrect identity, issuer or type", token.kind)
				}
				if claims.IssuedAt == nil || claims.ExpiresAt == nil || claims.ExpiresAt.Sub(claims.IssuedAt.Time) != token.ttl || !claims.ExpiresAt.After(time.Now()) {
					t.Fatalf("issued %s token has incorrect lifetime", token.kind)
				}
				if ids[claims.ID] {
					t.Fatal("access and refresh tokens share an identifier")
				}
				ids[claims.ID] = true
			}
			if f.lastOnline == nil || f.lastOnline.UserID != f.user.ID || f.lastOnline.Username != f.user.Username || !ids[f.lastOnline.TokenID] {
				t.Fatal("online record belongs to a different login")
			}
			// The same captcha must not authorize a second request.
			replayed, replayPayload := f.request(t, "/api/v1/login", body)
			assertAuthAPIStatus(t, replayed, replayPayload, http.StatusBadRequest, response.ErrorCodeAuthInvalidCaptcha)
			assertAuthAPIRejectedData(t, replayPayload)
		})
	}
}

type authAPIFixture struct {
	db          *gorm.DB
	cache       *cache.CacheService
	router      *gin.Engine
	invite      model.Invite
	inviteToken string
	user        model.User
	online      *authAPIOnlineRecorder
	lastOnline  *system.OnlineUser
}

type authAPIResponse struct {
	Code      int                `json:"code"`
	ErrorCode response.ErrorCode `json:"error_code"`
	Data      json.RawMessage    `json:"data"`
	body      []byte
}

func newAuthAPIFixture(t *testing.T) *authAPIFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() {
		if err := sqlDB.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := db.AutoMigrate(&localmodel.Tenant{}, &model.User{}, &model.Invite{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&localmodel.Tenant{ID: authAPITestTenantID, Code: "fixture", Name: "fixture", Status: 1}).Error; err != nil {
		t.Fatal(err)
	}
	client := goredis.NewClient(&goredis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	cacheService := cache.NewCacheServiceWithClient(client)
	captcha.SetStore(cacheService)
	t.Cleanup(func() { captcha.SetStore(nil) })
	t.Cleanup(jwt.SetConfig(jwt.JWTConfig{Secret: "auth-api-test-secret-at-least-32-characters", Issuer: "auth-api-test", AccessTokenExpire: 3600, RefreshTokenExpire: 7200}))
	t.Cleanup(jwt.SetTokenBlacklistStore(authAPIBlacklist{client: client}))
	previousSecurity := config.Cfg.Security
	config.Cfg.Security.LoginLimit.Enabled = false
	config.Cfg.Security.DefaultAdmin.ForceChangePassword = false
	t.Cleanup(func() { config.Cfg.Security = previousSecurity })
	t.Cleanup(runtimeconfig.SetSecurityPolicyStore(nil))
	t.Cleanup(events.SetDefault(nil))
	f := &authAPIFixture{db: db, cache: cacheService, router: gin.New(), inviteToken: "test-invite-" + rand.Text(), online: &authAPIOnlineRecorder{calls: make(chan authAPIOnlineCall, 1)}}
	hash := sha256.Sum256([]byte(f.inviteToken))
	f.invite = model.Invite{TenantID: authAPITestTenantID, TokenHash: hex.EncodeToString(hash[:]), ExpiresAt: time.Now().Add(time.Hour)}
	if err := db.Create(&f.invite).Error; err != nil {
		t.Fatal(err)
	}
	api := &UserAPI{userService: authsvc.NewUserServiceWithDB(db), onlineUserService: f.online}
	f.router.POST("/api/v1/register", api.Register)
	f.router.POST("/api/v1/login", api.Login)
	return f
}

func (f *authAPIFixture) seedUser(t *testing.T, username, email string) {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(authAPITestPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	f.user = model.User{ID: 42, TenantID: authAPITestTenantID, Username: username, Email: email, Password: string(hash), PasswordChangedAt: &now, Status: 1}
	if err := f.db.Create(&f.user).Error; err != nil {
		t.Fatal(err)
	}
}

func (f *authAPIFixture) updateInvite(t *testing.T, field string, value any) {
	t.Helper()
	if err := f.db.Model(&model.Invite{}).Where("id = ?", f.invite.ID).Update(field, value).Error; err != nil {
		t.Fatal(err)
	}
}

func (f *authAPIFixture) request(t *testing.T, path string, body map[string]string) (*httptest.ResponseRecorder, authAPIResponse) {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(encoded)))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "192.0.2.10:1234"
	recorder := httptest.NewRecorder()
	f.router.ServeHTTP(recorder, req)
	var payload authAPIResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode API response: %v", err)
	}
	payload.body = recorder.Body.Bytes()
	// Drain the async writer before any assertion can end the test and restore
	// globals. Its context is cancelled by the handler's deferred cleanup.
	if path == "/api/v1/login" {
		var login LoginResponseData
		if err := json.Unmarshal(payload.Data, &login); err == nil && login.AccessToken != "" {
			select {
			case call := <-f.online.calls:
				select {
				case <-call.ctx.Done():
					f.lastOnline = &call.user
				case <-time.After(time.Second):
					t.Fatal("online-user goroutine did not complete its cleanup")
				}
			case <-time.After(time.Second):
				t.Fatal("successful login did not complete the online-user write")
			}
		}
	}
	return recorder, payload
}

func (f *authAPIFixture) assertUserCount(t *testing.T, want int64) {
	t.Helper()
	var count int64
	if err := f.db.Model(&model.User{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != want {
		t.Fatalf("persisted users = %d, want %d", count, want)
	}
}

func assertAuthAPIStatus(t *testing.T, recorder *httptest.ResponseRecorder, payload authAPIResponse, status int, code response.ErrorCode) {
	t.Helper()
	if recorder.Code != status || payload.Code != status || payload.ErrorCode != code {
		t.Fatalf("HTTP/code/error_code = %d/%d/%q, want %d/%d/%q", recorder.Code, payload.Code, payload.ErrorCode, status, status, code)
	}
}

func assertAuthAPIRejectedData(t *testing.T, payload authAPIResponse) {
	t.Helper()
	if len(payload.Data) != 0 && string(payload.Data) != "null" {
		t.Fatal("rejected request returned account or token data")
	}
	for _, key := range []string{"access_token", "refresh_token", "totp_challenge_id"} {
		if strings.Contains(string(payload.body), `"`+key+`":`) {
			t.Fatalf("rejected request exposed token field %q", key)
		}
	}
}

func assertAuthAPISecretsAbsent(t *testing.T, body []byte, secrets ...string) {
	t.Helper()
	for _, secret := range secrets {
		if secret != "" && strings.Contains(string(body), secret) {
			t.Fatal("API response exposed a request credential or stored password hash")
		}
	}
	for _, key := range []string{"password", "password_hash", "totp_secret", "token_hash", "invite_token"} {
		if strings.Contains(string(body), `"`+key+`":`) {
			t.Fatalf("API response exposed forbidden field %q", key)
		}
	}
}

type authAPIOnlineCall struct {
	ctx  context.Context
	user system.OnlineUser
}

type authAPIOnlineRecorder struct{ calls chan authAPIOnlineCall }

func (r *authAPIOnlineRecorder) SetOnlineUserContext(ctx context.Context, user system.OnlineUser, _ time.Duration) error {
	r.calls <- authAPIOnlineCall{ctx: ctx, user: user}
	return nil
}
func (*authAPIOnlineRecorder) RemoveOnlineUserContext(context.Context, string) error { return nil }

type authAPIBlacklist struct{ client *goredis.Client }

func (s authAPIBlacklist) SetTokenID(ctx context.Context, id string, ttl time.Duration) error {
	return s.client.Set(ctx, "test:revoked:"+id, "1", ttl).Err()
}
func (s authAPIBlacklist) HasTokenID(ctx context.Context, id string) (bool, error) {
	count, err := s.client.Exists(ctx, "test:revoked:"+id).Result()
	return count > 0, err
}
