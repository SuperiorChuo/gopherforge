package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAzureNativeProviderURLHeadersAndChatOptions(t *testing.T) {
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")
	var gotPath, gotQuery, gotAPIKey, gotAuth string
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotAPIKey = r.Header.Get("api-key")
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)

		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"{\\\"ok\\\":true}\"}}]}\n\n")
		_, _ = fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":4,\"total_tokens\":14}}\n\n")
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	temp := 0.2
	maxTokens := 256
	opts := ChatOptionsFromModelConfig(map[string]any{
		"temperature":     temp,
		"max_tokens":      maxTokens,
		"api_version":     "2024-08-01-preview",
		"deployment":      "gpt4o-prod",
		"response_format": map[string]any{"type": "json_object"},
	})
	providers := NewProviders(Options{
		Provider:    "azure",
		BaseURL:     srv.URL,
		APIKey:      "az-secret-key",
		ChatModel:   "gpt-4o",
		ChatOptions: opts,
	})
	if providers.Chat.Name() != "azure" {
		t.Fatalf("provider name = %q, want azure", providers.Chat.Name())
	}

	var out strings.Builder
	var usage *Usage
	err := providers.Chat.Chat(context.Background(), []ChatMessage{{Role: RoleUser, Content: "hi"}}, func(d ChatDelta) error {
		out.WriteString(d.Content)
		if d.Done {
			usage = d.Usage
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Azure Chat() error = %v", err)
	}
	if gotPath != "/openai/deployments/gpt4o-prod/chat/completions" {
		t.Fatalf("azure path = %q", gotPath)
	}
	if gotQuery != "api-version=2024-08-01-preview" {
		t.Fatalf("azure query = %q", gotQuery)
	}
	if gotAPIKey != "az-secret-key" || gotAuth != "" {
		t.Fatalf("azure auth headers api-key=%q auth=%q", gotAPIKey, gotAuth)
	}
	if gotBody["temperature"] != 0.2 || gotBody["max_tokens"] != float64(256) {
		t.Fatalf("generation params not forwarded: %+v", gotBody)
	}
	rf, _ := gotBody["response_format"].(map[string]any)
	if rf["type"] != "json_object" {
		t.Fatalf("response_format not forwarded: %+v", gotBody["response_format"])
	}
	if out.String() != `{"ok":true}` || usage == nil || usage.TotalTokens != 14 {
		t.Fatalf("unexpected output=%q usage=%+v", out.String(), usage)
	}
}

func TestResilientProviderRetryCircuitBreakerAndFailover(t *testing.T) {
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")
	var primaryCalls atomic.Int32
	primarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryCalls.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"rate limit"}}`))
	}))
	defer primarySrv.Close()

	var fallbackCalls atomic.Int32
	fallbackSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackCalls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"from-backup\"}}]}\n\n")
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer fallbackSrv.Close()

	breakers := NewCircuitBreakerRegistry(2, 5*time.Second)
	rp := NewResilientProvider([]RouteCandidate{
		{Key: "model:1", Provider: NewOpenAICompatProvider(primarySrv.URL, "k1", "primary", "", "")},
		{Key: "model:2", Provider: NewOpenAICompatProvider(fallbackSrv.URL, "k2", "backup", "", "")},
	}, ResilientConfig{
		MaxRetries: 1,
		BaseDelay:  5 * time.Millisecond,
		Breakers:   breakers,
	})

	var reply strings.Builder
	err := rp.Chat(context.Background(), []ChatMessage{{Role: RoleUser, Content: "ping"}}, func(d ChatDelta) error {
		reply.WriteString(d.Content)
		return nil
	})
	if err != nil {
		t.Fatalf("failover Chat() error = %v", err)
	}
	if reply.String() != "from-backup" {
		t.Fatalf("reply = %q, want from-backup", reply.String())
	}
	if primaryCalls.Load() != 2 || fallbackCalls.Load() != 1 {
		t.Fatalf("calls primary=%d fallback=%d, want 2 and 1", primaryCalls.Load(), fallbackCalls.Load())
	}

	// Second call should hit open primary circuit breaker and jump straight to fallback.
	reply.Reset()
	err = rp.Chat(context.Background(), []ChatMessage{{Role: RoleUser, Content: "ping2"}}, func(d ChatDelta) error {
		reply.WriteString(d.Content)
		return nil
	})
	if err != nil {
		t.Fatalf("second Chat() error = %v", err)
	}
	if primaryCalls.Load() != 2 || fallbackCalls.Load() != 2 {
		t.Fatalf("circuit breaker did not short-circuit primary: primary=%d fallback=%d", primaryCalls.Load(), fallbackCalls.Load())
	}
}

func TestResilientProviderDoesNotRetryClient400(t *testing.T) {
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid prompt"}}`))
	}))
	defer srv.Close()

	rp := NewResilientProvider([]RouteCandidate{
		{Key: "bad", Provider: NewOpenAICompatProvider(srv.URL, "k", "m", "", "")},
	}, ResilientConfig{MaxRetries: 2, BaseDelay: 5 * time.Millisecond, Breakers: NewCircuitBreakerRegistry(3, time.Second)})

	err := rp.Chat(context.Background(), []ChatMessage{{Role: RoleUser, Content: "x"}}, func(ChatDelta) error { return nil })
	if err == nil {
		t.Fatal("expected 400 error")
	}
	var upstream *UpstreamError
	if !errors.As(err, &upstream) || upstream.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected UpstreamError 400, got %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("400 error should not be retried, got %d calls", calls.Load())
	}
}
