package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func effectiveRunTimeout(run AgentRun) time.Duration {
	timeout := time.Duration(run.TimeoutSeconds) * time.Second
	if run.PausedMS > 0 {
		timeout += time.Duration(run.PausedMS) * time.Millisecond
	}
	return timeout
}

func cancelPendingApprovalsAndWaitingSteps(tx *gorm.DB, tenantID uint, runID uint64, now time.Time) error {
	if err := tx.Model(&AgentToolApproval{}).
		Where("tenant_id = ? AND run_id = ? AND status = ?", tenantID, runID, ApprovalPending).
		Updates(map[string]any{
			"status":          ApprovalCancelled,
			"decision_reason": "run cancelled",
			"decided_at":      now,
			"updated_at":      now,
		}).Error; err != nil {
		return err
	}
	var waitingSteps []AgentStep
	if err := tx.Select("id", "ordinal", "kind").
		Where("tenant_id = ? AND run_id = ? AND status IN ?", tenantID, runID, []string{StepRunning, StepWaitingApproval, StepWaitingSubAgent}).
		Limit(maxRecordedSteps + 1).Find(&waitingSteps).Error; err != nil {
		return err
	}
	if len(waitingSteps) == 0 {
		return nil
	}
	if err := tx.Model(&AgentStep{}).
		Where("tenant_id = ? AND run_id = ? AND status IN ?", tenantID, runID, []string{StepRunning, StepWaitingApproval, StepWaitingSubAgent}).
		Updates(map[string]any{
			"status":        StepCancelled,
			"error_code":    "cancelled",
			"error_message": "cancelled",
			"finished_at":   now,
		}).Error; err != nil {
		return err
	}
	for _, step := range waitingSteps {
		if step.Kind == StepKindTool || step.Kind == StepKindSubAgent {
			toolResult := tx.Model(&AgentToolCall{}).
				Where("tenant_id = ? AND run_id = ? AND step_id = ? AND status IN ?", tenantID, runID, step.ID, []string{StepRunning, StepWaitingApproval, StepWaitingSubAgent}).
				Updates(map[string]any{
					"status":        StepCancelled,
					"error_code":    "cancelled",
					"error_message": "cancelled",
					"finished_at":   now,
					"updated_at":    now,
				})
			if toolResult.Error != nil {
				return toolResult.Error
			}
			if toolResult.RowsAffected == 1 {
				if err := appendEvent(tx, tenantID, runID, &step.ID, "tool.cancelled", map[string]any{"ordinal": step.Ordinal}, now); err != nil {
					return err
				}
			}
		}
		if err := appendEvent(tx, tenantID, runID, &step.ID, "step.cancelled", map[string]any{"ordinal": step.Ordinal}, now); err != nil {
			return err
		}
	}
	return nil
}

// PauseForApproval suspends an owned active Run cleanly in waiting_approval,
// creates (or reloads) its pending AgentToolApproval row, and releases the
// worker lease so workers remain free for other runs.
func (r *Repository) PauseForApproval(
	ctx context.Context,
	run AgentRun,
	owner string,
	step AgentStep,
	toolCall AgentToolCall,
) (*AgentToolApproval, error) {
	if step.Kind != StepKindTool || toolCall.RunID != run.ID || toolCall.StepID != step.ID {
		return nil, ErrValidation
	}
	tenantCtx := tenant.WithContext(context.WithoutCancel(ctx), run.TenantID)
	now := r.now().UTC()
	var approval AgentToolApproval

	err := r.db.WithContext(tenantCtx).Transaction(func(tx *gorm.DB) error {
		if err := ensureOwnedRun(tx, run, owner); err != nil {
			return err
		}
		var currentRun AgentRun
		if err := tx.Where("tenant_id = ? AND id = ?", run.TenantID, run.ID).First(&currentRun).Error; err != nil {
			return normalizeDBError(err)
		}
		if currentRun.CancelRequestedAt != nil || currentRun.Status == RunCancelling {
			return ErrCancelled
		}

		findErr := tx.Where("tenant_id = ? AND tool_call_id = ?", run.TenantID, toolCall.ID).First(&approval).Error
		switch {
		case findErr == nil:
			if approval.Status != ApprovalPending {
				return ErrConflict
			}
		case errors.Is(findErr, gorm.ErrRecordNotFound):
			approval = AgentToolApproval{
				TenantID:    run.TenantID,
				RunID:       run.ID,
				StepID:      step.ID,
				ToolCallID:  toolCall.ID,
				ToolName:    toolCall.ToolName,
				Arguments:   toolCall.Arguments.Clone(),
				Status:      ApprovalPending,
				RequestedBy: run.RequestedBy,
				CreatedAt:   now,
				UpdatedAt:   now,
			}
			if err := tx.Create(&approval).Error; err != nil {
				return err
			}
		default:
			return findErr
		}

		if err := tx.Model(&AgentToolCall{}).
			Where("tenant_id = ? AND id = ? AND run_id = ?", run.TenantID, toolCall.ID, run.ID).
			Updates(map[string]any{"status": StepWaitingApproval, "updated_at": now}).Error; err != nil {
			return err
		}
		if err := tx.Model(&AgentStep{}).
			Where("tenant_id = ? AND id = ? AND run_id = ?", run.TenantID, step.ID, run.ID).
			Updates(map[string]any{"status": StepWaitingApproval}).Error; err != nil {
			return err
		}
		runRes := tx.Model(&AgentRun{}).
			Where("tenant_id = ? AND id = ? AND lease_owner = ? AND status = ?", run.TenantID, run.ID, owner, RunRunning).
			Updates(map[string]any{
				"status":           RunWaitingApproval,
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
		if err := appendEvent(tx, run.TenantID, run.ID, &step.ID, "tool.approval_requested", map[string]any{
			"approval_id": approval.ID,
			"tool":        toolCall.ToolName,
			"ordinal":     step.Ordinal,
		}, now); err != nil {
			return err
		}
		return appendEvent(tx, run.TenantID, run.ID, &step.ID, "run.waiting_approval", map[string]any{
			"approval_id": approval.ID,
			"tool":        toolCall.ToolName,
		}, now)
	})
	if err != nil {
		return nil, err
	}
	return &approval, nil
}

func (r *Repository) LookupToolApproval(ctx context.Context, tenantID uint, toolCallID uint64) (*AgentToolApproval, error) {
	if tenantID == 0 || toolCallID == 0 {
		return nil, ErrValidation
	}
	tenantCtx := tenant.WithContext(ctx, tenantID)
	var approval AgentToolApproval
	err := r.db.WithContext(tenantCtx).
		Where("tenant_id = ? AND tool_call_id = ?", tenantID, toolCallID).
		First(&approval).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &approval, nil
}

// DecideApproval records an operator approve/reject decision for a Run paused
// in waiting_approval and atomically re-queues the Run for a worker to resume.
func (r *Repository) DecideApproval(
	ctx context.Context,
	runID, approvalID, actorID uint64,
	approve bool,
	reason string,
) (*AgentRun, *AgentToolApproval, error) {
	tenantID, err := tenantIDFromContext(ctx)
	if err != nil {
		return nil, nil, err
	}
	if !validDatabaseID(runID) || !validDatabaseID(actorID) {
		return nil, nil, ErrValidation
	}
	reason = truncate(strings.TrimSpace(reason), 500)
	now := r.now().UTC()

	var run AgentRun
	var approval AgentToolApproval

	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		runQuery := tx.Where("tenant_id = ? AND id = ?", tenantID, runID)
		if tx.Name() != "sqlite" {
			runQuery = runQuery.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if findErr := runQuery.First(&run).Error; findErr != nil {
			return normalizeDBError(findErr)
		}
		if run.Status != RunWaitingApproval {
			return fmt.Errorf("%w: run is not waiting for approval", ErrConflict)
		}

		appQuery := tx.Where("tenant_id = ? AND run_id = ? AND status = ?", tenantID, runID, ApprovalPending)
		if approvalID > 0 {
			appQuery = tx.Where("tenant_id = ? AND run_id = ? AND id = ?", tenantID, runID, approvalID)
		}
		if findErr := appQuery.Order("id DESC").First(&approval).Error; findErr != nil {
			if errors.Is(findErr, gorm.ErrRecordNotFound) && approvalID == 0 {
				return fmt.Errorf("%w: no pending approval found", ErrNotFound)
			}
			return normalizeDBError(findErr)
		}
		if approval.Status != ApprovalPending {
			return fmt.Errorf("%w: approval already decided", ErrConflict)
		}

		newStatus := ApprovalRejected
		decisionName := "rejected"
		if approve {
			newStatus = ApprovalApproved
			decisionName = "approved"
		}
		if err := tx.Model(&AgentToolApproval{}).
			Where("tenant_id = ? AND id = ? AND status = ?", tenantID, approval.ID, ApprovalPending).
			Updates(map[string]any{
				"status":          newStatus,
				"decided_by":      actorID,
				"decision_reason": reason,
				"decided_at":      now,
				"updated_at":      now,
			}).Error; err != nil {
			return err
		}
		approval.Status = newStatus
		approval.DecidedBy = &actorID
		approval.DecisionReason = reason
		approval.DecidedAt = &now

		pausedDelta := now.Sub(approval.CreatedAt).Milliseconds()
		if pausedDelta < 0 {
			pausedDelta = 0
		}
		runRes := tx.Model(&AgentRun{}).
			Where("tenant_id = ? AND id = ? AND status = ?", tenantID, runID, RunWaitingApproval).
			Updates(map[string]any{
				"status":           RunQueued,
				"lease_owner":      "",
				"lease_expires_at": nil,
				"paused_ms":        run.PausedMS + pausedDelta,
				"updated_at":       now,
			})
		if runRes.Error != nil {
			return runRes.Error
		}
		if runRes.RowsAffected != 1 {
			return ErrConflict
		}
		run.Status = RunQueued
		run.PausedMS += pausedDelta
		run.LeaseExpiresAt = nil
		run.UpdatedAt = now

		stepID := approval.StepID
		if err := appendEvent(tx, tenantID, runID, &stepID, "tool.approval_decided", map[string]any{
			"approval_id": approval.ID,
			"tool":        approval.ToolName,
			"decision":    decisionName,
			"decided_by":  actorID,
			"reason":      reason,
		}, now); err != nil {
			return err
		}
		return appendEvent(tx, tenantID, runID, nil, "run.queued", map[string]any{
			"resumed_from_approval": true,
			"decision":              decisionName,
		}, now)
	})
	if err != nil {
		return nil, nil, err
	}
	return &run, &approval, nil
}

// RecoverToolStep commits a recoverable/rejected tool observation into the
// step ledger and advances the run checkpoint so the model can self-correct or
// respond gracefully on the next turn.
func (r *Repository) RecoverToolStep(
	ctx context.Context,
	run AgentRun,
	owner string,
	step AgentStep,
	toolCall AgentToolCall,
	observation JSONValue,
	code, message string,
	checkpoint Checkpoint,
) error {
	if (step.Kind != StepKindTool && step.Kind != StepKindSubAgent) || toolCall.RunID != run.ID || toolCall.StepID != step.ID || !json.Valid(observation) || len(observation) > maxToolResultBytes {
		return ErrValidation
	}
	if err := validateCheckpoint(checkpoint); err != nil {
		return fmt.Errorf("invalid checkpoint: %w", err)
	}
	tenantCtx := tenant.WithContext(ctx, run.TenantID)
	now := r.now().UTC()
	checkpointJSON, err := NewJSONValue(checkpoint)
	if err != nil {
		return err
	}
	code = truncate(code, 64)
	message = truncate(message, 500)

	return r.db.WithContext(tenantCtx).Transaction(func(tx *gorm.DB) error {
		if err := ensureOwnedRun(tx, run, owner); err != nil {
			return err
		}
		updated := tx.Model(&AgentToolCall{}).
			Where("tenant_id = ? AND id = ? AND run_id = ?", run.TenantID, toolCall.ID, run.ID).
			Updates(map[string]any{
				"status":        StepFailed,
				"result":        observation,
				"error_code":    code,
				"error_message": message,
				"finished_at":   now,
				"updated_at":    now,
			})
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected != 1 {
			return ErrLeaseLost
		}
		stepResult := tx.Model(&AgentStep{}).
			Where("tenant_id = ? AND id = ? AND run_id = ? AND status = ?", run.TenantID, step.ID, run.ID, StepRunning).
			Updates(map[string]any{
				"status":        StepFailed,
				"response":      observation,
				"error_code":    code,
				"error_message": message,
				"finished_at":   now,
			})
		if stepResult.Error != nil {
			return stepResult.Error
		}
		if stepResult.RowsAffected != 1 {
			return ErrLeaseLost
		}
		runResult := tx.Model(&AgentRun{}).
			Where("tenant_id = ? AND id = ? AND lease_owner = ? AND status IN ?", run.TenantID, run.ID, owner, []string{RunRunning, RunCancelling}).
			Updates(map[string]any{"checkpoint": checkpointJSON, "updated_at": now})
		if runResult.Error != nil {
			return runResult.Error
		}
		if runResult.RowsAffected != 1 {
			return ErrLeaseLost
		}
		if err := appendEvent(tx, run.TenantID, run.ID, &step.ID, "tool.failed", map[string]any{
			"ordinal":     step.Ordinal,
			"tool":        toolCall.ToolName,
			"code":        code,
			"recoverable": true,
		}, now); err != nil {
			return err
		}
		return appendEvent(tx, run.TenantID, run.ID, &step.ID, "step.failed", map[string]any{
			"ordinal":     step.Ordinal,
			"kind":        StepKindTool,
			"code":        code,
			"recoverable": true,
		}, now)
	})
}

func (r *Repository) ListApprovals(ctx context.Context, status string, page, pageSize int) ([]ApprovalListItem, int64, error) {
	tenantID, err := tenantIDFromContext(ctx)
	if err != nil {
		return nil, 0, err
	}
	page, pageSize = pageBounds(page, pageSize)
	query := applyApprovalOwnerScope(
		r.db.WithContext(ctx).Model(&AgentToolApproval{}).Where("tenant_id = ?", tenantID),
		ctx,
		tenantID,
	)
	if status != "" {
		query = query.Where("status = ?", status)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []AgentToolApproval
	if err := query.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	items := make([]ApprovalListItem, 0, len(rows))
	if len(rows) == 0 {
		return items, total, nil
	}
	runIDs := make([]uint64, 0, len(rows))
	for _, row := range rows {
		runIDs = append(runIDs, row.RunID)
	}
	var runs []AgentRun
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND id IN ?", tenantID, runIDs).
		Limit(len(runIDs)).Find(&runs).Error; err != nil {
		return nil, 0, err
	}
	runMap := make(map[uint64]AgentRun, len(runs))
	defIDs := make([]uint64, 0, len(runs))
	for _, run := range runs {
		runMap[run.ID] = run
		defIDs = append(defIDs, run.AgentDefinitionID)
	}
	defMap := make(map[uint64]string, len(defIDs))
	if len(defIDs) > 0 {
		var defs []AgentDefinition
		if err := r.db.WithContext(ctx).
			Select("id", "name").
			Where("tenant_id = ? AND id IN ?", tenantID, defIDs).
			Limit(len(defIDs)).Find(&defs).Error; err == nil {
			for _, def := range defs {
				defMap[def.ID] = def.Name
			}
		}
	}
	for _, row := range rows {
		run := runMap[row.RunID]
		items = append(items, ApprovalListItem{
			AgentToolApproval: row,
			AgentDefinitionID: run.AgentDefinitionID,
			AgentName:         defMap[run.AgentDefinitionID],
			RunStatus:         run.Status,
			RunInput:          run.Input,
		})
	}
	return items, total, nil
}

// HasRunApprovals reports whether runID in the current tenant has at least one
// HITL approval record, enabling approvers to inspect runs under review without
// widening read access to unrelated runs.
func (r *Repository) HasRunApprovals(ctx context.Context, runID uint64) (bool, error) {
	tenantID, err := tenantIDFromContext(ctx)
	if err != nil {
		return false, err
	}
	var count int64
	if err := r.db.WithContext(ctx).Model(&AgentToolApproval{}).
		Where("tenant_id = ? AND run_id = ?", tenantID, runID).
		Limit(1).Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}
