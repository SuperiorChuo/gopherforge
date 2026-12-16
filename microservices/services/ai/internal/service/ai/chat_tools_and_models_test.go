package ai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/go-admin-kit/services/ai/internal/agentadapter"
	"github.com/go-admin-kit/services/ai/internal/agentcore"
	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	"github.com/go-admin-kit/services/ai/internal/dao"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

// 1x1 valid PNG pixel
var samplePNGBytes = []byte{
	0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
	0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4,
	0x89, 0x00, 0x00, 0x00, 0x0A, 0x49, 0x44, 0x41,
	0x54, 0x78, 0x9C, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0D, 0x0A, 0x2D, 0xB4, 0x00,
	0x00, 0x00, 0x00, 0x49, 0x45, 0x4E, 0x44, 0xAE,
	0x42, 0x60, 0x82,
}

func openTestAIDB(t *testing.T, name string) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", name, time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&localmodel.AIModel{},
		&localmodel.AIConversation{},
		&localmodel.AIMessage{},
		&localmodel.AIGeneratedImage{},
	); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return db
}

func TestModelDiscoverAndBatchImportHybrid(t *testing.T) {
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")
	db := openTestAIDB(t, "model-discover-batch")
	svc := NewAIModelService(dao.NewAIModelDAO(db), nil)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-upstream-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o"},{"id":"dall-e-3"}]}`))
	}))
	defer upstream.Close()

	// Seed one existing model with credentials so discover can reuse ModelID.
	seed := &localmodel.AIModel{
		Name:         "gpt-4o",
		DisplayName:  "GPT-4o",
		Provider:     "openai",
		APIKey:       "test-upstream-key",
		BaseURL:      upstream.URL,
		Capabilities: []string{"chat"},
		Status:       localmodel.AIModelStatusEnabled,
	}
	if err := svc.CreateModel(context.Background(), seed); err != nil {
		t.Fatalf("CreateModel seed: %v", err)
	}

	discovered, err := svc.DiscoverUpstreamModels(context.Background(), DiscoverModelsRequest{
		ModelID: seed.ID,
	})
	if err != nil {
		t.Fatalf("DiscoverUpstreamModels() error = %v", err)
	}
	if discovered.Total != 2 {
		t.Fatalf("discovered total = %d, want 2", discovered.Total)
	}

	foundExisting := false
	for _, m := range discovered.Models {
		if m.ID == "gpt-4o" && m.AlreadyConfigured && m.ConfiguredID == seed.ID {
			foundExisting = true
		}
	}
	if !foundExisting {
		t.Fatalf("expected gpt-4o marked already_configured, got %+v", discovered.Models)
	}

	// Batch import with mixed statuses (dall-e-3 enabled, custom-disabled disabled) and skip existing.
	disabled := 0
	enabled := 1
	batchRes, err := svc.BatchImportModels(context.Background(), BatchImportModelsRequest{
		SourceModelID:  seed.ID,
		UpdateExisting: false,
		Models: []BatchImportModelItem{
			{Name: "gpt-4o", Capabilities: []string{"chat", "image", "tools"}, Status: &enabled},
			{Name: "dall-e-3", DisplayName: "DALL-E 3", Capabilities: []string{"image"}, Status: &enabled},
			{Name: "draft-model", DisplayName: "Draft", Capabilities: []string{"chat"}, Status: &disabled},
		},
	})
	if err != nil {
		t.Fatalf("BatchImportModels() error = %v", err)
	}
	if batchRes.Created != 2 || batchRes.Skipped != 1 || batchRes.Updated != 0 {
		t.Fatalf("batchRes = %+v, want created=2 skipped=1 updated=0", batchRes)
	}

	// Re-import with UpdateExisting=true to upgrade gpt-4o to hybrid capabilities.
	batchRes2, err := svc.BatchImportModels(context.Background(), BatchImportModelsRequest{
		SourceModelID:  seed.ID,
		UpdateExisting: true,
		Models: []BatchImportModelItem{
			{Name: "gpt-4o", DisplayName: "GPT-4o Hybrid", Capabilities: []string{"chat", "image", "code", "tools"}, Status: &enabled},
		},
	})
	if err != nil {
		t.Fatalf("BatchImportModels update error = %v", err)
	}
	if batchRes2.Updated != 1 {
		t.Fatalf("batchRes2 = %+v, want updated=1", batchRes2)
	}

	router := NewModelRouter(svc, aiclient.Providers{})
	summary := router.SummarizeActiveModels(context.Background())
	if !summary.HybridMode || summary.ChatModel != "gpt-4o" || summary.ImageModel == "" {
		t.Fatalf("unexpected hybrid summary = %+v", summary)
	}
}

func TestImageStoreSaveAndTenantIsolation(t *testing.T) {
	db := openTestAIDB(t, "image-store")
	store := NewImageStore(db)

	ctxTenant1 := tenant.WithContext(context.Background(), 1)
	ctxTenant2 := tenant.WithContext(context.Background(), 2)

	b64 := base64.StdEncoding.EncodeToString(samplePNGBytes)
	urlPath, err := store.SaveFromBase64(ctxTenant1, 10, 5, "dall-e-3", "orange cat", b64)
	if err != nil {
		t.Fatalf("SaveFromBase64() error = %v", err)
	}
	if !strings.HasPrefix(urlPath, "/api/v1/ai/images/") {
		t.Fatalf("unexpected image url = %q", urlPath)
	}
	id := strings.TrimPrefix(urlPath, "/api/v1/ai/images/")

	img, err := store.GetImage(ctxTenant1, id)
	if err != nil {
		t.Fatalf("GetImage(tenant1) error = %v", err)
	}
	if img.MimeType != "image/png" || len(img.Data) != len(samplePNGBytes) {
		t.Fatalf("unexpected stored image mime=%q len=%d", img.MimeType, len(img.Data))
	}
	if _, err := store.GetImage(ctxTenant2, id); err != ErrImageNotFound {
		t.Fatalf("cross-tenant GetImage() err = %v, want ErrImageNotFound", err)
	}
	if _, err := store.SaveFromBase64(ctxTenant1, 10, 5, "m", "p", base64.StdEncoding.EncodeToString([]byte("<script>alert(1)</script>"))); err == nil {
		t.Fatalf("expected non-image payload to be rejected")
	}
}

type mockToolStreamingProvider struct {
	toolRounds atomic.Int32
	plainCalls atomic.Int32
	failTools  bool
}

func (m *mockToolStreamingProvider) Name() string { return "openai" }

func (m *mockToolStreamingProvider) Chat(_ context.Context, _ []aiclient.ChatMessage, onDelta func(aiclient.ChatDelta) error) error {
	m.plainCalls.Add(1)
	_ = onDelta(aiclient.ChatDelta{Content: "plain fallback reply"})
	return onDelta(aiclient.ChatDelta{Done: true, Usage: &aiclient.Usage{PromptTokens: 5, CompletionTokens: 3, TotalTokens: 8}})
}

func (m *mockToolStreamingProvider) Embed(_ context.Context, _ []string) ([][]float32, error) {
	return nil, nil
}

func (m *mockToolStreamingProvider) GenerateImage(_ context.Context, _ string, _ aiclient.ImageOptions) (aiclient.ImageResult, error) {
	return aiclient.ImageResult{}, nil
}

func (m *mockToolStreamingProvider) StreamTools(_ context.Context, req aiclient.ToolChatRequest, onDelta func(aiclient.ToolChatDelta) error) (aiclient.ToolChatResponse, error) {
	if m.failTools {
		return aiclient.ToolChatResponse{}, fmt.Errorf("openai api status 400: model does not support tools")
	}
	round := m.toolRounds.Add(1)
	if round == 1 {
		return aiclient.ToolChatResponse{
			ToolCalls: []aiclient.ToolCall{
				{
					ID:        "call_calc_1",
					Name:      "calculate",
					Arguments: json.RawMessage(`{"expression":"21 * 2"}`),
				},
				{
					ID:        "call_img_1",
					Name:      "generate_image",
					Arguments: json.RawMessage(`{"prompt":"cute orange cat"}`),
				},
			},
			Usage: aiclient.Usage{PromptTokens: 20, CompletionTokens: 10, TotalTokens: 30},
		}, nil
	}
	// Round 2: intentionally omit the image URL from prose to test automatic Markdown image persistence!
	reply := "计算结果是 42，并且已经为你生成了一只可爱的小橘猫。"
	_ = onDelta(aiclient.ToolChatDelta{Content: reply})
	return aiclient.ToolChatResponse{
		Content: reply,
		Usage:   aiclient.Usage{PromptTokens: 40, CompletionTokens: 15, TotalTokens: 55},
	}, nil
}

func TestChatServiceStreamingToolsFallbackAndDirectImageMode(t *testing.T) {
	db := openTestAIDB(t, "chat-tools")
	ctx := tenant.WithContext(context.Background(), 1)

	reg := agentcore.NewToolRegistry()
	if err := agentadapter.RegisterCalculator(reg); err != nil {
		t.Fatalf("RegisterCalculator: %v", err)
	}
	genFn := func(_ context.Context, in agentadapter.GenerateImageToolInput) (agentadapter.GenerateImageToolResult, error) {
		return agentadapter.GenerateImageToolResult{
			Model: "dall-e-3",
			Images: []agentadapter.GeneratedImageItem{
				{URL: "/api/v1/ai/images/cat123", Prompt: in.Prompt, Model: "dall-e-3", Size: in.Size},
			},
		}, nil
	}
	if err := agentadapter.RegisterGenerateImage(reg, genFn); err != nil {
		t.Fatalf("RegisterGenerateImage: %v", err)
	}

	// 1. Streaming tool loop with calculate + generate_image
	provider := &mockToolStreamingProvider{}
	chatSvc := NewChatServiceWithDB(db, aiclient.Providers{Chat: provider})
	chatSvc.SetToolRegistry(reg)
	chatSvc.SetImageGenerator(genFn)

	var seenTypes []string
	var streamedText strings.Builder
	res, err := chatSvc.StreamChatWithEvents(ctx, ChatRequest{
		UserID:      1,
		Message:     "算一下 21*2 并画一只橘猫",
		Mode:        "hybrid",
		EnableTools: true,
	}, func(ev ChatStreamEvent) error {
		seenTypes = append(seenTypes, ev.Type)
		if ev.Type == "delta" && !ev.Done {
			streamedText.WriteString(ev.Content)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("StreamChatWithEvents() error = %v", err)
	}
	if len(res.ToolCalls) != 2 {
		t.Fatalf("len(ToolCalls) = %d, want 2", len(res.ToolCalls))
	}
	if res.ImageCount != 1 {
		t.Fatalf("ImageCount = %d, want 1", res.ImageCount)
	}
	if res.Usage == nil || res.Usage.TotalTokens != 85 {
		t.Fatalf("accumulated usage = %+v, want total=85", res.Usage)
	}
	if !strings.Contains(streamedText.String(), "![生成的图片](/api/v1/ai/images/cat123)") {
		t.Fatalf("expected auto-embedded markdown image in streamed text, got %q", streamedText.String())
	}

	// 2. Fallback to plain chat when upstream rejects tools
	fallbackProvider := &mockToolStreamingProvider{failTools: true}
	chatSvc2 := NewChatServiceWithDB(db, aiclient.Providers{Chat: fallbackProvider})
	chatSvc2.SetToolRegistry(reg)
	var fallbackOut strings.Builder
	_, err = chatSvc2.StreamChatWithEvents(ctx, ChatRequest{
		UserID:      1,
		Message:     "hello",
		Mode:        "hybrid",
		EnableTools: true,
	}, func(ev ChatStreamEvent) error {
		if ev.Type == "delta" && !ev.Done {
			fallbackOut.WriteString(ev.Content)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("fallback StreamChatWithEvents() error = %v", err)
	}
	if fallbackProvider.plainCalls.Load() != 1 || fallbackOut.String() != "plain fallback reply" {
		t.Fatalf("expected plain fallback, calls=%d out=%q", fallbackProvider.plainCalls.Load(), fallbackOut.String())
	}

	// 3. Direct image mode persists markdown image into conversation history
	imgRes, err := chatSvc.StreamChatWithEvents(ctx, ChatRequest{
		UserID:    1,
		Message:   "a sleeping kitten",
		Mode:      "image",
		ImageSize: "1024x1024",
	}, nil)
	if err != nil {
		t.Fatalf("direct image mode error = %v", err)
	}
	if imgRes.ImageCount != 1 || imgRes.ModelName != "dall-e-3" {
		t.Fatalf("unexpected direct image result = %+v", imgRes)
	}
	msgs, _, err := chatSvc.ListMessages(ctx, imgRes.ConversationID, 1, 0, 10)
	if err != nil || len(msgs) != 2 || !strings.Contains(msgs[1].Content, "/api/v1/ai/images/cat123") {
		t.Fatalf("expected persisted direct image message, err=%v msgs=%+v", err, msgs)
	}
}
