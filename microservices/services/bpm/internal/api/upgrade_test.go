package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/go-admin-kit/services/bpm/internal/engine"
	"github.com/go-admin-kit/services/bpm/internal/model"
)

func adminHdr(id string) map[string]string {
	return map[string]string{
		"X-Auth-User-ID":        id,
		"X-Auth-Tenant-ID":      "1",
		"X-Auth-Platform-Admin": "1",
		"X-Auth-Permissions":    "*",
	}
}

func TestDelegationRuleAndAutoProxy(t *testing.T) {
	r, srv := newTestServer(t)

	// 1. 建定义并发布：节点审批人指定用户 2
	tree := map[string]any{
		"version": 1,
		"start": map[string]any{
			"id": "n-start", "name": "发起", "type": "start",
			"next": map[string]any{
				"id": "n-a1", "name": "经理审批", "type": "approval",
				"multiMode": "OR",
				"assignee":  map[string]any{"type": "users", "userIds": []uint64{2}},
			},
		},
	}
	w, env := call(t, r, http.MethodPost, "/api/v1/bpm/definitions", map[string]any{
		"key": "proxy_leave", "name": "请假代理测试", "biz_type": "leave_request", "node_tree": tree,
	}, adminHdr("1"))
	if w.Code != http.StatusOK {
		t.Fatalf("create def: %d %s", w.Code, w.Body.String())
	}
	var defRes struct{ ID uint64 `json:"id"` }
	_ = json.Unmarshal(env.Data, &defRes)
	w, _ = call(t, r, http.MethodPost, fmt.Sprintf("/api/v1/bpm/definitions/%d/publish", defRes.ID), nil, adminHdr("1"))
	if w.Code != http.StatusOK {
		t.Fatalf("publish def: %d %s", w.Code, w.Body.String())
	}

	// 2. 自代理拦截校验
	now := time.Now()
	w, _ = call(t, r, http.MethodPost, "/api/v1/bpm/delegations", map[string]any{
		"proxy_user_id": 2,
		"start_at":      now.Add(-time.Hour).Format(time.RFC3339),
		"end_at":        now.Add(24 * time.Hour).Format(time.RFC3339),
		"reason":        "测试自代理",
	}, asUser("2"))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on self delegation, got %d", w.Code)
	}

	// 3. 用户 2 创建生效的审批代理规则 -> 代理人用户 3
	w, env = call(t, r, http.MethodPost, "/api/v1/bpm/delegations", map[string]any{
		"proxy_user_id":  3,
		"definition_key": "proxy_leave",
		"start_at":       now.Add(-time.Hour).Format(time.RFC3339),
		"end_at":         now.Add(24 * time.Hour).Format(time.RFC3339),
		"reason":         "休年假",
	}, asUser("2"))
	if w.Code != http.StatusOK {
		t.Fatalf("create delegation: %d %s", w.Code, w.Body.String())
	}
	var rule model.DelegationRule
	_ = json.Unmarshal(env.Data, &rule)
	if rule.ID == 0 || rule.PrincipalUserID != 2 || rule.ProxyUserID != 3 {
		t.Fatalf("unexpected rule: %+v", rule)
	}

	// 4. 发起审批 -> 任务应自动路由至代理人 3，并记录 origin_assignee=2 与 auto_delegate 日志
	w, env = call(t, r, http.MethodPost, "/api/v1/bpm/internal/instances", map[string]any{
		"definition_key": "proxy_leave",
		"title":          "年假申请",
		"biz_type":       "leave_request",
		"biz_id":         "leave-1001",
		"initiator_id":   5,
	}, internalHdr())
	if w.Code != http.StatusOK {
		t.Fatalf("start instance: %d %s", w.Code, w.Body.String())
	}
	var instRes struct{ InstanceID uint64 `json:"instance_id"` }
	_ = json.Unmarshal(env.Data, &instRes)

	// 用户 3 的待办中应看到该任务，用户 2 的待办应为空
	w, env = call(t, r, http.MethodGet, "/api/v1/bpm/tasks/todo", nil, asUser("3"))
	if w.Code != http.StatusOK {
		t.Fatalf("list todo for user 3: %d %s", w.Code, w.Body.String())
	}
	var todo3 struct {
		List []model.Task `json:"list"`
	}
	_ = json.Unmarshal(env.Data, &todo3)
	if len(todo3.List) != 1 || todo3.List[0].OriginAssignee != 2 {
		t.Fatalf("expected 1 auto-delegated task for user 3 with origin_assignee=2, got %+v", todo3.List)
	}

	// 确认 auto_delegate 日志落库
	var logCnt int64
	srv.Store.DB().Model(&model.ProcessLog{}).
		Where("instance_id = ? AND action = ?", instRes.InstanceID, model.ActionAutoDelegate).
		Count(&logCnt)
	if logCnt != 1 {
		t.Fatalf("expected 1 auto_delegate log, got %d", logCnt)
	}

	// 5. 局部更新只改 enabled=false，不应清空 definition_key 或 reason
	disabled := false
	w, env = call(t, r, http.MethodPut, fmt.Sprintf("/api/v1/bpm/delegations/%d", rule.ID), map[string]any{
		"enabled": disabled,
	}, asUser("2"))
	if w.Code != http.StatusOK {
		t.Fatalf("toggle delegation: %d %s", w.Code, w.Body.String())
	}
	var updated model.DelegationRule
	_ = json.Unmarshal(env.Data, &updated)
	if updated.Enabled || updated.DefinitionKey != "proxy_leave" || updated.Reason != "休年假" {
		t.Fatalf("partial update clobbered fields: %+v", updated)
	}

	// 删除规则
	w, _ = call(t, r, http.MethodDelete, fmt.Sprintf("/api/v1/bpm/delegations/%d", rule.ID), nil, asUser("2"))
	if w.Code != http.StatusOK {
		t.Fatalf("delete delegation: %d", w.Code)
	}
}

func TestTimeoutAutoEscalate(t *testing.T) {
	r, srv := newTestServer(t)

	// 1. 缺少 timeoutEscalateUserId 发布必须失败
	badTree := map[string]any{
		"version": 1,
		"start": map[string]any{
			"id": "n-start", "name": "发起", "type": "start",
			"next": map[string]any{
				"id": "n-a1", "name": "总监审批", "type": "approval",
				"multiMode": "OR", "timeoutHours": 2, "timeoutAction": "escalate",
				"assignee": map[string]any{"type": "users", "userIds": []uint64{2}},
			},
		},
	}
	w, env := call(t, r, http.MethodPost, "/api/v1/bpm/definitions", map[string]any{
		"key": "esc_bad", "name": "缺升级人", "node_tree": badTree,
	}, adminHdr("1"))
	if w.Code != http.StatusOK {
		t.Fatalf("create badDef: %d %s", w.Code, w.Body.String())
	}
	var badDef struct{ ID uint64 `json:"id"` }
	_ = json.Unmarshal(env.Data, &badDef)
	w, _ = call(t, r, http.MethodPost, fmt.Sprintf("/api/v1/bpm/definitions/%d/publish", badDef.ID), nil, adminHdr("1"))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 publishing escalate without target user, got %d", w.Code)
	}

	// 2. 正确配置 escalate -> 用户 9，发布并发起
	okTree := map[string]any{
		"version": 1,
		"start": map[string]any{
			"id": "n-start", "name": "发起", "type": "start",
			"next": map[string]any{
				"id": "n-a1", "name": "总监审批", "type": "approval",
				"multiMode": "OR", "timeoutHours": 2, "timeoutAction": "escalate", "timeoutEscalateUserId": 9,
				"assignee": map[string]any{"type": "users", "userIds": []uint64{2}},
			},
		},
	}
	w, env = call(t, r, http.MethodPost, "/api/v1/bpm/definitions", map[string]any{
		"key": "esc_ok", "name": "超时升级流程", "node_tree": okTree,
	}, adminHdr("1"))
	if w.Code != http.StatusOK {
		t.Fatalf("create okDef: %d %s", w.Code, w.Body.String())
	}
	var okDef struct{ ID uint64 `json:"id"` }
	_ = json.Unmarshal(env.Data, &okDef)
	w, _ = call(t, r, http.MethodPost, fmt.Sprintf("/api/v1/bpm/definitions/%d/publish", okDef.ID), nil, adminHdr("1"))
	if w.Code != http.StatusOK {
		t.Fatalf("publish okDef: %d %s", w.Code, w.Body.String())
	}

	w, env = call(t, r, http.MethodPost, "/api/v1/bpm/internal/instances", map[string]any{
		"definition_key": "esc_ok", "title": "合同超时升级单", "biz_type": "contract", "biz_id": "c-99", "initiator_id": 5,
	}, internalHdr())
	if w.Code != http.StatusOK {
		t.Fatalf("start esc_ok instance: %d %s", w.Code, w.Body.String())
	}
	var instRes struct{ InstanceID uint64 `json:"instance_id"` }
	_ = json.Unmarshal(env.Data, &instRes)

	var task model.Task
	if err := srv.Store.DB().Where("instance_id = ?", instRes.InstanceID).First(&task).Error; err != nil {
		t.Fatalf("find task: %v", err)
	}
	// 拨回超时时间使其到期
	past := time.Now().Add(-3 * time.Hour)
	srv.Store.DB().Model(&task).Update("timeout_at", past)

	outcome, eff, err := srv.Engine.HandleTimeout(1, task.ID)
	if err != nil || outcome != engine.TimeoutOutcomeEscalate {
		t.Fatalf("expected escalate outcome, got outcome=%s err=%v", outcome, err)
	}
	if eff == nil || len(eff.NewTasks) != 1 || eff.NewTasks[0].AssigneeID != 9 {
		t.Fatalf("expected escalated task assigned to 9, got %+v", eff)
	}

	// 二次扫描应幂等跳过，不重复升级
	outcome2, _, err := srv.Engine.HandleTimeout(1, task.ID)
	if err != nil || outcome2 != engine.TimeoutOutcomeSkip {
		t.Fatalf("expected skip on second timeout scan, got outcome=%s err=%v", outcome2, err)
	}

	var escLogs int64
	srv.Store.DB().Model(&model.ProcessLog{}).
		Where("instance_id = ? AND action = ?", instRes.InstanceID, model.ActionTimeoutEscalate).
		Count(&escLogs)
	if escLogs != 1 {
		t.Fatalf("expected 1 timeout_escalate log, got %d", escLogs)
	}
}

func TestBatchHandleTasksAndAnalytics(t *testing.T) {
	r, srv := newTestServer(t)

	tree := map[string]any{
		"version": 1,
		"start": map[string]any{
			"id": "n-start", "name": "发起", "type": "start",
			"next": map[string]any{
				"id": "n-a1", "name": "财务复核", "type": "approval",
				"multiMode": "OR", "timeoutHours": 1,
				"assignee": map[string]any{"type": "users", "userIds": []uint64{2}},
			},
		},
	}
	w, env := call(t, r, http.MethodPost, "/api/v1/bpm/definitions", map[string]any{
		"key": "batch_claim", "name": "批量报销审批", "node_tree": tree,
	}, adminHdr("1"))
	if w.Code != http.StatusOK {
		t.Fatalf("create batch_claim def: %d %s", w.Code, w.Body.String())
	}
	var def struct{ ID uint64 `json:"id"` }
	_ = json.Unmarshal(env.Data, &def)
	_, _ = call(t, r, http.MethodPost, fmt.Sprintf("/api/v1/bpm/definitions/%d/publish", def.ID), nil, adminHdr("1"))

	var taskIDs []uint64
	for i := 1; i <= 3; i++ {
		w, env = call(t, r, http.MethodPost, "/api/v1/bpm/internal/instances", map[string]any{
			"definition_key": "batch_claim",
			"title":          fmt.Sprintf("报销单 #%d", i),
			"biz_type":       "expense",
			"biz_id":         fmt.Sprintf("exp-%d", i),
			"initiator_id":   5,
		}, internalHdr())
		if w.Code != http.StatusOK {
			t.Fatalf("start #%d: %d %s", i, w.Code, w.Body.String())
		}
		var ir struct{ InstanceID uint64 `json:"instance_id"` }
		_ = json.Unmarshal(env.Data, &ir)
		var tk model.Task
		srv.Store.DB().Where("instance_id = ?", ir.InstanceID).First(&tk)
		taskIDs = append(taskIDs, tk.ID)
	}

	// 批量拒绝缺意见 -> 400
	w, _ = call(t, r, http.MethodPost, "/api/v1/bpm/tasks/batch", map[string]any{
		"task_ids": taskIDs[:1], "action": "reject", "comment": "",
	}, asUser("2"))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on batch reject without comment, got %d", w.Code)
	}

	// 批量同意前 2 条 + 1 条不存在的 task ID -> succeeded=2, failed=1
	w, env = call(t, r, http.MethodPost, "/api/v1/bpm/tasks/batch", map[string]any{
		"task_ids": []uint64{taskIDs[0], taskIDs[1], 999999},
		"action":   "approve",
		"comment":  "批量同意通过",
	}, asUser("2"))
	if w.Code != http.StatusOK {
		t.Fatalf("batch approve: %d %s", w.Code, w.Body.String())
	}
	var batchRes struct {
		Total     int `json:"total"`
		Succeeded int `json:"succeeded"`
		Failed    []struct {
			TaskID uint64 `json:"task_id"`
			Reason string `json:"reason"`
		} `json:"failed"`
	}
	_ = json.Unmarshal(env.Data, &batchRes)
	if batchRes.Succeeded != 2 || len(batchRes.Failed) != 1 || batchRes.Failed[0].TaskID != 999999 {
		t.Fatalf("unexpected batch result: %+v", batchRes)
	}

	// 批量拒绝第 3 条
	w, env = call(t, r, http.MethodPost, "/api/v1/bpm/tasks/batch", map[string]any{
		"task_ids": []uint64{taskIDs[2]},
		"action":   "reject",
		"comment":  "凭证不完整",
	}, asUser("2"))
	if w.Code != http.StatusOK {
		t.Fatalf("batch reject: %d %s", w.Code, w.Body.String())
	}

	// 查询升级后的瓶颈与效率统计接口 GET /api/v1/bpm/stats?days=7
	w, env = call(t, r, http.MethodGet, "/api/v1/bpm/stats?days=7", nil, adminHdr("1"))
	if w.Code != http.StatusOK {
		t.Fatalf("stats: %d %s", w.Code, w.Body.String())
	}
	var stats struct {
		Days    int `json:"days"`
		Summary struct {
			Total    int64   `json:"total"`
			Approved int64   `json:"approved"`
			Rejected int64   `json:"rejected"`
			PassRate float64 `json:"pass_rate"`
		} `json:"summary"`
		Trend           []any `json:"trend"`
		NodeBottlenecks []struct {
			NodeName string  `json:"node_name"`
			Acted    int64   `json:"acted"`
			MaxHours float64 `json:"max_hours"`
		} `json:"node_bottlenecks"`
		Approvers []struct {
			UserID   uint64 `json:"user_id"`
			Handled  int64  `json:"handled"`
			Approved int64  `json:"approved"`
			Rejected int64  `json:"rejected"`
		} `json:"approvers"`
	}
	_ = json.Unmarshal(env.Data, &stats)
	if stats.Days != 7 || len(stats.Trend) != 7 {
		t.Fatalf("expected 7-day trend, got days=%d len=%d", stats.Days, len(stats.Trend))
	}
	if stats.Summary.Approved != 2 || stats.Summary.Rejected != 1 || stats.Summary.PassRate < 66 {
		t.Fatalf("unexpected stats summary: %+v", stats.Summary)
	}
	if len(stats.NodeBottlenecks) == 0 || stats.NodeBottlenecks[0].NodeName != "财务复核" || stats.NodeBottlenecks[0].Acted != 3 {
		t.Fatalf("unexpected node bottlenecks: %+v", stats.NodeBottlenecks)
	}
	if len(stats.Approvers) == 0 || stats.Approvers[0].UserID != 2 || stats.Approvers[0].Handled != 3 {
		t.Fatalf("unexpected approvers leaderboard: %+v", stats.Approvers)
	}
}
