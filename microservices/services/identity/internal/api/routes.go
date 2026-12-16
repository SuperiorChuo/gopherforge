// Package api wires the identity service HTTP surface. The /api/v1 layout
// matches the monolith exactly for every extracted route so the gateway can
// switch traffic over without any client change.
package api

import (
	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/identity/internal/api/common"
	"github.com/go-admin-kit/services/identity/internal/api/system"
	"github.com/go-admin-kit/services/identity/internal/middleware"
	systemsvc "github.com/go-admin-kit/services/identity/internal/service/system"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
)

// SetupRoutes mounts the identity service API using legacy global fallbacks.
func SetupRoutes(router *gin.Engine) {
	SetupRoutesWithDeps(router, sharedapi.Dependencies{})
}

// SetupRoutesWithDeps mounts the API with injected infrastructure handles.
func SetupRoutesWithDeps(router *gin.Engine, deps sharedapi.Dependencies) {
	api := router.Group("/api/v1")

	common.RegisterPublicRoutesWithDeps(api, deps)

	userMgmtAPI := system.NewUserManagementAPI()
	roleMgmtAPI := system.NewRoleManagementAPI()
	permissionMgmtAPI := system.NewPermissionManagementAPI()
	var permissionDiagnosticAPI *system.PermissionDiagnosticAPI
	departmentAPI := system.NewDepartmentAPI()
	postAPI := system.NewPostAPI()
	var tenantAPI *system.TenantAPI
	var tenantPackageAPI *system.TenantPackageAPI
	var inviteAPI *system.InviteAPI
	if deps.DB != nil {
		userMgmtAPI = system.NewUserManagementAPIWithService(systemsvc.NewUserServiceWithDB(deps.DB))
		roleMgmtAPI = system.NewRoleManagementAPIWithService(systemsvc.NewRoleServiceWithDB(deps.DB))
		permissionMgmtAPI = system.NewPermissionManagementAPIWithService(systemsvc.NewPermissionServiceWithDB(deps.DB))
		permissionDiagnosticAPI = system.NewPermissionDiagnosticAPIWithService(systemsvc.NewPermissionDiagnosticServiceWithDB(deps.DB))
		departmentAPI = system.NewDepartmentAPIWithService(systemsvc.NewDepartmentServiceWithDB(deps.DB))
		postAPI = system.NewPostAPIWithService(systemsvc.NewPostServiceWithDB(deps.DB))
		tenantAPI = system.NewTenantAPIWithService(systemsvc.NewTenantServiceWithDB(deps.DB))
		tenantPackageAPI = system.NewTenantPackageAPIWithService(systemsvc.NewTenantPackageServiceWithDB(deps.DB))
		inviteAPI = system.NewInviteAPIWithService(systemsvc.NewInviteServiceWithDB(deps.DB))
	}

	protected := api.Group("/")
	protected.Use(middleware.AuthMiddleware(), middleware.OperationLogger())
	{
		if tenantAPI != nil {
			tenantGuard := middleware.PlatformAdminMiddleware()
			protected.GET("/tenants", tenantGuard, middleware.PermissionMiddleware("system:tenant:list"), tenantAPI.GetTenantList)
			protected.POST("/tenants", tenantGuard, middleware.PermissionMiddleware("system:tenant:create"), tenantAPI.CreateTenant)
			protected.GET("/tenants/:id", tenantGuard, middleware.PermissionMiddleware("system:tenant:detail"), tenantAPI.GetTenant)
			protected.PUT("/tenants/:id", tenantGuard, middleware.PermissionMiddleware("system:tenant:update"), tenantAPI.UpdateTenant)
			protected.DELETE("/tenants/:id", tenantGuard, middleware.PermissionMiddleware("system:tenant:delete"), tenantAPI.DeleteTenant)
		}

		if inviteAPI != nil {
			// 邀请注册：管理员发邀请（返回一次性链接），注册端消费。
			protected.POST("/invites", middleware.PermissionMiddleware("system:user:create"), inviteAPI.CreateInvite)
			protected.GET("/invites", middleware.PermissionMiddleware("system:user:list"), inviteAPI.ListInvites)
			protected.DELETE("/invites/:id", middleware.PermissionMiddleware("system:user:create"), inviteAPI.RevokeInvite)
		}

		if tenantPackageAPI != nil {
			// 租户套餐（权限包）：平台级资源，限定平台管理员访问；/all 供租户管理页下拉，放宽到 system:tenant:list。
			pkgGuard := middleware.PlatformAdminMiddleware()
			protected.GET("/tenant-packages", pkgGuard, middleware.PermissionMiddleware("system:tenant-package:list"), tenantPackageAPI.GetTenantPackageList)
			protected.GET("/tenant-packages/all", pkgGuard, middleware.PermissionMiddleware("system:tenant-package:list", "system:tenant:list"), tenantPackageAPI.GetAllTenantPackages)
			protected.GET("/tenant-packages/:id", pkgGuard, middleware.PermissionMiddleware("system:tenant-package:list"), tenantPackageAPI.GetTenantPackage)
			protected.POST("/tenant-packages", pkgGuard, middleware.PermissionMiddleware("system:tenant-package:create"), tenantPackageAPI.CreateTenantPackage)
			protected.PUT("/tenant-packages/:id", pkgGuard, middleware.PermissionMiddleware("system:tenant-package:update"), tenantPackageAPI.UpdateTenantPackage)
			protected.DELETE("/tenant-packages/:id", pkgGuard, middleware.PermissionMiddleware("system:tenant-package:delete"), tenantPackageAPI.DeleteTenantPackage)
		}

		protected.GET("/users", middleware.PermissionMiddleware("system:user:list"), userMgmtAPI.GetUserList)
		protected.GET("/users/summary", middleware.PermissionMiddleware("system:user:list", "system:role:list", "system:permission:list"), userMgmtAPI.GetIdentitySummary)
		protected.POST("/users", middleware.PermissionMiddleware("system:user:create"), userMgmtAPI.CreateUser)
		// Excel 导出/导入（路线图第 11 项）：导出复用列表权限（同数据范围），导入复用创建权限
		protected.GET("/users/export", middleware.PermissionMiddleware("system:user:list"), userMgmtAPI.ExportUsers)
		protected.GET("/users/import-template", middleware.PermissionMiddleware("system:user:create"), userMgmtAPI.DownloadUserImportTemplate)
		protected.POST("/users/import", middleware.PermissionMiddleware("system:user:create"), userMgmtAPI.ImportUsers)
		protected.GET("/users/:id", middleware.PermissionMiddleware("system:user:detail"), userMgmtAPI.GetUser)
		protected.PUT("/users/:id", middleware.PermissionMiddleware("system:user:update"), userMgmtAPI.UpdateUser)
		protected.DELETE("/users/:id", middleware.PermissionMiddleware("system:user:delete"), userMgmtAPI.DeleteUser)
		protected.PUT("/users/:id/status", middleware.PermissionMiddleware("system:user:update"), userMgmtAPI.UpdateUserStatus)
		// Admin password reset requires update permission and rejects PAT credentials.
		protected.PUT("/users/:id/password", middleware.RejectPATMiddleware(), middleware.PermissionMiddleware("system:user:update"), userMgmtAPI.ResetUserPassword)
		protected.POST("/users/:id/roles", middleware.PermissionMiddleware("system:user:update"), userMgmtAPI.AssignRoles)

		protected.GET("/roles", middleware.PermissionMiddleware("system:role:list"), roleMgmtAPI.GetRoleList)
		protected.GET("/roles/all", middleware.PermissionMiddleware("system:role:list"), roleMgmtAPI.GetAllRoles)
		protected.GET("/roles/:id", middleware.PermissionMiddleware("system:role:list"), roleMgmtAPI.GetRole)
		protected.POST("/roles", middleware.PermissionMiddleware("system:role:create"), roleMgmtAPI.CreateRole)
		protected.PUT("/roles/:id", middleware.PermissionMiddleware("system:role:update"), roleMgmtAPI.UpdateRole)
		protected.DELETE("/roles/:id", middleware.PermissionMiddleware("system:role:delete"), roleMgmtAPI.DeleteRole)
		protected.POST("/roles/:id/permissions", middleware.PermissionMiddleware("system:role:update"), roleMgmtAPI.AssignPermissions)

		protected.GET("/permissions", middleware.PermissionMiddleware("system:permission:list"), permissionMgmtAPI.GetPermissionList)
		if permissionDiagnosticAPI != nil {
			protected.GET("/permissions/diagnose/options", middleware.PermissionMiddleware("system:permission:diagnose"), permissionDiagnosticAPI.ListPermissionOptions)
			protected.POST("/permissions/diagnose", middleware.PermissionMiddleware("system:permission:diagnose"), permissionDiagnosticAPI.DiagnosePermission)
		}
		protected.GET("/permissions/tree", middleware.PermissionMiddleware("system:permission:list"), permissionMgmtAPI.GetPermissionTree)
		protected.GET("/permissions/:id", middleware.PermissionMiddleware("system:permission:list"), permissionMgmtAPI.GetPermission)
		protected.POST("/permissions", middleware.PermissionMiddleware("system:permission:create"), permissionMgmtAPI.CreatePermission)
		protected.PUT("/permissions/:id", middleware.PermissionMiddleware("system:permission:update"), permissionMgmtAPI.UpdatePermission)
		protected.DELETE("/permissions/:id", middleware.PermissionMiddleware("system:permission:delete"), permissionMgmtAPI.DeletePermission)

		protected.GET("/departments", middleware.PermissionMiddleware("system:department:list"), departmentAPI.GetDepartmentList)
		protected.GET("/departments/tree", middleware.PermissionMiddleware("system:department:list"), departmentAPI.GetDepartmentTree)
		protected.GET("/departments/org-chart", middleware.PermissionMiddleware("system:department:list"), departmentAPI.GetOrgChart)
		protected.GET("/departments/all", middleware.PermissionMiddleware("system:department:list"), departmentAPI.GetAllDepartments)
		protected.GET("/departments/:id", middleware.PermissionMiddleware("system:department:list"), departmentAPI.GetDepartment)
		protected.GET("/departments/:id/headcounts", middleware.PermissionMiddleware("system:department:list"), departmentAPI.ListHeadcounts)
		protected.POST("/departments/:id/headcounts", middleware.PermissionMiddleware("system:department:update"), departmentAPI.CreateHeadcount)
		protected.PUT("/departments/:id/headcounts/:hc_id", middleware.PermissionMiddleware("system:department:update"), departmentAPI.UpdateHeadcount)
		protected.DELETE("/departments/:id/headcounts/:hc_id", middleware.PermissionMiddleware("system:department:update"), departmentAPI.DeleteHeadcount)
		protected.POST("/departments/:id/members", middleware.PermissionMiddleware("system:department:update"), departmentAPI.UpsertDottedMember)
		protected.DELETE("/departments/:id/members/:user_id", middleware.PermissionMiddleware("system:department:update"), departmentAPI.DeleteDottedMember)
		protected.POST("/departments", middleware.PermissionMiddleware("system:department:create"), departmentAPI.CreateDepartment)
		protected.PUT("/departments/:id", middleware.PermissionMiddleware("system:department:update"), departmentAPI.UpdateDepartment)
		protected.DELETE("/departments/:id", middleware.PermissionMiddleware("system:department:delete"), departmentAPI.DeleteDepartment)

		protected.GET("/posts", middleware.PermissionMiddleware("system:post:list"), postAPI.GetPostList)
		protected.GET("/posts/all", middleware.PermissionMiddleware("system:post:list"), postAPI.GetAllPosts)
		protected.GET("/posts/:id", middleware.PermissionMiddleware("system:post:list"), postAPI.GetPost)
		protected.POST("/posts", middleware.PermissionMiddleware("system:post:create"), postAPI.CreatePost)
		protected.PUT("/posts/:id", middleware.PermissionMiddleware("system:post:update"), postAPI.UpdatePost)
		protected.DELETE("/posts/:id", middleware.PermissionMiddleware("system:post:delete"), postAPI.DeletePost)
	}

	// Phase 2C：owner 内部只读 API（X-Internal-Token 鉴权，供 notify/visibility 等消费）。
	if deps.DB != nil {
		internal := NewInternalAPI(deps.DB)
		ig := api.Group("/internal")
		ig.POST("/users/contacts", internal.BatchUserContacts)
		ig.POST("/users/display-names", internal.BatchUserDisplayNames)
		ig.GET("/users/admin-ids", internal.AdminUserIDs)
		ig.GET("/users/department", internal.UserDepartment)
		ig.POST("/users/by-roles", internal.UsersByRoles)
		ig.GET("/users/data-scope", internal.UserDataScope)
		ig.GET("/departments/members", internal.DepartmentMembers)
		ig.GET("/departments/info", internal.DepartmentInfo)
		ig.GET("/org", internal.Org)
	}
}
