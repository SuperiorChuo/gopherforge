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
	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	"gorm.io/gorm"
)

type stubVisionBotProvider struct {
	lastMsgs []aiclient.ChatMessage
	chunks   []string
}

func (p *stubVisionBotProvider) Name() string { return "stub-vision" }

func (p *stubVisionBotProvider) Chat(_ context.Context, msgs []aiclient.ChatMessage, onDelta func(aiclient.ChatDelta) error) error {
	p.lastMsgs = append([]aiclient.ChatMessage(nil), msgs...)
	for _, c := range p.chunks {
		if err := onDelta(aiclient.ChatDelta{Content: c}); err != nil {
			return err
		}
	}
	return onDelta(aiclient.ChatDelta{
		Done:  true,
		Usage: &aiclient.Usage{PromptTokens: 12, CompletionTokens: 8, TotalTokens: 20},
	})
}

func (p *stubVisionBotProvider) Embed(context.Context, []string) ([][]float32, error) {
	return nil, nil
}

func (p *stubVisionBotProvider) GenerateImage(context.Context, string, aiclient.ImageOptions) (aiclient.ImageResult, error) {
	return aiclient.ImageResult{}, nil
}

func TestInternalBotCompleteAuthStreamAndVision(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("AI_INTERNAL_TOKEN", "im-secret-token")

	dsn := fmt.Sprintf("file:internal-bot-%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&localmodel.AIConversation{}, &localmodel.AIMessage{}, &localmodel.AIDocument{}, &localmodel.AIDocumentChunk{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	prov := &stubVisionBotProvider{chunks: []string{"您好，", "已识别到您的报错截图。"}}
	chatSvc := aisvc.NewChatServiceWithDB(db, aiclient.Providers{Chat: prov})
	kbSvc := aisvc.NewKnowledgeServiceWithDB(db, aiclient.Providers{Chat: prov})
	insightSvc := aisvc.NewInsightServiceWithDB(db, aiclient.Providers{Chat: prov})

	h := NewHandler(func(context.Context) StatusInfo {
		return StatusInfo{Configured: true, Provider: "stub-vision", ChatModel: "gpt-4o-mini"}
	}, chatSvc, kbSvc, insightSvc)

	r := gin.New()
	r.POST("/api/v1/ai/internal/bot/complete", h.InternalBotComplete)
	r.POST("/api/v1/ai/compose", h.Compose)

	// 1. Missing/invalid internal token returns 401
	wUnauth := httptest.NewRecorder()
	reqUnauth := httptest.NewRequest(http.MethodPost, "/api/v1/ai/internal/bot/complete",
		bytes.NewBufferString(`{"messages":[{"role":"user","content":"hi"}]}`))
	reqUnauth.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wUnauth, reqUnauth)
	if wUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d, want 401", wUnauth.Code)
	}

	// 2. Non-streaming JSON + Vision image payload
	imgURI := "data:image/png;base64,iVBORw0KGgo="
	bodyJSON := fmt.Sprintf(`{"tenant_id":1,"system":"客服提示","messages":[{"role":"user","content":"看这张图","images":[%q]}],"stream":false}`, imgURI)
	reqJSON := httptest.NewRequest(http.MethodPost, "/api/v1/ai/internal/bot/complete", bytes.NewBufferString(bodyJSON))
	reqJSON.Header.Set("Content-Type", "application/json")
	reqJSON.Header.Set("X-Internal-Token", "im-secret-token")
	wJSON := httptest.NewRecorder()
	r.ServeHTTP(wJSON, reqJSON)
	if wJSON.Code != http.StatusOK {
		t.Fatalf("json status = %d body=%s", wJSON.Code, wJSON.Body.String())
	}
	var env struct {
		Code int `json:"code"`
		Data struct {
			Content string `json:"content"`
		} `json:"data"`
	}
	if err := json.Unmarshal(wJSON.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode json resp: %v", err)
	}
	if env.Data.Content != "您好，已识别到您的报错截图。" {
		t.Fatalf("unexpected content: %q", env.Data.Content)
	}
	if len(prov.lastMsgs) != 2 || len(prov.lastMsgs[1].Images) != 1 || prov.lastMsgs[1].Images[0] != imgURI {
		t.Fatalf("vision images not forwarded to provider: %+v", prov.lastMsgs)
	}

	// 3. Streaming SSE mode
	reqSSE := httptest.NewRequest(http.MethodPost, "/api/v1/ai/internal/bot/complete",
		bytes.NewBufferString(`{"tenant_id":1,"messages":[{"role":"user","content":"流式测试"}],"stream":true}`))
	reqSSE.Header.Set("Content-Type", "application/json")
	reqSSE.Header.Set("X-Internal-Token", "im-secret-token")
	wSSE := httptest.NewRecorder()
	r.ServeHTTP(wSSE, reqSSE)
	if wSSE.Code != http.StatusOK {
		t.Fatalf("sse status = %d body=%s", wSSE.Code, wSSE.Body.String())
	}
	sseBody := wSSE.Body.String()
	if !strings.Contains(sseBody, `"type":"delta"`) || !strings.Contains(sseBody, `"type":"done"`) {
		t.Fatalf("expected delta + done SSE events, got: %s", sseBody)
	}

	// 4. Compose with kind=kb_faq uses FAQ system prompt
	prov.chunks = []string{`{"title":"退款周期说明","content":"原路退回1-3个工作日"}`}
	reqFAQ := httptest.NewRequest(http.MethodPost, "/api/v1/ai/compose",
		bytes.NewBufferString(`{"kind":"kb_faq","prompt":"退款要多久"}`))
	reqFAQ.Header.Set("Content-Type", "application/json")
	wFAQ := httptest.NewRecorder()
	r.ServeHTTP(wFAQ, reqFAQ)
	if wFAQ.Code != http.StatusOK {
		t.Fatalf("compose kb_faq status = %d body=%s", wFAQ.Code, wFAQ.Body.String())
	}
	if len(prov.lastMsgs) == 0 || !strings.Contains(prov.lastMsgs[0].Content, "知识库") {
		t.Fatalf("expected kb_faq system prompt, got: %+v", prov.lastMsgs)
	}
}
