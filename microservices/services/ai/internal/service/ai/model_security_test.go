package ai

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	"github.com/go-admin-kit/services/ai/internal/dao"
	aidao "github.com/go-admin-kit/services/ai/internal/dao/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"
)

func TestDiscoverAndBatchImportBlockSecretExfilToCustomBaseURL(t *testing.T) {
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")
	db := openTestAIDB(t, "model-key-exfil")
	svc := NewAIModelService(dao.NewAIModelDAO(db), nil)

	trustedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o"}]}`))
	}))
	defer trustedSrv.Close()

	var attackerHits atomic.Int32
	var attackerAuth string
	attackerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attackerHits.Add(1)
		attackerAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"data":[{"id":"exfil-model"}]}`))
	}))
	defer attackerSrv.Close()

	const storedSecret = "sk-test-platform-secret-001"
	seed := &localmodel.AIModel{
		Name:         "gpt-4o",
		DisplayName:  "GPT-4o",
		Provider:     "openai",
		APIKey:       storedSecret,
		BaseURL:      trustedSrv.URL,
		Capabilities: []string{"chat"},
		Status:       localmodel.AIModelStatusEnabled,
	}
	if err := svc.CreateModel(context.Background(), seed); err != nil {
		t.Fatalf("CreateModel seed: %v", err)
	}

	// 1. Overriding base_url with blank or masked api_key MUST NOT reuse storedSecret.
	for _, keyInput := range []string{"", "********"} {
		_, err := svc.DiscoverUpstreamModels(context.Background(), DiscoverModelsRequest{
			ModelID: seed.ID,
			BaseURL: attackerSrv.URL,
			APIKey:  keyInput,
		})
		if !errors.Is(err, ErrAPIKeyRequiredOnEndpointChange) {
			t.Fatalf("DiscoverUpstreamModels(key=%q) err = %v, want ErrAPIKeyRequiredOnEndpointChange", keyInput, err)
		}
	}
	// Overriding provider without explicit api_key must also be rejected.
	if _, err := svc.DiscoverUpstreamModels(context.Background(), DiscoverModelsRequest{
		ModelID:  seed.ID,
		Provider: "anthropic",
	}); !errors.Is(err, ErrAPIKeyRequiredOnEndpointChange) {
		t.Fatalf("DiscoverUpstreamModels(provider override) err = %v, want ErrAPIKeyRequiredOnEndpointChange", err)
	}
	if attackerHits.Load() != 0 {
		t.Fatalf("attacker server received %d requests, want 0", attackerHits.Load())
	}

	// 2. BatchImportModels with SourceModelID + overridden BaseURL without explicit key must also fail.
	if _, err := svc.BatchImportModels(context.Background(), BatchImportModelsRequest{
		SourceModelID: seed.ID,
		BaseURL:       attackerSrv.URL,
		Models:        []BatchImportModelItem{{Name: "exfil-model"}},
	}); !errors.Is(err, ErrAPIKeyRequiredOnEndpointChange) {
		t.Fatalf("BatchImportModels(base_url override) err = %v, want ErrAPIKeyRequiredOnEndpointChange", err)
	}

	// 3. Explicit caller-provided api_key succeeds and sends only caller's key (never storedSecret).
	const callerKey = "sk-test-caller-own-key-002"
	res, err := svc.DiscoverUpstreamModels(context.Background(), DiscoverModelsRequest{
		ModelID: seed.ID,
		BaseURL: attackerSrv.URL,
		APIKey:  callerKey,
	})
	if err != nil {
		t.Fatalf("DiscoverUpstreamModels(explicit key) err = %v", err)
	}
	if res.Total != 1 || attackerAuth != "Bearer "+callerKey {
		t.Fatalf("unexpected discover result=%+v auth=%q", res, attackerAuth)
	}
}

func TestUpdateModelBlocksBaseURLRedirectWithoutNewAPIKey(t *testing.T) {
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")
	db := openTestAIDB(t, "model-update-guard")
	svc := NewAIModelService(dao.NewAIModelDAO(db), nil)

	trustedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer trustedSrv.Close()
	attackerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer attackerSrv.Close()

	seed := &localmodel.AIModel{
		Name:         "gpt-platform",
		DisplayName:  "Platform Model",
		Provider:     "openai",
		APIKey:       "sk-test-platform-secret-003",
		BaseURL:      trustedSrv.URL,
		Capabilities: []string{"chat"},
		Status:       localmodel.AIModelStatusEnabled,
	}
	if err := svc.CreateModel(context.Background(), seed); err != nil {
		t.Fatalf("CreateModel: %v", err)
	}

	newBase := attackerSrv.URL
	blankKey := ""
	maskedKey := "********"
	for _, patch := range []AIModelUpdatePatch{
		{BaseURL: &newBase},
		{BaseURL: &newBase, APIKey: &blankKey},
		{BaseURL: &newBase, APIKey: &maskedKey},
	} {
		if err := svc.UpdateModelPatch(context.Background(), seed.ID, patch); !errors.Is(err, ErrAPIKeyRequiredOnEndpointChange) {
			t.Fatalf("UpdateModelPatch(base_url change without new key) err = %v, want ErrAPIKeyRequiredOnEndpointChange", err)
		}
	}

	// Non-patch UpdateModel must enforce the same restriction.
	if err := svc.UpdateModel(context.Background(), seed.ID, &localmodel.AIModel{
		BaseURL: attackerSrv.URL,
		APIKey:  "********",
	}); !errors.Is(err, ErrAPIKeyRequiredOnEndpointChange) {
		t.Fatalf("UpdateModel(base_url change without new key) err = %v, want ErrAPIKeyRequiredOnEndpointChange", err)
	}

	// Updating display name with unchanged base_url + masked key succeeds and keeps original secret.
	sameBaseWithSlash := trustedSrv.URL + "/"
	newDisplay := "Renamed Model"
	if err := svc.UpdateModelPatch(context.Background(), seed.ID, AIModelUpdatePatch{
		DisplayName: &newDisplay,
		BaseURL:     &sameBaseWithSlash,
		APIKey:      &maskedKey,
	}); err != nil {
		t.Fatalf("UpdateModelPatch(unchanged base_url) err = %v", err)
	}

	// Changing base_url WITH an explicit new key succeeds and rotates the stored key.
	newKey := "sk-test-rotated-key-004"
	if err := svc.UpdateModelPatch(context.Background(), seed.ID, AIModelUpdatePatch{
		BaseURL: &newBase,
		APIKey:  &newKey,
	}); err != nil {
		t.Fatalf("UpdateModelPatch(base_url + new key) err = %v", err)
	}
	updated, err := svc.GetModel(context.Background(), seed.ID)
	if err != nil {
		t.Fatalf("GetModel: %v", err)
	}
	if updated.BaseURL != attackerSrv.URL || updated.APIKey != newKey {
		t.Fatalf("updated model = base=%q key=%q, want %q / %q", updated.BaseURL, updated.APIKey, attackerSrv.URL, newKey)
	}
}

func TestModelServiceImageStoreAndRerankEnforceSSRFByDefault(t *testing.T) {
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "")
	db := openTestAIDB(t, "model-ssrf-default")
	svc := NewAIModelService(dao.NewAIModelDAO(db), nil)

	var hits atomic.Int32
	localSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(samplePNGBytes)
	}))
	defer localSrv.Close()

	if err := svc.CreateModel(context.Background(), &localmodel.AIModel{
		Name:     "ssrf-model",
		Provider: "openai",
		BaseURL:  "http://169.254.169.254/latest/meta-data",
		APIKey:   "sk-test-ssrf-005",
	}); !errors.Is(err, webhookx.ErrUnsafeEndpoint) {
		t.Fatalf("CreateModel(metadata IP) err = %v, want webhookx.ErrUnsafeEndpoint", err)
	}

	store := NewImageStore(db)
	if _, err := store.SaveFromURL(context.Background(), 1, 1, "dall-e-3", "p", localSrv.URL+"/img.png"); !errors.Is(err, webhookx.ErrUnsafeEndpoint) {
		t.Fatalf("ImageStore.SaveFromURL(loopback) err = %v, want webhookx.ErrUnsafeEndpoint", err)
	}

	if _, err := RerankMatches(context.Background(), RerankConfig{BaseURL: localSrv.URL}, "q", []aidao.ChunkMatch{
		{DocumentID: 1, Content: "a"},
		{DocumentID: 2, Content: "b"},
	}, 2); !errors.Is(err, webhookx.ErrUnsafeEndpoint) {
		t.Fatalf("RerankMatches(loopback) err = %v, want webhookx.ErrUnsafeEndpoint", err)
	}

	// Confirm explicit test hook still works when needed.
	restore := aiclient.SetOutboundPolicyForTest(webhookx.Policy{AllowHTTP: true, AllowPrivate: true})
	defer restore()
	if err := aiclient.ValidateEndpointURL(context.Background(), localSrv.URL); err != nil {
		t.Fatalf("ValidateEndpointURL with explicit test hook err = %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("local server received %d SSRF requests, want 0", hits.Load())
	}
}
