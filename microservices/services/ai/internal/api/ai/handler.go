// Package ai wires the AI service HTTP handlers: chat streaming,
// conversation management, knowledge base, and AI-generated reports.
package ai

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/go-admin-kit/services/ai/internal/agentadapter"
	"github.com/go-admin-kit/services/ai/internal/agentcore"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	identityv1 "github.com/go-admin-kit/services/api/gen/identity/v1"
	"github.com/go-admin-kit/services/shared/pkg/response"
)

// StatusInfo is the provider metadata surfaced by GET /ai/status, resolved
// per request so console edits to the ai.provider setting show up live.
type StatusInfo struct {
	Configured bool
	Provider   string
	ChatModel  string
	EmbedModel string
	ImageModel string
}

// StatusSource resolves the current provider status.
type StatusSource func(ctx context.Context) StatusInfo

// IdentityDepartmentMemberLister is the minimal identityclient surface needed
// to resolve department-scoped Agent visibility without querying users directly.
type IdentityDepartmentMemberLister interface {
	Org(ctx context.Context, tenantID uint64) (*identityv1.OrgResponse, error)
	DepartmentMembers(ctx context.Context, deptID, tenantID uint64) ([]uint64, error)
}

// Handler groups the AI endpoints and their dependencies.
type Handler struct {
	status    StatusSource
	chat      aisvc.ChatService
	knowledge aisvc.KnowledgeService
	insight   aisvc.InsightService
	usage     *aisvc.AIUsageService
	models    *aisvc.AIModelService
	router    *aisvc.ModelRouter
	gateway   *aisvc.GatewayService
	tools     *aisvc.ToolsService
	agents    *agentcore.Service
	studio    *aisvc.AgentStudioService
	workflows *aisvc.WorkflowService
	memories  *aisvc.MemoryService
	images    *aisvc.ImageStore
	identity  IdentityDepartmentMemberLister
}

// NewHandler builds the AI endpoint handler.
func NewHandler(status StatusSource, chat aisvc.ChatService, knowledge aisvc.KnowledgeService, insight aisvc.InsightService) *Handler {
	return &Handler{
		status:    status,
		chat:      chat,
		knowledge: knowledge,
		insight:   insight,
		usage:     nil, // 可选依赖
	}
}

// SetUsageService 注入 usage service（可选）
func (h *Handler) SetUsageService(svc *aisvc.AIUsageService) {
	h.usage = svc
}

// SetModelService injects the non-secret model metadata source used to
// attribute usage and calculate cost.
func (h *Handler) SetModelService(svc *aisvc.AIModelService) {
	h.models = svc
}

// SetModelRouter injects the unified ai_models router into handler and its
// chat/knowledge/insight services.
func (h *Handler) SetModelRouter(r *aisvc.ModelRouter) {
	h.router = r
	h.chat.SetModelRouter(r)
	h.knowledge.SetModelRouter(r)
	h.insight.SetModelRouter(r)
	h.chat.SetKnowledgeService(&h.knowledge)
}

// SetGatewayService injects the OpenAI-compatible AI Gateway key & rate-limit service.
func (h *Handler) SetGatewayService(svc *aisvc.GatewayService) {
	h.gateway = svc
}

// SetToolsService injects the MCP server and custom HTTP tool registry service.
func (h *Handler) SetToolsService(svc *aisvc.ToolsService) {
	h.tools = svc
}

// SetAgentService injects the runtime-neutral Agent Kernel application API.
func (h *Handler) SetAgentService(svc *agentcore.Service) {
	h.agents = svc
}

// SetAgentStudioService injects the Agent triggers & eval suite service.
func (h *Handler) SetAgentStudioService(svc *aisvc.AgentStudioService) {
	h.studio = svc
}

// SetWorkflowService injects the independent AI DAG workflow orchestration service.
func (h *Handler) SetWorkflowService(svc *aisvc.WorkflowService) {
	h.workflows = svc
}

// SetMemoryService injects the durable long-term Agent memory store.
func (h *Handler) SetMemoryService(svc *aisvc.MemoryService) {
	h.memories = svc
}

// SetImageStore injects the generated image persistence store.
func (h *Handler) SetImageStore(store *aisvc.ImageStore) {
	h.images = store
}

// SetIdentityClient injects the shared identityclient used to resolve
// department-scoped owner IDs without issuing direct SQL against users.
func (h *Handler) SetIdentityClient(client IdentityDepartmentMemberLister) {
	h.identity = client
}

// SetToolRegistry injects the shared server-owned tool registry into chat.
func (h *Handler) SetToolRegistry(reg *agentcore.ToolRegistry) {
	h.chat.SetToolRegistry(reg)
}

// SetChatImageGenerator injects the persisted image generator used by direct image mode.
func (h *Handler) SetChatImageGenerator(fn agentadapter.ImageGeneratorFunc) {
	h.chat.SetImageGenerator(fn)
}

// GetStatus reports provider configuration, active hybrid models, and knowledge-base size.
func (h *Handler) GetStatus(c *gin.Context) {
	ctx := c.Request.Context()
	status := h.status(ctx)
	var activeSummary aisvc.ActiveModelsSummary
	if h.router != nil {
		activeSummary = h.router.SummarizeActiveModels(ctx)
	}
	configured := status.Configured || activeSummary.EnabledCount > 0 || (h.router != nil && h.router.HasConfiguredModel(ctx, ""))
	provider := status.Provider
	chatModel := status.ChatModel
	embedModel := status.EmbedModel
	imageModel := status.ImageModel
	if activeSummary.ChatModel != "" {
		chatModel = activeSummary.ChatModel
		if activeSummary.Provider != "" {
			provider = activeSummary.Provider
		}
	}
	if activeSummary.EmbedModel != "" {
		embedModel = activeSummary.EmbedModel
	}
	if activeSummary.ImageModel != "" {
		imageModel = activeSummary.ImageModel
	}
	hasImageModel := activeSummary.ImageModel != "" || (status.Configured && status.ImageModel != "")
	var documents int64
	if configured {
		if count, err := h.knowledge.CountDocuments(ctx); err == nil {
			documents = count
		}
	}
	response.Success(c, gin.H{
		"configured":      configured,
		"provider":        provider,
		"chat_model":      chatModel,
		"embed_model":     embedModel,
		"image_model":     imageModel,
		"has_image_model": hasImageModel,
		"hybrid_mode":     activeSummary.HybridMode || (chatModel != "" && imageModel != ""),
		"active_models":   activeSummary,
		"kb_documents":    documents,
	})
}

// requireConfigured writes 503 AI_NOT_CONFIGURED and returns false when no
// provider credentials are present in either legacy settings or ai_models.
func (h *Handler) requireConfigured(c *gin.Context) bool {
	if h.status(c.Request.Context()).Configured {
		return true
	}
	if h.router != nil && h.router.HasConfiguredModel(c.Request.Context(), "") {
		return true
	}
	response.ErrorWithCode(c, http.StatusServiceUnavailable, response.ErrorCodeAINotConfigured,
		"AI provider is not configured; configure an enabled model in AI Models or set AI_API_KEY")
	return false
}

// currentUserID reads the authenticated user from the gin context.
func currentUserID(c *gin.Context) (uint, bool) {
	value, exists := c.Get("user_id")
	if !exists {
		return 0, false
	}
	userID, ok := value.(uint)
	return userID, ok
}

// requireUserID resolves the authenticated user or writes a 401.
func requireUserID(c *gin.Context) (uint, bool) {
	userID, ok := currentUserID(c)
	if !ok {
		response.UnauthorizedWithCode(c, response.ErrorCodeAuthContextMissing, "user not found in context")
	}
	return userID, ok
}
