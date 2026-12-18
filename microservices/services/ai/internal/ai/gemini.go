package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/webhookx"
)

const (
	defaultGeminiBaseURL    = "https://generativelanguage.googleapis.com"
	defaultGeminiEmbedModel = "text-embedding-004"
)

// ErrGeminiImageUnsupported reports that the standard Gemini generateContent
// provider does not expose an OpenAI-compatible image generation endpoint.
var ErrGeminiImageUnsupported = errors.New(
	"gemini provider does not support /images/generations; configure an image provider")

// GeminiProvider talks natively to the Google Gemini Generative Language API
// (/v1beta/models/{model}:streamGenerateContent?alt=sse, :generateContent,
// and :batchEmbedContents) using x-goog-api-key header auth and SSRF checks.
type GeminiProvider struct {
	baseURL     string
	apiKey      string
	chatModel   string
	embedModel  string
	defaultOpts ChatOptions
	policy      webhookx.Policy
	httpClient  *http.Client
}

// NewGeminiProvider builds a native Gemini API provider.
func NewGeminiProvider(baseURL, apiKey, chatModel, embedModel string) *GeminiProvider {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	baseURL = strings.TrimSuffix(baseURL, "/v1beta")
	baseURL = strings.TrimSuffix(baseURL, "/v1")
	if baseURL == "" {
		baseURL = defaultGeminiBaseURL
	}
	embedModel = strings.TrimSpace(embedModel)
	if embedModel == "" {
		embedModel = defaultGeminiEmbedModel
	}
	policy := OutboundPolicy()
	return &GeminiProvider{
		baseURL:    baseURL,
		apiKey:     apiKey,
		chatModel:  strings.TrimSpace(chatModel),
		embedModel: embedModel,
		policy:     policy,
		httpClient: newOutboundHTTPClientWithPolicy(policy, 5*time.Minute),
	}
}

// WithDefaultChatOptions attaches model-level generation defaults.
func (p *GeminiProvider) WithDefaultChatOptions(opts ChatOptions) *GeminiProvider {
	if p == nil {
		return nil
	}
	p.defaultOpts = MergeChatOptions(p.defaultOpts, opts)
	return p
}

// Name identifies the provider implementation.
func (p *GeminiProvider) Name() string { return "gemini" }

func (p *GeminiProvider) doRequest(req *http.Request) (*http.Response, error) {
	if _, err := webhookx.ValidateEndpoint(req.Context(), req.URL.String(), p.policy); err != nil {
		return nil, err
	}
	client := p.httpClient
	if client == nil {
		client = newOutboundHTTPClientWithPolicy(p.policy, 5*time.Minute)
	}
	return client.Do(req)
}

func geminiModelResource(model string) string {
	m := strings.TrimSpace(model)
	m = strings.TrimPrefix(m, "/")
	if strings.HasPrefix(m, "models/") {
		return m
	}
	return "models/" + m
}

type geminiPart struct {
	Text             string                  `json:"text,omitempty"`
	Thought          bool                    `json:"thought,omitempty"`
	InlineData       *geminiInlineData       `json:"inlineData,omitempty"`
	FileData         *geminiFileData         `json:"fileData,omitempty"`
	FunctionCall     *geminiFunctionCall     `json:"functionCall,omitempty"`
	FunctionResponse *geminiFunctionResponse `json:"functionResponse,omitempty"`
}

type geminiInlineData struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

type geminiFileData struct {
	MimeType string `json:"mimeType,omitempty"`
	FileURI  string `json:"fileUri"`
}

type geminiFunctionCall struct {
	ID   string          `json:"id,omitempty"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args,omitempty"`
}

type geminiFunctionResponse struct {
	ID       string         `json:"id,omitempty"`
	Name     string         `json:"name"`
	Response map[string]any `json:"response"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiToolSpec struct {
	FunctionDeclarations []geminiFunctionDecl `json:"functionDeclarations"`
}

type geminiFunctionDecl struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type geminiToolConfig struct {
	FunctionCallingConfig *struct {
		Mode                 string   `json:"mode,omitempty"`
		AllowedFunctionNames []string `json:"allowedFunctionNames,omitempty"`
	} `json:"functionCallingConfig,omitempty"`
}

type geminiThinkingConfig struct {
	ThinkingBudget  int  `json:"thinkingBudget,omitempty"`
	IncludeThoughts bool `json:"includeThoughts,omitempty"`
}

type geminiGenerationConfig struct {
	Temperature      *float64              `json:"temperature,omitempty"`
	TopP             *float64              `json:"topP,omitempty"`
	MaxOutputTokens  *int                  `json:"maxOutputTokens,omitempty"`
	StopSequences    []string              `json:"stopSequences,omitempty"`
	ResponseMimeType string                `json:"responseMimeType,omitempty"`
	ResponseSchema   json.RawMessage       `json:"responseSchema,omitempty"`
	ThinkingConfig   *geminiThinkingConfig `json:"thinkingConfig,omitempty"`
}

type geminiGenerateRequest struct {
	SystemInstruction *geminiContent          `json:"systemInstruction,omitempty"`
	Contents          []geminiContent         `json:"contents"`
	Tools             []geminiToolSpec        `json:"tools,omitempty"`
	ToolConfig        *geminiToolConfig       `json:"toolConfig,omitempty"`
	GenerationConfig  *geminiGenerationConfig `json:"generationConfig,omitempty"`
}

type geminiUsageMetadata struct {
	PromptTokenCount        int `json:"promptTokenCount"`
	CandidatesTokenCount    int `json:"candidatesTokenCount"`
	TotalTokenCount         int `json:"totalTokenCount"`
	CachedContentTokenCount int `json:"cachedContentTokenCount"`
	ThoughtsTokenCount      int `json:"thoughtsTokenCount"`
}

func (u geminiUsageMetadata) toUsage() Usage {
	completion := u.CandidatesTokenCount + u.ThoughtsTokenCount
	total := u.TotalTokenCount
	if total == 0 {
		total = u.PromptTokenCount + completion
	}
	return Usage{
		PromptTokens:     u.PromptTokenCount,
		CompletionTokens: completion,
		TotalTokens:      total,
		CacheReadTokens:  u.CachedContentTokenCount,
		ReasoningTokens:  u.ThoughtsTokenCount,
	}
}

type geminiGenerateResponse struct {
	Candidates []struct {
		Content      *geminiContent `json:"content,omitempty"`
		FinishReason string         `json:"finishReason,omitempty"`
	} `json:"candidates,omitempty"`
	UsageMetadata *geminiUsageMetadata `json:"usageMetadata,omitempty"`
	Error         *struct {
		Code    int    `json:"code"`
		Status  string `json:"status"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func imageURLToGeminiPart(raw string) *geminiPart {
	u := strings.TrimSpace(raw)
	if u == "" {
		return nil
	}
	if strings.HasPrefix(u, "data:") {
		if semi := strings.Index(u, ";base64,"); semi > 5 {
			mimeType := u[5:semi]
			b64 := u[semi+len(";base64,"):]
			if mimeType != "" && b64 != "" {
				return &geminiPart{
					InlineData: &geminiInlineData{MimeType: mimeType, Data: b64},
				}
			}
		}
		return nil
	}
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		mimeType := "image/jpeg"
		lower := strings.ToLower(u)
		switch {
		case strings.Contains(lower, ".png"):
			mimeType = "image/png"
		case strings.Contains(lower, ".webp"):
			mimeType = "image/webp"
		case strings.Contains(lower, ".gif"):
			mimeType = "image/gif"
		}
		return &geminiPart{
			FileData: &geminiFileData{MimeType: mimeType, FileURI: u},
		}
	}
	return nil
}

func buildGeminiUserParts(text string, images []string, richParts []ContentPart) []geminiPart {
	parts := make([]geminiPart, 0, len(images)+len(richParts)+1)
	if len(richParts) > 0 {
		for _, rp := range richParts {
			switch rp.Type {
			case ContentPartImageURL:
				if gp := imageURLToGeminiPart(rp.ImageURL); gp != nil {
					parts = append(parts, *gp)
				}
			case ContentPartText, "":
				if rp.Text != "" {
					parts = append(parts, geminiPart{Text: rp.Text})
				}
			}
		}
	} else if text != "" {
		parts = append(parts, geminiPart{Text: text})
	}
	for _, img := range images {
		if gp := imageURLToGeminiPart(img); gp != nil {
			parts = append(parts, *gp)
		}
	}
	if len(parts) == 0 {
		parts = append(parts, geminiPart{Text: text})
	}
	return parts
}

func sanitizeGeminiSchema(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || !json.Valid(raw) {
		return nil
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return raw
	}
	stripUnsupportedGeminiSchemaFields(obj)
	cleaned, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return cleaned
}

func stripUnsupportedGeminiSchemaFields(node map[string]any) {
	delete(node, "$schema")
	delete(node, "additionalProperties")
	if props, ok := node["properties"].(map[string]any); ok {
		for _, v := range props {
			if child, ok := v.(map[string]any); ok {
				stripUnsupportedGeminiSchemaFields(child)
			}
		}
	}
	if items, ok := node["items"].(map[string]any); ok {
		stripUnsupportedGeminiSchemaFields(items)
	}
}

func translateGeminiToolChoice(raw json.RawMessage) *geminiToolConfig {
	if len(raw) == 0 || !json.Valid(raw) {
		return nil
	}
	var mode string
	if err := json.Unmarshal(raw, &mode); err == nil {
		switch strings.ToLower(strings.TrimSpace(mode)) {
		case "auto":
			return &geminiToolConfig{FunctionCallingConfig: &struct {
				Mode                 string   `json:"mode,omitempty"`
				AllowedFunctionNames []string `json:"allowedFunctionNames,omitempty"`
			}{Mode: "AUTO"}}
		case "required", "any":
			return &geminiToolConfig{FunctionCallingConfig: &struct {
				Mode                 string   `json:"mode,omitempty"`
				AllowedFunctionNames []string `json:"allowedFunctionNames,omitempty"`
			}{Mode: "ANY"}}
		case "none":
			return &geminiToolConfig{FunctionCallingConfig: &struct {
				Mode                 string   `json:"mode,omitempty"`
				AllowedFunctionNames []string `json:"allowedFunctionNames,omitempty"`
			}{Mode: "NONE"}}
		}
		return nil
	}
	var obj struct {
		Type     string `json:"type"`
		Name     string `json:"name"`
		Function *struct {
			Name string `json:"name"`
		} `json:"function"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		fnName := strings.TrimSpace(obj.Name)
		if fnName == "" && obj.Function != nil {
			fnName = strings.TrimSpace(obj.Function.Name)
		}
		if fnName != "" {
			return &geminiToolConfig{FunctionCallingConfig: &struct {
				Mode                 string   `json:"mode,omitempty"`
				AllowedFunctionNames []string `json:"allowedFunctionNames,omitempty"`
			}{Mode: "ANY", AllowedFunctionNames: []string{fnName}}}
		}
	}
	return nil
}

func buildGeminiRequest(request ToolChatRequest, opts ChatOptions) (geminiGenerateRequest, error) {
	payload := geminiGenerateRequest{}
	var systemParts []string
	callNameByID := make(map[string]string)

	appendContent := func(role string, parts []geminiPart) {
		if len(parts) == 0 {
			return
		}
		last := len(payload.Contents) - 1
		if last >= 0 && payload.Contents[last].Role == role {
			payload.Contents[last].Parts = append(payload.Contents[last].Parts, parts...)
			return
		}
		payload.Contents = append(payload.Contents, geminiContent{Role: role, Parts: parts})
	}

	for _, msg := range request.Messages {
		switch msg.Role {
		case RoleSystem:
			if strings.TrimSpace(msg.Content) != "" {
				systemParts = append(systemParts, msg.Content)
			}
		case RoleUser:
			appendContent("user", buildGeminiUserParts(msg.Content, msg.Images, msg.Parts))
		case RoleAssistant:
			parts := make([]geminiPart, 0, 1+len(msg.ToolCalls))
			if msg.Content != "" {
				parts = append(parts, geminiPart{Text: msg.Content})
			}
			for _, tc := range msg.ToolCalls {
				if tc.ID != "" && tc.Name != "" {
					callNameByID[tc.ID] = tc.Name
				}
				args := tc.Arguments
				if len(bytes.TrimSpace(args)) == 0 {
					args = json.RawMessage("{}")
				}
				if !json.Valid(args) {
					return geminiGenerateRequest{}, fmt.Errorf("gemini tool call %s has invalid arguments", tc.Name)
				}
				parts = append(parts, geminiPart{
					FunctionCall: &geminiFunctionCall{
						ID:   tc.ID,
						Name: tc.Name,
						Args: args,
					},
				})
			}
			appendContent("model", parts)
		case RoleTool:
			fnName := callNameByID[msg.ToolCallID]
			if fnName == "" {
				fnName = msg.ToolCallID
			}
			var parsed map[string]any
			if err := json.Unmarshal([]byte(msg.Content), &parsed); err != nil || parsed == nil {
				parsed = map[string]any{"result": msg.Content}
			}
			appendContent("user", []geminiPart{{
				FunctionResponse: &geminiFunctionResponse{
					ID:       msg.ToolCallID,
					Name:     fnName,
					Response: parsed,
				},
			}})
		default:
			return geminiGenerateRequest{}, fmt.Errorf("gemini unsupported message role %q", msg.Role)
		}
	}

	if len(systemParts) > 0 {
		payload.SystemInstruction = &geminiContent{
			Parts: []geminiPart{{Text: strings.Join(systemParts, "\n\n")}},
		}
	}

	if len(request.Tools) > 0 {
		decls := make([]geminiFunctionDecl, 0, len(request.Tools))
		for _, tool := range request.Tools {
			if !json.Valid(tool.InputSchema) {
				return geminiGenerateRequest{}, fmt.Errorf("gemini tool %s has invalid input schema", tool.Name)
			}
			decls = append(decls, geminiFunctionDecl{
				Name:        tool.Name,
				Description: tool.Description,
				Parameters:  sanitizeGeminiSchema(tool.InputSchema),
			})
		}
		payload.Tools = []geminiToolSpec{{FunctionDeclarations: decls}}
		payload.ToolConfig = translateGeminiToolChoice(opts.ToolChoice)
	}

	genCfg := &geminiGenerationConfig{
		Temperature:     opts.Temperature,
		TopP:            opts.TopP,
		MaxOutputTokens: opts.MaxTokens,
		StopSequences:   opts.Stop,
	}
	hasGenCfg := opts.Temperature != nil || opts.TopP != nil || (opts.MaxTokens != nil && *opts.MaxTokens > 0) || len(opts.Stop) > 0
	if len(opts.ResponseFormat) > 0 && json.Valid(opts.ResponseFormat) {
		var rf map[string]any
		if err := json.Unmarshal(opts.ResponseFormat, &rf); err == nil {
			switch rf["type"] {
			case "json_object":
				genCfg.ResponseMimeType = "application/json"
				hasGenCfg = true
			case "json_schema":
				genCfg.ResponseMimeType = "application/json"
				if js, ok := rf["json_schema"].(map[string]any); ok {
					if schema, ok := js["schema"]; ok {
						if encoded, err := json.Marshal(schema); err == nil {
							genCfg.ResponseSchema = sanitizeGeminiSchema(encoded)
						}
					}
				}
				hasGenCfg = true
			}
		}
	}
	if opts.ThinkingBudget != nil && *opts.ThinkingBudget > 0 {
		genCfg.ThinkingConfig = &geminiThinkingConfig{
			ThinkingBudget:  *opts.ThinkingBudget,
			IncludeThoughts: true,
		}
		hasGenCfg = true
	} else if opts.ReasoningEffort != "" {
		budget := 8192
		switch opts.ReasoningEffort {
		case "low":
			budget = 2048
		case "high":
			budget = 16384
		}
		genCfg.ThinkingConfig = &geminiThinkingConfig{
			ThinkingBudget:  budget,
			IncludeThoughts: true,
		}
		hasGenCfg = true
	}
	if hasGenCfg {
		payload.GenerationConfig = genCfg
	}
	return payload, nil
}

func mapGeminiFinishReason(raw string, hasTools bool) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "MAX_TOKENS":
		return "length"
	case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII":
		return "content_filter"
	default:
		if hasTools {
			return "tool_calls"
		}
		return "stop"
	}
}

// Chat streams a completion via Gemini :streamGenerateContent?alt=sse.
func (p *GeminiProvider) Chat(ctx context.Context, msgs []ChatMessage, onDelta func(ChatDelta) error) error {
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

// CompleteTools calls Gemini :generateContent synchronously.
func (p *GeminiProvider) CompleteTools(ctx context.Context, request ToolChatRequest) (ToolChatResponse, error) {
	opts := MergeChatOptions(p.defaultOpts, MergeChatOptions(ChatOptionsFromContext(ctx), request.Options))
	payload, err := buildGeminiRequest(request, opts)
	if err != nil {
		return ToolChatResponse{}, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("gemini request encode: %w", err)
	}
	endpoint := fmt.Sprintf("%s/v1beta/%s:generateContent", p.baseURL, geminiModelResource(p.chatModel))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("gemini request build: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", p.apiKey)

	resp, err := p.doRequest(req)
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("gemini request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ToolChatResponse{}, apiError("gemini", resp)
	}

	var decoded geminiGenerateResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4*1024*1024)).Decode(&decoded); err != nil {
		return ToolChatResponse{}, fmt.Errorf("gemini response decode: %w", err)
	}
	if decoded.Error != nil && decoded.Error.Message != "" {
		return ToolChatResponse{}, newUpstreamError("gemini api error %s: %s",
			streamErrorText(decoded.Error.Status, "unknown"),
			streamErrorText(decoded.Error.Message, "no message"))
	}

	var textParts []string
	var reasoningParts []string
	var toolCalls []ToolCall
	rawFinish := ""
	if len(decoded.Candidates) > 0 {
		cand := decoded.Candidates[0]
		rawFinish = cand.FinishReason
		if cand.Content != nil {
			for _, part := range cand.Content.Parts {
				if part.Thought && part.Text != "" {
					reasoningParts = append(reasoningParts, part.Text)
				} else if part.Text != "" {
					textParts = append(textParts, part.Text)
				}
				if part.FunctionCall != nil {
					callID := strings.TrimSpace(part.FunctionCall.ID)
					if callID == "" {
						callID = fmt.Sprintf("call_gemini_%d", len(toolCalls))
					}
					args := part.FunctionCall.Args
					if len(bytes.TrimSpace(args)) == 0 {
						args = json.RawMessage("{}")
					}
					if part.FunctionCall.Name == "" || !json.Valid(args) {
						return ToolChatResponse{}, fmt.Errorf("gemini returned invalid structured tool call")
					}
					toolCalls = append(toolCalls, ToolCall{
						ID:        callID,
						Name:      part.FunctionCall.Name,
						Arguments: args,
					})
				}
			}
		}
	}
	var usage Usage
	if decoded.UsageMetadata != nil {
		usage = decoded.UsageMetadata.toUsage()
	}
	return ToolChatResponse{
		Content:    strings.Join(textParts, ""),
		Reasoning:  strings.Join(reasoningParts, ""),
		ToolCalls:  toolCalls,
		Usage:      usage,
		StopReason: mapGeminiFinishReason(rawFinish, len(toolCalls) > 0),
	}, nil
}

// StreamTools calls Gemini :streamGenerateContent?alt=sse.
func (p *GeminiProvider) StreamTools(
	ctx context.Context,
	request ToolChatRequest,
	onDelta func(ToolChatDelta) error,
) (ToolChatResponse, error) {
	opts := MergeChatOptions(p.defaultOpts, MergeChatOptions(ChatOptionsFromContext(ctx), request.Options))
	payload, err := buildGeminiRequest(request, opts)
	if err != nil {
		return ToolChatResponse{}, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("gemini stream request encode: %w", err)
	}
	endpoint := fmt.Sprintf("%s/v1beta/%s:streamGenerateContent?alt=sse", p.baseURL, geminiModelResource(p.chatModel))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("gemini stream request build: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("x-goog-api-key", p.apiKey)

	resp, err := p.doRequest(req)
	if err != nil {
		return ToolChatResponse{}, fmt.Errorf("gemini stream request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ToolChatResponse{}, apiError("gemini", resp)
	}

	var content strings.Builder
	var reasoning strings.Builder
	var toolCalls []ToolCall
	var usage Usage
	rawFinish := ""
	sawSSEFrame := false

	err = readSSE(resp.Body, func(ev sseEvent) error {
		if ev.data == "" || ev.data == "[DONE]" {
			return nil
		}
		sawSSEFrame = true
		var chunk geminiGenerateResponse
		if err := json.Unmarshal([]byte(ev.data), &chunk); err != nil {
			return fmt.Errorf("gemini stream chunk decode: %w", err)
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			return newUpstreamError("gemini stream error %s: %s",
				streamErrorText(chunk.Error.Status, "unknown"),
				streamErrorText(chunk.Error.Message, "no message"))
		}
		if chunk.UsageMetadata != nil {
			usage = chunk.UsageMetadata.toUsage()
		}
		for _, cand := range chunk.Candidates {
			if cand.FinishReason != "" {
				rawFinish = cand.FinishReason
			}
			if cand.Content == nil {
				continue
			}
			for _, part := range cand.Content.Parts {
				if part.Thought && part.Text != "" {
					if reasoning.Len()+len(part.Text) <= 256*1024 {
						reasoning.WriteString(part.Text)
					}
					if onDelta != nil {
						if err := onDelta(ToolChatDelta{Reasoning: part.Text}); err != nil {
							return err
						}
					}
					continue
				}
				if part.Text != "" {
					if content.Len()+len(part.Text) > 256*1024 {
						return fmt.Errorf("gemini stream content exceeds limit")
					}
					content.WriteString(part.Text)
					if onDelta != nil {
						if err := onDelta(ToolChatDelta{Content: part.Text}); err != nil {
							return err
						}
					}
				}
				if part.FunctionCall != nil {
					idx := len(toolCalls)
					callID := strings.TrimSpace(part.FunctionCall.ID)
					if callID == "" {
						callID = fmt.Sprintf("call_gemini_%d", idx)
					}
					args := part.FunctionCall.Args
					if len(bytes.TrimSpace(args)) == 0 {
						args = json.RawMessage("{}")
					}
					if part.FunctionCall.Name == "" || !json.Valid(args) {
						return fmt.Errorf("gemini returned invalid structured tool call")
					}
					toolCalls = append(toolCalls, ToolCall{
						ID:        callID,
						Name:      part.FunctionCall.Name,
						Arguments: args,
					})
					if onDelta != nil {
						if err := onDelta(ToolChatDelta{
							ToolCall: &ToolCallDelta{
								Index:     idx,
								ID:        callID,
								Name:      part.FunctionCall.Name,
								Arguments: string(args),
							},
						}); err != nil {
							return err
						}
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return ToolChatResponse{}, err
	}
	if !sawSSEFrame {
		return ToolChatResponse{}, fmt.Errorf("gemini stream response was not an event stream")
	}
	finishReason := mapGeminiFinishReason(rawFinish, len(toolCalls) > 0)
	if content.Len() == 0 && len(toolCalls) == 0 && finishReason == "content_filter" {
		return ToolChatResponse{}, fmt.Errorf("gemini response was blocked by content filter")
	}
	return ToolChatResponse{
		Content:    content.String(),
		Reasoning:  reasoning.String(),
		ToolCalls:  toolCalls,
		Usage:      usage,
		StopReason: finishReason,
	}, nil
}

// Embed returns embeddings via Gemini :batchEmbedContents.
func (p *GeminiProvider) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	vecs, _, err := p.EmbedWithUsage(ctx, texts)
	return vecs, err
}

// EmbedWithUsage returns embeddings plus locally estimated prompt tokens.
func (p *GeminiProvider) EmbedWithUsage(ctx context.Context, texts []string) ([][]float32, Usage, error) {
	if len(texts) == 0 {
		return nil, Usage{}, nil
	}
	modelRes := geminiModelResource(p.embedModel)
	type batchReqItem struct {
		Model   string        `json:"model"`
		Content geminiContent `json:"content"`
	}
	reqs := make([]batchReqItem, 0, len(texts))
	for _, t := range texts {
		reqs = append(reqs, batchReqItem{
			Model:   modelRes,
			Content: geminiContent{Parts: []geminiPart{{Text: t}}},
		})
	}
	body, err := json.Marshal(map[string]any{"requests": reqs})
	if err != nil {
		return nil, Usage{}, fmt.Errorf("gemini embed request encode: %w", err)
	}
	endpoint := fmt.Sprintf("%s/v1beta/%s:batchEmbedContents", p.baseURL, modelRes)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, Usage{}, fmt.Errorf("gemini embed request build: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", p.apiKey)

	resp, err := p.doRequest(req)
	if err != nil {
		return nil, Usage{}, fmt.Errorf("gemini embed request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, Usage{}, apiError("gemini", resp)
	}

	var decoded struct {
		Embeddings []struct {
			Values []float32 `json:"values"`
		} `json:"embeddings"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8*1024*1024)).Decode(&decoded); err != nil {
		return nil, Usage{}, fmt.Errorf("gemini embed response decode: %w", err)
	}
	if len(decoded.Embeddings) != len(texts) {
		return nil, Usage{}, fmt.Errorf("gemini embed response returned %d vectors for %d inputs", len(decoded.Embeddings), len(texts))
	}
	vectors := make([][]float32, len(texts))
	for i, emb := range decoded.Embeddings {
		if len(emb.Values) == 0 {
			return nil, Usage{}, fmt.Errorf("gemini embed response index %d has an empty vector", i)
		}
		vectors[i] = emb.Values
	}
	est := EstimateEmbeddingTokens(texts)
	return vectors, Usage{PromptTokens: est, TotalTokens: est, Estimated: true}, nil
}

// GenerateImage always fails for the standard Gemini generative provider.
func (p *GeminiProvider) GenerateImage(ctx context.Context, prompt string, opts ImageOptions) (ImageResult, error) {
	return ImageResult{}, ErrGeminiImageUnsupported
}
