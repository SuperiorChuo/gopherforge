package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/cc/internal/acd"
	"github.com/go-admin-kit/services/cc/internal/dialer"
	"github.com/go-admin-kit/services/cc/internal/hub"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func newACDDialerTestServer(t *testing.T) (*Server, *gin.Engine) {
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
		&store.CCPrepaidHold{}, &store.CCSettlement{}, &store.CCRate{}, &store.CCRateVersion{},
		&store.CCRiskPolicy{}, &store.CCRiskListEntry{}, &store.CCRiskAttempt{},
		&store.CCCampaign{}, &store.CCCampaignLead{}, &store.CCAgentStatusLog{},
		&store.CCACDQueue{}, &store.CCACDSkill{}, &store.CCACDAgentSkill{},
		&store.CCACDAgentCapacity{}, &store.CCACDQueueEvent{}, &store.CCCallerIDPool{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	st := store.NewWithDB(db)
	h := hub.New()
	acdEng := acd.NewEngine(acd.EngineConfig{
		Store: st,
		State: acd.NewMemoryStateBackend(),
		Hub:   h,
	})
	dialerWrk := dialer.NewWorker(dialer.WorkerConfig{
		Store: st,
		ACD:   acdEng,
		Hub:   h,
	})
	srv := &Server{
		Store:  st,
		Secret: "test-jwt-secret",
		Hub:    h,
		ACD:    acdEng,
		Dialer: dialerWrk,
	}
	r := gin.New()
	srv.RegisterRoutes(r)
	return srv, r
}

func doAuthedCCReq(t *testing.T, r *gin.Engine, method, path string, body any, tenantID, userID string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Auth-User-ID", userID)
	req.Header.Set("X-Auth-Tenant-ID", tenantID)
	req.Header.Set("X-Auth-Permissions", "cc:read,cc:write")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestACDQueuesSkillsOmnichannelConflictAndTenantIsolation(t *testing.T) {
	srv, r := newACDDialerTestServer(t)
	ctx := context.Background()

	// Bind extension for user 11 in tenant 1
	if _, err := srv.Store.BindAgent(ctx, &store.Agent{TenantID: 1, UserID: 11, Extension: "1011", DisplayName: "Agent11"}); err != nil {
		t.Fatalf("bind agent: %v", err)
	}

	// 1. Create ACD queue in tenant 1
	w := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/acd/queues", map[string]any{
		"name":              "VIP Support",
		"code":              "vip_support",
		"strategy":          "sticky_first",
		"service_level_sec": 20,
		"max_wait_sec":      120,
		"ring_timeout_sec":  25,
		"wrap_up_sec":       15,
		"sticky_agent_days": 7,
		"overflow_action":   "voicemail",
		"moh_prompt":        "local_stream://moh",
	}, "1", "11")
	if w.Code != http.StatusOK {
		t.Fatalf("create queue: %d %s", w.Code, w.Body.String())
	}
	var qResp struct {
		Data store.CCACDQueue `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &qResp)
	qID := qResp.Data.ID
	if qID == 0 || qResp.Data.Strategy != "sticky_first" || qResp.Data.MOHPrompt != "local_stream://moh" {
		t.Fatalf("unexpected queue: %+v", qResp.Data)
	}

	// Duplicate code rejected with 409
	wDup := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/acd/queues", map[string]any{"name": "Dup", "code": "vip_support"}, "1", "11")
	if wDup.Code != http.StatusConflict {
		t.Fatalf("duplicate queue code status = %d, want 409", wDup.Code)
	}

	// Tenant 2 cannot see or modify tenant 1's queue (strict isolation!)
	wT2List := doAuthedCCReq(t, r, http.MethodGet, "/api/v1/cc/acd/queues", nil, "2", "22")
	var t2List struct {
		Data struct {
			List []store.CCACDQueue `json:"list"`
		} `json:"data"`
	}
	_ = json.Unmarshal(wT2List.Body.Bytes(), &t2List)
	if len(t2List.Data.List) != 0 {
		t.Fatalf("tenant 2 saw %d tenant 1 queues", len(t2List.Data.List))
	}
	wT2Upd := doAuthedCCReq(t, r, http.MethodPut, fmt.Sprintf("/api/v1/cc/acd/queues/%d", qID), map[string]any{"name": "Hijack"}, "2", "22")
	if wT2Upd.Code != http.StatusNotFound {
		t.Fatalf("tenant 2 update queue status = %d, want 404", wT2Upd.Code)
	}
	wT2Stats := doAuthedCCReq(t, r, http.MethodGet, fmt.Sprintf("/api/v1/cc/acd/queues/%d/stats", qID), nil, "2", "22")
	if wT2Stats.Code != http.StatusNotFound {
		t.Fatalf("tenant 2 queue stats status = %d, want 404", wT2Stats.Code)
	}

	// 2. Skills CRUD + Agent Skill Matrix + cross-tenant rejection
	wSk := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/acd/skills", map[string]any{"name": "Billing", "code": "billing"}, "1", "11")
	if wSk.Code != http.StatusOK {
		t.Fatalf("create skill: %d %s", wSk.Code, wSk.Body.String())
	}
	var skResp struct {
		Data store.CCACDSkill `json:"data"`
	}
	_ = json.Unmarshal(wSk.Body.Bytes(), &skResp)
	skillID := skResp.Data.ID

	// Tenant 2 cannot assign tenant 1's skill
	wCrossSk := doAuthedCCReq(t, r, http.MethodPut, "/api/v1/cc/acd/agents/22/skills", map[string]any{
		"skills": []map[string]any{{"skill_id": skillID, "proficiency": 8}},
	}, "2", "22")
	if wCrossSk.Code != http.StatusNotFound {
		t.Fatalf("tenant 2 assign tenant 1 skill status = %d, want 404", wCrossSk.Code)
	}

	// Tenant 1 assigns skill to agent 11
	wSetSk := doAuthedCCReq(t, r, http.MethodPut, "/api/v1/cc/acd/agents/11/skills", map[string]any{
		"skills": []map[string]any{{"skill_id": skillID, "proficiency": 9, "queue_id": qID, "priority": 1}},
	}, "1", "11")
	if wSetSk.Code != http.StatusOK {
		t.Fatalf("set agent skills: %d %s", wSetSk.Code, wSetSk.Body.String())
	}

	// 3. Omnichannel Unified Agent State & Slot Conflict (409)
	voiceBlocks := true
	maxVoice := 1
	maxIM := 2
	wState := doAuthedCCReq(t, r, http.MethodPut, "/api/v1/cc/acd/agents/me/state", map[string]any{
		"state":           "ready",
		"max_voice_slots": maxVoice,
		"max_im_slots":    maxIM,
		"voice_blocks_im": voiceBlocks,
	}, "1", "11")
	if wState.Code != http.StatusOK {
		t.Fatalf("update my state: %d %s", wState.Code, wState.Body.String())
	}

	// Acquire 1 voice slot -> succeeds, transitions to busy
	wV1 := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/acd/omnichannel/slot", map[string]any{
		"user_id": 11, "channel": "voice", "delta": 1,
	}, "1", "11")
	if wV1.Code != http.StatusOK {
		t.Fatalf("acquire voice slot #1: %d %s", wV1.Code, wV1.Body.String())
	}

	// Acquire 2nd voice slot -> 409 (exceeds max_voice_slots=1)
	wV2 := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/acd/omnichannel/slot", map[string]any{
		"user_id": 11, "channel": "voice", "delta": 1,
	}, "1", "11")
	if wV2.Code != http.StatusConflict {
		t.Fatalf("acquire voice slot #2 status = %d, want 409", wV2.Code)
	}

	// Acquire IM slot while voice_blocks_im=true & active_voice_slots=1 -> 409!
	wIMBlocked := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/acd/omnichannel/slot", map[string]any{
		"user_id": 11, "channel": "im", "delta": 1,
	}, "1", "11")
	if wIMBlocked.Code != http.StatusConflict {
		t.Fatalf("acquire IM while voice_blocks_im=true status = %d, want 409", wIMBlocked.Code)
	}

	// Disable voice_blocks_im -> now IM slot succeeds up to max_im_slots=2, 3rd returns 409
	voiceBlocksFalse := false
	_ = doAuthedCCReq(t, r, http.MethodPut, "/api/v1/cc/acd/agents/me/state", map[string]any{
		"state":           "busy",
		"voice_blocks_im": voiceBlocksFalse,
	}, "1", "11")
	if wIM1 := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/acd/omnichannel/slot", map[string]any{"user_id": 11, "channel": "im", "delta": 1}, "1", "11"); wIM1.Code != http.StatusOK {
		t.Fatalf("IM slot #1: %d %s", wIM1.Code, wIM1.Body.String())
	}
	if wIM2 := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/acd/omnichannel/slot", map[string]any{"user_id": 11, "channel": "im", "delta": 1}, "1", "11"); wIM2.Code != http.StatusOK {
		t.Fatalf("IM slot #2: %d %s", wIM2.Code, wIM2.Body.String())
	}
	if wIM3 := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/acd/omnichannel/slot", map[string]any{"user_id": 11, "channel": "im", "delta": 1}, "1", "11"); wIM3.Code != http.StatusConflict {
		t.Fatalf("IM slot #3 status = %d, want 409", wIM3.Code)
	}

	// Release voice slot -> agent returns to ready
	if wRel := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/acd/omnichannel/slot", map[string]any{"user_id": 11, "channel": "voice", "delta": -1}, "1", "11"); wRel.Code != http.StatusOK {
		t.Fatalf("release voice slot: %d %s", wRel.Code, wRel.Body.String())
	}

	// 4. Enqueue call & verify Wallboard + Stats + Webhook Hangup Wrap-Up
	wEnq := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/acd/enqueue", map[string]any{
		"call_id": "acd-call-100", "queue_id": qID, "caller_number": "13800138000", "vip": true,
	}, "1", "11")
	if wEnq.Code != http.StatusOK {
		t.Fatalf("enqueue: %d %s", wEnq.Code, wEnq.Body.String())
	}
	wWall := doAuthedCCReq(t, r, http.MethodGet, "/api/v1/cc/acd/wallboard", nil, "1", "11")
	if wWall.Code != http.StatusOK {
		t.Fatalf("wallboard: %d %s", wWall.Code, wWall.Body.String())
	}
	var wallResp struct {
		Data struct {
			Queues  []acd.AcdQueueStats `json:"queues"`
			Summary acd.WallboardSummary `json:"summary"`
		} `json:"data"`
	}
	_ = json.Unmarshal(wWall.Body.Bytes(), &wallResp)
	if wallResp.Data.Summary.TotalWaiting != 1 || len(wallResp.Data.Queues) != 1 || wallResp.Data.Queues[0].QueueName != "VIP Support" {
		t.Fatalf("unexpected wallboard: %+v", wallResp.Data)
	}

	// Dispatch via tick & trigger real call.hangup webhook -> agent transitions to wrap_up!
	srv.ACD.RunTick(ctx)
	hangupBody := envelope("call.hangup", "acd-call-100", map[string]any{
		"tenant_id": float64(1), "agent_ext": "1011", "cause": "NORMAL_CLEARING", "duration_sec": float64(30),
	})
	if wWH := postWebhook(r, hangupBody, ""); wWH.Code != http.StatusOK {
		t.Fatalf("hangup webhook: %d %s", wWH.Code, wWH.Body.String())
	}
	capAfter, err := srv.Store.GetACDAgentCapacity(ctx, 1, 11)
	if err != nil || capAfter.State != "wrap_up" {
		t.Fatalf("agent after webhook hangup = %+v (want wrap_up), err=%v", capAfter, err)
	}

	// 5. Caller-ID Pool CRUD & Dialer Start/Pause/Stats + cross-tenant isolation
	wCID := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/caller-ids", map[string]any{
		"number": "01088880001", "label": "Beijing Line", "gateway_name": "gw-bj", "daily_limit": 300, "cooldown_sec": 30, "weight": 20,
	}, "1", "11")
	if wCID.Code != http.StatusOK {
		t.Fatalf("create caller id: %d %s", wCID.Code, wCID.Body.String())
	}
	var cidResp struct {
		Data store.CCCallerIDPool `json:"data"`
	}
	_ = json.Unmarshal(wCID.Body.Bytes(), &cidResp)
	if cidResp.Data.GatewayName != "gw-bj" {
		t.Fatalf("caller id gateway_name = %q", cidResp.Data.GatewayName)
	}
	if wCIDT2 := doAuthedCCReq(t, r, http.MethodDelete, fmt.Sprintf("/api/v1/cc/caller-ids/%d", cidResp.Data.ID), nil, "2", "22"); wCIDT2.Code != http.StatusNotFound {
		t.Fatalf("tenant 2 delete caller id status = %d, want 404", wCIDT2.Code)
	}

	// Create predictive campaign & control dialer
	wCamp := doAuthedCCReq(t, r, http.MethodPost, "/api/v1/cc/campaigns", map[string]any{
		"name": "Predictive Sales", "status": "draft", "dial_mode": "predictive",
		"acd_queue_id": qID, "max_concurrency": 20, "pacing_ratio": 2.0,
		"target_abandon_rate": 3.0, "enable_amd": true,
		"call_window_start": "09:00", "call_window_end": "20:00",
		"max_attempts_per_lead": 3, "retry_interval_min": 20,
	}, "1", "11")
	if wCamp.Code != http.StatusOK {
		t.Fatalf("create campaign: %d %s", wCamp.Code, wCamp.Body.String())
	}
	var campResp struct {
		Data store.CCCampaign `json:"data"`
	}
	_ = json.Unmarshal(wCamp.Body.Bytes(), &campResp)
	campID := campResp.Data.ID

	if wStart := doAuthedCCReq(t, r, http.MethodPost, fmt.Sprintf("/api/v1/cc/campaigns/%d/dialer/start", campID), nil, "1", "11"); wStart.Code != http.StatusOK {
		t.Fatalf("start dialer: %d %s", wStart.Code, wStart.Body.String())
	}
	wStats := doAuthedCCReq(t, r, http.MethodGet, fmt.Sprintf("/api/v1/cc/campaigns/%d/dialer/stats", campID), nil, "1", "11")
	if wStats.Code != http.StatusOK {
		t.Fatalf("dialer stats: %d %s", wStats.Code, wStats.Body.String())
	}
	var statsResp struct {
		Data dialer.DialerPacingStats `json:"data"`
	}
	_ = json.Unmarshal(wStats.Body.Bytes(), &statsResp)
	if !statsResp.Data.Running || statsResp.Data.DialMode != "predictive" || statsResp.Data.TargetAbandonRate != 3.0 {
		t.Fatalf("unexpected dialer stats: %+v", statsResp.Data)
	}
	if wT2Dialer := doAuthedCCReq(t, r, http.MethodPost, fmt.Sprintf("/api/v1/cc/campaigns/%d/dialer/pause", campID), nil, "2", "22"); wT2Dialer.Code != http.StatusNotFound {
		t.Fatalf("tenant 2 pause dialer status = %d, want 404", wT2Dialer.Code)
	}
	if wPause := doAuthedCCReq(t, r, http.MethodPost, fmt.Sprintf("/api/v1/cc/campaigns/%d/dialer/pause", campID), nil, "1", "11"); wPause.Code != http.StatusOK {
		t.Fatalf("pause dialer: %d %s", wPause.Code, wPause.Body.String())
	}

	// Clean up queue/skill/caller-id via DELETE and verify {deleted: true}
	for _, p := range []string{
		fmt.Sprintf("/api/v1/cc/acd/queues/%d", qID),
		fmt.Sprintf("/api/v1/cc/acd/skills/%d", skillID),
		fmt.Sprintf("/api/v1/cc/caller-ids/%d", cidResp.Data.ID),
	} {
		wd := doAuthedCCReq(t, r, http.MethodDelete, p, nil, "1", "11")
		if wd.Code != http.StatusOK {
			t.Fatalf("DELETE %s: %d %s", p, wd.Code, wd.Body.String())
		}
	}
	_ = time.Now()
}
