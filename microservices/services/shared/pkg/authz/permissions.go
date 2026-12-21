package authz

import (
	"context"
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

func UserHasPermissionContext(ctx context.Context, userID uint, requiredPermission string) (bool, error) {
	requiredPermission = strings.TrimSpace(requiredPermission)
	if requiredPermission == "" {
		return true, nil
	}
	if userID == 0 {
		return false, nil
	}

	p := currentPersistence()
	if p.Users == nil || p.Permissions == nil {
		return false, ErrPersistenceNotConfigured
	}

	lookupCtx := tenant.DisableScope(ctx)
	user, err := p.Users.GetUserWithRolesContext(lookupCtx, userID)
	if err != nil {
		return false, err
	}
	for _, role := range user.Roles {
		if role.Code == "super_admin" {
			return true, nil
		}
	}

	permissions, err := p.Permissions.GetUserPermissionsContext(lookupCtx, userID)
	if err != nil {
		return false, err
	}
	return MatchesPermission(permissions, requiredPermission), nil
}

// UserHasPermissionFromContext 从 Gin 上下文读取 user_id 并校验权限。
func UserHasPermissionFromContext(c *gin.Context, requiredPermission string) (bool, error) {
	userID, exists := c.Get("user_id")
	if !exists {
		return false, fmt.Errorf("user not found in context")
	}
	uid, ok := userID.(uint)
	if !ok {
		return false, fmt.Errorf("invalid user id in context")
	}
	ctx := context.Background()
	if c.Request != nil {
		ctx = c.Request.Context()
	}
	return UserHasPermissionContext(ctx, uid, requiredPermission)
}

// MatchesPermission 应用与权限中间件相同的通配符规则。
func MatchesPermission(permissions []string, requiredPermission string) bool {
	requiredPermission = strings.TrimSpace(requiredPermission)
	for _, permission := range permissions {
		switch strings.TrimSpace(permission) {
		case requiredPermission, "*", "*:*:*":
			return true
		}
	}
	return false
}
