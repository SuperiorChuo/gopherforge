package store

import (
	"context"
	"errors"
	"fmt"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"strings"
	"time"

	"github.com/go-admin-kit/services/ticket/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ---------- Templates ----------

func (s *Store) ListTemplates(tenantID uint64, enabledOnly bool) ([]model.TicketTemplate, error) {
	q := tenantQ(dbscope.Tenant(s.db, tenantID).Model(&model.TicketTemplate{}), tenantID)
	if enabledOnly {
		q = q.Where("enabled = ?", true)
	}
	var list []model.TicketTemplate
	err := q.Order("sort ASC, id ASC").Limit(200).Find(&list).Error
	return list, err
}

type TemplateInput struct {
	Name              string
	Description       string
	DefaultTitle      string
	DefaultBody       string
	DefaultPriority   string
	DefaultCategory   string
	DefaultTags       []string
	DefaultAssigneeID uint64
	Sort              int
	Enabled           *bool
	CreatedBy         uint64
}

func (s *Store) CreateTemplate(tenantID uint64, in TemplateInput) (*model.TicketTemplate, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, errors.New("模板名称不能为空")
	}
	prio, err := NormalizePriority(in.DefaultPriority)
	if err != nil {
		return nil, err
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	sortVal := in.Sort
	if sortVal == 0 {
		sortVal = 100
	}
	tags := model.NormalizeTags(in.DefaultTags)
	row := &model.TicketTemplate{
		TenantID:          tenantID,
		Name:              name,
		Description:       strings.TrimSpace(in.Description),
		DefaultTitle:      strings.TrimSpace(in.DefaultTitle),
		DefaultBody:       strings.TrimSpace(in.DefaultBody),
		DefaultPriority:   prio,
		DefaultCategory:   strings.TrimSpace(in.DefaultCategory),
		DefaultTagsJSON:   model.EncodeTagsJSON(tags),
		DefaultTags:       tags,
		DefaultAssigneeID: in.DefaultAssigneeID,
		Sort:              sortVal,
		Enabled:           enabled,
		CreatedBy:         in.CreatedBy,
	}
	if err := dbscope.Tenant(s.db, tenantID).Create(row).Error; err != nil {
		return nil, err
	}
	if !enabled {
		_ = dbscope.Tenant(s.db, tenantID).Model(row).Update("enabled", false).Error
	}
	return row, nil
}

func (s *Store) UpdateTemplate(tenantID, id uint64, in TemplateInput) (*model.TicketTemplate, error) {
	var row model.TicketTemplate
	if err := tenantQ(dbscope.Tenant(s.db, tenantID), tenantID).Where("id = ?", id).First(&row).Error; err != nil {
		return nil, err
	}
	if name := strings.TrimSpace(in.Name); name != "" {
		row.Name = name
	}
	row.Description = strings.TrimSpace(in.Description)
	row.DefaultTitle = strings.TrimSpace(in.DefaultTitle)
	row.DefaultBody = strings.TrimSpace(in.DefaultBody)
	if in.DefaultPriority != "" {
		p, err := NormalizePriority(in.DefaultPriority)
		if err != nil {
			return nil, err
		}
		row.DefaultPriority = p
	}
	row.DefaultCategory = strings.TrimSpace(in.DefaultCategory)
	tags := model.NormalizeTags(in.DefaultTags)
	row.DefaultTagsJSON = model.EncodeTagsJSON(tags)
	row.DefaultTags = tags
	row.DefaultAssigneeID = in.DefaultAssigneeID
	if in.Sort != 0 {
		row.Sort = in.Sort
	}
	if in.Enabled != nil {
		row.Enabled = *in.Enabled
	}
	if err := dbscope.Tenant(s.db, tenantID).Save(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *Store) DeleteTemplate(tenantID, id uint64) error {
	res := tenantQ(dbscope.Tenant(s.db, tenantID), tenantID).Where("id = ?", id).Delete(&model.TicketTemplate{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// ---------- Macros ----------

func (s *Store) ListMacros(tenantID, userID uint64) ([]model.TicketMacro, error) {
	var list []model.TicketMacro
	err := tenantQ(dbscope.Tenant(s.db, tenantID).Model(&model.TicketMacro{}), tenantID).
		Where("scope = ? OR created_by = ?", "team", userID).
		Order("sort ASC, id ASC").Limit(200).Find(&list).Error
	return list, err
}

type MacroInput struct {
	Name         string
	Description  string
	ReplyContent string
	IsInternal   bool
	SetStatus    string
	SetPriority  string
	SetCategory  string
	AddTags      []string
	AssignUserID uint64
	Scope        string
	Sort         int
	CreatedBy    uint64
}

func (s *Store) CreateMacro(tenantID uint64, in MacroInput) (*model.TicketMacro, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, errors.New("宏名称不能为空")
	}
	setStatus := strings.TrimSpace(in.SetStatus)
	if setStatus != "" {
		var err error
		if setStatus, err = NormalizeStatus(setStatus); err != nil {
			return nil, err
		}
	}
	setPriority := strings.TrimSpace(in.SetPriority)
	if setPriority != "" {
		var err error
		if setPriority, err = NormalizePriority(setPriority); err != nil {
			return nil, err
		}
	}
	scope := strings.TrimSpace(in.Scope)
	if scope != "personal" {
		scope = "team"
	}
	sortVal := in.Sort
	if sortVal == 0 {
		sortVal = 100
	}
	tags := model.NormalizeTags(in.AddTags)
	row := &model.TicketMacro{
		TenantID:     tenantID,
		Name:         name,
		Description:  strings.TrimSpace(in.Description),
		ReplyContent: strings.TrimSpace(in.ReplyContent),
		IsInternal:   in.IsInternal,
		SetStatus:    setStatus,
		SetPriority:  setPriority,
		SetCategory:  strings.TrimSpace(in.SetCategory),
		AddTagsJSON:  model.EncodeTagsJSON(tags),
		AddTags:      tags,
		AssignUserID: in.AssignUserID,
		Scope:        scope,
		Sort:         sortVal,
		CreatedBy:    in.CreatedBy,
	}
	if err := dbscope.Tenant(s.db, tenantID).Create(row).Error; err != nil {
		return nil, err
	}
	return row, nil
}

func (s *Store) UpdateMacro(tenantID, id uint64, in MacroInput) (*model.TicketMacro, error) {
	var row model.TicketMacro
	if err := tenantQ(dbscope.Tenant(s.db, tenantID), tenantID).Where("id = ?", id).First(&row).Error; err != nil {
		return nil, err
	}
	if name := strings.TrimSpace(in.Name); name != "" {
		row.Name = name
	}
	row.Description = strings.TrimSpace(in.Description)
	row.ReplyContent = strings.TrimSpace(in.ReplyContent)
	row.IsInternal = in.IsInternal
	if sVal := strings.TrimSpace(in.SetStatus); sVal != "" {
		st, err := NormalizeStatus(sVal)
		if err != nil {
			return nil, err
		}
		row.SetStatus = st
	} else {
		row.SetStatus = ""
	}
	if pVal := strings.TrimSpace(in.SetPriority); pVal != "" {
		pr, err := NormalizePriority(pVal)
		if err != nil {
			return nil, err
		}
		row.SetPriority = pr
	} else {
		row.SetPriority = ""
	}
	row.SetCategory = strings.TrimSpace(in.SetCategory)
	tags := model.NormalizeTags(in.AddTags)
	row.AddTagsJSON = model.EncodeTagsJSON(tags)
	row.AddTags = tags
	row.AssignUserID = in.AssignUserID
	if in.Scope == "personal" || in.Scope == "team" {
		row.Scope = in.Scope
	}
	if in.Sort != 0 {
		row.Sort = in.Sort
	}
	if err := dbscope.Tenant(s.db, tenantID).Save(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *Store) DeleteMacro(tenantID, id uint64) error {
	res := tenantQ(dbscope.Tenant(s.db, tenantID), tenantID).Where("id = ?", id).Delete(&model.TicketMacro{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// ApplyMacro atomically applies a macro's reply/note, status/priority/category/assignee,
// and tags onto a single ticket and records a timeline audit trail.
func (s *Store) ApplyMacro(ctx context.Context, ticketID, tenantID, byUserID, macroID uint64) (*model.Ticket, error) {
	var macro model.TicketMacro
	if err := tenantQ(dbscope.Tenant(s.db, tenantID), tenantID).Where("id = ?", macroID).First(&macro).Error; err != nil {
		return nil, err
	}
	if macro.Scope == "personal" && macro.CreatedBy != byUserID {
		return nil, errors.New("无权使用他人的个人宏")
	}

	return s.withLockedTicket(ctx, ticketID, tenantID, func(tx *gorm.DB, t *model.Ticket) error {
		now := time.Now()
		actions := []string{}

		if macro.ReplyContent != "" {
			if !macro.IsInternal && t.FirstResponseAt == nil {
				t.FirstResponseAt = &now
			}
			replyEv := &model.TicketEvent{
				TenantID:        tenantID,
				TicketID:        t.ID,
				Kind:            model.EventComment,
				Content:         macro.ReplyContent,
				IsInternal:      macro.IsInternal,
				AttachmentsJSON: "[]",
				ByUserID:        byUserID,
			}
			if err := tx.Create(replyEv).Error; err != nil {
				return err
			}
			actions = append(actions, "自动回复")
		}

		if macro.SetPriority != "" && macro.SetPriority != t.Priority {
			t.Priority = macro.SetPriority
			actions = append(actions, "优先级→"+macro.SetPriority)
		}
		if macro.SetCategory != "" && macro.SetCategory != t.Category {
			t.Category = macro.SetCategory
			actions = append(actions, "分类→"+macro.SetCategory)
		}
		if macro.AssignUserID > 0 && macro.AssignUserID != t.AssigneeUserID {
			t.AssigneeUserID = macro.AssignUserID
			actions = append(actions, fmt.Sprintf("指派 #%d", macro.AssignUserID))
		}
		addTags := model.ParseTagsJSON(macro.AddTagsJSON)
		if len(addTags) > 0 {
			merged := model.NormalizeTags(append(model.ParseTagsJSON(t.TagsJSON), addTags...))
			t.TagsJSON = model.EncodeTagsJSON(merged)
			t.Tags = merged
			actions = append(actions, "追加标签")
		}
		if macro.SetStatus != "" && macro.SetStatus != t.Status && CanTransition(t.Status, macro.SetStatus) {
			t.Status = macro.SetStatus
			switch macro.SetStatus {
			case model.StatusResolved:
				t.ResolvedAt = &now
			case model.StatusClosed:
				t.ClosedAt = &now
			}
			actions = append(actions, "状态→"+macro.SetStatus)
		}

		if err := tx.Save(t).Error; err != nil {
			return err
		}
		summary := fmt.Sprintf("执行快捷宏「%s」", macro.Name)
		if len(actions) > 0 {
			summary += "：" + strings.Join(actions, "、")
		}
		ev := &model.TicketEvent{
			TenantID: tenantID,
			TicketID: t.ID,
			Kind:     model.EventMacro,
			Content:  summary,
			ByUserID: byUserID,
		}
		if err := tx.Create(ev).Error; err != nil {
			return err
		}
		return enqueueTicketNotification(tx, t, ev)
	})
}

// ---------- Batch Operations ----------

type BatchTicketInput struct {
	IDs            []uint64
	Action         string // assign | status | priority | category | add_tags
	AssigneeUserID uint64
	Status         string
	Priority       string
	Category       string
	Tags           []string
	Note           string
}

type BatchTicketResult struct {
	Updated int `json:"updated"`
	Skipped int `json:"skipped"`
}

func (s *Store) BatchUpdateTickets(ctx context.Context, tenantID, byUserID uint64, in BatchTicketInput) (BatchTicketResult, error) {
	if len(in.IDs) == 0 {
		return BatchTicketResult{}, errors.New("请至少选择一条工单")
	}
	if len(in.IDs) > 100 {
		return BatchTicketResult{}, errors.New("单次批量操作最多支持 100 条工单")
	}
	// Deduplicate IDs
	seen := make(map[uint64]struct{}, len(in.IDs))
	ids := make([]uint64, 0, len(in.IDs))
	for _, id := range in.IDs {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
	}

	var res BatchTicketResult
	switch in.Action {
	case "assign":
		for _, id := range ids {
			if _, err := s.Assign(ctx, id, tenantID, byUserID, in.AssigneeUserID); err == nil {
				res.Updated++
			} else {
				res.Skipped++
			}
		}
	case "status":
		if _, err := NormalizeStatus(in.Status); err != nil {
			return res, err
		}
		note := strings.TrimSpace(in.Note)
		if note == "" {
			note = "批量状态变更"
		}
		for _, id := range ids {
			if _, err := s.ChangeStatus(ctx, id, tenantID, byUserID, in.Status, note); err == nil {
				res.Updated++
			} else {
				res.Skipped++
			}
		}
	case "priority":
		p, err := NormalizePriority(in.Priority)
		if err != nil {
			return res, err
		}
		for _, id := range ids {
			if _, err := s.UpdateTicket(ctx, id, tenantID, UpdateTicketInput{Priority: &p, ByUserID: byUserID}); err == nil {
				res.Updated++
			} else {
				res.Skipped++
			}
		}
	case "category":
		cat := strings.TrimSpace(in.Category)
		for _, id := range ids {
			if _, err := s.UpdateTicket(ctx, id, tenantID, UpdateTicketInput{Category: &cat, ByUserID: byUserID}); err == nil {
				res.Updated++
			} else {
				res.Skipped++
			}
		}
	case "add_tags":
		add := model.NormalizeTags(in.Tags)
		if len(add) == 0 {
			return res, errors.New("请提供至少一个标签")
		}
		for _, id := range ids {
			tk, err := s.GetTicket(id, tenantID)
			if err != nil {
				res.Skipped++
				continue
			}
			merged := model.NormalizeTags(append(model.ParseTagsJSON(tk.TagsJSON), add...))
			if _, err := s.UpdateTicket(ctx, id, tenantID, UpdateTicketInput{Tags: &merged, ByUserID: byUserID}); err == nil {
				res.Updated++
			} else {
				res.Skipped++
			}
		}
	default:
		return res, errors.New("不支持的批量操作类型")
	}
	return res, nil
}

// ---------- Sub-tickets & Merge ----------

func (s *Store) ListChildTickets(parentID, tenantID uint64) ([]model.Ticket, error) {
	var list []model.Ticket
	err := tenantQ(dbscope.Tenant(s.db, tenantID).Model(&model.Ticket{}), tenantID).
		Where("parent_ticket_id = ?", parentID).
		Order("id ASC").Limit(100).Find(&list).Error
	return list, err
}

// MergeTickets merges sourceID into targetID: closes source with merged_into_id,
// appends source summary as an internal note on target, and writes merge events on both.
func (s *Store) MergeTickets(ctx context.Context, sourceID, targetID, tenantID, byUserID uint64, note string) (*model.Ticket, *model.Ticket, error) {
	if sourceID == 0 || targetID == 0 || sourceID == targetID {
		return nil, nil, errors.New("源工单与目标工单不能相同")
	}
	var src, dst model.Ticket
	err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Transaction(func(tx *gorm.DB) error {
		// Lock in deterministic ID order to avoid deadlocks.
		firstID, secondID := sourceID, targetID
		if firstID > secondID {
			firstID, secondID = secondID, firstID
		}
		var locked []model.Ticket
		if err := tenantQ(tx, tenantID).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id IN ?", []uint64{firstID, secondID}).Order("id ASC").Limit(2).Find(&locked).Error; err != nil {
			return err
		}
		if len(locked) != 2 {
			return gorm.ErrRecordNotFound
		}
		for i := range locked {
			switch locked[i].ID {
			case sourceID:
				src = locked[i]
			case targetID:
				dst = locked[i]
			}
		}
		if src.MergedIntoID > 0 {
			return errors.New("源工单已被合并，不能重复合并")
		}
		if dst.MergedIntoID > 0 {
			return errors.New("目标工单已被合并，请合并至主工单")
		}
		now := time.Now()
		fromStatus := src.Status
		src.Status = model.StatusClosed
		src.MergedIntoID = dst.ID
		src.ClosedAt = &now
		src.ResolveNote = fmt.Sprintf("已合并至 %s", dst.TicketNo)
		if err := tx.Save(&src).Error; err != nil {
			return err
		}

		// Merge source tags onto target.
		mergedTags := model.NormalizeTags(append(model.ParseTagsJSON(dst.TagsJSON), model.ParseTagsJSON(src.TagsJSON)...))
		dst.TagsJSON = model.EncodeTagsJSON(mergedTags)
		dst.Tags = mergedTags
		if err := tx.Save(&dst).Error; err != nil {
			return err
		}

		noteTrim := strings.TrimSpace(note)
		srcContent := fmt.Sprintf("工单已合并至主工单 %s（%s）", dst.TicketNo, dst.Title)
		if noteTrim != "" {
			srcContent += "：" + noteTrim
		}
		if err := tx.Create(&model.TicketEvent{
			TenantID:   tenantID,
			TicketID:   src.ID,
			Kind:       model.EventMerged,
			Content:    srcContent,
			FromStatus: fromStatus,
			ToStatus:   model.StatusClosed,
			ByUserID:   byUserID,
		}).Error; err != nil {
			return err
		}

		dstContent := fmt.Sprintf("已合并来自 %s（%s）的工单记录", src.TicketNo, src.Title)
		if src.Description != "" {
			desc := []rune(src.Description)
			if len(desc) > 240 {
				desc = append(desc[:240], '…')
			}
			dstContent += "\n原描述：" + string(desc)
		}
		if noteTrim != "" {
			dstContent += "\n合并说明：" + noteTrim
		}
		return tx.Create(&model.TicketEvent{
			TenantID:   tenantID,
			TicketID:   dst.ID,
			Kind:       model.EventMerged,
			Content:    dstContent,
			IsInternal: true,
			ByUserID:   byUserID,
		}).Error
	})
	if err != nil {
		return nil, nil, err
	}
	return &src, &dst, nil
}

// ---------- CSAT Rating & AI Summary ----------

func (s *Store) RateTicket(ctx context.Context, id, tenantID, byUserID uint64, score int, comment string) (*model.Ticket, error) {
	if score < 1 || score > 5 {
		return nil, errors.New("满意度评分须在 1 到 5 之间")
	}
	comment = strings.TrimSpace(comment)
	return s.withLockedTicket(ctx, id, tenantID, func(tx *gorm.DB, t *model.Ticket) error {
		now := time.Now()
		s16 := int16(score)
		t.RatingScore = &s16
		t.RatingComment = comment
		t.RatedAt = &now
		if err := tx.Save(t).Error; err != nil {
			return err
		}
		content := fmt.Sprintf("客户满意度评分：%d/5 星", score)
		if comment != "" {
			content += " · " + comment
		}
		return tx.Create(&model.TicketEvent{
			TenantID: tenantID,
			TicketID: t.ID,
			Kind:     model.EventRated,
			Content:  content,
			ByUserID: byUserID,
		}).Error
	})
}

func (s *Store) SaveAISummary(ctx context.Context, id, tenantID uint64, summary string) error {
	return tenantQ(dbscope.Tenant(s.db.WithContext(ctx), tenantID).Model(&model.Ticket{}), tenantID).
		Where("id = ?", id).
		Update("ai_summary", strings.TrimSpace(summary)).Error
}

// ExportTickets returns up to maxRows tickets matching filter for server-side CSV export.
func (s *Store) ExportTickets(tenantID uint64, f TicketFilter, maxRows int) ([]model.Ticket, error) {
	if maxRows <= 0 || maxRows > 2000 {
		maxRows = 2000
	}
	q := s.applyTicketFilter(tenantQ(dbscope.Tenant(s.db, tenantID).Model(&model.Ticket{}), tenantID), f)
	var list []model.Ticket
	err := q.Order("id DESC").Limit(maxRows).Find(&list).Error
	return list, err
}
