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

type anthropicToolRequest struct {
	Model       string                 `json:"model"`
	MaxTokens   int                    `json:"max_tokens"`
	Temperature *float64               `json:"temperature,omitempty"`
	TopP        *float64               `json:"top_p,omitempty"`
	System      string                 `json:"system,omitempty"`
	Messages    []anthropicToolMessage `json:"messages"`
	Tools       []anthropicToolSpec    `json:"tools,omitempty"`
	Stream      bool                   `json:"stream,omitempty"`
}

type anthropicToolMessage struct {
	Role    string                  `json:"role"`
	Content []anthropicContentBlock `json:"content"`
}

type anthropicContentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   string          `json:"content,omitempty"`
}

type anthropicToolSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type anthropicToolResponse struct {
	Content    []anthropicContentBlock `json:"content"`
	StopReason string                  `json:"stop_reason"`
	Usage      struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

type anthropicToolStreamEvent struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message *struct {
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	} `json:"message,omitempty"`
	ContentBlock *struct {
		Type  string          `json:"type"`
		Text  string          `json:"text"`
		ID    string          `json:"id"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	} `json:"content_block,omitempty"`
	Delta *struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta,omitempty"`
	Usage *struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage,omitempty"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func buildAnthropicToolRequest(model string, request ToolChatRequest, opts ChatOptions, stream bool) (anthropicToolRequest, error) {
	maxTokens := anthropicMaxTokens
	if opts.MaxTokens != nil && *opts.MaxTokens > 0 {
		maxTokens = *opts.MaxTokens
	}
	payload := anthropicToolRequest{
		Model:       model,
		MaxTokens:   maxTokens,
		Temperature: opts.Temperature,
		TopP:        opts.TopP,
		Stream:      stream,
	}
	var systemParts []string
	appendMessage := func(role string, blocks []anthropicContentBlock) {
		last := len(payload.Messages) - 1
		if last >= 0 && payload.Messages[last].Role == role {
			payload.Messages[last].Content = append(payload.Messages[last].Content, blocks...)
			return
		}
		payload.Messages = append(payload.Messages, anthropicToolMessage{Role: role, Content: blocks})
	}
	for _, message := range request.Messages {
		switch message.Role {
		case RoleSystem:
			if message.Content != "" {
				systemParts = append(systemParts, message.Content)
			}
		case RoleUser:
			appendMessage(RoleUser, []anthropicContentBlock{{Type: "text", Text: message.Content}})
		case RoleAssistant:
			blocks := make([]anthropicContentBlock, 0, 1+len(message.ToolCalls))
			if message.Content != "" {
				blocks = append(blocks, anthropicContentBlock{Type: "text", Text: message.Content})
			}
			for _, call := range message.ToolCalls {
				if !json.Valid(call.Arguments) {
					return anthropicToolRequest{}, fmt.Errorf("anthropic tool call %s has invalid arguments", call.Name)
				}
				blocks = append(blocks, anthropicContentBlock{Type: "tool_use", ID: call.ID, Name: call.Name, Input: call.Arguments})
			}
			appendMessage(RoleAssistant, blocks)
		case RoleTool:
			appendMessage(RoleUser, []anthropicContentBlock{{Type: "tool_result", ToolUseID: message.ToolCallID, Content: message.Content}})
		default:
			return anthropicToolRequest{}, fmt.Errorf("anthropic unsupported message role %q", message.Role)
		}
	}
	if len(opts.ResponseFormat) > 0 {
		systemParts = append(systemParts, "Respond strictly with valid JSON matching this schema specification: "+string(opts.ResponseFormat))
	}
	payload.System = strings.Join(systemParts, "\n\n")
	for _, tool := range request.Tools {
		if !json.Valid(tool.InputSchema) {
			return anthropicToolRequest{}, fmt.Errorf("anthropic tool %s has invalid input schema", tool.Name)
		}
		payload.Tools = append(payload.Tools, anthropicToolSpec(tool))
	}
	return payload, nil
}

// CompleteTools maps the provider-neutral transcript onto Anthropic content
// blocks, including tool_use and tool_result blocks.
func (p *AnthropicProvider) CompleteTools(ctx context.Context, request ToolChatRequest) (ToolChatResponse, error) {
	opts := MergeChatOptions(p.defaultOpts, MergeChatOptions(ChatOptionsFromContext(ctx), request.Options))
	payload, err := buildAnthropicToolRequest(p.chatModel, request, opts, false)
	if err != nil {
		return ToolChatResponse{}, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("anthropic tool request encode: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("anthropic tool request build: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", p.apiKey)
	req.Header.Set("anthropic-version", anthropicVersion)
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("anthropic tool request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ToolChatResponse{}, apiError("anthropic", resp)
	}
	var decoded anthropicToolResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2*1024*1024)).Decode(&decoded); err != nil {
		return ToolChatResponse{}, fmt.Errorf("anthropic tool response decode: %w", err)
	}
	result := ToolChatResponse{
		StopReason: decoded.StopReason,
		Usage:      Usage{PromptTokens: decoded.Usage.InputTokens, CompletionTokens: decoded.Usage.OutputTokens, TotalTokens: decoded.Usage.InputTokens + decoded.Usage.OutputTokens},
	}
	var textParts []string
	for _, block := range decoded.Content {
		switch block.Type {
		case "text":
			if block.Text != "" {
				textParts = append(textParts, block.Text)
			}
		case "tool_use":
			if block.ID == "" || block.Name == "" || !json.Valid(block.Input) {
				return ToolChatResponse{}, fmt.Errorf("anthropic returned invalid structured tool call")
			}
			result.ToolCalls = append(result.ToolCalls, ToolCall{ID: block.ID, Name: block.Name, Arguments: block.Input})
		}
	}
	result.Content = strings.Join(textParts, "")
	return result, nil
}

// StreamTools streams /v1/messages with stream=true, emitting text deltas via
// onDelta while assembling tool_use input_json_delta blocks and token usage.
func (p *AnthropicProvider) StreamTools(
	ctx context.Context,
	request ToolChatRequest,
	onDelta func(ToolChatDelta) error,
) (ToolChatResponse, error) {
	opts := MergeChatOptions(p.defaultOpts, MergeChatOptions(ChatOptionsFromContext(ctx), request.Options))
	payload, err := buildAnthropicToolRequest(p.chatModel, request, opts, true)
	if err != nil {
		return ToolChatResponse{}, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("anthropic tool request encode: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("anthropic tool request build: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("x-api-key", p.apiKey)
	req.Header.Set("anthropic-version", anthropicVersion)
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("anthropic tool request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ToolChatResponse{}, apiError("anthropic", resp)
	}

	type toolBlockAcc struct {
		id           string
		name         string
		initialInput json.RawMessage
		partialJSON  strings.Builder
	}
	var content strings.Builder
	var inputTokens, outputTokens int
	stopReason := ""
	sawSSEFrame := false
	toolBlocks := make(map[int]*toolBlockAcc)

	err = readSSE(resp.Body, func(ev sseEvent) error {
		if ev.data == "" {
			return nil
		}
		sawSSEFrame = true
		var event anthropicToolStreamEvent
		if err := json.Unmarshal([]byte(ev.data), &event); err != nil {
			return fmt.Errorf("anthropic stream tool event decode: %w", err)
		}
		switch event.Type {
		case "message_start":
			if event.Message != nil {
				if event.Message.Usage.InputTokens > 0 {
					inputTokens = event.Message.Usage.InputTokens
				}
				if event.Message.Usage.OutputTokens > 0 {
					outputTokens = event.Message.Usage.OutputTokens
				}
			}
		case "content_block_start":
			if event.ContentBlock == nil {
				return nil
			}
			switch event.ContentBlock.Type {
			case "text":
				if event.ContentBlock.Text != "" {
					if content.Len()+len(event.ContentBlock.Text) > 256*1024 {
						return fmt.Errorf("anthropic stream tool content exceeds limit")
					}
					content.WriteString(event.ContentBlock.Text)
					if onDelta != nil {
						if err := onDelta(ToolChatDelta{Content: event.ContentBlock.Text}); err != nil {
							return err
						}
					}
				}
			case "tool_use":
				if event.Index < 0 || event.Index >= 64 {
					return fmt.Errorf("anthropic returned out-of-range tool block index")
				}
				toolBlocks[event.Index] = &toolBlockAcc{
					id:           event.ContentBlock.ID,
					name:         event.ContentBlock.Name,
					initialInput: append(json.RawMessage(nil), event.ContentBlock.Input...),
				}
			}
		case "content_block_delta":
			if event.Delta == nil {
				return nil
			}
			switch event.Delta.Type {
			case "text_delta":
				if event.Delta.Text != "" {
					if content.Len()+len(event.Delta.Text) > 256*1024 {
						return fmt.Errorf("anthropic stream tool content exceeds limit")
					}
					content.WriteString(event.Delta.Text)
					if onDelta != nil {
						if err := onDelta(ToolChatDelta{Content: event.Delta.Text}); err != nil {
							return err
						}
					}
				}
			case "input_json_delta":
				if event.Delta.PartialJSON != "" {
					block, ok := toolBlocks[event.Index]
					if !ok {
						return fmt.Errorf("anthropic input_json_delta for unknown block %d", event.Index)
					}
					if block.partialJSON.Len()+len(event.Delta.PartialJSON) > 64*1024 {
						return fmt.Errorf("anthropic stream tool arguments exceed limit")
					}
					block.partialJSON.WriteString(event.Delta.PartialJSON)
				}
			}
		case "message_delta":
			if event.Delta != nil && event.Delta.StopReason != "" {
				stopReason = event.Delta.StopReason
			}
			if event.Usage != nil {
				if event.Usage.InputTokens > 0 {
					inputTokens = event.Usage.InputTokens
				}
				if event.Usage.OutputTokens > 0 {
					outputTokens = event.Usage.OutputTokens
				}
			}
		case "error":
			if event.Error != nil {
				return newUpstreamError("anthropic stream error %s: %s",
					streamErrorText(event.Error.Type, "unknown"),
					streamErrorText(event.Error.Message, "no message"))
			}
			return newUpstreamError("anthropic stream error")
		}
		return nil
	})
	if err != nil {
		return ToolChatResponse{}, err
	}
	if !sawSSEFrame {
		return ToolChatResponse{}, fmt.Errorf("anthropic tool response was not an event stream")
	}

	result := ToolChatResponse{
		Content:    content.String(),
		StopReason: stopReason,
		Usage: Usage{
			PromptTokens:     inputTokens,
			CompletionTokens: outputTokens,
			TotalTokens:      inputTokens + outputTokens,
		},
	}
	if len(toolBlocks) > 0 {
		indices := make([]int, 0, len(toolBlocks))
		for idx := range toolBlocks {
			indices = append(indices, idx)
		}
		sort.Ints(indices)
		result.ToolCalls = make([]ToolCall, 0, len(indices))
		for _, idx := range indices {
			block := toolBlocks[idx]
			var rawArgs json.RawMessage
			if block.partialJSON.Len() > 0 {
				rawArgs = json.RawMessage(block.partialJSON.String())
			} else if len(bytes.TrimSpace(block.initialInput)) > 0 {
				rawArgs = block.initialInput
			} else {
				rawArgs = json.RawMessage("{}")
			}
			if block.id == "" || block.name == "" || !json.Valid(rawArgs) {
				return ToolChatResponse{}, fmt.Errorf("anthropic returned invalid structured tool call")
			}
			result.ToolCalls = append(result.ToolCalls, ToolCall{
				ID:        block.id,
				Name:      block.name,
				Arguments: rawArgs,
			})
		}
	}
	return result, nil
}
