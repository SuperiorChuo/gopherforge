package search

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-admin-kit/services/im/internal/store/im"
)

type stubSearcher struct {
	called bool
	hits   []store.MessageHit
}

func (s *stubSearcher) Name() string { return "stub-pg" }
func (s *stubSearcher) Search(_ context.Context, _ uint64, _ string, _ int) ([]store.MessageHit, error) {
	s.called = true
	return s.hits, nil
}

func TestOpenSearchQueryTenantIsolationAndFallback(t *testing.T) {
	var seenAuth string
	var seenTenant float64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		var q map[string]any
		_ = json.NewDecoder(r.Body).Decode(&q)
		if qb, ok := q["query"].(map[string]any); ok {
			if bl, ok := qb["bool"].(map[string]any); ok {
				if filters, ok := bl["filter"].([]any); ok && len(filters) > 0 {
					if term, ok := filters[0].(map[string]any)["term"].(map[string]any); ok {
						seenTenant, _ = term["tenant_id"].(float64)
					}
				}
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"hits": map[string]any{
				"hits": []map[string]any{
					{
						"_source": IndexDoc{
							ID:                   101,
							TenantID:             2,
							ConversationID:       7,
							ConversationPublicID: "conv-ok",
							ConversationStatus:   "assigned",
							SenderType:           "visitor",
							MsgType:              "text",
							Visibility:           "public",
							Content:              `{"text":"发票退款进度"}`,
							ContentText:          "发票退款进度",
							Seq:                  4,
							CreatedAt:            time.Now().UTC(),
						},
					},
					{
						// Cross-tenant row injected by misconfigured cluster -> client must filter out!
						"_source": IndexDoc{
							ID:                   102,
							TenantID:             999,
							ConversationID:       8,
							ConversationPublicID: "conv-other-tenant",
							MsgType:              "text",
							Content:              `{"text":"leak"}`,
							Seq:                  1,
						},
					},
				},
			},
		})
	}))
	defer ts.Close()

	cli := NewOpenSearchClient(OpenSearchConfig{
		BaseURL: ts.URL,
		Index:   "im-messages",
		APIKey:  "os-secret",
	})
	hits, err := cli.Search(context.Background(), 2, "发票", 10)
	if err != nil {
		t.Fatalf("Search error = %v", err)
	}
	if seenAuth != "Bearer os-secret" || seenTenant != 2 {
		t.Fatalf("unexpected auth=%q tenant=%v", seenAuth, seenTenant)
	}
	if len(hits) != 1 || hits[0].ConversationPublicID != "conv-ok" || hits[0].ID != 101 {
		t.Fatalf("expected 1 tenant-isolated hit, got %+v", hits)
	}

	// Fallback test when OpenSearch returns 503
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer down.Close()
	fb := &stubSearcher{hits: []store.MessageHit{{ConversationPublicID: "from-pg-fallback"}}}
	cliDown := NewOpenSearchClient(OpenSearchConfig{BaseURL: down.URL, Fallback: fb})
	res, err := cliDown.Search(context.Background(), 2, "退款", 10)
	if err != nil {
		t.Fatalf("fallback Search error = %v", err)
	}
	if !fb.called || len(res) != 1 || res[0].ConversationPublicID != "from-pg-fallback" {
		t.Fatalf("expected PG fallback hit, got called=%v res=%+v", fb.called, res)
	}
}
