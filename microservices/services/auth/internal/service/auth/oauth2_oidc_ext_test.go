package auth

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-admin-kit/services/auth/internal/middleware"
	localmodel "github.com/go-admin-kit/services/auth/internal/model"
	"github.com/go-admin-kit/services/auth/internal/pkg/authsecret"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupOIDCExtTestEnv(t *testing.T) (*gorm.DB, *OAuth2ServerService, *OIDCService, *localmodel.OAuth2Client, *model.User) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&localmodel.Tenant{},
		&model.User{},
		&model.Role{},
		&model.SystemSetting{},
		&model.ConsoleSession{},
		&localmodel.OAuth2Client{},
		&localmodel.OAuth2AccessToken{},
		&localmodel.OAuth2RefreshToken{},
		&localmodel.OAuth2Approval{},
		&localmodel.OAuth2DeviceCode{},
	); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	_ = authsecret.Configure("v1", "", nil, "test-jwt-secret-for-oidc-ext-tests-32b")
	t.Cleanup(jwt.SetConfig(jwt.JWTConfig{
		Secret:               "test-jwt-secret-for-oidc-ext-tests-32b",
		Issuer:               "test-issuer",
		AccessTokenExpire:    3600,
		RefreshTokenExpire:   7200,
		RefreshTokenRotation: true,
	}))
	db.Create(&localmodel.Tenant{ID: 1, Code: "default", Name: "Default", Status: 1})
	db.Create(&localmodel.Tenant{ID: 2, Code: "tenant2", Name: "Tenant Two", Status: 1})

	user := &model.User{
		TenantID: 1,
		Username: "oidcuser",
		Nickname: "OIDC User",
		Email:    "oidc@example.com",
		Status:   1,
	}
	db.Create(user)

	client := &localmodel.OAuth2Client{
		TenantID:        1,
		ClientID:        "gak_test_device_app",
		Name:            "CLI Device App",
		ClientType:      localmodel.OAuth2ClientPublic,
		RedirectURIs:    []string{"https://app.example.com/logout-cb"},
		Scopes:          []string{"openid", "profile", "email"},
		GrantTypes:      []string{localmodel.GrantAuthorizationCode, localmodel.GrantRefreshToken, localmodel.GrantDeviceCode},
		AccessTokenTTL:  3600,
		RefreshTokenTTL: 86400,
		Status:          1,
	}
	db.Create(client)

	oidc := NewOIDCService(db, "https://auth.example.com")
	server := NewOAuth2ServerServiceWithDB(db, nil, oidc)
	return db, server, oidc, client, user
}

func TestOIDCDiscoveryMultiKIDVerifyAndEndSession(t *testing.T) {
	db, server, oidc, client, user := setupOIDCExtTestEnv(t)

	// 1. Discovery document advertises end_session_endpoint & device_authorization_endpoint.
	disc := oidc.Discovery()
	if disc["end_session_endpoint"] != "https://auth.example.com/api/v1/oauth2/logout" {
		t.Fatalf("unexpected end_session_endpoint: %v", disc["end_session_endpoint"])
	}
	if disc["device_authorization_endpoint"] != "https://auth.example.com/api/v1/oauth2/device_authorization" {
		t.Fatalf("unexpected device_authorization_endpoint: %v", disc["device_authorization_endpoint"])
	}

	// 2. Sign an id_token under key v1, rotate OIDC key to v2, verify v1 token STILL verifies!
	idTokenV1, err := oidc.SignIDToken(context.Background(), IDTokenClaims{
		Subject:  "1",
		Audience: client.ClientID,
		TTL:      time.Hour,
	})
	if err != nil {
		t.Fatalf("SignIDToken v1: %v", err)
	}
	rot, err := oidc.RotateKeyContext(context.Background())
	if err != nil || len(rot.ActiveKids) < 2 {
		t.Fatalf("RotateKeyContext: %+v, %v", rot, err)
	}
	verified, err := oidc.VerifyIDToken(context.Background(), idTokenV1, true)
	if err != nil || verified.Subject != "1" || verified.Audience != client.ClientID {
		t.Fatalf("VerifyIDToken after rotation failed: %+v, %v", verified, err)
	}

	// 3. Open-redirect guard: unregistered post_logout_redirect_uri MUST be rejected!
	if _, oerr := server.EndSessionContext(context.Background(), EndSessionRequest{
		IDTokenHint:           idTokenV1,
		PostLogoutRedirectURI: "https://evil.attacker.example/phish",
		State:                 "xyz",
	}); oerr == nil || oerr.Code != "invalid_request" {
		t.Fatalf("expected invalid_request for unregistered redirect URI, got %+v", oerr)
	}

	// 4. Hardened end_session checks:
	// Create two active console sessions on separate devices + an active OAuth2 token.
	accessTokDev1, _, err := jwt.GenerateToken(user.ID, user.Username)
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}
	claimsDev1, err := jwt.ParseTokenContext(context.Background(), accessTokDev1)
	if err != nil {
		t.Fatalf("ParseTokenContext: %v", err)
	}
	sessDev1 := &model.ConsoleSession{
		SessionID: claimsDev1.ID,
		Username:  user.Username,
		ExpiresAt: time.Now().Add(time.Hour),
	}
	sessDev2 := &model.ConsoleSession{
		SessionID: "test-oidc-logout-other-device",
		Username:  user.Username,
		ExpiresAt: time.Now().Add(time.Hour),
	}
	db.Create(sessDev1)
	db.Create(sessDev2)
	uid := user.ID
	issued, oerr := server.issueTokens(context.Background(), client, &uid, user.Username, 1, []string{"openid", "profile"}, localmodel.GrantAuthorizationCode, "")
	if oerr != nil {
		t.Fatalf("issueTokens: %v", oerr)
	}

	// 4a. An EXPIRED id_token_hint with no active session MUST NOT revoke ANY console session or OAuth2 token.
	expiredIDToken, err := oidc.SignIDToken(context.Background(), IDTokenClaims{
		Subject:  "1",
		Audience: client.ClientID,
		TTL:      -time.Minute,
	})
	if err != nil {
		t.Fatalf("SignIDToken expired: %v", err)
	}
	if endExpired, oerr := server.EndSessionContext(context.Background(), EndSessionRequest{
		IDTokenHint:           expiredIDToken,
		PostLogoutRedirectURI: "https://app.example.com/logout-cb",
		State:                 "expired-noop",
		HTTPMethod:            http.MethodGet,
	}); oerr != nil || endExpired.SessionRevoked {
		t.Fatalf("expired id_token_hint should succeed as no-op redirect without revoking: res=%+v err=%+v", endExpired, oerr)
	}
	var checkDev1, checkDev2 model.ConsoleSession
	db.Where("session_id = ?", sessDev1.SessionID).First(&checkDev1)
	db.Where("session_id = ?", sessDev2.SessionID).First(&checkDev2)
	if checkDev1.RevokedAt != nil || checkDev2.RevokedAt != nil {
		t.Fatal("expired unauthenticated id_token_hint must NOT revoke any console session")
	}
	if active, _ := server.Introspect(context.Background(), client, issued.AccessToken)["active"].(bool); !active {
		t.Fatal("expired unauthenticated id_token_hint must NOT revoke active OAuth2 access token")
	}

	// 4b. Ambient GET with console cookie and NO id_token_hint is rejected (logout CSRF guard).
	if _, oerr := server.EndSessionContext(context.Background(), EndSessionRequest{
		SessionAccessToken: accessTokDev1,
		SessionFromCookie:  true,
		HTTPMethod:         http.MethodGet,
	}); oerr == nil || oerr.Code != "invalid_request" {
		t.Fatalf("expected invalid_request on unconfirmed GET cookie logout, got %+v", oerr)
	}

	// 4c. Cross-user id_token_hint with another user's active session is rejected.
	otherUserHint, err := oidc.SignIDToken(context.Background(), IDTokenClaims{
		Subject:  "999",
		Audience: client.ClientID,
		TTL:      time.Hour,
	})
	if err != nil {
		t.Fatalf("SignIDToken other user: %v", err)
	}
	if _, oerr := server.EndSessionContext(context.Background(), EndSessionRequest{
		IDTokenHint:        otherUserHint,
		SessionAccessToken: accessTokDev1,
		HTTPMethod:         http.MethodPost,
	}); oerr == nil || oerr.Code != "invalid_request" {
		t.Fatalf("expected invalid_request on subject mismatch, got %+v", oerr)
	}

	// 4d. Authenticated single-session end_session revokes ONLY the current session + client OAuth2 tokens,
	// leaving the user's other device session intact and redirecting safely.
	endRes, oerr := server.EndSessionContext(context.Background(), EndSessionRequest{
		IDTokenHint:           idTokenV1,
		PostLogoutRedirectURI: "https://app.example.com/logout-cb",
		State:                 "back123",
		SessionAccessToken:    accessTokDev1,
		SessionFromCookie:     true,
		HTTPMethod:            http.MethodGet,
	})
	if oerr != nil || !endRes.SessionRevoked {
		t.Fatalf("EndSessionContext: res=%+v err=%v", endRes, oerr)
	}
	u, _ := url.Parse(endRes.RedirectURL)
	if u.Host != "app.example.com" || u.Query().Get("state") != "back123" {
		t.Fatalf("unexpected redirect URL: %s", endRes.RedirectURL)
	}

	db.Where("session_id = ?", sessDev1.SessionID).First(&checkDev1)
	db.Where("session_id = ?", sessDev2.SessionID).First(&checkDev2)
	if checkDev1.RevokedAt == nil {
		t.Fatal("expected current console session revoked on authenticated OIDC end_session")
	}
	if checkDev2.RevokedAt != nil {
		t.Fatal("expected other device console session to remain active on single-session end_session")
	}
	if active, _ := server.Introspect(context.Background(), client, issued.AccessToken)["active"].(bool); active {
		t.Fatal("expected OAuth2 access token revoked on OIDC end_session")
	}
}

func TestOAuth2AuthorizeAndDeviceFlowTenantScoping(t *testing.T) {
	db, server, _, clientT1, userT1 := setupOIDCExtTestEnv(t)

	// Seed a Tenant 2 user, Tenant 2 OAuth2 client, a Platform Admin, and an explicitly global client (TenantID=0).
	userT2 := &model.User{
		TenantID: 2,
		Username: "tenant2_user",
		Nickname: "Tenant 2 User",
		Email:    "u2@tenant2.example",
		Status:   1,
	}
	db.Create(userT2)

	platformAdmin := &model.User{
		TenantID:        1,
		Username:        "platform_op",
		Nickname:        "Platform Admin",
		Email:           "op@platform.example",
		Status:          1,
		IsPlatformAdmin: true,
	}
	db.Create(platformAdmin)

	clientT2 := &localmodel.OAuth2Client{
		TenantID:        2,
		ClientID:        "gak_tenant2_app",
		Name:            "Tenant 2 App",
		ClientType:      localmodel.OAuth2ClientPublic,
		RedirectURIs:    []string{"https://t2.example.com/cb"},
		Scopes:          []string{"openid", "profile"},
		GrantTypes:      []string{localmodel.GrantAuthorizationCode, localmodel.GrantDeviceCode},
		AccessTokenTTL:  3600,
		RefreshTokenTTL: 86400,
		Status:          1,
	}
	db.Create(clientT2)

	globalClient := &localmodel.OAuth2Client{
		TenantID:        0,
		ClientID:        "gak_global_app",
		Name:            "Global App",
		ClientType:      localmodel.OAuth2ClientPublic,
		RedirectURIs:    []string{"https://global.example.com/cb"},
		Scopes:          []string{"openid", "profile"},
		GrantTypes:      []string{localmodel.GrantAuthorizationCode, localmodel.GrantDeviceCode},
		AccessTokenTTL:  3600,
		RefreshTokenTTL: 86400,
		Status:          1,
	}
	db.Create(globalClient)
	// Ensure TenantID stays 0 in SQLite (GORM default:1 tag would override zero on Create).
	db.Model(globalClient).Update("tenant_id", 0)

	ctxT1 := context.WithValue(context.Background(), middleware.TenantIDContextKey, uint(1))
	ctxT2 := context.WithValue(context.Background(), middleware.TenantIDContextKey, uint(2))
	ctxPlatform := context.WithValue(ctxT1, middleware.PlatformAdminContextKey, true)

	authReqT2 := AuthorizeRequest{
		ClientID:            clientT2.ClientID,
		RedirectURI:         "https://t2.example.com/cb",
		ResponseType:        "code",
		Scope:               "openid profile",
		CodeChallenge:       codeChallengeS256("verifier-1234567890123456789012345678901234567890"),
		CodeChallengeMethod: "S256",
	}

	// 1. Tenant 1 user CANNOT authorize or approve Tenant 2's client.
	if _, oerr := server.ValidateAuthorizeRequest(ctxT1, authReqT2, userT1.ID); oerr == nil || oerr.Status != http.StatusForbidden {
		t.Fatalf("Tenant 1 ValidateAuthorizeRequest on Tenant 2 client: got %+v, want 403", oerr)
	}
	if _, oerr := server.Approve(ctxT1, userT1.ID, userT1.Username, 1, authReqT2); oerr == nil || oerr.Status != http.StatusForbidden {
		t.Fatalf("Tenant 1 Approve on Tenant 2 client: got %+v, want 403", oerr)
	}

	// 2. Tenant 2 user CAN validate Tenant 2's client, and Platform Admin CAN access Tenant 2's client.
	if _, oerr := server.ValidateAuthorizeRequest(ctxT2, authReqT2, userT2.ID); oerr != nil {
		t.Fatalf("Tenant 2 ValidateAuthorizeRequest on Tenant 2 client failed: %+v", oerr)
	}
	if _, oerr := server.ValidateAuthorizeRequest(ctxPlatform, authReqT2, platformAdmin.ID); oerr != nil {
		t.Fatalf("Platform admin ValidateAuthorizeRequest on Tenant 2 client failed: %+v", oerr)
	}

	// 3. Explicitly global client (TenantID == 0) is accessible from Tenant 1.
	authReqGlobal := AuthorizeRequest{
		ClientID:            globalClient.ClientID,
		RedirectURI:         "https://global.example.com/cb",
		ResponseType:        "code",
		Scope:               "openid",
		CodeChallenge:       codeChallengeS256("verifier-1234567890123456789012345678901234567890"),
		CodeChallengeMethod: "S256",
	}
	if _, oerr := server.ValidateAuthorizeRequest(ctxT1, authReqGlobal, userT1.ID); oerr != nil {
		t.Fatalf("Tenant 1 ValidateAuthorizeRequest on global client failed: %+v", oerr)
	}

	// 4. Device Flow cross-tenant isolation: Tenant 2 device code cannot be inspected or approved by Tenant 1 user.
	devT2, oerr := server.StartDeviceAuthorization(context.Background(), clientT2, "openid profile", "https://console.example.com")
	if oerr != nil {
		t.Fatalf("StartDeviceAuthorization T2: %+v", oerr)
	}
	if _, oerr := server.InspectDeviceCode(ctxT1, devT2.UserCode); oerr == nil || oerr.Status != http.StatusForbidden {
		t.Fatalf("Tenant 1 InspectDeviceCode on Tenant 2 device code: got %+v, want 403", oerr)
	}
	if _, oerr := server.DecideDeviceCode(ctxT1, userT1.ID, 1, devT2.UserCode, "approve"); oerr == nil || oerr.Status != http.StatusForbidden {
		t.Fatalf("Tenant 1 DecideDeviceCode on Tenant 2 device code: got %+v, want 403", oerr)
	}
	// Tenant 2 user succeeds on Tenant 2 device code.
	if _, oerr := server.InspectDeviceCode(ctxT2, devT2.UserCode); oerr != nil {
		t.Fatalf("Tenant 2 InspectDeviceCode on Tenant 2 device code failed: %+v", oerr)
	}
	if _, oerr := server.DecideDeviceCode(ctxT2, userT2.ID, 2, devT2.UserCode, "approve"); oerr != nil {
		t.Fatalf("Tenant 2 DecideDeviceCode on Tenant 2 device code failed: %+v", oerr)
	}

	// 5. Tenant 1 client rejects Tenant 2 user on device flow too.
	devT1, oerr := server.StartDeviceAuthorization(context.Background(), clientT1, "openid", "https://console.example.com")
	if oerr != nil {
		t.Fatalf("StartDeviceAuthorization T1: %+v", oerr)
	}
	if _, oerr := server.DecideDeviceCode(ctxT2, userT2.ID, 2, devT1.UserCode, "approve"); oerr == nil || oerr.Status != http.StatusForbidden {
		t.Fatalf("Tenant 2 DecideDeviceCode on Tenant 1 device code: got %+v, want 403", oerr)
	}
}

func TestRFC8628DeviceFlowAndUserConsentsLifecycle(t *testing.T) {
	_, server, _, client, user := setupOIDCExtTestEnv(t)
	now := time.Now()
	server.WithNow(func() time.Time { return now })

	// 1. Start device authorization.
	startRes, oerr := server.StartDeviceAuthorization(context.Background(), client, "openid profile email", "https://console.example.com")
	if oerr != nil {
		t.Fatalf("StartDeviceAuthorization: %v", oerr)
	}
	if startRes.DeviceCode == "" || len(startRes.UserCode) != 9 || !strings.Contains(startRes.UserCode, "-") {
		t.Fatalf("unexpected device/user code: %+v", startRes)
	}
	if startRes.VerificationURI != "https://console.example.com/oauth/device" {
		t.Fatalf("unexpected verification_uri: %s", startRes.VerificationURI)
	}

	// 2. First poll -> authorization_pending.
	if _, oerr := server.ExchangeDeviceCode(context.Background(), client, startRes.DeviceCode); oerr == nil || oerr.Code != "authorization_pending" {
		t.Fatalf("expected authorization_pending, got %+v", oerr)
	}

	// 3. Immediate re-poll (2s < 5s interval) -> slow_down!
	now = now.Add(2 * time.Second)
	if _, oerr := server.ExchangeDeviceCode(context.Background(), client, startRes.DeviceCode); oerr == nil || oerr.Code != "slow_down" {
		t.Fatalf("expected slow_down, got %+v", oerr)
	}

	// 4. Inspect user_code without dash & lowercase -> normalizes and loads app metadata.
	rawNoDash := strings.ToLower(strings.ReplaceAll(startRes.UserCode, "-", ""))
	view, oerr := server.InspectDeviceCode(context.Background(), rawNoDash)
	if oerr != nil || view.ClientName != "CLI Device App" {
		t.Fatalf("InspectDeviceCode: %+v, %v", view, oerr)
	}

	// 5. User approves device code.
	if cid, oerr := server.DecideDeviceCode(context.Background(), user.ID, 1, rawNoDash, "approve"); oerr != nil || cid != client.ClientID {
		t.Fatalf("DecideDeviceCode approve: %q, %v", cid, oerr)
	}

	// 6. Token poll succeeds and issues access_token + refresh_token + id_token.
	now = now.Add(15 * time.Second)
	tokResp, oerr := server.ExchangeDeviceCode(context.Background(), client, startRes.DeviceCode)
	if oerr != nil {
		t.Fatalf("ExchangeDeviceCode after approve: %v", oerr)
	}
	if tokResp.AccessToken == "" || tokResp.RefreshToken == "" || tokResp.IDToken == "" {
		t.Fatalf("expected access+refresh+id tokens, got %+v", tokResp)
	}

	// 7. Replaying consumed device_code fails with invalid_grant.
	if _, oerr := server.ExchangeDeviceCode(context.Background(), client, startRes.DeviceCode); oerr == nil || oerr.Code != "invalid_grant" {
		t.Fatalf("expected invalid_grant on consumed device_code replay, got %+v", oerr)
	}

	// 8. User-side consents list shows the newly approved CLI Device App with last_used_at.
	consents, err := server.ListUserConsents(context.Background(), user.ID)
	if err != nil || len(consents) != 1 {
		t.Fatalf("ListUserConsents = %+v, %v", consents, err)
	}
	if consents[0].ClientID != client.ClientID || consents[0].LastUsedAt == nil {
		t.Fatalf("unexpected consent entry: %+v", consents[0])
	}

	// 9. Revoking user consent removes approval AND revokes both access & refresh tokens!
	revoked, err := server.RevokeUserConsent(context.Background(), user.ID, client.ClientID)
	if err != nil || !revoked {
		t.Fatalf("RevokeUserConsent = %v, %v", revoked, err)
	}
	if active, _ := server.Introspect(context.Background(), client, tokResp.AccessToken)["active"].(bool); active {
		t.Fatal("expected access token inactive after consent revocation")
	}
	if _, oerr := server.ExchangeRefreshToken(context.Background(), client, tokResp.RefreshToken); oerr == nil {
		t.Fatal("expected refresh token revoked after consent revocation")
	}

	// 10. Verify deny path produces access_denied.
	startDeny, oerr := server.StartDeviceAuthorization(context.Background(), client, "profile", "https://console.example.com")
	if oerr != nil {
		t.Fatalf("StartDeviceAuthorization deny case: %v", oerr)
	}
	if _, oerr := server.DecideDeviceCode(context.Background(), user.ID, 1, startDeny.UserCode, "deny"); oerr != nil {
		t.Fatalf("DecideDeviceCode deny: %v", oerr)
	}
	if _, oerr := server.ExchangeDeviceCode(context.Background(), client, startDeny.DeviceCode); oerr == nil || oerr.Code != "access_denied" {
		t.Fatalf("expected access_denied, got %+v", oerr)
	}

	// 11. Verify expired path produces expired_token.
	startExp, oerr := server.StartDeviceAuthorization(context.Background(), client, "profile", "https://console.example.com")
	if oerr != nil {
		t.Fatalf("StartDeviceAuthorization expire case: %v", oerr)
	}
	now = now.Add(20 * time.Minute)
	if _, oerr := server.ExchangeDeviceCode(context.Background(), client, startExp.DeviceCode); oerr == nil || oerr.Code != "expired_token" {
		t.Fatalf("expected expired_token, got %+v", oerr)
	}
}
