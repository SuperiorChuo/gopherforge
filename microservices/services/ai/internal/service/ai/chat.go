// Package ai orchestrates chat conversations, knowledge-base retrieval, and
// AI-generated reports on top of the provider abstraction.
package ai

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	aidao "github.com/go-admin-kit/services/ai/internal/dao/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/pagination"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

// ErrConversationNotFound reports a missing or foreign conversation.
var ErrConversationNotFound = errors.New("conversation not found")

const (
	// conversationTitleMaxRunes bounds auto-generated conversation titles.
	conversationTitleMaxRunes = 30
	// chatHistoryLimit bounds the conversation history sent to the model.
	chatHistoryLimit = 20
)

// ChatService manages conversations and streams model completions.
type ChatService struct {
	conversations *aidao.ConversationDAO
	messages      *aidao.MessageDAO
	documents     *aidao.DocumentDAO
	providers     aiclient.Providers
	router        *ModelRouter
	knowledge     *KnowledgeService
}

// SetModelRouter injects the unified ai_models router + resilience layer.
func (s *ChatService) SetModelRouter(r *ModelRouter) {
	if s != nil {
		s.router = r
	}
}

// SetKnowledgeService injects the Hybrid RAG service so chat can retrieve with
// RRF + citations instead of legacy vector-only search.
func (s *ChatService) SetKnowledgeService(k *KnowledgeService) {
	if s != nil {
		s.knowledge = k
	}
}

// NewChatServiceWithDB builds a ChatService backed by an injected database
// handle and provider set.
func NewChatServiceWithDB(db *gorm.DB, providers aiclient.Providers) ChatService {
	return ChatService{
		conversations: aidao.NewConversationDAO(db),
		messages:      aidao.NewMessageDAO(db),
		documents:     aidao.NewDocumentDAO(db),
		providers:     providers,
	}
}

// ChatRequest is the resolved input of one chat turn.
type ChatRequest struct {
	ConversationID   uint
	UserID           uint
	Message          string
	UseKnowledgeBase bool
	CollectionID     *uint
	ModelID          uint64
	Model            string
	Options          aiclient.ChatOptions
}

// ChatResult reports the persisted identifiers of a completed chat turn.
type ChatResult struct {
	ConversationID uint
	MessageID      uint
	ModelName      string
	Citations      []KBCitation
	Usage          *aiclient.Usage // token 用量统计
}

// StreamChat runs one chat turn: it resolves or creates the conversation,
// loads recent history, optionally augments the prompt with knowledge-base
// context, streams the completion through onDelta, and persists both the
// user message and the full assistant reply.
func (s *ChatService) StreamChat(ctx context.Context, req ChatRequest, onDelta func(aiclient.ChatDelta) error) (*ChatResult, error) {
	conversation, err := s.resolveConversation(ctx, req)
	if err != nil {
		return nil, err
	}

	history, err := s.messages.ListRecentByConversationContext(ctx, conversation.ID, chatHistoryLimit)
	if err != nil {
		return nil, err
	}

	msgs := make([]aiclient.ChatMessage, 0, len(history)+2)
	var citations []KBCitation
	if req.UseKnowledgeBase {
		contextPrompt, cited, err := s.buildKnowledgePromptWithCitations(ctx, req.Message, req.CollectionID)
		if err != nil {
			return nil, err
		}
		citations = cited
		if contextPrompt != "" {
			msgs = append(msgs, aiclient.ChatMessage{Role: aiclient.RoleSystem, Content: contextPrompt})
		}
	}
	for _, m := range history {
		msgs = append(msgs, aiclient.ChatMessage{Role: m.Role, Content: m.Content})
	}
	msgs = append(msgs, aiclient.ChatMessage{Role: aiclient.RoleUser, Content: req.Message})

	chatProvider := s.providers.Chat
	resolvedModelName := ""
	if s.router != nil {
		resolved, modelMeta, resolveErr := s.router.ResolveProvider(ctx, req.ModelID, req.Model, localmodel.AIOperationChat)
		if resolveErr != nil {
			return nil, resolveErr
		}
		chatProvider = resolved
		if modelMeta != nil {
			resolvedModelName = modelMeta.Name
		}
	}

	userMessage := &localmodel.AIMessage{
		ConversationID: conversation.ID,
		Role:           aiclient.RoleUser,
		Content:        req.Message,
		CreatedAt:      time.Now(),
	}
	if err := s.messages.CreateContext(ctx, userMessage); err != nil {
		return nil, err
	}

	callCtx := aiclient.WithChatOptions(ctx, req.Options)
	var reply strings.Builder
	var usage *aiclient.Usage
	err = chatProvider.Chat(callCtx, msgs, func(delta aiclient.ChatDelta) error {
		if !delta.Done {
			reply.WriteString(delta.Content)
		} else {
			usage = delta.Usage // 捕获最后一帧的 usage
		}
		return onDelta(delta)
	})
	if err != nil {
		return nil, err
	}

	assistantMessage := &localmodel.AIMessage{
		ConversationID: conversation.ID,
		Role:           aiclient.RoleAssistant,
		Content:        reply.String(),
		CreatedAt:      time.Now(),
	}
	if err := s.messages.CreateContext(ctx, assistantMessage); err != nil {
		return nil, err
	}
	if err := s.conversations.TouchContext(ctx, conversation.ID, time.Now()); err != nil {
		return nil, err
	}

	return &ChatResult{
		ConversationID: conversation.ID,
		MessageID:      assistantMessage.ID,
		ModelName:      resolvedModelName,
		Citations:      citations,
		Usage:          usage,
	}, nil
}

// resolveConversation loads the requested conversation for the user or
// creates a new one titled from the message.
func (s *ChatService) resolveConversation(ctx context.Context, req ChatRequest) (*localmodel.AIConversation, error) {
	if req.ConversationID != 0 {
		conversation, err := s.conversations.GetForUserContext(ctx, req.ConversationID, req.UserID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrConversationNotFound
			}
			return nil, err
		}
		return conversation, nil
	}

	now := time.Now()
	conversation := &localmodel.AIConversation{
		TenantID:  tenant.FromContextOrDefault(ctx),
		UserID:    req.UserID,
		Title:     truncateRunes(strings.TrimSpace(req.Message), conversationTitleMaxRunes),
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.conversations.CreateContext(ctx, conversation); err != nil {
		return nil, err
	}
	return conversation, nil
}

// chatKnowledgePreamble 是 console /ai/chat 的 RAG persona（逐字保留既有文案）。
const chatKnowledgePreamble = "你是企业内部管理系统的 AI 助手。请优先根据下面的知识库内容回答用户问题;如果知识库内容与问题无关,再依据你自己的知识回答,并说明该回答不来自知识库。"

// buildKnowledgePromptWithCitations prefers Hybrid RAG (pgvector + keyword RRF
// + structured citations) when KnowledgeService is wired, falling back cleanly
// to legacy vector-only prompt building.
func (s *ChatService) buildKnowledgePromptWithCitations(ctx context.Context, query string, collectionID *uint) (string, []KBCitation, error) {
	if s.knowledge != nil {
		res, err := s.knowledge.SearchWithOptions(ctx, HybridSearchRequest{
			Query:        query,
			TopK:         5,
			Mode:         aidao.SearchModeHybrid,
			CollectionID: collectionID,
		})
		if err != nil {
			return "", nil, err
		}
		if len(res.Matches) == 0 {
			return "", nil, nil
		}
		var b strings.Builder
		b.WriteString(chatKnowledgePreamble)
		b.WriteString("\n\n引用知识库资料（回答时请在句末用 [1]、[2] 标注对应引用编号）：")
		for idx, match := range res.Matches {
			b.WriteString("\n\n[")
			label := strings.TrimSpace(match.Citation)
			if label == "" {
				label = string(rune('1' + idx))
			}
			b.WriteString(label)
			b.WriteString("] 《")
			b.WriteString(match.Title)
			b.WriteString("》\n")
			b.WriteString(match.Content)
		}
		return b.String(), res.Citations, nil
	}
	prompt, err := BuildKnowledgePrompt(ctx, s.providers.Embed, s.documents, query, chatKnowledgePreamble)
	return prompt, nil, err
}

func (s *ChatService) buildKnowledgePrompt(ctx context.Context, query string) (string, error) {
	return BuildKnowledgePrompt(ctx, s.providers.Embed, s.documents, query, chatKnowledgePreamble)
}

// ListConversations returns one page of the user's conversations.
func (s *ChatService) ListConversations(ctx context.Context, userID uint, req pagination.PageRequest) ([]localmodel.AIConversation, int64, error) {
	return s.conversations.ListForUserContext(ctx, userID, req)
}

// ListMessages returns one keyset page of a conversation owned by the user,
// newest window first and chronological within the window. beforeID is the
// exclusive cursor (0 = newest page); hasMore reports whether older messages
// remain. See dao/ai.MessageDAO.ListByConversationContext.
func (s *ChatService) ListMessages(ctx context.Context, conversationID, userID uint, beforeID uint, limit int) ([]localmodel.AIMessage, bool, error) {
	if _, err := s.conversations.GetForUserContext(ctx, conversationID, userID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, false, ErrConversationNotFound
		}
		return nil, false, err
	}
	return s.messages.ListByConversationContext(ctx, conversationID, beforeID, limit)
}

// DeleteConversation deletes a conversation owned by the user.
func (s *ChatService) DeleteConversation(ctx context.Context, conversationID, userID uint) error {
	err := s.conversations.DeleteForUserContext(ctx, conversationID, userID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrConversationNotFound
	}
	return err
}

// truncateRunes shortens value to maxRunes runes.
func truncateRunes(value string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(value) <= maxRunes {
		return value
	}
	runes := []rune(value)
	return string(runes[:maxRunes])
}
