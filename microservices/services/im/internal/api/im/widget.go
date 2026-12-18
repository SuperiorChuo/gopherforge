package api

import (
	"context"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/im/internal/authjwt"
	"github.com/go-admin-kit/services/im/internal/model"
	"github.com/go-admin-kit/services/im/internal/store/im"
	"github.com/go-admin-kit/services/shared/pkg/iploc"
	"github.com/go-admin-kit/services/shared/pkg/notifyclient"
	"github.com/google/uuid"
)

// GET /api/v1/im/widget/config?app_key=demo（获取站点嵌入配置）
func (s *Server) WidgetConfig(c *gin.Context) {
	appKey := c.Query("app_key")
	if appKey == "" {
		appKey = "demo"
	}
	site, err := s.Store.GetSiteByAppKey(appKey)
	if err != nil {
		Fail(c, http.StatusNotFound, "site not found")
		return
	}
	// iframe 场景 Origin 是 IM 域；用 parent_origin 校验客户站域名
	origin := parentOrigin(c, "")
	if originDenied(c, site.AllowedOrigins, origin) {
		Fail(c, http.StatusForbidden, "origin denied")
		return
	}
	bh := model.ParseBusinessHours(site.BusinessHours)
	inBiz := bh.WithinAt(time.Now())
	offNotice := ""
	if !inBiz {
		offNotice = bh.OffNotice()
	}
	resp := gin.H{
		"app_key":           site.AppKey,
		"name":              site.Name,
		"welcome_text":      site.WelcomeText,
		"bot_enabled":       site.BotEnabled,
		"widget_config":     site.WidgetConfig,
		"in_business_hours": inBiz,
		"off_notice":        offNotice,
		"snippet":           embedSnippet(c, site.AppKey),
	}
	s.injectCellRouting(resp, site.TenantID, site.AppKey)
	OK(c, resp)
}

func embedSnippet(c *gin.Context, appKey string) string {
	// 在反向代理后优先使用公网网关主机
	host := c.Request.Host
	scheme := "http"
	if c.Request.TLS != nil || c.GetHeader("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	base := scheme + "://" + host
	return `<script src="` + base + `/im/widget/widget.js" data-app-key="` + appKey + `" async></script>`
}

type visitorSessionReq struct {
	AppKey         string `json:"app_key"`
	GuestKey       string `json:"guest_key"`
	DisplayName    string `json:"display_name"`
	ParentOrigin   string `json:"parent_origin"`
	ExternalUserID string `json:"external_user_id"`
	UserSignature  string `json:"user_signature"`
	Phone          string `json:"phone"`
	Email          string `json:"email"`
}

// POST /api/v1/im/visitor/session（创建访客会话，支持可选 HMAC-SHA256 业务身份验签）
func (s *Server) VisitorSession(c *gin.Context) {
	var req visitorSessionReq
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	if req.AppKey == "" {
		req.AppKey = "demo"
	}
	if req.GuestKey == "" {
		req.GuestKey = uuid.NewString()
	}
	site, err := s.Store.GetSiteByAppKey(req.AppKey)
	if err != nil {
		Fail(c, http.StatusNotFound, "site not found")
		return
	}
	origin := parentOrigin(c, req.ParentOrigin)
	if originDenied(c, site.AllowedOrigins, origin) {
		Fail(c, http.StatusForbidden, "origin denied")
		return
	}
	verifiedUser := false
	var boundUID uint64
	extUID := strings.TrimSpace(req.ExternalUserID)
	if extUID != "" || strings.TrimSpace(req.UserSignature) != "" {
		if site.HMACSecretEnabled || strings.TrimSpace(req.UserSignature) != "" {
			if !verifyVisitorHMAC(site.AppSecret, site.AppKey, extUID, req.UserSignature) {
				Fail(c, http.StatusUnauthorized, "invalid user signature")
				return
			}
			verifiedUser = true
			if parsed, perr := strconv.ParseUint(extUID, 10, 64); perr == nil && parsed > 0 {
				boundUID = parsed
			}
		}
	}
	v, err := s.Store.UpsertVisitor(site.ID, req.GuestKey, req.DisplayName)
	if err != nil {
		Fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if verifiedUser && boundUID > 0 {
		_ = s.Store.BindVisitorUserID(v.ID, boundUID)
		v.UserID = &boundUID
	}
	patch := store.VisitorProfilePatch{}
	if ph := normalizePhone(req.Phone); ph != "" {
		patch.Phone = &ph
	}
	if em := normalizeEmail(req.Email); em != "" {
		patch.Email = &em
	}
	if patch.Phone != nil || patch.Email != nil {
		if err := s.Store.UpdateVisitorProfilePatch(v.ID, patch); err == nil {
			if refreshed, gerr := s.Store.GetVisitor(v.ID); gerr == nil {
				v = refreshed
			}
		}
	}
	token, err := authjwt.MintGuest(s.Secret, v.ID, site.ID, v.GuestKey, 24*time.Hour)
	if err != nil {
		Fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	OK(c, gin.H{
		"guest_token":  token,
		"guest_key":    v.GuestKey,
		"visitor_id":   v.ID,
		"user_id":      v.UserID,
		"verified":     verifiedUser,
		"display_name": v.DisplayName,
		"phone":        v.Phone,
		"email":        v.Email,
		"welcome_text": site.WelcomeText,
	})
}

type createConvReq struct {
	Channel        string         `json:"channel"`
	Context        map[string]any `json:"context"`
	SkillGroupID   *uint64        `json:"skill_group_id"`
	SkillGroupCode string         `json:"skill_group_code"`
}

// enrichVisitorContext 将客户端页面/referrer 上下文与服务端
// IP / UA / 父级 origin 合并，让坐席能看到真实来源与地址。
func enrichVisitorContext(c *gin.Context, ctx map[string]any) map[string]any {
	if ctx == nil {
		ctx = map[string]any{}
	}
	// 服务端权威网络字段（覆盖客户端伪造的 ip）。
	if ip := strings.TrimSpace(c.ClientIP()); ip != "" {
		ctx["client_ip"] = ip
		ctx["ip_location"] = visitorIPLocation(ip)
	}
	if ua := strings.TrimSpace(c.GetHeader("User-Agent")); ua != "" {
		if len(ua) > 512 {
			ua = ua[:512]
		}
		ctx["user_agent"] = ua
	}
	if po := strings.TrimSpace(c.GetHeader("X-Parent-Origin")); po != "" {
		ctx["parent_origin"] = po
	} else if po := strings.TrimSpace(c.Query("parent_origin")); po != "" {
		ctx["parent_origin"] = po
	}
	// 归一化旧客户端的常见别名。
	if _, ok := ctx["page_url"]; !ok {
		if p, ok := ctx["page"].(string); ok && p != "" {
			ctx["page_url"] = p
		}
	}
	return ctx
}

// visitorIPLocation 解析访客地址标签：本机/内网保持粗粒度标签；公网 IP 优先
// 走 ip2region 离线库拿「省 市 ISP」精确归属地，xdb 未部署或查不到时回退「公网」。
func visitorIPLocation(ip string) string {
	coarse := classifyIPLocation(ip)
	if coarse != "公网" {
		return coarse
	}
	if loc := iploc.Lookup(ip); loc != "" {
		return loc
	}
	return coarse
}

// classifyIPLocation 不借助外部地理 API，返回粗粒度标签。
// 公网 IP 保留简单「公网」标签；私网/回环标记为内网。
func classifyIPLocation(ip string) string {
	host := ip
	if i := strings.Index(ip, "%"); i >= 0 {
		host = ip[:i]
	}
	// 去掉端口（若存在，IPv4:port）
	if strings.Count(host, ":") == 1 {
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
	}
	parsed := net.ParseIP(host)
	if parsed == nil {
		return ""
	}
	if parsed.IsLoopback() {
		return "本机"
	}
	if parsed.IsPrivate() || parsed.IsLinkLocalUnicast() || parsed.IsLinkLocalMulticast() {
		return "内网"
	}
	return "公网"
}

// POST /api/v1/im/conversations（创建/获取会话）
func (s *Server) CreateConversation(c *gin.Context) {
	guest, ok := s.requireGuest(c)
	if !ok {
		return
	}
	if s.visitorBanned(guest.VisitorID) {
		Fail(c, http.StatusForbidden, "您已被限制发起会话")
		return
	}
	var req createConvReq
	_ = c.ShouldBindJSON(&req)
	req.Context = enrichVisitorContext(c, req.Context)
	ctxJSON := store.JSONText(req.Context)

	site, siteErr := s.Store.GetSite(guest.SiteID)
	var skillID *uint64
	botOn := false
	tenantID := uint64(1)
	if siteErr == nil {
		tenantID = authjwt.NormalizeTenantID(site.TenantID)
		botOn = site.BotEnabled && s.AIEnabled
		if req.SkillGroupID != nil && *req.SkillGroupID > 0 {
			// 只接受站点所属租户内的技能组
			if sg, err := s.Store.GetSkillGroupForTenant(*req.SkillGroupID, tenantID); err == nil {
				skillID = &sg.ID
			}
		} else if req.SkillGroupCode != "" {
			if sg, err := s.Store.GetSkillGroupByCode(tenantID, req.SkillGroupCode); err == nil {
				skillID = &sg.ID
			}
		} else if site.DefaultSkillGroupID != nil {
			skillID = site.DefaultSkillGroupID
		}
	}

	// conversation.tenant_id 继承自 site.tenant_id
	conv, err := s.Store.EnsureOpenConversation(tenantID, guest.SiteID, guest.VisitorID, req.Channel, ctxJSON, skillID, botOn)
	if err != nil {
		Fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	// 在可能的自动分配/系统事件后刷新
	if refreshed, err := s.Store.GetConversationByPublicID(conv.PublicID.String()); err == nil {
		conv = refreshed
	}
	// 非工作时间/离线留言提示：新会话（还没有任何消息）时最多落一条系统提示，
	// 营业时间外优先（更具体），否则退回"无在线坐席"的兜底判断
	if conv.Status == "queued" && conv.LastMessagePreview == "" {
		noticeText := ""
		if siteErr == nil {
			if bh := model.ParseBusinessHours(site.BusinessHours); !bh.WithinAt(time.Now()) {
				noticeText = bh.OffNotice()
			}
		}
		if noticeText == "" {
			if n, err := s.Store.OnlineAgentCount(conv.TenantID); err == nil && n == 0 {
				noticeText = "当前坐席均不在线，您可以留言，我们上线后会第一时间回复。"
			}
		}
		if noticeText != "" {
			_ = s.Store.AppendSystemEvent(conv.ID, "offline_notice", map[string]any{"text": noticeText})
			if refreshed, err := s.Store.GetConversationByPublicID(conv.PublicID.String()); err == nil {
				conv = refreshed
			}
		}
	}
	if conv.Status == "queued" {
		conv.QueuePosition = s.Store.QueuePosition(conv)
	}
	s.PublishConversationPatch(conv, true)
	s.publishQueueUpdated(conv.TenantID, conv.SkillGroupID)
	OK(c, conv)
}

// GET /api/v1/im/conversations/:public_id/messages（拉取会话消息）
func (s *Server) ListMessages(c *gin.Context) {
	publicID := c.Param("public_id")
	conv, err := s.Store.GetConversationByPublicID(publicID)
	if err != nil {
		Fail(c, http.StatusNotFound, "conversation not found")
		return
	}
	isGuest := false
	if tok := bearer(c); tok != "" {
		if g, gerr := authjwt.ParseGuest(s.Secret, tok); gerr == nil {
			if g.VisitorID != conv.VisitorID {
				Fail(c, http.StatusForbidden, "not your conversation")
				return
			}
			isGuest = true
		}
	}
	if !isGuest {
		if !s.canAccessConversation(c, conv) {
			return
		}
	}
	after, _ := strconv.ParseInt(c.DefaultQuery("after_seq", "0"), 10, 64)
	before, _ := strconv.ParseInt(c.DefaultQuery("before_seq", "0"), 10, 64)
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	var (
		list    []model.Message
		hasMore bool
	)
	if after > 0 {
		list, hasMore, err = s.writePipeline().SyncMessagesAfterPage(c.Request.Context(), conv.ID, after, limit, !isGuest)
	} else {
		// 支持首屏拉取最新 N 条及 before_seq 向上分页翻历史
		list, hasMore, err = s.Store.ListMessagesPage(conv.ID, before, limit, !isGuest)
	}
	if err != nil {
		Fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if conv.Status == "queued" {
		conv.QueuePosition = s.Store.QueuePosition(conv)
	}
	OK(c, gin.H{"messages": list, "conversation": conv, "has_more": hasMore})
}

type sendMsgReq struct {
	ClientMsgID     string         `json:"client_msg_id"`
	MsgType         string         `json:"msg_type"`
	Visibility      string         `json:"visibility"` // public | internal (agent-only whisper)
	ReplyToSeq      *int64         `json:"reply_to_seq,omitempty"`
	MentionAgentIDs []uint64       `json:"mention_agent_ids,omitempty"`
	Content         map[string]any `json:"content"`
}

func sanitizeCardContent(content map[string]any) error {
	title, _ := content["title"].(string)
	if strings.TrimSpace(title) == "" {
		return &cardValidationError{"card title is required"}
	}
	if rawURL, ok := content["url"].(string); ok && strings.TrimSpace(rawURL) != "" {
		u := strings.TrimSpace(rawURL)
		lower := strings.ToLower(u)
		if (!strings.HasPrefix(u, "/") || strings.HasPrefix(u, "//")) &&
			!strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
			return &cardValidationError{"invalid card url protocol"}
		}
	}
	return nil
}

type cardValidationError struct{ msg string }

func (e *cardValidationError) Error() string { return e.msg }

// POST /api/v1/im/conversations/:public_id/messages（访客或坐席发送消息）
func (s *Server) SendMessage(c *gin.Context) {
	publicID := c.Param("public_id")
	conv, err := s.Store.GetConversationByPublicID(publicID)
	if err != nil {
		Fail(c, http.StatusNotFound, "conversation not found")
		return
	}
	var req sendMsgReq
	if err := c.ShouldBindJSON(&req); err != nil || req.Content == nil {
		Fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	if req.MsgType == "" {
		req.MsgType = "text"
	}

	var senderType string
	var senderID uint64
	visibility := "public"

	// 先尝试访客身份
	if tok := bearer(c); tok != "" {
		if g, err := authjwt.ParseGuest(s.Secret, tok); err == nil {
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
		if strings.EqualFold(strings.TrimSpace(req.Visibility), "internal") || req.MsgType == "internal_note" {
			visibility = "internal"
			if req.MsgType == "internal_note" {
				req.MsgType = "text"
			}
		}
		// 内部备注不触发自动接单
		if visibility != "internal" && (conv.Status == "queued" || conv.AgentUserID == nil) {
			_ = s.Store.AssignConversation(conv, agent.UserID)
			_ = s.Store.AppendSystemEvent(conv.ID, "assigned", map[string]any{
				"agent_user_id": agent.UserID,
				"auto":          false,
			})
		}
	}

	if req.MsgType == "card" {
		if err := sanitizeCardContent(req.Content); err != nil {
			Fail(c, http.StatusBadRequest, err.Error())
			return
		}
	}
	if !s.allowTenantMessage(c.Request.Context(), conv.TenantID) {
		Fail(c, http.StatusTooManyRequests, tenantMsgQuotaExceededMsg)
		return
	}

	// 敏感词：仅公开发送的文本消息，落库前处理（历史/回放均干净）。
	// block 词命中 → 拒发；mask 词命中 → 打码。
	if req.MsgType == "text" && visibility != "internal" {
		if t, ok := req.Content["text"].(string); ok {
			masked, blocked := s.applySensitive(conv.TenantID, t)
			if blocked {
				Fail(c, http.StatusBadRequest, sensitiveBlockedMsg)
				return
			}
			req.Content["text"] = masked
		}
	}
	content := store.JSONText(req.Content)
	var clientID *string
	if req.ClientMsgID != "" {
		clientID = &req.ClientMsgID
	}
	msg := &model.Message{
		ConversationID: conv.ID,
		ClientMsgID:    clientID,
		SenderType:     senderType,
		SenderID:       &senderID,
		MsgType:        req.MsgType,
		Visibility:     visibility,
		ReplyToSeq:     req.ReplyToSeq,
		Content:        content,
	}
	if err := s.writePipeline().PersistMessage(c.Request.Context(), conv, msg); err != nil {
		Fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	// 幂等重放：直接返回首次落库的消息，不重播事件、不再触发 bot
	if msg.Replayed {
		OK(c, msg)
		return
	}
	if visibility != "internal" {
		if senderType == "agent" {
			s.Store.MarkFirstAgentReply(conv.ID, msg.CreatedAt)
		}
		// 发消息隐含已读之前的所有消息
		if _, err := s.Store.MarkRead(conv, senderType, msg.Seq); err == nil {
			s.publishRead(conv, senderType, msg.Seq)
		}
	}
	// 刷新会话预览
	conv, _ = s.Store.GetConversationByPublicID(publicID)
	payload := gin.H{
		"type": "message.new",
		"payload": gin.H{
			"message":                msg,
			"conversation_public_id": publicID,
		},
	}
	if visibility == "internal" {
		// 内部备注仅推给坐席定向通道，绝对不发往访客 Hub
		s.publishInternalMessage(conv, payload)
	} else {
		s.edgePublisher().PublishConv(publicID, payload)
		s.PublishConversationPatch(conv, false)
	}
	if senderType == "agent" && len(req.MentionAgentIDs) > 0 && conv != nil {
		s.publishAgentMentions(conv, msg, req.MentionAgentIDs, senderID)
	}
	if conv != nil {
		s.SupervisorAgg.RecordMessage(conv.TenantID, senderType)
		if visibility != "internal" {
			if senderType == "visitor" && conv.AgentUserID != nil && *conv.AgentUserID > 0 {
				s.dispatchOfflinePushAsync(conv, msg, "agent", *conv.AgentUserID, "新访客消息")
			} else if senderType == "agent" {
				s.dispatchOfflinePushAsync(conv, msg, "visitor", conv.VisitorID, "客服新回复")
				s.relayOmnichannelReplyAsync(conv, msg)
			}
		}
	}

	// M4+：访客消息后触发 bot 回复 / 视觉识别 / 转人工意图
	if senderType == "visitor" && conv != nil {
		s.afterVisitorMessage(conv, msg)
	}
	OK(c, msg)
}

type feedbackReq struct {
	Feedback string `json:"feedback"` // up | down
}

// POST /api/v1/im/conversations/:public_id/messages/:id/feedback
// 访客对机器人回复点赞/点踩；点踩时自动把对应提问回流到 im_kb_misses 供运营优化。
func (s *Server) VisitorMessageFeedback(c *gin.Context) {
	guest, ok := s.requireGuest(c)
	if !ok {
		return
	}
	conv, err := s.Store.GetConversationByPublicID(c.Param("public_id"))
	if err != nil {
		Fail(c, http.StatusNotFound, "conversation not found")
		return
	}
	if conv.VisitorID != guest.VisitorID {
		Fail(c, http.StatusForbidden, "not your conversation")
		return
	}
	msgID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || msgID == 0 {
		Fail(c, http.StatusBadRequest, "invalid message id")
		return
	}
	var req feedbackReq
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	m, err := s.Store.SetMessageFeedback(conv.ID, msgID, req.Feedback)
	if err != nil {
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}
	s.writePipeline().OnMessageMutated(c.Request.Context(), conv.ID, m)
	if m.Feedback == "down" {
		question := s.Store.FindPrecedingVisitorQuestion(conv.ID, m.Seq)
		if question == "" {
			question = "（访客对机器人回复不满意）"
		}
		_ = s.Store.CreateKBMiss(&model.KBMiss{
			TenantID:             conv.TenantID,
			SiteID:               conv.SiteID,
			ConversationPublicID: conv.PublicID.String(),
			VisitorID:            conv.VisitorID,
			Question:             question,
			Status:               "open",
			Note:                 "访客点踩机器人回复，建议完善标准答复",
		})
	}
	ev := gin.H{
		"type": "message.feedback",
		"payload": gin.H{
			"conversation_public_id": conv.PublicID.String(),
			"message_id":             m.ID,
			"feedback":               m.Feedback,
		},
	}
	s.publishDirectedConvEvent(conv, ev)
	OK(c, m)
}

type offlineMessageReq struct {
	ConversationPublicID string `json:"conversation_public_id"`
	ContactName          string `json:"contact_name"`
	ContactPhone         string `json:"contact_phone"`
	ContactEmail         string `json:"contact_email"`
	Content              string `json:"content"`
}

// POST /api/v1/im/offline-message
// 非工作时间/离线留言表单：更新访客联系方式、写入会话留言并推送站内信给租户坐席。
func (s *Server) VisitorOfflineMessage(c *gin.Context) {
	guest, ok := s.requireGuest(c)
	if !ok {
		return
	}
	if s.visitorBanned(guest.VisitorID) {
		Fail(c, http.StatusForbidden, "您已被限制发言")
		return
	}
	var req offlineMessageReq
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	content := strings.TrimSpace(req.Content)
	if content == "" {
		Fail(c, http.StatusBadRequest, "留言内容不能为空")
		return
	}
	if len([]rune(content)) > 2000 {
		content = string([]rune(content)[:2000])
	}

	patch := store.VisitorProfilePatch{}
	if dn := strings.TrimSpace(req.ContactName); dn != "" {
		patch.DisplayName = &dn
	}
	if ph := normalizePhone(req.ContactPhone); ph != "" {
		patch.Phone = &ph
	}
	if em := normalizeEmail(req.ContactEmail); em != "" {
		patch.Email = &em
	}
	if patch.DisplayName != nil || patch.Phone != nil || patch.Email != nil {
		_ = s.Store.UpdateVisitorProfilePatch(guest.VisitorID, patch)
	}

	var conv *model.Conversation
	if pid := strings.TrimSpace(req.ConversationPublicID); pid != "" {
		if existing, err := s.Store.GetConversationByPublicID(pid); err == nil && existing.VisitorID == guest.VisitorID {
			conv = existing
		}
	}
	if conv == nil {
		site, _ := s.Store.GetSite(guest.SiteID)
		tenantID := uint64(1)
		var sgID *uint64
		if site != nil {
			tenantID = authjwt.NormalizeTenantID(site.TenantID)
			sgID = site.DefaultSkillGroupID
		}
		var err error
		conv, err = s.Store.EnsureOpenConversation(tenantID, guest.SiteID, guest.VisitorID, "web_widget", "{}", sgID, false)
		if err != nil {
			Fail(c, http.StatusInternalServerError, err.Error())
			return
		}
	}

	visitorID := guest.VisitorID
	msg := &model.Message{
		ConversationID: conv.ID,
		SenderType:     "visitor",
		SenderID:       &visitorID,
		MsgType:        "text",
		Visibility:     "public",
		Content: store.JSONText(map[string]any{
			"text":          "【离线留言】" + content,
			"offline":       true,
			"contact_name":  strings.TrimSpace(req.ContactName),
			"contact_phone": strings.TrimSpace(req.ContactPhone),
			"contact_email": strings.TrimSpace(req.ContactEmail),
		}),
	}
	if err := s.writePipeline().PersistMessage(c.Request.Context(), conv, msg); err != nil {
		Fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.Store.MarkHasOfflineMessage(conv.ID)
	_ = s.Store.AppendSystemEvent(conv.ID, "offline_message", map[string]any{
		"contact_name":  strings.TrimSpace(req.ContactName),
		"contact_phone": strings.TrimSpace(req.ContactPhone),
		"contact_email": strings.TrimSpace(req.ContactEmail),
	})
	if refreshed, err := s.Store.GetConversationByPublicID(conv.PublicID.String()); err == nil {
		conv = refreshed
	}
	s.PublishConversationPatch(conv, true)
	s.publishQueueUpdated(conv.TenantID, conv.SkillGroupID)
	s.edgePublisher().PublishConv(conv.PublicID.String(), gin.H{
		"type":    "message.new",
		"payload": gin.H{"message": msg, "conversation_public_id": conv.PublicID.String()},
	})

	// 异步站内信通知租户坐席
	if s.Notify != nil && s.Notify.Enabled() {
		agents, _ := s.Store.ListPresence(conv.TenantID, "online", "busy", "offline")
		ids := make([]uint64, 0, len(agents))
		for _, a := range agents {
			if a.AgentUserID > 0 {
				ids = append(ids, a.AgentUserID)
			}
		}
		if len(ids) > 0 {
			publicID := conv.PublicID.String()
			tenantID := conv.TenantID
			snippet := content
			if r := []rune(snippet); len(r) > 100 {
				snippet = string(r[:100]) + "…"
			}
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				defer cancel()
				_, err := s.Notify.Send(ctx, notifyclient.SendInput{
					TenantID:     tenantID,
					UserIDs:      ids,
					TemplateCode: "im.offline_message",
					Type:         "im",
					RefType:      "im_conversation",
					RefID:        publicID,
					Vars: map[string]string{
						"public_id": publicID[:8],
						"snippet":   snippet,
					},
				})
				if err != nil {
					log.Printf("im offline message notify: %v", err)
				}
			}()
		}
	}

	OK(c, gin.H{"saved": true, "conversation": conv, "message": msg})
}
