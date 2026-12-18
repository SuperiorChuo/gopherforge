package api

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/im/internal/hub"
	"github.com/go-admin-kit/services/im/internal/model"
	"github.com/go-admin-kit/services/im/internal/realtime"
	"github.com/go-admin-kit/services/im/internal/store/im"
	"github.com/go-admin-kit/services/shared/pkg/wsticket"
)

// TestFaultInjectionServerRestartAndDisconnectZeroLossZeroDup verifies M1's acceptance criteria:
//  1. Mid-conversation disconnect while messages arrive -> reconnect + sync(after_seq) recovers 100%
//  2. Full server process restart (new httptest.Server + fresh Hub/WSTickets on same DB) +
//     outbox idempotent retry of a pre-crash client_msg_id -> zero loss, zero duplicate.
func TestFaultInjectionServerRestartAndDisconnectZeroLossZeroDup(t *testing.T) {
	ts1, r1, srv1 := wsServer(t)
	sharedStore := srv1.Store
	sharedSecret := srv1.Secret

	guestTok := guestSession(t, r1, "fault-inj-visitor")
	convPID := createConversation(t, r1, guestTok)
	conv, err := sharedStore.GetConversationByPublicID(convPID)
	if err != nil {
		t.Fatal(err)
	}

	// Track all messages seen by the simulated visitor SDK (seq -> message).
	seen := make(map[int64]model.Message)
	lastSeq := int64(0)
	recordMsg := func(m model.Message) {
		if prev, dup := seen[m.Seq]; dup && prev.ID != m.ID {
			t.Fatalf("conflicting message at seq %d: prev=%d new=%d", m.Seq, prev.ID, m.ID)
		}
		seen[m.Seq] = m
		if m.Seq > lastSeq {
			lastSeq = m.Seq
		}
	}

	// Phase 1: Connect to server instance #1 via v2 visitor ticket, sync initial events (e.g. offline_notice), and send 2 messages.
	conn1, _ := dialWSV2(t, ts1, "ticket="+mintVisitorTicket(t, ts1, guestTok))
	send(t, conn1, gin.H{"v": 2, "type": "conversation.subscribe", "conv": convPID})
	readV2Until(t, conn1, realtime.TypeSubscribed)

	send(t, conn1, gin.H{
		"v": 2, "type": "sync", "request_id": "init-sync", "conv": convPID,
		"data": gin.H{"conversation_public_id": convPID, "after_seq": 0, "limit": 50},
	})
	initRes := readV2Until(t, conn1, realtime.TypeSyncResult)
	var initData struct {
		Messages []model.Message `json:"messages"`
	}
	if err := json.Unmarshal(initRes.Data, &initData); err != nil {
		t.Fatal(err)
	}
	for _, m := range initData.Messages {
		recordMsg(m)
	}

	for i := 1; i <= 2; i++ {
		cid := fmt.Sprintf("pre-crash-%d", i)
		send(t, conn1, gin.H{
			"v": 2, "type": "message.send", "request_id": cid, "conv": convPID,
			"data": gin.H{
				"conversation_public_id": convPID,
				"client_msg_id":          cid,
				"msg_type":               "text",
				"content":                gin.H{"text": fmt.Sprintf("hello-%d", i)},
			},
		})
		ack := readV2Until(t, conn1, realtime.TypeMessageAck)
		var ackData struct {
			Seq     int64         `json:"seq"`
			Message model.Message `json:"message"`
		}
		if err := json.Unmarshal(ack.Data, &ackData); err != nil {
			t.Fatal(err)
		}
		if ackData.Message.ID == 0 || ackData.Seq == 0 {
			t.Fatalf("expected persisted message in v2 ack, got %+v", ackData)
		}
		recordMsg(ackData.Message)
	}

	// Phase 2: Simulate sudden server crash / rolling restart!
	// Close conn1 and shut down ts1 completely.
	_ = conn1.Close()
	ts1.Close()

	// While server #1 is dead / during rolling cutover, 6 messages are written (e.g. by another replica / agent).
	agentID := uint64(88)
	for i := 1; i <= 6; i++ {
		m := &model.Message{
			ConversationID: conv.ID,
			SenderType:     "agent",
			SenderID:       &agentID,
			MsgType:        "text",
			Visibility:     "public",
			Content:        store.JSONText(map[string]any{"text": fmt.Sprintf("during-outage-%d", i)}),
		}
		if err := sharedStore.CreateMessage(m); err != nil {
			t.Fatal(err)
		}
	}

	// Phase 3: Spin up brand-new server instance #2 (fresh Hub, AgentHub, WSTickets) sharing the same DB.
	srv2 := &Server{
		Store:     sharedStore,
		Hub:       hub.New(),
		AgentHub:  hub.NewAgentHub(),
		Secret:    sharedSecret,
		WSTickets: wsticket.NewStore(),
	}
	r2 := gin.New()
	srv2.RegisterRoutes(r2)
	ts2 := httptest.NewServer(r2)
	t.Cleanup(ts2.Close)

	// Reconnect with a fresh visitor ticket to server #2.
	conn2, _ := dialWSV2(t, ts2, "ticket="+mintVisitorTicket(t, ts2, guestTok))
	send(t, conn2, gin.H{"v": 2, "type": "conversation.subscribe", "conv": convPID})
	readV2Until(t, conn2, realtime.TypeSubscribed)

	// Outbox replays "pre-crash-2" assuming its ack had been lost right before server #1 died.
	send(t, conn2, gin.H{
		"v": 2, "type": "message.send", "request_id": "pre-crash-2", "conv": convPID,
		"data": gin.H{
			"conversation_public_id": convPID,
			"client_msg_id":          "pre-crash-2",
			"msg_type":               "text",
			"content":                gin.H{"text": "hello-2"},
		},
	})
	replayAck := readV2Until(t, conn2, realtime.TypeMessageAck)
	var replayData struct {
		Seq      int64 `json:"seq"`
		Replayed bool  `json:"replayed"`
	}
	if err := json.Unmarshal(replayAck.Data, &replayData); err != nil {
		t.Fatal(err)
	}
	if !replayData.Replayed || replayData.Seq != lastSeq {
		t.Fatalf("expected idempotent replay with seq=%d, got %+v", lastSeq, replayData)
	}

	// Paginated sync(after_seq=lastSeq, limit=3) recovers all 6 outage messages cleanly.
	cursor := lastSeq
	pages := 0
	for {
		pages++
		reqID := fmt.Sprintf("sync-%d", pages)
		send(t, conn2, gin.H{
			"v": 2, "type": "sync", "request_id": reqID, "conv": convPID,
			"data": gin.H{"conversation_public_id": convPID, "after_seq": cursor, "limit": 3},
		})
		resFrame := readV2Until(t, conn2, realtime.TypeSyncResult)
		var res struct {
			Messages []model.Message `json:"messages"`
			HasMore  bool            `json:"has_more"`
			LastSeq  int64           `json:"last_seq"`
		}
		if err := json.Unmarshal(resFrame.Data, &res); err != nil {
			t.Fatal(err)
		}
		for _, m := range res.Messages {
			recordMsg(m)
			cursor = m.Seq
		}
		if !res.HasMore {
			break
		}
		if pages > 10 {
			t.Fatal("sync pagination did not converge")
		}
	}

	// Verify exact zero-loss, zero-duplicate parity with authoritative DB log.
	dbMsgs, err := sharedStore.ListMessagesVisible(conv.ID, 0, 200, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) != len(dbMsgs) {
		t.Fatalf("recovered %d messages, DB has %d (lost=%d)", len(seen), len(dbMsgs), len(dbMsgs)-len(seen))
	}
	for _, want := range dbMsgs {
		got, ok := seen[want.Seq]
		if !ok || got.ID != want.ID {
			t.Fatalf("missing or mismatched message at seq=%d (want id=%d, got=%+v)", want.Seq, want.ID, got)
		}
	}
}
