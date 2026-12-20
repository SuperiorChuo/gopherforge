// Package outbox 事务性 Outbox：业务写与事件落库同一事务，worker 异步投递 NATS。
//
// 状态机：pending → sending → sent
//
//	↘ pending（退避重试）→ failed（超过 MaxAttempts）
//
// 用法：
//
//	// 业务事务内
//	outbox.Insert(tx, tenantID, "audit.log.create", payload)
//
//	// 投递进程（如 audit-service）
//	stop := outbox.StartWorker(ctx, db, publisher, outbox.Options{})
//	defer stop()
package outbox

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/dbscope"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	StatusPending = "pending"
	StatusSending = "sending"
	StatusSent    = "sent"
	StatusFailed  = "failed"

	// TableName 逻辑表名；PG 上写 public.outbox_events 避免 search_path 落到业务 schema。
	TableName = "outbox_events"

	DefaultMaxAttempts  = 8
	DefaultPollInterval = 2 * time.Second
	DefaultBatchSize    = 32
	DefaultClaimLease   = 30 * time.Second
)

func tableRef(db *gorm.DB) string {
	if db != nil && isPostgres(db) {
		return "public." + TableName
	}
	return TableName
}

// Event 对应 outbox_events 行。
type Event struct {
	ID        uint64    `gorm:"primaryKey"`
	TenantID  uint64    `gorm:"column:tenant_id;not null;default:1"`
	Subject   string    `gorm:"column:subject;size:200;not null"`
	Payload   []byte    `gorm:"column:payload;type:bytea;not null"`
	Status    string    `gorm:"column:status;size:16;not null;default:pending"`
	Attempts  int       `gorm:"column:attempts;not null;default:0"`
	LastError string    `gorm:"column:last_error;size:500"`
	NextAt    time.Time `gorm:"column:next_at"`
	CreatedAt time.Time `gorm:"column:created_at"`
	UpdatedAt time.Time `gorm:"column:updated_at"`
}

func (Event) TableName() string { return TableName }

// MessageID stays the same when a leased row is published again after a crash.
func (e Event) MessageID() string { return fmt.Sprintf("gak.outbox.%d", e.ID) }

// Publisher 投递抽象（NATS JetStream / 测试 mock）。
type Publisher interface {
	Publish(ctx context.Context, event Event) error
}

// PublisherFunc 函数适配。
type PublisherFunc func(ctx context.Context, event Event) error

func (f PublisherFunc) Publish(ctx context.Context, event Event) error {
	return f(ctx, event)
}

var (
	txMode atomic.Bool // 开启后 audittrail 等走 Outbox 而非直发 NATS
)

// EnableTransactional 打开事务 Outbox 模式（通常由跑 worker 的进程在 NATS 就绪后调用）。
func EnableTransactional() { txMode.Store(true) }

// DisableTransactional 关闭（测试用）。
func DisableTransactional() { txMode.Store(false) }

// TransactionalEnabled 是否走 Outbox 写入。
func TransactionalEnabled() bool { return txMode.Load() }

// Insert 在已有事务内写入一条待投递事件。subject/payload 必填。
func Insert(tx *gorm.DB, tenantID uint64, subject string, payload []byte) error {
	if tx == nil {
		return errors.New("outbox: tx is nil")
	}
	subject = strings.TrimSpace(subject)
	if subject == "" {
		return errors.New("outbox: subject is required")
	}
	if len(payload) == 0 {
		return errors.New("outbox: payload is required")
	}
	if tenantID == 0 {
		tenantID = 1
	}
	now := time.Now()
	ev := Event{
		TenantID:  tenantID,
		Subject:   subject,
		Payload:   payload,
		Status:    StatusPending,
		Attempts:  0,
		NextAt:    now,
		CreatedAt: now,
		UpdatedAt: now,
	}
	// Insert may run from another GORM plugin's after-callback while the caller's
	// Statement still describes the audited business model. Start a fresh
	// statement on the same transaction/ConnPool so Table does not mutate or
	// reuse that callback state (which would make the audit plugin treat the
	// outbox row as an unsupported mutation of the business model).
	return tx.Session(&gorm.Session{NewDB: true}).Table(tableRef(tx)).Create(&ev).Error
}

// EnsureTable AutoMigrate（测试 / 无 goose 场景）；生产以 000109 迁移为准。
func EnsureTable(db *gorm.DB) error {
	if db == nil {
		return errors.New("outbox: db is nil")
	}
	return db.Table(tableRef(db)).AutoMigrate(&Event{})
}

// TableReady 探测 outbox 表是否可写（迁移已执行）。
func TableReady(db *gorm.DB) bool {
	if db == nil {
		return false
	}
	// 零行探测：表不存在则报错
	if err := dbscope.Worker(db).Table(tableRef(db)).Select("id").Limit(0).Find(&[]Event{}).Error; err != nil {
		return false
	}
	return true
}

// Options Worker 配置。
type Options struct {
	MaxAttempts  int
	PollInterval time.Duration
	BatchSize    int
	// Logger 可选；nil 用标准 log。
	Logger func(format string, args ...any)
}

func (o Options) withDefaults() Options {
	if o.MaxAttempts <= 0 {
		o.MaxAttempts = DefaultMaxAttempts
	}
	if o.PollInterval <= 0 {
		o.PollInterval = DefaultPollInterval
	}
	if o.BatchSize <= 0 {
		o.BatchSize = DefaultBatchSize
	}
	if o.Logger == nil {
		o.Logger = log.Printf
	}
	return o
}

// StartWorker 轮询 pending 事件并投递；满批立即排空、空闲指数退避并定期清理已发送行。
func StartWorker(ctx context.Context, db *gorm.DB, pub Publisher, opt Options) (stop func()) {
	opt = opt.withDefaults()
	if db == nil || pub == nil {
		opt.Logger("outbox worker: db or publisher nil, not started")
		return func() {}
	}
	runCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		opt.Logger("outbox worker: started (poll=%s batch=%d max_attempts=%d)",
			opt.PollInterval, opt.BatchSize, opt.MaxAttempts)
		maxIdleInterval := opt.PollInterval * 5
		if maxIdleInterval > 15*time.Second {
			maxIdleInterval = 15 * time.Second
		}
		if maxIdleInterval < opt.PollInterval {
			maxIdleInterval = opt.PollInterval
		}
		currentInterval := opt.PollInterval
		lastPrune := time.Now()
		timer := time.NewTimer(0)
		defer timer.Stop()
		for {
			select {
			case <-runCtx.Done():
				opt.Logger("outbox worker: stopped")
				return
			case <-timer.C:
			}
			claimed, err := processOnceCount(runCtx, db, pub, opt)
			if err != nil && !errors.Is(err, context.Canceled) {
				opt.Logger("outbox worker: process: %v", err)
			}
			if time.Since(lastPrune) >= 10*time.Minute {
				lastPrune = time.Now()
				if pruned, pErr := PruneSent(db, 24*time.Hour); pErr != nil {
					opt.Logger("outbox worker: prune sent: %v", pErr)
				} else if pruned > 0 {
					opt.Logger("outbox worker: pruned %d sent events", pruned)
				}
			}
			if claimed >= opt.BatchSize && runCtx.Err() == nil {
				// Drain immediately without sleeping when backlog exists.
				currentInterval = opt.PollInterval
				timer.Reset(0)
				continue
			}
			if claimed > 0 {
				currentInterval = opt.PollInterval
			} else if currentInterval < maxIdleInterval {
				currentInterval *= 2
				if currentInterval > maxIdleInterval {
					currentInterval = maxIdleInterval
				}
			}
			timer.Reset(currentInterval)
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			wg.Wait()
		})
	}
}

// ProcessOnce 抢占一批 pending 并投递（供测试与 worker 调用）。
func ProcessOnce(ctx context.Context, db *gorm.DB, pub Publisher, opt Options) error {
	_, err := processOnceCount(ctx, db, pub, opt)
	return err
}

func processOnceCount(ctx context.Context, db *gorm.DB, pub Publisher, opt Options) (int, error) {
	opt = opt.withDefaults()
	events, err := Claim(db, opt.BatchSize)
	if err != nil {
		return 0, err
	}
	if len(events) == 0 {
		return 0, nil
	}
	errs := make([]error, len(events))
	if len(events) == 1 {
		errs[0] = pub.Publish(ctx, events[0])
	} else {
		// Bounded parallel publish (up to 16 workers) eliminates N-serial RTT stalls.
		sem := make(chan struct{}, 16)
		var wg sync.WaitGroup
		for i := range events {
			if ctx.Err() != nil {
				errs[i] = ctx.Err()
				continue
			}
			wg.Add(1)
			sem <- struct{}{}
			go func(idx int) {
				defer wg.Done()
				defer func() { <-sem }()
				errs[idx] = pub.Publish(ctx, events[idx])
			}(i)
		}
		wg.Wait()
	}

	sentIDs := make([]uint64, 0, len(events))
	for i := range events {
		if errs[i] == nil {
			sentIDs = append(sentIDs, events[i].ID)
			continue
		}
		if errors.Is(errs[i], context.Canceled) {
			continue
		}
		if markErr := MarkFailure(db, &events[i], errs[i], opt.MaxAttempts); markErr != nil {
			opt.Logger("outbox: mark failure id=%d: %v (publish err: %v)", events[i].ID, markErr, errs[i])
		}
	}
	if len(sentIDs) > 0 {
		if err := MarkSentBatch(db, sentIDs); err != nil {
			opt.Logger("outbox: mark sent batch (%d): %v", len(sentIDs), err)
		}
	}
	return len(events), ctx.Err()
}

// Claim 抢占最多 limit 条到期 pending 行，标为 sending 并 attempts+1。
// PostgreSQL 用 FOR UPDATE SKIP LOCKED；其它方言退化为事务内串行锁。
func Claim(db *gorm.DB, limit int) ([]Event, error) {
	if db == nil {
		return nil, errors.New("outbox: db is nil")
	}
	if limit <= 0 {
		limit = DefaultBatchSize
	}
	if isPostgres(db) {
		return claimPostgres(db, limit)
	}
	return claimGeneric(db, limit)
}

func isPostgres(db *gorm.DB) bool {
	name := strings.ToLower(db.Name())
	return name == "postgres" || name == "postgresql"
}

func claimPostgres(db *gorm.DB, limit int) ([]Event, error) {
	var events []Event
	leaseCutoff := time.Now().Add(-DefaultClaimLease)
	// 单语句 CTE：SKIP LOCKED 多副本安全；同步回收超时卡在 sending 的崩溃遗留行。
	sql := `
WITH cte AS (
  SELECT id FROM public.outbox_events
  WHERE (status = ? AND next_at <= NOW())
     OR (status = ? AND updated_at <= ?)
  ORDER BY id
  FOR UPDATE SKIP LOCKED
  LIMIT ?
)
UPDATE public.outbox_events e
SET status = ?, attempts = e.attempts + 1, updated_at = NOW()
FROM cte
WHERE e.id = cte.id
RETURNING e.id, e.tenant_id, e.subject, e.payload, e.status, e.attempts, e.last_error, e.next_at, e.created_at, e.updated_at`
	if err := dbscope.Worker(db).Raw(sql, StatusPending, StatusSending, leaseCutoff, limit, StatusSending).Scan(&events).Error; err != nil {
		return nil, err
	}
	return events, nil
}

func claimGeneric(db *gorm.DB, limit int) ([]Event, error) {
	var events []Event
	tbl := tableRef(db)
	err := dbscope.Worker(db).Transaction(func(tx *gorm.DB) error {
		now := time.Now()
		leaseCutoff := now.Add(-DefaultClaimLease)
		if err := tx.Table(tbl).
			Where("(status = ? AND next_at <= ?) OR (status = ? AND updated_at <= ?)", StatusPending, now, StatusSending, leaseCutoff).
			Order("id ASC").
			Limit(limit).
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Find(&events).Error; err != nil {
			return err
		}
		if len(events) == 0 {
			return nil
		}
		ids := make([]uint64, len(events))
		for i := range events {
			ids[i] = events[i].ID
		}
		if err := tx.Table(tbl).Where("id IN ?", ids).Updates(map[string]any{
			"status":     StatusSending,
			"attempts":   gorm.Expr("attempts + 1"),
			"updated_at": now,
		}).Error; err != nil {
			return err
		}
		// 回填 attempts
		for i := range events {
			events[i].Status = StatusSending
			events[i].Attempts++
		}
		return nil
	})
	return events, err
}

// MarkSent 标记投递成功。
func MarkSent(db *gorm.DB, id uint64) error {
	return MarkSentBatch(db, []uint64{id})
}

// MarkSentBatch 批量标记投递成功（单次 SQL 替代 N 次逐行 UPDATE）。
func MarkSentBatch(db *gorm.DB, ids []uint64) error {
	if len(ids) == 0 {
		return nil
	}
	return dbscope.Worker(db).Table(tableRef(db)).Where("id IN ?", ids).Updates(map[string]any{
		"status":     StatusSent,
		"last_error": "",
		"updated_at": time.Now(),
	}).Error
}

// PruneSent 清理超过保留期的已投递行，防止 outbox_events 无限膨胀。
func PruneSent(db *gorm.DB, olderThan time.Duration) (int64, error) {
	if db == nil || olderThan <= 0 {
		return 0, nil
	}
	cutoff := time.Now().Add(-olderThan)
	res := dbscope.Worker(db).Table(tableRef(db)).Where("status = ? AND updated_at < ?", StatusSent, cutoff).Delete(&Event{})
	return res.RowsAffected, res.Error
}

// MarkFailure 失败退避；超过 maxAttempts 进 failed。
func MarkFailure(db *gorm.DB, ev *Event, publishErr error, maxAttempts int) error {
	if maxAttempts <= 0 {
		maxAttempts = DefaultMaxAttempts
	}
	errMsg := ""
	if publishErr != nil {
		errMsg = publishErr.Error()
		if len(errMsg) > 500 {
			errMsg = errMsg[:500]
		}
	}
	attempts := ev.Attempts
	if attempts < 1 {
		attempts = 1
	}
	status := StatusPending
	nextAt := time.Now().Add(backoff(attempts))
	if attempts >= maxAttempts {
		status = StatusFailed
		nextAt = time.Now()
	}
	return dbscope.Worker(db).Table(tableRef(db)).Where("id = ?", ev.ID).Updates(map[string]any{
		"status":     status,
		"last_error": errMsg,
		"next_at":    nextAt,
		"updated_at": time.Now(),
	}).Error
}

func backoff(attempts int) time.Duration {
	// 2^min(attempts,8) 秒，上限 5 分钟
	shift := attempts
	if shift > 8 {
		shift = 8
	}
	d := time.Duration(1<<uint(shift)) * time.Second
	if d > 5*time.Minute {
		return 5 * time.Minute
	}
	return d
}

// CountByStatus 运维/测试用。
func CountByStatus(db *gorm.DB, status string) (int64, error) {
	var n int64
	err := dbscope.Worker(db).Table(tableRef(db)).Where("status = ?", status).Count(&n).Error
	return n, err
}

// String 便于日志。
func (e Event) String() string {
	return fmt.Sprintf("outbox#%d subject=%s status=%s attempts=%d", e.ID, e.Subject, e.Status, e.Attempts)
}
