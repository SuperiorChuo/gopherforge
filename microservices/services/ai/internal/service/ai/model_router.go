package ai

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	goredis "github.com/redis/go-redis/v9"
)

var (
	ErrModelNotFound           = errors.New("requested AI model not found or disabled")
	ErrModelUnavailable        = errors.New("requested AI model has no configured credentials or endpoint")
	ErrModelNotAllowed         = errors.New("requested AI model is not permitted for this caller")
	ErrModelDailyLimitExceeded = errors.New("requested AI model daily limit exceeded")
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

type dailyModelCounter struct {
	day   string
	count int64
}

// ModelRouter resolves AI providers from the unified ai_models catalog with
// resilience retries, circuit breakers, weighted/lowest-latency tier routing,
// per-model daily limit enforcement, and ordered failover.
type ModelRouter struct {
	models      *AIModelService
	fallback    aiclient.Providers
	breakers    *aiclient.CircuitBreakerRegistry
	latency     *aiclient.LatencyTracker
	redis       *goredis.Client
	dailyMu     sync.Mutex
	dailyCounts map[uint64]dailyModelCounter
	randFloat   func() float64
}

// NewModelRouter creates a unified router over ai_models + legacy fallback.
func NewModelRouter(models *AIModelService, fallback aiclient.Providers) *ModelRouter {
	return &ModelRouter{
		models:      models,
		fallback:    fallback,
		breakers:    aiclient.DefaultBreakerRegistry,
		latency:     aiclient.DefaultLatencyTracker,
		dailyCounts: make(map[uint64]dailyModelCounter),
		randFloat:   rand.Float64,
	}
}

// SetRedis injects an optional Redis client for cluster-wide per-model daily
// limit counters. When nil, an in-memory daily counter is used.
func (r *ModelRouter) SetRedis(rdb *goredis.Client) {
	if r != nil {
		r.redis = rdb
	}
}

// ModelWeightFromConfig reads an optional positive routing weight from
// AIModel.ModelConfig["weight"] (default 1, clamped to 1..1000).
func ModelWeightFromConfig(cfg map[string]any) int {
	if len(cfg) == 0 {
		return 1
	}
	w, ok := configFloat64(cfg, "weight")
	if !ok || w < 1 {
		return 1
	}
	if w > 1000 {
		return 1000
	}
	return int(w)
}

func (r *ModelRouter) withinDailyLimit(ctx context.Context, m *localmodel.AIModel) bool {
	if r == nil || m == nil || m.DailyLimit == nil || *m.DailyLimit <= 0 {
		return true
	}
	day := time.Now().UTC().Format("2006-01-02")
	if r.redis != nil {
		key := fmt.Sprintf("ai:model:daily:%d:%s", m.ID, day)
		if val, err := r.redis.Get(ctx, key).Int64(); err == nil {
			return val < int64(*m.DailyLimit)
		}
	}
	r.dailyMu.Lock()
	defer r.dailyMu.Unlock()
	c := r.dailyCounts[m.ID]
	if c.day != day {
		return true
	}
	return c.count < int64(*m.DailyLimit)
}

// RecordModelCall increments the per-model daily usage counter for modelID.
func (r *ModelRouter) RecordModelCall(ctx context.Context, modelID uint64) {
	if r == nil || modelID == 0 {
		return
	}
	day := time.Now().UTC().Format("2006-01-02")
	if r.redis != nil {
		key := fmt.Sprintf("ai:model:daily:%d:%s", modelID, day)
		pipe := r.redis.Pipeline()
		pipe.Incr(ctx, key)
		pipe.Expire(ctx, key, 25*time.Hour)
		if _, err := pipe.Exec(ctx); err == nil {
			return
		}
	}
	r.dailyMu.Lock()
	defer r.dailyMu.Unlock()
	c := r.dailyCounts[modelID]
	if c.day != day {
		c = dailyModelCounter{day: day, count: 0}
	}
	c.count++
	r.dailyCounts[modelID] = c
}

// ResolveServedPricing returns pricing metadata for the model that actually
// served a resilient call (using RouteAttribution when failover occurred),
// falling back to primaryModel when no failover attribution is present.
func (r *ModelRouter) ResolveServedPricing(
	ctx context.Context,
	attr *aiclient.RouteAttribution,
	primaryModel *localmodel.AIModel,
) (*AIModelUsagePricing, uint64, string) {
	if attr != nil {
		snap := attr.Snapshot()
		if snap.ModelID > 0 {
			if primaryModel != nil && snap.ModelID == primaryModel.ID {
				return UsagePricingFromModel(primaryModel), primaryModel.ID, primaryModel.Name
			}
			if r != nil && r.models != nil {
				if pricing, err := r.models.GetUsagePricingByID(ctx, snap.ModelID); err == nil && pricing != nil {
					return pricing, pricing.ID, pricing.Name
				}
			}
			return nil, snap.ModelID, snap.ModelName
		}
		if snap.ModelName != "" {
			return nil, 0, snap.ModelName
		}
	}
	if primaryModel != nil {
		return UsagePricingFromModel(primaryModel), primaryModel.ID, primaryModel.Name
	}
	return nil, 0, ""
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
	return r.ResolveProviderFiltered(ctx, modelID, modelName, capability, nil)
}

// ResolveProviderFiltered behaves like ResolveProvider but restricts both the
// primary candidate and every fallback candidate to models accepted by allow.
// When allow is non-nil and rejects the explicitly requested model (or all
// capable catalog models), ErrModelNotAllowed is returned.
func (r *ModelRouter) ResolveProviderFiltered(
	ctx context.Context,
	modelID uint64,
	modelName string,
	capability string,
	allow func(*localmodel.AIModel) bool,
) (aiclient.Provider, *localmodel.AIModel, error) {
	modelName = strings.TrimSpace(modelName)
	explicit := modelID > 0 || modelName != ""

	if r != nil && r.models != nil {
		var primary *localmodel.AIModel
		var err error

		if explicit {
			if modelID > 0 {
				primary, err = r.models.GetEnabledModelByID(ctx, modelID)
			} else if parsedID, parseErr := strconv.ParseUint(modelName, 10, 64); parseErr == nil && parsedID > 0 {
				primary, err = r.models.GetEnabledModelByID(ctx, parsedID)
			} else {
				primary, err = r.models.GetEnabledModelByName(ctx, modelName)
			}
			if err != nil || primary == nil || primary.Status != localmodel.AIModelStatusEnabled {
				return nil, nil, ErrModelNotFound
			}
			if !ModelHasCredentials(primary) {
				return nil, nil, ErrModelUnavailable
			}
			if allow != nil && !allow(primary) {
				return nil, nil, ErrModelNotAllowed
			}
		} else {
			enabled, listErr := r.models.ListEnabledDecryptedModels(ctx)
			foundCapable := false
			var eligible []*localmodel.AIModel
			if listErr == nil {
				for _, m := range enabled {
					if ModelHasCredentials(m) && ModelHasCapability(m, capability) {
						foundCapable = true
						if allow != nil && !allow(m) {
							continue
						}
						eligible = append(eligible, m)
					}
				}
			}
			if len(eligible) == 0 && foundCapable && allow != nil {
				return nil, nil, ErrModelNotAllowed
			}
			if len(eligible) > 0 {
				ordered := r.orderEligibleModels(ctx, eligible)
				if len(ordered) == 0 {
					return nil, nil, ErrModelDailyLimitExceeded
				}
				primary = ordered[0]
				return r.buildResilientForPrimary(ctx, primary, ordered[1:], capability, allow), primary, nil
			}
		}

		if primary != nil {
			var extras []*localmodel.AIModel
			if !r.withinDailyLimit(ctx, primary) {
				// Primary reached daily limit: try configured fallbacks before failing.
				for _, fbID := range FallbackModelIDsFromConfig(primary.ModelConfig) {
					fb, fbErr := r.models.GetEnabledModelByID(ctx, fbID)
					if fbErr == nil && ModelHasCredentials(fb) && ModelHasCapability(fb, capability) &&
						(allow == nil || allow(fb)) && r.withinDailyLimit(ctx, fb) {
						extras = append(extras, fb)
					}
				}
				if len(extras) == 0 {
					return nil, nil, ErrModelDailyLimitExceeded
				}
				primary = extras[0]
				return r.buildResilientForPrimary(ctx, primary, extras[1:], capability, allow), primary, nil
			}
			return r.buildResilientForPrimary(ctx, primary, nil, capability, allow), primary, nil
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
		Latency:    r.latency,
	}), nil, nil
}

func (r *ModelRouter) buildResilientForPrimary(
	ctx context.Context,
	primary *localmodel.AIModel,
	tierFallbacks []*localmodel.AIModel,
	capability string,
	allow func(*localmodel.AIModel) bool,
) aiclient.Provider {
	makeCandidate := func(m *localmodel.AIModel) aiclient.RouteCandidate {
		return aiclient.RouteCandidate{
			Key:          fmt.Sprintf("model:%d", m.ID),
			ModelID:      m.ID,
			ModelName:    m.Name,
			ProviderName: m.Provider,
			Weight:       ModelWeightFromConfig(m.ModelConfig),
			Provider:     BuildProviderFromModel(m),
		}
	}
	candidates := []aiclient.RouteCandidate{makeCandidate(primary)}
	seen := map[uint64]bool{primary.ID: true}
	for _, fbID := range FallbackModelIDsFromConfig(primary.ModelConfig) {
		if seen[fbID] {
			continue
		}
		fb, fbErr := r.models.GetEnabledModelByID(ctx, fbID)
		if fbErr == nil && ModelHasCredentials(fb) && ModelHasCapability(fb, capability) &&
			(allow == nil || allow(fb)) && r.withinDailyLimit(ctx, fb) {
			seen[fb.ID] = true
			candidates = append(candidates, makeCandidate(fb))
		}
	}
	for _, fb := range tierFallbacks {
		if fb == nil || seen[fb.ID] {
			continue
		}
		if r.withinDailyLimit(ctx, fb) {
			seen[fb.ID] = true
			candidates = append(candidates, makeCandidate(fb))
		}
	}
	return aiclient.NewResilientProvider(candidates, aiclient.ResilientConfig{
		MaxRetries: 2,
		BaseDelay:  250 * time.Millisecond,
		Breakers:   r.breakers,
		Latency:    r.latency,
		OnServed: func(servedCtx context.Context, cand aiclient.RouteCandidate) {
			if cand.ModelID > 0 {
				r.RecordModelCall(servedCtx, cand.ModelID)
			}
		},
	})
}

// orderEligibleModels filters out daily-limit-exhausted models, demotes
// open-circuit models behind healthy ones, and within the highest-priority
// (lowest Sort) healthy tier applies weighted or lowest-latency selection.
func (r *ModelRouter) orderEligibleModels(ctx context.Context, eligible []*localmodel.AIModel) []*localmodel.AIModel {
	var healthy, openCircuit []*localmodel.AIModel
	for _, m := range eligible {
		if !r.withinDailyLimit(ctx, m) {
			continue
		}
		key := fmt.Sprintf("model:%d", m.ID)
		if r.breakers != nil && r.breakers.IsOpen(key) {
			openCircuit = append(openCircuit, m)
		} else {
			healthy = append(healthy, m)
		}
	}
	if len(healthy) == 0 {
		return openCircuit
	}
	if len(healthy) == 1 {
		return append(healthy, openCircuit...)
	}

	// Partition the top priority tier (models sharing healthy[0].Sort).
	topSort := healthy[0].Sort
	tierEnd := 1
	for tierEnd < len(healthy) && healthy[tierEnd].Sort == topSort {
		tierEnd++
	}
	if tierEnd > 1 {
		topTier := append([]*localmodel.AIModel(nil), healthy[:tierEnd]...)
		r.orderSameSortTier(topTier)
		copy(healthy[:tierEnd], topTier)
	}
	return append(healthy, openCircuit...)
}

func (r *ModelRouter) orderSameSortTier(tier []*localmodel.AIModel) {
	if len(tier) <= 1 {
		return
	}
	hasCustomWeight := false
	totalWeight := 0
	for _, m := range tier {
		w := ModelWeightFromConfig(m.ModelConfig)
		if w > 1 {
			hasCustomWeight = true
		}
		totalWeight += w
	}
	if hasCustomWeight && totalWeight > 0 {
		rf := rand.Float64
		if r != nil && r.randFloat != nil {
			rf = r.randFloat
		}
		target := rf() * float64(totalWeight)
		acc := 0.0
		picked := 0
		for i, m := range tier {
			acc += float64(ModelWeightFromConfig(m.ModelConfig))
			if target < acc {
				picked = i
				break
			}
		}
		if picked > 0 {
			chosen := tier[picked]
			copy(tier[1:picked+1], tier[0:picked])
			tier[0] = chosen
		}
		return
	}
	// Equal weights: if latency observations exist for all models in the tier,
	// prefer the lowest EWMA latency while preserving deterministic order on ties.
	if r != nil && r.latency != nil {
		allObserved := true
		scores := make(map[uint64]float64, len(tier))
		for _, m := range tier {
			ms, ok := r.latency.ScoreMs(fmt.Sprintf("model:%d", m.ID))
			if !ok {
				allObserved = false
				break
			}
			scores[m.ID] = ms
		}
		if allObserved {
			sort.SliceStable(tier, func(i, j int) bool {
				return scores[tier[i].ID] < scores[tier[j].ID]
			})
		}
	}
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
