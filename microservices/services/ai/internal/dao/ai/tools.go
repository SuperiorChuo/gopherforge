package ai

import (
	"context"

	"gorm.io/gorm"

	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

// MCPServerDAO persists tenant MCP server definitions.
type MCPServerDAO struct {
	db *gorm.DB
}

func NewMCPServerDAO(db *gorm.DB) *MCPServerDAO {
	return &MCPServerDAO{db: db}
}

func (d *MCPServerDAO) dbWithContext(ctx context.Context) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	return d.db.WithContext(ctx)
}

func (d *MCPServerDAO) ListContext(ctx context.Context) ([]localmodel.AIMCPServer, error) {
	var rows []localmodel.AIMCPServer
	err := d.dbWithContext(ctx).
		Where("tenant_id = ?", tenant.FromContextOrDefault(ctx)).
		Order("id DESC").
		Limit(200).
		Find(&rows).Error
	return rows, err
}

func (d *MCPServerDAO) ListEnabledContext(ctx context.Context) ([]localmodel.AIMCPServer, error) {
	var rows []localmodel.AIMCPServer
	err := d.dbWithContext(ctx).
		Where("tenant_id = ? AND enabled = ?", tenant.FromContextOrDefault(ctx), true).
		Order("id ASC").
		Limit(200).
		Find(&rows).Error
	return rows, err
}

func (d *MCPServerDAO) GetContext(ctx context.Context, id uint) (*localmodel.AIMCPServer, error) {
	var row localmodel.AIMCPServer
	err := d.dbWithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tenant.FromContextOrDefault(ctx)).
		First(&row).Error
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (d *MCPServerDAO) CreateContext(ctx context.Context, row *localmodel.AIMCPServer) error {
	return d.dbWithContext(ctx).Create(row).Error
}

func (d *MCPServerDAO) UpdateContext(ctx context.Context, row *localmodel.AIMCPServer) error {
	res := d.dbWithContext(ctx).
		Model(&localmodel.AIMCPServer{}).
		Where("id = ? AND tenant_id = ?", row.ID, tenant.FromContextOrDefault(ctx)).
		Select("name", "transport", "endpoint", "headers_json", "auth_token", "auth_token_iv", "enabled", "cached_tools", "last_synced_at", "last_error", "updated_at").
		Updates(row)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (d *MCPServerDAO) DeleteContext(ctx context.Context, id uint) error {
	res := d.dbWithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tenant.FromContextOrDefault(ctx)).
		Delete(&localmodel.AIMCPServer{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// CustomToolDAO persists tenant-defined HTTP/Webhook tools.
type CustomToolDAO struct {
	db *gorm.DB
}

func NewCustomToolDAO(db *gorm.DB) *CustomToolDAO {
	return &CustomToolDAO{db: db}
}

func (d *CustomToolDAO) dbWithContext(ctx context.Context) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	return d.db.WithContext(ctx)
}

func (d *CustomToolDAO) ListContext(ctx context.Context) ([]localmodel.AICustomTool, error) {
	var rows []localmodel.AICustomTool
	err := d.dbWithContext(ctx).
		Where("tenant_id = ?", tenant.FromContextOrDefault(ctx)).
		Order("id DESC").
		Limit(200).
		Find(&rows).Error
	return rows, err
}

func (d *CustomToolDAO) ListEnabledContext(ctx context.Context) ([]localmodel.AICustomTool, error) {
	var rows []localmodel.AICustomTool
	err := d.dbWithContext(ctx).
		Where("tenant_id = ? AND enabled = ?", tenant.FromContextOrDefault(ctx), true).
		Order("id ASC").
		Limit(200).
		Find(&rows).Error
	return rows, err
}

func (d *CustomToolDAO) GetContext(ctx context.Context, id uint) (*localmodel.AICustomTool, error) {
	var row localmodel.AICustomTool
	err := d.dbWithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tenant.FromContextOrDefault(ctx)).
		First(&row).Error
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (d *CustomToolDAO) GetByNameContext(ctx context.Context, name string) (*localmodel.AICustomTool, error) {
	var row localmodel.AICustomTool
	err := d.dbWithContext(ctx).
		Where("tenant_id = ? AND name = ? AND enabled = ?", tenant.FromContextOrDefault(ctx), name, true).
		First(&row).Error
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (d *CustomToolDAO) CreateContext(ctx context.Context, row *localmodel.AICustomTool) error {
	return d.dbWithContext(ctx).Create(row).Error
}

func (d *CustomToolDAO) UpdateContext(ctx context.Context, row *localmodel.AICustomTool) error {
	res := d.dbWithContext(ctx).
		Model(&localmodel.AICustomTool{}).
		Where("id = ? AND tenant_id = ?", row.ID, tenant.FromContextOrDefault(ctx)).
		Select("name", "description", "method", "endpoint", "headers_json", "input_schema", "timeout_sec", "requires_approval", "enabled", "updated_at").
		Updates(row)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (d *CustomToolDAO) DeleteContext(ctx context.Context, id uint) error {
	res := d.dbWithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tenant.FromContextOrDefault(ctx)).
		Delete(&localmodel.AICustomTool{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}
