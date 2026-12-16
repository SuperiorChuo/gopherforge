package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	aidao "github.com/go-admin-kit/services/ai/internal/dao/ai"
)

func TestRerankMatchesReordersCandidates(t *testing.T) {
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/rerank" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-rerank-key" {
			t.Fatalf("unexpected auth header: %s", r.Header.Get("Authorization"))
		}
		var req rerankAPIRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode req: %v", err)
		}
		if req.Model != "BAAI/bge-reranker-v2-m3" || len(req.Documents) != 3 {
			t.Fatalf("unexpected req payload: %+v", req)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"results": [
				{"index": 2, "relevance_score": 0.9621},
				{"index": 0, "relevance_score": 0.4105}
			]
		}`))
	}))
	defer srv.Close()

	input := []aidao.ChunkMatch{
		{DocumentID: 1, Title: "A", Content: "first chunk", Score: 0.8},
		{DocumentID: 2, Title: "B", Content: "second chunk", Score: 0.7},
		{DocumentID: 3, Title: "C", Content: "exact answer chunk", Score: 0.6},
	}

	reranked, err := RerankMatches(context.Background(), RerankConfig{
		BaseURL: srv.URL,
		APIKey:  "test-rerank-key",
		Model:   "BAAI/bge-reranker-v2-m3",
	}, "exact answer", input, 2)
	if err != nil {
		t.Fatalf("RerankMatches() error = %v", err)
	}
	if len(reranked) != 2 {
		t.Fatalf("len(reranked) = %d, want 2", len(reranked))
	}
	if reranked[0].DocumentID != 3 || reranked[0].Score != 0.9621 {
		t.Fatalf("top reranked hit = %+v, want DocumentID=3 score=0.9621", reranked[0])
	}
	if reranked[1].DocumentID != 1 {
		t.Fatalf("second reranked hit = %+v, want DocumentID=1", reranked[1])
	}
}

func TestRerankMatchesReturnsErrorOnUpstreamFailure(t *testing.T) {
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusTooManyRequests)
	}))
	defer srv.Close()

	input := []aidao.ChunkMatch{
		{DocumentID: 1, Content: "a"},
		{DocumentID: 2, Content: "b"},
	}
	if _, err := RerankMatches(context.Background(), RerankConfig{BaseURL: srv.URL + "/v1/rerank"}, "q", input, 2); err == nil {
		t.Fatalf("expected error on HTTP 429")
	}
}
