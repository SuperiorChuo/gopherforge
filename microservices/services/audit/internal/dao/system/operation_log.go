package system

import (
	"context"
	"time"

	"gorm.io/gorm"

	localmodel "github.com/go-admin-kit/services/audit/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/authz"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/pagination"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

type OperationLogDAO struct {
	db *gorm.DB
}

func NewOperationLogDAO(db *gorm.DB) *OperationLogDAO {
	return &OperationLogDAO{db: db}
}

func (d *OperationLogDAO) dbWithContext(ctx context.Context) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	if dbscope.IsCrossTenant(ctx) {
		return dbscope.Worker(d.db.WithContext(ctx))
	}
	return dbscope.Tenant(d.db.WithContext(ctx), uint64(tenant.FromContextOrDefault(ctx)))
}

func (d *OperationLogDAO) CreateLogContext(ctx context.Context, log *localmodel.OperationLog) error {
	if log != nil {
		log.TenantID = tenant.EnsureID(ctx, log.TenantID)
	}
	return dbscope.Worker(d.dbWithContext(ctx)).Create(log).Error
}

const operationLogInsertChunkSize = 100

// CreateLogsContext persists a batch of operation logs in multi-row INSERTs.
func (d *OperationLogDAO) CreateLogsContext(ctx context.Context, logs []*localmodel.OperationLog) error {
	if len(logs) == 0 {
		return nil
	}
	if len(logs) == 1 {
		return d.CreateLogContext(ctx, logs[0])
	}
	for _, log := range logs {
		if log != nil {
			log.TenantID = tenant.EnsureID(ctx, log.TenantID)
		}
	}
	return dbscope.Worker(d.dbWithContext(ctx)).CreateInBatches(logs, operationLogInsertChunkSize).Error
}

func (d *OperationLogDAO) GetLogByIDContext(ctx context.Context, id uint) (*localmodel.OperationLog, error) {
	var log localmodel.OperationLog
	query := tenant.ApplyFilter(d.dbWithContext(authz.DisableDataScope(ctx)).Model(&localmodel.OperationLog{}), ctx)
	result := query.Where("id = ?", id).First(&log)
	return &log, result.Error
}

func (d *OperationLogDAO) GetLogByIDInScopeContext(ctx context.Context, id uint, dataScope authz.UserDataScope) (*localmodel.OperationLog, error) {
	var log localmodel.OperationLog
	query := tenant.ApplyFilter(d.dbWithContext(authz.EnableDataScope(ctx, dataScope)).Model(&localmodel.OperationLog{}), ctx)
	result := query.Where("id = ?", id).First(&log)
	return &log, result.Error
}

func (d *OperationLogDAO) GetLogListContext(
	ctx context.Context,
	req pagination.PageRequest,
	userID *uint,
	username, actorType, actorID, requestID, method, path, module, action string,
	status *int,
	startTime, endTime *time.Time,
	dataScope authz.UserDataScope,
) ([]localmodel.OperationLog, int64, error) {
	var logs []localmodel.OperationLog
	var total int64

	query := tenant.ApplyFilter(d.dbWithContext(authz.EnableDataScope(ctx, dataScope)).Model(&localmodel.OperationLog{}), ctx)
	query = applyOperationLogFilters(query, userID, username, actorType, actorID, requestID, method, path, module, action, status, startTime, endTime)

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// Omit large request/response text columns on list queries (fetched by ID on detail).
	result := query.
		Omit("request_body", "response_body").
		Scopes(pagination.Paginate(req)).
		Order("created_at DESC").
		Find(&logs)

	return logs, total, result.Error
}

func applyOperationLogFilters(
	query *gorm.DB,
	userID *uint,
	username, actorType, actorID, requestID, method, path, module, action string,
	status *int,
	startTime, endTime *time.Time,
) *gorm.DB {
	if userID != nil {
		query = query.Where("user_id = ?", *userID)
	}
	if username != "" {
		query = query.Where("username LIKE ?", "%"+username+"%")
	}
	if actorType != "" {
		query = query.Where("actor_type = ?", actorType)
	}
	if actorID != "" {
		query = query.Where("actor_id LIKE ?", "%"+actorID+"%")
	}
	if requestID != "" {
		query = query.Where("request_id = ?", requestID)
	}
	if method != "" {
		query = query.Where("method = ?", method)
	}
	if path != "" {
		query = query.Where("path LIKE ?", "%"+path+"%")
	}
	if module != "" {
		query = query.Where("module = ?", module)
	}
	if action != "" {
		query = query.Where("action LIKE ?", "%"+action+"%")
	}
	if status != nil {
		query = query.Where("status = ?", *status)
	}
	return applyTimeRange(query, startTime, endTime)
}

func (d *OperationLogDAO) DeleteLogsBeforeContext(ctx context.Context, before time.Time) (int64, error) {
	query := tenant.ApplyFilter(d.dbWithContext(ctx).Model(&localmodel.OperationLog{}), ctx)
	result := query.Where("created_at < ?", before).Delete(&localmodel.OperationLog{})
	return result.RowsAffected, result.Error
}

// DeleteLogsAllTenantsBeforeContext deletes operation logs before the cutoff across all tenants.
// Reserved for the background retention worker: it explicitly opts into dbscope.Worker
// so cross-tenant cleanup is auditable and never silently degrades to a single tenant.
// Request paths must use tenant-scoped DeleteLogsBeforeContext instead.
func (d *OperationLogDAO) DeleteLogsAllTenantsBeforeContext(ctx context.Context, before time.Time) (int64, error) {
	result := dbscope.Worker(d.dbWithContext(ctx)).Where("created_at < ?", before).Delete(&localmodel.OperationLog{})
	return result.RowsAffected, result.Error
}

func (d *OperationLogDAO) DeleteLogsBeforeInScopeContext(ctx context.Context, before time.Time, dataScope authz.UserDataScope) (int64, error) {
	query := tenant.ApplyFilter(d.dbWithContext(ctx).Model(&localmodel.OperationLog{}), ctx).Where("created_at < ?", before)
	query = authz.ApplyOwnerScope(query, dataScope, "user_id")
	result := query.Delete(&localmodel.OperationLog{})
	return result.RowsAffected, result.Error
}

func (d *OperationLogDAO) GetLogStatsContext(ctx context.Context, startTime, endTime *time.Time) (*LogStats, error) {
	return d.getLogStatsContext(authz.DisableDataScope(ctx), startTime, endTime)
}

func (d *OperationLogDAO) GetLogStatsInScopeContext(ctx context.Context, startTime, endTime *time.Time, dataScope authz.UserDataScope) (*LogStats, error) {
	return d.getLogStatsContext(authz.EnableDataScope(ctx, dataScope), startTime, endTime)
}

func (d *OperationLogDAO) getLogStatsContext(ctx context.Context, startTime, endTime *time.Time) (*LogStats, error) {
	stats := &LogStats{ByModule: map[string]int64{}, ByMethod: map[string]int64{}}
	base := func() *gorm.DB {
		return tenant.ApplyFilter(d.dbWithContext(ctx).Model(&localmodel.OperationLog{}), ctx)
	}

	query := applyTimeRange(base(), startTime, endTime)
	if err := query.Count(&stats.Total).Error; err != nil {
		return nil, err
	}

	var moduleStats []struct {
		Module string `json:"module"`
		Count  int64  `json:"count"`
	}
	if err := applyTimeRange(base(), startTime, endTime).
		Select("module, count(*) as count").
		Group("module").
		Find(&moduleStats).Error; err != nil {
		return nil, err
	}
	for _, s := range moduleStats {
		stats.ByModule[s.Module] = s.Count
	}

	var methodStats []struct {
		Method string `json:"method"`
		Count  int64  `json:"count"`
	}
	if err := applyTimeRange(base(), startTime, endTime).
		Select("method, count(*) as count").
		Group("method").
		Find(&methodStats).Error; err != nil {
		return nil, err
	}
	for _, s := range methodStats {
		stats.ByMethod[s.Method] = s.Count
	}

	if err := applyTimeRange(base(), startTime, endTime).
		Where("status >= 400").
		Count(&stats.ErrorCount).Error; err != nil {
		return nil, err
	}

	return stats, nil
}

func applyTimeRange(query *gorm.DB, startTime, endTime *time.Time) *gorm.DB {
	if startTime != nil {
		query = query.Where("created_at >= ?", *startTime)
	}
	if endTime != nil {
		query = query.Where("created_at <= ?", *endTime)
	}
	return query
}

type LogStats struct {
	Total      int64            `json:"total"`
	ByModule   map[string]int64 `json:"by_module"`
	ByMethod   map[string]int64 `json:"by_method"`
	ErrorCount int64            `json:"error_count"`
}
