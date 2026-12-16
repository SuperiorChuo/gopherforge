package api

import (
	"context"
	"encoding/json"
	"github.com/go-admin-kit/services/im/internal/kbclient"
	"github.com/go-admin-kit/services/im/internal/model"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestBotSearchUsesOwnerAndRecordsOnlyConfirmedMiss(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		vectorStatus, keywordStatus int
		keywordBody                 string
		mode                        string
		misses, failures            int64
	}{
		{"keyword fallback", 200, 200, `[{"document_id":5,"title":"policy","content":"document","score":0.01}]`, "rag", 0, 0},
		{"confirmed empty", 200, 200, `[]`, "miss", 1, 0},
		{"provider recovered by keyword", 503, 200, `[{"document_id":5,"title":"policy","content":"document","score":0.01}]`, "rag", 0, 0},
		{"owner unavailable", 503, 503, `[]`, "error", 0, 1},
		{"incomplete search", 503, 200, `[]`, "error", 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, s := newTestRouterWithServer(t)
			var mu sync.Mutex
			var modes []string
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v1/ai/internal/kb/search" {
					w.WriteHeader(503)
					return
				}
				var req struct {
					Tenant     uint64 `json:"tenant_id"`
					Collection uint64 `json:"collection_id"`
					Mode       string `json:"mode"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Tenant != 7 || req.Collection != 91 || r.Header.Get("X-Auth-Tenant-ID") != "7" || r.Header.Get("X-Internal-Token") != "local-token" {
					t.Errorf("invalid scoped owner query: %+v, %v", req, err)
				}
				mu.Lock()
				modes = append(modes, req.Mode)
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				status, body := tc.keywordStatus, tc.keywordBody
				if req.Mode == "vector" {
					status, body = tc.vectorStatus, `[]`
				}
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"code":200,"data":{"list":` + body + `}}`))
			}))
			defer api.Close()
			s.KBVector = &kbclient.Client{BaseURL: api.URL, Token: "local-token", HTTP: api.Client(), StreamHTTP: api.Client(), MinScore: .28}
			col := uint64(91)
			_, hits, mode, _, _, err := s.botReply(context.Background(), &model.Site{BotKBEnabled: true, KBCollectionID: &col}, &model.Conversation{TenantID: 7}, "how to refund", "", nil)
			if err != nil || mode != tc.mode || (len(hits) > 0) != (mode == "rag") {
				t.Fatalf("mode=%s hits=%+v err=%v", mode, hits, err)
			}
			mu.Lock()
			got := append([]string(nil), modes...)
			mu.Unlock()
			if len(got) != 2 || got[0] != "vector" || got[1] != "keyword" {
				t.Fatalf("owner calls %v", got)
			}
			n, err := s.Store.CountOpenKBMisses(7)
			if err != nil || n != tc.misses {
				t.Fatalf("KB misses=%d %v", n, err)
			}
			stats, err := s.Store.KBStats(7, 1)
			if err != nil || stats.VectorErrors != tc.failures || stats.Misses != tc.misses {
				t.Fatalf("stats=%+v %v", stats, err)
			}
		})
	}
}
