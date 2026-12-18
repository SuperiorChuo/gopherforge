package ai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	"github.com/go-admin-kit/services/shared/pkg/response"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

const usageRecordTimeout = 5 * time.Second

// chatRequest is the POST /ai/chat body.
type chatRequest struct {
	ConversationID   uint                   `json:"conversation_id"`
	Message          string                 `json:"message" binding:"required"`
	Images           []string               `json:"images"`
	Attachments      []aisvc.ChatAttachment `json:"attachments"`
	UseKnowledgeBase bool                   `json:"use_knowledge_base"`
	CollectionID     *uint                  `json:"collection_id"`
	ModelID          uint64                 `json:"model_id"`
	Model            string                 `json:"model"`
	Mode             string                 `json:"mode"`
	EnableTools      bool                   `json:"enable_tools"`
	Tools            []string               `json:"tools"`
	ImageModelID     uint64                 `json:"image_model_id"`
	ImageSize        string                 `json:"image_size"`
	Temperature      *float64               `json:"temperature"`
	MaxTokens        *int                   `json:"max_tokens"`
	ResponseFormat   json.RawMessage        `json:"response_format"`
	ReasoningEffort  string                 `json:"reasoning_effort"`
}

// ListChatTools returns the tools available to the current user in AI Assistant.
// GET /api/v1/ai/chat/tools
func (h *Handler) ListChatTools(c *gin.Context) {
	tools := h.chat.ListAvailableTools(c.Request.Context())
	response.Success(c, gin.H{"list": tools})
}

// Chat streams one chat turn as Server-Sent Events. The stream carries
// delta events while the model generates, a final done event with the
// persisted identifiers, and an error event if the turn fails mid-stream.
func (h *Handler) Chat(c *gin.Context) {
	if !h.requireConfigured(c) {
		return
	}
	userID, ok := requireUserID(c)
	if !ok {
		return
	}

	var req chatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "message is required")
		return
	}

	h.streamChatTurn(c, userID, req)
}

func (h *Handler) streamChatTurn(c *gin.Context, userID uint, req chatRequest) {
	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		response.InternalServerError(c, "streaming unsupported by response writer")
		return
	}

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Writer.WriteHeader(http.StatusOK)
	flusher.Flush()

	writeEvent := func(payload any) error {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		if _, err := c.Writer.WriteString("data: " + string(data) + "\n\n"); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}

	startedAt := time.Now()
	result, err := h.chat.StreamChatWithEvents(c.Request.Context(), aisvc.ChatRequest{
		ConversationID:   req.ConversationID,
		UserID:           userID,
		Message:          req.Message,
		Images:           req.Images,
		Attachments:      req.Attachments,
		UseKnowledgeBase: req.UseKnowledgeBase,
		CollectionID:     req.CollectionID,
		ModelID:          req.ModelID,
		Model:            req.Model,
		Mode:             req.Mode,
		EnableTools:      req.EnableTools,
		Tools:            req.Tools,
		ImageModelID:     req.ImageModelID,
		ImageSize:        req.ImageSize,
		Options: aiclient.ChatOptions{
			Temperature:     req.Temperature,
			MaxTokens:       req.MaxTokens,
			ResponseFormat:  req.ResponseFormat,
			ReasoningEffort: req.ReasoningEffort,
		},
	}, func(ev aisvc.ChatStreamEvent) error {
		switch ev.Type {
		case "reasoning":
			if ev.Reasoning == "" {
				return nil
			}
			return writeEvent(gin.H{"type": "reasoning", "content": ev.Reasoning})
		case "tool_call", "tool_result":
			if ev.ToolCall == nil {
				return nil
			}
			return writeEvent(gin.H{"type": ev.Type, "tool_call": ev.ToolCall})
		default:
			if ev.Done || ev.Content == "" {
				return nil
			}
			return writeEvent(gin.H{"type": "delta", "content": ev.Content})
		}
	})
	latencyMs := int(time.Since(startedAt).Milliseconds())
	op := localmodel.AIOperationChat
	if req.Mode == "image" {
		op = localmodel.AIOperationImage
	}
	if err != nil {
		message := "chat completion failed"
		if req.Mode == "image" || errors.Is(err, aisvc.ErrConversationNotFound) || errors.Is(err, aisvc.ErrModelNotFound) || errors.Is(err, aisvc.ErrModelUnavailable) {
			message = err.Error()
		}
		// 记录失败的调用
		h.recordUsageOp(c, userID, op, req.Model, nil, 0, latencyMs, err)
		_ = writeEvent(gin.H{"type": "error", "message": message})
		return
	}

	// 记录成功的调用
	h.recordUsageOp(c, userID, op, result.ModelName, result.Usage, result.ImageCount, latencyMs, nil)

	_ = writeEvent(gin.H{
		"type":            "done",
		"conversation_id": result.ConversationID,
		"message_id":      result.MessageID,
		"model":           result.ModelName,
		"citations":       result.Citations,
		"tool_calls":      result.ToolCalls,
	})
}

// SubmitMessageFeedback records thumbs-up/down feedback on a message.
// POST /api/v1/ai/conversations/:id/messages/:msg_id/feedback
func (h *Handler) SubmitMessageFeedback(c *gin.Context) {
	userID, ok := requireUserID(c)
	if !ok {
		return
	}
	convID, ok := parseIDParam(c)
	if !ok {
		return
	}
	msgIDRaw, err := strconv.ParseUint(c.Param("msg_id"), 10, 32)
	if err != nil || msgIDRaw == 0 {
		response.BadRequest(c, "invalid msg_id")
		return
	}
	var body struct {
		Rating  string `json:"rating" binding:"required"`
		Comment string `json:"comment"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, "rating is required")
		return
	}
	fb, err := h.chat.SubmitMessageFeedback(c.Request.Context(), convID, uint(msgIDRaw), userID, body.Rating, body.Comment)
	if err != nil {
		if errors.Is(err, aisvc.ErrInvalidFeedback) {
			response.BadRequest(c, err.Error())
			return
		}
		if errors.Is(err, aisvc.ErrConversationNotFound) || errors.Is(err, aisvc.ErrMessageNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		writeAIServiceError(c, "submit feedback failed", err)
		return
	}
	response.Success(c, fb)
}

// RegenerateConversation deletes the latest assistant reply and streams a fresh answer for the last user message.
// POST /api/v1/ai/conversations/:id/regenerate
func (h *Handler) RegenerateConversation(c *gin.Context) {
	if !h.requireConfigured(c) {
		return
	}
	userID, ok := requireUserID(c)
	if !ok {
		return
	}
	convID, ok := parseIDParam(c)
	if !ok {
		return
	}
	var req chatRequest
	_ = c.ShouldBindJSON(&req)
	lastUserPrompt, err := h.chat.PrepareRegenerate(c.Request.Context(), convID, userID)
	if err != nil {
		if errors.Is(err, aisvc.ErrConversationNotFound) || errors.Is(err, aisvc.ErrMessageNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		writeAIServiceError(c, "regenerate failed", err)
		return
	}
	req.ConversationID = convID
	req.Message = lastUserPrompt
	h.streamChatTurn(c, userID, req)
}

// EditConversationMessage replaces a prior user message, truncates subsequent turns, and streams a new completion.
// POST /api/v1/ai/conversations/:id/messages/:msg_id/edit
func (h *Handler) EditConversationMessage(c *gin.Context) {
	if !h.requireConfigured(c) {
		return
	}
	userID, ok := requireUserID(c)
	if !ok {
		return
	}
	convID, ok := parseIDParam(c)
	if !ok {
		return
	}
	msgIDRaw, err := strconv.ParseUint(c.Param("msg_id"), 10, 32)
	if err != nil || msgIDRaw == 0 {
		response.BadRequest(c, "invalid msg_id")
		return
	}
	var req chatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "message is required")
		return
	}
	if err := h.chat.PrepareEditMessage(c.Request.Context(), convID, uint(msgIDRaw), userID, req.Message); err != nil {
		if errors.Is(err, aisvc.ErrCannotEditRole) {
			response.BadRequest(c, err.Error())
			return
		}
		if errors.Is(err, aisvc.ErrConversationNotFound) || errors.Is(err, aisvc.ErrMessageNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		writeAIServiceError(c, "edit message failed", err)
		return
	}
	req.ConversationID = convID
	h.streamChatTurn(c, userID, req)
}

// recordUsage preserves the chat-only usage recording entrypoint used by tests.
func (h *Handler) recordUsage(c *gin.Context, userID uint, usage *aiclient.Usage, err error) {
	h.recordUsageOp(c, userID, localmodel.AIOperationChat, "", usage, 0, 0, err)
}

// recordUsageOp 记录任意 AI 调用（chat / image / embed）到 ai_usage_logs，并补齐延迟、IP、UA 与 RequestID。
func (h *Handler) recordUsageOp(
	c *gin.Context,
	userID uint,
	operation string,
	modelNameOverride string,
	usage *aiclient.Usage,
	imageCount int,
	latencyMs int,
	err error,
) {
	if h.usage == nil {
		return // usage service 未注入，跳过记录
	}

	// Usage persistence must outlive a disconnected/cancelled streaming request,
	// while retaining tenant and auth values carried by its context.
	recordBaseCtx := context.WithoutCancel(c.Request.Context())
	status := h.status(recordBaseCtx)
	modelName := modelNameOverride
	if modelName == "" {
		switch operation {
		case localmodel.AIOperationEmbed:
			modelName = status.EmbedModel
		case localmodel.AIOperationImage:
			modelName = status.ImageModel
		default:
			modelName = status.ChatModel
		}
	}
	if modelName == "" {
		modelName = status.ChatModel
	}
	if modelName == "" {
		modelName = "unknown"
	}

	tenantID := tenant.FromContextOrDefault(c.Request.Context())
	var tenantIDPtr *uint64
	if tenantID > 0 {
		tid := uint64(tenantID)
		tenantIDPtr = &tid
	}

	var userIDPtr *uint64
	if userID > 0 {
		uid := uint64(userID)
		userIDPtr = &uid
	}
	username, _ := c.Get("username")
	usernameStr, _ := username.(string)

	reqID := c.GetString("request_id")
	if reqID == "" {
		reqID = c.GetHeader("X-Request-ID")
	}
	ua := c.Request.UserAgent()
	if len(ua) > 255 {
		ua = ua[:255]
	}
	var latencyPtr *int
	if latencyMs >= 0 {
		v := latencyMs
		latencyPtr = &v
	}

	log := &localmodel.AIUsageLog{
		ModelName:  modelName,
		UserID:     userIDPtr,
		Username:   usernameStr,
		TenantID:   tenantIDPtr,
		Operation:  operation,
		ImageCount: imageCount,
		LatencyMs:  latencyPtr,
		Status:     localmodel.AIUsageStatusSuccess,
		RequestID:  reqID,
		IP:         c.ClientIP(),
		UserAgent:  ua,
		CreatedAt:  time.Now(),
	}

	if usage != nil {
		log.PromptTokens = &usage.PromptTokens
		log.CompletionTokens = &usage.CompletionTokens
		log.TotalTokens = &usage.TotalTokens
	}

	if err != nil {
		log.Status = localmodel.AIUsageStatusError
		log.ErrorMsg = err.Error()
	}

	// 异步记录，不影响主流程。模型查询只取 ID 与费率，不解密 API Key。
	go func(baseCtx context.Context) {
		recordCtx, cancel := context.WithTimeout(baseCtx, usageRecordTimeout)
		defer cancel()
		if h.models != nil {
			if pricing, lookupErr := h.models.GetUsagePricingByName(recordCtx, modelName); lookupErr == nil {
				log.ModelID = pricing.ID
				log.ModelName = pricing.Name
				if usage != nil {
					log.Cost = calculateUsageCost(usage, pricing)
				}
				if imageCount > 0 && pricing.CostPerImage > 0 {
					log.Cost += float64(imageCount) * pricing.CostPerImage
				}
			}
		}
		_ = h.usage.RecordUsage(recordCtx, log)
	}(recordBaseCtx)
}

func calculateUsageCost(usage *aiclient.Usage, pricing *aisvc.AIModelUsagePricing) float64 {
	if pricing == nil {
		return 0
	}
	return pricing.CostForUsage(usage)
}

// ListConversations returns one page of the current user's conversations.
func (h *Handler) ListConversations(c *gin.Context) {
	userID, ok := requireUserID(c)
	if !ok {
		return
	}
	req := paginationFromQuery(c)
	conversations, total, err := h.chat.ListConversations(c.Request.Context(), userID, req)
	if err != nil {
		writeAIServiceError(c, "list conversations failed", err)
		return
	}
	response.PageSuccess(c, conversations, total, req.Page, req.PageSize)
}

// ListConversationMessages returns one keyset page of a conversation owned by
// the current user, newest window first. Query params: limit (default 50, max
// 200) and before_id (exclusive cursor; omit for the newest page). The
// response carries list / has_more / next_before_id so the client can walk
// backwards through a long conversation instead of loading every turn.
func (h *Handler) ListConversationMessages(c *gin.Context) {
	userID, ok := requireUserID(c)
	if !ok {
		return
	}
	conversationID, ok := parseIDParam(c)
	if !ok {
		return
	}
	limit, ok := parseUintQuery(c, "limit")
	if !ok {
		return
	}
	beforeID, ok := parseUintQuery(c, "before_id")
	if !ok {
		return
	}

	messages, hasMore, err := h.chat.ListMessages(c.Request.Context(), conversationID, userID, beforeID, int(limit))
	if err != nil {
		writeAIServiceError(c, "list conversation messages failed", err)
		return
	}

	// next_before_id is the oldest id of this window: feed it back as
	// before_id to fetch the page before it (0 when nothing older remains).
	var nextBeforeID uint
	if hasMore && len(messages) > 0 {
		nextBeforeID = messages[0].ID
	}
	response.Success(c, gin.H{
		"list":           messages,
		"has_more":       hasMore,
		"next_before_id": nextBeforeID,
	})
}

// parseUintQuery reads an optional non-negative integer query param
// (absent or empty → 0). It rejects malformed values instead of silently
// falling back, so a typo cannot quietly change the page being read.
func parseUintQuery(c *gin.Context, name string) (uint, bool) {
	raw := c.Query(name)
	if raw == "" {
		return 0, true
	}
	value, err := strconv.ParseUint(raw, 10, 32)
	if err != nil {
		response.BadRequest(c, "invalid "+name)
		return 0, false
	}
	return uint(value), true
}

// DeleteConversation removes one conversation owned by the current user.
func (h *Handler) DeleteConversation(c *gin.Context) {
	userID, ok := requireUserID(c)
	if !ok {
		return
	}
	conversationID, ok := parseIDParam(c)
	if !ok {
		return
	}
	if err := h.chat.DeleteConversation(c.Request.Context(), conversationID, userID); err != nil {
		writeAIServiceError(c, "delete conversation failed", err)
		return
	}
	response.Success(c, nil)
}

// parseIDParam reads the :id path parameter or writes a 400.
func parseIDParam(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		response.BadRequest(c, "invalid id")
		return 0, false
	}
	return uint(id), true
}
