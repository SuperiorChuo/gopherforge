package ai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestEstimateTokensCJKAndEnglish(t *testing.T) {
	if got := EstimateTextTokens(""); got != 0 {
		t.Fatalf("empty tokens = %d, want 0", got)
	}
	en := EstimateTextTokens("hello world this is a test sentence")
	if en < 6 || en > 15 {
		t.Fatalf("english tokens = %d, expected 6..15", en)
	}
	zh := EstimateTextTokens("这是一段用于测试中文令牌估算准确性的文本内容")
	if zh < 10 || zh > 25 {
		t.Fatalf("chinese tokens = %d, expected 10..25", zh)
	}
	msgTok := EstimateMessagesTokens([]ChatMessage{
		{Role: RoleUser, Content: "describe image", Images: []string{"https://example.com/a.png"}},
	})
	if msgTok < 256 {
		t.Fatalf("vision message tokens = %d, want >= 256", msgTok)
	}
	embTok := EstimateEmbeddingTokens([]string{"hello", "你好世界"})
	if embTok < 4 {
		t.Fatalf("embedding tokens = %d, want >= 4", embTok)
	}
}

func TestOpenAICompatReasoningCacheAndRetryAfter(t *testing.T) {
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")

	t.Run("o3 reasoning model uses max_completion_tokens and omits temperature", func(t *testing.T) {
		var rawBody map[string]any
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&rawBody)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(strings.Join([]string{
				`data: {"choices":[{"delta":{"reasoning_content":"step 1"}}]}`,
				``,
				`data: {"choices":[{"delta":{"content":"answer"}}]}`,
				``,
				`data: {"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":40,"total_tokens":140,"prompt_tokens_details":{"cached_tokens":60},"completion_tokens_details":{"reasoning_tokens":25}}}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n")))
		}))
		defer server.Close()

		temp := 0.7
		maxTok := 2048
		provider := NewOpenAICompatProvider(server.URL, "stub-k", "o3-mini", "", "").WithDefaultChatOptions(ChatOptions{
			Temperature:     &temp,
			MaxTokens:       &maxTok,
			ReasoningEffort: "high",
			Stop:            []string{"END"},
		})

		var reasoning, content, finishReason string
		var finalUsage *Usage
		err := provider.Chat(context.Background(), []ChatMessage{{Role: RoleUser, Content: "solve"}}, func(d ChatDelta) error {
			reasoning += d.Reasoning
			content += d.Content
			if d.Done {
				finishReason = d.FinishReason
				finalUsage = d.Usage
			}
			return nil
		})
		if err != nil {
			t.Fatalf("Chat error: %v", err)
		}
		if _, hasMaxTokens := rawBody["max_tokens"]; hasMaxTokens {
			t.Fatalf("expected max_tokens omitted for o3-mini, got body=%v", rawBody)
		}
		if rawBody["max_completion_tokens"] != float64(2048) {
			t.Fatalf("max_completion_tokens = %v, want 2048", rawBody["max_completion_tokens"])
		}
		if _, hasTemp := rawBody["temperature"]; hasTemp {
			t.Fatalf("expected temperature omitted for o3-mini, got body=%v", rawBody)
		}
		if rawBody["reasoning_effort"] != "high" {
			t.Fatalf("reasoning_effort = %v, want high", rawBody["reasoning_effort"])
		}
		if reasoning != "step 1" || content != "answer" || finishReason != "stop" {
			t.Fatalf("got reasoning=%q content=%q finish=%q", reasoning, content, finishReason)
		}
		if finalUsage == nil || finalUsage.CacheReadTokens != 60 || finalUsage.ReasoningTokens != 25 {
			t.Fatalf("unexpected usage: %+v", finalUsage)
		}
	})

	t.Run("parses Retry-After header into UpstreamError", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate_limited"}`))
		}))
		defer server.Close()

		provider := NewOpenAICompatProvider(server.URL, "stub-k", "gpt-4o", "", "")
		err := provider.Chat(context.Background(), []ChatMessage{{Role: RoleUser, Content: "hi"}}, func(ChatDelta) error { return nil })
		var upstream *UpstreamError
		if !errors.As(err, &upstream) {
			t.Fatalf("expected UpstreamError, got %v", err)
		}
		if upstream.StatusCode != 429 || upstream.RetryAfter != 7*time.Second {
			t.Fatalf("upstream = %+v, want status=429 retryAfter=7s", upstream)
		}
	})

	t.Run("EmbedWithUsage returns upstream usage or local estimate", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[0.1,0.2]}],"usage":{"prompt_tokens":18,"total_tokens":18}}`))
		}))
		defer server.Close()

		provider := NewOpenAICompatProvider(server.URL, "stub-k", "gpt-4o", "text-embedding-3-small", "")
		vecs, usage, err := provider.EmbedWithUsage(context.Background(), []string{"hello world"})
		if err != nil {
			t.Fatalf("EmbedWithUsage error: %v", err)
		}
		if len(vecs) != 1 || usage.PromptTokens != 18 || usage.TotalTokens != 18 || usage.Estimated {
			t.Fatalf("unexpected embed result: vecs=%d usage=%+v", len(vecs), usage)
		}
	})
}

func TestOpenAIResponsesProviderStreamAndSync(t *testing.T) {
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")

	t.Run("streams text, reasoning, and function_call deltas via /v1/responses", func(t *testing.T) {
		var sawPath string
		var rawReq map[string]any
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sawPath = r.URL.Path
			_ = json.NewDecoder(r.Body).Decode(&rawReq)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(strings.Join([]string{
				`event: response.reasoning_summary_text.delta`,
				`data: {"type":"response.reasoning_summary_text.delta","delta":"thinking..."}`,
				``,
				`event: response.output_text.delta`,
				`data: {"type":"response.output_text.delta","delta":"Checking "}`,
				``,
				`event: response.output_item.added`,
				`data: {"type":"response.output_item.added","output_index":1,"item":{"id":"fc_1","type":"function_call","call_id":"call_r1","name":"lookup"}}`,
				``,
				`event: response.function_call_arguments.delta`,
				`data: {"type":"response.function_call_arguments.delta","output_index":1,"item_id":"fc_1","delta":"{\"q\":\"go\"}"}`,
				``,
				`event: response.completed`,
				`data: {"type":"response.completed","response":{"id":"resp_1","status":"completed","usage":{"input_tokens":50,"output_tokens":30,"total_tokens":80,"input_tokens_details":{"cached_tokens":20},"output_tokens_details":{"reasoning_tokens":10}}}}`,
				``,
			}, "\n")))
		}))
		defer server.Close()

		providers := NewProviders(Options{
			Provider:    "openai",
			BaseURL:     server.URL,
			APIKey:      "stub-k",
			ChatModel:   "gpt-5",
			ChatOptions: ChatOptions{Protocol: "responses", ReasoningEffort: "medium"},
		})
		stp, ok := providers.Chat.(StreamingToolCallingProvider)
		if !ok {
			t.Fatalf("expected StreamingToolCallingProvider, got %T", providers.Chat)
		}
		var streamedReasoning, streamedText string
		var toolDeltas int
		resp, err := stp.StreamTools(context.Background(), ToolChatRequest{
			Messages: []ToolChatMessage{
				{Role: RoleSystem, Content: "be helpful"},
				{Role: RoleUser, Content: "search go"},
			},
			Tools: []ToolDefinition{{
				Name:        "lookup",
				Description: "search",
				InputSchema: json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}}}`),
			}},
		}, func(d ToolChatDelta) error {
			streamedReasoning += d.Reasoning
			streamedText += d.Content
			if d.ToolCall != nil {
				toolDeltas++
			}
			return nil
		})
		if err != nil {
			t.Fatalf("StreamTools error: %v", err)
		}
		if sawPath != "/v1/responses" {
			t.Fatalf("path = %q, want /v1/responses", sawPath)
		}
		if rawReq["instructions"] != "be helpful" {
			t.Fatalf("instructions = %v", rawReq["instructions"])
		}
		if streamedReasoning != "thinking..." || streamedText != "Checking " || toolDeltas < 2 {
			t.Fatalf("deltas mismatch: r=%q t=%q td=%d", streamedReasoning, streamedText, toolDeltas)
		}
		if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].ID != "call_r1" || string(resp.ToolCalls[0].Arguments) != `{"q":"go"}` {
			t.Fatalf("tool calls = %+v", resp.ToolCalls)
		}
		if resp.Usage.CacheReadTokens != 20 || resp.Usage.ReasoningTokens != 10 || resp.StopReason != "tool_calls" {
			t.Fatalf("resp = %+v", resp)
		}
	})
}

func TestAnthropicThinkingAndPromptCaching(t *testing.T) {
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")

	var captured map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&captured)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(strings.Join([]string{
			`event: message_start`,
			`data: {"type":"message_start","message":{"usage":{"input_tokens":10,"cache_read_input_tokens":80,"cache_creation_input_tokens":20,"output_tokens":0}}}`,
			``,
			`event: content_block_delta`,
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"plan..."}}`,
			``,
			`event: content_block_delta`,
			`data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"done"}}`,
			``,
			`event: message_delta`,
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":15}}`,
			``,
			`event: message_stop`,
			`data: {"type":"message_stop"}`,
			``,
		}, "\n")))
	}))
	defer server.Close()

	temp := 0.5
	budget := 2048
	provider := NewAnthropicProvider(server.URL, "stub-k", "claude-sonnet-4-5").WithDefaultChatOptions(ChatOptions{
		Temperature:       &temp,
		ThinkingBudget:    &budget,
		EnablePromptCache: true,
		Stop:              []string{"STOP"},
	})

	var reasoning, text string
	var usage *Usage
	err := provider.Chat(context.Background(), []ChatMessage{
		{Role: RoleSystem, Content: "system prompt"},
		{Role: RoleUser, Content: "hello"},
	}, func(d ChatDelta) error {
		reasoning += d.Reasoning
		text += d.Content
		if d.Done {
			usage = d.Usage
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Anthropic Chat error: %v", err)
	}
	if _, hasTemp := captured["temperature"]; hasTemp {
		t.Fatalf("expected temperature omitted when thinking enabled")
	}
	if _, ok := captured["thinking"].(map[string]any); !ok {
		t.Fatalf("expected thinking config in request: %v", captured)
	}
	if _, ok := captured["system"].([]any); !ok {
		t.Fatalf("expected system block array with cache_control when prompt cache enabled, got %T", captured["system"])
	}
	if reasoning != "plan..." || text != "done" {
		t.Fatalf("got reasoning=%q text=%q", reasoning, text)
	}
	if usage == nil || usage.PromptTokens != 110 || usage.CacheReadTokens != 80 || usage.CacheWriteTokens != 20 || usage.CompletionTokens != 15 {
		t.Fatalf("unexpected usage: %+v", usage)
	}
}

func TestGeminiProviderNativeChatToolsAndEmbed(t *testing.T) {
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")

	t.Run("streams thoughts, text, and functionCall via :streamGenerateContent", func(t *testing.T) {
		var sawKey, sawPath string
		var rawReq map[string]any
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sawKey = r.Header.Get("x-goog-api-key")
			sawPath = r.URL.RequestURI()
			_ = json.NewDecoder(r.Body).Decode(&rawReq)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(strings.Join([]string{
				`data: {"candidates":[{"content":{"role":"model","parts":[{"text":"hmm","thought":true},{"text":"hi "}]}}]}`,
				``,
				`data: {"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"get_weather","args":{"city":"Beijing"}}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":40,"candidatesTokenCount":12,"thoughtsTokenCount":8,"cachedContentTokenCount":15,"totalTokenCount":60}}`,
				``,
			}, "\n")))
		}))
		defer server.Close()

		providers := NewProviders(Options{
			Provider:    "gemini",
			BaseURL:     server.URL,
			APIKey:      "stub-gemini-key",
			ChatModel:   "gemini-2.5-pro",
			ChatOptions: ChatOptions{ReasoningEffort: "low"},
		})
		stp, ok := providers.Chat.(StreamingToolCallingProvider)
		if !ok {
			t.Fatalf("expected Gemini StreamingToolCallingProvider, got %T", providers.Chat)
		}
		var thought, text string
		resp, err := stp.StreamTools(context.Background(), ToolChatRequest{
			Messages: []ToolChatMessage{
				{Role: RoleSystem, Content: "weather bot"},
				{Role: RoleUser, Content: "Beijing?", Images: []string{"data:image/png;base64,AAAA"}},
			},
			Tools: []ToolDefinition{{
				Name:        "get_weather",
				Description: "get weather",
				InputSchema: json.RawMessage(`{"type":"object","properties":{"city":{"type":"string"}},"additionalProperties":false}`),
			}},
		}, func(d ToolChatDelta) error {
			thought += d.Reasoning
			text += d.Content
			return nil
		})
		if err != nil {
			t.Fatalf("Gemini StreamTools error: %v", err)
		}
		if sawKey != "stub-gemini-key" {
			t.Fatalf("x-goog-api-key = %q", sawKey)
		}
		if sawPath != "/v1beta/models/gemini-2.5-pro:streamGenerateContent?alt=sse" {
			t.Fatalf("path = %q", sawPath)
		}
		if thought != "hmm" || text != "hi " || len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "get_weather" {
			t.Fatalf("unexpected gemini resp: thought=%q text=%q resp=%+v", thought, text, resp)
		}
		if resp.Usage.PromptTokens != 40 || resp.Usage.CompletionTokens != 20 || resp.Usage.ReasoningTokens != 8 || resp.Usage.CacheReadTokens != 15 {
			t.Fatalf("unexpected gemini usage: %+v", resp.Usage)
		}
	})

	t.Run("batchEmbedContents returns vectors and estimated usage", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, ":batchEmbedContents") {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"embeddings":[{"values":[0.5,0.6]},{"values":[0.7,0.8]}]}`))
		}))
		defer server.Close()

		p := NewGeminiProvider(server.URL, "stub-gemini-key", "gemini-2.5-flash", "text-embedding-004")
		vecs, usage, err := p.EmbedWithUsage(context.Background(), []string{"alpha", "你好"})
		if err != nil {
			t.Fatalf("Gemini EmbedWithUsage error: %v", err)
		}
		if len(vecs) != 2 || !usage.Estimated || usage.TotalTokens <= 0 {
			t.Fatalf("unexpected embed: vecs=%d usage=%+v", len(vecs), usage)
		}
	})

	t.Run("DiscoverModels lists gemini models", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("x-goog-api-key") != "stub-gemini-key" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-2.5-pro","displayName":"Gemini 2.5 Pro","supportedGenerationMethods":["generateContent"]},{"name":"models/text-embedding-004","displayName":"Text Embedding 004","supportedGenerationMethods":["embedContent"]}]}`))
		}))
		defer server.Close()

		models, err := DiscoverModels(context.Background(), "gemini", server.URL, "stub-gemini-key", "")
		if err != nil {
			t.Fatalf("DiscoverModels gemini error: %v", err)
		}
		if len(models) != 2 {
			t.Fatalf("models = %+v, want 2", models)
		}
	})
}
