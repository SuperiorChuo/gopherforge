package ai

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	"github.com/go-admin-kit/services/ai/internal/dao"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/ai/internal/pkg"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func openModelFabricTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&localmodel.AIModel{}, &localmodel.AIUsageLog{}, &localmodel.AIApiKey{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return db
}

func TestUsagePricingCostForCacheAndReasoning(t *testing.T) {
	defaultPricing := UsagePricingFromModel(&localmodel.AIModel{
		ID:              1,
		Name:            "claude-sonnet-4-5",
		CostPer1KInput:  3.0,
		CostPer1KOutput: 15.0,
	})
	// 1000 total prompt = 500 uncached + 400 cache_read (0.1x=0.3) + 100 cache_write (1.25x=3.75)
	// 1000 total completion = 600 standard + 400 reasoning (1.0x=15.0)
	got := defaultPricing.CostForUsage(&aiclient.Usage{
		PromptTokens:     1000,
		CompletionTokens: 1000,
		CacheReadTokens:  400,
		CacheWriteTokens: 100,
		ReasoningTokens:  400,
	})
	want := 0.5*3.0 + 0.4*0.3 + 0.1*3.75 + 0.6*15.0 + 0.4*15.0
	if math.Abs(got-want) > 1e-6 {
		t.Fatalf("default CostForUsage = %.6f, want %.6f", got, want)
	}

	customPricing := UsagePricingFromModel(&localmodel.AIModel{
		ID:              2,
		Name:            "o3-custom",
		CostPer1KInput:  2.0,
		CostPer1KOutput: 8.0,
		ModelConfig: map[string]any{
			"cost_per_1k_cache_read":  0.5,
			"cost_per_1k_cache_write": 2.0,
			"cost_per_1k_reasoning":   10.0,
		},
	})
	gotCustom := customPricing.CostForUsage(&aiclient.Usage{
		PromptTokens:     1000,
		CompletionTokens: 1000,
		CacheReadTokens:  500,
		ReasoningTokens:  500,
	})
	wantCustom := 0.5*2.0 + 0.5*0.5 + 0.5*8.0 + 0.5*10.0
	if math.Abs(gotCustom-wantCustom) > 1e-6 {
		t.Fatalf("custom CostForUsage = %.6f, want %.6f", gotCustom, wantCustom)
	}
}

func TestAIModelServiceCatalogCacheInvalidation(t *testing.T) {
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")
	db := openModelFabricTestDB(t)
	enc, err := pkg.NewEncryptor("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("encryptor: %v", err)
	}
	svc := NewAIModelService(dao.NewAIModelDAO(db), enc)
	ctx := context.Background()

	m := &localmodel.AIModel{
		Name:         "gpt-cache-test",
		DisplayName:  "GPT Cache Test",
		Provider:     localmodel.AIProviderOpenAI,
		APIKey:       "stub-secret-key-1",
		BaseURL:      "http://127.0.0.1:19999",
		Capabilities: []string{"chat"},
		Status:       localmodel.AIModelStatusEnabled,
	}
	if err := svc.CreateModel(ctx, m); err != nil {
		t.Fatalf("CreateModel: %v", err)
	}
	list1, err := svc.ListEnabledDecryptedModels(ctx)
	if err != nil || len(list1) != 1 || list1[0].APIKey != "stub-secret-key-1" {
		t.Fatalf("list1 = %+v err=%v", list1, err)
	}
	// Mutate returned copy to verify cache isolation.
	list1[0].APIKey = "mutated"
	list2, err := svc.ListEnabledDecryptedModels(ctx)
	if err != nil || len(list2) != 1 || list2[0].APIKey != "stub-secret-key-1" {
		t.Fatalf("cache was mutated by caller: %+v", list2)
	}

	// UpdateModelPatch must invalidate cache immediately.
	newKey := "stub-secret-key-2"
	if err := svc.UpdateModelPatch(ctx, m.ID, AIModelUpdatePatch{APIKey: &newKey}); err != nil {
		t.Fatalf("UpdateModelPatch: %v", err)
	}
	fetched, err := svc.GetEnabledModelByName(ctx, "gpt-cache-test")
	if err != nil || fetched.APIKey != "stub-secret-key-2" {
		t.Fatalf("expected updated key after cache invalidation, got %+v err=%v", fetched, err)
	}

	if err := svc.DeleteModel(ctx, m.ID); err != nil {
		t.Fatalf("DeleteModel: %v", err)
	}
	if _, err := svc.GetEnabledModelByID(ctx, m.ID); err == nil {
		t.Fatal("expected deleted model to be evicted from cache")
	}
}

func TestModelRouterDailyLimitWeightedAndLatencyRouting(t *testing.T) {
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")
	db := openModelFabricTestDB(t)
	enc, _ := pkg.NewEncryptor("0123456789abcdef0123456789abcdef")
	svc := NewAIModelService(dao.NewAIModelDAO(db), enc)
	ctx := context.Background()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()

	limitOne := 1
	m1 := &localmodel.AIModel{
		Name: "fast-model", DisplayName: "Fast", Provider: localmodel.AIProviderOpenAI,
		APIKey: "stub-k1", BaseURL: srv.URL, Capabilities: []string{"chat"},
		Status: localmodel.AIModelStatusEnabled, Sort: 10, DailyLimit: &limitOne,
	}
	m2 := &localmodel.AIModel{
		Name: "backup-model", DisplayName: "Backup", Provider: localmodel.AIProviderOpenAI,
		APIKey: "stub-k2", BaseURL: srv.URL, Capabilities: []string{"chat"},
		Status: localmodel.AIModelStatusEnabled, Sort: 10,
	}
	if err := svc.CreateModel(ctx, m1); err != nil {
		t.Fatalf("create m1: %v", err)
	}
	if err := svc.CreateModel(ctx, m2); err != nil {
		t.Fatalf("create m2: %v", err)
	}

	router := NewModelRouter(svc, aiclient.Providers{})
	router.breakers = aiclient.NewCircuitBreakerRegistry(3, time.Minute)
	router.latency = aiclient.NewLatencyTracker(0.5)

	// Record lower EWMA latency for m2 than m1 -> equal-sort tier should pick m2 first.
	router.latency.Record("model:1", 400*time.Millisecond)
	router.latency.Record("model:2", 40*time.Millisecond)
	_, picked, err := router.ResolveProvider(ctx, 0, "", localmodel.AIOperationChat)
	if err != nil || picked == nil || picked.Name != "backup-model" {
		t.Fatalf("expected lowest-latency backup-model, got %+v err=%v", picked, err)
	}

	// Explicit call to m1 succeeds once (hitting DailyLimit=1), then fails on second resolve.
	prov1, _, err := router.ResolveProvider(ctx, m1.ID, "", localmodel.AIOperationChat)
	if err != nil {
		t.Fatalf("first explicit m1 resolve: %v", err)
	}
	if err := prov1.Chat(ctx, []aiclient.ChatMessage{{Role: aiclient.RoleUser, Content: "hi"}}, func(aiclient.ChatDelta) error { return nil }); err != nil {
		t.Fatalf("first chat: %v", err)
	}
	if _, _, err := router.ResolveProvider(ctx, m1.ID, "", localmodel.AIOperationChat); !errors.Is(err, ErrModelDailyLimitExceeded) {
		t.Fatalf("second explicit m1 resolve err = %v, want ErrModelDailyLimitExceeded", err)
	}

	// Weighted selection on equal-sort tier.
	m1.DailyLimit = nil
	m1.ModelConfig = map[string]any{"weight": 1}
	m2.ModelConfig = map[string]any{"weight": 9}
	_ = db.Save(m1).Error
	_ = db.Save(m2).Error
	svc.InvalidateCache()
	router.randFloat = func() float64 { return 0.5 } // 0.5 * 10 = 5 -> falls in m2 [1,10)
	_, pickedW, err := router.ResolveProvider(ctx, 0, "", localmodel.AIOperationChat)
	if err != nil || pickedW == nil || pickedW.Name != "backup-model" {
		t.Fatalf("weighted pick = %+v err=%v, want backup-model", pickedW, err)
	}
}

func TestGatewayReservationConcurrencyTPMAndMemPruning(t *testing.T) {
	db := openModelFabricTestDB(t)
	gw := NewGatewayService(db, nil)
	gw.SetMaxConcurrentPerKey(1)
	ctx := context.Background()

	created, err := gw.CreateKey(ctx, 1, 10, CreateGatewayKeyRequest{
		Name:          "reserve-test",
		TPMLimit:      100,
		MonthlyBudget: 1.0,
	})
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	key := created.Key

	res1, err := gw.ReserveRequest(ctx, key, 60, 0.4)
	if err != nil {
		t.Fatalf("ReserveRequest 1: %v", err)
	}
	// Second concurrent call blocked by concurrency cap.
	if _, err := gw.ReserveRequest(ctx, key, 10, 0.1); !errors.Is(err, ErrGatewayConcurrencyLimited) {
		t.Fatalf("concurrent reserve err = %v, want ErrGatewayConcurrencyLimited", err)
	}
	// Releasing rolls back the 60 reserved tokens and frees concurrency slot.
	res1.Release()

	res2, err := gw.ReserveRequest(ctx, key, 80, 0.5)
	if err != nil {
		t.Fatalf("ReserveRequest 2 after release: %v", err)
	}
	// Settle with actual 90 tokens and 0.6 cost.
	res2.Settle(ctx, 90, 0.6)

	// Reload key to confirm spend persisted.
	updated, err := gw.store.GetByID(ctx, 1, key.ID)
	if err != nil || updated.SpentThisMonth < 0.59 {
		t.Fatalf("expected spend >= 0.60, got %+v err=%v", updated, err)
	}
	// Another 20-token reservation exceeds TPMLimit=100 (90 + 20 = 110 > 100).
	if _, err := gw.ReserveRequest(ctx, updated, 20, 0.1); !errors.Is(err, ErrGatewayRateLimited) {
		t.Fatalf("over-TPM reserve err = %v, want ErrGatewayRateLimited", err)
	}

	// Verify expired memCounters pruning prevents unbounded growth.
	gw.mu.Lock()
	past := time.Now().Add(-2 * time.Minute)
	for i := 0; i < 300; i++ {
		gw.memCounters["expired:"+string(rune(i+33))] = memWindowCounter{count: 1, expiresAt: past}
	}
	gw.lastPrune = past
	gw.mu.Unlock()
	_, _ = gw.incrementCounter(ctx, "live-key", 1, time.Minute)
	gw.mu.Lock()
	remaining := len(gw.memCounters)
	gw.mu.Unlock()
	if remaining > 5 {
		t.Fatalf("expected expired memCounters pruned, remaining=%d", remaining)
	}
}
