// Package ai defines the model-provider abstraction used by the AI service.
// Providers implement streaming chat and batch embeddings over plain
// net/http, without any third-party SDK.
package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// UpstreamError 标记"错误里含上游响应正文"——目前只有两处产生点：HTTP 非 200 时
// apiError 折入的响应体，以及流内错误帧（data: {"error":{...}}）。
//
// 为什么要专门标记：调用方（Kernel）会把模型错误写进 run.error_message，而该字段
// 对持 ai:agent:list 的用户可见，含正文的错误必须脱敏；但 provider 层还有大量
// **本地**错误（decode 失败、choices 数不符、请求编码失败等），它们不含上游正文，
// 一律收敛会把可诊断的原因抹平成一句"provider call failed"。类型标记让调用方能精确区分。
type UpstreamError struct {
	StatusCode int
	err        error
}

func newUpstreamError(format string, args ...any) *UpstreamError {
	return &UpstreamError{err: fmt.Errorf(format, args...)}
}

func newUpstreamStatusError(statusCode int, format string, args ...any) *UpstreamError {
	return &UpstreamError{StatusCode: statusCode, err: fmt.Errorf(format, args...)}
}

func (e *UpstreamError) Error() string { return e.err.Error() }

func (e *UpstreamError) Unwrap() error { return e.err }

// ChatOptions carries optional generation parameters and vendor-specific
// routing overrides (Azure api-version / deployment, JSON Schema response_format).
type ChatOptions struct {
	Temperature    *float64        `json:"temperature,omitempty"`
	TopP           *float64        `json:"top_p,omitempty"`
	MaxTokens      *int            `json:"max_tokens,omitempty"`
	ResponseFormat json.RawMessage `json:"response_format,omitempty"`
	APIVersion     string          `json:"api_version,omitempty"`
	Deployment     string          `json:"deployment,omitempty"`
}

// MergeChatOptions returns a copy of base with any non-empty/non-nil fields
// from override applied on top.
func MergeChatOptions(base, override ChatOptions) ChatOptions {
	out := base
	if override.Temperature != nil {
		v := *override.Temperature
		out.Temperature = &v
	}
	if override.TopP != nil {
		v := *override.TopP
		out.TopP = &v
	}
	if override.MaxTokens != nil && *override.MaxTokens > 0 {
		v := *override.MaxTokens
		out.MaxTokens = &v
	}
	if len(override.ResponseFormat) > 0 && json.Valid(override.ResponseFormat) {
		out.ResponseFormat = append(json.RawMessage(nil), override.ResponseFormat...)
	}
	if strings.TrimSpace(override.APIVersion) != "" {
		out.APIVersion = strings.TrimSpace(override.APIVersion)
	}
	if strings.TrimSpace(override.Deployment) != "" {
		out.Deployment = strings.TrimSpace(override.Deployment)
	}
	return out
}

// ChatOptionsFromModelConfig extracts structured generation parameters and
// vendor settings from an AIModel.ModelConfig JSON map.
func ChatOptionsFromModelConfig(cfg map[string]any) ChatOptions {
	if len(cfg) == 0 {
		return ChatOptions{}
	}
	var opts ChatOptions
	if v, ok := float64FromAny(cfg["temperature"]); ok {
		opts.Temperature = &v
	}
	if v, ok := float64FromAny(cfg["top_p"]); ok {
		opts.TopP = &v
	}
	if v, ok := intFromAny(cfg["max_tokens"]); ok && v > 0 {
		opts.MaxTokens = &v
	}
	if rawRF, ok := cfg["response_format"]; ok && rawRF != nil {
		switch rf := rawRF.(type) {
		case string:
			trimmed := strings.TrimSpace(rf)
			if trimmed == "json_object" {
				opts.ResponseFormat = json.RawMessage(`{"type":"json_object"}`)
			} else if json.Valid([]byte(trimmed)) {
				opts.ResponseFormat = json.RawMessage(trimmed)
			}
		default:
			if encoded, err := json.Marshal(rf); err == nil && json.Valid(encoded) {
				opts.ResponseFormat = encoded
			}
		}
	}
	if s, ok := cfg["api_version"].(string); ok {
		opts.APIVersion = strings.TrimSpace(s)
	}
	if s, ok := cfg["deployment"].(string); ok {
		opts.Deployment = strings.TrimSpace(s)
	}
	return opts
}

func float64FromAny(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func intFromAny(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	default:
		return 0, false
	}
}

type chatOptionsContextKey struct{}

// WithChatOptions attaches per-request generation parameters to ctx.
func WithChatOptions(ctx context.Context, opts ChatOptions) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	existing := ChatOptionsFromContext(ctx)
	return context.WithValue(ctx, chatOptionsContextKey{}, MergeChatOptions(existing, opts))
}

// ChatOptionsFromContext returns per-request generation parameters from ctx.
func ChatOptionsFromContext(ctx context.Context) ChatOptions {
	if ctx == nil {
		return ChatOptions{}
	}
	opts, _ := ctx.Value(chatOptionsContextKey{}).(ChatOptions)
	return opts
}

// ChatMessage is one turn of a chat conversation.
// Images carries optional multimodal image URLs or data URIs (data:image/...;base64,...).
type ChatMessage struct {
	Role    string
	Content string
	Images  []string
}

// ChatDelta is one streamed fragment of a chat completion. Done marks the
// final delta; Content may be empty on the final delta.
type ChatDelta struct {
	Content string
	Done    bool
	Usage   *Usage // 仅在 Done=true 时有值（流式响应的最后一帧）
}

// Usage holds token consumption statistics for an AI call.
type Usage struct {
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
}

// ImageOptions configures image generation.
type ImageOptions struct {
	Size           string // 如 "1024x1024"，空则用默认
	N              int    // 生成张数，默认 1
	ResponseFormat string // "url" 或 "b64_json"，默认 "url"
}

// ImageResult holds generated images (URL 或 base64，取决于 ResponseFormat)。
type ImageResult struct {
	URLs []string
	B64  []string
}

// Provider is a chat + embedding + image backend.
type Provider interface {
	// Chat streams a completion for msgs, invoking onDelta once per
	// fragment. Returning an error from onDelta aborts the stream.
	Chat(ctx context.Context, msgs []ChatMessage, onDelta func(ChatDelta) error) error
	// Embed returns one embedding vector per input text.
	Embed(ctx context.Context, texts []string) ([][]float32, error)
	// GenerateImage produces one or more images for prompt. The result
	// carries URLs or base64 payloads depending on opts.ResponseFormat.
	GenerateImage(ctx context.Context, prompt string, opts ImageOptions) (ImageResult, error)
	// Name identifies the provider implementation.
	Name() string
}

// Chat message roles shared by all providers.
const (
	RoleSystem    = "system"
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleTool      = "tool"
)
