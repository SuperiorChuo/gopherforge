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
	Model         string                   `json:"model"`
	MaxTokens     int                      `json:"max_tokens"`
	Temperature   *float64                 `json:"temperature,omitempty"`
	TopP          *float64                 `json:"top_p,omitempty"`
	StopSequences []string                 `json:"stop_sequences,omitempty"`
	Thinking      *anthropicThinkingConfig `json:"thinking,omitempty"`
	System        any                      `json:"system,omitempty"`
	Messages      []anthropicToolMessage   `json:"messages"`
	Tools         []anthropicToolSpec      `json:"tools,omitempty"`
	ToolChoice    any                      `json:"tool_choice,omitempty"`
	Stream        bool                     `json:"stream,omitempty"`
}

type anthropicToolMessage struct {
	Role    string                  `json:"role"`
	Content []anthropicContentBlock `json:"content"`
}

type anthropicImageSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type,omitempty"`
	Data      string `json:"data,omitempty"`
	URL       string `json:"url,omitempty"`
}

type anthropicContentBlock struct {
	Type         string                 `json:"type"`
	Text         string                 `json:"text,omitempty"`
	Thinking     string                 `json:"thinking,omitempty"`
	Source       *anthropicImageSource  `json:"source,omitempty"`
	ID           string                 `json:"id,omitempty"`
	Name         string                 `json:"name,omitempty"`
	Input        json.RawMessage        `json:"input,omitempty"`
	ToolUseID    string                 `json:"tool_use_id,omitempty"`
	Content      string                 `json:"content,omitempty"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

type anthropicToolSpec struct {
	Name         string                 `json:"name"`
	Description  string                 `json:"description,omitempty"`
	InputSchema  json.RawMessage        `json:"input_schema"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

type anthropicToolResponse struct {
	Content    []anthropicContentBlock `json:"content"`
	StopReason string                  `json:"stop_reason"`
	Usage      struct {
		InputTokens              int `json:"input_tokens"`
		OutputTokens             int `json:"output_tokens"`
		CacheReadInputTokens     int `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	} `json:"usage"`
}

type anthropicToolStreamEvent struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message *struct {
		Usage struct {
			InputTokens              int `json:"input_tokens"`
			OutputTokens             int `json:"output_tokens"`
			CacheReadInputTokens     int `json:"cache_read_input_tokens"`
			CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
		} `json:"usage"`
	} `json:"message,omitempty"`
	ContentBlock *struct {
		Type     string          `json:"type"`
		Text     string          `json:"text"`
		Thinking string          `json:"thinking"`
		ID       string          `json:"id"`
		Name     string          `json:"name"`
		Input    json.RawMessage `json:"input"`
	} `json:"content_block,omitempty"`
	Delta *struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Thinking    string `json:"thinking"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta,omitempty"`
	Usage *struct {
		InputTokens              int `json:"input_tokens"`
		OutputTokens             int `json:"output_tokens"`
		CacheReadInputTokens     int `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	} `json:"usage,omitempty"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func buildAnthropicImageBlock(raw string) *anthropicContentBlock {
	u := strings.TrimSpace(raw)
	if u == "" {
		return nil
	}
	if strings.HasPrefix(u, "data:") {
		if semi := strings.Index(u, ";base64,"); semi > 5 {
			mediaType := u[5:semi]
			b64Data := u[semi+len(";base64,"):]
			if mediaType != "" && b64Data != "" {
				return &anthropicContentBlock{
					Type: "image",
					Source: &anthropicImageSource{
						Type:      "base64",
						MediaType: mediaType,
						Data:      b64Data,
					},
				}
			}
		}
		return nil
	}
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		return &anthropicContentBlock{
			Type:   "image",
			Source: &anthropicImageSource{Type: "url", URL: u},
		}
	}
	return nil
}

func buildAnthropicUserToolBlocks(msg ToolChatMessage) []anthropicContentBlock {
	blocks := make([]anthropicContentBlock, 0, len(msg.Images)+len(msg.Parts)+1)
	for _, img := range msg.Images {
		if b := buildAnthropicImageBlock(img); b != nil {
			blocks = append(blocks, *b)
		}
	}
	if len(msg.Parts) > 0 {
		for _, rp := range msg.Parts {
			switch rp.Type {
			case ContentPartImageURL:
				if b := buildAnthropicImageBlock(rp.ImageURL); b != nil {
					blocks = append(blocks, *b)
				}
			case ContentPartText, "":
				if rp.Text != "" {
					b := anthropicContentBlock{Type: "text", Text: rp.Text}
					if rp.CacheControl != "" {
						b.CacheControl = &anthropicCacheControl{Type: rp.CacheControl}
					}
					blocks = append(blocks, b)
				}
			}
		}
	} else if msg.Content != "" || len(blocks) == 0 {
		blocks = append(blocks, anthropicContentBlock{Type: "text", Text: msg.Content})
	}
	if msg.CacheControl != "" && len(blocks) > 0 {
		blocks[len(blocks)-1].CacheControl = &anthropicCacheControl{Type: msg.CacheControl}
	}
	return blocks
}

func translateAnthropicToolChoice(raw json.RawMessage, parallel *bool) any {
	disableParallel := parallel != nil && !*parallel
	if len(raw) == 0 || !json.Valid(raw) {
		if disableParallel {
			return map[string]any{"type": "auto", "disable_parallel_tool_use": true}
		}
		return nil
	}
	var strMode string
	if err := json.Unmarshal(raw, &strMode); err == nil {
		var m map[string]any
		switch strings.ToLower(strings.TrimSpace(strMode)) {
		case "auto":
			m = map[string]any{"type": "auto"}
		case "required", "any":
			m = map[string]any{"type": "any"}
		case "none":
			m = map[string]any{"type": "none"}
		default:
			return nil
		}
		if disableParallel && m["type"] != "none" {
			m["disable_parallel_tool_use"] = true
		}
		return m
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil
	}
	if obj["type"] == "function" {
		if fn, ok := obj["function"].(map[string]any); ok {
			if name, ok := fn["name"].(string); ok && strings.TrimSpace(name) != "" {
				m := map[string]any{"type": "tool", "name": strings.TrimSpace(name)}
				if disableParallel {
					m["disable_parallel_tool_use"] = true
				}
				return m
			}
		}
	}
	if disableParallel && obj["type"] != "none" {
		obj["disable_parallel_tool_use"] = true
	}
	return obj
}

func buildAnthropicToolRequest(model string, request ToolChatRequest, opts ChatOptions, stream bool) (anthropicToolRequest, error) {
	maxTokens := anthropicMaxTokens
	if opts.MaxTokens != nil && *opts.MaxTokens > 0 {
		maxTokens = *opts.MaxTokens
	}
	thinking, maxTokens := resolveAnthropicThinking(opts, maxTokens)
	payload := anthropicToolRequest{
		Model:         model,
		MaxTokens:     maxTokens,
		StopSequences: opts.Stop,
		Thinking:      thinking,
		Stream:        stream,
	}
	if thinking == nil {
		payload.Temperature = opts.Temperature
		payload.TopP = opts.TopP
	}
	var systemParts []string
	systemCache := opts.EnablePromptCache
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
			if message.CacheControl != "" {
				systemCache = true
			}
		case RoleUser:
			appendMessage(RoleUser, buildAnthropicUserToolBlocks(message))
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
			if message.CacheControl != "" && len(blocks) > 0 {
				blocks[len(blocks)-1].CacheControl = &anthropicCacheControl{Type: message.CacheControl}
			}
			appendMessage(RoleAssistant, blocks)
		case RoleTool:
			blk := anthropicContentBlock{Type: "tool_result", ToolUseID: message.ToolCallID, Content: message.Content}
			if message.CacheControl != "" {
				blk.CacheControl = &anthropicCacheControl{Type: message.CacheControl}
			}
			appendMessage(RoleUser, []anthropicContentBlock{blk})
		default:
			return anthropicToolRequest{}, fmt.Errorf("anthropic unsupported message role %q", message.Role)
		}
	}
	if len(opts.ResponseFormat) > 0 {
		systemParts = append(systemParts, "Respond strictly with valid JSON matching this schema specification: "+string(opts.ResponseFormat))
	}
	payload.System = buildAnthropicSystemField(systemParts, systemCache)
	for _, tool := range request.Tools {
		if !json.Valid(tool.InputSchema) {
			return anthropicToolRequest{}, fmt.Errorf("anthropic tool %s has invalid input schema", tool.Name)
		}
		payload.Tools = append(payload.Tools, anthropicToolSpec{
			Name:        tool.Name,
			Description: tool.Description,
			InputSchema: tool.InputSchema,
		})
	}
	if len(payload.Tools) > 0 {
		if opts.EnablePromptCache {
			payload.Tools[len(payload.Tools)-1].CacheControl = &anthropicCacheControl{Type: "ephemeral"}
		}
		payload.ToolChoice = translateAnthropicToolChoice(opts.ToolChoice, opts.ParallelToolCalls)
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
	resp, err := p.doRequest(req)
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
	totalPrompt := decoded.Usage.InputTokens + decoded.Usage.CacheReadInputTokens + decoded.Usage.CacheCreationInputTokens
	result := ToolChatResponse{
		StopReason: decoded.StopReason,
		Usage: Usage{
			PromptTokens:     totalPrompt,
			CompletionTokens: decoded.Usage.OutputTokens,
			TotalTokens:      totalPrompt + decoded.Usage.OutputTokens,
			CacheReadTokens:  decoded.Usage.CacheReadInputTokens,
			CacheWriteTokens: decoded.Usage.CacheCreationInputTokens,
		},
	}
	var textParts []string
	var thinkingParts []string
	for _, block := range decoded.Content {
		switch block.Type {
		case "text":
			if block.Text != "" {
				textParts = append(textParts, block.Text)
			}
		case "thinking":
			if block.Thinking != "" {
				thinkingParts = append(thinkingParts, block.Thinking)
			}
		case "tool_use":
			if block.ID == "" || block.Name == "" || !json.Valid(block.Input) {
				return ToolChatResponse{}, fmt.Errorf("anthropic returned invalid structured tool call")
			}
			result.ToolCalls = append(result.ToolCalls, ToolCall{ID: block.ID, Name: block.Name, Arguments: block.Input})
		}
	}
	result.Content = strings.Join(textParts, "")
	result.Reasoning = strings.Join(thinkingParts, "")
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
	resp, err := p.doRequest(req)
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("anthropic tool request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ToolChatResponse{}, apiError("anthropic", resp)
	}

	type toolBlockAcc struct {
		seqIdx       int
		id           string
		name         string
		initialInput json.RawMessage
		partialJSON  strings.Builder
	}
	var content strings.Builder
	var reasoning strings.Builder
	var inputTokens, outputTokens, cacheReadTokens, cacheWriteTokens int
	stopReason := ""
	sawSSEFrame := false
	toolBlocks := make(map[int]*toolBlockAcc)
	nextToolSeq := 0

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
				if event.Message.Usage.CacheReadInputTokens > 0 {
					cacheReadTokens = event.Message.Usage.CacheReadInputTokens
				}
				if event.Message.Usage.CacheCreationInputTokens > 0 {
					cacheWriteTokens = event.Message.Usage.CacheCreationInputTokens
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
			case "thinking":
				if event.ContentBlock.Thinking != "" {
					if reasoning.Len()+len(event.ContentBlock.Thinking) <= 256*1024 {
						reasoning.WriteString(event.ContentBlock.Thinking)
					}
					if onDelta != nil {
						if err := onDelta(ToolChatDelta{Reasoning: event.ContentBlock.Thinking}); err != nil {
							return err
						}
					}
				}
			case "tool_use":
				if event.Index < 0 || event.Index >= 64 {
					return fmt.Errorf("anthropic returned out-of-range tool block index")
				}
				seqIdx := nextToolSeq
				nextToolSeq++
				toolBlocks[event.Index] = &toolBlockAcc{
					seqIdx:       seqIdx,
					id:           event.ContentBlock.ID,
					name:         event.ContentBlock.Name,
					initialInput: append(json.RawMessage(nil), event.ContentBlock.Input...),
				}
				if onDelta != nil && (event.ContentBlock.ID != "" || event.ContentBlock.Name != "") {
					if err := onDelta(ToolChatDelta{
						ToolCall: &ToolCallDelta{
							Index: seqIdx,
							ID:    event.ContentBlock.ID,
							Name:  event.ContentBlock.Name,
						},
					}); err != nil {
						return err
					}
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
			case "thinking_delta":
				if event.Delta.Thinking != "" {
					if reasoning.Len()+len(event.Delta.Thinking) <= 256*1024 {
						reasoning.WriteString(event.Delta.Thinking)
					}
					if onDelta != nil {
						if err := onDelta(ToolChatDelta{Reasoning: event.Delta.Thinking}); err != nil {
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
					if onDelta != nil {
						if err := onDelta(ToolChatDelta{
							ToolCall: &ToolCallDelta{
								Index:     block.seqIdx,
								Arguments: event.Delta.PartialJSON,
							},
						}); err != nil {
							return err
						}
					}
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
				if event.Usage.CacheReadInputTokens > 0 {
					cacheReadTokens = event.Usage.CacheReadInputTokens
				}
				if event.Usage.CacheCreationInputTokens > 0 {
					cacheWriteTokens = event.Usage.CacheCreationInputTokens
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

	totalPrompt := inputTokens + cacheReadTokens + cacheWriteTokens
	result := ToolChatResponse{
		Content:    content.String(),
		Reasoning:  reasoning.String(),
		StopReason: stopReason,
		Usage: Usage{
			PromptTokens:     totalPrompt,
			CompletionTokens: outputTokens,
			TotalTokens:      totalPrompt + outputTokens,
			CacheReadTokens:  cacheReadTokens,
			CacheWriteTokens: cacheWriteTokens,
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
