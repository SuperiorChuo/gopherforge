package ai

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/ai/internal/agentcore"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func setupWorkflowTestEnv(t *testing.T) (*WorkflowService, *atomic.Int32) {
	t.Helper()
	dsn := fmt.Sprintf("file:workflow-test-%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&localmodel.AIWorkflow{}, &localmodel.AIWorkflowRun{}); err != nil {
		t.Fatalf("automigrate workflows: %v", err)
	}

	tools := agentcore.NewToolRegistry()
	_ = tools.Register(agentcore.ToolDefinition{
		Schema:      agentcore.ToolSpecSchema,
		Name:        "upper_echo",
		Description: "uppercase text",
		ReadOnly:    true,
		TimeoutMS:   2000,
		InputSchema: agentcore.MustJSONValue(map[string]any{"type": "object"}),
	}, func(_ context.Context, args agentcore.JSONValue) (agentcore.JSONValue, error) {
		return agentcore.MustJSONValue(map[string]any{"upper": strings.ToUpper(string(args))}), nil
	})

	var writeCalls atomic.Int32
	_ = tools.Register(agentcore.ToolDefinition{
		Schema:           agentcore.ToolSpecSchema,
		Name:             "deploy_release",
		Description:      "approval-gated release tool",
		ReadOnly:         false,
		RequiresApproval: true,
		TimeoutMS:        2000,
		InputSchema:      agentcore.MustJSONValue(map[string]any{"type": "object"}),
	}, func(_ context.Context, _ agentcore.JSONValue) (agentcore.JSONValue, error) {
		writeCalls.Add(1)
		return agentcore.MustJSONValue(map[string]any{"deployed": true}), nil
	})

	wfSvc := NewWorkflowService(db, nil, tools, nil)
	return wfSvc, &writeCalls
}

func TestWorkflowDAGCycleValidation(t *testing.T) {
	wfSvc, _ := setupWorkflowTestEnv(t)
	ctx := tenant.WithContext(context.Background(), 1)

	_, err := wfSvc.CreateWorkflow(ctx, WorkflowInput{
		Name: "Cyclic",
		Nodes: []localmodel.WorkflowNode{
			{ID: "s", Type: localmodel.WorkflowNodeStart, Label: "Start"},
			{ID: "a", Type: localmodel.WorkflowNodeCondition, Label: "A"},
			{ID: "b", Type: localmodel.WorkflowNodeCondition, Label: "B"},
		},
		Edges: []localmodel.WorkflowEdge{
			{ID: "e1", Source: "s", Target: "a"},
			{ID: "e2", Source: "a", Target: "b"},
			{ID: "e3", Source: "b", Target: "a"},
		},
	})
	if !errors.Is(err, ErrWorkflowInvalid) {
		t.Fatalf("expected ErrWorkflowInvalid for cycle, got %v", err)
	}
}

func TestWorkflowExecutionConditionHITLSubflowAndWriteToolGate(t *testing.T) {
	wfSvc, writeCalls := setupWorkflowTestEnv(t)
	ctx := tenant.WithContext(context.Background(), 1)

	// Child subflow that appends a suffix.
	subflow, err := wfSvc.CreateWorkflow(ctx, WorkflowInput{
		Name:   "Child Formatter",
		Status: localmodel.WorkflowStatusPublished,
		Nodes: []localmodel.WorkflowNode{
			{ID: "sub_start", Type: localmodel.WorkflowNodeStart, Label: "Start"},
			{ID: "sub_end", Type: localmodel.WorkflowNodeEnd, Label: "End", Config: map[string]any{
				"output_template": "SUBFLOW_OK({{sub_start.output}})",
			}},
		},
		Edges: []localmodel.WorkflowEdge{
			{ID: "se1", Source: "sub_start", Target: "sub_end"},
		},
		CreatedBy: 1,
	})
	if err != nil {
		t.Fatalf("create subflow: %v", err)
	}

	// Main workflow: start -> upper_echo (read) -> condition -> hitl -> deploy_release (write tool gate) -> subflow -> end
	mainWF, err := wfSvc.CreateWorkflow(ctx, WorkflowInput{
		Name:   "Release Approval DAG",
		Status: localmodel.WorkflowStatusPublished,
		Nodes: []localmodel.WorkflowNode{
			{ID: "start", Type: localmodel.WorkflowNodeStart, Label: "Start"},
			{ID: "echo", Type: localmodel.WorkflowNodeTool, Label: "Echo", Config: map[string]any{
				"tool_name": "upper_echo",
				"arguments": map[string]any{"msg": "{{start.output}}"},
			}},
			{ID: "cond", Type: localmodel.WorkflowNodeCondition, Label: "Risk Check", Config: map[string]any{
				"left":     "{{echo.output}}",
				"operator": "contains",
				"right":    "PROD",
			}},
			{ID: "hitl", Type: localmodel.WorkflowNodeHITL, Label: "Manager Gate", Config: map[string]any{
				"prompt": "Approve production release?",
			}},
			{ID: "deploy", Type: localmodel.WorkflowNodeTool, Label: "Deploy Tool", Config: map[string]any{
				"tool_name": "deploy_release",
				"arguments": map[string]any{"env": "prod"},
			}},
			{ID: "child", Type: localmodel.WorkflowNodeSubflow, Label: "Post Check", Config: map[string]any{
				"subflow_id":     subflow.ID,
				"input_template": "{{deploy.output}}",
			}},
			{ID: "end", Type: localmodel.WorkflowNodeEnd, Label: "End", Config: map[string]any{
				"output_template": "FINAL={{child.output}}",
			}},
		},
		Edges: []localmodel.WorkflowEdge{
			{ID: "e1", Source: "start", Target: "echo"},
			{ID: "e2", Source: "echo", Target: "cond"},
			{ID: "e3", Source: "cond", Target: "hitl", Label: "true"},
			{ID: "e4", Source: "cond", Target: "end", Label: "false"},
			{ID: "e5", Source: "hitl", Target: "deploy", Label: "approved"},
			{ID: "e6", Source: "deploy", Target: "child"},
			{ID: "e7", Source: "child", Target: "end"},
		},
		CreatedBy: 1,
	})
	if err != nil {
		t.Fatalf("create main workflow: %v", err)
	}

	// Step 1: starts and pauses at explicit HITL node.
	run, err := wfSvc.StartWorkflowRun(ctx, mainWF.ID, 1, map[string]any{"text": "deploy to prod"})
	if err != nil {
		t.Fatalf("start workflow: %v", err)
	}
	if run.Status != localmodel.WorkflowRunWaitingHITL || run.CurrentNodeID != "hitl" {
		t.Fatalf("expected pause at hitl node, got status=%s node=%s", run.Status, run.CurrentNodeID)
	}
	if writeCalls.Load() != 0 {
		t.Fatalf("write tool must not execute before approval")
	}

	// Step 2: approve HITL gate -> pauses again at approval-gated write tool `deploy` (no HITL bypass!).
	run, err = wfSvc.ResumeWorkflowRun(ctx, run.ID, 2, WorkflowResumeInput{Approved: true, Comment: "manager ok"})
	if err != nil {
		t.Fatalf("resume hitl: %v", err)
	}
	if run.Status != localmodel.WorkflowRunWaitingHITL || run.CurrentNodeID != "deploy" {
		t.Fatalf("expected pause at approval-gated deploy tool, got status=%s node=%s", run.Status, run.CurrentNodeID)
	}
	if writeCalls.Load() != 0 {
		t.Fatalf("write tool must not execute until explicitly approved")
	}

	// Step 3: approve write tool -> executes deploy_release -> invokes subflow -> completes!
	run, err = wfSvc.ResumeWorkflowRun(ctx, run.ID, 2, WorkflowResumeInput{Approved: true, Comment: "deploy ok"})
	if err != nil {
		t.Fatalf("resume deploy tool: %v", err)
	}
	if run.Status != localmodel.WorkflowRunSucceeded {
		t.Fatalf("expected succeeded workflow run, got status=%s err=%s", run.Status, run.ErrorMsg)
	}
	if writeCalls.Load() != 1 {
		t.Fatalf("expected 1 write tool execution after approval, got %d", writeCalls.Load())
	}
	if !strings.Contains(run.Output, "FINAL=SUBFLOW_OK") || !strings.Contains(run.Output, `"deployed":true`) {
		t.Fatalf("unexpected final workflow output: %q", run.Output)
	}
}
