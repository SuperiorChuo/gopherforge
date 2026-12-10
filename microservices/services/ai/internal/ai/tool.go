package ai

import (
	"context"
	"encoding/json"
)

// ToolDefinition is the provider-neutral JSON Schema contract sent to a model.
type ToolDefinition struct {
	Name        string
	Description string
	InputSchema json.RawMessage
}

// ToolCall is one structured model request to execute a named tool.
type ToolCall struct {
	ID        string
	Name      string
	Arguments json.RawMessage
}

// ToolChatMessage supports assistant tool calls and matching tool results.
type ToolChatMessage struct {
	Role       string
	Content    string
	ToolCallID string
	ToolCalls  []ToolCall
}

type ToolChatRequest struct {
	Messages []ToolChatMessage
	Tools    []ToolDefinition
	Options  ChatOptions
}

type ToolChatResponse struct {
	Content    string
	ToolCalls  []ToolCall
	Usage      Usage
	StopReason string
}

// ToolCallingProvider is an optional capability. Existing Provider stubs do
// not need to implement it; Agent Kernel explicitly rejects missing support.
type ToolCallingProvider interface {
	CompleteTools(ctx context.Context, request ToolChatRequest) (ToolChatResponse, error)
}

// ToolChatDelta is one incremental text fragment emitted during streaming
// tool-capable completion.
type ToolChatDelta struct {
	Content string
}

// StreamingToolCallingProvider is an optional capability implemented by
// providers that stream text deltas while assembling structured tool calls.
type StreamingToolCallingProvider interface {
	StreamTools(ctx context.Context, request ToolChatRequest, onDelta func(ToolChatDelta) error) (ToolChatResponse, error)
}
