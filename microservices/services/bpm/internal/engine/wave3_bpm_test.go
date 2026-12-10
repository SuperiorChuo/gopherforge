package engine

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/bpm/internal/flow"
	"github.com/go-admin-kit/services/bpm/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"
	"gorm.io/gorm"
)

func openWave3BPMDB(t *testing.T) (*gorm.DB, *Engine) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&model.ProcessDefinition{}, &model.ProcessInstance{},
		&model.Task{}, &model.CcRecord{}, &model.ProcessLog{}, &model.CallbackJob{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db, New(db)
}

func TestWave3ParallelForkJoinAndWebhookAndAIReview(t *testing.T) {
	db, eng := openWave3BPMDB(t)
	webhookCalled := false
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		webhookCalled = true
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer whSrv.Close()

	aiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"表单完整，金额在常规范围内，建议通过"}}]}`))
	}))
	defer aiSrv.Close()

	eng.WebhookPolicy = webhookx.Policy{AllowHTTP: true, AllowPrivate: true}
	eng.SetAI(aiSrv.URL, "tok", "gpt-4o-mini")

	tree := `{
	  "version": 1,
	  "start": {
	    "id": "n_start", "name": "发起", "type": "start",
	    "next": {
	      "id": "n_ai", "name": "AI预审", "type": "ai_review",
	      "aiReview": {"prompt": "核对采购金额"},
	      "next": {
	        "id": "n_par", "name": "并行会签", "type": "parallel",
	        "branches": [
	          {"id": "b_fin", "name": "财务分支", "next": {"id": "n_fin", "name": "财务审批", "type": "approval", "assignee": {"type": "users", "userIds": [10]}}},
	          {"id": "b_leg", "name": "法务分支", "next": {"id": "n_leg", "name": "法务审批", "type": "approval", "assignee": {"type": "users", "userIds": [20]}}}
	        ],
	        "next": {
	          "id": "n_wh", "name": "通知ERP", "type": "webhook",
	          "webhook": {"url": "` + whSrv.URL + `", "method": "POST"},
	          "next": {"id": "n_ceo", "name": "终审", "type": "approval", "assignee": {"type": "users", "userIds": [30]}}
	        }
	      }
	    }
	  }
	}`
	sc, err := flow.Parse([]byte(tree))
	if err != nil {
		t.Fatalf("parse tree: %v", err)
	}
	if err := flow.Validate(sc); err != nil {
		t.Fatalf("validate tree: %v", err)
	}

	def := &model.ProcessDefinition{
		TenantID: 1, Key: "par_demo", Version: 1, Name: "并行+自动化", Status: model.DefActive,
		NodeTree: model.JSONB(tree), BizType: model.BizTypeFlowForm,
	}
	if err := db.Create(def).Error; err != nil {
		t.Fatalf("create def: %v", err)
	}

	eff, err := eng.Start(StartInput{
		TenantID: 1, DefinitionKey: "par_demo", Title: "采购合同", BizType: model.BizTypeFlowForm, BizID: "f1",
		InitiatorID: 1, FormSnapshot: []byte(`{"amount":5000}`),
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if len(eff.NewTasks) != 2 {
		t.Fatalf("want 2 parallel tasks (fin+leg), got %d", len(eff.NewTasks))
	}

	// 完成财务分支后，法务未完成，不能触发后续 webhook 与 CEO 审批
	eff1, err := eng.Approve(1, eff.NewTasks[0].ID, eff.NewTasks[0].AssigneeID, "财务通过")
	if err != nil {
		t.Fatalf("approve fin: %v", err)
	}
	if webhookCalled || len(eff1.NewTasks) != 0 {
		t.Fatalf("should wait for sibling branch before joining! webhook=%v newTasks=%d", webhookCalled, len(eff1.NewTasks))
	}

	// 完成法务分支 → 自动汇合 → 触发 Webhook → 创建终审任务
	eff2, err := eng.Approve(1, eff.NewTasks[1].ID, eff.NewTasks[1].AssigneeID, "法务通过")
	if err != nil {
		t.Fatalf("approve leg: %v", err)
	}
	if !webhookCalled {
		t.Fatal("expected webhook node to fire after parallel join")
	}
	if len(eff2.NewTasks) != 1 || eff2.NewTasks[0].NodeID != "n_ceo" {
		t.Fatalf("want n_ceo task after join+webhook, got %+v", eff2.NewTasks)
	}

	// 测试催办 + 5 分钟冷却拦截
	_, tasks, err := eng.Remind(1, eff.Instance.ID, 1, false, "请加急处理")
	if err != nil || len(tasks) != 1 {
		t.Fatalf("remind: err=%v tasks=%d", err, len(tasks))
	}
	if _, _, err := eng.Remind(1, eff.Instance.ID, 1, false, "再次催办"); err != ErrRemindCooldown {
		t.Fatalf("want ErrRemindCooldown, got %v", err)
	}

	// 测试退回任意历史节点（从 CEO 直接退回到财务审批 n_fin）
	retEff, err := eng.ReturnToNode(1, eff2.NewTasks[0].ID, 30, "node", "n_fin", "退回财务补材料")
	if err != nil {
		t.Fatalf("return to node: %v", err)
	}
	if len(retEff.NewTasks) != 1 || retEff.NewTasks[0].NodeID != "n_fin" {
		t.Fatalf("want n_fin reopened, got %+v", retEff.NewTasks)
	}
}

func TestWave3EditableFormWritebackAndResumeSuspended(t *testing.T) {
	db, eng := openWave3BPMDB(t)
	formSchema := `{"version":1,"fields":[
	  {"key":"title","label":"标题","type":"input","required":true},
	  {"key":"audit_note","label":"审核批注","type":"input"}
	]}`
	tree := `{
	  "version": 1,
	  "start": {
	    "id": "n_start", "name": "发起", "type": "start",
	    "next": {
	      "id": "n_edit", "name": "初审", "type": "approval",
	      "assignee": {"type": "users", "userIds": [10]},
	      "fieldPerms": {"title": "readonly", "audit_note": "editable"},
	      "next": {
	        "id": "n_empty", "name": "待定审批", "type": "approval",
	        "assignee": {"type": "dept_leader", "emptyFallback": "suspend"}
	      }
	    }
	  }
	}`
	def := &model.ProcessDefinition{
		TenantID: 1, Key: "edit_resume", Version: 1, Name: "编辑与恢复", Status: model.DefActive,
		NodeTree: model.JSONB(tree), FormSchema: model.JSONB(formSchema), BizType: model.BizTypeFlowForm,
	}
	if err := db.Create(def).Error; err != nil {
		t.Fatalf("create def: %v", err)
	}

	eff, err := eng.Start(StartInput{
		TenantID: 1, DefinitionKey: "edit_resume", Title: "费用报销", BizType: model.BizTypeFlowForm, BizID: "e1",
		InitiatorID: 1, FormSnapshot: []byte(`{"title":"差旅报销"}`),
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}

	// 尝试修改 readonly 字段 title 应拒绝
	if _, err := eng.ApproveWithForm(1, eff.NewTasks[0].ID, 10, "ok", map[string]any{"title": "篡改"}); err == nil || !strings.Contains(err.Error(), "不可编辑") {
		t.Fatalf("want readonly rejection, got %v", err)
	}

	// 修改 editable 字段 audit_note 成功并推进到 n_empty（因无选人而挂起）
	eff2, err := eng.ApproveWithForm(1, eff.NewTasks[0].ID, 10, "通过", map[string]any{"audit_note": "已核票据"})
	if err != nil {
		t.Fatalf("approve editable: %v", err)
	}
	if eff2.Instance.Status != model.InstSuspended {
		t.Fatalf("want suspended at n_empty, got %s", eff2.Instance.Status)
	}
	snap := map[string]any{}
	_ = json.Unmarshal(eff2.Instance.FormSnapshot, &snap)
	if snap["audit_note"] != "已核票据" {
		t.Fatalf("expected audit_note written back, snap=%v", snap)
	}

	// 管理员指定审批人恢复挂起实例
	resEff, err := eng.Resume(1, eff2.Instance.ID, 99, nil, map[string][]uint64{"n_empty": {88}}, "补指派主管")
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if resEff.Instance.Status != model.InstRunning || len(resEff.NewTasks) != 1 || resEff.NewTasks[0].AssigneeID != 88 {
		t.Fatalf("resume result: status=%s tasks=%+v", resEff.Instance.Status, resEff.NewTasks)
	}
}
