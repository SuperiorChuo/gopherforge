package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
)

func TestDiscoverModelsOpenAIAndCapabilityInference(t *testing.T) {
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")
	var gotAuth, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"object": "list",
			"data": [
				{"id": "gpt-4o", "owned_by": "openai"},
				{"id": "dall-e-3", "owned_by": "openai"},
				{"id": "gemini-2.5-flash-image", "owned_by": "google"},
				{"id": "text-embedding-3-small", "owned_by": "openai"},
				{"id": "bge-reranker-v2-m3", "owned_by": "baai"}
			]
		}`))
	}))
	defer srv.Close()

	models, err := DiscoverModels(context.Background(), "openai", srv.URL+"/v1", "sk-test-123", "")
	if err != nil {
		t.Fatalf("DiscoverModels() error = %v", err)
	}
	if gotPath != "/v1/models" {
		t.Fatalf("path = %q, want /v1/models", gotPath)
	}
	if gotAuth != "Bearer sk-test-123" {
		t.Fatalf("auth = %q, want Bearer sk-test-123", gotAuth)
	}
	if len(models) != 5 {
		t.Fatalf("len(models) = %d, want 5", len(models))
	}

	byID := map[string]DiscoveredModel{}
	for _, m := range models {
		byID[m.ID] = m
	}
	if !slices.Contains(byID["gpt-4o"].Capabilities, "chat") || !slices.Contains(byID["gpt-4o"].Capabilities, "tools") || !byID["gpt-4o"].IsHybrid {
		t.Fatalf("gpt-4o caps = %v, hybrid=%v", byID["gpt-4o"].Capabilities, byID["gpt-4o"].IsHybrid)
	}
	if !slices.Equal(byID["dall-e-3"].Capabilities, []string{"image"}) {
		t.Fatalf("dall-e-3 caps = %v, want [image]", byID["dall-e-3"].Capabilities)
	}
	if !slices.Contains(byID["gemini-2.5-flash-image"].Capabilities, "chat") || !slices.Contains(byID["gemini-2.5-flash-image"].Capabilities, "image") || !byID["gemini-2.5-flash-image"].IsHybrid {
		t.Fatalf("gemini-2.5-flash-image caps = %v, hybrid=%v", byID["gemini-2.5-flash-image"].Capabilities, byID["gemini-2.5-flash-image"].IsHybrid)
	}
	if !slices.Equal(byID["text-embedding-3-small"].Capabilities, []string{"embed"}) {
		t.Fatalf("embed caps = %v", byID["text-embedding-3-small"].Capabilities)
	}
	if !slices.Equal(byID["bge-reranker-v2-m3"].Capabilities, []string{"rerank"}) {
		t.Fatalf("rerank caps = %v", byID["bge-reranker-v2-m3"].Capabilities)
	}
}

func TestDiscoverModelsAnthropicAndOllamaFallback(t *testing.T) {
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")
	var gotKey, gotVer string
	anthropicSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("x-api-key")
		gotVer = r.Header.Get("anthropic-version")
		_, _ = w.Write([]byte(`{"data":[{"id":"claude-3-7-sonnet-20250219","display_name":"Claude 3.7 Sonnet"}]}`))
	}))
	defer anthropicSrv.Close()

	models, err := DiscoverModels(context.Background(), "anthropic", anthropicSrv.URL, "ant-key", "")
	if err != nil {
		t.Fatalf("anthropic DiscoverModels() error = %v", err)
	}
	if gotKey != "ant-key" || gotVer != anthropicVersion {
		t.Fatalf("headers key=%q ver=%q", gotKey, gotVer)
	}
	if len(models) != 1 || models[0].DisplayName != "Claude 3.7 Sonnet" {
		t.Fatalf("unexpected anthropic models = %+v", models)
	}

	ollamaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Path == "/api/tags" {
			_, _ = w.Write([]byte(`{"models":[{"name":"qwen2.5-coder:7b"}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer ollamaSrv.Close()

	ollamaModels, err := DiscoverModels(context.Background(), "custom", ollamaSrv.URL, "", "")
	if err != nil {
		t.Fatalf("ollama fallback DiscoverModels() error = %v", err)
	}
	if len(ollamaModels) != 1 || ollamaModels[0].ID != "qwen2.5-coder:7b" || !slices.Contains(ollamaModels[0].Capabilities, "code") {
		t.Fatalf("unexpected ollama models = %+v", ollamaModels)
	}
}

func TestOpenAICompatGenerateImageGPTImageAndResponseFormatRetry(t *testing.T) {
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if _, hasRF := body["response_format"]; hasRF {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Unknown parameter: response_format"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"b64_json":"iVBORw0KGgo="}]}`))
	}))
	defer srv.Close()

	// 1. gpt-image-1 omits response_format on first attempt.
	gptImage := NewOpenAICompatProvider(srv.URL, "k", "", "", "gpt-image-1")
	res, err := gptImage.GenerateImage(context.Background(), "orange cat", ImageOptions{})
	if err != nil {
		t.Fatalf("gpt-image-1 GenerateImage() error = %v", err)
	}
	if len(res.B64) != 1 || calls.Load() != 1 {
		t.Fatalf("gpt-image-1 result=%+v calls=%d", res, calls.Load())
	}

	// 2. Non-gpt-image model that rejects response_format retries automatically without it.
	calls.Store(0)
	flux := NewOpenAICompatProvider(srv.URL, "k", "", "", "flux-pro")
	res2, err := flux.GenerateImage(context.Background(), "orange cat", ImageOptions{})
	if err != nil {
		t.Fatalf("flux retry GenerateImage() error = %v", err)
	}
	if len(res2.B64) != 1 || calls.Load() != 2 {
		t.Fatalf("flux retry result=%+v calls=%d, want 2 calls", res2, calls.Load())
	}
}
