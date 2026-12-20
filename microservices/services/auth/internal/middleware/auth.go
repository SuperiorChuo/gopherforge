package middleware

import (
	"context"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-kit/services/shared/pkg/jwt"
	sharedmw "github.com/go-admin-kit/services/shared/pkg/middleware"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

// TenantIDContextKey aligns auth-service with the shared typed tenant context key
// so dbscope and tenant plugins observe the authenticated tenant on all auth routes.
const TenantIDContextKey = tenant.ContextKey

// PlatformAdminContextKey stores whether the authenticated actor is a platform admin.
const PlatformAdminContextKey = tenant.PlatformAdminContextKey

var authOptions = sharedmw.AuthOptions{
	TrustForwardAuth: false,
	TenantContextKey: TenantIDContextKey,
	PlatformAdminKey: PlatformAdminContextKey,
	SetSessionID:     true,
	Deps:             sharedAuthDeps,
	OnAuthenticated: func(c *gin.Context, username string) {
		SetAuditActor(c, DefaultAuditActorType, username)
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

// AuthMiddleware validates direct JWT or console cookie credentials without trusting X-Auth-* headers.
func AuthMiddleware() gin.HandlerFunc {
	return sharedmw.NewAuthMiddleware(authOptions)
}

// ConsoleSessionAuthorized validates a cookie-borne console session with Redis caching.
func ConsoleSessionAuthorized(ctx context.Context, deps AuthMiddlewareDependencies, claims *jwt.Claims) bool {
	return sharedmw.ConsoleSessionAuthorized(ctx, toSharedAuthDeps(deps), claims)
}

// RoleMiddleware allows the request when the current user has any required role.
func RoleMiddleware(requiredRoles ...string) gin.HandlerFunc {
	return sharedmw.NewRoleMiddleware(authOptions, requiredRoles...)
}

// PlatformAdminMiddleware limits a route to platform operators.
func PlatformAdminMiddleware() gin.HandlerFunc {
	return sharedmw.PlatformAdminMiddleware()
}

// RejectPATMiddleware blocks Personal Access Tokens on high-sensitivity account security endpoints.
func RejectPATMiddleware() gin.HandlerFunc {
	return sharedmw.RejectPATMiddleware()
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
