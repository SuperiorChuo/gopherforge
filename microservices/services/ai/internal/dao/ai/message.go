package ai

import (
	"context"

	"gorm.io/gorm"

	localmodel "github.com/go-admin-kit/services/ai/internal/model"
)

// MessageDAO persists chat messages.
type MessageDAO struct {
	db *gorm.DB
}

// NewMessageDAO builds a MessageDAO backed by an injected handle.
func NewMessageDAO(db *gorm.DB) *MessageDAO {
	return &MessageDAO{db: db}
}

func (d *MessageDAO) dbWithContext(ctx context.Context) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	return d.db.WithContext(ctx)
}

// CreateContext inserts a message.
func (d *MessageDAO) CreateContext(ctx context.Context, message *localmodel.AIMessage) error {
	return d.dbWithContext(ctx).Create(message).Error
}

// Message list bounds. AIMessage.Content is a text column, so an unbounded
// Find returns every turn of a long conversation in one response.
const (
	// DefaultMessagePageSize is the window size used when the caller passes none.
	DefaultMessagePageSize = 50
	// MaxMessagePageSize caps whatever the caller asks for.
	MaxMessagePageSize = 200
)

// NormalizeMessageLimit clamps a caller-supplied page size into
// [1, MaxMessagePageSize], defaulting to DefaultMessagePageSize.
func NormalizeMessageLimit(limit int) int {
	if limit <= 0 {
		return DefaultMessagePageSize
	}
	if limit > MaxMessagePageSize {
		return MaxMessagePageSize
	}
	return limit
}

// ListByConversationContext returns one keyset page of a conversation's
// messages in chronological order (oldest of the window first), newest page
// first. beforeID is the exclusive upper cursor: pass 0 for the newest page,
// then the id of the oldest row you already hold to walk backwards. hasMore
// reports whether older messages remain before the returned window.
//
// Keyset (id < cursor) rather than OFFSET: idx_ai_messages_conv_id
// (monitor/migrations/000084) covers (conversation_id, id), so every page
// costs one index range scan regardless of conversation length.
func (d *MessageDAO) ListByConversationContext(ctx context.Context, conversationID uint, beforeID uint, limit int) ([]localmodel.AIMessage, bool, error) {
	limit = NormalizeMessageLimit(limit)

	query := d.dbWithContext(ctx).Where("conversation_id = ?", conversationID)
	if beforeID > 0 {
		query = query.Where("id < ?", beforeID)
	}

	var messages []localmodel.AIMessage
	// limit+1 probes for a further page without a second COUNT query.
	if err := query.Order("id DESC").Limit(limit + 1).Find(&messages).Error; err != nil {
		return nil, false, err
	}

	hasMore := len(messages) > limit
	if hasMore {
		messages = messages[:limit]
	}
	reverseMessages(messages)
	return messages, hasMore, nil
}

// ListRecentByConversationContext returns the newest limit messages of a
// conversation in chronological order (oldest of the window first).
func (d *MessageDAO) ListRecentByConversationContext(ctx context.Context, conversationID uint, limit int) ([]localmodel.AIMessage, error) {
	var messages []localmodel.AIMessage
	err := d.dbWithContext(ctx).
		Where("conversation_id = ?", conversationID).
		Order("id DESC").
		Limit(limit).
		Find(&messages).Error
	if err != nil {
		return nil, err
	}
	reverseMessages(messages)
	return messages, nil
}

// reverseMessages flips a newest-first slice into chronological order.
func reverseMessages(messages []localmodel.AIMessage) {
	for i, j := 0, len(messages)-1; i < j; i, j = i+1, j-1 {
		messages[i], messages[j] = messages[j], messages[i]
	}
}

// GetByIDAndConversationContext loads a single message scoped to a conversation.
func (d *MessageDAO) GetByIDAndConversationContext(ctx context.Context, conversationID, messageID uint) (*localmodel.AIMessage, error) {
	var msg localmodel.AIMessage
	if err := d.dbWithContext(ctx).
		Where("conversation_id = ? AND id = ?", conversationID, messageID).
		First(&msg).Error; err != nil {
		return nil, err
	}
	return &msg, nil
}

// DeleteFromIDContext deletes all messages in a conversation with id >= fromID
// (used by message edit-and-resend and regenerate flows).
func (d *MessageDAO) DeleteFromIDContext(ctx context.Context, conversationID, fromID uint) error {
	return d.dbWithContext(ctx).
		Where("conversation_id = ? AND id >= ?", conversationID, fromID).
		Delete(&localmodel.AIMessage{}).Error
}

// GetLastUserMessageContext returns the most recent user message in a conversation.
func (d *MessageDAO) GetLastUserMessageContext(ctx context.Context, conversationID uint) (*localmodel.AIMessage, error) {
	var msg localmodel.AIMessage
	if err := d.dbWithContext(ctx).
		Where("conversation_id = ? AND role = ?", conversationID, "user").
		Order("id DESC").
		First(&msg).Error; err != nil {
		return nil, err
	}
	return &msg, nil
}

// UpsertFeedbackContext stores or updates a user's thumbs-up/down rating for a message.
func (d *MessageDAO) UpsertFeedbackContext(ctx context.Context, fb *localmodel.AIMessageFeedback) (*localmodel.AIMessageFeedback, error) {
	var existing localmodel.AIMessageFeedback
	err := d.dbWithContext(ctx).
		Where("message_id = ? AND user_id = ?", fb.MessageID, fb.UserID).
		First(&existing).Error
	if err == nil {
		existing.Rating = fb.Rating
		existing.Comment = fb.Comment
		existing.UpdatedAt = fb.UpdatedAt
		if saveErr := d.dbWithContext(ctx).Save(&existing).Error; saveErr != nil {
			return nil, saveErr
		}
		return &existing, nil
	}
	if err != gorm.ErrRecordNotFound {
		return nil, err
	}
	if createErr := d.dbWithContext(ctx).Create(fb).Error; createErr != nil {
		return nil, createErr
	}
	return fb, nil
}
