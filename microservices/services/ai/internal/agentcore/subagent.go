package agentcore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	SubAgentDelegateTool = "delegate_agent"
	SubAgentHandoffTool  = "handoff_agent"
	maxSubAgentDepth     = 3
	maxSubAgentInputRune = 16_000
)

var (
	ErrSubAgentNotAllowed    = errors.New("target sub-agent is not in allowed_sub_agents")
	ErrSubAgentDepthExceeded = errors.New("maximum sub-agent nesting depth exceeded")
)

// IsSubAgentTool reports whether name is one of the built-in kernel sub-agent
// orchestration tools (delegate_agent or handoff_agent).
func IsSubAgentTool(name string) bool {
	return name == SubAgentDelegateTool || name == SubAgentHandoffTool
}

// SubAgentToolDefinitions builds the virtual tool contracts injected into
// ModelRequest.Tools whenever AgentSpec.AllowedSubAgents is non-empty.
// They are resolved dynamically by the kernel so AgentVersion.ToolNames and
// agent_version_tools SHA256 hashes remain immutable.
func SubAgentToolDefinitions(allowed []uint64) []ToolDefinition {
	if len(allowed) == 0 {
		return nil
	}
	idList := make([]string, 0, len(allowed))
	for _, id := range allowed {
		idList = append(idList, fmt.Sprintf("%d", id))
	}
	allowedHint := strings.Join(idList, ", ")
	schema := MustJSONValue(map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"agent_definition_id", "input"},
		"properties": map[string]any{
			"agent_definition_id": map[string]any{
				"type":        "integer",
				"minimum":     1,
				"description": fmt.Sprintf("Target sub-agent definition ID (allowed: [%s])", allowedHint),
			},
			"input": map[string]any{
				"type":        "string",
				"minLength":   1,
				"maxLength":   maxSubAgentInputRune,
				"description": "Self-contained task prompt and context for the sub-agent",
			},
		},
	})
	return []ToolDefinition{
		{
			Schema:      ToolSpecSchema,
			Name:        SubAgentDelegateTool,
			Description: fmt.Sprintf("将子任务委派给指定子 Agent（允许 ID: [%s]）异步持久化执行，完成后将其结果返回当前 Agent 继续汇总。", allowedHint),
			ReadOnly:    false,
			TimeoutMS:   30_000,
			InputSchema: schema.Clone(),
		},
		{
			Schema:      ToolSpecSchema,
			Name:        SubAgentHandoffTool,
			Description: fmt.Sprintf("将整个任务交接给指定专家子 Agent（允许 ID: [%s]）接管，子 Agent 完成后直接作为当前 Run 的最终答复。", allowedHint),
			ReadOnly:    false,
			TimeoutMS:   30_000,
			InputSchema: schema.Clone(),
		},
	}
}

type subAgentCallArgs struct {
	AgentDefinitionID uint64 `json:"agent_definition_id"`
	Input             string `json:"input"`
}

type subAgentWaitMeta struct {
	ChildRunID        uint64 `json:"child_run_id"`
	TargetAgentID     uint64 `json:"target_agent_id"`
	TargetAgentName   string `json:"target_agent_name,omitempty"`
	Handoff           bool   `json:"handoff"`
	Status            string `json:"status"`
}

func parseSubAgentCallArgs(raw JSONValue, allowed []uint64) (subAgentCallArgs, error) {
	var args subAgentCallArgs
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&args); err != nil {
		return args, NewRecoverableToolError("invalid_arguments", fmt.Sprintf("invalid sub-agent arguments: %v", err))
	}
	args.Input = strings.TrimSpace(args.Input)
	if !validDatabaseID(args.AgentDefinitionID) {
		return args, NewRecoverableToolError("invalid_arguments", "agent_definition_id must be a positive integer")
	}
	if args.Input == "" || utf8.RuneCountInString(args.Input) > maxSubAgentInputRune {
		return args, NewRecoverableToolError("invalid_arguments", fmt.Sprintf("input must be 1..%d characters", maxSubAgentInputRune))
	}
	permitted := false
	for _, id := range allowed {
		if id == args.AgentDefinitionID {
			permitted = true
			break
		}
	}
	if !permitted {
		return args, NewRecoverableToolError("subagent_not_allowed", fmt.Sprintf("agent_definition_id %d is not in allowed_sub_agents", args.AgentDefinitionID))
	}
	return args, nil
}

// SpawnSubAgentAndPauseParent atomically verifies nesting depth and target
// agent publication, creates (or reloads idempotently) a durable child AgentRun
// linked via ParentRunID, transitions the parent Run/Step/ToolCall to
// waiting_subagent, and releases the parent worker lease.
func (r *Repository) SpawnSubAgentAndPauseParent(
	ctx context.Context,
	parentRun AgentRun,
	owner string,
	step AgentStep,
	toolCall AgentToolCall,
	targetAgentID uint64,
	subInput string,
	handoff bool,
) (*AgentRun, error) {
	if step.Kind != StepKindSubAgent || toolCall.RunID != parentRun.ID || toolCall.StepID != step.ID {
		return nil, ErrValidation
	}
	tenantCtx := tenant.WithContext(context.WithoutCancel(ctx), parentRun.TenantID)
	now := r.now().UTC()
	var childRun AgentRun

	err := r.db.WithContext(tenantCtx).Transaction(func(tx *gorm.DB) error {
		if err := ensureOwnedRun(tx, parentRun, owner); err != nil {
			return err
		}
		var currentParent AgentRun
		if err := tx.Where("tenant_id = ? AND id = ?", parentRun.TenantID, parentRun.ID).First(&currentParent).Error; err != nil {
			return normalizeDBError(err)
		}
		if currentParent.CancelRequestedAt != nil || currentParent.Status == RunCancelling {
			return ErrCancelled
		}

		// Guard against runaway recursion or cycles across the Run Tree.
		depth := 0
		cursor := currentParent
		for cursor.ParentRunID != nil && *cursor.ParentRunID > 0 {
			depth++
			if depth >= maxSubAgentDepth {
				return ErrSubAgentDepthExceeded
			}
			var ancestor AgentRun
			if err := tx.Select("id", "tenant_id", "parent_run_id").
				Where("tenant_id = ? AND id = ?", parentRun.TenantID, *cursor.ParentRunID).
				First(&ancestor).Error; err != nil {
				break
			}
			cursor = ancestor
		}

		var targetDef AgentDefinition
		if err := tx.Where("tenant_id = ? AND id = ?", parentRun.TenantID, targetAgentID).First(&targetDef).Error; err != nil {
			return normalizeDBError(err)
		}
		if targetDef.Status != DefinitionActive {
			return ErrDefinitionDisabled
		}
		if targetDef.LatestVersionID == nil || *targetDef.LatestVersionID == 0 {
			return ErrNoPublishedVersion
		}
		var targetVer AgentVersion
		if err := tx.Where("tenant_id = ? AND id = ? AND agent_definition_id = ?", parentRun.TenantID, *targetDef.LatestVersionID, targetDef.ID).
			First(&targetVer).Error; err != nil {
			return normalizeDBError(err)
		}

		childIdemKey := fmt.Sprintf("subagent:%d:%d:%d", parentRun.ID, step.Ordinal, toolCall.ID)
		findErr := tx.Where("tenant_id = ? AND requested_by = ? AND idempotency_key = ?",
			parentRun.TenantID, parentRun.RequestedBy, childIdemKey).First(&childRun).Error
		switch {
		case findErr == nil:
			// Reuse already-created child run on crash retry.
		case errors.Is(findErr, gorm.ErrRecordNotFound):
			childCP, cpErr := buildInitialCheckpoint(targetVer.Instructions, nil, subInput)
			if cpErr != nil {
				return cpErr
			}
			childCPJSON, jsonErr := NewJSONValue(childCP)
			if jsonErr != nil {
				return jsonErr
			}
			reqHash, _, hashErr := hashJSON(map[string]any{
				"agent_definition_id": targetDef.ID,
				"agent_version_id":    targetVer.ID,
				"requested_by":        parentRun.RequestedBy,
				"parent_run_id":       parentRun.ID,
				"input":               subInput,
			})
			if hashErr != nil {
				return hashErr
			}
			parentID := parentRun.ID
			childRun = AgentRun{
				TenantID:          parentRun.TenantID,
				AgentDefinitionID: targetDef.ID,
				AgentVersionID:    targetVer.ID,
				ParentRunID:       &parentID,
				RequestedBy:       parentRun.RequestedBy,
				IdempotencyKey:    childIdemKey,
				RequestSHA256:     reqHash,
				Input:             subInput,
				Status:            RunQueued,
				MaxSteps:          targetVer.MaxSteps,
				TimeoutSeconds:    targetVer.TimeoutSeconds,
				Checkpoint:        childCPJSON,
				CreatedAt:         now,
				UpdatedAt:         now,
			}
			if err := tx.Create(&childRun).Error; err != nil {
				return err
			}
			if err := appendEvent(tx, childRun.TenantID, childRun.ID, nil, "run.queued", map[string]any{
				"attempt":       0,
				"parent_run_id": parentRun.ID,
				"handoff":       handoff,
			}, now); err != nil {
				return err
			}
		default:
			return findErr
		}

		waitMeta, metaErr := NewJSONValue(subAgentWaitMeta{
			ChildRunID:      childRun.ID,
			TargetAgentID:   targetDef.ID,
			TargetAgentName: targetDef.Name,
			Handoff:         handoff,
			Status:          childRun.Status,
		})
		if metaErr != nil {
			return metaErr
		}

		if err := tx.Model(&AgentToolCall{}).
			Where("tenant_id = ? AND id = ? AND run_id = ?", parentRun.TenantID, toolCall.ID, parentRun.ID).
			Updates(map[string]any{
				"status":     StepWaitingSubAgent,
				"result":     waitMeta,
				"updated_at": now,
			}).Error; err != nil {
			return err
		}
		if err := tx.Model(&AgentStep{}).
			Where("tenant_id = ? AND id = ? AND run_id = ?", parentRun.TenantID, step.ID, parentRun.ID).
			Updates(map[string]any{
				"status":   StepWaitingSubAgent,
				"response": waitMeta,
			}).Error; err != nil {
			return err
		}
		runRes := tx.Model(&AgentRun{}).
			Where("tenant_id = ? AND id = ? AND lease_owner = ? AND status = ?", parentRun.TenantID, parentRun.ID, owner, RunRunning).
			Updates(map[string]any{
				"status":           RunWaitingSubAgent,
				"lease_owner":      "",
				"lease_expires_at": nil,
				"heartbeat_at":     now,
				"updated_at":       now,
			})
		if runRes.Error != nil {
			return runRes.Error
		}
		if runRes.RowsAffected != 1 {
			return ErrLeaseLost
		}
		if err := appendEvent(tx, parentRun.TenantID, parentRun.ID, &step.ID, "subagent.spawned", map[string]any{
			"child_run_id":      childRun.ID,
			"target_agent_id":   targetDef.ID,
			"target_agent_name": targetDef.Name,
			"handoff":           handoff,
			"ordinal":           step.Ordinal,
		}, now); err != nil {
			return err
		}
		return appendEvent(tx, parentRun.TenantID, parentRun.ID, &step.ID, "run.waiting_subagent", map[string]any{
			"child_run_id": childRun.ID,
			"handoff":      handoff,
		}, now)
	})
	if err != nil {
		return nil, err
	}
	return &childRun, nil
}

// wakeParentOnChildFinish is called inside the same transaction that moves a
// child AgentRun into a terminal state. If its parent is paused in
// waiting_subagent, the parent's waiting step, tool call, checkpoint, and
// paused_ms budget are atomically updated and the parent is re-queued.
func wakeParentOnChildFinish(
	tx *gorm.DB,
	childRun AgentRun,
	childStatus, childOutput, childErrCode, childErrMsg string,
	now time.Time,
) error {
	if childRun.ParentRunID == nil || *childRun.ParentRunID == 0 {
		return nil
	}
	parentID := *childRun.ParentRunID
	parentQuery := tx.Where("tenant_id = ? AND id = ?", childRun.TenantID, parentID)
	if tx.Name() != "sqlite" {
		parentQuery = parentQuery.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var parent AgentRun
	if err := parentQuery.First(&parent).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	if parent.Status != RunWaitingSubAgent {
		return nil
	}

	var waitingStep AgentStep
	if err := tx.Where("tenant_id = ? AND run_id = ? AND kind = ? AND status = ?",
		parent.TenantID, parent.ID, StepKindSubAgent, StepWaitingSubAgent).
		Order("ordinal DESC").First(&waitingStep).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	var waitingCall AgentToolCall
	if err := tx.Where("tenant_id = ? AND run_id = ? AND step_id = ? AND status = ?",
		parent.TenantID, parent.ID, waitingStep.ID, StepWaitingSubAgent).
		Order("id DESC").First(&waitingCall).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}

	var waitMeta subAgentWaitMeta
	_ = json.Unmarshal(waitingCall.Result, &waitMeta)
	// Ensure we only wake on the matching child run if metadata was persisted.
	if waitMeta.ChildRunID > 0 && waitMeta.ChildRunID != childRun.ID {
		return nil
	}

	checkpoint, cpErr := parent.DecodeCheckpoint()
	if cpErr != nil {
		return cpErr
	}

	boundedOutput := truncate(childOutput, maxToolResultBytes-1024)
	resultPayload := map[string]any{
		"child_run_id":        childRun.ID,
		"agent_definition_id": childRun.AgentDefinitionID,
		"status":              childStatus,
		"handoff":             waitMeta.Handoff,
		"output":              boundedOutput,
	}
	if childErrCode != "" {
		resultPayload["error_code"] = truncate(childErrCode, 64)
	}
	if childErrMsg != "" {
		resultPayload["error_message"] = truncate(childErrMsg, 500)
	}
	resultJSON, err := NewJSONValue(resultPayload)
	if err != nil {
		return err
	}

	toolCallID := waitingCall.ProviderCallID
	if checkpoint.PendingToolIndex < len(checkpoint.PendingToolCalls) {
		pending := checkpoint.PendingToolCalls[checkpoint.PendingToolIndex]
		if toolCallID == "" {
			toolCallID = pending.ID
		}
		checkpoint.PendingToolIndex++
		if checkpoint.PendingToolIndex >= len(checkpoint.PendingToolCalls) {
			checkpoint.PendingToolCalls = nil
			checkpoint.PendingToolIndex = 0
			checkpoint.PendingModelStep = 0
		}
	}
	checkpoint.Messages = append(checkpoint.Messages, Message{
		Role:       "tool",
		ToolCallID: toolCallID,
		Content:    string(resultJSON),
	})
	checkpoint.ToolCallsUsed++
	checkpoint.NextOrdinal++

	// Handoff fast-path: if the delegated specialist succeeded, commit its final
	// output directly as the parent's final assistant turn so the parent finishes
	// cleanly upon re-claim without spending another model turn.
	if waitMeta.Handoff && childStatus == RunSucceeded {
		checkpoint.PendingToolCalls = nil
		checkpoint.PendingToolIndex = 0
		checkpoint.PendingModelStep = 0
		checkpoint.Messages = append(checkpoint.Messages, Message{
			Role:    "assistant",
			Content: childOutput,
		})
	}
	if err := validateCheckpointSize(checkpoint); err != nil {
		// Fall back to a shorter preview inside tool message if full output overflows checkpoint limit.
		shortPayload := map[string]any{
			"child_run_id":        childRun.ID,
			"agent_definition_id": childRun.AgentDefinitionID,
			"status":              childStatus,
			"handoff":             waitMeta.Handoff,
			"output":              truncate(childOutput, 4096),
		}
		if shortJSON, sErr := NewJSONValue(shortPayload); sErr == nil {
			resultJSON = shortJSON
			for i := len(checkpoint.Messages) - 1; i >= 0; i-- {
				if checkpoint.Messages[i].Role == "tool" {
					checkpoint.Messages[i].Content = string(resultJSON)
					break
				}
			}
		}
	}
	checkpointJSON, err := NewJSONValue(checkpoint)
	if err != nil {
		return err
	}

	stepStatus := StepSucceeded
	if childStatus != RunSucceeded {
		stepStatus = StepFailed
	}
	if err := tx.Model(&AgentToolCall{}).
		Where("tenant_id = ? AND id = ? AND run_id = ?", parent.TenantID, waitingCall.ID, parent.ID).
		Updates(map[string]any{
			"status":        stepStatus,
			"result":        resultJSON,
			"error_code":    truncate(childErrCode, 64),
			"error_message": truncate(childErrMsg, 500),
			"finished_at":   now,
			"updated_at":    now,
		}).Error; err != nil {
		return err
	}
	if err := tx.Model(&AgentStep{}).
		Where("tenant_id = ? AND id = ? AND run_id = ?", parent.TenantID, waitingStep.ID, parent.ID).
		Updates(map[string]any{
			"status":        stepStatus,
			"response":      resultJSON,
			"error_code":    truncate(childErrCode, 64),
			"error_message": truncate(childErrMsg, 500),
			"finished_at":   now,
		}).Error; err != nil {
		return err
	}

	pausedDelta := now.Sub(parent.UpdatedAt).Milliseconds()
	if pausedDelta < 0 {
		pausedDelta = 0
	}
	if err := tx.Model(&AgentRun{}).
		Where("tenant_id = ? AND id = ? AND status = ?", parent.TenantID, parent.ID, RunWaitingSubAgent).
		Updates(map[string]any{
			"status":           RunQueued,
			"checkpoint":       checkpointJSON,
			"paused_ms":        parent.PausedMS + pausedDelta,
			"lease_owner":      "",
			"lease_expires_at": nil,
			"updated_at":       now,
		}).Error; err != nil {
		return err
	}
	if err := appendEvent(tx, parent.TenantID, parent.ID, &waitingStep.ID, "subagent.completed", map[string]any{
		"child_run_id": childRun.ID,
		"status":       childStatus,
		"handoff":      waitMeta.Handoff,
		"ordinal":      waitingStep.Ordinal,
	}, now); err != nil {
		return err
	}
	return appendEvent(tx, parent.TenantID, parent.ID, nil, "run.queued", map[string]any{
		"resumed_from_subagent": true,
		"child_run_id":          childRun.ID,
		"child_status":          childStatus,
	}, now)
}

// cascadeCancelChildRuns propagates cancellation down the Run Tree up to
// maxSubAgentDepth levels so orphaned sub-agents do not continue burning tokens
// after a parent Run is cancelled.
func cascadeCancelChildRuns(tx *gorm.DB, tenantID uint, parentRunID uint64, now time.Time, depth int) error {
	if depth > maxSubAgentDepth {
		return nil
	}
	var children []AgentRun
	if err := tx.Where("tenant_id = ? AND parent_run_id = ? AND status NOT IN ?",
		tenantID, parentRunID, []string{RunSucceeded, RunFailed, RunCancelled}).
		Limit(64).Find(&children).Error; err != nil {
		return err
	}
	for _, child := range children {
		updates := map[string]any{
			"cancel_requested_at": now,
			"updated_at":          now,
		}
		immediate := child.Status == RunQueued || child.Status == RunWaitingApproval || child.Status == RunWaitingSubAgent
		if immediate {
			updates["status"] = RunCancelled
			updates["finished_at"] = now
			updates["lease_owner"] = ""
			updates["lease_expires_at"] = nil
			updates["error_code"] = "parent_cancelled"
			updates["error_message"] = "parent run cancelled"
		} else {
			updates["status"] = RunCancelling
		}
		if err := tx.Model(&AgentRun{}).
			Where("tenant_id = ? AND id = ? AND status NOT IN ?", tenantID, child.ID, []string{RunSucceeded, RunFailed, RunCancelled}).
			Updates(updates).Error; err != nil {
			return err
		}
		if child.Status == RunWaitingApproval || child.Status == RunWaitingSubAgent {
			if err := cancelPendingApprovalsAndWaitingSteps(tx, tenantID, child.ID, now); err != nil {
				return err
			}
		}
		if err := appendEvent(tx, tenantID, child.ID, nil, "run.cancel_requested", map[string]any{
			"parent_run_id": parentRunID,
		}, now); err != nil {
			return err
		}
		if immediate {
			if err := appendEvent(tx, tenantID, child.ID, nil, "run.cancelled", map[string]any{
				"parent_cancelled": true,
			}, now); err != nil {
				return err
			}
		}
		if err := cascadeCancelChildRuns(tx, tenantID, child.ID, now, depth+1); err != nil {
			return err
		}
	}
	return nil
}
