package api

import (
	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
)

// RegisterRoutes 挂载全部 bpm 路由。
// 网关 auth-verify 在 Traefik 层拦截；requireUser 兜底裸连场景。
// internal 端点不经网关（无 Traefik router 放行 /internal），仅内网直连 +
// X-Internal-Token。
func (s *Server) RegisterRoutes(r *gin.Engine) {
	// health (no auth)
	r.GET("/api/v1/health/live", s.HealthLive)
	r.GET("/api/v1/health/ready", s.HealthReady)
	r.GET("/api/v1/bpm/health/live", s.HealthLive)
	r.GET("/api/v1/bpm/health/ready", s.HealthReady)

	// ---- 管理端：流程定义（动作级 RBAC 由网关注入 X-Auth-Permissions 头）----
	defRead := gatewayauth.RequireAnyPermission(
		"bpm:definition:list",
		"bpm:definition:create",
		"bpm:definition:update",
		"bpm:definition:publish",
	)
	defCreate := gatewayauth.RequireAnyPermission("bpm:definition:create")
	defUpdate := gatewayauth.RequireAnyPermission("bpm:definition:update")
	defPublish := gatewayauth.RequireAnyPermission("bpm:definition:publish")

	r.GET("/api/v1/bpm/definitions", defRead, s.ListDefinitions)
	r.POST("/api/v1/bpm/definitions", defCreate, s.CreateDefinition)
	r.GET("/api/v1/bpm/definitions/keys/:key/active", defRead, s.ActiveDefinitionByKey)
	r.GET("/api/v1/bpm/definitions/:id", defRead, s.GetDefinition)
	r.PUT("/api/v1/bpm/definitions/:id", defUpdate, s.UpdateDefinition)
	r.DELETE("/api/v1/bpm/definitions/:id", defUpdate, s.DeleteDefinition)
	r.POST("/api/v1/bpm/definitions/:id/publish", defPublish, s.PublishDefinition)
	r.POST("/api/v1/bpm/definitions/:id/new-version", defUpdate, s.NewDefinitionVersion)
	r.POST("/api/v1/bpm/definitions/:id/suspend", defUpdate, s.SuspendDefinition)

	// ---- 发起端 / 实例端 ----
	r.GET("/api/v1/bpm/startable", s.ListStartable) // 通用发起页（表单构建器 M1）
	r.POST("/api/v1/bpm/instances", s.CreateInstance)
	r.GET("/api/v1/bpm/instances", s.ListInstances) // M3：仅平台管理员（管理视图）
	r.GET("/api/v1/bpm/stats", s.Stats)             // 收官项：审批统计（仅平台管理员）
	r.GET("/api/v1/bpm/instances/my", s.MyInstances)
	r.GET("/api/v1/bpm/instances/:id", s.GetInstance)
	r.POST("/api/v1/bpm/instances/:id/cancel", s.CancelInstance)
	r.POST("/api/v1/bpm/instances/:id/resubmit", s.ResubmitInstance)
	r.POST("/api/v1/bpm/instances/:id/remind", s.RemindInstance)
	r.POST("/api/v1/bpm/instances/:id/resume", s.ResumeInstance)
	r.POST("/api/v1/bpm/instances/:id/terminate", s.TerminateInstance) // M3：仅平台管理员
	r.GET("/api/v1/bpm/instances/:id/timeline", s.InstanceTimeline)
	r.GET("/api/v1/bpm/instances/:id/diagram", s.InstanceDiagram)

	// ---- 任务端（审批人视角）----
	r.GET("/api/v1/bpm/tasks/todo", s.ListTodo)
	r.GET("/api/v1/bpm/tasks/done", s.ListDone)
	r.POST("/api/v1/bpm/tasks/batch", s.BatchHandleTasks)
	r.GET("/api/v1/bpm/tasks/:id", s.GetTask)
	r.POST("/api/v1/bpm/tasks/:id/approve", s.ApproveTask)
	r.POST("/api/v1/bpm/tasks/:id/reject", s.RejectTask)
	r.POST("/api/v1/bpm/tasks/:id/transfer", s.TransferTask)
	r.POST("/api/v1/bpm/tasks/:id/return", s.ReturnTask)
	r.POST("/api/v1/bpm/tasks/:id/add-sign", s.AddSignTask)                 // M3+
	r.POST("/api/v1/bpm/tasks/:id/delegate", s.DelegateTask)                // M3+
	r.POST("/api/v1/bpm/tasks/:id/delegate/resolve", s.ResolveDelegateTask) // M3+

	// ---- 审批代理人规则（休假/出差自动代理）----
	r.GET("/api/v1/bpm/delegations", s.ListDelegations)
	r.POST("/api/v1/bpm/delegations", s.CreateDelegation)
	r.PUT("/api/v1/bpm/delegations/:id", s.UpdateDelegation)
	r.DELETE("/api/v1/bpm/delegations/:id", s.DeleteDelegation)

	// ---- 抄送端（M2）----
	r.GET("/api/v1/bpm/cc/my", s.MyCc)
	r.POST("/api/v1/bpm/cc/:id/read", s.ReadCc)

	// ---- 内部端点（业务方服务端到服务端，X-Internal-Token）----
	r.POST("/api/v1/bpm/internal/instances", s.InternalCreateInstance)
	r.GET("/api/v1/bpm/internal/instances/by-biz", s.InternalInstancesByBiz)
}
