package agentadapter

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-admin-kit/services/ai/internal/agentcore"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

func TestKnowledgeListAndGetDocumentTools(t *testing.T) {
	registry := agentcore.NewToolRegistry()
	updated := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

	if err := RegisterKnowledgeListDocuments(registry, func(ctx context.Context, page, pageSize int) ([]KnowledgeDocumentSummary, int64, error) {
		tid, err := tenant.Require(ctx)
		if err != nil || tid != 7 {
			t.Fatalf("unexpected tenant=%d err=%v", tid, err)
		}
		return []KnowledgeDocumentSummary{
			{ID: 42, Title: "退款与开票规范", ChunkCount: 6, UpdatedAt: updated},
		}, 1, nil
	}); err != nil {
		t.Fatalf("register kb_list_documents: %v", err)
	}

	if err := RegisterKnowledgeGetDocument(registry, func(ctx context.Context, documentID uint) (*KnowledgeDocumentDetail, error) {
		if documentID != 42 {
			return nil, nil
		}
		return &KnowledgeDocumentDetail{
			ID:         42,
			Title:      "退款与开票规范",
			Content:    strings.Repeat("中文规范内容", 50), // 300 runes
			ChunkCount: 6,
			UpdatedAt:  updated,
		}, nil
	}); err != nil {
		t.Fatalf("register kb_get_document: %v", err)
	}

	// Missing tenant must fail closed.
	if _, err := registry.Execute(context.Background(), "kb_list_documents", agentcore.MustJSONValue(map[string]any{})); err == nil {
		t.Fatal("kb_list_documents accepted request without tenant")
	}
	if _, err := registry.Execute(context.Background(), "kb_get_document", agentcore.MustJSONValue(map[string]any{"document_id": 42})); err == nil {
		t.Fatal("kb_get_document accepted request without tenant")
	}

	ctx := tenant.WithContext(context.Background(), 7)

	// Unknown fields must be rejected.
	if _, err := registry.Execute(ctx, "kb_list_documents", agentcore.MustJSONValue(map[string]any{"extra": 1})); err == nil {
		t.Fatal("kb_list_documents accepted unknown field")
	}
	if _, err := registry.Execute(ctx, "kb_get_document", agentcore.MustJSONValue(map[string]any{"document_id": 42, "extra": true})); err == nil {
		t.Fatal("kb_get_document accepted unknown field")
	}

	// Valid list call with defaults.
	listRaw, err := registry.Execute(ctx, "kb_list_documents", agentcore.MustJSONValue(map[string]any{}))
	if err != nil {
		t.Fatalf("kb_list_documents: %v", err)
	}
	var listResp struct {
		Documents []KnowledgeDocumentSummary `json:"documents"`
		Total     int64                      `json:"total"`
		Page      int                        `json:"page"`
		PageSize  int                        `json:"page_size"`
	}
	if err := json.Unmarshal(listRaw, &listResp); err != nil {
		t.Fatalf("unmarshal listResp: %v", err)
	}
	if listResp.Total != 1 || len(listResp.Documents) != 1 || listResp.Documents[0].ID != 42 || listResp.Page != 1 || listResp.PageSize != 20 {
		t.Fatalf("unexpected listResp: %+v", listResp)
	}

	// Valid paged UTF-8 rune slice read.
	getRaw, err := registry.Execute(ctx, "kb_get_document", agentcore.MustJSONValue(map[string]any{
		"document_id": 42,
		"offset":      100,
		"max_chars":   120,
	}))
	if err != nil {
		t.Fatalf("kb_get_document: %v", err)
	}
	var getResp struct {
		ID            uint   `json:"id"`
		TotalChars    int    `json:"total_chars"`
		Offset        int    `json:"offset"`
		ReturnedChars int    `json:"returned_chars"`
		HasMore       bool   `json:"has_more"`
		Content       string `json:"content"`
	}
	if err := json.Unmarshal(getRaw, &getResp); err != nil {
		t.Fatalf("unmarshal getResp: %v", err)
	}
	if getResp.ID != 42 || getResp.TotalChars != 300 || getResp.Offset != 100 || getResp.ReturnedChars != 120 || !getResp.HasMore {
		t.Fatalf("unexpected getResp: %+v", getResp)
	}
	if len([]rune(getResp.Content)) != 120 {
		t.Fatalf("returned content rune count = %d, want 120", len([]rune(getResp.Content)))
	}
}

func TestAIUsageSummaryTool(t *testing.T) {
	registry := agentcore.NewToolRegistry()
	fixedNow := func() time.Time { return time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC) }

	var capturedTenant uint64
	var capturedDays int
	if err := RegisterAIUsageSummary(registry, func(ctx context.Context, start, end time.Time, tenantID uint64) (*TenantUsageSummary, error) {
		capturedTenant = tenantID
		capturedDays = int(end.Sub(start).Hours() / 24)
		return &TenantUsageSummary{
			TotalRequests:   120,
			SuccessRequests: 115,
			TotalTokens:     84500,
			TotalCost:       1.23456789,
		}, nil
	}, fixedNow); err != nil {
		t.Fatalf("register ai_usage_summary: %v", err)
	}

	if _, err := registry.Execute(context.Background(), "ai_usage_summary", agentcore.MustJSONValue(map[string]any{})); err == nil {
		t.Fatal("ai_usage_summary accepted missing tenant")
	}

	ctx := tenant.WithContext(context.Background(), 9)
	if _, err := registry.Execute(ctx, "ai_usage_summary", agentcore.MustJSONValue(map[string]any{"days": 91})); err == nil {
		t.Fatal("ai_usage_summary accepted days > 90")
	}

	raw, err := registry.Execute(ctx, "ai_usage_summary", agentcore.MustJSONValue(map[string]any{"days": 14}))
	if err != nil {
		t.Fatalf("ai_usage_summary: %v", err)
	}
	if capturedTenant != 9 || capturedDays != 14 {
		t.Fatalf("capturedTenant=%d capturedDays=%d, want 9 / 14", capturedTenant, capturedDays)
	}
	var resp struct {
		Days            int     `json:"days"`
		TotalRequests   int     `json:"total_requests"`
		SuccessRequests int     `json:"success_requests"`
		FailedRequests  int     `json:"failed_requests"`
		TotalTokens     int     `json:"total_tokens"`
		TotalCost       float64 `json:"total_cost"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("unmarshal usage resp: %v", err)
	}
	if resp.Days != 14 || resp.FailedRequests != 5 || resp.TotalTokens != 84500 || resp.TotalCost != 1.234568 {
		t.Fatalf("unexpected usage resp: %+v", resp)
	}
}

func TestCurrentTimeTool(t *testing.T) {
	registry := agentcore.NewToolRegistry()
	fixed := time.Date(2026, 12, 4, 6, 30, 0, 0, time.UTC)
	if err := RegisterCurrentTime(registry, func() time.Time { return fixed }); err != nil {
		t.Fatalf("register current_time: %v", err)
	}

	raw, err := registry.Execute(context.Background(), "current_time", agentcore.MustJSONValue(map[string]any{"timezone": "UTC"}))
	if err != nil {
		t.Fatalf("current_time UTC: %v", err)
	}
	var resp struct {
		Timezone string `json:"timezone"`
		Date     string `json:"date"`
		Time     string `json:"time"`
		Weekday  string `json:"weekday"`
		Unix     int64  `json:"unix"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("unmarshal time resp: %v", err)
	}
	if resp.Timezone != "UTC" || resp.Date != "2026-12-04" || resp.Time != "06:30:00" || resp.Weekday != "Friday" || resp.Unix != fixed.Unix() {
		t.Fatalf("unexpected time resp: %+v", resp)
	}

	if _, err := registry.Execute(context.Background(), "current_time", agentcore.MustJSONValue(map[string]any{"timezone": "Mars/Olympus"})); err == nil {
		t.Fatal("current_time accepted unknown timezone")
	}
}

func TestCalculatorTool(t *testing.T) {
	registry := agentcore.NewToolRegistry()
	if err := RegisterCalculator(registry); err != nil {
		t.Fatalf("register calculate: %v", err)
	}

	cases := []struct {
		expr      string
		precision *int
		want      string
	}{
		{expr: "(120.5 + 79.5) * 3 / 4", want: "150"},
		{expr: "2 ^ 10 - 24", want: "1000"},
		{expr: "avg(10, 20, 30) + max(1, 5, 3) - min(2, 4)", want: "23"},
		{expr: "round(sum(1.111, 2.222, 3.333), 2)", want: "6.67"},
		{expr: "-5 + abs(-12) + sqrt(16)", want: "11"},
	}
	for _, tc := range cases {
		args := map[string]any{"expression": tc.expr}
		if tc.precision != nil {
			args["precision"] = *tc.precision
		}
		raw, err := registry.Execute(context.Background(), "calculate", agentcore.MustJSONValue(args))
		if err != nil {
			t.Fatalf("calculate %q: %v", tc.expr, err)
		}
		var resp struct {
			Formatted string `json:"formatted"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			t.Fatalf("unmarshal calc resp: %v", err)
		}
		if resp.Formatted != tc.want {
			t.Fatalf("calculate %q = %q, want %q", tc.expr, resp.Formatted, tc.want)
		}
	}

	// Precision formatting
	p2 := 2
	raw, err := registry.Execute(context.Background(), "calculate", agentcore.MustJSONValue(map[string]any{
		"expression": "10 / 3",
		"precision":  p2,
	}))
	if err != nil {
		t.Fatalf("calculate precision: %v", err)
	}
	var precResp struct {
		Formatted string `json:"formatted"`
	}
	if err := json.Unmarshal(raw, &precResp); err != nil || precResp.Formatted != "3.33" {
		t.Fatalf("precision resp=%s err=%v, want 3.33", string(raw), err)
	}

	// Safety rejections
	for _, bad := range []string{
		"",
		"1 / 0",
		"10 % 0",
		"2 ^ 10000",
		"sqrt(-1)",
		"unknown(1)",
		"1 + (2",
		strings.Repeat("(", 70) + "1" + strings.Repeat(")", 70),
	} {
		_, err := registry.Execute(context.Background(), "calculate", agentcore.MustJSONValue(map[string]any{"expression": bad}))
		if err == nil {
			t.Fatalf("calculate accepted unsafe/invalid expression %q", bad)
		}
		if _, ok := agentcore.AsRecoverableToolError(err); !ok {
			t.Fatalf("calculate invalid expression %q returned non-recoverable err: %v", bad, err)
		}
	}
}

func TestKnowledgeSaveDocumentApprovalTool(t *testing.T) {
	registry := agentcore.NewToolRegistry()
	var savedTitle string
	var savedUploader uint
	if err := RegisterKnowledgeSaveDocument(registry, func(ctx context.Context, title, content string, uploaderID uint) (*KnowledgeDocumentSaveResult, error) {
		savedTitle = title
		savedUploader = uploaderID
		return &KnowledgeDocumentSaveResult{ID: 88, ChunkCount: 3}, nil
	}); err != nil {
		t.Fatalf("register kb_save_document: %v", err)
	}
	if !registry.RequiresApproval("kb_save_document") {
		t.Fatal("kb_save_document must require human approval")
	}

	ctx := agentcore.WithToolExecutionMeta(tenant.WithContext(context.Background(), 5), agentcore.ToolExecutionMeta{
		RunID: 12, ActorID: 44, IdempotencyKey: "k-1",
	})
	raw, err := registry.Execute(ctx, "kb_save_document", agentcore.MustJSONValue(map[string]any{
		"title":   "应急预案",
		"content": "步骤一：确认告警；步骤二：扩容实例。",
	}))
	if err != nil {
		t.Fatalf("kb_save_document execute: %v", err)
	}
	if savedTitle != "应急预案" || savedUploader != 44 {
		t.Fatalf("unexpected callback args: title=%q uploader=%d", savedTitle, savedUploader)
	}
	var resp struct {
		Saved      bool `json:"saved"`
		DocumentID uint `json:"document_id"`
		ChunkCount int  `json:"chunk_count"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil || !resp.Saved || resp.DocumentID != 88 || resp.ChunkCount != 3 {
		t.Fatalf("unexpected save resp: raw=%s err=%v", string(raw), err)
	}
}

func TestNotifySendInboxPropagatesIdempotencyKeyAndRef(t *testing.T) {
	var gotHeaderIdem, gotHeaderXIdem, gotRefType, gotRefID string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaderIdem = r.Header.Get("Idempotency-Key")
		gotHeaderXIdem = r.Header.Get("X-Idempotency-Key")
		var body struct {
			RefType string `json:"ref_type"`
			RefID   string `json:"ref_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		gotRefType = body.RefType
		gotRefID = body.RefID
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{"created":1}}`))
	}))
	defer srv.Close()

	registry := agentcore.NewToolRegistry()
	if err := RegisterNotifySendInbox(registry, srv.URL, "internal-secret"); err != nil {
		t.Fatalf("register notify_send_inbox: %v", err)
	}
	ctx := agentcore.WithToolExecutionMeta(tenant.WithContext(context.Background(), 5), agentcore.ToolExecutionMeta{
		RunID: 99, ActorID: 12, IdempotencyKey: "tool-idem-notify-abc",
	})
	if _, err := registry.Execute(ctx, "notify_send_inbox", agentcore.MustJSONValue(map[string]any{
		"user_ids": []int{12},
		"title":    "告警通知",
		"content":  "磁盘使用率超过 90%",
	})); err != nil {
		t.Fatalf("notify_send_inbox execute: %v", err)
	}
	if gotHeaderIdem != "tool-idem-notify-abc" || gotHeaderXIdem != "tool-idem-notify-abc" {
		t.Fatalf("headers = (%q, %q), want tool-idem-notify-abc", gotHeaderIdem, gotHeaderXIdem)
	}
	if gotRefType != "ai_agent_tool" || gotRefID != "tool-idem-notify-abc" {
		t.Fatalf("ref = (%q, %q), want (ai_agent_tool, tool-idem-notify-abc)", gotRefType, gotRefID)
	}
}

func TestDefaultServiceHealthEndpointsMatchCanonicalDNSAndPorts(t *testing.T) {
	want := map[string]string{
		"allinone-core":  "http://go-admin-kit-allinone:8080/internal/lb-health",
		"ai-service":     "http://127.0.0.1:8087/api/v1/health/ready",
		"notify-service": "http://go-admin-kit-notify:8095/api/v1/notify/health/ready",
		"im-service":     "http://go-admin-kit-im:8088/api/v1/im/health/ready",
		"ticket-service": "http://go-admin-kit-ticket:8094/api/v1/ticket/health/ready",
		"bpm-service":    "http://go-admin-kit-bpm:8096/api/v1/bpm/health/ready",
		"cc-service":     "http://go-admin-kit-cc:8089/api/v1/cc/health/ready",
	}
	eps := DefaultServiceHealthEndpoints()
	if len(eps) != len(want) {
		t.Fatalf("len(DefaultServiceHealthEndpoints) = %d, want %d", len(eps), len(want))
	}
	for _, ep := range eps {
		if got := want[ep.Name]; got != ep.URL {
			t.Fatalf("endpoint %s = %q, want %q", ep.Name, ep.URL, got)
		}
	}
}
