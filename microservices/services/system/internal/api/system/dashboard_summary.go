package system

import (
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-admin-kit/services/shared/pkg/response"
	localmodel "github.com/go-admin-kit/services/system/internal/model"
	"github.com/go-admin-kit/services/system/internal/service/system"
	"gorm.io/gorm"
)

// DashboardSummaryAPI aggregates system-service dashboard widgets (menu count,
// online user count, active notices) into one parallel round-trip so the
// dashboard avoids 3 separate authenticated HTTP + ForwardAuth requests.
type DashboardSummaryAPI struct {
	db                *gorm.DB
	noticeService     system.NoticeService
	onlineUserService *system.OnlineUserService
}

// NewDashboardSummaryAPI builds a DashboardSummaryAPI with injected handles.
func NewDashboardSummaryAPI(db *gorm.DB, noticeService system.NoticeService, onlineUserService *system.OnlineUserService) *DashboardSummaryAPI {
	return &DashboardSummaryAPI{
		db:                db,
		noticeService:     noticeService,
		onlineUserService: onlineUserService,
	}
}

type dashboardSummaryResponse struct {
	MenuCount   *int64              `json:"menu_count,omitempty"`
	OnlineCount *int64              `json:"online_count,omitempty"`
	Notices     []localmodel.Notice `json:"notices"`
}

// GetDashboardSummary handles GET /api/v1/notices/dashboard-summary.
func (a *DashboardSummaryAPI) GetDashboardSummary(c *gin.Context) {
	rawPerms := c.GetHeader(gatewayauth.HeaderPermissions)
	canMenus := true
	canOnline := true
	if rawPerms != "" {
		canMenus, _ = gatewayauth.HasAnyPermission(rawPerms, "system:menu:list")
		canOnline, _ = gatewayauth.HasAnyPermission(rawPerms, "system:online-user:list")
	}

	ctx := c.Request.Context()
	resp := dashboardSummaryResponse{
		Notices: []localmodel.Notice{},
	}

	var (
		wg          sync.WaitGroup
		menuCount   int64
		hasMenus    bool
		onlineCount int64
		hasOnline   bool
		notices     []localmodel.Notice
	)

	if canMenus && a.db != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var cnt int64
			if err := a.db.WithContext(ctx).Model(&model.Menu{}).Count(&cnt).Error; err == nil {
				menuCount = cnt
				hasMenus = true
			}
		}()
	}

	if canOnline && a.onlineUserService != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if cnt, err := a.onlineUserService.GetOnlineUserCountContext(ctx); err == nil {
				onlineCount = cnt
				hasOnline = true
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		if list, err := a.noticeService.GetActiveListContext(ctx, nil); err == nil && list != nil {
			notices = list
		}
	}()

	wg.Wait()

	if hasMenus {
		resp.MenuCount = &menuCount
	}
	if hasOnline {
		resp.OnlineCount = &onlineCount
	}
	if notices != nil {
		resp.Notices = notices
	}
	response.Success(c, resp)
}
