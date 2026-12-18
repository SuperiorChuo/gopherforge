package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/go-admin-kit/services/ai/internal/agentcore"
	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
)

// safeIMBotTools whitelists strictly read-only, visitor-safe tools for the
// customer service bot so external visitors can never trigger admin/mutating tools.
var safeIMBotTools = map[string]bool{
	"knowledge_search":  true,
	"kb_agentic_search": true,
	"kb_list_documents": true,
	"kb_get_document":   true,
	"current_time":      true,
	"calculate":         true,
}

// StatelessBotMessage is one message in a stateless internal bot chat request.
type StatelessBotMessage struct {
	Role    string   `json:"role"`
	Content string   `json:"content"`
	Images  []string `json:"images,omitempty"`
}

// StatelessBotRequest configures a stateless bot completion routed through ai_models.
type StatelessBotRequest struct {
	ModelID      uint64
	Model        string
	System       string
	Messages     []StatelessBotMessage
	EnableTools  bool
	CollectionID *uint
	Options      aiclient.ChatOptions
}

// StatelessBotResult carries the final reply, resolved model, tool trace, and usage.
type StatelessBotResult struct {
	Content   string
	ModelName string
	Usage     *aiclient.Usage
	ToolCalls []ChatToolCallEvent
}

// StreamStatelessBotChat executes a stateless multi-turn (optionally multimodal
// Vision or safe tool-calling) completion using the unified ai_models router.
// Used by im-service so the customer service bot shares model governance,
// multi-provider failover, usage accounting, Vision, and safe read-only tools.
func (s *ChatService) StreamStatelessBotChat(
	ctx context.Context,
	req StatelessBotRequest,
	onEvent func(ChatStreamEvent) error,
) (*StatelessBotResult, error) {
	if onEvent == nil {
		onEvent = func(ChatStreamEvent) error { return nil }
	}
	provider := s.providers.Chat
	modelName := ""
	if s.router != nil {
		resolved, meta, err := s.router.ResolveProvider(ctx, req.ModelID, req.Model, localmodel.AIOperationChat)
		if err != nil {
			return nil, err
		}
		provider = resolved
		if meta != nil {
			modelName = meta.Name
		}
	}
	if provider == nil {
		return nil, fmt.Errorf("chat provider not configured")
	}
	callCtx, attr := aiclient.WithRouteAttribution(aiclient.WithChatOptions(ctx, req.Options))

	chatMsgs := make([]aiclient.ChatMessage, 0, len(req.Messages)+1)
	if strings.TrimSpace(req.System) != "" {
		chatMsgs = append(chatMsgs, aiclient.ChatMessage{
			Role:    aiclient.RoleSystem,
			Content: req.System,
		})
	}
	for _, m := range req.Messages {
		role := normalizeBotRole(m.Role)
		if role == "" {
			continue
		}
		chatMsgs = append(chatMsgs, aiclient.ChatMessage{
			Role:    role,
			Content: m.Content,
			Images:  m.Images,
		})
	}
	if len(chatMsgs) == 0 {
		return nil, fmt.Errorf("messages are required")
	}

	servedModel := func() string {
		if snap := attr.Snapshot(); snap.ModelName != "" {
			return snap.ModelName
		}
		return modelName
	}

	// Safe read-only tool calling (including multimodal Vision messages) when enabled
	// and provider supports structured tool calling.
	if req.EnableTools && supportsTools(provider) {
		toolDefs := s.resolveSafeBotTools(ctx)
		if len(toolDefs) > 0 {
			reply, usage, trace, fallback, err := s.runStatelessBotToolLoop(callCtx, provider, req, toolDefs, onEvent)
			if err == nil {
				return &StatelessBotResult{
					Content:   reply,
					ModelName: servedModel(),
					Usage:     usage,
					ToolCalls: trace,
				}, nil
			}
			if !fallback {
				return nil, err
			}
		}
	}

	var reply strings.Builder
	var usage *aiclient.Usage
	err := provider.Chat(callCtx, chatMsgs, func(delta aiclient.ChatDelta) error {
		if !delta.Done {
			if delta.Content != "" {
				reply.WriteString(delta.Content)
			}
		} else {
			usage = delta.Usage
		}
		return onEvent(ChatStreamEvent{
			Type:    "delta",
			Content: delta.Content,
			Done:    delta.Done,
			Usage:   delta.Usage,
		})
	})
	if err != nil {
		return nil, err
	}
	return &StatelessBotResult{
		Content:   reply.String(),
		ModelName: servedModel(),
		Usage:     usage,
	}, nil
}

func normalizeBotRole(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "system":
		return aiclient.RoleSystem
	case "user", "visitor":
		return aiclient.RoleUser
	case "assistant", "bot", "agent":
		return aiclient.RoleAssistant
	default:
		return ""
	}
}

func (s *ChatService) resolveSafeBotTools(ctx context.Context) []aiclient.ToolDefinition {
	if s == nil || s.toolRegistry == nil {
		return nil
	}
	defs := s.toolRegistry.DefinitionsContext(ctx)
	out := make([]aiclient.ToolDefinition, 0, len(safeIMBotTools))
	for _, def := range defs {
		if !safeIMBotTools[def.Name] {
			continue
		}
		schema := json.RawMessage(def.InputSchema)
		if len(schema) == 0 || !json.Valid(schema) {
			schema = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		out = append(out, aiclient.ToolDefinition{
			Name:        def.Name,
			Description: def.Description,
			InputSchema: schema,
		})
	}
	return out
}

func (s *ChatService) runStatelessBotToolLoop(
	ctx context.Context,
	provider aiclient.Provider,
	req StatelessBotRequest,
	toolDefs []aiclient.ToolDefinition,
	onEvent func(ChatStreamEvent) error,
) (string, *aiclient.Usage, []ChatToolCallEvent, bool, error) {
	toolMessages := make([]aiclient.ToolChatMessage, 0, len(req.Messages)+4)
	if strings.TrimSpace(req.System) != "" {
		toolMessages = append(toolMessages, aiclient.ToolChatMessage{
			Role:    aiclient.RoleSystem,
			Content: req.System,
		})
	}
	for _, m := range req.Messages {
		role := normalizeBotRole(m.Role)
		if role == "" {
			continue
		}
		toolMessages = append(toolMessages, aiclient.ToolChatMessage{
			Role:    role,
			Content: m.Content,
			Images:  m.Images,
		})
	}

	var totalReply strings.Builder
	var totalUsage aiclient.Usage
	hasUsage := false
	var trace []ChatToolCallEvent
	emittedAnyDelta := false
	const maxBotToolRounds = 4

	for round := 0; round < maxBotToolRounds; round++ {
		if round > 0 && totalReply.Len() > 0 && !strings.HasSuffix(totalReply.String(), "\n") {
			totalReply.WriteString("\n\n")
			if err := onEvent(ChatStreamEvent{Type: "delta", Content: "\n\n"}); err != nil {
				return "", nil, trace, false, err
			}
		}

		resp, callErr := invokeProviderTools(ctx, provider, aiclient.ToolChatRequest{
			Messages: toolMessages,
			Tools:    toolDefs,
			Options:  req.Options,
		}, func(d aiclient.ToolChatDelta) error {
			if d.Content == "" {
				return nil
			}
			emittedAnyDelta = true
			totalReply.WriteString(d.Content)
			return onEvent(ChatStreamEvent{Type: "delta", Content: d.Content})
		})
		if callErr != nil {
			if round == 0 && !emittedAnyDelta && shouldFallbackFromToolsError(callErr) {
				return "", nil, nil, true, callErr
			}
			return "", nil, trace, false, callErr
		}
		if resp.Usage.PromptTokens > 0 || resp.Usage.CompletionTokens > 0 || resp.Usage.TotalTokens > 0 {
			hasUsage = true
			totalUsage.PromptTokens += resp.Usage.PromptTokens
			totalUsage.CompletionTokens += resp.Usage.CompletionTokens
			if resp.Usage.TotalTokens > 0 {
				totalUsage.TotalTokens += resp.Usage.TotalTokens
			} else {
				totalUsage.TotalTokens += resp.Usage.PromptTokens + resp.Usage.CompletionTokens
			}
		}
		if len(resp.ToolCalls) == 0 {
			break
		}

		toolMessages = append(toolMessages, aiclient.ToolChatMessage{
			Role:      aiclient.RoleAssistant,
			Content:   resp.Content,
			ToolCalls: resp.ToolCalls,
		})

		for _, tc := range resp.ToolCalls {
			if !safeIMBotTools[tc.Name] {
				toolMessages = append(toolMessages, aiclient.ToolChatMessage{
					Role:       aiclient.RoleTool,
					ToolCallID: tc.ID,
					Content:    `{"error":"tool not allowed for customer service bot"}`,
				})
				continue
			}
			argsText := strings.TrimSpace(string(tc.Arguments))
			if argsText == "" {
				argsText = "{}"
			}
			// Scope knowledge_search to the site's bound collection_id when set.
			if tc.Name == "knowledge_search" && req.CollectionID != nil && *req.CollectionID > 0 {
				var parsed map[string]any
				if json.Unmarshal([]byte(argsText), &parsed) == nil && parsed != nil {
					if _, exists := parsed["collection_id"]; !exists {
						parsed["collection_id"] = *req.CollectionID
						if b, err := json.Marshal(parsed); err == nil {
							argsText = string(b)
						}
					}
				}
			}
			startEv := ChatToolCallEvent{
				ID:        tc.ID,
				Name:      tc.Name,
				Arguments: argsText,
				Status:    "running",
			}
			if err := onEvent(ChatStreamEvent{Type: "tool_call", ToolCall: &startEv}); err != nil {
				return "", nil, trace, false, err
			}
			started := time.Now()
			rawResult, execErr := s.toolRegistry.Execute(ctx, tc.Name, agentcore.JSONValue(argsText))
			durationMS := time.Since(started).Milliseconds()

			var output string
			var doneEv ChatToolCallEvent
			if execErr != nil {
				errPayload, _ := json.Marshal(map[string]any{"error": execErr.Error()})
				output = string(errPayload)
				doneEv = ChatToolCallEvent{
					ID:         tc.ID,
					Name:       tc.Name,
					Arguments:  argsText,
					Status:     "error",
					Error:      execErr.Error(),
					DurationMS: durationMS,
				}
			} else {
				output = string(rawResult)
				preview := output
				if len(preview) > maxToolResultPreviewChars {
					preview = preview[:maxToolResultPreviewChars] + "…"
				}
				doneEv = ChatToolCallEvent{
					ID:         tc.ID,
					Name:       tc.Name,
					Arguments:  argsText,
					Status:     "done",
					Result:     preview,
					DurationMS: durationMS,
				}
			}
			trace = append(trace, doneEv)
			if err := onEvent(ChatStreamEvent{Type: "tool_result", ToolCall: &doneEv}); err != nil {
				return "", nil, trace, false, err
			}
			toolMessages = append(toolMessages, aiclient.ToolChatMessage{
				Role:       aiclient.RoleTool,
				ToolCallID: tc.ID,
				Content:    output,
			})
		}
	}

	var usagePtr *aiclient.Usage
	if hasUsage {
		cp := totalUsage
		usagePtr = &cp
	}
	if err := onEvent(ChatStreamEvent{Type: "delta", Done: true, Usage: usagePtr}); err != nil {
		return "", usagePtr, trace, false, err
	}
	return totalReply.String(), usagePtr, trace, false, nil
}
