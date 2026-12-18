package ai

import (
	"context"
	"errors"
	"fmt"
	"strings"

	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	aidao "github.com/go-admin-kit/services/ai/internal/dao/ai"
)

// ErrInvalidSearchMode indicates a caller supplied an unsupported KB search mode.
var ErrInvalidSearchMode = errors.New("invalid knowledge search mode")

// KBCitation is a structured source reference attached to each KB hit so Agent
// runs and UI surfaces can render verifiable document provenance.
type KBCitation struct {
	Index        int      `json:"index,omitempty"`
	DocumentID   uint     `json:"document_id"`
	Title        string   `json:"title"`
	ChunkIndex   int      `json:"chunk_index"`
	Score        float64  `json:"score"`
	MatchType    string   `json:"match_type"`
	Citation     string   `json:"citation"`
	Snippet      string   `json:"snippet"`
	MatchedTerms []string `json:"matched_terms,omitempty"`
}

// HybridSearchRequest parameterizes a KB retrieval call.
type HybridSearchRequest struct {
	Query        string
	TopK         int
	Mode         string // "", "hybrid", "vector", "keyword"
	SkipVector   bool   // set when provider credentials are known absent
	CollectionID *uint
	Tags         []string
	MinScore     float64
	UseReranker  *bool
}

// HybridSearchResponse contains ranked chunk hits, fusion metadata, and structured citations.
type HybridSearchResponse struct {
	Matches        []aidao.ChunkMatch `json:"list"`
	Mode           string             `json:"mode"`
	EffectiveMode  string             `json:"effective_mode"`
	Reranked       bool               `json:"reranked,omitempty"`
	RerankModel    string             `json:"rerank_model,omitempty"`
	Degraded       bool               `json:"degraded,omitempty"`
	DegradedReason string             `json:"degraded_reason,omitempty"`
	Terms          []string           `json:"terms,omitempty"`
	Citations      []KBCitation       `json:"citations,omitempty"`
}

// BuildCitations derives deduplicated provenance cards from ranked chunk matches.
func BuildCitations(matches []aidao.ChunkMatch) []KBCitation {
	citations := make([]KBCitation, 0, len(matches))
	for _, m := range matches {
		matchType := m.MatchType
		if matchType == "" {
			matchType = aidao.MatchTypeVector
		}
		citationLabel := m.Citation
		if citationLabel == "" {
			citationLabel = aidao.FormatCitation(m.DocumentID, m.Title, m.ChunkIndex)
		}
		snippet := m.Snippet
		if snippet == "" {
			snippet = aidao.BuildChunkSnippet(m.Content, m.MatchedTerms, 220)
		}
		citations = append(citations, KBCitation{
			Index:        len(citations) + 1,
			DocumentID:   m.DocumentID,
			Title:        m.Title,
			ChunkIndex:   m.ChunkIndex,
			Score:        m.Score,
			MatchType:    matchType,
			Citation:     citationLabel,
			Snippet:      snippet,
			MatchedTerms: m.MatchedTerms,
		})
	}
	return citations
}

// SearchWithOptions executes hybrid (pgvector + keyword RRF), vector-only, or
// keyword-only retrieval for the current tenant, optionally restricted to a
// collection and post-processed through an external Reranker when configured.
func (s *KnowledgeService) SearchWithOptions(ctx context.Context, req HybridSearchRequest) (*HybridSearchResponse, error) {
	mode, err := aidao.NormalizeSearchMode(req.Mode)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidSearchMode, err)
	}
	topK := aidao.ClampTopK(req.TopK)
	query := strings.TrimSpace(req.Query)
	if query == "" {
		return &HybridSearchResponse{
			Matches:       []aidao.ChunkMatch{},
			Mode:          mode,
			EffectiveMode: mode,
			Citations:     []KBCitation{},
		}, nil
	}
	if s == nil || s.documents == nil {
		return nil, fmt.Errorf("knowledge base repository is not configured")
	}

	// Determine whether reranking should run when a rerank model/URL is configured.
	wantRerank := true
	if req.UseReranker != nil {
		wantRerank = *req.UseReranker
	} else if req.CollectionID != nil && s.collections != nil {
		if col, colErr := s.collections.GetContext(ctx, *req.CollectionID); colErr == nil && col != nil {
			wantRerank = col.RerankEnabled
		}
	}
	var rerankCfg *RerankConfig
	if wantRerank && s.router != nil {
		rerankCfg = s.router.ResolveRerankConfig(ctx)
	} else if wantRerank {
		rerankCfg = (&ModelRouter{}).ResolveRerankConfig(ctx)
	}

	fetchTopK := topK
	if rerankCfg != nil {
		fetchTopK = topK * 3
		if fetchTopK < 12 {
			fetchTopK = 12
		}
		if fetchTopK > 20 {
			fetchTopK = 20
		}
	}

	terms := aidao.ExtractSearchTerms(query)
	resp := &HybridSearchResponse{
		Matches:       []aidao.ChunkMatch{},
		Mode:          mode,
		EffectiveMode: mode,
		Terms:         terms,
		Citations:     []KBCitation{},
	}

	var candidates []aidao.ChunkMatch
	switch mode {
	case aidao.SearchModeKeyword:
		kwMatches, err := s.documents.KeywordSearchChunksV2Context(ctx, query, fetchTopK, req.CollectionID, req.Tags)
		if err != nil {
			return nil, fmt.Errorf("keyword search chunks: %w", err)
		}
		candidates = nonNilMatches(kwMatches)
		resp.EffectiveMode = aidao.SearchModeKeyword

	case aidao.SearchModeVector:
		vectors, err := s.embedTexts(ctx, []string{query})
		if err != nil {
			return nil, fmt.Errorf("embed query: %w", err)
		}
		if len(vectors) == 0 || len(vectors[0]) == 0 {
			return resp, nil
		}
		vecMatches, err := s.documents.SearchChunksV2Context(ctx, aidao.VectorSearchOptions{
			Embedding:           vectors[0],
			TopK:                fetchTopK,
			CollectionID:        req.CollectionID,
			Tags:                req.Tags,
			EnableIterativeScan: len(req.Tags) > 0,
		})
		if err != nil {
			return nil, fmt.Errorf("vector search chunks: %w", err)
		}
		candidates = nonNilMatches(aidao.FuseHybridMatches(vecMatches, nil, query, terms, fetchTopK))
		resp.EffectiveMode = aidao.SearchModeVector

	default: // hybrid
		candidateTopK := fetchTopK * 2
		if candidateTopK < 10 {
			candidateTopK = 10
		}
		if candidateTopK > 20 {
			candidateTopK = 20
		}

		kwMatches, err := s.documents.KeywordSearchChunksV2Context(ctx, query, candidateTopK, req.CollectionID, req.Tags)
		if err != nil {
			return nil, fmt.Errorf("keyword search chunks: %w", err)
		}

		var vecMatches []aidao.ChunkMatch
		embedder := s.resolveEmbedProvider(ctx)
		if req.SkipVector || embedder == nil {
			resp.Degraded = true
			resp.DegradedReason = "embed_unconfigured"
			resp.EffectiveMode = aidao.SearchModeKeyword
		} else {
			vectors, embedErr := s.embedTexts(ctx, []string{query})
			if embedErr != nil {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				resp.Degraded = true
				resp.DegradedReason = classifyEmbedDegradation(embedErr)
				resp.EffectiveMode = aidao.SearchModeKeyword
			} else if len(vectors) > 0 && len(vectors[0]) > 0 {
				vMatches, vecErr := s.documents.SearchChunksV2Context(ctx, aidao.VectorSearchOptions{
					Embedding:           vectors[0],
					TopK:                candidateTopK,
					CollectionID:        req.CollectionID,
					Tags:                req.Tags,
					EnableIterativeScan: len(req.Tags) > 0,
				})
				if vecErr != nil {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
					resp.Degraded = true
					resp.DegradedReason = "vector_search_unavailable"
					resp.EffectiveMode = aidao.SearchModeKeyword
				} else {
					vecMatches = vMatches
				}
			} else {
				resp.Degraded = true
				resp.DegradedReason = "embed_empty_vector"
				resp.EffectiveMode = aidao.SearchModeKeyword
			}
		}

		candidates = nonNilMatches(aidao.FuseHybridMatches(vecMatches, kwMatches, query, terms, fetchTopK))
	}

	if rerankCfg != nil && len(candidates) > 1 {
		if reranked, rErr := RerankMatches(ctx, *rerankCfg, query, candidates, topK); rErr == nil && len(reranked) > 0 {
			candidates = reranked
			resp.Reranked = true
			resp.RerankModel = rerankCfg.Model
		}
	}
	if req.MinScore > 0 {
		candidates = filterMatchesByMinScore(candidates, req.MinScore)
	}
	if len(candidates) > topK {
		candidates = candidates[:topK]
	}

	resp.Matches = nonNilMatches(candidates)
	resp.Citations = BuildCitations(resp.Matches)
	return resp, nil
}

func filterMatchesByMinScore(matches []aidao.ChunkMatch, minScore float64) []aidao.ChunkMatch {
	if minScore <= 0 || len(matches) == 0 {
		return matches
	}
	filtered := make([]aidao.ChunkMatch, 0, len(matches))
	for _, m := range matches {
		if m.Score >= minScore {
			filtered = append(filtered, m)
		}
	}
	return filtered
}

func nonNilMatches(in []aidao.ChunkMatch) []aidao.ChunkMatch {
	if in == nil {
		return []aidao.ChunkMatch{}
	}
	return in
}

func classifyEmbedDegradation(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, aiclient.ErrAnthropicEmbeddingsUnsupported) {
		return "embed_unsupported"
	}
	return "embed_unavailable"
}
