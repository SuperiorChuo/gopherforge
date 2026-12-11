// Package ai orchestrates chat conversations, knowledge-base retrieval,
// streaming tool calling, image generation, and AI-generated reports on top of
// the provider abstraction.
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/go-admin-kit/services/ai/internal/agentadapter"
	"github.com/go-admin-kit/services/ai/internal/agentcore"
	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	aidao "github.com/go-admin-kit/services/ai/internal/dao/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/pagination"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

// ErrConversationNotFound reports a missing or foreign conversation.
var ErrConversationNotFound = errors.New("conversation not found")

const (
	// conversationTitleMaxRunes bounds auto-generated conversation titles.
	conversationTitleMaxRunes = 30
	// chatHistoryLimit bounds the conversation history sent to the model.
	chatHistoryLimit = 20
	// maxChatToolRounds caps sequential tool-calling loops per chat turn.
	maxChatToolRounds = 6
	// maxToolResultPreviewChars bounds tool output mirrored into SSE cards.
	maxToolResultPreviewChars = 4000
)

// hitlOnlyEnterpriseTools are mutating enterprise tools gated exclusively to
// Agent Kernel HITL approvals and never auto-invoked inside interactive chat.
var hitlOnlyEnterpriseTools = map[string]bool{
	"notify_send_inbox": true,
	"bpm_start_process": true,
	"kb_save_document":  true,
}

// ChatToolInfo describes one tool selectable in the AI Assistant toolbar.
type ChatToolInfo struct {
	Name           string `json:"name"`
	Description    string `json:"description"`
	Category       string `json:"category"`
	Source         string `json:"source"`
	ReadOnly       bool   `json:"read_only"`
	DefaultEnabled bool   `json:"default_enabled"`
}

// ChatToolCallEvent reports live tool execution state over the chat SSE stream.
type ChatToolCallEvent struct {
	ID         string                            `json:"id"`
	Name       string                            `json:"name"`
	Arguments  string                            `json:"arguments,omitempty"`
	Status     string                            `json:"status"` // "running" | "done" | "error"
	Result     string                            `json:"result,omitempty"`
	Error      string                            `json:"error,omitempty"`
	Images     []agentadapter.GeneratedImageItem `json:"images,omitempty"`
	DurationMS int64                             `json:"duration_ms,omitempty"`
}

// ChatStreamEvent represents one streamed event during a chat turn.
type ChatStreamEvent struct {
	Type     string             `json:"type"` // "delta" | "tool_call" | "tool_result"
	Content  string             `json:"content,omitempty"`
	Done     bool               `json:"-"`
	Usage    *aiclient.Usage    `json:"-"`
	ToolCall *ChatToolCallEvent `json:"tool_call,omitempty"`
}

// ChatService manages conversations and streams model completions.
type ChatService struct {
	conversations *aidao.ConversationDAO
	messages      *aidao.MessageDAO
	documents     *aidao.DocumentDAO
	providers     aiclient.Providers
	router        *ModelRouter
	knowledge     *KnowledgeService
	toolRegistry  *agentcore.ToolRegistry
	imageGen      agentadapter.ImageGeneratorFunc
}

// SetModelRouter injects the unified ai_models router + resilience layer.
func (s *ChatService) SetModelRouter(r *ModelRouter) {
	if s != nil {
		s.router = r
	}
}

// SetKnowledgeService injects the Hybrid RAG service so chat can retrieve with
// RRF + citations instead of legacy vector-only search.
func (s *ChatService) SetKnowledgeService(k *KnowledgeService) {
	if s != nil {
		s.knowledge = k
	}
}

// SetToolRegistry injects the shared server-owned tool registry (built-in +
// generate_image + tenant MCP/custom tools) so AI Assistant can invoke tools.
func (s *ChatService) SetToolRegistry(reg *agentcore.ToolRegistry) {
	if s != nil {
		s.toolRegistry = reg
	}
}

// SetImageGenerator injects the persisted image generation callback used by
// direct image mode (mode="image") inside AI Assistant.
func (s *ChatService) SetImageGenerator(fn agentadapter.ImageGeneratorFunc) {
	if s != nil {
		s.imageGen = fn
	}
}

// NewChatServiceWithDB builds a ChatService backed by an injected database
// handle and provider set.
func NewChatServiceWithDB(db *gorm.DB, providers aiclient.Providers) ChatService {
	return ChatService{
		conversations: aidao.NewConversationDAO(db),
		messages:      aidao.NewMessageDAO(db),
		documents:     aidao.NewDocumentDAO(db),
		providers:     providers,
	}
}

// ListAvailableTools returns tools available to the current tenant in AI Assistant.
func (s *ChatService) ListAvailableTools(ctx context.Context) []ChatToolInfo {
	if s == nil || s.toolRegistry == nil {
		return []ChatToolInfo{}
	}
	defs := s.toolRegistry.DefinitionsContext(ctx)
	out := make([]ChatToolInfo, 0, len(defs))
	for _, def := range defs {
		if hitlOnlyEnterpriseTools[def.Name] {
			continue
		}
		category, source := classifyChatTool(def.Name)
		out = append(out, ChatToolInfo{
			Name:           def.Name,
			Description:    def.Description,
			Category:       category,
			Source:         source,
			ReadOnly:       def.ReadOnly,
			DefaultEnabled: def.ReadOnly,
		})
	}
	return out
}

func classifyChatTool(name string) (category, source string) {
	switch {
	case name == "generate_image":
		return "image", "builtin"
	case strings.HasPrefix(name, "kb_"):
		return "knowledge", "builtin"
	case name == "current_time" || name == "calculate":
		return "utility", "builtin"
	case name == "ai_usage_summary" || name == "monitor_services_health":
		return "system", "builtin"
	case strings.HasPrefix(name, "mcp_"):
		return "mcp", "mcp"
	default:
		return "custom", "custom"
	}
}

// ChatRequest is the resolved input of one chat turn.
type ChatRequest struct {
	ConversationID   uint
	UserID           uint
	Message          string
	UseKnowledgeBase bool
	CollectionID     *uint
	ModelID          uint64
	Model            string
	Mode             string   // "hybrid" (default) | "chat" | "image" | "code"
	EnableTools      bool     // enable function/tool calling during chat
	Tools            []string // optional explicit allowlist of tool names
	ImageModelID     uint64   // preferred image model ID in hybrid/image mode
	ImageSize        string   // optional image resolution in direct image mode
	Options          aiclient.ChatOptions
}

// ChatResult reports the persisted identifiers of a completed chat turn.
type ChatResult struct {
	ConversationID uint
	MessageID      uint
	ModelName      string
	Citations      []KBCitation
	ToolCalls      []ChatToolCallEvent
	ImageCount     int
	Usage          *aiclient.Usage // token 用量统计
}

// StreamChat preserves the legacy delta-only callback signature while routing
// through StreamChatWithEvents.
func (s *ChatService) StreamChat(ctx context.Context, req ChatRequest, onDelta func(aiclient.ChatDelta) error) (*ChatResult, error) {
	return s.StreamChatWithEvents(ctx, req, func(ev ChatStreamEvent) error {
		if ev.Type != "delta" {
			return nil
		}
		return onDelta(aiclient.ChatDelta{
			Content: ev.Content,
			Done:    ev.Done,
			Usage:   ev.Usage,
		})
	})
}

// StreamChatWithEvents runs one chat turn: resolves/creates conversation,
// optionally handles direct image generation mode or multi-round streaming tool
// calling, streams text & tool events through onEvent, and persists both turns.
func (s *ChatService) StreamChatWithEvents(
	ctx context.Context,
	req ChatRequest,
	onEvent func(ChatStreamEvent) error,
) (*ChatResult, error) {
	if onEvent == nil {
		onEvent = func(ChatStreamEvent) error { return nil }
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))

	conversation, err := s.resolveConversation(ctx, req)
	if err != nil {
		return nil, err
	}

	// Direct image generation mode: persist prompt + generated image directly in conversation history.
	if mode == "image" {
		return s.runDirectImageTurn(ctx, conversation, req, onEvent)
	}

	history, err := s.messages.ListRecentByConversationContext(ctx, conversation.ID, chatHistoryLimit)
	if err != nil {
		return nil, err
	}

	var citations []KBCitation
	var systemParts []string
	if req.UseKnowledgeBase {
		contextPrompt, cited, kbErr := s.buildKnowledgePromptWithCitations(ctx, req.Message, req.CollectionID)
		if kbErr != nil {
			return nil, kbErr
		}
		citations = cited
		if contextPrompt != "" {
			systemParts = append(systemParts, contextPrompt)
		}
	}

	enabledToolDefs := s.resolveChatTools(ctx, req)
	hasImageTool := false
	for _, td := range enabledToolDefs {
		if td.Name == "generate_image" {
			hasImageTool = true
			break
		}
	}
	hasImageModel := req.ImageModelID > 0 || (s.router != nil && s.router.HasConfiguredModel(ctx, localmodel.AIOperationImage))
	if guide := buildAssistantSystemGuide(mode, len(enabledToolDefs) > 0, hasImageTool, hasImageModel); guide != "" {
		systemParts = append(systemParts, guide)
	}

	chatProvider := s.providers.Chat
	resolvedModelName := ""
	if s.router != nil {
		resolved, modelMeta, resolveErr := s.router.ResolveProvider(ctx, req.ModelID, req.Model, localmodel.AIOperationChat)
		if resolveErr != nil {
			return nil, resolveErr
		}
		chatProvider = resolved
		if modelMeta != nil {
			resolvedModelName = modelMeta.Name
		}
	}

	userMessage := &localmodel.AIMessage{
		ConversationID: conversation.ID,
		Role:           aiclient.RoleUser,
		Content:        req.Message,
		CreatedAt:      time.Now(),
	}
	if err := s.messages.CreateContext(ctx, userMessage); err != nil {
		return nil, err
	}

	callCtx := aiclient.WithChatOptions(ctx, req.Options)
	var replyText string
	var usage *aiclient.Usage
	var toolTrace []ChatToolCallEvent
	var generatedImageCount int

	// Use streaming tool calling when enabled, tools are available, and provider supports it.
	if len(enabledToolDefs) > 0 && supportsTools(chatProvider) {
		var fallbackToPlain bool
		replyText, usage, toolTrace, generatedImageCount, fallbackToPlain, err = s.runStreamingToolLoop(
			callCtx,
			conversation.ID,
			req,
			chatProvider,
			systemParts,
			history,
			enabledToolDefs,
			onEvent,
		)
		if err != nil && fallbackToPlain {
			// Upstream model rejected structured tools before streaming anything; transparently fall back to plain chat.
			replyText, usage, err = s.runPlainChat(callCtx, chatProvider, systemParts, history, req.Message, onEvent)
			toolTrace = nil
			generatedImageCount = 0
		}
	} else {
		replyText, usage, err = s.runPlainChat(callCtx, chatProvider, systemParts, history, req.Message, onEvent)
	}
	if err != nil {
		return nil, err
	}

	assistantMessage := &localmodel.AIMessage{
		ConversationID: conversation.ID,
		Role:           aiclient.RoleAssistant,
		Content:        replyText,
		CreatedAt:      time.Now(),
	}
	if err := s.messages.CreateContext(ctx, assistantMessage); err != nil {
		return nil, err
	}
	if err := s.conversations.TouchContext(ctx, conversation.ID, time.Now()); err != nil {
		return nil, err
	}

	return &ChatResult{
		ConversationID: conversation.ID,
		MessageID:      assistantMessage.ID,
		ModelName:      resolvedModelName,
		Citations:      citations,
		ToolCalls:      toolTrace,
		ImageCount:     generatedImageCount,
		Usage:          usage,
	}, nil
}

func (s *ChatService) runDirectImageTurn(
	ctx context.Context,
	conversation *localmodel.AIConversation,
	req ChatRequest,
	onEvent func(ChatStreamEvent) error,
) (*ChatResult, error) {
	if s.imageGen == nil {
		return nil, fmt.Errorf("image generation service is not configured")
	}

	userMessage := &localmodel.AIMessage{
		ConversationID: conversation.ID,
		Role:           aiclient.RoleUser,
		Content:        req.Message,
		CreatedAt:      time.Now(),
	}
	if err := s.messages.CreateContext(ctx, userMessage); err != nil {
		return nil, err
	}

	size := strings.TrimSpace(req.ImageSize)
	if size == "" {
		size = "1024x1024"
	}
	argsBytes, _ := json.Marshal(map[string]any{
		"prompt": req.Message,
		"size":   size,
	})
	callID := fmt.Sprintf("img-direct-%d", time.Now().UnixNano())
	startEvent := ChatToolCallEvent{
		ID:        callID,
		Name:      "generate_image",
		Arguments: string(argsBytes),
		Status:    "running",
	}
	if err := onEvent(ChatStreamEvent{Type: "tool_call", ToolCall: &startEvent}); err != nil {
		return nil, err
	}

	started := time.Now()
	genCtx := agentadapter.WithChatConversationMeta(ctx, agentadapter.ChatConversationMeta{
		UserID:         req.UserID,
		ConversationID: conversation.ID,
	})
	res, err := s.imageGen(genCtx, agentadapter.GenerateImageToolInput{
		Prompt:  req.Message,
		Size:    size,
		N:       1,
		ModelID: req.ImageModelID,
	})
	durationMS := time.Since(started).Milliseconds()
	if err != nil {
		errEvent := ChatToolCallEvent{
			ID:         callID,
			Name:       "generate_image",
			Arguments:  string(argsBytes),
			Status:     "error",
			Error:      err.Error(),
			DurationMS: durationMS,
		}
		_ = onEvent(ChatStreamEvent{Type: "tool_result", ToolCall: &errEvent})
		return nil, err
	}

	var md strings.Builder
	for idx, img := range res.Images {
		alt := "生成的图片"
		if len(res.Images) > 1 {
			alt = fmt.Sprintf("生成的图片 %d", idx+1)
		}
		md.WriteString(fmt.Sprintf("![%s](%s)\n\n", alt, img.URL))
	}
	if res.Model != "" {
		md.WriteString(fmt.Sprintf("> 已由生图模型 `%s`（%s）生成，点击图片可放大预览或下载。", res.Model, size))
	} else {
		md.WriteString(fmt.Sprintf("> 图片已生成（%s），点击图片可放大预览或下载。", size))
	}
	finalContent := strings.TrimSpace(md.String())

	doneEvent := ChatToolCallEvent{
		ID:         callID,
		Name:       "generate_image",
		Arguments:  string(argsBytes),
		Status:     "done",
		Result:     fmt.Sprintf("已生成 %d 张图片（模型：%s）", len(res.Images), res.Model),
		Images:     res.Images,
		DurationMS: durationMS,
	}
	if err := onEvent(ChatStreamEvent{Type: "tool_result", ToolCall: &doneEvent}); err != nil {
		return nil, err
	}
	if err := onEvent(ChatStreamEvent{Type: "delta", Content: finalContent}); err != nil {
		return nil, err
	}
	if err := onEvent(ChatStreamEvent{Type: "delta", Done: true}); err != nil {
		return nil, err
	}

	assistantMessage := &localmodel.AIMessage{
		ConversationID: conversation.ID,
		Role:           aiclient.RoleAssistant,
		Content:        finalContent,
		CreatedAt:      time.Now(),
	}
	if err := s.messages.CreateContext(ctx, assistantMessage); err != nil {
		return nil, err
	}
	if err := s.conversations.TouchContext(ctx, conversation.ID, time.Now()); err != nil {
		return nil, err
	}

	return &ChatResult{
		ConversationID: conversation.ID,
		MessageID:      assistantMessage.ID,
		ModelName:      res.Model,
		ToolCalls:      []ChatToolCallEvent{doneEvent},
		ImageCount:     len(res.Images),
	}, nil
}

func (s *ChatService) runPlainChat(
	ctx context.Context,
	provider aiclient.Provider,
	systemParts []string,
	history []localmodel.AIMessage,
	userText string,
	onEvent func(ChatStreamEvent) error,
) (string, *aiclient.Usage, error) {
	msgs := make([]aiclient.ChatMessage, 0, len(history)+2)
	if len(systemParts) > 0 {
		msgs = append(msgs, aiclient.ChatMessage{
			Role:    aiclient.RoleSystem,
			Content: strings.Join(systemParts, "\n\n"),
		})
	}
	for _, m := range history {
		msgs = append(msgs, aiclient.ChatMessage{Role: m.Role, Content: m.Content})
	}
	msgs = append(msgs, aiclient.ChatMessage{Role: aiclient.RoleUser, Content: userText})

	var reply strings.Builder
	var usage *aiclient.Usage
	err := provider.Chat(ctx, msgs, func(delta aiclient.ChatDelta) error {
		if !delta.Done {
			reply.WriteString(delta.Content)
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
	return reply.String(), usage, err
}

func (s *ChatService) runStreamingToolLoop(
	ctx context.Context,
	conversationID uint,
	req ChatRequest,
	provider aiclient.Provider,
	systemParts []string,
	history []localmodel.AIMessage,
	toolDefs []aiclient.ToolDefinition,
	onEvent func(ChatStreamEvent) error,
) (string, *aiclient.Usage, []ChatToolCallEvent, int, bool, error) {
	toolMessages := make([]aiclient.ToolChatMessage, 0, len(history)+4)
	if len(systemParts) > 0 {
		toolMessages = append(toolMessages, aiclient.ToolChatMessage{
			Role:    aiclient.RoleSystem,
			Content: strings.Join(systemParts, "\n\n"),
		})
	}
	for _, m := range history {
		toolMessages = append(toolMessages, aiclient.ToolChatMessage{
			Role:    m.Role,
			Content: m.Content,
		})
	}
	toolMessages = append(toolMessages, aiclient.ToolChatMessage{
		Role:    aiclient.RoleUser,
		Content: req.Message,
	})

	var totalReply strings.Builder
	var totalUsage aiclient.Usage
	hasUsage := false
	var trace []ChatToolCallEvent
	var generatedImages []agentadapter.GeneratedImageItem
	emittedAnyDelta := false

	for round := 0; round < maxChatToolRounds; round++ {
		if round > 0 && totalReply.Len() > 0 && !strings.HasSuffix(totalReply.String(), "\n") {
			totalReply.WriteString("\n\n")
			if err := onEvent(ChatStreamEvent{Type: "delta", Content: "\n\n"}); err != nil {
				return "", nil, trace, len(generatedImages), false, err
			}
		}

		toolReq := aiclient.ToolChatRequest{
			Messages: toolMessages,
			Tools:    toolDefs,
			Options:  req.Options,
		}

		resp, callErr := invokeProviderTools(ctx, provider, toolReq, func(d aiclient.ToolChatDelta) error {
			if d.Content == "" {
				return nil
			}
			emittedAnyDelta = true
			totalReply.WriteString(d.Content)
			return onEvent(ChatStreamEvent{Type: "delta", Content: d.Content})
		})
		if callErr != nil {
			if round == 0 && !emittedAnyDelta && shouldFallbackFromToolsError(callErr) {
				return "", nil, nil, 0, true, callErr
			}
			return "", nil, trace, len(generatedImages), false, callErr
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

		toolCtx := agentadapter.WithChatConversationMeta(ctx, agentadapter.ChatConversationMeta{
			UserID:         req.UserID,
			ConversationID: conversationID,
		})
		if req.ImageModelID > 0 {
			toolCtx = agentadapter.WithPreferredImageModel(toolCtx, req.ImageModelID)
		}

		for _, tc := range resp.ToolCalls {
			argsText := strings.TrimSpace(string(tc.Arguments))
			if argsText == "" {
				argsText = "{}"
			}
			startEv := ChatToolCallEvent{
				ID:        tc.ID,
				Name:      tc.Name,
				Arguments: argsText,
				Status:    "running",
			}
			if err := onEvent(ChatStreamEvent{Type: "tool_call", ToolCall: &startEv}); err != nil {
				return "", nil, trace, len(generatedImages), false, err
			}

			started := time.Now()
			rawResult, execErr := s.toolRegistry.Execute(toolCtx, tc.Name, agentcore.JSONValue(argsText))
			durationMS := time.Since(started).Milliseconds()

			var toolOutputForModel string
			var doneEv ChatToolCallEvent
			if execErr != nil {
				errPayload, _ := json.Marshal(map[string]any{"error": execErr.Error()})
				toolOutputForModel = string(errPayload)
				doneEv = ChatToolCallEvent{
					ID:         tc.ID,
					Name:       tc.Name,
					Arguments:  argsText,
					Status:     "error",
					Error:      execErr.Error(),
					DurationMS: durationMS,
				}
			} else {
				toolOutputForModel = string(rawResult)
				imgs := extractGeneratedImagesFromToolResult(rawResult)
				if len(imgs) > 0 {
					generatedImages = append(generatedImages, imgs...)
				}
				doneEv = ChatToolCallEvent{
					ID:         tc.ID,
					Name:       tc.Name,
					Arguments:  argsText,
					Status:     "done",
					Result:     truncateRunes(toolOutputForModel, maxToolResultPreviewChars),
					Images:     imgs,
					DurationMS: durationMS,
				}
			}
			trace = append(trace, doneEv)
			if err := onEvent(ChatStreamEvent{Type: "tool_result", ToolCall: &doneEv}); err != nil {
				return "", nil, trace, len(generatedImages), false, err
			}

			toolMessages = append(toolMessages, aiclient.ToolChatMessage{
				Role:       aiclient.RoleTool,
				ToolCallID: tc.ID,
				Content:    toolOutputForModel,
			})
		}
	}

	// Ensure any generated image URLs are embedded in the final Markdown so they
	// render inline and remain visible when reloading conversation history.
	if len(generatedImages) > 0 {
		current := totalReply.String()
		var missing []string
		for idx, img := range generatedImages {
			if img.URL != "" && !strings.Contains(current, img.URL) {
				alt := "生成的图片"
				if len(generatedImages) > 1 {
					alt = fmt.Sprintf("生成的图片 %d", idx+1)
				}
				missing = append(missing, fmt.Sprintf("![%s](%s)", alt, img.URL))
			}
		}
		if len(missing) > 0 {
			prefix := ""
			if strings.TrimSpace(current) != "" {
				prefix = "\n\n"
			}
			extra := prefix + strings.Join(missing, "\n\n")
			totalReply.WriteString(extra)
			if err := onEvent(ChatStreamEvent{Type: "delta", Content: extra}); err != nil {
				return "", nil, trace, len(generatedImages), false, err
			}
		}
	}

	var usagePtr *aiclient.Usage
	if hasUsage {
		usageCopy := totalUsage
		usagePtr = &usageCopy
	}
	if err := onEvent(ChatStreamEvent{Type: "delta", Done: true, Usage: usagePtr}); err != nil {
		return "", usagePtr, trace, len(generatedImages), false, err
	}
	return totalReply.String(), usagePtr, trace, len(generatedImages), false, nil
}

func supportsTools(provider aiclient.Provider) bool {
	if provider == nil {
		return false
	}
	if _, ok := provider.(aiclient.StreamingToolCallingProvider); ok {
		return true
	}
	_, ok := provider.(aiclient.ToolCallingProvider)
	return ok
}

func invokeProviderTools(
	ctx context.Context,
	provider aiclient.Provider,
	request aiclient.ToolChatRequest,
	onDelta func(aiclient.ToolChatDelta) error,
) (aiclient.ToolChatResponse, error) {
	if stp, ok := provider.(aiclient.StreamingToolCallingProvider); ok {
		return stp.StreamTools(ctx, request, onDelta)
	}
	if tp, ok := provider.(aiclient.ToolCallingProvider); ok {
		resp, err := tp.CompleteTools(ctx, request)
		if err != nil {
			return resp, err
		}
		if resp.Content != "" && onDelta != nil {
			if deltaErr := onDelta(aiclient.ToolChatDelta{Content: resp.Content}); deltaErr != nil {
				return resp, deltaErr
			}
		}
		return resp, nil
	}
	return aiclient.ToolChatResponse{}, fmt.Errorf("provider does not support tool calling")
}

func shouldFallbackFromToolsError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "tool") ||
		strings.Contains(lower, "function") ||
		strings.Contains(lower, "not support") ||
		strings.Contains(lower, "unsupported") ||
		strings.Contains(lower, "does not support")
}

func (s *ChatService) resolveChatTools(ctx context.Context, req ChatRequest) []aiclient.ToolDefinition {
	if !req.EnableTools || s == nil || s.toolRegistry == nil {
		return nil
	}
	defs := s.toolRegistry.DefinitionsContext(ctx)
	if len(defs) == 0 {
		return nil
	}
	explicit := make(map[string]bool, len(req.Tools))
	for _, name := range req.Tools {
		trimmed := strings.TrimSpace(name)
		if trimmed != "" {
			explicit[trimmed] = true
		}
	}
	out := make([]aiclient.ToolDefinition, 0, len(defs))
	for _, def := range defs {
		if hitlOnlyEnterpriseTools[def.Name] {
			continue
		}
		if len(explicit) > 0 {
			if !explicit[def.Name] {
				continue
			}
		} else if !def.ReadOnly {
			// Default auto-enabled toolset includes read-only tools only; users can
			// opt into tenant MCP/custom tools explicitly via req.Tools.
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

func buildAssistantSystemGuide(mode string, toolsEnabled, hasImageTool, hasImageModel bool) string {
	var parts []string
	if mode == "code" {
		parts = append(parts,
			"你正在「代码与实时预览工作台」模式下协助用户编写代码。"+
				"当用户需要网页界面、小工具、数据图表或交互原型时，请输出完整、可直接运行的单文件 ```html 代码块（内联 CSS 与 JavaScript，不依赖外部 CDN），或标准 ```svg 矢量图形代码块，前端将自动提供实时沙箱预览。",
		)
	} else if toolsEnabled {
		parts = append(parts,
			"你是 GopherForge 企业级 AI 助手，具备混合工具调用、实时代码预览与图像预览能力。",
		)
	}
	if toolsEnabled && hasImageTool {
		if hasImageModel {
			parts = append(parts,
				"当用户要求生成图片、画图、设计海报或插画时，请优先调用 generate_image 工具生成真实图片，并在最终回复中直接使用工具返回的 Markdown 图片语法 ![描述](url) 进行展示。",
			)
		} else {
			parts = append(parts,
				"当用户要求画图或生成图片时：若当前未配置专用生图模型（或调用 generate_image 失败），可直接绘制精美、完整的 ```svg 矢量图形代码块（前端会自动将其渲染为可视化图片并提供放大与 PNG/SVG 下载），无需让用户手动保存文件。",
			)
		}
	}
	if toolsEnabled && mode != "code" {
		parts = append(parts,
			"当用户要求编写网页、交互组件或图形代码时，请输出完整自包含的 ```html 或 ```svg 代码块（内联样式与脚本），前端支持直接实时预览。遇到时间、精确计算、知识库检索或服务健康查询时，请优先调用对应工具获取准确结果。",
		)
	}
	return strings.Join(parts, "\n")
}

func extractGeneratedImagesFromToolResult(raw agentcore.JSONValue) []agentadapter.GeneratedImageItem {
	if len(raw) == 0 {
		return nil
	}
	var payload struct {
		Images []agentadapter.GeneratedImageItem `json:"images"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil || len(payload.Images) == 0 {
		return nil
	}
	return payload.Images
}

// resolveConversation loads the requested conversation for the user or
// creates a new one titled from the message.
func (s *ChatService) resolveConversation(ctx context.Context, req ChatRequest) (*localmodel.AIConversation, error) {
	if req.ConversationID != 0 {
		conversation, err := s.conversations.GetForUserContext(ctx, req.ConversationID, req.UserID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrConversationNotFound
			}
			return nil, err
		}
		return conversation, nil
	}

	now := time.Now()
	conversation := &localmodel.AIConversation{
		TenantID:  tenant.FromContextOrDefault(ctx),
		UserID:    req.UserID,
		Title:     truncateRunes(strings.TrimSpace(req.Message), conversationTitleMaxRunes),
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.conversations.CreateContext(ctx, conversation); err != nil {
		return nil, err
	}
	return conversation, nil
}

// chatKnowledgePreamble 是 console /ai/chat 的 RAG persona（逐字保留既有文案）。
const chatKnowledgePreamble = "你是企业内部管理系统的 AI 助手。请优先根据下面的知识库内容回答用户问题;如果知识库内容与问题无关,再依据你自己的知识回答,并说明该回答不来自知识库。"

// buildKnowledgePromptWithCitations prefers Hybrid RAG (pgvector + keyword RRF
// + structured citations) when KnowledgeService is wired, falling back cleanly
// to legacy vector-only prompt building.
func (s *ChatService) buildKnowledgePromptWithCitations(ctx context.Context, query string, collectionID *uint) (string, []KBCitation, error) {
	if s.knowledge != nil {
		res, err := s.knowledge.SearchWithOptions(ctx, HybridSearchRequest{
			Query:        query,
			TopK:         5,
			Mode:         aidao.SearchModeHybrid,
			CollectionID: collectionID,
		})
		if err != nil {
			return "", nil, err
		}
		if len(res.Matches) == 0 {
			return "", nil, nil
		}
		var b strings.Builder
		b.WriteString(chatKnowledgePreamble)
		b.WriteString("\n\n引用知识库资料（回答时请在句末用 [1]、[2] 标注对应引用编号）：")
		for idx, match := range res.Matches {
			b.WriteString("\n\n[")
			label := strings.TrimSpace(match.Citation)
			if label == "" {
				label = string(rune('1' + idx))
			}
			b.WriteString(label)
			b.WriteString("] 《")
			b.WriteString(match.Title)
			b.WriteString("》\n")
			b.WriteString(match.Content)
		}
		return b.String(), res.Citations, nil
	}
	prompt, err := BuildKnowledgePrompt(ctx, s.providers.Embed, s.documents, query, chatKnowledgePreamble)
	return prompt, nil, err
}

func (s *ChatService) buildKnowledgePrompt(ctx context.Context, query string) (string, error) {
	return BuildKnowledgePrompt(ctx, s.providers.Embed, s.documents, query, chatKnowledgePreamble)
}

// ListConversations returns one page of the user's conversations.
func (s *ChatService) ListConversations(ctx context.Context, userID uint, req pagination.PageRequest) ([]localmodel.AIConversation, int64, error) {
	return s.conversations.ListForUserContext(ctx, userID, req)
}

// ListMessages returns one keyset page of a conversation owned by the user,
// newest window first and chronological within the window. beforeID is the
// exclusive cursor (0 = newest page); hasMore reports whether older messages
// remain. See dao/ai.MessageDAO.ListByConversationContext.
func (s *ChatService) ListMessages(ctx context.Context, conversationID, userID uint, beforeID uint, limit int) ([]localmodel.AIMessage, bool, error) {
	if _, err := s.conversations.GetForUserContext(ctx, conversationID, userID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, false, ErrConversationNotFound
		}
		return nil, false, err
	}
	return s.messages.ListByConversationContext(ctx, conversationID, beforeID, limit)
}

// DeleteConversation deletes a conversation owned by the user.
func (s *ChatService) DeleteConversation(ctx context.Context, conversationID, userID uint) error {
	err := s.conversations.DeleteForUserContext(ctx, conversationID, userID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrConversationNotFound
	}
	return err
}

// truncateRunes shortens value to maxRunes runes.
func truncateRunes(value string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(value) <= maxRunes {
		return value
	}
	runes := []rune(value)
	return string(runes[:maxRunes])
}
