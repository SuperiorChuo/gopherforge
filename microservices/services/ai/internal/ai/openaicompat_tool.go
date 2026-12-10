package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
)

type openAIToolRequest struct {
	Model          string                 `json:"model,omitempty"`
	Messages       []openAIToolMessage    `json:"messages"`
	Tools          []openAIToolDefinition `json:"tools,omitempty"`
	Stream         bool                   `json:"stream"`
	StreamOptions  *openAIStreamOptions   `json:"stream_options,omitempty"`
	Temperature    *float64               `json:"temperature,omitempty"`
	TopP           *float64               `json:"top_p,omitempty"`
	MaxTokens      *int                   `json:"max_tokens,omitempty"`
	ResponseFormat json.RawMessage        `json:"response_format,omitempty"`
}

type openAIToolMessage struct {
	Role       string           `json:"role"`
	Content    string           `json:"content,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
}

type openAIToolDefinition struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description,omitempty"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

type openAIToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type openAIToolResponse struct {
	Choices []struct {
		Message struct {
			Content   string           `json:"content"`
			ToolCalls []openAIToolCall `json:"tool_calls"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

type openAIStreamToolChunk struct {
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
	Choices []struct {
		Delta struct {
			Content   string `json:"content"`
			ToolCalls []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage,omitempty"`
}

func buildOpenAIToolRequest(model string, request ToolChatRequest, opts ChatOptions, stream bool) (openAIToolRequest, error) {
	payload := openAIToolRequest{
		Model:          model,
		Stream:         stream,
		Temperature:    opts.Temperature,
		TopP:           opts.TopP,
		MaxTokens:      opts.MaxTokens,
		ResponseFormat: opts.ResponseFormat,
	}
	if stream {
		payload.StreamOptions = &openAIStreamOptions{IncludeUsage: true}
	}
	for _, message := range request.Messages {
		converted := openAIToolMessage{
			Role: message.Role, Content: message.Content, ToolCallID: message.ToolCallID,
		}
		for _, call := range message.ToolCalls {
			providerCall := openAIToolCall{ID: call.ID, Type: "function"}
			providerCall.Function.Name = call.Name
			providerCall.Function.Arguments = string(call.Arguments)
			converted.ToolCalls = append(converted.ToolCalls, providerCall)
		}
		payload.Messages = append(payload.Messages, converted)
	}
	for _, tool := range request.Tools {
		if !json.Valid(tool.InputSchema) {
			return openAIToolRequest{}, fmt.Errorf("openai tool %s has invalid input schema", tool.Name)
		}
		definition := openAIToolDefinition{Type: "function"}
		definition.Function.Name = tool.Name
		definition.Function.Description = tool.Description
		definition.Function.Parameters = tool.InputSchema
		payload.Tools = append(payload.Tools, definition)
	}
	return payload, nil
}

// CompleteTools performs a non-streaming OpenAI-compatible structured tool
// completion. Tool arguments stay as JSON and are never parsed from prose.
func (p *OpenAICompatProvider) CompleteTools(ctx context.Context, request ToolChatRequest) (ToolChatResponse, error) {
	opts := MergeChatOptions(p.defaultOpts, MergeChatOptions(ChatOptionsFromContext(ctx), request.Options))
	payload, err := buildOpenAIToolRequest(p.chatModel, request, opts, false)
	if err != nil {
		return ToolChatResponse{}, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("%s tool request encode: %w", p.Name(), err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpointURL("chat/completions", p.deployment), bytes.NewReader(body))
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("%s tool request build: %w", p.Name(), err)
	}
	req.Header.Set("Content-Type", "application/json")
	p.setAuthHeaders(req)
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("%s tool request: %w", p.Name(), err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ToolChatResponse{}, apiError(p.Name(), resp)
	}
	var decoded openAIToolResponse
	decoder := json.NewDecoder(io.LimitReader(resp.Body, 2*1024*1024))
	if err := decoder.Decode(&decoded); err != nil {
		return ToolChatResponse{}, fmt.Errorf("openai tool response decode: %w", err)
	}
	if len(decoded.Choices) != 1 {
		return ToolChatResponse{}, fmt.Errorf("openai tool response choices = %d, want 1", len(decoded.Choices))
	}
	choice := decoded.Choices[0]
	result := ToolChatResponse{
		Content: choice.Message.Content, StopReason: choice.FinishReason,
		Usage: Usage{PromptTokens: decoded.Usage.PromptTokens, CompletionTokens: decoded.Usage.CompletionTokens, TotalTokens: decoded.Usage.TotalTokens},
	}
	for _, call := range choice.Message.ToolCalls {
		arguments := json.RawMessage(call.Function.Arguments)
		if call.ID == "" || call.Function.Name == "" || !json.Valid(arguments) {
			return ToolChatResponse{}, fmt.Errorf("openai returned invalid structured tool call")
		}
		result.ToolCalls = append(result.ToolCalls, ToolCall{ID: call.ID, Name: call.Function.Name, Arguments: arguments})
	}
	return result, nil
}

// StreamTools performs a streaming OpenAI-compatible structured tool completion,
// invoking onDelta immediately for each text fragment while assembling streamed
// tool_calls chunks and final token usage.
func (p *OpenAICompatProvider) StreamTools(
	ctx context.Context,
	request ToolChatRequest,
	onDelta func(ToolChatDelta) error,
) (ToolChatResponse, error) {
	opts := MergeChatOptions(p.defaultOpts, MergeChatOptions(ChatOptionsFromContext(ctx), request.Options))
	payload, err := buildOpenAIToolRequest(p.chatModel, request, opts, true)
	if err != nil {
		return ToolChatResponse{}, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("%s tool request encode: %w", p.Name(), err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpointURL("chat/completions", p.deployment), bytes.NewReader(body))
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("%s tool request build: %w", p.Name(), err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	p.setAuthHeaders(req)
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("%s tool request: %w", p.Name(), err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ToolChatResponse{}, apiError(p.Name(), resp)
	}

	type toolCallAcc struct {
		id   string
		name string
		args strings.Builder
	}
	var content strings.Builder
	var usage Usage
	finishReason := ""
	sawSSEFrame := false
	emittedContent := false
	toolMap := make(map[int]*toolCallAcc)

	err = readSSE(resp.Body, func(ev sseEvent) error {
		if ev.data == "" {
			return nil
		}
		sawSSEFrame = true
		if ev.data == "[DONE]" {
			return nil
		}
		var chunk openAIStreamToolChunk
		if err := json.Unmarshal([]byte(ev.data), &chunk); err != nil {
			return fmt.Errorf("openai stream tool chunk decode: %w", err)
		}
		if chunk.Error != nil {
			return newUpstreamError("openai stream error %s: %s",
				streamErrorText(chunk.Error.Type, "unknown"),
				streamErrorText(chunk.Error.Message, "no message"))
		}
		if chunk.Usage != nil {
			usage = Usage{
				PromptTokens:     chunk.Usage.PromptTokens,
				CompletionTokens: chunk.Usage.CompletionTokens,
				TotalTokens:      chunk.Usage.TotalTokens,
			}
		}
		for _, choice := range chunk.Choices {
			if choice.FinishReason != nil && *choice.FinishReason != "" {
				finishReason = *choice.FinishReason
			}
			if choice.Delta.Content != "" {
				if content.Len()+len(choice.Delta.Content) > 256*1024 {
					return fmt.Errorf("openai stream tool content exceeds limit")
				}
				emittedContent = true
				content.WriteString(choice.Delta.Content)
				if onDelta != nil {
					if err := onDelta(ToolChatDelta{Content: choice.Delta.Content}); err != nil {
						return err
					}
				}
			}
			for _, tc := range choice.Delta.ToolCalls {
				if tc.Index < 0 || tc.Index >= 32 {
					return fmt.Errorf("openai returned out-of-range tool call index")
				}
				acc, exists := toolMap[tc.Index]
				if !exists {
					acc = &toolCallAcc{}
					toolMap[tc.Index] = acc
				}
				if tc.ID != "" {
					acc.id = tc.ID
				}
				if tc.Function.Name != "" {
					acc.name += tc.Function.Name
				}
				if tc.Function.Arguments != "" {
					if acc.args.Len()+len(tc.Function.Arguments) > 64*1024 {
						return fmt.Errorf("openai stream tool arguments exceed limit")
					}
					acc.args.WriteString(tc.Function.Arguments)
				}
			}
		}
		return nil
	})
	if err != nil {
		return ToolChatResponse{}, err
	}
	if !sawSSEFrame {
		return ToolChatResponse{}, fmt.Errorf("openai tool response was not an event stream")
	}
	if !emittedContent && len(toolMap) == 0 && finishReason == "content_filter" {
		return ToolChatResponse{}, fmt.Errorf("openai tool response was blocked by content filter")
	}

	result := ToolChatResponse{
		Content:    content.String(),
		StopReason: finishReason,
		Usage:      usage,
	}
	if len(toolMap) > 0 {
		indices := make([]int, 0, len(toolMap))
		for idx := range toolMap {
			indices = append(indices, idx)
		}
		sort.Ints(indices)
		result.ToolCalls = make([]ToolCall, 0, len(indices))
		for _, idx := range indices {
			acc := toolMap[idx]
			rawArgs := acc.args.String()
			arguments := json.RawMessage(rawArgs)
			if acc.id == "" || acc.name == "" || !json.Valid(arguments) {
				return ToolChatResponse{}, fmt.Errorf("openai returned invalid structured tool call")
			}
			result.ToolCalls = append(result.ToolCalls, ToolCall{
				ID:        acc.id,
				Name:      acc.name,
				Arguments: arguments,
			})
		}
	}
	return result, nil
}
