package ai

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/go-admin-kit/services/ai/internal/agentcore"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Each row snapshots a trigger occurrence, including the original input and actor.
// RunID remains zero until the trigger's execution counters have committed.
type scheduledOccurrence struct {
	ID            uint64 `gorm:"primaryKey"`
	TenantID      uint
	TriggerID     uint64    `gorm:"uniqueIndex:idx_ai_occurrence_slot"`
	ScheduledAt   time.Time `gorm:"uniqueIndex:idx_ai_occurrence_slot"`
	AgentID       uint64
	ActorID       uint64
	Input         string
	RunID         uint64 `gorm:"not null;default:0"`
	Attempts      int
	NextAttemptAt time.Time
	LastError     string
}

func (scheduledOccurrence) TableName() string { return "ai_agent_schedule_occurrences" }

func (s *AgentStudioService) FireDueScheduledTriggers(ctx context.Context, limit int) int {
	if s.agents == nil {
		return 0
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	if err := s.enqueueScheduledOccurrences(ctx, now, limit); err != nil {
		log.Printf("agent schedule: enqueue due triggers: %v", err)
	}
	var queue []scheduledOccurrence
	if err := dbscope.Worker(s.db.WithContext(ctx)).Select("id").Where("run_id = 0 AND next_attempt_at <= ?", now).
		Order("next_attempt_at, id").Limit(limit).Find(&queue).Error; err != nil {
		log.Printf("agent schedule: list due occurrences: %v", err)
		return 0
	}
	done := 0
	for _, item := range queue {
		if ctx.Err() != nil {
			break
		}
		created, err := s.deliverScheduledOccurrence(ctx, item.ID, now)
		if err != nil {
			log.Printf("agent schedule: occurrence %d: %v", item.ID, err)
		}
		if created {
			done++
		}
	}
	return done
}

// The previous scheduled time is the cursor. A missed tick remains due after an outage.
func (s *AgentStudioService) enqueueScheduledOccurrences(ctx context.Context, now time.Time, limit int) error {
	return dbscope.Worker(s.db.WithContext(ctx)).Transaction(func(tx *gorm.DB) error {
		var due []localmodel.AIAgentTrigger
		q := tx.Where("trigger_type IN ? AND enabled = ? AND (interval_minutes > 0 OR cron_expr <> '') AND next_run_at <= ?",
			[]string{localmodel.AgentTriggerSchedule, localmodel.AgentTriggerCron}, true, now).
			Order("next_run_at, id").Limit(limit)
		if tx.Name() == "postgres" {
			q = q.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"})
		}
		if err := q.Find(&due).Error; err != nil {
			return err
		}
		for _, row := range due {
			when := row.NextRunAt.UTC()
			if row.CreatedBy == 0 {
				log.Printf("agent schedule: skipping trigger %d with missing owner (created_by=0)", row.ID)
				continue
			}
			job := scheduledOccurrence{TenantID: row.TenantID, TriggerID: row.ID, ScheduledAt: when, ActorID: row.CreatedBy, AgentID: row.AgentID,
				Input: renderTriggerInput(row.InputTemplate, ""), NextAttemptAt: now}
			if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "trigger_id"}, {Name: "scheduled_at"}}, DoNothing: true}).Create(&job).Error; err != nil {
				return err
			}
			next, calcErr := computeNextScheduleTime(row.CronExpr, row.IntervalMinutes, when)
			if calcErr != nil || next == nil {
				fallback := when.Add(time.Duration(max(row.IntervalMinutes, 60)) * time.Minute)
				next = &fallback
			}
			if err := tx.Model(&row).Where("next_run_at = ?", when).Update("next_run_at", *next).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *AgentStudioService) deliverScheduledOccurrence(ctx context.Context, id uint64, now time.Time) (bool, error) {
	var job scheduledOccurrence
	leaseUntil := now.Add(2 * time.Minute)
	err := dbscope.Worker(s.db.WithContext(ctx)).Transaction(func(tx *gorm.DB) error {
		q := tx.Where("id = ? AND run_id = 0 AND next_attempt_at <= ?", id, now)
		if tx.Name() == "postgres" {
			q = q.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"})
		}
		if err := q.First(&job).Error; err != nil {
			return err
		}
		return tx.Model(&job).Updates(map[string]any{"attempts": gorm.Expr("attempts + 1"), "next_attempt_at": leaseUntil}).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// Retrying after CreateRun committed (including after lease expiry) must use
	// exactly the same key, input and actor. The kernel already persists its idempotency decision.
	key := fmt.Sprintf("schedule-%d-%d", job.TriggerID, job.ScheduledAt.UnixNano())
	jobDB := dbscope.Tenant(s.db.WithContext(ctx), uint64(job.TenantID))
	var pinnedVersionID *uint64
	var triggerRow localmodel.AIAgentTrigger
	if loadErr := jobDB.Select("pinned_version_id").Where("id = ? AND tenant_id = ?", job.TriggerID, job.TenantID).First(&triggerRow).Error; loadErr == nil {
		pinnedVersionID = triggerRow.PinnedVersionID
	}
	res, err := s.agents.CreateRun(tenant.WithContext(ctx, job.TenantID), job.AgentID, job.ActorID, agentcore.CreateRunInput{
		Input:          job.Input,
		VersionID:      pinnedVersionID,
		IdempotencyKey: key,
	})
	fence := func(tx *gorm.DB) *gorm.DB {
		return tx.Model(&scheduledOccurrence{}).Where("id = ? AND run_id = 0 AND attempts = ?", id, job.Attempts+1)
	}
	if err != nil {
		delay := time.Minute * time.Duration(1<<min(job.Attempts, 6))
		saveErr := fence(jobDB).Updates(map[string]any{"last_error": err.Error(), "next_attempt_at": now.Add(delay)}).Error
		return false, errors.Join(err, saveErr)
	}
	finished := false
	err = jobDB.Transaction(func(tx *gorm.DB) error {
		update := fence(tx).Updates(map[string]any{"run_id": res.Run.ID, "last_error": ""})
		if update.Error != nil || update.RowsAffected == 0 {
			return update.Error
		}
		finished = true
		return tx.Model(&localmodel.AIAgentTrigger{}).Where("id = ? AND tenant_id = ?", job.TriggerID, job.TenantID).Updates(map[string]any{
			"trigger_count": gorm.Expr("trigger_count + 1"), "last_triggered_at": time.Now().UTC(), "last_run_id": res.Run.ID,
		}).Error
	})
	return finished && err == nil, err
}
