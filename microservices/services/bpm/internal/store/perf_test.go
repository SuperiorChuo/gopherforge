package store

import (
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/go-admin-kit/services/bpm/internal/model"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewWithDB(db)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Stats 的平均时长已从"拉 1000/2000 行进 Go 端累加"改为 SQL 侧 AVG。
// 本测试固定数据，断言 SQL 聚合结果与手工计算的期望一致，并覆盖租户隔离。
func TestStatsAvgHoursPushedDownMatchesManual(t *testing.T) {
	s := newTestStore(t)
	const tenant, other uint64 = 1, 2

	if err := s.db.Create(&[]model.ProcessDefinition{
		{TenantID: tenant, Key: "leave", Version: 1, Name: "请假-旧", Status: "archived"},
		{TenantID: tenant, Key: "leave", Version: 2, Name: "请假", Status: "active"},
		{TenantID: tenant, Key: "expense", Version: 1, Name: "报销", Status: "active"},
	}).Error; err != nil {
		t.Fatal(err)
	}

	base := time.Now().Add(-72 * time.Hour)
	fin := func(h float64) *time.Time {
		v := base.Add(time.Duration(h * float64(time.Hour)))
		return &v
	}
	// leave: 已结束 2 条（2h、4h → avg 3.0）+ 运行中 1 条（不计入均值）
	// expense: 已结束 1 条（1.5h → avg 1.5）
	// other 租户: 100h，绝不能污染 tenant 的均值
	if err := s.db.Create(&[]model.ProcessInstance{
		{TenantID: tenant, DefinitionID: 2, DefinitionKey: "leave", Title: "a", BizType: "t", BizID: "1",
			Status: model.InstApproved, InitiatorID: 1, CreatedAt: base, FinishedAt: fin(2)},
		{TenantID: tenant, DefinitionID: 2, DefinitionKey: "leave", Title: "b", BizType: "t", BizID: "2",
			Status: model.InstRejected, InitiatorID: 1, CreatedAt: base, FinishedAt: fin(4)},
		{TenantID: tenant, DefinitionID: 2, DefinitionKey: "leave", Title: "c", BizType: "t", BizID: "3",
			Status: model.InstRunning, InitiatorID: 1, CreatedAt: base},
		{TenantID: tenant, DefinitionID: 3, DefinitionKey: "expense", Title: "d", BizType: "t", BizID: "4",
			Status: model.InstApproved, InitiatorID: 1, CreatedAt: base, FinishedAt: fin(1.5)},
		{TenantID: other, DefinitionID: 9, DefinitionKey: "leave", Title: "x", BizType: "t", BizID: "9",
			Status: model.InstApproved, InitiatorID: 9, CreatedAt: base, FinishedAt: fin(100)},
	}).Error; err != nil {
		t.Fatal(err)
	}

	stats, err := s.Stats(tenant)
	if err != nil {
		t.Fatal(err)
	}

	byKey := map[string]DefStatsItem{}
	for _, d := range stats.Definitions {
		byKey[d.DefinitionKey] = d
	}
	if len(byKey) != 2 {
		t.Fatalf("定义聚合应只含本租户 2 个 key，实得 %+v", stats.Definitions)
	}

	leave := byKey["leave"]
	if leave.Total != 3 || leave.Approved != 1 || leave.Rejected != 1 || leave.Running != 1 {
		t.Errorf("leave 计数 = %+v，want total3/appr1/rej1/run1", leave)
	}
	if leave.AvgHours != 3.0 {
		t.Errorf("leave AvgHours = %v, want 3.0（(2+4)/2，运行中不计）", leave.AvgHours)
	}
	if leave.Name != "请假" {
		t.Errorf("leave Name = %q, want 请假（最新版本名）", leave.Name)
	}

	expense := byKey["expense"]
	if expense.Total != 1 || expense.AvgHours != 1.5 {
		t.Errorf("expense = %+v, want total1 avg1.5", expense)
	}

	if stats.StatusCounts[model.InstApproved] != 2 {
		t.Errorf("StatusCounts[approved] = %d, want 2（他租户不计）",
			stats.StatusCounts[model.InstApproved])
	}
}

// 节点瓶颈的 AVG(created→acted) 同样下推 SQL。
func TestStatsNodeAvgHoursPushedDown(t *testing.T) {
	s := newTestStore(t)
	const tenant, other uint64 = 1, 2

	base := time.Now().Add(-48 * time.Hour)
	acted := func(h float64) *time.Time {
		v := base.Add(time.Duration(h * float64(time.Hour)))
		return &v
	}
	// 审批节点：已处理 2 条（1h、3h → 2.0），待办 1 条（acted_at 空，不计）
	if err := s.db.Create(&[]model.Task{
		{TenantID: tenant, InstanceID: 1, NodeID: "n1", NodeName: "审批", AssigneeID: 1,
			Status: model.TaskApproved, CreatedAt: base, ActedAt: acted(1)},
		{TenantID: tenant, InstanceID: 2, NodeID: "n1", NodeName: "审批", AssigneeID: 1,
			Status: model.TaskApproved, CreatedAt: base, ActedAt: acted(3)},
		{TenantID: tenant, InstanceID: 3, NodeID: "n1", NodeName: "审批", AssigneeID: 1,
			Status: model.TaskPending, CreatedAt: base},
		{TenantID: other, InstanceID: 4, NodeID: "n1", NodeName: "审批", AssigneeID: 9,
			Status: model.TaskApproved, CreatedAt: base, ActedAt: acted(90)},
	}).Error; err != nil {
		t.Fatal(err)
	}

	stats, err := s.Stats(tenant)
	if err != nil {
		t.Fatal(err)
	}
	if len(stats.NodeBottlenecks) != 1 {
		t.Fatalf("节点聚合 = %+v，只应含本租户「审批」", stats.NodeBottlenecks)
	}
	n := stats.NodeBottlenecks[0]
	if n.NodeName != "审批" || n.Acted != 2 || n.AvgHours != 2.0 {
		t.Errorf("节点 = %+v, want 审批/acted2/avg2.0（待办与他租户均不计）", n)
	}
}

func TestEnsureIndexesCreatedAndIdempotent(t *testing.T) {
	s := newTestStore(t)

	if err := s.ensureIndexes(); err != nil {
		t.Fatalf("second ensureIndexes() failed: %v", err)
	}

	type sqliteIdx struct {
		Name string `gorm:"column:name"`
		SQL  string `gorm:"column:sql"`
	}
	var rows []sqliteIdx
	if err := s.db.Raw("SELECT name, COALESCE(sql, '') AS sql FROM sqlite_master WHERE type = 'index'").Scan(&rows).Error; err != nil {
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
		{"idx_bpm_task_tenant_status_acted", []string{"bpm_task", "tenant_id", "status", "acted_at"}},
		{"idx_bpm_task_tenant_created", []string{"bpm_task", "tenant_id", "created_at"}},
		{"idx_bpm_task_tenant_node_acted", []string{"bpm_task", "tenant_id", "node_name", "WHERE"}},
		{"idx_bpm_inst_tenant_created", []string{"bpm_process_instance", "tenant_id", "created_at"}},
	}
	for _, want := range wantIndexes {
		ddl, ok := byName[want.name]
		if !ok {
			t.Errorf("missing expected index %q", want.name)
			continue
		}
		for _, sub := range want.contains {
			if !strings.Contains(ddl, sub) {
				t.Errorf("index %q DDL %q missing %q", want.name, ddl, sub)
			}
		}
	}
}

func TestStatsTrendAndApproversSQLPushdownParity(t *testing.T) {
	s := newTestStore(t)
	const tenant, other uint64 = 1, 2

	now := time.Now().Truncate(time.Second)
	today := time.Date(now.Year(), now.Month(), now.Day(), 10, 0, 0, 0, now.Location())
	yesterday := today.AddDate(0, 0, -1)
	threeDaysAgo := today.AddDate(0, 0, -3)
	outsideWindow := today.AddDate(0, 0, -20)

	// Seed instances across days + outside window + other tenant.
	instances := []model.ProcessInstance{
		{TenantID: tenant, DefinitionID: 1, DefinitionKey: "leave", Title: "i1", BizType: "t", BizID: "1", Status: model.InstApproved, InitiatorID: 1, CreatedAt: today},
		{TenantID: tenant, DefinitionID: 1, DefinitionKey: "leave", Title: "i2", BizType: "t", BizID: "2", Status: model.InstApproved, InitiatorID: 1, CreatedAt: today.Add(time.Hour)},
		{TenantID: tenant, DefinitionID: 1, DefinitionKey: "leave", Title: "i3", BizType: "t", BizID: "3", Status: model.InstRejected, InitiatorID: 1, CreatedAt: yesterday},
		{TenantID: tenant, DefinitionID: 1, DefinitionKey: "leave", Title: "i4", BizType: "t", BizID: "4", Status: model.InstApproved, InitiatorID: 1, CreatedAt: threeDaysAgo},
		{TenantID: tenant, DefinitionID: 1, DefinitionKey: "leave", Title: "i-old", BizType: "t", BizID: "5", Status: model.InstApproved, InitiatorID: 1, CreatedAt: outsideWindow},
		{TenantID: other, DefinitionID: 1, DefinitionKey: "leave", Title: "i-other", BizType: "t", BizID: "6", Status: model.InstApproved, InitiatorID: 9, CreatedAt: today},
	}
	if err := s.db.Create(&instances).Error; err != nil {
		t.Fatalf("seed instances: %v", err)
	}

	ptrT := func(v time.Time) *time.Time { return &v }
	tasks := []model.Task{
		// Approver 10: 3 handled (2 approved, 1 rejected), durations 2h, 4h, 0h (clock skew clamped) => avg 2.0h, 1 timeout.
		{TenantID: tenant, InstanceID: 1, NodeID: "n1", NodeName: "主管", AssigneeID: 10, Status: model.TaskApproved,
			CreatedAt: today.Add(-2 * time.Hour), ActedAt: ptrT(today), TimeoutAt: ptrT(today.Add(-1 * time.Hour))}, // timed out
		{TenantID: tenant, InstanceID: 2, NodeID: "n1", NodeName: "主管", AssigneeID: 10, Status: model.TaskApproved,
			CreatedAt: today.Add(-4 * time.Hour), ActedAt: ptrT(today), TimeoutAt: ptrT(today.Add(time.Hour))}, // on time
		{TenantID: tenant, InstanceID: 3, NodeID: "n1", NodeName: "主管", AssigneeID: 10, Status: model.TaskRejected,
			CreatedAt: today.Add(30 * time.Minute), ActedAt: ptrT(today)}, // negative diff clamped to 0
		// Approver 20: 2 handled, fast avg 1.0h (should rank ahead of Approver 21 who also has 2 handled, avg 5.0h).
		{TenantID: tenant, InstanceID: 4, NodeID: "n1", NodeName: "主管", AssigneeID: 20, Status: model.TaskApproved,
			CreatedAt: yesterday.Add(-1 * time.Hour), ActedAt: ptrT(yesterday)},
		{TenantID: tenant, InstanceID: 5, NodeID: "n1", NodeName: "主管", AssigneeID: 20, Status: model.TaskApproved,
			CreatedAt: yesterday.Add(-1 * time.Hour), ActedAt: ptrT(yesterday)},
		// Approver 21: 2 handled, slower avg 5.0h.
		{TenantID: tenant, InstanceID: 6, NodeID: "n1", NodeName: "主管", AssigneeID: 21, Status: model.TaskApproved,
			CreatedAt: yesterday.Add(-5 * time.Hour), ActedAt: ptrT(yesterday)},
		{TenantID: tenant, InstanceID: 7, NodeID: "n1", NodeName: "主管", AssigneeID: 21, Status: model.TaskRejected,
			CreatedAt: yesterday.Add(-5 * time.Hour), ActedAt: ptrT(yesterday)},
		// Ignored tasks: assignee=0, pending, canceled, acted outside 7d window, other tenant.
		{TenantID: tenant, InstanceID: 8, NodeID: "n1", NodeName: "主管", AssigneeID: 0, Status: model.TaskApproved,
			CreatedAt: today.Add(-1 * time.Hour), ActedAt: ptrT(today)},
		{TenantID: tenant, InstanceID: 9, NodeID: "n1", NodeName: "主管", AssigneeID: 99, Status: model.TaskPending,
			CreatedAt: today.Add(-1 * time.Hour)},
		{TenantID: tenant, InstanceID: 10, NodeID: "n1", NodeName: "主管", AssigneeID: 99, Status: model.TaskCanceled,
			CreatedAt: today.Add(-1 * time.Hour), ActedAt: ptrT(today)},
		{TenantID: tenant, InstanceID: 11, NodeID: "n1", NodeName: "主管", AssigneeID: 99, Status: model.TaskApproved,
			CreatedAt: outsideWindow.Add(-1 * time.Hour), ActedAt: ptrT(outsideWindow)},
		{TenantID: other, InstanceID: 12, NodeID: "n1", NodeName: "主管", AssigneeID: 88, Status: model.TaskApproved,
			CreatedAt: today.Add(-1 * time.Hour), ActedAt: ptrT(today)},
	}
	// Add 9 more distinct approvers (1 handled each) so total approvers = 12 (> LIMIT 10).
	for uid := uint64(30); uid < 39; uid++ {
		tasks = append(tasks, model.Task{
			TenantID: tenant, InstanceID: 100 + uid, NodeID: "n1", NodeName: "主管", AssigneeID: uid,
			Status: model.TaskApproved, CreatedAt: today.Add(-2 * time.Hour), ActedAt: ptrT(today),
		})
	}
	if err := s.db.Create(&tasks).Error; err != nil {
		t.Fatalf("seed tasks: %v", err)
	}

	// Ensure StatsWithDays never hydrates full Task/ProcessInstance/ProcessDefinition slices.
	var fullStructScans int
	if err := s.db.Callback().Query().After("gorm:query").Register("test:no_full_bpm_scan", func(tx *gorm.DB) {
		if tx.Statement == nil {
			return
		}
		switch tx.Statement.Dest.(type) {
		case *[]model.Task, *[]model.ProcessInstance, *[]model.ProcessDefinition:
			fullStructScans++
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}

	stats, err := s.StatsWithDays(tenant, 7)
	if err != nil {
		t.Fatalf("StatsWithDays: %v", err)
	}
	if fullStructScans != 0 {
		t.Fatalf("StatsWithDays hydrated full model slices %d times; expected 0", fullStructScans)
	}

	// Verify 7-day trend.
	if len(stats.Trend) != 7 {
		t.Fatalf("len(Trend) = %d, want 7", len(stats.Trend))
	}
	byDate := map[string]int64{}
	for _, pt := range stats.Trend {
		byDate[pt.Date] = pt.Count
	}
	if byDate[today.Format("2006-01-02")] != 2 ||
		byDate[yesterday.Format("2006-01-02")] != 1 ||
		byDate[threeDaysAgo.Format("2006-01-02")] != 1 {
		t.Errorf("unexpected Trend counts: %+v", stats.Trend)
	}
	var trendSum int64
	for _, pt := range stats.Trend {
		trendSum += pt.Count
	}
	if trendSum != 4 {
		t.Errorf("Trend sum = %d, want 4 (outsideWindow and other tenant excluded)", trendSum)
	}

	// Verify top-10 approvers.
	if len(stats.Approvers) != 10 {
		t.Fatalf("len(Approvers) = %d, want 10", len(stats.Approvers))
	}
	a0, a1, a2 := stats.Approvers[0], stats.Approvers[1], stats.Approvers[2]
	if a0.UserID != 10 || a0.Handled != 3 || a0.Approved != 2 || a0.Rejected != 1 || a0.AvgHours != 2.0 || a0.TimeoutCount != 1 {
		t.Errorf("Approvers[0] = %+v, want user=10 handled=3 appr=2 rej=1 avg=2.0 timeout=1", a0)
	}
	if a1.UserID != 20 || a1.Handled != 2 || a1.Approved != 2 || a1.Rejected != 0 || a1.AvgHours != 1.0 || a1.TimeoutCount != 0 {
		t.Errorf("Approvers[1] = %+v, want user=20 handled=2 avg=1.0", a1)
	}
	if a2.UserID != 21 || a2.Handled != 2 || a2.Approved != 1 || a2.Rejected != 1 || a2.AvgHours != 5.0 {
		t.Errorf("Approvers[2] = %+v, want user=21 handled=2 avg=5.0", a2)
	}
	for _, a := range stats.Approvers {
		if a.UserID == 0 || a.UserID == 88 || a.UserID == 99 {
			t.Errorf("unexpected excluded approver in leaderboard: %+v", a)
		}
	}
}
