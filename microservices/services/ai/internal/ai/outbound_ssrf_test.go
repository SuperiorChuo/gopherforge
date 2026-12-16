package ai

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/go-admin-kit/services/shared/pkg/webhookx"
)

func TestAIOutboundSSRFBlockedByDefault(t *testing.T) {
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "")

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":[{"id":"leaked"}]}`))
	}))
	defer srv.Close()

	for _, target := range []string{
		srv.URL,
		"http://127.0.0.1:11434",
		"http://169.254.169.254/latest/meta-data",
		"http://10.0.0.1:8080",
		"http://[::1]:8080",
	} {
		if _, err := DiscoverModels(context.Background(), "openai", target, "sk-test-ssrf-key", ""); !errors.Is(err, webhookx.ErrUnsafeEndpoint) {
			t.Fatalf("DiscoverModels(%q) err = %v, want webhookx.ErrUnsafeEndpoint", target, err)
		}
	}
	if _, err := DiscoverModels(context.Background(), "openai", "file:///etc/passwd", "sk-test-ssrf-key", ""); !errors.Is(err, webhookx.ErrInvalidEndpoint) {
		t.Fatalf("DiscoverModels(file://) err = %v, want webhookx.ErrInvalidEndpoint", err)
	}

	openaiProvider := NewOpenAICompatProvider(srv.URL, "sk-test-ssrf-key", "gpt-test", "embed-test", "img-test")
	if err := openaiProvider.Chat(context.Background(), []ChatMessage{{Role: RoleUser, Content: "hi"}}, func(ChatDelta) error { return nil }); !errors.Is(err, webhookx.ErrUnsafeEndpoint) {
		t.Fatalf("OpenAI Chat err = %v, want webhookx.ErrUnsafeEndpoint", err)
	}
	if _, err := openaiProvider.Embed(context.Background(), []string{"hi"}); !errors.Is(err, webhookx.ErrUnsafeEndpoint) {
		t.Fatalf("OpenAI Embed err = %v, want webhookx.ErrUnsafeEndpoint", err)
	}
	if _, err := openaiProvider.GenerateImage(context.Background(), "cat", ImageOptions{}); !errors.Is(err, webhookx.ErrUnsafeEndpoint) {
		t.Fatalf("OpenAI GenerateImage err = %v, want webhookx.ErrUnsafeEndpoint", err)
	}
	if _, err := openaiProvider.CompleteTools(context.Background(), ToolChatRequest{Messages: []ToolChatMessage{{Role: RoleUser, Content: "hi"}}}); !errors.Is(err, webhookx.ErrUnsafeEndpoint) {
		t.Fatalf("OpenAI CompleteTools err = %v, want webhookx.ErrUnsafeEndpoint", err)
	}
	if _, err := openaiProvider.StreamTools(context.Background(), ToolChatRequest{Messages: []ToolChatMessage{{Role: RoleUser, Content: "hi"}}}, nil); !errors.Is(err, webhookx.ErrUnsafeEndpoint) {
		t.Fatalf("OpenAI StreamTools err = %v, want webhookx.ErrUnsafeEndpoint", err)
	}

	azureProvider := NewAzureOpenAIProvider(srv.URL, "sk-test-ssrf-key", "gpt-test", "embed-test", "img-test", ChatOptions{})
	if err := azureProvider.Chat(context.Background(), []ChatMessage{{Role: RoleUser, Content: "hi"}}, func(ChatDelta) error { return nil }); !errors.Is(err, webhookx.ErrUnsafeEndpoint) {
		t.Fatalf("Azure Chat err = %v, want webhookx.ErrUnsafeEndpoint", err)
	}

	anthropicProvider := NewAnthropicProvider(srv.URL, "sk-test-ssrf-key", "claude-test")
	if err := anthropicProvider.Chat(context.Background(), []ChatMessage{{Role: RoleUser, Content: "hi"}}, func(ChatDelta) error { return nil }); !errors.Is(err, webhookx.ErrUnsafeEndpoint) {
		t.Fatalf("Anthropic Chat err = %v, want webhookx.ErrUnsafeEndpoint", err)
	}
	if _, err := anthropicProvider.CompleteTools(context.Background(), ToolChatRequest{Messages: []ToolChatMessage{{Role: RoleUser, Content: "hi"}}}); !errors.Is(err, webhookx.ErrUnsafeEndpoint) {
		t.Fatalf("Anthropic CompleteTools err = %v, want webhookx.ErrUnsafeEndpoint", err)
	}

	if hits.Load() != 0 {
		t.Fatalf("loopback server received %d requests under default SSRF policy, want 0", hits.Load())
	}
}

func TestAIOutboundDoesNotFollowRedirects(t *testing.T) {
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")

	var targetHits atomic.Int32
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":[{"id":"redirected"}]}`))
	}))
	defer targetSrv.Close()

	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, targetSrv.URL+"/v1/models", http.StatusFound)
	}))
	defer redirectSrv.Close()

	if _, err := DiscoverModels(context.Background(), "openai", redirectSrv.URL, "sk-test-redirect-key", ""); err == nil {
		t.Fatal("DiscoverModels() followed 302 redirect, want rejection")
	}
	if targetHits.Load() != 0 {
		t.Fatalf("redirect target received %d hits, want 0", targetHits.Load())
	}
}
