package api

import (
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/im/internal/hub"
	"github.com/go-admin-kit/services/im/internal/model"
	"github.com/go-admin-kit/services/im/internal/realtime"
)

// conversationPatch constructs a lightweight incremental update payload for a conversation,
// omitting bulky columns (context JSON, AI summary, QA scorecard report, rating comment).
func conversationPatch(conv *model.Conversation) gin.H {
	if conv == nil {
		return gin.H{}
	}
	p := gin.H{
		"public_id":             conv.PublicID.String(),
		"status":                conv.Status,
		"last_seq":              conv.LastSeq,
		"last_message_preview":       conv.LastMessagePreview,
		"agent_last_read_seq":        conv.AgentLastReadSeq,
		"visitor_last_read_seq":      conv.VisitorLastReadSeq,
		"agent_last_delivered_seq":   conv.AgentLastDeliveredSeq,
		"visitor_last_delivered_seq": conv.VisitorLastDeliveredSeq,
		"agent_user_id":              conv.AgentUserID,
		"skill_group_id":        conv.SkillGroupID,
	}
	if conv.LastMessageAt != nil {
		p["last_message_at"] = conv.LastMessageAt
	}
	if conv.RatingScore != nil {
		p["rating_score"] = conv.RatingScore
	}
	if conv.QAScore != nil {
		p["qa_score"] = conv.QAScore
	}
	if conv.QARiskLevel != "" {
		p["qa_risk_level"] = conv.QARiskLevel
	}
	if conv.CloseReason != "" {
		p["close_reason"] = conv.CloseReason
	}
	if conv.ClosedAt != nil {
		p["closed_at"] = conv.ClosedAt
	}
	return p
}

func skillGroupIDValue(sg *uint64) uint64 {
	if sg == nil {
		return 0
	}
	return *sg
}

func agentUserIDValue(uid *uint64) uint64 {
	if uid == nil {
		return 0
	}
	return *uid
}

// conversationTargetScopes computes the directed AgentHub scopes for a conversation:
//   - Assigned conversation -> assigned agent + supervisors (+ optional extra agents / queue when transitioning)
//   - Unassigned / queued / bot_serving conversation -> skill group queue (0 = default queue) + supervisors
func conversationTargetScopes(conv *model.Conversation, includeQueue bool, extraAgentIDs ...uint64) []string {
	if conv == nil {
		return nil
	}
	tid := conv.TenantID
	scopes := make([]string, 0, 4+len(extraAgentIDs))
	scopes = append(scopes, hub.SupervisorScope(tid))

	if uid := agentUserIDValue(conv.AgentUserID); uid > 0 {
		scopes = append(scopes, hub.AgentScope(tid, uid))
		if includeQueue {
			scopes = append(scopes, hub.QueueScope(tid, skillGroupIDValue(conv.SkillGroupID)))
		}
	} else {
		scopes = append(scopes, hub.QueueScope(tid, skillGroupIDValue(conv.SkillGroupID)))
	}
	for _, extra := range extraAgentIDs {
		if extra > 0 {
			scopes = append(scopes, hub.AgentScope(tid, extra))
		}
	}
	return scopes
}

func (s *Server) makeConversationPatchEvent(conv *model.Conversation) gin.H {
	return gin.H{
		"type":    realtime.TypeConversationPatch,
		"id":      realtime.NextEventID(time.Now()),
		"payload": conversationPatch(conv),
	}
}

// PublishConversationPatch sends a slim conversation.patch to directed agent scopes (and optionally queue).
func (s *Server) PublishConversationPatch(conv *model.Conversation, includeQueue bool, extraAgentIDs ...uint64) {
	if conv == nil {
		return
	}
	ev := s.makeConversationPatchEvent(conv)
	s.edgePublisher().PublishAgentScopes(conversationTargetScopes(conv, includeQueue, extraAgentIDs...), ev)
}

// PublishConversationPatchToAllParties sends a slim conversation.patch to both the conversation channel
// (visitor + watching agents) and directed AgentHub/Centrifugo scopes.
func (s *Server) PublishConversationPatchToAllParties(conv *model.Conversation, includeQueue bool, extraAgentIDs ...uint64) {
	s.publishConversationPatchToAllParties(conv, includeQueue, extraAgentIDs...)
}

// publishConversationPatchToAllParties sends a slim conversation.patch to both the conversation Hub
// (visitor + watching agents) and directed AgentHub scopes.
func (s *Server) publishConversationPatchToAllParties(conv *model.Conversation, includeQueue bool, extraAgentIDs ...uint64) {
	if conv == nil {
		return
	}
	ev := s.makeConversationPatchEvent(conv)
	pub := s.edgePublisher()
	pub.PublishConv(conv.PublicID.String(), ev)
	pub.PublishAgentScopes(conversationTargetScopes(conv, includeQueue, extraAgentIDs...), ev)
}

// publishQueueUpdated notifies agents subscribed to the affected skill group queue(s) and supervisors.
func (s *Server) publishQueueUpdated(tenantID uint64, skillGroupID *uint64, extraGroupIDs ...uint64) {
	scopes := make([]string, 0, 3+len(extraGroupIDs))
	scopes = append(scopes, hub.SupervisorScope(tenantID))
	if skillGroupID != nil && *skillGroupID > 0 {
		scopes = append(scopes, hub.QueueScope(tenantID, *skillGroupID))
	} else {
		scopes = append(scopes, hub.QueueScope(tenantID, 0))
	}
	for _, gid := range extraGroupIDs {
		scopes = append(scopes, hub.QueueScope(tenantID, gid))
	}
	payload := gin.H{}
	if skillGroupID != nil {
		payload["skill_group_id"] = skillGroupID
	}
	s.edgePublisher().PublishAgentScopes(scopes, gin.H{
		"type":    realtime.TypeQueueUpdated,
		"id":      realtime.NextEventID(time.Now()),
		"payload": payload,
	})
	s.SupervisorAgg.RecordQueueEvent(tenantID)
}

// publishInternalMessage delivers an internal whisper note ONLY to agent channels:
// the conversation's agent-only internal Hub channel AND directed AgentHub scopes.
// Visitors NEVER subscribe to either channel.
func (s *Server) publishInternalMessage(conv *model.Conversation, outMsg gin.H) {
	if conv == nil {
		return
	}
	if _, hasID := outMsg["id"]; !hasID {
		outMsg["id"] = realtime.NextEventID(time.Now())
	}
	pub := s.edgePublisher()
	pub.PublishConvInternal(conv.PublicID.String(), outMsg)
	pub.PublishAgentScopes(conversationTargetScopes(conv, false), outMsg)
}

// publishDirectedConvEvent delivers a conversation-scoped event (conversation.read, message.recalled,
// message.feedback) to the conversation Hub and directed AgentHub scopes with a shared event ID.
func (s *Server) publishDirectedConvEvent(conv *model.Conversation, ev gin.H) {
	if conv == nil {
		return
	}
	if _, hasID := ev["id"]; !hasID {
		ev["id"] = realtime.NextEventID(time.Now())
	}
	pub := s.edgePublisher()
	pub.PublishConv(conv.PublicID.String(), ev)
	pub.PublishAgentScopes(conversationTargetScopes(conv, false), ev)
}

// publishVisitorTyping delivers visitor typing previews ONLY to agents viewing the conversation
// (via Hub internal channel) and the assigned agent / skill group queue + supervisors.
func (s *Server) publishVisitorTyping(auth wsConvAuth, convPublicID string, typing bool, preview string) {
	ev := gin.H{
		"type": realtime.TypeTyping,
		"id":   realtime.NextEventID(time.Now()),
		"payload": gin.H{
			"conversation_public_id": convPublicID,
			"sender":                 "visitor",
			"typing":                 typing,
			"preview":                preview,
		},
	}
	pub := s.edgePublisher()
	pub.PublishConvInternal(convPublicID, ev)
	scopes := []string{hub.SupervisorScope(auth.tenantID)}
	if auth.agentUserID > 0 {
		scopes = append(scopes, hub.AgentScope(auth.tenantID, auth.agentUserID))
	} else {
		scopes = append(scopes, hub.QueueScope(auth.tenantID, auth.skillGroupID))
	}
	pub.PublishAgentScopes(scopes, ev)
}

// agentSkillGroupsForTenant returns the active skill group IDs for agentUserID within tenantID.
// Agents explicitly bound to skill groups only subscribe to their bound groups (strict isolation);
// unbound generalist agents subscribe to all active skill groups in their tenant.
func (s *Server) agentSkillGroupsForTenant(tenantID, agentUserID uint64) []uint64 {
	if s.Store == nil || agentUserID == 0 {
		return nil
	}
	groups, err := s.Store.ListSkillGroups(tenantID)
	if err != nil || len(groups) == 0 {
		return nil
	}
	owned := make(map[uint64]struct{}, len(groups))
	allActive := make([]uint64, 0, len(groups))
	for _, g := range groups {
		owned[g.ID] = struct{}{}
		if g.Status == 1 {
			allActive = append(allActive, g.ID)
		}
	}
	skills, err := s.Store.ListAgentSkills(0, agentUserID)
	if err != nil || len(skills) == 0 {
		return allActive
	}
	ids := make([]uint64, 0, len(skills))
	hasTenantBinding := false
	for _, sk := range skills {
		if _, ok := owned[sk.SkillGroupID]; !ok {
			continue
		}
		hasTenantBinding = true
		if sk.Status == 1 {
			ids = append(ids, sk.SkillGroupID)
		}
	}
	if !hasTenantBinding {
		return allActive
	}
	return ids
}

// recentIDRing is a bounded O(1) deduplication ring used on agent WebSocket connections
// to drop duplicate deliveries when a single event arrives via overlapping directed scopes
// (e.g. an agent who is both assigned to a conversation and currently subscribed to it).
type recentIDRing struct {
	mu   sync.Mutex
	ring [64]string
	idx  int
	set  map[string]struct{}
}

func newRecentIDRing() *recentIDRing {
	return &recentIDRing{set: make(map[string]struct{}, 64)}
}

// SeenOrAdd returns true if id was recently seen; otherwise records id and returns false.
func (r *recentIDRing) SeenOrAdd(id string) bool {
	if r == nil || id == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.set[id]; ok {
		return true
	}
	if old := r.ring[r.idx]; old != "" {
		delete(r.set, old)
	}
	r.ring[r.idx] = id
	r.set[id] = struct{}{}
	r.idx = (r.idx + 1) % len(r.ring)
	return false
}
