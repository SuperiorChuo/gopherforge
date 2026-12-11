package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"math/big"
	"sync"
	"sync/atomic"
	"time"

	systemdao "github.com/go-admin-kit/services/auth/internal/dao/system"
	"github.com/go-admin-kit/services/auth/internal/pkg/authsecret"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"
)

// oidcSigningKeySetting is the system_settings key holding the secretbox-sealed
// RSA private keyring used to sign OIDC id_tokens and RFC 9068 access tokens.
const (
	oidcSigningKeySetting  = "oidc.signing_key"
	oidcKeyCacheTTL        = 60 * time.Second
	oidcPreviousKeyGrace   = 24 * time.Hour
	oidcMaxPreviousKeys    = 2
)

// oidcKeyEpoch is bumped on every in-process RotateKeyContext so sibling
// OIDCService instances (e.g., public /oauth2/jwks vs admin /oauth2/jwks/rotate)
// observe the newly rotated key immediately without waiting for oidcKeyCacheTTL.
var oidcKeyEpoch atomic.Uint64

type oidcKeyEntry struct {
	priv     *rsa.PrivateKey
	kid      string
	retireAt time.Time // zero for active signing key
}

// OIDCRotateResult summarizes an OIDC signing key rotation.
type OIDCRotateResult struct {
	ActiveKID  string   `json:"active_kid"`
	ActiveKids []string `json:"active_kids"`
	RotatedAt  string   `json:"rotated_at"`
}

// OIDCService signs OpenID Connect id_tokens (RS256) and serves the discovery
// document + multi-kid JWKS. It owns dedicated RSA keypairs, separate from the
// console session HS256 JWT, encrypted at rest with secretbox.
type OIDCService struct {
	settings  *systemdao.SettingDAO
	issuerURL string // public gateway base URL, e.g. http://localhost:8000

	mu        sync.Mutex
	priv      *rsa.PrivateKey
	kid       string
	previous  []oidcKeyEntry
	loadedAt  time.Time
	loadedGen uint64
	now       func() time.Time
}

func NewOIDCService(db *gorm.DB, issuerURL string) *OIDCService {
	return &OIDCService{
		settings:  systemdao.NewSettingDAO(db),
		issuerURL: issuerURL,
		now:       time.Now,
	}
}

func (s *OIDCService) currentTime() time.Time {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now()
}

// Issuer is the OIDC issuer identifier: a path-scoped URL so discovery/JWKS stay
// under the already-routed /api/v1/oauth2 prefix (no gateway change needed).
func (s *OIDCService) Issuer() string { return s.issuerURL + "/api/v1/oauth2" }

// key lazily loads the active RSA key and previous verification keys from
// system_settings, generating and persisting an encrypted key on first use.
func (s *OIDCService) key(ctx context.Context) (*rsa.PrivateKey, string, []oidcKeyEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.currentTime()
	if s.priv != nil && s.settings == nil {
		return s.priv, s.kid, activePreviousEntries(s.previous, now), nil
	}
	curEpoch := oidcKeyEpoch.Load()
	if s.priv != nil && now.Sub(s.loadedAt) < oidcKeyCacheTTL && s.loadedGen == curEpoch {
		return s.priv, s.kid, activePreviousEntries(s.previous, now), nil
	}
	if s.settings == nil {
		return nil, "", nil, errors.New("oidc settings store unavailable")
	}

	priv, prevs, wasLegacyPlain, err := s.loadKeyRing(ctx, now)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		generated, genErr := rsa.GenerateKey(rand.Reader, 2048)
		if genErr != nil {
			return nil, "", nil, genErr
		}
		sealed, sealErr := sealRSAPrivateKey(generated)
		if sealErr != nil {
			return nil, "", nil, sealErr
		}
		// Insert only if absent; then re-read so every replica converges on a single key.
		if _, createErr := s.settings.CreateIfAbsentContext(ctx, &model.SystemSetting{
			SettingKey: oidcSigningKeySetting,
			ValueJSON: map[string]any{
				"encrypted_pem": sealed,
				"rotated_at":    now.UTC().Format(time.RFC3339),
			},
		}); createErr != nil {
			return nil, "", nil, createErr
		}
		priv, prevs, wasLegacyPlain, err = s.loadKeyRing(ctx, now)
	}
	if err != nil {
		return nil, "", nil, err
	}

	// Best-effort transparent encryption upgrade if the stored key was legacy plaintext PEM.
	if wasLegacyPlain {
		if sealed, sealErr := sealRSAPrivateKey(priv); sealErr == nil {
			payload := map[string]any{
				"encrypted_pem": sealed,
				"rotated_at":    now.UTC().Format(time.RFC3339),
			}
			if len(prevs) > 0 {
				prevPayload := make([]map[string]any, 0, len(prevs))
				for _, item := range prevs {
					if pSealed, pErr := sealRSAPrivateKey(item.priv); pErr == nil {
						entry := map[string]any{"encrypted_pem": pSealed}
						if !item.retireAt.IsZero() {
							entry["retire_at"] = item.retireAt.UTC().Format(time.RFC3339)
						}
						prevPayload = append(prevPayload, entry)
					}
				}
				if len(prevPayload) > 0 {
					payload["previous_keys"] = prevPayload
				}
			}
			_ = s.settings.UpsertContext(ctx, &model.SystemSetting{
				SettingKey: oidcSigningKeySetting,
				ValueJSON:  payload,
			})
		}
	}

	s.priv = priv
	s.kid = keyID(&priv.PublicKey)
	s.previous = prevs
	s.loadedAt = now
	s.loadedGen = curEpoch
	return s.priv, s.kid, activePreviousEntries(s.previous, now), nil
}

// RotateKeyContext mints a new RSA-2048 signing key, seals it with secretbox,
// moves the previous active key into the JWKS grace ring (24h), and persists
// both so relying parties can verify in-flight tokens without interruption.
func (s *OIDCService) RotateKeyContext(ctx context.Context) (*OIDCRotateResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.settings == nil {
		return nil, errors.New("oidc settings store unavailable")
	}
	now := s.currentTime()

	curPriv, curPrevs, _, err := s.loadKeyRing(ctx, now)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	nextPriv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	nextSealed, err := sealRSAPrivateKey(nextPriv)
	if err != nil {
		return nil, err
	}

	nextPrevs := make([]oidcKeyEntry, 0, oidcMaxPreviousKeys)
	if curPriv != nil {
		nextPrevs = append(nextPrevs, oidcKeyEntry{
			priv:     curPriv,
			kid:      keyID(&curPriv.PublicKey),
			retireAt: now.Add(oidcPreviousKeyGrace),
		})
	}
	for _, old := range activePreviousEntries(curPrevs, now) {
		if len(nextPrevs) >= oidcMaxPreviousKeys {
			break
		}
		nextPrevs = append(nextPrevs, old)
	}

	prevPayload := make([]map[string]any, 0, len(nextPrevs))
	for _, item := range nextPrevs {
		sealed, sealErr := sealRSAPrivateKey(item.priv)
		if sealErr != nil {
			return nil, sealErr
		}
		prevPayload = append(prevPayload, map[string]any{
			"encrypted_pem": sealed,
			"retire_at":     item.retireAt.UTC().Format(time.RFC3339),
		})
	}

	rotatedAt := now.UTC().Format(time.RFC3339)
	if err := s.settings.UpsertContext(ctx, &model.SystemSetting{
		SettingKey: oidcSigningKeySetting,
		ValueJSON: map[string]any{
			"encrypted_pem": nextSealed,
			"previous_keys": prevPayload,
			"rotated_at":    rotatedAt,
		},
	}); err != nil {
		return nil, err
	}

	s.priv = nextPriv
	s.kid = keyID(&nextPriv.PublicKey)
	s.previous = nextPrevs
	s.loadedAt = now
	s.loadedGen = oidcKeyEpoch.Add(1)

	activeKids := make([]string, 0, 1+len(nextPrevs))
	activeKids = append(activeKids, s.kid)
	for _, p := range nextPrevs {
		activeKids = append(activeKids, p.kid)
	}
	return &OIDCRotateResult{
		ActiveKID:  s.kid,
		ActiveKids: activeKids,
		RotatedAt:  rotatedAt,
	}, nil
}

func (s *OIDCService) loadKeyRing(ctx context.Context, now time.Time) (*rsa.PrivateKey, []oidcKeyEntry, bool, error) {
	setting, err := s.settings.GetByKeyContext(ctx, oidcSigningKeySetting)
	if err != nil {
		return nil, nil, false, err
	}
	raw, _ := setting.ValueJSON["encrypted_pem"].(string)
	if raw == "" {
		raw, _ = setting.ValueJSON["pem"].(string)
	}
	pemText, wasPlain, err := authsecret.OpenOIDCKey(raw)
	if err != nil {
		return nil, nil, false, err
	}
	priv, err := parseRSAPrivateKeyPEM(pemText)
	if err != nil {
		return nil, nil, false, err
	}

	var prevs []oidcKeyEntry
	if rawList, ok := setting.ValueJSON["previous_keys"].([]any); ok {
		for _, item := range rawList {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			enc, _ := m["encrypted_pem"].(string)
			if enc == "" {
				enc, _ = m["pem"].(string)
			}
			if enc == "" {
				continue
			}
			var retireAt time.Time
			if rtStr, _ := m["retire_at"].(string); rtStr != "" {
				if parsed, parseErr := time.Parse(time.RFC3339, rtStr); parseErr == nil {
					retireAt = parsed
					if !retireAt.After(now) {
						continue
					}
				}
			}
			pText, _, openErr := authsecret.OpenOIDCKey(enc)
			if openErr != nil {
				continue
			}
			pKey, parseErr := parseRSAPrivateKeyPEM(pText)
			if parseErr != nil {
				continue
			}
			prevs = append(prevs, oidcKeyEntry{
				priv:     pKey,
				kid:      keyID(&pKey.PublicKey),
				retireAt: retireAt,
			})
		}
	}
	return priv, prevs, wasPlain, nil
}

func activePreviousEntries(list []oidcKeyEntry, now time.Time) []oidcKeyEntry {
	if len(list) == 0 {
		return nil
	}
	out := make([]oidcKeyEntry, 0, len(list))
	for _, item := range list {
		if item.priv == nil {
			continue
		}
		if !item.retireAt.IsZero() && !item.retireAt.After(now) {
			continue
		}
		out = append(out, item)
	}
	return out
}

func sealRSAPrivateKey(priv *rsa.PrivateKey) (string, error) {
	pemBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(priv),
	})
	return authsecret.SealOIDCKey(string(pemBytes))
}

func parseRSAPrivateKeyPEM(raw string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(raw))
	if block == nil {
		return nil, errors.New("oidc signing key is not valid PEM")
	}
	return x509.ParsePKCS1PrivateKey(block.Bytes)
}

// keyID derives a stable key id from the public key (SHA-256 of DER), so all
// replicas advertise the same kid for the same key.
func keyID(pub *rsa.PublicKey) string {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return "default"
	}
	sum := sha256.Sum256(der)
	return base64.RawURLEncoding.EncodeToString(sum[:])[:16]
}

// IDTokenClaims carries the inputs for a signed id_token.
type IDTokenClaims struct {
	Subject  string
	Audience string
	Nonce    string
	TTL      time.Duration
	Extra    map[string]any // scope-gated profile/email claims
}

// SignIDToken mints an RS256 id_token with a kid header.
func (s *OIDCService) SignIDToken(ctx context.Context, c IDTokenClaims) (string, error) {
	priv, kid, _, err := s.key(ctx)
	if err != nil {
		return "", err
	}
	now := s.currentTime()
	claims := jwt.MapClaims{
		"iss":       s.Issuer(),
		"sub":       c.Subject,
		"aud":       c.Audience,
		"iat":       now.Unix(),
		"exp":       now.Add(c.TTL).Unix(),
		"auth_time": now.Unix(),
	}
	if c.Nonce != "" {
		claims["nonce"] = c.Nonce
	}
	for k, v := range c.Extra {
		claims[k] = v
	}
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = kid
	return token.SignedString(priv)
}

// AccessTokenClaims carries the inputs for an RFC 9068 JWT access token.
type AccessTokenClaims struct {
	Subject  string // 用户 id；client_credentials 无用户时为 client:<client_id>
	Audience string
	ClientID string
	Scope    string
	JTI      string
	TenantID uint
	Username string
	TTL      time.Duration
}

// SignAccessToken mints an RFC 9068 JWT access token, reusing the same RSA key
// (and therefore the same JWKS) as id_token so resource servers need only one
// key source. The typ header is at+jwt per RFC 9068 §2.1 — that is what lets a
// resource server refuse an id_token presented as an access token.
func (s *OIDCService) SignAccessToken(ctx context.Context, c AccessTokenClaims) (string, error) {
	priv, kid, _, err := s.key(ctx)
	if err != nil {
		return "", err
	}
	now := s.currentTime()
	claims := jwt.MapClaims{
		"iss":       s.Issuer(),
		"sub":       c.Subject,
		"aud":       c.Audience,
		"client_id": c.ClientID,
		"iat":       now.Unix(),
		"exp":       now.Add(c.TTL).Unix(),
		"jti":       c.JTI,
	}
	if c.Scope != "" {
		claims["scope"] = c.Scope
	}
	if c.Username != "" {
		claims["username"] = c.Username
	}
	if c.TenantID > 0 {
		claims["tenant_id"] = c.TenantID
	}
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = kid
	token.Header["typ"] = "at+jwt"
	return token.SignedString(priv)
}

// VerifiedIDToken holds verified claims extracted from an OIDC id_token signed by this server.
type VerifiedIDToken struct {
	Subject  string
	Audience string
	Issuer   string
	KID      string
}

// VerifyIDToken validates an RS256 id_token against the active signing key and
// all non-expired rotated keys (multi-kid). When allowExpired is true (e.g. for
// OIDC RP-Initiated Logout id_token_hint), expiration is ignored while signature,
// alg, kid, and iss remain strictly enforced.
func (s *OIDCService) VerifyIDToken(ctx context.Context, rawToken string, allowExpired bool) (*VerifiedIDToken, error) {
	priv, kid, prevs, err := s.key(ctx)
	if err != nil {
		return nil, err
	}
	pubByKID := map[string]*rsa.PublicKey{
		kid: &priv.PublicKey,
	}
	for _, p := range prevs {
		if p.priv != nil && p.kid != "" {
			pubByKID[p.kid] = &p.priv.PublicKey
		}
	}

	opts := []jwt.ParserOption{jwt.WithValidMethods([]string{"RS256"})}
	if allowExpired {
		opts = append(opts, jwt.WithoutClaimsValidation())
	}

	var matchedKID string
	parsed, err := jwt.Parse(rawToken, func(token *jwt.Token) (any, error) {
		if token.Header["typ"] == "at+jwt" {
			return nil, errors.New("access token presented as id_token")
		}
		headerKID, _ := token.Header["kid"].(string)
		if headerKID != "" {
			if pub, ok := pubByKID[headerKID]; ok {
				matchedKID = headerKID
				return pub, nil
			}
			return nil, errors.New("unknown id_token kid")
		}
		matchedKID = kid
		return &priv.PublicKey, nil
	}, opts...)
	if err != nil || !parsed.Valid {
		return nil, errors.New("invalid id_token")
	}

	claims, ok := parsed.Claims.(jwt.MapClaims)
	if !ok {
		return nil, errors.New("invalid id_token claims")
	}
	iss, _ := claims.GetIssuer()
	if iss != s.Issuer() {
		return nil, errors.New("id_token issuer mismatch")
	}
	sub, _ := claims.GetSubject()
	audList, _ := claims.GetAudience()
	aud := ""
	if len(audList) > 0 {
		aud = audList[0]
	}
	return &VerifiedIDToken{
		Subject:  sub,
		Audience: aud,
		Issuer:   iss,
		KID:      matchedKID,
	}, nil
}

// Discovery builds the /.well-known/openid-configuration document.
func (s *OIDCService) Discovery() map[string]any {
	base := s.issuerURL + "/api/v1/oauth2"
	return map[string]any{
		"issuer":                                s.Issuer(),
		"authorization_endpoint":                base + "/authorize",
		"token_endpoint":                        base + "/token",
		"userinfo_endpoint":                     base + "/userinfo",
		"jwks_uri":                              base + "/jwks",
		"end_session_endpoint":                  base + "/logout",
		"device_authorization_endpoint":         base + "/device_authorization",
		"response_types_supported":              []string{"code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"scopes_supported":                      []string{"openid", "profile", "email"},
		"token_endpoint_auth_methods_supported": []string{"client_secret_basic", "client_secret_post"},
		"grant_types_supported": []string{
			"authorization_code",
			"refresh_token",
			"client_credentials",
			"urn:ietf:params:oauth:grant-type:device_code",
		},
		"code_challenge_methods_supported": []string{"S256"},
		"claims_supported": []string{
			"sub", "iss", "aud", "exp", "iat", "auth_time", "nonce",
			"name", "preferred_username", "picture", "email",
		},
	}
}

// JWKS builds the public JWK set for id_token and RFC 9068 access-token
// verification, including both the active key and any non-expired rotated keys.
func (s *OIDCService) JWKS(ctx context.Context) (map[string]any, error) {
	priv, kid, prevs, err := s.key(ctx)
	if err != nil {
		return nil, err
	}
	keys := make([]map[string]any, 0, 1+len(prevs))
	keys = append(keys, rsaPublicJWK(&priv.PublicKey, kid))
	seen := map[string]struct{}{kid: {}}
	for _, prev := range prevs {
		if _, dup := seen[prev.kid]; dup {
			continue
		}
		seen[prev.kid] = struct{}{}
		keys = append(keys, rsaPublicJWK(&prev.priv.PublicKey, prev.kid))
	}
	return map[string]any{"keys": keys}, nil
}

func rsaPublicJWK(pub *rsa.PublicKey, kid string) map[string]any {
	eBytes := big.NewInt(int64(pub.E)).Bytes()
	return map[string]any{
		"kty": "RSA",
		"use": "sig",
		"alg": "RS256",
		"kid": kid,
		"n":   base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
		"e":   base64.RawURLEncoding.EncodeToString(eBytes),
	}
}
