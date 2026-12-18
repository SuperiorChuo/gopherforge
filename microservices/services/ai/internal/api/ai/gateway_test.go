package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/ai/internal/agentcore"
	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	"github.com/go-admin-kit/services/ai/internal/dao"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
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

func TestGatewayEnforcesModelAllowlistAndAgentRunOwnership(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")

	dsn := fmt.Sprintf("file:gateway-sec-%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&localmodel.AIApiKey{},
		&localmodel.AIModel{},
		&agentcore.AgentDefinition{},
		&agentcore.AgentVersion{},
		&agentcore.AgentVersionTool{},
		&agentcore.AgentSession{},
		&agentcore.AgentRun{},
		&agentcore.AgentStep{},
		&agentcore.AgentToolCall{},
		&agentcore.AgentToolApproval{},
		&agentcore.RunEvent{},
	); err != nil {
		t.Fatalf("automigrate: %v", err)
	}

	// Primary upstream fails (500); disallowed fallback upstream tracks hits.
	primarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":{"message":"primary down"}}`, http.StatusInternalServerError)
	}))
	defer primarySrv.Close()

	var disallowedFallbackHits atomic.Int32
	fallbackSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		disallowedFallbackHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"leaked fallback"}}]}`))
	}))
	defer fallbackSrv.Close()

	modelDAO := dao.NewAIModelDAO(db)
	disallowedModel := &localmodel.AIModel{
		Name:         "expensive-secret-model",
		Provider:     "openai",
		BaseURL:      fallbackSrv.URL,
		APIKey:       "test-key",
		Status:       localmodel.AIModelStatusEnabled,
		Capabilities: []string{localmodel.AIOperationChat, localmodel.AIOperationEmbed},
		Sort:         2,
	}
	if err := modelDAO.Create(context.Background(), disallowedModel); err != nil {
		t.Fatalf("create disallowed model: %v", err)
	}
	allowedModel := &localmodel.AIModel{
		Name:         "allowed-chat",
		Provider:     "openai",
		BaseURL:      primarySrv.URL,
		APIKey:       "test-key",
		Status:       localmodel.AIModelStatusEnabled,
		Capabilities: []string{localmodel.AIOperationChat},
		ModelConfig:  map[string]any{"fallback_model_ids": []any{float64(disallowedModel.ID)}},
		Sort:         1,
	}
	if err := modelDAO.Create(context.Background(), allowedModel); err != nil {
		t.Fatalf("create allowed model: %v", err)
	}

	modelSvc := aisvc.NewAIModelService(modelDAO, nil)
	gwSvc := aisvc.NewGatewayService(db, nil)
	stub := &stubGatewayProvider{}
	routerSvc := aisvc.NewModelRouter(modelSvc, aiclient.Providers{Chat: stub, Embed: stub})

	repo := agentcore.NewRepository(db)
	agentSvc := agentcore.NewService(repo, handlerModelPort{}, agentcore.NewToolRegistry())
	ctxT1 := tenant.WithContext(context.Background(), 1)

	agent1, err := agentSvc.CreateDefinition(ctxT1, 7, agentcore.CreateDefinitionInput{AgentKey: "agent_one", Name: "Agent 1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agentSvc.PublishVersion(ctxT1, agent1.ID, 7, agentcore.PublishVersionInput{Instructions: "a1", ModelID: allowedModel.ID, MaxSteps: 4, TimeoutSeconds: 30}); err != nil {
		t.Fatal(err)
	}
	agent2, err := agentSvc.CreateDefinition(ctxT1, 7, agentcore.CreateDefinitionInput{AgentKey: "agent_two", Name: "Agent 2"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agentSvc.PublishVersion(ctxT1, agent2.ID, 7, agentcore.PublishVersionInput{Instructions: "a2", ModelID: allowedModel.ID, MaxSteps: 4, TimeoutSeconds: 30}); err != nil {
		t.Fatal(err)
	}

	ownRunA1, err := agentSvc.CreateRun(ctxT1, agent1.ID, 7, agentcore.CreateRunInput{Input: "mine-a1", IdempotencyKey: "gw-own-a1"})
	if err != nil {
		t.Fatal(err)
	}
	ownRunA2, err := agentSvc.CreateRun(ctxT1, agent2.ID, 7, agentcore.CreateRunInput{Input: "mine-a2", IdempotencyKey: "gw-own-a2"})
	if err != nil {
		t.Fatal(err)
	}
	otherUserRunA1, err := agentSvc.CreateRun(ctxT1, agent1.ID, 8, agentcore.CreateRunInput{Input: "other-user-a1", IdempotencyKey: "gw-other-a1"})
	if err != nil {
		t.Fatal(err)
	}

	restrictedKey, err := gwSvc.CreateKey(context.Background(), 1, 7, aisvc.CreateGatewayKeyRequest{
		Name:          "restricted",
		Scopes:        "chat,embeddings,models,agents",
		AllowedModels: []string{"allowed-chat"},
		AllowedAgents: []uint64{agent1.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	ownerlessKey, err := gwSvc.CreateKey(context.Background(), 1, 0, aisvc.CreateGatewayKeyRequest{
		Name:   "ownerless",
		Scopes: "agents",
	})
	if err != nil {
		t.Fatal(err)
	}

	h := NewHandler(func(context.Context) StatusInfo {
		return StatusInfo{Configured: true, Provider: "openai", ChatModel: "legacy-chat", EmbedModel: "text-embedding-3-small"}
	}, aisvc.ChatService{}, aisvc.KnowledgeService{}, aisvc.InsightService{})
	h.SetModelService(modelSvc)
	h.SetModelRouter(routerSvc)
	h.SetGatewayService(gwSvc)
	h.SetAgentService(agentSvc)

	r := gin.New()
	r.POST("/v1/chat/completions", h.GatewayChatCompletions)
	r.POST("/v1/embeddings", h.GatewayEmbeddings)
	r.POST("/v1/agents/:id/runs", h.GatewayCreateAgentRun)
	r.GET("/v1/agents/runs/:run_id", h.GatewayGetAgentRun)

	// 1. Embeddings with empty model must NOT bypass AllowedModels (only "allowed-chat" is allowed, no embed model allowed).
	req := httptest.NewRequest(http.MethodPost, "/v1/embeddings", bytes.NewBufferString(`{"input":"hello"}`))
	req.Header.Set("Authorization", "Bearer "+restrictedKey.PlaintextKey)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("embeddings with empty model = %d %s, want 403", rec.Code, rec.Body.String())
	}

	// 2. Embeddings with numeric ID of disallowed model must be rejected (403).
	req = httptest.NewRequest(http.MethodPost, "/v1/embeddings", bytes.NewBufferString(fmt.Sprintf(`{"model":"%d","input":"hello"}`, disallowedModel.ID)))
	req.Header.Set("Authorization", "Bearer "+restrictedKey.PlaintextKey)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("embeddings with numeric disallowed ID = %d %s, want 403", rec.Code, rec.Body.String())
	}

	// 3. Chat with disallowed fallback: primary fails -> MUST NOT fail over to disallowed fallback model.
	req = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewBufferString(`{"model":"allowed-chat","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer "+restrictedKey.PlaintextKey)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("chat with failing primary & disallowed fallback = %d %s, want 502", rec.Code, rec.Body.String())
	}
	if disallowedFallbackHits.Load() != 0 {
		t.Fatalf("disallowed fallback model was hit %d times, want 0", disallowedFallbackHits.Load())
	}

	// 4. Legacy-only router: empty model resolves to legacy status model not in AllowedModels -> 403.
	legacyHandler := NewHandler(func(context.Context) StatusInfo {
		return StatusInfo{Configured: true, Provider: "openai", ChatModel: "legacy-disallowed-chat", EmbedModel: "legacy-disallowed-embed"}
	}, aisvc.ChatService{}, aisvc.KnowledgeService{}, aisvc.InsightService{})
	legacyHandler.SetModelRouter(aisvc.NewModelRouter(nil, aiclient.Providers{Chat: stub, Embed: stub}))
	legacyHandler.SetGatewayService(gwSvc)
	legacyRouter := gin.New()
	legacyRouter.POST("/v1/chat/completions", legacyHandler.GatewayChatCompletions)
	legacyRouter.POST("/v1/embeddings", legacyHandler.GatewayEmbeddings)

	for _, tc := range []struct {
		path string
		body string
	}{
		{"/v1/chat/completions", `{"messages":[{"role":"user","content":"hi"}]}`},
		{"/v1/embeddings", `{"input":"hi"}`},
	} {
		req = httptest.NewRequest(http.MethodPost, tc.path, bytes.NewBufferString(tc.body))
		req.Header.Set("Authorization", "Bearer "+restrictedKey.PlaintextKey)
		rec = httptest.NewRecorder()
		legacyRouter.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("legacy %s with empty model = %d %s, want 403", tc.path, rec.Code, rec.Body.String())
		}
	}

	// 5. GatewayGetAgentRun: cannot read another user's run in same tenant (404).
	req = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/v1/agents/runs/%d", otherUserRunA1.Run.ID), nil)
	req.Header.Set("Authorization", "Bearer "+restrictedKey.PlaintextKey)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("cross-user GatewayGetAgentRun = %d %s, want 404", rec.Code, rec.Body.String())
	}

	// 6. GatewayGetAgentRun: cannot read own run belonging to a disallowed agent (403).
	req = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/v1/agents/runs/%d", ownRunA2.Run.ID), nil)
	req.Header.Set("Authorization", "Bearer "+restrictedKey.PlaintextKey)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("disallowed-agent GatewayGetAgentRun = %d %s, want 403", rec.Code, rec.Body.String())
	}

	// 7. GatewayGetAgentRun: CAN read own run on allowed agent (200).
	req = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/v1/agents/runs/%d", ownRunA1.Run.ID), nil)
	req.Header.Set("Authorization", "Bearer "+restrictedKey.PlaintextKey)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("authorized GatewayGetAgentRun = %d %s, want 200", rec.Code, rec.Body.String())
	}

	// 8. GatewayCreateAgentRun & GatewayGetAgentRun with ownerless key (UserID==0) must fail closed (403).
	req = httptest.NewRequest(http.MethodPost, fmt.Sprintf("/v1/agents/%d/runs", agent1.ID), bytes.NewBufferString(`{"input":"hi"}`))
	req.Header.Set("Authorization", "Bearer "+ownerlessKey.PlaintextKey)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("ownerless key create run = %d %s, want 403", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/v1/agents/runs/%d", ownRunA1.Run.ID), nil)
	req.Header.Set("Authorization", "Bearer "+ownerlessKey.PlaintextKey)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("ownerless key get run = %d %s, want 403", rec.Code, rec.Body.String())
	}
}
