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

type gatewayToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type gatewayChatMessage struct {
	Role       string            `json:"role"`
	Content    json.RawMessage   `json:"content"`
	ToolCallID string            `json:"tool_call_id,omitempty"`
	ToolCalls  []gatewayToolCall `json:"tool_calls,omitempty"`
}

func extractGatewayContent(raw json.RawMessage) (string, []string, []aiclient.ContentPart) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return "", nil, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, nil, nil
	}
	var rawParts []struct {
		Type     string          `json:"type"`
		Text     string          `json:"text"`
		ImageURL json.RawMessage `json:"image_url"`
	}
	if err := json.Unmarshal(raw, &rawParts); err == nil && len(rawParts) > 0 {
		var texts []string
		var images []string
		parts := make([]aiclient.ContentPart, 0, len(rawParts))
		for _, p := range rawParts {
			switch p.Type {
			case "image_url", "input_image":
				u := extractImageURLValue(p.ImageURL)
				if u != "" {
					images = append(images, u)
					parts = append(parts, aiclient.ContentPart{Type: aiclient.ContentPartImageURL, ImageURL: u})
				}
			default:
				if p.Text != "" {
					texts = append(texts, p.Text)
					parts = append(parts, aiclient.ContentPart{Type: aiclient.ContentPartText, Text: p.Text})
				}
			}
		}
		return strings.Join(texts, "\n"), images, parts
	}
	return trimmed, nil, nil
}

func extractImageURLValue(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var direct string
	if err := json.Unmarshal(raw, &direct); err == nil {
		return strings.TrimSpace(direct)
	}
	var obj struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		return strings.TrimSpace(obj.URL)
	}
	return ""
}

func parseGatewayStopSequences(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		if single != "" {
			return []string{single}
		}
		return nil
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil && len(list) > 0 {
		out := make([]string, 0, len(list))
		for _, s := range list {
			if s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func buildOpenAIUsageMap(u *aiclient.Usage) gin.H {
	if u == nil {
		return gin.H{
			"prompt_tokens":     0,
			"completion_tokens": 0,
			"total_tokens":      0,
		}
	}
	total := u.TotalTokens
	if total == 0 {
		total = u.PromptTokens + u.CompletionTokens
	}
	out := gin.H{
		"prompt_tokens":     u.PromptTokens,
		"completion_tokens": u.CompletionTokens,
		"total_tokens":      total,
	}
	if u.CacheReadTokens > 0 {
		out["prompt_tokens_details"] = gin.H{"cached_tokens": u.CacheReadTokens}
	}
	if u.ReasoningTokens > 0 {
		out["completion_tokens_details"] = gin.H{"reasoning_tokens": u.ReasoningTokens}
	}
	return out
}

func ensureEstimatedUsage(u *aiclient.Usage, estPromptTokens int, completionText string) *aiclient.Usage {
	if u != nil && (u.PromptTokens > 0 || u.CompletionTokens > 0 || u.TotalTokens > 0) {
		if u.TotalTokens == 0 {
			u.TotalTokens = u.PromptTokens + u.CompletionTokens
		}
		return u
	}
	compTok := aiclient.EstimateTextTokens(completionText)
	if estPromptTokens == 0 && compTok == 0 {
		return nil
	}
	return &aiclient.Usage{
		PromptTokens:     estPromptTokens,
		CompletionTokens: compTok,
		TotalTokens:      estPromptTokens + compTok,
		Estimated:        true,
	}
}

func handleGatewayReserveError(c *gin.Context, err error) bool {
	if err == nil {
		return false
	}
	switch {
	case errors.Is(err, aisvc.ErrGatewayBudgetExceeded):
		openAIError(c, http.StatusTooManyRequests, "insufficient_quota", "budget_exceeded", err.Error())
	case errors.Is(err, aisvc.ErrGatewayConcurrencyLimited):
		openAIError(c, http.StatusTooManyRequests, "rate_limit_error", "concurrency_limit_exceeded", err.Error())
	default:
		openAIError(c, http.StatusTooManyRequests, "rate_limit_error", "rate_limit_exceeded", err.Error())
	}
	return true
}

func handleGatewayResolveError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, aisvc.ErrModelNotAllowed):
		openAIError(c, http.StatusForbidden, "permission_error", "model_not_allowed", aisvc.ErrGatewayModelDenied.Error())
	case errors.Is(err, aisvc.ErrModelDailyLimitExceeded):
		openAIError(c, http.StatusTooManyRequests, "rate_limit_error", "model_daily_limit_exceeded", err.Error())
	default:
		openAIError(c, http.StatusBadRequest, "invalid_request_error", "model_not_found", err.Error())
	}
}

type gatewayChatCompletionsRequest struct {
	Model               string               `json:"model"`
	Messages            []gatewayChatMessage `json:"messages" binding:"required"`
	Stream              bool                 `json:"stream"`
	Temperature         *float64             `json:"temperature"`
	TopP                *float64             `json:"top_p"`
	MaxTokens           *int                 `json:"max_tokens"`
	MaxCompletionTokens *int                 `json:"max_completion_tokens"`
	Stop                json.RawMessage      `json:"stop"`
	Seed                *int                 `json:"seed"`
	ToolChoice          json.RawMessage      `json:"tool_choice"`
	ParallelToolCalls   *bool                `json:"parallel_tool_calls"`
	ReasoningEffort     string               `json:"reasoning_effort"`
	ResponseFormat      json.RawMessage      `json:"response_format"`
	Tools               []struct {
		Type     string `json:"type"`
		Function struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			Parameters  json.RawMessage `json:"parameters"`
		} `json:"function"`
	} `json:"tools"`
}

func buildGatewayToolChatRequest(req gatewayChatCompletionsRequest, opts aiclient.ChatOptions) aiclient.ToolChatRequest {
	toolReq := aiclient.ToolChatRequest{Options: opts}
	for _, m := range req.Messages {
		text, images, parts := extractGatewayContent(m.Content)
		msg := aiclient.ToolChatMessage{
			Role:       m.Role,
			Content:    text,
			Images:     images,
			Parts:      parts,
			ToolCallID: m.ToolCallID,
		}
		for _, tc := range m.ToolCalls {
			rawArgs := strings.TrimSpace(tc.Function.Arguments)
			if rawArgs == "" {
				rawArgs = "{}"
			}
			msg.ToolCalls = append(msg.ToolCalls, aiclient.ToolCall{
				ID:        tc.ID,
				Name:      tc.Function.Name,
				Arguments: json.RawMessage(rawArgs),
			})
		}
		toolReq.Messages = append(toolReq.Messages, msg)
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
	return toolReq
}

// GatewayChatCompletions serves OpenAI-compatible POST /v1/chat/completions
// (streaming & non-streaming, vision parts, reasoning_content, streaming tool calls,
// pre-call TPM/budget reservation, and failover-attributed usage billing).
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

	allowModel := func(m *localmodel.AIModel) bool {
		return m != nil && h.gateway.CheckResolvedModelAllowed(key, m.Name) == nil
	}
	provider, modelMeta, err := h.router.ResolveProviderFiltered(ctx, 0, req.Model, localmodel.AIOperationChat, allowModel)
	if err != nil {
		handleGatewayResolveError(c, err)
		return
	}
	resolvedModel := req.Model
	if modelMeta != nil {
		resolvedModel = modelMeta.Name
	} else if resolvedModel == "" {
		resolvedModel = h.status(ctx).ChatModel
	}
	if err := h.gateway.CheckResolvedModelAllowed(key, resolvedModel); err != nil {
		openAIError(c, http.StatusForbidden, "permission_error", "model_not_allowed", err.Error())
		return
	}

	maxTok := req.MaxTokens
	if maxTok == nil {
		maxTok = req.MaxCompletionTokens
	}
	opts := aiclient.ChatOptions{
		Temperature:       req.Temperature,
		TopP:              req.TopP,
		MaxTokens:         maxTok,
		Stop:              parseGatewayStopSequences(req.Stop),
		Seed:              req.Seed,
		ToolChoice:        req.ToolChoice,
		ParallelToolCalls: req.ParallelToolCalls,
		ReasoningEffort:   strings.ToLower(strings.TrimSpace(req.ReasoningEffort)),
		ResponseFormat:    req.ResponseFormat,
	}

	hasToolHistory := len(req.Tools) > 0
	for _, m := range req.Messages {
		if len(m.ToolCalls) > 0 || m.ToolCallID != "" || m.Role == aiclient.RoleTool {
			hasToolHistory = true
			break
		}
	}

	toolReq := buildGatewayToolChatRequest(req, opts)
	estPromptTokens := aiclient.EstimateToolRequestTokens(toolReq)
	var estCost float64
	if modelMeta != nil {
		estCost = aisvc.UsagePricingFromModel(modelMeta).CostForUsage(&aiclient.Usage{PromptTokens: estPromptTokens})
	}
	reservation, reserveErr := h.gateway.ReserveRequest(ctx, key, estPromptTokens, estCost)
	if handleGatewayReserveError(c, reserveErr) {
		return
	}
	defer reservation.Release()

	callCtx, attr := aiclient.WithRouteAttribution(aiclient.WithChatOptions(ctx, opts))
	completionID := "chatcmpl-" + shortRandomHex(12)
	created := time.Now().Unix()
	started := time.Now()

	// Tool-calling path (both streaming and non-streaming) whenever tools or tool history are present.
	if hasToolHistory {
		if req.Stream {
			if stp, canStreamTools := provider.(aiclient.StreamingToolCallingProvider); canStreamTools {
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

				var streamedOut strings.Builder
				sentRole := false
				resp, callErr := stp.StreamTools(callCtx, toolReq, func(delta aiclient.ToolChatDelta) error {
					deltaObj := gin.H{}
					if !sentRole {
						deltaObj["role"] = "assistant"
						sentRole = true
					}
					if delta.Reasoning != "" {
						deltaObj["reasoning_content"] = delta.Reasoning
						streamedOut.WriteString(delta.Reasoning)
					}
					if delta.Content != "" {
						deltaObj["content"] = delta.Content
						streamedOut.WriteString(delta.Content)
					}
					if delta.ToolCall != nil {
						fnObj := gin.H{}
						if delta.ToolCall.Name != "" {
							fnObj["name"] = delta.ToolCall.Name
							streamedOut.WriteString(delta.ToolCall.Name)
						}
						if delta.ToolCall.Arguments != "" {
							fnObj["arguments"] = delta.ToolCall.Arguments
							streamedOut.WriteString(delta.ToolCall.Arguments)
						}
						tcObj := gin.H{"index": delta.ToolCall.Index, "function": fnObj}
						if delta.ToolCall.ID != "" {
							tcObj["id"] = delta.ToolCall.ID
							tcObj["type"] = "function"
						}
						deltaObj["tool_calls"] = []gin.H{tcObj}
					}
					if len(deltaObj) == 0 || (len(deltaObj) == 1 && deltaObj["role"] != nil) {
						return nil
					}
					chunk := gin.H{
						"id":      completionID,
						"object":  "chat.completion.chunk",
						"created": created,
						"model":   h.servedModelName(resolvedModel, attr),
						"choices": []gin.H{{"index": 0, "delta": deltaObj, "finish_reason": nil}},
					}
					b, _ := json.Marshal(chunk)
					if _, werr := c.Writer.WriteString("data: " + string(b) + "\n\n"); werr != nil {
						return werr
					}
					flusher.Flush()
					return nil
				})
				latency := int(time.Since(started).Milliseconds())
				usagePtr := ensureEstimatedUsage(&resp.Usage, estPromptTokens, streamedOut.String())
				servedName := h.finishGatewayUsageWithReservation(c, key, reservation, attr, localmodel.AIOperationChat, resolvedModel, modelMeta, usagePtr, latency, callErr)
				if callErr != nil {
					errChunk, _ := json.Marshal(gin.H{"error": gin.H{"message": "upstream provider call failed", "type": "upstream_error"}})
					_, _ = c.Writer.WriteString("data: " + string(errChunk) + "\n\n")
					flusher.Flush()
					return
				}
				finishReason := resp.StopReason
				if finishReason == "" {
					if len(resp.ToolCalls) > 0 {
						finishReason = "tool_calls"
					} else {
						finishReason = "stop"
					}
				}
				finalChunk := gin.H{
					"id":      completionID,
					"object":  "chat.completion.chunk",
					"created": created,
					"model":   servedName,
					"choices": []gin.H{{"index": 0, "delta": gin.H{}, "finish_reason": finishReason}},
					"usage":   buildOpenAIUsageMap(usagePtr),
				}
				b, _ := json.Marshal(finalChunk)
				_, _ = c.Writer.WriteString("data: " + string(b) + "\n\n")
				_, _ = c.Writer.WriteString("data: [DONE]\n\n")
				flusher.Flush()
				return
			}
		} else if tp, canTool := provider.(aiclient.ToolCallingProvider); canTool {
			resp, callErr := tp.CompleteTools(callCtx, toolReq)
			latency := int(time.Since(started).Milliseconds())
			usagePtr := ensureEstimatedUsage(&resp.Usage, estPromptTokens, resp.Content+resp.Reasoning)
			servedName := h.finishGatewayUsageWithReservation(c, key, reservation, attr, localmodel.AIOperationChat, resolvedModel, modelMeta, usagePtr, latency, callErr)
			if callErr != nil {
				openAIError(c, http.StatusBadGateway, "upstream_error", "provider_error", "upstream provider call failed")
				return
			}
			msg := gin.H{"role": "assistant", "content": resp.Content}
			if resp.Reasoning != "" {
				msg["reasoning_content"] = resp.Reasoning
			}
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
				"model":   servedName,
				"choices": []gin.H{{"index": 0, "message": msg, "finish_reason": finishReason}},
				"usage":   buildOpenAIUsageMap(usagePtr),
			})
			return
		}
	}

	msgs := make([]aiclient.ChatMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		text, images, parts := extractGatewayContent(m.Content)
		msgs = append(msgs, aiclient.ChatMessage{
			Role:    m.Role,
			Content: text,
			Images:  images,
			Parts:   parts,
		})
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
		var streamedOut strings.Builder
		finishReason := "stop"
		callErr := provider.Chat(callCtx, msgs, func(delta aiclient.ChatDelta) error {
			if delta.Done {
				if delta.Usage != nil {
					u := *delta.Usage
					usage = &u
				}
				if delta.FinishReason != "" {
					finishReason = delta.FinishReason
				}
				finalUsage := ensureEstimatedUsage(usage, estPromptTokens, streamedOut.String())
				chunk := gin.H{
					"id":      completionID,
					"object":  "chat.completion.chunk",
					"created": created,
					"model":   h.servedModelName(resolvedModel, attr),
					"choices": []gin.H{{"index": 0, "delta": gin.H{}, "finish_reason": finishReason}},
				}
				if finalUsage != nil {
					chunk["usage"] = buildOpenAIUsageMap(finalUsage)
				}
				b, _ := json.Marshal(chunk)
				_, _ = c.Writer.WriteString("data: " + string(b) + "\n\n")
				_, _ = c.Writer.WriteString("data: [DONE]\n\n")
				flusher.Flush()
				return nil
			}
			if delta.Content == "" && delta.Reasoning == "" {
				return nil
			}
			deltaObj := gin.H{"role": "assistant"}
			if delta.Reasoning != "" {
				deltaObj["reasoning_content"] = delta.Reasoning
				streamedOut.WriteString(delta.Reasoning)
			}
			if delta.Content != "" {
				deltaObj["content"] = delta.Content
				streamedOut.WriteString(delta.Content)
			}
			chunk := gin.H{
				"id":      completionID,
				"object":  "chat.completion.chunk",
				"created": created,
				"model":   h.servedModelName(resolvedModel, attr),
				"choices": []gin.H{{"index": 0, "delta": deltaObj, "finish_reason": nil}},
			}
			b, _ := json.Marshal(chunk)
			if _, werr := c.Writer.WriteString("data: " + string(b) + "\n\n"); werr != nil {
				return werr
			}
			flusher.Flush()
			return nil
		})
		latency := int(time.Since(started).Milliseconds())
		finalUsage := ensureEstimatedUsage(usage, estPromptTokens, streamedOut.String())
		h.finishGatewayUsageWithReservation(c, key, reservation, attr, localmodel.AIOperationChat, resolvedModel, modelMeta, finalUsage, latency, callErr)
		if callErr != nil {
			errChunk, _ := json.Marshal(gin.H{"error": gin.H{"message": "upstream provider call failed", "type": "upstream_error"}})
			_, _ = c.Writer.WriteString("data: " + string(errChunk) + "\n\n")
			flusher.Flush()
		}
		return
	}

	var reply strings.Builder
	var reasoning strings.Builder
	var usage *aiclient.Usage
	finishReason := "stop"
	callErr := provider.Chat(callCtx, msgs, func(delta aiclient.ChatDelta) error {
		if delta.Done {
			if delta.Usage != nil {
				u := *delta.Usage
				usage = &u
			}
			if delta.FinishReason != "" {
				finishReason = delta.FinishReason
			}
			return nil
		}
		if delta.Reasoning != "" {
			reasoning.WriteString(delta.Reasoning)
		}
		reply.WriteString(delta.Content)
		return nil
	})
	latency := int(time.Since(started).Milliseconds())
	finalUsage := ensureEstimatedUsage(usage, estPromptTokens, reply.String()+reasoning.String())
	servedName := h.finishGatewayUsageWithReservation(c, key, reservation, attr, localmodel.AIOperationChat, resolvedModel, modelMeta, finalUsage, latency, callErr)
	if callErr != nil {
		openAIError(c, http.StatusBadGateway, "upstream_error", "provider_error", "upstream provider call failed")
		return
	}
	msg := gin.H{"role": "assistant", "content": reply.String()}
	if reasoning.Len() > 0 {
		msg["reasoning_content"] = reasoning.String()
	}
	c.JSON(http.StatusOK, gin.H{
		"id":      completionID,
		"object":  "chat.completion",
		"created": created,
		"model":   servedName,
		"choices": []gin.H{{
			"index":         0,
			"message":       msg,
			"finish_reason": finishReason,
		}},
		"usage": buildOpenAIUsageMap(finalUsage),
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

	allowModel := func(m *localmodel.AIModel) bool {
		return m != nil && h.gateway.CheckResolvedModelAllowed(key, m.Name) == nil
	}
	provider, modelMeta, err := h.router.ResolveProviderFiltered(ctx, 0, req.Model, localmodel.AIOperationEmbed, allowModel)
	if err != nil {
		if errors.Is(err, aisvc.ErrModelNotAllowed) {
			openAIError(c, http.StatusForbidden, "permission_error", "model_not_allowed", aisvc.ErrGatewayModelDenied.Error())
			return
		}
		openAIError(c, http.StatusBadRequest, "invalid_request_error", "model_not_found", err.Error())
		return
	}
	resolvedModel := req.Model
	if modelMeta != nil {
		resolvedModel = modelMeta.Name
	} else if resolvedModel == "" {
		resolvedModel = h.status(ctx).EmbedModel
	}
	if err := h.gateway.CheckResolvedModelAllowed(key, resolvedModel); err != nil {
		openAIError(c, http.StatusForbidden, "permission_error", "model_not_allowed", err.Error())
		return
	}

	estTokens := aiclient.EstimateEmbeddingTokens(inputs)
	var estCost float64
	if modelMeta != nil {
		estCost = aisvc.UsagePricingFromModel(modelMeta).CostForUsage(&aiclient.Usage{PromptTokens: estTokens})
	}
	reservation, reserveErr := h.gateway.ReserveRequest(ctx, key, estTokens, estCost)
	if handleGatewayReserveError(c, reserveErr) {
		return
	}
	defer reservation.Release()

	attrCtx, attr := aiclient.WithRouteAttribution(ctx)
	started := time.Now()
	var vecs [][]float32
	var embedUsage aiclient.Usage
	var callErr error
	if up, ok := provider.(aiclient.UsageEmbeddingProvider); ok {
		vecs, embedUsage, callErr = up.EmbedWithUsage(attrCtx, inputs)
	} else {
		vecs, callErr = provider.Embed(attrCtx, inputs)
		if callErr == nil {
			embedUsage = aiclient.Usage{PromptTokens: estTokens, TotalTokens: estTokens, Estimated: true}
		}
	}
	latency := int(time.Since(started).Milliseconds())
	var usagePtr *aiclient.Usage
	if callErr == nil {
		if embedUsage.PromptTokens == 0 && embedUsage.TotalTokens == 0 {
			embedUsage = aiclient.Usage{PromptTokens: estTokens, TotalTokens: estTokens, Estimated: true}
		}
		usagePtr = &embedUsage
	}
	servedName := h.finishGatewayUsageWithReservation(c, key, reservation, attr, localmodel.AIOperationEmbed, resolvedModel, modelMeta, usagePtr, latency, callErr)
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
		"model":  servedName,
		"usage":  gin.H{"prompt_tokens": embedUsage.PromptTokens, "total_tokens": embedUsage.TotalTokens},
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
	if key.UserID == 0 {
		openAIError(c, http.StatusForbidden, "permission_error", "invalid_key_owner", "API key has no valid owner")
		return
	}
	actorID := uint64(key.UserID)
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
	key, ctx, ok := h.authenticateGateway(c, "agents")
	if !ok {
		return
	}
	if h.agents == nil {
		openAIError(c, http.StatusServiceUnavailable, "server_error", "agents_unavailable", "agent runtime is not enabled")
		return
	}
	if key.UserID == 0 {
		openAIError(c, http.StatusForbidden, "permission_error", "invalid_key_owner", "API key has no valid owner")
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
	if detail.Run.RequestedBy != uint64(key.UserID) {
		openAIError(c, http.StatusNotFound, "invalid_request_error", "run_not_found", "agent run not found")
		return
	}
	if err := h.gateway.CheckAgentAllowed(key, detail.Run.AgentDefinitionID); err != nil {
		openAIError(c, http.StatusForbidden, "permission_error", "agent_not_allowed", err.Error())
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

func (h *Handler) servedModelName(fallback string, attr *aiclient.RouteAttribution) string {
	if attr != nil {
		if name := attr.Snapshot().ModelName; name != "" {
			return name
		}
	}
	return fallback
}

func (h *Handler) finishGatewayUsageWithReservation(
	c *gin.Context,
	key *localmodel.AIApiKey,
	reservation *aisvc.GatewayReservation,
	attr *aiclient.RouteAttribution,
	operation string,
	modelName string,
	modelMeta *localmodel.AIModel,
	usage *aiclient.Usage,
	latencyMs int,
	callErr error,
) string {
	recordBaseCtx := context.WithoutCancel(c.Request.Context())
	var pricing *aisvc.AIModelUsagePricing
	servedName := modelName
	if h.router != nil {
		p, _, resolvedName := h.router.ResolveServedPricing(recordBaseCtx, attr, modelMeta)
		if p != nil {
			pricing = p
		}
		if resolvedName != "" {
			servedName = resolvedName
		}
	}
	if pricing == nil && modelMeta != nil {
		pricing = aisvc.UsagePricingFromModel(modelMeta)
	}
	var cost float64
	var totalTokens int
	if usage != nil {
		totalTokens = usage.TotalTokens
		if totalTokens == 0 {
			totalTokens = usage.PromptTokens + usage.CompletionTokens
		}
		if pricing != nil {
			cost = pricing.CostForUsage(usage)
		}
	}
	if reservation != nil {
		if callErr != nil && totalTokens == 0 {
			reservation.Release()
		} else {
			reservation.Settle(recordBaseCtx, totalTokens, cost)
		}
	} else {
		h.gateway.RecordUsage(recordBaseCtx, key, totalTokens, cost)
	}
	c.Set("username", fmt.Sprintf("apikey:%s", key.Name))
	h.recordUsageOp(c, key.UserID, operation, servedName, usage, 0, latencyMs, callErr)
	return servedName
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
	h.finishGatewayUsageWithReservation(c, key, nil, nil, operation, modelName, modelMeta, usage, latencyMs, callErr)
}

func shortRandomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b)
}
