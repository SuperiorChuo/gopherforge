package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/webhookx"
)

const (
	defaultAnthropicBaseURL = "https://api.anthropic.com"
	anthropicVersion        = "2023-06-01"
	anthropicMaxTokens      = 4096
)

// ErrAnthropicEmbeddingsUnsupported reports that the Anthropic API has no
// embeddings endpoint.
var ErrAnthropicEmbeddingsUnsupported = errors.New(
	"anthropic provider does not support embeddings; configure AI_EMBED_PROVIDER")

// ErrAnthropicImageUnsupported reports that the Anthropic API has no image
// generation endpoint.
var ErrAnthropicImageUnsupported = errors.New(
	"anthropic provider does not support image generation; configure an OpenAI-compatible provider")

// AnthropicProvider talks to the Anthropic Messages API (/v1/messages with
// stream=true). Embeddings are not supported by Anthropic; configure a
// separate embedding provider via AI_EMBED_PROVIDER.
type AnthropicProvider struct {
	baseURL     string
	apiKey      string
	chatModel   string
	defaultOpts ChatOptions
	policy      webhookx.Policy
	httpClient  *http.Client
}

// WithDefaultChatOptions attaches model-level generation defaults.
func (p *AnthropicProvider) WithDefaultChatOptions(opts ChatOptions) *AnthropicProvider {
	if p == nil {
		return nil
	}
	p.defaultOpts = MergeChatOptions(p.defaultOpts, opts)
	return p
}

// NewAnthropicProvider builds an Anthropic Messages API provider. An empty
// baseURL defaults to the official Anthropic endpoint.
func NewAnthropicProvider(baseURL, apiKey, chatModel string) *AnthropicProvider {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = defaultAnthropicBaseURL
	}
	policy := OutboundPolicy()
	return &AnthropicProvider{
		baseURL:    baseURL,
		apiKey:     apiKey,
		chatModel:  chatModel,
		policy:     policy,
		httpClient: newOutboundHTTPClientWithPolicy(policy, 5*time.Minute),
	}
}

func (p *AnthropicProvider) doRequest(req *http.Request) (*http.Response, error) {
	if _, err := webhookx.ValidateEndpoint(req.Context(), req.URL.String(), p.policy); err != nil {
		return nil, err
	}
	client := p.httpClient
	if client == nil {
		client = newOutboundHTTPClientWithPolicy(p.policy, 5*time.Minute)
	}
	return client.Do(req)
}

// Name identifies the provider implementation.
func (p *AnthropicProvider) Name() string { return "anthropic" }

type anthropicChatRequest struct {
	Model       string                 `json:"model"`
	MaxTokens   int                    `json:"max_tokens"`
	Temperature *float64               `json:"temperature,omitempty"`
	TopP        *float64               `json:"top_p,omitempty"`
	System      string                 `json:"system,omitempty"`
	Messages    []anthropicChatMessage `json:"messages"`
	Stream      bool                   `json:"stream"`
}

type anthropicChatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

func buildAnthropicMessageContent(text string, images []string) any {
	if len(images) == 0 {
		return text
	}
	blocks := make([]map[string]any, 0, len(images)+1)
	for _, img := range images {
		u := strings.TrimSpace(img)
		if u == "" {
			continue
		}
		if strings.HasPrefix(u, "data:") {
			if semi := strings.Index(u, ";base64,"); semi > 5 {
				mediaType := u[5:semi]
				b64Data := u[semi+len(";base64,"):]
				if mediaType != "" && b64Data != "" {
					blocks = append(blocks, map[string]any{
						"type": "image",
						"source": map[string]any{
							"type":       "base64",
							"media_type": mediaType,
							"data":       b64Data,
						},
					})
					continue
				}
			}
		}
		if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
			blocks = append(blocks, map[string]any{
				"type": "image",
				"source": map[string]any{
					"type": "url",
					"url":  u,
				},
			})
		}
	}
	if strings.TrimSpace(text) != "" || len(blocks) == 0 {
		blocks = append(blocks, map[string]any{"type": "text", "text": text})
	}
	return blocks
}

type anthropicStreamEvent struct {
	Type    string `json:"type"`
	Message *struct {
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	} `json:"message"`
	Delta struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"delta"`
	Usage struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// Chat streams a completion through /v1/messages with stream=true. System
// messages are folded into the top-level system field as the Messages API
// requires; only user/assistant turns go into the messages array.
func (p *AnthropicProvider) Chat(ctx context.Context, msgs []ChatMessage, onDelta func(ChatDelta) error) error {
	opts := MergeChatOptions(p.defaultOpts, ChatOptionsFromContext(ctx))
	maxTokens := anthropicMaxTokens
	if opts.MaxTokens != nil && *opts.MaxTokens > 0 {
		maxTokens = *opts.MaxTokens
	}
	payload := anthropicChatRequest{
		Model:       p.chatModel,
		MaxTokens:   maxTokens,
		Temperature: opts.Temperature,
		TopP:        opts.TopP,
		Stream:      true,
	}
	var systemParts []string
	for _, m := range msgs {
		if m.Role == RoleSystem {
			systemParts = append(systemParts, m.Content)
			continue
		}
		payload.Messages = append(payload.Messages, anthropicChatMessage{
			Role:    m.Role,
			Content: buildAnthropicMessageContent(m.Content, m.Images),
		})
	}
	if len(opts.ResponseFormat) > 0 {
		systemParts = append(systemParts, "Respond strictly with valid JSON matching this schema specification: "+string(opts.ResponseFormat))
	}
	payload.System = strings.Join(systemParts, "\n\n")

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("anthropic chat request encode: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("anthropic chat request build: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("x-api-key", p.apiKey)
	req.Header.Set("anthropic-version", anthropicVersion)

	resp, err := p.doRequest(req)
	if err != nil {
		return fmt.Errorf("anthropic chat request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return apiError("anthropic", resp)
	}

	done := false
	var inputTokens, outputTokens int
	buildUsage := func() *Usage {
		if inputTokens == 0 && outputTokens == 0 {
			return nil
		}
		return &Usage{
			PromptTokens:     inputTokens,
			CompletionTokens: outputTokens,
			TotalTokens:      inputTokens + outputTokens,
		}
	}
	err = readSSE(resp.Body, func(ev sseEvent) error {
		if ev.data == "" {
			return nil
		}
		var event anthropicStreamEvent
		if err := json.Unmarshal([]byte(ev.data), &event); err != nil {
			return fmt.Errorf("anthropic stream event decode: %w", err)
		}
		switch event.Type {
		case "message_start":
			// Anthropic emits input_tokens in message_start, not message_delta.
			if event.Message != nil {
				if event.Message.Usage.InputTokens > 0 {
					inputTokens = event.Message.Usage.InputTokens
				}
				if event.Message.Usage.OutputTokens > 0 {
					outputTokens = event.Message.Usage.OutputTokens
				}
			}
		case "content_block_delta":
			if event.Delta.Type == "text_delta" && event.Delta.Text != "" {
				return onDelta(ChatDelta{Content: event.Delta.Text})
			}
		case "message_delta":
			// message_delta carries cumulative output_tokens (and occasionally input_tokens).
			if event.Usage.InputTokens > 0 {
				inputTokens = event.Usage.InputTokens
			}
			if event.Usage.OutputTokens > 0 {
				outputTokens = event.Usage.OutputTokens
			}
		case "message_stop":
			done = true
			return onDelta(ChatDelta{Done: true, Usage: buildUsage()})
		case "error":
			return newUpstreamError("anthropic stream error %s: %s", event.Error.Type, event.Error.Message)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !done {
		return onDelta(ChatDelta{Done: true, Usage: buildUsage()})
	}
	return nil
}

// Embed always fails: the Anthropic API does not offer embeddings.
func (p *AnthropicProvider) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	return nil, ErrAnthropicEmbeddingsUnsupported
}

// GenerateImage always fails: the Anthropic API does not offer image
// generation.
func (p *AnthropicProvider) GenerateImage(ctx context.Context, prompt string, opts ImageOptions) (ImageResult, error) {
	return ImageResult{}, ErrAnthropicImageUnsupported
}
