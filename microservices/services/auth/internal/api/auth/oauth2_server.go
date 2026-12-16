package auth

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/auth/internal/middleware"
	localmodel "github.com/go-admin-kit/services/auth/internal/model"
	authsvc "github.com/go-admin-kit/services/auth/internal/service/auth"
	systemsvc "github.com/go-admin-kit/services/auth/internal/service/system"
	"github.com/go-admin-kit/services/shared/pkg/consoleauth"
	"github.com/go-admin-kit/services/shared/pkg/response"
)

// OAuth2ServerAPI hosts the RFC 6749 protocol endpoints. token/introspect/
// revoke/userinfo return the BARE RFC JSON shape (third-party consumers);
// authorize returns the repo's wrapped envelope (consumed by our own frontend).
type OAuth2ServerAPI struct {
	server       *authsvc.OAuth2ServerService
	auditService *systemsvc.AuditLogService
}

func NewOAuth2ServerAPI(server *authsvc.OAuth2ServerService) *OAuth2ServerAPI {
	return &OAuth2ServerAPI{server: server}
}

// WithAuditService attaches an audit log service for OIDC key rotation events.
func (a *OAuth2ServerAPI) WithAuditService(audit systemsvc.AuditLogService) *OAuth2ServerAPI {
	if a != nil {
		a.auditService = &audit
	}
	return a
}

// rfcError writes an RFC 6749 §5.2 error body with the mapped HTTP status.
func rfcError(c *gin.Context, err *authsvc.OAuth2Error) {
	if err.Status == 401 {
		c.Header("WWW-Authenticate", `Basic realm="oauth2"`)
	}
	if err.RetryAfter > 0 {
		c.Header("Retry-After", strconv.FormatInt(int64(err.RetryAfter.Seconds()), 10))
	}
	c.JSON(err.Status, gin.H{"error": err.Code, "error_description": err.Description})
}

func currentActor(c *gin.Context) (userID uint, username string, tenantID uint, ok bool) {
	uidVal, exists := c.Get("user_id")
	if !exists {
		return 0, "", 0, false
	}
	uid, _ := uidVal.(uint)
	uname, _ := c.Get("username")
	tid, _ := c.Get("tenant_id")
	username, _ = uname.(string)
	tenantID, _ = tid.(uint)
	if tenantID == 0 {
		tenantID = 1
	}
	return uid, username, tenantID, uid != 0
}

func withActorContext(c *gin.Context, tenantID uint) context.Context {
	ctx := c.Request.Context()
	if tenantID > 0 {
		ctx = context.WithValue(ctx, middleware.TenantIDContextKey, tenantID)
	}
	if v, ok := c.Get("platform_admin"); ok {
		if isAdmin, ok := v.(bool); ok {
			ctx = context.WithValue(ctx, middleware.PlatformAdminContextKey, isAdmin)
		}
	}
	return ctx
}

func respondOAuth2WrappedError(c *gin.Context, oerr *authsvc.OAuth2Error) {
	switch oerr.Status {
	case http.StatusNotFound:
		response.NotFound(c, oerr.Description)
	case http.StatusForbidden:
		response.Forbidden(c, oerr.Description)
	default:
		response.BadRequest(c, oerr.Description)
	}
}

// GetAuthorize validates the request and returns the consent view (wrapped).
// Requires an authenticated console session (AuthMiddleware).
func (a *OAuth2ServerAPI) GetAuthorize(c *gin.Context) {
	userID, _, tenantID, ok := currentActor(c)
	if !ok {
		response.Unauthorized(c, "login required")
		return
	}
	req := authsvc.AuthorizeRequest{
		ClientID:            c.Query("client_id"),
		RedirectURI:         c.Query("redirect_uri"),
		ResponseType:        c.Query("response_type"),
		Scope:               c.Query("scope"),
		State:               c.Query("state"),
		CodeChallenge:       c.Query("code_challenge"),
		CodeChallengeMethod: c.Query("code_challenge_method"),
		Nonce:               c.Query("nonce"),
	}
	view, oerr := a.server.ValidateAuthorizeRequest(withActorContext(c, tenantID), req, userID)
	if oerr != nil {
		respondOAuth2WrappedError(c, oerr)
		return
	}
	response.Success(c, view)
}

// PostAuthorize records consent and returns the redirect URL (wrapped). The
// frontend performs the actual browser navigation.
func (a *OAuth2ServerAPI) PostAuthorize(c *gin.Context) {
	userID, username, tenantID, ok := currentActor(c)
	if !ok {
		response.Unauthorized(c, "login required")
		return
	}
	var body struct {
		ClientID            string `json:"client_id"`
		RedirectURI         string `json:"redirect_uri"`
		ResponseType        string `json:"response_type"`
		Scope               string `json:"scope"`
		State               string `json:"state"`
		CodeChallenge       string `json:"code_challenge"`
		CodeChallengeMethod string `json:"code_challenge_method"`
		Nonce               string `json:"nonce"`
		Approved            bool   `json:"approved"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, "invalid request body")
		return
	}
	req := authsvc.AuthorizeRequest{
		ClientID:            body.ClientID,
		RedirectURI:         body.RedirectURI,
		ResponseType:        body.ResponseType,
		Scope:               body.Scope,
		State:               body.State,
		CodeChallenge:       body.CodeChallenge,
		CodeChallengeMethod: body.CodeChallengeMethod,
		Nonce:               body.Nonce,
	}
	ctx := withActorContext(c, tenantID)
	if !body.Approved {
		// User denied: hand back the standard access_denied redirect.
		denyURL, oerr := a.server.DenyRedirect(ctx, req)
		if oerr != nil {
			respondOAuth2WrappedError(c, oerr)
			return
		}
		response.Success(c, gin.H{"redirect_url": denyURL})
		return
	}
	redirect, oerr := a.server.Approve(ctx, userID, username, tenantID, req)
	if oerr != nil {
		respondOAuth2WrappedError(c, oerr)
		return
	}
	response.Success(c, gin.H{"redirect_url": redirect})
}

// clientCredentialsFromRequest extracts client_id/secret from HTTP Basic auth
// (preferred) or falling back to form fields.
func clientCredentialsFromRequest(c *gin.Context) (clientID, secret string) {
	if id, pw, ok := c.Request.BasicAuth(); ok {
		return id, pw
	}
	return c.PostForm("client_id"), c.PostForm("client_secret")
}

// PostToken is the RFC 6749 token endpoint (bare RFC responses).
func (a *OAuth2ServerAPI) PostToken(c *gin.Context) {
	grantType := c.PostForm("grant_type")
	clientID, secret := clientCredentialsFromRequest(c)
	ctx := c.Request.Context()

	client, oerr := a.server.AuthenticateClientContext(ctx, clientID, secret)
	if oerr != nil {
		rfcError(c, oerr)
		return
	}
	// per-client 配额只能在认证之后判——见 service 层 oauth2_ratelimit.go 的说明。
	if rerr := a.server.CheckTokenRate(ctx, client); rerr != nil {
		rfcError(c, rerr)
		return
	}

	var (
		token *authsvc.TokenResponse
		terr  *authsvc.OAuth2Error
	)
	switch grantType {
	case "authorization_code":
		token, terr = a.server.ExchangeAuthorizationCode(ctx, client,
			c.PostForm("code"), c.PostForm("redirect_uri"), c.PostForm("code_verifier"))
	case "refresh_token":
		token, terr = a.server.ExchangeRefreshToken(ctx, client, c.PostForm("refresh_token"))
	case "client_credentials":
		token, terr = a.server.ClientCredentials(ctx, client, c.PostForm("scope"))
	case localmodel.GrantDeviceCode:
		token, terr = a.server.ExchangeDeviceCode(ctx, client, c.PostForm("device_code"))
	default:
		rfcError(c, &authsvc.OAuth2Error{Code: "unsupported_grant_type", Description: "unsupported grant_type", Status: http.StatusBadRequest})
		return
	}
	if terr != nil {
		rfcError(c, terr)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.JSON(http.StatusOK, token)
}

// PostIntrospect implements RFC 7662 (bare RFC response).
func (a *OAuth2ServerAPI) PostIntrospect(c *gin.Context) {
	clientID, secret := clientCredentialsFromRequest(c)
	ctx := c.Request.Context()
	client, oerr := a.server.AuthenticateClientContext(ctx, clientID, secret)
	if oerr != nil {
		rfcError(c, oerr)
		return
	}
	if rerr := a.server.CheckTokenRate(ctx, client); rerr != nil {
		rfcError(c, rerr)
		return
	}
	token := c.PostForm("token")
	if token == "" {
		c.JSON(http.StatusOK, gin.H{"active": false})
		return
	}
	c.JSON(http.StatusOK, a.server.Introspect(ctx, client, token))
}

// PostRevoke implements RFC 7009 (always 200).
func (a *OAuth2ServerAPI) PostRevoke(c *gin.Context) {
	clientID, secret := clientCredentialsFromRequest(c)
	ctx := c.Request.Context()
	client, oerr := a.server.AuthenticateClientContext(ctx, clientID, secret)
	if oerr != nil {
		rfcError(c, oerr)
		return
	}
	if token := c.PostForm("token"); token != "" {
		a.server.Revoke(ctx, client, token, c.PostForm("token_type_hint"))
	}
	c.Status(http.StatusOK)
}

// GetUserInfo returns profile claims for the bearer access token (bare response).
func (a *OAuth2ServerAPI) GetUserInfo(c *gin.Context) {
	raw, _ := c.Get(middleware.OAuth2BearerContextKey)
	rawToken, _ := raw.(string)
	if rawToken == "" {
		c.Header("WWW-Authenticate", `Bearer realm="oauth2"`)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid_token", "error_description": "missing bearer token"})
		return
	}
	claims, oerr := a.server.UserInfo(c.Request.Context(), rawToken)
	if oerr != nil {
		c.Header("WWW-Authenticate", `Bearer realm="oauth2"`)
		c.JSON(oerr.Status, gin.H{"error": oerr.Code, "error_description": oerr.Description})
		return
	}
	c.JSON(http.StatusOK, claims)
}

// GetOpenIDConfiguration serves the OIDC discovery document (bare JSON, public).
func (a *OAuth2ServerAPI) GetOpenIDConfiguration(c *gin.Context) {
	oidc := a.server.OIDC()
	if oidc == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "oidc_not_configured"})
		return
	}
	c.JSON(http.StatusOK, oidc.Discovery())
}

// GetJWKS serves the public JSON Web Key Set for id_token verification (bare JSON, public).
func (a *OAuth2ServerAPI) GetJWKS(c *gin.Context) {
	oidc := a.server.OIDC()
	if oidc == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "oidc_not_configured"})
		return
	}
	jwks, err := oidc.JWKS(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "server_error"})
		return
	}
	c.JSON(http.StatusOK, jwks)
}

// RotateJWKS rotates the OIDC RSA signing key while retaining previous keys in JWKS for graceful transition.
func (a *OAuth2ServerAPI) RotateJWKS(c *gin.Context) {
	oidc := a.server.OIDC()
	if oidc == nil {
		response.BadRequest(c, "oidc is not configured")
		return
	}
	res, err := oidc.RotateKeyContext(c.Request.Context())
	if err != nil {
		response.InternalServerError(c, "failed to rotate OIDC signing key")
		return
	}
	if a.auditService != nil && res != nil {
		_ = a.auditService.Record(c, systemsvc.AuditRecordRequest{
			Action:     "oauth2_jwks.rotate",
			TargetType: "oidc_signing_key",
			TargetID:   res.ActiveKID,
			After: map[string]any{
				"active_kid":  res.ActiveKID,
				"active_kids": res.ActiveKids,
				"rotated_at":  res.RotatedAt,
			},
			Summary: "Rotated OIDC RSA signing key to " + res.ActiveKID,
		})
	}
	response.SuccessWithMessage(c, "OIDC signing key rotated", res)
}

// EndSession implements OIDC RP-Initiated Logout (GET/POST /api/v1/oauth2/logout).
func (a *OAuth2ServerAPI) EndSession(c *gin.Context) {
	idTokenHint := c.Query("id_token_hint")
	postLogoutURI := c.Query("post_logout_redirect_uri")
	state := c.Query("state")
	clientID := c.Query("client_id")
	if c.Request.Method == http.MethodPost {
		if idTokenHint == "" {
			idTokenHint = c.PostForm("id_token_hint")
		}
		if postLogoutURI == "" {
			postLogoutURI = c.PostForm("post_logout_redirect_uri")
		}
		if state == "" {
			state = c.PostForm("state")
		}
		if clientID == "" {
			clientID = c.PostForm("client_id")
		}
	}

	sessionToken, tokenSource := consoleauth.TokenFromGinContextWithSource(c)
	res, oerr := a.server.EndSessionContext(c.Request.Context(), authsvc.EndSessionRequest{
		IDTokenHint:           idTokenHint,
		PostLogoutRedirectURI: postLogoutURI,
		State:                 state,
		ClientID:              clientID,
		SessionAccessToken:    sessionToken,
		SessionFromCookie:     tokenSource == consoleauth.TokenSourceCookie,
		HTTPMethod:            c.Request.Method,
	})
	if oerr != nil {
		rfcError(c, oerr)
		return
	}

	// Clear console session cookie only when an authenticated session was actually revoked.
	if res.SessionRevoked {
		clearConsoleSessionCookie(c)
	}

	if a.auditService != nil && res != nil {
		targetID := res.ClientID
		if targetID == "" && res.UserID > 0 {
			targetID = strconv.FormatUint(uint64(res.UserID), 10)
		}
		_ = a.auditService.Record(c, systemsvc.AuditRecordRequest{
			Action:     "oidc.end_session",
			TargetType: "oauth2_session",
			TargetID:   targetID,
			After: map[string]any{
				"user_id":   res.UserID,
				"client_id": res.ClientID,
				"redirect":  res.RedirectURL != "",
			},
			Summary: "OIDC end_session logout",
		})
	}

	if res.RedirectURL != "" {
		c.Redirect(http.StatusFound, res.RedirectURL)
		return
	}
	c.JSON(http.StatusOK, gin.H{"logged_out": true})
}

// PostDeviceAuthorization implements RFC 8628 POST /api/v1/oauth2/device_authorization (bare RFC response).
func (a *OAuth2ServerAPI) PostDeviceAuthorization(c *gin.Context) {
	clientID, secret := clientCredentialsFromRequest(c)
	ctx := c.Request.Context()
	client, oerr := a.server.AuthenticateClientContext(ctx, clientID, secret)
	if oerr != nil {
		rfcError(c, oerr)
		return
	}
	if rerr := a.server.CheckTokenRate(ctx, client); rerr != nil {
		rfcError(c, rerr)
		return
	}
	resp, oerr := a.server.StartDeviceAuthorization(ctx, client, c.PostForm("scope"), ssoPublicBaseURL(c))
	if oerr != nil {
		rfcError(c, oerr)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.JSON(http.StatusOK, resp)
}

// GetDeviceCode inspects a pending user_code for an authenticated user (GET /api/v1/oauth2/device).
func (a *OAuth2ServerAPI) GetDeviceCode(c *gin.Context) {
	_, _, tenantID, ok := currentActor(c)
	if !ok {
		response.Unauthorized(c, "login required")
		return
	}
	view, oerr := a.server.InspectDeviceCode(withActorContext(c, tenantID), c.Query("user_code"))
	if oerr != nil {
		respondOAuth2WrappedError(c, oerr)
		return
	}
	response.Success(c, view)
}

// PostDeviceDecision approves or denies a pending device authorization (POST /api/v1/oauth2/device/decision).
func (a *OAuth2ServerAPI) PostDeviceDecision(c *gin.Context) {
	userID, _, tenantID, ok := currentActor(c)
	if !ok {
		response.Unauthorized(c, "login required")
		return
	}
	var body struct {
		UserCode string `json:"user_code" binding:"required"`
		Decision string `json:"decision" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, "user_code and decision are required")
		return
	}
	clientID, oerr := a.server.DecideDeviceCode(withActorContext(c, tenantID), userID, tenantID, body.UserCode, body.Decision)
	if oerr != nil {
		respondOAuth2WrappedError(c, oerr)
		return
	}
	if a.auditService != nil {
		_ = a.auditService.Record(c, systemsvc.AuditRecordRequest{
			Action:     "oauth2_device." + strings.ToLower(strings.TrimSpace(body.Decision)),
			TargetType: "oauth2_client",
			TargetID:   clientID,
			After: map[string]any{
				"decision": strings.ToLower(strings.TrimSpace(body.Decision)),
				"user_id":  userID,
			},
			Summary: "Device authorization " + strings.ToLower(strings.TrimSpace(body.Decision)) + " for " + clientID,
		})
	}
	response.SuccessWithMessage(c, "device authorization decision recorded", gin.H{
		"client_id": clientID,
		"decision":  strings.ToLower(strings.TrimSpace(body.Decision)),
	})
}

// ListUserConsents lists the current user's authorized third-party OAuth2 apps (GET /api/v1/auth/oauth2/consents).
func (a *OAuth2ServerAPI) ListUserConsents(c *gin.Context) {
	userID, _, _, ok := currentActor(c)
	if !ok {
		response.Unauthorized(c, "login required")
		return
	}
	list, err := a.server.ListUserConsents(c.Request.Context(), userID)
	if err != nil {
		response.InternalServerError(c, "failed to load authorized applications")
		return
	}
	response.Success(c, gin.H{"list": list})
}

// RevokeUserConsent revokes a user's consent and all active tokens for that client (DELETE /api/v1/auth/oauth2/consents/:client_id).
func (a *OAuth2ServerAPI) RevokeUserConsent(c *gin.Context) {
	userID, _, _, ok := currentActor(c)
	if !ok {
		response.Unauthorized(c, "login required")
		return
	}
	clientID := strings.TrimSpace(c.Param("client_id"))
	if clientID == "" {
		response.BadRequest(c, "client_id is required")
		return
	}
	revoked, err := a.server.RevokeUserConsent(c.Request.Context(), userID, clientID)
	if err != nil {
		response.InternalServerError(c, "failed to revoke application authorization")
		return
	}
	if !revoked {
		response.NotFound(c, "authorized application not found")
		return
	}
	if a.auditService != nil {
		_ = a.auditService.Record(c, systemsvc.AuditRecordRequest{
			Action:     "oauth2_consent.revoke",
			TargetType: "oauth2_client",
			TargetID:   clientID,
			After: map[string]any{
				"user_id":   userID,
				"client_id": clientID,
			},
			Summary: "Revoked OAuth2 authorization for " + clientID,
		})
	}
	response.SuccessWithMessage(c, "application authorization revoked", nil)
}
