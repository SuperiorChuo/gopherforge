package store

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/go-admin-kit/services/notify/internal/channel"
	"github.com/go-admin-kit/services/notify/internal/model"
	"gorm.io/gorm"
)

// createBatchSize 单条 INSERT 携带的行数上限（PG 参数上限 65535，Message 12 列，
// 200 行远在安全区内）。
const createBatchSize = 200

// BatchSendInput 批量提交同一事件的多个收件人。
type BatchSendInput struct {
	TenantID         uint64
	UserIDs          []uint64
	TemplateCode     string
	Type             string
	RefType          string
	RefID            string
	Vars             map[string]string
	Title            string
	Content          string
	Link             string
	Channels         []string
	ExternalAttempts int // Positive when durable external delivery is requested.
}

// BatchRecipient 是一个已受理的收件人：站内信已落库（MessageID>0 时），
// 外部渠道投递所需的联系方式随查询一并取回，无需二次 SELECT。
type BatchRecipient struct {
	UserID    uint64
	MessageID uint64
	Contact   channel.Contact
}

// BatchSendResult 计数语义与逐条 Send 完全一致：
// Created=受理人数（站内信落库，或纯外部渠道的受理），Skipped=24h 内重复被抑制，
// Rejected=收件人不属于该租户（跨租户投递被拒，不落库）。
type BatchSendResult struct {
	Rendered        Rendered
	Created         int
	Queued          int // Number of recipients with newly persisted external jobs.
	Skipped         int
	Rejected        int
	RejectedUserIDs []uint64
	Recipients      []BatchRecipient
}

// SendBatch 共用一个事务写入站内信、外发任务和用户偏好导致的跳过记录。
//
// 与单条 Send 的语义对齐：
//   - 模板只解析一次（含 fallback 到 tenant 1 平台模板），不再 per-user 重复 SELECT；
//   - 收件人租户归属通过 identity owner API 批量校验，失败拒绝整批；
//   - 按 ref 聚合 24 小时内已有的站内信、外发任务及渠道回执；
//   - 同一批里重复出现的同一 user 只受理一次，多出的计入 Skipped。
func (s *Store) SendBatch(ctx context.Context, in BatchSendInput) (*BatchSendResult, error) {
	s = s.withTenant(s.db.WithContext(ctx), in.TenantID)
	if s.db.Error != nil {
		return nil, s.db.Error
	}
	ids := make([]uint64, 0, len(in.UserIDs))
	seen := make(map[uint64]bool, len(in.UserIDs))
	dupes := 0
	for _, id := range in.UserIDs {
		if id == 0 {
			continue
		}
		if seen[id] {
			dupes++
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, errors.New("user_id required")
	}

	// 模板解析一次（循环外）：渲染结果与渠道对整批收件人相同。
	r, err := s.resolveTemplate(ctx, SendInput{
		TenantID:     in.TenantID,
		TemplateCode: in.TemplateCode,
		Type:         in.Type,
		Vars:         in.Vars,
		Title:        in.Title,
		Content:      in.Content,
		Link:         in.Link,
		Channels:     in.Channels,
	})
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(r.Title) == "" {
		return nil, errors.New("title required")
	}

	out := &BatchSendResult{Rendered: r, Skipped: dupes}

	allowed, contacts, err := s.filterTenantUsers(ctx, in.TenantID, ids)
	if err != nil {
		return nil, err
	}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		// Serialize requests for the same event, including external-only sends and older
		// messages without delivery records. The transaction releases the lock on rollback.
		if in.RefType != "" && in.RefID != "" && tx.Name() == "postgres" {
			key := fmt.Sprintf("notify:%d:%d:%s:%s", in.TenantID, len(in.RefType), in.RefType, in.RefID)
			if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", key).Error; err != nil {
				return err
			}
		}
		for start := 0; start < len(ids); start += createBatchSize {
			end := min(start+createBatchSize, len(ids))
			if err := persistBatch(tx, in, ids[start:end], allowed, contacts, out); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%w: commit notification batch: %w", ErrStoreUnavailable, errors.Join(err, ctx.Err()))
	}
	return out, nil
}

// filterTenantUsers checks membership through the identity service before taking database locks.
func (s *Store) filterTenantUsers(ctx context.Context, tenantID uint64, ids []uint64) (map[uint64]bool, map[uint64]channel.Contact, error) {
	return s.userContacts(ctx, tenantID, ids)
}

// SaveDeliveryLogsBatch 一条 INSERT 写多行投递日志（原实现逐条 Create）。
func (s *Store) SaveDeliveryLogsBatch(logs []model.DeliveryLog) {
	if len(logs) == 0 {
		return
	}
	if err := s.db.CreateInBatches(&logs, createBatchSize).Error; err != nil {
		log.Printf("notify: save delivery logs failed (n=%d): %v", len(logs), err)
	}
}

// BuildDeliveryLogs 把一次外发结果转成日志行（供批量写入）。
func BuildDeliveryLogs(tenantID, userID, messageID uint64, code, refType, refID string, results []channel.Result) []model.DeliveryLog {
	if len(results) == 0 {
		return nil
	}
	logs := make([]model.DeliveryLog, 0, len(results))
	for _, r := range results {
		logs = append(logs, model.DeliveryLog{
			TenantID:     tenantID,
			UserID:       userID,
			MessageID:    messageID,
			TemplateCode: code,
			Channel:      r.Channel,
			Target:       r.Target,
			Status:       r.Status,
			Detail:       deliveryDetail(r.Detail, 500),
			RefType:      refType,
			RefID:        refID,
		})
	}
	return logs
}

// Provider errors may contain raw response bytes. PostgreSQL text requires UTF-8 without NUL.
func deliveryDetail(s string, maxRunes int) string {
	s = strings.ToValidUTF8(s, "�")
	return truncate(strings.ReplaceAll(s, "\x00", "�"), maxRunes)
}
