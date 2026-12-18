package agentadapter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/go-admin-kit/services/ai/internal/agentcore"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

// MemoryToolHit is the compact memory recall item returned to the model by memory_search.
type MemoryToolHit struct {
	ID         uint64  `json:"id"`
	Scope      string  `json:"scope"`
	Category   string  `json:"category"`
	Content    string  `json:"content"`
	Importance int     `json:"importance"`
	Score      float64 `json:"score"`
}

// MemoryToolSaveRequest describes a durable memory write triggered by memory_save.
type MemoryToolSaveRequest struct {
	Scope             string
	UserID            uint64
	AgentDefinitionID uint64
	Category          string
	Content           string
	Importance        int
	SourceRunID       *uint64
}

// MemoryToolSaveResult is returned by memory_save after persisting a memory.
type MemoryToolSaveResult struct {
	ID         uint64 `json:"id"`
	Scope      string `json:"scope"`
	Category   string `json:"category"`
	Importance int    `json:"importance"`
}

// MemoryToolStore adapts the durable MemoryService to the agentadapter layer.
type MemoryToolStore interface {
	SearchToolMemories(ctx context.Context, scope string, userID, agentDefinitionID uint64, query string, topK int) ([]MemoryToolHit, error)
	SaveToolMemory(ctx context.Context, req MemoryToolSaveRequest) (*MemoryToolSaveResult, error)
}

type memorySearchToolInput struct {
	Query string `json:"query"`
	Scope string `json:"scope,omitempty"`
	TopK  int    `json:"top_k,omitempty"`
}

type memorySaveToolInput struct {
	Content    string `json:"content"`
	Scope      string `json:"scope,omitempty"`
	Category   string `json:"category,omitempty"`
	Importance int    `json:"importance,omitempty"`
}

// RegisterMemoryTools registers the read-only memory_search tool and the
// approval-gated memory_save write tool in the Agent ToolRegistry.
func RegisterMemoryTools(registry *agentcore.ToolRegistry, store MemoryToolStore) error {
	if registry == nil || store == nil {
		return fmt.Errorf("memory tool adapter is not configured")
	}
	if err := registry.Register(agentcore.ToolDefinition{
		Schema:      agentcore.ToolSpecSchema,
		Name:        "memory_search",
		Description: "在当前租户、用户或 Agent 的长期记忆中语义检索历史事实、偏好与经验规则",
		ReadOnly:    true,
		TimeoutMS:   10_000,
		InputSchema: agentcore.MustJSONValue(map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"query"},
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "minLength": 1, "maxLength": 1000},
				"scope": map[string]any{"type": "string", "enum": []string{"user", "agent", "tenant"}},
				"top_k": map[string]any{"type": "integer", "minimum": 1, "maximum": 10},
			},
		}),
	}, func(ctx context.Context, arguments agentcore.JSONValue) (agentcore.JSONValue, error) {
		if _, err := tenant.Require(ctx); err != nil {
			return nil, fmt.Errorf("memory_search requires tenant context")
		}
		decoder := json.NewDecoder(bytes.NewReader(arguments))
		decoder.DisallowUnknownFields()
		var input memorySearchToolInput
		if err := decoder.Decode(&input); err != nil {
			return nil, agentcore.NewRecoverableToolError("invalid_arguments", fmt.Sprintf("invalid memory_search arguments: %v", err))
		}
		if err := ensureJSONEOF(decoder); err != nil {
			return nil, agentcore.NewRecoverableToolError("invalid_arguments", err.Error())
		}
		input.Query = strings.TrimSpace(input.Query)
		if input.TopK == 0 {
			input.TopK = 5
		}
		if input.Query == "" || utf8.RuneCountInString(input.Query) > 1000 || input.TopK < 1 || input.TopK > 10 {
			return nil, agentcore.NewRecoverableToolError("invalid_arguments", "query must be 1..1000 chars and top_k in 1..10")
		}
		var userID, agentDefID uint64
		if meta, ok := agentcore.ToolExecutionMetaFromContext(ctx); ok {
			userID = meta.ActorID
			agentDefID = meta.AgentDefinitionID
		} else if chatMeta := ChatConversationMetaFromContext(ctx); chatMeta.UserID > 0 {
			userID = uint64(chatMeta.UserID)
		}
		hits, err := store.SearchToolMemories(ctx, input.Scope, userID, agentDefID, input.Query, input.TopK)
		if err != nil {
			return nil, err
		}
		return agentcore.NewJSONValue(map[string]any{
			"memories": hits,
			"count":    len(hits),
		})
	}); err != nil {
		return err
	}

	return registry.Register(agentcore.ToolDefinition{
		Schema:           agentcore.ToolSpecSchema,
		Name:             "memory_save",
		Description:      "将有价值的长期事实、用户偏好或流程经验写入持久化 Agent 记忆库（需审批）",
		ReadOnly:         false,
		RequiresApproval: true,
		TimeoutMS:        10_000,
		InputSchema: agentcore.MustJSONValue(map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"content"},
			"properties": map[string]any{
				"content":    map[string]any{"type": "string", "minLength": 1, "maxLength": 4000},
				"scope":      map[string]any{"type": "string", "enum": []string{"user", "agent", "tenant"}},
				"category":   map[string]any{"type": "string", "enum": []string{"fact", "preference", "procedure", "episode"}},
				"importance": map[string]any{"type": "integer", "minimum": 1, "maximum": 10},
			},
		}),
	}, func(ctx context.Context, arguments agentcore.JSONValue) (agentcore.JSONValue, error) {
		if _, err := tenant.Require(ctx); err != nil {
			return nil, fmt.Errorf("memory_save requires tenant context")
		}
		decoder := json.NewDecoder(bytes.NewReader(arguments))
		decoder.DisallowUnknownFields()
		var input memorySaveToolInput
		if err := decoder.Decode(&input); err != nil {
			return nil, agentcore.NewRecoverableToolError("invalid_arguments", fmt.Sprintf("invalid memory_save arguments: %v", err))
		}
		if err := ensureJSONEOF(decoder); err != nil {
			return nil, agentcore.NewRecoverableToolError("invalid_arguments", err.Error())
		}
		input.Content = strings.TrimSpace(input.Content)
		if input.Content == "" || utf8.RuneCountInString(input.Content) > 4000 {
			return nil, agentcore.NewRecoverableToolError("invalid_arguments", "content must be 1..4000 characters")
		}
		req := MemoryToolSaveRequest{
			Scope:      input.Scope,
			Category:   input.Category,
			Content:    input.Content,
			Importance: input.Importance,
		}
		if meta, ok := agentcore.ToolExecutionMetaFromContext(ctx); ok {
			req.UserID = meta.ActorID
			req.AgentDefinitionID = meta.AgentDefinitionID
			if meta.RunID > 0 {
				runID := meta.RunID
				req.SourceRunID = &runID
			}
		} else if chatMeta := ChatConversationMetaFromContext(ctx); chatMeta.UserID > 0 {
			req.UserID = uint64(chatMeta.UserID)
		}
		saved, err := store.SaveToolMemory(ctx, req)
		if err != nil {
			if logger.Logger != nil {
				logger.Warn("agent memory_save failed",
					logger.Err(err),
					logger.String("scope", req.Scope),
					logger.String("category", req.Category))
			}
			return nil, agentcore.NewRecoverableToolError("memory_save_failed", "failed to save agent memory")
		}
		return agentcore.NewJSONValue(saved)
	})
}
