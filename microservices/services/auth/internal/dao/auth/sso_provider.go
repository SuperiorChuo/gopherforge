package auth

import (
	"context"

	localmodel "github.com/go-admin-kit/services/auth/internal/model"
	"gorm.io/gorm"
)

// SSOProviderDAO persists tenant-scoped external OIDC/OAuth2 IdP configurations.
type SSOProviderDAO struct {
	db *gorm.DB
}

func NewSSOProviderDAO(db *gorm.DB) SSOProviderDAO {
	return SSOProviderDAO{db: db}
}

func (d SSOProviderDAO) dbWithContext(ctx context.Context) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	return d.db.WithContext(ctx)
}

func (d SSOProviderDAO) CreateContext(ctx context.Context, p *localmodel.AuthIdentityProvider) error {
	return d.dbWithContext(ctx).Create(p).Error
}

func (d SSOProviderDAO) UpdateContext(ctx context.Context, p *localmodel.AuthIdentityProvider) error {
	return d.dbWithContext(ctx).Save(p).Error
}

// GetByIDContext loads a provider scoped to the caller's tenant.
func (d SSOProviderDAO) GetByIDContext(ctx context.Context, id uint) (*localmodel.AuthIdentityProvider, error) {
	var p localmodel.AuthIdentityProvider
	err := d.dbWithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tenantFromCtx(ctx)).
		First(&p).Error
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// GetByTenantSlugContext loads a provider by (tenant_id, slug) for login flows.
func (d SSOProviderDAO) GetByTenantSlugContext(ctx context.Context, tenantID uint, slug string) (*localmodel.AuthIdentityProvider, error) {
	if tenantID == 0 {
		tenantID = 1
	}
	var p localmodel.AuthIdentityProvider
	err := d.dbWithContext(ctx).
		Where("tenant_id = ? AND slug = ?", tenantID, slug).
		First(&p).Error
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// ListContext returns paginated tenant-scoped providers with optional keyword search.
func (d SSOProviderDAO) ListContext(ctx context.Context, keyword string, page, pageSize int) ([]localmodel.AuthIdentityProvider, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	query := d.dbWithContext(ctx).Model(&localmodel.AuthIdentityProvider{}).
		Where("tenant_id = ?", tenantFromCtx(ctx))
	if keyword != "" {
		like := "%" + keyword + "%"
		query = query.Where("name LIKE ? OR slug LIKE ? OR provider_type LIKE ?", like, like, like)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []localmodel.AuthIdentityProvider
	err := query.Order("sort_order ASC, id DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&list).Error
	return list, total, err
}

// ListEnabledByTenantContext returns enabled providers for a tenant's login screen (capped at 50).
func (d SSOProviderDAO) ListEnabledByTenantContext(ctx context.Context, tenantID uint) ([]localmodel.AuthIdentityProvider, error) {
	if tenantID == 0 {
		tenantID = 1
	}
	var list []localmodel.AuthIdentityProvider
	err := d.dbWithContext(ctx).
		Where("tenant_id = ? AND enabled = ?", tenantID, true).
		Order("sort_order ASC, id ASC").
		Limit(50).
		Find(&list).Error
	return list, err
}

func (d SSOProviderDAO) DeleteContext(ctx context.Context, id uint) (int64, error) {
	res := d.dbWithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tenantFromCtx(ctx)).
		Delete(&localmodel.AuthIdentityProvider{})
	return res.RowsAffected, res.Error
}
