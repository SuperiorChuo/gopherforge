package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	aidao "github.com/go-admin-kit/services/ai/internal/dao/ai"
)

// RAGEvalCase specifies one golden question/ground-truth pair for measuring
// knowledge-base Recall@K, Precision@K, MRR, NDCG@K, and Faithfulness.
type RAGEvalCase struct {
	Query            string   `json:"query"`
	ExpectedDocIDs   []uint   `json:"expected_doc_ids,omitempty"`
	ExpectedKeywords []string `json:"expected_keywords,omitempty"`
	ReferenceAnswer  string   `json:"reference_answer,omitempty"`
	GeneratedAnswer  string   `json:"generated_answer,omitempty"`
}

// RAGEvalRequest parameterizes a batch RAG quality evaluation run.
type RAGEvalRequest struct {
	Cases                []RAGEvalCase `json:"cases" binding:"required"`
	TopK                 int           `json:"top_k"`
	Mode                 string        `json:"mode"`
	CollectionID         *uint         `json:"collection_id"`
	Tags                 []string      `json:"tags"`
	MinScore             float64       `json:"min_score"`
	UseReranker          *bool         `json:"use_reranker"`
	UseAgentic           bool          `json:"use_agentic"`
	EvaluateFaithfulness bool          `json:"evaluate_faithfulness"`
	SkipVector           bool          `json:"skip_vector"`
}

// RAGEvalCaseResult reports per-query retrieval & faithfulness metrics.
type RAGEvalCaseResult struct {
	Query             string  `json:"query"`
	RetrievedDocIDs   []uint  `json:"retrieved_doc_ids"`
	HitCount          int     `json:"hit_count"`
	RecallAtK         float64 `json:"recall_at_k"`
	PrecisionAtK      float64 `json:"precision_at_k"`
	MRR               float64 `json:"mrr"`
	NDCGAtK           float64 `json:"ndcg_at_k"`
	Faithfulness      float64 `json:"faithfulness,omitempty"`
	FaithfulnessMode  string  `json:"faithfulness_mode,omitempty"`
	FaithfulnessNotes string  `json:"faithfulness_notes,omitempty"`
	Passed            bool    `json:"passed"`
}

// RAGEvalReport summarizes aggregate RAG retrieval and grounding quality.
type RAGEvalReport struct {
	TopK            int                 `json:"top_k"`
	TotalCases      int                 `json:"total_cases"`
	PassedCases     int                 `json:"passed_cases"`
	AvgRecallAtK    float64             `json:"avg_recall_at_k"`
	AvgPrecisionAtK float64             `json:"avg_precision_at_k"`
	AvgMRR          float64             `json:"avg_mrr"`
	AvgNDCGAtK      float64             `json:"avg_ndcg_at_k"`
	AvgFaithfulness float64             `json:"avg_faithfulness,omitempty"`
	DurationMs      int64               `json:"duration_ms"`
	Results         []RAGEvalCaseResult `json:"results"`
}

// EvaluateRAG benchmarks retrieval quality (Recall@K, Precision@K, MRR, NDCG@K)
// and answer Faithfulness over a batch of evaluation cases.
func (s *KnowledgeService) EvaluateRAG(ctx context.Context, req RAGEvalRequest) (*RAGEvalReport, error) {
	if s == nil || s.documents == nil {
		return nil, fmt.Errorf("knowledge base repository is not configured")
	}
	if len(req.Cases) == 0 || len(req.Cases) > 50 {
		return nil, fmt.Errorf("cases must contain 1..50 evaluation items")
	}
	started := time.Now()
	topK := aidao.ClampTopK(req.TopK)

	results := make([]RAGEvalCaseResult, 0, len(req.Cases))
	var sumRecall, sumPrec, sumMRR, sumNDCG, sumFaith float64
	faithCount := 0
	passed := 0

	for _, tc := range req.Cases {
		q := strings.TrimSpace(tc.Query)
		if q == "" {
			continue
		}
		var matches []aidao.ChunkMatch
		if req.UseAgentic {
			ar, err := s.AgenticSearch(ctx, AgenticSearchRequest{
				Query:        q,
				TopK:         topK,
				CollectionID: req.CollectionID,
				Tags:         req.Tags,
				MinScore:     req.MinScore,
				UseReranker:  req.UseReranker,
				SkipVector:   req.SkipVector,
			})
			if err != nil {
				return nil, err
			}
			matches = ar.Matches
		} else {
			sr, err := s.SearchWithOptions(ctx, HybridSearchRequest{
				Query:        q,
				TopK:         topK,
				Mode:         req.Mode,
				SkipVector:   req.SkipVector,
				CollectionID: req.CollectionID,
				Tags:         req.Tags,
				MinScore:     req.MinScore,
				UseReranker:  req.UseReranker,
			})
			if err != nil {
				return nil, err
			}
			matches = sr.Matches
		}

		res := scoreRAGEvalCase(tc, matches, topK)
		evaluatedFaith := false
		if req.EvaluateFaithfulness {
			answer := strings.TrimSpace(tc.GeneratedAnswer)
			if answer == "" {
				answer = strings.TrimSpace(tc.ReferenceAnswer)
			}
			if answer != "" {
				score, mode, notes := s.scoreFaithfulness(ctx, q, answer, matches)
				res.Faithfulness = score
				res.FaithfulnessMode = mode
				res.FaithfulnessNotes = notes
				sumFaith += score
				faithCount++
				evaluatedFaith = true
			}
		}

		res.Passed = res.RecallAtK >= 0.5 && (!evaluatedFaith || res.Faithfulness >= 0.6)
		if res.Passed {
			passed++
		}
		sumRecall += res.RecallAtK
		sumPrec += res.PrecisionAtK
		sumMRR += res.MRR
		sumNDCG += res.NDCGAtK
		results = append(results, res)
	}

	n := float64(len(results))
	report := &RAGEvalReport{
		TopK:        topK,
		TotalCases:  len(results),
		PassedCases: passed,
		DurationMs:  time.Since(started).Milliseconds(),
		Results:     results,
	}
	if n > 0 {
		report.AvgRecallAtK = roundEvalMetric(sumRecall / n)
		report.AvgPrecisionAtK = roundEvalMetric(sumPrec / n)
		report.AvgMRR = roundEvalMetric(sumMRR / n)
		report.AvgNDCGAtK = roundEvalMetric(sumNDCG / n)
	}
	if faithCount > 0 {
		report.AvgFaithfulness = roundEvalMetric(sumFaith / float64(faithCount))
	}
	return report, nil
}

func scoreRAGEvalCase(tc RAGEvalCase, matches []aidao.ChunkMatch, topK int) RAGEvalCaseResult {
	if len(matches) > topK {
		matches = matches[:topK]
	}
	retrievedDocIDs := make([]uint, 0, len(matches))
	seenDoc := make(map[uint]bool, len(matches))
	for _, m := range matches {
		if !seenDoc[m.DocumentID] {
			seenDoc[m.DocumentID] = true
			retrievedDocIDs = append(retrievedDocIDs, m.DocumentID)
		}
	}

	res := RAGEvalCaseResult{
		Query:           tc.Query,
		RetrievedDocIDs: retrievedDocIDs,
		HitCount:        len(matches),
	}

	expectedDocs := make(map[uint]bool, len(tc.ExpectedDocIDs))
	for _, id := range tc.ExpectedDocIDs {
		if id > 0 {
			expectedDocs[id] = true
		}
	}
	var expectedKWs []string
	for _, kw := range tc.ExpectedKeywords {
		if t := strings.ToLower(strings.TrimSpace(kw)); t != "" {
			expectedKWs = append(expectedKWs, t)
		}
	}

	if len(expectedDocs) == 0 && len(expectedKWs) == 0 {
		if len(matches) > 0 {
			res.RecallAtK = 1
			res.PrecisionAtK = 1
			res.MRR = 1
			res.NDCGAtK = 1
		}
		return res
	}

	// Determine binary relevance of each retrieved rank position.
	relAtPos := make([]float64, len(matches))
	hitDocs := make(map[uint]bool)
	hitKWs := make(map[string]bool)
	relevantChunks := 0
	firstRelRank := 0

	for i, m := range matches {
		isRel := false
		if len(expectedDocs) > 0 && expectedDocs[m.DocumentID] {
			isRel = true
			hitDocs[m.DocumentID] = true
		}
		if len(expectedKWs) > 0 {
			hay := strings.ToLower(m.Title + "\n" + m.Content)
			for _, kw := range expectedKWs {
				if strings.Contains(hay, kw) {
					hitKWs[kw] = true
					isRel = true
				}
			}
		}
		if isRel {
			relAtPos[i] = 1.0
			relevantChunks++
			if firstRelRank == 0 {
				firstRelRank = i + 1
			}
		}
	}

	if len(expectedDocs) > 0 {
		res.RecallAtK = roundEvalMetric(float64(len(hitDocs)) / float64(len(expectedDocs)))
	} else {
		res.RecallAtK = roundEvalMetric(float64(len(hitKWs)) / float64(len(expectedKWs)))
	}
	if len(matches) > 0 {
		res.PrecisionAtK = roundEvalMetric(float64(relevantChunks) / float64(len(matches)))
	}
	if firstRelRank > 0 {
		res.MRR = roundEvalMetric(1.0 / float64(firstRelRank))
	}

	// Compute binary NDCG@K.
	var dcg float64
	for i, rel := range relAtPos {
		if rel > 0 {
			dcg += rel / math.Log2(float64(i+2))
		}
	}
	idealRelCount := len(expectedDocs)
	if idealRelCount == 0 {
		idealRelCount = len(expectedKWs)
	}
	if idealRelCount > topK {
		idealRelCount = topK
	}
	var idcg float64
	for i := 0; i < idealRelCount; i++ {
		idcg += 1.0 / math.Log2(float64(i+2))
	}
	if idcg > 0 {
		res.NDCGAtK = roundEvalMetric(math.Min(1.0, dcg/idcg))
	}
	return res
}

func (s *KnowledgeService) scoreFaithfulness(
	ctx context.Context,
	query, answer string,
	matches []aidao.ChunkMatch,
) (float64, string, string) {
	if len(matches) == 0 {
		return 0, "extractive", "no retrieved context chunks"
	}
	contextBlock := FormatUntrustedKnowledgeContext(matches)

	if p := s.resolveChatProviderForRAG(ctx); p != nil {
		evalCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		var b strings.Builder
		err := p.Chat(evalCtx, []aiclient.ChatMessage{
			{Role: aiclient.RoleSystem, Content: "你是 RAG 忠实度评审专家。严格判断待评回答中的事实陈述是否能被检索上下文支持，是否存在幻觉。仅输出 JSON：{\"score\":0.0~1.0,\"reason\":\"简短说明\"}。"},
			{Role: aiclient.RoleUser, Content: fmt.Sprintf("问题：%s\n\n检索上下文：\n%s\n\n待评回答：\n%s", query, contextBlock, answer)},
		}, func(d aiclient.ChatDelta) error {
			if !d.Done && d.Content != "" {
				b.WriteString(d.Content)
			}
			return nil
		})
		if err == nil {
			raw := strings.TrimSpace(b.String())
			if i := strings.IndexByte(raw, '{'); i >= 0 {
				if j := strings.LastIndexByte(raw, '}'); j > i {
					raw = raw[i : j+1]
				}
			}
			var judged struct {
				Score  float64 `json:"score"`
				Reason string  `json:"reason"`
			}
			if json.Unmarshal([]byte(raw), &judged) == nil {
				sc := judged.Score
				if sc < 0 {
					sc = 0
				} else if sc > 1 {
					sc = 1
				}
				return roundEvalMetric(sc), "llm_judge", truncateRunesSimple(judged.Reason, 200)
			}
		}
	}

	// Deterministic lexical-entailment fallback: measures what share of salient
	// terms in the answer are grounded in the retrieved context chunks.
	answerTerms := SegmentTokens(answer, 128)
	if len(answerTerms) == 0 {
		return 0, "lexical_grounding", "empty answer terms"
	}
	var ctxAll strings.Builder
	for _, m := range matches {
		ctxAll.WriteString(m.Title)
		ctxAll.WriteByte(' ')
		ctxAll.WriteString(m.Content)
		ctxAll.WriteByte('\n')
	}
	ctxLower := strings.ToLower(ctxAll.String())
	ctxTermSet := make(map[string]bool)
	for _, t := range SegmentTokens(ctxLower, 1024) {
		ctxTermSet[t] = true
	}
	supported := 0
	uniqueAnswer := make(map[string]bool, len(answerTerms))
	for _, t := range answerTerms {
		if uniqueAnswer[t] {
			continue
		}
		uniqueAnswer[t] = true
		if ctxTermSet[t] || strings.Contains(ctxLower, t) {
			supported++
		}
	}
	if len(uniqueAnswer) == 0 {
		return 0, "lexical_grounding", "no unique terms"
	}
	score := roundEvalMetric(float64(supported) / float64(len(uniqueAnswer)))
	return score, "lexical_grounding", fmt.Sprintf("%d/%d answer tokens grounded in retrieved context", supported, len(uniqueAnswer))
}

func roundEvalMetric(v float64) float64 {
	return math.Round(v*10000) / 10000
}
