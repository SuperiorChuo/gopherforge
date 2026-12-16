package store

import (
	"context"
	"strings"
	"time"

	"github.com/go-admin-kit/services/notify/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// CreateOutboxJobs 批量落库持久化外发任务。
func (s *Store) CreateOutboxJobs(ctx context.Context, jobs []model.OutboxJob) error {
	if len(jobs) == 0 {
		return nil
	}
	firstTenant := jobs[0].TenantID
	sameTenant := firstTenant > 0
	for i := range jobs {
		if jobs[i].TenantID == 0 {
			return dbscope.ErrTenantRequired
		}
		if jobs[i].TenantID != firstTenant {
			sameTenant = false
		}
	}
	db := s.db.WithContext(ctx)
	if sameTenant {
		db = dbscope.Tenant(db, firstTenant)
	} else {
		db = dbscope.Worker(db)
	}
	return db.CreateInBatches(jobs, 100).Error
}

// ClaimOutboxJobs 抢占到期外发任务（PG 下 SKIP LOCKED 多副本安全；抢到即悲观续租）。
func (s *Store) ClaimOutboxJobs(limit int, lease time.Duration) ([]model.OutboxJob, error) {
	if limit <= 0 {
		limit = 1
	}
	if lease <= 0 {
		lease = time.Minute
	}
	var claimed []model.OutboxJob
	err := s.withWorker(s.db).db.Transaction(func(tx *gorm.DB) error {
		now := time.Now()
		q := tx.Where("status = ? AND next_at <= ?", "pending", now).Order("id").Limit(limit)
		if tx.Name() == "postgres" {
			q = q.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"})
		}
		if err := q.Find(&claimed).Error; err != nil {
			return err
		}
		if len(claimed) == 0 {
			return nil
		}
		ids := make([]uint64, len(claimed))
		expires := now.Add(lease).Truncate(time.Millisecond)
		for i := range claimed {
			ids[i] = claimed[i].ID
			claimed[i].NextAt = expires
		}
		return tx.Model(&model.OutboxJob{}).Where("id IN ?", ids).
			Update("next_at", expires).Error
	})
	return claimed, err
}

// FinishOutboxJob 投递成功后清理已完成的 outbox 任务（投递明细已留档 notify_delivery_logs）。
func (s *Store) FinishOutboxJob(id uint64) error {
	return finishOutboxJobTx(s.withWorker(s.db).db, id)
}

func finishOutboxJobTx(db *gorm.DB, id uint64) error {
	return db.Delete(&model.OutboxJob{}, id).Error
}

// RetryOutboxJob 投递失败时更新重试退避与仅剩失败渠道，达到上限转 dead。
func (s *Store) RetryOutboxJob(id uint64, attempts, maxAttempts int, failedChannels []string, lastErr string) error {
	return retryOutboxJobTx(s.withWorker(s.db).db, id, attempts, maxAttempts, failedChannels, lastErr)
}

func retryOutboxJobTx(db *gorm.DB, id uint64, attempts, maxAttempts int, failedChannels []string, lastErr string) error {
	updates := map[string]any{
		"attempts":   attempts,
		"last_error": deliveryDetail(lastErr, 480),
	}
	if len(failedChannels) > 0 {
		updates["channels"] = strings.Join(failedChannels, ",")
	}
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	if attempts >= maxAttempts {
		updates["status"] = "dead"
		return db.Model(&model.OutboxJob{}).Where("id = ?", id).Updates(updates).Error
	}
	shift := attempts
	if shift < 0 {
		shift = 0
	}
	if shift > 10 {
		shift = 10
	}
	backoff := time.Duration(1<<uint(shift)) * 30 * time.Second
	updates["next_at"] = time.Now().Add(backoff)
	return db.Model(&model.OutboxJob{}).Where("id = ?", id).Updates(updates).Error
}

// RecordOutboxAttempt commits receipts and remaining work together. The lease timestamp
// prevents a worker superseded by a replay or another worker from changing its successor's job.
func (s *Store) RecordOutboxAttempt(row model.OutboxJob, logs []model.DeliveryLog, attempts, maxAttempts int, failed []string, detail string) error {
	return s.withTenant(s.db, row.TenantID).db.Transaction(func(tx *gorm.DB) error {
		var active model.OutboxJob
		if err := tx.Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND status = ? AND next_at = ?", row.ID, "pending", row.NextAt).First(&active).Error; err != nil {
			return err
		}
		if len(logs) > 0 {
			if err := tx.CreateInBatches(&logs, createBatchSize).Error; err != nil {
				return err
			}
		}
		if detail != "" {
			return retryOutboxJobTx(tx, row.ID, attempts, maxAttempts, failed, detail)
		}
		return finishOutboxJobTx(tx, row.ID)
	})
}

// ListOutboxJobs lists pending/dead outbox jobs for ops inspection & DLQ management.
func (s *Store) ListOutboxJobs(tenantID uint64, isPlatformAdmin bool, status string, page, pageSize int) ([]model.OutboxJob, int64, error) {
	var q *gorm.DB
	if isPlatformAdmin {
		q = s.withSystem(s.db).db.Model(&model.OutboxJob{})
	} else {
		q = s.withTenant(s.db, tenantID).db.Model(&model.OutboxJob{}).Where("tenant_id = ?", tenantID)
	}
	if st := strings.TrimSpace(status); st != "" && st != "all" {
		q = q.Where("status = ?", st)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}
	var list []model.OutboxJob
	err := q.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&list).Error
	return list, total, err
}

// ReplayOutboxJob resets a single dead/pending outbox job so workers deliver it immediately.
func (s *Store) ReplayOutboxJob(id, tenantID uint64, isPlatformAdmin bool) error {
	var q *gorm.DB
	if isPlatformAdmin {
		q = s.withSystem(s.db).db.Model(&model.OutboxJob{}).Where("id = ?", id)
	} else {
		q = s.withTenant(s.db, tenantID).db.Model(&model.OutboxJob{}).Where("id = ? AND tenant_id = ?", id, tenantID)
	}
	res := q.Updates(map[string]any{
		"status":     "pending",
		"attempts":   0,
		"next_at":    time.Now(),
		"last_error": "",
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// ReplayAllDeadOutboxJobs resets all dead outbox jobs in scope back to pending.
func (s *Store) ReplayAllDeadOutboxJobs(tenantID uint64, isPlatformAdmin bool) (int64, error) {
	var q *gorm.DB
	if isPlatformAdmin {
		q = s.withSystem(s.db).db.Model(&model.OutboxJob{}).Where("status = ?", "dead")
	} else {
		q = s.withTenant(s.db, tenantID).db.Model(&model.OutboxJob{}).Where("status = ? AND tenant_id = ?", "dead", tenantID)
	}
	res := q.Updates(map[string]any{
		"status":     "pending",
		"attempts":   0,
		"next_at":    time.Now(),
		"last_error": "",
	})
	return res.RowsAffected, res.Error
}

// DeleteOutboxJob removes a dead/obsolete outbox job.
func (s *Store) DeleteOutboxJob(id, tenantID uint64, isPlatformAdmin bool) error {
	var q *gorm.DB
	if isPlatformAdmin {
		q = s.withSystem(s.db).db.Where("id = ?", id)
	} else {
		q = s.withTenant(s.db, tenantID).db.Where("id = ? AND tenant_id = ?", id, tenantID)
	}
	res := q.Delete(&model.OutboxJob{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}
