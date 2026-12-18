package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

// ==================== OpenAI Responses API Gateway (/v1/responses) ====================

type gatewayResponsesRequest struct {
	Model             string          `json:"model"`
	Instructions      string          `json:"instructions"`
	Input             json.RawMessage `json:"input" binding:"required"`
	Stream            bool            `json:"stream"`
	Temperature       *float64        `json:"temperature"`
	TopP              *float64        `json:"top_p"`
	MaxOutputTokens   *int            `json:"max_output_tokens"`
	ToolChoice        json.RawMessage `json:"tool_choice"`
	ParallelToolCalls *bool           `json:"parallel_tool_calls"`
	Reasoning         *struct {
		Effort string `json:"effort"`
	} `json:"reasoning"`
	Text *struct {
		Format json.RawMessage `json:"format"`
	} `json:"text"`
	Tools []struct {
		Type        string          `json:"type"`
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
		Function    *struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			Parameters  json.RawMessage `json:"parameters"`
		} `json:"function"`
	} `json:"tools"`
}

func parseResponsesInputMessages(instructions string, rawInput json.RawMessage) ([]aiclient.ToolChatMessage, error) {
	var msgs []aiclient.ToolChatMessage
	if strings.TrimSpace(instructions) != "" {
		msgs = append(msgs, aiclient.ToolChatMessage{
			Role:    aiclient.RoleSystem,
			Content: instructions,
		})
	}
	trimmed := strings.TrimSpace(string(rawInput))
	if trimmed == "" || trimmed == "null" {
		return nil, fmt.Errorf("input is required")
	}
	var single string
	if err := json.Unmarshal(rawInput, &single); err == nil {
		msgs = append(msgs, aiclient.ToolChatMessage{Role: aiclient.RoleUser, Content: single})
		return msgs, nil
	}
	var items []struct {
		Type      string          `json:"type"`
		Role      string          `json:"role"`
		Content   json.RawMessage `json:"content"`
		CallID    string          `json:"call_id"`
		Name      string          `json:"name"`
		Arguments string          `json:"arguments"`
		Output    json.RawMessage `json:"output"`
	}
	if err := json.Unmarshal(rawInput, &items); err != nil || len(items) == 0 {
		return nil, fmt.Errorf("input must be a string or non-empty item array")
	}
	for _, item := range items {
		switch item.Type {
		case "function_call":
			rawArgs := strings.TrimSpace(item.Arguments)
			if rawArgs == "" {
				rawArgs = "{}"
			}
			msgs = append(msgs, aiclient.ToolChatMessage{
				Role: aiclient.RoleAssistant,
				ToolCalls: []aiclient.ToolCall{{
					ID:        item.CallID,
					Name:      item.Name,
					Arguments: json.RawMessage(rawArgs),
				}},
			})
		case "function_call_output":
			outStr, _, _ := extractGatewayContent(item.Output)
			msgs = append(msgs, aiclient.ToolChatMessage{
				Role:       aiclient.RoleTool,
				ToolCallID: item.CallID,
				Content:    outStr,
			})
		default:
			role := strings.ToLower(strings.TrimSpace(item.Role))
			if role == "" {
				role = aiclient.RoleUser
			}
			if role == "developer" {
				role = aiclient.RoleSystem
			}
			text, images, parts := extractGatewayContent(item.Content)
			msgs = append(msgs, aiclient.ToolChatMessage{
				Role:    role,
				Content: text,
				Images:  images,
				Parts:   parts,
			})
		}
	}
	return msgs, nil
}

func buildResponsesUsageObj(u *aiclient.Usage) gin.H {
	if u == nil {
		return gin.H{"input_tokens": 0, "output_tokens": 0, "total_tokens": 0}
	}
	total := u.TotalTokens
	if total == 0 {
		total = u.PromptTokens + u.CompletionTokens
	}
	out := gin.H{
		"input_tokens":  u.PromptTokens,
		"output_tokens": u.CompletionTokens,
		"total_tokens":  total,
	}
	if u.CacheReadTokens > 0 {
		out["input_tokens_details"] = gin.H{"cached_tokens": u.CacheReadTokens}
	}
	if u.ReasoningTokens > 0 {
		out["output_tokens_details"] = gin.H{"reasoning_tokens": u.ReasoningTokens}
	}
	return out
}

func buildResponsesOutputItems(resp aiclient.ToolChatResponse) []gin.H {
	output := make([]gin.H, 0, 2+len(resp.ToolCalls))
	if resp.Reasoning != "" {
		output = append(output, gin.H{
			"id":      "rs_" + shortRandomHex(8),
			"type":    "reasoning",
			"summary": []gin.H{{"type": "summary_text", "text": resp.Reasoning}},
		})
	}
	if resp.Content != "" || len(resp.ToolCalls) == 0 {
		output = append(output, gin.H{
			"id":     "msg_" + shortRandomHex(8),
			"type":   "message",
			"role":   "assistant",
			"status": "completed",
			"content": []gin.H{{
				"type": "output_text",
				"text": resp.Content,
			}},
		})
	}
	for _, tc := range resp.ToolCalls {
		output = append(output, gin.H{
			"id":        "fc_" + shortRandomHex(8),
			"type":      "function_call",
			"status":    "completed",
			"call_id":   tc.ID,
			"name":      tc.Name,
			"arguments": string(tc.Arguments),
		})
	}
	return output
}

// GatewayResponses serves OpenAI Responses API compatible POST /v1/responses.
func (h *Handler) GatewayResponses(c *gin.Context) {
	key, ctx, ok := h.authenticateGateway(c, "chat")
	if !ok {
		return
	}
	var req gatewayResponsesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		openAIError(c, http.StatusBadRequest, "invalid_request_error", "invalid_body", "input is required")
		return
	}
	msgs, err := parseResponsesInputMessages(req.Instructions, req.Input)
	if err != nil {
		openAIError(c, http.StatusBadRequest, "invalid_request_error", "invalid_input", err.Error())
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

	opts := aiclient.ChatOptions{
		Temperature:       req.Temperature,
		TopP:              req.TopP,
		MaxTokens:         req.MaxOutputTokens,
		ToolChoice:        req.ToolChoice,
		ParallelToolCalls: req.ParallelToolCalls,
	}
	if req.Reasoning != nil {
		opts.ReasoningEffort = strings.ToLower(strings.TrimSpace(req.Reasoning.Effort))
	}
	if req.Text != nil && len(req.Text.Format) > 0 && json.Valid(req.Text.Format) {
		opts.ResponseFormat = req.Text.Format
	}

	toolReq := aiclient.ToolChatRequest{Messages: msgs, Options: opts}
	for _, t := range req.Tools {
		name := strings.TrimSpace(t.Name)
		desc := t.Description
		schema := t.Parameters
		if name == "" && t.Function != nil {
			name = strings.TrimSpace(t.Function.Name)
			desc = t.Function.Description
			schema = t.Function.Parameters
		}
		if name == "" {
			continue
		}
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		toolReq.Tools = append(toolReq.Tools, aiclient.ToolDefinition{
			Name:        name,
			Description: desc,
			InputSchema: schema,
		})
	}

	estPrompt := aiclient.EstimateToolRequestTokens(toolReq)
	var estCost float64
	if modelMeta != nil {
		estCost = aisvc.UsagePricingFromModel(modelMeta).CostForUsage(&aiclient.Usage{PromptTokens: estPrompt})
	}
	reservation, reserveErr := h.gateway.ReserveRequest(ctx, key, estPrompt, estCost)
	if handleGatewayReserveError(c, reserveErr) {
		return
	}
	defer reservation.Release()

	callCtx, attr := aiclient.WithRouteAttribution(aiclient.WithChatOptions(ctx, opts))
	responseID := "resp_" + shortRandomHex(12)
	createdAt := time.Now().Unix()
	started := time.Now()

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

		writeRespSSE := func(eventName string, payload gin.H) error {
			payload["type"] = eventName
			b, _ := json.Marshal(payload)
			if _, werr := c.Writer.WriteString("event: " + eventName + "\ndata: " + string(b) + "\n\n"); werr != nil {
				return werr
			}
			flusher.Flush()
			return nil
		}

		_ = writeRespSSE("response.created", gin.H{
			"response": gin.H{
				"id":         responseID,
				"object":     "response",
				"created_at": createdAt,
				"status":     "in_progress",
				"model":      resolvedModel,
			},
		})

		var streamedOut strings.Builder
		var resp aiclient.ToolChatResponse
		var callErr error
		if stp, ok := provider.(aiclient.StreamingToolCallingProvider); ok {
			itemIDs := map[int]string{}
			resp, callErr = stp.StreamTools(callCtx, toolReq, func(d aiclient.ToolChatDelta) error {
				if d.Reasoning != "" {
					streamedOut.WriteString(d.Reasoning)
					if err := writeRespSSE("response.reasoning_summary_text.delta", gin.H{"delta": d.Reasoning}); err != nil {
						return err
					}
				}
				if d.Content != "" {
					streamedOut.WriteString(d.Content)
					if err := writeRespSSE("response.output_text.delta", gin.H{"delta": d.Content}); err != nil {
						return err
					}
				}
				if d.ToolCall != nil {
					itemID, exists := itemIDs[d.ToolCall.Index]
					if !exists {
						itemID = "fc_" + shortRandomHex(6)
						itemIDs[d.ToolCall.Index] = itemID
						if err := writeRespSSE("response.output_item.added", gin.H{
							"output_index": d.ToolCall.Index,
							"item": gin.H{
								"id":      itemID,
								"type":    "function_call",
								"call_id": d.ToolCall.ID,
								"name":    d.ToolCall.Name,
							},
						}); err != nil {
							return err
						}
					}
					if d.ToolCall.Arguments != "" {
						streamedOut.WriteString(d.ToolCall.Arguments)
						if err := writeRespSSE("response.function_call_arguments.delta", gin.H{
							"output_index": d.ToolCall.Index,
							"item_id":      itemID,
							"delta":        d.ToolCall.Arguments,
						}); err != nil {
							return err
						}
					}
				}
				return nil
			})
		} else {
			chatMsgs := toolMessagesToChatMessages(toolReq.Messages)
			var contentBuf, reasoningBuf strings.Builder
			var usage aiclient.Usage
			callErr = provider.Chat(callCtx, chatMsgs, func(d aiclient.ChatDelta) error {
				if d.Done {
					if d.Usage != nil {
						usage = *d.Usage
					}
					return nil
				}
				if d.Reasoning != "" {
					reasoningBuf.WriteString(d.Reasoning)
					streamedOut.WriteString(d.Reasoning)
					return writeRespSSE("response.reasoning_summary_text.delta", gin.H{"delta": d.Reasoning})
				}
				if d.Content != "" {
					contentBuf.WriteString(d.Content)
					streamedOut.WriteString(d.Content)
					return writeRespSSE("response.output_text.delta", gin.H{"delta": d.Content})
				}
				return nil
			})
			resp = aiclient.ToolChatResponse{Content: contentBuf.String(), Reasoning: reasoningBuf.String(), Usage: usage}
		}

		latency := int(time.Since(started).Milliseconds())
		usagePtr := ensureEstimatedUsage(&resp.Usage, estPrompt, streamedOut.String())
		servedName := h.finishGatewayUsageWithReservation(c, key, reservation, attr, localmodel.AIOperationChat, resolvedModel, modelMeta, usagePtr, latency, callErr)
		if callErr != nil {
			_ = writeRespSSE("response.failed", gin.H{
				"response": gin.H{
					"id":     responseID,
					"status": "failed",
					"error":  gin.H{"code": "provider_error", "message": "upstream provider call failed"},
				},
			})
			return
		}
		_ = writeRespSSE("response.completed", gin.H{
			"response": gin.H{
				"id":          responseID,
				"object":      "response",
				"created_at":  createdAt,
				"status":      "completed",
				"model":       servedName,
				"output":      buildResponsesOutputItems(resp),
				"output_text": resp.Content,
				"usage":       buildResponsesUsageObj(usagePtr),
			},
		})
		return
	}

	var resp aiclient.ToolChatResponse
	var callErr error
	if tp, ok := provider.(aiclient.ToolCallingProvider); ok && (len(toolReq.Tools) > 0 || hasToolTurn(toolReq.Messages)) {
		resp, callErr = tp.CompleteTools(callCtx, toolReq)
	} else {
		resp, callErr = completeChatAsToolResponse(callCtx, provider, toolReq.Messages)
	}
	latency := int(time.Since(started).Milliseconds())
	usagePtr := ensureEstimatedUsage(&resp.Usage, estPrompt, resp.Content+resp.Reasoning)
	servedName := h.finishGatewayUsageWithReservation(c, key, reservation, attr, localmodel.AIOperationChat, resolvedModel, modelMeta, usagePtr, latency, callErr)
	if callErr != nil {
		openAIError(c, http.StatusBadGateway, "upstream_error", "provider_error", "upstream provider call failed")
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"id":          responseID,
		"object":      "response",
		"created_at":  createdAt,
		"status":      "completed",
		"model":       servedName,
		"output":      buildResponsesOutputItems(resp),
		"output_text": resp.Content,
		"usage":       buildResponsesUsageObj(usagePtr),
	})
}

// ==================== Anthropic Messages API Gateway (/v1/messages) ====================

func anthropicGatewayError(c *gin.Context, status int, errType, msg string) {
	c.JSON(status, gin.H{
		"type": "error",
		"error": gin.H{
			"type":    errType,
			"message": msg,
		},
	})
}

type gatewayAnthropicMessagesRequest struct {
	Model         string          `json:"model"`
	MaxTokens     int             `json:"max_tokens"`
	System        json.RawMessage `json:"system"`
	Messages      []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages" binding:"required"`
	Tools []struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		InputSchema json.RawMessage `json:"input_schema"`
	} `json:"tools"`
	ToolChoice    json.RawMessage `json:"tool_choice"`
	StopSequences []string        `json:"stop_sequences"`
	Temperature   *float64        `json:"temperature"`
	TopP          *float64        `json:"top_p"`
	Stream        bool            `json:"stream"`
	Thinking      *struct {
		Type         string `json:"type"`
		BudgetTokens int    `json:"budget_tokens"`
	} `json:"thinking"`
}

func parseAnthropicGatewayMessages(rawSystem json.RawMessage, req gatewayAnthropicMessagesRequest) []aiclient.ToolChatMessage {
	var out []aiclient.ToolChatMessage
	if sysText, _, _ := extractGatewayContent(rawSystem); strings.TrimSpace(sysText) != "" {
		out = append(out, aiclient.ToolChatMessage{Role: aiclient.RoleSystem, Content: sysText})
	}
	for _, m := range req.Messages {
		trimmed := strings.TrimSpace(string(m.Content))
		var plain string
		if err := json.Unmarshal(m.Content, &plain); err == nil {
			out = append(out, aiclient.ToolChatMessage{Role: m.Role, Content: plain})
			continue
		}
		var blocks []struct {
			Type      string          `json:"type"`
			Text      string          `json:"text"`
			ID        string          `json:"id"`
			Name      string          `json:"name"`
			Input     json.RawMessage `json:"input"`
			ToolUseID string          `json:"tool_use_id"`
			Content   json.RawMessage `json:"content"`
			Source    *struct {
				Type      string `json:"type"`
				MediaType string `json:"media_type"`
				Data      string `json:"data"`
				URL       string `json:"url"`
			} `json:"source"`
		}
		if err := json.Unmarshal(m.Content, &blocks); err != nil {
			out = append(out, aiclient.ToolChatMessage{Role: m.Role, Content: trimmed})
			continue
		}
		var textParts []string
		var images []string
		var toolCalls []aiclient.ToolCall
		var toolResults []aiclient.ToolChatMessage
		for _, b := range blocks {
			switch b.Type {
			case "text":
				if b.Text != "" {
					textParts = append(textParts, b.Text)
				}
			case "image":
				if b.Source != nil {
					if b.Source.Type == "base64" && b.Source.MediaType != "" && b.Source.Data != "" {
						images = append(images, fmt.Sprintf("data:%s;base64,%s", b.Source.MediaType, b.Source.Data))
					} else if b.Source.URL != "" {
						images = append(images, b.Source.URL)
					}
				}
			case "tool_use":
				args := b.Input
				if len(args) == 0 {
					args = json.RawMessage("{}")
				}
				toolCalls = append(toolCalls, aiclient.ToolCall{ID: b.ID, Name: b.Name, Arguments: args})
			case "tool_result":
				resText, _, _ := extractGatewayContent(b.Content)
				toolResults = append(toolResults, aiclient.ToolChatMessage{
					Role:       aiclient.RoleTool,
					ToolCallID: b.ToolUseID,
					Content:    resText,
				})
			}
		}
		if len(textParts) > 0 || len(images) > 0 || len(toolCalls) > 0 {
			out = append(out, aiclient.ToolChatMessage{
				Role:      m.Role,
				Content:   strings.Join(textParts, "\n"),
				Images:    images,
				ToolCalls: toolCalls,
			})
		}
		out = append(out, toolResults...)
	}
	return out
}

func mapStopReasonToAnthropic(reason string, hasTools bool) string {
	switch reason {
	case "tool_calls", "tool_use":
		return "tool_use"
	case "length", "max_tokens":
		return "max_tokens"
	default:
		if hasTools {
			return "tool_use"
		}
		return "end_turn"
	}
}

func buildAnthropicUsageObj(u *aiclient.Usage) gin.H {
	if u == nil {
		return gin.H{"input_tokens": 0, "output_tokens": 0}
	}
	uncached := u.PromptTokens - u.CacheReadTokens - u.CacheWriteTokens
	if uncached < 0 {
		uncached = u.PromptTokens
	}
	out := gin.H{
		"input_tokens":  uncached,
		"output_tokens": u.CompletionTokens,
	}
	if u.CacheReadTokens > 0 {
		out["cache_read_input_tokens"] = u.CacheReadTokens
	}
	if u.CacheWriteTokens > 0 {
		out["cache_creation_input_tokens"] = u.CacheWriteTokens
	}
	return out
}

// GatewayAnthropicMessages serves Anthropic Messages API compatible POST /v1/messages.
func (h *Handler) GatewayAnthropicMessages(c *gin.Context) {
	if h.gateway == nil {
		anthropicGatewayError(c, http.StatusServiceUnavailable, "api_error", "AI gateway is not enabled")
		return
	}
	rawKey := extractGatewayBearer(c)
	key, err := h.gateway.Authenticate(c.Request.Context(), rawKey, "chat")
	if err != nil {
		status := http.StatusUnauthorized
		errType := "authentication_error"
		switch {
		case errors.Is(err, aisvc.ErrGatewayScopeDenied), errors.Is(err, aisvc.ErrGatewayModelDenied):
			status = http.StatusForbidden
			errType = "permission_error"
		case errors.Is(err, aisvc.ErrGatewayRateLimited), errors.Is(err, aisvc.ErrGatewayBudgetExceeded):
			status = http.StatusTooManyRequests
			errType = "rate_limit_error"
		}
		anthropicGatewayError(c, status, errType, err.Error())
		return
	}
	ctx := tenant.WithContext(c.Request.Context(), key.TenantID)
	c.Request = c.Request.WithContext(ctx)

	var req gatewayAnthropicMessagesRequest
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Messages) == 0 {
		anthropicGatewayError(c, http.StatusBadRequest, "invalid_request_error", "messages array is required")
		return
	}
	if err := h.gateway.CheckModelAllowed(key, req.Model); err != nil {
		anthropicGatewayError(c, http.StatusForbidden, "permission_error", err.Error())
		return
	}
	if h.router == nil {
		anthropicGatewayError(c, http.StatusServiceUnavailable, "api_error", "AI model router is not configured")
		return
	}
	allowModel := func(m *localmodel.AIModel) bool {
		return m != nil && h.gateway.CheckResolvedModelAllowed(key, m.Name) == nil
	}
	provider, modelMeta, err := h.router.ResolveProviderFiltered(ctx, 0, req.Model, localmodel.AIOperationChat, allowModel)
	if err != nil {
		if errors.Is(err, aisvc.ErrModelNotAllowed) {
			anthropicGatewayError(c, http.StatusForbidden, "permission_error", aisvc.ErrGatewayModelDenied.Error())
			return
		}
		if errors.Is(err, aisvc.ErrModelDailyLimitExceeded) {
			anthropicGatewayError(c, http.StatusTooManyRequests, "rate_limit_error", err.Error())
			return
		}
		anthropicGatewayError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	resolvedModel := req.Model
	if modelMeta != nil {
		resolvedModel = modelMeta.Name
	} else if resolvedModel == "" {
		resolvedModel = h.status(ctx).ChatModel
	}
	if err := h.gateway.CheckResolvedModelAllowed(key, resolvedModel); err != nil {
		anthropicGatewayError(c, http.StatusForbidden, "permission_error", err.Error())
		return
	}

	opts := aiclient.ChatOptions{
		Temperature: req.Temperature,
		TopP:        req.TopP,
		Stop:        req.StopSequences,
		ToolChoice:  req.ToolChoice,
	}
	if req.MaxTokens > 0 {
		mt := req.MaxTokens
		opts.MaxTokens = &mt
	}
	if req.Thinking != nil && req.Thinking.Type == "enabled" && req.Thinking.BudgetTokens > 0 {
		tb := req.Thinking.BudgetTokens
		opts.ThinkingBudget = &tb
	}

	toolReq := aiclient.ToolChatRequest{
		Messages: parseAnthropicGatewayMessages(req.System, req),
		Options:  opts,
	}
	for _, t := range req.Tools {
		schema := t.InputSchema
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		toolReq.Tools = append(toolReq.Tools, aiclient.ToolDefinition{
			Name:        t.Name,
			Description: t.Description,
			InputSchema: schema,
		})
	}

	estPrompt := aiclient.EstimateToolRequestTokens(toolReq)
	var estCost float64
	if modelMeta != nil {
		estCost = aisvc.UsagePricingFromModel(modelMeta).CostForUsage(&aiclient.Usage{PromptTokens: estPrompt})
	}
	reservation, reserveErr := h.gateway.ReserveRequest(ctx, key, estPrompt, estCost)
	if reserveErr != nil {
		anthropicGatewayError(c, http.StatusTooManyRequests, "rate_limit_error", reserveErr.Error())
		return
	}
	defer reservation.Release()

	callCtx, attr := aiclient.WithRouteAttribution(aiclient.WithChatOptions(ctx, opts))
	msgID := "msg_" + shortRandomHex(12)
	started := time.Now()

	if req.Stream {
		flusher, ok := c.Writer.(http.Flusher)
		if !ok {
			anthropicGatewayError(c, http.StatusInternalServerError, "api_error", "streaming unsupported")
			return
		}
		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-cache")
		c.Header("Connection", "keep-alive")
		c.Header("X-Accel-Buffering", "no")
		c.Writer.WriteHeader(http.StatusOK)
		flusher.Flush()

		writeAnthropicSSE := func(eventName string, payload gin.H) error {
			payload["type"] = eventName
			b, _ := json.Marshal(payload)
			if _, werr := c.Writer.WriteString("event: " + eventName + "\ndata: " + string(b) + "\n\n"); werr != nil {
				return werr
			}
			flusher.Flush()
			return nil
		}

		_ = writeAnthropicSSE("message_start", gin.H{
			"message": gin.H{
				"id":      msgID,
				"type":    "message",
				"role":    "assistant",
				"model":   resolvedModel,
				"content": []any{},
				"usage":   gin.H{"input_tokens": estPrompt, "output_tokens": 0},
			},
		})

		var streamedOut strings.Builder
		var resp aiclient.ToolChatResponse
		var callErr error
		nextBlockIdx := 0
		activeBlockIdx := -1
		activeBlockType := ""
		toolBlockMap := map[int]int{}

		closeActiveBlock := func() error {
			if activeBlockIdx >= 0 {
				idx := activeBlockIdx
				activeBlockIdx = -1
				activeBlockType = ""
				return writeAnthropicSSE("content_block_stop", gin.H{"index": idx})
			}
			return nil
		}

		handleDelta := func(d aiclient.ToolChatDelta) error {
			if d.Reasoning != "" {
				streamedOut.WriteString(d.Reasoning)
				if activeBlockType != "thinking" {
					if err := closeActiveBlock(); err != nil {
						return err
					}
					activeBlockIdx = nextBlockIdx
					nextBlockIdx++
					activeBlockType = "thinking"
					if err := writeAnthropicSSE("content_block_start", gin.H{
						"index":         activeBlockIdx,
						"content_block": gin.H{"type": "thinking", "thinking": ""},
					}); err != nil {
						return err
					}
				}
				return writeAnthropicSSE("content_block_delta", gin.H{
					"index": activeBlockIdx,
					"delta": gin.H{"type": "thinking_delta", "thinking": d.Reasoning},
				})
			}
			if d.Content != "" {
				streamedOut.WriteString(d.Content)
				if activeBlockType != "text" {
					if err := closeActiveBlock(); err != nil {
						return err
					}
					activeBlockIdx = nextBlockIdx
					nextBlockIdx++
					activeBlockType = "text"
					if err := writeAnthropicSSE("content_block_start", gin.H{
						"index":         activeBlockIdx,
						"content_block": gin.H{"type": "text", "text": ""},
					}); err != nil {
						return err
					}
				}
				return writeAnthropicSSE("content_block_delta", gin.H{
					"index": activeBlockIdx,
					"delta": gin.H{"type": "text_delta", "text": d.Content},
				})
			}
			if d.ToolCall != nil {
				blkIdx, exists := toolBlockMap[d.ToolCall.Index]
				if !exists {
					if err := closeActiveBlock(); err != nil {
						return err
					}
					blkIdx = nextBlockIdx
					nextBlockIdx++
					toolBlockMap[d.ToolCall.Index] = blkIdx
					activeBlockIdx = blkIdx
					activeBlockType = "tool_use"
					if err := writeAnthropicSSE("content_block_start", gin.H{
						"index": blkIdx,
						"content_block": gin.H{
							"type":  "tool_use",
							"id":    d.ToolCall.ID,
							"name":  d.ToolCall.Name,
							"input": gin.H{},
						},
					}); err != nil {
						return err
					}
				}
				if d.ToolCall.Arguments != "" {
					streamedOut.WriteString(d.ToolCall.Arguments)
					return writeAnthropicSSE("content_block_delta", gin.H{
						"index": blkIdx,
						"delta": gin.H{"type": "input_json_delta", "partial_json": d.ToolCall.Arguments},
					})
				}
			}
			return nil
		}

		if stp, ok := provider.(aiclient.StreamingToolCallingProvider); ok {
			resp, callErr = stp.StreamTools(callCtx, toolReq, handleDelta)
		} else {
			chatMsgs := toolMessagesToChatMessages(toolReq.Messages)
			var contentBuf, reasoningBuf strings.Builder
			var usage aiclient.Usage
			callErr = provider.Chat(callCtx, chatMsgs, func(d aiclient.ChatDelta) error {
				if d.Done {
					if d.Usage != nil {
						usage = *d.Usage
					}
					return nil
				}
				if d.Reasoning != "" {
					reasoningBuf.WriteString(d.Reasoning)
					return handleDelta(aiclient.ToolChatDelta{Reasoning: d.Reasoning})
				}
				if d.Content != "" {
					contentBuf.WriteString(d.Content)
					return handleDelta(aiclient.ToolChatDelta{Content: d.Content})
				}
				return nil
			})
			resp = aiclient.ToolChatResponse{Content: contentBuf.String(), Reasoning: reasoningBuf.String(), Usage: usage}
		}

		latency := int(time.Since(started).Milliseconds())
		usagePtr := ensureEstimatedUsage(&resp.Usage, estPrompt, streamedOut.String())
		h.finishGatewayUsageWithReservation(c, key, reservation, attr, localmodel.AIOperationChat, resolvedModel, modelMeta, usagePtr, latency, callErr)
		if callErr != nil {
			_ = writeAnthropicSSE("error", gin.H{"error": gin.H{"type": "api_error", "message": "upstream provider call failed"}})
			return
		}
		_ = closeActiveBlock()
		_ = writeAnthropicSSE("message_delta", gin.H{
			"delta": gin.H{"stop_reason": mapStopReasonToAnthropic(resp.StopReason, len(resp.ToolCalls) > 0)},
			"usage": buildAnthropicUsageObj(usagePtr),
		})
		_ = writeAnthropicSSE("message_stop", gin.H{})
		return
	}

	var resp aiclient.ToolChatResponse
	var callErr error
	if tp, ok := provider.(aiclient.ToolCallingProvider); ok && (len(toolReq.Tools) > 0 || hasToolTurn(toolReq.Messages)) {
		resp, callErr = tp.CompleteTools(callCtx, toolReq)
	} else {
		resp, callErr = completeChatAsToolResponse(callCtx, provider, toolReq.Messages)
	}
	latency := int(time.Since(started).Milliseconds())
	usagePtr := ensureEstimatedUsage(&resp.Usage, estPrompt, resp.Content+resp.Reasoning)
	servedName := h.finishGatewayUsageWithReservation(c, key, reservation, attr, localmodel.AIOperationChat, resolvedModel, modelMeta, usagePtr, latency, callErr)
	if callErr != nil {
		anthropicGatewayError(c, http.StatusBadGateway, "api_error", "upstream provider call failed")
		return
	}

	blocks := make([]gin.H, 0, 2+len(resp.ToolCalls))
	if resp.Reasoning != "" {
		blocks = append(blocks, gin.H{"type": "thinking", "thinking": resp.Reasoning})
	}
	if resp.Content != "" || len(resp.ToolCalls) == 0 {
		blocks = append(blocks, gin.H{"type": "text", "text": resp.Content})
	}
	for _, tc := range resp.ToolCalls {
		var parsedInput any
		if err := json.Unmarshal(tc.Arguments, &parsedInput); err != nil {
			parsedInput = map[string]any{}
		}
		blocks = append(blocks, gin.H{
			"type":  "tool_use",
			"id":    tc.ID,
			"name":  tc.Name,
			"input": parsedInput,
		})
	}
	c.JSON(http.StatusOK, gin.H{
		"id":          msgID,
		"type":        "message",
		"role":        "assistant",
		"model":       servedName,
		"content":     blocks,
		"stop_reason": mapStopReasonToAnthropic(resp.StopReason, len(resp.ToolCalls) > 0),
		"usage":       buildAnthropicUsageObj(usagePtr),
	})
}

// ==================== Cohere / Jina Compatible Rerank Gateway (/v1/rerank) ====================

// GatewayRerank serves POST /v1/rerank and POST /api/v1/ai/gateway/v1/rerank.
func (h *Handler) GatewayRerank(c *gin.Context) {
	if h.gateway == nil {
		openAIError(c, http.StatusServiceUnavailable, "server_error", "gateway_unavailable", "AI gateway is not enabled")
		return
	}
	rawKey := extractGatewayBearer(c)
	// Accept keys with either "rerank" or "embeddings" scope (default keys include embeddings).
	key, err := h.gateway.Authenticate(c.Request.Context(), rawKey, "")
	if err != nil {
		_, _, _ = h.authenticateGateway(c, "embeddings")
		return
	}
	if !aisvc.GatewayKeyHasScope(key, "rerank") && !aisvc.GatewayKeyHasScope(key, "embeddings") {
		openAIError(c, http.StatusForbidden, "permission_error", "access_denied", aisvc.ErrGatewayScopeDenied.Error())
		return
	}
	ctx := tenant.WithContext(c.Request.Context(), key.TenantID)
	c.Request = c.Request.WithContext(ctx)

	var req struct {
		Model           string            `json:"model"`
		Query           string            `json:"query" binding:"required"`
		Documents       []json.RawMessage `json:"documents" binding:"required"`
		TopN            int               `json:"top_n"`
		ReturnDocuments bool              `json:"return_documents"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Query) == "" || len(req.Documents) == 0 {
		openAIError(c, http.StatusBadRequest, "invalid_request_error", "invalid_body", "query and non-empty documents are required")
		return
	}
	docs := make([]string, 0, len(req.Documents))
	for _, raw := range req.Documents {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			docs = append(docs, s)
			continue
		}
		var obj struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(raw, &obj); err == nil && obj.Text != "" {
			docs = append(docs, obj.Text)
			continue
		}
		docs = append(docs, strings.TrimSpace(string(raw)))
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
	cfg, err := h.router.ResolveRerankConfigFiltered(ctx, req.Model, allowModel)
	if err != nil {
		handleGatewayResolveError(c, err)
		return
	}
	if cfg.Model != "" {
		if err := h.gateway.CheckResolvedModelAllowed(key, cfg.Model); err != nil {
			openAIError(c, http.StatusForbidden, "permission_error", "model_not_allowed", err.Error())
			return
		}
	}

	estTokens := aiclient.EstimateTextTokens(req.Query) + aiclient.EstimateEmbeddingTokens(docs)
	reservation, reserveErr := h.gateway.ReserveRequest(ctx, key, estTokens, 0)
	if handleGatewayReserveError(c, reserveErr) {
		return
	}
	defer reservation.Release()

	started := time.Now()
	results, callErr := aisvc.RerankDocuments(ctx, *cfg, req.Query, docs, req.TopN, req.ReturnDocuments)
	latency := int(time.Since(started).Milliseconds())
	var usagePtr *aiclient.Usage
	if callErr == nil {
		usagePtr = &aiclient.Usage{PromptTokens: estTokens, TotalTokens: estTokens, Estimated: true}
	}
	h.finishGatewayUsageWithReservation(c, key, reservation, nil, localmodel.AIOperationEmbed, cfg.Model, nil, usagePtr, latency, callErr)
	if callErr != nil {
		openAIError(c, http.StatusBadGateway, "upstream_error", "provider_error", "rerank provider call failed")
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"id":      "rerank-" + shortRandomHex(12),
		"model":   cfg.Model,
		"results": results,
		"meta": gin.H{
			"billed_units": gin.H{"search_units": 1},
		},
	})
}

func hasToolTurn(msgs []aiclient.ToolChatMessage) bool {
	for _, m := range msgs {
		if len(m.ToolCalls) > 0 || m.ToolCallID != "" || m.Role == aiclient.RoleTool {
			return true
		}
	}
	return false
}

func toolMessagesToChatMessages(msgs []aiclient.ToolChatMessage) []aiclient.ChatMessage {
	out := make([]aiclient.ChatMessage, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, aiclient.ChatMessage{
			Role:         m.Role,
			Content:      m.Content,
			Images:       m.Images,
			Parts:        m.Parts,
			Reasoning:    m.Reasoning,
			CacheControl: m.CacheControl,
		})
	}
	return out
}

func completeChatAsToolResponse(ctx context.Context, provider aiclient.Provider, msgs []aiclient.ToolChatMessage) (aiclient.ToolChatResponse, error) {
	var content, reasoning strings.Builder
	var usage aiclient.Usage
	finishReason := "stop"
	err := provider.Chat(ctx, toolMessagesToChatMessages(msgs), func(d aiclient.ChatDelta) error {
		if d.Done {
			if d.Usage != nil {
				usage = *d.Usage
			}
			if d.FinishReason != "" {
				finishReason = d.FinishReason
			}
			return nil
		}
		if d.Reasoning != "" {
			reasoning.WriteString(d.Reasoning)
		}
		content.WriteString(d.Content)
		return nil
	})
	if err != nil {
		return aiclient.ToolChatResponse{}, err
	}
	return aiclient.ToolChatResponse{
		Content:    content.String(),
		Reasoning:  reasoning.String(),
		Usage:      usage,
		StopReason: finishReason,
	}, nil
}
