package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/im/internal/pipeline"
	"github.com/go-admin-kit/services/im/internal/realtime"
	"github.com/go-admin-kit/services/im/internal/search"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	"github.com/gorilla/websocket"
	goredis "github.com/redis/go-redis/v9"
)

func TestM4EndToEndJetStreamWriteHotCacheSyncDomainEventsAndSearch(t *testing.T) {
	r, srv := newTestRouterWithServer(t)

	mr := miniredis.RunT(t)
	rcli := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rcli.Close() })

	memStream := pipeline.NewMemoryStreamBackend()
	pipe := pipeline.NewWritePipeline(pipeline.Config{
		WriteMode:     pipeline.WriteModeJetStream,
		Store:         srv.Store,
		Seq:           pipeline.NewSeqAllocator(rcli, pipeline.NewIDGenerator(3)),
		HotCache:      pipeline.NewHotCache(rcli, 100),
		Stream:        memStream,
		BatchSize:     10,
		FlushInterval: 15 * time.Millisecond,
	})
	srv.Pipeline = pipe

	// Plug mock OpenSearch backend into AgentSearchMessages
	fakeOS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"hits": map[string]any{
				"hits": []map[string]any{
					{
						"_source": search.IndexDoc{
							ID:                   888,
							TenantID:             1,
							ConversationID:       1,
							ConversationPublicID: "os-conv-1",
							ConversationStatus:   "assigned",
							SenderType:           "visitor",
							MsgType:              "text",
							Visibility:           "public",
							Content:              `{"text":"百万级检索命中"}`,
							ContentText:          "百万级检索命中",
							Seq:                  1,
							CreatedAt:            time.Now().UTC(),
						},
					},
				},
			},
		})
	}))
	t.Cleanup(fakeOS.Close)
	srv.Searcher = search.NewOpenSearchClient(search.OpenSearchConfig{
		BaseURL:  fakeOS.URL,
		Index:    "im-messages",
		Fallback: &search.PGSearcher{Store: srv.Store},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stopPersister, err := pipe.StartPersister(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer stopPersister()

	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)

	guestTok := guestSession(t, r, "m4-e2e-guest")
	convPID := createConversation(t, r, guestTok)
	conv, err := srv.Store.GetConversationByPublicID(convPID)
	if err != nil {
		t.Fatal(err)
	}

	// Connect visitor on WS v2, send 3 messages via JetStream write path
	visURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/im/ws?v=2&token=" + guestTok
	visConn, _, err := websocket.DefaultDialer.Dial(visURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = visConn.Close() })
	_ = readV2Frame(t, visConn) // auth_ok

	var ackedSeqs []int64
	for i := 1; i <= 3; i++ {
		send(t, visConn, gin.H{
			"v": 2, "type": "message.send", "request_id": "m4-r", "conv": convPID,
			"data": gin.H{
				"conversation_public_id": convPID,
				"client_msg_id":          "m4-cm-" + string(rune('0'+i)),
				"content":                gin.H{"text": "jetstream msg"},
			},
		})
		ack := readUntilV2(t, visConn, realtime.TypeMessageAck)
		ackedSeqs = append(ackedSeqs, ack.Seq)
	}
	if len(ackedSeqs) != 3 || ackedSeqs[1] != ackedSeqs[0]+1 || ackedSeqs[2] != ackedSeqs[1]+1 {
		t.Fatalf("non-contiguous JetStream seqs: %v", ackedSeqs)
	}

	// Immediate WS sync(after_seq=ackedSeqs[0]-1) must return all 3 messages immediately (via Redis HotCache)
	send(t, visConn, gin.H{
		"v": 2, "type": "sync", "request_id": "sync-1", "conv": convPID,
		"data": gin.H{"conversation_public_id": convPID, "after_seq": ackedSeqs[0] - 1, "limit": 10},
	})
	syncFrame := readUntilV2(t, visConn, realtime.TypeSyncResult)
	if !strings.Contains(string(syncFrame.Data), "jetstream msg") {
		t.Fatalf("sync result missing JetStream messages: %s", syncFrame.Data)
	}

	// Wait for batch persister to flush all 3 messages into SQLite im_messages!
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		dbMsgs, _, _ := srv.Store.ListMessagesAfterPage(conv.ID, ackedSeqs[0]-1, 10, true)
		if len(dbMsgs) == 3 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	dbMsgs, _, err := srv.Store.ListMessagesAfterPage(conv.ID, ackedSeqs[0]-1, 10, true)
	if err != nil || len(dbMsgs) != 3 {
		t.Fatalf("expected 3 batch-persisted messages in DB, got len=%d err=%v", len(dbMsgs), err)
	}

	// Close & Rate conversation -> verify domain analytics events published to IM_EVENTS!
	agentHeaders := map[string]string{
		gatewayauth.HeaderUserID:      "10",
		gatewayauth.HeaderUsername:    "agent10",
		gatewayauth.HeaderTenantID:    "1",
		gatewayauth.HeaderPermissions: "im:agent:access",
	}
	wClose, _ := do(t, r, http.MethodPost, "/api/v1/im/agent/conversations/"+convPID+"/close", map[string]any{"reason": "agent"}, agentHeaders)
	if wClose.Code != http.StatusOK {
		t.Fatalf("close status=%d body=%s", wClose.Code, wClose.Body.String())
	}
	wRate, _ := do(t, r, http.MethodPost, "/api/v1/im/conversations/"+convPID+"/rating", map[string]any{"score": 5, "comment": "great"}, map[string]string{
		"Authorization": "Bearer " + guestTok,
	})
	if wRate.Code != http.StatusOK {
		t.Fatalf("rate status=%d body=%s", wRate.Code, wRate.Body.String())
	}

	seenEvents := make(map[string]int)
	for _, ev := range memStream.Events() {
		seenEvents[ev.Subject]++
	}
	if seenEvents["im.evt.message.created"] < 3 || seenEvents["im.evt.conversation.closed"] != 1 || seenEvents["im.evt.conversation.rated"] != 1 {
		t.Fatalf("unexpected IM_EVENTS subjects: %+v", seenEvents)
	}

	// Verify AgentSearchMessages routes through pluggable OpenSearch backend
	wSearch, envSearch := do(t, r, http.MethodGet, "/api/v1/im/agent/messages/search?keyword=百万级", nil, agentHeaders)
	if wSearch.Code != http.StatusOK || !strings.Contains(string(envSearch.Data), "os-conv-1") {
		t.Fatalf("expected OpenSearch search hit, got code=%d body=%s", wSearch.Code, wSearch.Body.String())
	}
}
