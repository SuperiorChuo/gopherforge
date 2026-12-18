package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/webhookx"
)

const defaultOpenAIBaseURL = "https://api.openai.com"
const defaultAzureAPIVersion = "2025-03-01-preview"

// defaultOpenAIImageModel is used when no image model is configured.
const defaultOpenAIImageModel = "dall-e-3"

// OpenAICompatProvider talks to any OpenAI-compatible API surface
// (/v1/chat/completions with stream=true, /v1/embeddings, and
// /v1/images/generations). Pointing BaseURL at DeepSeek, Qwen, Ollama, or
// another compatible vendor works without code changes.
type OpenAICompatProvider struct {
	baseURL      string
	apiKey       string
	chatModel    string
	embedModel   string
	imageModel   string
	azureMode    bool
	apiVersion   string
	deployment   string
	defaultOpts ChatOptions
	policy      webhookx.Policy
	httpClient  *http.Client
}

// NewOpenAICompatProvider builds an OpenAI-compatible provider. An empty
// baseURL defaults to the official OpenAI endpoint; an empty imageModel
// defaults to dall-e-3.
func NewOpenAICompatProvider(baseURL, apiKey, chatModel, embedModel, imageModel string) *OpenAICompatProvider {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	// 容忍 OpenAI SDK 惯例的 /v1 结尾（下面自己拼 /v1/...，保留会变成 /v1/v1 打 404）
	baseURL = strings.TrimSuffix(baseURL, "/v1")
	if baseURL == "" {
		baseURL = defaultOpenAIBaseURL
	}
	imageModel = strings.TrimSpace(imageModel)
	if imageModel == "" {
		imageModel = defaultOpenAIImageModel
	}
	policy := OutboundPolicy()
	return &OpenAICompatProvider{
		baseURL:    baseURL,
		apiKey:     apiKey,
		chatModel:  chatModel,
		embedModel: embedModel,
		imageModel: imageModel,
		policy:     policy,
		httpClient: newOutboundHTTPClientWithPolicy(policy, 5*time.Minute),
	}
}

// NewAzureOpenAIProvider builds a native Azure OpenAI provider using api-key
// authentication and /openai/deployments/{deployment}/{op}?api-version=... URLs.
func NewAzureOpenAIProvider(baseURL, apiKey, chatModel, embedModel, imageModel string, opts ChatOptions) *OpenAICompatProvider {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	apiVersion := strings.TrimSpace(opts.APIVersion)
	if apiVersion == "" {
		apiVersion = defaultAzureAPIVersion
	}
	deployment := strings.TrimSpace(opts.Deployment)
	if deployment == "" {
		deployment = strings.TrimSpace(chatModel)
	}
	if strings.TrimSpace(imageModel) == "" {
		imageModel = defaultOpenAIImageModel
	}
	policy := OutboundPolicy()
	return &OpenAICompatProvider{
		baseURL:     baseURL,
		apiKey:      apiKey,
		chatModel:   chatModel,
		embedModel:  embedModel,
		imageModel:  imageModel,
		azureMode:   true,
		apiVersion:  apiVersion,
		deployment:  deployment,
		defaultOpts: opts,
		policy:      policy,
		httpClient:  newOutboundHTTPClientWithPolicy(policy, 5*time.Minute),
	}
}

// WithDefaultChatOptions attaches model-level generation defaults (temperature,
// max_tokens, response_format) to the provider.
func (p *OpenAICompatProvider) WithDefaultChatOptions(opts ChatOptions) *OpenAICompatProvider {
	if p == nil {
		return nil
	}
	p.defaultOpts = MergeChatOptions(p.defaultOpts, opts)
	return p
}

// Name identifies the provider implementation.
func (p *OpenAICompatProvider) Name() string {
	if p.azureMode {
		return "azure"
	}
	return "openai"
}

func (p *OpenAICompatProvider) doRequest(req *http.Request) (*http.Response, error) {
	if _, err := webhookx.ValidateEndpoint(req.Context(), req.URL.String(), p.policy); err != nil {
		return nil, err
	}
	client := p.httpClient
	if client == nil {
		client = newOutboundHTTPClientWithPolicy(p.policy, 5*time.Minute)
	}
	return client.Do(req)
}

func (p *OpenAICompatProvider) setAuthHeaders(req *http.Request) {
	if p.azureMode {
		req.Header.Set("api-key", p.apiKey)
		return
	}
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
}

func (p *OpenAICompatProvider) endpointURL(op, modelOrDeployment string) string {
	if !p.azureMode {
		return p.baseURL + "/v1/" + op
	}
	dep := strings.TrimSpace(modelOrDeployment)
	if dep == "" {
		dep = p.deployment
	}
	ver := p.apiVersion
	if ver == "" {
		ver = defaultAzureAPIVersion
	}
	if strings.Contains(p.baseURL, "/openai/deployments/") {
		sep := "?"
		if strings.Contains(p.baseURL, "?") {
			sep = "&"
		}
		if strings.Contains(p.baseURL, "api-version=") {
			return p.baseURL
		}
		return p.baseURL + "/" + op + sep + "api-version=" + url.QueryEscape(ver)
	}
	return fmt.Sprintf("%s/openai/deployments/%s/%s?api-version=%s",
		p.baseURL, url.PathEscape(dep), op, url.QueryEscape(ver))
}

// openAIStreamOptions 请求流式响应时附带用量。
//
// OpenAI 官方端点**默认不在流里推 usage 帧**，必须显式 include_usage；否则用完成为
// nil、成本恒为 0。已核实本项目实际使用的兼容网关（Sub2API 0.2.4）显式识别该字段，
// 不会因未知字段拒绝请求。
type openAIStreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type openAIChatRequest struct {
	Model               string               `json:"model,omitempty"`
	Messages            []openAIChatMessage  `json:"messages"`
	Stream              bool                 `json:"stream"`
	StreamOptions       *openAIStreamOptions `json:"stream_options,omitempty"`
	Temperature         *float64             `json:"temperature,omitempty"`
	TopP                *float64             `json:"top_p,omitempty"`
	MaxTokens           *int                 `json:"max_tokens,omitempty"`
	MaxCompletionTokens *int                 `json:"max_completion_tokens,omitempty"`
	Stop                []string             `json:"stop,omitempty"`
	Seed                *int                 `json:"seed,omitempty"`
	ReasoningEffort     string               `json:"reasoning_effort,omitempty"`
	ResponseFormat      json.RawMessage      `json:"response_format,omitempty"`
}

func normalizeOpenAIModelName(model string) string {
	lower := strings.ToLower(strings.TrimSpace(model))
	if idx := strings.LastIndex(lower, "/"); idx >= 0 && idx < len(lower)-1 {
		lower = lower[idx+1:]
	}
	return lower
}

func isStrictOSeriesModel(model string) bool {
	m := normalizeOpenAIModelName(model)
	return m == "o1" || strings.HasPrefix(m, "o1-") ||
		m == "o3" || strings.HasPrefix(m, "o3-") ||
		m == "o4" || strings.HasPrefix(m, "o4-")
}

func isOpenAIReasoningModel(model string) bool {
	m := normalizeOpenAIModelName(model)
	return isStrictOSeriesModel(m) || m == "gpt-5" || strings.HasPrefix(m, "gpt-5-")
}

type openAIUsagePayload struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	TotalTokens         int `json:"total_tokens"`
	PromptTokensDetails *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details,omitempty"`
	CompletionTokensDetails *struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details,omitempty"`
}

func (u openAIUsagePayload) toUsage() Usage {
	out := Usage{
		PromptTokens:     u.PromptTokens,
		CompletionTokens: u.CompletionTokens,
		TotalTokens:      u.TotalTokens,
	}
	if out.TotalTokens == 0 && (out.PromptTokens > 0 || out.CompletionTokens > 0) {
		out.TotalTokens = out.PromptTokens + out.CompletionTokens
	}
	if u.PromptTokensDetails != nil && u.PromptTokensDetails.CachedTokens > 0 {
		out.CacheReadTokens = u.PromptTokensDetails.CachedTokens
	}
	if u.CompletionTokensDetails != nil && u.CompletionTokensDetails.ReasoningTokens > 0 {
		out.ReasoningTokens = u.CompletionTokensDetails.ReasoningTokens
	}
	return out
}

type openAIChatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

func buildOpenAIMessageContent(text string, images []string) any {
	return buildOpenAIRichMessageContent(text, images, nil)
}

func buildOpenAIRichMessageContent(text string, images []string, richParts []ContentPart) any {
	if len(images) == 0 && len(richParts) == 0 {
		return text
	}
	parts := make([]map[string]any, 0, len(images)+len(richParts)+1)
	if len(richParts) > 0 {
		for _, p := range richParts {
			switch p.Type {
			case ContentPartImageURL:
				if u := strings.TrimSpace(p.ImageURL); u != "" {
					parts = append(parts, map[string]any{
						"type": "image_url",
						"image_url": map[string]any{
							"url": u,
						},
					})
				}
			case ContentPartText, "":
				if p.Text != "" {
					parts = append(parts, map[string]any{"type": "text", "text": p.Text})
				}
			}
		}
	} else if strings.TrimSpace(text) != "" {
		parts = append(parts, map[string]any{"type": "text", "text": text})
	}
	for _, img := range images {
		u := strings.TrimSpace(img)
		if u == "" {
			continue
		}
		parts = append(parts, map[string]any{
			"type": "image_url",
			"image_url": map[string]any{
				"url": u,
			},
		})
	}
	if len(parts) == 0 {
		return text
	}
	return parts
}

type openAIStreamChunk struct {
	// 上游在响应头已发出之后出错时，按 OpenAI 契约改发错误帧（{"error":{...}}）。
	// 这种帧会被 JSON 成功解析成 Choices 为空的 chunk；若不显式识别，就会被当成
	// "正常结束 + 空内容"，调用方拿到一个静默的空回答且 err=nil（用量还会记成功）。
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			Reasoning        string `json:"reasoning"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *openAIUsagePayload `json:"usage,omitempty"`
}

// streamErrorText 给错误帧文本加上界：上游异常输出不能把错误串撑成无界字符串。
func streamErrorText(value string, fallback string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return fallback
	}
	if len(trimmed) > 256 {
		return trimmed[:256]
	}
	return trimmed
}

// Chat streams a completion through /v1/chat/completions with stream=true.
func (p *OpenAICompatProvider) Chat(ctx context.Context, msgs []ChatMessage, onDelta func(ChatDelta) error) error {
	opts := MergeChatOptions(p.defaultOpts, ChatOptionsFromContext(ctx))
	payload := openAIChatRequest{
		Model:    p.chatModel,
		Messages: make([]openAIChatMessage, 0, len(msgs)),
		Stream:   true,
		// 不带这个字段，官方端点与部分网关都不会推 usage 帧，用量与成本会静默记成 0。
		StreamOptions:   &openAIStreamOptions{IncludeUsage: true},
		Stop:            opts.Stop,
		Seed:            opts.Seed,
		ReasoningEffort: opts.ReasoningEffort,
		ResponseFormat:  opts.ResponseFormat,
	}
	if !isStrictOSeriesModel(p.chatModel) {
		payload.Temperature = opts.Temperature
		payload.TopP = opts.TopP
	}
	if opts.MaxTokens != nil && *opts.MaxTokens > 0 {
		if isOpenAIReasoningModel(p.chatModel) || opts.ReasoningEffort != "" {
			payload.MaxCompletionTokens = opts.MaxTokens
		} else {
			payload.MaxTokens = opts.MaxTokens
		}
	}
	for _, m := range msgs {
		payload.Messages = append(payload.Messages, openAIChatMessage{
			Role:    m.Role,
			Content: buildOpenAIRichMessageContent(m.Content, m.Images, m.Parts),
		})
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("%s chat request encode: %w", p.Name(), err)
	}

	endpoint := p.endpointURL("chat/completions", p.deployment)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%s chat request build: %w", p.Name(), err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	p.setAuthHeaders(req)

	resp, err := p.doRequest(req)
	if err != nil {
		return fmt.Errorf("%s chat request: %w", p.Name(), err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return apiError(p.Name(), resp)
	}

	done := false
	var usage *Usage
	// 两个"静默空回答"的前置观察：上游到底有没有回过 SSE 数据帧、有没有真的产出内容。
	sawSSEFrame := false
	emittedContent := false
	finishReason := ""
	err = readSSE(resp.Body, func(ev sseEvent) error {
		if ev.data == "" {
			return nil
		}
		sawSSEFrame = true
		if ev.data == "[DONE]" {
			done = true
			return onDelta(ChatDelta{Done: true, FinishReason: finishReason, Usage: usage})
		}
		var chunk openAIStreamChunk
		if err := json.Unmarshal([]byte(ev.data), &chunk); err != nil {
			return fmt.Errorf("openai stream chunk decode: %w", err)
		}
		// 错误帧必须先于 delta 处理：它是流内失败，绝不能降级成"空回答 + 成功"。
		// 帧内文本属上游正文，故标记为 UpstreamError，由调用方在外发前脱敏。
		if chunk.Error != nil {
			return newUpstreamError("openai stream error %s: %s",
				streamErrorText(chunk.Error.Type, "unknown"),
				streamErrorText(chunk.Error.Message, "no message"))
		}
		// 提取 usage（OpenAI 在流的最后一帧返回，包含 cached_tokens / reasoning_tokens）
		if chunk.Usage != nil {
			u := chunk.Usage.toUsage()
			usage = &u
		}
		for _, choice := range chunk.Choices {
			if choice.FinishReason != nil && *choice.FinishReason != "" {
				finishReason = *choice.FinishReason
			}
			reasoningDelta := choice.Delta.ReasoningContent
			if reasoningDelta == "" {
				reasoningDelta = choice.Delta.Reasoning
			}
			if reasoningDelta != "" {
				if err := onDelta(ChatDelta{Reasoning: reasoningDelta}); err != nil {
					return err
				}
			}
			if choice.Delta.Content != "" {
				emittedContent = true
				if err := onDelta(ChatDelta{Content: choice.Delta.Content}); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	// 200 但不是事件流：一个数据帧都没有，说明上游没有按 stream=true 回应
	// （部分网关会直接回一个普通 JSON 完成体）。不拦就会被当成"空回答 + 成功"。
	if !sawSSEFrame {
		return fmt.Errorf("openai chat response was not an event stream")
	}
	// 内容被安全策略拦下时上游用 finish_reason=content_filter 收尾且没有任何内容：
	// 这不是"成功的空回答"，必须显式失败。有内容时的既有行为不变。
	if !emittedContent && finishReason == "content_filter" {
		return fmt.Errorf("openai chat response was blocked by content filter")
	}
	if !done {
		return onDelta(ChatDelta{Done: true, FinishReason: finishReason, Usage: usage})
	}
	return nil
}

type openAIEmbedRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type openAIEmbedResponse struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
	Usage *struct {
		PromptTokens int `json:"prompt_tokens"`
		TotalTokens  int `json:"total_tokens"`
	} `json:"usage,omitempty"`
}

// Embed returns embeddings from /v1/embeddings, ordered by input index.
func (p *OpenAICompatProvider) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	vecs, _, err := p.EmbedWithUsage(ctx, texts)
	return vecs, err
}

// EmbedWithUsage returns embeddings plus upstream (or locally estimated) token usage.
func (p *OpenAICompatProvider) EmbedWithUsage(ctx context.Context, texts []string) ([][]float32, Usage, error) {
	if len(texts) == 0 {
		return nil, Usage{}, nil
	}

	body, err := json.Marshal(openAIEmbedRequest{Model: p.embedModel, Input: texts})
	if err != nil {
		return nil, Usage{}, fmt.Errorf("openai embed request encode: %w", err)
	}

	embedDeployment := p.embedModel
	if embedDeployment == "" {
		embedDeployment = p.deployment
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpointURL("embeddings", embedDeployment), bytes.NewReader(body))
	if err != nil {
		return nil, Usage{}, fmt.Errorf("%s embed request build: %w", p.Name(), err)
	}
	req.Header.Set("Content-Type", "application/json")
	p.setAuthHeaders(req)

	resp, err := p.doRequest(req)
	if err != nil {
		return nil, Usage{}, fmt.Errorf("%s embed request: %w", p.Name(), err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, Usage{}, apiError(p.Name(), resp)
	}

	var decoded openAIEmbedResponse
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
		return nil, Usage{}, fmt.Errorf("openai embed response decode: %w", err)
	}
	if len(decoded.Data) != len(texts) {
		return nil, Usage{}, fmt.Errorf("openai embed response returned %d vectors for %d inputs", len(decoded.Data), len(texts))
	}

	vectors := make([][]float32, len(texts))
	// 只校验数量与下标范围不够：上游重复同一个 index 时两者都能通过，
	// 结果是有下标没被写入（nil 向量）却 err=nil，nil 向量会被静默写进向量列。
	assigned := make([]bool, len(texts))
	for _, item := range decoded.Data {
		if item.Index < 0 || item.Index >= len(vectors) {
			return nil, Usage{}, fmt.Errorf("openai embed response index %d out of range", item.Index)
		}
		if assigned[item.Index] {
			return nil, Usage{}, fmt.Errorf("openai embed response repeated index %d", item.Index)
		}
		if len(item.Embedding) == 0 {
			return nil, Usage{}, fmt.Errorf("openai embed response index %d has an empty vector", item.Index)
		}
		assigned[item.Index] = true
		vectors[item.Index] = item.Embedding
	}
	var usage Usage
	if decoded.Usage != nil && (decoded.Usage.PromptTokens > 0 || decoded.Usage.TotalTokens > 0) {
		pt := decoded.Usage.PromptTokens
		tt := decoded.Usage.TotalTokens
		if pt == 0 {
			pt = tt
		}
		if tt == 0 {
			tt = pt
		}
		usage = Usage{PromptTokens: pt, TotalTokens: tt}
	} else {
		est := EstimateEmbeddingTokens(texts)
		usage = Usage{PromptTokens: est, TotalTokens: est, Estimated: true}
	}
	return vectors, usage, nil
}

type openAIImageRequest struct {
	Model          string `json:"model"`
	Prompt         string `json:"prompt"`
	N              int    `json:"n"`
	Size           string `json:"size"`
	ResponseFormat string `json:"response_format,omitempty"`
}

type openAIImageResponse struct {
	Data []struct {
		URL     string `json:"url"`
		B64JSON string `json:"b64_json"`
	} `json:"data"`
}

// GenerateImage produces images through /v1/images/generations (DALL·E
// compatible). Empty options fall back to a single 1024x1024 image returned
// as a URL (omitting response_format for gpt-image-* models which return
// b64_json by default and reject response_format).
func (p *OpenAICompatProvider) GenerateImage(ctx context.Context, prompt string, opts ImageOptions) (ImageResult, error) {
	size := strings.TrimSpace(opts.Size)
	if size == "" {
		size = "1024x1024"
	}
	n := opts.N
	if n <= 0 {
		n = 1
	}
	format := strings.TrimSpace(opts.ResponseFormat)
	if format == "auto" {
		format = ""
	} else if format == "" && !strings.HasPrefix(strings.ToLower(p.imageModel), "gpt-image") {
		format = "url"
	}

	res, err := p.doGenerateImage(ctx, prompt, n, size, format)
	if err != nil && format != "" {
		// Some OpenAI-compatible image gateways (e.g. gpt-image / flux proxies) reject response_format.
		lowerErr := strings.ToLower(err.Error())
		if strings.Contains(lowerErr, "response_format") {
			return p.doGenerateImage(ctx, prompt, n, size, "")
		}
	}
	return res, err
}

func (p *OpenAICompatProvider) doGenerateImage(ctx context.Context, prompt string, n int, size, format string) (ImageResult, error) {
	body, err := json.Marshal(openAIImageRequest{
		Model:          p.imageModel,
		Prompt:         prompt,
		N:              n,
		Size:           size,
		ResponseFormat: format,
	})
	if err != nil {
		return ImageResult{}, fmt.Errorf("openai image request encode: %w", err)
	}

	imageDeployment := p.imageModel
	if imageDeployment == "" {
		imageDeployment = p.deployment
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpointURL("images/generations", imageDeployment), bytes.NewReader(body))
	if err != nil {
		return ImageResult{}, fmt.Errorf("%s image request build: %w", p.Name(), err)
	}
	req.Header.Set("Content-Type", "application/json")
	p.setAuthHeaders(req)

	resp, err := p.doRequest(req)
	if err != nil {
		return ImageResult{}, fmt.Errorf("%s image request: %w", p.Name(), err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return ImageResult{}, apiError(p.Name(), resp)
	}

	var decoded openAIImageResponse
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
		return ImageResult{}, fmt.Errorf("openai image response decode: %w", err)
	}

	var result ImageResult
	for _, item := range decoded.Data {
		if item.URL != "" {
			result.URLs = append(result.URLs, item.URL)
		}
		if item.B64JSON != "" {
			result.B64 = append(result.B64, item.B64JSON)
		}
	}
	return result, nil
}

// apiError reads a bounded error body and folds it into a descriptive error,
// preserving Retry-After duration when provided by the upstream.
func apiError(provider string, resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	message := strings.TrimSpace(string(body))
	if message == "" {
		message = resp.Status
	}
	retryAfter := ParseRetryAfter(resp.Header.Get("Retry-After"))
	return newUpstreamStatusErrorWithRetryAfter(resp.StatusCode, retryAfter, "%s api status %d: %s", provider, resp.StatusCode, message)
}
