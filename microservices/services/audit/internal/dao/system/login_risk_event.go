package system

import (
	"context"
	"time"

	localmodel "github.com/go-admin-kit/services/audit/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/authz"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/pagination"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

// LoginRiskEventDAO persists abnormal-login events (new IP / new device).
type LoginRiskEventDAO struct {
	db *gorm.DB
}

func NewLoginRiskEventDAO(db *gorm.DB) *LoginRiskEventDAO {
	return &LoginRiskEventDAO{db: db}
}

func (d *LoginRiskEventDAO) dbWithContext(ctx context.Context) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	return d.db.WithContext(ctx)
}

func (d *LoginRiskEventDAO) CreateContext(ctx context.Context, e *localmodel.LoginRiskEvent) error {
	if e != nil {
		e.TenantID = tenant.EnsureID(ctx, e.TenantID)
		return dbscope.Tenant(d.dbWithContext(ctx), uint64(e.TenantID)).Create(e).Error
	}
	return d.dbWithContext(ctx).Create(e).Error
}

// MarkNotifiedContext records that the alert was sent for an event.
func (d *LoginRiskEventDAO) MarkNotifiedContext(ctx context.Context, id uint) error {
	return dbscope.Worker(d.dbWithContext(ctx)).Model(&localmodel.LoginRiskEvent{}).
		Where("id = ?", id).
		Updates(map[string]any{"alerted": true, "notified_at": time.Now()}).Error
}

// MarkProcessedContext marks an event handled by an admin within the caller's tenant.
func (d *LoginRiskEventDAO) MarkProcessedContext(ctx context.Context, id uint, by uint) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	var q *gorm.DB
	if dbscope.IsCrossTenant(ctx) {
		q = dbscope.System(d.dbWithContext(ctx)).Model(&localmodel.LoginRiskEvent{}).Where("id = ?", id)
	} else {
		tid, err := dbscope.RequireTenant(ctx)
		if err != nil {
			return err
		}
		q = dbscope.Tenant(d.dbWithContext(ctx), uint64(tid)).
			Model(&localmodel.LoginRiskEvent{}).
			Where("id = ? AND tenant_id = ?", id, tid)
	}
	return q.Updates(map[string]any{"processed": true, "processed_by": by, "processed_at": time.Now()}).Error
}

// DeleteBeforeContext removes risk events older than the cutoff (background retention worker).
func (d *LoginRiskEventDAO) DeleteBeforeContext(ctx context.Context, before time.Time) (int64, error) {
	res := dbscope.Worker(d.dbWithContext(ctx)).
		Where("created_at < ?", before).
		Delete(&localmodel.LoginRiskEvent{})
	return res.RowsAffected, res.Error
}

type LoginRiskEventFilter struct {
	UserID    uint
	Username  string
	IP        string
	Reason    string
	Processed *bool
	// DataScope matches login-log scoping: department-scoped admins only view users in their scope.
	DataScope authz.UserDataScope
}

func (d *LoginRiskEventDAO) ListContext(ctx context.Context, req pagination.PageRequest, filter LoginRiskEventFilter) ([]localmodel.LoginRiskEvent, int64, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, 0, ctx.Err()
	}
	scopedCtx := authz.EnableDataScope(ctx, filter.DataScope)
	var q *gorm.DB
	if dbscope.IsCrossTenant(ctx) {
		q = dbscope.System(d.dbWithContext(scopedCtx)).Model(&localmodel.LoginRiskEvent{})
	} else {
		tid, err := dbscope.RequireTenant(ctx)
		if err != nil {
			return nil, 0, err
		}
		q = dbscope.Tenant(d.dbWithContext(scopedCtx), uint64(tid)).
			Model(&localmodel.LoginRiskEvent{}).
			Where("tenant_id = ?", tid)
	}
	if filter.UserID > 0 {
		q = q.Where("user_id = ?", filter.UserID)
	}
	if filter.Username != "" {
		q = q.Where("username ILIKE ?", "%"+filter.Username+"%")
	}
	if filter.IP != "" {
		q = q.Where("ip = ?", filter.IP)
	}
	if filter.Reason != "" {
		q = q.Where("reason = ?", filter.Reason)
	}
	if filter.Processed != nil {
		q = q.Where("processed = ?", *filter.Processed)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var events []localmodel.LoginRiskEvent
	if err := q.
		Order("created_at DESC, id DESC").
		Offset((req.Page - 1) * req.PageSize).
		Limit(req.PageSize).
		Find(&events).Error; err != nil {
		return nil, 0, err
	}
	return events, total, nil
}
