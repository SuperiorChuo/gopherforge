package ai

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/go-admin-kit/services/ai/internal/agentadapter"
	"github.com/go-admin-kit/services/ai/internal/agentcore"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

func setupMemoryTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&localmodel.AgentMemory{}); err != nil {
		t.Fatalf("automigrate agent_memories: %v", err)
	}
	return db
}

func TestMemoryServiceSaveDedupHybridRecallAndIsolation(t *testing.T) {
	db := setupMemoryTestDB(t)
	svc := NewMemoryService(db, nil)

	ctxT1 := tenant.WithContext(context.Background(), 1)
	ctxT2 := tenant.WithContext(context.Background(), 2)

	// Save user-scoped, agent-scoped, and tenant-scoped memories in tenant 1.
	m1, err := svc.SaveMemory(ctxT1, SaveMemoryInput{
		Scope:      localmodel.AgentMemoryScopeUser,
		UserID:     10,
		Category:   "preference",
		Content:    "发布生产环境变更前必须先在预发集群灰度验证 15 分钟",
		Importance: 7,
	})
	if err != nil {
		t.Fatalf("SaveMemory m1: %v", err)
	}
	// Duplicate content in same scope should deduplicate and keep higher importance.
	m1Dup, err := svc.SaveMemory(ctxT1, SaveMemoryInput{
		Scope:      localmodel.AgentMemoryScopeUser,
		UserID:     10,
		Category:   "procedure",
		Content:    "  发布生产环境变更前必须先在预发集群灰度验证 15 分钟  ",
		Importance: 9,
	})
	if err != nil {
		t.Fatalf("SaveMemory dup: %v", err)
	}
	if m1Dup.ID != m1.ID || m1Dup.Importance != 9 || m1Dup.Category != "procedure" {
		t.Fatalf("expected deduplication upgrading importance to 9, got %+v", m1Dup)
	}

	// Another user's private memory in tenant 1 must NOT leak to user 10.
	if _, err := svc.SaveMemory(ctxT1, SaveMemoryInput{
		Scope:      localmodel.AgentMemoryScopeUser,
		UserID:     20,
		Category:   "fact",
		Content:    "用户20的私有灰度策略密钥",
		Importance: 10,
	}); err != nil {
		t.Fatalf("SaveMemory user20: %v", err)
	}

	// Agent-scoped and tenant-scoped memories in tenant 1.
	if _, err := svc.SaveMemory(ctxT1, SaveMemoryInput{
		Scope:             localmodel.AgentMemoryScopeAgent,
		AgentDefinitionID: 5,
		Category:          "procedure",
		Content:           "Kubernetes Pod CrashLoopBackOff 排查顺序：先看 describe 再看 previous logs",
		Importance:        8,
	}); err != nil {
		t.Fatalf("SaveMemory agent: %v", err)
	}
	if _, err := svc.SaveMemory(ctxT1, SaveMemoryInput{
		Scope:      localmodel.AgentMemoryScopeTenant,
		Category:   "fact",
		Content:    "生产集群 Prometheus 地址为 internal-prom.ops.local",
		Importance: 6,
	}); err != nil {
		t.Fatalf("SaveMemory tenant: %v", err)
	}

	// Tenant 2 memory must be strictly isolated from tenant 1.
	if _, err := svc.SaveMemory(ctxT2, SaveMemoryInput{
		Scope:      localmodel.AgentMemoryScopeTenant,
		Category:   "fact",
		Content:    "租户2专属灰度发布流程",
		Importance: 10,
	}); err != nil {
		t.Fatalf("SaveMemory tenant2: %v", err)
	}

	// Recall for user 10 on agent 5 in tenant 1: must find user 10's memory, never user 20 or tenant 2!
	hits, err := svc.SearchMemories(ctxT1, SearchMemoryRequest{
		Query:             "生产环境灰度验证",
		UserID:            10,
		AgentDefinitionID: 5,
		TopK:              5,
	})
	if err != nil {
		t.Fatalf("SearchMemories: %v", err)
	}
	if len(hits) == 0 || hits[0].Memory.ID != m1.ID {
		t.Fatalf("expected top hit m1 (%d), got %+v", m1.ID, hits)
	}
	for _, h := range hits {
		if h.Memory.TenantID != 1 || (h.Memory.Scope == localmodel.AgentMemoryScopeUser && h.Memory.UserID != 10) {
			t.Fatalf("isolation breach in recall hit: %+v", h.Memory)
		}
	}

	// RecallForRun formats concise snippets for system instructions.
	snippets, err := svc.RecallForRun(ctxT1, 5, 10, "CrashLoopBackOff 排查", 3)
	if err != nil || len(snippets) == 0 || !strings.Contains(snippets[0], "[agent/procedure]") {
		t.Fatalf("unexpected RecallForRun snippets: %+v err=%v", snippets, err)
	}

	// DeleteMemory ownership enforcement: user 20 cannot delete user 10's memory unless allowAll=true.
	if err := svc.DeleteMemory(ctxT1, m1.ID, 20, false); !errors.Is(err, ErrMemoryForbidden) {
		t.Fatalf("expected ErrMemoryForbidden for non-owner delete, got %v", err)
	}
	if err := svc.DeleteMemory(ctxT1, m1.ID, 10, false); err != nil {
		t.Fatalf("owner delete failed: %v", err)
	}

	// Verify memory tools registration contract: memory_search is ReadOnly, memory_save requires HITL approval.
	reg := agentcore.NewToolRegistry()
	if err := agentadapter.RegisterMemoryTools(reg, svc); err != nil {
		t.Fatalf("RegisterMemoryTools: %v", err)
	}
	if !reg.IsReadOnlyContext(ctxT1, "memory_search") || reg.RequiresApprovalContext(ctxT1, "memory_search") {
		t.Fatalf("memory_search must be read-only without approval")
	}
	if reg.IsReadOnlyContext(ctxT1, "memory_save") || !reg.RequiresApprovalContext(ctxT1, "memory_save") {
		t.Fatalf("memory_save must require HITL approval")
	}
	execCtx := agentcore.WithToolExecutionMeta(ctxT1, agentcore.ToolExecutionMeta{RunID: 99, AgentDefinitionID: 5, ActorID: 10})
	searchOut, err := reg.Execute(execCtx, "memory_search", agentcore.MustJSONValue(map[string]any{"query": "Prometheus"}))
	if err != nil || !strings.Contains(string(searchOut), "internal-prom.ops.local") {
		t.Fatalf("memory_search tool failed: out=%s err=%v", string(searchOut), err)
	}
	saveOut, err := reg.Execute(execCtx, "memory_save", agentcore.MustJSONValue(map[string]any{
		"content": "报警升级联系人是 SRE 值班组", "scope": "user", "category": "fact", "importance": 8,
	}))
	if err != nil || !strings.Contains(string(saveOut), `"scope":"user"`) {
		t.Fatalf("memory_save tool failed: out=%s err=%v", string(saveOut), err)
	}
}
