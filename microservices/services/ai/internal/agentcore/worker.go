package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"github.com/google/uuid"
)

type WorkerConfig struct {
	ID            string
	PollInterval  time.Duration
	LeaseDuration time.Duration
	StreamHub     *RunStreamHub
	WorkNotifier  WorkNotifier
	OnError       func(error)
	Now           func() time.Time
}

type Worker struct {
	repository *Repository
	models     ModelPort
	tools      *ToolRegistry
	streamHub  *RunStreamHub
	config     WorkerConfig
}

func NewWorker(repository *Repository, models ModelPort, tools *ToolRegistry, config WorkerConfig) *Worker {
	if config.ID == "" {
		hostname, _ := os.Hostname()
		config.ID = fmt.Sprintf("%s-%d-%s", hostname, os.Getpid(), uuid.NewString())
	}
	if config.PollInterval <= 0 {
		config.PollInterval = 500 * time.Millisecond
	}
	if config.LeaseDuration <= 0 {
		config.LeaseDuration = 30 * time.Second
	}
	return &Worker{repository: repository, models: models, tools: tools, streamHub: config.StreamHub, config: config}
}

func (w *Worker) currentTime() time.Time {
	if w.config.Now != nil {
		return w.config.Now().UTC()
	}
	if w.repository != nil && w.repository.now != nil {
		return w.repository.now().UTC()
	}
	return time.Now().UTC()
}

func (w *Worker) notifyStreamEvent(run AgentRun, eventType string) {
	if w.streamHub != nil {
		w.streamHub.NotifyEvent(run.TenantID, run.ID, eventType)
		if run.ParentRunID != nil && *run.ParentRunID > 0 &&
			(eventType == EventRunSucceeded || eventType == EventRunFailed || eventType == EventRunCancelled) {
			w.streamHub.NotifyEvent(run.TenantID, *run.ParentRunID, EventStepCompleted)
		}
	}
	if run.ParentRunID != nil && *run.ParentRunID > 0 &&
		(eventType == EventRunSucceeded || eventType == EventRunFailed || eventType == EventRunCancelled) {
		w.notifyWorkAvailable(context.Background())
	}
}

func (w *Worker) notifyWorkAvailable(ctx context.Context) {
	// Wired to WorkNotifier in wakeup.go.
	if w.config.WorkNotifier != nil {
		w.config.WorkNotifier.Notify(ctx)
	}
}

func (w *Worker) Run(ctx context.Context) {
	baseInterval := w.config.PollInterval
	if baseInterval <= 0 {
		baseInterval = 2 * time.Second
	}
	maxIdle := baseInterval * 5
	if maxIdle > 10*time.Second {
		maxIdle = 10 * time.Second
	}
	if maxIdle < baseInterval {
		maxIdle = baseInterval
	}
	currentInterval := baseInterval
	timer := time.NewTimer(0)
	defer timer.Stop()
	var wakeupCh <-chan struct{}
	if w.config.WorkNotifier != nil {
		wakeupCh = w.config.WorkNotifier.WaitCh()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-wakeupCh:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			currentInterval = baseInterval
		}
		worked, err := w.RunOnce(ctx)
		if err != nil && !errors.Is(err, context.Canceled) && w.config.OnError != nil {
			w.config.OnError(err)
		}
		if ctx.Err() != nil {
			return
		}
		if worked {
			currentInterval = baseInterval
			timer.Reset(0)
			continue
		}
		if currentInterval < maxIdle {
			currentInterval *= 2
			if currentInterval > maxIdle {
				currentInterval = maxIdle
			}
		}
		timer.Reset(currentInterval)
	}
}

// RunOnce claims and processes at most one Run. It is exported for deterministic
// worker competition and crash-recovery tests.
func (w *Worker) RunOnce(ctx context.Context) (bool, error) {
	run, err := w.repository.ClaimNext(ctx, w.config.ID, w.config.LeaseDuration)
	if err != nil {
		return false, err
	}
	if run == nil {
		return false, nil
	}
	w.notifyStreamEvent(*run, EventRunStarted)
	return true, w.processRun(ctx, *run)
}

// failOwnedRun fences a failure against the latest lease state. The monitor
// is intentionally best-effort, so a cancellation arriving between heartbeats
// must still win over a failure. A second check closes the race between the
// preflight and the conditional failure update.
func (w *Worker) failOwnedRun(parent context.Context, run AgentRun, code, message string, step *AgentStep) error {
	owned, cancelRequested, err := w.repository.RenewLease(parent, run, w.config.ID, w.config.LeaseDuration)
	if err != nil {
		return err
	}
	if !owned {
		return ErrLeaseLost
	}
	if cancelRequested {
		err := w.repository.CancelOwnedRun(parent, run, w.config.ID, "cancel requested")
		w.notifyStreamEvent(run, EventRunCancelled)
		return err
	}
	failureErr := w.repository.FailOwnedRun(parent, run, w.config.ID, code, message, step)
	if !errors.Is(failureErr, ErrLeaseLost) {
		w.notifyStreamEvent(run, EventRunFailed)
		return failureErr
	}
	owned, cancelRequested, checkErr := w.repository.RenewLease(parent, run, w.config.ID, w.config.LeaseDuration)
	if checkErr == nil && owned && cancelRequested {
		err := w.repository.CancelOwnedRun(parent, run, w.config.ID, "cancel requested")
		w.notifyStreamEvent(run, EventRunCancelled)
		return err
	}
	return failureErr
}

func (w *Worker) completeOwnedRun(parent context.Context, run AgentRun, monitor *leaseMonitor, output string) error {
	monitor.stop()
	if monitorErr := monitor.error(); monitorErr != nil {
		// Heartbeat failure means ownership is no longer provable; never
		// finalize a successful Run on that uncertainty.
		return monitorErr
	}
	switch {
	case monitor.lost.Load():
		return ErrLeaseLost
	case monitor.cancelRequested.Load():
		// 取消请求与最终完成并发：取消胜出，不把 run 标成 succeeded。
		err := w.repository.CancelOwnedRun(parent, run, w.config.ID, "cancel requested")
		w.notifyStreamEvent(run, EventRunCancelled)
		return err
	}
	if err := w.repository.CompleteRun(parent, run, w.config.ID, output); err != nil {
		if errors.Is(err, ErrRunTimeout) {
			return w.failOwnedRun(parent, run, "run_timeout", "run timeout exceeded", nil)
		}
		if errors.Is(err, ErrLeaseLost) {
			// DB 层兜底：CompleteRun 被并发取消抢先拒绝时，确认取消请求
			// 后收敛为 cancelled，不把 run 留在中间态。
			if ok, cancelRequested, checkErr := w.repository.RenewLease(parent, run, w.config.ID, w.config.LeaseDuration); checkErr == nil && ok && cancelRequested {
				cancelErr := w.repository.CancelOwnedRun(parent, run, w.config.ID, "cancel requested")
				w.notifyStreamEvent(run, EventRunCancelled)
				return cancelErr
			}
		}
		return err
	}
	w.notifyStreamEvent(run, EventRunSucceeded)
	return nil
}

type leaseMonitor struct {
	cancelRequested atomic.Bool
	lost            atomic.Bool
	errMu           sync.Mutex
	err             error
	stopOnce        sync.Once
	stopCh          chan struct{}
	doneCh          chan struct{}
	cancelRun       context.CancelFunc
}

func (m *leaseMonitor) stop() {
	m.stopOnce.Do(func() { close(m.stopCh) })
	<-m.doneCh
}

func (m *leaseMonitor) setError(err error) {
	m.errMu.Lock()
	m.err = err
	m.errMu.Unlock()
}

func (m *leaseMonitor) error() error {
	m.errMu.Lock()
	defer m.errMu.Unlock()
	return m.err
}

func (w *Worker) startLeaseMonitor(parent context.Context, runCtx context.Context, cancelRun context.CancelFunc, run AgentRun) *leaseMonitor {
	monitor := &leaseMonitor{stopCh: make(chan struct{}), doneCh: make(chan struct{}), cancelRun: cancelRun}
	interval := w.config.LeaseDuration / 3
	if interval < 100*time.Millisecond {
		interval = 100 * time.Millisecond
	}
	go func() {
		defer close(monitor.doneCh)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-monitor.stopCh:
				return
			case <-parent.Done():
				cancelRun()
				return
			case <-runCtx.Done():
				return
			case <-ticker.C:
				owned, cancelRequested, err := w.repository.RenewLease(parent, run, w.config.ID, w.config.LeaseDuration)
				if err != nil {
					monitor.setError(err)
					cancelRun()
					return
				}
				if !owned {
					monitor.lost.Store(true)
					cancelRun()
					return
				}
				if cancelRequested {
					monitor.cancelRequested.Store(true)
					cancelRun()
					return
				}
			}
		}
	}()
	return monitor
}

func (w *Worker) processRun(parent context.Context, run AgentRun) error {
	if run.CancelRequestedAt != nil {
		err := w.repository.CancelOwnedRun(parent, run, w.config.ID, "cancelled before execution")
		w.notifyStreamEvent(run, EventRunCancelled)
		return err
	}
	version, err := w.repository.LoadVersionForRun(parent, run)
	if err != nil {
		return w.failOwnedRun(parent, run, "version_unavailable", "published version unavailable", nil)
	}
	if err := version.ValidateIntegrity(); err != nil {
		return w.failOwnedRun(parent, run, "invalid_version", "published version integrity check failed", nil)
	}
	spec, err := version.DecodeSpec()
	if err != nil {
		return w.failOwnedRun(parent, run, "invalid_version", "published version spec decode failed", nil)
	}
	toolNames, err := version.ToolNames()
	if err != nil {
		return w.failOwnedRun(parent, run, "invalid_version", "published version is invalid", nil)
	}
	if run.TenantID == 0 {
		return w.failOwnedRun(parent, run, "missing_tenant", "agent run missing positive tenant_id", nil)
	}
	tenantParentCtx := tenant.WithContext(parent, run.TenantID)
	toolDefinitions, err := w.tools.ResolveContext(tenantParentCtx, toolNames)
	if err != nil {
		return w.failOwnedRun(parent, run, "tool_unavailable", "published tool is unavailable", nil)
	}
	expectedToolHashes, err := w.repository.LoadVersionToolHashes(parent, *version)
	if err != nil {
		return w.failOwnedRun(parent, run, "invalid_version", "published tool grants are invalid", nil)
	}
	for _, definition := range toolDefinitions {
		actualHash, hashErr := w.tools.SpecHashContext(tenantParentCtx, definition.Name)
		if hashErr != nil || expectedToolHashes[definition.Name] != actualHash {
			return w.failOwnedRun(parent, run, "tool_spec_changed", "published tool specification changed", nil)
		}
	}
	allowedTools := make(map[string]struct{}, len(toolDefinitions))
	for _, definition := range toolDefinitions {
		allowedTools[definition.Name] = struct{}{}
	}
	if len(spec.AllowedSubAgents) > 0 {
		subTools := SubAgentToolDefinitions(spec.AllowedSubAgents)
		toolDefinitions = append(toolDefinitions, subTools...)
		for _, subDef := range subTools {
			allowedTools[subDef.Name] = struct{}{}
		}
	}
	checkpoint, err := run.DecodeCheckpoint()
	if err != nil {
		return w.failOwnedRun(parent, run, "invalid_checkpoint", "run checkpoint is invalid", nil)
	}
	remaining := runTimeoutRemaining(run, w.currentTime())
	if remaining <= 0 {
		return w.failOwnedRun(parent, run, "run_timeout", "run timeout exceeded", nil)
	}

	runCtx, cancelRun := context.WithTimeout(parent, remaining)
	// 模型调用与工具执行都发生在租户上下文内：ModelPort 的配额归因、
	// 用量记账与模型目录查询（GORM tenant 插件）均要求 ctx 带租户。
	runCtx = tenant.WithContext(runCtx, run.TenantID)
	runCtx, runSpan := startAgentRunSpan(runCtx, run, version)
	var runSpanErr error
	defer func() {
		endSpanWithStatus(runSpan, runSpanErr)
	}()
	monitor := w.startLeaseMonitor(parent, runCtx, cancelRun, run)
	defer cancelRun()
	defer monitor.stop()

	fail := func(code, message string, step *AgentStep) error {
		runSpanErr = fmt.Errorf("%s: %s", code, message)
		monitor.stop()
		if monitor.lost.Load() {
			return ErrLeaseLost
		}
		if monitorErr := monitor.error(); monitorErr != nil {
			_ = w.repository.ReleaseLease(parent, run, w.config.ID)
			return monitorErr
		}
		if monitor.cancelRequested.Load() {
			err := w.repository.CancelOwnedRun(parent, run, w.config.ID, "cancel requested")
			w.notifyStreamEvent(run, EventRunCancelled)
			return err
		}
		if parent.Err() != nil {
			return w.repository.ReleaseLease(parent, run, w.config.ID)
		}
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return w.failOwnedRun(parent, run, "run_timeout", "run timeout exceeded", step)
		}
		return w.failOwnedRun(parent, run, code, message, step)
	}

	effectiveStepCap := run.MaxSteps
	if spec.MaxModelTurns > 0 || spec.MaxToolCalls > 0 {
		// When split turn/tool budgets are configured, allow enough ordinals
		// for model turns + tool calls + compaction + finalization within maxRecordedSteps.
		calcCap := spec.MaxModelTurns + spec.MaxToolCalls + 4
		if spec.MaxModelTurns == 0 {
			calcCap += run.MaxSteps
		}
		if calcCap > maxRecordedSteps {
			calcCap = maxRecordedSteps
		}
		if calcCap > effectiveStepCap {
			effectiveStepCap = calcCap
		}
	}

	for {
		if runCtx.Err() != nil {
			return fail("run_interrupted", "run interrupted", nil)
		}
		if output, final := checkpointFinalOutput(checkpoint); final {
			// CompleteModelStep 与 CompleteRun 分属两个事务；若进程恰好在
			// 前者提交后崩溃，已持久化的最终 assistant 响应只能收敛为完成，
			// 不能再次调用模型。
			return w.completeOwnedRun(parent, run, monitor, output)
		}
		if checkpoint.NextOrdinal > effectiveStepCap {
			return fail("max_steps_exceeded", ErrMaxStepsExceeded.Error(), nil)
		}

		// Budget exhaustion check: allow one graceful tool-free finalization
		// wrap-up call instead of failing abruptly when token/cost/turn/tool
		// budget is exhausted.
		forceFinalize := false
		if reason := budgetExhaustedReason(spec, checkpoint); reason != "" {
			if checkpoint.BudgetFinalized {
				return fail("budget_exceeded", reason, nil)
			}
			// Drop remaining pending tool calls cleanly so the wrap-up call synthesizes
			// the best answer from work already completed.
			if len(checkpoint.PendingToolCalls) > 0 {
				checkpoint.PendingToolCalls = nil
				checkpoint.PendingToolIndex = 0
				checkpoint.PendingModelStep = 0
			}
			checkpoint.BudgetFinalized = true
			forceFinalize = true
			checkpoint.Messages = append(checkpoint.Messages, Message{
				Role:    "user",
				Content: fmt.Sprintf("[Budget Notice: %s] Do not call any more tools. Synthesize and return the best final answer now based on all information gathered so far.", reason),
			})
		}

		if checkpoint.PendingToolIndex < len(checkpoint.PendingToolCalls) {
			// Plan a contiguous batch of strictly read-only, non-approval tools
			// for parallel execution while preserving deterministic commit order.
			if batchLen := w.planParallelReadOnlyBatch(runCtx, checkpoint, allowedTools, effectiveStepCap, spec); batchLen >= 2 {
				nextCP, errCode, errMsg, errStep, batchErr := w.executeParallelReadOnlyBatch(runCtx, run, checkpoint, batchLen)
				if batchErr != nil {
					return fail(errCode, errMsg, errStep)
				}
				checkpoint = nextCP
				w.notifyStreamEvent(run, EventStepCompleted)
				continue
			}

			callIndex := checkpoint.PendingToolIndex
			call := checkpoint.PendingToolCalls[callIndex]
			if _, allowed := allowedTools[call.Name]; !allowed {
				return fail("tool_not_granted", "model requested a tool outside the published grant", nil)
			}
			if len(call.Arguments) == 0 || len(call.Arguments) > maxToolArgumentsBytes || !json.Valid(call.Arguments) {
				return fail("invalid_tool_arguments", "model returned invalid tool arguments", nil)
			}
			if IsSubAgentTool(call.Name) {
				step, startErr := w.repository.StartStep(runCtx, run, w.config.ID, checkpoint.NextOrdinal, StepKindSubAgent, call.Name, call)
				if startErr != nil {
					return fail("step_start_failed", "sub-agent step could not start", nil)
				}
				idempotencyKey, argumentsHash, legacyKey, legacyHash, keyErr := toolCallIdentity(run.ID, checkpoint.PendingModelStep, callIndex, call)
				if keyErr != nil {
					return fail("tool_key_failed", "sub-agent idempotency key could not be created", step)
				}
				persistedCall, cached, beginErr := w.repository.BeginToolCallWithLegacy(runCtx, run, w.config.ID, *step, call, idempotencyKey, argumentsHash, legacyKey, legacyHash)
				if beginErr != nil {
					return fail("tool_start_failed", "sub-agent call could not start", step)
				}
				result := persistedCall.Result.Clone()
				recoveredCode, recoveredMsg := "", ""
				if !cached {
					subArgs, parseErr := parseSubAgentCallArgs(call.Arguments, spec.AllowedSubAgents)
					if parseErr != nil {
						if recErr, ok := AsRecoverableToolError(parseErr); ok {
							obs, obsErr := NewJSONValue(map[string]any{
								"ok":          false,
								"recoverable": true,
								"error_code":  truncate(recErr.Code, 64),
								"error":       truncate(recErr.Message, 500),
							})
							if obsErr != nil {
								return fail("subagent_invalid_args", recErr.Message, step)
							}
							result = obs
							recoveredCode = recErr.Code
							recoveredMsg = recErr.Message
						} else {
							return fail("subagent_invalid_args", parseErr.Error(), step)
						}
					} else {
						handoff := call.Name == SubAgentHandoffTool
						_, subSpan := startAgentSubAgentSpan(runCtx, run, step.Ordinal, subArgs.AgentDefinitionID, handoff)
						_, spawnErr := w.repository.SpawnSubAgentAndPauseParent(
							parent, run, w.config.ID, *step, *persistedCall,
							subArgs.AgentDefinitionID, subArgs.Input, handoff,
						)
						endSpanWithStatus(subSpan, spawnErr)
						if spawnErr == nil {
							monitor.stop()
							w.notifyStreamEvent(run, EventRunWaitingSubAgent)
							w.notifyWorkAvailable(parent)
							return nil
						}
						if errors.Is(spawnErr, ErrCancelled) {
							monitor.stop()
							cancelErr := w.repository.CancelOwnedRun(parent, run, w.config.ID, "cancel requested")
							w.notifyStreamEvent(run, EventRunCancelled)
							return cancelErr
						}
						if errors.Is(spawnErr, ErrSubAgentDepthExceeded) ||
							errors.Is(spawnErr, ErrDefinitionDisabled) ||
							errors.Is(spawnErr, ErrNoPublishedVersion) ||
							errors.Is(spawnErr, ErrNotFound) {
							code := "subagent_unavailable"
							if errors.Is(spawnErr, ErrSubAgentDepthExceeded) {
								code = "subagent_depth_exceeded"
							}
							obs, obsErr := NewJSONValue(map[string]any{
								"ok":          false,
								"recoverable": true,
								"error_code":  code,
								"error":       truncate(spawnErr.Error(), 500),
								"hint":        "Sub-agent cannot be delegated; handle the task directly or pick another allowed sub-agent.",
							})
							if obsErr != nil {
								return fail(code, spawnErr.Error(), step)
							}
							result = obs
							recoveredCode = code
							recoveredMsg = spawnErr.Error()
						} else {
							return fail("subagent_spawn_failed", "sub-agent could not be spawned", step)
						}
					}
				}
				checkpoint.Messages = append(checkpoint.Messages, Message{
					Role: "tool", ToolCallID: call.ID, Content: string(result),
				})
				checkpoint.PendingToolIndex++
				checkpoint.ToolCallsUsed++
				checkpoint.NextOrdinal++
				if checkpoint.PendingToolIndex >= len(checkpoint.PendingToolCalls) {
					checkpoint.PendingToolCalls = nil
					checkpoint.PendingToolIndex = 0
					checkpoint.PendingModelStep = 0
				}
				if err := validateCheckpointSize(checkpoint); err != nil {
					return fail("checkpoint_too_large", "run checkpoint exceeds limit", step)
				}
				if recoveredCode != "" {
					if err := w.repository.RecoverToolStep(runCtx, run, w.config.ID, *step, *persistedCall, result, recoveredCode, recoveredMsg, checkpoint); err != nil {
						return fail("tool_commit_failed", "sub-agent error could not be committed", step)
					}
				} else if err := w.repository.CompleteToolStep(runCtx, run, w.config.ID, *step, *persistedCall, result, checkpoint, cached); err != nil {
					return fail("tool_commit_failed", "sub-agent result could not be committed", step)
				}
				w.notifyStreamEvent(run, EventStepCompleted)
				continue
			}
			step, startErr := w.repository.StartStep(runCtx, run, w.config.ID, checkpoint.NextOrdinal, StepKindTool, call.Name, call)
			if startErr != nil {
				return fail("step_start_failed", "tool step could not start", nil)
			}
			idempotencyKey, argumentsHash, legacyKey, legacyHash, keyErr := toolCallIdentity(run.ID, checkpoint.PendingModelStep, callIndex, call)
			if keyErr != nil {
				return fail("tool_key_failed", "tool idempotency key could not be created", step)
			}
			persistedCall, cached, beginErr := w.repository.BeginToolCallWithLegacy(runCtx, run, w.config.ID, *step, call, idempotencyKey, argumentsHash, legacyKey, legacyHash)
			if beginErr != nil {
				return fail("tool_start_failed", "tool call could not start", step)
			}
			result := persistedCall.Result.Clone()
			recoveredCode, recoveredMsg := "", ""
			if !cached {
				dryRunMocked := false
				if checkpoint.DryRunTools && w.tools.RequiresApprovalContext(runCtx, call.Name) {
					dryPayload, dryErr := NewJSONValue(map[string]any{
						"ok":        true,
						"dry_run":   true,
						"mocked":    true,
						"tool":      call.Name,
						"arguments": json.RawMessage(call.Arguments),
						"message":   "Side-effect tool mocked in dry-run evaluation mode.",
					})
					if dryErr != nil {
						return fail("tool_result_encode_failed", "dry-run tool result could not be encoded", step)
					}
					result = dryPayload
					dryRunMocked = true
				}
				if !dryRunMocked && w.tools.RequiresApprovalContext(runCtx, call.Name) {
					approval, appErr := w.repository.LookupToolApproval(runCtx, run.TenantID, persistedCall.ID)
					if appErr != nil {
						return fail("approval_lookup_failed", "approval lookup failed", step)
					}
					if approval == nil || approval.Status == ApprovalPending {
						monitor.stop()
						if monitorErr := monitor.error(); monitorErr != nil {
							_ = w.repository.ReleaseLease(parent, run, w.config.ID)
							return monitorErr
						}
						if monitor.lost.Load() {
							return ErrLeaseLost
						}
						if monitor.cancelRequested.Load() {
							cancelErr := w.repository.CancelOwnedRun(parent, run, w.config.ID, "cancel requested")
							w.notifyStreamEvent(run, EventRunCancelled)
							return cancelErr
						}
						if _, pauseErr := w.repository.PauseForApproval(parent, run, w.config.ID, *step, *persistedCall); pauseErr != nil {
							if errors.Is(pauseErr, ErrCancelled) {
								cancelErr := w.repository.CancelOwnedRun(parent, run, w.config.ID, "cancel requested")
								w.notifyStreamEvent(run, EventRunCancelled)
								return cancelErr
							}
							return fail("approval_pause_failed", "run could not pause for approval", step)
						}
						w.notifyStreamEvent(run, EventRunWaitingApproval)
						return nil
					}
					if approval.Status == ApprovalRejected {
						rejectedPayload, payloadErr := NewJSONValue(map[string]any{
							"ok":         false,
							"status":     ApprovalRejected,
							"error_code": "approval_rejected",
							"reason":     approval.DecisionReason,
							"message":    "Tool call was rejected by human reviewer. Adapt your response or choose another approach without repeating the exact rejected request.",
						})
						if payloadErr != nil {
							return fail("tool_result_encode_failed", "tool rejection could not be encoded", step)
						}
						result = rejectedPayload
						recoveredCode = "approval_rejected"
						recoveredMsg = approval.DecisionReason
						if recoveredMsg == "" {
							recoveredMsg = "tool call rejected by human reviewer"
						}
					} else if approval.Status != ApprovalApproved {
						return fail("approval_invalid_state", "tool approval is not in actionable state", step)
					}
				}
				if !dryRunMocked && recoveredCode == "" {
					toolCtx, toolSpan := startAgentToolSpan(runCtx, run, step.Ordinal, call, false)
					execCtx := WithToolExecutionMeta(toolCtx, ToolExecutionMeta{
						RunID:             run.ID,
						AgentDefinitionID: run.AgentDefinitionID,
						ActorID:           run.RequestedBy,
						IdempotencyKey:    idempotencyKey,
					})
					result, err = w.tools.Execute(execCtx, call.Name, call.Arguments)
					endSpanWithStatus(toolSpan, err)
					if err != nil {
						if recErr, ok := AsRecoverableToolError(err); ok && runCtx.Err() == nil {
							obs, obsErr := NewJSONValue(map[string]any{
								"ok":          false,
								"recoverable": true,
								"error_code":  truncate(recErr.Code, 64),
								"error":       truncate(recErr.Message, 500),
								"hint":        "Inspect the error and retry with corrected parameters or pick an alternative.",
							})
							if obsErr != nil || len(obs) > maxToolResultBytes {
								return fail("tool_execution_failed", "tool execution failed", step)
							}
							result = obs
							recoveredCode = recErr.Code
							recoveredMsg = recErr.Message
						} else {
							return fail("tool_execution_failed", "tool execution failed", step)
						}
					}
				}
			}
			checkpoint.Messages = append(checkpoint.Messages, Message{
				Role: "tool", ToolCallID: call.ID, Content: string(result),
			})
			checkpoint.PendingToolIndex++
			checkpoint.ToolCallsUsed++
			checkpoint.NextOrdinal++
			if checkpoint.PendingToolIndex >= len(checkpoint.PendingToolCalls) {
				checkpoint.PendingToolCalls = nil
				checkpoint.PendingToolIndex = 0
				checkpoint.PendingModelStep = 0
			}
			if err := validateCheckpointSize(checkpoint); err != nil {
				return fail("checkpoint_too_large", "run checkpoint exceeds limit", step)
			}
			if recoveredCode != "" {
				if err := w.repository.RecoverToolStep(runCtx, run, w.config.ID, *step, *persistedCall, result, recoveredCode, recoveredMsg, checkpoint); err != nil {
					return fail("tool_commit_failed", "tool result could not be committed", step)
				}
			} else if err := w.repository.CompleteToolStep(runCtx, run, w.config.ID, *step, *persistedCall, result, checkpoint, cached); err != nil {
				return fail("tool_commit_failed", "tool result could not be committed", step)
			}
			w.notifyStreamEvent(run, EventStepCompleted)
			continue
		}

		// Context Engine: automatically compact older turns when estimated prompt
		// tokens cross 75% of the model context window, committing a durable
		// StepKindCompact step before the next model turn.
		if !forceFinalize && checkpoint.NextOrdinal < effectiveStepCap && shouldCompactContext(spec, checkpoint, toolDefinitions) {
			compactCtx, compactSpan := startAgentCompactSpan(runCtx, run, checkpoint.NextOrdinal)
			if compacted, ok := w.runContextCompaction(compactCtx, run, *version, spec, checkpoint, toolDefinitions); ok {
				compactStep, startErr := w.repository.StartStep(runCtx, run, w.config.ID, checkpoint.NextOrdinal, StepKindCompact, "context.compact", map[string]any{
					"before_messages": compacted.beforeMessages,
					"before_tokens":   compacted.beforeTokens,
					"context_window":  effectiveContextWindow(spec),
				})
				if startErr != nil {
					endSpanWithStatus(compactSpan, startErr)
					return fail("step_start_failed", "compact step could not start", nil)
				}
				checkpoint.Messages = compacted.messages
				checkpoint.CompactionCount++
				checkpoint.TokensUsed += compacted.inputTokens + compacted.outputTokens
				checkpoint.CostUsed += compacted.cost
				checkpoint.NextOrdinal++
				if err := validateCheckpointSize(checkpoint); err != nil {
					endSpanWithStatus(compactSpan, err)
					return fail("checkpoint_too_large", "compacted checkpoint exceeds limit", compactStep)
				}
				if err := w.repository.CompleteCompactStep(runCtx, run, w.config.ID, *compactStep, map[string]any{
					"before_messages": compacted.beforeMessages,
					"after_messages":  compacted.afterMessages,
					"before_tokens":   compacted.beforeTokens,
					"after_tokens":    compacted.afterTokens,
					"extractive":      compacted.extractiveApplied,
				}, compacted.inputTokens, compacted.outputTokens, checkpoint); err != nil {
					endSpanWithStatus(compactSpan, err)
					return fail("compact_commit_failed", "context compaction could not be committed", compactStep)
				}
				endSpanWithStatus(compactSpan, nil)
				w.notifyStreamEvent(run, EventStepCompleted)
				continue
			}
			endSpanWithStatus(compactSpan, nil)
		}

		reqTools := cloneToolDefinitions(toolDefinitions)
		if forceFinalize {
			reqTools = nil
		}
		step, startErr := w.repository.StartStep(runCtx, run, w.config.ID, checkpoint.NextOrdinal, StepKindModel, "model.complete", map[string]any{
			"model_id": version.ModelID, "messages": checkpoint.Messages, "tools": reqTools, "finalizing": forceFinalize,
		})
		if startErr != nil {
			return fail("step_start_failed", "model step could not start", nil)
		}
		w.notifyStreamEvent(run, EventStepStarted)
		var onDelta func(string)
		if w.streamHub != nil {
			stepOrdinal := step.Ordinal
			onDelta = func(delta string) {
				w.streamHub.PublishDelta(run.TenantID, run.ID, stepOrdinal, delta)
			}
		}
		modelCtx, modelSpan := startAgentModelSpan(runCtx, run, version.ModelID, step.Ordinal, forceFinalize)
		response, completeErr := completeModelSafely(w.models, modelCtx, ModelRequest{
			ModelID:           version.ModelID,
			ActorID:           run.RequestedBy,
			RunID:             run.ID,
			Messages:          cloneMessages(checkpoint.Messages),
			Tools:             reqTools,
			OutputSchema:      spec.OutputSchema.Clone(),
			ReasoningEffort:   spec.ReasoningEffort,
			EnablePromptCache: spec.EnablePromptCache,
		}, onDelta)
		if completeErr == nil {
			recordAgentModelSpanUsage(modelSpan, response)
		}
		endSpanWithStatus(modelSpan, completeErr)
		if completeErr != nil {
			return fail("model_call_failed", "model call failed: "+completeErr.Error(), step)
		}
		if forceFinalize && len(response.ToolCalls) > 0 {
			// Strip disallowed tool calls during wrap-up if model still emitted them.
			response.ToolCalls = nil
			if strings.TrimSpace(response.Content) == "" {
				response.Content = "Reached execution budget limit; unable to invoke additional tools."
			}
		}
		if err := validateModelResponse(response, allowedTools); err != nil {
			return fail("invalid_model_response", err.Error(), step)
		}

		// Structured OutputSchema validation on final assistant answer with self-healing retry.
		schemaRetryNeeded := false
		var schemaErrMsg string
		if len(response.ToolCalls) == 0 && len(spec.OutputSchema) > 0 {
			normalizedJSON, schemaErr := validateAndNormalizeStructuredOutput(response.Content, spec.OutputSchema)
			if schemaErr == nil {
				response.Content = normalizedJSON
			} else if checkpoint.OutputSchemaRetries < 2 && checkpoint.NextOrdinal < effectiveStepCap && !forceFinalize {
				schemaRetryNeeded = true
				schemaErrMsg = schemaErr.Error()
			} else {
				return fail("invalid_structured_output", "model output failed output_schema validation: "+schemaErr.Error(), step)
			}
		}

		modelOrdinal := checkpoint.NextOrdinal
		checkpoint.Messages = append(checkpoint.Messages, Message{
			Role: "assistant", Content: response.Content, Reasoning: response.Reasoning, ToolCalls: append([]ToolCall(nil), response.ToolCalls...),
		})
		checkpoint.ModelTurnsUsed++
		checkpoint.TokensUsed += response.Usage.InputTokens + response.Usage.OutputTokens
		checkpoint.CostUsed += response.Usage.Cost
		checkpoint.NextOrdinal++
		if schemaRetryNeeded {
			checkpoint.OutputSchemaRetries++
			checkpoint.Messages = append(checkpoint.Messages, Message{
				Role:    "user",
				Content: fmt.Sprintf("Your previous output did not satisfy the required JSON output schema (%s). Reply ONLY with valid JSON matching the schema.", schemaErrMsg),
			})
		} else if len(response.ToolCalls) > 0 {
			checkpoint.PendingToolCalls = cloneToolCalls(response.ToolCalls)
			checkpoint.PendingToolIndex = 0
			checkpoint.PendingModelStep = modelOrdinal
		}
		if err := validateCheckpointSize(checkpoint); err != nil {
			return fail("checkpoint_too_large", "run checkpoint exceeds limit", step)
		}
		if err := w.repository.CompleteModelStep(runCtx, run, w.config.ID, *step, response, checkpoint); err != nil {
			return fail("model_commit_failed", "model response could not be committed", step)
		}
		w.notifyStreamEvent(run, EventStepCompleted)
		if len(response.ToolCalls) == 0 && !schemaRetryNeeded {
			return w.completeOwnedRun(parent, run, monitor, response.Content)
		}
	}
}

func budgetExhaustedReason(spec AgentSpec, cp Checkpoint) string {
	if spec.MaxModelTurns > 0 && cp.ModelTurnsUsed >= spec.MaxModelTurns {
		return fmt.Sprintf("max_model_turns %d reached", spec.MaxModelTurns)
	}
	if spec.MaxToolCalls > 0 && cp.ToolCallsUsed >= spec.MaxToolCalls && len(cp.PendingToolCalls) > 0 {
		return fmt.Sprintf("max_tool_calls %d reached", spec.MaxToolCalls)
	}
	if spec.MaxTokensBudget > 0 && cp.TokensUsed >= spec.MaxTokensBudget {
		return fmt.Sprintf("max_tokens_budget %d reached (%d used)", spec.MaxTokensBudget, cp.TokensUsed)
	}
	if spec.MaxCostBudget > 0 && cp.CostUsed >= spec.MaxCostBudget {
		return fmt.Sprintf("max_cost_budget %.4f reached (%.4f used)", spec.MaxCostBudget, cp.CostUsed)
	}
	return ""
}

func validateAndNormalizeStructuredOutput(content string, schema JSONValue) (string, error) {
	trimmed := strings.TrimSpace(content)
	candidate := trimmed
	if strings.HasPrefix(candidate, "```") {
		if nl := strings.IndexByte(candidate, '\n'); nl >= 0 {
			candidate = candidate[nl+1:]
		}
		if end := strings.LastIndex(candidate, "```"); end >= 0 {
			candidate = strings.TrimSpace(candidate[:end])
		}
	}
	if err := ValidateJSONAgainstSchema([]byte(candidate), schema); err != nil {
		return "", err
	}
	return candidate, nil
}

func (w *Worker) planParallelReadOnlyBatch(
	ctx context.Context,
	cp Checkpoint,
	allowedTools map[string]struct{},
	effectiveStepCap int,
	spec AgentSpec,
) int {
	remainingCalls := len(cp.PendingToolCalls) - cp.PendingToolIndex
	if remainingCalls < 2 {
		return 0
	}
	maxBatch := remainingCalls
	if maxBatch > maxParallelReadOnlyTools {
		maxBatch = maxParallelReadOnlyTools
	}
	if remainingSteps := effectiveStepCap - cp.NextOrdinal + 1; remainingSteps < maxBatch {
		maxBatch = remainingSteps
	}
	if spec.MaxToolCalls > 0 {
		if remainingBudget := spec.MaxToolCalls - cp.ToolCallsUsed; remainingBudget < maxBatch {
			maxBatch = remainingBudget
		}
	}
	count := 0
	for i := 0; i < maxBatch; i++ {
		call := cp.PendingToolCalls[cp.PendingToolIndex+i]
		if _, allowed := allowedTools[call.Name]; !allowed {
			break
		}
		if len(call.Arguments) == 0 || len(call.Arguments) > maxToolArgumentsBytes || !json.Valid(call.Arguments) {
			break
		}
		if !w.tools.IsReadOnlyContext(ctx, call.Name) {
			break
		}
		count++
	}
	return count
}

func (w *Worker) executeParallelReadOnlyBatch(
	runCtx context.Context,
	run AgentRun,
	checkpoint Checkpoint,
	batchLen int,
) (Checkpoint, string, string, *AgentStep, error) {
	type preparedItem struct {
		callIndex      int
		call           ToolCall
		step           *AgentStep
		persistedCall  *AgentToolCall
		cached         bool
		idempotencyKey string
		result         JSONValue
		recoveredCode  string
		recoveredMsg   string
		fatalErr       error
	}

	items := make([]preparedItem, batchLen)
	for offset := 0; offset < batchLen; offset++ {
		callIndex := checkpoint.PendingToolIndex + offset
		call := checkpoint.PendingToolCalls[callIndex]
		ordinal := checkpoint.NextOrdinal + offset
		step, startErr := w.repository.StartStep(runCtx, run, w.config.ID, ordinal, StepKindTool, call.Name, call)
		if startErr != nil {
			return checkpoint, "step_start_failed", "tool step could not start", nil, startErr
		}
		idempotencyKey, argumentsHash, legacyKey, legacyHash, keyErr := toolCallIdentity(run.ID, checkpoint.PendingModelStep, callIndex, call)
		if keyErr != nil {
			return checkpoint, "tool_key_failed", "tool idempotency key could not be created", step, keyErr
		}
		persistedCall, cached, beginErr := w.repository.BeginToolCallWithLegacy(runCtx, run, w.config.ID, *step, call, idempotencyKey, argumentsHash, legacyKey, legacyHash)
		if beginErr != nil {
			return checkpoint, "tool_start_failed", "tool call could not start", step, beginErr
		}
		items[offset] = preparedItem{
			callIndex:      callIndex,
			call:           call,
			step:           step,
			persistedCall:  persistedCall,
			cached:         cached,
			idempotencyKey: idempotencyKey,
			result:         persistedCall.Result.Clone(),
		}
	}

	var wg sync.WaitGroup
	for i := range items {
		if items[i].cached {
			continue
		}
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			it := &items[idx]
			toolCtx, toolSpan := startAgentToolSpan(runCtx, run, it.step.Ordinal, it.call, true)
			execCtx := WithToolExecutionMeta(toolCtx, ToolExecutionMeta{
				RunID:             run.ID,
				AgentDefinitionID: run.AgentDefinitionID,
				ActorID:           run.RequestedBy,
				IdempotencyKey:    it.idempotencyKey,
			})
			res, execErr := w.tools.Execute(execCtx, it.call.Name, it.call.Arguments)
			endSpanWithStatus(toolSpan, execErr)
			if execErr != nil {
				if recErr, ok := AsRecoverableToolError(execErr); ok && runCtx.Err() == nil {
					obs, obsErr := NewJSONValue(map[string]any{
						"ok":          false,
						"recoverable": true,
						"error_code":  truncate(recErr.Code, 64),
						"error":       truncate(recErr.Message, 500),
						"hint":        "Inspect the error and retry with corrected parameters or pick an alternative.",
					})
					if obsErr == nil && len(obs) <= maxToolResultBytes {
						it.result = obs
						it.recoveredCode = recErr.Code
						it.recoveredMsg = recErr.Message
						return
					}
				}
				it.fatalErr = execErr
				return
			}
			it.result = res
		}(i)
	}
	wg.Wait()

	for i := range items {
		it := &items[i]
		if it.fatalErr != nil {
			return checkpoint, "tool_execution_failed", "tool execution failed", it.step, it.fatalErr
		}
		checkpoint.Messages = append(checkpoint.Messages, Message{
			Role: "tool", ToolCallID: it.call.ID, Content: string(it.result),
		})
		checkpoint.PendingToolIndex++
		checkpoint.ToolCallsUsed++
		checkpoint.NextOrdinal++
		if checkpoint.PendingToolIndex >= len(checkpoint.PendingToolCalls) {
			checkpoint.PendingToolCalls = nil
			checkpoint.PendingToolIndex = 0
			checkpoint.PendingModelStep = 0
		}
		if err := validateCheckpointSize(checkpoint); err != nil {
			return checkpoint, "checkpoint_too_large", "run checkpoint exceeds limit", it.step, err
		}
		if it.recoveredCode != "" {
			if err := w.repository.RecoverToolStep(runCtx, run, w.config.ID, *it.step, *it.persistedCall, it.result, it.recoveredCode, it.recoveredMsg, checkpoint); err != nil {
				return checkpoint, "tool_commit_failed", "tool result could not be committed", it.step, err
			}
		} else if err := w.repository.CompleteToolStep(runCtx, run, w.config.ID, *it.step, *it.persistedCall, it.result, checkpoint, it.cached); err != nil {
			return checkpoint, "tool_commit_failed", "tool result could not be committed", it.step, err
		}
	}
	return checkpoint, "", "", nil, nil
}

func completeModelSafely(models ModelPort, ctx context.Context, request ModelRequest, onDelta func(string)) (response ModelResponse, err error) {
	defer func() {
		if recover() != nil {
			response = ModelResponse{}
			err = fmt.Errorf("model adapter panicked")
		}
	}()
	if models == nil {
		return ModelResponse{}, fmt.Errorf("model adapter is not configured")
	}
	if streaming, ok := models.(StreamingModelPort); ok && onDelta != nil {
		return streaming.CompleteStream(ctx, request, onDelta)
	}
	return models.Complete(ctx, request)
}

func checkpointFinalOutput(checkpoint Checkpoint) (string, bool) {
	if len(checkpoint.PendingToolCalls) > 0 || checkpoint.PendingToolIndex != 0 || checkpoint.PendingModelStep != 0 || len(checkpoint.Messages) == 0 {
		return "", false
	}
	last := checkpoint.Messages[len(checkpoint.Messages)-1]
	if last.Role != "assistant" || len(last.ToolCalls) != 0 || last.Content == "" {
		return "", false
	}
	return last.Content, true
}

func runTimeoutRemaining(run AgentRun, now time.Time) time.Duration {
	timeout := effectiveRunTimeout(run)
	start := now
	if run.StartedAt != nil && !run.StartedAt.IsZero() {
		start = run.StartedAt.UTC()
	}
	elapsed := now.Sub(start)
	if elapsed <= 0 {
		return timeout
	}
	if elapsed >= timeout {
		return 0
	}
	return timeout - elapsed
}

func validateModelResponse(response ModelResponse, allowedTools map[string]struct{}) error {
	if err := validateModelResponseShape(response); err != nil {
		return err
	}
	for _, call := range response.ToolCalls {
		if _, allowed := allowedTools[call.Name]; !allowed {
			return fmt.Errorf("model requested a tool outside the published grant")
		}
	}
	return nil
}

func validateModelResponseShape(response ModelResponse) error {
	if len(response.Content) > maxModelContentBytes || len(response.ToolCalls) > maxModelToolCalls || response.Usage.InputTokens < 0 || response.Usage.OutputTokens < 0 {
		return fmt.Errorf("model response exceeds limits")
	}
	if response.Content == "" && len(response.ToolCalls) == 0 {
		return fmt.Errorf("model returned neither content nor tool calls")
	}
	seenIDs := make(map[string]struct{}, len(response.ToolCalls))
	for _, call := range response.ToolCalls {
		if call.ID == "" || len(call.ID) > 128 || !toolNamePattern.MatchString(call.Name) || len(call.Arguments) == 0 || len(call.Arguments) > maxToolArgumentsBytes || !json.Valid(call.Arguments) {
			return fmt.Errorf("model returned an invalid tool call")
		}
		if _, duplicate := seenIDs[call.ID]; duplicate {
			return fmt.Errorf("model returned duplicate tool call ids")
		}
		seenIDs[call.ID] = struct{}{}
	}
	return nil
}

func validateCheckpointSize(checkpoint Checkpoint) error {
	encoded, err := json.Marshal(checkpoint)
	if err != nil {
		return err
	}
	if len(encoded) > maxCheckpointBytes {
		return fmt.Errorf("checkpoint exceeds 512 KiB")
	}
	return nil
}

func cloneToolCalls(calls []ToolCall) []ToolCall {
	result := make([]ToolCall, len(calls))
	for index, call := range calls {
		result[index] = call
		result[index].Arguments = call.Arguments.Clone()
	}
	return result
}

func cloneMessages(messages []Message) []Message {
	result := make([]Message, len(messages))
	for index, message := range messages {
		result[index] = message
		result[index].ToolCalls = cloneToolCalls(message.ToolCalls)
	}
	return result
}

func cloneToolDefinitions(definitions []ToolDefinition) []ToolDefinition {
	result := make([]ToolDefinition, len(definitions))
	for index, definition := range definitions {
		result[index] = definition
		result[index].InputSchema = definition.InputSchema.Clone()
	}
	return result
}
