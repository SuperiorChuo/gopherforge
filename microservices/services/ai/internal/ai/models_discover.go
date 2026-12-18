package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/webhookx"
)

const (
	discoverModelsTimeout  = 15 * time.Second
	discoverMaxBodyBytes   = 2 * 1024 * 1024
	discoverMaxResultItems = 500
)

// DiscoveredModel represents one upstream model discovered from a provider's
// model catalog endpoint (/v1/models, /openai/models, or Ollama /api/tags).
type DiscoveredModel struct {
	ID           string   `json:"id"`
	DisplayName  string   `json:"display_name"`
	OwnedBy      string   `json:"owned_by,omitempty"`
	Capabilities []string `json:"capabilities"`
	IsHybrid     bool     `json:"is_hybrid"`
}

// DiscoverModels queries the configured upstream provider endpoint to fetch
// available model IDs and infers their capabilities (chat, image, tools, code,
// vision, embed, rerank).
func DiscoverModels(ctx context.Context, provider, baseURL, apiKey, apiVersion string) ([]DiscoveredModel, error) {
	prov := strings.ToLower(strings.TrimSpace(provider))
	if prov == "" {
		prov = "openai"
	}
	rawBase := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if rawBase == "" {
		switch prov {
		case "anthropic":
			rawBase = defaultAnthropicBaseURL
		case "gemini", "google":
			rawBase = defaultGeminiBaseURL
		case "azure":
			return nil, fmt.Errorf("azure provider requires base_url")
		default:
			rawBase = defaultOpenAIBaseURL
		}
	}
	policy := OutboundPolicy()
	if _, err := webhookx.ValidateEndpoint(ctx, rawBase, policy); err != nil {
		return nil, fmt.Errorf("invalid base_url: %w", err)
	}

	client := newOutboundHTTPClientWithPolicy(policy, discoverModelsTimeout)
	apiKey = strings.TrimSpace(apiKey)

	switch prov {
	case "anthropic":
		return discoverAnthropicModels(ctx, client, rawBase, apiKey)
	case "gemini", "google":
		return discoverGeminiModels(ctx, client, rawBase, apiKey)
	case "azure":
		return discoverAzureModels(ctx, client, rawBase, apiKey, apiVersion)
	default:
		return discoverOpenAICompatModels(ctx, client, rawBase, apiKey)
	}
}

func discoverOpenAICompatModels(ctx context.Context, client *http.Client, baseURL, apiKey string) ([]DiscoveredModel, error) {
	trimmed := strings.TrimSuffix(strings.TrimRight(baseURL, "/"), "/v1")
	endpoint := trimmed + "/v1/models"
	models, err := fetchOpenAIModelList(ctx, client, endpoint, func(req *http.Request) {
		if apiKey != "" {
			req.Header.Set("Authorization", "Bearer "+apiKey)
		}
	})
	if err == nil && len(models) > 0 {
		return models, nil
	}
	// Fallback for Ollama native /api/tags endpoint when /v1/models is unavailable.
	ollamaModels, ollamaErr := fetchOllamaTagList(ctx, client, trimmed+"/api/tags")
	if ollamaErr == nil && len(ollamaModels) > 0 {
		return ollamaModels, nil
	}
	if err != nil {
		return nil, err
	}
	return models, nil
}

func discoverAnthropicModels(ctx context.Context, client *http.Client, baseURL, apiKey string) ([]DiscoveredModel, error) {
	trimmed := strings.TrimSuffix(strings.TrimRight(baseURL, "/"), "/v1")
	endpoint := trimmed + "/v1/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("anthropic models request build: %w", err)
	}
	if apiKey != "" {
		req.Header.Set("x-api-key", apiKey)
	}
	req.Header.Set("anthropic-version", anthropicVersion)
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("anthropic models request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, apiError("anthropic", resp)
	}
	var payload struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
			Type        string `json:"type"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, discoverMaxBodyBytes)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("anthropic models response decode: %w", err)
	}
	out := make([]DiscoveredModel, 0, len(payload.Data))
	for _, item := range payload.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			continue
		}
		display := strings.TrimSpace(item.DisplayName)
		if display == "" {
			display = formatModelDisplayName(id)
		}
		caps := InferModelCapabilities(id)
		out = append(out, DiscoveredModel{
			ID:           id,
			DisplayName:  display,
			OwnedBy:      "anthropic",
			Capabilities: caps,
			IsHybrid:     IsHybridCapabilities(caps),
		})
	}
	return normalizeDiscoveredModels(out), nil
}

func discoverGeminiModels(ctx context.Context, client *http.Client, baseURL, apiKey string) ([]DiscoveredModel, error) {
	trimmed := strings.TrimRight(baseURL, "/")
	trimmed = strings.TrimSuffix(trimmed, "/v1beta")
	trimmed = strings.TrimSuffix(trimmed, "/v1")
	endpoint := trimmed + "/v1beta/models?pageSize=200"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("gemini models request build: %w", err)
	}
	if apiKey != "" {
		req.Header.Set("x-goog-api-key", apiKey)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gemini models request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, apiError("gemini", resp)
	}
	var payload struct {
		Models []struct {
			Name                       string   `json:"name"`
			DisplayName                string   `json:"displayName"`
			SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
		} `json:"models"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, discoverMaxBodyBytes)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("gemini models response decode: %w", err)
	}
	out := make([]DiscoveredModel, 0, len(payload.Models))
	for _, item := range payload.Models {
		id := strings.TrimPrefix(strings.TrimSpace(item.Name), "models/")
		if id == "" {
			continue
		}
		display := strings.TrimSpace(item.DisplayName)
		if display == "" {
			display = formatModelDisplayName(id)
		}
		caps := InferModelCapabilities(id)
		if len(item.SupportedGenerationMethods) > 0 {
			hasEmbed := false
			hasGen := false
			for _, m := range item.SupportedGenerationMethods {
				switch m {
				case "embedContent", "batchEmbedContents":
					hasEmbed = true
				case "generateContent", "streamGenerateContent":
					hasGen = true
				}
			}
			if hasEmbed && !hasGen {
				caps = []string{"embed"}
			}
		}
		out = append(out, DiscoveredModel{
			ID:           id,
			DisplayName:  display,
			OwnedBy:      "google",
			Capabilities: caps,
			IsHybrid:     IsHybridCapabilities(caps),
		})
	}
	return normalizeDiscoveredModels(out), nil
}

func discoverAzureModels(ctx context.Context, client *http.Client, baseURL, apiKey, apiVersion string) ([]DiscoveredModel, error) {
	ver := strings.TrimSpace(apiVersion)
	if ver == "" {
		ver = defaultAzureAPIVersion
	}
	trimmed := strings.TrimRight(baseURL, "/")
	setAuth := func(req *http.Request) {
		if apiKey != "" {
			req.Header.Set("api-key", apiKey)
		}
	}
	// Try Azure OpenAI /openai/models first, then /openai/deployments.
	for _, path := range []string{"/openai/models", "/openai/deployments"} {
		endpoint := fmt.Sprintf("%s%s?api-version=%s", trimmed, path, url.QueryEscape(ver))
		models, err := fetchOpenAIModelList(ctx, client, endpoint, setAuth)
		if err == nil && len(models) > 0 {
			return models, nil
		}
	}
	return fetchOpenAIModelList(ctx, client, fmt.Sprintf("%s/openai/models?api-version=%s", trimmed, url.QueryEscape(ver)), setAuth)
}

func fetchOpenAIModelList(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	setAuth func(*http.Request),
) ([]DiscoveredModel, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("models request build: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if setAuth != nil {
		setAuth(req)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("models request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, apiError("openai", resp)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, discoverMaxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("models response read: %w", err)
	}

	type rawItem struct {
		ID          string `json:"id"`
		Model       string `json:"model"`
		Name        string `json:"name"`
		DisplayName string `json:"display_name"`
		OwnedBy     string `json:"owned_by"`
	}
	var wrapped struct {
		Data   []rawItem `json:"data"`
		Models []rawItem `json:"models"`
	}
	var items []rawItem
	if err := json.Unmarshal(raw, &wrapped); err == nil && (len(wrapped.Data) > 0 || len(wrapped.Models) > 0) {
		if len(wrapped.Data) > 0 {
			items = wrapped.Data
		} else {
			items = wrapped.Models
		}
	} else {
		var direct []rawItem
		if err2 := json.Unmarshal(raw, &direct); err2 != nil {
			if err != nil {
				return nil, fmt.Errorf("models response decode: %w", err)
			}
			// Empty valid {"data":[]} response
			return []DiscoveredModel{}, nil
		}
		items = direct
	}

	out := make([]DiscoveredModel, 0, len(items))
	for _, item := range items {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			id = strings.TrimSpace(item.Model)
		}
		if id == "" {
			id = strings.TrimSpace(item.Name)
		}
		if id == "" {
			continue
		}
		display := strings.TrimSpace(item.DisplayName)
		if display == "" {
			display = formatModelDisplayName(id)
		}
		caps := InferModelCapabilities(id)
		out = append(out, DiscoveredModel{
			ID:           id,
			DisplayName:  display,
			OwnedBy:      strings.TrimSpace(item.OwnedBy),
			Capabilities: caps,
			IsHybrid:     IsHybridCapabilities(caps),
		})
	}
	return normalizeDiscoveredModels(out), nil
}

func fetchOllamaTagList(ctx context.Context, client *http.Client, endpoint string) ([]DiscoveredModel, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, apiError("ollama", resp)
	}
	var payload struct {
		Models []struct {
			Name  string `json:"name"`
			Model string `json:"model"`
		} `json:"models"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, discoverMaxBodyBytes)).Decode(&payload); err != nil {
		return nil, err
	}
	out := make([]DiscoveredModel, 0, len(payload.Models))
	for _, m := range payload.Models {
		id := strings.TrimSpace(m.Name)
		if id == "" {
			id = strings.TrimSpace(m.Model)
		}
		if id == "" {
			continue
		}
		caps := InferModelCapabilities(id)
		out = append(out, DiscoveredModel{
			ID:           id,
			DisplayName:  formatModelDisplayName(id),
			OwnedBy:      "ollama",
			Capabilities: caps,
			IsHybrid:     IsHybridCapabilities(caps),
		})
	}
	return normalizeDiscoveredModels(out), nil
}

func normalizeDiscoveredModels(items []DiscoveredModel) []DiscoveredModel {
	seen := make(map[string]struct{}, len(items))
	out := make([]DiscoveredModel, 0, len(items))
	for _, item := range items {
		key := strings.TrimSpace(item.ID)
		if key == "" {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].ID) < strings.ToLower(out[j].ID)
	})
	if len(out) > discoverMaxResultItems {
		out = out[:discoverMaxResultItems]
	}
	return out
}

// InferModelCapabilities guesses default capabilities from a model identifier so
// discovered models can be imported immediately with sensible routing tags.
func InferModelCapabilities(modelID string) []string {
	lower := strings.ToLower(strings.TrimSpace(modelID))
	if lower == "" {
		return []string{"chat"}
	}

	// 1. Rerankers
	if containsAny(lower, "rerank", "bge-reranker") {
		return []string{"rerank"}
	}
	// 2. Embeddings
	if containsAny(lower, "embedding", "embed", "bge-", "m3e", "text-embedding", "e5-", "nomic-embed", "gte-") &&
		!containsAny(lower, "chat", "instruct") {
		return []string{"embed"}
	}
	// 3. Hybrid multimodal chat + image models
	if containsAny(lower, "gemini-2.0-flash-exp-image", "gemini-2.5-flash-image", "gemini-3-pro-image", "gpt-4o-image", "gpt-5-image", "nano-banana", "omni") {
		return []string{"chat", "image", "tools", "vision"}
	}
	// 4. Dedicated image generation models
	if containsAny(lower,
		"dall-e", "dalle", "gpt-image", "imagen", "flux", "sdxl", "stable-diffusion",
		"midjourney", "cogview", "wanx", "seedream", "jimeng", "kolors", "ideogram",
		"recraft", "qwen-image", "hunyuan-image", "playground-v", "-image-gen", "image-generation",
	) {
		return []string{"image"}
	}
	// 5. Modern coding / tool-capable chat models
	if containsAny(lower, "coder", "codex", "starcoder", "codestral", "deepseek-coder") {
		return []string{"chat", "tools", "code"}
	}
	if containsAny(lower,
		"gpt-4", "gpt-5", "gpt-6", "chatgpt", "o1", "o3", "o4",
		"claude", "sonnet", "opus", "haiku",
		"gemini", "deepseek", "qwen", "glm", "kimi", "moonshot",
		"doubao", "minimax", "grok", "mistral", "llama-3", "llama-4", "yi-",
	) {
		caps := []string{"chat", "tools", "code"}
		if containsAny(lower, "gpt-4o", "gpt-5", "gpt-6", "claude-3", "claude-4", "gemini", "vl", "vision", "qvq", "pixtral") {
			caps = append(caps, "vision")
		}
		return caps
	}
	return []string{"chat"}
}

// IsHybridCapabilities reports whether capabilities combine multiple functional
// modes (e.g., chat + image, chat + tools, chat + embed).
func IsHybridCapabilities(caps []string) bool {
	if len(caps) < 2 {
		return false
	}
	unique := make(map[string]struct{}, len(caps))
	for _, c := range caps {
		n := strings.ToLower(strings.TrimSpace(c))
		if n != "" {
			unique[n] = struct{}{}
		}
	}
	return len(unique) >= 2
}

func containsAny(s string, patterns ...string) bool {
	for _, p := range patterns {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}

func formatModelDisplayName(id string) string {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return trimmed
	}
	// Strip optional org prefix (e.g. "openai/gpt-4o" -> "gpt-4o") for cleaner display.
	if idx := strings.LastIndex(trimmed, "/"); idx >= 0 && idx < len(trimmed)-1 {
		return trimmed[idx+1:]
	}
	return trimmed
}
