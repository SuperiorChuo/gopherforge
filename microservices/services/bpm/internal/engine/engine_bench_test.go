package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/bpm/internal/flow"
	"github.com/go-admin-kit/services/bpm/internal/model"
	"github.com/go-admin-kit/services/bpm/internal/store"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openBenchBPMEngine(b *testing.B) (*store.Store, *Engine) {
	b.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		b.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		b.Fatalf("unwrap sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	b.Cleanup(func() { _ = sqlDB.Close() })

	st, err := store.NewWithDB(db)
	if err != nil {
		b.Fatalf("store.NewWithDB: %v", err)
	}
	return st, New(db)
}

func benchMustSchemaJSON(b *testing.B, sc *flow.Schema) []byte {
	b.Helper()
	raw, err := json.Marshal(sc)
	if err != nil {
		b.Fatalf("marshal schema: %v", err)
	}
	return raw
}

func seedBenchDefinition(b *testing.B, st *store.Store, tenantID uint64, key string, tree []byte) {
	b.Helper()
	ctx := context.Background()
	def, err := st.CreateDefinition(ctx, tenantID, store.CreateDefinitionInput{
		Key:       key,
		Name:      "Benchmark Flow " + key,
		BizType:   "expense",
		NodeTree:  tree,
		CreatedBy: 1,
	})
	if err != nil {
		b.Fatalf("CreateDefinition: %v", err)
	}
	if _, err := st.Publish(ctx, def.ID, tenantID); err != nil {
		b.Fatalf("Publish: %v", err)
	}
}

func benchApprovalNode(id, name, mode string, users []uint64, next *flow.Node) *flow.Node {
	return &flow.Node{
		ID:        id,
		Name:      name,
		Type:      flow.TypeApproval,
		Assignee:  &flow.AssigneeRule{Type: flow.RuleUsers, UserIDs: users},
		MultiMode: mode,
		Next:      next,
	}
}

func buildConditionalParallelSchema() *flow.Schema {
	cc := &flow.Node{
		ID:      "n-cc-finance",
		Name:    "Notify Finance",
		Type:    flow.TypeCc,
		Targets: &flow.AssigneeRule{Type: flow.RuleUsers, UserIDs: []uint64{9}},
	}
	parallel := &flow.Node{
		ID:   "n-parallel",
		Name: "Dual Review",
		Type: flow.TypeParallel,
		Branches: []flow.Branch{
			{
				ID:   "p-legal",
				Name: "Legal Review",
				Next: benchApprovalNode("n-legal", "Legal Approval", flow.MultiOr, []uint64{20}, nil),
			},
			{
				ID:   "p-security",
				Name: "Security Review",
				Next: benchApprovalNode("n-security", "Security Approval", flow.MultiOr, []uint64{21}, nil),
			},
		},
		Next: cc,
	}
	cond := &flow.Node{
		ID:   "n-cond",
		Name: "Amount Gate",
		Type: flow.TypeCondition,
		Branches: []flow.Branch{
			{
				ID:   "b-high",
				Name: "High Value",
				Expr: json.RawMessage(`{"op":"gte","field":"amount_cents","value":500000}`),
				Next: parallel,
			},
			{
				ID:   "b-default",
				Name: "Standard",
				Next: benchApprovalNode("n-manager", "Manager Approval", flow.MultiOr, []uint64{10}, nil),
			},
		},
	}
	return &flow.Schema{
		Version: 1,
		Start: &flow.Node{
			ID:         "n-start",
			Name:       "Submit",
			Type:       flow.TypeStart,
			FormFields: []string{"amount_cents"},
			Next:       cond,
		},
	}
}

func BenchmarkBPMGraphTraversal(b *testing.B) {
	raw := benchMustSchemaJSON(b, buildConditionalParallelSchema())
	sc, err := flow.Parse(raw)
	if err != nil {
		b.Fatalf("flow.Parse: %v", err)
	}
	expr, err := flow.ParseExpr(json.RawMessage(`{"op":"gte","field":"amount_cents","value":500000}`))
	if err != nil {
		b.Fatalf("flow.ParseExpr: %v", err)
	}
	snapshot := map[string]any{"amount_cents": float64(750000)}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		matched, err := flow.EvalExpr(expr, snapshot)
		if err != nil || !matched {
			b.Fatalf("EvalExpr = (%v, %v), want (true, nil)", matched, err)
		}
		_, joined, branchID := flow.BranchSuccessor(sc, "n-legal")
		if joined == nil || branchID != "p-legal" {
			b.Fatalf("BranchSuccessor = (joined=%v, branch=%q)", joined, branchID)
		}
		next, _, _ := flow.BranchSuccessor(sc, "n-parallel")
		if next == nil || next.ID != "n-cc-finance" {
			b.Fatalf("parallel successor = %v, want n-cc-finance", next)
		}
	}
}

func BenchmarkBPMStartAndApproveLinear(b *testing.B) {
	st, eng := openBenchBPMEngine(b)
	cc := &flow.Node{
		ID:      "n-cc",
		Name:    "Notify Ops",
		Type:    flow.TypeCc,
		Targets: &flow.AssigneeRule{Type: flow.RuleUsers, UserIDs: []uint64{9}},
	}
	linear := &flow.Schema{
		Version: 1,
		Start: &flow.Node{
			ID:         "n-start",
			Name:       "Submit",
			Type:       flow.TypeStart,
			FormFields: []string{"amount_cents"},
			Next:       benchApprovalNode("n-approve", "Manager Approval", flow.MultiOr, []uint64{2}, cc),
		},
	}
	seedBenchDefinition(b, st, 1, "bench_linear", benchMustSchemaJSON(b, linear))

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		eff, err := eng.Start(StartInput{
			TenantID:      1,
			DefinitionKey: "bench_linear",
			Title:         "Expense Approval",
			BizType:       "expense",
			BizID:         fmt.Sprintf("lin-%d", i),
			FormSnapshot:  []byte(`{"amount_cents":12000}`),
			InitiatorID:   1,
		})
		if err != nil {
			b.Fatalf("Start: %v", err)
		}
		done, err := eng.Approve(1, eff.NewTasks[0].ID, 2, "approved")
		if err != nil {
			b.Fatalf("Approve: %v", err)
		}
		if done.FinalResult != model.InstApproved {
			b.Fatalf("FinalResult = %q, want %q", done.FinalResult, model.InstApproved)
		}
	}
}

func BenchmarkBPMStartAndApproveConditionalParallel(b *testing.B) {
	st, eng := openBenchBPMEngine(b)
	seedBenchDefinition(b, st, 1, "bench_cond_parallel", benchMustSchemaJSON(b, buildConditionalParallelSchema()))

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		eff, err := eng.Start(StartInput{
			TenantID:      1,
			DefinitionKey: "bench_cond_parallel",
			Title:         "High-Value Purchase",
			BizType:       "expense",
			BizID:         fmt.Sprintf("par-%d", i),
			FormSnapshot:  []byte(`{"amount_cents":800000}`),
			InitiatorID:   1,
		})
		if err != nil {
			b.Fatalf("Start: %v", err)
		}
		if len(eff.NewTasks) != 2 {
			b.Fatalf("expected 2 parallel tasks, got %d", len(eff.NewTasks))
		}
		for _, task := range eff.NewTasks {
			res, err := eng.Approve(1, task.ID, task.AssigneeID, "approved")
			if err != nil {
				b.Fatalf("Approve task %d: %v", task.ID, err)
			}
			eff = res
		}
		if eff.FinalResult != model.InstApproved {
			b.Fatalf("FinalResult = %q, want %q", eff.FinalResult, model.InstApproved)
		}
	}
}
