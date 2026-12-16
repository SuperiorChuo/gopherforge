package ai

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	"github.com/go-admin-kit/services/ai/internal/dao"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/ai/internal/pkg"
	"gorm.io/gorm"
)

// ErrAPIKeyRequiredOnEndpointChange rejects repointing a model with stored
// credentials to a different base_url or provider without supplying a new key.
var ErrAPIKeyRequiredOnEndpointChange = errors.New("explicit api_key is required when changing base_url or provider")

func normalizeModelBaseURL(raw string) string {
	return strings.TrimRight(strings.TrimSpace(raw), "/")
}

func sameNormalizedBaseURL(a, b string) bool {
	return normalizeModelBaseURL(a) == normalizeModelBaseURL(b)
}

// AIModelService 模型配置管理服务。
type AIModelService struct {
	dao       *dao.AIModelDAO
	encryptor *pkg.Encryptor
}

// AIModelUsagePricing is the non-secret model metadata needed for usage
// attribution and cost calculation.
type AIModelUsagePricing struct {
	ID              uint64
	Name            string
	CostPer1KInput  float64
	CostPer1KOutput float64
	CostPerImage    float64
}

// CostForUsage 按 token 消耗折算费用：prompt/1000*输入单价 + completion/1000*输出单价。
func (p *AIModelUsagePricing) CostForUsage(usage *aiclient.Usage) float64 {
	if p == nil || usage == nil {
		return 0
	}
	return float64(usage.PromptTokens)/1000*p.CostPer1KInput +
		float64(usage.CompletionTokens)/1000*p.CostPer1KOutput
}

func NewAIModelService(dao *dao.AIModelDAO, encryptor *pkg.Encryptor) *AIModelService {
	return &AIModelService{
		dao:       dao,
		encryptor: encryptor,
	}
}

// ListModels 分页查询模型列表。
func (s *AIModelService) ListModels(ctx context.Context, page, pageSize int, provider string, status *int) ([]*localmodel.AIModel, int64, error) {
	models, total, err := s.dao.List(ctx, page, pageSize, provider, status)
	if err != nil {
		return nil, 0, err
	}

	// 隐藏 API Key（前端只显示是否已配置）
	for _, m := range models {
		if m.APIKey != "" {
			m.APIKey = "********"
		}
	}
	return models, total, nil
}

// GetModel 根据 ID 查询模型（包含解密的 API Key，仅内部使用）。
func (s *AIModelService) GetModel(ctx context.Context, id uint64) (*localmodel.AIModel, error) {
	m, err := s.dao.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	if m.APIKey != "" && m.APIKeyIV != "" {
		decrypted, err := s.encryptor.Decrypt(m.APIKey, m.APIKeyIV)
		if err != nil {
			return nil, fmt.Errorf("decrypt api key: %w", err)
		}
		m.APIKey = decrypted
	}

	return m, nil
}

// GetModelForDisplay 根据 ID 查询模型（脱敏，前端显示用）。
func (s *AIModelService) GetModelForDisplay(ctx context.Context, id uint64) (*localmodel.AIModel, error) {
	m, err := s.dao.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	if m.APIKey != "" {
		m.APIKey = "********"
	}
	m.APIKeyIV = ""

	return m, nil
}

// GetModelByName 根据名称查询模型（内部使用，包含解密）。
func (s *AIModelService) GetModelByName(ctx context.Context, name string) (*localmodel.AIModel, error) {
	m, err := s.dao.GetByName(ctx, name)
	if err != nil {
		return nil, err
	}

	if m.APIKey != "" && m.APIKeyIV != "" {
		decrypted, err := s.encryptor.Decrypt(m.APIKey, m.APIKeyIV)
		if err != nil {
			return nil, fmt.Errorf("decrypt api key: %w", err)
		}
		m.APIKey = decrypted
	}

	return m, nil
}

// GetUsagePricingByName resolves usage metadata without decrypting or exposing
// the model API key.
func (s *AIModelService) GetUsagePricingByName(ctx context.Context, name string) (*AIModelUsagePricing, error) {
	m, err := s.dao.GetByName(ctx, name)
	if err != nil {
		return nil, err
	}
	return &AIModelUsagePricing{
		ID:              m.ID,
		Name:            m.Name,
		CostPer1KInput:  m.CostPer1KInput,
		CostPer1KOutput: m.CostPer1KOutput,
		CostPerImage:    m.CostPerImage,
	}, nil
}

// GetUsagePricingByID 按模型 ID 取价，规避名称变更导致按名查不到的问题。
func (s *AIModelService) GetUsagePricingByID(ctx context.Context, id uint64) (*AIModelUsagePricing, error) {
	m, err := s.dao.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return &AIModelUsagePricing{
		ID:              m.ID,
		Name:            m.Name,
		CostPer1KInput:  m.CostPer1KInput,
		CostPer1KOutput: m.CostPer1KOutput,
		CostPerImage:    m.CostPerImage,
	}, nil
}

// CreateModel 创建模型。
func (s *AIModelService) CreateModel(ctx context.Context, m *localmodel.AIModel) error {
	if baseURL := strings.TrimSpace(m.BaseURL); baseURL != "" {
		if err := aiclient.ValidateEndpointURL(ctx, baseURL); err != nil {
			return fmt.Errorf("invalid base_url: %w", err)
		}
	}

	existing, err := s.dao.GetByName(ctx, m.Name)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if err == nil && existing != nil {
		return fmt.Errorf("模型名称 %s 已存在", m.Name)
	}

	if m.APIKey != "" && s.encryptor != nil {
		encrypted, iv, err := s.encryptor.Encrypt(m.APIKey)
		if err != nil {
			return fmt.Errorf("encrypt api key: %w", err)
		}
		m.APIKey = encrypted
		m.APIKeyIV = iv
	}

	return s.dao.Create(ctx, m)
}

// AIModelUpdatePatch uses pointer fields so explicit zero values (status=0,
// cost=0, sort=0, empty description) are distinguished from omitted fields.
type AIModelUpdatePatch struct {
	Name            *string                `json:"name"`
	DisplayName     *string                `json:"display_name"`
	Provider        *string                `json:"provider"`
	APIKey          *string                `json:"api_key"`
	BaseURL         *string                `json:"base_url"`
	ModelConfig     map[string]interface{} `json:"model_config"`
	Capabilities    *[]string              `json:"capabilities"`
	Status          *int                   `json:"status"`
	CostPer1KInput  *float64               `json:"cost_per_1k_input"`
	CostPer1KOutput *float64               `json:"cost_per_1k_output"`
	CostPerImage    *float64               `json:"cost_per_image"`
	DailyLimit      *int                   `json:"daily_limit"`
	Description     *string                `json:"description"`
	Sort            *int                   `json:"sort"`
}

// UpdateModelPatch applies partial updates while preserving explicit zero values.
func (s *AIModelService) UpdateModelPatch(ctx context.Context, id uint64, patch AIModelUpdatePatch) error {
	existing, err := s.dao.GetByID(ctx, id)
	if err != nil {
		return err
	}

	baseURLChanged := patch.BaseURL != nil && !sameNormalizedBaseURL(*patch.BaseURL, existing.BaseURL)
	providerChanged := patch.Provider != nil && strings.TrimSpace(*patch.Provider) != "" &&
		!strings.EqualFold(strings.TrimSpace(*patch.Provider), strings.TrimSpace(existing.Provider))
	hasNewAPIKey := patch.APIKey != nil && strings.TrimSpace(*patch.APIKey) != "" && strings.TrimSpace(*patch.APIKey) != "********"
	if (baseURLChanged || providerChanged) && !hasNewAPIKey && existing.APIKey != "" {
		return ErrAPIKeyRequiredOnEndpointChange
	}
	if patch.BaseURL != nil && strings.TrimSpace(*patch.BaseURL) != "" {
		if err := aiclient.ValidateEndpointURL(ctx, *patch.BaseURL); err != nil {
			return fmt.Errorf("invalid base_url: %w", err)
		}
	}

	if patch.Name != nil && *patch.Name != "" && *patch.Name != existing.Name {
		dup, err := s.dao.GetByName(ctx, *patch.Name)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err == nil && dup != nil {
			return fmt.Errorf("模型名称 %s 已存在", *patch.Name)
		}
		existing.Name = *patch.Name
	}
	if patch.DisplayName != nil && *patch.DisplayName != "" {
		existing.DisplayName = *patch.DisplayName
	}
	if patch.Provider != nil && *patch.Provider != "" {
		existing.Provider = *patch.Provider
	}
	if patch.BaseURL != nil {
		existing.BaseURL = *patch.BaseURL
	}
	if patch.ModelConfig != nil {
		existing.ModelConfig = patch.ModelConfig
	}
	if patch.Capabilities != nil {
		existing.Capabilities = *patch.Capabilities
	}
	if patch.Status != nil {
		existing.Status = *patch.Status
	}
	if patch.CostPer1KInput != nil {
		existing.CostPer1KInput = *patch.CostPer1KInput
	}
	if patch.CostPer1KOutput != nil {
		existing.CostPer1KOutput = *patch.CostPer1KOutput
	}
	if patch.CostPerImage != nil {
		existing.CostPerImage = *patch.CostPerImage
	}
	if patch.DailyLimit != nil {
		if *patch.DailyLimit <= 0 {
			existing.DailyLimit = nil
		} else {
			v := *patch.DailyLimit
			existing.DailyLimit = &v
		}
	}
	if patch.Description != nil {
		existing.Description = *patch.Description
	}
	if patch.Sort != nil {
		existing.Sort = *patch.Sort
	}
	if patch.APIKey != nil && *patch.APIKey != "" && *patch.APIKey != "********" {
		if s.encryptor != nil {
			encrypted, iv, err := s.encryptor.Encrypt(*patch.APIKey)
			if err != nil {
				return fmt.Errorf("encrypt api key: %w", err)
			}
			existing.APIKey = encrypted
			existing.APIKeyIV = iv
		} else {
			existing.APIKey = *patch.APIKey
			existing.APIKeyIV = ""
		}
	}

	return s.dao.Update(ctx, existing)
}

// UpdateModel 更新模型。
func (s *AIModelService) UpdateModel(ctx context.Context, id uint64, updates *localmodel.AIModel) error {
	existing, err := s.dao.GetByID(ctx, id)
	if err != nil {
		return err
	}

	baseURLChanged := updates.BaseURL != "" && !sameNormalizedBaseURL(updates.BaseURL, existing.BaseURL)
	providerChanged := updates.Provider != "" && !strings.EqualFold(strings.TrimSpace(updates.Provider), strings.TrimSpace(existing.Provider))
	hasNewAPIKey := strings.TrimSpace(updates.APIKey) != "" && strings.TrimSpace(updates.APIKey) != "********"
	if (baseURLChanged || providerChanged) && !hasNewAPIKey && existing.APIKey != "" {
		return ErrAPIKeyRequiredOnEndpointChange
	}
	if baseURL := strings.TrimSpace(updates.BaseURL); baseURL != "" {
		if err := aiclient.ValidateEndpointURL(ctx, baseURL); err != nil {
			return fmt.Errorf("invalid base_url: %w", err)
		}
	}

	if updates.Name != "" && updates.Name != existing.Name {
		dup, err := s.dao.GetByName(ctx, updates.Name)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err == nil && dup != nil {
			return fmt.Errorf("模型名称 %s 已存在", updates.Name)
		}
		existing.Name = updates.Name
	}

	if updates.DisplayName != "" {
		existing.DisplayName = updates.DisplayName
	}
	if updates.Provider != "" {
		existing.Provider = updates.Provider
	}
	if updates.BaseURL != "" {
		existing.BaseURL = updates.BaseURL
	}
	if updates.ModelConfig != nil {
		existing.ModelConfig = updates.ModelConfig
	}
	if updates.Capabilities != nil {
		existing.Capabilities = updates.Capabilities
	}
	if updates.Status != 0 {
		existing.Status = updates.Status
	}
	if updates.CostPer1KInput != 0 {
		existing.CostPer1KInput = updates.CostPer1KInput
	}
	if updates.CostPer1KOutput != 0 {
		existing.CostPer1KOutput = updates.CostPer1KOutput
	}
	if updates.CostPerImage != 0 {
		existing.CostPerImage = updates.CostPerImage
	}
	if updates.DailyLimit != nil {
		existing.DailyLimit = updates.DailyLimit
	}
	if updates.Description != "" {
		existing.Description = updates.Description
	}
	if updates.Sort != 0 {
		existing.Sort = updates.Sort
	}

	if updates.APIKey != "" && updates.APIKey != "********" {
		encrypted, iv, err := s.encryptor.Encrypt(updates.APIKey)
		if err != nil {
			return fmt.Errorf("encrypt api key: %w", err)
		}
		existing.APIKey = encrypted
		existing.APIKeyIV = iv
	}

	return s.dao.Update(ctx, existing)
}

// DeleteModel 删除模型。
func (s *AIModelService) DeleteModel(ctx context.Context, id uint64) error {
	return s.dao.Delete(ctx, id)
}

// ListEnabledModels 查询所有启用的模型（用于下拉选择）。
func (s *AIModelService) ListEnabledModels(ctx context.Context) ([]*localmodel.AIModel, error) {
	models, err := s.dao.ListEnabled(ctx)
	if err != nil {
		return nil, err
	}

	for _, m := range models {
		if m.APIKey != "" {
			m.APIKey = "********"
		}
		m.APIKeyIV = ""
	}
	return models, nil
}

// ListEnabledDecryptedModels returns enabled models with decrypted API keys
// for internal routing and failover selection.
func (s *AIModelService) ListEnabledDecryptedModels(ctx context.Context) ([]*localmodel.AIModel, error) {
	models, err := s.dao.ListEnabled(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*localmodel.AIModel, 0, len(models))
	for _, m := range models {
		copyModel := *m
		if copyModel.APIKey != "" && copyModel.APIKeyIV != "" && s.encryptor != nil {
			decrypted, decErr := s.encryptor.Decrypt(copyModel.APIKey, copyModel.APIKeyIV)
			if decErr != nil {
				continue
			}
			copyModel.APIKey = decrypted
		}
		out = append(out, &copyModel)
	}
	return out, nil
}

// DiscoverModelsRequest describes credentials used to fetch available models
// from an upstream AI provider. When ModelID > 0, missing Provider / BaseURL /
// APIKey fields fall back to the saved AIModel row.
type DiscoverModelsRequest struct {
	Provider   string `json:"provider"`
	BaseURL    string `json:"base_url"`
	APIKey     string `json:"api_key"`
	APIVersion string `json:"api_version"`
	ModelID    uint64 `json:"model_id"`
}

// DiscoveredModelItem enriches an upstream model with local configuration state
// so the console can render mixed/hybrid import status accurately.
type DiscoveredModelItem struct {
	ID                     string   `json:"id"`
	DisplayName            string   `json:"display_name"`
	OwnedBy                string   `json:"owned_by,omitempty"`
	Capabilities           []string `json:"capabilities"`
	IsHybrid               bool     `json:"is_hybrid"`
	AlreadyConfigured      bool     `json:"already_configured"`
	ConfiguredID           uint64   `json:"configured_id,omitempty"`
	ConfiguredStatus       *int     `json:"configured_status,omitempty"`
	ConfiguredCapabilities []string `json:"configured_capabilities,omitempty"`
}

// DiscoverModelsResult is returned by POST /api/v1/ai/models/discover.
type DiscoverModelsResult struct {
	Provider string                `json:"provider"`
	BaseURL  string                `json:"base_url"`
	Total    int                   `json:"total"`
	Models   []DiscoveredModelItem `json:"models"`
}

// DiscoverUpstreamModels queries an upstream provider's models endpoint and
// cross-references the result with already configured ai_models rows.
func (s *AIModelService) DiscoverUpstreamModels(ctx context.Context, req DiscoverModelsRequest) (*DiscoverModelsResult, error) {
	provider := strings.TrimSpace(req.Provider)
	baseURL := strings.TrimSpace(req.BaseURL)
	apiKey := strings.TrimSpace(req.APIKey)
	apiVersion := strings.TrimSpace(req.APIVersion)

	if req.ModelID > 0 {
		saved, err := s.GetModel(ctx, req.ModelID)
		if err != nil {
			return nil, fmt.Errorf("load source model: %w", err)
		}
		baseURLOverridden := baseURL != "" && !sameNormalizedBaseURL(baseURL, saved.BaseURL)
		providerOverridden := provider != "" && !strings.EqualFold(provider, strings.TrimSpace(saved.Provider))
		reusingStoredKey := apiKey == "" || apiKey == "********"
		if (baseURLOverridden || providerOverridden) && reusingStoredKey {
			if saved.APIKey != "" || apiKey == "********" {
				return nil, ErrAPIKeyRequiredOnEndpointChange
			}
		} else if reusingStoredKey {
			apiKey = saved.APIKey
		}
		if provider == "" {
			provider = saved.Provider
		}
		if baseURL == "" {
			baseURL = saved.BaseURL
		}
		if apiVersion == "" && !baseURLOverridden && !providerOverridden && saved.ModelConfig != nil {
			if v, ok := saved.ModelConfig["api_version"].(string); ok {
				apiVersion = v
			}
		}
	}
	if provider == "" {
		provider = localmodel.AIProviderOpenAI
	}

	discovered, err := aiclient.DiscoverModels(ctx, provider, baseURL, apiKey, apiVersion)
	if err != nil {
		return nil, err
	}

	existingByName := make(map[string]*localmodel.AIModel)
	if s != nil && s.dao != nil {
		if all, listErr := s.dao.ListAll(ctx); listErr == nil {
			for _, m := range all {
				existingByName[strings.ToLower(strings.TrimSpace(m.Name))] = m
			}
		}
	}

	items := make([]DiscoveredModelItem, 0, len(discovered))
	for _, dm := range discovered {
		item := DiscoveredModelItem{
			ID:           dm.ID,
			DisplayName:  dm.DisplayName,
			OwnedBy:      dm.OwnedBy,
			Capabilities: dm.Capabilities,
			IsHybrid:     dm.IsHybrid,
		}
		if existing, ok := existingByName[strings.ToLower(strings.TrimSpace(dm.ID))]; ok {
			statusCopy := existing.Status
			item.AlreadyConfigured = true
			item.ConfiguredID = existing.ID
			item.ConfiguredStatus = &statusCopy
			item.ConfiguredCapabilities = existing.Capabilities
		}
		items = append(items, item)
	}

	return &DiscoverModelsResult{
		Provider: provider,
		BaseURL:  baseURL,
		Total:    len(items),
		Models:   items,
	}, nil
}

// BatchImportModelItem describes one model entry to import or update in bulk.
type BatchImportModelItem struct {
	Name            string                 `json:"name"`
	DisplayName     string                 `json:"display_name"`
	Capabilities    []string               `json:"capabilities"`
	Status          *int                   `json:"status"`
	Sort            int                    `json:"sort"`
	CostPer1KInput  float64                `json:"cost_per_1k_input"`
	CostPer1KOutput float64                `json:"cost_per_1k_output"`
	CostPerImage    float64                `json:"cost_per_image"`
	Description     string                 `json:"description"`
	ModelConfig     map[string]interface{} `json:"model_config,omitempty"`
}

// BatchImportModelsRequest imports multiple discovered upstream models sharing
// one endpoint/credential set, optionally updating existing rows.
type BatchImportModelsRequest struct {
	Provider       string                 `json:"provider"`
	BaseURL        string                 `json:"base_url"`
	APIKey         string                 `json:"api_key"`
	SourceModelID  uint64                 `json:"source_model_id"`
	UpdateExisting bool                   `json:"update_existing"`
	Models         []BatchImportModelItem `json:"models"`
}

// BatchImportModelsResult summarizes a bulk import operation.
type BatchImportModelsResult struct {
	Created int      `json:"created"`
	Updated int      `json:"updated"`
	Skipped int      `json:"skipped"`
	Errors  []string `json:"errors,omitempty"`
}

// BatchImportModels creates (or optionally updates) multiple AI models at once,
// supporting mixed capabilities and per-row enabled/disabled states.
func (s *AIModelService) BatchImportModels(ctx context.Context, req BatchImportModelsRequest) (*BatchImportModelsResult, error) {
	if len(req.Models) == 0 {
		return nil, fmt.Errorf("models list is required")
	}
	if len(req.Models) > 100 {
		return nil, fmt.Errorf("cannot import more than 100 models at once")
	}

	provider := strings.TrimSpace(req.Provider)
	baseURL := strings.TrimSpace(req.BaseURL)
	apiKey := strings.TrimSpace(req.APIKey)

	if req.SourceModelID > 0 {
		saved, err := s.GetModel(ctx, req.SourceModelID)
		if err != nil {
			return nil, fmt.Errorf("load source model: %w", err)
		}
		baseURLOverridden := baseURL != "" && !sameNormalizedBaseURL(baseURL, saved.BaseURL)
		providerOverridden := provider != "" && !strings.EqualFold(provider, strings.TrimSpace(saved.Provider))
		reusingStoredKey := apiKey == "" || apiKey == "********"
		if (baseURLOverridden || providerOverridden) && reusingStoredKey {
			if saved.APIKey != "" || apiKey == "********" {
				return nil, ErrAPIKeyRequiredOnEndpointChange
			}
		} else if reusingStoredKey {
			apiKey = saved.APIKey
		}
		if provider == "" {
			provider = saved.Provider
		}
		if baseURL == "" {
			baseURL = saved.BaseURL
		}
	}
	if provider == "" {
		provider = localmodel.AIProviderOpenAI
	}

	res := &BatchImportModelsResult{}
	for idx, item := range req.Models {
		name := strings.TrimSpace(item.Name)
		if name == "" {
			res.Skipped++
			continue
		}
		display := strings.TrimSpace(item.DisplayName)
		if display == "" {
			display = name
		}
		caps := item.Capabilities
		if len(caps) == 0 {
			caps = aiclient.InferModelCapabilities(name)
		}
		statusVal := localmodel.AIModelStatusEnabled
		if item.Status != nil {
			statusVal = *item.Status
		}
		sortVal := item.Sort
		if sortVal == 0 {
			sortVal = idx
		}

		existing, err := s.dao.GetByName(ctx, name)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		if err == nil && existing != nil {
			if !req.UpdateExisting {
				res.Skipped++
				continue
			}
			patch := AIModelUpdatePatch{
				DisplayName:  &display,
				Provider:     &provider,
				BaseURL:      &baseURL,
				Capabilities: &caps,
				Status:       &statusVal,
			}
			if apiKey != "" && apiKey != "********" {
				keyCopy := apiKey
				patch.APIKey = &keyCopy
			}
			if item.ModelConfig != nil {
				patch.ModelConfig = item.ModelConfig
			}
			if err := s.UpdateModelPatch(ctx, existing.ID, patch); err != nil {
				res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", name, err))
				continue
			}
			res.Updated++
			continue
		}

		modelRow := &localmodel.AIModel{
			Name:            name,
			DisplayName:     display,
			Provider:        provider,
			APIKey:          apiKey,
			BaseURL:         baseURL,
			ModelConfig:     item.ModelConfig,
			Capabilities:    caps,
			Status:          statusVal,
			CostPer1KInput:  item.CostPer1KInput,
			CostPer1KOutput: item.CostPer1KOutput,
			CostPerImage:    item.CostPerImage,
			Description:     strings.TrimSpace(item.Description),
			Sort:            sortVal,
		}
		if err := s.CreateModel(ctx, modelRow); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		res.Created++
	}
	return res, nil
}

// AIUsageService 调用记录与统计服务。
type AIUsageService struct {
	dao *dao.AIUsageLogDAO
}

func NewAIUsageService(dao *dao.AIUsageLogDAO) *AIUsageService {
	return &AIUsageService{dao: dao}
}

// RecordUsage 记录一次 AI 调用。
func (s *AIUsageService) RecordUsage(ctx context.Context, log *localmodel.AIUsageLog) error {
	return s.dao.Create(ctx, log)
}

// ListUsageLogs 分页查询调用记录。
func (s *AIUsageService) ListUsageLogs(ctx context.Context, page, pageSize int, modelID, userID *uint64, status string, startTime, endTime *time.Time) ([]*localmodel.AIUsageLog, int64, error) {
	return s.dao.List(ctx, page, pageSize, modelID, userID, status, startTime, endTime)
}

// GetDailyStats 获取每日统计。
func (s *AIUsageService) GetDailyStats(ctx context.Context, days int, userID, tenantID *uint64) ([]dao.DailyStats, error) {
	endDate := time.Now()
	startDate := endDate.AddDate(0, 0, -days)
	return s.dao.GetDailyStats(ctx, startDate, endDate, userID, tenantID)
}

// GetTopUsers 获取 Top 用户排行。
func (s *AIUsageService) GetTopUsers(ctx context.Context, days int, limit int) ([]dao.UserStats, error) {
	endTime := time.Now()
	startTime := endTime.AddDate(0, 0, -days)
	return s.dao.GetTopUsers(ctx, startTime, endTime, limit)
}

// GetUsageSummary 获取用量汇总。
func (s *AIUsageService) GetUsageSummary(ctx context.Context, startTime, endTime time.Time, userID, tenantID *uint64) (*dao.UsageSummary, error) {
	return s.dao.GetUsageSummary(ctx, startTime, endTime, userID, tenantID)
}

// AIQuotaService 配额管理服务。
type AIQuotaService struct {
	dao *dao.AIQuotaDAO
}

func NewAIQuotaService(dao *dao.AIQuotaDAO) *AIQuotaService {
	return &AIQuotaService{dao: dao}
}

// GetQuota 获取配额（按优先级：user > tenant > global）。
func (s *AIQuotaService) GetQuota(ctx context.Context, userID, tenantID *uint64) (*localmodel.AIQuota, error) {
	if userID != nil {
		quota, err := s.dao.GetByScope(ctx, localmodel.AIQuotaScopeUser, userID)
		if err == nil && quota.Enabled == 1 {
			return quota, nil
		}
	}

	if tenantID != nil {
		quota, err := s.dao.GetByScope(ctx, localmodel.AIQuotaScopeTenant, tenantID)
		if err == nil && quota.Enabled == 1 {
			return quota, nil
		}
	}

	return s.dao.GetByScope(ctx, localmodel.AIQuotaScopeGlobal, nil)
}

// UpsertQuota 创建或更新配额。
func (s *AIQuotaService) UpsertQuota(ctx context.Context, quota *localmodel.AIQuota) error {
	return s.dao.Upsert(ctx, quota)
}

// ListQuotas 查询配额列表。
func (s *AIQuotaService) ListQuotas(ctx context.Context, scope string) ([]*localmodel.AIQuota, error) {
	return s.dao.List(ctx, scope)
}

// DeleteQuota 删除配额。
func (s *AIQuotaService) DeleteQuota(ctx context.Context, id uint64) error {
	return s.dao.Delete(ctx, id)
}
