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
	Query      string
	TopK       int
	Mode       string // "", "hybrid", "vector", "keyword"
	SkipVector bool   // set when provider credentials are known absent
}

// HybridSearchResponse contains ranked chunk hits, fusion metadata, and structured citations.
type HybridSearchResponse struct {
	Matches        []aidao.ChunkMatch `json:"list"`
	Mode           string             `json:"mode"`
	EffectiveMode  string             `json:"effective_mode"`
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
// keyword-only retrieval for the current tenant, degrading hybrid searches to
// keyword-only when embeddings are unconfigured or unavailable.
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

	terms := aidao.ExtractSearchTerms(query)
	resp := &HybridSearchResponse{
		Matches:       []aidao.ChunkMatch{},
		Mode:          mode,
		EffectiveMode: mode,
		Terms:         terms,
		Citations:     []KBCitation{},
	}

	switch mode {
	case aidao.SearchModeKeyword:
		kwMatches, err := s.documents.KeywordSearchChunksContext(ctx, query, topK)
		if err != nil {
			return nil, fmt.Errorf("keyword search chunks: %w", err)
		}
		resp.Matches = nonNilMatches(kwMatches)
		resp.EffectiveMode = aidao.SearchModeKeyword
		resp.Citations = BuildCitations(resp.Matches)
		return resp, nil

	case aidao.SearchModeVector:
		if s.providers.Embed == nil {
			return nil, fmt.Errorf("embedding provider is not configured")
		}
		vectors, err := s.providers.Embed.Embed(ctx, []string{query})
		if err != nil {
			return nil, fmt.Errorf("embed query: %w", err)
		}
		if len(vectors) == 0 || len(vectors[0]) == 0 {
			return resp, nil
		}
		vecMatches, err := s.documents.SearchChunksContext(ctx, vectors[0], topK)
		if err != nil {
			return nil, fmt.Errorf("vector search chunks: %w", err)
		}
		resp.Matches = nonNilMatches(aidao.FuseHybridMatches(vecMatches, nil, query, terms, topK))
		resp.EffectiveMode = aidao.SearchModeVector
		resp.Citations = BuildCitations(resp.Matches)
		return resp, nil

	default: // hybrid
		candidateTopK := topK * 2
		if candidateTopK < 10 {
			candidateTopK = 10
		}
		if candidateTopK > 20 {
			candidateTopK = 20
		}

		kwMatches, err := s.documents.KeywordSearchChunksContext(ctx, query, candidateTopK)
		if err != nil {
			return nil, fmt.Errorf("keyword search chunks: %w", err)
		}

		var vecMatches []aidao.ChunkMatch
		if req.SkipVector || s.providers.Embed == nil {
			resp.Degraded = true
			resp.DegradedReason = "embed_unconfigured"
			resp.EffectiveMode = aidao.SearchModeKeyword
		} else {
			vectors, embedErr := s.providers.Embed.Embed(ctx, []string{query})
			if embedErr != nil {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				resp.Degraded = true
				resp.DegradedReason = classifyEmbedDegradation(embedErr)
				resp.EffectiveMode = aidao.SearchModeKeyword
			} else if len(vectors) > 0 && len(vectors[0]) > 0 {
				vMatches, vecErr := s.documents.SearchChunksContext(ctx, vectors[0], candidateTopK)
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

		fused := aidao.FuseHybridMatches(vecMatches, kwMatches, query, terms, topK)
		resp.Matches = nonNilMatches(fused)
		resp.Citations = BuildCitations(resp.Matches)
		return resp, nil
	}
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
