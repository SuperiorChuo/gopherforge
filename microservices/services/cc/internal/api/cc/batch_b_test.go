package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/cc/internal/config"
	"github.com/go-admin-kit/services/cc/internal/fsclient"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"gorm.io/gorm"
)

func TestRateCRUDRestrictedToPlatformAdmin(t *testing.T) {
	srv, r := newBillingAdminServer(t)
	r.GET("/api/v1/cc/billing/rates", srv.ListRates)
	r.POST("/api/v1/cc/billing/rates", srv.UpsertRate)
	r.DELETE("/api/v1/cc/billing/rates/:id", srv.DeleteRate)

	// Non-platform tenant cannot create or delete rates (prevents self-zeroing billing bypass).
	if w := doAs(r, 2, http.MethodPost, "/api/v1/cc/billing/rates", `{"prefix":"1","name":"手机","rate_per_min":0,"billing_step":60}`); w.Code != http.StatusForbidden {
		t.Fatalf("tenant2 upsert rate = %d, want 403", w.Code)
	}
	if w := doAs(r, 1, http.MethodPost, "/api/v1/cc/billing/rates", `{"prefix":"1","name":"手机","rate_per_min":0,"billing_step":60}`); w.Code != http.StatusForbidden {
		t.Fatalf("tenant1 non-admin upsert rate = %d, want 403", w.Code)
	}

	// Platform admin creates a rate for tenant 2.
	w := doAsPlatformAdmin(r, 1, http.MethodPost, "/api/v1/cc/billing/rates", `{"tenant_id":2,"prefix":"1","name":"手机","rate_per_min":60,"billing_step":60,"connect_fee":20}`)
	if w.Code != http.StatusOK {
		t.Fatalf("platform admin upsert rate = %d body=%s", w.Code, w.Body.String())
	}
	var created struct {
		Data store.CCRate `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	if created.Data.ID == 0 || created.Data.TenantID != 2 {
		t.Fatalf("created rate = %+v", created.Data)
	}

	// Tenant 2 can still read its own rates.
	if w := doAs(r, 2, http.MethodGet, "/api/v1/cc/billing/rates", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"connect_fee":20`) {
		t.Fatalf("tenant2 list rates = %d body=%s", w.Code, w.Body.String())
	}

	// Tenant 2 cannot delete its rate.
	rateID := strconv.FormatUint(created.Data.ID, 10)
	if w := doAs(r, 2, http.MethodDelete, "/api/v1/cc/billing/rates/"+rateID, ""); w.Code != http.StatusForbidden {
		t.Fatalf("tenant2 delete rate = %d, want 403", w.Code)
	}

	// Platform admin can delete tenant 2's rate.
	if w := doAsPlatformAdmin(r, 1, http.MethodDelete, "/api/v1/cc/billing/rates/"+rateID+"?tenant_id=2", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"deleted":true`) {
		t.Fatalf("platform admin delete rate = %d body=%s", w.Code, w.Body.String())
	}
}

func TestPrepaidQuotaAndConcurrentOriginateReservation(t *testing.T) {
	var eoaReceived string
	var mu sync.Mutex
	var fsHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/calls/originate" {
			fsHits.Add(1)
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			eoaReceived, _ = body["execute_on_answer"].(string)
			mu.Unlock()
			time.Sleep(40 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"queued":true,"reply":"+OK Job-UUID: j-prepaid"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer upstream.Close()

	r := newFSTestRouter(t, upstream.URL)
	srv := fsTestSrv
	if sqlDB, err := srv.Store.DB().DB(); err == nil {
		// SQLite ":memory:" creates a separate empty DB per pooled connection; pin to 1 conn for concurrent goroutines.
		sqlDB.SetMaxOpenConns(1)
	}
	ctx := context.Background()

	// Seed agent ext 2001 for tenant 2, rate: 60 fen/min, 60s step, 20 fen connect fee -> min 1-step cost = 80 fen!
	if _, err := srv.Store.BindAgent(ctx, &store.Agent{TenantID: 2, UserID: 9, Extension: "2001"}); err != nil {
		t.Fatalf("bind agent: %v", err)
	}
	if _, err := srv.Store.UpsertRate(ctx, &store.CCRate{
		TenantID: 2, Prefix: "138", Name: "mobile", RatePerMin: 60, BillingStep: 60, ConnectFee: 20,
	}); err != nil {
		t.Fatalf("seed rate: %v", err)
	}

	// Balance = 50 fen < 80 fen (connect_fee 20 + 1-step 60) -> MUST reject with 402!
	if _, err := srv.Store.Recharge(ctx, 2, 50, 1, "low"); err != nil {
		t.Fatalf("recharge: %v", err)
	}
	w := httptest.NewRecorder()
	req := asTenantAgent(httptest.NewRequest(http.MethodPost, "/api/v1/cc/fs/originate",
		strings.NewReader(`{"from_ext":"2001","to":"13800138000"}`)), "2")
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusPaymentRequired {
		t.Fatalf("balance=50 < minCost=80: status = %d, want 402; body=%s", w.Code, w.Body.String())
	}

	// Add 50 fen -> Balance = 100 fen: affords exactly 1 step (60s, cost 80 <= 100; 120s would cost 140 > 100).
	if _, err := srv.Store.Recharge(ctx, 2, 50, 1, "topup"); err != nil {
		t.Fatalf("recharge: %v", err)
	}

	// Fire 2 concurrent originations: only 1 may pass (reserves 80), 2nd sees avail=20 < 80 -> 402!
	var wg sync.WaitGroup
	codes := make([]int, 2)
	start := make(chan struct{})
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			rec := httptest.NewRecorder()
			q := asTenantAgent(httptest.NewRequest(http.MethodPost, "/api/v1/cc/fs/originate",
				strings.NewReader(`{"from_ext":"2001","to":"13800138000"}`)), "2")
			q.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(rec, q)
			codes[idx] = rec.Code
		}(i)
	}
	close(start)
	wg.Wait()

	okCount, payReqCount := 0, 0
	for _, code := range codes {
		switch code {
		case http.StatusOK:
			okCount++
		case http.StatusPaymentRequired:
			payReqCount++
		}
	}
	if okCount != 1 || payReqCount != 1 {
		t.Fatalf("concurrent originate codes = %v, want one 200 and one 402", codes)
	}
	if fsHits.Load() != 1 {
		t.Fatalf("FS hits = %d, want 1", fsHits.Load())
	}
	mu.Lock()
	gotEOA := eoaReceived
	mu.Unlock()
	if gotEOA != "sched_hangup +60 alloted_timeout" {
		t.Fatalf("execute_on_answer = %q, want sched_hangup +60 alloted_timeout", gotEOA)
	}
}

func TestVoiceNotifyPrepaidBalanceAndPromptCleanup(t *testing.T) {
	var deletedPrompts []string
	var mu sync.Mutex
	fsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/prompts":
			oldTime := time.Now().Add(-2 * time.Hour).Format(time.RFC3339)
			_, _ = w.Write([]byte(`{"list":[{"name":"vn999.wav","modified_at":"` + oldTime + `"},{"name":"welcome.wav","modified_at":"` + oldTime + `"}]}`))
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1/prompts/"):
			mu.Lock()
			deletedPrompts = append(deletedPrompts, strings.TrimPrefix(r.URL.Path, "/v1/prompts/"))
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer fsSrv.Close()

	r, srv := newVoiceRouter(t)
	srv.FS = fsclient.New(fsSrv.URL, "tok")
	ctx := context.Background()

	// Seed paid rate for tenant 2: 60 fen/min, 60s step, 20 fen connect fee.
	if _, err := srv.Store.UpsertRate(ctx, &store.CCRate{
		TenantID: 2, Prefix: "138", Name: "mobile", RatePerMin: 60, BillingStep: 60, ConnectFee: 20,
	}); err != nil {
		t.Fatalf("seed rate: %v", err)
	}

	// Balance=0 -> voice notify enqueue rejected with 402!
	w := httptest.NewRecorder()
	req := asTenantAgent(httptest.NewRequest(http.MethodPost, "/api/v1/cc/voice",
		strings.NewReader(`{"to":"13800138000","text":"欠费测试"}`)), "2")
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusPaymentRequired {
		t.Fatalf("voice notify with 0 balance: code=%d, want 402; body=%s", w.Code, w.Body.String())
	}

	// Top up to 100 fen -> enqueue succeeds.
	if _, err := srv.Store.Recharge(ctx, 2, 100, 1, "topup"); err != nil {
		t.Fatalf("recharge: %v", err)
	}
	w = httptest.NewRecorder()
	req = asTenantAgent(httptest.NewRequest(http.MethodPost, "/api/v1/cc/voice",
		strings.NewReader(`{"to":"13800138000","text":"余额充足通知"}`)), "2")
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("voice notify funded: code=%d body=%s", w.Code, w.Body.String())
	}

	// Seed a terminal voice notify still referencing vn55.wav + test stale orphan vn999.wav sweep.
	j := &store.CCVoiceNotify{TenantID: 2, To: "13800138000", Text: "done"}
	if err := srv.Store.CreateVoiceNotify(ctx, j); err != nil {
		t.Fatalf("seed terminal job: %v", err)
	}
	_ = srv.Store.FinishVoiceNotify(ctx, j.ID, "completed", "vn55.wav", "+OK", "")

	srv.cleanupStaleVoicePrompts(ctx, time.Hour)

	mu.Lock()
	deleted := append([]string(nil), deletedPrompts...)
	mu.Unlock()
	joined := strings.Join(deleted, ",")
	if !strings.Contains(joined, "vn55.wav") || !strings.Contains(joined, "vn999.wav") {
		t.Fatalf("deleted prompts = %v, want vn55.wav and vn999.wav", deleted)
	}
	if strings.Contains(joined, "welcome.wav") {
		t.Fatalf("non-voice prompt welcome.wav must not be deleted: %v", deleted)
	}
	gotJob, _ := srv.Store.GetVoiceNotify(ctx, 2, j.ID)
	if gotJob.PromptFile != "" {
		t.Fatalf("prompt_file not cleared after cleanup: %q", gotJob.PromptFile)
	}
}

func TestInternalRiskCheckPrepaidMaxDuration(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&store.CCRate{}, &store.CCPrepaidHold{}, &store.CCBillingAccount{}, &store.CCAccountTxn{}, &store.CCRiskPolicy{}, &store.CCRiskListEntry{}, &store.CCRiskAttempt{}, &store.Agent{}); err != nil {
		t.Fatal(err)
	}
	srv := &Server{Store: store.NewWithDB(db), WebhookSecret: "s3cret"}
	r := gin.New()
	r.POST("/api/v1/cc/internal/risk-check", srv.InternalRiskCheck)

	ctx := context.Background()
	_, _ = srv.Store.BindAgent(ctx, &store.Agent{TenantID: 3, UserID: 30, Extension: "3001"})
	_, _ = srv.Store.UpsertRate(ctx, &store.CCRate{TenantID: 3, Prefix: "139", RatePerMin: 60, BillingStep: 60, ConnectFee: 20})
	_, _ = srv.Store.Recharge(ctx, 3, 50, 1, "low")

	body := `{"from_ext":"3001","to":"13900139000"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/cc/internal/risk-check", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CC-Signature", sign("s3cret", []byte(body)))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusPaymentRequired {
		t.Fatalf("low balance risk-check = %d, want 402; body=%s", w.Code, w.Body.String())
	}

	_, _ = srv.Store.Recharge(ctx, 3, 100, 1, "funded") // total 150 -> 20 connect + 2*60 = 140 <= 150 -> 120s
	req = httptest.NewRequest(http.MethodPost, "/api/v1/cc/internal/risk-check", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CC-Signature", sign("s3cret", []byte(body)))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("funded risk-check = %d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"max_duration":120`) || !strings.Contains(w.Body.String(), `"tenant_id":3`) {
		t.Fatalf("expected max_duration:120 and tenant_id:3, got %s", w.Body.String())
	}
	var legacy store.CCPrepaidHold
	if err := db.Where("tenant_id = ?", 3).Take(&legacy).Error; err != nil || legacy.ExpiresAt.After(time.Now().Add(prepaidRingGrace)) {
		t.Fatalf("old client hold expiry: %+v %v", legacy, err)
	}
	if _, err := srv.Store.Recharge(ctx, 3, 1000, 1, "same-channel retry"); err != nil {
		t.Fatal(err)
	}
	keyed := `{"from_ext":"3001","to":"13900139000","call_id":"550e8400-e29b-41d4-a716-446655440000"}`
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/cc/internal/risk-check", strings.NewReader(keyed))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CC-Signature", sign("s3cret", []byte(keyed)))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	var attempts int64
	if err := db.Model(&store.CCRiskAttempt{}).Where("tenant_id = ?", 3).Count(&attempts).Error; err != nil || attempts != 2 {
		t.Fatalf("risk attempts=%d want old and keyed once: %v", attempts, err)
	}

}

func TestQCLLMEndToEndWithSystemSettingsAIProviderAndFailJobJSONB(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	type sysRow struct {
		SettingKey string         `gorm:"column:setting_key;primaryKey"`
		ValueJSON  map[string]any `gorm:"column:value_json;type:json;serializer:json"`
	}
	if err := db.Table("system_settings").AutoMigrate(&sysRow{}); err != nil {
		t.Fatal(err)
	}
	type tenantRow struct {
		TenantID   uint64         `gorm:"column:tenant_id;primaryKey"`
		SettingKey string         `gorm:"column:setting_key;primaryKey"`
		ValueJSON  map[string]any `gorm:"column:value_json;type:json;serializer:json"`
	}
	if err := db.Table("tenant_settings").AutoMigrate(&tenantRow{}); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&store.Call{}, &store.CCTranscript{}, &store.CCQcKeyword{}, &store.CCQcResult{}, &store.CCTranscribeJob{}); err != nil {
		t.Fatal(err)
	}

	var sawInternalToken bool
	openAISrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Internal-Token") != "" {
			sawInternalToken = true
		}
		if r.Header.Get("Authorization") != "Bearer sk-real-openai" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"llm_score\":88,\"summary\":\"OpenAI 质检通过\",\"sentiment\":\"positive\",\"compliance_issues\":[],\"highlights\":[\"清晰\"]}"}}]}`))
	}))
	defer openAISrv.Close()

	anthropicSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/v1/messages") || r.Header.Get("x-api-key") != "sk-ant-t2" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"{\"llm_score\":90,\"summary\":\"Anthropic 质检通过\",\"sentiment\":\"positive\",\"compliance_issues\":[],\"highlights\":[\"专业\"]}"}]}`))
	}))
	defer anthropicSrv.Close()

	_ = db.Table("system_settings").Create(&sysRow{
		SettingKey: config.AIProviderSettingKey,
		ValueJSON: map[string]any{
			"provider":   "openai",
			"base_url":   openAISrv.URL + "/v1",
			"api_key":    "sk-real-openai",
			"chat_model": "gpt-4o-mini",
		},
	}).Error
	_ = db.Table("tenant_settings").Create(&tenantRow{
		TenantID:   2,
		SettingKey: config.AIProviderSettingKey,
		ValueJSON: map[string]any{
			"provider":   "anthropic",
			"base_url":   anthropicSrv.URL,
			"api_key":    "sk-ant-t2",
			"chat_model": "claude-3-5-haiku-latest",
		},
	}).Error

	st := store.NewWithDB(db)
	srv := &Server{
		Store: st,
		QCLLM: config.NewQCLLMReader(db, config.QCLLMSettings{}, config.QCLLMSettings{}),
	}

	// Tenant 1 uses system_settings ai.provider (OpenAI) without bogus X-Internal-Token.
	score1, _, err := srv.runQcWithSegments(context.Background(), 1, "11111111-1111-1111-1111-111111111112", "您好，很高兴为您服务", "[]")
	if err != nil {
		t.Fatalf("tenant1 qc: %v", err)
	}
	if sawInternalToken {
		t.Fatal("qc llm must not send X-Internal-Token header to LLM providers")
	}
	if score1 != 94 { // (100 + 88) / 2
		t.Fatalf("tenant1 score = %d, want 94", score1)
	}

	// Tenant 2 uses tenant_settings ai.provider (Anthropic).
	score2, _, err := srv.runQcWithSegments(context.Background(), 2, "22222222-2222-2222-2222-222222222223", "您好，请问有什么可以帮您", "[]")
	if err != nil {
		t.Fatalf("tenant2 qc: %v", err)
	}
	if score2 != 95 { // (100 + 90) / 2
		t.Fatalf("tenant2 score = %d, want 95", score2)
	}

	// failJob must persist Segments: "[]" (valid PG jsonb) on terminal failure.
	job, _, err := st.EnqueueTranscribeJob(context.Background(), 1, "33333333-3333-3333-3333-333333333333", "a.wav", 1, 1, 100)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	claimed, err := st.ClaimTranscribeJob(context.Background())
	if err != nil || claimed == nil {
		t.Fatalf("claim: %v", err)
	}
	_ = srv.failJob(context.Background(), claimed, errors.New("ASR 模拟失败："+strings.Repeat("中", 400)))
	tr, err := st.GetTranscript(context.Background(), 1, job.CallID)
	if err != nil {
		t.Fatalf("GetTranscript after failJob: %v", err)
	}
	if tr.Segments != "[]" {
		t.Fatalf("failJob transcript Segments = %q, want []", tr.Segments)
	}
}

func TestFSRecordingsPaginationAndBeyond1000(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/recordings" {
			_, _ = w.Write([]byte(`{"total":3,"list":[{"name":"rec_old.wav","size":100},{"name":"rec_new.wav","size":200},{"name":"rec_other.wav","size":300}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer upstream.Close()

	r := newFSTestRouter(t, upstream.URL)
	srv := fsTestSrv

	// Seed 1020 calls for tenant 2 so rec_old.wav is beyond the old 1000-row hard limit.
	calls := make([]store.Call, 0, 1021)
	calls = append(calls, store.Call{TenantID: 2, CallID: "c-old", Status: "hangup", Recording: "/rec/rec_old.wav"})
	for i := 1; i <= 1018; i++ {
		calls = append(calls, store.Call{TenantID: 2, CallID: fmt.Sprintf("c-mid-%d", i), Status: "hangup", Recording: fmt.Sprintf("/rec/mid_%d.wav", i)})
	}
	calls = append(calls, store.Call{TenantID: 2, CallID: "c-new", Status: "hangup", Recording: "/rec/rec_new.wav"})
	calls = append(calls, store.Call{TenantID: 3, CallID: "c-other", Status: "hangup", Recording: "/rec/rec_other.wav"})
	if err := srv.Store.DB().CreateInBatches(&calls, 100).Error; err != nil {
		t.Fatalf("seed calls: %v", err)
	}

	// Page 1, page_size 1 -> returns 1 item, total 2, and excludes rec_other.wav.
	w := httptest.NewRecorder()
	r.ServeHTTP(w, asTenantAgent(httptest.NewRequest(http.MethodGet, "/api/v1/cc/fs/recordings?page=1&page_size=1", nil), "2"))
	if w.Code != http.StatusOK {
		t.Fatalf("page1 code=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"rec_old.wav"`) || !strings.Contains(w.Body.String(), `"total":2`) || strings.Contains(w.Body.String(), "rec_other.wav") {
		t.Fatalf("page1 body wrong: %s", w.Body.String())
	}

	// Page 2, page_size 1 -> returns rec_new.wav.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, asTenantAgent(httptest.NewRequest(http.MethodGet, "/api/v1/cc/fs/recordings?page=2&page_size=1", nil), "2"))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"rec_new.wav"`) {
		t.Fatalf("page2 body wrong: %s", w.Body.String())
	}
}
