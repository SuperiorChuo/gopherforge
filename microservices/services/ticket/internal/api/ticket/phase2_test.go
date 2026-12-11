package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/ticket/internal/aiclient"
	"github.com/go-admin-kit/services/ticket/internal/model"
	store "github.com/go-admin-kit/services/ticket/internal/store/ticket"
)

func decodeData[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	var env struct {
		Code int `json:"code"`
		Data T   `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode json: %v body=%s", err, w.Body.String())
	}
	return env.Data
}

func TestTemplatesMacrosAndAtomicApply(t *testing.T) {
	_, r := apiFixture(t)

	// 1. Create & list template
	w := request(t, r, "POST", "/api/v1/ticket/templates",
		`{"name":"专票申请","default_title":"增值税专票开具","default_body":"请提供抬头与税号","default_priority":"high","default_category":"财务开票","default_tags":["发票","财务"]}`,
		7, "ticket:write")
	tpl := decodeData[model.TicketTemplate](t, w)
	if tpl.ID == 0 || tpl.Name != "专票申请" || len(tpl.DefaultTags) != 2 {
		t.Fatalf("unexpected template: %+v", tpl)
	}
	w = request(t, r, "GET", "/api/v1/ticket/templates?enabled=1", "", 7, "ticket:read")
	tplList := decodeData[struct {
		List []model.TicketTemplate `json:"list"`
	}](t, w)
	if len(tplList.List) != 1 {
		t.Fatalf("expected 1 template, got %d", len(tplList.List))
	}

	// 2. Create team macro + personal macro
	w = request(t, r, "POST", "/api/v1/ticket/macros",
		`{"name":"已补开发票并解决","reply_content":"发票已发送至您邮箱，请查收。","set_status":"resolved","set_priority":"normal","set_category":"财务开票","add_tags":["已开票","VIP"],"scope":"team"}`,
		7, "ticket:write")
	macro := decodeData[model.TicketMacro](t, w)
	if macro.ID == 0 || macro.Scope != "team" {
		t.Fatalf("unexpected macro: %+v", macro)
	}

	// Personal macro created by user 10 should not be visible to user 99
	w = request(t, r, "POST", "/api/v1/ticket/macros",
		`{"name":"个人笔记","reply_content":"仅自己用","is_internal":true,"scope":"personal"}`,
		7, "ticket:write")
	_ = decodeData[model.TicketMacro](t, w)

	reqUser99 := httptest.NewRequest("GET", "/api/v1/ticket/macros", nil)
	reqUser99.Header.Set("X-Auth-User-ID", "99")
	reqUser99.Header.Set("X-Auth-Tenant-ID", "7")
	reqUser99.Header.Set("X-Auth-Permissions", "ticket:read")
	rec99 := httptest.NewRecorder()
	r.ServeHTTP(rec99, reqUser99)
	mList99 := decodeData[struct {
		List []model.TicketMacro `json:"list"`
	}](t, rec99)
	if len(mList99.List) != 1 || mList99.List[0].Name != "已补开发票并解决" {
		t.Fatalf("user 99 should only see team macro, got %+v", mList99.List)
	}

	// 3. Apply macro atomically onto a ticket
	tk := createAPI(t, r)
	w = request(t, r, "POST", fmt.Sprintf("/api/v1/ticket/tickets/%d/apply-macro", tk.ID),
		fmt.Sprintf(`{"macro_id":%d}`, macro.ID), 7, "ticket:write")
	updated := decodeData[model.Ticket](t, w)
	if updated.Status != model.StatusResolved || updated.Category != "财务开票" || updated.FirstResponseAt == nil {
		t.Fatalf("macro did not update status/category/frt: %+v", updated)
	}
	if len(updated.Tags) != 2 {
		t.Fatalf("expected 2 merged tags from macro, got %+v", updated.Tags)
	}

	// Verify macro + comment events persisted
	w = request(t, r, "GET", fmt.Sprintf("/api/v1/ticket/tickets/%d", tk.ID), "", 7, "ticket:read")
	detail := decodeData[struct {
		Events []model.TicketEvent `json:"events"`
	}](t, w)
	foundMacroEv, foundComment := false, false
	for _, ev := range detail.Events {
		if ev.Kind == model.EventMacro {
			foundMacroEv = true
		}
		if ev.Kind == model.EventComment && strings.Contains(ev.Content, "发票已发送") {
			foundComment = true
		}
	}
	if !foundMacroEv || !foundComment {
		t.Fatalf("expected macro and comment events, got %+v", detail.Events)
	}
}

func TestBatchOperationsTagsCategoryAndFilter(t *testing.T) {
	_, r := apiFixture(t)

	tk1 := ticketResponse(t, request(t, r, "POST", "/api/v1/ticket/tickets",
		`{"title":"开票咨询A","category":"财务开票","tags":["发票","VIP"]}`, 7, "ticket:write"))
	tk2 := ticketResponse(t, request(t, r, "POST", "/api/v1/ticket/tickets",
		`{"title":"登录异常B","category":"账号权限","tags":["SSO"]}`, 7, "ticket:write"))

	// Filter by category and tag
	w := request(t, r, "GET", "/api/v1/ticket/tickets?category=财务开票&tag=VIP", "", 7, "ticket:read")
	filtered := decodeData[struct {
		List  []model.Ticket `json:"list"`
		Total int64          `json:"total"`
	}](t, w)
	if filtered.Total != 1 || filtered.List[0].ID != tk1.ID {
		t.Fatalf("expected 1 ticket matching category+tag, got total=%d list=%+v", filtered.Total, filtered.List)
	}

	// Batch assign + add_tags + priority + status
	w = request(t, r, "POST", "/api/v1/ticket/tickets/batch",
		fmt.Sprintf(`{"ids":[%d,%d],"action":"assign","assignee_user_id":42}`, tk1.ID, tk2.ID), 7, "ticket:write")
	res := decodeData[store.BatchTicketResult](t, w)
	if res.Updated != 2 {
		t.Fatalf("expected batch assign updated=2, got %+v", res)
	}

	w = request(t, r, "POST", "/api/v1/ticket/tickets/batch",
		fmt.Sprintf(`{"ids":[%d,%d],"action":"add_tags","tags":["批处理","重点跟进"]}`, tk1.ID, tk2.ID), 7, "ticket:write")
	res = decodeData[store.BatchTicketResult](t, w)
	if res.Updated != 2 {
		t.Fatalf("expected batch add_tags updated=2, got %+v", res)
	}

	w = request(t, r, "POST", "/api/v1/ticket/tickets/batch",
		fmt.Sprintf(`{"ids":[%d,%d],"action":"status","status":"resolved","note":"批量解决"}`, tk1.ID, tk2.ID), 7, "ticket:write")
	res = decodeData[store.BatchTicketResult](t, w)
	if res.Updated != 2 {
		t.Fatalf("expected batch resolve updated=2, got %+v", res)
	}
}

func TestSubTicketsMergeAndCSATRating(t *testing.T) {
	_, r := apiFixture(t)

	parent := ticketResponse(t, request(t, r, "POST", "/api/v1/ticket/tickets",
		`{"title":"主工单：支付通道异常","tags":["支付"]}`, 7, "ticket:write"))
	child := ticketResponse(t, request(t, r, "POST", "/api/v1/ticket/tickets",
		fmt.Sprintf(`{"title":"子任务：核查回调日志","parent_ticket_id":%d}`, parent.ID), 7, "ticket:write"))

	// GetTicket returns children on parent and parent on child
	w := request(t, r, "GET", fmt.Sprintf("/api/v1/ticket/tickets/%d", parent.ID), "", 7, "ticket:read")
	pDetail := decodeData[struct {
		Children []model.Ticket `json:"children"`
	}](t, w)
	if len(pDetail.Children) != 1 || pDetail.Children[0].ID != child.ID {
		t.Fatalf("expected 1 child ticket on parent, got %+v", pDetail.Children)
	}

	// Duplicate ticket merged into parent
	dup := ticketResponse(t, request(t, r, "POST", "/api/v1/ticket/tickets",
		`{"title":"重复反馈：支付不了","description":"同一客户再次提交","tags":["重复单","紧急"]}`, 7, "ticket:write"))
	w = request(t, r, "POST", fmt.Sprintf("/api/v1/ticket/tickets/%d/merge", dup.ID),
		fmt.Sprintf(`{"target_ticket_id":%d,"note":"同一故障合并跟踪"}`, parent.ID), 7, "ticket:write")
	merged := decodeData[struct {
		Source model.Ticket `json:"source"`
		Target model.Ticket `json:"target"`
	}](t, w)
	if merged.Source.Status != model.StatusClosed || merged.Source.MergedIntoID != parent.ID {
		t.Fatalf("expected source closed & merged_into_id=%d, got %+v", parent.ID, merged.Source)
	}
	if len(merged.Target.Tags) != 3 {
		t.Fatalf("expected target to receive merged tags (3 total), got %+v", merged.Target.Tags)
	}

	// Double merge rejected
	wBadMerge := request(t, r, "POST", fmt.Sprintf("/api/v1/ticket/tickets/%d/merge", dup.ID),
		fmt.Sprintf(`{"target_ticket_id":%d}`, parent.ID), 7, "ticket:write")
	if wBadMerge.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on double merge, got %d", wBadMerge.Code)
	}

	// CSAT rating: invalid score rejected, valid score persisted and included in Stats
	wBadRate := request(t, r, "POST", fmt.Sprintf("/api/v1/ticket/tickets/%d/rate", parent.ID),
		`{"score":6,"comment":"overflow"}`, 7, "ticket:write")
	if wBadRate.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for score=6, got %d", wBadRate.Code)
	}
	w = request(t, r, "POST", fmt.Sprintf("/api/v1/ticket/tickets/%d/rate", parent.ID),
		`{"score":5,"comment":"响应非常快！"}`, 7, "ticket:write")
	rated := decodeData[model.Ticket](t, w)
	if rated.RatingScore == nil || *rated.RatingScore != 5 || rated.RatingComment != "响应非常快！" {
		t.Fatalf("unexpected rated ticket: %+v", rated)
	}

	w = request(t, r, "GET", "/api/v1/ticket/stats", "", 7, "ticket:read")
	st := decodeData[store.Stats](t, w)
	if st.RatedCount != 1 || st.AvgRating == nil || *st.AvgRating != 5 {
		t.Fatalf("expected stats rated_count=1 avg_rating=5, got %+v", st)
	}
}

func TestAnalyticsAndServerCSVExport(t *testing.T) {
	_, r := apiFixture(t)

	tk := ticketResponse(t, request(t, r, "POST", "/api/v1/ticket/tickets",
		`{"title":"系统部署咨询","priority":"high","category":"技术支持","tags":["部署","K8S"],"assignee_user_id":10}`,
		7, "ticket:write"))
	// Public comment stamps FRT
	_ = decodeData[model.TicketEvent](t, request(t, r, "POST", fmt.Sprintf("/api/v1/ticket/tickets/%d/comments", tk.ID),
		`{"content":"已提供部署文档"}`, 7, "ticket:write"))
	// Resolve & rate
	_ = ticketResponse(t, request(t, r, "POST", fmt.Sprintf("/api/v1/ticket/tickets/%d/status", tk.ID),
		`{"status":"resolved","note":"已解决"}`, 7, "ticket:write"))
	_ = ticketResponse(t, request(t, r, "POST", fmt.Sprintf("/api/v1/ticket/tickets/%d/rate", tk.ID),
		`{"score":4,"comment":"不错"}`, 7, "ticket:write"))

	w := request(t, r, "GET", "/api/v1/ticket/analytics?days=30", "", 7, "ticket:read")
	an := decodeData[store.TicketAnalytics](t, w)
	if an.TotalCreated != 1 || an.TotalResolved != 1 || an.RatedCount != 1 {
		t.Fatalf("unexpected analytics counts: %+v", an)
	}
	if an.AvgFRTMinutes == nil || an.AvgMTTRMinutes == nil || an.SLAMetRate == nil {
		t.Fatalf("expected FRT/MTTR/SLA metrics populated: %+v", an)
	}
	if len(an.DailyTrend) == 0 || len(an.Agents) != 1 || len(an.TopTags) != 2 {
		t.Fatalf("expected daily trend, agent metric, and 2 tags: %+v", an)
	}

	// CSV Export with UTF-8 BOM
	wCSV := request(t, r, "GET", "/api/v1/ticket/export", "", 7, "ticket:read")
	if wCSV.Code != http.StatusOK {
		t.Fatalf("export status %d body=%s", wCSV.Code, wCSV.Body.String())
	}
	raw := wCSV.Body.Bytes()
	if len(raw) < 3 || raw[0] != 0xEF || raw[1] != 0xBB || raw[2] != 0xBF {
		t.Fatalf("expected UTF-8 BOM in exported CSV")
	}
	csvStr := string(raw[3:])
	if !strings.Contains(csvStr, "系统部署咨询") || !strings.Contains(csvStr, "部署,K8S") {
		t.Fatalf("CSV missing expected ticket data: %s", csvStr)
	}
}

func TestAICopilotTriageSummarizeAndDraftReply(t *testing.T) {
	st, _ := apiFixture(t)

	// 1. Test with live mock ai-service
	fakeAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch req.URL.Path {
		case "/api/v1/ai/internal/kb/search":
			_, _ = w.Write([]byte(`{"code":200,"data":{"list":[{"document_id":11,"title":"开票操作指引","chunk_index":0,"content":"请在订单详情页点击申请专票，1-3个工作日发送邮箱。","score":0.91}]}}`))
		case "/api/v1/ai/internal/bot/complete":
			var body struct {
				System string `json:"system"`
			}
			_ = json.NewDecoder(req.Body).Decode(&body)
			if strings.Contains(body.System, "智能分诊") {
				_, _ = w.Write([]byte(`{"code":200,"data":{"content":"{\"priority\":\"urgent\",\"category\":\"财务开票\",\"tags\":[\"开票\",\"加急\"],\"reason\":\"涉及紧急开票诉求\"}","model":"gpt-4o"}}`))
				return
			}
			if strings.Contains(body.System, "工单专家") {
				_, _ = w.Write([]byte(`{"code":200,"data":{"content":"• 客户请求加急补开增值税专票\n• 已确认抬头信息\n• 下一步：财务开具后回传PDF","model":"gpt-4o"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":200,"data":{"content":"您好，依据《开票操作指引》，我们已为您加急处理专票申请，预计1-3个工作日发送至您的邮箱。","model":"gpt-4o"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer fakeAI.Close()

	rAI := gin.New()
	(&Server{Store: st, AI: aiclient.New(fakeAI.URL, "internal-tok")}).RegisterRoutes(rAI)

	// AI Triage
	w := request(t, rAI, "POST", "/api/v1/ticket/ai/triage",
		`{"title":"紧急开具专票","description":"今天财务封账，急需发票"}`, 7, "ticket:write")
	tr := decodeData[triageResult](t, w)
	if tr.Source != "ai" || tr.Priority != "urgent" || tr.Category != "财务开票" {
		t.Fatalf("unexpected AI triage: %+v", tr)
	}

	// Create ticket -> AI Summarize -> persisted ai_summary
	tk := ticketResponse(t, request(t, rAI, "POST", "/api/v1/ticket/tickets",
		`{"title":"加急专票申请","description":"抬头A公司"}`, 7, "ticket:write"))
	w = request(t, rAI, "POST", fmt.Sprintf("/api/v1/ticket/tickets/%d/ai/summarize", tk.ID), "{}", 7, "ticket:write")
	sumResp := decodeData[struct {
		Summary string `json:"summary"`
		Source  string `json:"source"`
	}](t, w)
	if sumResp.Source != "ai" || !strings.Contains(sumResp.Summary, "增值税专票") {
		t.Fatalf("unexpected AI summarize: %+v", sumResp)
	}
	reloaded, err := st.GetTicket(tk.ID, 7)
	if err != nil || reloaded.AISummary != sumResp.Summary {
		t.Fatalf("ai_summary not persisted on ticket: %+v err=%v", reloaded, err)
	}

	// AI Draft Reply with KB reference
	w = request(t, rAI, "POST", fmt.Sprintf("/api/v1/ticket/tickets/%d/ai/draft-reply", tk.ID),
		`{"tone":"professional","use_kb":true}`, 7, "ticket:write")
	draftResp := decodeData[struct {
		Draft  string `json:"draft"`
		KBRefs []struct {
			Title string `json:"title"`
		} `json:"kb_refs"`
		Source string `json:"source"`
	}](t, w)
	if draftResp.Source != "ai" || len(draftResp.KBRefs) != 1 || draftResp.KBRefs[0].Title != "开票操作指引" {
		t.Fatalf("unexpected AI draft reply: %+v", draftResp)
	}

	// 2. Test rule-based fallback when AI client is nil
	rRule := gin.New()
	(&Server{Store: st, AI: nil}).RegisterRoutes(rRule)
	w = request(t, rRule, "POST", "/api/v1/ticket/ai/triage",
		`{"title":"线上服务 502 宕机","description":"全站无法访问"}`, 7, "ticket:write")
	trRule := decodeData[triageResult](t, w)
	if trRule.Source != "rule" || trRule.Priority != "urgent" {
		t.Fatalf("expected rule-based urgent triage fallback, got %+v", trRule)
	}
}
