package system

import (
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/identity/internal/service/system"
	"github.com/go-admin-kit/services/shared/pkg/authz"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	"github.com/go-admin-kit/services/shared/pkg/response"
)

// UserManagementAPI handles user management endpoints.
type UserManagementAPI struct {
	userService system.UserService
}

// NewUserManagementAPI creates a UserManagementAPI instance.
func NewUserManagementAPI() *UserManagementAPI {
	return &UserManagementAPI{
		userService: system.UserService{},
	}
}

// NewUserManagementAPIWithService creates a UserManagementAPI instance from an injected service.
func NewUserManagementAPIWithService(userService system.UserService) *UserManagementAPI {
	return &UserManagementAPI{userService: userService}
}

// CreateUser creates a user.
func (a *UserManagementAPI) CreateUser(c *gin.Context) {
	var req system.CreateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid request body")
		return
	}

	dataScope, err := authz.ResolveUserDataScopeFromContext(c)
	if err != nil {
		internalServerError(c, "failed to resolve user data scope", err)
		return
	}
	if !dataScope.AllowsDepartment(req.DepartmentID) {
		response.Forbidden(c, "no permission to create user in this department")
		return
	}

	user, err := a.userService.CreateUserContext(c.Request.Context(), req)
	if err != nil {
		writeSystemUserServiceError(c, "failed to create user", err)
		return
	}

	response.SuccessWithMessage(c, "user created successfully", user)
}

// GetUserList returns paginated users.
func (a *UserManagementAPI) GetUserList(c *gin.Context) {
	var req system.UserListRequest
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

	// Parse status from query separately because Gin does not bind *int8 reliably.
	if statusStr := c.Query("status"); statusStr != "" {
		status, err := strconv.ParseInt(statusStr, 10, 8)
		if err == nil {
			statusInt8 := int8(status)
			req.Status = &statusInt8
		}
	}

	dataScope, err := authz.ResolveUserDataScopeFromContext(c)
	if err != nil {
		internalServerError(c, "failed to resolve user data scope", err)
		return
	}
	req.DataScope = dataScope

	users, total, err := a.userService.GetUserListContext(c.Request.Context(), req)
	if err != nil {
		internalServerError(c, "failed to get user list", err)
		return
	}

	// Keep the response shape expected by the frontend table.
	response.Success(c, gin.H{
		"list":      users,
		"total":     total,
		"page":      req.Page,
		"page_size": req.PageSize,
	})
}

// GetIdentitySummary returns aggregated user/role/permission counts in one round-trip
// for the dashboard, replacing 3 separate paginated list+preload calls.
func (a *UserManagementAPI) GetIdentitySummary(c *gin.Context) {
	wantUsers, wantRoles, wantPermissions := true, true, true
	if rawPerms := c.GetHeader(gatewayauth.HeaderPermissions); rawPerms != "" {
		wantUsers, _ = gatewayauth.HasAnyPermission(rawPerms, "system:user:list")
		wantRoles, _ = gatewayauth.HasAnyPermission(rawPerms, "system:role:list")
		wantPermissions, _ = gatewayauth.HasAnyPermission(rawPerms, "system:permission:list")
	}

	var dataScope authz.UserDataScope
	if wantUsers {
		var err error
		dataScope, err = authz.ResolveUserDataScopeFromContext(c)
		if err != nil {
			internalServerError(c, "failed to resolve user data scope", err)
			return
		}
	}

	summary, err := a.userService.GetIdentitySummaryContext(c.Request.Context(), dataScope, wantUsers, wantRoles, wantPermissions)
	if err != nil {
		internalServerError(c, "failed to get identity summary", err)
		return
	}
	response.Success(c, summary)
}

// ensureUserInDataScope verifies that the caller's data scope allows accessing
// the target user. Returns false after writing the HTTP error response.
func (a *UserManagementAPI) ensureUserInDataScope(c *gin.Context, targetID uint) (authz.UserDataScope, bool) {
	dataScope, err := authz.ResolveUserDataScopeFromContext(c)
	if err != nil {
		internalServerError(c, "failed to resolve user data scope", err)
		return dataScope, false
	}
	if dataScope.CanAccessAll() {
		return dataScope, true
	}
	target, err := a.userService.GetUserByIDContext(c.Request.Context(), targetID)
	if err != nil {
		writeSystemUserServiceError(c, "failed to load target user", err)
		return dataScope, false
	}
	if !dataScope.AllowsUser(target.ID, target.DepartmentID) {
		response.Forbidden(c, "no permission to access this user")
		return dataScope, false
	}
	return dataScope, true
}

// GetUser returns a user by id.
func (a *UserManagementAPI) GetUser(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.BadRequest(c, "invalid user id")
		return
	}

	dataScope, err := authz.ResolveUserDataScopeFromContext(c)
	if err != nil {
		internalServerError(c, "failed to resolve user data scope", err)
		return
	}

	user, err := a.userService.GetUserWithRolesContext(c.Request.Context(), uint(id))
	if err != nil {
		response.NotFound(c, "user not found")
		return
	}
	if !dataScope.AllowsUser(user.ID, user.DepartmentID) {
		response.Forbidden(c, "no permission to access this user")
		return
	}

	response.Success(c, user)
}

// UpdateUser updates a user.
func (a *UserManagementAPI) UpdateUser(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.BadRequest(c, "invalid user id")
		return
	}

	var req system.UpdateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid request body")
		return
	}

	dataScope, ok := a.ensureUserInDataScope(c, uint(id))
	if !ok {
		return
	}
	if req.DepartmentID != nil && !dataScope.AllowsDepartment(*req.DepartmentID) {
		response.Forbidden(c, "no permission to assign user to this department")
		return
	}

	user, err := a.userService.UpdateUserContext(c.Request.Context(), uint(id), req)
	if err != nil {
		writeSystemUserServiceError(c, "failed to update user", err)
		return
	}

	response.Success(c, user)
}

// DeleteUser deletes a user.
func (a *UserManagementAPI) DeleteUser(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.BadRequest(c, "invalid user id")
		return
	}

	if _, ok := a.ensureUserInDataScope(c, uint(id)); !ok {
		return
	}

	if err := a.userService.DeleteUserContext(c.Request.Context(), uint(id)); err != nil {
		writeSystemUserServiceError(c, "failed to delete user", err)
		return
	}

	response.SuccessWithMessage(c, "user deleted successfully", nil)
}

// UpdateUserStatus updates a user's status.
func (a *UserManagementAPI) UpdateUserStatus(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.BadRequest(c, "invalid user id")
		return
	}

	var req struct {
		Status int8 `json:"status" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid request body")
		return
	}

	if _, ok := a.ensureUserInDataScope(c, uint(id)); !ok {
		return
	}

	if err := a.userService.UpdateUserStatusContext(c.Request.Context(), uint(id), req.Status); err != nil {
		writeSystemUserServiceError(c, "failed to update user status", err)
		return
	}

	response.SuccessWithMessage(c, "user status updated successfully", nil)
}

// ResetUserPassword lets an admin set a new password for a user; the service
// layer revokes the user's sessions and forces a password change on next login.
func (a *UserManagementAPI) ResetUserPassword(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.BadRequest(c, "invalid user id")
		return
	}

	var req system.ResetPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid request body")
		return
	}

	if _, ok := a.ensureUserInDataScope(c, uint(id)); !ok {
		return
	}

	if err := a.userService.ResetUserPasswordContext(c.Request.Context(), uint(id), req); err != nil {
		writeSystemUserServiceError(c, "failed to reset user password", err)
		return
	}

	response.SuccessWithMessage(c, "user password reset successfully", nil)
}

// AssignRoles assigns roles to a user.
func (a *UserManagementAPI) AssignRoles(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.BadRequest(c, "invalid user id")
		return
	}

	var req system.AssignRolesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid request body")
		return
	}

	if _, ok := a.ensureUserInDataScope(c, uint(id)); !ok {
		return
	}

	if err := a.userService.AssignRolesContext(c.Request.Context(), uint(id), req); err != nil {
		writeSystemUserServiceError(c, "failed to assign user roles", err)
		return
	}

	response.SuccessWithMessage(c, "roles assigned successfully", nil)
}
