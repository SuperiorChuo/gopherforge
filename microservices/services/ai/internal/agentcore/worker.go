package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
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
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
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
	toolNames, err := version.ToolNames()
	if err != nil {
		return w.failOwnedRun(parent, run, "invalid_version", "published version is invalid", nil)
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
	monitor := w.startLeaseMonitor(parent, runCtx, cancelRun, run)
	defer cancelRun()
	defer monitor.stop()

	fail := func(code, message string, step *AgentStep) error {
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
		if checkpoint.NextOrdinal > run.MaxSteps {
			return fail("max_steps_exceeded", ErrMaxStepsExceeded.Error(), nil)
		}
		if checkpoint.PendingToolIndex < len(checkpoint.PendingToolCalls) {
			callIndex := checkpoint.PendingToolIndex
			call := checkpoint.PendingToolCalls[callIndex]
			if _, allowed := allowedTools[call.Name]; !allowed {
				return fail("tool_not_granted", "model requested a tool outside the published grant", nil)
			}
			if len(call.Arguments) == 0 || len(call.Arguments) > maxToolArgumentsBytes || !json.Valid(call.Arguments) {
				return fail("invalid_tool_arguments", "model returned invalid tool arguments", nil)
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
				if w.tools.RequiresApprovalContext(runCtx, call.Name) {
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
				if recoveredCode == "" {
					execCtx := WithToolExecutionMeta(runCtx, ToolExecutionMeta{
						RunID:          run.ID,
						ActorID:        run.RequestedBy,
						IdempotencyKey: idempotencyKey,
					})
					result, err = w.tools.Execute(execCtx, call.Name, call.Arguments)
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

		step, startErr := w.repository.StartStep(runCtx, run, w.config.ID, checkpoint.NextOrdinal, StepKindModel, "model.complete", map[string]any{
			"model_id": version.ModelID, "messages": checkpoint.Messages, "tools": toolDefinitions,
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
		response, completeErr := completeModelSafely(w.models, runCtx, ModelRequest{
			ModelID: version.ModelID, ActorID: run.RequestedBy, RunID: run.ID,
			Messages: cloneMessages(checkpoint.Messages), Tools: cloneToolDefinitions(toolDefinitions),
		}, onDelta)
		if completeErr != nil {
			return fail("model_call_failed", "model call failed: "+completeErr.Error(), step)
		}
		if err := validateModelResponse(response, allowedTools); err != nil {
			return fail("invalid_model_response", err.Error(), step)
		}
		modelOrdinal := checkpoint.NextOrdinal
		checkpoint.Messages = append(checkpoint.Messages, Message{
			Role: "assistant", Content: response.Content, ToolCalls: append([]ToolCall(nil), response.ToolCalls...),
		})
		checkpoint.NextOrdinal++
		if len(response.ToolCalls) > 0 {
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
		if len(response.ToolCalls) == 0 {
			return w.completeOwnedRun(parent, run, monitor, response.Content)
		}
	}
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
