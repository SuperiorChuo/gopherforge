package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/auth/internal/middleware"
	localmodel "github.com/go-admin-kit/services/auth/internal/model"
	"github.com/go-admin-kit/services/auth/internal/pkg/authsecret"
	authsvc "github.com/go-admin-kit/services/auth/internal/service/auth"
	systemsvc "github.com/go-admin-kit/services/auth/internal/service/system"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type apiMockOTPSender struct {
	lastCode string
}

func (m *apiMockOTPSender) ChannelReady(_ context.Context, _ string) bool { return true }
func (m *apiMockOTPSender) SendEmailOTP(_ context.Context, _, _, code string, _ time.Duration) error {
	m.lastCode = code
	return nil
}
func (m *apiMockOTPSender) SendSMSOTP(_ context.Context, _ uint, _, _, code string, _ time.Duration) error {
	m.lastCode = code
	return nil
}

func setupPhase2APIDB(t *testing.T) (*gorm.DB, *model.User, *localmodel.OAuth2Client) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&localmodel.Tenant{},
		&model.User{},
		&model.Role{},
		&localmodel.AuditLog{},
		&model.SystemSetting{},
		&model.ConsoleSession{},
		&model.PasswordHistory{},
		&localmodel.AuthIdentityProvider{},
		&localmodel.OAuth2Client{},
		&localmodel.OAuth2AccessToken{},
		&localmodel.OAuth2RefreshToken{},
		&localmodel.OAuth2Approval{},
		&localmodel.OAuth2DeviceCode{},
	); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	_ = authsecret.Configure("v1", "", nil, "test-jwt-secret-phase2-api-32bytes!!")
	t.Cleanup(jwt.SetConfig(jwt.JWTConfig{
		Secret:               "test-jwt-secret-phase2-api-32bytes!!",
		Issuer:               "test-issuer",
		AccessTokenExpire:    3600,
		RefreshTokenExpire:   7200,
		RefreshTokenRotation: true,
	}))
	db.Create(&localmodel.Tenant{ID: 1, Code: "default", Name: "Default", Status: 1})

	bcryptHash, _ := bcrypt.GenerateFromPassword([]byte("Initial!Pass123"), bcrypt.MinCost)
	now := time.Now()
	user := &model.User{
		TenantID:          1,
		Username:          "adminapi",
		Password:          string(bcryptHash),
		Email:             "adminapi@example.com",
		Phone:             "13900139000",
		Status:            1,
		IsPlatformAdmin:   true,
		PasswordChangedAt: &now,
	}
	db.Create(user)

	client := &localmodel.OAuth2Client{
		TenantID:        1,
		ClientID:        "gak_phase2_cli",
		Name:            "Phase2 CLI",
		ClientType:      localmodel.OAuth2ClientPublic,
		RedirectURIs:    []string{"https://client.example.com/cb"},
		Scopes:          []string{"openid", "profile"},
		GrantTypes:      []string{localmodel.GrantAuthorizationCode, localmodel.GrantRefreshToken, localmodel.GrantDeviceCode},
		AccessTokenTTL:  3600,
		RefreshTokenTTL: 86400,
		Status:          1,
	}
	db.Create(client)
	return db, user, client
}

func injectActorContext(userID uint, username string, tenantID uint, tokenType string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set("user_id", userID)
		c.Set("username", username)
		c.Set("tenant_id", tenantID)
		c.Set(gatewayauth.ContextKeyTokenType, tokenType)
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), middleware.TenantIDContextKey, tenantID))
		c.Next()
	}
}

func TestPhase2PATBlockedOnSensitiveEndpoints(t *testing.T) {
	db, user, _ := setupPhase2APIDB(t)
	r := gin.New()

	ssoAPI := NewSSOAPI(authsvc.NewSSOServiceWithDB(db, nil), authsvc.NewUserServiceWithDB(db), nil, systemsvc.NewAuditLogServiceWithDB(db))
	oidc := authsvc.NewOIDCService(db, "https://auth.example.com")
	oauth2API := NewOAuth2ServerAPI(authsvc.NewOAuth2ServerServiceWithDB(db, nil, oidc)).
		WithAuditService(systemsvc.NewAuditLogServiceWithDB(db))

	patGroup := r.Group("/api/v1", injectActorContext(user.ID, user.Username, 1, gatewayauth.TokenTypePAT))
	patGroup.POST("/auth/sso/admin/providers", middleware.RejectPATMiddleware(), ssoAPI.CreateAdminProvider)
	patGroup.POST("/oauth2/device/decision", middleware.RejectPATMiddleware(), oauth2API.PostDeviceDecision)
	patGroup.DELETE("/auth/oauth2/consents/:client_id", middleware.RejectPATMiddleware(), oauth2API.RevokeUserConsent)

	cases := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/v1/auth/sso/admin/providers", `{"slug":"a","name":"A","auth_url":"https://a.example/a","token_url":"https://a.example/t","client_id":"c"}`},
		{http.MethodPost, "/api/v1/oauth2/device/decision", `{"user_code":"BCDF-GHJK","decision":"approve"}`},
		{http.MethodDelete, "/api/v1/auth/oauth2/consents/gak_phase2_cli", ""},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s %s with PAT: status = %d, want 403 (%s)", tc.method, tc.path, w.Code, w.Body.String())
		}
	}
}

func TestPhase2OTPEndpointsHTTPFlow(t *testing.T) {
	db, _, _ := setupPhase2APIDB(t)
	sender := &apiMockOTPSender{}
	otpSvc := authsvc.NewOTPServiceWithDB(db, nil).WithSender(sender)
	otpAPI := NewOTPAPI(otpSvc, authsvc.NewUserServiceWithDB(db), nil, systemsvc.NewAuditLogServiceWithDB(db))

	r := gin.New()
	r.POST("/api/v1/auth/otp/send", otpAPI.Send)
	r.POST("/api/v1/auth/otp/login", otpAPI.Login)
	r.POST("/api/v1/auth/otp/reset-password", otpAPI.ResetPassword)

	// 1. Send login OTP.
	sendBody, _ := json.Marshal(map[string]any{
		"channel":     "email",
		"purpose":     "login",
		"target":      "adminapi@example.com",
		"tenant_code": "default",
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/otp/send", bytes.NewReader(sendBody))
	req.Host = "localhost:8000"
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || len(sender.lastCode) != 6 {
		t.Fatalf("POST /auth/otp/send: status=%d body=%s code=%q", w.Code, w.Body.String(), sender.lastCode)
	}

	// 2. Immediate resend hits 429 with Retry-After header.
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/auth/otp/send", bytes.NewReader(sendBody))
	req2.Host = "localhost:8000"
	req2.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusTooManyRequests || w2.Header().Get("Retry-After") == "" {
		t.Fatalf("expected 429 + Retry-After on cooldown, got %d header=%q", w2.Code, w2.Header().Get("Retry-After"))
	}

	// 3. Login with OTP succeeds and returns access_token.
	loginBody, _ := json.Marshal(map[string]any{
		"channel":     "email",
		"target":      "adminapi@example.com",
		"code":        sender.lastCode,
		"tenant_code": "default",
	})
	w3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodPost, "/api/v1/auth/otp/login", bytes.NewReader(loginBody))
	req3.Host = "localhost:8000"
	req3.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w3, req3)
	if w3.Code != http.StatusOK || !strings.Contains(w3.Body.String(), "access_token") {
		t.Fatalf("POST /auth/otp/login: status=%d body=%s", w3.Code, w3.Body.String())
	}
}

func TestPhase2DeviceFlowAndConsentsHTTPFlow(t *testing.T) {
	db, user, client := setupPhase2APIDB(t)
	oidc := authsvc.NewOIDCService(db, "https://auth.example.com")
	oauth2API := NewOAuth2ServerAPI(authsvc.NewOAuth2ServerServiceWithDB(db, nil, oidc)).
		WithAuditService(systemsvc.NewAuditLogServiceWithDB(db))

	r := gin.New()
	r.POST("/api/v1/oauth2/device_authorization", oauth2API.PostDeviceAuthorization)
	r.POST("/api/v1/oauth2/token", oauth2API.PostToken)
	r.GET("/api/v1/oauth2/logout", oauth2API.EndSession)

	jwtGroup := r.Group("/api/v1", injectActorContext(user.ID, user.Username, 1, gatewayauth.TokenTypeJWT))
	jwtGroup.GET("/oauth2/device", middleware.RejectPATMiddleware(), oauth2API.GetDeviceCode)
	jwtGroup.POST("/oauth2/device/decision", middleware.RejectPATMiddleware(), oauth2API.PostDeviceDecision)
	jwtGroup.GET("/auth/oauth2/consents", oauth2API.ListUserConsents)
	jwtGroup.DELETE("/auth/oauth2/consents/:client_id", middleware.RejectPATMiddleware(), oauth2API.RevokeUserConsent)

	// 1. Device authorization request.
	form := url.Values{"client_id": {client.ClientID}, "scope": {"openid profile"}}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/oauth2/device_authorization", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("device_authorization status=%d body=%s", w.Code, w.Body.String())
	}
	var devResp struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &devResp)

	// 2. Approve via authenticated endpoint.
	decBody, _ := json.Marshal(map[string]string{"user_code": devResp.UserCode, "decision": "approve"})
	wDec := httptest.NewRecorder()
	reqDec := httptest.NewRequest(http.MethodPost, "/api/v1/oauth2/device/decision", bytes.NewReader(decBody))
	reqDec.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wDec, reqDec)
	if wDec.Code != http.StatusOK {
		t.Fatalf("device decision status=%d body=%s", wDec.Code, wDec.Body.String())
	}

	// 3. Exchange device_code at /oauth2/token.
	tokForm := url.Values{
		"grant_type":  {localmodel.GrantDeviceCode},
		"client_id":   {client.ClientID},
		"device_code": {devResp.DeviceCode},
	}
	wTok := httptest.NewRecorder()
	reqTok := httptest.NewRequest(http.MethodPost, "/api/v1/oauth2/token", strings.NewReader(tokForm.Encode()))
	reqTok.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.ServeHTTP(wTok, reqTok)
	if wTok.Code != http.StatusOK {
		t.Fatalf("device token exchange status=%d body=%s", wTok.Code, wTok.Body.String())
	}
	var tokOut struct {
		IDToken string `json:"id_token"`
	}
	_ = json.Unmarshal(wTok.Body.Bytes(), &tokOut)
	if tokOut.IDToken == "" {
		t.Fatalf("expected id_token from device grant, got %s", wTok.Body.String())
	}

	// 4. OIDC /oauth2/logout rejects unregistered redirect URI and accepts registered redirect URI.
	wBadLogout := httptest.NewRecorder()
	r.ServeHTTP(wBadLogout, httptest.NewRequest(http.MethodGet,
		"/api/v1/oauth2/logout?id_token_hint="+url.QueryEscape(tokOut.IDToken)+"&post_logout_redirect_uri="+url.QueryEscape("https://evil.example/cb"), nil))
	if wBadLogout.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on open redirect logout, got %d", wBadLogout.Code)
	}

	wGoodLogout := httptest.NewRecorder()
	r.ServeHTTP(wGoodLogout, httptest.NewRequest(http.MethodGet,
		"/api/v1/oauth2/logout?id_token_hint="+url.QueryEscape(tokOut.IDToken)+"&post_logout_redirect_uri="+url.QueryEscape("https://client.example.com/cb")+"&state=ok", nil))
	if wGoodLogout.Code != http.StatusFound || wGoodLogout.Header().Get("Location") != "https://client.example.com/cb?state=ok" {
		t.Fatalf("expected 302 to registered logout URI, got %d location=%q", wGoodLogout.Code, wGoodLogout.Header().Get("Location"))
	}

	// 5. List & revoke user consents.
	wList := httptest.NewRecorder()
	r.ServeHTTP(wList, httptest.NewRequest(http.MethodGet, "/api/v1/auth/oauth2/consents", nil))
	if wList.Code != http.StatusOK || !strings.Contains(wList.Body.String(), client.ClientID) {
		t.Fatalf("GET /auth/oauth2/consents status=%d body=%s", wList.Code, wList.Body.String())
	}

	wRev := httptest.NewRecorder()
	r.ServeHTTP(wRev, httptest.NewRequest(http.MethodDelete, "/api/v1/auth/oauth2/consents/"+client.ClientID, nil))
	if wRev.Code != http.StatusOK {
		t.Fatalf("DELETE /auth/oauth2/consents status=%d body=%s", wRev.Code, wRev.Body.String())
	}
}
