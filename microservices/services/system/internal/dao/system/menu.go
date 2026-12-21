package system

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/go-admin-kit/services/shared/pkg/audittrail"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/fullread"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-admin-kit/services/shared/pkg/pagination"
)

type MenuDAO struct {
	db *gorm.DB
}

func NewMenuDAO(db *gorm.DB) *MenuDAO {
	return &MenuDAO{db: db}
}

func (d *MenuDAO) dbWithContext(ctx context.Context) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	return dbscope.System(d.db.WithContext(ctx))
}

var ErrMenuHasChildren = errors.New("cannot delete menu with children")

func (d *MenuDAO) GetMenuByIDContext(ctx context.Context, id uint) (*model.Menu, error) {
	var menu model.Menu
	result := d.dbWithContext(ctx).First(&menu, id)
	return &menu, result.Error
}

func (d *MenuDAO) GetMenuListContext(ctx context.Context, req pagination.PageRequest, keyword string, status *int8) ([]model.Menu, int64, error) {
	var menus []model.Menu
	var total int64

	query := d.dbWithContext(ctx).Model(&model.Menu{})
	if keyword != "" {
		query = query.Where("name LIKE ? OR title LIKE ? OR path LIKE ?",
			"%"+keyword+"%", "%"+keyword+"%", "%"+keyword+"%")
	}
	if status != nil {
		query = query.Where("status = ?", *status)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	result := query.Scopes(pagination.Paginate(req)).
		Order("parent_id ASC, sort ASC, created_at ASC").
		Find(&menus)

	return menus, total, result.Error
}

var (
	enabledMenuTreeCacheMu        sync.RWMutex
	enabledMenuTreeCacheDB        *gorm.DB
	enabledMenuTreeCache          []model.Menu
	enabledMenuTreeCacheExpiresAt time.Time
)

const enabledMenuTreeCacheTTL = 30 * time.Second

// InvalidateEnabledMenuTreeCache clears the in-process enabled menu tree cache.
func InvalidateEnabledMenuTreeCache() {
	enabledMenuTreeCacheMu.Lock()
	enabledMenuTreeCacheDB = nil
	enabledMenuTreeCache = nil
	enabledMenuTreeCacheExpiresAt = time.Time{}
	enabledMenuTreeCacheMu.Unlock()
}

func cloneMenuSlice(src []model.Menu) []model.Menu {
	if len(src) == 0 {
		return []model.Menu{}
	}
	dst := make([]model.Menu, len(src))
	for i := range src {
		dst[i] = src[i]
		dst[i].Children = cloneMenuSlice(src[i].Children)
	}
	return dst
}

// GetEnabledMenuTreeLightContext returns enabled menus without preloading the
// Permissions association (unused by MenuUserService) and caches the tree for 30s.
func (d *MenuDAO) GetEnabledMenuTreeLightContext(ctx context.Context) ([]model.Menu, error) {
	now := time.Now()
	enabledMenuTreeCacheMu.RLock()
	if enabledMenuTreeCache != nil && enabledMenuTreeCacheDB == d.db && now.Before(enabledMenuTreeCacheExpiresAt) {
		cached := cloneMenuSlice(enabledMenuTreeCache)
		enabledMenuTreeCacheMu.RUnlock()
		return cached, nil
	}
	enabledMenuTreeCacheMu.RUnlock()

	menus, err := fullread.All[model.Menu](
		d.dbWithContext(ctx).Model(&model.Menu{}).
			Where("status = ?", int8(1)).
			Order("parent_id ASC, sort ASC, created_at ASC"),
	)
	if err != nil {
		return nil, err
	}
	tree := buildMenuTree(menus, 0)
	enabledMenuTreeCacheMu.Lock()
	enabledMenuTreeCacheDB = d.db
	enabledMenuTreeCache = cloneMenuSlice(tree)
	enabledMenuTreeCacheExpiresAt = time.Now().Add(enabledMenuTreeCacheTTL)
	enabledMenuTreeCacheMu.Unlock()
	return tree, nil
}

func (d *MenuDAO) GetMenuTreeContext(ctx context.Context, status *int8) ([]model.Menu, error) {
	var menus []model.Menu
	err := d.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := tx.Model(&model.Menu{})
		if status != nil {
			query = query.Where("status = ?", *status)
		}
		var err error
		menus, err = fullread.All[model.Menu](query.Order("parent_id ASC, sort ASC, created_at ASC"))
		if err != nil {
			return err
		}
		// Reload only bounded primary-key sets for GORM's association loader.
		// Both phases share the same snapshot. Copy associations back by ID so
		// the original tree order is independent of the reload query's order.
		// The number of associated permissions per menu is NOT capped.
		for start := 0; start < len(menus); start += fullread.BatchSize {
			end := min(start+fullread.BatchSize, len(menus))
			ids := make([]uint, 0, end-start)
			for _, menu := range menus[start:end] {
				ids = append(ids, menu.ID)
			}
			var page []model.Menu
			if err := tx.Where("id IN ?", ids).Limit(len(ids)).Preload("Permissions").Find(&page).Error; err != nil {
				return err
			}
			if len(page) != len(ids) {
				return errors.New("menu tree changed within read snapshot")
			}
			permissions := make(map[uint][]model.Permission, len(page))
			for _, menu := range page {
				permissions[menu.ID] = menu.Permissions
			}
			for i := start; i < end; i++ {
				menus[i].Permissions = permissions[menus[i].ID]
			}
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	return buildMenuTree(menus, 0), nil
}

func buildMenuTree(menus []model.Menu, rootParentID uint) []model.Menu {
	if len(menus) == 0 {
		return nil
	}
	childrenByParent := make(map[uint][]model.Menu, len(menus))
	for i := range menus {
		childrenByParent[menus[i].ParentID] = append(childrenByParent[menus[i].ParentID], menus[i])
	}
	var attach func(parentID uint) []model.Menu
	attach = func(parentID uint) []model.Menu {
		nodes := childrenByParent[parentID]
		if len(nodes) == 0 {
			return nil
		}
		out := make([]model.Menu, len(nodes))
		for i, node := range nodes {
			children := attach(node.ID)
			if children == nil {
				node.Children = []model.Menu{}
			} else {
				node.Children = children
			}
			out[i] = node
		}
		return out
	}
	return attach(rootParentID)
}

func (d *MenuDAO) CreateMenuContext(ctx context.Context, menu *model.Menu) error {
	err := d.dbWithContext(ctx).Create(menu).Error
	if err == nil {
		InvalidateEnabledMenuTreeCache()
	}
	return err
}

func (d *MenuDAO) UpdateMenuContext(ctx context.Context, menu *model.Menu) error {
	err := d.dbWithContext(ctx).Save(menu).Error
	if err == nil {
		InvalidateEnabledMenuTreeCache()
	}
	return err
}

func (d *MenuDAO) DeleteMenuContext(ctx context.Context, id uint) error {
	err := d.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&model.Menu{}).Where("parent_id = ?", id).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return ErrMenuHasChildren
		}

		if err := tx.Where("menu_id = ?", id).Delete(&model.MenuPermission{}).Error; err != nil {
			return err
		}

		return tx.Delete(&model.Menu{}, id).Error
	})
	if err == nil {
		InvalidateEnabledMenuTreeCache()
	}
	return err
}

func (d *MenuDAO) AssignPermissionsContext(ctx context.Context, menuID uint, permissionIDs []uint) error {
	return d.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		before := make([]uint, 0)
		if err := tx.Model(&model.MenuPermission{}).Where("menu_id = ?", menuID).Pluck("permission_id", &before).Error; err != nil {
			return err
		}

		if err := tx.Where("menu_id = ?", menuID).Delete(&model.MenuPermission{}).Error; err != nil {
			return err
		}

		if len(permissionIDs) > 0 {
			menuPermissions := make([]model.MenuPermission, 0, len(permissionIDs))
			for _, permissionID := range permissionIDs {
				menuPermissions = append(menuPermissions, model.MenuPermission{
					MenuID:       menuID,
					PermissionID: permissionID,
				})
			}
			if err := tx.Create(&menuPermissions).Error; err != nil {
				return err
			}
		}
		return audittrail.RecordAssociation(ctx, tx, audittrail.RecordAssociationRequest{
			TargetType:    "menu_permissions",
			TargetID:      fmt.Sprint(menuID),
			Action:        "update",
			FixedTenantID: 1, // 菜单平台归属，循 MenuTarget 先例
			Before:        map[string]any{"permission_ids": append([]uint{}, before...)},
			After:         map[string]any{"permission_ids": append([]uint{}, permissionIDs...)},
			Summary:       fmt.Sprintf("update menu %d permissions", menuID),
		})
	})
}
