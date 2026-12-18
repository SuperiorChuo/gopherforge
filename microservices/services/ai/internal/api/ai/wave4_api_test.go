package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/ai/internal/agentcore"
	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type wave4ReasoningProvider struct{}

func (p *wave4ReasoningProvider) Chat(_ context.Context, msgs []aiclient.ChatMessage, onDelta func(aiclient.ChatDelta) error) error {
	last := ""
	if len(msgs) > 0 {
		last = msgs[len(msgs)-1].Content
	}
	if err := onDelta(aiclient.ChatDelta{Reasoning: "step-by-step reasoning"}); err != nil {
		return err
	}
	if err := onDelta(aiclient.ChatDelta{Content: "answer for: " + last}); err != nil {
		return err
	}
	return onDelta(aiclient.ChatDelta{Done: true, Usage: &aiclient.Usage{PromptTokens: 10, CompletionTokens: 8, TotalTokens: 18}})
}
func (p *wave4ReasoningProvider) Embed(context.Context, []string) ([][]float32, error) { return nil, nil }
func (p *wave4ReasoningProvider) GenerateImage(context.Context, string, aiclient.ImageOptions) (aiclient.ImageResult, error) {
	return aiclient.ImageResult{}, nil
}
func (p *wave4ReasoningProvider) Name() string { return "wave4-reasoning-stub" }

type wave4StubModelPort struct{}

func (m *wave4StubModelPort) Validate(context.Context, uint64, bool) error { return nil }
func (m *wave4StubModelPort) Complete(context.Context, agentcore.ModelRequest) (agentcore.ModelResponse, error) {
	return agentcore.ModelResponse{Content: "a2a ok"}, nil
}

func TestWave4ChatReasoningFeedbackEditRegenerate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dsn := fmt.Sprintf("file:wave4-chat-%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&localmodel.AIConversation{}, &localmodel.AIMessage{}, &localmodel.AIMessageFeedback{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}

	prov := &wave4ReasoningProvider{}
	chatSvc := aisvc.NewChatServiceWithDB(db, aiclient.Providers{Chat: prov})
	kbSvc := aisvc.NewKnowledgeServiceWithDB(db, aiclient.Providers{Chat: prov})
	insSvc := aisvc.NewInsightServiceWithDB(db, aiclient.Providers{Chat: prov})
	h := NewHandler(func(context.Context) StatusInfo {
		return StatusInfo{Configured: true, Provider: "openai", ChatModel: "stub-r1"}
	}, chatSvc, kbSvc, insSvc)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_id", uint(42))
		c.Request = c.Request.WithContext(tenant.WithContext(c.Request.Context(), 1))
		c.Next()
	})
	r.POST("/api/v1/ai/chat", h.Chat)
	r.POST("/api/v1/ai/conversations/:id/messages/:msg_id/feedback", h.SubmitMessageFeedback)
	r.POST("/api/v1/ai/conversations/:id/messages/:msg_id/edit", h.EditConversationMessage)
	r.POST("/api/v1/ai/conversations/:id/regenerate", h.RegenerateConversation)

	// 1. Chat with attachment emits reasoning + delta + done SSE events.
	chatPayload := `{"message":"explain","attachments":[{"name":"doc.txt","content":"hello world"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ai/chat", strings.NewReader(chatPayload))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, `"type":"reasoning"`) || !strings.Contains(body, `"step-by-step reasoning"`) || !strings.Contains(body, `hello world`) {
		t.Fatalf("expected reasoning + attachment in SSE stream, got code=%d body=%s", w.Code, body)
	}

	// Extract conversation_id and assistant message_id.
	var convID, assistantMsgID uint
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var ev struct {
			Type           string `json:"type"`
			ConversationID uint   `json:"conversation_id"`
			MessageID      uint   `json:"message_id"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err == nil && ev.Type == "done" {
			convID = ev.ConversationID
			assistantMsgID = ev.MessageID
		}
	}
	if convID == 0 || assistantMsgID == 0 {
		t.Fatalf("failed to parse done event from SSE: %s", body)
	}

	// 2. Submit thumbs-up feedback on assistant message.
	fbReq := httptest.NewRequest(
		http.MethodPost,
		fmt.Sprintf("/api/v1/ai/conversations/%d/messages/%d/feedback", convID, assistantMsgID),
		strings.NewReader(`{"rating":"up","comment":"clear explanation"}`),
	)
	fbReq.Header.Set("Content-Type", "application/json")
	fbW := httptest.NewRecorder()
	r.ServeHTTP(fbW, fbReq)
	if fbW.Code != http.StatusOK || !strings.Contains(fbW.Body.String(), `"rating":"up"`) {
		t.Fatalf("feedback failed: code=%d body=%s", fbW.Code, fbW.Body.String())
	}

	// 3. Regenerate latest reply.
	regenReq := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/ai/conversations/%d/regenerate", convID), strings.NewReader(`{}`))
	regenReq.Header.Set("Content-Type", "application/json")
	regenW := httptest.NewRecorder()
	r.ServeHTTP(regenW, regenReq)
	if regenW.Code != http.StatusOK || !strings.Contains(regenW.Body.String(), `"type":"done"`) {
		t.Fatalf("regenerate failed: code=%d body=%s", regenW.Code, regenW.Body.String())
	}

	// 4. Edit the user message and re-stream.
	var userMsg localmodel.AIMessage
	if err := db.Where("conversation_id = ? AND role = ?", convID, "user").First(&userMsg).Error; err != nil {
		t.Fatalf("find user msg: %v", err)
	}
	editReq := httptest.NewRequest(
		http.MethodPost,
		fmt.Sprintf("/api/v1/ai/conversations/%d/messages/%d/edit", convID, userMsg.ID),
		strings.NewReader(`{"message":"edited prompt"}`),
	)
	editReq.Header.Set("Content-Type", "application/json")
	editW := httptest.NewRecorder()
	r.ServeHTTP(editW, editReq)
	if editW.Code != http.StatusOK || !strings.Contains(editW.Body.String(), `edited prompt`) {
		t.Fatalf("edit message failed: code=%d body=%s", editW.Code, editW.Body.String())
	}
}

func TestWave4A2AAgentCardAndJSONRPC(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dsn := fmt.Sprintf("file:wave4-a2a-%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)

	repo := agentcore.NewRepository(db)
	if err := repo.AutoMigrateForTest(); err != nil {
		t.Fatalf("automigrate agentcore: %v", err)
	}
	if err := db.AutoMigrate(&localmodel.AIApiKey{}); err != nil {
		t.Fatalf("automigrate api key: %v", err)
	}

	tools := agentcore.NewToolRegistry()
	_ = tools.Register(agentcore.ToolDefinition{
		Schema:      agentcore.ToolSpecSchema,
		Name:        "ping_read",
		Description: "ping",
		ReadOnly:    true,
		TimeoutMS:   1000,
		InputSchema: agentcore.MustJSONValue(map[string]any{"type": "object"}),
	}, func(_ context.Context, _ agentcore.JSONValue) (agentcore.JSONValue, error) {
		return agentcore.JSONValue(`{"pong":true}`), nil
	})
	agentSvc := agentcore.NewService(repo, &wave4StubModelPort{}, tools)
	gwSvc := aisvc.NewGatewayService(db, nil)

	ctx := tenant.WithContext(context.Background(), 1)
	def, err := agentSvc.CreateDefinition(ctx, 1, agentcore.CreateDefinitionInput{
		AgentKey: "a2a_agent", Name: "A2A Agent", Description: "Interoperable agent",
	})
	if err != nil {
		t.Fatalf("create def: %v", err)
	}
	if _, err := agentSvc.PublishVersion(ctx, def.ID, 1, agentcore.PublishVersionInput{
		Instructions: "Respond via A2A",
		ModelID:      1,
		Tools:        []string{"ping_read"},
	}); err != nil {
		t.Fatalf("publish version: %v", err)
	}

	createdKey, err := gwSvc.CreateKey(ctx, 1, 1, aisvc.CreateGatewayKeyRequest{
		Name:          "stub-a2a-client",
		Scopes:        "agents",
		AllowedAgents: []uint64{def.ID},
	})
	if err != nil {
		t.Fatalf("create gateway key: %v", err)
	}

	h := NewHandler(func(context.Context) StatusInfo { return StatusInfo{Configured: true} }, aisvc.ChatService{}, aisvc.KnowledgeService{}, aisvc.InsightService{})
	h.SetAgentService(agentSvc)
	h.SetGatewayService(gwSvc)

	r := gin.New()
	r.GET("/api/v1/ai/gateway/v1/a2a/agents/:id/agent-card.json", h.GatewayGetAgentCard)
	r.POST("/api/v1/ai/gateway/v1/a2a/agents/:id", h.GatewayA2ARPC)

	// 1. Fetch A2A Agent Card.
	cardReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/ai/gateway/v1/a2a/agents/%d/agent-card.json", def.ID), nil)
	cardReq.Header.Set("Authorization", "Bearer "+createdKey.PlaintextKey)
	cardW := httptest.NewRecorder()
	r.ServeHTTP(cardW, cardReq)
	if cardW.Code != http.StatusOK {
		t.Fatalf("agent card failed: code=%d body=%s", cardW.Code, cardW.Body.String())
	}
	var card A2AAgentCard
	if err := json.Unmarshal(cardW.Body.Bytes(), &card); err != nil {
		t.Fatalf("decode agent card: %v", err)
	}
	if card.Name != "A2A Agent" || card.Version != "v1" || len(card.Skills) < 2 {
		t.Fatalf("unexpected agent card: %+v", card)
	}

	// 2. JSON-RPC tasks/send.
	sendBody := map[string]any{
		"jsonrpc": "2.0",
		"id":      "req-1",
		"method":  "tasks/send",
		"params": map[string]any{
			"id": "ext-task-1",
			"message": map[string]any{
				"role":  "user",
				"parts": []map[string]any{{"type": "text", "text": "hello via a2a"}},
			},
		},
	}
	rawSend, _ := json.Marshal(sendBody)
	sendReq := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/ai/gateway/v1/a2a/agents/%d", def.ID), bytes.NewReader(rawSend))
	sendReq.Header.Set("Authorization", "Bearer "+createdKey.PlaintextKey)
	sendReq.Header.Set("Content-Type", "application/json")
	sendW := httptest.NewRecorder()
	r.ServeHTTP(sendW, sendReq)
	if sendW.Code != http.StatusOK {
		t.Fatalf("tasks/send failed: code=%d body=%s", sendW.Code, sendW.Body.String())
	}
	var sendResp struct {
		Result struct {
			ID     string `json:"id"`
			Status struct {
				State string `json:"state"`
			} `json:"status"`
		} `json:"result"`
	}
	if err := json.Unmarshal(sendW.Body.Bytes(), &sendResp); err != nil || sendResp.Result.ID == "" || sendResp.Result.Status.State != "submitted" {
		t.Fatalf("unexpected tasks/send response: %s", sendW.Body.String())
	}

	// 3. JSON-RPC tasks/get & tasks/cancel.
	for _, method := range []string{"tasks/get", "tasks/cancel"} {
		rpcPayload, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      method,
			"method":  method,
			"params":  map[string]any{"id": sendResp.Result.ID},
		})
		rpcReq := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/ai/gateway/v1/a2a/agents/%d", def.ID), bytes.NewReader(rpcPayload))
		rpcReq.Header.Set("Authorization", "Bearer "+createdKey.PlaintextKey)
		rpcReq.Header.Set("Content-Type", "application/json")
		rpcW := httptest.NewRecorder()
		r.ServeHTTP(rpcW, rpcReq)
		if rpcW.Code != http.StatusOK || strings.Contains(rpcW.Body.String(), `"error"`) {
			t.Fatalf("%s failed: code=%d body=%s", method, rpcW.Code, rpcW.Body.String())
		}
		if method == "tasks/cancel" && !strings.Contains(rpcW.Body.String(), `"state":"canceled"`) {
			t.Fatalf("expected canceled state, got %s", rpcW.Body.String())
		}
	}
}
