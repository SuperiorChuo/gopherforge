package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/im/internal/bot"
	"github.com/go-admin-kit/services/im/internal/kbclient"
	"github.com/go-admin-kit/services/im/internal/model"
	"github.com/go-admin-kit/services/im/internal/store/im"
)

func createGuestConversation(t *testing.T, r *gin.Engine, guestKey string) (string, string) {
	t.Helper()
	w, env := do(t, r, http.MethodPost, "/api/v1/im/visitor/session", map[string]any{
		"app_key": "demo", "guest_key": guestKey, "display_name": "测试访客",
	}, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("session status %d body %s", w.Code, w.Body.String())
	}
	var sess struct {
		GuestToken string `json:"guest_token"`
	}
	decodeInto(t, env.Data, &sess)

	w, env = do(t, r, http.MethodPost, "/api/v1/im/conversations", map[string]any{
		"channel": "web_widget",
	}, map[string]string{"Authorization": "Bearer " + sess.GuestToken})
	if w.Code != http.StatusOK {
		t.Fatalf("conv status %d body %s", w.Code, w.Body.String())
	}
	var conv struct {
		PublicID string `json:"public_id"`
	}
	decodeInto(t, env.Data, &conv)
	return sess.GuestToken, conv.PublicID
}

func TestInternalWhisperNoteIsolationAndCardValidation(t *testing.T) {
	r, srv := newTestRouterWithServer(t)
	guestTok, publicID := createGuestConversation(t, r, "guest-whisper-1")

	// Subscribe visitor Hub to ensure internal notes are NEVER broadcast to visitors
	visitorCh := srv.Hub.Subscribe(publicID)
	defer srv.Hub.Unsubscribe(publicID, visitorCh)

	// Send public message first
	w, _ := do(t, r, http.MethodPost, "/api/v1/im/conversations/"+publicID+"/messages", map[string]any{
		"msg_type": "text",
		"content":  map[string]any{"text": "公开回复"},
	}, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("public msg status %d body %s", w.Code, w.Body.String())
	}
	select {
	case <-visitorCh:
	case <-time.After(time.Second):
		t.Fatalf("expected public message on visitor hub")
	}

	// Send internal whisper note
	w, env := do(t, r, http.MethodPost, "/api/v1/im/conversations/"+publicID+"/messages", map[string]any{
		"msg_type":   "text",
		"visibility": "internal",
		"content":    map[string]any{"text": "VIP大客户，优先跟进退款"},
	}, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("internal note status %d body %s", w.Code, w.Body.String())
	}
	var noteMsg model.Message
	decodeInto(t, env.Data, &noteMsg)
	if noteMsg.Visibility != "internal" {
		t.Fatalf("expected visibility=internal, got %q", noteMsg.Visibility)
	}

	// Visitor hub MUST NOT receive internal note
	select {
	case raw := <-visitorCh:
		if strings.Contains(string(raw), "VIP大客户") {
			t.Fatalf("internal whisper note leaked to visitor WS hub: %s", string(raw))
		}
	case <-time.After(80 * time.Millisecond):
	}

	// Visitor ListMessages MUST NOT see internal note
	w, env = do(t, r, http.MethodGet, "/api/v1/im/conversations/"+publicID+"/messages", nil,
		map[string]string{"Authorization": "Bearer " + guestTok})
	if w.Code != http.StatusOK {
		t.Fatalf("visitor list status %d", w.Code)
	}
	var visResp struct {
		Messages     []model.Message    `json:"messages"`
		Conversation model.Conversation `json:"conversation"`
	}
	decodeInto(t, env.Data, &visResp)
	for _, m := range visResp.Messages {
		if m.Visibility == "internal" || strings.Contains(m.Content, "VIP大客户") {
			t.Fatalf("internal note leaked into visitor ListMessages: %+v", m)
		}
	}
	if strings.Contains(visResp.Conversation.LastMessagePreview, "VIP大客户") {
		t.Fatalf("internal note leaked into conversation preview: %q", visResp.Conversation.LastMessagePreview)
	}

	// Agent ListMessages MUST see internal note
	w, env = do(t, r, http.MethodGet, "/api/v1/im/conversations/"+publicID+"/messages", nil, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("agent list status %d", w.Code)
	}
	var agentResp struct {
		Messages []model.Message `json:"messages"`
	}
	decodeInto(t, env.Data, &agentResp)
	foundInternal := false
	for _, m := range agentResp.Messages {
		if m.Visibility == "internal" && strings.Contains(m.Content, "VIP大客户") {
			foundInternal = true
		}
	}
	if !foundInternal {
		t.Fatalf("agent should see internal note in ListMessages")
	}

	// Rich card validation: reject javascript: protocol, accept https:
	wBadCard, _ := do(t, r, http.MethodPost, "/api/v1/im/conversations/"+publicID+"/messages", map[string]any{
		"msg_type": "card",
		"content":  map[string]any{"title": "恶意卡片", "url": "javascript:alert(1)"},
	}, agentHeaders)
	if wBadCard.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for javascript card url, got %d", wBadCard.Code)
	}

	wGoodCard, _ := do(t, r, http.MethodPost, "/api/v1/im/conversations/"+publicID+"/messages", map[string]any{
		"msg_type": "card",
		"content":  map[string]any{"title": "退款指引", "description": "3 步自助申请", "url": "https://example.com/refund", "badge": "帮助文档"},
	}, agentHeaders)
	if wGoodCard.Code != http.StatusOK {
		t.Fatalf("valid card status %d body %s", wGoodCard.Code, wGoodCard.Body.String())
	}
}

func TestBotFeedbackOfflineMessageTagsAndScopedQuickReplies(t *testing.T) {
	r, srv := newTestRouterWithServer(t)
	guestTok, publicID := createGuestConversation(t, r, "guest-fb-1")
	conv, err := srv.Store.GetConversationByPublicID(publicID)
	if err != nil {
		t.Fatal(err)
	}

	// Seed a visitor question + bot answer
	visID := conv.VisitorID
	vMsg := &model.Message{
		ConversationID: conv.ID,
		SenderType:     "visitor",
		SenderID:       &visID,
		MsgType:        "text",
		Content:        store.JSONText(map[string]any{"text": "如何开具增值税专票？"}),
	}
	if err := srv.Store.CreateMessage(vMsg); err != nil {
		t.Fatal(err)
	}
	bMsg := &model.Message{
		ConversationID: conv.ID,
		SenderType:     "bot",
		MsgType:        "text",
		Content:        store.JSONText(map[string]any{"text": "抱歉，暂不清楚"}),
	}
	if err := srv.Store.CreateMessage(bMsg); err != nil {
		t.Fatal(err)
	}

	// Visitor thumbs-down triggers feedback persistence + KB miss entry
	w, env := do(t, r, http.MethodPost,
		fmt.Sprintf("/api/v1/im/conversations/%s/messages/%d/feedback", publicID, bMsg.ID),
		map[string]any{"feedback": "down"},
		map[string]string{"Authorization": "Bearer " + guestTok},
	)
	if w.Code != http.StatusOK {
		t.Fatalf("feedback status %d body %s", w.Code, w.Body.String())
	}
	var ratedMsg model.Message
	decodeInto(t, env.Data, &ratedMsg)
	if ratedMsg.Feedback != "down" {
		t.Fatalf("expected feedback=down, got %q", ratedMsg.Feedback)
	}
	misses, total, err := srv.Store.ListKBMisses(conv.TenantID, store.KBMissFilter{Status: "open"})
	if err != nil || total == 0 || misses[0].Question != "如何开具增值税专票？" {
		t.Fatalf("expected kb_miss from feedback down, total=%d list=%+v err=%v", total, misses, err)
	}

	// Offline message updates contact & persists inquiry
	w, _ = do(t, r, http.MethodPost, "/api/v1/im/offline-message", map[string]any{
		"conversation_public_id": publicID,
		"contact_name":           "王先生",
		"contact_phone":          "13800138000",
		"content":                "周末需要开通企业版试用",
	}, map[string]string{"Authorization": "Bearer " + guestTok})
	if w.Code != http.StatusOK {
		t.Fatalf("offline message status %d body %s", w.Code, w.Body.String())
	}
	visitor, err := srv.Store.GetVisitor(conv.VisitorID)
	if err != nil || visitor.Phone != "13800138000" {
		t.Fatalf("offline message did not persist phone: %+v", visitor)
	}

	// Visitor tags
	w, env = do(t, r, http.MethodPut, "/api/v1/im/agent/conversations/"+publicID+"/visitor-tags",
		map[string]any{"tags": []string{"VIP", "高意向", "vip", "  "}},
		agentHeaders,
	)
	if w.Code != http.StatusOK {
		t.Fatalf("tags status %d body %s", w.Code, w.Body.String())
	}
	var tagsResp struct {
		Tags []string `json:"tags"`
	}
	decodeInto(t, env.Data, &tagsResp)
	if len(tagsResp.Tags) != 2 {
		t.Fatalf("expected 2 deduped tags, got %+v", tagsResp.Tags)
	}

	// Quick reply personal vs team scope isolation
	w, _ = do(t, r, http.MethodPost, "/api/v1/im/agent/quick-replies", map[string]any{
		"title": "团队问候", "content": "您好 {{visitor_name}}", "category": "开场白", "scope": "team",
	}, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("team qr status %d", w.Code)
	}
	w, _ = do(t, r, http.MethodPost, "/api/v1/im/agent/quick-replies", map[string]any{
		"title": "我的私密草稿", "content": "个人测试", "category": "个人", "scope": "personal",
	}, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("personal qr status %d", w.Code)
	}
	agent2Headers := map[string]string{"X-Auth-User-ID": "10", "X-Auth-Username": "agent10", "X-Auth-Permissions": "*"}
	w, env = do(t, r, http.MethodGet, "/api/v1/im/agent/quick-replies", nil, agent2Headers)
	if w.Code != http.StatusOK {
		t.Fatalf("agent2 list qr status %d", w.Code)
	}
	var qrList struct {
		List []model.QuickReply `json:"list"`
	}
	decodeInto(t, env.Data, &qrList)
	if len(qrList.List) != 1 || qrList.List[0].Title != "团队问候" {
		t.Fatalf("agent2 should only see team quick reply, got %+v", qrList.List)
	}
}

func TestSmartHandoffIntentRoutingAndAIStreamingVision(t *testing.T) {
	r, srv := newTestRouterWithServer(t)
	srv.AIEnabled = true
	srv.Bot = bot.NewStub()

	// Create specialized billing skill group
	sg, err := srv.Store.CreateSkillGroup(context.Background(), store.SkillGroupInput{
		TenantID: 1, Name: "财务开票组", Code: "billing", Strategy: "round_robin", Status: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Update demo site with bot_model_id, kb_collection_id, auto_transfer_miss_count=2, intent_routing_rules
	sites, err := srv.Store.ListSites(1)
	if err != nil || len(sites) == 0 {
		t.Fatal("missing demo site")
	}
	rulesJSON := fmt.Sprintf(`[{"keywords":["发票","退款"],"skill_group_id":%d}]`, sg.ID)
	w, _ := do(t, r, http.MethodPut, fmt.Sprintf("/api/v1/im/admin/sites/%d", sites[0].ID), map[string]any{
		"bot_model_id":             7,
		"kb_collection_id":         3,
		"auto_transfer_miss_count": 2,
		"bot_tools_enabled":        true,
		"intent_routing_rules":     rulesJSON,
	}, agentHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("update site status %d body %s", w.Code, w.Body.String())
	}

	// 1. Negative sentiment + intent routing routes directly to billing skill group
	guestTok, publicID := createGuestConversation(t, r, "guest-sentiment-1")
	w, _ = do(t, r, http.MethodPost, "/api/v1/im/conversations/"+publicID+"/messages", map[string]any{
		"msg_type": "text",
		"content":  map[string]any{"text": "我要投诉！马上退款并开发票！"},
	}, map[string]string{"Authorization": "Bearer " + guestTok})
	if w.Code != http.StatusOK {
		t.Fatalf("send sentiment msg status %d", w.Code)
	}
	deadline := time.Now().Add(2 * time.Second)
	var routed *model.Conversation
	for time.Now().Before(deadline) {
		c, _ := srv.Store.GetConversationByPublicID(publicID)
		if c != nil && c.Status == "queued" {
			routed = c
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if routed == nil || routed.SkillGroupID == nil || *routed.SkillGroupID != sg.ID {
		t.Fatalf("expected sentiment auto-transfer to skill_group %d, got %+v", sg.ID, routed)
	}

	// 2. Unified ai-service SSE streaming + Vision image understanding
	var mu sync.Mutex
	var capturedReq kbclient.BotCompleteReq
	fakeAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/api/v1/ai/internal/bot/complete" {
			var body kbclient.BotCompleteReq
			_ = json.NewDecoder(req.Body).Decode(&body)
			mu.Lock()
			capturedReq = body
			mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			fl, _ := w.(http.Flusher)
			_, _ = w.Write([]byte(`data: {"type":"delta","content":"图片里显示"}` + "\n\n"))
			if fl != nil {
				fl.Flush()
			}
			_, _ = w.Write([]byte(`data: {"type":"delta","content":"网络连接超时"}` + "\n\n"))
			_, _ = w.Write([]byte(`data: {"type":"done","content":"图片里显示网络连接超时","model":"gpt-4o"}` + "\n\n"))
			if fl != nil {
				fl.Flush()
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"data":{"list":[]}}`))
	}))
	defer fakeAI.Close()

	srv.KBVector = kbclient.New(fakeAI.URL, "test-internal-tok")
	// Save a tiny PNG directly to storage
	pngHeader := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D}
	if err := srv.Storage.Save(context.Background(), "202612/vision-test.png", bytes.NewReader(pngHeader), int64(len(pngHeader)), "image/png"); err != nil {
		t.Fatal(err)
	}

	guestTok2, publicID2 := createGuestConversation(t, r, "guest-vision-1")
	w, _ = do(t, r, http.MethodPost, "/api/v1/im/conversations/"+publicID2+"/messages", map[string]any{
		"msg_type": "image",
		"content":  map[string]any{"url": "/im/uploads/202612/vision-test.png", "name": "err.png", "mime": "image/png"},
	}, map[string]string{"Authorization": "Bearer " + guestTok2})
	if w.Code != http.StatusOK {
		t.Fatalf("send image msg status %d body %s", w.Code, w.Body.String())
	}

	var botReplyMsg *model.Message
	deadline2 := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline2) {
		c2, _ := srv.Store.GetConversationByPublicID(publicID2)
		if c2 != nil {
			msgs, _ := srv.Store.ListMessages(c2.ID, 0, 20)
			for i := range msgs {
				if msgs[i].SenderType == "bot" && strings.Contains(msgs[i].Content, "网络连接超时") {
					botReplyMsg = &msgs[i]
					break
				}
			}
		}
		if botReplyMsg != nil {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if botReplyMsg == nil {
		t.Fatalf("expected streamed Vision bot reply from ai-service")
	}
	mu.Lock()
	gotReq := capturedReq
	mu.Unlock()
	if gotReq.ModelID != 7 || !gotReq.Stream || !gotReq.EnableTools {
		t.Fatalf("expected site model_id=7, stream=true, enable_tools=true, got %+v", gotReq)
	}
	hasDataURI := false
	for _, m := range gotReq.Messages {
		for _, img := range m.Images {
			if strings.HasPrefix(img, "data:image/png;base64,") {
				hasDataURI = true
			}
		}
	}
	if !hasDataURI {
		t.Fatalf("expected base64 PNG data URI sent to ai-service Vision, got %+v", gotReq.Messages)
	}
}

func TestWebSocketOriginValidation(t *testing.T) {
	_, srv := newTestRouterWithServer(t)

	mkReq := func(host, origin string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, "http://"+host+"/im/ws", nil)
		req.Host = host
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		return req
	}

	if !srv.checkWSOrigin(mkReq("im.example.com", "")) {
		t.Fatalf("empty origin should be allowed")
	}
	if !srv.checkWSOrigin(mkReq("im.example.com", "https://im.example.com")) {
		t.Fatalf("same-host origin should be allowed")
	}
	if !srv.checkWSOrigin(mkReq("im.example.com", "http://localhost:3000")) {
		t.Fatalf("localhost origin should be allowed")
	}
	if srv.checkWSOrigin(mkReq("im.example.com", "https://evil-attacker.example")) {
		t.Fatalf("untrusted third-party origin must be denied")
	}
}
