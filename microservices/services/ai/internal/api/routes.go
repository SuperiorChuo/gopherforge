// Package api wires the AI service HTTP surface: AI platform endpoints,
// model/usage/quota governance, and Agent Kernel.
// Hermes control-plane routes are intentionally decommissioned (soft-offline).
package api

import (
	"time"

	"github.com/gin-gonic/gin"

	aihandler "github.com/go-admin-kit/services/ai/internal/api/ai"
	"github.com/go-admin-kit/services/ai/internal/api/common"
	"github.com/go-admin-kit/services/ai/internal/middleware"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
)

// agentEventStreamRateLimit 限制事件流的**新建连接**频率。
//
// 事件流是长连接，每个连接按 run 状态周期轮询事件表；没有这道闸时，一次
// 并发建连/疯狂重连就能把查询压到同一张表上。阈值取得很宽（正常开关抽屉
// 远低于它），只挡异常形态。提成变量供测试针对同一份阈值断言。
var agentEventStreamRateLimit = middleware.RateLimitConfig{
	Window: 1 * time.Minute, MaxRequests: 30, KeyPrefix: "agent_events",
}

// agentWebhookTriggerRateLimit 限制公开 Webhook 触发器端点的请求速率，防止令牌暴力探测或洪泛建 Run。
var agentWebhookTriggerRateLimit = middleware.RateLimitConfig{
	Window: 1 * time.Minute, MaxRequests: 60, KeyPrefix: "agent_webhook_trigger",
}

// SetupRoutesWithDeps mounts the API with injected infrastructure handles
// and the AI endpoint handler assembled at the composition root.
func SetupRoutesWithDeps(
	router *gin.Engine,
	deps sharedapi.Dependencies,
	handler *aihandler.Handler,
	modelHandler *aihandler.AIModelHandler,
	usageHandler *aihandler.AIUsageHandler,
	quotaHandler *aihandler.AIQuotaHandler,
	extraProtectedMiddleware ...gin.HandlerFunc,
) {
	api := router.Group("/api/v1")

	common.RegisterPublicRoutesWithDeps(api, deps)

	// External OpenAI-compatible AI Gateway (authenticated by tenant sk-gf-* API keys).
	// Mounted both at standard /v1/* (OpenAI SDK baseURL) and /api/v1/ai/gateway/v1/*.
	for _, prefix := range []string{"/v1", "/api/v1/ai/gateway/v1"} {
		gw := router.Group(prefix)
		gw.GET("/models", handler.GatewayListModels)
		gw.POST("/chat/completions", handler.GatewayChatCompletions)
		gw.POST("/responses", handler.GatewayResponses)
		gw.POST("/messages", handler.GatewayAnthropicMessages)
		gw.POST("/embeddings", handler.GatewayEmbeddings)
		gw.POST("/rerank", handler.GatewayRerank)
		gw.POST("/agents/:id/runs", handler.GatewayCreateAgentRun)
		gw.GET("/agents/runs/:run_id", handler.GatewayGetAgentRun)
		gw.GET("/a2a/agents/:id/agent-card.json", handler.GatewayGetAgentCard)
		gw.POST("/a2a/agents/:id", handler.GatewayA2ARPC)
	}
	// Public token-authenticated Agent Webhook Trigger endpoint (inside /api/v1/ai/gateway/* bypass route).
	router.POST("/api/v1/ai/gateway/webhooks/triggers/:token",
		middleware.RateLimit(agentWebhookTriggerRateLimit),
		handler.FireAgentWebhookTrigger)

	// Service-to-service (im-service → ai-service over docker network, no JWT).
	// Secured by X-Internal-Token == AI_INTERNAL_TOKEN.
	internal := api.Group("/ai/internal")
	{
		internal.POST("/kb/search", handler.InternalSearchDocuments)
		internal.POST("/bot/complete", handler.InternalBotComplete)
	}

	protected := api.Group("/ai")
	protected.Use(middleware.AuthMiddleware(), middleware.OperationLogger())
	if len(extraProtectedMiddleware) > 0 {
		protected.Use(extraProtectedMiddleware...)
	}
	{
		protected.GET("/status", handler.GetStatus)

		protected.POST("/chat", handler.Chat)
		protected.GET("/chat/tools", handler.ListChatTools)
		protected.GET("/conversations", handler.ListConversations)
		protected.GET("/conversations/:id/messages", handler.ListConversationMessages)
		protected.POST("/conversations/:id/messages/:msg_id/feedback", handler.SubmitMessageFeedback)
		protected.POST("/conversations/:id/messages/:msg_id/edit", handler.EditConversationMessage)
		protected.POST("/conversations/:id/regenerate", handler.RegenerateConversation)
		protected.DELETE("/conversations/:id", handler.DeleteConversation)

		protected.GET("/kb/collections", handler.ListCollections)
		protected.POST("/kb/collections", middleware.PermissionMiddleware("ai:kb:write"), handler.CreateCollection)
		protected.PUT("/kb/collections/:id", middleware.PermissionMiddleware("ai:kb:write"), handler.UpdateCollection)
		protected.DELETE("/kb/collections/:id", middleware.PermissionMiddleware("ai:kb:write"), handler.DeleteCollection)

		protected.POST("/kb/documents", middleware.PermissionMiddleware("ai:kb:write"), handler.CreateDocument)
		protected.POST("/kb/documents/upload", middleware.PermissionMiddleware("ai:kb:write"), handler.UploadDocumentFile)
		protected.POST("/kb/documents/import-url", middleware.PermissionMiddleware("ai:kb:write"), handler.ImportDocumentURL)
		protected.GET("/kb/documents", handler.ListDocuments)
		protected.GET("/kb/documents/:id", handler.GetDocument)
		protected.PUT("/kb/documents/:id", middleware.PermissionMiddleware("ai:kb:write"), handler.UpdateDocument)
		protected.POST("/kb/documents/:id/reindex", middleware.PermissionMiddleware("ai:kb:write"), handler.ReindexDocument)
		protected.POST("/kb/documents/:id/sync", middleware.PermissionMiddleware("ai:kb:write"), handler.SyncDocumentURL)
		protected.GET("/kb/documents/:id/chunks", handler.ListDocumentChunks)
		protected.DELETE("/kb/documents/:id", middleware.PermissionMiddleware("ai:kb:write"), handler.DeleteDocument)
		protected.POST("/kb/search", handler.SearchDocuments)
		protected.POST("/kb/agentic-search", handler.AgenticSearchDocuments)
		protected.POST("/kb/debug-retrieval", handler.DebugSearchDocuments)
		protected.POST("/kb/eval", middleware.PermissionMiddleware("ai:kb:write"), handler.EvaluateKnowledgeBase)
		protected.GET("/kb/ingest-jobs", handler.ListKBIngestJobs)
		protected.GET("/kb/ingest-jobs/:id", handler.GetKBIngestJob)
		protected.POST("/kb/migrate-embeddings", middleware.PermissionMiddleware("ai:kb:write"), handler.MigrateKBEmbeddings)

		protected.POST("/logs/insight", handler.GenerateLogInsight)
		protected.POST("/compose", handler.Compose)
		protected.POST("/image", handler.Image)
		protected.GET("/images/:id", handler.GetGeneratedImage)

		// Global AI model catalog management (platform operators only; /models/enabled
		// stays readable for authenticated tenants to populate chat/agent selectors).
		modelGuard := middleware.PlatformAdminMiddleware()
		protected.GET("/models/enabled", modelHandler.ListEnabledModels)
		protected.POST("/models/discover", modelGuard, middleware.PermissionMiddleware("ai:model:list"), modelHandler.DiscoverModels)
		protected.POST("/models/batch", modelGuard, middleware.PermissionMiddleware("ai:model:create"), modelHandler.BatchImportModels)
		protected.GET("/models", modelGuard, middleware.PermissionMiddleware("ai:model:list"), modelHandler.ListModels)
		protected.GET("/models/:id", modelGuard, middleware.PermissionMiddleware("ai:model:list"), modelHandler.GetModel)
		protected.POST("/models/:id/test", modelGuard, middleware.PermissionMiddleware("ai:model:list"), modelHandler.TestModel)
		protected.POST("/models", modelGuard, middleware.PermissionMiddleware("ai:model:create"), modelHandler.CreateModel)
		protected.PUT("/models/:id", modelGuard, middleware.PermissionMiddleware("ai:model:update"), modelHandler.UpdateModel)
		protected.DELETE("/models/:id", modelGuard, middleware.PermissionMiddleware("ai:model:delete"), modelHandler.DeleteModel)

		// AI 调用记录与统计
		protected.GET("/usage/logs", middleware.PermissionMiddleware("ai:usage:list"), usageHandler.ListUsageLogs)
		protected.GET("/usage/stats/daily", middleware.PermissionMiddleware("ai:usage:list"), usageHandler.GetDailyStats)
		protected.GET("/usage/stats/top-users", middleware.PermissionMiddleware("ai:usage:list"), usageHandler.GetTopUsers)
		protected.GET("/usage/stats/summary", middleware.PermissionMiddleware("ai:usage:list"), usageHandler.GetUsageSummary)

		// AI 配额管理
		protected.GET("/quotas", middleware.PermissionMiddleware("ai:quota:list"), quotaHandler.ListQuotas)
		protected.POST("/quotas", middleware.PermissionMiddleware("ai:quota:update"), quotaHandler.UpsertQuota)
		protected.DELETE("/quotas/:id", middleware.PermissionMiddleware("ai:quota:delete"), quotaHandler.DeleteQuota)

		// AI Gateway 外部访问密钥（sk-gf-*）管理
		protected.GET("/api-keys", middleware.PermissionMiddleware("ai:model:list"), handler.ListAPIKeys)
		protected.POST("/api-keys", middleware.PermissionMiddleware("ai:model:create"), handler.CreateAPIKey)
		protected.POST("/api-keys/:id/revoke", middleware.PermissionMiddleware("ai:model:update"), handler.RevokeAPIKey)
		protected.DELETE("/api-keys/:id", middleware.PermissionMiddleware("ai:model:delete"), handler.DeleteAPIKey)

		// MCP Server 与租户自定义 HTTP/Webhook 工具管理
		protected.GET("/mcp-servers", middleware.PermissionMiddleware("ai:agent:list"), handler.ListMCPServers)
		protected.POST("/mcp-servers", middleware.PermissionMiddleware("ai:agent:write"), handler.CreateMCPServer)
		protected.PUT("/mcp-servers/:id", middleware.PermissionMiddleware("ai:agent:write"), handler.UpdateMCPServer)
		protected.DELETE("/mcp-servers/:id", middleware.PermissionMiddleware("ai:agent:write"), handler.DeleteMCPServer)
		protected.POST("/mcp-servers/:id/sync", middleware.PermissionMiddleware("ai:agent:write"), handler.SyncMCPServer)
		protected.GET("/mcp-servers/:id/resources", middleware.PermissionMiddleware("ai:agent:list"), handler.ListMCPResources)
		protected.POST("/mcp-servers/:id/resources/read", middleware.PermissionMiddleware("ai:agent:list"), handler.ReadMCPResource)
		protected.GET("/mcp-servers/:id/prompts", middleware.PermissionMiddleware("ai:agent:list"), handler.ListMCPPrompts)
		protected.POST("/mcp-servers/:id/prompts/get", middleware.PermissionMiddleware("ai:agent:list"), handler.GetMCPPrompt)

		protected.GET("/custom-tools", middleware.PermissionMiddleware("ai:agent:list"), handler.ListCustomTools)
		protected.POST("/custom-tools", middleware.PermissionMiddleware("ai:agent:write"), handler.CreateCustomTool)
		protected.PUT("/custom-tools/:id", middleware.PermissionMiddleware("ai:agent:write"), handler.UpdateCustomTool)
		protected.DELETE("/custom-tools/:id", middleware.PermissionMiddleware("ai:agent:write"), handler.DeleteCustomTool)

		// Agent Kernel：运行时中立的定义版本、可靠 Run 与事件流。
		protected.GET("/agent-kernel/tools", middleware.PermissionMiddleware("ai:agent:list"), handler.ListAgentTools)
		protected.GET("/agent-kernel/agents", middleware.PermissionMiddleware("ai:agent:list"), handler.ListAgentDefinitions)
		protected.POST("/agent-kernel/agents", middleware.PermissionMiddleware("ai:agent:write"), handler.CreateAgentDefinition)
		protected.GET("/agent-kernel/agents/:id", middleware.PermissionMiddleware("ai:agent:list"), handler.GetAgentDefinition)
		protected.PATCH("/agent-kernel/agents/:id", middleware.PermissionMiddleware("ai:agent:write"), handler.UpdateAgentDefinition)
		protected.GET("/agent-kernel/agents/:id/versions", middleware.PermissionMiddleware("ai:agent:list"), handler.ListAgentVersions)
		protected.POST("/agent-kernel/agents/:id/versions", middleware.PermissionMiddleware("ai:agent:write"), handler.PublishAgentVersion)
		protected.GET("/agent-kernel/agents/:id/versions/diff", middleware.PermissionMiddleware("ai:agent:list"), handler.CompareAgentVersions)
		protected.GET("/agent-kernel/agents/:id/channels", middleware.PermissionMiddleware("ai:agent:list"), handler.GetAgentReleaseChannel)
		protected.PUT("/agent-kernel/agents/:id/channels", middleware.PermissionMiddleware("ai:agent:write"), handler.SetAgentReleaseChannel)
		protected.POST("/agent-kernel/agents/:id/runs", middleware.PermissionMiddleware("ai:agent:run"), handler.CreateAgentRun)
		protected.POST("/agent-kernel/playground", middleware.PermissionMiddleware("ai:agent:run"), handler.RunAgentPlayground)
		protected.GET("/agent-kernel/sessions", middleware.PermissionMiddleware("ai:agent:list"), handler.ListAgentSessions)
		protected.GET("/agent-kernel/sessions/:id", middleware.PermissionMiddleware("ai:agent:list"), handler.GetAgentSession)
		protected.GET("/agent-kernel/approvals", middleware.PermissionMiddleware("ai:agent:list"), handler.ListAgentApprovals)
		protected.GET("/agent-kernel/runs", middleware.PermissionMiddleware("ai:agent:list"), handler.ListAgentRuns)
		protected.GET("/agent-kernel/runs/:id", middleware.PermissionMiddleware("ai:agent:list"), handler.GetAgentRun)
		protected.POST("/agent-kernel/runs/:id/cancel", middleware.PermissionMiddleware("ai:agent:run"), handler.CancelAgentRun)
		protected.POST("/agent-kernel/runs/:id/approve", middleware.PermissionMiddleware("ai:agent:approve"), handler.ApproveAgentRun)
		protected.POST("/agent-kernel/runs/:id/reject", middleware.PermissionMiddleware("ai:agent:approve"), handler.RejectAgentRun)
		// 事件流是长连接且按 run 状态周期轮询：限的是**新建连接**频率，
		// 防疯狂重连/并发建连打爆事件表；正常开关抽屉远低于该阈值。
		// 配置提成变量是为了让测试针对**同一份**阈值断言，而不是另写一遍字面量。
		protected.GET("/agent-kernel/runs/:id/events",
			middleware.RateLimit(agentEventStreamRateLimit),
			middleware.PermissionMiddleware("ai:agent:list"), handler.StreamAgentRunEvents)

		// Agent 触发器（定时与 Webhook）与评测集批量回归
		protected.GET("/agent-kernel/triggers", middleware.PermissionMiddleware("ai:agent:list"), handler.ListAgentTriggers)
		protected.POST("/agent-kernel/triggers", middleware.PermissionMiddleware("ai:agent:write"), handler.CreateAgentTrigger)
		protected.PUT("/agent-kernel/triggers/:id", middleware.PermissionMiddleware("ai:agent:write"), handler.UpdateAgentTrigger)
		protected.DELETE("/agent-kernel/triggers/:id", middleware.PermissionMiddleware("ai:agent:write"), handler.DeleteAgentTrigger)
		protected.POST("/agent-kernel/triggers/:id/fire", middleware.PermissionMiddleware("ai:agent:run"), handler.FireAgentTrigger)
		protected.POST("/agent-kernel/triggers/dispatch-event", middleware.PermissionMiddleware("ai:agent:run"), handler.DispatchAgentEventTrigger)

		protected.GET("/agent-kernel/eval-suites", middleware.PermissionMiddleware("ai:agent:list"), handler.ListAgentEvalSuites)
		protected.POST("/agent-kernel/eval-suites", middleware.PermissionMiddleware("ai:agent:write"), handler.CreateAgentEvalSuite)
		protected.PUT("/agent-kernel/eval-suites/:id", middleware.PermissionMiddleware("ai:agent:write"), handler.UpdateAgentEvalSuite)
		protected.DELETE("/agent-kernel/eval-suites/:id", middleware.PermissionMiddleware("ai:agent:write"), handler.DeleteAgentEvalSuite)
		protected.POST("/agent-kernel/eval-suites/:id/run", middleware.PermissionMiddleware("ai:agent:run"), handler.RunAgentEvalSuite)
		protected.GET("/agent-kernel/eval-runs", middleware.PermissionMiddleware("ai:agent:list"), handler.ListAgentEvalRuns)
		protected.GET("/agent-kernel/eval-runs/compare", middleware.PermissionMiddleware("ai:agent:list"), handler.CompareAgentEvalRuns)
		protected.GET("/agent-kernel/eval-runs/:id", middleware.PermissionMiddleware("ai:agent:list"), handler.GetAgentEvalRun)

		// Agent 持久化长期记忆（user / agent / tenant 作用域隔离）
		protected.GET("/agent-kernel/memories", middleware.PermissionMiddleware("ai:agent:list"), handler.ListAgentMemories)
		protected.POST("/agent-kernel/memories", middleware.PermissionMiddleware("ai:agent:write"), handler.CreateAgentMemory)
		protected.DELETE("/agent-kernel/memories/:id", middleware.PermissionMiddleware("ai:agent:write"), handler.DeleteAgentMemory)

		// A2A (Agent-to-Agent) Agent Card 发现端点
		protected.GET("/a2a/agents/:id/agent-card.json", middleware.PermissionMiddleware("ai:agent:list"), handler.GetAgentCard)

		// 独立 AI DAG 工作流编排引擎（Decision D3）
		protected.GET("/workflows", middleware.PermissionMiddleware("ai:agent:list"), handler.ListWorkflows)
		protected.POST("/workflows", middleware.PermissionMiddleware("ai:agent:write"), handler.CreateWorkflow)
		protected.GET("/workflows/:id", middleware.PermissionMiddleware("ai:agent:list"), handler.GetWorkflow)
		protected.PUT("/workflows/:id", middleware.PermissionMiddleware("ai:agent:write"), handler.UpdateWorkflow)
		protected.DELETE("/workflows/:id", middleware.PermissionMiddleware("ai:agent:write"), handler.DeleteWorkflow)
		protected.POST("/workflows/:id/runs", middleware.PermissionMiddleware("ai:agent:run"), handler.StartWorkflowRun)
		protected.GET("/workflow-runs", middleware.PermissionMiddleware("ai:agent:list"), handler.ListWorkflowRuns)
		protected.GET("/workflow-runs/:run_id", middleware.PermissionMiddleware("ai:agent:list"), handler.GetWorkflowRun)
		protected.POST("/workflow-runs/:run_id/resume", middleware.PermissionMiddleware("ai:agent:approve"), handler.ResumeWorkflowRun)
		protected.POST("/workflow-runs/:run_id/cancel", middleware.PermissionMiddleware("ai:agent:run"), handler.CancelWorkflowRun)
	}
}
