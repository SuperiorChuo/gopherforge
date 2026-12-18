package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	aidao "github.com/go-admin-kit/services/ai/internal/dao/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
)

// AgenticSearchRequest configures multi-hop query rewriting and iterative KB retrieval.
type AgenticSearchRequest struct {
	Query        string   `json:"query" binding:"required"`
	TopK         int      `json:"top_k"`
	CollectionID *uint    `json:"collection_id"`
	Tags         []string `json:"tags"`
	MinScore     float64  `json:"min_score"`
	MaxHops      int      `json:"max_hops"`
	UseReranker  *bool    `json:"use_reranker"`
	SkipVector   bool     `json:"skip_vector"`
}

// AgenticSearchHop records one retrieval hop's executed queries and hit count.
type AgenticSearchHop struct {
	Hop      int      `json:"hop"`
	Queries  []string `json:"queries"`
	HitCount int      `json:"hit_count"`
	Degraded bool     `json:"degraded,omitempty"`
}

// AgenticSearchResponse aggregates cross-hop deduplicated hits, citations, and hop trace.
type AgenticSearchResponse struct {
	OriginalQuery    string             `json:"original_query"`
	RewrittenQueries []string           `json:"rewritten_queries"`
	Hops             []AgenticSearchHop `json:"hops"`
	Matches          []aidao.ChunkMatch `json:"list"`
	Citations        []KBCitation       `json:"citations"`
	EffectiveMode    string             `json:"effective_mode"`
	Reranked         bool               `json:"reranked,omitempty"`
	RerankModel      string             `json:"rerank_model,omitempty"`
	Degraded         bool               `json:"degraded,omitempty"`
}

// AgenticSearch performs Wave 3 Agentic RAG:
//   - Hop 1: query rewriting/expansion -> multi-query hybrid retrieval -> cross-query RRF fusion
//   - Hop 2..N (up to MaxHops <= 3): extracts follow-up bridge queries from initial
//     evidence to resolve multi-hop questions, merges new evidence, reranks, and
//     emits unified [1..N] citations.
func (s *KnowledgeService) AgenticSearch(ctx context.Context, req AgenticSearchRequest) (*AgenticSearchResponse, error) {
	query := strings.TrimSpace(req.Query)
	if query == "" {
		return &AgenticSearchResponse{
			OriginalQuery:    "",
			RewrittenQueries: []string{},
			Hops:             []AgenticSearchHop{},
			Matches:          []aidao.ChunkMatch{},
			Citations:        []KBCitation{},
			EffectiveMode:    aidao.SearchModeHybrid,
		}, nil
	}
	if s == nil || s.documents == nil {
		return nil, fmt.Errorf("knowledge base repository is not configured")
	}

	topK := aidao.ClampTopK(req.TopK)
	maxHops := req.MaxHops
	if maxHops <= 0 {
		maxHops = 2
	} else if maxHops > 3 {
		maxHops = 3
	}

	rewritten := s.rewriteSearchQueries(ctx, query)
	hop1Queries := dedupeStringList(append([]string{query}, rewritten...), 4)

	buckets := make(map[agenticAggKey]*agenticAggBucket)
	var hops []AgenticSearchHop
	degraded := false
	effectiveMode := aidao.SearchModeHybrid
	seenQueries := make(map[string]bool)

	runHop := func(hopNum int, queries []string) int {
		var executed []string
		hopHits := 0
		hopDegraded := false
		for _, q := range queries {
			qNorm := strings.ToLower(strings.TrimSpace(q))
			if qNorm == "" || seenQueries[qNorm] {
				continue
			}
			seenQueries[qNorm] = true
			executed = append(executed, q)

			noRerank := false
			res, err := s.SearchWithOptions(ctx, HybridSearchRequest{
				Query:        q,
				TopK:         topK * 2,
				Mode:         aidao.SearchModeHybrid,
				SkipVector:   req.SkipVector,
				CollectionID: req.CollectionID,
				Tags:         req.Tags,
				UseReranker:  &noRerank,
			})
			if err != nil {
				hopDegraded = true
				degraded = true
				continue
			}
			if res.Degraded {
				hopDegraded = true
				degraded = true
				effectiveMode = res.EffectiveMode
			}
			hopHits += len(res.Matches)
			// Weight original query slightly higher than expanded sub-queries.
			weight := 1.0
			if hopNum == 1 && q == query {
				weight = 1.25
			} else if hopNum > 1 {
				weight = 0.85
			}
			for rank, m := range res.Matches {
				k := agenticAggKey{docID: m.DocumentID, chunkIndex: m.ChunkIndex}
				b, exists := buckets[k]
				if !exists {
					mCopy := m
					b = &agenticAggBucket{match: mCopy, maxRaw: m.Score}
					buckets[k] = b
				} else if m.Score > b.maxRaw {
					b.maxRaw = m.Score
					if b.match.Snippet == "" && m.Snippet != "" {
						b.match.Snippet = m.Snippet
					}
					if len(m.MatchedTerms) > len(b.match.MatchedTerms) {
						b.match.MatchedTerms = m.MatchedTerms
					}
				}
				b.rrfScore += weight / (60.0 + float64(rank+1))
			}
		}
		if len(executed) > 0 {
			hops = append(hops, AgenticSearchHop{
				Hop:      hopNum,
				Queries:  executed,
				HitCount: hopHits,
				Degraded: hopDegraded,
			})
		}
		return hopHits
	}

	runHop(1, hop1Queries)

	// Multi-hop expansion: derive bridge follow-up queries from top evidence when
	// maxHops >= 2 and we found initial context (or want deeper coverage).
	for hop := 2; hop <= maxHops; hop++ {
		if len(buckets) == 0 {
			break
		}
		currentTop := rankAggregatedMatches(buckets, topK)
		followUps := s.deriveFollowUpQueries(ctx, query, currentTop, seenQueries)
		if len(followUps) == 0 {
			break
		}
		if hits := runHop(hop, followUps); hits == 0 {
			break
		}
	}

	merged := rankAggregatedMatches(buckets, topK*2)

	// Optional Reranker over the final cross-hop candidate set.
	wantRerank := true
	if req.UseReranker != nil {
		wantRerank = *req.UseReranker
	} else if req.CollectionID != nil && s.collections != nil {
		if col, colErr := s.collections.GetContext(ctx, *req.CollectionID); colErr == nil && col != nil {
			wantRerank = col.RerankEnabled
		}
	}
	reranked := false
	rerankModel := ""
	if wantRerank && len(merged) > 1 {
		var rerankCfg *RerankConfig
		if s.router != nil {
			rerankCfg = s.router.ResolveRerankConfig(ctx)
		} else {
			rerankCfg = (&ModelRouter{}).ResolveRerankConfig(ctx)
		}
		if rerankCfg != nil {
			if rr, rErr := RerankMatches(ctx, *rerankCfg, query, merged, topK); rErr == nil && len(rr) > 0 {
				merged = rr
				reranked = true
				rerankModel = rerankCfg.Model
			}
		}
	}

	if req.MinScore > 0 {
		merged = filterMatchesByMinScore(merged, req.MinScore)
	}
	if len(merged) > topK {
		merged = merged[:topK]
	}

	return &AgenticSearchResponse{
		OriginalQuery:    query,
		RewrittenQueries: rewritten,
		Hops:             hops,
		Matches:          nonNilMatches(merged),
		Citations:        BuildCitations(merged),
		EffectiveMode:    effectiveMode,
		Reranked:         reranked,
		RerankModel:      rerankModel,
		Degraded:         degraded,
	}, nil
}

type agenticAggKey struct {
	docID      uint
	chunkIndex int
}

type agenticAggBucket struct {
	match    aidao.ChunkMatch
	rrfScore float64
	maxRaw   float64
}

func rankAggregatedMatches(buckets map[agenticAggKey]*agenticAggBucket, limit int) []aidao.ChunkMatch {
	if len(buckets) == 0 {
		return []aidao.ChunkMatch{}
	}
	type item struct {
		match    aidao.ChunkMatch
		rrfScore float64
		maxRaw   float64
	}
	list := make([]item, 0, len(buckets))
	maxRRF := 0.0
	for _, b := range buckets {
		if b.rrfScore > maxRRF {
			maxRRF = b.rrfScore
		}
		list = append(list, item{match: b.match, rrfScore: b.rrfScore, maxRaw: b.maxRaw})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].rrfScore != list[j].rrfScore {
			return list[i].rrfScore > list[j].rrfScore
		}
		if list[i].maxRaw != list[j].maxRaw {
			return list[i].maxRaw > list[j].maxRaw
		}
		if list[i].match.DocumentID != list[j].match.DocumentID {
			return list[i].match.DocumentID < list[j].match.DocumentID
		}
		return list[i].match.ChunkIndex < list[j].match.ChunkIndex
	})
	if len(list) > limit {
		list = list[:limit]
	}
	out := make([]aidao.ChunkMatch, len(list))
	for i, it := range list {
		norm := it.maxRaw
		if maxRRF > 0 {
			// Blend normalized RRF agreement with raw relevance so MinScore stays intuitive in [0,1].
			rrfNorm := it.rrfScore / maxRRF
			norm = math.Min(1.0, 0.55*it.maxRaw+0.45*rrfNorm)
		}
		it.match.Score = math.Round(norm*10000) / 10000
		out[i] = it.match
	}
	return out
}

func (s *KnowledgeService) resolveChatProviderForRAG(ctx context.Context) aiclient.Provider {
	if s == nil {
		return nil
	}
	if s.router != nil && s.router.HasConfiguredModel(ctx, localmodel.AIOperationChat) {
		if p, _, err := s.router.ResolveProvider(ctx, 0, "", localmodel.AIOperationChat); err == nil && p != nil {
			return p
		}
	}
	return s.providers.Chat
}

func (s *KnowledgeService) rewriteSearchQueries(ctx context.Context, query string) []string {
	if p := s.resolveChatProviderForRAG(ctx); p != nil {
		rewriteCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		var b strings.Builder
		err := p.Chat(rewriteCtx, []aiclient.ChatMessage{
			{Role: aiclient.RoleSystem, Content: "你是知识库检索查询改写器。将用户问题拆解或改写为 2~3 条精准检索短语，只输出 JSON 字符串数组（如 [\"短语1\", \"短语2\"]），不要其他解释。"},
			{Role: aiclient.RoleUser, Content: query},
		}, func(d aiclient.ChatDelta) error {
			if !d.Done && d.Content != "" {
				b.WriteString(d.Content)
			}
			return nil
		})
		if err == nil {
			if parsed := parseJSONStringArray(b.String()); len(parsed) > 0 {
				return dedupeStringList(parsed, 3)
			}
		}
	}
	return deterministicRewriteQueries(query)
}

func deterministicRewriteQueries(query string) []string {
	terms := aidao.ExtractSearchTerms(query)
	if len(terms) <= 1 {
		return nil
	}
	// Group salient terms into focused sub-queries (preserving key compounds).
	var out []string
	if len(terms) >= 2 {
		out = append(out, strings.Join(terms[:min(3, len(terms))], " "))
	}
	if len(terms) >= 4 {
		out = append(out, strings.Join(terms[len(terms)-min(3, len(terms)):], " "))
	}
	return dedupeStringList(out, 2)
}

func (s *KnowledgeService) deriveFollowUpQueries(
	ctx context.Context,
	originalQuery string,
	topMatches []aidao.ChunkMatch,
	seen map[string]bool,
) []string {
	if len(topMatches) == 0 {
		return nil
	}
	var evidence strings.Builder
	for i := 0; i < len(topMatches) && i < 3; i++ {
		fmt.Fprintf(&evidence, "[%d] %s: %s\n", i+1, topMatches[i].Title, truncateRunesSimple(topMatches[i].Content, 240))
	}
	if p := s.resolveChatProviderForRAG(ctx); p != nil {
		hopCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		var b strings.Builder
		err := p.Chat(hopCtx, []aiclient.ChatMessage{
			{Role: aiclient.RoleSystem, Content: "你是多跳检索规划器。根据原始问题与首轮召回摘要，如果仍缺少关键前置定义、规则或关联实体，请输出 1~2 条补充检索词（JSON 字符串数组）；如果信息已充分，输出 []。"},
			{Role: aiclient.RoleUser, Content: fmt.Sprintf("原始问题：%s\n首轮召回：\n%s", originalQuery, evidence.String())},
		}, func(d aiclient.ChatDelta) error {
			if !d.Done && d.Content != "" {
				b.WriteString(d.Content)
			}
			return nil
		})
		if err == nil {
			if parsed := parseJSONStringArray(b.String()); len(parsed) > 0 {
				return filterUnseenStrings(parsed, seen, 2)
			}
			return nil
		}
	}

	// Deterministic multi-hop bridge: combine top matched document title with
	// unexpanded salient tokens from its content when recall is still sparse.
	if len(topMatches) >= 3 {
		return nil
	}
	topTerms := SegmentTokens(topMatches[0].Title+" "+truncateRunesSimple(topMatches[0].Content, 160), 6)
	origTerms := make(map[string]bool)
	for _, t := range aidao.ExtractSearchTerms(originalQuery) {
		origTerms[t] = true
	}
	var bridge []string
	for _, t := range topTerms {
		if !origTerms[t] && len([]rune(t)) >= 2 {
			bridge = append(bridge, t)
			if len(bridge) >= 2 {
				break
			}
		}
	}
	if len(bridge) == 0 {
		return nil
	}
	cand := strings.TrimSpace(topMatches[0].Title + " " + strings.Join(bridge, " "))
	return filterUnseenStrings([]string{cand}, seen, 1)
}

func parseJSONStringArray(raw string) []string {
	s := strings.TrimSpace(raw)
	if idx := strings.IndexByte(s, '['); idx >= 0 {
		if end := strings.LastIndexByte(s, ']'); end > idx {
			s = s[idx : end+1]
		}
	}
	var arr []string
	if err := json.Unmarshal([]byte(s), &arr); err != nil {
		return nil
	}
	return arr
}

func dedupeStringList(in []string, max int) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		t := strings.TrimSpace(s)
		if t == "" {
			continue
		}
		key := strings.ToLower(t)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, t)
		if max > 0 && len(out) >= max {
			break
		}
	}
	return out
}

func filterUnseenStrings(in []string, seen map[string]bool, max int) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		t := strings.TrimSpace(s)
		if t == "" || seen[strings.ToLower(t)] {
			continue
		}
		out = append(out, t)
		if max > 0 && len(out) >= max {
			break
		}
	}
	return out
}
