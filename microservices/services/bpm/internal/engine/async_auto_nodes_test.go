package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/bpm/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"
	"gorm.io/gorm"
)

// openSingleConnBPMDB creates an isolated SQLite DB with MaxOpenConns(1).
// If any DB transaction were held open while an external webhook or AI HTTP call
// blocks, any concurrent DB read or write on this pool would deadlock/time out.
func openSingleConnBPMDB(t *testing.T) (*gorm.DB, *Engine) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(
		&model.ProcessDefinition{}, &model.ProcessInstance{},
		&model.Task{}, &model.CcRecord{}, &model.ProcessLog{}, &model.CallbackJob{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	eng := New(db)
	eng.WebhookPolicy = webhookx.Policy{AllowHTTP: true, AllowPrivate: true}
	return db, eng
}

func assertConcurrentDBWriteSucceeds(t *testing.T, db *gorm.DB, label string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			return tx.Create(&model.ProcessLog{
				TenantID: 1, InstanceID: 999999, NodeID: "probe", Action: "probe_" + label,
			}).Error
		})
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("concurrent DB write during %s failed (tx still held?): %v", label, err)
		}
	case <-ctx.Done():
		t.Fatalf("concurrent DB write during %s timed out: DB transaction/lock is still held across external I/O", label)
	}
}

func TestWebhookDoesNotHoldDBTransactionOrPoolLock(t *testing.T) {
	db, eng := openSingleConnBPMDB(t)

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"synced":true}`))
	}))
	defer whSrv.Close()

	tree := `{
	  "version": 1,
	  "start": {
	    "id": "n_start", "name": "发起", "type": "start",
	    "next": {
	      "id": "n_first", "name": "初审", "type": "approval",
	      "assignee": {"type": "users", "userIds": [10]},
	      "next": {
	        "id": "n_wh", "name": "通知外部", "type": "webhook",
	        "webhook": {"url": "` + whSrv.URL + `", "method": "POST", "timeoutSec": 5},
	        "next": {"id": "n_final", "name": "终审", "type": "approval", "assignee": {"type": "users", "userIds": [20]}}
	      }
	    }
	  }
	}`
	if err := db.Create(&model.ProcessDefinition{
		TenantID: 1, Key: "wh_async", Version: 1, Name: "异步Webhook", Status: model.DefActive,
		NodeTree: model.JSONB(tree), BizType: model.BizTypeFlowForm,
	}).Error; err != nil {
		t.Fatalf("create def: %v", err)
	}

	startEff, err := eng.Start(StartInput{
		TenantID: 1, DefinitionKey: "wh_async", Title: "采购单", BizType: model.BizTypeFlowForm,
		BizID: "wh-1", InitiatorID: 1, FormSnapshot: []byte(`{"amount":100}`),
	})
	if err != nil || len(startEff.NewTasks) != 1 {
		t.Fatalf("start: eff=%+v err=%v", startEff, err)
	}

	type approveResult struct {
		eff *Effects
		err error
	}
	resCh := make(chan approveResult, 1)
	go func() {
		eff, err := eng.Approve(1, startEff.NewTasks[0].ID, 10, "同意")
		resCh <- approveResult{eff: eff, err: err}
	}()

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("webhook handler was not called in time")
	}

	// While webhook HTTP call is blocked, verify both DB reads and writes succeed on MaxOpenConns(1).
	var committed model.ProcessInstance
	if err := db.First(&committed, startEff.Instance.ID).Error; err != nil {
		t.Fatalf("read instance while webhook blocked: %v", err)
	}
	vars := parseVars(committed.Variables)
	if len(vars.PendingAuto) != 1 || vars.PendingAuto[0].NodeID != "n_wh" {
		t.Fatalf("expected claimed pending_auto for n_wh before HTTP finishes, got %+v", vars.PendingAuto)
	}
	assertConcurrentDBWriteSucceeds(t, db, "webhook")

	close(release)
	res := <-resCh
	if res.err != nil {
		t.Fatalf("approve failed: %v", res.err)
	}
	if len(res.eff.NewTasks) != 1 || res.eff.NewTasks[0].NodeID != "n_final" {
		t.Fatalf("want n_final task after webhook, got %+v", res.eff.NewTasks)
	}

	var updated model.ProcessInstance
	if err := db.First(&updated, startEff.Instance.ID).Error; err != nil {
		t.Fatalf("reload instance: %v", err)
	}
	finalVars := parseVars(updated.Variables)
	if len(finalVars.PendingAuto) != 0 {
		t.Fatalf("pending_auto not cleared after settle: %+v", finalVars.PendingAuto)
	}
	if finalVars.AutoOutputs["n_wh"] == nil {
		t.Fatalf("missing n_wh auto_outputs: %+v", finalVars.AutoOutputs)
	}
}

func TestAIReviewDoesNotHoldDBTransactionOrPoolLock(t *testing.T) {
	db, eng := openSingleConnBPMDB(t)

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	aiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"风险低，建议通过"}}]}`))
	}))
	defer aiSrv.Close()
	eng.SetAI(aiSrv.URL, "test-ai-tok", "gpt-4o-mini")

	tree := `{
	  "version": 1,
	  "start": {
	    "id": "n_start", "name": "发起", "type": "start",
	    "next": {
	      "id": "n_ai", "name": "AI初审", "type": "ai_review",
	      "aiReview": {"prompt": "评估风险"},
	      "next": {"id": "n_app", "name": "主管审批", "type": "approval", "assignee": {"type": "users", "userIds": [10]}}
	    }
	  }
	}`
	if err := db.Create(&model.ProcessDefinition{
		TenantID: 1, Key: "ai_async", Version: 1, Name: "异步AI审查", Status: model.DefActive,
		NodeTree: model.JSONB(tree), BizType: model.BizTypeFlowForm,
	}).Error; err != nil {
		t.Fatalf("create def: %v", err)
	}

	type startResult struct {
		eff *Effects
		err error
	}
	resCh := make(chan startResult, 1)
	go func() {
		eff, err := eng.Start(StartInput{
			TenantID: 1, DefinitionKey: "ai_async", Title: "合同审批", BizType: model.BizTypeFlowForm,
			BizID: "ai-1", InitiatorID: 1, FormSnapshot: []byte(`{"amount":3000}`),
		})
		resCh <- startResult{eff: eff, err: err}
	}()

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("AI review handler was not called in time")
	}

	assertConcurrentDBWriteSucceeds(t, db, "ai_review")

	close(release)
	res := <-resCh
	if res.err != nil {
		t.Fatalf("start failed: %v", res.err)
	}
	if len(res.eff.NewTasks) != 1 || res.eff.NewTasks[0].NodeID != "n_app" {
		t.Fatalf("want n_app task after ai_review, got %+v", res.eff.NewTasks)
	}
	finalVars := parseVars(res.eff.Instance.Variables)
	if len(finalVars.PendingAuto) != 0 {
		t.Fatalf("pending_auto not cleared: %+v", finalVars.PendingAuto)
	}
	outMap, _ := finalVars.AutoOutputs["n_ai"].(map[string]any)
	if outMap["summary"] != "风险低，建议通过" {
		t.Fatalf("unexpected ai auto_output: %+v", finalVars.AutoOutputs)
	}
}

func TestWebhookConcurrentCancelIsIdempotentAndNonBlocking(t *testing.T) {
	db, eng := openSingleConnBPMDB(t)

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer whSrv.Close()

	tree := `{
	  "version": 1,
	  "start": {
	    "id": "n_start", "name": "发起", "type": "start",
	    "next": {
	      "id": "n_wh", "name": "同步ERP", "type": "webhook",
	      "webhook": {"url": "` + whSrv.URL + `", "method": "POST", "timeoutSec": 5},
	      "next": {"id": "n_app", "name": "主管审批", "type": "approval", "assignee": {"type": "users", "userIds": [10]}}
	    }
	  }
	}`
	if err := db.Create(&model.ProcessDefinition{
		TenantID: 1, Key: "wh_cancel", Version: 1, Name: "取消竞态", Status: model.DefActive,
		NodeTree: model.JSONB(tree), BizType: model.BizTypeFlowForm,
	}).Error; err != nil {
		t.Fatalf("create def: %v", err)
	}

	type startResult struct {
		eff *Effects
		err error
	}
	resCh := make(chan startResult, 1)
	go func() {
		eff, err := eng.Start(StartInput{
			TenantID: 1, DefinitionKey: "wh_cancel", Title: "待撤销单", BizType: model.BizTypeFlowForm,
			BizID: "biz-cancel", InitiatorID: 7, FormSnapshot: []byte(`{}`),
		})
		resCh <- startResult{eff: eff, err: err}
	}()

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("webhook not invoked")
	}

	// Instance is already committed; Cancel must succeed immediately without waiting on webhook.
	var inst model.ProcessInstance
	if err := db.Where("biz_id = ?", "biz-cancel").First(&inst).Error; err != nil {
		t.Fatalf("load committed instance: %v", err)
	}
	cancelEff, err := eng.Cancel(1, inst.ID, 7)
	if err != nil {
		t.Fatalf("cancel while webhook blocked failed: %v", err)
	}
	if cancelEff.Instance.Status != model.InstCanceled {
		t.Fatalf("want canceled, got %s", cancelEff.Instance.Status)
	}

	close(release)
	res := <-resCh
	if res.err != nil {
		t.Fatalf("start returned error after concurrent cancel: %v", res.err)
	}
	if res.eff.Instance.Status != model.InstCanceled {
		t.Fatalf("expected canceled instance preserved, got %s", res.eff.Instance.Status)
	}

	var taskCount int64
	if err := db.Model(&model.Task{}).Where("instance_id = ?", inst.ID).Count(&taskCount).Error; err != nil {
		t.Fatalf("count tasks: %v", err)
	}
	if taskCount != 0 {
		t.Fatalf("expected 0 tasks created after concurrent cancel, got %d", taskCount)
	}
}

func TestWebhookFailureSuspendAndResumeWithoutHoldingTX(t *testing.T) {
	db, eng := openSingleConnBPMDB(t)

	var calls atomic.Int32
	enteredSecond := make(chan struct{}, 1)
	releaseSecond := make(chan struct{})
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 1 {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`upstream down`))
			return
		}
		select {
		case enteredSecond <- struct{}{}:
		default:
		}
		<-releaseSecond
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"recovered":true}`))
	}))
	defer whSrv.Close()

	tree := `{
	  "version": 1,
	  "start": {
	    "id": "n_start", "name": "发起", "type": "start",
	    "next": {
	      "id": "n_wh", "name": "同步ERP", "type": "webhook",
	      "webhook": {"url": "` + whSrv.URL + `", "method": "POST", "onError": "suspend", "timeoutSec": 5},
	      "next": {"id": "n_app", "name": "主管审批", "type": "approval", "assignee": {"type": "users", "userIds": [10]}}
	    }
	  }
	}`
	if err := db.Create(&model.ProcessDefinition{
		TenantID: 1, Key: "wh_resume", Version: 1, Name: "挂起恢复", Status: model.DefActive,
		NodeTree: model.JSONB(tree), BizType: model.BizTypeFlowForm,
	}).Error; err != nil {
		t.Fatalf("create def: %v", err)
	}

	startEff, err := eng.Start(StartInput{
		TenantID: 1, DefinitionKey: "wh_resume", Title: "采购", BizType: model.BizTypeFlowForm,
		BizID: "wh-res-1", InitiatorID: 1, FormSnapshot: []byte(`{}`),
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if startEff.Instance.Status != model.InstSuspended || startEff.Instance.CurrentNodeID != "n_wh" {
		t.Fatalf("want suspended at n_wh, got status=%s node=%s", startEff.Instance.Status, startEff.Instance.CurrentNodeID)
	}
	if len(parseVars(startEff.Instance.Variables).PendingAuto) != 0 {
		t.Fatalf("expected pending_auto cleared on suspend")
	}

	type resumeResult struct {
		eff *Effects
		err error
	}
	resCh := make(chan resumeResult, 1)
	go func() {
		eff, err := eng.Resume(1, startEff.Instance.ID, 99, nil, nil, "重试下游")
		resCh <- resumeResult{eff: eff, err: err}
	}()

	select {
	case <-enteredSecond:
	case <-time.After(3 * time.Second):
		t.Fatal("second webhook attempt not called on resume")
	}
	assertConcurrentDBWriteSucceeds(t, db, "resume_webhook")

	close(releaseSecond)
	res := <-resCh
	if res.err != nil {
		t.Fatalf("resume failed: %v", res.err)
	}
	if res.eff.Instance.Status != model.InstRunning || len(res.eff.NewTasks) != 1 || res.eff.NewTasks[0].NodeID != "n_app" {
		t.Fatalf("unexpected resume outcome: status=%s tasks=%+v", res.eff.Instance.Status, res.eff.NewTasks)
	}
}

func TestParallelBranchesWithWebhooksAndChainedAIReview(t *testing.T) {
	db, eng := openSingleConnBPMDB(t)

	var whCount atomic.Int32
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		whCount.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer whSrv.Close()

	aiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"并行汇总审查通过"}}]}`))
	}))
	defer aiSrv.Close()
	eng.SetAI(aiSrv.URL, "", "gpt-4o-mini")

	tree := `{
	  "version": 1,
	  "start": {
	    "id": "n_start", "name": "发起", "type": "start",
	    "next": {
	      "id": "n_par", "name": "并行通知", "type": "parallel",
	      "branches": [
	        {"id": "b1", "name": "分支1", "next": {"id": "n_wh1", "name": "WH1", "type": "webhook", "webhook": {"url": "` + whSrv.URL + `", "method": "POST"}}},
	        {"id": "b2", "name": "分支2", "next": {"id": "n_wh2", "name": "WH2", "type": "webhook", "webhook": {"url": "` + whSrv.URL + `", "method": "POST"}}}
	      ],
	      "next": {
	        "id": "n_ai", "name": "AI汇审", "type": "ai_review",
	        "aiReview": {"prompt": "复核"},
	        "next": {"id": "n_ceo", "name": "终审", "type": "approval", "assignee": {"type": "users", "userIds": [88]}}
	      }
	    }
	  }
	}`
	if err := db.Create(&model.ProcessDefinition{
		TenantID: 1, Key: "par_auto", Version: 1, Name: "并行自动节点", Status: model.DefActive,
		NodeTree: model.JSONB(tree), BizType: model.BizTypeFlowForm,
	}).Error; err != nil {
		t.Fatalf("create def: %v", err)
	}

	eff, err := eng.Start(StartInput{
		TenantID: 1, DefinitionKey: "par_auto", Title: "并行自动测试", BizType: model.BizTypeFlowForm,
		BizID: "par-auto-1", InitiatorID: 1, FormSnapshot: []byte(`{"x":1}`),
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if whCount.Load() != 2 {
		t.Fatalf("expected 2 parallel webhooks executed, got %d", whCount.Load())
	}
	if len(eff.NewTasks) != 1 || eff.NewTasks[0].NodeID != "n_ceo" || eff.NewTasks[0].AssigneeID != 88 {
		t.Fatalf("expected n_ceo task after parallel auto join + ai_review, got %+v", eff.NewTasks)
	}
	rawOutputs, _ := json.Marshal(parseVars(eff.Instance.Variables).AutoOutputs)
	if len(parseVars(eff.Instance.Variables).AutoOutputs) != 3 {
		t.Fatalf("expected 3 auto_outputs (n_wh1, n_wh2, n_ai), got %s", string(rawOutputs))
	}
}
