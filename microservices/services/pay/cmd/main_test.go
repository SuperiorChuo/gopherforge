package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/pay/internal/config"
	"github.com/go-admin-kit/services/pay/internal/model"
	"github.com/go-admin-kit/services/pay/internal/store/pay"
	"gorm.io/gorm"
)

func newCmdTestStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	st, err := store.NewWithDB(db)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return st
}

func TestDeliverCallbacksOrderAndRefundSuccess(t *testing.T) {
	st := newCmdTestStore(t)
	o, err := st.CreateOrder(context.Background(), 1, "crm_contract", "c-100", "合同款", 1200, time.Hour)
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	if _, err := st.ApplyPaid(context.Background(), 1, o.OrderNo, "TX-100", 1200); err != nil {
		t.Fatalf("apply paid: %v", err)
	}
	rf, err := st.CreateRefund(context.Background(), 1, o.OrderNo, 500, "部分退", 1)
	if err != nil {
		t.Fatalf("create refund: %v", err)
	}
	if _, err := st.ApplyRefundResult(context.Background(), 1, rf.RefundNo, "RF-100", true); err != nil {
		t.Fatalf("apply refund: %v", err)
	}

	var received []map[string]any
	var gotToken atomic.Value
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken.Store(r.Header.Get("X-Internal-Token"))
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode callback: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		received = append(received, body)
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	cfg := config.Config{
		CallbackTargets:     map[string]string{"crm_contract": ts.URL},
		CallbackToken:       "cb-secret",
		CallbackMaxAttempts: 3,
	}
	if err := deliverCallbacksOnce(context.Background(), st, cfg, ts.Client()); err != nil {
		t.Fatalf("deliverCallbacksOnce: %v", err)
	}

	if len(received) != 2 {
		t.Fatalf("received %d callbacks, want 2", len(received))
	}
	if gotToken.Load() != "cb-secret" {
		t.Fatalf("X-Internal-Token = %v, want cb-secret", gotToken.Load())
	}
	if received[0]["kind"] != "order" || received[0]["order_no"] != o.OrderNo || int(received[0]["amount_cents"].(float64)) != 1200 {
		t.Fatalf("unexpected order callback: %+v", received[0])
	}
	if received[1]["kind"] != "refund" || received[1]["refund_no"] != rf.RefundNo || int(received[1]["refund_amount_cents"].(float64)) != 500 {
		t.Fatalf("unexpected refund callback: %+v", received[1])
	}

	// Both jobs must be deleted upon 2xx
	remaining, err := st.ListCallbackJobs(1, "", 10)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("remaining jobs = %d err=%v, want 0", len(remaining), err)
	}
}

func TestDeliverCallbacksFailuresAndMissingRecordsRetry(t *testing.T) {
	st := newCmdTestStore(t)
	o, _ := st.CreateOrder(context.Background(), 1, "unregistered_biz", "u-1", "test", 300, time.Hour)
	_, _ = st.ApplyPaid(context.Background(), 1, o.OrderNo, "TX-U1", 300)

	// 1. Unregistered biz_type retries and hits dead at maxAttempts=1
	cfg := config.Config{
		CallbackTargets:     map[string]string{},
		CallbackMaxAttempts: 1,
	}
	if err := deliverCallbacksOnce(context.Background(), st, cfg, &http.Client{Timeout: 2 * time.Second}); err != nil {
		t.Fatalf("deliver unregistered: %v", err)
	}
	deadJobs, _ := st.ListCallbackJobs(1, "dead", 10)
	if len(deadJobs) != 1 || deadJobs[0].Attempts != 1 {
		t.Fatalf("expected 1 dead job for unregistered biz_type, got %+v", deadJobs)
	}

	// 2. Non-2xx response increments attempts and records "http 503"
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer ts.Close()

	o2, _ := st.CreateOrder(context.Background(), 1, "flaky", "f-1", "test", 400, time.Hour)
	_, _ = st.ApplyPaid(context.Background(), 1, o2.OrderNo, "TX-F1", 400)
	cfg2 := config.Config{
		CallbackTargets:     map[string]string{"flaky": ts.URL},
		CallbackMaxAttempts: 5,
	}
	if err := deliverCallbacksOnce(context.Background(), st, cfg2, ts.Client()); err != nil {
		t.Fatalf("deliver 503: %v", err)
	}
	pendingJobs, _ := st.ListCallbackJobs(1, "pending", 10)
	if len(pendingJobs) != 1 || pendingJobs[0].Attempts != 1 || pendingJobs[0].LastError != "http 503" {
		t.Fatalf("unexpected retry state: %+v", pendingJobs)
	}

	// 3. Refund callback with missing refund row must retry instead of sending partial payload
	var called atomic.Int32
	tsOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer tsOK.Close()

	ghostJob := &model.CallbackJob{
		TenantID: 1, OrderID: o2.ID, Kind: "refund", RefundID: 999999,
		NextAt: time.Now().Add(-time.Second), Status: "pending",
	}
	if err := st.DB().Create(ghostJob).Error; err != nil {
		t.Fatalf("create ghost refund job: %v", err)
	}
	deliverOne(context.Background(), st, config.Config{
		CallbackTargets:     map[string]string{"flaky": tsOK.URL},
		CallbackMaxAttempts: 3,
	}, tsOK.Client(), ghostJob)
	if called.Load() != 0 {
		t.Fatalf("ghost refund job must NOT deliver partial callback, got %d calls", called.Load())
	}
	var refreshed model.CallbackJob
	st.DB().First(&refreshed, ghostJob.ID)
	if refreshed.Attempts != 1 {
		t.Fatalf("expected ghost refund job attempts=1, got %+v", refreshed)
	}
}
