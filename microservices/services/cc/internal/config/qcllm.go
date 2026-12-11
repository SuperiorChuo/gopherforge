package config

import (
	"context"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

const (
	// CCQCLLMSettingKey system_settings 专用语义质检模型覆盖键（热生效）。
	CCQCLLMSettingKey = "cc.qc_llm"
	// AIProviderSettingKey 控制台统一 AI 模型配置键（与 ai-service runtimeconfig 同源）。
	AIProviderSettingKey = "ai.provider"
)

// QCLLMSettings 质检语义 LLM 生效配置。
type QCLLMSettings struct {
	Provider string // "openai" (default) | "anthropic"
	BaseURL  string
	APIKey   string
	Model    string
}

func (s QCLLMSettings) normalized() QCLLMSettings {
	p := strings.ToLower(strings.TrimSpace(s.Provider))
	if p != "anthropic" {
		p = "openai"
	}
	s.Provider = p
	s.BaseURL = strings.TrimRight(strings.TrimSpace(s.BaseURL), "/")
	s.APIKey = strings.TrimSpace(s.APIKey)
	s.Model = strings.TrimSpace(s.Model)
	if s.BaseURL == "" && s.APIKey != "" {
		if s.Provider == "anthropic" {
			s.BaseURL = "https://api.anthropic.com"
		} else {
			s.BaseURL = "https://api.openai.com/v1"
		}
	}
	return s
}

type tenantSettingRow struct {
	TenantID   uint64         `gorm:"column:tenant_id;primaryKey"`
	SettingKey string         `gorm:"column:setting_key;primaryKey"`
	ValueJSON  map[string]any `gorm:"column:value_json;type:json;serializer:json"`
}

func (tenantSettingRow) TableName() string { return "tenant_settings" }

// QCLLMReader 按以下优先级热读取质检 LLM 配置（30s TTL 缓存）：
//  1. system_settings['cc.qc_llm']（CC 专属热配置）
//  2. CC_QC_LLM_URL / CC_QC_LLM_API_KEY(或 CC_QC_LLM_KEY) / CC_QC_LLM_MODEL 显式环境变量
//  3. tenant_settings(tenant_id, 'ai.provider') 覆盖 system_settings['ai.provider']（复用平台 AI 供应商配置）
//  4. AI_PROVIDER / AI_BASE_URL / AI_API_KEY / AI_CHAT_MODEL 环境变量兜底
type QCLLMReader struct {
	db          *gorm.DB
	ccEnv       QCLLMSettings
	aiEnv       QCLLMSettings
	ttl         time.Duration
	mu          sync.RWMutex
	sysCC       *QCLLMSettings
	sysAI       *QCLLMSettings
	sysLoaded   bool
	sysExpires  time.Time
}

func NewQCLLMReader(db *gorm.DB, ccEnv, aiEnv QCLLMSettings) *QCLLMReader {
	return &QCLLMReader{
		db:    db,
		ccEnv: ccEnv,
		aiEnv: aiEnv,
		ttl:   30 * time.Second,
	}
}

func (r *QCLLMReader) Settings(ctx context.Context, tenantID uint64) QCLLMSettings {
	if r == nil {
		return QCLLMSettings{}
	}
	sysCC, sysAI := r.loadSystemSettings(ctx)

	// 1 & 2: CC 专属配置（DB cc.qc_llm 覆盖 CC_QC_LLM_* 环境变量）
	ccMerged := r.ccEnv
	if sysCC != nil {
		ccMerged = mergeQCLLM(ccMerged, *sysCC)
	}
	if strings.TrimSpace(ccMerged.BaseURL) != "" {
		return ccMerged.normalized()
	}

	// 3 & 4: 回落到平台 ai.provider（tenant_settings 覆盖 system_settings，再由 AI_* env 兜底）
	aiMerged := r.aiEnv
	if sysAI != nil {
		aiMerged = mergeQCLLM(aiMerged, *sysAI)
	}
	if r.db != nil && tenantID > 0 {
		var trow tenantSettingRow
		err := r.db.WithContext(ctx).
			Where("tenant_id = ? AND setting_key = ?", tenantID, AIProviderSettingKey).
			First(&trow).Error
		if err == nil && trow.ValueJSON != nil {
			aiMerged = mergeQCLLM(aiMerged, parseAIProviderJSON(trow.ValueJSON))
		}
	}
	// ai.provider 回落必须具备 api_key（与 ai-service AIProviderSettings.Configured 同口径），
	// 防止空凭据误打外部端点。
	if strings.TrimSpace(aiMerged.APIKey) == "" {
		return QCLLMSettings{}
	}
	return aiMerged.normalized()
}

func (r *QCLLMReader) loadSystemSettings(ctx context.Context) (*QCLLMSettings, *QCLLMSettings) {
	if r.db == nil {
		return nil, nil
	}
	now := time.Now()
	r.mu.RLock()
	if r.sysLoaded && now.Before(r.sysExpires) {
		ccCfg, aiCfg := r.sysCC, r.sysAI
		r.mu.RUnlock()
		return ccCfg, aiCfg
	}
	r.mu.RUnlock()

	var rows []systemSettingRow
	err := r.db.WithContext(ctx).
		Where("setting_key IN ?", []string{CCQCLLMSettingKey, AIProviderSettingKey}).
		Limit(10).
		Find(&rows).Error
	if err != nil {
		r.mu.RLock()
		if r.sysLoaded {
			ccCfg, aiCfg := r.sysCC, r.sysAI
			r.mu.RUnlock()
			return ccCfg, aiCfg
		}
		r.mu.RUnlock()
		return nil, nil
	}

	var ccCfg, aiCfg *QCLLMSettings
	for _, row := range rows {
		switch row.SettingKey {
		case CCQCLLMSettingKey:
			parsed := parseCCQCLLMJSON(row.ValueJSON)
			ccCfg = &parsed
		case AIProviderSettingKey:
			parsed := parseAIProviderJSON(row.ValueJSON)
			aiCfg = &parsed
		}
	}
	r.mu.Lock()
	r.sysCC = ccCfg
	r.sysAI = aiCfg
	r.sysLoaded = true
	r.sysExpires = now.Add(r.ttl)
	r.mu.Unlock()
	return ccCfg, aiCfg
}

func parseCCQCLLMJSON(m map[string]any) QCLLMSettings {
	urlVal := strSetting(m, "url", "")
	if urlVal == "" {
		urlVal = strSetting(m, "base_url", "")
	}
	modelVal := strSetting(m, "model", "")
	if modelVal == "" {
		modelVal = strSetting(m, "chat_model", "")
	}
	return QCLLMSettings{
		Provider: strSetting(m, "provider", ""),
		BaseURL:  urlVal,
		APIKey:   strSetting(m, "api_key", ""),
		Model:    modelVal,
	}
}

func parseAIProviderJSON(m map[string]any) QCLLMSettings {
	return QCLLMSettings{
		Provider: strSetting(m, "provider", ""),
		BaseURL:  strSetting(m, "base_url", ""),
		APIKey:   strSetting(m, "api_key", ""),
		Model:    strSetting(m, "chat_model", ""),
	}
}

func mergeQCLLM(base, override QCLLMSettings) QCLLMSettings {
	out := base
	if p := strings.ToLower(strings.TrimSpace(override.Provider)); p == "openai" || p == "anthropic" {
		out.Provider = p
	}
	if v := strings.TrimSpace(override.BaseURL); v != "" {
		out.BaseURL = v
	}
	if v := strings.TrimSpace(override.APIKey); v != "" {
		out.APIKey = v
	}
	if v := strings.TrimSpace(override.Model); v != "" {
		out.Model = v
	}
	return out
}
