package ai

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

var (
	ErrMessageNotFound  = errors.New("message not found")
	ErrInvalidFeedback  = errors.New("rating must be up or down")
	ErrCannotEditRole   = errors.New("only user messages can be edited")
)

// SubmitMessageFeedback records or updates a user's thumbs-up/down feedback on an assistant message.
func (s *ChatService) SubmitMessageFeedback(
	ctx context.Context,
	conversationID, messageID, userID uint,
	rating, comment string,
) (*localmodel.AIMessageFeedback, error) {
	rating = strings.ToLower(strings.TrimSpace(rating))
	if rating != "up" && rating != "down" {
		return nil, ErrInvalidFeedback
	}
	if _, err := s.conversations.GetForUserContext(ctx, conversationID, userID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrConversationNotFound
		}
		return nil, err
	}
	if _, err := s.messages.GetByIDAndConversationContext(ctx, conversationID, messageID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrMessageNotFound
		}
		return nil, err
	}
	now := time.Now().UTC()
	fb := &localmodel.AIMessageFeedback{
		TenantID:       tenant.FromContextOrDefault(ctx),
		ConversationID: conversationID,
		MessageID:      messageID,
		UserID:         userID,
		Rating:         rating,
		Comment:        truncateRunes(strings.TrimSpace(comment), 500),
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	return s.messages.UpsertFeedbackContext(ctx, fb)
}

// PrepareRegenerate validates ownership, fetches the last user prompt in the conversation,
// and removes that prompt plus any subsequent assistant turns so the caller can stream
// a fresh answer via StreamChatWithEvents.
func (s *ChatService) PrepareRegenerate(ctx context.Context, conversationID, userID uint) (string, error) {
	if _, err := s.conversations.GetForUserContext(ctx, conversationID, userID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", ErrConversationNotFound
		}
		return "", err
	}
	lastUser, err := s.messages.GetLastUserMessageContext(ctx, conversationID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", ErrMessageNotFound
		}
		return "", err
	}
	if err := s.messages.DeleteFromIDContext(ctx, conversationID, lastUser.ID); err != nil {
		return "", err
	}
	return lastUser.Content, nil
}

// PrepareEditMessage validates ownership and that messageID is a user turn, then
// truncates the conversation from messageID onwards so StreamChatWithEvents can
// re-persist the edited prompt and stream a regenerated completion.
func (s *ChatService) PrepareEditMessage(ctx context.Context, conversationID, messageID, userID uint, newContent string) error {
	if strings.TrimSpace(newContent) == "" {
		return fmt.Errorf("new message content is required")
	}
	if _, err := s.conversations.GetForUserContext(ctx, conversationID, userID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrConversationNotFound
		}
		return err
	}
	msg, err := s.messages.GetByIDAndConversationContext(ctx, conversationID, messageID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrMessageNotFound
		}
		return err
	}
	if msg.Role != "user" {
		return ErrCannotEditRole
	}
	return s.messages.DeleteFromIDContext(ctx, conversationID, msg.ID)
}
