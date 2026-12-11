package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-admin-kit/services/im/internal/bot"
	"github.com/go-admin-kit/services/im/internal/kbclient"
	"github.com/go-admin-kit/services/im/internal/model"
	"github.com/go-admin-kit/services/im/internal/store/im"
)

func TestBeforeSeqMessagePagination(t *testing.T) {
	r, _ := newTestRouterWithServer(t)
	guestTok, publicID := createGuestConversation(t, r, "guest-page-1")
	guestHeaders := map[string]string{"Authorization": "Bearer " + guestTok}

	for i := 1; i <= 5; i++ {
		w, _ := do(t, r, http.MethodPost, "/api/v1/im/conversations/"+publicID+"/messages", map[string]any{
			"msg_type": "text",
			"content":  map[string]any{"text": fmt.Sprintf("第 %d 条消息", i)},
		}, guestHeaders)
		if w.Code != http.StatusOK {
			t.Fatalf("send msg %d status %d body %s", i, w.Code, w.Body.String())
		}
	}

	type msgPage struct {
		Messages []model.Message `json:"messages"`
		HasMore  bool            `json:"has_more"`
	}

	// Page 1: newest 2 messages
	w, env := do(t, r, http.MethodGet, "/api/v1/im/conversations/"+publicID+"/messages?limit=2", nil, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("page 1 status %d", w.Code)
	}
	var p1 msgPage
	decodeInto(t, env.Data, &p1)
	if len(p1.Messages) != 2 || !p1.HasMore {
		t.Fatalf("expected 2 messages + has_more=true, got len=%d has_more=%v", len(p1.Messages), p1.HasMore)
	}
	if p1.Messages[0].Seq >= p1.Messages[1].Seq {
		t.Fatalf("messages must be ordered ascending by seq: %d >= %d", p1.Messages[0].Seq, p1.Messages[1].Seq)
	}

	// Page 2: load older before p1.Messages[0].Seq
	w, env = do(t, r, http.MethodGet,
		fmt.Sprintf("/api/v1/im/conversations/%s/messages?before_seq=%d&limit=2", publicID, p1.Messages[0].Seq),
		nil, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("page 2 status %d", w.Code)
	}
	var p2 msgPage
	decodeInto(t, env.Data, &p2)
	if len(p2.Messages) != 2 || p2.Messages[1].Seq >= p1.Messages[0].Seq {
		t.Fatalf("unexpected page 2: len=%d lastSeq=%d firstP1=%d", len(p2.Messages), p2.Messages[len(p2.Messages)-1].Seq, p1.Messages[0].Seq)
	}

	// Page 3: remaining oldest messages -> has_more must become false
	w, env = do(t, r, http.MethodGet,
		fmt.Sprintf("/api/v1/im/conversations/%s/messages?before_seq=%d&limit=10", publicID, p2.Messages[0].Seq),
		nil, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("page 3 status %d", w.Code)
	}
	var p3 msgPage
	decodeInto(t, env.Data, &p3)
	if p3.HasMore {
		t.Fatalf("expected final page has_more=false, got true")
	}
}

func TestFRTAHTBotDeflectionDailyTrendAndCSVExport(t *testing.T) {
	r, srv := newTestRouterWithServer(t)
	srv.AIEnabled = true

	// Conversation 1: bot-resolved without human transfer
	_, pidBot := createGuestConversation(t, r, "guest-bot-deflect")
	w, _ := do(t, r, http.MethodPost, "/api/v1/im/agent/conversations/"+pidBot+"/close", nil, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("close bot conv status %d body %s", w.Code, w.Body.String())
	}

	// Conversation 2: human-handled with FRT stamp
	_, pidHuman := createGuestConversation(t, r, "guest-human-frt")
	w, _ = do(t, r, http.MethodPost, "/api/v1/im/agent/conversations/"+pidHuman+"/accept", nil, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("accept status %d body %s", w.Code, w.Body.String())
	}
	// Agent sends public reply -> stamps first_agent_reply_at
	w, _ = do(t, r, http.MethodPost, "/api/v1/im/conversations/"+pidHuman+"/messages", map[string]any{
		"msg_type": "text",
		"content":  map[string]any{"text": "您好，我来帮您处理。"},
	}, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("agent reply status %d", w.Code)
	}
	cHuman, err := srv.Store.GetConversationByPublicID(pidHuman)
	if err != nil {
		t.Fatal(err)
	}
	if cHuman.FirstAgentReplyAt == nil || !cHuman.HumanTransferred {
		t.Fatalf("expected FirstAgentReplyAt stamped & HumanTransferred=true, got %+v", cHuman)
	}
	w, _ = do(t, r, http.MethodPost, "/api/v1/im/agent/conversations/"+pidHuman+"/close", nil, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("close human conv status %d", w.Code)
	}

	// Check upgraded stats payload
	w, env := do(t, r, http.MethodGet, "/api/v1/im/agent/stats?days=7", nil, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("stats status %d body %s", w.Code, w.Body.String())
	}
	var stResp struct {
		Stats store.StatsOverview `json:"stats"`
	}
	decodeInto(t, env.Data, &stResp)
	st := stResp.Stats
	if st.ClosedInRange != 2 {
		t.Fatalf("expected 2 closed conversations, got %d", st.ClosedInRange)
	}
	if st.BotTotal != 2 || st.BotResolved != 1 {
		t.Fatalf("expected bot_total=2 bot_resolved=1, got total=%d resolved=%d", st.BotTotal, st.BotResolved)
	}
	if st.BotDeflectionRate < 0.49 || st.BotDeflectionRate > 0.51 {
		t.Fatalf("expected ~0.5 deflection rate, got %f", st.BotDeflectionRate)
	}
	if st.AvgFRTSeconds == nil || st.AvgAHTSeconds == nil {
		t.Fatalf("expected AvgFRTSeconds & AvgAHTSeconds populated, got frt=%v aht=%v", st.AvgFRTSeconds, st.AvgAHTSeconds)
	}
	if len(st.DailyTrend) == 0 {
		t.Fatalf("expected non-empty DailyTrend")
	}

	// Check CSV export endpoint (returns raw CSV with UTF-8 BOM)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/im/agent/stats/export?days=7", nil)
	for k, v := range agentHeaders {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("csv export status %d", rec.Code)
	}
	bodyBytes := rec.Body.Bytes()
	if len(bodyBytes) < 3 || bodyBytes[0] != 0xEF || bodyBytes[1] != 0xBB || bodyBytes[2] != 0xBF {
		t.Fatalf("expected UTF-8 BOM in exported CSV")
	}
	csvText := string(bodyBytes[3:])
	if !strings.Contains(csvText, "机器人独立解决") || !strings.Contains(csvText, "平均首响(秒)") {
		t.Fatalf("CSV missing expected headers: %s", csvText)
	}
}

func TestAutoQAOnCloseManualQAAndQAReports(t *testing.T) {
	r, srv := newTestRouterWithServer(t)

	// Fake ai-service returning a structured AI QA scorecard JSON
	fakeAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if req.URL.Path == "/api/v1/ai/internal/bot/complete" {
			_, _ = w.Write([]byte(`{"code":200,"data":{"content":"{\"score\":58,\"risk_level\":\"high\",\"politeness\":60,\"resolution\":50,\"compliance\":70,\"issues\":[\"存在投诉风险\",\"未解决退款诉求\"],\"summary\":\"访客情绪激动且未明确给出退款时效\"}","model":"gpt-4o"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":200,"data":{"list":[]}}`))
	}))
	defer fakeAI.Close()
	srv.KBVector = kbclient.New(fakeAI.URL, "internal-tok")

	guestTok, publicID := createGuestConversation(t, r, "guest-qa-1")
	w, _ := do(t, r, http.MethodPost, "/api/v1/im/conversations/"+publicID+"/messages", map[string]any{
		"msg_type": "text",
		"content":  map[string]any{"text": "我要投诉！退款三天没到账！"},
	}, map[string]string{"Authorization": "Bearer " + guestTok})
	if w.Code != http.StatusOK {
		t.Fatalf("visitor msg status %d", w.Code)
	}
	w, _ = do(t, r, http.MethodPost, "/api/v1/im/conversations/"+publicID+"/messages", map[string]any{
		"msg_type": "text",
		"content":  map[string]any{"text": "请再等等。"},
	}, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("agent msg status %d", w.Code)
	}

	// Manual trigger AI QA
	w, env := do(t, r, http.MethodPost, "/api/v1/im/agent/conversations/"+publicID+"/qa", nil, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("manual qa status %d body %s", w.Code, w.Body.String())
	}
	var qaResp struct {
		QA QAScorecard `json:"qa"`
	}
	decodeInto(t, env.Data, &qaResp)
	if qaResp.QA.Score != 58 || qaResp.QA.RiskLevel != "high" || qaResp.QA.Source != "ai" {
		t.Fatalf("unexpected AI QA card: %+v", qaResp.QA)
	}

	// List QA reports filtered by high risk
	w, env = do(t, r, http.MethodGet, "/api/v1/im/agent/qa-reports?risk_level=high&days=30", nil, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("list qa reports status %d body %s", w.Code, w.Body.String())
	}
	var listResp struct {
		List  []map[string]any `json:"list"`
		Total int64            `json:"total"`
	}
	decodeInto(t, env.Data, &listResp)
	if listResp.Total != 1 || len(listResp.List) != 1 {
		t.Fatalf("expected 1 high-risk QA report, got total=%d len=%d", listResp.Total, len(listResp.List))
	}

	// Rule-based auto QA fallback on close when AI disabled
	srv.KBVector = nil
	_, pid2 := createGuestConversation(t, r, "guest-qa-rule")
	w, _ = do(t, r, http.MethodPost, "/api/v1/im/agent/conversations/"+pid2+"/close", nil, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("close conv2 status %d", w.Code)
	}
	deadline := time.Now().Add(2 * time.Second)
	var scored *model.Conversation
	for time.Now().Before(deadline) {
		c, _ := srv.Store.GetConversationByPublicID(pid2)
		if c != nil && c.QAScore != nil {
			scored = c
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if scored == nil || scored.QARiskLevel == "" {
		t.Fatalf("expected async auto QA to populate QAScore & QARiskLevel after close")
	}
}

func TestSupervisorOverviewForceTakeoverAndOfflineScope(t *testing.T) {
	r, srv := newTestRouterWithServer(t)

	// Setup skill group + online agent 9
	sg, err := srv.Store.CreateSkillGroup(context.Background(), store.SkillGroupInput{
		TenantID: 1, Name: "VIP 专属组", Code: "vip", Strategy: "round_robin", Status: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Store.UpsertAgentSkill(context.Background(), 9, sg.ID, 5, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Store.UpsertPresence(9, "online", "坐席九号"); err != nil {
		t.Fatal(err)
	}

	// Lower site SLA threshold to 1s so we can trigger SLA breach cleanly
	sites, err := srv.Store.ListSites(1)
	if err != nil || len(sites) == 0 {
		t.Fatal("missing demo site")
	}
	w, _ := do(t, r, http.MethodPut, fmt.Sprintf("/api/v1/im/admin/sites/%d", sites[0].ID), map[string]any{
		"sla_queue_seconds": 1,
		"sla_reply_seconds": 1,
	}, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("update sla status %d body %s", w.Code, w.Body.String())
	}

	// Create conversation, submit offline message, verify scope=offline
	guestTok, pidOffline := createGuestConversation(t, r, "guest-offline-p2")
	w, _ = do(t, r, http.MethodPost, "/api/v1/im/offline-message", map[string]any{
		"conversation_public_id": pidOffline,
		"contact_name":           "李先生",
		"contact_phone":          "13900139000",
		"content":                "周末需要扩容账号",
	}, map[string]string{"Authorization": "Bearer " + guestTok})
	if w.Code != http.StatusOK {
		t.Fatalf("offline msg status %d body %s", w.Code, w.Body.String())
	}
	w, env := do(t, r, http.MethodGet, "/api/v1/im/agent/conversations?scope=offline", nil, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("list offline scope status %d", w.Code)
	}
	var offlineList struct {
		List []map[string]any `json:"list"`
	}
	decodeInto(t, env.Data, &offlineList)
	if len(offlineList.List) != 1 || offlineList.List[0]["visitor_name"] != "李先生" {
		t.Fatalf("expected enriched offline conversation with visitor_name=李先生, got %+v", offlineList.List)
	}

	// Assign a conversation to agent 9, then supervisor (agent 10) force-takeovers it
	_, pidTake := createGuestConversation(t, r, "guest-takeover-1")
	w, _ = do(t, r, http.MethodPost, "/api/v1/im/agent/conversations/"+pidTake+"/accept", nil, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("accept status %d", w.Code)
	}
	supHeaders := map[string]string{"X-Auth-User-ID": "10", "X-Auth-Username": "supervisor", "X-Auth-Permissions": "*"}
	w, env = do(t, r, http.MethodPost, "/api/v1/im/agent/conversations/"+pidTake+"/takeover",
		map[string]any{"note": "主管接管高优先级投诉"}, supHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("takeover status %d body %s", w.Code, w.Body.String())
	}
	var taken model.Conversation
	decodeInto(t, env.Data, &taken)
	if taken.AgentUserID == nil || *taken.AgentUserID != 10 {
		t.Fatalf("expected agent_user_id=10 after takeover, got %+v", taken.AgentUserID)
	}

	// Queue a conversation and backdate QueuedAt so supervisor overview detects SLA breach
	_, pidQueue := createGuestConversation(t, r, "guest-sla-queue")
	cQueue, _ := srv.Store.GetConversationByPublicID(pidQueue)
	past := time.Now().Add(-10 * time.Second)
	if err := srv.Store.DB().Model(&model.Conversation{}).Where("id = ?", cQueue.ID).Updates(map[string]any{
		"status":         "queued",
		"skill_group_id": sg.ID,
		"queued_at":      past,
	}).Error; err != nil {
		t.Fatal(err)
	}

	w, env = do(t, r, http.MethodGet, "/api/v1/im/agent/supervisor/overview", nil, supHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("supervisor overview status %d body %s", w.Code, w.Body.String())
	}
	var ov store.SupervisorOverviewData
	decodeInto(t, env.Data, &ov)
	if ov.TotalOnline < 1 || len(ov.SkillGroups) == 0 {
		t.Fatalf("expected online agent & skill group in overview, got %+v", ov)
	}
	if len(ov.SLABreaches) == 0 {
		t.Fatalf("expected queue SLA breach detected in supervisor overview, got %+v", ov)
	}
}

func TestHMACVisitorVerificationAndSiteSecret(t *testing.T) {
	r, srv := newTestRouterWithServer(t)
	sites, err := srv.Store.ListSites(1)
	if err != nil || len(sites) == 0 {
		t.Fatal("missing demo site")
	}
	siteID := sites[0].ID

	// Enable HMAC verification
	w, _ := do(t, r, http.MethodPut, fmt.Sprintf("/api/v1/im/admin/sites/%d", siteID), map[string]any{
		"hmac_secret_enabled": true,
	}, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("enable hmac status %d body %s", w.Code, w.Body.String())
	}

	// Fetch site secret via admin endpoint
	w, env := do(t, r, http.MethodGet, fmt.Sprintf("/api/v1/im/admin/sites/%d/secret", siteID), nil, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("get secret status %d body %s", w.Code, w.Body.String())
	}
	var secResp struct {
		AppKey            string `json:"app_key"`
		AppSecret         string `json:"app_secret"`
		HMACSecretEnabled bool   `json:"hmac_secret_enabled"`
	}
	decodeInto(t, env.Data, &secResp)
	if secResp.AppSecret == "" || !secResp.HMACSecretEnabled {
		t.Fatalf("expected non-empty app_secret & hmac_secret_enabled=true, got %+v", secResp)
	}

	// Reject visitor session with invalid signature
	wBad, _ := do(t, r, http.MethodPost, "/api/v1/im/visitor/session", map[string]any{
		"app_key":          secResp.AppKey,
		"guest_key":        "guest-hmac-1",
		"external_user_id": "10086",
		"user_signature":   "deadbeef",
	}, nil)
	if wBad.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad HMAC signature, got %d body %s", wBad.Code, wBad.Body.String())
	}

	// Compute valid HMAC-SHA256(app_secret, app_key + ":" + external_user_id)
	mac := hmac.New(sha256.New, []byte(secResp.AppSecret))
	mac.Write([]byte(secResp.AppKey + ":10086"))
	validSig := hex.EncodeToString(mac.Sum(nil))

	wGood, envGood := do(t, r, http.MethodPost, "/api/v1/im/visitor/session", map[string]any{
		"app_key":          secResp.AppKey,
		"guest_key":        "guest-hmac-1",
		"external_user_id": "10086",
		"user_signature":   validSig,
		"display_name":     "认证客户",
		"phone":            "13700137000",
		"email":            "vip@example.com",
	}, nil)
	if wGood.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid HMAC signature, got %d body %s", wGood.Code, wGood.Body.String())
	}
	var sessResp struct {
		UserID   *uint64 `json:"user_id"`
		Verified bool    `json:"verified"`
		Phone    string  `json:"phone"`
	}
	decodeInto(t, envGood.Data, &sessResp)
	if !sessResp.Verified || sessResp.UserID == nil || *sessResp.UserID != 10086 || sessResp.Phone != "13700137000" {
		t.Fatalf("expected verified visitor bound to user_id=10086 & phone, got %+v", sessResp)
	}
}

func TestAgentTranslateText(t *testing.T) {
	r, srv := newTestRouterWithServer(t)
	srv.Bot = bot.NewStub()

	wBad, _ := do(t, r, http.MethodPost, "/api/v1/im/agent/translate", map[string]any{
		"text": "   ", "target_lang": "en",
	}, agentHeaders)
	if wBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty text, got %d", wBad.Code)
	}

	w, env := do(t, r, http.MethodPost, "/api/v1/im/agent/translate", map[string]any{
		"text": "您好，请问有什么可以帮您？", "target_lang": "en",
	}, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("translate status %d body %s", w.Code, w.Body.String())
	}
	var tr struct {
		Translated string `json:"translated"`
		TargetLang string `json:"target_lang"`
	}
	decodeInto(t, env.Data, &tr)
	if tr.Translated == "" || tr.TargetLang != "en" {
		t.Fatalf("unexpected translate response: %+v", tr)
	}
}
