package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/auth/internal/middleware"
	localmodel "github.com/go-admin-kit/services/auth/internal/model"
	"github.com/go-admin-kit/services/auth/internal/pkg/authsecret"
	"github.com/go-admin-kit/services/auth/internal/pkg/runtimeconfig"
	authsvc "github.com/go-admin-kit/services/auth/internal/service/auth"
	systemsvc "github.com/go-admin-kit/services/auth/internal/service/system"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupPhase3APIDB(t *testing.T) (*gorm.DB, *model.User, string, *localmodel.OAuth2Client) {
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
		&model.TOTPRecoveryCode{},
		&localmodel.AuditLog{},
		&model.PersonalAccessToken{},
		&localmodel.AuthIdentityProvider{},
		&localmodel.OAuth2Client{},
		&localmodel.OAuth2AccessToken{},
		&localmodel.OAuth2RefreshToken{},
		&localmodel.OAuth2Approval{},
		&localmodel.UserWebAuthnCredential{},
	); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	_ = authsecret.Configure("v1", "", nil, "test-jwt-secret-phase3-api-32bytes!!")
	t.Cleanup(jwt.SetConfig(jwt.JWTConfig{
		Secret:               "test-jwt-secret-phase3-api-32bytes!!",
		Issuer:               "test-issuer",
		AccessTokenExpire:    3600,
		RefreshTokenExpire:   7200,
		RefreshTokenRotation: true,
	}))
	db.Create(&localmodel.Tenant{ID: 1, Code: "default", Name: "Default", Status: 1})

	bcryptHash, _ := bcrypt.GenerateFromPassword([]byte("StepUp!Pass2026"), bcrypt.MinCost)
	totpKey, _ := totp.Generate(totp.GenerateOpts{Issuer: "GopherForge", AccountName: "stepupadmin"})
	sealedTOTP, _ := authsecret.SealTOTPSecret(1, totpKey.Secret())
	now := time.Now()
	user := &model.User{
		TenantID:          1,
		Username:          "stepupadmin",
		Password:          string(bcryptHash),
		Email:             "stepupadmin@example.com",
		TOTPSecret:        sealedTOTP,
		TOTPEnabled:       true,
		Status:            1,
		IsPlatformAdmin:   true,
		PasswordChangedAt: &now,
	}
	db.Create(user)

	client := &localmodel.OAuth2Client{
		TenantID:         1,
		ClientID:         "gak_phase3_conf",
		ClientSecretHash: string(bcryptHash),
		Name:             "Phase3 Confidential",
		ClientType:       localmodel.OAuth2ClientConfidential,
		RedirectURIs:     []string{"https://app.example.com/cb"},
		Scopes:           []string{"openid", "profile"},
		GrantTypes:       []string{localmodel.GrantAuthorizationCode},
		AccessTokenTTL:   3600,
		RefreshTokenTTL:  86400,
		Status:           1,
	}
	db.Create(client)
	return db, user, totpKey.Secret(), client
}

func issueTestStepUpToken(t *testing.T, r *gin.Engine, scope, totpSecret string) string {
	t.Helper()
	code, _ := totp.GenerateCode(totpSecret, time.Now())
	body, _ := json.Marshal(map[string]string{
		"scope":            scope,
		"current_password": "StepUp!Pass2026",
		"totp_code":        code,
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/step-up/verify", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /auth/step-up/verify (%s) status=%d body=%s", scope, w.Code, w.Body.String())
	}
	var resp struct {
		Data struct {
			StepUpToken string `json:"step_up_token"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Data.StepUpToken == "" {
		t.Fatalf("empty step_up_token: %s", w.Body.String())
	}
	return resp.Data.StepUpToken
}

func TestPhase3StepUpEnforcementAcrossHighRiskEndpoints(t *testing.T) {
	db, user, totpSecret, client := setupPhase3APIDB(t)
	waSvc := authsvc.NewWebAuthnServiceWithDB(db, nil)
	stepUpSvc := authsvc.NewStepUpServiceWithDB(db, nil, waSvc)
	auditSvc := systemsvc.NewAuditLogServiceWithDB(db)

	stepUpAPI := NewGeneralStepUpAPI(stepUpSvc, auditSvc)
	ssoAPI := NewSSOAPI(authsvc.NewSSOServiceWithDB(db, nil), authsvc.NewUserServiceWithDB(db), nil, auditSvc).WithStepUpService(stepUpSvc)
	oauth2AdminAPI := NewOAuth2AdminAPI(authsvc.NewOAuth2ClientServiceWithDB(db), auditSvc).WithStepUpService(stepUpSvc)
	patAPI := NewPATAPI(authsvc.NewPATServiceWithDeps(db, nil)).WithAuditService(auditSvc).WithStepUpService(stepUpSvc)
	userAPI := NewUserAPIWithServices(authsvc.NewUserServiceWithDB(db), authsvc.NewConsoleRouteServiceWithDB(db), authsvc.NewConsoleSessionServiceWithDB(db), nil, auditSvc).
		WithStepUpService(stepUpSvc).WithWebAuthnService(waSvc)
	passkeyAPI := NewWebAuthnAPI(waSvc, authsvc.NewUserServiceWithDB(db), nil, auditSvc)

	r := gin.New()
	jwtGroup := r.Group("/api/v1", injectActorContext(user.ID, user.Username, 1, gatewayauth.TokenTypeJWT))
	jwtGroup.GET("/auth/step-up/methods", middleware.RejectPATMiddleware(), stepUpAPI.GetMethods)
	jwtGroup.POST("/auth/step-up/verify", middleware.RejectPATMiddleware(), stepUpAPI.VerifyPassword)
	jwtGroup.GET("/auth/passkeys", middleware.RejectPATMiddleware(), passkeyAPI.ListPasskeys)
	jwtGroup.POST("/auth/sso/admin/providers", middleware.RejectPATMiddleware(), ssoAPI.CreateAdminProvider)
	jwtGroup.POST("/oauth2/clients/:id/reset-secret", middleware.RejectPATMiddleware(), oauth2AdminAPI.ResetSecret)
	jwtGroup.POST("/user/tokens", middleware.RejectPATMiddleware(), patAPI.Create)
	jwtGroup.POST("/user/2fa/disable", middleware.RejectPATMiddleware(), userAPI.DisableTOTP)

	// 1. Methods endpoint works for JWT actor.
	wMethods := httptest.NewRecorder()
	r.ServeHTTP(wMethods, httptest.NewRequest(http.MethodGet, "/api/v1/auth/step-up/methods", nil))
	if wMethods.Code != http.StatusOK || !strings.Contains(wMethods.Body.String(), `"has_totp":true`) {
		t.Fatalf("GET /auth/step-up/methods: %d %s", wMethods.Code, wMethods.Body.String())
	}

	// 2. Narrow read-only PAT creation succeeds WITHOUT Step-Up token.
	wReadPAT := httptest.NewRecorder()
	reqReadPAT := httptest.NewRequest(http.MethodPost, "/api/v1/user/tokens", strings.NewReader(`{"name":"readonly-ci","scopes":["ticket:read"]}`))
	reqReadPAT.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wReadPAT, reqReadPAT)
	if wReadPAT.Code != http.StatusOK {
		t.Fatalf("narrow read PAT should succeed without step-up, got %d %s", wReadPAT.Code, wReadPAT.Body.String())
	}

	// 3. Privileged PAT creation (`*`, blank/comma-only scopes, or mutating scopes) WITHOUT Step-Up token is BLOCKED with 403 AUTH_STEP_UP_REQUIRED!
	for _, payload := range []string{
		`{"name":"admin-cli","scopes":["*"]}`,
		`{"name":"blank-space","scopes":[" "]}`,
		`{"name":"blank-comma","scopes":[","]}`,
		`{"name":"blank-mixed","scopes":["", " , "]}`,
		`{"name":"embedded-star","scopes":["ticket:read,*"]}`,
		`{"name":"mutating-create","scopes":["ticket:create"]}`,
		`{"name":"mutating-update","scopes":["ticket:update"]}`,
	} {
		wPrivNoSU := httptest.NewRecorder()
		reqPrivNoSU := httptest.NewRequest(http.MethodPost, "/api/v1/user/tokens", strings.NewReader(payload))
		reqPrivNoSU.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(wPrivNoSU, reqPrivNoSU)
		if wPrivNoSU.Code != http.StatusForbidden || !strings.Contains(wPrivNoSU.Body.String(), "AUTH_STEP_UP_REQUIRED") {
			t.Fatalf("privileged PAT %s without step-up = %d %s, want 403 AUTH_STEP_UP_REQUIRED", payload, wPrivNoSU.Code, wPrivNoSU.Body.String())
		}
	}

	// With valid Step-Up token (single-use), privileged PAT creation succeeds, replay fails!
	patToken := issueTestStepUpToken(t, r, authsvc.StepUpScopePATCreatePrivileged, totpSecret)
	wPrivOK := httptest.NewRecorder()
	reqPrivOK := httptest.NewRequest(http.MethodPost, "/api/v1/user/tokens", strings.NewReader(`{"name":"admin-cli","scopes":["*"]}`))
	reqPrivOK.Header.Set("Content-Type", "application/json")
	reqPrivOK.Header.Set(authsvc.StepUpTokenHeader, patToken)
	r.ServeHTTP(wPrivOK, reqPrivOK)
	if wPrivOK.Code != http.StatusOK {
		t.Fatalf("privileged PAT with valid step-up = %d %s", wPrivOK.Code, wPrivOK.Body.String())
	}
	wPrivReplay := httptest.NewRecorder()
	reqPrivReplay := httptest.NewRequest(http.MethodPost, "/api/v1/user/tokens", strings.NewReader(`{"name":"admin-cli-2","scopes":["*"]}`))
	reqPrivReplay.Header.Set("Content-Type", "application/json")
	reqPrivReplay.Header.Set(authsvc.StepUpTokenHeader, patToken)
	r.ServeHTTP(wPrivReplay, reqPrivReplay)
	if wPrivReplay.Code != http.StatusForbidden {
		t.Fatalf("replayed step-up token must return 403, got %d", wPrivReplay.Code)
	}

	// 4. SSO IdP create blocked without Step-Up, succeeds with valid Step-Up token.
	ssoBody := `{"slug":"okta-su","name":"Okta StepUp","auth_url":"https://okta.example/a","token_url":"https://okta.example/t","client_id":"cid"}`
	wSSONoSU := httptest.NewRecorder()
	reqSSONoSU := httptest.NewRequest(http.MethodPost, "/api/v1/auth/sso/admin/providers", strings.NewReader(ssoBody))
	reqSSONoSU.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wSSONoSU, reqSSONoSU)
	if wSSONoSU.Code != http.StatusForbidden {
		t.Fatalf("SSO create without step-up = %d, want 403", wSSONoSU.Code)
	}
	ssoToken := issueTestStepUpToken(t, r, authsvc.StepUpScopeSSOProviderManage, totpSecret)
	wSSOOK := httptest.NewRecorder()
	reqSSOOK := httptest.NewRequest(http.MethodPost, "/api/v1/auth/sso/admin/providers", strings.NewReader(ssoBody))
	reqSSOOK.Header.Set("Content-Type", "application/json")
	reqSSOOK.Header.Set(authsvc.StepUpTokenHeader, ssoToken)
	r.ServeHTTP(wSSOOK, reqSSOOK)
	if wSSOOK.Code != http.StatusOK {
		t.Fatalf("SSO create with valid step-up = %d %s", wSSOOK.Code, wSSOOK.Body.String())
	}

	// 5. OAuth2 client secret reset blocked without Step-Up, succeeds with valid Step-Up token.
	wRotNoSU := httptest.NewRecorder()
	r.ServeHTTP(wRotNoSU, httptest.NewRequest(http.MethodPost, "/api/v1/oauth2/clients/1/reset-secret", nil))
	if wRotNoSU.Code != http.StatusForbidden {
		t.Fatalf("reset-secret without step-up = %d, want 403", wRotNoSU.Code)
	}
	_ = client
	rotToken := issueTestStepUpToken(t, r, authsvc.StepUpScopeOAuth2ClientRotateSec, totpSecret)
	wRotOK := httptest.NewRecorder()
	reqRotOK := httptest.NewRequest(http.MethodPost, "/api/v1/oauth2/clients/1/reset-secret", nil)
	reqRotOK.Header.Set(authsvc.StepUpTokenHeader, rotToken)
	r.ServeHTTP(wRotOK, reqRotOK)
	if wRotOK.Code != http.StatusOK || !strings.Contains(wRotOK.Body.String(), "client_secret") {
		t.Fatalf("reset-secret with valid step-up = %d %s", wRotOK.Code, wRotOK.Body.String())
	}

	// 6. Disable TOTP succeeds via single-use X-Step-Up-Token (scope totp.disable) without needing body fields!
	totpToken := issueTestStepUpToken(t, r, authsvc.StepUpScopeTOTPDisable, totpSecret)
	wDisOK := httptest.NewRecorder()
	reqDisOK := httptest.NewRequest(http.MethodPost, "/api/v1/user/2fa/disable", nil)
	reqDisOK.Header.Set(authsvc.StepUpTokenHeader, totpToken)
	r.ServeHTTP(wDisOK, reqDisOK)
	if wDisOK.Code != http.StatusOK {
		t.Fatalf("disable TOTP via step-up token = %d %s", wDisOK.Code, wDisOK.Body.String())
	}

	// 7. PAT is strictly blocked on all Passkey & Step-Up endpoints.
	rPAT := gin.New()
	patGroup := rPAT.Group("/api/v1", injectActorContext(user.ID, user.Username, 1, gatewayauth.TokenTypePAT))
	patGroup.GET("/auth/step-up/methods", middleware.RejectPATMiddleware(), stepUpAPI.GetMethods)
	patGroup.POST("/auth/step-up/verify", middleware.RejectPATMiddleware(), stepUpAPI.VerifyPassword)
	patGroup.GET("/auth/passkeys", middleware.RejectPATMiddleware(), passkeyAPI.ListPasskeys)
	patGroup.POST("/auth/passkeys/register/begin", middleware.RejectPATMiddleware(), passkeyAPI.BeginRegister)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/auth/step-up/methods"},
		{http.MethodPost, "/api/v1/auth/step-up/verify"},
		{http.MethodGet, "/api/v1/auth/passkeys"},
		{http.MethodPost, "/api/v1/auth/passkeys/register/begin"},
	} {
		w := httptest.NewRecorder()
		rPAT.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != http.StatusForbidden {
			t.Errorf("PAT %s %s = %d, want 403", tc.method, tc.path, w.Code)
		}
	}
}

type toggleWebAuthnReader struct{ enabled bool }

func (r *toggleWebAuthnReader) WebAuthnSettings(context.Context) runtimeconfig.WebAuthnSettings {
	return runtimeconfig.WebAuthnSettings{
		Enabled:       r.enabled,
		RPID:          "localhost",
		RPDisplayName: "GopherForge",
		RPOrigins:     []string{"http://localhost:8000"},
	}
}

func TestPasskeyStatusAndDisabledEndpoints(t *testing.T) {
	db, user, _, _ := setupPhase3APIDB(t)
	toggle := &toggleWebAuthnReader{enabled: true}
	waSvc := authsvc.NewWebAuthnServiceWithDB(db, nil).WithSettingsReader(toggle)
	stepUpSvc := authsvc.NewStepUpServiceWithDB(db, nil, waSvc)
	auditSvc := systemsvc.NewAuditLogServiceWithDB(db)
	passkeyAPI := NewWebAuthnAPI(waSvc, authsvc.NewUserServiceWithDB(db), nil, auditSvc)
	stepUpAPI := NewGeneralStepUpAPI(stepUpSvc, auditSvc)

	r := gin.New()
	r.GET("/api/v1/auth/passkeys/status", passkeyAPI.GetStatus)
	r.POST("/api/v1/auth/passkeys/login/begin", passkeyAPI.BeginLogin)
	prot := r.Group("/api/v1", injectActorContext(user.ID, user.Username, 1, gatewayauth.TokenTypeJWT))
	prot.POST("/auth/passkeys/register/begin", passkeyAPI.BeginRegister)
	prot.POST("/auth/step-up/passkey/begin", stepUpAPI.BeginPasskey)

	// Enabled: status returns true, login/begin returns 200.
	wStatusOn := httptest.NewRecorder()
	r.ServeHTTP(wStatusOn, httptest.NewRequest(http.MethodGet, "/api/v1/auth/passkeys/status", nil))
	if wStatusOn.Code != http.StatusOK || !strings.Contains(wStatusOn.Body.String(), `"enabled":true`) {
		t.Fatalf("status when enabled = %d %s", wStatusOn.Code, wStatusOn.Body.String())
	}

	// Disabled: status returns false, all ceremonies return 403.
	toggle.enabled = false
	wStatusOff := httptest.NewRecorder()
	r.ServeHTTP(wStatusOff, httptest.NewRequest(http.MethodGet, "/api/v1/auth/passkeys/status", nil))
	if wStatusOff.Code != http.StatusOK || !strings.Contains(wStatusOff.Body.String(), `"enabled":false`) {
		t.Fatalf("status when disabled = %d %s", wStatusOff.Code, wStatusOff.Body.String())
	}
	for _, tc := range []struct {
		path string
		body string
	}{
		{"/api/v1/auth/passkeys/login/begin", `{}`},
		{"/api/v1/auth/passkeys/register/begin", `{}`},
		{"/api/v1/auth/step-up/passkey/begin", `{"scope":"sso.provider.manage"}`},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, tc.path, bytes.NewBufferString(tc.body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Errorf("disabled POST %s = %d %s, want 403", tc.path, w.Code, w.Body.String())
		}
	}
}
