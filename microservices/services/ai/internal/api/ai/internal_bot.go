package ai

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	"github.com/go-admin-kit/services/ai/internal/middleware"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	"github.com/go-admin-kit/services/shared/pkg/response"
)

type internalBotCompleteRequest struct {
	TenantID     uint                        `json:"tenant_id"`
	ModelID      uint64                      `json:"model_id"`
	Model        string                      `json:"model"`
	System       string                      `json:"system"`
	Messages     []aisvc.StatelessBotMessage `json:"messages" binding:"required"`
	Stream       bool                        `json:"stream"`
	EnableTools  bool                        `json:"enable_tools"`
	CollectionID *uint                       `json:"collection_id"`
	Temperature  *float64                    `json:"temperature"`
	MaxTokens    *int                        `json:"max_tokens"`
}

// InternalBotComplete handles POST /api/v1/ai/internal/bot/complete.
// Called by im-service over the internal network (X-Internal-Token == AI_INTERNAL_TOKEN)
// so customer service bots unify with ai_models, multi-provider failover, Vision,
// read-only tool calling, and usage accounting.
func (h *Handler) InternalBotComplete(c *gin.Context) {
	expected := strings.TrimSpace(os.Getenv("AI_INTERNAL_TOKEN"))
	if expected == "" {
		response.Error(c, http.StatusServiceUnavailable, "internal bot complete not configured")
		return
	}
	if subtle.ConstantTimeCompare([]byte(c.GetHeader("X-Internal-Token")), []byte(expected)) != 1 {
		response.Unauthorized(c, "invalid internal token")
		return
	}

	var req internalBotCompleteRequest
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Messages) == 0 {
		response.BadRequest(c, "messages are required")
		return
	}

	tenantID := req.TenantID
	if tenantID == 0 {
		if raw := strings.TrimSpace(c.GetHeader("X-Auth-Tenant-ID")); raw != "" {
			if n, err := strconv.ParseUint(raw, 10, 64); err == nil && n > 0 {
				tenantID = uint(n)
			}
		}
	}
	if tenantID == 0 {
		response.BadRequest(c, "positive tenant_id is required")
		return
	}

	ctx := context.WithValue(c.Request.Context(), middleware.TenantIDContextKey, tenantID)
	c.Request = c.Request.WithContext(ctx)
	c.Set("username", "im-bot")

	if !h.requireConfigured(c) {
		return
	}

	botReq := aisvc.StatelessBotRequest{
		ModelID:      req.ModelID,
		Model:        req.Model,
		System:       req.System,
		Messages:     req.Messages,
		EnableTools:  req.EnableTools,
		CollectionID: req.CollectionID,
		Options: aiclient.ChatOptions{
			Temperature: req.Temperature,
			MaxTokens:   req.MaxTokens,
		},
	}

	startedAt := time.Now()
	if !req.Stream {
		res, err := h.chat.StreamStatelessBotChat(ctx, botReq, nil)
		latencyMs := int(time.Since(startedAt).Milliseconds())
		modelName := req.Model
		var usage *aiclient.Usage
		if res != nil {
			if res.ModelName != "" {
				modelName = res.ModelName
			}
			usage = res.Usage
		}
		h.recordUsageOp(c, 0, localmodel.AIOperationChat, modelName, usage, 0, latencyMs, err)
		if err != nil {
			writeAIServiceError(c, "internal bot completion failed", err)
			return
		}
		response.Success(c, gin.H{
			"content":    res.Content,
			"model":      res.ModelName,
			"tool_calls": res.ToolCalls,
		})
		return
	}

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

	res, err := h.chat.StreamStatelessBotChat(ctx, botReq, func(ev aisvc.ChatStreamEvent) error {
		switch ev.Type {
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
	if err != nil {
		h.recordUsageOp(c, 0, localmodel.AIOperationChat, req.Model, nil, 0, latencyMs, err)
		_ = writeEvent(gin.H{"type": "error", "message": err.Error()})
		return
	}
	h.recordUsageOp(c, 0, localmodel.AIOperationChat, res.ModelName, res.Usage, 0, latencyMs, nil)
	_ = writeEvent(gin.H{
		"type":       "done",
		"content":    res.Content,
		"model":      res.ModelName,
		"tool_calls": res.ToolCalls,
	})
}
