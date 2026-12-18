package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	"github.com/go-admin-kit/services/ai/internal/agentcore"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

const (
	maxWorkflowNodesPerGraph = 64
	maxWorkflowExecSteps     = 50
	maxWorkflowSubflowDepth  = 3
)

var (
	ErrWorkflowNotFound    = errors.New("ai workflow not found")
	ErrWorkflowRunNotFound = errors.New("ai workflow run not found")
	ErrWorkflowInvalid     = errors.New("invalid ai workflow definition")
	ErrWorkflowNotWaiting  = errors.New("ai workflow run is not waiting for human input")
)

var workflowVarPattern = regexp.MustCompile(`\{\{\s*([a-zA-Z0-9_.-]+)\s*\}\}`)

// WorkflowService owns the independent AI DAG workflow engine inside services/ai
// (Decision D3), orchestrating Agent Kernel runs, tools, branching conditions,
// HITL approval gates, and nested subflows.
type WorkflowService struct {
	db          *gorm.DB
	agents      *agentcore.Service
	tools       *agentcore.ToolRegistry
	router      *ModelRouter
	AgentWait   time.Duration
	PollCadence time.Duration
}

func NewWorkflowService(
	db *gorm.DB,
	agents *agentcore.Service,
	tools *agentcore.ToolRegistry,
	router *ModelRouter,
) *WorkflowService {
	return &WorkflowService{
		db:          db,
		agents:      agents,
		tools:       tools,
		router:      router,
		AgentWait:   90 * time.Second,
		PollCadence: 100 * time.Millisecond,
	}
}

type WorkflowInput struct {
	Name        string                    `json:"name"`
	Description string                    `json:"description"`
	Status      string                    `json:"status"`
	Nodes       []localmodel.WorkflowNode `json:"nodes"`
	Edges       []localmodel.WorkflowEdge `json:"edges"`
	CreatedBy   uint64                    `json:"-"`
}

func validateWorkflowGraph(nodes []localmodel.WorkflowNode, edges []localmodel.WorkflowEdge) error {
	if len(nodes) == 0 {
		return fmt.Errorf("%w: workflow requires at least one node", ErrWorkflowInvalid)
	}
	if len(nodes) > maxWorkflowNodesPerGraph {
		return fmt.Errorf("%w: workflow exceeds %d nodes limit", ErrWorkflowInvalid, maxWorkflowNodesPerGraph)
	}
	validTypes := map[string]bool{
		localmodel.WorkflowNodeStart:     true,
		localmodel.WorkflowNodeAgent:     true,
		localmodel.WorkflowNodeTool:      true,
		localmodel.WorkflowNodeCondition: true,
		localmodel.WorkflowNodeHITL:      true,
		localmodel.WorkflowNodeSubflow:   true,
		localmodel.WorkflowNodeEnd:       true,
	}
	nodeByID := make(map[string]localmodel.WorkflowNode, len(nodes))
	startCount := 0
	for _, n := range nodes {
		id := strings.TrimSpace(n.ID)
		if id == "" {
			return fmt.Errorf("%w: node id is required", ErrWorkflowInvalid)
		}
		if _, dup := nodeByID[id]; dup {
			return fmt.Errorf("%w: duplicate node id %q", ErrWorkflowInvalid, id)
		}
		if !validTypes[n.Type] {
			return fmt.Errorf("%w: unsupported node type %q", ErrWorkflowInvalid, n.Type)
		}
		if n.Type == localmodel.WorkflowNodeStart {
			startCount++
		}
		nodeByID[id] = n
	}
	if startCount != 1 {
		return fmt.Errorf("%w: workflow must contain exactly one start node", ErrWorkflowInvalid)
	}

	adj := make(map[string][]string, len(nodes))
	indegree := make(map[string]int, len(nodes))
	for id := range nodeByID {
		indegree[id] = 0
	}
	for _, e := range edges {
		if _, ok := nodeByID[e.Source]; !ok {
			return fmt.Errorf("%w: edge source %q not found", ErrWorkflowInvalid, e.Source)
		}
		if _, ok := nodeByID[e.Target]; !ok {
			return fmt.Errorf("%w: edge target %q not found", ErrWorkflowInvalid, e.Target)
		}
		if e.Source == e.Target {
			return fmt.Errorf("%w: self-loop on node %q is not allowed", ErrWorkflowInvalid, e.Source)
		}
		adj[e.Source] = append(adj[e.Source], e.Target)
		indegree[e.Target]++
	}
	// Kahn's topological sort to guarantee strict DAG (acyclic).
	queue := make([]string, 0, len(nodes))
	for id, deg := range indegree {
		if deg == 0 {
			queue = append(queue, id)
		}
	}
	visited := 0
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		visited++
		for _, nxt := range adj[curr] {
			indegree[nxt]--
			if indegree[nxt] == 0 {
				queue = append(queue, nxt)
			}
		}
	}
	if visited != len(nodes) {
		return fmt.Errorf("%w: workflow graph contains a cycle", ErrWorkflowInvalid)
	}
	return nil
}

func (s *WorkflowService) ListWorkflows(ctx context.Context) ([]localmodel.AIWorkflow, error) {
	var list []localmodel.AIWorkflow
	if err := s.db.WithContext(ctx).
		Where("tenant_id = ?", tenant.FromContextOrDefault(ctx)).
		Order("updated_at DESC, id DESC").Limit(200).Find(&list).Error; err != nil {
		return nil, err
	}
	for i := range list {
		list[i].HydrateGraph()
	}
	return list, nil
}

func (s *WorkflowService) GetWorkflow(ctx context.Context, id uint64) (*localmodel.AIWorkflow, error) {
	var wf localmodel.AIWorkflow
	if err := s.db.WithContext(ctx).
		Where("tenant_id = ? AND id = ?", tenant.FromContextOrDefault(ctx), id).
		First(&wf).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrWorkflowNotFound
		}
		return nil, err
	}
	wf.HydrateGraph()
	return &wf, nil
}

func (s *WorkflowService) CreateWorkflow(ctx context.Context, in WorkflowInput) (*localmodel.AIWorkflow, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: name is required", ErrWorkflowInvalid)
	}
	if err := validateWorkflowGraph(in.Nodes, in.Edges); err != nil {
		return nil, err
	}
	status := strings.ToLower(strings.TrimSpace(in.Status))
	if status != localmodel.WorkflowStatusPublished && status != localmodel.WorkflowStatusArchived {
		status = localmodel.WorkflowStatusDraft
	}
	nodesBytes, _ := json.Marshal(in.Nodes)
	edgesBytes, _ := json.Marshal(in.Edges)
	now := time.Now().UTC()
	row := &localmodel.AIWorkflow{
		TenantID:    tenant.FromContextOrDefault(ctx),
		Name:        name,
		Description: strings.TrimSpace(in.Description),
		Status:      status,
		Version:     1,
		NodesJSON:   string(nodesBytes),
		EdgesJSON:   string(edgesBytes),
		Nodes:       in.Nodes,
		Edges:       in.Edges,
		CreatedBy:   in.CreatedBy,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		return nil, err
	}
	return row, nil
}

func (s *WorkflowService) UpdateWorkflow(ctx context.Context, id uint64, in WorkflowInput) (*localmodel.AIWorkflow, error) {
	wf, err := s.GetWorkflow(ctx, id)
	if err != nil {
		return nil, err
	}
	if name := strings.TrimSpace(in.Name); name != "" {
		wf.Name = name
	}
	wf.Description = strings.TrimSpace(in.Description)
	if len(in.Nodes) > 0 {
		if err := validateWorkflowGraph(in.Nodes, in.Edges); err != nil {
			return nil, err
		}
		nodesBytes, _ := json.Marshal(in.Nodes)
		edgesBytes, _ := json.Marshal(in.Edges)
		wf.NodesJSON = string(nodesBytes)
		wf.EdgesJSON = string(edgesBytes)
		wf.Nodes = in.Nodes
		wf.Edges = in.Edges
		wf.Version++
	}
	if st := strings.ToLower(strings.TrimSpace(in.Status)); st == localmodel.WorkflowStatusDraft || st == localmodel.WorkflowStatusPublished || st == localmodel.WorkflowStatusArchived {
		wf.Status = st
	}
	wf.UpdatedAt = time.Now().UTC()
	if err := s.db.WithContext(ctx).Save(wf).Error; err != nil {
		return nil, err
	}
	return wf, nil
}

func (s *WorkflowService) DeleteWorkflow(ctx context.Context, id uint64) error {
	res := s.db.WithContext(ctx).
		Where("tenant_id = ? AND id = ?", tenant.FromContextOrDefault(ctx), id).
		Delete(&localmodel.AIWorkflow{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrWorkflowNotFound
	}
	return nil
}

func (s *WorkflowService) ListWorkflowRuns(ctx context.Context, workflowID uint64) ([]localmodel.AIWorkflowRun, error) {
	q := s.db.WithContext(ctx).Model(&localmodel.AIWorkflowRun{}).
		Where("tenant_id = ?", tenant.FromContextOrDefault(ctx))
	if workflowID > 0 {
		q = q.Where("workflow_id = ?", workflowID)
	}
	var list []localmodel.AIWorkflowRun
	if err := q.Order("id DESC").Limit(100).Find(&list).Error; err != nil {
		return nil, err
	}
	for i := range list {
		list[i].HydrateTraces()
	}
	return list, nil
}

func (s *WorkflowService) GetWorkflowRun(ctx context.Context, runID uint64) (*localmodel.AIWorkflowRun, error) {
	var run localmodel.AIWorkflowRun
	if err := s.db.WithContext(ctx).
		Where("tenant_id = ? AND id = ?", tenant.FromContextOrDefault(ctx), runID).
		First(&run).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrWorkflowRunNotFound
		}
		return nil, err
	}
	run.HydrateTraces()
	return &run, nil
}

type WorkflowResumeInput struct {
	Approved bool           `json:"approved"`
	Comment  string         `json:"comment,omitempty"`
	Input    map[string]any `json:"input,omitempty"`
}

// StartWorkflowRun starts and executes an AI DAG workflow from its start node until
// it completes, fails, or pauses at a HITL gate.
func (s *WorkflowService) StartWorkflowRun(
	ctx context.Context,
	workflowID, actorID uint64,
	input map[string]any,
) (*localmodel.AIWorkflowRun, error) {
	return s.startWorkflowRunWithDepth(ctx, workflowID, actorID, input, 0)
}

func (s *WorkflowService) startWorkflowRunWithDepth(
	ctx context.Context,
	workflowID, actorID uint64,
	input map[string]any,
	depth int,
) (*localmodel.AIWorkflowRun, error) {
	if depth > maxWorkflowSubflowDepth {
		return nil, fmt.Errorf("%w: max subflow nesting depth (%d) exceeded", ErrWorkflowInvalid, maxWorkflowSubflowDepth)
	}
	wf, err := s.GetWorkflow(ctx, workflowID)
	if err != nil {
		return nil, err
	}
	if err := validateWorkflowGraph(wf.Nodes, wf.Edges); err != nil {
		return nil, err
	}
	if input == nil {
		input = map[string]any{}
	}
	inputBytes, _ := json.Marshal(input)
	stateCtx := map[string]any{
		"input": input,
	}
	if rawText, ok := input["text"]; ok {
		stateCtx["input_text"] = fmt.Sprint(rawText)
	} else if rawQuery, ok := input["query"]; ok {
		stateCtx["input_text"] = fmt.Sprint(rawQuery)
	} else {
		stateCtx["input_text"] = string(inputBytes)
	}
	ctxBytes, _ := json.Marshal(stateCtx)
	now := time.Now().UTC()
	run := &localmodel.AIWorkflowRun{
		TenantID:        tenant.FromContextOrDefault(ctx),
		WorkflowID:      wf.ID,
		WorkflowVersion: wf.Version,
		Status:          localmodel.WorkflowRunRunning,
		InputJSON:       string(inputBytes),
		ContextJSON:     string(ctxBytes),
		NodeTracesJSON:  "[]",
		NodeTraces:      []localmodel.WorkflowNodeTrace{},
		CreatedBy:       actorID,
		StartedAt:       now,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := s.db.WithContext(ctx).Create(run).Error; err != nil {
		return nil, err
	}

	var startID string
	for _, n := range wf.Nodes {
		if n.Type == localmodel.WorkflowNodeStart {
			startID = n.ID
			break
		}
	}
	return s.executeWorkflowFrom(ctx, wf, run, stateCtx, startID, actorID, depth, false)
}

// ResumeWorkflowRun resumes a workflow paused at a HITL gate (or approval-gated tool).
func (s *WorkflowService) ResumeWorkflowRun(
	ctx context.Context,
	runID, actorID uint64,
	resume WorkflowResumeInput,
) (*localmodel.AIWorkflowRun, error) {
	run, err := s.GetWorkflowRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	if run.Status != localmodel.WorkflowRunWaitingHITL || run.CurrentNodeID == "" {
		return nil, ErrWorkflowNotWaiting
	}
	wf, err := s.GetWorkflow(ctx, run.WorkflowID)
	if err != nil {
		return nil, err
	}
	stateCtx := map[string]any{}
	_ = json.Unmarshal([]byte(run.ContextJSON), &stateCtx)

	nodeMap := indexWorkflowNodes(wf.Nodes)
	pausedNode, ok := nodeMap[run.CurrentNodeID]
	if !ok {
		return nil, fmt.Errorf("%w: paused node %q not found", ErrWorkflowInvalid, run.CurrentNodeID)
	}

	// Update paused trace entry with the human decision.
	now := time.Now().UTC()
	decisionPayload := map[string]any{
		"approved":   resume.Approved,
		"comment":    strings.TrimSpace(resume.Comment),
		"decided_by": actorID,
	}
	for k, v := range resume.Input {
		decisionPayload[k] = v
	}
	decisionBytes, _ := json.Marshal(decisionPayload)
	stateCtx[pausedNode.ID] = map[string]any{
		"output":   string(decisionBytes),
		"approved": resume.Approved,
		"comment":  strings.TrimSpace(resume.Comment),
		"data":     decisionPayload,
	}
	stateCtx["last_output"] = string(decisionBytes)

	// If paused on an approval-gated tool node and approved, run the tool now.
	if pausedNode.Type == localmodel.WorkflowNodeTool {
		if !resume.Approved {
			markLastNodeTrace(run, pausedNode.ID, "failed", "", "rejected by reviewer: "+resume.Comment, now)
			return s.finishWorkflowRun(ctx, run, stateCtx, localmodel.WorkflowRunFailed, "", "tool execution rejected by human reviewer")
		}
		run.Status = localmodel.WorkflowRunRunning
		return s.executeWorkflowFrom(ctx, wf, run, stateCtx, pausedNode.ID, actorID, 0, true)
	}

	// Standard HITL gate node: pick branch based on approval decision.
	markLastNodeTrace(run, pausedNode.ID, "succeeded", string(decisionBytes), "", now)
	run.Status = localmodel.WorkflowRunRunning
	var nextID string
	if resume.Approved {
		nextID = pickNextEdgeTarget(wf.Edges, pausedNode.ID, []string{"approved", "true", "yes", ""})
	} else {
		nextID = pickNextEdgeTarget(wf.Edges, pausedNode.ID, []string{"rejected", "false", "no"})
		if nextID == "" {
			return s.finishWorkflowRun(ctx, run, stateCtx, localmodel.WorkflowRunCancelled, string(decisionBytes), "rejected at HITL gate: "+strings.TrimSpace(resume.Comment))
		}
	}
	if nextID == "" {
		return s.finishWorkflowRun(ctx, run, stateCtx, localmodel.WorkflowRunSucceeded, string(decisionBytes), "")
	}
	return s.executeWorkflowFrom(ctx, wf, run, stateCtx, nextID, actorID, 0, false)
}

func (s *WorkflowService) CancelWorkflowRun(ctx context.Context, runID uint64) (*localmodel.AIWorkflowRun, error) {
	run, err := s.GetWorkflowRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	if run.Status == localmodel.WorkflowRunSucceeded || run.Status == localmodel.WorkflowRunFailed || run.Status == localmodel.WorkflowRunCancelled {
		return run, nil
	}
	stateCtx := map[string]any{}
	_ = json.Unmarshal([]byte(run.ContextJSON), &stateCtx)
	return s.finishWorkflowRun(ctx, run, stateCtx, localmodel.WorkflowRunCancelled, run.Output, "cancelled by user")
}

func (s *WorkflowService) executeWorkflowFrom(
	ctx context.Context,
	wf *localmodel.AIWorkflow,
	run *localmodel.AIWorkflowRun,
	stateCtx map[string]any,
	startNodeID string,
	actorID uint64,
	depth int,
	toolApprovedOnce bool,
) (*localmodel.AIWorkflowRun, error) {
	nodeMap := indexWorkflowNodes(wf.Nodes)
	currID := startNodeID
	steps := 0

	for currID != "" {
		if ctx.Err() != nil {
			return s.finishWorkflowRun(ctx, run, stateCtx, localmodel.WorkflowRunFailed, "", "workflow context canceled")
		}
		steps++
		if steps > maxWorkflowExecSteps {
			return s.finishWorkflowRun(ctx, run, stateCtx, localmodel.WorkflowRunFailed, "", "workflow exceeded max execution steps")
		}
		node, ok := nodeMap[currID]
		if !ok {
			return s.finishWorkflowRun(ctx, run, stateCtx, localmodel.WorkflowRunFailed, "", fmt.Sprintf("node %q not found", currID))
		}
		run.CurrentNodeID = node.ID
		started := time.Now().UTC()
		trace := localmodel.WorkflowNodeTrace{
			NodeID:    node.ID,
			NodeType:  node.Type,
			Label:     node.Label,
			Status:    "running",
			StartedAt: started,
		}

		var nextID string
		switch node.Type {
		case localmodel.WorkflowNodeStart:
			inputText := fmt.Sprint(stateCtx["input_text"])
			trace.Input = inputText
			trace.Output = inputText
			trace.Status = "succeeded"
			finishTrace(&trace, started)
			run.NodeTraces = append(run.NodeTraces, trace)
			stateCtx[node.ID] = map[string]any{"output": inputText}
			stateCtx["last_output"] = inputText
			nextID = pickNextEdgeTarget(wf.Edges, node.ID, []string{"", "default"})

		case localmodel.WorkflowNodeHITL:
			prompt := interpolateTemplate(configString(node.Config, "prompt", "请人工审批确认是否继续执行"), stateCtx)
			trace.Input = prompt
			trace.Output = prompt
			trace.Status = "waiting_hitl"
			trace.DurationMs = time.Since(started).Milliseconds()
			run.NodeTraces = append(run.NodeTraces, trace)
			return s.pauseWorkflowRun(ctx, run, stateCtx, node.ID)

		case localmodel.WorkflowNodeCondition:
			leftRaw := configString(node.Config, "left", "{{last_output}}")
			op := strings.ToLower(strings.TrimSpace(configString(node.Config, "operator", "contains")))
			rightRaw := configString(node.Config, "right", "")
			leftVal := interpolateTemplate(leftRaw, stateCtx)
			rightVal := interpolateTemplate(rightRaw, stateCtx)
			matched := evalWorkflowCondition(leftVal, op, rightVal)
			trace.Input = fmt.Sprintf("%s %s %s", leftVal, op, rightVal)
			trace.Output = strconv.FormatBool(matched)
			trace.Status = "succeeded"
			finishTrace(&trace, started)
			run.NodeTraces = append(run.NodeTraces, trace)
			stateCtx[node.ID] = map[string]any{"output": trace.Output, "matched": matched}
			if matched {
				nextID = pickNextEdgeTarget(wf.Edges, node.ID, []string{"true", "yes", "1", ""})
			} else {
				nextID = pickNextEdgeTarget(wf.Edges, node.ID, []string{"false", "no", "0", "default"})
			}

		case localmodel.WorkflowNodeTool:
			toolName := strings.TrimSpace(configString(node.Config, "tool_name", ""))
			if toolName == "" || s.tools == nil {
				trace.Status = "failed"
				trace.Error = "tool_name or tool registry unavailable"
				finishTrace(&trace, started)
				run.NodeTraces = append(run.NodeTraces, trace)
				return s.finishWorkflowRun(ctx, run, stateCtx, localmodel.WorkflowRunFailed, "", trace.Error)
			}
			argsRaw := buildToolNodeArgs(node.Config, stateCtx)
			trace.Input = string(argsRaw)
			// Never bypass HITL for approval-required tools inside a workflow.
			if s.tools.RequiresApprovalContext(ctx, toolName) && !toolApprovedOnce {
				trace.Status = "waiting_hitl"
				trace.Output = fmt.Sprintf("Tool %q requires human approval before execution", toolName)
				trace.DurationMs = time.Since(started).Milliseconds()
				run.NodeTraces = append(run.NodeTraces, trace)
				return s.pauseWorkflowRun(ctx, run, stateCtx, node.ID)
			}
			toolApprovedOnce = false
			execCtx := agentcore.WithToolExecutionMeta(ctx, agentcore.ToolExecutionMeta{
				ActorID:        actorID,
				IdempotencyKey: fmt.Sprintf("wf-%d-%s-%d", run.ID, node.ID, steps),
			})
			resVal, execErr := s.tools.Execute(execCtx, toolName, argsRaw)
			if execErr != nil {
				trace.Status = "failed"
				trace.Error = execErr.Error()
				finishTrace(&trace, started)
				run.NodeTraces = append(run.NodeTraces, trace)
				return s.finishWorkflowRun(ctx, run, stateCtx, localmodel.WorkflowRunFailed, "", execErr.Error())
			}
			trace.Output = string(resVal)
			trace.Status = "succeeded"
			finishTrace(&trace, started)
			run.NodeTraces = append(run.NodeTraces, trace)
			stateCtx[node.ID] = map[string]any{"output": string(resVal)}
			stateCtx["last_output"] = string(resVal)
			nextID = pickNextEdgeTarget(wf.Edges, node.ID, []string{"", "default"})

		case localmodel.WorkflowNodeAgent:
			promptTpl := configString(node.Config, "input_template", "{{last_output}}")
			prompt := interpolateTemplate(promptTpl, stateCtx)
			trace.Input = prompt
			agentID := configUint64(node.Config, "agent_id")
			var outText string
			var agentRunID uint64
			var execErr error
			if agentID > 0 && s.agents != nil {
				outText, agentRunID, execErr = s.executeAgentNode(ctx, agentID, actorID, prompt, fmt.Sprintf("wf-%d-%s-%d", run.ID, node.ID, steps))
			} else if s.router != nil {
				outText, execErr = s.executeDirectLLMNode(ctx, node.Config, prompt)
			} else {
				execErr = fmt.Errorf("agent node requires agent_id or configured model router")
			}
			trace.AgentRunID = agentRunID
			if execErr != nil {
				trace.Status = "failed"
				trace.Error = execErr.Error()
				finishTrace(&trace, started)
				run.NodeTraces = append(run.NodeTraces, trace)
				return s.finishWorkflowRun(ctx, run, stateCtx, localmodel.WorkflowRunFailed, "", execErr.Error())
			}
			trace.Output = outText
			trace.Status = "succeeded"
			finishTrace(&trace, started)
			run.NodeTraces = append(run.NodeTraces, trace)
			stateCtx[node.ID] = map[string]any{"output": outText, "agent_run_id": agentRunID}
			stateCtx["last_output"] = outText
			nextID = pickNextEdgeTarget(wf.Edges, node.ID, []string{"", "default"})

		case localmodel.WorkflowNodeSubflow:
			subflowID := configUint64(node.Config, "subflow_id")
			if subflowID == 0 || subflowID == wf.ID {
				trace.Status = "failed"
				trace.Error = "invalid subflow_id"
				finishTrace(&trace, started)
				run.NodeTraces = append(run.NodeTraces, trace)
				return s.finishWorkflowRun(ctx, run, stateCtx, localmodel.WorkflowRunFailed, "", trace.Error)
			}
			subInputText := interpolateTemplate(configString(node.Config, "input_template", "{{last_output}}"), stateCtx)
			trace.Input = subInputText
			subRun, subErr := s.startWorkflowRunWithDepth(ctx, subflowID, actorID, map[string]any{"text": subInputText}, depth+1)
			if subErr != nil {
				trace.Status = "failed"
				trace.Error = subErr.Error()
				finishTrace(&trace, started)
				run.NodeTraces = append(run.NodeTraces, trace)
				return s.finishWorkflowRun(ctx, run, stateCtx, localmodel.WorkflowRunFailed, "", subErr.Error())
			}
			if subRun.Status != localmodel.WorkflowRunSucceeded {
				trace.Status = "failed"
				trace.Error = fmt.Sprintf("subflow #%d finished with status %s: %s", subflowID, subRun.Status, subRun.ErrorMsg)
				finishTrace(&trace, started)
				run.NodeTraces = append(run.NodeTraces, trace)
				return s.finishWorkflowRun(ctx, run, stateCtx, localmodel.WorkflowRunFailed, "", trace.Error)
			}
			trace.Output = subRun.Output
			trace.Status = "succeeded"
			finishTrace(&trace, started)
			run.NodeTraces = append(run.NodeTraces, trace)
			stateCtx[node.ID] = map[string]any{"output": subRun.Output, "subflow_run_id": subRun.ID}
			stateCtx["last_output"] = subRun.Output
			nextID = pickNextEdgeTarget(wf.Edges, node.ID, []string{"", "default"})

		case localmodel.WorkflowNodeEnd:
			outTpl := configString(node.Config, "output_template", "{{last_output}}")
			finalOut := interpolateTemplate(outTpl, stateCtx)
			trace.Input = fmt.Sprint(stateCtx["last_output"])
			trace.Output = finalOut
			trace.Status = "succeeded"
			finishTrace(&trace, started)
			run.NodeTraces = append(run.NodeTraces, trace)
			return s.finishWorkflowRun(ctx, run, stateCtx, localmodel.WorkflowRunSucceeded, finalOut, "")
		}

		currID = nextID
	}

	return s.finishWorkflowRun(ctx, run, stateCtx, localmodel.WorkflowRunSucceeded, fmt.Sprint(stateCtx["last_output"]), "")
}

func (s *WorkflowService) executeAgentNode(ctx context.Context, agentID, actorID uint64, prompt, idemKey string) (string, uint64, error) {
	if actorID == 0 {
		actorID = 1
	}
	res, err := s.agents.CreateRun(ctx, agentID, actorID, agentcore.CreateRunInput{
		Input:          prompt,
		IdempotencyKey: idemKey,
	})
	if err != nil {
		return "", 0, err
	}
	wait := s.AgentWait
	if wait <= 0 {
		wait = 90 * time.Second
	}
	cadence := s.PollCadence
	if cadence <= 0 {
		cadence = 100 * time.Millisecond
	}
	waitCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()

	var streamCh <-chan agentcore.RunStreamFrame
	if hub := s.agents.StreamHub(); hub != nil && res.Run.TenantID > 0 {
		var unsub func()
		streamCh, unsub = hub.Subscribe(res.Run.TenantID, res.Run.ID)
		defer unsub()
	}

	check := func() (string, bool, error) {
		cur, gErr := s.agents.GetRun(waitCtx, res.Run.ID)
		if gErr != nil || cur == nil {
			return "", false, gErr
		}
		if cur.Status == agentcore.RunSucceeded {
			return cur.Output, true, nil
		}
		if cur.IsTerminal() || cur.Status == agentcore.RunWaitingApproval {
			msg := cur.ErrorMessage
			if msg == "" {
				msg = "agent run ended with status " + cur.Status
			}
			return "", true, errors.New(msg)
		}
		return "", false, nil
	}

	if out, done, cErr := check(); done {
		return out, res.Run.ID, cErr
	}
	ticker := time.NewTicker(cadence)
	defer ticker.Stop()
	for {
		select {
		case <-waitCtx.Done():
			return "", res.Run.ID, fmt.Errorf("timeout waiting for agent run #%d", res.Run.ID)
		case frame, ok := <-streamCh:
			if !ok {
				streamCh = nil
				continue
			}
			if frame.Kind != agentcore.StreamFrameNotify {
				continue
			}
			if out, done, cErr := check(); done {
				return out, res.Run.ID, cErr
			}
		case <-ticker.C:
			if out, done, cErr := check(); done {
				return out, res.Run.ID, cErr
			}
		}
	}
}

func (s *WorkflowService) executeDirectLLMNode(ctx context.Context, cfg map[string]any, prompt string) (string, error) {
	modelID := configUint64(cfg, "model_id")
	modelName := configString(cfg, "model", "")
	chatProvider, _, err := s.router.ResolveProvider(ctx, modelID, modelName, localmodel.AIOperationChat)
	if err != nil {
		return "", err
	}
	systemPrompt := configString(cfg, "system_prompt", "You are a helpful AI workflow step.")
	var out strings.Builder
	err = chatProvider.Chat(ctx, []aiclient.ChatMessage{
		{Role: aiclient.RoleSystem, Content: systemPrompt},
		{Role: aiclient.RoleUser, Content: prompt},
	}, func(d aiclient.ChatDelta) error {
		if d.Content != "" {
			out.WriteString(d.Content)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return out.String(), nil
}

func (s *WorkflowService) pauseWorkflowRun(ctx context.Context, run *localmodel.AIWorkflowRun, stateCtx map[string]any, nodeID string) (*localmodel.AIWorkflowRun, error) {
	ctxBytes, _ := json.Marshal(stateCtx)
	tracesBytes, _ := json.Marshal(run.NodeTraces)
	now := time.Now().UTC()
	run.Status = localmodel.WorkflowRunWaitingHITL
	run.CurrentNodeID = nodeID
	run.ContextJSON = string(ctxBytes)
	run.NodeTracesJSON = string(tracesBytes)
	run.UpdatedAt = now
	if err := s.db.WithContext(ctx).Save(run).Error; err != nil {
		return nil, err
	}
	return run, nil
}

func (s *WorkflowService) finishWorkflowRun(ctx context.Context, run *localmodel.AIWorkflowRun, stateCtx map[string]any, status, output, errMsg string) (*localmodel.AIWorkflowRun, error) {
	ctxBytes, _ := json.Marshal(stateCtx)
	tracesBytes, _ := json.Marshal(run.NodeTraces)
	now := time.Now().UTC()
	run.Status = status
	run.Output = output
	run.ErrorMsg = errMsg
	run.ContextJSON = string(ctxBytes)
	run.NodeTracesJSON = string(tracesBytes)
	run.FinishedAt = &now
	run.UpdatedAt = now
	if err := s.db.WithContext(ctx).Save(run).Error; err != nil {
		return nil, err
	}
	return run, nil
}

func finishTrace(t *localmodel.WorkflowNodeTrace, started time.Time) {
	now := time.Now().UTC()
	t.FinishedAt = &now
	t.DurationMs = now.Sub(started).Milliseconds()
}

func markLastNodeTrace(run *localmodel.AIWorkflowRun, nodeID, status, output, errMsg string, at time.Time) {
	for i := len(run.NodeTraces) - 1; i >= 0; i-- {
		if run.NodeTraces[i].NodeID == nodeID {
			run.NodeTraces[i].Status = status
			if output != "" {
				run.NodeTraces[i].Output = output
			}
			if errMsg != "" {
				run.NodeTraces[i].Error = errMsg
			}
			run.NodeTraces[i].FinishedAt = &at
			run.NodeTraces[i].DurationMs = at.Sub(run.NodeTraces[i].StartedAt).Milliseconds()
			return
		}
	}
}

func indexWorkflowNodes(nodes []localmodel.WorkflowNode) map[string]localmodel.WorkflowNode {
	m := make(map[string]localmodel.WorkflowNode, len(nodes))
	for _, n := range nodes {
		m[n.ID] = n
	}
	return m
}

func pickNextEdgeTarget(edges []localmodel.WorkflowEdge, sourceID string, preferredLabels []string) string {
	var outgoing []localmodel.WorkflowEdge
	for _, e := range edges {
		if e.Source == sourceID {
			outgoing = append(outgoing, e)
		}
	}
	if len(outgoing) == 0 {
		return ""
	}
	for _, pref := range preferredLabels {
		want := strings.ToLower(strings.TrimSpace(pref))
		for _, e := range outgoing {
			if strings.ToLower(strings.TrimSpace(e.Label)) == want {
				return e.Target
			}
		}
	}
	return ""
}

func interpolateTemplate(tpl string, stateCtx map[string]any) string {
	return workflowVarPattern.ReplaceAllStringFunc(tpl, func(match string) string {
		sub := workflowVarPattern.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		if val, ok := lookupContextPath(stateCtx, sub[1]); ok {
			return val
		}
		return ""
	})
}

func lookupContextPath(root map[string]any, path string) (string, bool) {
	parts := strings.Split(path, ".")
	var cur any = root
	for _, p := range parts {
		m, ok := cur.(map[string]any)
		if !ok {
			return "", false
		}
		nxt, exists := m[p]
		if !exists {
			return "", false
		}
		cur = nxt
	}
	switch v := cur.(type) {
	case nil:
		return "", true
	case string:
		return v, true
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return fmt.Sprint(v), true
		}
		return string(b), true
	}
}

func evalWorkflowCondition(left, op, right string) bool {
	lTrim := strings.TrimSpace(left)
	rTrim := strings.TrimSpace(right)
	switch op {
	case "eq", "==":
		return strings.EqualFold(lTrim, rTrim)
	case "neq", "!=":
		return !strings.EqualFold(lTrim, rTrim)
	case "contains":
		return strings.Contains(strings.ToLower(lTrim), strings.ToLower(rTrim))
	case "not_contains":
		return !strings.Contains(strings.ToLower(lTrim), strings.ToLower(rTrim))
	case "exists", "not_empty":
		return lTrim != "" && lTrim != "null" && lTrim != "{}" && lTrim != "[]"
	case "empty":
		return lTrim == "" || lTrim == "null" || lTrim == "{}" || lTrim == "[]"
	case "gt", ">":
		lf, err1 := strconv.ParseFloat(lTrim, 64)
		rf, err2 := strconv.ParseFloat(rTrim, 64)
		return err1 == nil && err2 == nil && lf > rf
	case "lt", "<":
		lf, err1 := strconv.ParseFloat(lTrim, 64)
		rf, err2 := strconv.ParseFloat(rTrim, 64)
		return err1 == nil && err2 == nil && lf < rf
	default:
		return strings.Contains(strings.ToLower(lTrim), strings.ToLower(rTrim))
	}
}

func configString(cfg map[string]any, key, def string) string {
	if cfg == nil {
		return def
	}
	v, ok := cfg[key]
	if !ok || v == nil {
		return def
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func configUint64(cfg map[string]any, key string) uint64 {
	if cfg == nil {
		return 0
	}
	v, ok := cfg[key]
	if !ok || v == nil {
		return 0
	}
	switch n := v.(type) {
	case float64:
		if n > 0 {
			return uint64(n)
		}
	case int:
		if n > 0 {
			return uint64(n)
		}
	case int64:
		if n > 0 {
			return uint64(n)
		}
	case uint64:
		return n
	case string:
		parsed, _ := strconv.ParseUint(strings.TrimSpace(n), 10, 64)
		return parsed
	}
	return 0
}

func buildToolNodeArgs(cfg map[string]any, stateCtx map[string]any) agentcore.JSONValue {
	if cfg == nil {
		return agentcore.JSONValue(`{}`)
	}
	raw, ok := cfg["arguments"]
	if !ok || raw == nil {
		return agentcore.JSONValue(`{}`)
	}
	if str, ok := raw.(string); ok {
		rendered := interpolateTemplate(str, stateCtx)
		if json.Valid([]byte(rendered)) {
			return agentcore.JSONValue(rendered)
		}
	}
	if m, ok := raw.(map[string]any); ok {
		rendered := make(map[string]any, len(m))
		for k, v := range m {
			if s, ok := v.(string); ok {
				rendered[k] = interpolateTemplate(s, stateCtx)
			} else {
				rendered[k] = v
			}
		}
		b, _ := json.Marshal(rendered)
		return agentcore.JSONValue(b)
	}
	b, _ := json.Marshal(raw)
	return agentcore.JSONValue(b)
}
