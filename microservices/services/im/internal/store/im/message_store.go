package store

import (
	"context"
	"strings"
	"time"

	"github.com/go-admin-kit/services/im/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// MessageStore defines the pluggable message log storage boundary (M4):
//   - S-tier: single-node PostgreSQL (default *Store)
//   - M-tier: PostgreSQL monthly RANGE partitions
//   - L-tier: Citus distributed PostgreSQL (sharded by conversation_id) or external store
type MessageStore interface {
	CreateMessage(m *model.Message) error
	BatchUpsertMessages(ctx context.Context, msgs []model.Message) (inserted int, err error)
	MaxMessageSeq(ctx context.Context, conversationID uint64) (int64, error)
	ListMessagesAfterPage(conversationID uint64, afterSeq int64, limit int, includeInternal bool) ([]model.Message, bool, error)
	ListMessagesPage(conversationID uint64, beforeSeq int64, limit int, includeInternal bool) ([]model.Message, bool, error)
}

var _ MessageStore = (*Store)(nil)

// MaxMessageSeq returns the highest known seq for conversationID across both
// im_conversations.last_seq and im_messages.seq so cold-starting a Redis seq
// counter after a restart never produces a duplicate or regressed seq.
func (s *Store) MaxMessageSeq(ctx context.Context, conversationID uint64) (int64, error) {
	if conversationID == 0 {
		return 0, nil
	}
	db := preserveOrSystem(s.db.WithContext(ctx))
	var convSeq int64
	if err := db.Model(&model.Conversation{}).
		Select("last_seq").
		Where("id = ?", conversationID).
		Scan(&convSeq).Error; err != nil {
		return 0, err
	}
	var msgSeq *int64
	if err := db.Model(&model.Message{}).
		Select("MAX(seq)").
		Where("conversation_id = ?", conversationID).
		Scan(&msgSeq).Error; err != nil {
		return 0, err
	}
	if msgSeq != nil && *msgSeq > convSeq {
		return *msgSeq, nil
	}
	return convSeq, nil
}

// BatchUpsertMessages persists a batch of pre-sequenced messages (produced by the
// JetStream async write pipeline) inside a single idempotent transaction:
//  1. ON CONFLICT (conversation_id, seq) DO NOTHING makes JetStream redeliveries 100% safe.
//  2. Monotonically advances each affected conversation's last_seq, last_message_at, and
//     last_message_preview (skipping preview overwrite for internal whisper notes).
func (s *Store) BatchUpsertMessages(ctx context.Context, msgs []model.Message) (int, error) {
	if len(msgs) == 0 {
		return 0, nil
	}
	normalized := make([]model.Message, 0, len(msgs))
	type convSummary struct {
		maxSeq          int64
		maxPublicSeq    int64
		lastPublicAt    time.Time
		lastPublicPrev  string
		hasPublicUpdate bool
	}
	summaries := make(map[uint64]*convSummary)
	now := time.Now()

	for i := range msgs {
		m := msgs[i]
		if m.ConversationID == 0 || m.Seq <= 0 {
			continue
		}
		if strings.TrimSpace(m.Visibility) == "" {
			m.Visibility = "public"
		}
		if strings.TrimSpace(m.Reactions) == "" {
			m.Reactions = "{}"
		}
		if m.CreatedAt.IsZero() {
			m.CreatedAt = now
		}
		normalized = append(normalized, m)

		sum := summaries[m.ConversationID]
		if sum == nil {
			sum = &convSummary{}
			summaries[m.ConversationID] = sum
		}
		if m.Seq > sum.maxSeq {
			sum.maxSeq = m.Seq
		}
		if m.Visibility != "internal" && m.Seq >= sum.maxPublicSeq {
			sum.maxPublicSeq = m.Seq
			sum.lastPublicAt = m.CreatedAt
			sum.lastPublicPrev = MessagePreview(&m)
			sum.hasPublicUpdate = true
		}
	}
	if len(normalized) == 0 {
		return 0, nil
	}

	var inserted int
	err := preserveOrSystem(s.db.WithContext(ctx)).Transaction(func(tx *gorm.DB) error {
		res := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "conversation_id"}, {Name: "seq"}},
			DoNothing: true,
		}).CreateInBatches(&normalized, 100)
		if res.Error != nil {
			return res.Error
		}
		inserted = int(res.RowsAffected)

		for convID, sum := range summaries {
			if sum.hasPublicUpdate {
				if err := tx.Exec(`UPDATE im_conversations
					SET last_seq = CASE WHEN last_seq < ? THEN ? ELSE last_seq END,
					    last_message_at = CASE WHEN last_seq <= ? THEN ? ELSE last_message_at END,
					    last_message_preview = CASE WHEN last_seq <= ? THEN ? ELSE last_message_preview END,
					    updated_at = ?
					WHERE id = ?`,
					sum.maxSeq, sum.maxSeq,
					sum.maxPublicSeq, sum.lastPublicAt,
					sum.maxPublicSeq, sum.lastPublicPrev,
					now, convID,
				).Error; err != nil {
					return err
				}
			} else {
				if err := tx.Exec(`UPDATE im_conversations
					SET last_seq = CASE WHEN last_seq < ? THEN ? ELSE last_seq END,
					    updated_at = ?
					WHERE id = ?`,
					sum.maxSeq, sum.maxSeq, now, convID,
				).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
	return inserted, err
}
