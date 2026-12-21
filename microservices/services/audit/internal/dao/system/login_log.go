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

type LoginLogDAO struct {
	db *gorm.DB
}

func NewLoginLogDAO(db *gorm.DB) *LoginLogDAO {
	return &LoginLogDAO{db: db}
}

func (d *LoginLogDAO) dbWithContext(ctx context.Context) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	if dbscope.IsCrossTenant(ctx) {
		return dbscope.Worker(d.db.WithContext(ctx))
	}
	return dbscope.Tenant(d.db.WithContext(ctx), uint64(tenant.FromContextOrDefault(ctx)))
}

func (d *LoginLogDAO) CreateContext(ctx context.Context, log *localmodel.LoginLog) error {
	if log != nil {
		log.TenantID = tenant.EnsureID(ctx, log.TenantID)
		if ctx == nil {
			ctx = context.Background()
		}
		if dbscope.IsCrossTenant(ctx) {
			return dbscope.Worker(d.db.WithContext(ctx)).Create(log).Error
		}
		return d.db.WithContext(tenant.WithContext(ctx, log.TenantID)).Create(log).Error
	}
	return d.dbWithContext(ctx).Create(log).Error
}

func (d *LoginLogDAO) GetByIDContext(ctx context.Context, id uint) (*localmodel.LoginLog, error) {
	var log localmodel.LoginLog
	query := tenant.ApplyFilter(d.dbWithContext(authz.DisableDataScope(ctx)).Model(&localmodel.LoginLog{}), ctx)
	result := query.Where("id = ?", id).First(&log)
	return &log, result.Error
}

func (d *LoginLogDAO) GetListContext(
	ctx context.Context,
	req pagination.PageRequest,
	userID *uint,
	username, ip string,
	status *int8,
	loginType *int8,
	startTime, endTime *time.Time,
	dataScope authz.UserDataScope,
) ([]localmodel.LoginLog, int64, error) {
	var logs []localmodel.LoginLog
	var total int64

	query := tenant.ApplyFilter(d.dbWithContext(authz.EnableDataScope(ctx, dataScope)).Model(&localmodel.LoginLog{}), ctx)
	query = applyLoginLogFilters(query, userID, username, ip, status, loginType, startTime, endTime)

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	result := query.
		Scopes(pagination.Paginate(req)).
		Order("created_at DESC").
		Find(&logs)

	return logs, total, result.Error
}

func applyLoginLogFilters(query *gorm.DB, userID *uint, username, ip string, status *int8, loginType *int8, startTime, endTime *time.Time) *gorm.DB {
	if userID != nil {
		query = query.Where("user_id = ?", *userID)
	}
	if username != "" {
		query = query.Where("username LIKE ?", "%"+username+"%")
	}
	if ip != "" {
		query = query.Where("ip LIKE ?", "%"+ip+"%")
	}
	if status != nil {
		query = query.Where("status = ?", *status)
	}
	if loginType != nil {
		query = query.Where("login_type = ?", *loginType)
	}
	return applyTimeRange(query, startTime, endTime)
}

func (d *LoginLogDAO) GetUserLastLoginContext(ctx context.Context, userID uint) (*localmodel.LoginLog, error) {
	var log localmodel.LoginLog
	query := tenant.ApplyFilter(d.dbWithContext(authz.DisableDataScope(ctx)).Model(&localmodel.LoginLog{}), ctx)
	result := query.Where("user_id = ? AND status = 1", userID).
		Order("created_at DESC").
		First(&log)
	return &log, result.Error
}

func (d *LoginLogDAO) GetUserLoginCountContext(ctx context.Context, userID uint, startTime, endTime *time.Time) (int64, error) {
	var count int64
	query := tenant.ApplyFilter(
		d.dbWithContext(authz.DisableDataScope(ctx)).Model(&localmodel.LoginLog{}),
		ctx,
	).Where("user_id = ? AND status = 1", userID)
	query = applyTimeRange(query, startTime, endTime)
	err := query.Count(&count).Error
	return count, err
}

func (d *LoginLogDAO) GetFailedLoginCountContext(ctx context.Context, username, ip string, since time.Time) (int64, error) {
	var count int64
	query := tenant.ApplyFilter(
		d.dbWithContext(authz.DisableDataScope(ctx)).Model(&localmodel.LoginLog{}),
		ctx,
	).Where("status = 0 AND created_at >= ?", since)
	if username != "" {
		query = query.Where("username = ?", username)
	}
	if ip != "" {
		query = query.Where("ip = ?", ip)
	}
	err := query.Count(&count).Error
	return count, err
}

func (d *LoginLogDAO) DeleteBeforeContext(ctx context.Context, before time.Time) (int64, error) {
	query := tenant.ApplyFilter(d.dbWithContext(ctx).Model(&localmodel.LoginLog{}), ctx)
	result := query.Where("created_at < ?", before).Delete(&localmodel.LoginLog{})
	return result.RowsAffected, result.Error
}

// DeleteAllTenantsBeforeContext deletes login logs before the cutoff across all tenants.
// Reserved for the background retention worker: it explicitly opts into dbscope.Worker
// so cross-tenant cleanup is auditable and never silently degrades to a single tenant.
// Request paths must use tenant-scoped DeleteBeforeContext instead.
func (d *LoginLogDAO) DeleteAllTenantsBeforeContext(ctx context.Context, before time.Time) (int64, error) {
	result := dbscope.Worker(d.dbWithContext(ctx)).Where("created_at < ?", before).Delete(&localmodel.LoginLog{})
	return result.RowsAffected, result.Error
}

func (d *LoginLogDAO) GetStatsContext(ctx context.Context, startTime, endTime *time.Time) (*LoginLogStats, error) {
	return d.getStatsContext(authz.DisableDataScope(ctx), startTime, endTime)
}

func (d *LoginLogDAO) GetStatsInScopeContext(ctx context.Context, startTime, endTime *time.Time, dataScope authz.UserDataScope) (*LoginLogStats, error) {
	return d.getStatsContext(authz.EnableDataScope(ctx, dataScope), startTime, endTime)
}

func (d *LoginLogDAO) getStatsContext(ctx context.Context, startTime, endTime *time.Time) (*LoginLogStats, error) {
	stats := &LoginLogStats{ByDevice: map[string]int64{}, ByBrowser: map[string]int64{}}
	base := func() *gorm.DB {
		return tenant.ApplyFilter(d.dbWithContext(ctx).Model(&localmodel.LoginLog{}), ctx)
	}

	if err := applyTimeRange(base(), startTime, endTime).Count(&stats.Total).Error; err != nil {
		return nil, err
	}

	if err := applyTimeRange(base().Where("status = 1"), startTime, endTime).Count(&stats.Success).Error; err != nil {
		return nil, err
	}
	stats.Failed = stats.Total - stats.Success

	today := time.Now().Truncate(24 * time.Hour)
	if err := base().
		Where("status = 1 AND created_at >= ?", today).
		Distinct("user_id").
		Count(&stats.TodayUsers).Error; err != nil {
		return nil, err
	}

	var deviceStats []struct {
		Device string `json:"device"`
		Count  int64  `json:"count"`
	}
	if err := applyTimeRange(base().Where("status = 1"), startTime, endTime).
		Select("device, COUNT(*) as count").
		Group("device").
		Find(&deviceStats).Error; err != nil {
		return nil, err
	}
	for _, s := range deviceStats {
		stats.ByDevice[s.Device] = s.Count
	}

	var browserStats []struct {
		Browser string `json:"browser"`
		Count   int64  `json:"count"`
	}
	if err := applyTimeRange(base().Where("status = 1"), startTime, endTime).
		Select("browser, COUNT(*) as count").
		Group("browser").
		Find(&browserStats).Error; err != nil {
		return nil, err
	}
	for _, s := range browserStats {
		stats.ByBrowser[s.Browser] = s.Count
	}

	return stats, nil
}

type LoginLogStats struct {
	Total      int64            `json:"total"`
	Success    int64            `json:"success"`
	Failed     int64            `json:"failed"`
	TodayUsers int64            `json:"today_users"`
	ByDevice   map[string]int64 `json:"by_device"`
	ByBrowser  map[string]int64 `json:"by_browser"`
}

type LoginTrendItem struct {
	Date    string `json:"date"`
	Count   int64  `json:"count"`
	Success int64  `json:"success"`
	Failed  int64  `json:"failed"`
}

// LoginGeoItem is one login geo bucket aggregated by raw location.
type LoginGeoItem struct {
	Location string `json:"location"`
	Total    int64  `json:"total"`
	Success  int64  `json:"success"`
	Failed   int64  `json:"failed"`
}

// GetGeoDistributionInScopeContext counts logins grouped by raw location within the
// time range and data scope; province/city parsing is left to the service layer.
func (d *LoginLogDAO) GetGeoDistributionInScopeContext(ctx context.Context, startTime, endTime *time.Time, dataScope authz.UserDataScope) ([]LoginGeoItem, error) {
	ctx = authz.EnableDataScope(ctx, dataScope)
	var items []LoginGeoItem
	query := tenant.ApplyFilter(d.dbWithContext(ctx).Model(&localmodel.LoginLog{}), ctx)
	query = applyTimeRange(query, startTime, endTime)
	err := query.
		Select("location, COUNT(*) AS total, SUM(CASE WHEN status = 1 THEN 1 ELSE 0 END) AS success, SUM(CASE WHEN status <> 1 THEN 1 ELSE 0 END) AS failed").
		Group("location").
		Order("total DESC").
		Find(&items).Error
	return items, err
}

func (d *LoginLogDAO) GetLoginTrendContext(ctx context.Context, days int) ([]LoginTrendItem, error) {
	return d.getLoginTrendContext(authz.DisableDataScope(ctx), days)
}

func (d *LoginLogDAO) GetLoginTrendInScopeContext(ctx context.Context, days int, dataScope authz.UserDataScope) ([]LoginTrendItem, error) {
	return d.getLoginTrendContext(authz.EnableDataScope(ctx, dataScope), days)
}

func (d *LoginLogDAO) getLoginTrendContext(ctx context.Context, days int) ([]LoginTrendItem, error) {
	now := time.Now()
	startOfWindow := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, -(days - 1))
	endOfWindow := startOfWindow.AddDate(0, 0, days)

	// Single GROUP BY over the full window (replaces per-day count loops).
	// date_trunc follows the session timezone (DSN sets TimeZone=Asia/Shanghai),
	// matching local day boundaries; missing days are zero-filled in memory.
	var rows []struct {
		Day     time.Time
		Total   int64
		Success int64
	}
	if err := tenant.ApplyFilter(d.dbWithContext(ctx).Model(&localmodel.LoginLog{}), ctx).
		Where("created_at >= ? AND created_at < ?", startOfWindow, endOfWindow).
		Select("date_trunc('day', created_at) AS day, COUNT(*) AS total, SUM(CASE WHEN status = 1 THEN 1 ELSE 0 END) AS success").
		Group("day").
		Find(&rows).Error; err != nil {
		return nil, err
	}

	byDate := make(map[string]LoginTrendItem, len(rows))
	for _, r := range rows {
		byDate[r.Day.Format("2006-01-02")] = LoginTrendItem{
			Count:   r.Total,
			Success: r.Success,
			Failed:  r.Total - r.Success,
		}
	}

	result := make([]LoginTrendItem, 0, days)
	for i := 0; i < days; i++ {
		dateStr := startOfWindow.AddDate(0, 0, i).Format("2006-01-02")
		item := byDate[dateStr]
		item.Date = dateStr
		result = append(result, item)
	}
	return result, nil
}
