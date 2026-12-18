package middleware

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/authz"
	jwt "github.com/go-admin-kit/services/shared/pkg/jwt"
	sharedmw "github.com/go-admin-kit/services/shared/pkg/middleware"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

// TenantIDContextKey stores the authenticated tenant id in context.Context.
const TenantIDContextKey = tenant.ContextKey

var authOptions = sharedmw.AuthOptions{
	TrustForwardAuth: true,
	TenantContextKey: TenantIDContextKey,
	PlatformAdminKey: tenant.PlatformAdminContextKey,
	Deps:             sharedAuthDeps,
	OnAuthenticated: func(c *gin.Context, username string) {
		SetAuditActor(c, DefaultAuditActorType, username)
	},
	OnRoleCodes: func(c *gin.Context, codes []string) {
		c.Set(authz.RoleCodesContextKey, codes)
	},
}

func sharedAuthDeps() sharedmw.AuthDependencies {
	return toSharedAuthDeps(currentAuthDeps())
}

func toSharedAuthDeps(deps AuthMiddlewareDependencies) sharedmw.AuthDependencies {
	return sharedmw.AuthDependencies{
		Users:           deps.Users,
		Permissions:     deps.Permissions,
		ConsoleSessions: deps.ConsoleSessions,
	}
}

// PlatformAdminMiddleware restricts routes to platform operators.
func PlatformAdminMiddleware() gin.HandlerFunc {
	return sharedmw.PlatformAdminMiddleware()
}

// AuthMiddleware consumes trusted gateway ForwardAuth headers or falls back to JWT/cookie validation.
func AuthMiddleware() gin.HandlerFunc {
	return sharedmw.NewAuthMiddleware(authOptions)
}

func consoleSessionAuthorized(ctx context.Context, deps AuthMiddlewareDependencies, claims *jwt.Claims) bool {
	return sharedmw.ConsoleSessionAuthorized(ctx, toSharedAuthDeps(deps), claims)
}

// RoleMiddleware allows the request when the current user has any required role.
func RoleMiddleware(requiredRoles ...string) gin.HandlerFunc {
	return sharedmw.NewRoleMiddleware(authOptions, requiredRoles...)
}

// PermissionMiddleware allows the request when the current user has any required permission.
func PermissionMiddleware(requiredPermissions ...string) gin.HandlerFunc {
	return sharedmw.NewPermissionMiddleware(authOptions, requiredPermissions...)
}

func hasRoleContext(ctx context.Context, userID uint, roleCodes ...string) bool {
	return sharedmw.HasRoleContext(ctx, currentAuthDeps().Users, userID, roleCodes...)
}

func hasAnyRequiredPermission(granted, required []string) bool {
	return sharedmw.HasAnyRequiredPermission(granted, required)
}

// HasPermissionContext reports whether userID holds any of requiredPermissions.
// Fails closed (false) if the permission store is unconfigured or unavailable.
func HasPermissionContext(ctx context.Context, userID uint, requiredPermissions ...string) bool {
	if userID == 0 || len(requiredPermissions) == 0 {
		return false
	}
	deps := currentAuthDeps()
	if deps.Permissions == nil {
		return false
	}
	granted, err := deps.Permissions.GetUserPermissionsContext(ctx, userID)
	if err != nil {
		return false
	}
	return sharedmw.HasAnyRequiredPermission(granted, requiredPermissions)
}
