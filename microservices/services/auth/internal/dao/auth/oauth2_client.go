package auth

import (
	"context"

	"github.com/go-admin-kit/services/auth/internal/middleware"
	localmodel "github.com/go-admin-kit/services/auth/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

// tenantFromCtx reads the authenticated tenant id from the request context,
// normalizing the empty/zero case to the default tenant (1). auth-service has
// no GORM tenant plugin, so tenant scoping is applied explicitly per query.
func tenantFromCtx(ctx context.Context) uint {
	if ctx == nil {
		return 1
	}
	if v := ctx.Value(middleware.TenantIDContextKey); v != nil {
		if id, ok := v.(uint); ok && id > 0 {
			return id
		}
	}
	return 1
}

func scopeTenantOrSystemDB(db *gorm.DB, ctx context.Context, tid uint) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	if tenant.ScopeDisabled(ctx) || tid == 0 {
		return dbscope.System(db.WithContext(ctx))
	}
	return db.WithContext(tenant.WithContext(ctx, tid))
}

// OAuth2ClientDAO persists registered OAuth2 client applications.
type OAuth2ClientDAO struct {
	db *gorm.DB
}

func NewOAuth2ClientDAO(db *gorm.DB) OAuth2ClientDAO {
	return OAuth2ClientDAO{db: db}
}

func (d OAuth2ClientDAO) dbWithContext(ctx context.Context) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	return d.db.WithContext(ctx)
}

func (d OAuth2ClientDAO) CreateContext(ctx context.Context, client *localmodel.OAuth2Client) error {
	var tid uint
	if client != nil {
		tid = client.TenantID
	}
	return scopeTenantOrSystemDB(d.db, ctx, tid).Create(client).Error
}

func (d OAuth2ClientDAO) UpdateContext(ctx context.Context, client *localmodel.OAuth2Client) error {
	var tid uint
	if client != nil {
		tid = client.TenantID
	}
	return scopeTenantOrSystemDB(d.db, ctx, tid).Save(client).Error
}

// GetByClientIDContext looks up a client globally by client_id, WITHOUT tenant
// scoping. This is the single deliberate exception: the token endpoint has no
// tenant context and must resolve the tenant from the client row itself.
func (d OAuth2ClientDAO) GetByClientIDContext(ctx context.Context, clientID string) (*localmodel.OAuth2Client, error) {
	var client localmodel.OAuth2Client
	err := dbscope.System(d.dbWithContext(ctx)).Where("client_id = ?", clientID).First(&client).Error
	if err != nil {
		return nil, err
	}
	return &client, nil
}

// GetByIDContext fetches a client scoped to the caller's tenant (management API).
func (d OAuth2ClientDAO) GetByIDContext(ctx context.Context, id uint) (*localmodel.OAuth2Client, error) {
	tid := tenantFromCtx(ctx)
	var client localmodel.OAuth2Client
	err := scopeTenantOrSystemDB(d.db, ctx, tid).
		Where("id = ? AND tenant_id = ?", id, tid).
		First(&client).Error
	if err != nil {
		return nil, err
	}
	return &client, nil
}

// ListContext returns tenant-scoped clients with optional keyword filter.
func (d OAuth2ClientDAO) ListContext(ctx context.Context, keyword string, page, pageSize int) ([]localmodel.OAuth2Client, int64, error) {
	tid := tenantFromCtx(ctx)
	query := scopeTenantOrSystemDB(d.db, ctx, tid).Model(&localmodel.OAuth2Client{}).Where("tenant_id = ?", tid)
	if keyword != "" {
		like := "%" + keyword + "%"
		query = query.Where("name LIKE ? OR client_id LIKE ?", like, like)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var clients []localmodel.OAuth2Client
	err := query.Order("id DESC").
		Offset((page - 1) * pageSize).Limit(pageSize).
		Find(&clients).Error
	return clients, total, err
}

func (d OAuth2ClientDAO) DeleteContext(ctx context.Context, id uint) (int64, error) {
	tid := tenantFromCtx(ctx)
	result := scopeTenantOrSystemDB(d.db, ctx, tid).
		Where("id = ? AND tenant_id = ?", id, tid).
		Delete(&localmodel.OAuth2Client{})
	return result.RowsAffected, result.Error
}
