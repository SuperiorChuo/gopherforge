package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"

	localmodel "github.com/go-admin-kit/services/auth/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	"gorm.io/gorm"
)

const (
	deviceCodeExpiresIn = 600 // 10 minutes per RFC 8628 recommendation
	devicePollInterval  = 5   // 5 seconds default polling interval
	deviceSlowDownBump  = 5   // RFC 8628 §3.5: increment polling interval by 5s on slow_down
	// RFC 8628 §6.1 unambiguous user-code alphabet (20 consonants, no vowels/0/O/1/I/L).
	deviceUserCodeAlphabet = "BCDFGHJKLMNPQRSTVWXZ"
)

func (s *OAuth2ServerService) currentTime() time.Time {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now()
}

// WithNow overrides the service clock (unit tests).
func (s *OAuth2ServerService) WithNow(fn func() time.Time) *OAuth2ServerService {
	if s != nil && fn != nil {
		s.now = fn
	}
	return s
}

// ---------- OIDC RP-Initiated Logout (end_session_endpoint) ----------

// EndSessionRequest carries inputs for GET/POST /api/v1/oauth2/logout.
type EndSessionRequest struct {
	IDTokenHint           string
	PostLogoutRedirectURI string
	State                 string
	ClientID              string
	SessionAccessToken    string // optional Bearer or console session cookie JWT
	SessionFromCookie     bool   // true when SessionAccessToken came from ambient console cookie
	HTTPMethod            string // GET or POST (used to prevent unconfirmed GET cookie-logout CSRF)
}

// EndSessionResult reports the validated redirect target (if any) and affected actor.
type EndSessionResult struct {
	RedirectURL    string `json:"redirect_url,omitempty"`
	UserID         uint   `json:"user_id,omitempty"`
	ClientID       string `json:"client_id,omitempty"`
	SessionRevoked bool   `json:"session_revoked,omitempty"`
}

// EndSessionContext implements OIDC RP-Initiated Logout 1.0 with multi-device and CSRF hardening:
//   - Validates id_token_hint signature/issuer via OIDCService (expired allowed only for redirect validation)
//   - Strictly validates post_logout_redirect_uri against client.RedirectURIs (open-redirect guard)
//   - Never mass-revokes all devices/sessions of a user; revokes only the active authenticated session
//     (and matching client OAuth2 tokens) when an active session is presented, and refuses to revoke
//     any console session from an expired or unauthenticated id_token_hint alone.
func (s *OAuth2ServerService) EndSessionContext(ctx context.Context, req EndSessionRequest) (*EndSessionResult, *OAuth2Error) {
	var (
		resolvedClientID string
		hintUserID       uint
		hintUnexpired    bool
	)

	hint := strings.TrimSpace(req.IDTokenHint)
	if hint != "" {
		if s.oidc == nil {
			return nil, oauth2Err(500, "server_error", "oidc is not configured")
		}
		verified, err := s.oidc.VerifyIDToken(ctx, hint, true)
		if err != nil {
			return nil, oauth2Err(400, "invalid_request", "id_token_hint is invalid")
		}
		if _, activeErr := s.oidc.VerifyIDToken(ctx, hint, false); activeErr == nil {
			hintUnexpired = true
		}
		resolvedClientID = verified.Audience
		if uid, parseErr := strconv.ParseUint(verified.Subject, 10, 64); parseErr == nil && uid > 0 {
			hintUserID = uint(uid)
		}
	}

	reqClientID := strings.TrimSpace(req.ClientID)
	if reqClientID != "" {
		if resolvedClientID != "" && resolvedClientID != reqClientID {
			return nil, oauth2Err(400, "invalid_request", "client_id does not match id_token_hint audience")
		}
		resolvedClientID = reqClientID
	}

	var client *localmodel.OAuth2Client
	if resolvedClientID != "" {
		var oerr *OAuth2Error
		client, oerr = s.loadActiveClient(ctx, resolvedClientID)
		if oerr != nil {
			return nil, oauth2Err(400, "invalid_request", "unknown or disabled client")
		}
	}

	// Open-redirect protection: post_logout_redirect_uri MUST exactly match a
	// registered redirect_uri of the resolved OAuth2 client.
	redirectURL := ""
	postLogoutURI := strings.TrimSpace(req.PostLogoutRedirectURI)
	if postLogoutURI != "" {
		if client == nil {
			return nil, oauth2Err(400, "invalid_request", "id_token_hint or client_id is required when post_logout_redirect_uri is specified")
		}
		if !containsStr(client.RedirectURIs, postLogoutURI) {
			return nil, oauth2Err(400, "invalid_request", "post_logout_redirect_uri is not registered for this client")
		}
		var err error
		redirectURL, err = appendQuery(postLogoutURI, map[string]string{"state": strings.TrimSpace(req.State)})
		if err != nil {
			return nil, oauth2Err(400, "invalid_request", "malformed post_logout_redirect_uri")
		}
	}

	var (
		resolvedUserID uint
		sessionRevoked bool
	)

	// Guard against cross-site GET logout CSRF using an ambient console cookie with no id_token_hint.
	rawSession := strings.TrimSpace(req.SessionAccessToken)
	if rawSession != "" && req.SessionFromCookie && strings.EqualFold(strings.TrimSpace(req.HTTPMethod), http.MethodGet) && hint == "" {
		return nil, oauth2Err(400, "invalid_request", "POST or id_token_hint is required to end a cookie session")
	}

	// Authenticated single-session logout: revoke ONLY the active session (JWT + its family +
	// its specific ConsoleSession row) and the resolved RP client's OAuth2 tokens.
	if rawSession != "" {
		if claims, err := jwt.ParseTokenContext(ctx, rawSession); err == nil && claims != nil && claims.UserID > 0 {
			if hintUserID > 0 && hintUserID != claims.UserID {
				return nil, oauth2Err(400, "invalid_request", "id_token_hint subject does not match active session")
			}
			resolvedUserID = claims.UserID
			_ = jwt.RevokeTokenContext(ctx, rawSession, claims)
			if claims.FamilyID != "" {
				_ = jwt.RevokeFamilyContext(ctx, claims.FamilyID, 7*24*time.Hour)
			}
			if claims.ID != "" {
				if s.onlineUsers != nil {
					_ = s.onlineUsers.RemoveOnlineUserContext(ctx, claims.ID)
				}
				_, _ = s.consoleSession.RevokeBySessionIDContext(ctx, claims.ID)
			}
			if client != nil {
				uid := claims.UserID
				_ = s.tokens.RevokeAllByClientUserContext(tenantCtx(ctx, client.TenantID), client.ClientID, &uid)
			}
			sessionRevoked = true
		}
	}

	// Unauthenticated RP-initiated logout (no active OP session):
	// Never revoke console sessions or other devices' JWTs. Only revoke OAuth2 tokens
	// scoped to the specific RP client when id_token_hint is verified AND unexpired.
	if !sessionRevoked && hintUnexpired && hintUserID > 0 && client != nil {
		resolvedUserID = hintUserID
		uid := hintUserID
		_ = s.tokens.RevokeAllByClientUserContext(tenantCtx(ctx, client.TenantID), client.ClientID, &uid)
	}

	return &EndSessionResult{
		RedirectURL:    redirectURL,
		UserID:         resolvedUserID,
		ClientID:       resolvedClientID,
		SessionRevoked: sessionRevoked,
	}, nil
}

// ---------- RFC 8628 Device Authorization Grant ----------

// DeviceAuthorizationResponse is the bare RFC 8628 §3.2 response body.
type DeviceAuthorizationResponse struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

// DeviceCodeView is shown to an authenticated user inspecting a user_code on /oauth/device.
type DeviceCodeView struct {
	UserCode    string    `json:"user_code"`
	ClientID    string    `json:"client_id"`
	ClientName  string    `json:"client_name"`
	Logo        string    `json:"logo"`
	Description string    `json:"description"`
	Scopes      []string  `json:"scopes"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// StartDeviceAuthorization implements POST /api/v1/oauth2/device_authorization (RFC 8628 §3.1-3.2).
func (s *OAuth2ServerService) StartDeviceAuthorization(ctx context.Context, client *localmodel.OAuth2Client, rawScope, verificationBaseURL string) (*DeviceAuthorizationResponse, *OAuth2Error) {
	if !containsStr(client.GrantTypes, localmodel.GrantDeviceCode) {
		return nil, oauth2Err(400, "unauthorized_client", "client is not authorized to use device_code grant")
	}
	requested := parseScopes(rawScope)
	if len(requested) == 0 {
		requested = client.Scopes
	}
	if !scopesSubset(requested, client.Scopes) {
		return nil, oauth2Err(400, "invalid_scope", "requested scope exceeds client registration")
	}

	deviceCode, err := randomBase64URL(32)
	if err != nil {
		return nil, oauth2Err(500, "server_error", "failed to generate device_code")
	}
	userCode, err := generateDeviceUserCode()
	if err != nil {
		return nil, oauth2Err(500, "server_error", "failed to generate user_code")
	}

	now := s.currentTime()
	rec := &localmodel.OAuth2DeviceCode{
		TenantID:        client.TenantID,
		ClientID:        client.ClientID,
		DeviceCodeHash:  sha256Hex(deviceCode),
		UserCode:        userCode,
		Scopes:          requested,
		Status:          localmodel.DeviceCodeStatusPending,
		ExpiresAt:       now.Add(deviceCodeExpiresIn * time.Second),
		IntervalSeconds: devicePollInterval,
	}
	if err := s.deviceCodes.CreateContext(ctx, rec); err != nil {
		return nil, oauth2Err(500, "server_error", "failed to persist device authorization")
	}

	base := strings.TrimRight(strings.TrimSpace(verificationBaseURL), "/")
	verificationURI := base + "/oauth/device"
	verificationComplete, _ := appendQuery(verificationURI, map[string]string{"user_code": userCode})
	return &DeviceAuthorizationResponse{
		DeviceCode:              deviceCode,
		UserCode:                userCode,
		VerificationURI:         verificationURI,
		VerificationURIComplete: verificationComplete,
		ExpiresIn:               deviceCodeExpiresIn,
		Interval:                devicePollInterval,
	}, nil
}

// InspectDeviceCode loads a pending device authorization for user confirmation.
func (s *OAuth2ServerService) InspectDeviceCode(ctx context.Context, rawUserCode string) (*DeviceCodeView, *OAuth2Error) {
	code := normalizeDeviceUserCode(rawUserCode)
	if code == "" {
		return nil, oauth2Err(400, "invalid_request", "user_code is required")
	}
	rec, err := s.deviceCodes.GetByUserCodeContext(ctx, code)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, oauth2Err(404, "invalid_request", "device code not found")
	}
	if err != nil {
		return nil, oauth2Err(500, "server_error", "failed to load device code")
	}
	if s.currentTime().After(rec.ExpiresAt) || rec.Status == localmodel.DeviceCodeStatusExpired {
		return nil, oauth2Err(400, "expired_token", "device code has expired")
	}
	if rec.Status != localmodel.DeviceCodeStatusPending {
		return nil, oauth2Err(400, "invalid_grant", "device code has already been processed")
	}
	if terr := s.checkClientTenantAccess(ctx, rec.TenantID, actorTenantFromContext(ctx), 0); terr != nil {
		return nil, terr
	}
	client, oerr := s.loadActiveClient(ctx, rec.ClientID)
	if oerr != nil {
		return nil, oerr
	}
	if terr := s.checkClientTenantAccess(ctx, client.TenantID, actorTenantFromContext(ctx), 0); terr != nil {
		return nil, terr
	}
	return &DeviceCodeView{
		UserCode:    rec.UserCode,
		ClientID:    client.ClientID,
		ClientName:  client.Name,
		Logo:        client.Logo,
		Description: client.Description,
		Scopes:      rec.Scopes,
		ExpiresAt:   rec.ExpiresAt,
	}, nil
}

// DecideDeviceCode records an authenticated user's approve/deny decision for a pending device code.
func (s *OAuth2ServerService) DecideDeviceCode(ctx context.Context, userID, tenantID uint, rawUserCode, decision string) (string, *OAuth2Error) {
	code := normalizeDeviceUserCode(rawUserCode)
	decision = strings.ToLower(strings.TrimSpace(decision))
	if code == "" {
		return "", oauth2Err(400, "invalid_request", "user_code is required")
	}
	var targetStatus string
	switch decision {
	case "approve":
		targetStatus = localmodel.DeviceCodeStatusApproved
	case "deny":
		targetStatus = localmodel.DeviceCodeStatusDenied
	default:
		return "", oauth2Err(400, "invalid_request", "decision must be 'approve' or 'deny'")
	}

	rec, err := s.deviceCodes.GetByUserCodeContext(ctx, code)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", oauth2Err(404, "invalid_request", "device code not found")
	}
	if err != nil {
		return "", oauth2Err(500, "server_error", "failed to load device code")
	}
	now := s.currentTime()
	if now.After(rec.ExpiresAt) || rec.Status == localmodel.DeviceCodeStatusExpired {
		return "", oauth2Err(400, "expired_token", "device code has expired")
	}
	if rec.Status != localmodel.DeviceCodeStatusPending {
		return "", oauth2Err(400, "invalid_grant", "device code has already been processed")
	}
	if terr := s.checkClientTenantAccess(ctx, rec.TenantID, tenantID, userID); terr != nil {
		return "", terr
	}
	client, oerr := s.loadActiveClient(ctx, rec.ClientID)
	if oerr != nil {
		return "", oerr
	}
	if terr := s.checkClientTenantAccess(ctx, client.TenantID, tenantID, userID); terr != nil {
		return "", terr
	}

	rows, err := s.deviceCodes.UpdateDecisionContext(ctx, rec.ID, targetStatus, userID, now)
	if err != nil {
		return "", oauth2Err(500, "server_error", "failed to record device decision")
	}
	if rows == 0 {
		return "", oauth2Err(400, "invalid_grant", "device code is no longer pending")
	}

	if targetStatus == localmodel.DeviceCodeStatusApproved {
		if tenantID == 0 {
			tenantID = rec.TenantID
		}
		_ = s.approvals.UpsertContext(ctx, tenantID, userID, rec.ClientID, rec.Scopes, now.Add(approvalTTL))
	}
	return rec.ClientID, nil
}

// ExchangeDeviceCode handles grant_type=urn:ietf:params:oauth:grant-type:device_code at POST /oauth2/token.
func (s *OAuth2ServerService) ExchangeDeviceCode(ctx context.Context, client *localmodel.OAuth2Client, deviceCode string) (*TokenResponse, *OAuth2Error) {
	if !containsStr(client.GrantTypes, localmodel.GrantDeviceCode) {
		return nil, oauth2Err(400, "unauthorized_client", "client is not authorized to use device_code grant")
	}
	deviceCode = strings.TrimSpace(deviceCode)
	if deviceCode == "" {
		return nil, oauth2Err(400, "invalid_request", "device_code is required")
	}

	rec, err := s.deviceCodes.GetByDeviceCodeHashContext(ctx, sha256Hex(deviceCode))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, oauth2Err(400, "invalid_grant", "device_code is invalid")
	}
	if err != nil {
		return nil, oauth2Err(500, "server_error", "failed to read device code")
	}
	if rec.ClientID != client.ClientID {
		return nil, oauth2Err(400, "invalid_grant", "device_code was issued to another client")
	}
	if client.TenantID != 0 && rec.TenantID != 0 && client.TenantID != rec.TenantID {
		return nil, oauth2Err(403, "invalid_grant", "device_code tenant mismatch")
	}

	now := s.currentTime()
	if now.After(rec.ExpiresAt) || rec.Status == localmodel.DeviceCodeStatusExpired {
		return nil, oauth2Err(400, "expired_token", "device_code has expired")
	}

	switch rec.Status {
	case localmodel.DeviceCodeStatusDenied:
		return nil, oauth2Err(400, "access_denied", "the user denied the authorization request")
	case localmodel.DeviceCodeStatusConsumed:
		return nil, oauth2Err(400, "invalid_grant", "device_code has already been used")
	case localmodel.DeviceCodeStatusPending:
		interval := rec.IntervalSeconds
		if interval <= 0 {
			interval = devicePollInterval
		}
		if rec.LastPolledAt != nil && now.Sub(*rec.LastPolledAt) < time.Duration(interval)*time.Second {
			nextInterval := interval + deviceSlowDownBump
			_ = s.deviceCodes.UpdatePollStateContext(ctx, rec.ID, now, nextInterval)
			return nil, oauth2Err(400, "slow_down", "polling too frequently, please slow down")
		}
		_ = s.deviceCodes.UpdatePollStateContext(ctx, rec.ID, now, interval)
		return nil, oauth2Err(400, "authorization_pending", "the authorization request is still pending")
	case localmodel.DeviceCodeStatusApproved:
		if rec.UserID == nil || *rec.UserID == 0 {
			return nil, oauth2Err(500, "server_error", "approved device code missing user_id")
		}
		claimed, claimErr := s.deviceCodes.ConsumeApprovedContext(ctx, rec.ID, now)
		if claimErr != nil {
			return nil, oauth2Err(500, "server_error", "failed to consume device code")
		}
		if claimed == 0 {
			return nil, oauth2Err(400, "invalid_grant", "device_code has already been used or expired")
		}
		user, uErr := s.users.GetUserWithRolesContext(tenantCtx(ctx, rec.TenantID), *rec.UserID)
		if uErr != nil || user == nil || user.Status != 1 {
			return nil, oauth2Err(400, "invalid_grant", "authorizing user is unavailable")
		}
		if client.TenantID != 0 && !user.IsPlatformAdmin && user.TenantID != 0 && user.TenantID != client.TenantID {
			return nil, oauth2Err(403, "invalid_grant", "authorizing user tenant mismatch")
		}
		uid := user.ID
		effTenant := user.TenantID
		if effTenant == 0 {
			effTenant = rec.TenantID
		}
		return s.issueTokens(ctx, client, &uid, user.Username, effTenant, rec.Scopes, localmodel.GrantDeviceCode, "")
	default:
		return nil, oauth2Err(400, "invalid_grant", "device_code is invalid")
	}
}

func generateDeviceUserCode() (string, error) {
	maxIdx := big.NewInt(int64(len(deviceUserCodeAlphabet)))
	buf := make([]byte, 8)
	for i := 0; i < 8; i++ {
		n, err := rand.Int(rand.Reader, maxIdx)
		if err != nil {
			return "", err
		}
		buf[i] = deviceUserCodeAlphabet[n.Int64()]
	}
	return string(buf[:4]) + "-" + string(buf[4:]), nil
}

func normalizeDeviceUserCode(raw string) string {
	cleaned := strings.ToUpper(strings.TrimSpace(raw))
	cleaned = strings.ReplaceAll(cleaned, " ", "")
	if len(cleaned) == 8 && !strings.Contains(cleaned, "-") {
		return cleaned[:4] + "-" + cleaned[4:]
	}
	return cleaned
}

// ---------- User-Side Authorized Apps (OAuth2 Consents) ----------

// UserConsentView describes one third-party app authorized by the current user.
type UserConsentView struct {
	ClientID    string     `json:"client_id"`
	ClientName  string     `json:"client_name"`
	Logo        string     `json:"logo"`
	Description string     `json:"description"`
	Scopes      []string   `json:"scopes"`
	GrantedAt   time.Time  `json:"granted_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	ExpiresAt   time.Time  `json:"expires_at"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
}

// ListUserConsents returns all active authorized OAuth2 apps for userID.
func (s *OAuth2ServerService) ListUserConsents(ctx context.Context, userID uint) ([]UserConsentView, error) {
	approvals, err := s.approvals.ListByUserContext(ctx, userID)
	if err != nil {
		return nil, err
	}
	if len(approvals) == 0 {
		return []UserConsentView{}, nil
	}
	clientIDs := make([]string, 0, len(approvals))
	for _, a := range approvals {
		clientIDs = append(clientIDs, a.ClientID)
	}
	lastUsedMap, _ := s.tokens.LatestAccessCreatedByUserClientsContext(ctx, userID, clientIDs)

	out := make([]UserConsentView, 0, len(approvals))
	for _, a := range approvals {
		name := a.ClientID
		logo := ""
		desc := ""
		if client, cErr := s.clients.GetByClientIDContext(ctx, a.ClientID); cErr == nil && client != nil {
			name = client.Name
			logo = client.Logo
			desc = client.Description
		}
		var lastUsed *time.Time
		if ts, ok := lastUsedMap[a.ClientID]; ok && !ts.IsZero() {
			t := ts
			lastUsed = &t
		}
		out = append(out, UserConsentView{
			ClientID:    a.ClientID,
			ClientName:  name,
			Logo:        logo,
			Description: desc,
			Scopes:      a.Scopes,
			GrantedAt:   a.CreatedAt,
			UpdatedAt:   a.UpdatedAt,
			ExpiresAt:   a.ExpiresAt,
			LastUsedAt:  lastUsed,
		})
	}
	return out, nil
}

// RevokeUserConsent removes the user's consent for clientID and immediately revokes
// every active OAuth2 access and refresh token issued to that client for the user.
func (s *OAuth2ServerService) RevokeUserConsent(ctx context.Context, userID uint, clientID string) (bool, error) {
	clientID = strings.TrimSpace(clientID)
	if clientID == "" || userID == 0 {
		return false, nil
	}
	rows, err := s.approvals.DeleteByUserClientContext(ctx, userID, clientID)
	if err != nil {
		return false, err
	}
	uid := userID
	if err := s.tokens.RevokeAllByClientUserContext(ctx, clientID, &uid); err != nil {
		return rows > 0, err
	}
	return rows > 0, nil
}
