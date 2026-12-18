package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/im/internal/authjwt"
	"github.com/go-admin-kit/services/im/internal/edge"
	"github.com/go-admin-kit/services/im/internal/enterprise"
	"github.com/go-admin-kit/services/im/internal/hub"
	"github.com/go-admin-kit/services/im/internal/model"
	"github.com/go-admin-kit/services/im/internal/realtime"
	"github.com/go-admin-kit/services/im/internal/store/im"
)

const (
	tenantMsgQuotaExceededMsg = "tenant message quota exceeded"
	maxMentionsPerMessage     = 20
)

type wsDeliveredPayload struct {
	ConversationPublicID string `json:"conversation_public_id"`
	Seq                  int64  `json:"seq"`
}

func (s *Server) cellDirectory() *enterprise.CellDirectory {
	if s.Cells != nil {
		return s.Cells
	}
	return enterprise.NewCellDirectory(enterprise.CellRoute{CellID: "default"})
}

func (s *Server) tenantIDForSite(siteID uint64) uint64 {
	if siteID == 0 || s.Store == nil {
		return 1
	}
	if site, err := s.Store.GetSite(siteID); err == nil && site != nil && site.TenantID > 0 {
		return site.TenantID
	}
	return 1
}

// injectCellRouting attaches Cell routing hints to ticket/config responses when a tenant or app_key
// is assigned to a regional or dedicated Cell.
func (s *Server) injectCellRouting(resp gin.H, tenantID uint64, appKey string) {
	route := s.cellDirectory().Resolve(tenantID, appKey)
	if route.CellID != "" {
		resp["cell_id"] = route.CellID
	}
	if route.Region != "" {
		resp["region"] = route.Region
	}
	if route.APIBase != "" {
		resp["api_base"] = route.APIBase
	}
	if route.WSEndpoint != "" {
		resp["ws_endpoint"] = route.WSEndpoint
	}
	if route.CentrifugoEndpoint != "" {
		resp["centrifugo_endpoint"] = route.CentrifugoEndpoint
		if resp["transport"] == edge.ModeCentrifugo {
			resp["endpoint"] = route.CentrifugoEndpoint
		}
	}
}

// allowTenantMessage enforces per-tenant message throughput quotas (when configured).
func (s *Server) allowTenantMessage(ctx context.Context, tenantID uint64) bool {
	if s.Quotas == nil {
		return true
	}
	return s.Quotas.AllowMessage(ctx, tenantID)
}

// publishAgentMentions dispatches directed `agent.mention` alerts strictly to the mentioned agents'
// personal scopes (`a:<tid>:<uid>` / `im:agent:<tid>:<uid>`), never broadcasting to unrelated agents.
func (s *Server) publishAgentMentions(conv *model.Conversation, msg *model.Message, mentionIDs []uint64, senderID uint64) {
	if conv == nil || msg == nil || len(mentionIDs) == 0 {
		return
	}
	seen := make(map[uint64]struct{}, len(mentionIDs))
	scopes := make([]string, 0, len(mentionIDs))
	targets := make([]uint64, 0, len(mentionIDs))
	for _, uid := range mentionIDs {
		if uid == 0 || uid == senderID {
			continue
		}
		if _, dup := seen[uid]; dup {
			continue
		}
		seen[uid] = struct{}{}
		targets = append(targets, uid)
		scopes = append(scopes, hub.AgentScope(conv.TenantID, uid))
		if len(targets) >= maxMentionsPerMessage {
			break
		}
	}
	if len(scopes) == 0 {
		return
	}
	s.edgePublisher().PublishAgentScopes(scopes, gin.H{
		"type": realtime.TypeAgentMention,
		"id":   realtime.NextEventID(time.Now()),
		"payload": gin.H{
			"conversation_public_id": conv.PublicID.String(),
			"message_id":             msg.ID,
			"seq":                    msg.Seq,
			"visibility":             msg.Visibility,
			"from_agent_id":          senderID,
			"mentioned_agent_ids":    targets,
			"preview":                store.MessagePreview(msg),
			"created_at":             msg.CreatedAt,
		},
	})
	s.SupervisorAgg.RecordMention(conv.TenantID, len(targets))
	for _, targetUID := range targets {
		s.dispatchOfflinePushAsync(conv, msg, "agent", targetUID, "坐席协作 @提及")
	}
}

// executeRealtimeDelivered advances the monotonic delivery receipt cursor and notifies peers.
func (s *Server) executeRealtimeDelivered(actor realtimeActor, p wsDeliveredPayload) (gin.H, int64, string) {
	pid := strings.TrimSpace(p.ConversationPublicID)
	if pid == "" {
		return nil, 0, "conversation_public_id is required"
	}
	conv, err := s.Store.GetConversationByPublicID(pid)
	if err != nil {
		return nil, 0, "conversation not found"
	}
	receiver := "agent"
	if actor.isGuest {
		if conv.VisitorID != actor.visitorID {
			return nil, 0, "forbidden"
		}
		receiver = "visitor"
	} else if conv.TenantID != 0 && conv.TenantID != actor.agentTenant {
		return nil, 0, "forbidden"
	}
	seq, err := s.Store.MarkDelivered(conv, receiver, p.Seq)
	if err != nil {
		return nil, 0, err.Error()
	}
	payload := gin.H{
		"type": realtime.TypeMessageDelivered,
		"id":   realtime.NextEventID(time.Now()),
		"payload": gin.H{
			"conversation_public_id":     pid,
			"receiver":                   receiver,
			"seq":                        seq,
			"agent_last_delivered_seq":   conv.AgentLastDeliveredSeq,
			"visitor_last_delivered_seq": conv.VisitorLastDeliveredSeq,
		},
	}
	s.publishDirectedConvEvent(conv, payload)
	return gin.H{
		"conversation_public_id":     pid,
		"receiver":                   receiver,
		"seq":                        seq,
		"agent_last_delivered_seq":   conv.AgentLastDeliveredSeq,
		"visitor_last_delivered_seq": conv.VisitorLastDeliveredSeq,
	}, seq, ""
}

// EditMessage handles PUT /api/v1/im/conversations/:public_id/messages/:id —
// allows the original sender (visitor or agent) to edit a text message within the 5-minute edit window.
func (s *Server) EditMessage(c *gin.Context) {
	conv, err := s.Store.GetConversationByPublicID(c.Param("public_id"))
	if err != nil {
		Fail(c, http.StatusNotFound, "conversation not found")
		return
	}
	msgID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || msgID == 0 {
		Fail(c, http.StatusBadRequest, "invalid message id")
		return
	}
	var req struct {
		Text    string         `json:"text"`
		Content map[string]any `json:"content"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" && req.Content != nil {
		if t, ok := req.Content["text"].(string); ok {
			text = strings.TrimSpace(t)
		}
	}
	if text == "" {
		Fail(c, http.StatusBadRequest, "text is required")
		return
	}

	var senderType string
	var senderID uint64
	if tok := bearer(c); tok != "" {
		if g, gerr := authjwt.ParseGuest(s.Secret, tok); gerr == nil {
			if g.VisitorID != conv.VisitorID {
				Fail(c, http.StatusForbidden, "not your conversation")
				return
			}
			if s.visitorBanned(g.VisitorID) {
				Fail(c, http.StatusForbidden, "您已被限制发言")
				return
			}
			senderType = "visitor"
			senderID = g.VisitorID
		}
	}
	if senderType == "" {
		agent, ok := s.requireAgent(c)
		if !ok {
			return
		}
		if conv.TenantID != 0 && conv.TenantID != agent.TenantID {
			Fail(c, http.StatusForbidden, "conversation not in your tenant")
			return
		}
		senderType = "agent"
		senderID = agent.UserID
	}

	// Preserve extra content keys when provided, applying sensitive words filter to public edits.
	contentMap := map[string]any{"text": text}
	if req.Content != nil {
		for k, v := range req.Content {
			contentMap[k] = v
		}
		contentMap["text"] = text
	}
	masked, blocked := s.applySensitive(conv.TenantID, text)
	if blocked {
		Fail(c, http.StatusBadRequest, sensitiveBlockedMsg)
		return
	}
	contentMap["text"] = masked

	m, err := s.Store.EditMessage(conv.ID, msgID, senderType, senderID, store.JSONText(contentMap))
	if err != nil {
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}
	s.writePipeline().OnMessageMutated(c.Request.Context(), conv.ID, m)
	s.writePipeline().EmitMessageUpdated(c.Request.Context(), conv, m)
	ev := gin.H{
		"type": realtime.TypeMessageEdited,
		"id":   realtime.NextEventID(time.Now()),
		"payload": gin.H{
			"conversation_public_id": conv.PublicID.String(),
			"message":                m,
		},
	}
	if m.Visibility == "internal" {
		s.publishInternalMessage(conv, ev)
	} else {
		s.publishDirectedConvEvent(conv, ev)
	}
	OK(c, m)
}

// ToggleMessageReaction handles POST /api/v1/im/conversations/:public_id/messages/:id/reactions —
// toggles an emoji reaction for the authenticated visitor or agent.
func (s *Server) ToggleMessageReaction(c *gin.Context) {
	conv, err := s.Store.GetConversationByPublicID(c.Param("public_id"))
	if err != nil {
		Fail(c, http.StatusNotFound, "conversation not found")
		return
	}
	msgID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || msgID == 0 {
		Fail(c, http.StatusBadRequest, "invalid message id")
		return
	}
	var req struct {
		Emoji string `json:"emoji"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Emoji) == "" {
		Fail(c, http.StatusBadRequest, "emoji is required")
		return
	}

	var actorKey string
	var isGuest bool
	if tok := bearer(c); tok != "" {
		if g, gerr := authjwt.ParseGuest(s.Secret, tok); gerr == nil {
			if g.VisitorID != conv.VisitorID {
				Fail(c, http.StatusForbidden, "not your conversation")
				return
			}
			isGuest = true
			actorKey = "visitor:" + strconv.FormatUint(g.VisitorID, 10)
		}
	}
	if actorKey == "" {
		agent, ok := s.requireAgent(c)
		if !ok {
			return
		}
		if conv.TenantID != 0 && conv.TenantID != agent.TenantID {
			Fail(c, http.StatusForbidden, "conversation not in your tenant")
			return
		}
		actorKey = "agent:" + strconv.FormatUint(agent.UserID, 10)
	}

	// Enforce internal-note isolation before mutating: visitors cannot react to internal notes.
	if isGuest {
		var vis string
		if err := s.Store.DB().Model(&model.Message{}).
			Select("visibility").
			Where("id = ? AND conversation_id = ?", msgID, conv.ID).
			Scan(&vis).Error; err != nil {
			Fail(c, http.StatusNotFound, "message not found")
			return
		}
		if vis == "internal" {
			Fail(c, http.StatusForbidden, "forbidden")
			return
		}
	}

	m, added, err := s.Store.ToggleReaction(conv.ID, msgID, actorKey, req.Emoji)
	if err != nil {
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}
	s.writePipeline().OnMessageMutated(c.Request.Context(), conv.ID, m)
	s.writePipeline().EmitMessageUpdated(c.Request.Context(), conv, m)
	ev := gin.H{
		"type": realtime.TypeMessageReaction,
		"id":   realtime.NextEventID(time.Now()),
		"payload": gin.H{
			"conversation_public_id": conv.PublicID.String(),
			"message_id":             m.ID,
			"seq":                    m.Seq,
			"emoji":                  strings.TrimSpace(req.Emoji),
			"actor":                  actorKey,
			"added":                  added,
			"reactions":              store.ParseReactions(m.Reactions),
			"message":                m,
		},
	}
	if m.Visibility == "internal" {
		s.publishInternalMessage(conv, ev)
	} else {
		s.publishDirectedConvEvent(conv, ev)
	}
	OK(c, gin.H{
		"message":   m,
		"added":     added,
		"reactions": store.ParseReactions(m.Reactions),
	})
}

// MarkConversationDelivered handles POST /api/v1/im/conversations/:public_id/delivered —
// advances delivery receipts for either visitor or agent and broadcasts `message.delivered`.
func (s *Server) MarkConversationDelivered(c *gin.Context) {
	pid := c.Param("public_id")
	var req struct {
		Seq int64 `json:"seq"`
	}
	_ = c.ShouldBindJSON(&req)

	var actor realtimeActor
	if tok := bearer(c); tok != "" {
		if g, gerr := authjwt.ParseGuest(s.Secret, tok); gerr == nil {
			actor = realtimeActor{isGuest: true, visitorID: g.VisitorID, siteID: g.SiteID}
		}
	}
	if !actor.isGuest {
		agent, ok := s.requireAgent(c)
		if !ok {
			return
		}
		actor = realtimeActor{
			isGuest:      false,
			agentID:      agent.UserID,
			agentTenant:  agent.TenantID,
			isSupervisor: agent.IsSupervisor || agent.PlatformAdmin,
		}
	}
	res, _, errMsg := s.executeRealtimeDelivered(actor, wsDeliveredPayload{
		ConversationPublicID: pid,
		Seq:                  req.Seq,
	})
	if errMsg != "" {
		switch errMsg {
		case "conversation not found":
			Fail(c, http.StatusNotFound, errMsg)
		case "forbidden":
			Fail(c, http.StatusForbidden, errMsg)
		default:
			Fail(c, http.StatusBadRequest, errMsg)
		}
		return
	}
	OK(c, res)
}

// ResolveCell handles GET /api/v1/im/routing/cell?app_key=...&tenant_id=... —
// allows SDK / Widget / MiniProgram clients to discover a mega-tenant's dedicated IM Cell
// and edge transport endpoint without hardcoding region URLs.
func (s *Server) ResolveCell(c *gin.Context) {
	appKey := strings.TrimSpace(c.Query("app_key"))
	var tenantID uint64
	if rawTID := strings.TrimSpace(c.Query("tenant_id")); rawTID != "" {
		if parsed, err := strconv.ParseUint(rawTID, 10, 64); err == nil {
			tenantID = parsed
		}
	}
	if appKey != "" && s.Store != nil {
		if site, err := s.Store.GetSiteByAppKey(appKey); err == nil && site != nil && site.TenantID > 0 {
			tenantID = site.TenantID
		}
	}
	route := s.cellDirectory().Resolve(tenantID, appKey)
	transport := edge.ModeEmbedded
	edgeEndpoint := route.WSEndpoint
	if edgeEndpoint == "" {
		edgeEndpoint = "/im/ws"
	}
	if s.Centrifugo != nil && s.edgePublisher().Mode() != edge.ModeEmbedded {
		transport = edge.ModeCentrifugo
		if route.CentrifugoEndpoint != "" {
			edgeEndpoint = route.CentrifugoEndpoint
		} else {
			edgeEndpoint = s.Centrifugo.PublicEndpoint()
		}
	} else if route.CentrifugoEndpoint != "" {
		transport = edge.ModeCentrifugo
		edgeEndpoint = route.CentrifugoEndpoint
	}
	OK(c, gin.H{
		"cell_id":             route.CellID,
		"region":              route.Region,
		"api_base":            route.APIBase,
		"ws_endpoint":         route.WSEndpoint,
		"centrifugo_endpoint": route.CentrifugoEndpoint,
		"transport":           transport,
		"endpoint":            edgeEndpoint,
	})
}
