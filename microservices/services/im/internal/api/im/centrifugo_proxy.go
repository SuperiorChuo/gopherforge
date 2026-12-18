package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/im/internal/edge"
	"github.com/go-admin-kit/services/im/internal/model"
	"github.com/go-admin-kit/services/im/internal/realtime"
	"github.com/go-admin-kit/services/im/internal/store/im"
)

const centrifugoProxyHeader = "X-IM-Proxy-Token"

// requireCentrifugoProxy enforces constant-time shared token verification for Centrifugo
// internal proxy callbacks (fail-closed when IM_CENTRIFUGO_PROXY_TOKEN is unset).
func (s *Server) requireCentrifugoProxy(c *gin.Context) bool {
	expected := strings.TrimSpace(s.CentrifugoProxyToken)
	if expected == "" {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"code": 503, "message": "centrifugo proxy disabled"}})
		return false
	}
	got := strings.TrimSpace(c.GetHeader(centrifugoProxyHeader))
	if len(got) != len(expected) || subtle.ConstantTimeCompare([]byte(got), []byte(expected)) != 1 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": gin.H{"code": 401, "message": "unauthorized proxy"}})
		return false
	}
	return true
}

type realtimeActor struct {
	isGuest      bool
	visitorID    uint64
	siteID       uint64
	agentID      uint64
	agentTenant  uint64
	isSupervisor bool
}

func actorFromCentrifugo(user string, rawInfo json.RawMessage) (realtimeActor, bool) {
	var info edge.ClientInfo
	if len(rawInfo) > 0 {
		_ = json.Unmarshal(rawInfo, &info)
	}
	role, scopeID, uid, ok := edge.ParseSubject(user)
	if !ok {
		return realtimeActor{}, false
	}
	if role == realtime.RoleVisitor {
		return realtimeActor{
			isGuest:   true,
			visitorID: uid,
			siteID:    scopeID,
		}, true
	}
	tid := scopeID
	if tid == 0 {
		tid = 1
	}
	return realtimeActor{
		isGuest:      false,
		agentID:      uid,
		agentTenant:  tid,
		isSupervisor: info.Supervisor,
	}, true
}

// executeRealtimeSync runs paginated, visibility-filtered message catch-up for both /im/ws and Centrifugo RPC.
func (s *Server) executeRealtimeSync(actor realtimeActor, p wsSyncPayload) (gin.H, int64, string) {
	rtMetrics := realtime.DefaultMetrics()
	pid := strings.TrimSpace(p.ConversationPublicID)
	if pid == "" {
		rtMetrics.RecordSync(false, 0)
		return nil, 0, "conversation_public_id is required"
	}
	conv, err := s.Store.GetConversationByPublicID(pid)
	if err != nil {
		rtMetrics.RecordSync(false, 0)
		return nil, 0, "conversation not found"
	}
	if actor.isGuest && conv.VisitorID != actor.visitorID {
		rtMetrics.RecordSync(false, 0)
		return nil, 0, "forbidden"
	}
	if !actor.isGuest && conv.TenantID != 0 && conv.TenantID != actor.agentTenant {
		rtMetrics.RecordSync(false, 0)
		return nil, 0, "forbidden"
	}
	limit := p.Limit
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	afterSeq := p.AfterSeq
	if afterSeq < 0 {
		afterSeq = 0
	}
	msgs, hasMore, err := s.writePipeline().SyncMessagesAfterPage(context.Background(), conv.ID, afterSeq, limit, !actor.isGuest)
	if err != nil {
		rtMetrics.RecordSync(false, 0)
		return nil, 0, "sync failed"
	}
	lastSeq := conv.LastSeq
	if len(msgs) > 0 && msgs[len(msgs)-1].Seq > lastSeq {
		lastSeq = msgs[len(msgs)-1].Seq
	}
	rtMetrics.RecordSync(true, len(msgs))
	return gin.H{
		"conversation_public_id": pid,
		"after_seq":              afterSeq,
		"messages":               msgs,
		"has_more":               hasMore,
		"last_seq":               lastSeq,
		"status":                     conv.Status,
		"agent_last_read_seq":        conv.AgentLastReadSeq,
		"visitor_last_read_seq":      conv.VisitorLastReadSeq,
		"agent_last_delivered_seq":   conv.AgentLastDeliveredSeq,
		"visitor_last_delivered_seq": conv.VisitorLastDeliveredSeq,
	}, lastSeq, ""
}

// executeRealtimeSend runs idempotent message send + broadcast + bot trigger for both /im/ws and Centrifugo RPC.
func (s *Server) executeRealtimeSend(actor realtimeActor, p wsSendPayload) (gin.H, int64, string) {
	sendStart := time.Now()
	rtMetrics := realtime.DefaultMetrics()
	pid := strings.TrimSpace(p.ConversationPublicID)
	if pid == "" || p.Content == nil {
		return nil, 0, "bad payload"
	}
	if p.MsgType == "" {
		p.MsgType = "text"
	}
	conv, err := s.Store.GetConversationByPublicID(pid)
	if err != nil {
		return nil, 0, "conversation not found"
	}
	var senderType string
	var senderID uint64
	visibility := "public"
	if actor.isGuest {
		if conv.VisitorID != actor.visitorID {
			return nil, 0, "forbidden"
		}
		if !s.allowVisitorWS(actor.visitorID) {
			return nil, 0, "rate limited"
		}
		if s.visitorBanned(actor.visitorID) {
			return nil, 0, "您已被限制发言"
		}
		senderType = "visitor"
		senderID = actor.visitorID
	} else {
		if conv.TenantID != 0 && conv.TenantID != actor.agentTenant {
			return nil, 0, "forbidden"
		}
		senderType = "agent"
		senderID = actor.agentID
		if strings.EqualFold(strings.TrimSpace(p.Visibility), "internal") || p.MsgType == "internal_note" {
			visibility = "internal"
			if p.MsgType == "internal_note" {
				p.MsgType = "text"
			}
		}
		if visibility != "internal" && (conv.Status == "queued" || conv.AgentUserID == nil) {
			_ = s.Store.AssignConversation(conv, actor.agentID)
		}
	}
	if p.MsgType == "card" {
		if err := sanitizeCardContent(p.Content); err != nil {
			return nil, 0, err.Error()
		}
	}
	if !s.allowTenantMessage(context.Background(), conv.TenantID) {
		return nil, 0, tenantMsgQuotaExceededMsg
	}
	var clientID *string
	if p.ClientMsgID != "" {
		clientID = &p.ClientMsgID
	}
	if p.MsgType == "text" && visibility != "internal" {
		if t, ok := p.Content["text"].(string); ok {
			masked, blocked := s.applySensitive(conv.TenantID, t)
			if blocked {
				return nil, 0, sensitiveBlockedMsg
			}
			p.Content["text"] = masked
		}
	}
	m := &model.Message{
		ConversationID: conv.ID,
		ClientMsgID:    clientID,
		SenderType:     senderType,
		SenderID:       &senderID,
		MsgType:        p.MsgType,
		Visibility:     visibility,
		ReplyToSeq:     p.ReplyToSeq,
		Content:        store.JSONText(p.Content),
	}
	if err := s.writePipeline().PersistMessage(context.Background(), conv, m); err != nil {
		return nil, 0, err.Error()
	}
	if m.Replayed {
		rtMetrics.RecordDeliveryLatency(time.Since(sendStart))
		return gin.H{
			"client_msg_id": p.ClientMsgID,
			"seq":           m.Seq,
			"id":            m.ID,
			"created_at":    m.CreatedAt,
			"replayed":      true,
		}, m.Seq, ""
	}
	if visibility != "internal" {
		if senderType == "agent" {
			s.Store.MarkFirstAgentReply(conv.ID, m.CreatedAt)
		}
		if _, err := s.Store.MarkRead(conv, senderType, m.Seq); err == nil {
			s.publishRead(conv, senderType, m.Seq)
		}
		conv.LastSeq = m.Seq
		conv.LastMessageAt = &m.CreatedAt
		conv.LastMessagePreview = store.MessagePreview(m)
	} else {
		conv.LastSeq = m.Seq
	}
	outMsg := gin.H{
		"type": realtime.TypeMessageNew,
		"payload": gin.H{
			"message":                m,
			"conversation_public_id": pid,
		},
	}
	if visibility == "internal" {
		s.publishInternalMessage(conv, outMsg)
	} else {
		s.edgePublisher().PublishConv(pid, outMsg)
		s.PublishConversationPatch(conv, false)
	}
	if senderType == "agent" && len(p.MentionAgentIDs) > 0 {
		s.publishAgentMentions(conv, m, p.MentionAgentIDs, senderID)
	}
	s.SupervisorAgg.RecordMessage(conv.TenantID, senderType)
	if visibility != "internal" {
		if senderType == "visitor" && conv.AgentUserID != nil && *conv.AgentUserID > 0 {
			s.dispatchOfflinePushAsync(conv, m, "agent", *conv.AgentUserID, "新访客消息")
		} else if senderType == "agent" {
			s.dispatchOfflinePushAsync(conv, m, "visitor", conv.VisitorID, "客服新回复")
			s.relayOmnichannelReplyAsync(conv, m)
		}
	}
	rtMetrics.RecordDeliveryLatency(time.Since(sendStart))
	if senderType == "visitor" {
		s.afterVisitorMessage(conv, m)
	}
	return gin.H{
		"client_msg_id": p.ClientMsgID,
		"seq":           m.Seq,
		"id":            m.ID,
		"created_at":    m.CreatedAt,
		"message":       m,
	}, m.Seq, ""
}

// POST /internal/im/centrifugo/connect
// Verifies a single-use IM WS ticket (when Centrifugo uses connect proxy instead of direct JWT)
// and registers agent presence across edge nodes.
func (s *Server) CentrifugoConnectProxy(c *gin.Context) {
	if !s.requireCentrifugoProxy(c) {
		return
	}
	var req struct {
		Client string          `json:"client"`
		Data   json.RawMessage `json:"data"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 100, "message": "bad connect request"}})
		return
	}
	var payload struct {
		Ticket string `json:"ticket"`
	}
	_ = json.Unmarshal(req.Data, &payload)
	ticket := strings.TrimSpace(payload.Ticket)
	if ticket == "" {
		c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 101, "message": "missing ticket"}})
		return
	}

	ttl := 15 * time.Minute
	if s.Centrifugo != nil {
		ttl = s.Centrifugo.TokenTTL()
	}

	if claims, err := s.wsTicketStore().Consume(s.Secret, imWSTicketScope, ticket); err == nil {
		if s.Quotas != nil && req.Client != "" {
			if !s.Quotas.AcquireConnection(c.Request.Context(), claims.TenantID, "cent:"+req.Client) {
				c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 429, "message": "tenant connection quota exceeded"}})
				return
			}
		}
		info := edge.ClientInfo{
			Role:       realtime.RoleAgent,
			TenantID:   claims.TenantID,
			UserID:     claims.UserID,
			Username:   claims.Username,
			Supervisor: claims.Supervisor,
		}
		skills := s.agentSkillGroupsForTenant(claims.TenantID, claims.UserID)
		channels := edge.AgentServerChannels(claims.TenantID, claims.UserID, skills, claims.Supervisor)
		if req.Client != "" {
			s.agentConnTracker().ConnectWithID(c.Request.Context(), claims.UserID, "cent:"+req.Client)
		}
		c.JSON(http.StatusOK, gin.H{
			"result": gin.H{
				"user":      edge.SubjectForClient(info),
				"info":      info,
				"channels":  channels,
				"expire_at": time.Now().Add(ttl).Unix(),
			},
		})
		return
	}
	if vClaims, err := s.wsTicketStore().Consume(s.Secret, imVisitorWSTicketScope, ticket); err == nil {
		if s.visitorBanned(vClaims.UserID) {
			c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 103, "message": "visitor banned"}})
			return
		}
		if s.Quotas != nil && req.Client != "" {
			tid := s.tenantIDForSite(vClaims.TenantID)
			if !s.Quotas.AcquireConnection(c.Request.Context(), tid, "cent:"+req.Client) {
				c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 429, "message": "tenant connection quota exceeded"}})
				return
			}
		}
		info := edge.ClientInfo{
			Role:   realtime.RoleVisitor,
			SiteID: vClaims.TenantID,
			UserID: vClaims.UserID,
		}
		c.JSON(http.StatusOK, gin.H{
			"result": gin.H{
				"user":      edge.SubjectForClient(info),
				"info":      info,
				"expire_at": time.Now().Add(ttl).Unix(),
			},
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 101, "message": "invalid ticket"}})
}

// POST /internal/im/centrifugo/subscribe
// Enforces strict channel ACL on every client subscription request forwarded by Centrifugo.
func (s *Server) CentrifugoSubscribeProxy(c *gin.Context) {
	if !s.requireCentrifugoProxy(c) {
		return
	}
	var req struct {
		Client  string          `json:"client"`
		User    string          `json:"user"`
		Channel string          `json:"channel"`
		Info    json.RawMessage `json:"info"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 100, "message": "bad subscribe request"}})
		return
	}
	actor, ok := actorFromCentrifugo(req.User, req.Info)
	if !ok {
		c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 103, "message": "permission denied"}})
		return
	}
	ch := strings.TrimSpace(req.Channel)

	// Conversation channels: im:conv:<pid> and im:conv:<pid>:internal
	if strings.HasPrefix(ch, "im:conv:") {
		rest := strings.TrimPrefix(ch, "im:conv:")
		isInternal := strings.HasSuffix(rest, ":internal")
		pid := strings.TrimSuffix(rest, ":internal")
		if pid == "" || strings.Contains(pid, ":") {
			c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 103, "message": "invalid conversation channel"}})
			return
		}
		if isInternal && actor.isGuest {
			c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 103, "message": "permission denied"}})
			return
		}
		conv, err := s.Store.GetConversationByPublicID(pid)
		if err != nil {
			c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 103, "message": "conversation not found"}})
			return
		}
		if actor.isGuest {
			if conv.VisitorID != actor.visitorID || s.visitorBanned(actor.visitorID) {
				c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 103, "message": "permission denied"}})
				return
			}
			c.JSON(http.StatusOK, gin.H{"result": gin.H{}})
			return
		}
		if conv.TenantID != 0 && conv.TenantID != actor.agentTenant {
			c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 103, "message": "permission denied"}})
			return
		}
		c.JSON(http.StatusOK, gin.H{"result": gin.H{}})
		return
	}

	// All remaining namespaces are strictly agent-only.
	if actor.isGuest {
		c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 103, "message": "permission denied"}})
		return
	}
	switch {
	case strings.HasPrefix(ch, "im:tenant:"):
		tid, err := strconv.ParseUint(strings.TrimPrefix(ch, "im:tenant:"), 10, 64)
		if err == nil && tid == actor.agentTenant {
			c.JSON(http.StatusOK, gin.H{"result": gin.H{}})
			return
		}
	case strings.HasPrefix(ch, "im:agent:"):
		parts := strings.Split(strings.TrimPrefix(ch, "im:agent:"), ":")
		if len(parts) == 2 {
			tid, e1 := strconv.ParseUint(parts[0], 10, 64)
			uid, e2 := strconv.ParseUint(parts[1], 10, 64)
			if e1 == nil && e2 == nil && tid == actor.agentTenant && uid == actor.agentID {
				c.JSON(http.StatusOK, gin.H{"result": gin.H{}})
				return
			}
		}
	case strings.HasPrefix(ch, "im:queue:"):
		parts := strings.Split(strings.TrimPrefix(ch, "im:queue:"), ":")
		if len(parts) == 2 {
			tid, e1 := strconv.ParseUint(parts[0], 10, 64)
			sgid, e2 := strconv.ParseUint(parts[1], 10, 64)
			if e1 == nil && e2 == nil && tid == actor.agentTenant {
				if sgid == 0 || actor.isSupervisor {
					c.JSON(http.StatusOK, gin.H{"result": gin.H{}})
					return
				}
				for _, allowedSG := range s.agentSkillGroupsForTenant(actor.agentTenant, actor.agentID) {
					if allowedSG == sgid {
						c.JSON(http.StatusOK, gin.H{"result": gin.H{}})
						return
					}
				}
			}
		}
	case strings.HasPrefix(ch, "im:sup:"):
		tid, err := strconv.ParseUint(strings.TrimPrefix(ch, "im:sup:"), 10, 64)
		if err == nil && tid == actor.agentTenant && actor.isSupervisor {
			c.JSON(http.StatusOK, gin.H{"result": gin.H{}})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 103, "message": "permission denied"}})
}

// POST /internal/im/centrifugo/rpc
// Handles client->server commands (message.send, sync, typing) proxied from Centrifugo.
func (s *Server) CentrifugoRPCProxy(c *gin.Context) {
	if !s.requireCentrifugoProxy(c) {
		return
	}
	var req struct {
		Client string          `json:"client"`
		User   string          `json:"user"`
		Method string          `json:"method"`
		Data   json.RawMessage `json:"data"`
		Info   json.RawMessage `json:"info"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 100, "message": "bad rpc request"}})
		return
	}
	actor, ok := actorFromCentrifugo(req.User, req.Info)
	if !ok {
		c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 103, "message": "permission denied"}})
		return
	}
	if !actor.isGuest && req.Client != "" {
		s.agentConnTracker().Heartbeat(c.Request.Context(), actor.agentID, "cent:"+req.Client)
	}

	switch strings.TrimSpace(req.Method) {
	case realtime.TypeMessageSend:
		var p wsSendPayload
		if err := json.Unmarshal(req.Data, &p); err != nil {
			c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 400, "message": "bad payload"}})
			return
		}
		ackData, _, errMsg := s.executeRealtimeSend(actor, p)
		if errMsg != "" {
			c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": rpcErrorCode(errMsg), "message": errMsg}})
			return
		}
		c.JSON(http.StatusOK, gin.H{"result": gin.H{"data": ackData}})

	case realtime.TypeSync:
		var p wsSyncPayload
		if err := json.Unmarshal(req.Data, &p); err != nil {
			c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 400, "message": "bad payload"}})
			return
		}
		syncData, _, errMsg := s.executeRealtimeSync(actor, p)
		if errMsg != "" {
			c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": rpcErrorCode(errMsg), "message": errMsg}})
			return
		}
		c.JSON(http.StatusOK, gin.H{"result": gin.H{"data": syncData}})

	case realtime.TypeTyping:
		var p wsTypingPayload
		if err := json.Unmarshal(req.Data, &p); err != nil || strings.TrimSpace(p.ConversationPublicID) == "" {
			c.JSON(http.StatusOK, gin.H{"result": gin.H{"data": gin.H{"ok": false}}})
			return
		}
		pid := strings.TrimSpace(p.ConversationPublicID)
		conv, err := s.Store.GetConversationByPublicID(pid)
		if err != nil {
			c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 404, "message": "conversation not found"}})
			return
		}
		if actor.isGuest {
			if conv.VisitorID != actor.visitorID {
				c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 103, "message": "forbidden"}})
				return
			}
			preview := strings.TrimSpace(p.Preview)
			if r := []rune(preview); len(r) > 120 {
				preview = string(r[:120]) + "…"
			}
			s.publishVisitorTyping(wsConvAuth{
				tenantID:     conv.TenantID,
				visitorID:    conv.VisitorID,
				agentUserID:  agentUserIDValue(conv.AgentUserID),
				skillGroupID: skillGroupIDValue(conv.SkillGroupID),
			}, pid, p.Typing, preview)
		} else {
			if conv.TenantID != 0 && conv.TenantID != actor.agentTenant {
				c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 103, "message": "forbidden"}})
				return
			}
			s.edgePublisher().PublishConv(pid, gin.H{
				"type": realtime.TypeTyping,
				"payload": gin.H{
					"conversation_public_id": pid,
					"sender":                 "agent",
					"typing":                 p.Typing,
				},
			})
		}
		c.JSON(http.StatusOK, gin.H{"result": gin.H{"data": gin.H{"ok": true}}})

	case realtime.TypeMessageDelivered:
		var p wsDeliveredPayload
		if err := json.Unmarshal(req.Data, &p); err != nil {
			c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 400, "message": "bad payload"}})
			return
		}
		res, _, errMsg := s.executeRealtimeDelivered(actor, p)
		if errMsg != "" {
			c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": rpcErrorCode(errMsg), "message": errMsg}})
			return
		}
		c.JSON(http.StatusOK, gin.H{"result": gin.H{"data": res}})

	case realtime.TypeCallInvite, realtime.TypeCallAccept, realtime.TypeCallReject, realtime.TypeCallHangup, realtime.TypeCallSignal:
		var p wsCallPayload
		if err := json.Unmarshal(req.Data, &p); err != nil {
			c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 400, "message": "bad payload"}})
			return
		}
		res, errMsg := s.executeRealtimeCall(actor, strings.TrimSpace(req.Method), p)
		if errMsg != "" {
			c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": rpcErrorCode(errMsg), "message": errMsg}})
			return
		}
		c.JSON(http.StatusOK, gin.H{"result": gin.H{"data": res}})

	default:
		c.JSON(http.StatusOK, gin.H{"error": gin.H{"code": 108, "message": "method not found"}})
	}
}

// POST /internal/im/centrifugo/disconnect
// Tracks agent edge disconnects across Centrifugo nodes and marks offline only when the last tab closes.
func (s *Server) CentrifugoDisconnectProxy(c *gin.Context) {
	if !s.requireCentrifugoProxy(c) {
		return
	}
	var req struct {
		Client string          `json:"client"`
		User   string          `json:"user"`
		Info   json.RawMessage `json:"info"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, gin.H{"result": gin.H{}})
		return
	}
	actor, ok := actorFromCentrifugo(req.User, req.Info)
	if ok && req.Client != "" {
		if s.Quotas != nil {
			tid := actor.agentTenant
			if actor.isGuest {
				tid = s.tenantIDForSite(actor.siteID)
			}
			s.Quotas.ReleaseConnection(context.Background(), tid, "cent:"+req.Client)
		}
		if !actor.isGuest {
			if s.agentConnTracker().Disconnect(context.Background(), actor.agentID, "cent:"+req.Client) {
				if changed, err := s.Store.MarkAgentOfflineIfOnline(actor.agentID); err == nil && changed {
					s.edgePublisher().PublishTenant(actor.agentTenant, gin.H{
						"type":    realtime.TypePresenceUpdated,
						"payload": gin.H{"agent_user_id": actor.agentID, "status": "offline"},
					})
				}
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"result": gin.H{}})
}

func rpcErrorCode(msg string) int {
	switch msg {
	case "forbidden":
		return 103
	case "conversation not found":
		return 104
	case "rate limited", tenantMsgQuotaExceededMsg:
		return 429
	default:
		return 400
	}
}
