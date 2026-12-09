package system

import (
	"context"

	authdao "github.com/go-admin-kit/services/shared/pkg/authdao"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-admin-kit/services/system/internal/dao/system"
	"gorm.io/gorm"
)

// MenuUserService builds user menu trees.
type MenuUserService struct {
	menuDAO       system.MenuDAO
	permissionDAO authdao.PermissionDAO
}

// NewMenuUserServiceWithDB builds a MenuUserService backed by an injected
// database handle.
func NewMenuUserServiceWithDB(db *gorm.DB) MenuUserService {
	return MenuUserService{
		menuDAO:       *system.NewMenuDAO(db),
		permissionDAO: *authdao.NewPermissionDAO(db),
	}
}

func (s *MenuUserService) GetUserMenuTreeContext(ctx context.Context, userID uint) ([]model.Menu, error) {
	allMenus, err := s.menuDAO.GetEnabledMenuTreeLightContext(ctx)
	if err != nil {
		return nil, err
	}

	// Load all permission codes for the user.
	permissionCodes, err := s.permissionDAO.GetUserPermissionsContext(ctx, userID)
	if err != nil {
		return nil, err
	}

	// Convert permission codes to a map for fast lookup.
	permissionMap := make(map[string]bool, len(permissionCodes))
	for _, code := range permissionCodes {
		permissionMap[code] = true
	}

	// Recursively keep directly visible menus and parent containers with visible children.
	return s.filterMenusByPermission(allMenus, permissionMap), nil
}

// GetUserMenuTreeWithPermissionsHeaderContext filters the cached enabled menu
// tree using the trusted X-Auth-Permissions header already verified by
// ForwardAuth, eliminating the 5-table PostgreSQL permission JOIN on hot reads.
func (s *MenuUserService) GetUserMenuTreeWithPermissionsHeaderContext(ctx context.Context, permissionHeader string) ([]model.Menu, error) {
	allMenus, err := s.menuDAO.GetEnabledMenuTreeLightContext(ctx)
	if err != nil {
		return nil, err
	}
	if _, superAdmin := gatewayauth.HasAnyPermission(permissionHeader); superAdmin {
		return allMenus, nil
	}
	granted := gatewayauth.ParsePermissions(permissionHeader)
	permissionMap := make(map[string]bool, len(granted))
	for code := range granted {
		permissionMap[code] = true
	}
	return s.filterMenusByPermission(allMenus, permissionMap), nil
}

// filterMenusByPermission filters menus by permission.
func (s *MenuUserService) filterMenusByPermission(menus []model.Menu, permissionMap map[string]bool) []model.Menu {
	var filtered []model.Menu

	for _, menu := range menus {
		// Recursively process child menus.
		if len(menu.Children) > 0 {
			menu.Children = s.filterMenusByPermission(menu.Children, permissionMap)
		}

		// Check whether the current menu is visible.
		hasPermission := false
		if menu.Permission == "" {
			// Menus without explicit permissions are visible by default.
			hasPermission = true
		} else if permissionMap[menu.Permission] {
			// The user has the required permission.
			hasPermission = true
		}

		// Keep menus with direct permission or visible children.
		if hasPermission || len(menu.Children) > 0 {
			filtered = append(filtered, menu)
		}
	}

	return filtered
}
