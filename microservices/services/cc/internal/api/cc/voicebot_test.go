package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/cc/internal/acd"
	"github.com/go-admin-kit/services/cc/internal/fsclient"
	"github.com/go-admin-kit/services/cc/internal/hub"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"github.com/go-admin-kit/services/cc/internal/voicebot"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func newVoicebotTestServer(t *testing.T, fsBase, aiBase, ticketBase string) (*Server, *gin.Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(
		&store.Call{}, &store.WebhookLog{}, &store.Agent{}, &store.Contact{},
		&store.CCACDQueue{}, &store.CCACDSkill{}, &store.CCACDAgentSkill{},
		&store.CCACDAgentCapacity{}, &store.CCACDQueueEvent{},
		&store.Voicebot{}, &store.VoicebotSession{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	st := store.NewWithDB(db)
	h := hub.New()
	fs := fsclient.New(fsBase, "test-fs-token")
	acdEng := acd.NewEngine(acd.EngineConfig{
		Store: st,
		State: acd.NewMemoryStateBackend(),
		FS:    fs,
		Hub:   h,
	})
	vbEng := voicebot.NewEngine(voicebot.EngineConfig{
		Store:  st,
		FS:     fs,
		Hub:    h,
		ACD:    acdEng,
		Agent:  voicebot.NewAgentClient(aiBase, "ai-internal-tok", nil),
		Ticket: voicebot.NewTicketClient(ticketBase, nil),
	})
	srv := &Server{
		Store:    st,
		FS:       fs,
		Secret:   "test-jwt-secret",
		Hub:      h,
		ACD:      acdEng,
		VoiceBot: vbEng,
	}
	r := gin.New()
	srv.RegisterRoutes(r)
	return srv, r
}

func TestVoicebotCRUDTurnsHandoffSessionsAndIsolation(t *testing.T) {
	var fsCalls []string
	fsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fsCalls = append(fsCalls, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/bot/speak"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "uuid": "u", "path": "/tmp/a.wav", "barge_in": true, "job_uuid": "j1"})
		case strings.HasSuffix(r.URL.Path, "/bot/interrupt"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "uuid": "u", "interrupted": true})
		case strings.HasSuffix(r.URL.Path, "/bot/handoff"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "uuid": "u", "queue_id": 1, "transferred": true})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}
	}))
	defer fsSrv.Close()

	aiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"type":"tool_result","tool_call":{"id":"t1","name":"knowledge_search","arguments":"{\"q\":\"pricing\"}","status":"done","result":"Pro plan is 99/mo","duration_ms":21}}`)
		_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"type":"delta","content":"专业版每月99元。"}`)
		_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"type":"done","content":"专业版每月99元。","model":"gpt-4o-mini"}`)
		fl.Flush()
	}))
	defer aiSrv.Close()

	ticketSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": map[string]any{"id": 4201}})
	}))
	defer ticketSrv.Close()

	srv, r := newVoicebotTestServer(t, fsSrv.URL, aiSrv.URL, ticketSrv.URL)

	// Seed an ACD queue for tenant 1
	q := &store.CCACDQueue{TenantID: 1, Name: "Support Queue", Code: "support_q", Enabled: true}
	if err := srv.Store.CreateACDQueue(context.Background(), q); err != nil {
		t.Fatalf("create queue: %v", err)
	}

	// 1. Create voicebot in tenant 1
	w := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/voicebots", map[string]any{
		"code":               "sales_ai",
		"name":               "Sales AI Voicebot",
		"agent_id":           12,
		"model_id":           3,
		"collection_id":      9,
		"system_prompt":      "Help callers with pricing",
		"greeting":           "您好，我是销售语音助手。",
		"asr_provider":       "funasr",
		"enable_tools":       true,
		"max_turns":          6,
		"silence_timeout_ms": 1000,
		"barge_in_enabled":   true,
		"handoff_queue_id":   q.ID,
		"handoff_keywords":   "转人工,human",
		"auto_create_ticket": true,
		"enabled":            true,
	}, "1", "11")
	if w.Code != http.StatusOK {
		t.Fatalf("create voicebot: %d %s", w.Code, w.Body.String())
	}
	var createResp struct {
		Data struct {
			Voicebot store.Voicebot `json:"voicebot"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &createResp)
	botID := createResp.Data.Voicebot.ID
	if botID == 0 || createResp.Data.Voicebot.Code != "sales_ai" || createResp.Data.Voicebot.ASRProvider != "funasr" {
		t.Fatalf("unexpected voicebot: %+v", createResp.Data.Voicebot)
	}

	// Duplicate code -> 409
	wDup := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/voicebots", map[string]any{"code": "sales_ai", "name": "Dup"}, "1", "11")
	if wDup.Code != http.StatusConflict {
		t.Fatalf("duplicate code status = %d, want 409", wDup.Code)
	}

	// Invalid asr_provider -> 400
	wBadASR := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/voicebots", map[string]any{"name": "Bad", "asr_provider": "invalid"}, "1", "11")
	if wBadASR.Code != http.StatusBadRequest {
		t.Fatalf("invalid asr_provider status = %d, want 400", wBadASR.Code)
	}

	// List voicebots scoped to tenant 1 vs tenant 2
	wListT1 := doAuthedCCReq(t, r, http.MethodGet, "/api/v1/cc/voicebots", nil, "1", "11")
	if wListT1.Code != http.StatusOK || !strings.Contains(wListT1.Body.String(), "Sales AI Voicebot") {
		t.Fatalf("list t1: %d %s", wListT1.Code, wListT1.Body.String())
	}
	wListT2 := doAuthedCCReq(t, r, http.MethodGet, "/api/v1/cc/voicebots", nil, "2", "22")
	if wListT2.Code != http.StatusOK || strings.Contains(wListT2.Body.String(), "Sales AI Voicebot") {
		t.Fatalf("tenant 2 saw tenant 1 voicebot: %s", wListT2.Body.String())
	}

	// Update voicebot
	wUpd := doAuthedCCReq(t, r, http.MethodPut, fmt.Sprintf("/api/v1/cc/voicebots/%d", botID), map[string]any{
		"name":      "Sales AI Voicebot v2",
		"max_turns": 8,
	}, "1", "11")
	if wUpd.Code != http.StatusOK || !strings.Contains(wUpd.Body.String(), "Sales AI Voicebot v2") {
		t.Fatalf("update voicebot: %d %s", wUpd.Code, wUpd.Body.String())
	}
	// Cross-tenant update -> 404
	wUpdT2 := doAuthedCCReq(t, r, http.MethodPut, fmt.Sprintf("/api/v1/cc/voicebots/%d", botID), map[string]any{"name": "hijack"}, "2", "22")
	if wUpdT2.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant update status = %d, want 404", wUpdT2.Code)
	}

	// 2. GET /calls/:uuid/voicebot/session returns HTTP 200 with session: null when none exists
	wNoSess := doAuthedCCReq(t, r, http.MethodGet, "/api/v1/cc/calls/sim-call-001/voicebot/session", nil, "1", "11")
	if wNoSess.Code != http.StatusOK {
		t.Fatalf("missing session status = %d, want 200 (not 404)", wNoSess.Code)
	}
	var nullSessResp struct {
		Data struct {
			Session *store.VoicebotSession `json:"session"`
		} `json:"data"`
	}
	_ = json.Unmarshal(wNoSess.Body.Bytes(), &nullSessResp)
	if nullSessResp.Data.Session != nil {
		t.Fatalf("expected null session, got %+v", nullSessResp.Data.Session)
	}

	// 3. Start call voicebot with simulated sim-call-... UUID
	wStart := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/calls/sim-call-001/voicebot/start", map[string]any{
		"bot_id":        botID,
		"caller_number": "13800138000",
	}, "1", "11")
	if wStart.Code != http.StatusOK {
		t.Fatalf("start voicebot: %d %s", wStart.Code, wStart.Body.String())
	}
	var startResp struct {
		Data struct {
			Session store.VoicebotSession `json:"session"`
		} `json:"data"`
	}
	_ = json.Unmarshal(wStart.Body.Bytes(), &startResp)
	sessID := startResp.Data.Session.ID
	if sessID == 0 || startResp.Data.Session.Status != "active" {
		t.Fatalf("unexpected start session: %+v", startResp.Data.Session)
	}

	// 4. Send interactive turn -> executes streaming LLM + tool call
	wTurn := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/calls/sim-call-001/voicebot/turn", map[string]any{
		"text": "请问专业版多少钱？",
	}, "1", "11")
	if wTurn.Code != http.StatusOK {
		t.Fatalf("turn voicebot: %d %s", wTurn.Code, wTurn.Body.String())
	}
	var turnResp struct {
		Data struct {
			Session   store.VoicebotSession    `json:"session"`
			Reply     string                   `json:"reply"`
			ToolCalls []store.VoicebotToolCall `json:"tool_calls"`
			HandedOff bool                     `json:"handed_off"`
		} `json:"data"`
	}
	_ = json.Unmarshal(wTurn.Body.Bytes(), &turnResp)
	if turnResp.Data.Reply != "专业版每月99元。" || len(turnResp.Data.ToolCalls) != 1 || turnResp.Data.HandedOff {
		t.Fatalf("unexpected turn response: %+v", turnResp.Data)
	}

	// 5. Handoff to ACD + auto ticket creation
	wHandoff := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/calls/sim-call-001/voicebot/handoff", map[string]any{
		"reason": "customer_requested",
	}, "1", "11")
	if wHandoff.Code != http.StatusOK {
		t.Fatalf("handoff voicebot: %d %s", wHandoff.Code, wHandoff.Body.String())
	}
	var handoffResp struct {
		Data struct {
			Session  store.VoicebotSession `json:"session"`
			TicketID uint64                `json:"ticket_id"`
			QueueID  uint64                `json:"queue_id"`
			Enqueued bool                  `json:"enqueued"`
		} `json:"data"`
	}
	_ = json.Unmarshal(wHandoff.Body.Bytes(), &handoffResp)
	if handoffResp.Data.TicketID != 4201 || handoffResp.Data.QueueID != q.ID || !handoffResp.Data.Enqueued || handoffResp.Data.Session.Status != "handed_off" {
		t.Fatalf("unexpected handoff response: %+v", handoffResp.Data)
	}

	// 6. GET call session & sessions list & detail
	wCallSess := doAuthedCCReq(t, r, http.MethodGet, "/api/v1/cc/calls/sim-call-001/voicebot/session", nil, "1", "11")
	if wCallSess.Code != http.StatusOK || !strings.Contains(wCallSess.Body.String(), "customer_requested") {
		t.Fatalf("get call session: %d %s", wCallSess.Code, wCallSess.Body.String())
	}
	// Cross-tenant GET call session returns null (never leaks tenant 1 session!)
	wCallSessT2 := doAuthedCCReq(t, r, http.MethodGet, "/api/v1/cc/calls/sim-call-001/voicebot/session", nil, "2", "22")
	var t2Sess struct {
		Data struct {
			Session *store.VoicebotSession `json:"session"`
		} `json:"data"`
	}
	_ = json.Unmarshal(wCallSessT2.Body.Bytes(), &t2Sess)
	if wCallSessT2.Code != http.StatusOK || t2Sess.Data.Session != nil {
		t.Fatalf("tenant 2 leaked session: %d %s", wCallSessT2.Code, wCallSessT2.Body.String())
	}

	wSessions := doAuthedCCReq(t, r, http.MethodGet, fmt.Sprintf("/api/v1/cc/voicebot/sessions?bot_id=%d&status=handed_off", botID), nil, "1", "11")
	if wSessions.Code != http.StatusOK || !strings.Contains(wSessions.Body.String(), "sim-call-001") {
		t.Fatalf("list sessions: %d %s", wSessions.Code, wSessions.Body.String())
	}
	wSessByID := doAuthedCCReq(t, r, http.MethodGet, fmt.Sprintf("/api/v1/cc/voicebot/sessions/%d", sessID), nil, "1", "11")
	if wSessByID.Code != http.StatusOK || !strings.Contains(wSessByID.Body.String(), "knowledge_search") {
		t.Fatalf("get session by id: %d %s", wSessByID.Code, wSessByID.Body.String())
	}
	wSessByIDT2 := doAuthedCCReq(t, r, http.MethodGet, fmt.Sprintf("/api/v1/cc/voicebot/sessions/%d", sessID), nil, "2", "22")
	if wSessByIDT2.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant session detail status = %d, want 404", wSessByIDT2.Code)
	}

	// 7. Start another session and verify call.hangup webhook automatically stops it
	const hangupCallUUID = "11111111-2222-3333-4444-555555555555"
	wStart2 := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/calls/"+hangupCallUUID+"/voicebot/start", map[string]any{"bot_id": botID}, "1", "11")
	if wStart2.Code != http.StatusOK {
		t.Fatalf("start second session: %d %s", wStart2.Code, wStart2.Body.String())
	}
	wHangup := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/webhook", map[string]any{
		"event": "call.hangup",
		"payload": map[string]any{
			"call_id":   hangupCallUUID,
			"tenant_id": 1,
			"direction": "inbound",
			"caller":    "13800009999",
			"cause":     "NORMAL_CLEARING",
		},
	}, "1", "11")
	if wHangup.Code != http.StatusOK {
		t.Fatalf("webhook hangup: %d %s", wHangup.Code, wHangup.Body.String())
	}
	if srv.VoiceBot.HasActiveSession(1, hangupCallUUID) {
		t.Fatal("call.hangup webhook should stop active voicebot session")
	}

	// 8. Start a third session and manually stop it via POST /stop
	wStart3 := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/calls/sim-call-003/voicebot/start", map[string]any{"bot_id": botID}, "1", "11")
	if wStart3.Code != http.StatusOK {
		t.Fatalf("start third session: %d %s", wStart3.Code, wStart3.Body.String())
	}
	wStop := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/calls/sim-call-003/voicebot/stop", map[string]any{"reason": "operator_stop"}, "1", "11")
	if wStop.Code != http.StatusOK || !strings.Contains(wStop.Body.String(), `"status":"completed"`) {
		t.Fatalf("stop voicebot: %d %s", wStop.Code, wStop.Body.String())
	}

	// 9. Delete voicebot
	wDel := doAuthedCCReq(t, r, http.MethodDelete, fmt.Sprintf("/api/v1/cc/voicebots/%d", botID), nil, "1", "11")
	if wDel.Code != http.StatusOK || !strings.Contains(wDel.Body.String(), `"deleted":true`) {
		t.Fatalf("delete voicebot: %d %s", wDel.Code, wDel.Body.String())
	}

	// 10. Direct fsclient BotSpeak / BotInterrupt / BotHandoff wire check
	fsc := fsclient.New(fsSrv.URL, "test-fs-token")
	bargeIn := true
	if spResp, err := fsc.BotSpeak(context.Background(), hangupCallUUID, fsclient.BotSpeakRequest{AudioPath: "/tmp/a.wav", BargeIn: &bargeIn}); err != nil || !spResp.OK {
		t.Fatalf("fsclient BotSpeak = (%+v, %v)", spResp, err)
	}
	if err := fsc.BotInterrupt(context.Background(), hangupCallUUID, true); err != nil {
		t.Fatalf("fsclient BotInterrupt = %v", err)
	}
	if hoResp, err := fsc.BotHandoff(context.Background(), hangupCallUUID, fsclient.BotHandoffRequest{QueueID: q.ID, Reason: "test"}); err != nil || !hoResp.Transferred {
		t.Fatalf("fsclient BotHandoff = (%+v, %v)", hoResp, err)
	}
}
