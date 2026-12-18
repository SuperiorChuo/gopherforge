package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	aidao "github.com/go-admin-kit/services/ai/internal/dao/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
)

// RerankConfig describes a standard Cohere / Jina / SiliconFlow / BGE /v1/rerank endpoint.
type RerankConfig struct {
	BaseURL string
	APIKey  string
	Model   string
}

// ResolveRerankConfig looks for an enabled ai_models row declaring capability
// "rerank", falling back to AI_RERANK_URL / AI_RERANK_API_KEY / AI_RERANK_MODEL.
func (r *ModelRouter) ResolveRerankConfig(ctx context.Context) *RerankConfig {
	cfg, _ := r.ResolveRerankConfigFiltered(ctx, "", nil)
	return cfg
}

// ResolveRerankConfigFiltered resolves a reranker config matching an optional
// explicit modelName and caller allowlist (for Gateway /v1/rerank).
func (r *ModelRouter) ResolveRerankConfigFiltered(
	ctx context.Context,
	modelName string,
	allow func(*localmodel.AIModel) bool,
) (*RerankConfig, error) {
	modelName = strings.TrimSpace(modelName)
	if r != nil && r.models != nil {
		if modelName != "" {
			m, err := r.models.GetEnabledModelByName(ctx, modelName)
			if err != nil || m == nil {
				return nil, ErrModelNotFound
			}
			if !ModelHasCredentials(m) || !ModelHasCapability(m, "rerank") {
				return nil, ErrModelUnavailable
			}
			if allow != nil && !allow(m) {
				return nil, ErrModelNotAllowed
			}
			return &RerankConfig{
				BaseURL: strings.TrimSpace(m.BaseURL),
				APIKey:  strings.TrimSpace(m.APIKey),
				Model:   strings.TrimSpace(m.Name),
			}, nil
		}
		enabled, err := r.models.ListEnabledDecryptedModels(ctx)
		if err == nil {
			foundCapable := false
			for _, m := range enabled {
				if ModelHasCredentials(m) && ModelHasCapability(m, "rerank") {
					foundCapable = true
					if allow != nil && !allow(m) {
						continue
					}
					return &RerankConfig{
						BaseURL: strings.TrimSpace(m.BaseURL),
						APIKey:  strings.TrimSpace(m.APIKey),
						Model:   strings.TrimSpace(m.Name),
					}, nil
				}
			}
			if foundCapable && allow != nil {
				return nil, ErrModelNotAllowed
			}
		}
	}
	if modelName != "" {
		return nil, ErrModelNotFound
	}
	url := strings.TrimSpace(os.Getenv("AI_RERANK_URL"))
	if url == "" {
		return nil, ErrModelUnavailable
	}
	return &RerankConfig{
		BaseURL: url,
		APIKey:  strings.TrimSpace(os.Getenv("AI_RERANK_API_KEY")),
		Model:   strings.TrimSpace(os.Getenv("AI_RERANK_MODEL")),
	}, nil
}

// RerankDocumentItem is one scored document returned by RerankDocuments.
type RerankDocumentItem struct {
	Index          int     `json:"index"`
	RelevanceScore float64 `json:"relevance_score"`
	Document       string  `json:"document,omitempty"`
}

// RerankDocuments invokes a Cohere/Jina/SiliconFlow-compatible /v1/rerank
// endpoint over raw document strings for the OpenAI-style Gateway /v1/rerank API.
func RerankDocuments(ctx context.Context, cfg RerankConfig, query string, docs []string, topN int, returnDocs bool) ([]RerankDocumentItem, error) {
	if len(docs) == 0 {
		return []RerankDocumentItem{}, nil
	}
	if strings.TrimSpace(cfg.BaseURL) == "" {
		return nil, ErrModelUnavailable
	}
	matches := make([]aidao.ChunkMatch, len(docs))
	for i, d := range docs {
		matches[i] = aidao.ChunkMatch{ChunkIndex: i, Content: d}
	}
	if len(docs) == 1 {
		item := RerankDocumentItem{Index: 0, RelevanceScore: 1.0}
		if returnDocs {
			item.Document = docs[0]
		}
		return []RerankDocumentItem{item}, nil
	}
	ranked, err := RerankMatches(ctx, cfg, query, matches, topN)
	if err != nil {
		return nil, err
	}
	out := make([]RerankDocumentItem, 0, len(ranked))
	for _, m := range ranked {
		item := RerankDocumentItem{
			Index:          m.ChunkIndex,
			RelevanceScore: m.Score,
		}
		if returnDocs {
			item.Document = m.Content
		}
		out = append(out, item)
	}
	return out, nil
}

type rerankAPIRequest struct {
	Model           string   `json:"model,omitempty"`
	Query           string   `json:"query"`
	Documents       []string `json:"documents"`
	TopN            int      `json:"top_n,omitempty"`
	ReturnDocuments bool     `json:"return_documents"`
}

type rerankAPIResponse struct {
	Results []struct {
		Index          int     `json:"index"`
		RelevanceScore float64 `json:"relevance_score"`
		Score          float64 `json:"score"`
	} `json:"results"`
}

const rerankHTTPTimeout = 8 * time.Second

// RerankMatches invokes a standard /v1/rerank endpoint (Cohere, Jina,
// SiliconFlow, BGE-Reranker/TEI) and reorders matches by relevance_score.
func RerankMatches(ctx context.Context, cfg RerankConfig, query string, matches []aidao.ChunkMatch, topK int) ([]aidao.ChunkMatch, error) {
	if len(matches) <= 1 || strings.TrimSpace(cfg.BaseURL) == "" {
		return matches, nil
	}
	endpoint := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if !strings.HasSuffix(strings.ToLower(endpoint), "/rerank") {
		if strings.HasSuffix(strings.ToLower(endpoint), "/v1") {
			endpoint += "/rerank"
		} else {
			endpoint += "/v1/rerank"
		}
	}

	docs := make([]string, len(matches))
	for i, m := range matches {
		if m.Title != "" {
			docs[i] = m.Title + "\n" + m.Content
		} else {
			docs[i] = m.Content
		}
	}
	if topK <= 0 || topK > len(matches) {
		topK = len(matches)
	}

	payload, err := json.Marshal(rerankAPIRequest{
		Model:           cfg.Model,
		Query:           query,
		Documents:       docs,
		TopN:            topK,
		ReturnDocuments: false,
	})
	if err != nil {
		return nil, err
	}

	if err := aiclient.ValidateEndpointURL(ctx, endpoint); err != nil {
		return nil, fmt.Errorf("invalid rerank endpoint: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}

	resp, err := aiclient.NewOutboundHTTPClient(rerankHTTPTimeout).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("reranker HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed rerankAPIResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode rerank response: %w", err)
	}
	if len(parsed.Results) == 0 {
		return nil, fmt.Errorf("reranker returned empty results")
	}

	type scored struct {
		match aidao.ChunkMatch
		score float64
	}
	seen := make(map[int]bool, len(parsed.Results))
	items := make([]scored, 0, len(parsed.Results))
	for _, r := range parsed.Results {
		if r.Index < 0 || r.Index >= len(matches) || seen[r.Index] {
			continue
		}
		seen[r.Index] = true
		sc := r.RelevanceScore
		if sc == 0 && r.Score > 0 {
			sc = r.Score
		}
		if math.IsNaN(sc) || math.IsInf(sc, 0) || sc < 0 {
			sc = 0
		}
		m := matches[r.Index]
		m.Score = math.Round(sc*10000) / 10000
		items = append(items, scored{match: m, score: sc})
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("reranker returned no valid indices")
	}

	sort.SliceStable(items, func(i, j int) bool {
		return items[i].score > items[j].score
	})
	if len(items) > topK {
		items = items[:topK]
	}
	out := make([]aidao.ChunkMatch, len(items))
	for i, it := range items {
		out[i] = it.match
	}
	return out, nil
}
