package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	"gorm.io/gorm"
)

type stubGatewayProvider struct{}

func (s *stubGatewayProvider) Chat(_ context.Context, _ []aiclient.ChatMessage, onDelta func(aiclient.ChatDelta) error) error {
	if err := onDelta(aiclient.ChatDelta{Content: "hello "}); err != nil {
		return err
	}
	if err := onDelta(aiclient.ChatDelta{Content: "gateway"}); err != nil {
		return err
	}
	return onDelta(aiclient.ChatDelta{
		Done:  true,
		Usage: &aiclient.Usage{PromptTokens: 12, CompletionTokens: 8, TotalTokens: 20},
	})
}

func (s *stubGatewayProvider) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = []float32{0.1, 0.2, 0.3}
	}
	return out, nil
}

func (s *stubGatewayProvider) GenerateImage(_ context.Context, _ string, _ aiclient.ImageOptions) (aiclient.ImageResult, error) {
	return aiclient.ImageResult{}, nil
}

func (s *stubGatewayProvider) Name() string { return "openai" }

func TestOpenAICompatibleGatewayEndpoints(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open("file:gateway_test?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&localmodel.AIApiKey{}); err != nil {
		t.Fatalf("migrate ai_api_keys: %v", err)
	}

	gwSvc := aisvc.NewGatewayService(db, nil)
	created, err := gwSvc.CreateKey(context.Background(), 1, 7, aisvc.CreateGatewayKeyRequest{
		Name:   "sdk-test",
		Scopes: "chat,embeddings,models,agents",
	})
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}

	stub := &stubGatewayProvider{}
	providers := aiclient.Providers{Chat: stub, Embed: stub}
	routerSvc := aisvc.NewModelRouter(nil, providers)
	h := NewHandler(func(context.Context) StatusInfo {
		return StatusInfo{Configured: true, Provider: "openai", ChatModel: "gpt-4o-mini", EmbedModel: "text-embedding-3-small"}
	}, aisvc.ChatService{}, aisvc.KnowledgeService{}, aisvc.InsightService{})
	h.SetModelRouter(routerSvc)
	h.SetGatewayService(gwSvc)

	r := gin.New()
	r.GET("/v1/models", h.GatewayListModels)
	r.POST("/v1/chat/completions", h.GatewayChatCompletions)
	r.POST("/v1/embeddings", h.GatewayEmbeddings)

	// 1. Missing key -> 401 OpenAI error envelope.
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `"invalid_api_key"`) {
		t.Fatalf("unauth /v1/models = %d %s", rec.Code, rec.Body.String())
	}

	// 2. GET /v1/models
	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+created.PlaintextKey)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"gpt-4o-mini"`) {
		t.Fatalf("GET /v1/models = %d %s", rec.Code, rec.Body.String())
	}

	// 3. Non-streaming POST /v1/chat/completions
	chatBody := `{"messages":[{"role":"user","content":"hi"}],"stream":false}`
	req = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewBufferString(chatBody))
	req.Header.Set("Authorization", "Bearer "+created.PlaintextKey)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /v1/chat/completions = %d %s", rec.Code, rec.Body.String())
	}
	var chatResp struct {
		Object  string `json:"object"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			TotalTokens int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &chatResp); err != nil {
		t.Fatalf("decode chat response: %v", err)
	}
	if chatResp.Object != "chat.completion" || len(chatResp.Choices) != 1 || chatResp.Choices[0].Message.Content != "hello gateway" || chatResp.Usage.TotalTokens != 20 {
		t.Fatalf("unexpected chat response: %+v", chatResp)
	}

	// 4. Streaming POST /v1/chat/completions
	streamBody := `{"messages":[{"role":"user","content":"hi"}],"stream":true}`
	req = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewBufferString(streamBody))
	req.Header.Set("Authorization", "Bearer "+created.PlaintextKey)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "chat.completion.chunk") || !strings.Contains(rec.Body.String(), "data: [DONE]") {
		t.Fatalf("streaming chat failed: %d %s", rec.Code, rec.Body.String())
	}

	// 5. POST /v1/embeddings (string input)
	req = httptest.NewRequest(http.MethodPost, "/v1/embeddings", bytes.NewBufferString(`{"input":"hello"}`))
	req.Header.Set("Authorization", "Bearer "+created.PlaintextKey)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"object":"embedding"`) {
		t.Fatalf("embeddings failed: %d %s", rec.Code, rec.Body.String())
	}
}
