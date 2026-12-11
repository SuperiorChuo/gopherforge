package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-admin-kit/services/auth/internal/config"
	"github.com/go-admin-kit/services/auth/internal/middleware"
	localmodel "github.com/go-admin-kit/services/auth/internal/model"
	"github.com/go-admin-kit/services/auth/internal/pkg/authsecret"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	gojwt "github.com/golang-jwt/jwt/v5"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupSSOTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&localmodel.Tenant{},
		&localmodel.AuthIdentityProvider{},
		&model.User{},
		&model.Role{},
		&model.OAuthBinding{},
	); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	if err := db.Exec(`CREATE TABLE IF NOT EXISTS user_roles (user_id INTEGER NOT NULL, role_id INTEGER NOT NULL)`).Error; err != nil {
		t.Fatalf("create user_roles: %v", err)
	}
	db.Create(&localmodel.Tenant{ID: 1, Code: "default", Name: "Default", Status: 1})
	db.Create(&localmodel.Tenant{ID: 2, Code: "acme", Name: "Acme Corp", Status: 1})
	db.Create(&model.Role{ID: 10, TenantID: 1, Name: "Member", Code: "member"})
	db.Create(&model.Role{ID: 11, TenantID: 1, Name: "DevOps", Code: "devops"})
	db.Create(&model.Role{ID: 20, TenantID: 2, Name: "AcmeUser", Code: "acme_user"})

	_ = authsecret.Configure("v1", "", nil, "test-jwt-secret-for-sso-unit-tests-32b")
	t.Cleanup(jwt.SetConfig(jwt.JWTConfig{
		Secret:               "test-jwt-secret-for-sso-unit-tests-32b",
		Issuer:               "test-issuer",
		AccessTokenExpire:    3600,
		RefreshTokenExpire:   7200,
		RefreshTokenRotation: true,
	}))
	return db
}

func TestSSOServiceCRUDAndSecretboxEncryption(t *testing.T) {
	db := setupSSOTestDB(t)
	svc := NewSSOServiceWithDB(db, nil)

	ctx1 := context.WithValue(context.Background(), middleware.TenantIDContextKey, uint(1))
	ctx2 := context.WithValue(context.Background(), middleware.TenantIDContextKey, uint(2))

	created, err := svc.CreateContext(ctx1, 1, SSOProviderMutation{
		Slug:          "okta-corp",
		Name:          "Okta Corporate",
		ProviderType:  localmodel.SSOProviderOkta,
		IssuerURL:     "https://corp.okta.com/oauth2/default",
		AuthURL:       "https://corp.okta.com/oauth2/default/v1/authorize",
		TokenURL:      "https://corp.okta.com/oauth2/default/v1/token",
		UserinfoURL:   "https://corp.okta.com/oauth2/default/v1/userinfo",
		ClientID:      "test-client-id-1",
		ClientSecret:  "test-super-secret-value",
		Scopes:        "openid profile email",
		JITEnabled:    true,
		DefaultRoleID: 10,
		RoleMappingJSON: map[string]uint{
			"platform-ops": 11,
		},
	})
	if err != nil {
		t.Fatalf("CreateContext: %v", err)
	}
	if !created.HasClientSecret {
		t.Fatal("expected has_client_secret=true")
	}

	// Verify DB row stores encrypted secretbox ciphertext, NOT plaintext.
	var row localmodel.AuthIdentityProvider
	if err := db.First(&row, created.ID).Error; err != nil {
		t.Fatalf("load provider row: %v", err)
	}
	if !strings.HasPrefix(row.ClientSecretEnc, "v1.") {
		t.Fatalf("expected encrypted secretbox v1 prefix, got %q", row.ClientSecretEnc)
	}
	if strings.Contains(row.ClientSecretEnc, "test-super-secret-value") {
		t.Fatal("plaintext secret leaked into database column")
	}
	plain, err := authsecret.OpenProviderSecret(1, "okta-corp", row.ClientSecretEnc)
	if err != nil || plain != "test-super-secret-value" {
		t.Fatalf("OpenProviderSecret = %q, %v", plain, err)
	}

	// Duplicate slug in same tenant must fail.
	if _, err := svc.CreateContext(ctx1, 1, SSOProviderMutation{
		Slug:     "okta-corp",
		Name:     "Duplicate",
		AuthURL:  "https://example.com/auth",
		TokenURL: "https://example.com/token",
		ClientID: "test-dup",
	}); !errors.Is(err, ErrSSOProviderDuplicate) {
		t.Fatalf("expected ErrSSOProviderDuplicate, got %v", err)
	}

	// Tenant isolation: tenant 2 cannot read or delete tenant 1's provider, and can reuse slug.
	if _, err := svc.GetAdminContext(ctx2, created.ID); !errors.Is(err, ErrSSOProviderNotFound) {
		t.Fatalf("tenant 2 GetAdminContext = %v, want ErrSSOProviderNotFound", err)
	}
	if err := svc.DeleteContext(ctx2, created.ID); !errors.Is(err, ErrSSOProviderNotFound) {
		t.Fatalf("tenant 2 DeleteContext = %v, want ErrSSOProviderNotFound", err)
	}
	t2Prov, err := svc.CreateContext(ctx2, 2, SSOProviderMutation{
		Slug:     "okta-corp",
		Name:     "Acme Okta",
		AuthURL:  "https://acme.okta.com/authorize",
		TokenURL: "https://acme.okta.com/token",
		ClientID: "test-acme-client",
	})
	if err != nil || t2Prov.TenantID != 2 {
		t.Fatalf("tenant 2 CreateContext = %+v, %v", t2Prov, err)
	}

	// Presets sanity check.
	presets := SSOProviderPresets()
	if len(presets) != 8 {
		t.Fatalf("expected 8 presets, got %d", len(presets))
	}
}

func TestSSODiscoverySSRFProtection(t *testing.T) {
	db := setupSSOTestDB(t)
	svc := NewSSOServiceWithDB(db, nil)

	blockedURLs := []string{
		"http://127.0.0.1:8080",
		"http://localhost:8080",
		"http://169.254.169.254/latest/meta-data",
		"http://10.0.0.1/oidc",
		"http://192.168.1.10/oidc",
		"http://172.16.0.1/oidc",
		"http://100.100.100.200/latest",
		"http://[::1]:8080/oidc",
		"file:///etc/passwd",
		"ftp://example.com/oidc",
	}
	for _, target := range blockedURLs {
		_, err := svc.DiscoverOIDCContext(context.Background(), target)
		if err == nil {
			t.Errorf("DiscoverOIDCContext(%q) unexpectedly succeeded", target)
			continue
		}
		var valErr SSOValidationError
		if !errors.Is(err, ErrSSOUnsafeURL) && !errors.As(err, &valErr) {
			t.Errorf("DiscoverOIDCContext(%q) returned unexpected error type: %v", target, err)
		}
	}
}

func TestSSODiscoveryAndFullPKCECallbackWithJITAndRoleMapping(t *testing.T) {
	db := setupSSOTestDB(t)
	svc := NewSSOServiceWithDB(db, nil)

	idpKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("gen rsa key: %v", err)
	}
	const idpKID = "test-idp-kid-1"

	var receivedCodeChallenge string
	var receivedNonce string
	var serverURL string

	idpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 serverURL,
				"authorization_endpoint": serverURL + "/authorize",
				"token_endpoint":         serverURL + "/token",
				"userinfo_endpoint":      serverURL + "/userinfo",
				"jwks_uri":               serverURL + "/jwks",
				"scopes_supported":       []string{"openid", "profile", "email"},
			})
		case "/jwks":
			eBytes := big.NewInt(int64(idpKey.PublicKey.E)).Bytes()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"keys": []map[string]any{{
					"kty": "RSA",
					"use": "sig",
					"alg": "RS256",
					"kid": idpKID,
					"n":   base64.RawURLEncoding.EncodeToString(idpKey.PublicKey.N.Bytes()),
					"e":   base64.RawURLEncoding.EncodeToString(eBytes),
				}},
			})
		case "/token":
			_ = r.ParseForm()
			if r.FormValue("client_secret") != "test-oidc-client-secret" {
				http.Error(w, "bad secret", http.StatusUnauthorized)
				return
			}
			// Verify PKCE S256 verifier matches the code_challenge sent in /authorize!
			if codeChallengeS256(r.FormValue("code_verifier")) != receivedCodeChallenge {
				http.Error(w, "pkce mismatch", http.StatusBadRequest)
				return
			}
			claims := gojwt.MapClaims{
				"iss":                serverURL,
				"sub":                "ext-user-001",
				"aud":                "test-oidc-client",
				"exp":                time.Now().Add(5 * time.Minute).Unix(),
				"iat":                time.Now().Unix(),
				"nonce":              receivedNonce,
				"email":              "alice@corp.example",
				"preferred_username": "alice_sso",
				"name":               "Alice SSO",
				"groups":             []string{"platform-ops"},
			}
			tok := gojwt.NewWithClaims(gojwt.SigningMethodRS256, claims)
			tok.Header["kid"] = idpKID
			signedID, _ := tok.SignedString(idpKey)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "test-idp-access-token",
				"id_token":     signedID,
				"token_type":   "Bearer",
			})
		case "/userinfo":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sub":     "ext-user-001",
				"picture": "https://cdn.example/alice.png",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer idpSrv.Close()
	serverURL = idpSrv.URL
	svc.WithHTTPClientForTest(idpSrv.Client())

	// 1. OIDC Discovery auto-fill.
	disc, err := svc.DiscoverOIDCContext(context.Background(), serverURL)
	if err != nil {
		t.Fatalf("DiscoverOIDCContext: %v", err)
	}
	if disc.TokenURL != serverURL+"/token" || disc.JWKSURL != serverURL+"/jwks" {
		t.Fatalf("unexpected discovery: %+v", disc)
	}

	// 2. Save provider using discovered endpoints.
	ctx := context.WithValue(context.Background(), middleware.TenantIDContextKey, uint(1))
	_, err = svc.CreateContext(ctx, 1, SSOProviderMutation{
		Slug:          "corp-oidc",
		Name:          "Corp OIDC",
		ProviderType:  localmodel.SSOProviderOIDC,
		IssuerURL:     disc.IssuerURL,
		AuthURL:       disc.AuthURL,
		TokenURL:      disc.TokenURL,
		UserinfoURL:   disc.UserinfoURL,
		JWKSURL:       disc.JWKSURL,
		ClientID:      "test-oidc-client",
		ClientSecret:  "test-oidc-client-secret",
		Scopes:        "openid profile email",
		JITEnabled:    true,
		DefaultRoleID: 10,
		RoleMappingJSON: map[string]uint{
			"platform-ops": 11,
		},
	})
	if err != nil {
		t.Fatalf("CreateContext: %v", err)
	}

	// 3. Public provider list merges legacy env GitHub when enabled.
	prevGithub := config.Cfg.OAuth.Github
	config.Cfg.OAuth.Github = config.OAuthProviderConfig{
		Enabled:      true,
		ClientID:     "test-gh-id",
		ClientSecret: "test-gh-secret",
		RedirectURI:  "http://localhost:8000/api/v1/oauth/github/callback",
	}
	defer func() { config.Cfg.OAuth.Github = prevGithub }()

	pubList, err := svc.ListPublicProvidersContext(context.Background(), 1, "")
	if err != nil || len(pubList) != 2 {
		t.Fatalf("ListPublicProvidersContext = %+v, %v (want 2 including legacy github)", pubList, err)
	}

	// 4. Authorize URL builds PKCE + nonce + state.
	authRes, err := svc.BuildAuthorizeURLContext(context.Background(), 1, "", "corp-oidc", "http://localhost:8000/oauth/sso/callback")
	if err != nil {
		t.Fatalf("BuildAuthorizeURLContext: %v", err)
	}
	parsedAuth, _ := url.Parse(authRes.AuthorizeURL)
	receivedCodeChallenge = parsedAuth.Query().Get("code_challenge")
	receivedNonce = parsedAuth.Query().Get("nonce")
	if receivedCodeChallenge == "" || parsedAuth.Query().Get("code_challenge_method") != "S256" {
		t.Fatalf("missing PKCE S256 in authorize URL: %s", authRes.AuthorizeURL)
	}

	// 5. Callback exchanges code, verifies JWKS ID token, JIT-provisions user, assigns mapped role 11.
	cbRes, err := svc.HandleCallbackContext(context.Background(), "corp-oidc", "test-auth-code-1", authRes.State)
	if err != nil {
		t.Fatalf("HandleCallbackContext: %v", err)
	}
	if !cbRes.JITCreated || cbRes.AccessToken == "" || cbRes.RefreshToken == "" {
		t.Fatalf("unexpected callback result: %+v", cbRes)
	}
	if cbRes.User.Email != "alice@corp.example" || cbRes.User.Username != "alice_sso" {
		t.Fatalf("unexpected JIT user: %+v", cbRes.User)
	}

	var assignedRoleIDs []uint
	db.Raw("SELECT role_id FROM user_roles WHERE user_id = ?", cbRes.User.ID).Scan(&assignedRoleIDs)
	if len(assignedRoleIDs) != 1 || assignedRoleIDs[0] != 11 {
		t.Fatalf("expected mapped role 11, got %v", assignedRoleIDs)
	}

	// 6. Replaying the same state must fail immediately.
	if _, err := svc.HandleCallbackContext(context.Background(), "corp-oidc", "test-auth-code-1", authRes.State); !errors.Is(err, ErrSSOStateInvalid) {
		t.Fatalf("expected ErrSSOStateInvalid on replay, got %v", err)
	}

	// 7. Subsequent login for the same external subject reuses the existing user (no duplicate JIT).
	authRes2, _ := svc.BuildAuthorizeURLContext(context.Background(), 1, "", "corp-oidc", "http://localhost:8000/oauth/sso/callback")
	p2, _ := url.Parse(authRes2.AuthorizeURL)
	receivedCodeChallenge = p2.Query().Get("code_challenge")
	receivedNonce = p2.Query().Get("nonce")
	cbRes2, err := svc.HandleCallbackContext(context.Background(), "corp-oidc", "test-auth-code-2", authRes2.State)
	if err != nil {
		t.Fatalf("second callback: %v", err)
	}
	if cbRes2.JITCreated || cbRes2.User.ID != cbRes.User.ID {
		t.Fatalf("expected existing user ID %d without JIT, got %+v", cbRes.User.ID, cbRes2)
	}
}
