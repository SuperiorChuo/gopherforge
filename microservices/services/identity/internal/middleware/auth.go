package middleware

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/authz"
	jwt "github.com/go-admin-kit/services/shared/pkg/jwt"
	sharedmw "github.com/go-admin-kit/services/shared/pkg/middleware"
	model "github.com/go-admin-kit/services/shared/pkg/model"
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

type sharedIdentityUserStore struct {
	inner AuthUserStore
}

func (s sharedIdentityUserStore) GetUserWithRolesContext(ctx context.Context, id uint) (*model.User, error) {
	user, err := s.inner.GetUserWithRolesContext(ctx, id)
	if err != nil || user == nil {
		return nil, err
	}
	return &model.User{
		ID:              user.ID,
		TenantID:        user.TenantID,
		IsPlatformAdmin: user.IsPlatformAdmin,
		Username:        user.Username,
		DepartmentID:    user.DepartmentID,
		Status:          user.Status,
		Roles:           user.Roles,
	}, nil
}

func sharedAuthDeps() sharedmw.AuthDependencies {
	return toSharedAuthDeps(currentAuthDeps())
}

func toSharedAuthDeps(deps AuthMiddlewareDependencies) sharedmw.AuthDependencies {
	var users sharedmw.AuthUserStore
	if deps.Users != nil {
		users = sharedIdentityUserStore{inner: deps.Users}
	}
	return sharedmw.AuthDependencies{
		Users:           users,
		Permissions:     deps.Permissions,
		ConsoleSessions: deps.ConsoleSessions,
	}
}

// PlatformAdminMiddleware restricts routes to platform operators.
func PlatformAdminMiddleware() gin.HandlerFunc {
	return sharedmw.PlatformAdminMiddleware()
}

// RejectPATMiddleware blocks Personal Access Tokens on high-sensitivity account security endpoints.
func RejectPATMiddleware() gin.HandlerFunc {
	return sharedmw.RejectPATMiddleware()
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
	return sharedmw.HasRoleContext(ctx, sharedAuthDeps().Users, userID, roleCodes...)
}

func hasAnyRequiredPermission(granted, required []string) bool {
	return sharedmw.HasAnyRequiredPermission(granted, required)
}
