package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	aidao "github.com/go-admin-kit/services/ai/internal/dao/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"
	"gorm.io/gorm"
)

// ComputeContentHash returns the SHA-256 hex digest of normalized document text
// so incremental URL sync can skip unchanged pages without re-embedding.
func ComputeContentHash(content string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(content)))
	return hex.EncodeToString(sum[:])
}

// DebugRetrievalRequest parameterizes a 3-way RAG retrieval inspection run.
type DebugRetrievalRequest struct {
	Query        string   `json:"query"`
	TopK         int      `json:"top_k"`
	CollectionID *uint    `json:"collection_id"`
	Tags         []string `json:"tags,omitempty"`
	MinScore     float64  `json:"min_score,omitempty"`
	UseReranker  *bool    `json:"use_reranker"`
	SkipVector   bool     `json:"skip_vector"`
}

// DebugRetrievalTimings breaks down retrieval latency across each pipeline stage.
type DebugRetrievalTimings struct {
	KeywordMs int64 `json:"keyword_ms"`
	EmbedMs   int64 `json:"embed_ms"`
	VectorMs  int64 `json:"vector_ms"`
	RerankMs  int64 `json:"rerank_ms"`
	TotalMs   int64 `json:"total_ms"`
}

// DebugRetrievalItem compares Vector, Keyword, Hybrid RRF, and Rerank ranks/scores for one chunk.
type DebugRetrievalItem struct {
	DocumentID   uint     `json:"document_id"`
	Title        string   `json:"title"`
	ChunkIndex   int      `json:"chunk_index"`
	Content      string   `json:"content"`
	Snippet      string   `json:"snippet"`
	Citation     string   `json:"citation"`
	MatchType    string   `json:"match_type"`
	MatchedTerms []string `json:"matched_terms,omitempty"`
	VectorRank   int      `json:"vector_rank"`
	VectorScore  float64  `json:"vector_score"`
	KeywordRank  int      `json:"keyword_rank"`
	KeywordScore float64  `json:"keyword_score"`
	RRFRank      int      `json:"rrf_rank"`
	RRFScore     float64  `json:"rrf_score"`
	RerankRank   int      `json:"rerank_rank"`
	RerankScore  float64  `json:"rerank_score"`
	FinalRank    int      `json:"final_rank"`
	FinalScore   float64  `json:"final_score"`
}

// DebugRetrievalResponse returns full diagnostic visibility into RAG recall and ranking.
type DebugRetrievalResponse struct {
	Query          string                `json:"query"`
	TopK           int                   `json:"top_k"`
	Terms          []string              `json:"terms"`
	Reranked       bool                  `json:"reranked"`
	RerankModel    string                `json:"rerank_model,omitempty"`
	Degraded       bool                  `json:"degraded"`
	DegradedReason string                `json:"degraded_reason,omitempty"`
	Timings        DebugRetrievalTimings `json:"timings"`
	KeywordCount   int                   `json:"keyword_count"`
	VectorCount    int                   `json:"vector_count"`
	Items          []DebugRetrievalItem  `json:"items"`
}

// DebugRetrieval runs keyword, vector, hybrid RRF fusion, and optional reranking
// while capturing per-stage timings and rank/score deltas for each matched chunk.
func (s *KnowledgeService) DebugRetrieval(ctx context.Context, req DebugRetrievalRequest) (*DebugRetrievalResponse, error) {
	startedTotal := time.Now()
	topK := aidao.ClampTopK(req.TopK)
	query := strings.TrimSpace(req.Query)
	if query == "" {
		return &DebugRetrievalResponse{
			Query: "",
			TopK:  topK,
			Terms: []string{},
			Items: []DebugRetrievalItem{},
		}, nil
	}
	if s == nil || s.documents == nil {
		return nil, fmt.Errorf("knowledge base repository is not configured")
	}

	terms := aidao.ExtractSearchTerms(query)
	resp := &DebugRetrievalResponse{
		Query: query,
		TopK:  topK,
		Terms: terms,
		Items: []DebugRetrievalItem{},
	}

	candidateTopK := topK * 3
	if candidateTopK < 12 {
		candidateTopK = 12
	}
	if candidateTopK > 20 {
		candidateTopK = 20
	}

	// Stage 1: Keyword / BM25 recall (with optional Tags filter)
	tKW := time.Now()
	kwMatches, err := s.documents.KeywordSearchChunksV2Context(ctx, query, candidateTopK, req.CollectionID, req.Tags)
	resp.Timings.KeywordMs = time.Since(tKW).Milliseconds()
	if err != nil {
		return nil, fmt.Errorf("keyword search chunks: %w", err)
	}
	resp.KeywordCount = len(kwMatches)

	// Stage 2: Embedding + pgvector similarity recall
	var vecMatches []aidao.ChunkMatch
	embedder := s.resolveEmbedProvider(ctx)
	if req.SkipVector || embedder == nil {
		resp.Degraded = true
		resp.DegradedReason = "embed_unconfigured"
	} else {
		tEmbed := time.Now()
		vectors, embedErr := s.embedTexts(ctx, []string{query})
		resp.Timings.EmbedMs = time.Since(tEmbed).Milliseconds()
		if embedErr != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			resp.Degraded = true
			resp.DegradedReason = classifyEmbedDegradation(embedErr)
		} else if len(vectors) > 0 && len(vectors[0]) > 0 {
			tVec := time.Now()
			vMatches, vecErr := s.documents.SearchChunksV2Context(ctx, aidao.VectorSearchOptions{
				Embedding:           vectors[0],
				TopK:                candidateTopK,
				CollectionID:        req.CollectionID,
				Tags:                req.Tags,
				EnableIterativeScan: len(req.Tags) > 0,
			})
			resp.Timings.VectorMs = time.Since(tVec).Milliseconds()
			if vecErr != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				resp.Degraded = true
				resp.DegradedReason = "vector_search_unavailable"
			} else {
				vecMatches = vMatches
			}
		} else {
			resp.Degraded = true
			resp.DegradedReason = "embed_empty_vector"
		}
	}
	resp.VectorCount = len(vecMatches)

	// Build rank lookup maps for Vector & Keyword stages.
	chunkKey := func(docID uint, idx int) string { return fmt.Sprintf("%d:%d", docID, idx) }
	type rankScore struct {
		rank  int
		score float64
	}
	vecRankMap := make(map[string]rankScore, len(vecMatches))
	for i, m := range vecMatches {
		vecRankMap[chunkKey(m.DocumentID, m.ChunkIndex)] = rankScore{rank: i + 1, score: m.Score}
	}
	kwRankMap := make(map[string]rankScore, len(kwMatches))
	for i, m := range kwMatches {
		kwRankMap[chunkKey(m.DocumentID, m.ChunkIndex)] = rankScore{rank: i + 1, score: m.Score}
	}

	// Stage 3: Hybrid RRF Fusion
	fused := nonNilMatches(aidao.FuseHybridMatches(vecMatches, kwMatches, query, terms, candidateTopK))
	rrfRankMap := make(map[string]rankScore, len(fused))
	for i, m := range fused {
		rrfRankMap[chunkKey(m.DocumentID, m.ChunkIndex)] = rankScore{rank: i + 1, score: m.Score}
	}

	// Stage 4: Optional Reranker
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

	finalMatches := fused
	rerankMap := map[string]rankScore{}
	if rerankCfg != nil && len(fused) > 1 {
		tRerank := time.Now()
		if reranked, rErr := RerankMatches(ctx, *rerankCfg, query, fused, topK); rErr == nil && len(reranked) > 0 {
			resp.Timings.RerankMs = time.Since(tRerank).Milliseconds()
			resp.Reranked = true
			resp.RerankModel = rerankCfg.Model
			for i, m := range reranked {
				rerankMap[chunkKey(m.DocumentID, m.ChunkIndex)] = rankScore{rank: i + 1, score: m.Score}
			}
			finalMatches = reranked
		}
	}
	if req.MinScore > 0 {
		finalMatches = filterMatchesByMinScore(finalMatches, req.MinScore)
	}
	if len(finalMatches) > topK {
		finalMatches = finalMatches[:topK]
	}

	items := make([]DebugRetrievalItem, 0, len(finalMatches))
	for i, m := range finalMatches {
		k := chunkKey(m.DocumentID, m.ChunkIndex)
		vr := vecRankMap[k]
		kr := kwRankMap[k]
		rr := rrfRankMap[k]
		re := rerankMap[k]

		snippet := m.Snippet
		if snippet == "" {
			snippet = aidao.BuildChunkSnippet(m.Content, m.MatchedTerms, 240)
		}
		citation := m.Citation
		if citation == "" {
			citation = aidao.FormatCitation(m.DocumentID, m.Title, m.ChunkIndex)
		}
		items = append(items, DebugRetrievalItem{
			DocumentID:   m.DocumentID,
			Title:        m.Title,
			ChunkIndex:   m.ChunkIndex,
			Content:      m.Content,
			Snippet:      snippet,
			Citation:     citation,
			MatchType:    m.MatchType,
			MatchedTerms: m.MatchedTerms,
			VectorRank:   vr.rank,
			VectorScore:  vr.score,
			KeywordRank:  kr.rank,
			KeywordScore: kr.score,
			RRFRank:      rr.rank,
			RRFScore:     rr.score,
			RerankRank:   re.rank,
			RerankScore:  re.score,
			FinalRank:    i + 1,
			FinalScore:   m.Score,
		})
	}
	resp.Items = items
	resp.Timings.TotalMs = time.Since(startedTotal).Milliseconds()
	return resp, nil
}

// SyncURLDocumentResult reports the outcome of an incremental URL refresh.
type SyncURLDocumentResult struct {
	ID             uint      `json:"id"`
	Title          string    `json:"title"`
	Changed        bool      `json:"changed"`
	SyncStatus     string    `json:"sync_status"`
	ChunkCount     int       `json:"chunk_count"`
	ReusedChunks   int       `json:"reused_chunks,omitempty"`
	EmbeddedChunks int       `json:"embedded_chunks,omitempty"`
	EmbedModel     string    `json:"embed_model,omitempty"`
	ContentHash    string    `json:"content_hash"`
	SyncedAt       time.Time `json:"synced_at"`
}

// SyncURLDocument re-fetches a URL-sourced KB document and skips re-embedding
// when the SHA-256 content hash matches the previously indexed version.
func (s *KnowledgeService) SyncURLDocument(
	ctx context.Context,
	documentID uint,
	policy webhookx.Policy,
	force bool,
) (*SyncURLDocumentResult, error) {
	if s == nil || s.documents == nil {
		return nil, fmt.Errorf("knowledge base repository is not configured")
	}
	doc, err := s.documents.GetContext(ctx, documentID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrDocumentNotFound
		}
		return nil, err
	}
	if doc.SourceType != localmodel.AIDocSourceURL || strings.TrimSpace(doc.SourceURI) == "" {
		return nil, fmt.Errorf("document %d is not a URL-sourced document", documentID)
	}

	now := time.Now()
	parsed, fetchErr := FetchURLDocument(ctx, doc.SourceURI, policy)
	if fetchErr != nil {
		_ = s.documents.UpdateSyncMetadataContext(ctx, doc.ID, map[string]any{
			"last_synced_at": &now,
			"sync_status":    "error",
			"error_msg":      fetchErr.Error(),
		})
		return nil, fetchErr
	}

	newHash := ComputeContentHash(parsed.Content)
	oldHash := strings.TrimSpace(doc.ContentHash)
	if oldHash == "" && strings.TrimSpace(doc.Content) != "" {
		oldHash = ComputeContentHash(doc.Content)
	}

	if !force && oldHash != "" && newHash == oldHash {
		_ = s.documents.UpdateSyncMetadataContext(ctx, doc.ID, map[string]any{
			"last_synced_at": &now,
			"content_hash":   newHash,
			"sync_status":    "unchanged",
			"error_msg":      "",
		})
		return &SyncURLDocumentResult{
			ID:          doc.ID,
			Title:       doc.Title,
			Changed:     false,
			SyncStatus:  "unchanged",
			ChunkCount:  doc.ChunkCount,
			ContentHash: newHash,
			SyncedAt:    now,
		}, nil
	}

	// Content changed — compute chunk-level diff embeddings BEFORE touching DB
	// so any upstream embed failure preserves existing vectors intact.
	cSize, cOverlap := normalizeChunkParams(doc.ChunkSize, doc.ChunkOverlap)
	richChunks, stats, embedErr := s.prepareAndEmbedChunksWithDiff(ctx, doc.ID, doc.Title, parsed.Content, cSize, cOverlap, false, !force)
	if embedErr != nil {
		_ = s.documents.UpdateSyncMetadataContext(ctx, doc.ID, map[string]any{
			"last_synced_at": &now,
			"sync_status":    "error",
			"error_msg":      embedErr.Error(),
		})
		return nil, embedErr
	}
	doc.Content = parsed.Content
	doc.ContentHash = newHash
	doc.ChunkSize = cSize
	doc.ChunkOverlap = cOverlap
	doc.UpdatedAt = now
	if err := s.documents.ReplaceDocumentChunksV2Context(ctx, doc, false, richChunks, map[string]any{
		"last_synced_at": &now,
		"sync_status":    "synced",
	}); err != nil {
		return nil, err
	}
	return &SyncURLDocumentResult{
		ID:             doc.ID,
		Title:          doc.Title,
		Changed:        true,
		SyncStatus:     "synced",
		ChunkCount:     stats.TotalChunks,
		ReusedChunks:   stats.ReusedChunks,
		EmbeddedChunks: stats.EmbeddedChunks,
		EmbedModel:     stats.EmbedModel,
		ContentHash:    newHash,
		SyncedAt:       now,
	}, nil
}

// UpdateDocumentSyncInterval configures periodic URL sync minutes (0 = manual only).
func (s *KnowledgeService) UpdateDocumentSyncInterval(ctx context.Context, documentID uint, intervalMinutes int) error {
	if intervalMinutes < 0 {
		intervalMinutes = 0
	}
	return s.documents.UpdateSyncMetadataContext(ctx, documentID, map[string]any{
		"sync_interval_minutes": intervalMinutes,
	})
}

// SyncDueURLDocuments refreshes URL documents whose sync_interval_minutes has elapsed.
func (s *KnowledgeService) SyncDueURLDocuments(ctx context.Context, policy webhookx.Policy, limit int) (checked int, synced int) {
	if s == nil || s.documents == nil {
		return 0, 0
	}
	docs, err := s.documents.ListAutoSyncURLDocumentsContext(ctx, limit)
	if err != nil {
		return 0, 0
	}
	now := time.Now()
	for _, doc := range docs {
		if ctx.Err() != nil {
			break
		}
		if doc.SyncIntervalMinutes <= 0 {
			continue
		}
		interval := time.Duration(doc.SyncIntervalMinutes) * time.Minute
		if doc.LastSyncedAt != nil && now.Sub(*doc.LastSyncedAt) < interval {
			continue
		}
		if doc.TenantID == 0 {
			continue
		}
		checked++
		tCtx := tenant.WithContext(ctx, doc.TenantID)
		if res, err := s.SyncURLDocument(tCtx, doc.ID, policy, false); err == nil && res != nil && res.Changed {
			synced++
		}
	}
	return checked, synced
}
