package middleware

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/cache"
	"github.com/go-admin-kit/services/shared/pkg/consoleauth"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-admin-kit/services/shared/pkg/response"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

// ErrAuthUserStoreMissing indicates AuthUserStore is unconfigured on auth middleware dependencies.
var ErrAuthUserStoreMissing = errors.New("auth: user store is not configured")

// AuthUserStore loads a user with preloaded roles for authentication/authorization decisions.
type AuthUserStore interface {
	GetUserWithRolesContext(ctx context.Context, id uint) (*model.User, error)
}

// AuthPermissionStore loads granted permission codes for a user.
type AuthPermissionStore interface {
	GetUserPermissionsContext(ctx context.Context, userID uint) ([]string, error)
}

// ConsoleSessionValidator verifies active cookie-backed console sessions.
type ConsoleSessionValidator interface {
	ValidateActiveSessionContext(ctx context.Context, sessionID, username string) (*model.ConsoleSession, error)
}

// AuthDependencies bundles persistence stores consumed by shared auth middleware.
type AuthDependencies struct {
	Users           AuthUserStore
	Permissions     AuthPermissionStore
	ConsoleSessions ConsoleSessionValidator
}

// AuthOptions parameterizes per-service identity propagation and gateway header trust.
type AuthOptions struct {
	TrustForwardAuth bool
	TenantContextKey any
	PlatformAdminKey any
	SetSessionID     bool
	Deps             func() AuthDependencies
	OnAuthenticated  func(c *gin.Context, username string)
	OnRoleCodes      func(c *gin.Context, codes []string)
}

func (o AuthOptions) deps() AuthDependencies {
	if o.Deps == nil {
		return AuthDependencies{}
	}
	return o.Deps()
}

func isPATRequest(c *gin.Context) bool {
	return strings.EqualFold(strings.TrimSpace(c.GetString(gatewayauth.ContextKeyTokenType)), gatewayauth.TokenTypePAT) ||
		strings.EqualFold(strings.TrimSpace(c.GetHeader(gatewayauth.HeaderTokenType)), gatewayauth.TokenTypePAT) ||
		strings.HasPrefix(strings.TrimSpace(consoleauth.TokenFromGinContext(c)), "gf_pat_")
}

func hasWildcardForwardAuthPermissions(c *gin.Context) bool {
	_, wildcard := gatewayauth.HasAnyPermission(c.GetHeader(gatewayauth.HeaderPermissions))
	return wildcard
}

// PlatformAdminMiddleware restricts a route to platform operators.
func PlatformAdminMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if value, ok := c.Get("platform_admin"); !ok || value != true {
			response.Forbidden(c, "platform administrator required")
			c.Abort()
			return
		}
		if isPATRequest(c) && !hasWildcardForwardAuthPermissions(c) {
			response.Forbidden(c, "scoped personal access token cannot access platform admin endpoints")
			c.Abort()
			return
		}
		c.Next()
	}
}

// RejectPATMiddleware blocks Personal Access Tokens (gf_pat_*) on high-sensitivity
// account security endpoints (password changes, 2FA management, PAT management,
// OAuth2 secret resets, etc.) so a leaked PAT cannot escalate or lock out an account.
func RejectPATMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if isPATRequest(c) {
			response.Forbidden(c, "personal access tokens are not permitted on account security endpoints")
			c.Abort()
			return
		}
		c.Next()
	}
}

// NewAuthMiddleware validates ForwardAuth identity (when trusted) or falls back to JWT/console cookies.
func NewAuthMiddleware(opts AuthOptions) gin.HandlerFunc {
	return func(c *gin.Context) {
		if opts.TrustForwardAuth {
			if id, ok := gatewayauth.IdentityFromGinContext(c); ok {
				c.Set("user_id", id.UserID)
				c.Set("username", id.Username)
				c.Set("tenant_id", id.TenantID)
				c.Set("platform_admin", id.PlatformAdmin)
				c.Set(gatewayauth.ContextKeyTrusted, true)
				if id.TokenType != "" {
					c.Set(gatewayauth.ContextKeyTokenType, id.TokenType)
				}
				attachAuthContext(c, opts, id.TenantID, id.PlatformAdmin, id.Username)
				c.Next()
				return
			}
		}

		authHeader := c.GetHeader("Authorization")
		tokenString, tokenSource := consoleauth.TokenFromGinContextWithSource(c)
		if authHeader == "" && tokenString == "" {
			response.UnauthorizedWithCode(c, response.ErrorCodeAuthHeaderMissing, "Authorization header is required")
			c.Abort()
			return
		}

		parts := strings.SplitN(authHeader, " ", 2)
		if authHeader != "" && (len(parts) != 2 || parts[0] != "Bearer") {
			response.UnauthorizedWithCode(c, response.ErrorCodeAuthHeaderInvalid, "Authorization header format must be Bearer {token}")
			c.Abort()
			return
		}

		claims, err := jwt.ParseTokenContext(c.Request.Context(), tokenString)
		if err != nil {
			message, errorCode := classifyJWTError(err)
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
			deps := opts.deps()
			if deps.ConsoleSessions == nil || deps.Users == nil || !ConsoleSessionAuthorized(c.Request.Context(), deps, claims) {
				response.UnauthorizedWithCode(c, response.ErrorCodeConsoleLoginRequired, "Console login required")
				c.Abort()
				return
			}
		}

		tenantID := jwt.NormalizeTenantID(claims.TenantID)
		platformAdmin := claims.PlatformAdmin
		if platformAdmin {
			if h := c.GetHeader("X-Act-Tenant-ID"); h != "" {
				if n, err := strconv.ParseUint(h, 10, 64); err == nil && n > 0 {
					tenantID = uint(n)
				}
			}
		}

		c.Set("user_id", claims.UserID)
		c.Set("username", claims.Username)
		if opts.SetSessionID {
			c.Set("session_id", claims.ID)
		}
		c.Set("tenant_id", tenantID)
		c.Set("platform_admin", platformAdmin)
		if tokenSource == consoleauth.TokenSourceCookie {
			c.Set(gatewayauth.ContextKeyTokenType, gatewayauth.TokenTypeCookie)
		} else {
			c.Set(gatewayauth.ContextKeyTokenType, gatewayauth.TokenTypeJWT)
		}
		attachAuthContext(c, opts, tenantID, platformAdmin, claims.Username)

		c.Next()
	}
}

func attachAuthContext(c *gin.Context, opts AuthOptions, tenantID uint, platformAdmin bool, username string) {
	ctx := c.Request.Context()
	if opts.TenantContextKey != nil {
		ctx = context.WithValue(ctx, opts.TenantContextKey, tenantID)
	}
	if opts.PlatformAdminKey != nil {
		ctx = context.WithValue(ctx, opts.PlatformAdminKey, platformAdmin)
	}
	c.Request = c.Request.WithContext(ctx)
	if opts.OnAuthenticated != nil {
		opts.OnAuthenticated(c, username)
	}
}

func classifyJWTError(err error) (message string, errorCode response.ErrorCode) {
	switch err {
	case jwt.ErrExpiredToken:
		return "Token has expired", response.ErrorCodeAuthTokenExpired
	case jwt.ErrInvalidToken:
		return "Invalid token", response.ErrorCodeAuthTokenInvalid
	case jwt.ErrRevokedToken:
		return "Token has been revoked", response.ErrorCodeAuthTokenRevoked
	default:
		return "Unauthorized", response.ErrorCodeAuthTokenInvalid
	}
}

// ConsoleSessionAuthorized verifies a cookie-borne console session with Redis read-through caching.
func ConsoleSessionAuthorized(ctx context.Context, deps AuthDependencies, claims *jwt.Claims) bool {
	cacheService := cache.NewCacheService()
	if identity, ok := cacheService.GetConsoleSessionContext(ctx, claims.ID); ok {
		if identity.UserID == claims.UserID &&
			(claims.Username == "" || identity.Username == claims.Username) {
			return true
		}
		_ = cacheService.DelConsoleSessionContext(ctx, claims.ID)
	}

	if deps.ConsoleSessions == nil || deps.Users == nil {
		return false
	}
	lookupCtx := tenant.DisableScope(ctx)
	if _, err := deps.ConsoleSessions.ValidateActiveSessionContext(lookupCtx, claims.ID, claims.Username); err != nil {
		return false
	}
	user, err := deps.Users.GetUserWithRolesContext(lookupCtx, claims.UserID)
	if err != nil || user.Status != 1 {
		return false
	}

	codes := make([]string, 0, len(user.Roles))
	for _, role := range user.Roles {
		codes = append(codes, role.Code)
	}
	_ = cacheService.SetUserRolesContext(ctx, claims.UserID, codes)

	_ = cacheService.SetConsoleSessionContext(ctx, claims.ID, cache.ConsoleSessionIdentity{
		UserID:   claims.UserID,
		Username: claims.Username,
		TenantID: jwt.NormalizeTenantID(claims.TenantID),
	})
	return true
}

// NewRoleMiddleware allows the request when the actor holds any required role.
func NewRoleMiddleware(opts AuthOptions, requiredRoles ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, exists := c.Get("user_id")
		if !exists {
			response.UnauthorizedWithCode(c, response.ErrorCodeAuthContextMissing, "user not found in context")
			c.Abort()
			return
		}
		if isPATRequest(c) && !hasWildcardForwardAuthPermissions(c) {
			response.Forbidden(c, "scoped personal access token cannot satisfy role-based access control")
			c.Abort()
			return
		}
		if opts.TrustForwardAuth && c.GetBool(gatewayauth.ContextKeyTrusted) {
			if _, superAdmin := gatewayauth.HasAnyPermission(c.GetHeader(gatewayauth.HeaderPermissions)); superAdmin && containsAnyString([]string{"super_admin"}, requiredRoles) {
				if opts.OnRoleCodes != nil {
					opts.OnRoleCodes(c, []string{"super_admin"})
				}
				c.Next()
				return
			}
		}

		grantedRoles, err := UserRoleCodesContext(c.Request.Context(), opts.deps().Users, userID.(uint))
		if err != nil {
			response.Forbidden(c, "failed to get user roles")
			c.Abort()
			return
		}
		if !containsAnyString(grantedRoles, requiredRoles) {
			response.Forbidden(c, "insufficient permissions")
			c.Abort()
			return
		}
		c.Next()
	}
}

// NewPermissionMiddleware allows the request when the actor holds any required permission.
func NewPermissionMiddleware(opts AuthOptions, requiredPermissions ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, exists := c.Get("user_id")
		if !exists {
			response.UnauthorizedWithCode(c, response.ErrorCodeAuthContextMissing, "user not found in context")
			c.Abort()
			return
		}

		if opts.TrustForwardAuth && c.GetBool(gatewayauth.ContextKeyTrusted) {
			allowed, superAdmin := gatewayauth.HasAnyPermission(c.GetHeader(gatewayauth.HeaderPermissions), requiredPermissions...)
			if superAdmin && opts.OnRoleCodes != nil {
				opts.OnRoleCodes(c, []string{"super_admin"})
			}
			if !allowed {
				response.Forbidden(c, "insufficient permissions")
				c.Abort()
				return
			}
			c.Next()
			return
		}

		deps := opts.deps()
		if codes, err := UserRoleCodesContext(c.Request.Context(), deps.Users, userID.(uint)); err == nil {
			if opts.OnRoleCodes != nil {
				opts.OnRoleCodes(c, codes)
			}
			if containsAnyString(codes, []string{"super_admin"}) {
				c.Next()
				return
			}
		}

		cacheService := cache.NewCacheService()
		permissions, err := cacheService.GetUserPermissionsContext(c.Request.Context(), userID.(uint))
		if err != nil || len(permissions) == 0 {
			if deps.Permissions == nil {
				response.Forbidden(c, "failed to get user permissions")
				c.Abort()
				return
			}
			permissions, err = deps.Permissions.GetUserPermissionsContext(c.Request.Context(), userID.(uint))
			if err != nil {
				response.Forbidden(c, "failed to get user permissions")
				c.Abort()
				return
			}
			_ = cacheService.SetUserPermissionsContext(c.Request.Context(), userID.(uint), permissions)
		}

		if !HasAnyRequiredPermission(permissions, requiredPermissions) {
			response.Forbidden(c, "insufficient permissions")
			c.Abort()
			return
		}
		c.Next()
	}
}

// UserRoleCodesContext resolves role codes using Redis read-through caching.
func UserRoleCodesContext(ctx context.Context, users AuthUserStore, userID uint) ([]string, error) {
	cacheService := cache.NewCacheService()
	if cached, err := cacheService.GetUserRolesContext(ctx, userID); err == nil && len(cached) > 0 {
		return cached, nil
	}
	if users == nil {
		return nil, ErrAuthUserStoreMissing
	}
	user, err := users.GetUserWithRolesContext(tenant.DisableScope(ctx), userID)
	if err != nil {
		return nil, err
	}
	codes := make([]string, 0, len(user.Roles))
	for _, role := range user.Roles {
		codes = append(codes, role.Code)
	}
	_ = cacheService.SetUserRolesContext(ctx, userID, codes)
	return codes, nil
}

// HasRoleContext reports whether userID has any role code in roleCodes.
func HasRoleContext(ctx context.Context, users AuthUserStore, userID uint, roleCodes ...string) bool {
	granted, err := UserRoleCodesContext(ctx, users, userID)
	if err != nil {
		return false
	}
	return containsAnyString(granted, roleCodes)
}

// HasAnyRequiredPermission reports whether grantedPermissions satisfies at least one required permission.
func HasAnyRequiredPermission(grantedPermissions, requiredPermissions []string) bool {
	for _, granted := range grantedPermissions {
		if granted == "*" || granted == "*:*:*" {
			return true
		}
		for _, required := range requiredPermissions {
			if granted == required {
				return true
			}
		}
	}
	return false
}

func containsAnyString(granted, wanted []string) bool {
	for _, code := range granted {
		for _, want := range wanted {
			if code == want {
				return true
			}
		}
	}
	return false
}
