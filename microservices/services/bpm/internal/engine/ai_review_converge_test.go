package engine

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-admin-kit/services/bpm/internal/flow"
	"github.com/go-admin-kit/services/bpm/internal/model"
)

func TestBPMInvokeAIReviewUsesInternalBotCompleteAndFallbacks(t *testing.T) {
	t.Run("routes through ai-service /api/v1/ai/internal/bot/complete", func(t *testing.T) {
		var sawPath, sawToken, sawTenantHeader string
		var payload map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sawPath = r.URL.Path
			sawToken = r.Header.Get("X-Internal-Token")
			sawTenantHeader = r.Header.Get("X-Auth-Tenant-ID")
			_ = json.NewDecoder(r.Body).Decode(&payload)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"data":{"content":"初审通过，无明显风险","model":"claude-sonnet-4-5"}}`))
		}))
		defer srv.Close()

		eng := &Engine{}
		eng.SetAI(srv.URL, "stub-internal-tok", "")
		out, err := eng.invokeAIReview(pendingAutoWork{
			TenantID:     42,
			Title:        "差旅报销",
			FormSnapshot: model.JSONB(`{"amount":800}`),
			Node: &flow.Node{
				ID:       "n_ai",
				Type:     flow.TypeAIReview,
				AIReview: &flow.AIReviewConfig{Prompt: "审核报销合规性"},
			},
		})
		if err != nil {
			t.Fatalf("invokeAIReview error: %v", err)
		}
		if sawPath != "/api/v1/ai/internal/bot/complete" {
			t.Fatalf("path = %q, want /api/v1/ai/internal/bot/complete", sawPath)
		}
		if sawToken != "stub-internal-tok" || sawTenantHeader != "42" {
			t.Fatalf("headers mismatch: token=%q tenant=%q", sawToken, sawTenantHeader)
		}
		if payload["tenant_id"] != float64(42) || payload["stream"] != false {
			t.Fatalf("payload mismatch: %+v", payload)
		}
		if out.Model != "claude-sonnet-4-5" || out.Summary != "初审通过，无明显风险" {
			t.Fatalf("outcome = %+v", out)
		}
	})

	t.Run("falls back to /v1/chat/completions on 404 from external OpenAI gateway", func(t *testing.T) {
		var paths []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.URL.Path)
			if r.URL.Path == "/api/v1/ai/internal/bot/complete" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"外部网关初审通过"}}]}`))
		}))
		defer srv.Close()

		eng := &Engine{}
		eng.SetAI(srv.URL, "stub-ext-key", "gpt-4o-mini")
		out, err := eng.invokeAIReview(pendingAutoWork{
			TenantID:     1,
			Title:        "外部审查",
			FormSnapshot: model.JSONB(`{}`),
			Node: &flow.Node{
				ID:       "n_ai",
				Type:     flow.TypeAIReview,
				AIReview: &flow.AIReviewConfig{Prompt: "审核"},
			},
		})
		if err != nil {
			t.Fatalf("fallback invokeAIReview error: %v", err)
		}
		if len(paths) != 2 || paths[0] != "/api/v1/ai/internal/bot/complete" || paths[1] != "/v1/chat/completions" {
			t.Fatalf("paths = %v", paths)
		}
		if out.Summary != "外部网关初审通过" {
			t.Fatalf("outcome = %+v", out)
		}
	})
}
