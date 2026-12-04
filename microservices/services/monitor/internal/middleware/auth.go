package middleware

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/authz"
	jwt "github.com/go-admin-kit/services/shared/pkg/jwt"
	sharedmw "github.com/go-admin-kit/services/shared/pkg/middleware"
	"github.com/go-admin-kit/services/shared/pkg/tenantctx"
)

type ctxKey string

// TenantIDContextKey stores the authenticated tenant id in context.Context.
const TenantIDContextKey = tenantctx.Key

const platformAdminContextKey ctxKey = "platform_admin"

var authOptions = sharedmw.AuthOptions{
	TrustForwardAuth: true,
	TenantContextKey: TenantIDContextKey,
	PlatformAdminKey: platformAdminContextKey,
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

// PlatformAdminMiddleware restricts global configuration routes to platform operators.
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

func userRoleCodesContext(ctx context.Context, userID uint) ([]string, error) {
	return sharedmw.UserRoleCodesContext(ctx, currentAuthDeps().Users, userID)
}
