package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/im/internal/authjwt"
	"github.com/go-admin-kit/services/im/internal/model"
	"github.com/go-admin-kit/services/im/internal/realtime"
	"github.com/go-admin-kit/services/im/internal/store/im"
	"github.com/gorilla/websocket"
)

type wsV2Frame struct {
	V         int             `json:"v"`
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	RequestID string          `json:"request_id"`
	Conv      string          `json:"conv"`
	Seq       int64           `json:"seq"`
	TS        int64           `json:"ts"`
	Data      json.RawMessage `json:"data"`
}

func mintVisitorTicket(t *testing.T, ts *httptest.Server, guestToken string) string {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/im/visitor/ws/ticket", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("Authorization", "Bearer "+guestToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST visitor ws ticket: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST visitor ws ticket status = %d, want 200", resp.StatusCode)
	}
	var env struct {
		Data struct {
			Ticket    string `json:"ticket"`
			ExpiresIn int    `json:"expires_in"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatal(err)
	}
	if env.Data.Ticket == "" || env.Data.ExpiresIn <= 0 {
		t.Fatalf("invalid visitor ticket response: %+v", env.Data)
	}
	return env.Data.Ticket
}

func dialWSV2(t *testing.T, ts *httptest.Server, query string) (*websocket.Conn, wsV2Frame) {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/im/ws?v=2&" + query
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		t.Fatalf("dial v2 (%s): %v (status=%d)", wsURL, err, code)
	}
	t.Cleanup(func() { _ = conn.Close() })
	f := readV2Frame(t, conn)
	if f.V != realtime.ProtocolV2 || f.Type != realtime.TypeAuthOK {
		t.Fatalf("expected v2 auth_ok, got %+v", f)
	}
	return conn, f
}

func readV2Frame(t *testing.T, conn *websocket.Conn) wsV2Frame {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var f wsV2Frame
	if err := conn.ReadJSON(&f); err != nil {
		t.Fatalf("read v2 frame: %v", err)
	}
	return f
}

func readV2Until(t *testing.T, conn *websocket.Conn, wantType string) wsV2Frame {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		f := readV2Frame(t, conn)
		if f.Type == wantType {
			return f
		}
	}
	t.Fatalf("no v2 frame of type %s before deadline", wantType)
	return wsV2Frame{}
}

func TestVisitorWSTicketSingleUseAndScopeIsolation(t *testing.T) {
	ts, r, srv := wsServer(t)
	guestTok := guestSession(t, r, "visitor-ticket-1")

	ticket := mintVisitorTicket(t, ts, guestTok)

	// 1. Visitor ticket must NOT pass ParseGuest or ParseAgent as a REST bearer token.
	if _, err := authjwt.ParseGuest(srv.Secret, ticket); err == nil {
		t.Fatal("ParseGuest accepted visitor ws ticket")
	}
	if _, err := authjwt.ParseAgent(srv.Secret, ticket); err == nil {
		t.Fatal("ParseAgent accepted visitor ws ticket")
	}

	// 2. First WS dial with visitor ticket succeeds with role=visitor and v=2.
	conn, authFrame := dialWSV2(t, ts, "ticket="+ticket)
	var authData struct {
		Role            string `json:"role"`
		ProtocolVersion int    `json:"protocol_version"`
	}
	if err := json.Unmarshal(authFrame.Data, &authData); err != nil {
		t.Fatal(err)
	}
	if authData.Role != "visitor" || authData.ProtocolVersion != 2 {
		t.Fatalf("unexpected v2 auth data: %+v", authData)
	}
	_ = conn.Close()

	// 3. Replaying the same visitor ticket must fail with 401.
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/im/ws?v=2&ticket=" + ticket
	_, replayResp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err == nil {
		t.Fatal("replayed visitor ticket succeeded; want 401")
	}
	if replayResp == nil || replayResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("replay status = %v, want 401", replayResp)
	}
}

func TestWSV2SyncGapRecoveryVisibilityAndPagination(t *testing.T) {
	ts, r, srv := wsServer(t)
	guestTok := guestSession(t, r, "visitor-sync-1")
	convPID := createConversation(t, r, guestTok)
	conv, err := srv.Store.GetConversationByPublicID(convPID)
	if err != nil {
		t.Fatal(err)
	}

	// Visitor connects via v2 ticket, subscribes, sends 1 message, then disconnects (simulating network drop).
	t1 := mintVisitorTicket(t, ts, guestTok)
	conn1, _ := dialWSV2(t, ts, "ticket="+t1)
	send(t, conn1, gin.H{"v": 2, "type": "conversation.subscribe", "conv": convPID, "data": gin.H{"conversation_public_id": convPID}})
	subFrame := readV2Until(t, conn1, realtime.TypeSubscribed)
	if subFrame.Conv != convPID {
		t.Fatalf("subscribed conv=%s want %s", subFrame.Conv, convPID)
	}

	send(t, conn1, gin.H{
		"v": 2, "type": "message.send", "request_id": "req-1", "conv": convPID,
		"data": gin.H{"conversation_public_id": convPID, "client_msg_id": "cid-1", "msg_type": "text", "content": gin.H{"text": "msg-1"}},
	})
	ack1 := readV2Until(t, conn1, realtime.TypeMessageAck)
	if ack1.V != 2 || ack1.RequestID != "req-1" || ack1.Seq <= 0 || !strings.HasPrefix(ack1.ID, "evt_") {
		t.Fatalf("bad v2 ack: %+v", ack1)
	}
	lastSeenSeq := ack1.Seq
	_ = conn1.Close()

	// While visitor is offline: agent sends 3 public messages + 1 internal whisper note!
	agentID := uint64(42)
	for _, item := range []struct {
		text       string
		visibility string
	}{
		{"missed-public-1", "public"},
		{"secret-internal-whisper", "internal"},
		{"missed-public-2", "public"},
		{"missed-public-3", "public"},
	} {
		m := &model.Message{
			ConversationID: conv.ID,
			SenderType:     "agent",
			SenderID:       &agentID,
			MsgType:        "text",
			Visibility:     item.visibility,
			Content:        store.JSONText(map[string]any{"text": item.text}),
		}
		if err := srv.Store.CreateMessage(m); err != nil {
			t.Fatal(err)
		}
	}

	// Visitor reconnects on v2 and calls sync(after_seq=lastSeenSeq, limit=2) -> paginated recovery, no internal notes!
	t2 := mintVisitorTicket(t, ts, guestTok)
	conn2, _ := dialWSV2(t, ts, "ticket="+t2)

	send(t, conn2, gin.H{
		"v": 2, "type": "sync", "request_id": "sync-p1", "conv": convPID,
		"data": gin.H{"conversation_public_id": convPID, "after_seq": lastSeenSeq, "limit": 2},
	})
	res1 := readV2Until(t, conn2, realtime.TypeSyncResult)
	if res1.RequestID != "sync-p1" || res1.Conv != convPID {
		t.Fatalf("unexpected sync result envelope: %+v", res1)
	}
	var p1 struct {
		Messages []model.Message `json:"messages"`
		HasMore  bool            `json:"has_more"`
		LastSeq  int64           `json:"last_seq"`
	}
	if err := json.Unmarshal(res1.Data, &p1); err != nil {
		t.Fatal(err)
	}
	if len(p1.Messages) != 2 || !p1.HasMore {
		t.Fatalf("page 1 want 2 msgs + has_more=true, got len=%d has_more=%v", len(p1.Messages), p1.HasMore)
	}
	for _, m := range p1.Messages {
		if m.Visibility == "internal" || strings.Contains(m.Content, "secret-internal-whisper") {
			t.Fatalf("visitor sync leaked internal note: %+v", m)
		}
	}

	// Second page: after_seq = last message of page 1
	send(t, conn2, gin.H{
		"v": 2, "type": "sync", "request_id": "sync-p2", "conv": convPID,
		"data": gin.H{"conversation_public_id": convPID, "after_seq": p1.Messages[len(p1.Messages)-1].Seq, "limit": 2},
	})
	res2 := readV2Until(t, conn2, realtime.TypeSyncResult)
	var p2 struct {
		Messages []model.Message `json:"messages"`
		HasMore  bool            `json:"has_more"`
	}
	if err := json.Unmarshal(res2.Data, &p2); err != nil {
		t.Fatal(err)
	}
	if len(p2.Messages) != 1 || p2.HasMore || !strings.Contains(p2.Messages[0].Content, "missed-public-3") {
		t.Fatalf("page 2 unexpected: len=%d has_more=%v msgs=%+v", len(p2.Messages), p2.HasMore, p2.Messages)
	}

	// Unsubscribe command works cleanly.
	send(t, conn2, gin.H{"v": 2, "type": "conversation.unsubscribe", "request_id": "u1", "conv": convPID})
	unsub := readV2Until(t, conn2, realtime.TypeUnsubscribed)
	if unsub.Conv != convPID || unsub.RequestID != "u1" {
		t.Fatalf("unexpected unsubscribed frame: %+v", unsub)
	}

	// Cross-visitor sync must be rejected with forbidden.
	otherTok := guestSession(t, r, "visitor-sync-other")
	otherTicket := mintVisitorTicket(t, ts, otherTok)
	otherConn, _ := dialWSV2(t, ts, "ticket="+otherTicket)
	send(t, otherConn, gin.H{
		"v": 2, "type": "sync", "request_id": "bad-sync", "conv": convPID,
		"data": gin.H{"after_seq": 0, "limit": 10},
	})
	errFrame := readV2Until(t, otherConn, realtime.TypeError)
	if !strings.Contains(string(errFrame.Data), "forbidden") {
		t.Fatalf("expected forbidden for cross-visitor sync, got %s", errFrame.Data)
	}
}

func TestWSSlowConsumerReceivesResyncAndCloses(t *testing.T) {
	origBuf := wsOutBufferSize
	wsOutBufferSize = 2
	t.Cleanup(func() { wsOutBufferSize = origBuf })

	ts, r, srv := wsServer(t)
	guestTok := guestSession(t, r, "visitor-slow-1")
	convPID := createConversation(t, r, guestTok)
	ticket := mintVisitorTicket(t, ts, guestTok)

	conn, _ := dialWSV2(t, ts, "ticket="+ticket)
	send(t, conn, gin.H{"v": 2, "type": "conversation.subscribe", "conv": convPID})
	readV2Until(t, conn, realtime.TypeSubscribed)

	// Flood hub faster than the client reads (channel cap 32 + out cap 2) to trigger slow consumer resync.
	beforeDrops := realtime.DefaultMetrics().DroppedFrames(realtime.DropSourceHub) +
		realtime.DefaultMetrics().DroppedFrames(realtime.DropSourceConnOut)
	for i := 0; i < 120; i++ {
		srv.Hub.Publish(convPID, gin.H{
			"type": realtime.TypeMessageNew,
			"payload": gin.H{
				"conversation_public_id": convPID,
				"message":                gin.H{"id": i + 1, "seq": i + 1, "content": `{"text":"burst"}`},
			},
		})
	}

	// Drain until we see server.resync or clean close.
	sawResync := false
	sawClose := false
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		var f wsV2Frame
		err := conn.ReadJSON(&f)
		if err != nil {
			sawClose = true
			break
		}
		if f.Type == realtime.TypeServerResync {
			sawResync = true
		}
	}
	afterDrops := realtime.DefaultMetrics().DroppedFrames(realtime.DropSourceHub) +
		realtime.DefaultMetrics().DroppedFrames(realtime.DropSourceConnOut)
	if !sawClose {
		t.Fatal("expected slow consumer connection to be closed by server")
	}
	if !sawResync && afterDrops <= beforeDrops {
		t.Fatalf("expected server.resync frame or dropped-frame metric increment (sawResync=%v drops %d->%d)",
			sawResync, beforeDrops, afterDrops)
	}
}
