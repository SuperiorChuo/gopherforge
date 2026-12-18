package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/go-admin-kit/services/im/internal/model"
)

func TestBatchUpsertMessagesIdempotentAndMonotonic(t *testing.T) {
	st := newTestStore(t)
	v, err := st.UpsertVisitor(1, "batch-upsert-guest", "Guest")
	if err != nil {
		t.Fatal(err)
	}
	conv, err := st.CreateConversation(1, 1, v.ID, "web_widget", "{}", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	baseSeq, err := st.MaxMessageSeq(context.Background(), conv.ID)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Millisecond)
	cid1, cid2, cid3 := "b-c1", "b-c2", "b-c3"
	batch := []model.Message{
		{
			ID:             900001,
			ConversationID: conv.ID,
			ClientMsgID:    &cid1,
			SenderType:     "visitor",
			MsgType:        "text",
			Visibility:     "public",
			Content:        JSONText(map[string]any{"text": "first"}),
			Seq:            baseSeq + 1,
			CreatedAt:      now,
		},
		{
			ID:             900002,
			ConversationID: conv.ID,
			ClientMsgID:    &cid2,
			SenderType:     "visitor",
			MsgType:        "text",
			Visibility:     "public",
			Content:        JSONText(map[string]any{"text": "second public"}),
			Seq:            baseSeq + 2,
			CreatedAt:      now.Add(time.Second),
		},
		{
			ID:             900003,
			ConversationID: conv.ID,
			ClientMsgID:    &cid3,
			SenderType:     "agent",
			MsgType:        "text",
			Visibility:     "internal",
			Content:        JSONText(map[string]any{"text": "whisper should not overwrite preview"}),
			Seq:            baseSeq + 3,
			CreatedAt:      now.Add(2 * time.Second),
		},
	}

	inserted, err := st.BatchUpsertMessages(context.Background(), batch)
	if err != nil {
		t.Fatalf("first BatchUpsertMessages error = %v", err)
	}
	if inserted != 3 {
		t.Fatalf("inserted = %d, want 3", inserted)
	}

	// Replaying the exact same batch (e.g. JetStream redelivery after crash) must be 100% idempotent!
	insertedAgain, err := st.BatchUpsertMessages(context.Background(), batch)
	if err != nil {
		t.Fatalf("replay BatchUpsertMessages error = %v", err)
	}
	if insertedAgain != 0 {
		t.Fatalf("replayed batch inserted = %d, want 0", insertedAgain)
	}

	// Verify conversation last_seq advanced to baseSeq+3 while preview kept "second public" (not internal whisper!)
	refreshed, err := st.GetConversationByPublicID(conv.PublicID.String())
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.LastSeq != baseSeq+3 {
		t.Fatalf("LastSeq = %d, want %d", refreshed.LastSeq, baseSeq+3)
	}
	if refreshed.LastMessagePreview != "second public" {
		t.Fatalf("LastMessagePreview = %q, want %q", refreshed.LastMessagePreview, "second public")
	}

	maxSeq, err := st.MaxMessageSeq(context.Background(), conv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if maxSeq != baseSeq+3 {
		t.Fatalf("MaxMessageSeq = %d, want %d", maxSeq, baseSeq+3)
	}

	// Verify messages are queryable with exact pre-assigned IDs
	list, hasMore, err := st.ListMessagesAfterPage(conv.ID, baseSeq, 10, true)
	if err != nil || hasMore || len(list) != 3 {
		t.Fatalf("ListMessagesAfterPage got len=%d hasMore=%v err=%v", len(list), hasMore, err)
	}
	if fmt.Sprintf("%d,%d,%d", list[0].ID, list[1].ID, list[2].ID) != "900001,900002,900003" {
		t.Fatalf("unexpected pre-assigned IDs: %+v", list)
	}
}
