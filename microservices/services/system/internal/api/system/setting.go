package system

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/response"
	systemsvc "github.com/go-admin-kit/services/system/internal/service/system"
)

type SettingAPI struct {
	settingService systemsvc.SettingService
}

func NewSettingAPI() *SettingAPI {
	return &SettingAPI{settingService: systemsvc.SettingService{}}
}

// NewSettingAPIWithService creates a SettingAPI instance from an injected service.
func NewSettingAPIWithService(settingService systemsvc.SettingService) *SettingAPI {
	return &SettingAPI{settingService: settingService}
}

func (a *SettingAPI) GetSettings(c *gin.Context) {
	settings, err := a.settingService.ListSettingsContext(c.Request.Context(), c.Query("group"))
	if err != nil {
		internalServerError(c, "failed to get system settings", err)
		return
	}
	response.Success(c, settings)
}

func (a *SettingAPI) GetSetting(c *gin.Context) {
	setting, err := a.settingService.GetSettingContext(c.Request.Context(), c.Param("key"))
	if err != nil {
		writeSystemSettingServiceError(c, "failed to get system setting", err)
		return
	}
	response.Success(c, setting)
}

func (a *SettingAPI) UpsertSetting(c *gin.Context) {
	var req systemsvc.UpsertSettingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid request body")
		return
	}
	req.SettingKey = c.Param("key")

	setting, err := a.settingService.UpsertSettingContext(c.Request.Context(), req)
	if err != nil {
		writeSystemSettingServiceError(c, "failed to update system setting", err)
		return
	}
	response.Success(c, setting)
}

func (a *SettingAPI) BatchUpsertSettings(c *gin.Context) {
	var req systemsvc.BatchUpsertSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid request body")
		return
	}

	settings, err := a.settingService.BatchUpsertSettingsContext(c.Request.Context(), req)
	if err != nil {
		writeSystemSettingServiceError(c, "failed to update system settings", err)
		return
	}
	response.Success(c, settings)
}

func (a *SettingAPI) DeleteSetting(c *gin.Context) {
	if err := a.settingService.DeleteSettingContext(c.Request.Context(), c.Param("key")); err != nil {
		writeSystemSettingServiceError(c, "failed to delete system setting", err)
		return
	}
	response.SuccessWithMessage(c, "system setting deleted successfully", nil)
}

func (a *SettingAPI) ListSettingSnapshots(c *gin.Context) {
	limit, _ := strconv.Atoi(c.Query("limit"))
	rows, err := a.settingService.ListSettingSnapshotsContext(c.Request.Context(), limit)
	if err != nil {
		writeSystemSettingServiceError(c, "failed to list system setting snapshots", err)
		return
	}
	response.Success(c, rows)
}

func (a *SettingAPI) CreateSettingSnapshot(c *gin.Context) {
	var req systemsvc.CreateSettingSnapshotRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid request body")
		return
	}
	var actorID uint
	if raw, ok := c.Get("user_id"); ok {
		if id, ok := raw.(uint); ok {
			actorID = id
		}
	}
	var actorName string
	if raw, ok := c.Get("username"); ok {
		if name, ok := raw.(string); ok {
			actorName = name
		}
	}
	row, err := a.settingService.CreateSettingSnapshotContext(c.Request.Context(), req, actorID, actorName)
	if err != nil {
		writeSystemSettingServiceError(c, "failed to create system setting snapshot", err)
		return
	}
	response.Success(c, row)
}

func (a *SettingAPI) RollbackSettingSnapshot(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "invalid snapshot id")
		return
	}
	result, err := a.settingService.RollbackSettingSnapshotContext(c.Request.Context(), uint(id))
	if err != nil {
		writeSystemSettingServiceError(c, "failed to rollback system setting snapshot", err)
		return
	}
	response.Success(c, result)
}

func (a *SettingAPI) DeleteSettingSnapshot(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "invalid snapshot id")
		return
	}
	if err := a.settingService.DeleteSettingSnapshotContext(c.Request.Context(), uint(id)); err != nil {
		writeSystemSettingServiceError(c, "failed to delete system setting snapshot", err)
		return
	}
	response.SuccessWithMessage(c, "system setting snapshot deleted successfully", nil)
}

// ---------- Tenant-level config overrides (tenant_settings) ----------

func (a *SettingAPI) GetTenantSettings(c *gin.Context) {
	settings, err := a.settingService.ListTenantSettingsContext(c.Request.Context())
	if err != nil {
		writeTenantSettingServiceError(c, "failed to get tenant settings", err)
		return
	}
	response.Success(c, settings)
}

func (a *SettingAPI) UpsertTenantSetting(c *gin.Context) {
	var req systemsvc.UpsertSettingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid request body")
		return
	}
	setting, err := a.settingService.UpsertTenantSettingContext(c.Request.Context(), c.Param("key"), req.ValueJSON)
	if err != nil {
		writeTenantSettingServiceError(c, "failed to update tenant setting", err)
		return
	}
	response.Success(c, setting)
}

func (a *SettingAPI) DeleteTenantSetting(c *gin.Context) {
	if err := a.settingService.DeleteTenantSettingContext(c.Request.Context(), c.Param("key")); err != nil {
		writeTenantSettingServiceError(c, "failed to delete tenant setting", err)
		return
	}
	response.SuccessWithMessage(c, "tenant setting deleted successfully", nil)
}

func writeTenantSettingServiceError(c *gin.Context, operation string, err error) {
	switch {
	case errors.Is(err, systemsvc.ErrTenantSettingNotConfigurable):
		response.Forbidden(c, systemsvc.ErrTenantSettingNotConfigurable.Error())
	case errors.Is(err, systemsvc.ErrTenantSettingNotFound):
		response.NotFound(c, systemsvc.ErrTenantSettingNotFound.Error())
	case errors.Is(err, systemsvc.ErrInvalidSystemSettingKey):
		response.BadRequest(c, systemsvc.ErrInvalidSystemSettingKey.Error())
	case errors.Is(err, systemsvc.ErrTenantContextRequired):
		response.BadRequest(c, systemsvc.ErrTenantContextRequired.Error())
	case errors.Is(err, systemsvc.ErrTenantSettingInvalid):
		response.BadRequest(c, systemsvc.ErrTenantSettingInvalid.Error())
	default:
		internalServerError(c, operation, err)
	}
}

func writeSystemSettingServiceError(c *gin.Context, operation string, err error) {
	switch {
	case errors.Is(err, systemsvc.ErrInvalidSystemSettingKey):
		response.BadRequest(c, systemsvc.ErrInvalidSystemSettingKey.Error())
	case errors.Is(err, systemsvc.ErrSettingSnapshotNameInvalid):
		response.BadRequest(c, systemsvc.ErrSettingSnapshotNameInvalid.Error())
	case errors.Is(err, systemsvc.ErrProtectedSystemSettingKey):
		response.Forbidden(c, systemsvc.ErrProtectedSystemSettingKey.Error())
	case errors.Is(err, systemsvc.ErrSystemSettingNotFound):
		response.NotFound(c, systemsvc.ErrSystemSettingNotFound.Error())
	case errors.Is(err, systemsvc.ErrSettingSnapshotNotFound):
		response.NotFound(c, systemsvc.ErrSettingSnapshotNotFound.Error())
	default:
		internalServerError(c, operation, err)
	}
}
