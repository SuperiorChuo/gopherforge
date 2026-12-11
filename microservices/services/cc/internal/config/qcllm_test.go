package config

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func openConfigTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	if err := db.AutoMigrate(&systemSettingRow{}, &tenantSettingRow{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestQCLLMReaderResolutionPaths(t *testing.T) {
	ctx := context.Background()

	// 1. No DB, no env -> unconfigured empty settings.
	r := NewQCLLMReader(nil, QCLLMSettings{}, QCLLMSettings{})
	if got := r.Settings(ctx, 1); got.BaseURL != "" {
		t.Fatalf("empty config resolved to %+v", got)
	}

	// 2. system_settings ai.provider OpenAI fallback (default base_url + api_key + chat_model).
	db := openConfigTestDB(t)
	if err := db.Create(&systemSettingRow{
		SettingKey: AIProviderSettingKey,
		ValueJSON: map[string]any{
			"provider":   "openai",
			"api_key":    "test-platform-openai-key",
			"chat_model": "gpt-4o-mini",
		},
	}).Error; err != nil {
		t.Fatalf("seed ai.provider: %v", err)
	}
	r = NewQCLLMReader(db, QCLLMSettings{}, QCLLMSettings{})
	got := r.Settings(ctx, 1)
	if got.Provider != "openai" || got.BaseURL != "https://api.openai.com/v1" || got.APIKey != "test-platform-openai-key" || got.Model != "gpt-4o-mini" {
		t.Fatalf("ai.provider fallback = %+v", got)
	}

	// 3. tenant_settings ai.provider overrides system_settings for that tenant (Anthropic).
	if err := db.Create(&tenantSettingRow{
		TenantID:   2,
		SettingKey: AIProviderSettingKey,
		ValueJSON: map[string]any{
			"provider":   "anthropic",
			"api_key":    "test-ant-tenant2-key",
			"chat_model": "claude-3-5-haiku-latest",
		},
	}).Error; err != nil {
		t.Fatalf("seed tenant ai.provider: %v", err)
	}
	gotT2 := r.Settings(ctx, 2)
	if gotT2.Provider != "anthropic" || gotT2.BaseURL != "https://api.anthropic.com" || gotT2.APIKey != "test-ant-tenant2-key" {
		t.Fatalf("tenant ai.provider override = %+v", gotT2)
	}

	// 4. Explicit CC_QC_LLM_* env override beats ai.provider DB fallback.
	rEnv := NewQCLLMReader(db, QCLLMSettings{
		BaseURL: "https://qc-llm.internal/v1",
		APIKey:  "sk-qc-override",
		Model:   "qwen-plus",
	}, QCLLMSettings{})
	gotEnv := rEnv.Settings(ctx, 2)
	if gotEnv.BaseURL != "https://qc-llm.internal/v1" || gotEnv.APIKey != "sk-qc-override" || gotEnv.Model != "qwen-plus" {
		t.Fatalf("CC_QC_LLM_* env override = %+v", gotEnv)
	}

	// 5. system_settings cc.qc_llm hot-overrides CC_QC_LLM_* env.
	if err := db.Create(&systemSettingRow{
		SettingKey: CCQCLLMSettingKey,
		ValueJSON: map[string]any{
			"url":     "https://hot-qc.internal/v1",
			"api_key": "sk-hot-qc",
			"model":   "deepseek-chat",
		},
	}).Error; err != nil {
		t.Fatalf("seed cc.qc_llm: %v", err)
	}
	rHot := NewQCLLMReader(db, QCLLMSettings{
		BaseURL: "https://qc-llm.internal/v1",
		APIKey:  "sk-qc-override",
		Model:   "qwen-plus",
	}, QCLLMSettings{})
	gotHot := rHot.Settings(ctx, 1)
	if gotHot.BaseURL != "https://hot-qc.internal/v1" || gotHot.APIKey != "sk-hot-qc" || gotHot.Model != "deepseek-chat" {
		t.Fatalf("cc.qc_llm DB override = %+v", gotHot)
	}
}

func TestBuildQCLLMDoesNotFallbackToBrokenAIGatewayInternalToken(t *testing.T) {
	t.Setenv("CC_QC_LLM_URL", "")
	t.Setenv("CC_QC_LLM_API_KEY", "")
	t.Setenv("CC_QC_LLM_KEY", "")
	t.Setenv("AI_API_BASE", "http://ai-service:8087")
	t.Setenv("AI_INTERNAL_TOKEN", "dev-im-ai-internal-token")

	cfg := build()
	if cfg.QCLLMURL != "" || cfg.QCLLMKey != "" {
		t.Fatalf("QCLLM must not fallback to AI_API_BASE/AI_INTERNAL_TOKEN, got url=%q key=%q", cfg.QCLLMURL, cfg.QCLLMKey)
	}

	t.Setenv("CC_QC_LLM_URL", "https://llm.example.com/v1")
	t.Setenv("CC_QC_LLM_API_KEY", "sk-qc-api-key")
	cfg = build()
	if cfg.QCLLMURL != "https://llm.example.com/v1" || cfg.QCLLMKey != "sk-qc-api-key" {
		t.Fatalf("CC_QC_LLM_API_KEY not loaded: url=%q key=%q", cfg.QCLLMURL, cfg.QCLLMKey)
	}
}
