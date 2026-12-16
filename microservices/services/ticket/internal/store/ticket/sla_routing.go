package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/fullread"
	"github.com/go-admin-kit/services/ticket/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	businessStartHour = 9
	businessEndHour   = 18
)

// AddBusinessMinutes advances start by mins minutes. When businessHoursOnly is
// true, time only counts during Monday-Friday 09:00-18:00 in start's location.
func AddBusinessMinutes(start time.Time, mins int, businessHoursOnly bool) time.Time {
	if mins <= 0 {
		return start
	}
	if !businessHoursOnly {
		return start.Add(time.Duration(mins) * time.Minute)
	}
	cur := alignToBusinessWindow(start)
	remaining := time.Duration(mins) * time.Minute
	for remaining > 0 {
		dayEnd := time.Date(cur.Year(), cur.Month(), cur.Day(), businessEndHour, 0, 0, 0, cur.Location())
		avail := dayEnd.Sub(cur)
		if avail >= remaining {
			return cur.Add(remaining)
		}
		remaining -= avail
		cur = nextBusinessDayStart(cur)
	}
	return cur
}

func alignToBusinessWindow(t time.Time) time.Time {
	if t.Weekday() == time.Saturday || t.Weekday() == time.Sunday {
		return nextBusinessDayStart(t)
	}
	dayStart := time.Date(t.Year(), t.Month(), t.Day(), businessStartHour, 0, 0, 0, t.Location())
	dayEnd := time.Date(t.Year(), t.Month(), t.Day(), businessEndHour, 0, 0, 0, t.Location())
	if t.Before(dayStart) {
		return dayStart
	}
	if !t.Before(dayEnd) {
		return nextBusinessDayStart(t)
	}
	return t
}

func nextBusinessDayStart(t time.Time) time.Time {
	next := time.Date(t.Year(), t.Month(), t.Day(), businessStartHour, 0, 0, 0, t.Location()).AddDate(0, 0, 1)
	for next.Weekday() == time.Saturday || next.Weekday() == time.Sunday {
		next = next.AddDate(0, 0, 1)
	}
	return next
}

func defaultFRTMinutes(priority string) int {
	switch priority {
	case model.PriorityUrgent:
		return 15
	case model.PriorityHigh:
		return 60
	case model.PriorityLow:
		return 480
	default:
		return 240
	}
}

// EffectiveSLAPolicy returns the tenant's configured policy for priority, or a
// synthesized default policy derived from env SLA hours when none is saved.
func (s *Store) EffectiveSLAPolicy(tenantID uint64, priority string) model.TicketSLAPolicy {
	p, err := NormalizePriority(priority)
	if err != nil {
		p = model.PriorityNormal
	}
	var row model.TicketSLAPolicy
	if err := tenantQ(dbscope.Tenant(s.db, tenantID), tenantID).Where("priority = ?", p).First(&row).Error; err == nil {
		return row
	}
	return model.TicketSLAPolicy{
		TenantID:          tenantID,
		Priority:          p,
		FRTMinutes:        defaultFRTMinutes(p),
		ResolutionMinutes: DefaultSLAHours(p) * 60,
		BusinessHoursOnly: false,
		Enabled:           DefaultSLAHours(p) > 0,
	}
}

// ListSLAPolicies returns policies for all four priorities (DB overrides merged over defaults).
func (s *Store) ListSLAPolicies(tenantID uint64) ([]model.TicketSLAPolicy, error) {
	var rows []model.TicketSLAPolicy
	if err := tenantQ(dbscope.Tenant(s.db, tenantID), tenantID).Limit(20).Find(&rows).Error; err != nil {
		return nil, err
	}
	byPriority := make(map[string]model.TicketSLAPolicy, len(rows))
	for _, r := range rows {
		byPriority[r.Priority] = r
	}
	order := []string{model.PriorityUrgent, model.PriorityHigh, model.PriorityNormal, model.PriorityLow}
	out := make([]model.TicketSLAPolicy, 0, len(order))
	for _, p := range order {
		if r, ok := byPriority[p]; ok {
			out = append(out, r)
		} else {
			out = append(out, model.TicketSLAPolicy{
				TenantID:          tenantID,
				Priority:          p,
				FRTMinutes:        defaultFRTMinutes(p),
				ResolutionMinutes: DefaultSLAHours(p) * 60,
				BusinessHoursOnly: false,
				Enabled:           DefaultSLAHours(p) > 0,
			})
		}
	}
	return out, nil
}

// UpsertSLAPolicy creates or updates one tenant priority SLA policy.
func (s *Store) UpsertSLAPolicy(tenantID uint64, in model.TicketSLAPolicy) (*model.TicketSLAPolicy, error) {
	p, err := NormalizePriority(in.Priority)
	if err != nil {
		return nil, err
	}
	if in.FRTMinutes < 0 || in.ResolutionMinutes < 0 {
		return nil, errors.New("SLA 分钟数不能为负")
	}
	now := time.Now()
	var existing model.TicketSLAPolicy
	findErr := tenantQ(dbscope.Tenant(s.db, tenantID), tenantID).Where("priority = ?", p).First(&existing).Error
	if errors.Is(findErr, gorm.ErrRecordNotFound) {
		row := &model.TicketSLAPolicy{
			TenantID:          tenantID,
			Priority:          p,
			FRTMinutes:        in.FRTMinutes,
			ResolutionMinutes: in.ResolutionMinutes,
			BusinessHoursOnly: in.BusinessHoursOnly,
			EscalateToUserID:  in.EscalateToUserID,
			Enabled:           in.Enabled,
			UpdatedAt:         now,
		}
		if err := dbscope.Tenant(s.db, tenantID).Create(row).Error; err != nil {
			return nil, err
		}
		return row, nil
	}
	if findErr != nil {
		return nil, findErr
	}
	existing.FRTMinutes = in.FRTMinutes
	existing.ResolutionMinutes = in.ResolutionMinutes
	existing.BusinessHoursOnly = in.BusinessHoursOnly
	existing.EscalateToUserID = in.EscalateToUserID
	existing.Enabled = in.Enabled
	existing.UpdatedAt = now
	if err := dbscope.Tenant(s.db, tenantID).Save(&existing).Error; err != nil {
		return nil, err
	}
	return &existing, nil
}

// ---- Auto-Routing Rules ----

func (s *Store) ListRoutingRules(tenantID uint64) ([]model.TicketRoutingRule, error) {
	var rows []model.TicketRoutingRule
	err := tenantQ(dbscope.Tenant(s.db, tenantID), tenantID).Order("sort ASC, id ASC").Limit(200).Find(&rows).Error
	return rows, err
}

func (s *Store) CreateRoutingRule(tenantID uint64, in model.TicketRoutingRule) (*model.TicketRoutingRule, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, errors.New("规则名称不能为空")
	}
	if in.AssignUserID == 0 {
		return nil, errors.New("必须指定自动分配负责人")
	}
	if in.PriorityFilter != "" {
		if _, err := NormalizePriority(in.PriorityFilter); err != nil {
			return nil, err
		}
	}
	if in.SourceFilter != "" {
		if _, err := NormalizeSource(in.SourceFilter); err != nil {
			return nil, err
		}
	}
	sortVal := in.Sort
	if sortVal <= 0 {
		sortVal = 100
	}
	row := &model.TicketRoutingRule{
		TenantID:        tenantID,
		Name:            name,
		PriorityFilter:  strings.TrimSpace(in.PriorityFilter),
		CategoryFilter:  strings.TrimSpace(in.CategoryFilter),
		SourceFilter:    strings.TrimSpace(in.SourceFilter),
		KeywordContains: strings.TrimSpace(in.KeywordContains),
		AssignUserID:    in.AssignUserID,
		Sort:            sortVal,
		Enabled:         in.Enabled,
	}
	if err := dbscope.Tenant(s.db, tenantID).Create(row).Error; err != nil {
		return nil, err
	}
	return row, nil
}

func (s *Store) UpdateRoutingRule(tenantID, id uint64, in model.TicketRoutingRule) (*model.TicketRoutingRule, error) {
	var existing model.TicketRoutingRule
	if err := tenantQ(dbscope.Tenant(s.db, tenantID), tenantID).Where("id = ?", id).First(&existing).Error; err != nil {
		return nil, err
	}
	if name := strings.TrimSpace(in.Name); name != "" {
		existing.Name = name
	}
	if in.AssignUserID > 0 {
		existing.AssignUserID = in.AssignUserID
	}
	if in.PriorityFilter != "" {
		if _, err := NormalizePriority(in.PriorityFilter); err != nil {
			return nil, err
		}
	}
	if in.SourceFilter != "" {
		if _, err := NormalizeSource(in.SourceFilter); err != nil {
			return nil, err
		}
	}
	existing.PriorityFilter = strings.TrimSpace(in.PriorityFilter)
	existing.CategoryFilter = strings.TrimSpace(in.CategoryFilter)
	existing.SourceFilter = strings.TrimSpace(in.SourceFilter)
	existing.KeywordContains = strings.TrimSpace(in.KeywordContains)
	if in.Sort > 0 {
		existing.Sort = in.Sort
	}
	existing.Enabled = in.Enabled
	existing.UpdatedAt = time.Now()
	if err := dbscope.Tenant(s.db, tenantID).Save(&existing).Error; err != nil {
		return nil, err
	}
	return &existing, nil
}

func (s *Store) DeleteRoutingRule(tenantID, id uint64) error {
	res := tenantQ(dbscope.Tenant(s.db, tenantID), tenantID).Where("id = ?", id).Delete(&model.TicketRoutingRule{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func matchRoutingRuleTx(tx *gorm.DB, tenantID uint64, t *model.Ticket) *model.TicketRoutingRule {
	var rules []model.TicketRoutingRule
	if err := tenantQ(tx, tenantID).Where("enabled = ?", true).Order("sort ASC, id ASC").Limit(200).Find(&rules).Error; err != nil {
		return nil
	}
	haystack := strings.ToLower(t.Title + " " + t.Description)
	for i := range rules {
		r := &rules[i]
		if r.AssignUserID == 0 {
			continue
		}
		if r.PriorityFilter != "" && r.PriorityFilter != t.Priority {
			continue
		}
		if r.CategoryFilter != "" && !strings.EqualFold(r.CategoryFilter, t.Category) {
			continue
		}
		if r.SourceFilter != "" && r.SourceFilter != t.Source {
			continue
		}
		if r.KeywordContains != "" && !strings.Contains(haystack, strings.ToLower(r.KeywordContains)) {
			continue
		}
		return r
	}
	return nil
}

type slaPolicyKey struct {
	tenantID uint64
	priority string
}

// EscalateOverdueTickets inspects open/in_progress tickets past due_at that
// have not yet been escalated, and escalates them to the EscalateToUserID
// configured on their tenant SLA policy.
func (s *Store) EscalateOverdueTickets(ctx context.Context, limit int) (int, error) {
	if limit <= 0 {
		limit = 50
	}
	// Prefetch all enabled escalation policies once per cron tick to avoid N+1
	// per-ticket lookups inside the escalation loop.
	policies, err := fullread.All[model.TicketSLAPolicy](
		dbscope.Worker(s.db.WithContext(ctx)).
			Model(&model.TicketSLAPolicy{}).
			Where("enabled = ? AND escalate_to_user_id > 0", true),
	)
	if err != nil {
		return 0, err
	}
	if len(policies) == 0 {
		return 0, nil
	}
	policyByKey := make(map[slaPolicyKey]model.TicketSLAPolicy, len(policies))
	for _, p := range policies {
		policyByKey[slaPolicyKey{tenantID: p.TenantID, priority: p.Priority}] = p
	}

	now := time.Now()
	// Filter by the tenant's escalation policy before applying the global batch limit.
	var overdue []model.Ticket
	const eligible = "ticket_tickets.due_at < ? AND ticket_tickets.escalated_at IS NULL AND ticket_tickets.status IN ?"
	active := []string{model.StatusOpen, model.StatusInProgress}
	policyJoin := "JOIN ticket_sla_policies p ON p.tenant_id = ticket_tickets.tenant_id AND p.priority = ticket_tickets.priority"
	if err := dbscope.Worker(s.db.WithContext(ctx)).Model(&model.Ticket{}).Select("ticket_tickets.id, ticket_tickets.tenant_id").
		Joins(policyJoin).Where(eligible, now, active).
		Where("p.enabled = ? AND p.escalate_to_user_id > 0", true).
		Order("ticket_tickets.due_at ASC, ticket_tickets.id ASC").Limit(limit).Find(&overdue).Error; err != nil {
		return 0, err
	}
	escalated := 0
	var failures []error
	for _, candidate := range overdue {
		err := dbscope.Worker(s.db.WithContext(ctx)).Transaction(func(tx *gorm.DB) error {
			// A different worker may have finished, postponed, or reassigned the ticket since selection.
			var t model.Ticket
			if err := tenantQ(tx, candidate.TenantID).Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("id = ?", candidate.ID).Where(eligible, now, active).First(&t).Error; err != nil {
				return err
			}
			pol, ok := policyByKey[slaPolicyKey{tenantID: t.TenantID, priority: t.Priority}]
			if !ok || !pol.Enabled || pol.EscalateToUserID == 0 {
				return gorm.ErrRecordNotFound
			}
			ts := time.Now()
			t.EscalatedAt = &ts
			t.EscalatedToUserID = pol.EscalateToUserID
			t.AssigneeUserID = pol.EscalateToUserID
			if t.Status == model.StatusOpen {
				t.Status = model.StatusInProgress
			}
			if err := tx.Save(&t).Error; err != nil {
				return err
			}
			ev := model.TicketEvent{
				TenantID: t.TenantID,
				TicketID: t.ID,
				Kind:     model.EventEscalated,
				Content:  fmt.Sprintf("SLA 超时自动升级至用户 #%d", pol.EscalateToUserID),
				ByUserID: 0,
			}
			if err := tx.Create(&ev).Error; err != nil {
				return err
			}
			return enqueueTicketNotification(tx, &t, &ev)
		})
		if err == nil {
			escalated++
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			failures = append(failures, fmt.Errorf("escalate ticket %d: %w", candidate.ID, err))
		}
	}
	return escalated, errors.Join(failures...)
}
