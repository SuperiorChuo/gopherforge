package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	"github.com/go-admin-kit/services/ai/internal/dao"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/ai/internal/pkg"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupGatewayExtTest(t *testing.T, models []*localmodel.AIModel, allowedModels []string) (*gin.Engine, string, *gorm.DB) {
	t.Helper()
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")
	gin.SetMode(gin.TestMode)

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if sqlDB, err := db.DB(); err == nil {
		sqlDB.SetMaxOpenConns(1)
	}
	if err := db.AutoMigrate(&localmodel.AIModel{}, &localmodel.AIUsageLog{}, &localmodel.AIApiKey{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	enc, err := pkg.NewEncryptor("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("encryptor: %v", err)
	}
	modelSvc := aisvc.NewAIModelService(dao.NewAIModelDAO(db), enc)
	for _, m := range models {
		if err := modelSvc.CreateModel(context.Background(), m); err != nil {
			t.Fatalf("CreateModel %s: %v", m.Name, err)
		}
	}
	usageSvc := aisvc.NewAIUsageService(dao.NewAIUsageLogDAO(db))
	router := aisvc.NewModelRouter(modelSvc, aiclient.Providers{})
	gwSvc := aisvc.NewGatewayService(db, nil)

	created, err := gwSvc.CreateKey(context.Background(), 1, 7, aisvc.CreateGatewayKeyRequest{
		Name:          "wave1-ext-key",
		Scopes:        "chat,embeddings,models,rerank",
		AllowedModels: allowedModels,
	})
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}

	h := NewHandler(func(context.Context) StatusInfo { return StatusInfo{Configured: true} }, aisvc.ChatService{}, aisvc.KnowledgeService{}, aisvc.InsightService{})
	h.SetModelRouter(router)
	h.SetModelService(modelSvc)
	h.SetUsageService(usageSvc)
	h.SetGatewayService(gwSvc)

	engine := gin.New()
	v1 := engine.Group("/v1")
	v1.POST("/chat/completions", h.GatewayChatCompletions)
	v1.POST("/responses", h.GatewayResponses)
	v1.POST("/messages", h.GatewayAnthropicMessages)
	v1.POST("/embeddings", h.GatewayEmbeddings)
	v1.POST("/rerank", h.GatewayRerank)
	return engine, created.PlaintextKey, db
}

func TestGatewayChatCompletionsStreamingToolsAndVision(t *testing.T) {
	var sawImagePart bool
	var sawToolChoice any
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		sawToolChoice = body["tool_choice"]
		if msgs, ok := body["messages"].([]any); ok && len(msgs) > 0 {
			if m0, ok := msgs[0].(map[string]any); ok {
				if parts, ok := m0["content"].([]any); ok {
					for _, p := range parts {
						if pm, ok := p.(map[string]any); ok && pm["type"] == "image_url" {
							sawImagePart = true
						}
					}
				}
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(strings.Join([]string{
			`data: {"choices":[{"delta":{"reasoning_content":"analyzing image"}}]}`,
			``,
			`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_v1","type":"function","function":{"name":"lookup","arguments":"{\"id\":1}"}}]}}]}`,
			``,
			`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":30,"completion_tokens":15,"total_tokens":45}}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n")))
	}))
	defer upstream.Close()

	engine, apiKey, _ := setupGatewayExtTest(t, []*localmodel.AIModel{{
		Name: "gpt-4o-stream", DisplayName: "GPT-4o Stream", Provider: localmodel.AIProviderOpenAI,
		APIKey: "stub-up-key", BaseURL: upstream.URL, Capabilities: []string{"chat", "tools", "vision"},
		Status: localmodel.AIModelStatusEnabled,
	}}, nil)

	payload := `{
		"model": "gpt-4o-stream",
		"stream": true,
		"tool_choice": "auto",
		"messages": [{"role":"user","content":[{"type":"text","text":"inspect"},{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}]}],
		"tools": [{"type":"function","function":{"name":"lookup","description":"lookup","parameters":{"type":"object","properties":{"id":{"type":"integer"}}}}}]
	}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewBufferString(payload))
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !sawImagePart {
		t.Fatal("expected multimodal image_url part forwarded to upstream")
	}
	if sawToolChoice != "auto" {
		t.Fatalf("tool_choice = %v, want auto", sawToolChoice)
	}
	if !strings.Contains(body, `"reasoning_content":"analyzing image"`) {
		t.Fatalf("expected reasoning_content SSE delta, body=%s", body)
	}
	if !strings.Contains(body, `"tool_calls":[`) || !strings.Contains(body, `"finish_reason":"tool_calls"`) {
		t.Fatalf("expected streamed tool_calls SSE and finish_reason=tool_calls, body=%s", body)
	}
}

func TestGatewayFailoverAttributionAndEmbeddingsUsage(t *testing.T) {
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"down"}`))
	}))
	defer broken.Close()

	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/v1/embeddings") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[0.1,0.2]}],"usage":{"prompt_tokens":14,"total_tokens":14}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"served by backup\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	defer healthy.Close()

	backup := &localmodel.AIModel{
		Name: "backup-model", DisplayName: "Backup", Provider: localmodel.AIProviderOpenAI,
		APIKey: "stub-k2", BaseURL: healthy.URL, Capabilities: []string{"chat", "embed"},
		Status: localmodel.AIModelStatusEnabled, CostPer1KInput: 1.0, CostPer1KOutput: 2.0, Sort: 2,
	}
	primary := &localmodel.AIModel{
		Name: "primary-model", DisplayName: "Primary", Provider: localmodel.AIProviderOpenAI,
		APIKey: "stub-k1", BaseURL: broken.URL, Capabilities: []string{"chat"},
		Status: localmodel.AIModelStatusEnabled, CostPer1KInput: 10.0, CostPer1KOutput: 20.0, Sort: 1,
		ModelConfig: map[string]any{"fallback_model_id": 1},
	}
	// Create backup first so its ID is 1, referenced by primary's fallback_model_id=1.
	engine, apiKey, db := setupGatewayExtTest(t, []*localmodel.AIModel{backup, primary}, nil)

	// 1. Failover chat call with no upstream usage -> should bill to backup-model with estimated tokens > 0.
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewBufferString(`{"model":"primary-model","messages":[{"role":"user","content":"hello failover"}]}`))
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("failover chat status = %d body=%s", w.Code, w.Body.String())
	}
	var chatResp map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &chatResp)
	if chatResp["model"] != "backup-model" {
		t.Fatalf("expected served model=backup-model, got %v", chatResp["model"])
	}
	var logs []localmodel.AIUsageLog
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		_ = db.Order("id ASC").Find(&logs).Error
		if len(logs) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(logs) != 1 || logs[0].ModelName != "backup-model" || logs[0].TotalTokens == nil || *logs[0].TotalTokens <= 0 {
		t.Fatalf("expected failover usage log attributed to backup-model with estimated tokens, got %+v", logs)
	}

	// 2. Embeddings call returns real upstream usage tokens.
	embReq := httptest.NewRequest(http.MethodPost, "/v1/embeddings", bytes.NewBufferString(`{"model":"backup-model","input":"embed me"}`))
	embReq.Header.Set("Authorization", "Bearer "+apiKey)
	embReq.Header.Set("Content-Type", "application/json")
	wEmb := httptest.NewRecorder()
	engine.ServeHTTP(wEmb, embReq)
	if wEmb.Code != http.StatusOK {
		t.Fatalf("embed status = %d body=%s", wEmb.Code, wEmb.Body.String())
	}
	if !strings.Contains(wEmb.Body.String(), `"prompt_tokens":14`) {
		t.Fatalf("expected real prompt_tokens=14 in embeddings response, body=%s", wEmb.Body.String())
	}
}

func TestGatewayResponsesAnthropicMessagesAndRerank(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/v1/rerank") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[{"index":1,"relevance_score":0.95},{"index":0,"relevance_score":0.25}]}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(strings.Join([]string{
			`data: {"choices":[{"delta":{"reasoning_content":"plan"}}]}`,
			``,
			`data: {"choices":[{"delta":{"content":"hello unified"}}]}`,
			``,
			`data: {"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":6,"total_tokens":16}}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n")))
	}))
	defer upstream.Close()

	engine, apiKey, _ := setupGatewayExtTest(t, []*localmodel.AIModel{
		{
			Name: "unified-chat", DisplayName: "Unified Chat", Provider: localmodel.AIProviderOpenAI,
			APIKey: "stub-k1", BaseURL: upstream.URL, Capabilities: []string{"chat", "tools"},
			Status: localmodel.AIModelStatusEnabled,
		},
		{
			Name: "bge-reranker", DisplayName: "BGE Reranker", Provider: localmodel.AIProviderOpenAI,
			APIKey: "stub-k2", BaseURL: upstream.URL, Capabilities: []string{"rerank"},
			Status: localmodel.AIModelStatusEnabled,
		},
	}, nil)

	// 1. OpenAI Responses API (non-streaming)
	r1 := httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewBufferString(`{"model":"unified-chat","instructions":"be brief","input":"hi"}`))
	r1.Header.Set("Authorization", "Bearer "+apiKey)
	r1.Header.Set("Content-Type", "application/json")
	w1 := httptest.NewRecorder()
	engine.ServeHTTP(w1, r1)
	if w1.Code != http.StatusOK || !strings.Contains(w1.Body.String(), `"output_text":"hello unified"`) {
		t.Fatalf("/v1/responses sync failed: code=%d body=%s", w1.Code, w1.Body.String())
	}

	// 2. OpenAI Responses API (streaming)
	r2 := httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewBufferString(`{"model":"unified-chat","input":"hi","stream":true}`))
	r2.Header.Set("Authorization", "Bearer "+apiKey)
	r2.Header.Set("Content-Type", "application/json")
	w2 := httptest.NewRecorder()
	engine.ServeHTTP(w2, r2)
	if w2.Code != http.StatusOK || !strings.Contains(w2.Body.String(), "event: response.output_text.delta") || !strings.Contains(w2.Body.String(), "event: response.completed") {
		t.Fatalf("/v1/responses stream failed: code=%d body=%s", w2.Code, w2.Body.String())
	}

	// 3. Anthropic Messages API (x-api-key auth, sync)
	r3 := httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewBufferString(`{"model":"unified-chat","max_tokens":128,"messages":[{"role":"user","content":"hi"}]}`))
	r3.Header.Set("x-api-key", apiKey)
	r3.Header.Set("Content-Type", "application/json")
	w3 := httptest.NewRecorder()
	engine.ServeHTTP(w3, r3)
	if w3.Code != http.StatusOK || !strings.Contains(w3.Body.String(), `"type":"message"`) || !strings.Contains(w3.Body.String(), `"text":"hello unified"`) {
		t.Fatalf("/v1/messages sync failed: code=%d body=%s", w3.Code, w3.Body.String())
	}

	// 4. Anthropic Messages API (streaming)
	r4 := httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewBufferString(`{"model":"unified-chat","max_tokens":128,"stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	r4.Header.Set("x-api-key", apiKey)
	r4.Header.Set("Content-Type", "application/json")
	w4 := httptest.NewRecorder()
	engine.ServeHTTP(w4, r4)
	if w4.Code != http.StatusOK || !strings.Contains(w4.Body.String(), "event: content_block_delta") || !strings.Contains(w4.Body.String(), "event: message_stop") {
		t.Fatalf("/v1/messages stream failed: code=%d body=%s", w4.Code, w4.Body.String())
	}

	// 5. Rerank API
	r5 := httptest.NewRequest(http.MethodPost, "/v1/rerank", bytes.NewBufferString(`{"model":"bge-reranker","query":"golang","documents":["irrelevant","golang concurrency"],"top_n":2,"return_documents":true}`))
	r5.Header.Set("Authorization", "Bearer "+apiKey)
	r5.Header.Set("Content-Type", "application/json")
	w5 := httptest.NewRecorder()
	engine.ServeHTTP(w5, r5)
	if w5.Code != http.StatusOK || !strings.Contains(w5.Body.String(), `"index":1`) || !strings.Contains(w5.Body.String(), `"golang concurrency"`) {
		t.Fatalf("/v1/rerank failed: code=%d body=%s", w5.Code, w5.Body.String())
	}
}
