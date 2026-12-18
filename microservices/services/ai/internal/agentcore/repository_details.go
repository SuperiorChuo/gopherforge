package agentcore

import "context"

const detailsEventPageSize = 200

// 默认详情兼容已有调用；事件改为首批，并明确告诉调用方是否还有后续。
func (r *Repository) GetRunDetails(ctx context.Context, id uint64) (*RunDetails, error) {
	return r.GetRunDetailsAfter(ctx, id, 0)
}

func (r *Repository) GetRunDetailsAfter(ctx context.Context, id, afterID uint64) (*RunDetails, error) {
	if afterID > maxDatabaseID {
		return nil, ErrValidation
	}
	run, err := r.GetRun(ctx, id)
	if err != nil {
		return nil, err
	}
	tenantID := run.TenantID
	details := &RunDetails{Run: *run, EventsNextCursor: afterID}
	if err := r.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, run.AgentDefinitionID).First(&details.Definition).Error; err != nil {
		return nil, normalizeDBError(err)
	}
	if err := r.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, run.AgentVersionID).First(&details.Version).Error; err != nil {
		return nil, normalizeDBError(err)
	}
	// 步骤/工具各受发布上限 maxRecordedSteps 约束；异常额外记录必须报错，不能静默截掉损坏账本。
	if err := r.db.WithContext(ctx).Where("tenant_id = ? AND run_id = ?", tenantID, id).Order("ordinal ASC").Limit(maxRecordedSteps + 1).Find(&details.Steps).Error; err != nil {
		return nil, err
	}
	if err := r.db.WithContext(ctx).Where("tenant_id = ? AND run_id = ?", tenantID, id).Order("id ASC").Limit(maxRecordedSteps + 1).Find(&details.ToolCalls).Error; err != nil {
		return nil, err
	}
	if len(details.Steps) > maxRecordedSteps || len(details.ToolCalls) > maxRecordedSteps {
		return nil, ErrConflict
	}
	if err := r.db.WithContext(ctx).Where("tenant_id = ? AND run_id = ?", tenantID, id).Order("id ASC").Limit(maxRecordedSteps + 1).Find(&details.Approvals).Error; err != nil {
		return nil, err
	}
	for _, st := range details.Steps {
		details.TotalInputTokens += st.InputTokens
		details.TotalOutputTokens += st.OutputTokens
	}
	if cp, cpErr := run.DecodeCheckpoint(); cpErr == nil && cp.CostUsed > 0 {
		details.TotalCost = cp.CostUsed
	}
	var childRuns []AgentRun
	if childErr := r.db.WithContext(ctx).
		Where("tenant_id = ? AND parent_run_id = ?", tenantID, id).
		Order("id ASC").Limit(50).Find(&childRuns).Error; childErr == nil && len(childRuns) > 0 {
		details.ChildRuns = make([]ChildRunSummary, 0, len(childRuns))
		for _, cr := range childRuns {
			details.ChildRuns = append(details.ChildRuns, ChildRunSummary{
				ID:                cr.ID,
				AgentDefinitionID: cr.AgentDefinitionID,
				Status:            cr.Status,
				Input:             cr.Input,
				Output:            cr.Output,
				ErrorMessage:      cr.ErrorMessage,
				CreatedAt:         cr.CreatedAt,
				FinishedAt:        cr.FinishedAt,
			})
		}
	}
	// 恢复可重复生成事件，不能从max_steps推出数量上限。多取一条判断has_more，
	// 游标停在实际返回的末条，下一批不会跳过用于探测的那一条。
	events, _, err := r.ListEventsAfter(ctx, id, afterID, detailsEventPageSize+1)
	if err != nil {
		return nil, err
	}
	details.EventsHasMore = len(events) > detailsEventPageSize
	if details.EventsHasMore {
		events = events[:detailsEventPageSize]
	}
	details.Events = events
	if len(events) > 0 {
		details.EventsNextCursor = events[len(events)-1].ID
	}
	if run.SessionID != nil && *run.SessionID > 0 {
		var session AgentSession
		if err := r.db.WithContext(ctx).
			Where("tenant_id = ? AND id = ?", tenantID, *run.SessionID).
			First(&session).Error; err == nil {
			details.Session = &session
			var sessionRuns []AgentRun
			if listErr := r.db.WithContext(ctx).
				Where("tenant_id = ? AND session_id = ?", tenantID, *run.SessionID).
				Order("id ASC").Limit(maxSessionListedRuns).Find(&sessionRuns).Error; listErr == nil {
				details.SessionRuns = toSessionRunItems(sessionRuns)
			}
		}
	}
	return details, nil
}
