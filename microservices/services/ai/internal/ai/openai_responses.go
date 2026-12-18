package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// OpenAIResponsesProvider talks to the OpenAI Responses API (/v1/responses),
// supporting streaming text, reasoning summaries, structured function calling,
// and multimodal inputs while reusing OpenAICompatProvider for embeddings and
// image generation.
type OpenAIResponsesProvider struct {
	*OpenAICompatProvider
}

// NewOpenAIResponsesProvider constructs a provider backed by /v1/responses.
func NewOpenAIResponsesProvider(baseURL, apiKey, chatModel, embedModel, imageModel string) *OpenAIResponsesProvider {
	return &OpenAIResponsesProvider{
		OpenAICompatProvider: NewOpenAICompatProvider(baseURL, apiKey, chatModel, embedModel, imageModel),
	}
}

// WithDefaultChatOptions attaches model-level generation defaults.
func (p *OpenAIResponsesProvider) WithDefaultChatOptions(opts ChatOptions) *OpenAIResponsesProvider {
	if p == nil || p.OpenAICompatProvider == nil {
		return p
	}
	p.OpenAICompatProvider.WithDefaultChatOptions(opts)
	return p
}

// Name identifies the provider implementation.
func (p *OpenAIResponsesProvider) Name() string {
	if p != nil && p.azureMode {
		return "azure"
	}
	return "openai_responses"
}

func (p *OpenAIResponsesProvider) responsesEndpointURL() string {
	if !p.azureMode {
		return p.baseURL + "/v1/responses"
	}
	ver := p.apiVersion
	if ver == "" {
		ver = defaultAzureAPIVersion
	}
	return fmt.Sprintf("%s/openai/v1/responses?api-version=%s", p.baseURL, url.QueryEscape(ver))
}

type openAIResponsesRequest struct {
	Model             string                    `json:"model,omitempty"`
	Instructions      string                    `json:"instructions,omitempty"`
	Input             []any                     `json:"input"`
	Tools             []openAIResponsesTool     `json:"tools,omitempty"`
	ToolChoice        json.RawMessage           `json:"tool_choice,omitempty"`
	ParallelToolCalls *bool                     `json:"parallel_tool_calls,omitempty"`
	Temperature       *float64                  `json:"temperature,omitempty"`
	TopP              *float64                  `json:"top_p,omitempty"`
	MaxOutputTokens   *int                      `json:"max_output_tokens,omitempty"`
	Reasoning         *openAIResponsesReasoning `json:"reasoning,omitempty"`
	Text              *openAIResponsesTextCfg   `json:"text,omitempty"`
	Stream            bool                      `json:"stream"`
}

type openAIResponsesReasoning struct {
	Effort string `json:"effort,omitempty"`
}

type openAIResponsesTextCfg struct {
	Format json.RawMessage `json:"format,omitempty"`
}

type openAIResponsesTool struct {
	Type        string          `json:"type"`
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters"`
}

type openAIResponsesUsage struct {
	InputTokens        int `json:"input_tokens"`
	OutputTokens       int `json:"output_tokens"`
	TotalTokens        int `json:"total_tokens"`
	InputTokensDetails *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"input_tokens_details,omitempty"`
	OutputTokensDetails *struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"output_tokens_details,omitempty"`
}

func (u openAIResponsesUsage) toUsage() Usage {
	out := Usage{
		PromptTokens:     u.InputTokens,
		CompletionTokens: u.OutputTokens,
		TotalTokens:      u.TotalTokens,
	}
	if out.TotalTokens == 0 && (out.PromptTokens > 0 || out.CompletionTokens > 0) {
		out.TotalTokens = out.PromptTokens + out.CompletionTokens
	}
	if u.InputTokensDetails != nil && u.InputTokensDetails.CachedTokens > 0 {
		out.CacheReadTokens = u.InputTokensDetails.CachedTokens
	}
	if u.OutputTokensDetails != nil && u.OutputTokensDetails.ReasoningTokens > 0 {
		out.ReasoningTokens = u.OutputTokensDetails.ReasoningTokens
	}
	return out
}

type openAIResponsesOutputItem struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	Role      string `json:"role,omitempty"`
	CallID    string `json:"call_id,omitempty"`
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
	Content   []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content,omitempty"`
	Summary []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"summary,omitempty"`
}

type openAIResponsesObject struct {
	ID                string                      `json:"id"`
	Status            string                      `json:"status"`
	IncompleteDetails *struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details,omitempty"`
	Output []openAIResponsesOutputItem `json:"output"`
	Usage  *openAIResponsesUsage       `json:"usage,omitempty"`
	Error  *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type openAIResponsesStreamEvent struct {
	Type        string                     `json:"type"`
	Delta       string                     `json:"delta"`
	ItemID      string                     `json:"item_id"`
	OutputIndex int                        `json:"output_index"`
	Item        *openAIResponsesOutputItem `json:"item,omitempty"`
	Response    *openAIResponsesObject     `json:"response,omitempty"`
	Error       *struct {
		Type    string `json:"type"`
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func buildResponsesInputParts(text string, images []string, richParts []ContentPart, isAssistant bool) []map[string]any {
	textType := "input_text"
	if isAssistant {
		textType = "output_text"
	}
	parts := make([]map[string]any, 0, len(images)+len(richParts)+1)
	if len(richParts) > 0 {
		for _, part := range richParts {
			switch part.Type {
			case ContentPartImageURL:
				if !isAssistant {
					if u := strings.TrimSpace(part.ImageURL); u != "" {
						parts = append(parts, map[string]any{"type": "input_image", "image_url": u})
					}
				}
			case ContentPartText, "":
				if part.Text != "" {
					parts = append(parts, map[string]any{"type": textType, "text": part.Text})
				}
			}
		}
	} else if text != "" {
		parts = append(parts, map[string]any{"type": textType, "text": text})
	}
	if !isAssistant {
		for _, img := range images {
			if u := strings.TrimSpace(img); u != "" {
				parts = append(parts, map[string]any{"type": "input_image", "image_url": u})
			}
		}
	}
	return parts
}

func convertResponseFormatToResponsesText(raw json.RawMessage) *openAIResponsesTextCfg {
	if len(raw) == 0 || !json.Valid(raw) {
		return nil
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil
	}
	typ, _ := parsed["type"].(string)
	if typ == "json_schema" {
		if inner, ok := parsed["json_schema"].(map[string]any); ok {
			flat := map[string]any{"type": "json_schema"}
			for k, v := range inner {
				flat[k] = v
			}
			if encoded, err := json.Marshal(flat); err == nil {
				return &openAIResponsesTextCfg{Format: encoded}
			}
		}
	}
	return &openAIResponsesTextCfg{Format: raw}
}

func buildOpenAIResponsesRequest(model string, request ToolChatRequest, opts ChatOptions, stream bool) (openAIResponsesRequest, error) {
	payload := openAIResponsesRequest{
		Model:  model,
		Stream: stream,
		Input:  make([]any, 0, len(request.Messages)),
		Text:   convertResponseFormatToResponsesText(opts.ResponseFormat),
	}
	if !isStrictOSeriesModel(model) {
		payload.Temperature = opts.Temperature
		payload.TopP = opts.TopP
	}
	if opts.MaxTokens != nil && *opts.MaxTokens > 0 {
		payload.MaxOutputTokens = opts.MaxTokens
	}
	if opts.ReasoningEffort != "" {
		payload.Reasoning = &openAIResponsesReasoning{Effort: opts.ReasoningEffort}
	}

	var instructions []string
	for _, msg := range request.Messages {
		switch msg.Role {
		case RoleSystem:
			if strings.TrimSpace(msg.Content) != "" {
				instructions = append(instructions, msg.Content)
			}
		case RoleUser:
			parts := buildResponsesInputParts(msg.Content, msg.Images, msg.Parts, false)
			if len(parts) == 0 {
				parts = []map[string]any{{"type": "input_text", "text": msg.Content}}
			}
			payload.Input = append(payload.Input, map[string]any{
				"type":    "message",
				"role":    "user",
				"content": parts,
			})
		case RoleAssistant:
			parts := buildResponsesInputParts(msg.Content, nil, msg.Parts, true)
			if len(parts) > 0 {
				payload.Input = append(payload.Input, map[string]any{
					"type":    "message",
					"role":    "assistant",
					"content": parts,
				})
			}
			for _, call := range msg.ToolCalls {
				args := string(call.Arguments)
				if strings.TrimSpace(args) == "" {
					args = "{}"
				}
				payload.Input = append(payload.Input, map[string]any{
					"type":      "function_call",
					"call_id":   call.ID,
					"name":      call.Name,
					"arguments": args,
				})
			}
		case RoleTool:
			payload.Input = append(payload.Input, map[string]any{
				"type":    "function_call_output",
				"call_id": msg.ToolCallID,
				"output":  msg.Content,
			})
		}
	}
	if len(instructions) > 0 {
		payload.Instructions = strings.Join(instructions, "\n\n")
	}

	for _, tool := range request.Tools {
		if !json.Valid(tool.InputSchema) {
			return openAIResponsesRequest{}, fmt.Errorf("openai responses tool %s has invalid input schema", tool.Name)
		}
		payload.Tools = append(payload.Tools, openAIResponsesTool{
			Type:        "function",
			Name:        tool.Name,
			Description: tool.Description,
			Parameters:  tool.InputSchema,
		})
	}
	if len(payload.Tools) > 0 {
		if len(opts.ToolChoice) > 0 && json.Valid(opts.ToolChoice) {
			payload.ToolChoice = opts.ToolChoice
		}
		payload.ParallelToolCalls = opts.ParallelToolCalls
	}
	return payload, nil
}

func mapResponsesFinishReason(resp *openAIResponsesObject, hasTools bool) string {
	if resp == nil {
		if hasTools {
			return "tool_calls"
		}
		return "stop"
	}
	switch resp.Status {
	case "incomplete":
		if resp.IncompleteDetails != nil && resp.IncompleteDetails.Reason == "content_filter" {
			return "content_filter"
		}
		return "length"
	default:
		if hasTools {
			return "tool_calls"
		}
		return "stop"
	}
}

// Chat streams text and reasoning deltas through /v1/responses.
func (p *OpenAIResponsesProvider) Chat(ctx context.Context, msgs []ChatMessage, onDelta func(ChatDelta) error) error {
	toolMsgs := make([]ToolChatMessage, 0, len(msgs))
	for _, m := range msgs {
		toolMsgs = append(toolMsgs, ToolChatMessage{
			Role:         m.Role,
			Content:      m.Content,
			Images:       m.Images,
			Parts:        m.Parts,
			Reasoning:    m.Reasoning,
			CacheControl: m.CacheControl,
		})
	}
	res, err := p.StreamTools(ctx, ToolChatRequest{Messages: toolMsgs}, func(d ToolChatDelta) error {
		if d.Reasoning != "" {
			if err := onDelta(ChatDelta{Reasoning: d.Reasoning}); err != nil {
				return err
			}
		}
		if d.Content != "" {
			if err := onDelta(ChatDelta{Content: d.Content}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	var usage *Usage
	if res.Usage.TotalTokens > 0 || res.Usage.PromptTokens > 0 || res.Usage.CompletionTokens > 0 {
		u := res.Usage
		usage = &u
	}
	return onDelta(ChatDelta{Done: true, FinishReason: res.StopReason, Usage: usage})
}

// CompleteTools executes a non-streaming /v1/responses call.
func (p *OpenAIResponsesProvider) CompleteTools(ctx context.Context, request ToolChatRequest) (ToolChatResponse, error) {
	opts := MergeChatOptions(p.defaultOpts, MergeChatOptions(ChatOptionsFromContext(ctx), request.Options))
	payload, err := buildOpenAIResponsesRequest(p.chatModel, request, opts, false)
	if err != nil {
		return ToolChatResponse{}, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("%s request encode: %w", p.Name(), err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.responsesEndpointURL(), bytes.NewReader(body))
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("%s request build: %w", p.Name(), err)
	}
	req.Header.Set("Content-Type", "application/json")
	p.setAuthHeaders(req)

	resp, err := p.doRequest(req)
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("%s request: %w", p.Name(), err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ToolChatResponse{}, apiError(p.Name(), resp)
	}

	var decoded openAIResponsesObject
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4*1024*1024)).Decode(&decoded); err != nil {
		return ToolChatResponse{}, fmt.Errorf("%s response decode: %w", p.Name(), err)
	}
	if decoded.Error != nil && decoded.Error.Message != "" {
		return ToolChatResponse{}, newUpstreamError("openai responses error %s: %s",
			streamErrorText(decoded.Error.Code, "unknown"),
			streamErrorText(decoded.Error.Message, "no message"))
	}

	var textParts []string
	var reasoningParts []string
	var toolCalls []ToolCall
	for _, item := range decoded.Output {
		switch item.Type {
		case "message":
			for _, part := range item.Content {
				if part.Text != "" {
					textParts = append(textParts, part.Text)
				}
			}
		case "reasoning":
			for _, s := range item.Summary {
				if s.Text != "" {
					reasoningParts = append(reasoningParts, s.Text)
				}
			}
		case "function_call":
			callID := strings.TrimSpace(item.CallID)
			if callID == "" {
				callID = strings.TrimSpace(item.ID)
			}
			rawArgs := strings.TrimSpace(item.Arguments)
			if rawArgs == "" {
				rawArgs = "{}"
			}
			args := json.RawMessage(rawArgs)
			if callID == "" || strings.TrimSpace(item.Name) == "" || !json.Valid(args) {
				return ToolChatResponse{}, fmt.Errorf("openai responses returned invalid structured tool call")
			}
			toolCalls = append(toolCalls, ToolCall{
				ID:        callID,
				Name:      item.Name,
				Arguments: args,
			})
		}
	}

	var usage Usage
	if decoded.Usage != nil {
		usage = decoded.Usage.toUsage()
	}
	return ToolChatResponse{
		Content:    strings.Join(textParts, ""),
		Reasoning:  strings.Join(reasoningParts, ""),
		ToolCalls:  toolCalls,
		Usage:      usage,
		StopReason: mapResponsesFinishReason(&decoded, len(toolCalls) > 0),
	}, nil
}

// StreamTools executes a streaming /v1/responses call, emitting text, reasoning,
// and incremental tool-call deltas via onDelta.
func (p *OpenAIResponsesProvider) StreamTools(
	ctx context.Context,
	request ToolChatRequest,
	onDelta func(ToolChatDelta) error,
) (ToolChatResponse, error) {
	opts := MergeChatOptions(p.defaultOpts, MergeChatOptions(ChatOptionsFromContext(ctx), request.Options))
	payload, err := buildOpenAIResponsesRequest(p.chatModel, request, opts, true)
	if err != nil {
		return ToolChatResponse{}, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("%s request encode: %w", p.Name(), err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.responsesEndpointURL(), bytes.NewReader(body))
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("%s request build: %w", p.Name(), err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	p.setAuthHeaders(req)

	resp, err := p.doRequest(req)
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("%s request: %w", p.Name(), err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ToolChatResponse{}, apiError(p.Name(), resp)
	}

	type fcAcc struct {
		seqIdx int
		callID string
		itemID string
		name   string
		args   strings.Builder
	}
	var content strings.Builder
	var reasoning strings.Builder
	var usage Usage
	var completedResp *openAIResponsesObject
	sawSSEFrame := false
	fcByOutputIdx := make(map[int]*fcAcc)
	fcByItemID := make(map[string]*fcAcc)
	nextToolSeq := 0

	getOrCreateFC := func(outputIdx int, itemID string) *fcAcc {
		if itemID != "" {
			if existing, ok := fcByItemID[itemID]; ok {
				return existing
			}
		}
		if existing, ok := fcByOutputIdx[outputIdx]; ok {
			if itemID != "" && existing.itemID == "" {
				existing.itemID = itemID
				fcByItemID[itemID] = existing
			}
			return existing
		}
		acc := &fcAcc{seqIdx: nextToolSeq, itemID: itemID}
		nextToolSeq++
		fcByOutputIdx[outputIdx] = acc
		if itemID != "" {
			fcByItemID[itemID] = acc
		}
		return acc
	}

	err = readSSE(resp.Body, func(ev sseEvent) error {
		if ev.data == "" || ev.data == "[DONE]" {
			return nil
		}
		sawSSEFrame = true
		var event openAIResponsesStreamEvent
		if err := json.Unmarshal([]byte(ev.data), &event); err != nil {
			return fmt.Errorf("openai responses stream decode: %w", err)
		}
		evType := event.Type
		if evType == "" {
			evType = ev.event
		}
		switch evType {
		case "response.output_text.delta":
			if event.Delta != "" {
				if content.Len()+len(event.Delta) > 256*1024 {
					return fmt.Errorf("openai responses stream content exceeds limit")
				}
				content.WriteString(event.Delta)
				if onDelta != nil {
					if err := onDelta(ToolChatDelta{Content: event.Delta}); err != nil {
						return err
					}
				}
			}
		case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
			if event.Delta != "" {
				if reasoning.Len()+len(event.Delta) <= 256*1024 {
					reasoning.WriteString(event.Delta)
				}
				if onDelta != nil {
					if err := onDelta(ToolChatDelta{Reasoning: event.Delta}); err != nil {
						return err
					}
				}
			}
		case "response.output_item.added":
			if event.Item != nil && event.Item.Type == "function_call" {
				acc := getOrCreateFC(event.OutputIndex, event.Item.ID)
				callID := strings.TrimSpace(event.Item.CallID)
				if callID == "" {
					callID = strings.TrimSpace(event.Item.ID)
				}
				if callID != "" {
					acc.callID = callID
				}
				if event.Item.Name != "" {
					acc.name = event.Item.Name
				}
				if onDelta != nil && (acc.callID != "" || acc.name != "") {
					if err := onDelta(ToolChatDelta{
						ToolCall: &ToolCallDelta{
							Index: acc.seqIdx,
							ID:    acc.callID,
							Name:  acc.name,
						},
					}); err != nil {
						return err
					}
				}
			}
		case "response.function_call_arguments.delta":
			if event.Delta != "" {
				acc := getOrCreateFC(event.OutputIndex, event.ItemID)
				if acc.args.Len()+len(event.Delta) > 64*1024 {
					return fmt.Errorf("openai responses stream tool arguments exceed limit")
				}
				acc.args.WriteString(event.Delta)
				if onDelta != nil {
					if err := onDelta(ToolChatDelta{
						ToolCall: &ToolCallDelta{
							Index:     acc.seqIdx,
							Arguments: event.Delta,
						},
					}); err != nil {
						return err
					}
				}
			}
		case "response.output_item.done":
			if event.Item != nil && event.Item.Type == "function_call" {
				acc := getOrCreateFC(event.OutputIndex, event.Item.ID)
				callID := strings.TrimSpace(event.Item.CallID)
				if callID == "" {
					callID = strings.TrimSpace(event.Item.ID)
				}
				if callID != "" {
					acc.callID = callID
				}
				if event.Item.Name != "" {
					acc.name = event.Item.Name
				}
				if acc.args.Len() == 0 && event.Item.Arguments != "" {
					acc.args.WriteString(event.Item.Arguments)
				}
			}
		case "response.completed", "response.incomplete":
			if event.Response != nil {
				completedResp = event.Response
				if event.Response.Usage != nil {
					usage = event.Response.Usage.toUsage()
				}
			}
		case "response.failed":
			if event.Response != nil && event.Response.Error != nil {
				return newUpstreamError("openai responses failed %s: %s",
					streamErrorText(event.Response.Error.Code, "failed"),
					streamErrorText(event.Response.Error.Message, "no message"))
			}
			return newUpstreamError("openai responses stream failed")
		case "error":
			if event.Error != nil {
				code := event.Error.Code
				if code == "" {
					code = event.Error.Type
				}
				return newUpstreamError("openai responses stream error %s: %s",
					streamErrorText(code, "unknown"),
					streamErrorText(event.Error.Message, "no message"))
			}
			return newUpstreamError("openai responses stream error")
		}
		return nil
	})
	if err != nil {
		return ToolChatResponse{}, err
	}
	if !sawSSEFrame {
		return ToolChatResponse{}, fmt.Errorf("openai responses stream was not an event stream")
	}

	var toolCalls []ToolCall
	if len(fcByOutputIdx) > 0 {
		accs := make([]*fcAcc, 0, len(fcByOutputIdx))
		for _, acc := range fcByOutputIdx {
			accs = append(accs, acc)
		}
		sort.Slice(accs, func(i, j int) bool { return accs[i].seqIdx < accs[j].seqIdx })
		for _, acc := range accs {
			rawArgs := strings.TrimSpace(acc.args.String())
			if rawArgs == "" {
				rawArgs = "{}"
			}
			args := json.RawMessage(rawArgs)
			if acc.callID == "" || acc.name == "" || !json.Valid(args) {
				return ToolChatResponse{}, fmt.Errorf("openai responses returned invalid structured tool call")
			}
			toolCalls = append(toolCalls, ToolCall{
				ID:        acc.callID,
				Name:      acc.name,
				Arguments: args,
			})
		}
	}

	finishReason := mapResponsesFinishReason(completedResp, len(toolCalls) > 0)
	if content.Len() == 0 && len(toolCalls) == 0 && finishReason == "content_filter" {
		return ToolChatResponse{}, fmt.Errorf("openai responses was blocked by content filter")
	}
	return ToolChatResponse{
		Content:    content.String(),
		Reasoning:  reasoning.String(),
		ToolCalls:  toolCalls,
		Usage:      usage,
		StopReason: finishReason,
	}, nil
}
