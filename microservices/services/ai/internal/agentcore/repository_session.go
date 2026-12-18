package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type createRunSessionPlan struct {
	SessionID     *uint64
	ParentRunID   *uint64
	CreateSession bool
	Instructions  string
	DryRunTools   bool
}

func (r *Repository) GetSession(ctx context.Context, id uint64) (*AgentSession, error) {
	tenantID, err := tenantIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	var session AgentSession
	err = applyOwnerScope(
		r.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id),
		ctx,
		"created_by",
	).First(&session).Error
	if err != nil {
		return nil, normalizeDBError(err)
	}
	return &session, nil
}

func (r *Repository) ListSessions(ctx context.Context, definitionID uint64, page, pageSize int) ([]AgentSession, int64, error) {
	tenantID, err := tenantIDFromContext(ctx)
	if err != nil {
		return nil, 0, err
	}
	page, pageSize = pageBounds(page, pageSize)
	query := applyOwnerScope(
		r.db.WithContext(ctx).Model(&AgentSession{}).Where("tenant_id = ?", tenantID),
		ctx,
		"created_by",
	)
	if definitionID != 0 {
		query = query.Where("agent_definition_id = ?", definitionID)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var sessions []AgentSession
	err = query.Order("updated_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&sessions).Error
	return sessions, total, err
}

func (r *Repository) GetSessionDetails(ctx context.Context, id uint64) (*SessionDetails, error) {
	session, err := r.GetSession(ctx, id)
	if err != nil {
		return nil, err
	}
	var runs []AgentRun
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND session_id = ?", session.TenantID, session.ID).
		Order("id ASC").Limit(maxSessionListedRuns).Find(&runs).Error; err != nil {
		return nil, err
	}
	return &SessionDetails{
		Session: *session,
		Runs:    toSessionRunItems(runs),
	}, nil
}

// CreateRunWithSession atomically validates/creates the session, enforces
// single active run per session, assembles bounded multi-turn history into the
// initial checkpoint, and persists the run + queued event in one transaction.
func (r *Repository) CreateRunWithSession(ctx context.Context, run AgentRun, plan createRunSessionPlan) (*AgentRun, bool, error) {
	tenantID, err := tenantIDFromContext(ctx)
	if err != nil {
		return nil, false, err
	}
	run.TenantID = tenantID
	now := r.now().UTC()
	run.CreatedAt, run.UpdatedAt = now, now
	spec := runIdempotencySpec{
		DefinitionID:  run.AgentDefinitionID,
		RequestedBy:   run.RequestedBy,
		Input:         run.Input,
		SessionID:     plan.SessionID,
		ParentRunID:   plan.ParentRunID,
		CreateSession: plan.CreateSession,
	}

	var existing AgentRun
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := tx.Where("tenant_id = ? AND requested_by = ? AND idempotency_key = ?", tenantID, run.RequestedBy, run.IdempotencyKey)
		if findErr := query.First(&existing).Error; findErr == nil {
			return nil
		} else if !errors.Is(findErr, gorm.ErrRecordNotFound) {
			return findErr
		}

		var targetSessionID *uint64
		var priorTurns []sessionTurn
		var resolvedParentID *uint64

		if plan.SessionID != nil {
			targetSessionID = plan.SessionID
		} else if plan.ParentRunID != nil {
			var parent AgentRun
			if findErr := tx.Where("tenant_id = ? AND id = ?", tenantID, *plan.ParentRunID).First(&parent).Error; findErr != nil {
				return normalizeDBError(findErr)
			}
			if !canAttachToOwner(ctx, run.RequestedBy, parent.RequestedBy) {
				return ErrNotFound
			}
			if parent.AgentDefinitionID != run.AgentDefinitionID {
				return fmt.Errorf("%w: parent run belongs to another agent", ErrValidation)
			}
			if parent.Status != RunSucceeded {
				return fmt.Errorf("%w: parent run is not succeeded", ErrConflict)
			}
			pid := parent.ID
			resolvedParentID = &pid
			if parent.SessionID != nil && *parent.SessionID > 0 {
				sid := *parent.SessionID
				targetSessionID = &sid
			} else {
				priorTurns = append(priorTurns, sessionTurn{user: parent.Input, assistant: parent.Output})
			}
		}

		var session *AgentSession
		if targetSessionID != nil {
			var loaded AgentSession
			if findErr := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("tenant_id = ? AND id = ?", tenantID, *targetSessionID).
				First(&loaded).Error; findErr != nil {
				return normalizeDBError(findErr)
			}
			if !canAttachToOwner(ctx, run.RequestedBy, loaded.CreatedBy) {
				return ErrNotFound
			}
			if loaded.AgentDefinitionID != run.AgentDefinitionID {
				return fmt.Errorf("%w: session belongs to another agent", ErrValidation)
			}
			if loaded.Status != SessionActive {
				return fmt.Errorf("%w: session is archived", ErrConflict)
			}
			var activeCount int64
			if countErr := tx.Model(&AgentRun{}).
				Where("tenant_id = ? AND session_id = ? AND status IN ?", tenantID, loaded.ID, []string{RunQueued, RunRunning, RunCancelling, RunWaitingApproval}).
				Count(&activeCount).Error; countErr != nil {
				return countErr
			}
			if activeCount > 0 {
				return fmt.Errorf("%w: session already has an active run", ErrConflict)
			}
			if plan.ParentRunID != nil {
				var parent AgentRun
				if findErr := tx.Where("tenant_id = ? AND id = ? AND session_id = ?", tenantID, *plan.ParentRunID, loaded.ID).First(&parent).Error; findErr != nil {
					if errors.Is(findErr, gorm.ErrRecordNotFound) {
						return fmt.Errorf("%w: parent run not in session", ErrValidation)
					}
					return findErr
				}
				if !canAttachToOwner(ctx, run.RequestedBy, parent.RequestedBy) {
					return ErrNotFound
				}
				if parent.Status != RunSucceeded {
					return fmt.Errorf("%w: parent run is not succeeded", ErrConflict)
				}
				pid := parent.ID
				resolvedParentID = &pid
			}
			var historyRuns []AgentRun
			if histErr := tx.Where("tenant_id = ? AND session_id = ? AND status = ?", tenantID, loaded.ID, RunSucceeded).
				Order("id DESC").Limit(maxSessionHistoryTurns).Find(&historyRuns).Error; histErr != nil {
				return histErr
			}
			if resolvedParentID == nil && len(historyRuns) > 0 {
				pid := historyRuns[0].ID
				resolvedParentID = &pid
			}
			// Load compact tool-result digests for prior session turns so follow-up
			// runs retain key tool observations rather than dropping all tool context.
			toolDigests := make(map[uint64][]string, len(historyRuns))
			if len(historyRuns) > 0 {
				runIDs := make([]uint64, len(historyRuns))
				for i, hr := range historyRuns {
					runIDs[i] = hr.ID
				}
				var priorCalls []AgentToolCall
				if callErr := tx.Select("run_id", "tool_name", "result").
					Where("tenant_id = ? AND run_id IN ? AND status = ?", tenantID, runIDs, StepSucceeded).
					Order("id ASC").Limit(maxSessionHistoryTurns * 4).Find(&priorCalls).Error; callErr == nil {
					for _, pc := range priorCalls {
						if len(toolDigests[pc.RunID]) >= 3 {
							continue
						}
						preview := truncate(strings.TrimSpace(string(pc.Result)), 200)
						toolDigests[pc.RunID] = append(toolDigests[pc.RunID], fmt.Sprintf("%s => %s", pc.ToolName, preview))
					}
				}
			}
			// Reverse to chronological order (oldest -> newest).
			priorTurns = make([]sessionTurn, 0, len(historyRuns))
			for i := len(historyRuns) - 1; i >= 0; i-- {
				assistantText := historyRuns[i].Output
				if digests := toolDigests[historyRuns[i].ID]; len(digests) > 0 {
					digestNote := "[Prior tool results: " + strings.Join(digests, "; ") + "]"
					if assistantText != "" {
						assistantText = digestNote + "\n" + assistantText
					} else {
						assistantText = digestNote
					}
				}
				priorTurns = append(priorTurns, sessionTurn{
					user:      historyRuns[i].Input,
					assistant: assistantText,
				})
			}
			sid := loaded.ID
			run.SessionID = &sid
			run.ParentRunID = resolvedParentID
			session = &loaded
		} else if plan.CreateSession || plan.ParentRunID != nil {
			titleSource := run.Input
			if len(priorTurns) > 0 && strings.TrimSpace(priorTurns[0].user) != "" {
				titleSource = priorTurns[0].user
			}
			createdSession := AgentSession{
				TenantID:          tenantID,
				AgentDefinitionID: run.AgentDefinitionID,
				CreatedBy:         run.RequestedBy,
				Title:             deriveSessionTitle(titleSource),
				Status:            SessionActive,
				TurnCount:         0,
				CreatedAt:         now,
				UpdatedAt:         now,
			}
			if createErr := tx.Create(&createdSession).Error; createErr != nil {
				return createErr
			}
			sid := createdSession.ID
			run.SessionID = &sid
			run.ParentRunID = resolvedParentID
			session = &createdSession
		}

		checkpoint, cpErr := buildInitialCheckpoint(plan.Instructions, priorTurns, run.Input)
		if cpErr != nil {
			return cpErr
		}
		checkpoint.DryRunTools = plan.DryRunTools
		checkpointJSON, cpJSONErr := NewJSONValue(checkpoint)
		if cpJSONErr != nil {
			return cpJSONErr
		}
		run.Checkpoint = checkpointJSON

		if createErr := tx.Create(&run).Error; createErr != nil {
			return createErr
		}
		if session != nil {
			if updateErr := tx.Model(&AgentSession{}).
				Where("tenant_id = ? AND id = ?", tenantID, session.ID).
				Updates(map[string]any{
					"last_run_id": run.ID,
					"turn_count":  gorm.Expr("turn_count + 1"),
					"updated_at":  now,
				}).Error; updateErr != nil {
				return updateErr
			}
		}
		eventData := map[string]any{"attempt": 0}
		if run.SessionID != nil {
			eventData["session_id"] = *run.SessionID
		}
		return appendEvent(tx, tenantID, run.ID, nil, "run.queued", eventData, now)
	})
	if err != nil {
		if isUniqueViolation(err) {
			findErr := r.db.WithContext(ctx).
				Where("tenant_id = ? AND requested_by = ? AND idempotency_key = ?", tenantID, run.RequestedBy, run.IdempotencyKey).
				First(&existing).Error
			if findErr != nil {
				return nil, false, err
			}
		} else {
			return nil, false, err
		}
	}
	if existing.ID != 0 {
		if !sameRunRequestSpec(existing, spec) {
			return nil, false, ErrIdempotencyConflict
		}
		return &existing, true, nil
	}
	return &run, false, nil
}

type sessionTurn struct {
	user      string
	assistant string
}

// buildInitialCheckpoint assembles system instructions + bounded prior session
// turns (keeping the newest turns within byte budget) + the new user message.
func buildInitialCheckpoint(instructions string, priorTurns []sessionTurn, userInput string) (Checkpoint, error) {
	selected := trimSessionTurns(priorTurns, maxSessionHistoryBytes)
	for {
		messages := make([]Message, 0, 2+len(selected)*2)
		messages = append(messages, Message{Role: "system", Content: instructions})
		for _, turn := range selected {
			messages = append(messages, Message{Role: "user", Content: turn.user})
			if turn.assistant != "" {
				messages = append(messages, Message{Role: "assistant", Content: turn.assistant})
			}
		}
		messages = append(messages, Message{Role: "user", Content: userInput})
		cp := Checkpoint{
			Schema:      CheckpointSchema,
			NextOrdinal: 1,
			Messages:    messages,
		}
		encoded, err := json.Marshal(cp)
		if err != nil {
			return Checkpoint{}, err
		}
		if len(encoded) <= maxCheckpointBytes {
			if err := validateCheckpoint(cp); err != nil {
				return Checkpoint{}, fmt.Errorf("%w: %v", ErrValidation, err)
			}
			return cp, nil
		}
		if len(selected) == 0 {
			return Checkpoint{}, fmt.Errorf("%w: initial checkpoint exceeds limit", ErrValidation)
		}
		// Drop the oldest prior turn and retry until within checkpoint cap.
		selected = selected[1:]
	}
}

func trimSessionTurns(turns []sessionTurn, maxBytes int) []sessionTurn {
	if len(turns) == 0 {
		return nil
	}
	// Walk from newest to oldest, keeping as many complete turns as fit in budget.
	used := 0
	keepFrom := len(turns)
	for i := len(turns) - 1; i >= 0; i-- {
		turn := turns[i]
		// Guard individual message byte limits enforced by validateCheckpoint.
		if len(turn.user) > maxModelContentBytes || len(turn.assistant) > maxModelContentBytes {
			continue
		}
		cost := len(turn.user) + len(turn.assistant)
		if used+cost > maxBytes {
			break
		}
		used += cost
		keepFrom = i
	}
	if keepFrom >= len(turns) {
		return nil
	}
	out := make([]sessionTurn, 0, len(turns)-keepFrom)
	for i := keepFrom; i < len(turns); i++ {
		if len(turns[i].user) <= maxModelContentBytes && len(turns[i].assistant) <= maxModelContentBytes {
			out = append(out, turns[i])
		}
	}
	return out
}

func deriveSessionTitle(input string) string {
	trimmed := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(input, "\r\n", " "), "\n", " "))
	if trimmed == "" {
		return "新会话"
	}
	runes := []rune(trimmed)
	if len(runes) <= maxSessionTitleRunes {
		return trimmed
	}
	return string(runes[:maxSessionTitleRunes]) + "…"
}

func toSessionRunItems(runs []AgentRun) []SessionRunItem {
	items := make([]SessionRunItem, 0, len(runs))
	for _, item := range runs {
		items = append(items, SessionRunItem{
			ID:           item.ID,
			Status:       item.Status,
			Input:        item.Input,
			Output:       item.Output,
			ErrorMessage: item.ErrorMessage,
			CreatedAt:    item.CreatedAt,
			FinishedAt:   item.FinishedAt,
		})
	}
	return items
}
