package store

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/ticket/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openSilentTicketStore(t *testing.T) *Store {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	st, err := NewWithDB(db)
	if err != nil {
		t.Fatalf("NewWithDB: %v", err)
	}
	return st
}

func TestEnsureIndexesCreatedAndIdempotent(t *testing.T) {
	st := openSilentTicketStore(t)

	// Re-running ensureIndexes must be idempotent.
	if err := st.ensureIndexes(); err != nil {
		t.Fatalf("second ensureIndexes() failed: %v", err)
	}

	type sqliteIdx struct {
		Name string `gorm:"column:name"`
		SQL  string `gorm:"column:sql"`
	}
	var rows []sqliteIdx
	if err := st.DB().Raw("SELECT name, COALESCE(sql, '') AS sql FROM sqlite_master WHERE type = 'index'").Scan(&rows).Error; err != nil {
		t.Fatalf("query sqlite_master: %v", err)
	}
	byName := make(map[string]string, len(rows))
	for _, r := range rows {
		byName[r.Name] = r.SQL
	}

	wantIndexes := []struct {
		name     string
		contains []string
	}{
		{"idx_ticket_tickets_tenant_status_due", []string{"tenant_id", "status", "due_at"}},
		{"idx_ticket_tickets_tenant_assignee_status", []string{"tenant_id", "assignee_user_id", "status"}},
		{"idx_ticket_tickets_tenant_created", []string{"tenant_id", "created_at"}},
		{"idx_ticket_tickets_tenant_merged_status", []string{"tenant_id", "merged_into_id", "status"}},
		{"idx_ticket_tickets_tenant_id_desc", []string{"tenant_id", "id"}},
		{"idx_ticket_tickets_tenant_status_id_desc", []string{"tenant_id", "status", "id"}},
		{"idx_ticket_tickets_active_due", []string{"due_at", "WHERE"}},
		{"idx_ticket_events_tenant_ticket_id", []string{"tenant_id", "ticket_id", "id"}},
	}
	for _, want := range wantIndexes {
		ddl, ok := byName[want.name]
		if !ok {
			t.Errorf("missing expected index %q (got indexes: %v)", want.name, byName)
			continue
		}
		for _, sub := range want.contains {
			if !strings.Contains(ddl, sub) {
				t.Errorf("index %q DDL %q missing %q", want.name, ddl, sub)
			}
		}
	}
}

func TestEscalateOverdueTicketsSinglePolicyPrefetch(t *testing.T) {
	st := openSilentTicketStore(t)
	ctx := context.Background()

	// Fast path: when no enabled escalation policies exist, EscOverdue must not touch ticket_tickets.
	var ticketScansNoPolicy int
	if err := st.DB().Callback().Query().After("gorm:query").Register("test:count_no_policy", func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "ticket_tickets" {
			ticketScansNoPolicy++
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	n0, err := st.EscalateOverdueTickets(ctx, 50)
	if err != nil || n0 != 0 {
		t.Fatalf("EscalateOverdueTickets(no policies) = (%d, %v), want (0, nil)", n0, err)
	}
	if ticketScansNoPolicy != 0 {
		t.Fatalf("expected 0 ticket_tickets scans when no escalation policies exist, got %d", ticketScansNoPolicy)
	}

	// Configure escalation policies across 2 tenants and 2 priorities.
	for _, pol := range []struct {
		tenant uint64
		prio   string
		target uint64
	}{
		{1, model.PriorityUrgent, 91},
		{1, model.PriorityHigh, 92},
		{2, model.PriorityUrgent, 93},
	} {
		if _, err := st.UpsertSLAPolicy(pol.tenant, model.TicketSLAPolicy{
			Priority:          pol.prio,
			ResolutionMinutes: 30,
			EscalateToUserID:  pol.target,
			Enabled:           true,
		}); err != nil {
			t.Fatalf("UpsertSLAPolicy(%+v): %v", pol, err)
		}
	}

	past := time.Now().Add(-2 * time.Hour)
	var created []model.Ticket
	for i := 0; i < 4; i++ {
		for _, spec := range []struct {
			tenant uint64
			prio   string
		}{
			{1, model.PriorityUrgent},
			{1, model.PriorityHigh},
			{2, model.PriorityUrgent},
		} {
			tk, err := st.CreateTicket(ctx, spec.tenant, CreateTicketInput{
				Title:         "Overdue escalation test",
				Priority:      spec.prio,
				CreatorUserID: 7,
				DueAt:         &past,
			})
			if err != nil {
				t.Fatalf("CreateTicket: %v", err)
			}
			created = append(created, *tk)
		}
	}

	var policyTableQueries int
	if err := st.DB().Callback().Query().After("gorm:query").Register("test:count_policy_queries", func(tx *gorm.DB) {
		if tx.DryRun {
			return
		}
		if tx.Statement != nil && tx.Statement.Table == "ticket_sla_policies" {
			policyTableQueries++
		}
	}); err != nil {
		t.Fatalf("register policy counter: %v", err)
	}

	escalated, err := st.EscalateOverdueTickets(ctx, 50)
	if err != nil {
		t.Fatalf("EscalateOverdueTickets: %v", err)
	}
	if escalated != len(created) {
		t.Fatalf("escalated = %d, want %d", escalated, len(created))
	}
	// Must prefetch enabled SLA policies once per tick rather than N+1 inside the loop.
	if policyTableQueries != 1 {
		t.Fatalf("expected 1 prefetch query on ticket_sla_policies for %d tickets, got %d", len(created), policyTableQueries)
	}

	wantAssignee := func(tenant uint64, prio string) uint64 {
		switch {
		case tenant == 1 && prio == model.PriorityUrgent:
			return 91
		case tenant == 1 && prio == model.PriorityHigh:
			return 92
		default:
			return 93
		}
	}
	for _, tk := range created {
		got, err := st.GetTicket(tk.ID, tk.TenantID)
		if err != nil {
			t.Fatalf("GetTicket(%d): %v", tk.ID, err)
		}
		want := wantAssignee(tk.TenantID, tk.Priority)
		if got.EscalatedAt == nil || got.EscalatedToUserID != want || got.AssigneeUserID != want {
			t.Fatalf("ticket %d (tenant=%d prio=%s): escalated_to=%d assignee=%d, want %d",
				tk.ID, tk.TenantID, tk.Priority, got.EscalatedToUserID, got.AssigneeUserID, want)
		}
	}
}

func ptrTime(t time.Time) *time.Time { return &t }
func ptrInt16(v int16) *int16        { return &v }

func approxEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestAnalyticsSQLPushdownParityAndZeroFullHydration(t *testing.T) {
	st := openSilentTicketStore(t)

	// Empty tenant must return non-nil slices and zeroed ScoreDist (exact JSON shape).
	empty, err := st.Analytics(99, 30)
	if err != nil {
		t.Fatalf("Analytics(empty): %v", err)
	}
	rawEmpty, err := json.Marshal(empty)
	if err != nil {
		t.Fatalf("marshal empty: %v", err)
	}
	for _, field := range []string{`"by_priority":[]`, `"by_source":[]`, `"by_category":[]`, `"top_tags":[]`, `"daily_trend":[]`, `"agents":[]`} {
		if !strings.Contains(string(rawEmpty), field) {
			t.Errorf("empty analytics JSON missing %s: %s", field, string(rawEmpty))
		}
	}
	if empty.AvgFRTMinutes != nil || empty.AvgMTTRMinutes != nil || empty.FRTMetRate != nil || empty.SLAMetRate != nil || empty.AvgRating != nil {
		t.Fatalf("expected nil pointer averages for empty tenant, got %+v", empty)
	}

	now := time.Now().Truncate(time.Second)
	day0 := now.Add(-2 * time.Hour)
	day1 := now.Add(-26 * time.Hour)
	oldDay := now.AddDate(0, 0, -45)

	// Seed rich tickets across tenant 1 (target) and tenant 2 (must never leak).
	fixtures := []model.Ticket{
		// 1. Created today, resolved on-time (FRT 30m met, MTTR 90m met), rated 5, agent 10, tags VIP+财务.
		{
			TenantID: 1, TicketNo: "TK-101", Title: "t1", Description: strings.Repeat("wide-body ", 200),
			Status: model.StatusResolved, Priority: model.PriorityHigh, Source: model.SourceIM, Category: "财务",
			CreatorUserID: 1, AssigneeUserID: 10,
			TagsJSON:           model.EncodeTagsJSON([]string{"VIP", "财务"}),
			CreatedAt:          day0.Add(-2 * time.Hour),
			FirstResponseDueAt: ptrTime(day0.Add(-1 * time.Hour)),
			FirstResponseAt:    ptrTime(day0.Add(-90 * time.Minute)), // 30m FRT, met
			DueAt:              ptrTime(day0.Add(2 * time.Hour)),
			ResolvedAt:         ptrTime(day0.Add(-30 * time.Minute)), // 90m MTTR, met
			RatingScore:        ptrInt16(5),
			RatedAt:            ptrTime(day0),
		},
		// 2. Created yesterday, resolved late (FRT 60m missed, MTTR 180m missed), closed, escalated, rated 3, agent 10, empty category -> 未分类.
		{
			TenantID: 1, TicketNo: "TK-102", Title: "t2",
			Status: model.StatusClosed, Priority: model.PriorityUrgent, Source: model.SourceManual, Category: "",
			CreatorUserID: 1, AssigneeUserID: 10,
			TagsJSON:           model.EncodeTagsJSON([]string{"VIP", "紧急"}),
			CreatedAt:          day1,
			FirstResponseDueAt: ptrTime(day1.Add(30 * time.Minute)),
			FirstResponseAt:    ptrTime(day1.Add(60 * time.Minute)), // 60m FRT, missed
			DueAt:              ptrTime(day1.Add(2 * time.Hour)),
			ResolvedAt:         ptrTime(day1.Add(3 * time.Hour)), // 180m MTTR, missed
			ClosedAt:           ptrTime(day1.Add(4 * time.Hour)),
			EscalatedAt:        ptrTime(day1.Add(2 * time.Hour)),
			RatingScore:        ptrInt16(3),
			RatedAt:            ptrTime(day1.Add(4 * time.Hour)),
		},
		// 3. Created today, still open & overdue, unresponded past FRT due, agent 20, tags VIP+财务 (same combo as #1 to test GROUP BY tags_json).
		{
			TenantID: 1, TicketNo: "TK-103", Title: "t3",
			Status: model.StatusOpen, Priority: model.PriorityHigh, Source: model.SourceCall, Category: "技术",
			CreatorUserID: 2, AssigneeUserID: 20,
			TagsJSON:           model.EncodeTagsJSON([]string{"VIP", "财务"}),
			CreatedAt:          day0.Add(-3 * time.Hour),
			FirstResponseDueAt: ptrTime(now.Add(-30 * time.Minute)), // unresponded FRT breach
			DueAt:              ptrTime(now.Add(-10 * time.Minute)), // overdue open
		},
		// 4. Created 45 days ago (outside 30d window), still open & overdue, agent 30 -> counts in OverdueOpen only, NOT TotalCreated / Agents.
		{
			TenantID: 1, TicketNo: "TK-104", Title: "t4-old-open",
			Status: model.StatusInProgress, Priority: model.PriorityLow, Source: model.SourceOther, Category: "历史",
			CreatorUserID: 2, AssigneeUserID: 30,
			TagsJSON:  "[]",
			CreatedAt: oldDay,
			DueAt:     ptrTime(now.Add(-5 * time.Minute)),
		},
		// 5. Created 45 days ago, closed 45 days ago, rated 1 45 days ago -> must be completely excluded from 30d window.
		{
			TenantID: 1, TicketNo: "TK-105", Title: "t5-old-closed",
			Status: model.StatusClosed, Priority: model.PriorityLow, Source: model.SourceOther, Category: "历史",
			CreatorUserID: 2, AssigneeUserID: 30,
			TagsJSON:    model.EncodeTagsJSON([]string{"过期标签"}),
			CreatedAt:   oldDay,
			ResolvedAt:  ptrTime(oldDay.Add(time.Hour)),
			ClosedAt:    ptrTime(oldDay.Add(2 * time.Hour)),
			RatingScore: ptrInt16(1),
			RatedAt:     ptrTime(oldDay.Add(2 * time.Hour)),
		},
		// 6. Other tenant ticket (tenant 2) -> must never leak into tenant 1 analytics.
		{
			TenantID: 2, TicketNo: "TK-201", Title: "other-tenant",
			Status: model.StatusOpen, Priority: model.PriorityUrgent, Source: model.SourceIM, Category: "他租户",
			CreatorUserID: 9, AssigneeUserID: 99,
			TagsJSON:    model.EncodeTagsJSON([]string{"LEAK"}),
			CreatedAt:   day0,
			DueAt:       ptrTime(now.Add(-1 * time.Hour)),
			RatingScore: ptrInt16(1),
			RatedAt:     ptrTime(day0),
		},
	}
	if err := st.DB().Create(&fixtures).Error; err != nil {
		t.Fatalf("seed tickets: %v", err)
	}

	// Ensure Analytics NEVER scans into full model.Ticket structs (no SELECT * / AfterFind hydration).
	var fullTicketHydrations int
	if err := st.DB().Callback().Query().After("gorm:query").Register("test:no_full_ticket_scan", func(tx *gorm.DB) {
		if tx.Statement == nil {
			return
		}
		switch tx.Statement.Dest.(type) {
		case *model.Ticket, *[]model.Ticket, []*model.Ticket:
			fullTicketHydrations++
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}

	an, err := st.Analytics(1, 30)
	if err != nil {
		t.Fatalf("Analytics(1, 30): %v", err)
	}
	if fullTicketHydrations != 0 {
		t.Fatalf("Analytics hydrated full model.Ticket %d times; expected 0", fullTicketHydrations)
	}

	// Verify exact KPI counts.
	if an.TotalCreated != 3 {
		t.Errorf("TotalCreated = %d, want 3", an.TotalCreated)
	}
	if an.TotalResolved != 2 {
		t.Errorf("TotalResolved = %d, want 2", an.TotalResolved)
	}
	if an.TotalClosed != 1 {
		t.Errorf("TotalClosed = %d, want 1", an.TotalClosed)
	}
	if an.OverdueOpen != 2 {
		t.Errorf("OverdueOpen = %d, want 2 (ticket #3 + old open #4)", an.OverdueOpen)
	}
	if an.EscalationCount != 1 {
		t.Errorf("EscalationCount = %d, want 1", an.EscalationCount)
	}
	if an.RatedCount != 2 {
		t.Errorf("RatedCount = %d, want 2", an.RatedCount)
	}

	// AvgFRTMinutes = (30 + 60) / 2 = 45.0; FRTMetRate = 1 / 3 (t1 met, t2 missed, t3 unresponded breach).
	if an.AvgFRTMinutes == nil || !approxEqual(*an.AvgFRTMinutes, 45.0, 0.2) {
		t.Errorf("AvgFRTMinutes = %v, want ~45.0", an.AvgFRTMinutes)
	}
	if an.FRTMetRate == nil || !approxEqual(*an.FRTMetRate, 1.0/3.0, 0.001) {
		t.Errorf("FRTMetRate = %v, want 0.3333", an.FRTMetRate)
	}

	// AvgMTTRMinutes = (90 + 180) / 2 = 135.0; SLAMetRate = 1 / 3 (t1 met, t2 missed, t3 overdue inCreated).
	if an.AvgMTTRMinutes == nil || !approxEqual(*an.AvgMTTRMinutes, 135.0, 0.2) {
		t.Errorf("AvgMTTRMinutes = %v, want ~135.0", an.AvgMTTRMinutes)
	}
	if an.SLAMetRate == nil || !approxEqual(*an.SLAMetRate, 1.0/3.0, 0.001) {
		t.Errorf("SLAMetRate = %v, want 0.3333", an.SLAMetRate)
	}

	// AvgRating = (5 + 3) / 2 = 4.0; ScoreDist[5]=1, ScoreDist[3]=1, others 0.
	if an.AvgRating == nil || !approxEqual(*an.AvgRating, 4.0, 0.001) {
		t.Errorf("AvgRating = %v, want 4.0", an.AvgRating)
	}
	if an.ScoreDist[5] != 1 || an.ScoreDist[3] != 1 || an.ScoreDist[1] != 0 || an.ScoreDist[2] != 0 || an.ScoreDist[4] != 0 {
		t.Errorf("ScoreDist = %+v, want {1:0 2:0 3:1 4:0 5:1}", an.ScoreDist)
	}

	// Breakdowns: Priority high=2, urgent=1; Category has 未分类=1, 技术=1, 财务=1.
	if len(an.ByPriority) != 2 || an.ByPriority[0] != (KeyCount{Key: model.PriorityHigh, Count: 2}) || an.ByPriority[1] != (KeyCount{Key: model.PriorityUrgent, Count: 1}) {
		t.Errorf("ByPriority = %+v", an.ByPriority)
	}
	catMap := map[string]int64{}
	for _, c := range an.ByCategory {
		catMap[c.Key] = c.Count
	}
	if catMap["未分类"] != 1 || catMap["财务"] != 1 || catMap["技术"] != 1 || len(catMap) != 3 {
		t.Errorf("ByCategory = %+v", an.ByCategory)
	}

	// TopTags: VIP=3, 财务=2, 紧急=1 (no LEAK or 过期标签).
	if len(an.TopTags) != 3 || an.TopTags[0] != (KeyCount{Key: "VIP", Count: 3}) ||
		an.TopTags[1] != (KeyCount{Key: "财务", Count: 2}) || an.TopTags[2] != (KeyCount{Key: "紧急", Count: 1}) {
		t.Errorf("TopTags = %+v, want VIP:3 财务:2 紧急:1", an.TopTags)
	}

	// Agents: agent 10 (assigned=2, resolved=2, overdue=0, rated=2, avgRating=4.0), agent 20 (assigned=1, resolved=0, overdue=1).
	// Agent 30 (only old open ticket outside created window) must NOT appear.
	if len(an.Agents) != 2 {
		t.Fatalf("Agents = %+v, want 2 agents (10, 20)", an.Agents)
	}
	ag10, ag20 := an.Agents[0], an.Agents[1]
	if ag10.UserID != 10 || ag10.Assigned != 2 || ag10.Resolved != 2 || ag10.Overdue != 0 || ag10.RatedCount != 2 {
		t.Errorf("agent 10 = %+v", ag10)
	}
	if ag10.AvgFRTMinutes == nil || !approxEqual(*ag10.AvgFRTMinutes, 45.0, 0.2) ||
		ag10.AvgMTTRMinutes == nil || !approxEqual(*ag10.AvgMTTRMinutes, 135.0, 0.2) ||
		ag10.AvgRating == nil || !approxEqual(*ag10.AvgRating, 4.0, 0.001) {
		t.Errorf("agent 10 averages = %+v", ag10)
	}
	if ag20.UserID != 20 || ag20.Assigned != 1 || ag20.Resolved != 0 || ag20.Overdue != 1 || ag20.RatedCount != 0 {
		t.Errorf("agent 20 = %+v", ag20)
	}
	if ag20.AvgFRTMinutes != nil || ag20.AvgMTTRMinutes != nil || ag20.AvgRating != nil {
		t.Errorf("agent 20 expected nil averages, got %+v", ag20)
	}

	// DailyTrend: total created across days = 3, resolved = 2, overdue = 1 (ticket #3 only; #4 created before window).
	var trendCreated, trendResolved, trendOverdue int64
	for _, pt := range an.DailyTrend {
		trendCreated += pt.Created
		trendResolved += pt.Resolved
		trendOverdue += pt.Overdue
	}
	if trendCreated != 3 || trendResolved != 2 || trendOverdue != 1 {
		t.Errorf("DailyTrend sums = (created=%d resolved=%d overdue=%d), want (3,2,1); trend=%+v",
			trendCreated, trendResolved, trendOverdue, an.DailyTrend)
	}
}
