package auth

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	localmodel "github.com/go-admin-kit/services/auth/internal/model"
	"github.com/go-admin-kit/services/auth/internal/pkg/authsecret"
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
	db.Create(&localmodel.Tenant{ID: 1, Code: "default", Name: "Default", Status: 1})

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

	// 4. Valid end_session revokes active console session + OAuth2 tokens & redirects safely.
	sess := &model.ConsoleSession{
		SessionID: "test-oidc-logout-sess",
		Username:  user.Username,
		ExpiresAt: time.Now().Add(time.Hour),
	}
	db.Create(sess)
	uid := user.ID
	issued, oerr := server.issueTokens(context.Background(), client, &uid, user.Username, 1, []string{"openid", "profile"}, localmodel.GrantAuthorizationCode, "")
	if oerr != nil {
		t.Fatalf("issueTokens: %v", oerr)
	}

	endRes, oerr := server.EndSessionContext(context.Background(), EndSessionRequest{
		IDTokenHint:           idTokenV1,
		PostLogoutRedirectURI: "https://app.example.com/logout-cb",
		State:                 "back123",
	})
	if oerr != nil {
		t.Fatalf("EndSessionContext: %v", oerr)
	}
	u, _ := url.Parse(endRes.RedirectURL)
	if u.Host != "app.example.com" || u.Query().Get("state") != "back123" {
		t.Fatalf("unexpected redirect URL: %s", endRes.RedirectURL)
	}

	// Confirm console session & OAuth2 access token were revoked.
	var sessAfter model.ConsoleSession
	db.Where("session_id = ?", sess.SessionID).First(&sessAfter)
	if sessAfter.RevokedAt == nil {
		t.Fatal("expected console session revoked on OIDC end_session")
	}
	if active, _ := server.Introspect(context.Background(), client, issued.AccessToken)["active"].(bool); active {
		t.Fatal("expected OAuth2 access token revoked on OIDC end_session")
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
