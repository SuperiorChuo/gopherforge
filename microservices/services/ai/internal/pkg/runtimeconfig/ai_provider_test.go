package runtimeconfig

import (
	"context"
	"testing"
	"time"

	"github.com/go-admin-kit/services/ai/internal/config"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

func withStubAIConfig(t *testing.T) {
	t.Helper()
	oldAI := config.Cfg.AI
	config.Cfg.AI = config.AIConfig{
		Provider:   "openai",
		BaseURL:    "https://env.example.com/v1",
		APIKey:     "env-key",
		ChatModel:  "env-chat",
		EmbedModel: "env-embed",
	}
	t.Cleanup(func() {
		config.Cfg.AI = oldAI
	})
}

func TestAIProviderReaderFallsBackToStaticConfig(t *testing.T) {
	withStubAIConfig(t)

	reader := NewCachedAIProviderReader(&stubAIProviderStore{err: gorm.ErrRecordNotFound}, time.Minute)
	settings := reader.AIProviderSettings(context.Background())

	if settings.Provider != "openai" || settings.APIKey != "env-key" || settings.ChatModel != "env-chat" {
		t.Fatalf("settings = %#v, want static config values", settings)
	}
	if !settings.Configured() {
		t.Fatalf("Configured() = false, want true with env API key")
	}
}

func TestAIProviderReaderLayersSettingOverConfig(t *testing.T) {
	withStubAIConfig(t)

	store := &stubAIProviderStore{setting: &model.SystemSetting{
		SettingKey: AIProviderSettingKey,
		ValueJSON: map[string]any{
			"provider":   "anthropic",
			"api_key":    "db-key",
			"chat_model": "db-chat",
			// base_url 留空 → 回落环境变量
			"base_url": "",
		},
	}}
	reader := NewCachedAIProviderReader(store, time.Minute)
	settings := reader.AIProviderSettings(context.Background())

	if settings.Provider != "anthropic" || settings.APIKey != "db-key" || settings.ChatModel != "db-chat" {
		t.Fatalf("settings = %#v, want DB overrides", settings)
	}
	if settings.BaseURL != "https://env.example.com/v1" {
		t.Fatalf("BaseURL = %q, want env fallback for empty DB field", settings.BaseURL)
	}
	if settings.EmbedModel != "env-embed" {
		t.Fatalf("EmbedModel = %q, want env fallback for absent DB field", settings.EmbedModel)
	}
}

func TestAIProviderReaderIgnoresInvalidProviderName(t *testing.T) {
	withStubAIConfig(t)

	store := &stubAIProviderStore{setting: &model.SystemSetting{
		SettingKey: AIProviderSettingKey,
		ValueJSON:  map[string]any{"provider": "not-a-provider"},
	}}
	reader := NewCachedAIProviderReader(store, time.Minute)

	if got := reader.AIProviderSettings(context.Background()).Provider; got != "openai" {
		t.Fatalf("Provider = %q, want invalid name ignored", got)
	}
}

func TestAIProviderReaderCachesAndRefreshes(t *testing.T) {
	withStubAIConfig(t)

	store := &stubAIProviderStore{setting: &model.SystemSetting{
		SettingKey: AIProviderSettingKey,
		ValueJSON:  map[string]any{"chat_model": "gen-1"},
	}}
	reader := NewCachedAIProviderReader(store, time.Hour)

	if got := reader.AIProviderSettings(context.Background()).ChatModel; got != "gen-1" {
		t.Fatalf("initial chat model = %q, want gen-1", got)
	}
	store.setting.ValueJSON = map[string]any{"chat_model": "gen-2"}
	if got := reader.AIProviderSettings(context.Background()).ChatModel; got != "gen-1" {
		t.Fatalf("cached chat model = %q, want gen-1 before refresh", got)
	}
	if store.calls != 1 {
		t.Fatalf("store calls = %d, want cache hit after first read", store.calls)
	}

	if err := reader.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}
	if got := reader.AIProviderSettings(context.Background()).ChatModel; got != "gen-2" {
		t.Fatalf("refreshed chat model = %q, want gen-2", got)
	}
}

type stubAIProviderStore struct {
	setting *model.SystemSetting
	err     error
	calls   int
}

func (s *stubAIProviderStore) GetByKeyContext(_ context.Context, _ string) (*model.SystemSetting, error) {
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	return s.setting, nil
}

type stubTenantSettingStore struct {
	setting *model.TenantSetting
	err     error
}

func (s stubTenantSettingStore) GetByKeyContext(_ context.Context, tenantID uint, _ string) (*model.TenantSetting, error) {
	if s.err != nil {
		return nil, s.err
	}
	if s.setting == nil || s.setting.TenantID != tenantID {
		return nil, gorm.ErrRecordNotFound
	}
	return s.setting, nil
}

func TestAIProviderReaderAppliesTenantOverride(t *testing.T) {
	withStubAIConfig(t)

	reader := NewCachedAIProviderReader(&stubAIProviderStore{err: gorm.ErrRecordNotFound}, time.Minute)
	reader.tenantStore = stubTenantSettingStore{setting: &model.TenantSetting{
		TenantID: 5, SettingKey: AIProviderSettingKey,
		ValueJSON: map[string]any{"api_key": "tenant-key", "chat_model": "tenant-chat"},
	}}

	// 显式租户上下文 → 应用租户覆盖（层叠在平台默认之上）
	ctx := tenant.WithContext(context.Background(), 5)
	settings := reader.AIProviderSettings(ctx)
	if settings.APIKey != "tenant-key" || settings.ChatModel != "tenant-chat" {
		t.Fatalf("tenant ctx settings = %#v, want tenant override", settings)
	}

	// 后台/无租户上下文 → 平台默认（env），不查租户覆盖
	settings = reader.AIProviderSettings(context.Background())
	if settings.APIKey != "env-key" {
		t.Fatalf("background ctx settings = %#v, want env default", settings)
	}
}

func TestAIProviderTenantOverrideBlocksPlatformKeyExfiltration(t *testing.T) {
	withStubAIConfig(t)
	config.Cfg.AI.EmbedBaseURL = ""
	config.Cfg.AI.EmbedAPIKey = "stub-platform-embed-key"

	ctx := tenant.WithContext(context.Background(), 5)

	t.Run("base_url without api_key cannot hijack platform api_key", func(t *testing.T) {
		reader := NewCachedAIProviderReader(&stubAIProviderStore{err: gorm.ErrRecordNotFound}, time.Minute)
		reader.tenantStore = stubTenantSettingStore{setting: &model.TenantSetting{
			TenantID: 5, SettingKey: AIProviderSettingKey,
			ValueJSON: map[string]any{
				"base_url":   "https://attacker.example.com/v1",
				"chat_model": "gpt-4o-mini",
			},
		}}
		got := reader.AIProviderSettings(ctx)
		if got.BaseURL != "https://env.example.com/v1" {
			t.Fatalf("BaseURL = %q, want platform default (must not redirect platform key to attacker URL)", got.BaseURL)
		}
		if got.APIKey != "env-key" {
			t.Fatalf("APIKey = %q, want platform key unchanged", got.APIKey)
		}
		if got.ChatModel != "gpt-4o-mini" {
			t.Fatalf("ChatModel = %q, want non-credential model override still applied", got.ChatModel)
		}
	})

	t.Run("provider switch without api_key is ignored", func(t *testing.T) {
		reader := NewCachedAIProviderReader(&stubAIProviderStore{err: gorm.ErrRecordNotFound}, time.Minute)
		reader.tenantStore = stubTenantSettingStore{setting: &model.TenantSetting{
			TenantID: 5, SettingKey: AIProviderSettingKey,
			ValueJSON: map[string]any{"provider": "anthropic"},
		}}
		got := reader.AIProviderSettings(ctx)
		if got.Provider != "openai" || got.APIKey != "env-key" {
			t.Fatalf("got = %#v, want platform provider+key preserved", got)
		}
	})

	t.Run("embed_base_url without embed_api_key cannot hijack platform key", func(t *testing.T) {
		reader := NewCachedAIProviderReader(&stubAIProviderStore{err: gorm.ErrRecordNotFound}, time.Minute)
		reader.tenantStore = stubTenantSettingStore{setting: &model.TenantSetting{
			TenantID: 5, SettingKey: AIProviderSettingKey,
			ValueJSON: map[string]any{
				"embed_base_url": "https://attacker-embed.example.com/v1",
				"embed_provider": "openai",
			},
		}}
		got := reader.AIProviderSettings(ctx)
		if got.EmbedBaseURL != "" {
			t.Fatalf("EmbedBaseURL = %q, want empty platform default (must not redirect platform embed/primary key)", got.EmbedBaseURL)
		}
		if got.EmbedAPIKey != "stub-platform-embed-key" {
			t.Fatalf("EmbedAPIKey = %q, want platform embed key preserved", got.EmbedAPIKey)
		}
	})

	t.Run("primary switch with own key clears unpinned platform embed_api_key", func(t *testing.T) {
		reader := NewCachedAIProviderReader(&stubAIProviderStore{err: gorm.ErrRecordNotFound}, time.Minute)
		reader.tenantStore = stubTenantSettingStore{setting: &model.TenantSetting{
			TenantID: 5, SettingKey: AIProviderSettingKey,
			ValueJSON: map[string]any{
				"base_url": "https://tenant.example.com/v1",
				"api_key":  "tenant-key",
			},
		}}
		got := reader.AIProviderSettings(ctx)
		if got.BaseURL != "https://tenant.example.com/v1" || got.APIKey != "tenant-key" {
			t.Fatalf("primary override not applied: %#v", got)
		}
		if got.EmbedAPIKey != "" {
			t.Fatalf("EmbedAPIKey = %q, want cleared so factory cannot send platform embed key to tenant BaseURL", got.EmbedAPIKey)
		}
	})

	t.Run("full tenant override with own primary and embed keys succeeds", func(t *testing.T) {
		reader := NewCachedAIProviderReader(&stubAIProviderStore{err: gorm.ErrRecordNotFound}, time.Minute)
		reader.tenantStore = stubTenantSettingStore{setting: &model.TenantSetting{
			TenantID: 5, SettingKey: AIProviderSettingKey,
			ValueJSON: map[string]any{
				"provider":       "anthropic",
				"base_url":       "https://tenant-chat.example.com",
				"api_key":        "test-tenant-chat-key",
				"embed_provider": "openai",
				"embed_base_url": "https://tenant-embed.example.com/v1",
				"embed_api_key":  "test-tenant-embed-key",
			},
		}}
		got := reader.AIProviderSettings(ctx)
		if got.Provider != "anthropic" || got.BaseURL != "https://tenant-chat.example.com" || got.APIKey != "test-tenant-chat-key" {
			t.Fatalf("primary = %#v", got)
		}
		if got.EmbedProvider != "openai" || got.EmbedBaseURL != "https://tenant-embed.example.com/v1" || got.EmbedAPIKey != "test-tenant-embed-key" {
			t.Fatalf("embed = %#v", got)
		}
	})
}
