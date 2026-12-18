package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/im/internal/authjwt"
	"github.com/go-admin-kit/services/im/internal/enterprise"
	"github.com/go-admin-kit/services/im/internal/model"
	"github.com/go-admin-kit/services/im/internal/realtime"
	"github.com/go-admin-kit/services/im/internal/store/im"
	"github.com/google/uuid"
)

// ---------- 1. Offline Mobile Push (APNs / FCM / Harmony / Unified Push Webhook) ----------

// RegisterPushDevice handles POST /api/v1/im/push/devices —
// registers or refreshes a mobile push token for the authenticated visitor or agent.
func (s *Server) RegisterPushDevice(c *gin.Context) {
	var req struct {
		Platform    string `json:"platform"`
		DeviceToken string `json:"device_token"`
		BundleID    string `json:"bundle_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	var dev model.PushDevice
	dev.Platform = req.Platform
	dev.DeviceToken = req.DeviceToken
	dev.BundleID = strings.TrimSpace(req.BundleID)

	if tok := bearer(c); tok != "" {
		if g, err := authjwt.ParseGuest(s.Secret, tok); err == nil {
			dev.ActorType = "visitor"
			dev.ActorID = g.VisitorID
			dev.TenantID = s.tenantIDForSite(g.SiteID)
		}
	}
	if dev.ActorType == "" {
		agent, ok := s.requireAgent(c)
		if !ok {
			return
		}
		dev.ActorType = "agent"
		dev.ActorID = agent.UserID
		dev.TenantID = agent.TenantID
	}
	if err := s.Store.UpsertPushDevice(&dev); err != nil {
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}
	OK(c, dev)
}

// UnregisterPushDevice handles DELETE /api/v1/im/push/devices/:token.
func (s *Server) UnregisterPushDevice(c *gin.Context) {
	token := strings.TrimSpace(c.Param("token"))
	if token == "" {
		Fail(c, http.StatusBadRequest, "token is required")
		return
	}
	var actorType string
	var actorID uint64
	if tok := bearer(c); tok != "" {
		if g, err := authjwt.ParseGuest(s.Secret, tok); err == nil {
			actorType = "visitor"
			actorID = g.VisitorID
		}
	}
	if actorType == "" {
		agent, ok := s.requireAgent(c)
		if !ok {
			return
		}
		actorType = "agent"
		actorID = agent.UserID
	}
	if err := s.Store.DeletePushDevice(actorType, actorID, token); err != nil {
		Fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	OK(c, gin.H{"deleted": true})
}

// dispatchOfflinePushAsync triggers non-blocking mobile push delivery when the recipient
// appears offline (agent has no active WS/Centrifugo tab, or visitor has registered push devices).
func (s *Server) dispatchOfflinePushAsync(conv *model.Conversation, msg *model.Message, targetType string, targetID uint64, title string) {
	if s.Push == nil || !s.Push.Enabled() || conv == nil || msg == nil || targetID == 0 {
		return
	}
	if targetType == "agent" && s.agentConnTracker().ActiveCount(context.Background(), targetID) > 0 {
		return
	}
	sem := s.notifySemaphore()
	if !acquireSem(sem, 10*time.Millisecond) {
		return
	}
	preview := store.MessagePreview(msg)
	payload := enterprise.PushPayload{
		TenantID:             conv.TenantID,
		ConversationPublicID: conv.PublicID.String(),
		Seq:                  msg.Seq,
		Title:                title,
		Body:                 preview,
		Data: map[string]any{
			"conversation_public_id": conv.PublicID.String(),
			"message_id":             msg.ID,
			"seq":                    msg.Seq,
			"sender_type":            msg.SenderType,
		},
	}
	go func() {
		defer func() { <-sem }()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		devices, err := s.Store.ListPushDevices(targetType, targetID)
		if err != nil || len(devices) == 0 {
			return
		}
		s.Push.DispatchToDevices(ctx, devices, payload)
	}()
}

// ---------- 2. Omnichannel Inbound Webhook & Outbound Reply Relay ----------

// OmnichannelWebhook handles POST /api/v1/im/channels/:channel/webhook?app_key=... —
// ingests WeCom / WeChat MP / DingTalk / Feishu / Generic Webhook messages verified by HMAC-SHA256
// using the target site's AppSecret, creates/resumes the conversation, broadcasts to agents, and triggers AI bot.
func (s *Server) OmnichannelWebhook(c *gin.Context) {
	channel := c.Param("channel")
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 256*1024))
	if err != nil {
		Fail(c, http.StatusBadRequest, "failed to read body")
		return
	}
	parsed, err := enterprise.ParseOmnichannelInbound(channel, body)
	if err != nil {
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}
	appKey := strings.TrimSpace(c.Query("app_key"))
	if appKey == "" {
		appKey = parsed.AppKey
	}
	if appKey == "" {
		appKey = "demo"
	}
	site, err := s.Store.GetSiteByAppKey(appKey)
	if err != nil {
		Fail(c, http.StatusNotFound, "site not found")
		return
	}
	sig := strings.TrimSpace(c.GetHeader("X-IM-Signature"))
	ts := strings.TrimSpace(c.GetHeader("X-IM-Timestamp"))
	if !enterprise.VerifyOmnichannelSignature(site.AppSecret, ts, sig, body) {
		Fail(c, http.StatusUnauthorized, "invalid channel signature")
		return
	}
	if !s.allowTenantMessage(c.Request.Context(), site.TenantID) {
		Fail(c, http.StatusTooManyRequests, tenantMsgQuotaExceededMsg)
		return
	}

	guestKey := parsed.Channel + ":" + parsed.ExternalUserID
	visitor, err := s.Store.UpsertVisitor(site.ID, guestKey, parsed.DisplayName)
	if err != nil {
		Fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if visitor.Banned {
		Fail(c, http.StatusForbidden, "visitor banned")
		return
	}

	// Reuse existing open conversation or open a new one tagged with the external channel.
	ctxJSON := store.JSONText(map[string]any{
		"channel":          parsed.Channel,
		"external_user_id": parsed.ExternalUserID,
	})
	conv, err := s.Store.EnsureOpenConversation(site.TenantID, site.ID, visitor.ID, parsed.Channel, ctxJSON, site.DefaultSkillGroupID, site.BotEnabled)
	if err != nil {
		Fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	createdNew := conv.LastSeq == 0

	contentMap := map[string]any{}
	switch parsed.MsgType {
	case "image", "file":
		contentMap["url"] = parsed.MediaURL
		if parsed.Text != "" {
			contentMap["name"] = parsed.Text
		}
	default:
		masked, blocked := s.applySensitive(conv.TenantID, parsed.Text)
		if blocked {
			Fail(c, http.StatusBadRequest, sensitiveBlockedMsg)
			return
		}
		contentMap["text"] = masked
	}

	var clientID *string
	if parsed.ExternalMsgID != "" {
		cid := parsed.Channel + ":" + parsed.ExternalMsgID
		clientID = &cid
	}
	msg := &model.Message{
		ConversationID: conv.ID,
		ClientMsgID:    clientID,
		SenderType:     "visitor",
		SenderID:       &visitor.ID,
		MsgType:        parsed.MsgType,
		Visibility:     "public",
		Content:        store.JSONText(contentMap),
	}
	if err := s.writePipeline().PersistMessage(c.Request.Context(), conv, msg); err != nil {
		Fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if msg.Replayed {
		OK(c, gin.H{"conversation_public_id": conv.PublicID.String(), "message": msg, "replayed": true})
		return
	}

	conv.LastSeq = msg.Seq
	conv.LastMessageAt = &msg.CreatedAt
	conv.LastMessagePreview = store.MessagePreview(msg)
	pid := conv.PublicID.String()
	s.edgePublisher().PublishConv(pid, gin.H{
		"type": realtime.TypeMessageNew,
		"payload": gin.H{
			"message":                msg,
			"conversation_public_id": pid,
		},
	})
	s.PublishConversationPatch(conv, createdNew)
	if createdNew && conv.Status == "queued" {
		s.publishQueueUpdated(conv.TenantID, conv.SkillGroupID)
	}
	s.SupervisorAgg.RecordMessage(conv.TenantID, "visitor")
	if conv.AgentUserID != nil && *conv.AgentUserID > 0 {
		s.dispatchOfflinePushAsync(conv, msg, "agent", *conv.AgentUserID, "新访客消息（"+parsed.Channel+"）")
	}
	s.afterVisitorMessage(conv, msg)

	OK(c, gin.H{
		"conversation_public_id": pid,
		"channel":                parsed.Channel,
		"message":                msg,
	})
}

// relayOmnichannelReplyAsync forwards agent/bot replies back to the external channel webhook
// when the conversation originated from WeCom / WeChat MP / DingTalk / Feishu / Generic Webhook.
func (s *Server) relayOmnichannelReplyAsync(conv *model.Conversation, msg *model.Message) {
	if s.Omnichannel == nil || conv == nil || msg == nil || msg.Visibility == "internal" {
		return
	}
	if !s.Omnichannel.HasCallback(conv.Channel) {
		return
	}
	sem := s.notifySemaphore()
	if !acquireSem(sem, 10*time.Millisecond) {
		return
	}
	go func() {
		defer func() { <-sem }()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var externalUID string
		if conv.VisitorID > 0 {
			if v, err := s.Store.GetVisitor(conv.VisitorID); err == nil && v != nil {
				prefix := conv.Channel + ":"
				externalUID = strings.TrimPrefix(v.GuestKey, prefix)
			}
		}
		_ = s.Omnichannel.SendOutbound(ctx, conv.Channel, map[string]any{
			"tenant_id":              conv.TenantID,
			"conversation_public_id": conv.PublicID.String(),
			"channel":                conv.Channel,
			"external_user_id":       externalUID,
			"message_id":             msg.ID,
			"seq":                    msg.Seq,
			"sender_type":            msg.SenderType,
			"msg_type":               msg.MsgType,
			"content":                msg.Content,
			"preview":                store.MessagePreview(msg),
			"created_at":             msg.CreatedAt,
		})
	}()
}

// ---------- 3. IM Audio/Video Call Escalation (WebRTC Signaling + CC Bridge) ----------

type wsCallPayload struct {
	ConversationPublicID string          `json:"conversation_public_id"`
	CallID               string          `json:"call_id"`
	Media                string          `json:"media,omitempty"` // audio | video
	CCCallID             string          `json:"cc_call_id,omitempty"`
	Reason               string          `json:"reason,omitempty"`
	SignalType           string          `json:"signal_type,omitempty"` // offer | answer | ice
	SDP                  string          `json:"sdp,omitempty"`
	Candidate            json.RawMessage `json:"candidate,omitempty"`
}

func (s *Server) parsedICEServers() any {
	raw := strings.TrimSpace(s.ICEServersJSON)
	if raw == "" {
		return []map[string]any{
			{"urls": []string{"stun:stun.l.google.com:19302"}},
		}
	}
	var out any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return []any{}
	}
	return out
}

// InviteConversationCall handles POST /api/v1/im/conversations/:public_id/call/invite —
// escalates a text conversation to a live WebRTC audio/video session (or bridges a CC call_id),
// persists a timeline event message, and pushes `call.invite` to conversation peers.
func (s *Server) InviteConversationCall(c *gin.Context) {
	pid := c.Param("public_id")
	var req struct {
		Media    string `json:"media"` // audio | video
		CCCallID string `json:"cc_call_id"`
	}
	_ = c.ShouldBindJSON(&req)
	media := strings.ToLower(strings.TrimSpace(req.Media))
	if media != "video" {
		media = "audio"
	}

	var actor realtimeActor
	if tok := bearer(c); tok != "" {
		if g, err := authjwt.ParseGuest(s.Secret, tok); err == nil {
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
	conv, err := s.Store.GetConversationByPublicID(pid)
	if err != nil {
		Fail(c, http.StatusNotFound, "conversation not found")
		return
	}
	callerRole := "agent"
	callerID := actor.agentID
	if actor.isGuest {
		if conv.VisitorID != actor.visitorID {
			Fail(c, http.StatusForbidden, "forbidden")
			return
		}
		callerRole = "visitor"
		callerID = actor.visitorID
	} else if conv.TenantID != 0 && conv.TenantID != actor.agentTenant {
		Fail(c, http.StatusForbidden, "forbidden")
		return
	}

	callID := "call_" + uuid.NewString()
	ice := s.parsedICEServers()

	// Persist a timeline message so call escalation history stays auditable.
	callMsg := &model.Message{
		ConversationID: conv.ID,
		SenderType:     callerRole,
		SenderID:       &callerID,
		MsgType:        "call",
		Visibility:     "public",
		Content: store.JSONText(map[string]any{
			"event":       "call_invite",
			"call_id":     callID,
			"media":       media,
			"caller_role": callerRole,
			"cc_call_id":  strings.TrimSpace(req.CCCallID),
		}),
	}
	if err := s.writePipeline().PersistMessage(c.Request.Context(), conv, callMsg); err != nil {
		Fail(c, http.StatusInternalServerError, err.Error())
		return
	}

	// Broadcast both timeline message and real-time call.invite signaling frame.
	s.edgePublisher().PublishConv(pid, gin.H{
		"type": realtime.TypeMessageNew,
		"payload": gin.H{
			"message":                callMsg,
			"conversation_public_id": pid,
		},
	})
	invitePayload := gin.H{
		"conversation_public_id": pid,
		"call_id":                callID,
		"media":                  media,
		"caller_role":            callerRole,
		"caller_id":              callerID,
		"cc_call_id":             strings.TrimSpace(req.CCCallID),
		"ice_servers":            ice,
		"seq":                    callMsg.Seq,
	}
	s.publishDirectedConvEvent(conv, gin.H{
		"type":    realtime.TypeCallInvite,
		"id":      realtime.NextEventID(time.Now()),
		"payload": invitePayload,
	})
	if callerRole == "visitor" && conv.AgentUserID != nil && *conv.AgentUserID > 0 {
		s.dispatchOfflinePushAsync(conv, callMsg, "agent", *conv.AgentUserID, "访客发起"+media+"通话邀请")
	} else if callerRole == "agent" {
		s.dispatchOfflinePushAsync(conv, callMsg, "visitor", conv.VisitorID, "客服邀请您加入"+media+"通话")
	}
	OK(c, invitePayload)
}

// executeRealtimeCall relays WebRTC call lifecycle & SDP/ICE signaling over /im/ws or Centrifugo RPC.
func (s *Server) executeRealtimeCall(actor realtimeActor, eventType string, p wsCallPayload) (gin.H, string) {
	pid := strings.TrimSpace(p.ConversationPublicID)
	if pid == "" {
		return nil, "conversation_public_id is required"
	}
	conv, err := s.Store.GetConversationByPublicID(pid)
	if err != nil {
		return nil, "conversation not found"
	}
	fromRole := "agent"
	fromID := actor.agentID
	if actor.isGuest {
		if conv.VisitorID != actor.visitorID {
			return nil, "forbidden"
		}
		fromRole = "visitor"
		fromID = actor.visitorID
	} else if conv.TenantID != 0 && conv.TenantID != actor.agentTenant {
		return nil, "forbidden"
	}
	callID := strings.TrimSpace(p.CallID)
	if callID == "" && eventType == realtime.TypeCallInvite {
		callID = "call_" + uuid.NewString()
	}
	if callID == "" {
		return nil, "call_id is required"
	}
	payload := gin.H{
		"conversation_public_id": pid,
		"call_id":                callID,
		"from_role":              fromRole,
		"from_id":                fromID,
	}
	if p.Media != "" {
		payload["media"] = p.Media
	}
	if p.CCCallID != "" {
		payload["cc_call_id"] = p.CCCallID
	}
	if p.Reason != "" {
		payload["reason"] = p.Reason
	}
	if p.SignalType != "" {
		payload["signal_type"] = p.SignalType
	}
	if p.SDP != "" {
		payload["sdp"] = p.SDP
	}
	if len(p.Candidate) > 0 && string(p.Candidate) != "null" {
		payload["candidate"] = p.Candidate
	}
	if eventType == realtime.TypeCallInvite {
		payload["ice_servers"] = s.parsedICEServers()
	}
	s.publishDirectedConvEvent(conv, gin.H{
		"type":    eventType,
		"id":      realtime.NextEventID(time.Now()),
		"payload": payload,
	})
	return payload, ""
}
