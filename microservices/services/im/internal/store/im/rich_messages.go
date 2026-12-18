package store

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/go-admin-kit/services/im/internal/model"
	"gorm.io/gorm"
)

const (
	messageEditWindow      = 5 * time.Minute
	maxReactionEmojiRunes  = 16
	maxReactionDistinctKey = 20
)

// EditMessage allows the original sender to edit a text message within the edit window (5 minutes).
// If the message is the latest public message in the conversation, its preview is refreshed as well.
func (s *Store) EditMessage(conversationID, messageID uint64, senderType string, senderID uint64, newContent string) (*model.Message, error) {
	var m model.Message
	if err := s.db.Where("id = ? AND conversation_id = ?", messageID, conversationID).First(&m).Error; err != nil {
		return nil, err
	}
	if m.SenderType != senderType || m.SenderID == nil || *m.SenderID != senderID {
		return nil, errors.New("only the sender can edit")
	}
	if m.MsgType != "text" {
		return nil, errors.New("only text messages can be edited")
	}
	if time.Since(m.CreatedAt) > messageEditWindow {
		return nil, errors.New("edit window (5 minutes) has passed")
	}
	now := time.Now()
	m.Content = newContent
	m.EditedAt = &now
	if err := s.db.Model(&model.Message{}).Where("id = ?", m.ID).
		Updates(map[string]any{"content": m.Content, "edited_at": now}).Error; err != nil {
		return nil, err
	}
	if m.Visibility != "internal" {
		preview := MessagePreview(&m)
		_ = s.db.Model(&model.Conversation{}).
			Where("id = ? AND last_seq = ?", conversationID, m.Seq).
			Updates(map[string]any{"last_message_preview": preview, "updated_at": now}).Error
	}
	return &m, nil
}

// ParseReactions parses a message's reactions JSON string into emoji -> []actorKey.
func ParseReactions(raw string) map[string][]string {
	out := make(map[string][]string)
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" {
		return out
	}
	_ = json.Unmarshal([]byte(trimmed), &out)
	if out == nil {
		out = make(map[string][]string)
	}
	return out
}

// ToggleReaction atomically adds or removes actorKey from emoji on a non-event message.
// Returns the updated message and whether the reaction was added (true) or removed (false).
func (s *Store) ToggleReaction(conversationID, messageID uint64, actorKey, emoji string) (*model.Message, bool, error) {
	emoji = strings.TrimSpace(emoji)
	actorKey = strings.TrimSpace(actorKey)
	if emoji == "" || len([]rune(emoji)) > maxReactionEmojiRunes {
		return nil, false, errors.New("invalid emoji")
	}
	if actorKey == "" {
		return nil, false, errors.New("actor is required")
	}

	var updated model.Message
	var added bool
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("id = ? AND conversation_id = ?", messageID, conversationID).First(&updated).Error; err != nil {
			return err
		}
		if updated.MsgType == "event" {
			return errors.New("cannot react to system events")
		}
		reactions := ParseReactions(updated.Reactions)
		actors := reactions[emoji]
		foundIdx := -1
		for i, a := range actors {
			if a == actorKey {
				foundIdx = i
				break
			}
		}
		if foundIdx >= 0 {
			actors = append(actors[:foundIdx], actors[foundIdx+1:]...)
			if len(actors) == 0 {
				delete(reactions, emoji)
			} else {
				reactions[emoji] = actors
			}
			added = false
		} else {
			if _, exists := reactions[emoji]; !exists && len(reactions) >= maxReactionDistinctKey {
				return errors.New("too many reaction types on this message")
			}
			reactions[emoji] = append(actors, actorKey)
			added = true
		}
		raw, err := json.Marshal(reactions)
		if err != nil {
			return err
		}
		updated.Reactions = string(raw)
		return tx.Model(&model.Message{}).Where("id = ?", updated.ID).
			Update("reactions", updated.Reactions).Error
	})
	if err != nil {
		return nil, false, err
	}
	return &updated, added, nil
}

// MarkDelivered monotonically advances the delivery receipt cursor for receiver ("agent" | "visitor").
func (s *Store) MarkDelivered(c *model.Conversation, receiver string, seq int64) (int64, error) {
	s = s.withTenant(s.db, c.TenantID)
	if s.db.Error != nil {
		return 0, s.db.Error
	}
	var col string
	var cur int64
	switch receiver {
	case "agent":
		col, cur = "agent_last_delivered_seq", c.AgentLastDeliveredSeq
	case "visitor":
		col, cur = "visitor_last_delivered_seq", c.VisitorLastDeliveredSeq
	default:
		return 0, errors.New("receiver must be agent|visitor")
	}
	if seq <= 0 {
		var maxSeq *int64
		if err := s.db.Model(&model.Message{}).Select("MAX(seq)").
			Where("conversation_id = ?", c.ID).Scan(&maxSeq).Error; err != nil {
			return 0, err
		}
		if maxSeq == nil {
			return cur, nil
		}
		seq = *maxSeq
	}
	if seq <= cur {
		return cur, nil
	}
	if err := s.db.Model(&model.Conversation{}).
		Where("id = ? AND "+col+" < ?", c.ID, seq).
		Update(col, seq).Error; err != nil {
		return 0, err
	}
	if receiver == "agent" {
		c.AgentLastDeliveredSeq = seq
	} else {
		c.VisitorLastDeliveredSeq = seq
	}
	return seq, nil
}
