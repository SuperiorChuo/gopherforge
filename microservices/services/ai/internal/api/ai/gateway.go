package ai

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/ai/internal/agentcore"
	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	"github.com/go-admin-kit/services/shared/pkg/response"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

// ==================== Console API Key Management ====================

func (h *Handler) ListAPIKeys(c *gin.Context) {
	if h.gateway == nil {
		response.Success(c, gin.H{"list": []localmodel.AIApiKey{}})
		return
	}
	tenantID := tenant.FromContextOrDefault(c.Request.Context())
	keys, err := h.gateway.ListKeys(c.Request.Context(), tenantID)
	if err != nil {
		internalServerError(c, "failed to list AI API keys", err)
		return
	}
	response.Success(c, gin.H{"list": keys})
}

func (h *Handler) CreateAPIKey(c *gin.Context) {
	if h.gateway == nil {
		response.Error(c, http.StatusServiceUnavailable, "AI gateway key service is unavailable")
		return
	}
	userID, ok := requireUserID(c)
	if !ok {
		return
	}
	var req aisvc.CreateGatewayKeyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "name is required")
		return
	}
	tenantID := tenant.FromContextOrDefault(c.Request.Context())
	res, err := h.gateway.CreateKey(c.Request.Context(), tenantID, userID, req)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, res)
}

func (h *Handler) RevokeAPIKey(c *gin.Context) {
	if h.gateway == nil {
		response.Error(c, http.StatusServiceUnavailable, "AI gateway key service is unavailable")
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "invalid api key id")
		return
	}
	tenantID := tenant.FromContextOrDefault(c.Request.Context())
	if err := h.gateway.RevokeKey(c.Request.Context(), tenantID, id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.NotFound(c, "api key not found or already revoked")
			return
		}
		internalServerError(c, "failed to revoke AI API key", err)
		return
	}
	response.Success(c, nil)
}

func (h *Handler) DeleteAPIKey(c *gin.Context) {
	if h.gateway == nil {
		response.Error(c, http.StatusServiceUnavailable, "AI gateway key service is unavailable")
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "invalid api key id")
		return
	}
	tenantID := tenant.FromContextOrDefault(c.Request.Context())
	if err := h.gateway.DeleteKey(c.Request.Context(), tenantID, id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.NotFound(c, "api key not found")
			return
		}
		internalServerError(c, "failed to delete AI API key", err)
		return
	}
	response.Success(c, nil)
}

// ==================== OpenAI-Compatible External Gateway ====================

func openAIError(c *gin.Context, status int, errType, code, msg string) {
	c.JSON(status, gin.H{
		"error": gin.H{
			"message": msg,
			"type":    errType,
			"code":    code,
		},
	})
}

func extractGatewayBearer(c *gin.Context) string {
	auth := strings.TrimSpace(c.GetHeader("Authorization"))
	if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	return strings.TrimSpace(c.GetHeader("X-API-Key"))
}

func (h *Handler) authenticateGateway(c *gin.Context, requiredScope string) (*localmodel.AIApiKey, context.Context, bool) {
	if h.gateway == nil {
		openAIError(c, http.StatusServiceUnavailable, "server_error", "gateway_unavailable", "AI gateway is not enabled")
		return nil, nil, false
	}
	rawKey := extractGatewayBearer(c)
	key, err := h.gateway.Authenticate(c.Request.Context(), rawKey, requiredScope)
	if err != nil {
		switch {
		case errors.Is(err, aisvc.ErrGatewayKeyInvalid),
			errors.Is(err, aisvc.ErrGatewayKeyRevoked),
			errors.Is(err, aisvc.ErrGatewayKeyExpired):
			openAIError(c, http.StatusUnauthorized, "invalid_request_error", "invalid_api_key", err.Error())
		case errors.Is(err, aisvc.ErrGatewayScopeDenied),
			errors.Is(err, aisvc.ErrGatewayModelDenied),
			errors.Is(err, aisvc.ErrGatewayAgentDenied):
			openAIError(c, http.StatusForbidden, "permission_error", "access_denied", err.Error())
		case errors.Is(err, aisvc.ErrGatewayRateLimited):
			openAIError(c, http.StatusTooManyRequests, "rate_limit_error", "rate_limit_exceeded", err.Error())
		case errors.Is(err, aisvc.ErrGatewayBudgetExceeded):
			openAIError(c, http.StatusTooManyRequests, "insufficient_quota", "budget_exceeded", err.Error())
		default:
			openAIError(c, http.StatusInternalServerError, "server_error", "auth_failed", "authentication failed")
		}
		return nil, nil, false
	}
	ctx := tenant.WithContext(c.Request.Context(), key.TenantID)
	c.Request = c.Request.WithContext(ctx)
	return key, ctx, true
}

// GatewayListModels serves OpenAI-compatible GET /v1/models.
func (h *Handler) GatewayListModels(c *gin.Context) {
	key, ctx, ok := h.authenticateGateway(c, "models")
	if !ok {
		return
	}
	type oaiModel struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Created int64  `json:"created"`
		OwnedBy string `json:"owned_by"`
	}
	list := make([]oaiModel, 0)
	if h.models != nil {
		models, err := h.models.ListEnabledModels(ctx)
		if err == nil {
			for _, m := range models {
				if h.gateway.CheckModelAllowed(key, m.Name) != nil {
					continue
				}
				list = append(list, oaiModel{
					ID:      m.Name,
					Object:  "model",
					Created: m.CreatedAt.Unix(),
					OwnedBy: m.Provider,
				})
			}
		}
	}
	if len(list) == 0 {
		st := h.status(ctx)
		if st.Configured && st.ChatModel != "" && h.gateway.CheckModelAllowed(key, st.ChatModel) == nil {
			list = append(list, oaiModel{
				ID:      st.ChatModel,
				Object:  "model",
				Created: time.Now().Unix(),
				OwnedBy: st.Provider,
			})
		}
	}
	c.JSON(http.StatusOK, gin.H{"object": "list", "data": list})
}

type gatewayChatMessage struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
}

func extractContentString(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parts); err == nil {
		var out []string
		for _, p := range parts {
			if p.Text != "" {
				out = append(out, p.Text)
			}
		}
		return strings.Join(out, "\n")
	}
	return trimmed
}

type gatewayChatCompletionsRequest struct {
	Model          string               `json:"model"`
	Messages       []gatewayChatMessage `json:"messages" binding:"required"`
	Stream         bool                 `json:"stream"`
	Temperature    *float64             `json:"temperature"`
	TopP           *float64             `json:"top_p"`
	MaxTokens      *int                 `json:"max_tokens"`
	ResponseFormat json.RawMessage      `json:"response_format"`
	Tools          []struct {
		Type     string `json:"type"`
		Function struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			Parameters  json.RawMessage `json:"parameters"`
		} `json:"function"`
	} `json:"tools"`
}

// GatewayChatCompletions serves OpenAI-compatible POST /v1/chat/completions
// (both streaming SSE and non-streaming JSON).
func (h *Handler) GatewayChatCompletions(c *gin.Context) {
	key, ctx, ok := h.authenticateGateway(c, "chat")
	if !ok {
		return
	}
	var req gatewayChatCompletionsRequest
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Messages) == 0 {
		openAIError(c, http.StatusBadRequest, "invalid_request_error", "invalid_body", "messages array is required")
		return
	}
	if err := h.gateway.CheckModelAllowed(key, req.Model); err != nil {
		openAIError(c, http.StatusForbidden, "permission_error", "model_not_allowed", err.Error())
		return
	}
	if h.router == nil {
		openAIError(c, http.StatusServiceUnavailable, "server_error", "router_unavailable", "AI model router is not configured")
		return
	}

	provider, modelMeta, err := h.router.ResolveProvider(ctx, 0, req.Model, localmodel.AIOperationChat)
	if err != nil {
		openAIError(c, http.StatusBadRequest, "invalid_request_error", "model_not_found", err.Error())
		return
	}
	resolvedModel := req.Model
	if modelMeta != nil {
		resolvedModel = modelMeta.Name
		if err := h.gateway.CheckModelAllowed(key, resolvedModel); err != nil {
			openAIError(c, http.StatusForbidden, "permission_error", "model_not_allowed", err.Error())
			return
		}
	} else if resolvedModel == "" {
		resolvedModel = h.status(ctx).ChatModel
	}

	opts := aiclient.ChatOptions{
		Temperature:    req.Temperature,
		TopP:           req.TopP,
		MaxTokens:      req.MaxTokens,
		ResponseFormat: req.ResponseFormat,
	}
	callCtx := aiclient.WithChatOptions(ctx, opts)
	completionID := "chatcmpl-" + shortRandomHex(12)
	created := time.Now().Unix()
	started := time.Now()

	// Non-streaming tool calling path when caller supplies OpenAI tools.
	if !req.Stream && len(req.Tools) > 0 {
		if tp, canTool := provider.(aiclient.ToolCallingProvider); canTool {
			toolReq := aiclient.ToolChatRequest{Options: opts}
			for _, m := range req.Messages {
				toolReq.Messages = append(toolReq.Messages, aiclient.ToolChatMessage{
					Role:       m.Role,
					Content:    extractContentString(m.Content),
					ToolCallID: m.ToolCallID,
				})
			}
			for _, t := range req.Tools {
				schema := t.Function.Parameters
				if len(schema) == 0 {
					schema = json.RawMessage(`{"type":"object","properties":{}}`)
				}
				toolReq.Tools = append(toolReq.Tools, aiclient.ToolDefinition{
					Name:        t.Function.Name,
					Description: t.Function.Description,
					InputSchema: schema,
				})
			}
			resp, callErr := tp.CompleteTools(callCtx, toolReq)
			latency := int(time.Since(started).Milliseconds())
			usage := &resp.Usage
			h.finishGatewayUsage(c, key, localmodel.AIOperationChat, resolvedModel, modelMeta, usage, latency, callErr)
			if callErr != nil {
				openAIError(c, http.StatusBadGateway, "upstream_error", "provider_error", "upstream provider call failed")
				return
			}
			msg := gin.H{"role": "assistant", "content": resp.Content}
			if len(resp.ToolCalls) > 0 {
				var oaiCalls []gin.H
				for _, tc := range resp.ToolCalls {
					oaiCalls = append(oaiCalls, gin.H{
						"id":   tc.ID,
						"type": "function",
						"function": gin.H{
							"name":      tc.Name,
							"arguments": string(tc.Arguments),
						},
					})
				}
				msg["tool_calls"] = oaiCalls
			}
			finishReason := resp.StopReason
			if finishReason == "" {
				if len(resp.ToolCalls) > 0 {
					finishReason = "tool_calls"
				} else {
					finishReason = "stop"
				}
			}
			c.JSON(http.StatusOK, gin.H{
				"id":      completionID,
				"object":  "chat.completion",
				"created": created,
				"model":   resolvedModel,
				"choices": []gin.H{{"index": 0, "message": msg, "finish_reason": finishReason}},
				"usage": gin.H{
					"prompt_tokens":     resp.Usage.PromptTokens,
					"completion_tokens": resp.Usage.CompletionTokens,
					"total_tokens":      resp.Usage.TotalTokens,
				},
			})
			return
		}
	}

	msgs := make([]aiclient.ChatMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		msgs = append(msgs, aiclient.ChatMessage{Role: m.Role, Content: extractContentString(m.Content)})
	}

	if req.Stream {
		flusher, ok := c.Writer.(http.Flusher)
		if !ok {
			openAIError(c, http.StatusInternalServerError, "server_error", "stream_unsupported", "streaming unsupported")
			return
		}
		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-cache")
		c.Header("Connection", "keep-alive")
		c.Header("X-Accel-Buffering", "no")
		c.Writer.WriteHeader(http.StatusOK)
		flusher.Flush()

		var usage *aiclient.Usage
		callErr := provider.Chat(callCtx, msgs, func(delta aiclient.ChatDelta) error {
			if delta.Done {
				if delta.Usage != nil {
					u := *delta.Usage
					usage = &u
				}
				chunk := gin.H{
					"id":      completionID,
					"object":  "chat.completion.chunk",
					"created": created,
					"model":   resolvedModel,
					"choices": []gin.H{{"index": 0, "delta": gin.H{}, "finish_reason": "stop"}},
				}
				if usage != nil {
					chunk["usage"] = gin.H{
						"prompt_tokens":     usage.PromptTokens,
						"completion_tokens": usage.CompletionTokens,
						"total_tokens":      usage.TotalTokens,
					}
				}
				b, _ := json.Marshal(chunk)
				_, _ = c.Writer.WriteString("data: " + string(b) + "\n\n")
				_, _ = c.Writer.WriteString("data: [DONE]\n\n")
				flusher.Flush()
				return nil
			}
			if delta.Content == "" {
				return nil
			}
			chunk := gin.H{
				"id":      completionID,
				"object":  "chat.completion.chunk",
				"created": created,
				"model":   resolvedModel,
				"choices": []gin.H{{"index": 0, "delta": gin.H{"role": "assistant", "content": delta.Content}, "finish_reason": nil}},
			}
			b, _ := json.Marshal(chunk)
			if _, werr := c.Writer.WriteString("data: " + string(b) + "\n\n"); werr != nil {
				return werr
			}
			flusher.Flush()
			return nil
		})
		latency := int(time.Since(started).Milliseconds())
		h.finishGatewayUsage(c, key, localmodel.AIOperationChat, resolvedModel, modelMeta, usage, latency, callErr)
		if callErr != nil {
			errChunk, _ := json.Marshal(gin.H{"error": gin.H{"message": "upstream provider call failed", "type": "upstream_error"}})
			_, _ = c.Writer.WriteString("data: " + string(errChunk) + "\n\n")
			flusher.Flush()
		}
		return
	}

	var reply strings.Builder
	var usage *aiclient.Usage
	callErr := provider.Chat(callCtx, msgs, func(delta aiclient.ChatDelta) error {
		if delta.Done {
			if delta.Usage != nil {
				u := *delta.Usage
				usage = &u
			}
			return nil
		}
		reply.WriteString(delta.Content)
		return nil
	})
	latency := int(time.Since(started).Milliseconds())
	h.finishGatewayUsage(c, key, localmodel.AIOperationChat, resolvedModel, modelMeta, usage, latency, callErr)
	if callErr != nil {
		openAIError(c, http.StatusBadGateway, "upstream_error", "provider_error", "upstream provider call failed")
		return
	}
	var promptTokens, completionTokens, totalTokens int
	if usage != nil {
		promptTokens, completionTokens, totalTokens = usage.PromptTokens, usage.CompletionTokens, usage.TotalTokens
	}
	c.JSON(http.StatusOK, gin.H{
		"id":      completionID,
		"object":  "chat.completion",
		"created": created,
		"model":   resolvedModel,
		"choices": []gin.H{{
			"index":         0,
			"message":       gin.H{"role": "assistant", "content": reply.String()},
			"finish_reason": "stop",
		}},
		"usage": gin.H{
			"prompt_tokens":     promptTokens,
			"completion_tokens": completionTokens,
			"total_tokens":      totalTokens,
		},
	})
}

// GatewayEmbeddings serves OpenAI-compatible POST /v1/embeddings.
func (h *Handler) GatewayEmbeddings(c *gin.Context) {
	key, ctx, ok := h.authenticateGateway(c, "embeddings")
	if !ok {
		return
	}
	var req struct {
		Model string          `json:"model"`
		Input json.RawMessage `json:"input" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		openAIError(c, http.StatusBadRequest, "invalid_request_error", "invalid_body", "input is required")
		return
	}
	var inputs []string
	var single string
	if err := json.Unmarshal(req.Input, &single); err == nil {
		inputs = []string{single}
	} else if err := json.Unmarshal(req.Input, &inputs); err != nil || len(inputs) == 0 {
		openAIError(c, http.StatusBadRequest, "invalid_request_error", "invalid_input", "input must be a string or non-empty string array")
		return
	}
	if err := h.gateway.CheckModelAllowed(key, req.Model); err != nil {
		openAIError(c, http.StatusForbidden, "permission_error", "model_not_allowed", err.Error())
		return
	}
	if h.router == nil {
		openAIError(c, http.StatusServiceUnavailable, "server_error", "router_unavailable", "AI model router is not configured")
		return
	}

	provider, modelMeta, err := h.router.ResolveProvider(ctx, 0, req.Model, localmodel.AIOperationEmbed)
	if err != nil {
		openAIError(c, http.StatusBadRequest, "invalid_request_error", "model_not_found", err.Error())
		return
	}
	resolvedModel := req.Model
	if modelMeta != nil {
		resolvedModel = modelMeta.Name
	} else if resolvedModel == "" {
		resolvedModel = h.status(ctx).EmbedModel
	}

	started := time.Now()
	vecs, callErr := provider.Embed(ctx, inputs)
	latency := int(time.Since(started).Milliseconds())
	h.finishGatewayUsage(c, key, localmodel.AIOperationEmbed, resolvedModel, modelMeta, nil, latency, callErr)
	if callErr != nil {
		openAIError(c, http.StatusBadGateway, "upstream_error", "provider_error", "embedding provider call failed")
		return
	}
	data := make([]gin.H, 0, len(vecs))
	for i, v := range vecs {
		data = append(data, gin.H{"object": "embedding", "index": i, "embedding": v})
	}
	c.JSON(http.StatusOK, gin.H{
		"object": "list",
		"data":   data,
		"model":  resolvedModel,
		"usage":  gin.H{"prompt_tokens": 0, "total_tokens": 0},
	})
}

// GatewayCreateAgentRun serves programmatic POST /v1/agents/:id/runs with
// optional completion webhook delivery.
func (h *Handler) GatewayCreateAgentRun(c *gin.Context) {
	key, ctx, ok := h.authenticateGateway(c, "agents")
	if !ok {
		return
	}
	if h.agents == nil {
		openAIError(c, http.StatusServiceUnavailable, "server_error", "agents_unavailable", "agent runtime is not enabled")
		return
	}
	agentID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || agentID == 0 {
		openAIError(c, http.StatusBadRequest, "invalid_request_error", "invalid_agent_id", "invalid agent id")
		return
	}
	if err := h.gateway.CheckAgentAllowed(key, agentID); err != nil {
		openAIError(c, http.StatusForbidden, "permission_error", "agent_not_allowed", err.Error())
		return
	}
	var req struct {
		Input          string `json:"input" binding:"required"`
		SessionID      uint64 `json:"session_id"`
		IdempotencyKey string `json:"idempotency_key"`
		WebhookURL     string `json:"webhook_url"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		openAIError(c, http.StatusBadRequest, "invalid_request_error", "invalid_body", "input is required")
		return
	}
	idem := strings.TrimSpace(req.IdempotencyKey)
	if idem == "" {
		idem = strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	}
	var sessionIDPtr *uint64
	if req.SessionID > 0 {
		v := req.SessionID
		sessionIDPtr = &v
	}
	actorID := uint64(key.UserID)
	if actorID == 0 {
		actorID = 1
	}
	res, err := h.agents.CreateRun(ctx, agentID, actorID, agentcore.CreateRunInput{
		SessionID:      sessionIDPtr,
		Input:          req.Input,
		IdempotencyKey: idem,
	})
	if err != nil {
		openAIError(c, http.StatusBadRequest, "invalid_request_error", "create_run_failed", err.Error())
		return
	}
	run := res.Run

	webhookURL := strings.TrimSpace(req.WebhookURL)
	if webhookURL == "" {
		webhookURL = strings.TrimSpace(key.WebhookURL)
	}
	if webhookURL != "" {
		go h.watchAndDeliverAgentWebhook(tenant.WithContext(context.Background(), key.TenantID), run.ID, webhookURL, key.WebhookSecret)
	}
	c.JSON(http.StatusAccepted, gin.H{
		"id":         run.ID,
		"agent_id":   run.AgentDefinitionID,
		"session_id": run.SessionID,
		"status":     run.Status,
		"reused":     res.Reused,
		"created_at": run.CreatedAt,
	})
}

// GatewayGetAgentRun serves programmatic GET /v1/agents/runs/:run_id.
func (h *Handler) GatewayGetAgentRun(c *gin.Context) {
	_, ctx, ok := h.authenticateGateway(c, "agents")
	if !ok {
		return
	}
	if h.agents == nil {
		openAIError(c, http.StatusServiceUnavailable, "server_error", "agents_unavailable", "agent runtime is not enabled")
		return
	}
	runID, err := strconv.ParseUint(c.Param("run_id"), 10, 64)
	if err != nil || runID == 0 {
		openAIError(c, http.StatusBadRequest, "invalid_request_error", "invalid_run_id", "invalid run id")
		return
	}
	detail, err := h.agents.GetRunDetails(ctx, runID)
	if err != nil {
		openAIError(c, http.StatusNotFound, "invalid_request_error", "run_not_found", "agent run not found")
		return
	}
	c.JSON(http.StatusOK, detail)
}

func (h *Handler) watchAndDeliverAgentWebhook(ctx context.Context, runID uint64, webhookURL, secret string) {
	watchCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-watchCtx.Done():
			return
		case <-ticker.C:
			detail, err := h.agents.GetRunDetails(watchCtx, runID)
			if err != nil {
				continue
			}
			switch detail.Run.Status {
			case agentcore.RunSucceeded, agentcore.RunFailed, agentcore.RunCancelled:
				_ = h.gateway.DeliverAgentRunWebhook(watchCtx, webhookURL, secret, map[string]any{
					"event":         "agent.run." + detail.Run.Status,
					"run_id":        detail.Run.ID,
					"agent_id":      detail.Run.AgentDefinitionID,
					"session_id":    detail.Run.SessionID,
					"status":        detail.Run.Status,
					"output":        detail.Run.Output,
					"error_message": detail.Run.ErrorMessage,
					"finished_at":   detail.Run.FinishedAt,
				})
				return
			}
		}
	}
}

func (h *Handler) finishGatewayUsage(
	c *gin.Context,
	key *localmodel.AIApiKey,
	operation string,
	modelName string,
	modelMeta *localmodel.AIModel,
	usage *aiclient.Usage,
	latencyMs int,
	callErr error,
) {
	var cost float64
	var totalTokens int
	if usage != nil {
		totalTokens = usage.TotalTokens
		if totalTokens == 0 {
			totalTokens = usage.PromptTokens + usage.CompletionTokens
		}
		if modelMeta != nil {
			cost = float64(usage.PromptTokens)/1000*modelMeta.CostPer1KInput +
				float64(usage.CompletionTokens)/1000*modelMeta.CostPer1KOutput
		}
	}
	h.gateway.RecordUsage(c.Request.Context(), key, totalTokens, cost)
	c.Set("username", fmt.Sprintf("apikey:%s", key.Name))
	h.recordUsageOp(c, key.UserID, operation, modelName, usage, 0, latencyMs, callErr)
}

func shortRandomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b)
}
