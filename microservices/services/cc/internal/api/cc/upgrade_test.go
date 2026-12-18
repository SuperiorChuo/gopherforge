package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newUpgradeTestServer(t *testing.T) (*Server, *gin.Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(
		&store.Call{}, &store.WebhookLog{}, &store.Agent{}, &store.Contact{},
		&store.CCTranscript{}, &store.CCQcKeyword{}, &store.CCQcResult{}, &store.CCTranscribeJob{},
		&store.CCCampaign{}, &store.CCCampaignLead{}, &store.CCAgentStatusLog{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	srv := &Server{Store: store.NewWithDB(db), Secret: "test-jwt-secret"}
	r := gin.New()
	r.GET("/api/v1/cc/calls", srv.ListCalls)
	r.PUT("/api/v1/cc/calls/:call_id/wrap-up", srv.SaveCallWrapUp)
	r.POST("/api/v1/cc/agents/status-log", srv.RecordAgentStatusLog)
	r.GET("/api/v1/cc/qc/results", srv.QcResults)
	r.POST("/api/v1/cc/qc/results/:call_id/review", srv.QcReview)
	r.POST("/api/v1/cc/qc/results/:call_id/appeal", srv.QcAppeal)
	r.GET("/api/v1/cc/campaigns", srv.ListCampaigns)
	r.POST("/api/v1/cc/campaigns", srv.CreateCampaign)
	r.PUT("/api/v1/cc/campaigns/:id", srv.UpdateCampaign)
	r.DELETE("/api/v1/cc/campaigns/:id", srv.DeleteCampaign)
	r.GET("/api/v1/cc/campaigns/:id/leads", srv.ListCampaignLeads)
	r.POST("/api/v1/cc/campaigns/:id/leads/import", srv.ImportCampaignLeads)
	r.POST("/api/v1/cc/campaigns/:id/next-lead", srv.ClaimNextCampaignLead)
	r.POST("/api/v1/cc/campaigns/:id/leads/:lead_id/outcome", srv.RecordCampaignLeadOutcome)
	r.GET("/api/v1/cc/reports/overview", srv.ReportsOverview)
	return srv, r
}

func doCCReq(t *testing.T, r *gin.Engine, method, path string, body any, tenantID string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Auth-User-ID", "7")
	req.Header.Set("X-Auth-Tenant-ID", tenantID)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestCallWrapUpAndFilter(t *testing.T) {
	srv, r := newUpgradeTestServer(t)
	now := time.Now()
	if err := srv.Store.DB().Create(&store.Call{
		TenantID: 1, CallID: "call-wu-001", Direction: "inbound", Caller: "13800138000",
		Callee: "1001", AgentExt: "1001", Status: "hangup", DurationSec: 120, StartedAt: &now,
	}).Error; err != nil {
		t.Fatal(err)
	}

	// 保存话后小结
	w := doCCReq(t, r, http.MethodPut, "/api/v1/cc/calls/call-wu-001/wrap-up", map[string]any{
		"disposition":  "sales_lead",
		"wrap_up_note": "客户询问年度套餐折扣，需明日 10 点回访",
		"tags":         []string{"VIP", "续费咨询", "VIP"},
		"callback_at":  now.Add(24 * time.Hour).Format(time.RFC3339),
	}, "1")
	if w.Code != http.StatusOK {
		t.Fatalf("wrap-up: status=%d body=%s", w.Code, w.Body.String())
	}

	// 跨租户写入隔离 -> 404
	w2 := doCCReq(t, r, http.MethodPut, "/api/v1/cc/calls/call-wu-001/wrap-up", map[string]any{
		"disposition": "resolved",
	}, "2")
	if w2.Code != http.StatusNotFound {
		t.Fatalf("expected 404 across tenant, got %d", w2.Code)
	}

	// 按 disposition 筛选
	w3 := doCCReq(t, r, http.MethodGet, "/api/v1/cc/calls?disposition=sales_lead", nil, "1")
	if w3.Code != http.StatusOK {
		t.Fatalf("filter calls: %d %s", w3.Code, w3.Body.String())
	}
	var res struct {
		Data struct {
			List  []store.Call `json:"list"`
			Total int64        `json:"total"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w3.Body.Bytes(), &res)
	if res.Data.Total != 1 || res.Data.List[0].Disposition != "sales_lead" || res.Data.List[0].TagsJSON != `["VIP","续费咨询"]` {
		t.Fatalf("unexpected wrapped call: %+v", res.Data)
	}
}

func TestOutboundCampaignFullLifecycle(t *testing.T) {
	_, r := newUpgradeTestServer(t)

	// 1. 创建运行中的外呼批次
	w := doCCReq(t, r, http.MethodPost, "/api/v1/cc/campaigns", map[string]any{
		"name":       "Q4 续费回访批次",
		"script":     "您好，这里是客户成功团队，提醒您的套餐将于月底到期。",
		"caller_ext": "1001",
		"status":     "running",
	}, "1")
	if w.Code != http.StatusOK {
		t.Fatalf("create campaign: %d %s", w.Code, w.Body.String())
	}
	var cResp struct {
		Data store.CCCampaign `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &cResp)
	cid := cResp.Data.ID

	// 2. 批量导入 3 条（含 1 条重复） -> inserted=2, skipped=1
	w = doCCReq(t, r, http.MethodPost, fmt.Sprintf("/api/v1/cc/campaigns/%d/leads/import", cid), map[string]any{
		"leads": []map[string]any{
			{"phone": "13800001111", "customer_name": "王总", "extra_note": "高价值"},
			{"phone": "13800002222", "customer_name": "李经理"},
			{"phone": "13800001111", "customer_name": "重复号"},
		},
	}, "1")
	if w.Code != http.StatusOK {
		t.Fatalf("import leads: %d %s", w.Code, w.Body.String())
	}
	var impResp struct {
		Data struct {
			Inserted int `json:"inserted"`
			Skipped  int `json:"skipped"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &impResp)
	if impResp.Data.Inserted != 2 || impResp.Data.Skipped != 1 {
		t.Fatalf("unexpected import counts: %+v", impResp.Data)
	}

	// 3. 领取第 1 条线索并回写已接通
	w = doCCReq(t, r, http.MethodPost, fmt.Sprintf("/api/v1/cc/campaigns/%d/next-lead", cid), map[string]any{"agent_ext": "1001"}, "1")
	if w.Code != http.StatusOK {
		t.Fatalf("claim lead 1: %d %s", w.Code, w.Body.String())
	}
	var claim1 struct {
		Data struct {
			Lead   store.CCCampaignLead `json:"lead"`
			Script string               `json:"script"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &claim1)
	if claim1.Data.Lead.Phone != "13800001111" || claim1.Data.Lead.Attempts != 1 || claim1.Data.Script == "" {
		t.Fatalf("unexpected lead 1: %+v", claim1.Data)
	}
	w = doCCReq(t, r, http.MethodPost, fmt.Sprintf("/api/v1/cc/campaigns/%d/leads/%d/outcome", cid, claim1.Data.Lead.ID), map[string]any{
		"status": "connected", "disposition": "sales_lead", "remark": "已约定续费报价",
	}, "1")
	if w.Code != http.StatusOK {
		t.Fatalf("outcome 1: %d %s", w.Code, w.Body.String())
	}

	// 4. 领取第 2 条并回写无人接听 -> 批次应自动完结为 completed
	w = doCCReq(t, r, http.MethodPost, fmt.Sprintf("/api/v1/cc/campaigns/%d/next-lead", cid), map[string]any{"agent_ext": "1001"}, "1")
	var claim2 struct {
		Data struct {
			Lead store.CCCampaignLead `json:"lead"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &claim2)
	w = doCCReq(t, r, http.MethodPost, fmt.Sprintf("/api/v1/cc/campaigns/%d/leads/%d/outcome", cid, claim2.Data.Lead.ID), map[string]any{
		"status": "no_answer", "remark": "未接通",
	}, "1")
	if w.Code != http.StatusOK {
		t.Fatalf("outcome 2: %d %s", w.Code, w.Body.String())
	}
	var out2 struct {
		Data struct {
			Campaign store.CCCampaign `json:"campaign"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out2)
	if out2.Data.Campaign.Status != "completed" || out2.Data.Campaign.DialedCount != 2 || out2.Data.Campaign.ConnectedCount != 1 {
		t.Fatalf("expected auto-completed campaign (2 dialed, 1 connected), got %+v", out2.Data.Campaign)
	}
}

func TestQcReviewScorecardAndAppealAndPresenceReport(t *testing.T) {
	srv, r := newUpgradeTestServer(t)
	// Fixed midday timestamp in Asia/Shanghai avoids both 00:00-00:10 day wraparound
	// and SQLite lexical timestamp comparison mismatches when CI runs in UTC.
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, store.AsiaShanghai())
	dayStr := now.Format("2006-01-02")
	ans := now.Add(5 * time.Second)
	_ = srv.Store.DB().Create(&store.Call{
		TenantID: 1, CallID: "qc-call-100", Direction: "inbound", Caller: "13900001111",
		Callee: "1002", AgentExt: "1002", Status: "hangup", DurationSec: 180,
		Disposition: "resolved", StartedAt: &now, AnsweredAt: &ans,
	}).Error
	_ = srv.Store.UpsertQcResult(t.Context(), &store.CCQcResult{
		TenantID: 1, CallID: "qc-call-100", Score: 72, QcMode: "llm+keyword", LLMSummary: "自动初评 72 分", CreatedAt: now,
	})

	// 1. 坐席发起申诉
	w := doCCReq(t, r, http.MethodPost, "/api/v1/cc/qc/results/qc-call-100/appeal", map[string]any{
		"reason": "客户背景杂音导致 ASR 漏识别礼貌用语",
	}, "1")
	if w.Code != http.StatusOK {
		t.Fatalf("appeal: %d %s", w.Code, w.Body.String())
	}

	// 2. 主管按 4 维打分卡人工复核（不显式传 manual_score，验证自动求和 = 92）
	w = doCCReq(t, r, http.MethodPost, "/api/v1/cc/qc/results/qc-call-100/review", map[string]any{
		"scorecard":      map[string]int{"greeting": 24, "discovery": 23, "solution": 22, "compliance": 23},
		"review_comment": "复听录音确认开场礼貌规范，予以调分",
	}, "1")
	if w.Code != http.StatusOK {
		t.Fatalf("review: %d %s", w.Code, w.Body.String())
	}
	var revResp struct {
		Data store.CCQcResult `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &revResp)
	if revResp.Data.Score != 92 || revResp.Data.ReviewStatus != "adjusted" || revResp.Data.ManualScore == nil || *revResp.Data.ManualScore != 92 {
		t.Fatalf("unexpected review result: %+v", revResp.Data)
	}

	// 3. 记录坐席状态时长（available 10 分钟 -> on-break）并检查综合报表
	startAvail := now.Add(-10 * time.Minute)
	endAvail := now.Add(-2 * time.Minute)
	_ = srv.Store.DB().Create(&store.CCAgentStatusLog{
		TenantID: 1, AgentExt: "1002", UserID: 7, Status: "available",
		StartedAt: startAvail, EndedAt: &endAvail, DurationSec: 480,
	}).Error
	w = doCCReq(t, r, http.MethodPost, "/api/v1/cc/agents/status-log", map[string]any{
		"ext": "1002", "status": "on-break",
	}, "1")
	if w.Code != http.StatusOK {
		t.Fatalf("status-log: %d %s", w.Code, w.Body.String())
	}

	w = doCCReq(t, r, http.MethodGet, fmt.Sprintf("/api/v1/cc/reports/overview?from=%s&to=%s", dayStr, dayStr), nil, "1")
	if w.Code != http.StatusOK {
		t.Fatalf("reports: %d %s", w.Code, w.Body.String())
	}
	var rep struct {
		Data store.ReportOverview `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &rep)
	if len(rep.Data.DispositionBreakdown) != 1 || rep.Data.DispositionBreakdown[0].Disposition != "resolved" {
		t.Fatalf("unexpected disposition breakdown: %+v", rep.Data.DispositionBreakdown)
	}
	if rep.Data.QcSummary.TotalReviewed != 1 || rep.Data.QcSummary.AvgScore != 92 || rep.Data.QcSummary.PassRate != 100 {
		t.Fatalf("unexpected qc summary: %+v", rep.Data.QcSummary)
	}
	if len(rep.Data.AgentPresence) == 0 || rep.Data.AgentPresence[0].AgentExt != "1002" || rep.Data.AgentPresence[0].AvailableSec < 400 || rep.Data.AgentPresence[0].AvgQcScore != 92 {
		t.Fatalf("unexpected agent presence: %+v", rep.Data.AgentPresence)
	}
}
