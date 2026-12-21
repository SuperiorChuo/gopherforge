// Package verify implements the Traefik forwardAuth endpoint. Traefik calls
// GET /internal/verify for gateway-routed requests and copies the returned
// X-Auth-* headers upstream.
package verify

import (
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/auth/internal/middleware"
	authsvc "github.com/go-admin-kit/services/auth/internal/service/auth"
	"github.com/go-admin-kit/services/shared/pkg/cache"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"github.com/go-admin-kit/services/shared/pkg/consoleauth"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	"github.com/go-admin-kit/services/shared/pkg/response"
)

// Response headers copied upstream by Traefik on successful verification.
const (
	HeaderUserID        = gatewayauth.HeaderUserID
	HeaderUsername      = gatewayauth.HeaderUsername
	HeaderTenantID      = gatewayauth.HeaderTenantID
	HeaderPlatformAdmin = gatewayauth.HeaderPlatformAdmin
	HeaderPermissions   = gatewayauth.HeaderPermissions
	HeaderTokenType     = gatewayauth.HeaderTokenType
)

const maxPermissionsHeaderBytes = 16 * 1024

// Handler verifies bearer tokens and console session cookies with the exact
// semantics of middleware.AuthMiddleware, except that a request carrying no
// credentials at all passes through anonymously (the monolith still enforces
// authentication on its protected routes).
type Handler struct {
	consoleSessions middleware.ConsoleSessionValidator
	users           middleware.AuthUserStore
	permissions     middleware.AuthPermissionStore
	pat             *authsvc.PATService
}

// NewHandler creates a forwardAuth verification handler.
func NewHandler(consoleSessions middleware.ConsoleSessionValidator, users middleware.AuthUserStore, permissions middleware.AuthPermissionStore) *Handler {
	return &Handler{consoleSessions: consoleSessions, users: users, permissions: permissions}
}

// WithPATService attaches Personal Access Token verification support.
func (h *Handler) WithPATService(pat *authsvc.PATService) *Handler {
	if h != nil {
		h.pat = pat
	}
	return h
}

// Verify handles GET /internal/verify.
func (h *Handler) Verify(c *gin.Context) {
	authHeader := c.GetHeader("Authorization")
	tokenString, tokenSource := consoleauth.TokenFromGinContextWithSource(c)

	// Anonymous pass-through: no bearer token and no console session cookie.
	if authHeader == "" && tokenString == "" {
		c.Status(http.StatusOK)
		return
	}

	parts := strings.SplitN(authHeader, " ", 2)
	if authHeader != "" && (len(parts) != 2 || parts[0] != "Bearer") {
		response.UnauthorizedWithCode(c, response.ErrorCodeAuthHeaderInvalid, "Authorization header format must be Bearer {token}")
		return
	}

	if authsvc.IsPersonalAccessToken(tokenString) {
		patRes, err := h.authenticatePAT(c, tokenString)
		if err != nil {
			response.UnauthorizedWithCode(c, classifyPATError(err), err.Error())
			return
		}
		if isPATRestrictedRequest(c.GetHeader("X-Forwarded-Method"), c.GetHeader("X-Forwarded-Uri")) {
			response.Forbidden(c, "personal access tokens are not permitted on account security endpoints")
			return
		}
		c.Header(HeaderUserID, strconv.FormatUint(uint64(patRes.UserID), 10))
		c.Header(HeaderUsername, patRes.Username)
		c.Header(HeaderTenantID, strconv.FormatUint(uint64(patRes.TenantID), 10))
		if patRes.PlatformAdmin && authsvc.HasWildcardPATScope(patRes.Scopes) {
			c.Header(HeaderPlatformAdmin, "1")
		} else {
			c.Header(HeaderPlatformAdmin, "0")
		}
		c.Header(HeaderTokenType, gatewayauth.TokenTypePAT)
		permissionsHeader, err := h.resolvePermissionsHeader(c, patRes.UserID)
		if err != nil {
			response.Error(c, http.StatusServiceUnavailable, "failed to resolve user permissions")
			return
		}
		permissionsHeader = authsvc.RestrictPermissionsHeader(permissionsHeader, patRes.Scopes)
		if permissionsHeader != "" {
			c.Header(HeaderPermissions, permissionsHeader)
		}
		c.Status(http.StatusOK)
		return
	}

	claims, err := jwt.ParseTokenContext(c.Request.Context(), tokenString)
	if err != nil {
		var message string
		errorCode := response.ErrorCodeAuthTokenInvalid
		switch err {
		case jwt.ErrExpiredToken:
			message = "Token has expired"
			errorCode = response.ErrorCodeAuthTokenExpired
		case jwt.ErrInvalidToken:
			message = "Invalid token"
		case jwt.ErrRevokedToken:
			message = "Token has been revoked"
			errorCode = response.ErrorCodeAuthTokenRevoked
		default:
			message = "Unauthorized"
		}
		response.UnauthorizedWithCode(c, errorCode, message)
		return
	}
	if claims.TokenType != jwt.AccessTokenType {
		response.UnauthorizedWithCode(c, response.ErrorCodeAuthTokenInvalid, "Invalid token type")
		return
	}
	if tokenSource == consoleauth.TokenSourceCookie {
		if h == nil || h.consoleSessions == nil || h.users == nil {
			response.UnauthorizedWithCode(c, response.ErrorCodeConsoleLoginRequired, "Console login required")
			return
		}
		// Ride AuthMiddleware's session-validation cache (short TTL, invalidated
		// immediately by administrative actions): on a hit the whole cookie
		// branch collapses to one Redis GET; only a miss falls back to the
		// session SELECT + user SELECT and refills the cache.
		deps := middleware.AuthMiddlewareDependencies{
			ConsoleSessions: h.consoleSessions,
			Users:           h.users,
		}
		if !middleware.ConsoleSessionAuthorized(c.Request.Context(), deps, claims) {
			response.UnauthorizedWithCode(c, response.ErrorCodeConsoleLoginRequired, "Console login required")
			return
		}
	}

	c.Header(HeaderUserID, strconv.FormatUint(uint64(claims.UserID), 10))
	c.Header(HeaderUsername, claims.Username)
	c.Header(HeaderTenantID, strconv.FormatUint(uint64(jwt.NormalizeTenantID(claims.TenantID)), 10))
	if claims.PlatformAdmin {
		c.Header(HeaderPlatformAdmin, "1")
	} else {
		c.Header(HeaderPlatformAdmin, "0")
	}
	if tokenSource == consoleauth.TokenSourceCookie {
		c.Header(HeaderTokenType, gatewayauth.TokenTypeCookie)
	} else {
		c.Header(HeaderTokenType, gatewayauth.TokenTypeJWT)
	}
	permissionsHeader, err := h.resolvePermissionsHeader(c, claims.UserID)
	if err != nil {
		response.Error(c, http.StatusServiceUnavailable, "failed to resolve user permissions")
		return
	}
	if permissionsHeader != "" {
		c.Header(HeaderPermissions, permissionsHeader)
	}
	c.Status(http.StatusOK)
}

// InProcessAuthMiddleware executes the exact ForwardAuth verification logic
// in-process for Dual-Mode Modular Monolith (cmd/allinone) deployments:
//  1. Strips any client-spoofed X-Auth-* headers.
//  2. Allows anonymous requests to continue to public routes (protected routes
//     still enforce authentication via AuthMiddleware).
//  3. Verifies Bearer JWT / console cookie + resolves X-Auth-Permissions via
//     the L1/Redis cache in memory and injects trusted X-Auth-* headers directly
//     onto c.Request.Header — eliminating the Traefik ForwardAuth HTTP hop.
func (h *Handler) InProcessAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request.Header.Del(HeaderUserID)
		c.Request.Header.Del(HeaderUsername)
		c.Request.Header.Del(HeaderTenantID)
		c.Request.Header.Del(HeaderPlatformAdmin)
		c.Request.Header.Del(HeaderPermissions)
		c.Request.Header.Del(HeaderTokenType)

		authHeader := c.GetHeader("Authorization")
		tokenString, tokenSource := consoleauth.TokenFromGinContextWithSource(c)
		if authHeader == "" && tokenString == "" {
			c.Next()
			return
		}

		parts := strings.SplitN(authHeader, " ", 2)
		if authHeader != "" && (len(parts) != 2 || parts[0] != "Bearer") {
			response.UnauthorizedWithCode(c, response.ErrorCodeAuthHeaderInvalid, "Authorization header format must be Bearer {token}")
			c.Abort()
			return
		}

		if authsvc.IsPersonalAccessToken(tokenString) {
			patRes, err := h.authenticatePAT(c, tokenString)
			if err != nil {
				response.UnauthorizedWithCode(c, classifyPATError(err), err.Error())
				c.Abort()
				return
			}
			if isPATRestrictedRequest(c.Request.Method, c.Request.URL.Path) {
				response.Forbidden(c, "personal access tokens are not permitted on account security endpoints")
				c.Abort()
				return
			}
			c.Request.Header.Set(HeaderUserID, strconv.FormatUint(uint64(patRes.UserID), 10))
			c.Request.Header.Set(HeaderUsername, patRes.Username)
			c.Request.Header.Set(HeaderTenantID, strconv.FormatUint(uint64(patRes.TenantID), 10))
			if patRes.PlatformAdmin && authsvc.HasWildcardPATScope(patRes.Scopes) {
				c.Request.Header.Set(HeaderPlatformAdmin, "1")
			} else {
				c.Request.Header.Set(HeaderPlatformAdmin, "0")
			}
			c.Request.Header.Set(HeaderTokenType, gatewayauth.TokenTypePAT)
			permissionsHeader, err := h.resolvePermissionsHeader(c, patRes.UserID)
			if err != nil {
				response.Error(c, http.StatusServiceUnavailable, "failed to resolve user permissions")
				c.Abort()
				return
			}
			permissionsHeader = authsvc.RestrictPermissionsHeader(permissionsHeader, patRes.Scopes)
			if permissionsHeader != "" {
				c.Request.Header.Set(HeaderPermissions, permissionsHeader)
			}
			c.Next()
			return
		}

		claims, err := jwt.ParseTokenContext(c.Request.Context(), tokenString)
		if err != nil {
			var message string
			errorCode := response.ErrorCodeAuthTokenInvalid
			switch err {
			case jwt.ErrExpiredToken:
				message = "Token has expired"
				errorCode = response.ErrorCodeAuthTokenExpired
			case jwt.ErrInvalidToken:
				message = "Invalid token"
			case jwt.ErrRevokedToken:
				message = "Token has been revoked"
				errorCode = response.ErrorCodeAuthTokenRevoked
			default:
				message = "Unauthorized"
			}
			response.UnauthorizedWithCode(c, errorCode, message)
			c.Abort()
			return
		}
		if claims.TokenType != jwt.AccessTokenType {
			response.UnauthorizedWithCode(c, response.ErrorCodeAuthTokenInvalid, "Invalid token type")
			c.Abort()
			return
		}
		if tokenSource == consoleauth.TokenSourceCookie {
			if h == nil || h.consoleSessions == nil || h.users == nil {
				response.UnauthorizedWithCode(c, response.ErrorCodeConsoleLoginRequired, "Console login required")
				c.Abort()
				return
			}
			deps := middleware.AuthMiddlewareDependencies{
				ConsoleSessions: h.consoleSessions,
				Users:           h.users,
			}
			if !middleware.ConsoleSessionAuthorized(c.Request.Context(), deps, claims) {
				response.UnauthorizedWithCode(c, response.ErrorCodeConsoleLoginRequired, "Console login required")
				c.Abort()
				return
			}
		}

		c.Request.Header.Set(HeaderUserID, strconv.FormatUint(uint64(claims.UserID), 10))
		c.Request.Header.Set(HeaderUsername, claims.Username)
		c.Request.Header.Set(HeaderTenantID, strconv.FormatUint(uint64(jwt.NormalizeTenantID(claims.TenantID)), 10))
		if claims.PlatformAdmin {
			c.Request.Header.Set(HeaderPlatformAdmin, "1")
		} else {
			c.Request.Header.Set(HeaderPlatformAdmin, "0")
		}
		if tokenSource == consoleauth.TokenSourceCookie {
			c.Request.Header.Set(HeaderTokenType, gatewayauth.TokenTypeCookie)
		} else {
			c.Request.Header.Set(HeaderTokenType, gatewayauth.TokenTypeJWT)
		}
		permissionsHeader, err := h.resolvePermissionsHeader(c, claims.UserID)
		if err != nil {
			response.Error(c, http.StatusServiceUnavailable, "failed to resolve user permissions")
			c.Abort()
			return
		}
		if permissionsHeader != "" {
			c.Request.Header.Set(HeaderPermissions, permissionsHeader)
		}
		c.Next()
	}
}

func (h *Handler) resolvePermissionsHeader(c *gin.Context, userID uint) (string, error) {
	if h == nil || h.users == nil || h.permissions == nil {
		return "", nil
	}

	cacheService := cache.NewCacheService()
	// Normalized-header cache: a single GET covers the hot path. A string key
	// can hold an empty value, so zero-role/zero-permission users hit it too
	// (the SET-based roles/permissions caches cannot store an empty set, which
	// used to send such users to the database on every request). Invalidated in
	// the same funnel as the roles/permissions caches (identity
	// InvalidatePermissionCacheForUsersContext).
	if header, ok := cacheService.GetUserPermHeaderContext(c.Request.Context(), userID); ok {
		return header, nil
	}

	lookupCtx := tenant.DisableScope(c.Request.Context())
	roleCodes, err := cacheService.GetUserRolesContext(c.Request.Context(), userID)
	if err != nil || len(roleCodes) == 0 {
		user, loadErr := h.users.GetUserWithRolesContext(lookupCtx, userID)
		if loadErr != nil {
			return "", loadErr
		}
		roleCodes = make([]string, 0, len(user.Roles))
		for _, role := range user.Roles {
			roleCodes = append(roleCodes, role.Code)
		}
		_ = cacheService.SetUserRolesContext(c.Request.Context(), userID, roleCodes)
	}
	for _, code := range roleCodes {
		if code == "super_admin" {
			_ = cacheService.SetUserPermHeaderContext(c.Request.Context(), userID, "*")
			return "*", nil
		}
	}

	permissionCodes, err := cacheService.GetUserPermissionsContext(c.Request.Context(), userID)
	if err != nil || len(permissionCodes) == 0 {
		permissionCodes, err = h.permissions.GetUserPermissionsContext(lookupCtx, userID)
		if err != nil {
			return "", err
		}
		_ = cacheService.SetUserPermissionsContext(c.Request.Context(), userID, permissionCodes)
	}

	permissionCodes = normalizedPermissionCodes(permissionCodes)
	header := strings.Join(permissionCodes, ",")
	if len(header) > maxPermissionsHeaderBytes {
		return "", errPermissionsHeaderTooLarge
	}
	_ = cacheService.SetUserPermHeaderContext(c.Request.Context(), userID, header)
	return header, nil
}

var errPermissionsHeaderTooLarge = &permissionsHeaderError{}

type permissionsHeaderError struct{}

func (*permissionsHeaderError) Error() string { return "permissions header exceeds safe limit" }

func normalizedPermissionCodes(codes []string) []string {
	unique := make(map[string]struct{}, len(codes))
	for _, code := range codes {
		code = strings.TrimSpace(code)
		if code == "" || strings.ContainsAny(code, ",\r\n") {
			continue
		}
		unique[code] = struct{}{}
	}
	normalized := make([]string, 0, len(unique))
	for code := range unique {
		normalized = append(normalized, code)
	}
	sort.Strings(normalized)
	return normalized
}

func (h *Handler) authenticatePAT(c *gin.Context, rawToken string) (*authsvc.PATAuthResult, error) {
	if h == nil || h.pat == nil {
		return nil, authsvc.ErrPATInvalid
	}
	return h.pat.AuthenticateContext(c.Request.Context(), rawToken, c.ClientIP())
}

func classifyPATError(err error) response.ErrorCode {
	switch err {
	case authsvc.ErrPATExpired:
		return response.ErrorCodeAuthTokenExpired
	case authsvc.ErrPATRevoked:
		return response.ErrorCodeAuthTokenRevoked
	default:
		return response.ErrorCodeAuthTokenInvalid
	}
}

// isPATRestrictedRequest returns true when rawURI targets a high-sensitivity
// account security endpoint where Personal Access Tokens are strictly forbidden.
func isPATRestrictedRequest(method, rawURI string) bool {
	rawURI = strings.TrimSpace(rawURI)
	if rawURI == "" {
		return false
	}
	if idx := strings.IndexByte(rawURI, '?'); idx >= 0 {
		rawURI = rawURI[:idx]
	}
	if !strings.HasPrefix(rawURI, "/") {
		rawURI = "/" + rawURI
	}
	cleaned := strings.ToLower(path.Clean(rawURI))
	cleaned = strings.TrimPrefix(cleaned, "/api/v1")
	if !strings.HasPrefix(cleaned, "/") {
		cleaned = "/" + cleaned
	}

	switch {
	case cleaned == "/user/password":
		return true
	case cleaned == "/user/2fa" || strings.HasPrefix(cleaned, "/user/2fa/"):
		return true
	case cleaned == "/user/tokens" || strings.HasPrefix(cleaned, "/user/tokens/"):
		return true
	case strings.HasPrefix(cleaned, "/user/sessions/") && !strings.EqualFold(strings.TrimSpace(method), http.MethodGet):
		return true
	case cleaned == "/oauth/bind" || cleaned == "/oauth/unbind":
		return true
	case cleaned == "/auth/step-up" || strings.HasPrefix(cleaned, "/auth/step-up/"):
		return true
	case cleaned == "/auth/passkeys" || strings.HasPrefix(cleaned, "/auth/passkeys/"):
		return true
	case cleaned == "/auth/sso/admin" || strings.HasPrefix(cleaned, "/auth/sso/admin/"):
		return true
	case strings.HasPrefix(cleaned, "/auth/oauth2/consents/") && !strings.EqualFold(strings.TrimSpace(method), http.MethodGet):
		return true
	case cleaned == "/oauth2/authorize" || cleaned == "/oauth2/jwks/rotate":
		return true
	case cleaned == "/oauth2/device" || strings.HasPrefix(cleaned, "/oauth2/device/"):
		return true
	case strings.HasPrefix(cleaned, "/oauth2/clients/") && strings.HasSuffix(cleaned, "/reset-secret"):
		return true
	case strings.HasPrefix(cleaned, "/users/") && (strings.HasSuffix(cleaned, "/password") || strings.HasSuffix(cleaned, "/reset-password")):
		return true
	default:
		return false
	}
}
