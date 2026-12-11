package ai

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
)

var (
	ErrModelNotFound    = errors.New("requested AI model not found or disabled")
	ErrModelUnavailable = errors.New("requested AI model has no configured credentials or endpoint")
)

// ModelTestResult describes the outcome of a live connectivity probe against
// a configured AIModel row.
type ModelTestResult struct {
	OK           bool            `json:"ok"`
	ModelID      uint64          `json:"model_id"`
	Model        string          `json:"model"`
	Provider     string          `json:"provider"`
	Capability   string          `json:"capability"`
	LatencyMS    int             `json:"latency_ms"`
	ReplyPreview string          `json:"reply_preview,omitempty"`
	VectorDim    int             `json:"vector_dim,omitempty"`
	Usage        *aiclient.Usage `json:"usage,omitempty"`
	Error        string          `json:"error,omitempty"`
}

// ModelRouter resolves AI providers from the unified ai_models catalog with
// resilience retries, circuit breakers, and ordered failover, falling back to
// legacy runtimeconfig Providers when no explicit or catalog model is active.
type ModelRouter struct {
	models   *AIModelService
	fallback aiclient.Providers
	breakers *aiclient.CircuitBreakerRegistry
}

// NewModelRouter creates a unified router over ai_models + legacy fallback.
func NewModelRouter(models *AIModelService, fallback aiclient.Providers) *ModelRouter {
	return &ModelRouter{
		models:   models,
		fallback: fallback,
		breakers: aiclient.DefaultBreakerRegistry,
	}
}

// BuildProviderFromModel instantiates a concrete provider (OpenAI-compat,
// Anthropic, or native Azure OpenAI) from a decrypted AIModel row.
func BuildProviderFromModel(m *localmodel.AIModel) aiclient.Provider {
	if m == nil {
		return nil
	}
	chatOpts := aiclient.ChatOptionsFromModelConfig(m.ModelConfig)
	return aiclient.NewProviders(aiclient.Options{
		Provider:    m.Provider,
		BaseURL:     m.BaseURL,
		APIKey:      m.APIKey,
		ChatModel:   m.Name,
		EmbedModel:  m.Name,
		ImageModel:  m.Name,
		ChatOptions: chatOpts,
	}).Chat
}

// ModelHasCredentials reports whether a model row can be called (either API
// key or custom local BaseURL like Ollama/vLLM is configured).
func ModelHasCredentials(m *localmodel.AIModel) bool {
	if m == nil || m.Status != localmodel.AIModelStatusEnabled {
		return false
	}
	return strings.TrimSpace(m.APIKey) != "" || strings.TrimSpace(m.BaseURL) != ""
}

// ModelHasCapability reports whether m declares capability (empty capability
// matches any model).
func ModelHasCapability(m *localmodel.AIModel, capability string) bool {
	if m == nil {
		return false
	}
	capLower := strings.ToLower(strings.TrimSpace(capability))
	if capLower == "" {
		return true
	}
	if len(m.Capabilities) == 0 {
		return capLower == localmodel.AIOperationChat
	}
	for _, c := range m.Capabilities {
		if strings.EqualFold(strings.TrimSpace(c), capLower) {
			return true
		}
	}
	return false
}

// FallbackModelIDsFromConfig reads fallback_model_id / fallback_model_ids from
// AIModel.ModelConfig.
func FallbackModelIDsFromConfig(cfg map[string]any) []uint64 {
	if len(cfg) == 0 {
		return nil
	}
	var ids []uint64
	seen := map[uint64]bool{}
	add := func(v any) {
		var id uint64
		switch n := v.(type) {
		case uint64:
			id = n
		case int:
			if n > 0 {
				id = uint64(n)
			}
		case int64:
			if n > 0 {
				id = uint64(n)
			}
		case float64:
			if n > 0 {
				id = uint64(n)
			}
		case string:
			if parsed, err := strconv.ParseUint(strings.TrimSpace(n), 10, 64); err == nil {
				id = parsed
			}
		}
		if id > 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if raw, ok := cfg["fallback_model_id"]; ok && raw != nil {
		add(raw)
	}
	if rawList, ok := cfg["fallback_model_ids"].([]any); ok {
		for _, item := range rawList {
			add(item)
		}
	}
	return ids
}

// ActiveModelsSummary reports the currently active enabled models grouped by
// capability for hybrid routing status display.
type ActiveModelsSummary struct {
	Provider         string `json:"provider,omitempty"`
	ChatModel        string `json:"chat_model,omitempty"`
	ImageModel       string `json:"image_model,omitempty"`
	ToolsModel       string `json:"tools_model,omitempty"`
	EmbedModel       string `json:"embed_model,omitempty"`
	RerankModel      string `json:"rerank_model,omitempty"`
	EnabledCount     int    `json:"enabled_count"`
	HybridModelCount int    `json:"hybrid_model_count"`
	HybridMode       bool   `json:"hybrid_mode"`
}

// SummarizeActiveModels inspects enabled models in ai_models and returns the
// highest-priority model per capability plus hybrid collaboration flags.
func (r *ModelRouter) SummarizeActiveModels(ctx context.Context) ActiveModelsSummary {
	var summary ActiveModelsSummary
	if r == nil || r.models == nil {
		return summary
	}
	enabled, err := r.models.ListEnabledDecryptedModels(ctx)
	if err != nil {
		return summary
	}
	capCoverage := map[string]bool{}
	for _, m := range enabled {
		if !ModelHasCredentials(m) {
			continue
		}
		summary.EnabledCount++
		if aiclient.IsHybridCapabilities(m.Capabilities) {
			summary.HybridModelCount++
		}
		if summary.ChatModel == "" && ModelHasCapability(m, localmodel.AIOperationChat) {
			summary.ChatModel = m.Name
			summary.Provider = m.Provider
			capCoverage["chat"] = true
		}
		if summary.ImageModel == "" && ModelHasCapability(m, localmodel.AIOperationImage) {
			summary.ImageModel = m.Name
			capCoverage["image"] = true
		}
		if summary.ToolsModel == "" && (ModelHasCapability(m, "tools") || ModelHasCapability(m, localmodel.AIOperationChat)) {
			summary.ToolsModel = m.Name
			capCoverage["tools"] = true
		}
		if summary.EmbedModel == "" && ModelHasCapability(m, localmodel.AIOperationEmbed) {
			summary.EmbedModel = m.Name
			capCoverage["embed"] = true
		}
		if summary.RerankModel == "" && ModelHasCapability(m, "rerank") {
			summary.RerankModel = m.Name
			capCoverage["rerank"] = true
		}
	}
	summary.HybridMode = summary.HybridModelCount > 0 || len(capCoverage) >= 2
	return summary
}

// HasConfiguredModel reports whether at least one enabled model in ai_models
// has usable credentials for capability.
func (r *ModelRouter) HasConfiguredModel(ctx context.Context, capability string) bool {
	if r == nil || r.models == nil {
		return false
	}
	enabled, err := r.models.ListEnabledDecryptedModels(ctx)
	if err != nil {
		return false
	}
	for _, m := range enabled {
		if ModelHasCredentials(m) && ModelHasCapability(m, capability) {
			return true
		}
	}
	return false
}

// ResolveProvider selects the target provider (explicit modelID/modelName or
// default highest-priority enabled catalog model for capability, else legacy
// runtimeconfig provider) and wraps it with resilience retry + failover.
func (r *ModelRouter) ResolveProvider(
	ctx context.Context,
	modelID uint64,
	modelName string,
	capability string,
) (aiclient.Provider, *localmodel.AIModel, error) {
	modelName = strings.TrimSpace(modelName)
	explicit := modelID > 0 || modelName != ""

	if r != nil && r.models != nil {
		var primary *localmodel.AIModel
		var err error

		if explicit {
			if modelID > 0 {
				primary, err = r.models.GetModel(ctx, modelID)
			} else if parsedID, parseErr := strconv.ParseUint(modelName, 10, 64); parseErr == nil && parsedID > 0 {
				primary, err = r.models.GetModel(ctx, parsedID)
			} else {
				primary, err = r.models.GetModelByName(ctx, modelName)
			}
			if err != nil || primary == nil || primary.Status != localmodel.AIModelStatusEnabled {
				return nil, nil, ErrModelNotFound
			}
			if !ModelHasCredentials(primary) {
				return nil, nil, ErrModelUnavailable
			}
		} else {
			enabled, listErr := r.models.ListEnabledDecryptedModels(ctx)
			if listErr == nil {
				for _, m := range enabled {
					if ModelHasCredentials(m) && ModelHasCapability(m, capability) {
						primary = m
						break
					}
				}
			}
		}

		if primary != nil {
			candidates := []aiclient.RouteCandidate{
				{Key: fmt.Sprintf("model:%d", primary.ID), Provider: BuildProviderFromModel(primary)},
			}
			seen := map[uint64]bool{primary.ID: true}
			for _, fbID := range FallbackModelIDsFromConfig(primary.ModelConfig) {
				if seen[fbID] {
					continue
				}
				fb, fbErr := r.models.GetModel(ctx, fbID)
				if fbErr == nil && ModelHasCredentials(fb) {
					seen[fb.ID] = true
					candidates = append(candidates, aiclient.RouteCandidate{
						Key:      fmt.Sprintf("model:%d", fb.ID),
						Provider: BuildProviderFromModel(fb),
					})
				}
			}
			return aiclient.NewResilientProvider(candidates, aiclient.ResilientConfig{
				MaxRetries: 2,
				BaseDelay:  250 * time.Millisecond,
				Breakers:   r.breakers,
			}), primary, nil
		}
	}

	if explicit {
		return nil, nil, ErrModelNotFound
	}

	var base aiclient.Provider
	if strings.EqualFold(capability, localmodel.AIOperationEmbed) {
		base = r.fallback.Embed
	} else {
		base = r.fallback.Chat
	}
	if base == nil {
		return nil, nil, ErrModelUnavailable
	}
	return aiclient.NewResilientProvider([]aiclient.RouteCandidate{
		{Key: "default:" + strings.ToLower(capability), Provider: base},
	}, aiclient.ResilientConfig{
		MaxRetries: 2,
		BaseDelay:  250 * time.Millisecond,
		Breakers:   r.breakers,
	}), nil, nil
}

// TestModelConnection runs a bounded 15-second live connectivity probe against
// a saved model configuration (chat or embed depending on capabilities).
func (s *AIModelService) TestModelConnection(ctx context.Context, id uint64, prompt string) (*ModelTestResult, error) {
	m, err := s.GetModel(ctx, id)
	if err != nil {
		return nil, err
	}
	res := &ModelTestResult{
		ModelID:  m.ID,
		Model:    m.Name,
		Provider: m.Provider,
	}
	if strings.TrimSpace(m.APIKey) == "" && strings.TrimSpace(m.BaseURL) == "" {
		res.OK = false
		res.Error = "model has neither api_key nor base_url configured"
		return res, nil
	}

	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	started := time.Now()

	provider := BuildProviderFromModel(m)
	embedOnly := ModelHasCapability(m, localmodel.AIOperationEmbed) && !ModelHasCapability(m, localmodel.AIOperationChat)
	if embedOnly {
		res.Capability = localmodel.AIOperationEmbed
		vecs, embedErr := provider.Embed(probeCtx, []string{"connectivity probe"})
		res.LatencyMS = int(time.Since(started).Milliseconds())
		if embedErr != nil {
			res.OK = false
			res.Error = embedErr.Error()
			return res, nil
		}
		res.OK = true
		if len(vecs) > 0 {
			res.VectorDim = len(vecs[0])
		}
		return res, nil
	}

	imageOnly := ModelHasCapability(m, localmodel.AIOperationImage) && !ModelHasCapability(m, localmodel.AIOperationChat)
	if imageOnly {
		res.Capability = localmodel.AIOperationImage
		apiVer := ""
		if m.ModelConfig != nil {
			apiVer, _ = m.ModelConfig["api_version"].(string)
		}
		discovered, discErr := aiclient.DiscoverModels(probeCtx, m.Provider, m.BaseURL, m.APIKey, apiVer)
		res.LatencyMS = int(time.Since(started).Milliseconds())
		if discErr != nil {
			res.OK = false
			res.Error = discErr.Error()
			return res, nil
		}
		found := false
		for _, dm := range discovered {
			if strings.EqualFold(dm.ID, m.Name) {
				found = true
				break
			}
		}
		res.OK = true
		if found {
			res.ReplyPreview = fmt.Sprintf("模型 %s 在上游目录中可用（共发现 %d 个模型）", m.Name, len(discovered))
		} else {
			res.ReplyPreview = fmt.Sprintf("端点连通正常（上游返回 %d 个模型）", len(discovered))
		}
		return res, nil
	}

	res.Capability = localmodel.AIOperationChat
	if strings.TrimSpace(prompt) == "" {
		prompt = "Reply with OK"
	}
	maxTokens := 32
	probeCtx = aiclient.WithChatOptions(probeCtx, aiclient.ChatOptions{MaxTokens: &maxTokens})

	var reply strings.Builder
	var usage *aiclient.Usage
	chatErr := provider.Chat(probeCtx, []aiclient.ChatMessage{
		{Role: aiclient.RoleUser, Content: prompt},
	}, func(delta aiclient.ChatDelta) error {
		if delta.Content != "" && reply.Len() < 200 {
			reply.WriteString(delta.Content)
		}
		if delta.Done && delta.Usage != nil {
			u := *delta.Usage
			usage = &u
		}
		return nil
	})
	res.LatencyMS = int(time.Since(started).Milliseconds())
	if chatErr != nil {
		res.OK = false
		res.Error = chatErr.Error()
		return res, nil
	}
	res.OK = true
	res.ReplyPreview = strings.TrimSpace(reply.String())
	res.Usage = usage
	return res, nil
}
