package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	store "github.com/go-admin-kit/services/cc/internal/store/cc"
)

func TestCallScopedHoldsAcrossCompletionOrders(t *testing.T) {
	for _, first := range []string{"hangup", "cdr"} {
		t.Run(first, func(t *testing.T) {
			ctx := context.Background()
			s, r := newTestServerWithBilling(t)
			if _, err := s.Store.Recharge(ctx, 1, 1000, 1, "test"); err != nil {
				t.Fatal(err)
			}
			rate, err := s.Store.UpsertRate(ctx, &store.CCRate{TenantID: 1, Prefix: "555", RatePerMin: 60, BillingStep: 60})
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			for _, id := range []string{"active-A", "active-B", "active-A"} {
				_, _, status, msg := s.reservePrepaid(ctx, 1, rate, id)
				if status != 0 {
					t.Fatal(status, msg)
				}
			}
			checkActive := func(want int, checkExpiry bool) {
				t.Helper()
				var holds []store.CCPrepaidHold
				if err := s.Store.DB().Where("active = ?", true).Find(&holds).Error; err != nil {
					t.Fatal(err)
				}
				if len(holds) != want {
					t.Fatalf("active=%+v want %d", holds, want)
				}
				if want == 1 && (holds[0].CallID != "active-B" || holds[0].AmountFen != 60) {
					t.Fatalf("other call lost: %+v", holds)
				}
				for _, h := range holds {
					if checkExpiry && h.ExpiresAt.Before(now.Add(time.Duration(h.MaxDuration)*time.Second)) {
						t.Fatalf("early expiry: %+v", h)
					}
				}
			}
			checkActive(2, true)
			settled := false
			notify := func(kind string) {
				t.Helper()
				if kind == "hangup" {
					w := postWebhook(r, envelope("call.hangup", "active-A", map[string]any{"direction": "outbound", "callee": "5550100", "duration_sec": 8}), "")
					if w.Code != 200 {
						t.Fatal(w.Code, w.Body.String())
					}
				} else {
					settled = true
					w := postCDR(t, r, map[string]string{"uuid": "active-A", "direction": "outbound", "destination_number": "5550100", "billsec": "8"})
					if w.Code != 200 {
						t.Fatal(w.Code, w.Body.String())
					}
				}
				if settled {
					checkActive(1, false)
				} else {
					checkActive(2, false)
				}
			}
			notify(first)
			notify("hangup")
			notify("cdr")
			notify("cdr")
			acc, err := s.Store.GetOrCreateAccount(ctx, 1)
			if err != nil || acc.Balance != 940 {
				t.Fatal(acc, err)
			}
			_, _, status, _ := s.reservePrepaid(ctx, 1, rate, "active-A")
			if status != http.StatusConflict {
				t.Fatalf("settled call acquired a second hold: %d", status)
			}
		})
	}
}

func TestSettlementPersistsAcrossPricingAndDebitFailures(t *testing.T) {
	ctx := context.Background()
	s, r := newTestServerWithBilling(t)
	db := s.Store.DB()
	exec := func(q string) {
		t.Helper()
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	rate, err := s.Store.UpsertRate(ctx, &store.CCRate{TenantID: 1, Prefix: "555", RatePerMin: 60, BillingStep: 60})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Store.Recharge(ctx, 1, 500, 1, "test"); err != nil {
		t.Fatal(err)
	}
	get := func(id string) store.CCSettlement {
		t.Helper()
		var j store.CCSettlement
		if err := db.Where("call_id = ?", id).Take(&j).Error; err != nil {
			t.Fatal(err)
		}
		return j
	}
	delivery := func(id, number string, expect int) {
		t.Helper()
		w := postCDR(t, r, map[string]string{"uuid": id, "direction": "outbound", "destination_number": number, "billsec": "10"})
		if w.Code != expect {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	retry := func() error {
		t.Helper()
		if err := db.Model(&store.CCSettlement{}).Where("status = ?", "pending").Update("next_attempt", time.Now().Add(-time.Second)).Error; err != nil {
			t.Fatal(err)
		}
		return store.NewWithDB(db).ReconcileSettlements(ctx)
	}

	// A transport ACK is impossible if persisting the outbox fails.
	exec("CREATE TRIGGER no_job BEFORE INSERT ON cc_call_settlements BEGIN SELECT RAISE(ABORT,'job unavailable'); END")
	delivery("recover", "5550100", 503)
	var calls, raw int64
	db.Model(&store.Call{}).Where("call_id = ?", "recover").Count(&calls)
	db.Model(&store.WebhookLog{}).Where("call_id = ?", "recover").Count(&raw)
	if calls != 0 || raw != 0 {
		t.Fatal("partial receipt", calls, raw)
	}
	exec("DROP TRIGGER no_job")

	// The raw receipt and job survive a pricing outage, irrespective of a PBX retry.
	exec("ALTER TABLE cc_rate_versions RENAME TO temporarily_offline")
	delivery("recover", "5550100", 200)
	delivery("free", "8880100", 200)
	if j := get("recover"); j.Status != "pending" || j.Attempts != 1 || j.LastError == "" {
		t.Fatal(j)
	}
	exec("ALTER TABLE temporarily_offline RENAME TO cc_rate_versions")
	rate.RatePerMin = 90
	if _, err = s.Store.UpsertRate(ctx, rate); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Store.DeleteRate(ctx, 1, rate.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Store.UpsertRate(ctx, &store.CCRate{TenantID: 1, Prefix: "888", RatePerMin: 100, BillingStep: 60}); err != nil {
		t.Fatal(err)
	}
	exec("CREATE TRIGGER no_debit BEFORE INSERT ON cc_call_charges BEGIN SELECT RAISE(ABORT,'ledger unavailable'); END")
	if err := retry(); err == nil {
		t.Fatal("debit failure was hidden")
	}
	if j := get("free"); j.Status != "free" {
		t.Fatal(j)
	}
	if j := get("recover"); j.Status != "pending" || j.Attempts != 2 {
		t.Fatal(j)
	}
	var debt store.CCPrepaidHold
	if err := db.Where("call_id = ?", "recover").Take(&debt).Error; err != nil || !debt.Active || !debt.Pending || debt.AmountFen != 60 {
		t.Fatal(debt, err)
	}
	if err := db.Model(&debt).Update("expires_at", time.Now().Add(-time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	// Neither a late zero-duration notification nor the stale-call sweep releases a priced debt.
	if w := postWebhook(r, envelope("call.hangup", "recover", map[string]any{"direction": "outbound", "duration_sec": 0}), ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if err := s.Store.ReconcileSettlements(ctx); err != nil {
		t.Fatal(err)
	}
	_, status, _ := s.checkPrepaidAffordable(ctx, 1, &store.CCRate{RatePerMin: 450, BillingStep: 60})
	if status != http.StatusPaymentRequired {
		t.Fatalf("priced debt available for spending: %d", status)
	}

	exec("DROP TRIGGER no_debit")
	if err := retry(); err != nil {
		t.Fatal(err)
	}
	delivery("recover", "5550100", 200)
	delivery("free", "8880100", 200)
	if j := get("recover"); j.Status != "charged" || j.Amount != 60 || j.RateID != rate.ID {
		t.Fatal(j)
	}
	acc, err := s.Store.GetOrCreateAccount(ctx, 1)
	if err != nil || acc.Balance != 440 {
		t.Fatal(acc, err)
	}
	var charges int64
	db.Model(&store.CCCallCharge{}).Count(&charges)
	if charges != 1 {
		t.Fatalf("charge rows=%d", charges)
	}

	// Legacy completed rows retain version zero. A redelivery after rollout
	// may archive metadata but must never opt the old record into charging.
	if err := db.Create(&store.Call{CallID: "legacy", TenantID: 1, Status: "hangup", Direction: "outbound"}).Error; err != nil {
		t.Fatal(err)
	}
	delivery("legacy", "8880100", 200)
	if j := get("legacy"); j.Status != "legacy" {
		t.Fatal(j)
	}
}

func TestIncompleteCDRWaitsForBillSecondsAndCallMetadata(t *testing.T) {
	ctx := context.Background()
	s, r := newTestServerWithBilling(t)
	if _, err := s.Store.Recharge(ctx, 1, 200, 1, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpsertRate(ctx, &store.CCRate{TenantID: 1, Prefix: "555", RatePerMin: 60, BillingStep: 60}); err != nil {
		t.Fatal(err)
	}
	const id = "incomplete"
	if w := postCDR(t, r, map[string]string{"uuid": id, "direction": "outbound"}); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := postWebhook(r, envelope("call.hangup", id, map[string]any{"callee": "5550100", "direction": "outbound", "duration_sec": 95}), ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	var j store.CCSettlement
	if err := s.Store.DB().Where("call_id = ?", id).Take(&j).Error; err != nil || j.Status != "pending" || j.BillSec != -1 {
		t.Fatal(j, err)
	}
	if w := postCDR(t, r, map[string]string{"uuid": id, "direction": "outbound", "billsec": "8"}); w.Code != 200 {
		t.Fatal(w.Code)
	}
	j = store.CCSettlement{}
	if err := s.Store.DB().Where("call_id = ?", id).Take(&j).Error; err != nil || j.Status != "charged" || j.Amount != 60 || j.BillSec != 8 {
		t.Fatal(j, err)
	}
}

func TestUpgradeClassifiesOngoingAndRecentLegacyHangups(t *testing.T) {
	ctx := context.Background()
	s, r := newTestServerWithBilling(t)
	if _, err := s.Store.UpsertRate(ctx, &store.CCRate{TenantID: 1, Prefix: "555", RatePerMin: 60, BillingStep: 60}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, tc := range []struct {
		id, status, want string
		priorCDR         bool
	}{
		{"ongoing", "answered", "charged", false}, {"unfinished", "hangup", "review", false}, {"archived", "hangup", "legacy", true},
	} {
		row := store.Call{CallID: tc.id, TenantID: 1, Direction: "outbound", Callee: "5550100", Status: tc.status, AnsweredAt: &now}
		if tc.status == "hangup" {
			row.EndedAt = &now
		}
		if err := s.Store.DB().Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		if tc.priorCDR {
			if err := s.Store.LogWebhook(ctx, "cdr.json", tc.id, "{}"); err != nil {
				t.Fatal(err)
			}
		}
		if w := postCDR(t, r, map[string]string{"uuid": tc.id, "direction": "outbound", "destination_number": "5550100", "billsec": "8"}); w.Code != 200 {
			t.Fatal(w.Code)
		}
		var job store.CCSettlement
		if err := s.Store.DB().Where("call_id = ?", tc.id).Take(&job).Error; err != nil || job.Status != tc.want {
			t.Fatal(tc, job, err)
		}
	}
}

func TestCDRCallflowAttributesTenantBeforeFirstWebhook(t *testing.T) {
	ctx := context.Background()
	s, r := newTestServerWithBilling(t)
	bindExt(t, s, 3, 9, "3001")
	if _, err := s.Store.UpsertRate(ctx, &store.CCRate{TenantID: 3, Prefix: "555", RatePerMin: 60, BillingStep: 60}); err != nil {
		t.Fatal(err)
	}
	const raw = `{"variables":{"uuid":"from-callflow","direction":"outbound","billsec":"8"},"callflow":[{"caller_profile":{"caller_id_number":"3001","destination_number":"5550100"}}]}`
	receive := func() int {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/cc/cdr", strings.NewReader(raw))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code
	}
	if err := s.Store.DB().Exec("ALTER TABLE cc_agents RENAME TO unavailable_agents").Error; err != nil {
		t.Fatal(err)
	}
	if status := receive(); status != 503 {
		t.Fatal("lookup failure", status)
	}
	if err := s.Store.DB().Exec("ALTER TABLE unavailable_agents RENAME TO cc_agents").Error; err != nil {
		t.Fatal(err)
	}
	if status := receive(); status != 200 {
		t.Fatal("redelivery", status)
	}
	var job store.CCSettlement
	if err := s.Store.DB().Where("call_id = ?", "from-callflow").Take(&job).Error; err != nil || job.TenantID != 3 || job.Amount != 60 || job.Status != "charged" {
		t.Fatal(job, err)
	}
}
