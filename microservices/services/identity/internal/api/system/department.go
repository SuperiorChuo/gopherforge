package system

import (
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/identity/internal/service/system"
	"github.com/go-admin-kit/services/shared/pkg/response"
)

// DepartmentAPI handles department endpoints.
type DepartmentAPI struct {
	deptService system.DepartmentService
}

// NewDepartmentAPI creates a DepartmentAPI instance.
func NewDepartmentAPI() *DepartmentAPI {
	return &DepartmentAPI{
		deptService: system.DepartmentService{},
	}
}

// NewDepartmentAPIWithService creates a DepartmentAPI instance from an injected service.
func NewDepartmentAPIWithService(deptService system.DepartmentService) *DepartmentAPI {
	return &DepartmentAPI{deptService: deptService}
}

// GetDepartmentList returns paginated departments.
func (a *DepartmentAPI) GetDepartmentList(c *gin.Context) {
	var req system.DepartmentListRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		response.BadRequest(c, "invalid query parameters")
		return
	}

	if req.Page <= 0 {
		req.Page = 1
	}
	if req.PageSize <= 0 {
		req.PageSize = 10
	}

	depts, total, err := a.deptService.GetListContext(c.Request.Context(), req)
	if err != nil {
		internalServerError(c, "failed to get department list", err)
		return
	}

	response.PageSuccess(c, depts, total, req.Page, req.PageSize)
}

// GetDepartmentTree returns a department tree.
func (a *DepartmentAPI) GetDepartmentTree(c *gin.Context) {
	var status *int8
	if statusStr := c.Query("status"); statusStr != "" {
		statusVal, err := strconv.ParseInt(statusStr, 10, 8)
		if err == nil {
			statusInt8 := int8(statusVal)
			status = &statusInt8
		}
	}

	depts, err := a.deptService.GetTreeContext(c.Request.Context(), status)
	if err != nil {
		internalServerError(c, "failed to get department tree", err)
		return
	}

	response.Success(c, depts)
}

// GetAllDepartments returns all departments.
func (a *DepartmentAPI) GetAllDepartments(c *gin.Context) {
	var status *int8
	if statusStr := c.Query("status"); statusStr != "" {
		statusVal, err := strconv.ParseInt(statusStr, 10, 8)
		if err == nil {
			statusInt8 := int8(statusVal)
			status = &statusInt8
		}
	}

	depts, err := a.deptService.GetAllContext(c.Request.Context(), status)
	if err != nil {
		internalServerError(c, "failed to get departments", err)
		return
	}

	response.Success(c, depts)
}

// GetDepartment returns a department by id.
func (a *DepartmentAPI) GetDepartment(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.BadRequest(c, "invalid department id")
		return
	}

	dept, err := a.deptService.GetByIDContext(c.Request.Context(), uint(id))
	if err != nil {
		writeSystemDepartmentServiceError(c, "failed to get department", err)
		return
	}

	response.Success(c, dept)
}

// CreateDepartment creates a department.
func (a *DepartmentAPI) CreateDepartment(c *gin.Context) {
	var req system.CreateDepartmentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid request body")
		return
	}

	dept, err := a.deptService.CreateContext(c.Request.Context(), req)
	if err != nil {
		writeSystemDepartmentServiceError(c, "failed to create department", err)
		return
	}

	response.SuccessWithMessage(c, "department created", dept)
}

// UpdateDepartment updates a department.
func (a *DepartmentAPI) UpdateDepartment(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.BadRequest(c, "invalid department id")
		return
	}

	var req system.UpdateDepartmentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid request body")
		return
	}

	dept, err := a.deptService.UpdateContext(c.Request.Context(), uint(id), req)
	if err != nil {
		writeSystemDepartmentServiceError(c, "failed to update department", err)
		return
	}

	response.SuccessWithMessage(c, "department updated", dept)
}

// DeleteDepartment deletes a department.
func (a *DepartmentAPI) DeleteDepartment(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.BadRequest(c, "invalid department id")
		return
	}

	if err := a.deptService.DeleteContext(c.Request.Context(), uint(id)); err != nil {
		writeSystemDepartmentServiceError(c, "failed to delete department", err)
		return
	}

	response.SuccessWithMessage(c, "department deleted", nil)
}

// GetOrgChart returns the full HR organization chart snapshot with leaders, members, and headcounts.
func (a *DepartmentAPI) GetOrgChart(c *gin.Context) {
	var status *int8
	if statusStr := c.Query("status"); statusStr != "" {
		if statusVal, err := strconv.ParseInt(statusStr, 10, 8); err == nil {
			statusInt8 := int8(statusVal)
			status = &statusInt8
		}
	}
	includeDisabledUsers := c.Query("include_disabled") == "true" || c.Query("include_disabled") == "1"

	chart, err := a.deptService.GetOrgChartContext(c.Request.Context(), status, includeDisabledUsers)
	if err != nil {
		internalServerError(c, "failed to get organization chart", err)
		return
	}

	response.Success(c, chart)
}

// UpsertDottedMember adds or updates a secondary/dotted-line member on a department.
func (a *DepartmentAPI) UpsertDottedMember(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		response.BadRequest(c, "invalid department id")
		return
	}
	var req system.UpsertDottedMemberRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid request body")
		return
	}
	rec, err := a.deptService.UpsertDottedMemberContext(c.Request.Context(), uint(id), req)
	if err != nil {
		writeSystemDepartmentServiceError(c, "failed to assign secondary department member", err)
		return
	}
	response.SuccessWithMessage(c, "secondary department member saved", rec)
}

// DeleteDottedMember removes a secondary/dotted-line member from a department.
func (a *DepartmentAPI) DeleteDottedMember(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		response.BadRequest(c, "invalid department id")
		return
	}
	userID, err := strconv.ParseUint(c.Param("user_id"), 10, 32)
	if err != nil {
		response.BadRequest(c, "invalid user id")
		return
	}
	if err := a.deptService.DeleteDottedMemberContext(c.Request.Context(), uint(id), uint(userID)); err != nil {
		writeSystemDepartmentServiceError(c, "failed to remove secondary department member", err)
		return
	}
	response.SuccessWithMessage(c, "secondary department member removed", nil)
}

// ListHeadcounts lists hiring/onboarding headcount slots under a department.
func (a *DepartmentAPI) ListHeadcounts(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		response.BadRequest(c, "invalid department id")
		return
	}
	list, err := a.deptService.ListHeadcountsContext(c.Request.Context(), uint(id))
	if err != nil {
		writeSystemDepartmentServiceError(c, "failed to list department headcounts", err)
		return
	}
	response.Success(c, list)
}

// CreateHeadcount creates a new headcount slot under a department.
func (a *DepartmentAPI) CreateHeadcount(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		response.BadRequest(c, "invalid department id")
		return
	}
	var req system.CreateHeadcountRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid request body")
		return
	}
	hc, err := a.deptService.CreateHeadcountContext(c.Request.Context(), uint(id), req)
	if err != nil {
		writeSystemDepartmentServiceError(c, "failed to create department headcount", err)
		return
	}
	response.SuccessWithMessage(c, "headcount created", hc)
}

// UpdateHeadcount updates an existing headcount slot.
func (a *DepartmentAPI) UpdateHeadcount(c *gin.Context) {
	deptID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		response.BadRequest(c, "invalid department id")
		return
	}
	hcID, err := strconv.ParseUint(c.Param("hc_id"), 10, 32)
	if err != nil {
		response.BadRequest(c, "invalid headcount id")
		return
	}
	var req system.UpdateHeadcountRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid request body")
		return
	}
	hc, err := a.deptService.UpdateHeadcountContext(c.Request.Context(), uint(deptID), uint(hcID), req)
	if err != nil {
		writeSystemDepartmentServiceError(c, "failed to update department headcount", err)
		return
	}
	response.SuccessWithMessage(c, "headcount updated", hc)
}

// DeleteHeadcount deletes a headcount slot.
func (a *DepartmentAPI) DeleteHeadcount(c *gin.Context) {
	deptID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		response.BadRequest(c, "invalid department id")
		return
	}
	hcID, err := strconv.ParseUint(c.Param("hc_id"), 10, 32)
	if err != nil {
		response.BadRequest(c, "invalid headcount id")
		return
	}
	if err := a.deptService.DeleteHeadcountContext(c.Request.Context(), uint(deptID), uint(hcID)); err != nil {
		writeSystemDepartmentServiceError(c, "failed to delete department headcount", err)
		return
	}
	response.SuccessWithMessage(c, "headcount deleted", nil)
}
