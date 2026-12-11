package auth

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/auth/internal/events"
	authsvc "github.com/go-admin-kit/services/auth/internal/service/auth"
	systemsvc "github.com/go-admin-kit/services/auth/internal/service/system"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	"github.com/go-admin-kit/services/shared/pkg/response"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
)

// SSOAPI exposes tenant external OIDC/OAuth2 IdP management and login endpoints.
type SSOAPI struct {
	ssoService        *authsvc.SSOService
	userService       authsvc.UserService
	onlineUserService onlineUserRecorder
	auditService      systemsvc.AuditLogService
	stepUpService     *authsvc.StepUpService
	webauthnService   *authsvc.WebAuthnService
}

func (a *SSOAPI) WithStepUpService(svc *authsvc.StepUpService) *SSOAPI {
	if a != nil {
		a.stepUpService = svc
	}
	return a
}

func (a *SSOAPI) WithWebAuthnService(svc *authsvc.WebAuthnService) *SSOAPI {
	if a != nil {
		a.webauthnService = svc
	}
	return a
}

func NewSSOAPI(
	sso *authsvc.SSOService,
	users authsvc.UserService,
	online onlineUserRecorder,
	audit systemsvc.AuditLogService,
) *SSOAPI {
	return &SSOAPI{
		ssoService:        sso,
		userService:       users,
		onlineUserService: online,
		auditService:      audit,
	}
}

func (a *SSOAPI) audit(c *gin.Context, action, targetID, summary string, after map[string]any) {
	_ = a.auditService.Record(c, systemsvc.AuditRecordRequest{
		Action:     action,
		TargetType: "sso_provider",
		TargetID:   targetID,
		After:      after,
		Summary:    summary,
	})
}

func (a *SSOAPI) writeSSOError(c *gin.Context, err error) {
	var valErr authsvc.SSOValidationError
	switch {
	case errors.Is(err, authsvc.ErrSSOProviderNotFound):
		response.NotFound(c, "SSO identity provider not found")
	case errors.Is(err, authsvc.ErrSSOProviderDisabled):
		response.Forbidden(c, "SSO identity provider is disabled")
	case errors.Is(err, authsvc.ErrSSOProviderDuplicate):
		response.BadRequest(c, "SSO provider slug already exists in this tenant")
	case errors.Is(err, authsvc.ErrSSOStateInvalid):
		response.BadRequest(c, "SSO state is invalid or expired")
	case errors.Is(err, authsvc.ErrSSOJITDisabled):
		response.Forbidden(c, "user does not exist and automatic provisioning is disabled")
	case errors.Is(err, authsvc.ErrSSOUnsafeURL):
		response.BadRequest(c, "URL blocked by SSRF security policy")
	case errors.Is(err, authsvc.ErrUserDisabled):
		response.Forbidden(c, "user account is disabled")
	case errors.Is(err, authsvc.ErrTenantDisabled):
		response.Forbidden(c, "tenant is disabled")
	case errors.Is(err, authsvc.ErrSSOTokenExchange), errors.Is(err, authsvc.ErrSSOIdentityInvalid):
		response.BadRequest(c, err.Error())
	case errors.As(err, &valErr):
		response.BadRequest(c, valErr.Message)
	default:
		response.InternalServerError(c, "SSO operation failed")
	}
}

// ---------- Public Login Endpoints ----------

// ListPublicProviders GET /api/v1/auth/sso/providers
func (a *SSOAPI) ListPublicProviders(c *gin.Context) {
	var tenantID uint
	if raw := strings.TrimSpace(c.Query("tenant_id")); raw != "" {
		if parsed, err := strconv.ParseUint(raw, 10, 64); err == nil {
			tenantID = uint(parsed)
		}
	}
	tenantCode := strings.TrimSpace(c.Query("tenant_code"))
	if tenantCode == "" && tenantID == 0 {
		tenantCode = tenantCodeFromHost(c.Request.Host)
	}
	list, err := a.ssoService.ListPublicProvidersContext(c.Request.Context(), tenantID, tenantCode)
	if err != nil {
		a.writeSSOError(c, err)
		return
	}
	response.Success(c, gin.H{"list": list})
}

// Authorize GET /api/v1/auth/sso/:slug/authorize
func (a *SSOAPI) Authorize(c *gin.Context) {
	stashOAuthDeviceID(c)
	slug := c.Param("slug")
	var tenantID uint
	if raw := strings.TrimSpace(c.Query("tenant_id")); raw != "" {
		if parsed, err := strconv.ParseUint(raw, 10, 64); err == nil {
			tenantID = uint(parsed)
		}
	}
	tenantCode := strings.TrimSpace(c.Query("tenant_code"))
	if tenantCode == "" && tenantID == 0 {
		tenantCode = tenantCodeFromHost(c.Request.Host)
	}

	callbackURL, err := resolveSSOCallbackURL(c, slug, c.Query("redirect_uri"))
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}

	res, err := a.ssoService.BuildAuthorizeURLContext(c.Request.Context(), tenantID, tenantCode, slug, callbackURL)
	if err != nil {
		a.writeSSOError(c, err)
		return
	}

	if strings.EqualFold(c.Query("mode"), "json") || strings.Contains(c.GetHeader("Accept"), "application/json") {
		response.Success(c, res)
		return
	}
	c.Redirect(http.StatusFound, res.AuthorizeURL)
}

// Callback GET /api/v1/auth/sso/:slug/callback
func (a *SSOAPI) Callback(c *gin.Context) {
	slug := c.Param("slug")
	code := c.Query("code")
	state := c.Query("state")
	if errParam := strings.TrimSpace(c.Query("error")); errParam != "" {
		desc := strings.TrimSpace(c.Query("error_description"))
		if desc == "" {
			desc = errParam
		}
		response.BadRequest(c, "identity provider denied authorization: "+desc)
		return
	}

	res, err := a.ssoService.HandleCallbackContext(c.Request.Context(), slug, code, state)
	if err != nil {
		publishLoginFailed(c, "sso:"+slug, err.Error(), 1)
		a.writeSSOError(c, err)
		return
	}

	if res.RequiresTOTP {
		response.SuccessWithMessage(c, "totp verification required", LoginResponseData{
			RequiresTOTP:    true,
			TOTPChallengeID: res.TOTPChallengeID,
			HasPasskey:      a.webauthnService != nil && a.webauthnService.HasPasskeysContext(c.Request.Context(), res.User.ID),
		})
		return
	}

	// Record online session in Redis (parity with password login).
	if a.onlineUserService != nil {
		if claims, parseErr := jwt.ParseTokenContext(c.Request.Context(), res.AccessToken); parseErr == nil && claims.ExpiresAt != nil && claims.ID != "" {
			browser, osName := systemsvc.ParseUserAgent(c.GetHeader("User-Agent"))
			ttl := time.Until(claims.ExpiresAt.Time)
			if ttl <= 0 {
				ttl = time.Hour
			}
			_ = a.onlineUserService.SetOnlineUserContext(c.Request.Context(), systemsvc.OnlineUser{
				TenantID:             jwt.NormalizeTenantID(res.User.TenantID),
				UserID:               res.User.ID,
				Username:             res.User.Username,
				Nickname:             res.User.Nickname,
				IP:                   c.ClientIP(),
				Browser:              browser,
				OS:                   osName,
				LoginTime:            time.Now(),
				TokenID:              claims.ID,
				FamilyID:             claims.FamilyID,
				AccessTokenExpiresAt: claims.ExpiresAt.Time,
			}, ttl)
		}
	}

	publishLoginSuccess(c, res.User.ID, res.User.Username, events.LoginTypeSSO+":"+res.ProviderSlug, res.User.TenantID, oauthDeviceIDFromRequest(c))
	a.audit(c, "sso.login", res.ProviderSlug, "SSO login via "+res.ProviderSlug, map[string]any{
		"user_id":       res.User.ID,
		"username":      res.User.Username,
		"provider_type": res.ProviderType,
		"jit_created":   res.JITCreated,
	})

	permissions := a.userService.GetUserPermissions(&res.User)
	loginResp := LoginResponseData{
		User:         ConvertUserToResponse(&res.User, permissions),
		AccessToken:  res.AccessToken,
		RefreshToken: res.RefreshToken,
	}
	targetUserID := res.User.ID
	response.SuccessWithMessageMasked(c, "login success", loginResp, sharedapi.ShouldMask(res.User.ID, &targetUserID, nil))
}

func resolveSSOCallbackURL(c *gin.Context, slug, customRedirect string) (string, error) {
	customRedirect = strings.TrimSpace(customRedirect)
	if customRedirect != "" {
		u, err := url.Parse(customRedirect)
		if err != nil || !u.IsAbs() || (u.Scheme != "http" && u.Scheme != "https") {
			return "", errors.New("invalid redirect_uri")
		}
		if !isAllowedSSOCallbackOrigin(c, u) {
			return "", errors.New("redirect_uri origin is not allowed")
		}
		return customRedirect, nil
	}
	base := ssoPublicBaseURL(c)
	return base + "/api/v1/auth/sso/" + url.PathEscape(slug) + "/callback", nil
}

func isAllowedSSOCallbackOrigin(c *gin.Context, u *url.URL) bool {
	if !strings.HasPrefix(u.Path, "/oauth/sso/callback") && !strings.HasPrefix(u.Path, "/api/v1/auth/sso/") {
		return false
	}
	reqHost := strings.ToLower(strings.TrimSpace(c.Request.Host))
	if reqHost != "" && strings.EqualFold(u.Host, reqHost) {
		return true
	}
	for _, key := range []string{"FRONTEND_BASE_URL", "APP_BASE_URL", "PUBLIC_BASE_URL"} {
		if envBase := strings.TrimSpace(os.Getenv(key)); envBase != "" {
			if parsed, err := url.Parse(envBase); err == nil && strings.EqualFold(parsed.Host, u.Host) {
				return true
			}
		}
	}
	return false
}

func ssoPublicBaseURL(c *gin.Context) string {
	for _, key := range []string{"PUBLIC_BASE_URL", "APP_BASE_URL", "FRONTEND_BASE_URL"} {
		if base := strings.TrimRight(strings.TrimSpace(os.Getenv(key)), "/"); base != "" {
			return base
		}
	}
	scheme := "http"
	if c.Request.TLS != nil || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := strings.TrimSpace(c.Request.Host)
	if host == "" {
		host = "localhost:8000"
	}
	return scheme + "://" + host
}

// ---------- Admin CRUD Endpoints ----------

// ListPresets GET /api/v1/auth/sso/admin/presets
func (a *SSOAPI) ListPresets(c *gin.Context) {
	response.Success(c, gin.H{"list": authsvc.SSOProviderPresets()})
}

// ListAdminProviders GET /api/v1/auth/sso/admin/providers
func (a *SSOAPI) ListAdminProviders(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	list, total, err := a.ssoService.ListAdminContext(c.Request.Context(), c.Query("keyword"), page, pageSize)
	if err != nil {
		response.InternalServerError(c, "failed to list SSO providers")
		return
	}
	response.PageSuccess(c, list, total, page, pageSize)
}

// GetAdminProvider GET /api/v1/auth/sso/admin/providers/:id
func (a *SSOAPI) GetAdminProvider(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "invalid provider id")
		return
	}
	view, err := a.ssoService.GetAdminContext(c.Request.Context(), uint(id))
	if err != nil {
		a.writeSSOError(c, err)
		return
	}
	response.Success(c, view)
}

// CreateAdminProvider POST /api/v1/auth/sso/admin/providers
func (a *SSOAPI) CreateAdminProvider(c *gin.Context) {
	if !requireStepUpToken(c, a.stepUpService, &a.auditService, authsvc.StepUpScopeSSOProviderManage) {
		return
	}
	var body authsvc.SSOProviderMutation
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, "invalid request body")
		return
	}
	_, _, tenantID, ok := currentActor(c)
	if !ok {
		response.Unauthorized(c, "login required")
		return
	}
	view, err := a.ssoService.CreateContext(c.Request.Context(), tenantID, body)
	if err != nil {
		a.writeSSOError(c, err)
		return
	}
	a.audit(c, "sso_provider.create", view.Slug, "Created SSO identity provider "+view.Name, map[string]any{
		"slug":          view.Slug,
		"name":          view.Name,
		"provider_type": view.ProviderType,
		"enabled":       view.Enabled,
		"jit_enabled":   view.JITEnabled,
	})
	response.SuccessWithMessage(c, "SSO provider created", view)
}

// UpdateAdminProvider PUT /api/v1/auth/sso/admin/providers/:id
func (a *SSOAPI) UpdateAdminProvider(c *gin.Context) {
	if !requireStepUpToken(c, a.stepUpService, &a.auditService, authsvc.StepUpScopeSSOProviderManage) {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "invalid provider id")
		return
	}
	var body authsvc.SSOProviderMutation
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, "invalid request body")
		return
	}
	view, err := a.ssoService.UpdateContext(c.Request.Context(), uint(id), body)
	if err != nil {
		a.writeSSOError(c, err)
		return
	}
	a.audit(c, "sso_provider.update", view.Slug, "Updated SSO identity provider "+view.Name, map[string]any{
		"slug":          view.Slug,
		"name":          view.Name,
		"provider_type": view.ProviderType,
		"enabled":       view.Enabled,
		"jit_enabled":   view.JITEnabled,
	})
	response.SuccessWithMessage(c, "SSO provider updated", view)
}

// DeleteAdminProvider DELETE /api/v1/auth/sso/admin/providers/:id
func (a *SSOAPI) DeleteAdminProvider(c *gin.Context) {
	if !requireStepUpToken(c, a.stepUpService, &a.auditService, authsvc.StepUpScopeSSOProviderManage) {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "invalid provider id")
		return
	}
	existing, _ := a.ssoService.GetAdminContext(c.Request.Context(), uint(id))
	if err := a.ssoService.DeleteContext(c.Request.Context(), uint(id)); err != nil {
		a.writeSSOError(c, err)
		return
	}
	targetID := strconv.FormatUint(id, 10)
	if existing != nil {
		targetID = existing.Slug
	}
	a.audit(c, "sso_provider.delete", targetID, "Deleted SSO identity provider "+targetID, nil)
	response.SuccessWithMessage(c, "SSO provider deleted", nil)
}

// DiscoverOIDC POST /api/v1/auth/sso/admin/providers/discover
func (a *SSOAPI) DiscoverOIDC(c *gin.Context) {
	var body struct {
		IssuerURL string `json:"issuer_url" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, "issuer_url is required")
		return
	}
	res, err := a.ssoService.DiscoverOIDCContext(c.Request.Context(), body.IssuerURL)
	if err != nil {
		a.writeSSOError(c, err)
		return
	}
	response.Success(c, res)
}
