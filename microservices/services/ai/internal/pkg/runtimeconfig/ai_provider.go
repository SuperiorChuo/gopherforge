package runtimeconfig

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/go-admin-kit/services/ai/internal/config"
	systemdao "github.com/go-admin-kit/services/ai/internal/dao/system"
	"github.com/go-admin-kit/services/shared/pkg/database"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	sharedruntimeconfig "github.com/go-admin-kit/services/shared/pkg/runtimeconfig"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

// AIProviderSettingKey is the system_settings row that overrides the AI_*
// environment variables. Managed from the console settings page.
const AIProviderSettingKey = "ai.provider"

// AIProviderSettings mirrors config.AIConfig: DB values layer over the
// environment, field by field. An empty APIKey after layering means the
// service is unconfigured and AI endpoints return 503.
type AIProviderSettings struct {
	Provider      string
	BaseURL       string
	APIKey        string
	ChatModel     string
	EmbedModel    string
	ImageModel    string
	EmbedProvider string
	EmbedBaseURL  string
	EmbedAPIKey   string
}

// Configured reports whether the primary provider has credentials.
func (s AIProviderSettings) Configured() bool {
	return strings.TrimSpace(s.APIKey) != ""
}

type AIProviderReader interface {
	AIProviderSettings(ctx context.Context) AIProviderSettings
}

type AIProviderInvalidator interface {
	Refresh(ctx context.Context) error
}

type AIProviderStore interface {
	GetByKeyContext(ctx context.Context, key string) (*model.SystemSetting, error)
}

// TenantSettingStore 读取租户级覆盖行（tenant_settings）。
type TenantSettingStore interface {
	GetByKeyContext(ctx context.Context, tenantID uint, key string) (*model.TenantSetting, error)
}

type CachedAIProviderReader struct {
	reader      *sharedruntimeconfig.CachedSettingReader[AIProviderSettings]
	tenantStore TenantSettingStore
}

func NewCachedAIProviderReader(store AIProviderStore, ttl time.Duration) *CachedAIProviderReader {
	return &CachedAIProviderReader{
		reader: sharedruntimeconfig.NewCachedSettingReader(
			store, AIProviderSettingKey, ttl, AIProviderSettingsFromConfig, applyAIProviderSetting,
		),
		tenantStore: defaultAIProviderTenantStore{},
	}
}

type defaultAIProviderTenantStore struct{}

func (defaultAIProviderTenantStore) GetByKeyContext(ctx context.Context, tenantID uint, key string) (*model.TenantSetting, error) {
	if database.DB == nil {
		return nil, ErrStoreUnavailable
	}
	return systemdao.NewTenantSettingDAO(database.DB).GetByKeyContext(ctx, tenantID, key)
}

var (
	defaultAIProviderOnce   sync.Once
	defaultAIProviderReader *CachedAIProviderReader
)

func DefaultAIProviderReader() *CachedAIProviderReader {
	defaultAIProviderOnce.Do(func() {
		defaultAIProviderReader = NewCachedAIProviderReader(defaultAIProviderStore{}, 30*time.Second)
	})
	return defaultAIProviderReader
}

var (
	aiProviderStoreMu sync.RWMutex
	aiProviderStore   AIProviderStore
)

// SetAIProviderStore installs the store behind DefaultAIProviderReader and
// returns a restore function, mirroring SetSecurityPolicyStore.
func SetAIProviderStore(store AIProviderStore) func() {
	aiProviderStoreMu.Lock()
	previous := aiProviderStore
	aiProviderStore = store
	aiProviderStoreMu.Unlock()

	return func() {
		aiProviderStoreMu.Lock()
		aiProviderStore = previous
		aiProviderStoreMu.Unlock()
	}
}

type defaultAIProviderStore struct{}

func (defaultAIProviderStore) GetByKeyContext(ctx context.Context, key string) (*model.SystemSetting, error) {
	aiProviderStoreMu.RLock()
	store := aiProviderStore
	aiProviderStoreMu.RUnlock()
	if store != nil {
		return store.GetByKeyContext(ctx, key)
	}
	if database.DB == nil {
		return nil, ErrStoreUnavailable
	}
	return systemdao.NewSettingDAO(nil).GetByKeyContext(ctx, key)
}

func (r *CachedAIProviderReader) AIProviderSettings(ctx context.Context) AIProviderSettings {
	if r == nil {
		return AIProviderSettingsFromConfig()
	}
	return r.applyTenantOverride(ctx, r.reader.Value(ctx))
}

// applyTenantOverride 显式租户上下文命中 tenant_settings 覆盖时应用之；
// 后台/无租户上下文（FromContext==0）维持平台默认。
func (r *CachedAIProviderReader) applyTenantOverride(ctx context.Context, settings AIProviderSettings) AIProviderSettings {
	if r == nil || r.tenantStore == nil {
		return settings
	}
	tid := tenant.FromContext(ctx)
	if tid == 0 {
		return settings
	}
	setting, err := r.tenantStore.GetByKeyContext(ctx, tid, AIProviderSettingKey)
	if err != nil || setting == nil {
		return settings
	}
	return applyTenantAIProviderSetting(settings, setting.ValueJSON)
}

// applyTenantAIProviderSetting 在租户级覆盖边界强制凭据与端点绑定：
// 租户若未同时提供自有 api_key，不得改写 base_url/provider（防止把平台密钥发往租户控制地址）；
// embed 凭据组同理；且当租户切走主端点且未提供 embed_api_key 时，若平台未显式固定
// embed_base_url，必须清掉平台 embed_api_key，避免 factory 回退主 base_url 时把平台
// embed_api_key 外泄到租户主端点。
func applyTenantAIProviderSetting(platform AIProviderSettings, value map[string]any) AIProviderSettings {
	if value == nil {
		return platform
	}
	settings := platform

	tenantProvider, hasTenantProvider := normalizedProviderName(value["provider"])
	tenantBaseURL := stringSetting(value, "base_url", "")
	tenantAPIKey := stringSetting(value, "api_key", "")
	primaryURLChanged := tenantBaseURL != "" && !sameEndpointURL(tenantBaseURL, platform.BaseURL)
	primaryProviderChanged := hasTenantProvider && !strings.EqualFold(tenantProvider, strings.TrimSpace(platform.Provider))
	primarySwitched := false

	if tenantAPIKey != "" {
		settings.APIKey = tenantAPIKey
		if hasTenantProvider {
			settings.Provider = tenantProvider
		}
		if tenantBaseURL != "" {
			settings.BaseURL = tenantBaseURL
		}
		primarySwitched = primaryURLChanged || primaryProviderChanged
	}

	settings.ChatModel = stringSetting(value, "chat_model", settings.ChatModel)
	settings.EmbedModel = stringSetting(value, "embed_model", settings.EmbedModel)
	settings.ImageModel = stringSetting(value, "image_model", settings.ImageModel)

	tenantEmbedProvider, hasTenantEmbedProvider := normalizedProviderName(value["embed_provider"])
	tenantEmbedBaseURL := stringSetting(value, "embed_base_url", "")
	tenantEmbedAPIKey := stringSetting(value, "embed_api_key", "")

	if tenantEmbedAPIKey != "" {
		settings.EmbedAPIKey = tenantEmbedAPIKey
		if hasTenantEmbedProvider {
			settings.EmbedProvider = tenantEmbedProvider
		}
		if tenantEmbedBaseURL != "" {
			settings.EmbedBaseURL = tenantEmbedBaseURL
		}
	} else if primarySwitched && strings.TrimSpace(platform.EmbedBaseURL) == "" {
		// 平台未单独固定 embed_base_url 时，ai.NewProviders 会把 embed_base_url 回退为
		// 主 BaseURL（已被租户接管）。清空继承来的平台 EmbedAPIKey/EmbedProvider，
		// 令 embedding 改用租户自己的主端点与主密钥，杜绝跨组泄露平台 embed_api_key。
		settings.EmbedAPIKey = ""
		settings.EmbedProvider = ""
	}

	return settings
}

func sameEndpointURL(a, b string) bool {
	return strings.EqualFold(
		strings.TrimRight(strings.TrimSpace(a), "/"),
		strings.TrimRight(strings.TrimSpace(b), "/"),
	)
}

func (r *CachedAIProviderReader) Refresh(ctx context.Context) error {
	if r == nil {
		return nil
	}
	return r.reader.Refresh(ctx)
}

// AIProviderSettingsFromConfig maps the static AI_* environment config.
func AIProviderSettingsFromConfig() AIProviderSettings {
	ai := config.Cfg.AI
	return AIProviderSettings{
		Provider:      ai.Provider,
		BaseURL:       ai.BaseURL,
		APIKey:        ai.APIKey,
		ChatModel:     ai.ChatModel,
		EmbedModel:    ai.EmbedModel,
		ImageModel:    ai.ImageModel,
		EmbedProvider: ai.EmbedProvider,
		EmbedBaseURL:  ai.EmbedBaseURL,
		EmbedAPIKey:   ai.EmbedAPIKey,
	}
}

// applyAIProviderSetting layers non-empty DB fields over the env defaults.
// provider 名限定 openai/anthropic，与 config.validate 的约束一致；非法值忽略。
func applyAIProviderSetting(settings AIProviderSettings, value map[string]any) AIProviderSettings {
	if value == nil {
		return settings
	}
	if provider, ok := normalizedProviderName(value["provider"]); ok {
		settings.Provider = provider
	}
	settings.BaseURL = stringSetting(value, "base_url", settings.BaseURL)
	settings.APIKey = stringSetting(value, "api_key", settings.APIKey)
	settings.ChatModel = stringSetting(value, "chat_model", settings.ChatModel)
	settings.EmbedModel = stringSetting(value, "embed_model", settings.EmbedModel)
	settings.ImageModel = stringSetting(value, "image_model", settings.ImageModel)
	if provider, ok := normalizedProviderName(value["embed_provider"]); ok {
		settings.EmbedProvider = provider
	}
	settings.EmbedBaseURL = stringSetting(value, "embed_base_url", settings.EmbedBaseURL)
	settings.EmbedAPIKey = stringSetting(value, "embed_api_key", settings.EmbedAPIKey)
	return settings
}

func normalizedProviderName(value any) (string, bool) {
	raw, ok := value.(string)
	if !ok {
		return "", false
	}
	name := strings.ToLower(strings.TrimSpace(raw))
	switch name {
	case "openai", "openai_responses", "anthropic", "gemini", "azure":
		return name, true
	default:
		return "", false
	}
}

func stringSetting(value map[string]any, key, fallback string) string {
	if raw, ok := value[key].(string); ok {
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			return trimmed
		}
	}
	return fallback
}
