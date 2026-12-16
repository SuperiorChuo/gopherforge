package store

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/go-admin-kit/services/im/internal/model"
)

// TestLastVisitorWaitingTimesNoSilentTruncation verifies that a low-ID conversation
// with >10 visitor messages (25 here) no longer silently truncates higher-ID
// conversations from SLA waiting time detection, and that conversations already
// answered by an agent are excluded even if followed by internal notes or events.
func TestLastVisitorWaitingTimesNoSilentTruncation(t *testing.T) {
	s := newTestStore(t)

	// Verify PostgreSQL query uses DISTINCT ON (conversation_id) without LIMIT truncation.
	pgSQL := lastVisitorWaitingTimesQuery("postgres")
	if !strings.Contains(pgSQL, "SELECT DISTINCT ON (conversation_id)") {
		t.Fatalf("expected postgres query to use DISTINCT ON (conversation_id), got:\n%s", pgSQL)
	}
	if !strings.Contains(pgSQL, "ORDER BY conversation_id ASC, seq DESC") {
		t.Fatalf("expected postgres query to order by conversation_id ASC, seq DESC, got:\n%s", pgSQL)
	}
	if strings.Contains(strings.ToUpper(pgSQL), "LIMIT") {
		t.Fatalf("postgres DISTINCT ON query must not apply row-truncating LIMIT:\n%s", pgSQL)
	}
	sqliteSQL := lastVisitorWaitingTimesQuery("sqlite")
	if !strings.Contains(sqliteSQL, "ROW_NUMBER() OVER (PARTITION BY conversation_id ORDER BY seq DESC)") {
		t.Fatalf("expected sqlite query to use ROW_NUMBER() window function, got:\n%s", sqliteSQL)
	}

	convA := newConversation(t, s)
	convB := newConversation(t, s)
	convC := newConversation(t, s)

	// Conversation A: 25 visitor messages (previously exceeded LIMIT len(ids)*10 = 20 for 2 chats).
	var lastA *model.Message
	for i := 1; i <= 25; i++ {
		lastA = sendText(t, s, convA.ID, fmt.Sprintf("convA-msg-%d", i))
	}

	// Conversation B: 1 visitor message (higher conversation_id than A).
	lastB := sendText(t, s, convB.ID, "convB-waiting")

	// Conversation C: visitor spoke, agent replied, then an internal whisper note and a system event arrived.
	sendText(t, s, convC.ID, "convC-visitor")
	if err := s.CreateMessage(&model.Message{
		ConversationID: convC.ID,
		SenderType:     "agent",
		MsgType:        "text",
		Content:        JSONText(map[string]any{"text": "坐席已回复"}),
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateMessage(&model.Message{
		ConversationID: convC.ID,
		SenderType:     "agent",
		MsgType:        "text",
		Visibility:     "internal",
		Content:        JSONText(map[string]any{"text": "内部备注不影响等待态"}),
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendSystemEvent(convC.ID, "assigned", map[string]any{"agent_user_id": 1}); err != nil {
		t.Fatal(err)
	}

	// 1. Direct regression case: []uint64{A, B} MUST return BOTH A and B.
	gotAB, err := s.LastVisitorWaitingTimes([]uint64{convA.ID, convB.ID})
	if err != nil {
		t.Fatalf("LastVisitorWaitingTimes(A, B) failed: %v", err)
	}
	tA, okA := gotAB[convA.ID]
	tB, okB := gotAB[convB.ID]
	if !okA || !okB {
		t.Fatalf("expected BOTH convA (%d) and convB (%d) in waiting map, got %v", convA.ID, convB.ID, gotAB)
	}
	if tA.IsZero() || tB.IsZero() {
		t.Fatalf("expected non-zero waiting timestamps, got tA=%v tB=%v", tA, tB)
	}
	if diff := tA.Sub(lastA.CreatedAt); diff < -2*time.Second || diff > 2*time.Second {
		t.Fatalf("convA waiting time mismatch: got %v want ~%v", tA, lastA.CreatedAt)
	}
	if diff := tB.Sub(lastB.CreatedAt); diff < -2*time.Second || diff > 2*time.Second {
		t.Fatalf("convB waiting time mismatch: got %v want ~%v", tB, lastB.CreatedAt)
	}

	// 2. Answered conversation C must NOT be reported as waiting.
	gotABC, err := s.LastVisitorWaitingTimes([]uint64{convA.ID, convB.ID, convC.ID})
	if err != nil {
		t.Fatalf("LastVisitorWaitingTimes(A, B, C) failed: %v", err)
	}
	if !gotABC[convA.ID].Equal(tA) || !gotABC[convB.ID].Equal(tB) {
		t.Fatalf("unexpected A/B timestamps in combined lookup: %v", gotABC)
	}
	if _, okC := gotABC[convC.ID]; okC {
		t.Fatalf("answered convC (%d) must not appear in waiting map: %v", convC.ID, gotABC)
	}
}

func TestEnsureIndexesAndStatsSQLAggregations(t *testing.T) {
	s := newTestStore(t)

	// Verify composite indexes created by ensureIndexes() exist in SQLite schema.
	var idxNames []string
	if err := s.db.Raw(`SELECT name FROM sqlite_master WHERE type = 'index'`).Scan(&idxNames).Error; err != nil {
		t.Fatal(err)
	}
	idxSet := make(map[string]bool, len(idxNames))
	for _, n := range idxNames {
		idxSet[n] = true
	}
	for _, want := range []string{
		"ux_im_messages_conv_seq",
		"idx_im_messages_conv_sender_seq",
		"idx_im_conversations_tenant_created_at",
		"idx_im_conversations_tenant_closed_at",
	} {
		if !idxSet[want] {
			t.Fatalf("expected index %q to be created by ensureIndexes(), got %v", want, idxNames)
		}
	}

	now := time.Now()
	since := now.Add(-24 * time.Hour)

	// 1. Open queued conversation + offline message flag.
	cQueued := newConversation(t, s)
	if err := s.db.Model(cQueued).Updates(map[string]any{
		"status":              "queued",
		"has_offline_message": true,
	}).Error; err != nil {
		t.Fatal(err)
	}

	// 2. Open assigned conversation.
	cAssigned := newConversation(t, s)
	agentID := uint64(42)
	if err := s.db.Model(cAssigned).Updates(map[string]any{
		"status":        "assigned",
		"agent_user_id": agentID,
	}).Error; err != nil {
		t.Fatal(err)
	}

	// 3. Closed bot-only conversation (rated 5).
	cBotClosed := newConversation(t, s)
	score5 := int16(5)
	qa90 := int16(90)
	closedAt := now.Add(-10 * time.Minute)
	if err := s.db.Model(cBotClosed).Updates(map[string]any{
		"status":            "closed",
		"human_transferred": false,
		"agent_user_id":     nil,
		"closed_at":         &closedAt,
		"rating_score":      &score5,
		"qa_score":          &qa90,
		"qa_risk_level":     "low",
	}).Error; err != nil {
		t.Fatal(err)
	}

	// 4. Closed human-handled conversation (rated 3, high-risk QA).
	cHumanClosed := newConversation(t, s)
	score3 := int16(3)
	qa50 := int16(50)
	queuedAt := now.Add(-30 * time.Minute)
	assignedAt := now.Add(-29 * time.Minute)
	firstReplyAt := now.Add(-28 * time.Minute)
	if err := s.db.Model(cHumanClosed).Updates(map[string]any{
		"status":               "closed",
		"human_transferred":    true,
		"agent_user_id":        agentID,
		"queued_at":            &queuedAt,
		"assigned_at":          &assignedAt,
		"first_agent_reply_at": &firstReplyAt,
		"closed_at":            &closedAt,
		"rating_score":         &score3,
		"qa_score":             &qa50,
		"qa_risk_level":        "high",
	}).Error; err != nil {
		t.Fatal(err)
	}

	// Bot feedback messages (1 up, 1 down).
	if err := s.CreateMessage(&model.Message{
		ConversationID: cBotClosed.ID,
		SenderType:     "bot",
		MsgType:        "text",
		Feedback:       "up",
		Content:        JSONText(map[string]any{"text": "bot answer 1"}),
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateMessage(&model.Message{
		ConversationID: cBotClosed.ID,
		SenderType:     "bot",
		MsgType:        "text",
		Feedback:       "down",
		Content:        JSONText(map[string]any{"text": "bot answer 2"}),
	}); err != nil {
		t.Fatal(err)
	}

	st, err := s.Stats(1, since)
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if st.TotalOpen != 2 || st.TotalQueued != 1 || st.OfflineCount != 1 {
		t.Fatalf("unexpected open/queued/offline counts: %+v", st)
	}
	if st.ClosedInRange != 2 || st.RatedInRange != 2 {
		t.Fatalf("unexpected closed/rated counts: %+v", st)
	}
	if st.AvgRating == nil || *st.AvgRating != 4.0 {
		t.Fatalf("expected AvgRating=4.0, got %v", st.AvgRating)
	}
	if st.ScoreDist[5] != 1 || st.ScoreDist[3] != 1 {
		t.Fatalf("unexpected ScoreDist: %+v", st.ScoreDist)
	}
	if st.BotTotal != 2 || st.BotResolved != 1 || st.BotDeflectionRate != 0.5 {
		t.Fatalf("unexpected bot deflection stats: total=%d resolved=%d rate=%v", st.BotTotal, st.BotResolved, st.BotDeflectionRate)
	}
	if st.BotFeedbackUp != 1 || st.BotFeedbackDown != 1 || st.BotHelpfulRate != 0.5 {
		t.Fatalf("unexpected bot feedback stats: up=%d down=%d rate=%v", st.BotFeedbackUp, st.BotFeedbackDown, st.BotHelpfulRate)
	}
	if st.QAEvaluatedCount != 2 || st.QAHighRiskCount != 1 || st.QAAvgScore == nil || *st.QAAvgScore != 70.0 {
		t.Fatalf("unexpected QA stats: count=%d high=%d avg=%v", st.QAEvaluatedCount, st.QAHighRiskCount, st.QAAvgScore)
	}
	if st.AvgFRTSeconds == nil || st.AvgAHTSeconds == nil || st.AvgQueueWaitSeconds == nil {
		t.Fatalf("expected non-nil SLA averages: frt=%v aht=%v queue=%v", st.AvgFRTSeconds, st.AvgAHTSeconds, st.AvgQueueWaitSeconds)
	}
	if len(st.Agents) != 1 || st.Agents[0].AgentUserID != agentID || st.Agents[0].Closed != 1 {
		t.Fatalf("unexpected agent stats: %+v", st.Agents)
	}
}
