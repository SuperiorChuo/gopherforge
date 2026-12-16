package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

func openCCTenantScopeTestStore(t *testing.T) *Store {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&Call{}, &WebhookLog{}, &Agent{}, &Contact{},
		&CCPrepaidHold{}, &CCRateVersion{}, &CCSettlement{},
		&CCRate{}, &CCBillingAccount{}, &CCCallCharge{}, &CCAccountTxn{}, &CCBill{},
		&CCRiskPolicy{}, &CCRiskListEntry{}, &CCRiskAttempt{},
		&CCQcResult{}, &CCTranscribeJob{}, &CCVoiceNotify{},
		&CCCampaign{}, &CCCampaignLead{}, &CCAgentStatusLog{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return NewWithDB(db)
}

func TestCCZeroTenantFailsClosedAndCrossTenantWorkersSucceed(t *testing.T) {
	st := openCCTenantScopeTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()

	// Seed tenant 1 and tenant 2 rows across CC tables.
	if _, err := st.ApplyEvent(ctx, "call.hangup", &Call{
		CallID: "call-t1", TenantID: 1, Direction: "outbound", Status: "hangup",
		Caller: "1001", Callee: "13800001111", AgentExt: "1001", Recording: "/rec/t1.wav",
		DurationSec: 45, StartedAt: &now, EndedAt: &now,
	}); err != nil {
		t.Fatalf("seed call t1: %v", err)
	}
	if _, err := st.ApplyEvent(ctx, "call.hangup", &Call{
		CallID: "call-t2", TenantID: 2, Direction: "outbound", Status: "hangup",
		Caller: "2001", Callee: "13900002222", AgentExt: "2001", Recording: "/rec/t2.wav",
		DurationSec: 30, StartedAt: &now, EndedAt: &now,
	}); err != nil {
		t.Fatalf("seed call t2: %v", err)
	}
	if _, err := st.BindAgent(ctx, &Agent{TenantID: 1, UserID: 11, Extension: "1001", DisplayName: "T1 Agent"}); err != nil {
		t.Fatalf("seed agent t1: %v", err)
	}
	if _, err := st.BindAgent(ctx, &Agent{TenantID: 2, UserID: 22, Extension: "2001", DisplayName: "T2 Agent"}); err != nil {
		t.Fatalf("seed agent t2: %v", err)
	}
	rate1, err := st.UpsertRate(ctx, &CCRate{TenantID: 1, Prefix: "138", RatePerMin: 60, BillingStep: 60})
	if err != nil {
		t.Fatalf("seed rate t1: %v", err)
	}
	if _, err := st.UpsertRate(ctx, &CCRate{TenantID: 2, Prefix: "139", RatePerMin: 80, BillingStep: 60}); err != nil {
		t.Fatalf("seed rate t2: %v", err)
	}
	if _, err := st.Recharge(ctx, 1, 500, 1, "seed t1"); err != nil {
		t.Fatalf("recharge t1: %v", err)
	}
	if _, err := st.Recharge(ctx, 2, 200, 2, "seed t2"); err != nil {
		t.Fatalf("recharge t2: %v", err)
	}
	if _, err := st.ChargeCall(ctx, &CCCallCharge{
		TenantID: 1, CallID: "call-t1", Caller: "1001", Callee: "13800001111",
		BillSec: 45, RateID: rate1.ID, Amount: 60, CreatedAt: now,
	}); err != nil {
		t.Fatalf("charge t1: %v", err)
	}
	contact1, err := st.UpsertContact(ctx, &Contact{TenantID: 1, Number: "13800001111", Name: "Alice T1"})
	if err != nil {
		t.Fatalf("seed contact t1: %v", err)
	}
	if _, err := st.CreateRiskList(ctx, &CCRiskListEntry{TenantID: 1, Number: "001", Match: "prefix", ListType: "black"}); err != nil {
		t.Fatalf("seed risk list t1: %v", err)
	}
	if err := st.RecordRiskAttempt(ctx, 1, "1001", "13800001111", now.Add(-2*time.Hour)); err != nil {
		t.Fatalf("seed risk attempt t1: %v", err)
	}
	if err := st.UpsertQcResult(ctx, &CCQcResult{TenantID: 1, CallID: "call-t1", Score: 92}); err != nil {
		t.Fatalf("seed qc t1: %v", err)
	}
	tJob1, _, err := st.EnqueueTranscribeJob(ctx, 1, "call-t1", "t1.wav", 11, 3, 10)
	if err != nil {
		t.Fatalf("seed transcribe t1: %v", err)
	}
	camp1 := &CCCampaign{TenantID: 1, Name: "Camp T1", Status: "running"}
	if err := st.CreateCampaign(ctx, camp1); err != nil {
		t.Fatalf("seed campaign t1: %v", err)
	}
	if _, _, err := st.ImportCampaignLeads(ctx, 1, camp1.ID, []ImportLeadItem{{Phone: "13800001111", CustomerName: "Lead1"}}); err != nil {
		t.Fatalf("import leads t1: %v", err)
	}
	vJob1 := &CCVoiceNotify{TenantID: 1, To: "13800001111", Text: "hello t1"}
	if err := st.CreateVoiceNotify(ctx, vJob1); err != nil {
		t.Fatalf("seed voice t1: %v", err)
	}

	assertZeroRejected := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, dbscope.ErrTenantRequired) {
			t.Fatalf("%s(tenant=0) err = %v, want dbscope.ErrTenantRequired", name, err)
		}
	}

	// Calls & QC & recordings
	_, err = st.GetCall(ctx, 0, "call-t1")
	assertZeroRejected("GetCall", err)
	_, err = st.FindCallByRecording(ctx, 0, "t1.wav")
	assertZeroRejected("FindCallByRecording", err)
	_, _, err = st.ListCalls(ctx, ListCallsQuery{TenantID: 0})
	assertZeroRejected("ListCalls", err)
	assertZeroRejected("UpsertQcResult", st.UpsertQcResult(ctx, &CCQcResult{TenantID: 0, CallID: "call-bad", Score: 50}))
	_, err = st.GetQcResult(ctx, 0, "call-t1")
	assertZeroRejected("GetQcResult", err)
	_, _, err = st.ListQcResultsFiltered(ctx, 0, QcResultFilter{})
	assertZeroRejected("ListQcResultsFiltered", err)
	_, err = st.FilterTenantRecordingFiles(ctx, 0, []string{"t1.wav"})
	assertZeroRejected("FilterTenantRecordingFiles", err)
	_, err = st.ListTenantRecordingFiles(ctx, 0, 10)
	assertZeroRejected("ListTenantRecordingFiles", err)
	_, err = st.ListTenantRecentCallIDs(ctx, 0, 10)
	assertZeroRejected("ListTenantRecentCallIDs", err)

	// Agents
	_, err = st.ListAgents(ctx, 0)
	assertZeroRejected("ListAgents", err)
	_, err = st.BindAgent(ctx, &Agent{TenantID: 0, UserID: 99, Extension: "9999"})
	assertZeroRejected("BindAgent", err)
	_, err = st.UnbindAgent(ctx, 0, 1)
	assertZeroRejected("UnbindAgent", err)
	_, err = st.GetAgentByExtension(ctx, 0, "1001")
	assertZeroRejected("GetAgentByExtension", err)
	_, err = st.GetAgentByUser(ctx, 0, 11)
	assertZeroRejected("GetAgentByUser", err)

	// Billing
	_, err = st.ListRates(ctx, 0)
	assertZeroRejected("ListRates", err)
	_, err = st.UpsertRate(ctx, &CCRate{TenantID: 0, Prefix: "137", RatePerMin: 50})
	assertZeroRejected("UpsertRate", err)
	_, err = st.DeleteRate(ctx, 0, rate1.ID)
	assertZeroRejected("DeleteRate", err)
	_, err = st.MatchRate(ctx, 0, "13800001111")
	assertZeroRejected("MatchRate", err)
	_, err = st.GetOrCreateAccount(ctx, 0)
	assertZeroRejected("GetOrCreateAccount", err)
	_, err = st.Recharge(ctx, 0, 100, 1, "bad")
	assertZeroRejected("Recharge", err)
	_, _, err = st.ListAccountTxns(ctx, 0, 1, 20)
	assertZeroRejected("ListAccountTxns", err)
	_, err = st.SetAccountStatus(ctx, 0, "frozen")
	assertZeroRejected("SetAccountStatus", err)
	_, err = st.ChargeCall(ctx, &CCCallCharge{TenantID: 0, CallID: "bad", Amount: 10})
	assertZeroRejected("ChargeCall", err)
	_, _, err = st.ListCharges(ctx, ListChargesQuery{TenantID: 0})
	assertZeroRejected("ListCharges", err)
	_, err = st.SumCharges(ctx, 0, now.Add(-time.Hour), now.Add(time.Hour))
	assertZeroRejected("SumCharges", err)
	_, err = st.ChargesInRange(ctx, 0, now.Add(-time.Hour), now.Add(time.Hour))
	assertZeroRejected("ChargesInRange", err)

	// Contacts
	_, _, err = st.ListContacts(ctx, 0, "", 1, 20)
	assertZeroRejected("ListContacts", err)
	_, err = st.UpsertContact(ctx, &Contact{TenantID: 0, Number: "13800009999", Name: "Bad"})
	assertZeroRejected("UpsertContact", err)
	_, err = st.DeleteContact(ctx, 0, contact1.Number)
	assertZeroRejected("DeleteContact", err)
	_, err = st.LookupContact(ctx, 0, "13800001111")
	assertZeroRejected("LookupContact", err)

	// Reports
	_, err = st.ReportOverview(ctx, 0, now.Add(-time.Hour), now.Add(time.Hour))
	assertZeroRejected("ReportOverview", err)

	// Risk
	_, err = st.GetOrCreatePolicy(ctx, 0)
	assertZeroRejected("GetOrCreatePolicy", err)
	_, err = st.SavePolicy(ctx, &CCRiskPolicy{TenantID: 0})
	assertZeroRejected("SavePolicy", err)
	_, err = st.ListRiskLists(ctx, 0)
	assertZeroRejected("ListRiskLists", err)
	_, err = st.CreateRiskList(ctx, &CCRiskListEntry{TenantID: 0, Number: "99", Match: "exact", ListType: "black"})
	assertZeroRejected("CreateRiskList", err)
	_, err = st.DeleteRiskList(ctx, 0, 1)
	assertZeroRejected("DeleteRiskList", err)
	assertZeroRejected("RecordRiskAttempt", st.RecordRiskAttempt(ctx, 0, "1001", "138", now))
	_, err = st.CountOutboundAttempts(ctx, 0, "1001", "138", now)
	assertZeroRejected("CountOutboundAttempts", err)

	// Settlement holds
	assertZeroRejected("ObserveHangup", st.ObserveHangup(ctx, 0, "call-t1", false))
	assertZeroRejected("ReleaseCallHold", st.ReleaseCallHold(ctx, 0, "call-t1"))

	// Transcribe
	_, _, err = st.EnqueueTranscribeJob(ctx, 0, "call-x", "x.wav", 1, 3, 10)
	assertZeroRejected("EnqueueTranscribeJob", err)
	_, err = st.GetTranscribeJob(ctx, 0, tJob1.ID)
	assertZeroRejected("GetTranscribeJob", err)
	_, err = st.GetTranscribeJobByCall(ctx, 0, "call-t1")
	assertZeroRejected("GetTranscribeJobByCall", err)

	// Wrap-up / QC review / campaigns / status logs
	_, err = st.SaveCallWrapUp(ctx, 0, "call-t1", CallWrapUpInput{Disposition: "done"})
	assertZeroRejected("SaveCallWrapUp", err)
	_, err = st.ReviewQcResult(ctx, 0, "call-t1", QcReviewInput{ReviewStatus: "confirmed"})
	assertZeroRejected("ReviewQcResult", err)
	_, err = st.AppealQcResult(ctx, 0, "call-t1", 11, "reason")
	assertZeroRejected("AppealQcResult", err)
	_, _, err = st.ListCampaigns(ctx, 0, "", 1, 20)
	assertZeroRejected("ListCampaigns", err)
	_, err = st.GetCampaign(ctx, 0, camp1.ID)
	assertZeroRejected("GetCampaign", err)
	assertZeroRejected("CreateCampaign", st.CreateCampaign(ctx, &CCCampaign{TenantID: 0, Name: "bad"}))
	_, err = st.UpdateCampaign(ctx, 0, camp1.ID, map[string]any{"name": "hijack"})
	assertZeroRejected("UpdateCampaign", err)
	assertZeroRejected("DeleteCampaign", st.DeleteCampaign(ctx, 0, camp1.ID))
	_, _, err = st.ListCampaignLeads(ctx, 0, camp1.ID, "", 1, 20)
	assertZeroRejected("ListCampaignLeads", err)
	_, _, err = st.ImportCampaignLeads(ctx, 0, camp1.ID, []ImportLeadItem{{Phone: "138"}})
	assertZeroRejected("ImportCampaignLeads", err)
	_, _, err = st.ClaimNextCampaignLead(ctx, 0, camp1.ID, 11, "1001")
	assertZeroRejected("ClaimNextCampaignLead", err)
	_, _, err = st.RecordCampaignLeadOutcome(ctx, 0, camp1.ID, 1, LeadOutcomeInput{Status: "connected"})
	assertZeroRejected("RecordCampaignLeadOutcome", err)
	_, err = st.RecordAgentStatus(ctx, 0, "1001", 11, "available")
	assertZeroRejected("RecordAgentStatus", err)

	// Voice notifies
	assertZeroRejected("CreateVoiceNotify", st.CreateVoiceNotify(ctx, &CCVoiceNotify{TenantID: 0, To: "138", Text: "bad"}))
	_, err = st.GetVoiceNotify(ctx, 0, vJob1.ID)
	assertZeroRejected("GetVoiceNotify", err)
	_, _, err = st.ListVoiceNotifies(ctx, 0, 1, 20)
	assertZeroRejected("ListVoiceNotifies", err)

	// Conflicting request tenant context vs argument must fail closed.
	t2Ctx := tenant.WithContext(ctx, 2)
	if _, _, err := st.ListCalls(t2Ctx, ListCallsQuery{TenantID: 1}); !errors.Is(err, dbscope.ErrTenantConflict) {
		t.Fatalf("ListCalls conflicting tenant ctx err = %v, want ErrTenantConflict", err)
	}
	if _, err := st.ListBills(t2Ctx, 0, ""); !errors.Is(err, dbscope.ErrTenantConflict) {
		t.Fatalf("ListBills(t2Ctx, 0) err = %v, want ErrTenantConflict", err)
	}

	// Cross-tenant isolation between tenant 1 and tenant 2.
	t2Calls, t2Total, err := st.ListCalls(ctx, ListCallsQuery{TenantID: 2})
	if err != nil || t2Total != 1 || len(t2Calls) != 1 || t2Calls[0].CallID != "call-t2" {
		t.Fatalf("tenant 2 ListCalls = (%+v, %d, %v), want only call-t2", t2Calls, t2Total, err)
	}
	if _, err := st.GetTranscribeJob(ctx, 2, tJob1.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("tenant 2 GetTranscribeJob(t1) err = %v, want ErrRecordNotFound", err)
	}

	// Legitimate explicit cross-tenant system/worker paths succeed across tenants.
	ag, err := st.GetAgentByExtensionAny(ctx, "2001")
	if err != nil || ag.TenantID != 2 {
		t.Fatalf("GetAgentByExtensionAny(2001) = (%+v, %v), want tenant 2", ag, err)
	}
	overview, err := st.ListAccountsOverview(ctx)
	if err != nil || len(overview) != 2 {
		t.Fatalf("ListAccountsOverview = (%d rows, %v), want 2", len(overview), err)
	}
	warns, err := st.ListWarnAccounts(ctx, 1000)
	if err != nil || len(warns) != 2 {
		t.Fatalf("ListWarnAccounts = (%d rows, %v), want 2", len(warns), err)
	}
	period := now.Format("2006-01")
	if _, err := st.GenerateBills(ctx, period); err != nil {
		t.Fatalf("GenerateBills: %v", err)
	}
	allBills, err := st.ListBills(ctx, 0, period)
	if err != nil || len(allBills) == 0 {
		t.Fatalf("ListBills(unscoped admin, 0) = (%d, %v), want >= 1", len(allBills), err)
	}
	if b, err := st.GetBill(ctx, allBills[0].ID); err != nil || b.ID != allBills[0].ID {
		t.Fatalf("GetBill = (%+v, %v)", b, err)
	}
	if purged, err := st.PurgeRiskAttempts(ctx, now.Add(-time.Hour)); err != nil || purged != 1 {
		t.Fatalf("PurgeRiskAttempts = (%d, %v), want (1, nil)", purged, err)
	}
	claimedT, err := st.ClaimTranscribeJob(ctx)
	if err != nil || claimedT == nil || claimedT.ID != tJob1.ID {
		t.Fatalf("ClaimTranscribeJob = (%+v, %v), want job %d", claimedT, err, tJob1.ID)
	}
	if err := st.FinishTranscribeJob(ctx, claimedT.ID, 95); err != nil {
		t.Fatalf("FinishTranscribeJob: %v", err)
	}
	claimedV, err := st.ClaimNextVoiceNotify(ctx)
	if err != nil || claimedV == nil || claimedV.ID != vJob1.ID {
		t.Fatalf("ClaimNextVoiceNotify = (%+v, %v), want job %d", claimedV, err, vJob1.ID)
	}
	if ok, err := st.ApplyVoiceAnswered(ctx, claimedV.ID, "voice-call-1"); err != nil || !ok {
		t.Fatalf("ApplyVoiceAnswered = (%v, %v)", ok, err)
	}
	if foundV, err := st.GetVoiceNotifyByCallID(ctx, "voice-call-1"); err != nil || foundV.ID != claimedV.ID {
		t.Fatalf("GetVoiceNotifyByCallID = (%+v, %v)", foundV, err)
	}
	if ok, err := st.ApplyVoiceHangup(ctx, claimedV.ID, "voice-call-1", "NORMAL_CLEARING", 10, true); err != nil || !ok {
		t.Fatalf("ApplyVoiceHangup = (%v, %v)", ok, err)
	}

	// End-to-end CDR acceptance + worker settlement across tenants.
	cdrCall := &Call{
		CallID: "cdr-t2-settle", TenantID: 2, Direction: "outbound", Status: "hangup",
		Caller: "2001", Callee: "13900009999", AgentExt: "2001", DurationSec: 60,
		StartedAt: &now, EndedAt: &now,
	}
	if _, err := st.AcceptCDR(ctx, cdrCall, `{"uuid":"cdr-t2-settle"}`, 60); err != nil {
		t.Fatalf("AcceptCDR: %v", err)
	}
	if err := st.ReconcileSettlements(ctx); err != nil {
		t.Fatalf("ReconcileSettlements: %v", err)
	}
	acc2, err := st.GetOrCreateAccount(ctx, 2)
	if err != nil || acc2.Balance != 120 {
		t.Fatalf("tenant 2 balance after settle = (%+v, %v), want 120 (200 - 80)", acc2, err)
	}
}
