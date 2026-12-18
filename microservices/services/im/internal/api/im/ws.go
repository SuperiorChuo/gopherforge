package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/im/internal/authjwt"
	"github.com/go-admin-kit/services/im/internal/edge"
	"github.com/go-admin-kit/services/im/internal/hub"
	"github.com/go-admin-kit/services/im/internal/realtime"
	"github.com/go-admin-kit/services/shared/pkg/consoleauth"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	"github.com/go-admin-kit/services/shared/pkg/wsticket"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

const (
	imWSTicketScope        = "im_ws"
	imVisitorWSTicketScope = "im_visitor_ws"
)

var (
	wsWriteWait     = 10 * time.Second
	wsPongWait      = 60 * time.Second
	wsPingPeriod    = (wsPongWait * 9) / 10
	wsOutBufferSize = 64
)

type wsConvAuth struct {
	tenantID     uint64
	visitorID    uint64
	agentUserID  uint64
	skillGroupID uint64
}

// checkWSOrigin 校验 WebSocket 握手的 Origin：
// 1. 无 Origin / "null"（非浏览器、测试客户端、file:// demo）允许；
// 2. 同主机、本机回环（localhost/127.0.0.1/::1）允许；
// 3. 命中 CORS_ALLOW_ORIGINS 环境变量白名单允许；
// 4. 命中任一启用站点的 allowed_origins 允许；
// 其余跨站第三方 Origin 拒绝。
func (s *Server) checkWSOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" || origin == "null" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	host := u.Hostname()
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	if allow := strings.TrimSpace(os.Getenv("CORS_ALLOW_ORIGINS")); allow != "" {
		for _, item := range strings.Split(allow, ",") {
			if strings.EqualFold(strings.TrimSpace(item), origin) || strings.TrimSpace(item) == "*" {
				return true
			}
		}
	}
	if s != nil && s.Store != nil && s.Store.IsOriginAllowedAcrossSites(origin) {
		return true
	}
	return false
}

type wsSendPayload struct {
	ConversationPublicID string         `json:"conversation_public_id"`
	ClientMsgID          string         `json:"client_msg_id"`
	MsgType              string         `json:"msg_type"`
	Visibility           string         `json:"visibility"`
	ReplyToSeq           *int64         `json:"reply_to_seq,omitempty"`
	MentionAgentIDs      []uint64       `json:"mention_agent_ids,omitempty"`
	Content              map[string]any `json:"content"`
}

type wsTypingPayload struct {
	ConversationPublicID string `json:"conversation_public_id"`
	Typing               bool   `json:"typing"`
	Preview              string `json:"preview,omitempty"`
}

type wsSyncPayload struct {
	ConversationPublicID string `json:"conversation_public_id"`
	AfterSeq             int64  `json:"after_seq"`
	Limit                int    `json:"limit"`
}

// CreateWebSocketTicket handles POST /api/v1/im/ws/ticket and POST /api/v1/im/agent/ws/ticket —
// 签发 60 秒一次性坐席 WS 握手票据；在 IM_TRANSPORT=centrifugo|hybrid 时同时下发 Centrifugo 连接令牌与边缘端点。
func (s *Server) CreateWebSocketTicket(c *gin.Context) {
	agent, ok := s.requireAgent(c)
	if !ok {
		return
	}
	isSup := agent.IsSupervisor || agent.PlatformAdmin
	ticket, err := wsticket.MintWithSupervisor(
		s.Secret,
		imWSTicketScope,
		agent.UserID,
		agent.TenantID,
		agent.Username,
		wsticket.DefaultTTL,
		isSup,
	)
	if err != nil {
		Fail(c, http.StatusInternalServerError, "failed to create websocket ticket")
		return
	}
	resp := gin.H{
		"ticket":     ticket,
		"expires_in": int(wsticket.DefaultTTL.Seconds()),
		"transport":  edge.ModeEmbedded,
	}
	if s.Centrifugo != nil && s.edgePublisher().Mode() != edge.ModeEmbedded {
		skills := s.agentSkillGroupsForTenant(agent.TenantID, agent.UserID)
		channels := edge.AgentServerChannels(agent.TenantID, agent.UserID, skills, isSup)
		info := edge.ClientInfo{
			Role:       realtime.RoleAgent,
			TenantID:   agent.TenantID,
			UserID:     agent.UserID,
			Username:   agent.Username,
			Supervisor: isSup,
		}
		if cTok, cerr := s.Centrifugo.MintToken(info, channels); cerr == nil {
			resp["transport"] = edge.ModeCentrifugo
			resp["endpoint"] = s.Centrifugo.PublicEndpoint()
			resp["token"] = cTok
			resp["token_expires_in"] = int(s.Centrifugo.TokenTTL().Seconds())
			resp["channels"] = channels
		}
	}
	s.injectCellRouting(resp, agent.TenantID, "")
	OK(c, resp)
}

// CreateVisitorWebSocketTicket handles POST /api/v1/im/visitor/ws/ticket —
// 签发 60 秒一次性访客 WS 握手票据（scope=im_visitor_ws）；在 Centrifugo 档位下同步下发边缘连接令牌。
func (s *Server) CreateVisitorWebSocketTicket(c *gin.Context) {
	guest, ok := s.requireGuest(c)
	if !ok {
		return
	}
	if s.visitorBanned(guest.VisitorID) {
		Fail(c, http.StatusForbidden, "您已被限制接入会话")
		return
	}
	ticket, err := wsticket.Mint(s.Secret, imVisitorWSTicketScope, guest.VisitorID, guest.SiteID, "visitor", wsticket.DefaultTTL)
	if err != nil {
		Fail(c, http.StatusInternalServerError, "failed to create visitor websocket ticket")
		return
	}
	resp := gin.H{
		"ticket":     ticket,
		"expires_in": int(wsticket.DefaultTTL.Seconds()),
		"transport":  edge.ModeEmbedded,
	}
	if s.Centrifugo != nil && s.edgePublisher().Mode() != edge.ModeEmbedded {
		info := edge.ClientInfo{
			Role:   realtime.RoleVisitor,
			SiteID: guest.SiteID,
			UserID: guest.VisitorID,
		}
		if cTok, cerr := s.Centrifugo.MintToken(info, nil); cerr == nil {
			resp["transport"] = edge.ModeCentrifugo
			resp["endpoint"] = s.Centrifugo.PublicEndpoint()
			resp["token"] = cTok
			resp["token_expires_in"] = int(s.Centrifugo.TokenTTL().Seconds())
		}
	}
	s.injectCellRouting(resp, s.tenantIDForSite(guest.SiteID), "")
	OK(c, resp)
}

// GET /im/ws?v=2&ticket=...（坐席/访客一次性票据）或 ?token=...（向后兼容回退）
func (s *Server) WebSocket(c *gin.Context) {
	if s.draining.Load() {
		Fail(c, http.StatusServiceUnavailable, "server draining")
		return
	}
	protoVer := realtime.ParseProtocolVersion(c.Query("v"))
	var (
		isGuest         bool
		visitorID       uint64
		visitorSiteID   uint64
		agentID         uint64
		agentTenant     uint64
		agentSupervisor bool
	)
	if ticket := strings.TrimSpace(c.Query("ticket")); ticket != "" {
		if claims, err := s.wsTicketStore().Consume(s.Secret, imWSTicketScope, ticket); err == nil {
			// 若握手同时经过网关 ForwardAuth 或携带 Bearer/控制台 Cookie，继续校验权限与吊销状态，
			// 防止已吊销会话或越权账号借用未过期票据。
			agentSupervisor = claims.Supervisor
			if id, ok := gatewayauth.IdentityFromGinContext(c); ok {
				if !hasIMAgentGatewayPermission(c) {
					Fail(c, http.StatusForbidden, "insufficient permissions")
					return
				}
				if uint64(id.UserID) != claims.UserID {
					Fail(c, http.StatusForbidden, "ticket identity mismatch")
					return
				}
				agentSupervisor = agentSupervisor || hasIMAdminGatewayPermission(c)
			} else if s.AuthVerifier != nil {
				if tok := bearer(c); tok != "" {
					verified, ok := s.verifyAgentToken(c, tok, false, "websocket ticket required")
					if !ok {
						return
					}
					if verified.UserID != claims.UserID {
						Fail(c, http.StatusForbidden, "ticket identity mismatch")
						return
					}
					agentSupervisor = agentSupervisor || verified.IsSupervisor || verified.PlatformAdmin
				} else if cookieVal, cerr := c.Cookie(consoleauth.SessionCookieName); cerr == nil {
					if trimmed := strings.TrimSpace(cookieVal); trimmed != "" {
						verified, ok := s.verifyAgentToken(c, trimmed, true, "websocket ticket required")
						if !ok {
							return
						}
						if verified.UserID != claims.UserID {
							Fail(c, http.StatusForbidden, "ticket identity mismatch")
							return
						}
						agentSupervisor = agentSupervisor || verified.IsSupervisor || verified.PlatformAdmin
					}
				}
			}
			agentID = claims.UserID
			agentTenant = resolveAgentTenantID(c, claims.TenantID)
		} else if vClaims, vErr := s.wsTicketStore().Consume(s.Secret, imVisitorWSTicketScope, ticket); vErr == nil {
			if s.visitorBanned(vClaims.UserID) {
				Fail(c, http.StatusForbidden, "您已被限制接入会话")
				return
			}
			isGuest = true
			visitorID = vClaims.UserID
			visitorSiteID = vClaims.TenantID
		} else {
			Fail(c, http.StatusUnauthorized, "invalid websocket ticket")
			return
		}
	} else {
		token := strings.TrimSpace(c.Query("token"))
		if token == "" {
			token = bearer(c)
		}
		if token != "" {
			if g, err := authjwt.ParseGuest(s.Secret, token); err == nil {
				isGuest = true
				visitorID = g.VisitorID
				visitorSiteID = g.SiteID
			}
		}
		if !isGuest {
			if id, ok := gatewayauth.IdentityFromGinContext(c); ok {
				if !hasIMAgentGatewayPermission(c) {
					Fail(c, http.StatusForbidden, "insufficient permissions")
					return
				}
				agentID = uint64(id.UserID)
				agentTenant = authjwt.NormalizeTenantID(uint64(id.TenantID))
				agentSupervisor = hasIMAdminGatewayPermission(c)
			} else {
				fromCookie := false
				if token == "" {
					if cookieVal, err := c.Cookie(consoleauth.SessionCookieName); err == nil {
						if trimmed := strings.TrimSpace(cookieVal); trimmed != "" {
							token = trimmed
							fromCookie = true
						}
					}
				}
				if token == "" {
					Fail(c, http.StatusUnauthorized, "missing token")
					return
				}
				claims, ok := s.verifyAgentToken(c, token, fromCookie, "websocket ticket required")
				if !ok {
					return
				}
				agentID = claims.UserID
				agentTenant = claims.TenantID
				agentSupervisor = claims.IsSupervisor || claims.PlatformAdmin
			}
		}
	}

	var quotaTenantID uint64
	var quotaConnID string
	if s.Quotas != nil {
		if isGuest {
			quotaTenantID = s.tenantIDForSite(visitorSiteID)
		} else {
			quotaTenantID = agentTenant
		}
		quotaConnID = "ws:" + uuid.NewString()
		if !s.Quotas.AcquireConnection(c.Request.Context(), quotaTenantID, quotaConnID) {
			Fail(c, http.StatusTooManyRequests, "tenant connection quota exceeded")
			return
		}
	}

	upgrader := websocket.Upgrader{
		CheckOrigin: s.checkWSOrigin,
	}
	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		if quotaConnID != "" {
			s.Quotas.ReleaseConnection(context.Background(), quotaTenantID, quotaConnID)
		}
		return
	}

	activeConn, registered := s.registerActiveWSConn()
	if !registered {
		if quotaConnID != "" {
			s.Quotas.ReleaseConnection(context.Background(), quotaTenantID, quotaConnID)
		}
		if frame, ferr := realtime.EncodeServerEvent(protoVer, realtime.TypeServerReconnect, "", "", 0, gin.H{
			"after_ms": 200,
			"reason":   "server_shutdown",
		}); ferr == nil {
			_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
			_ = conn.WriteMessage(websocket.TextMessage, frame)
		}
		_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
		_ = conn.WriteMessage(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseGoingAway, "server shutting down"))
		_ = conn.Close()
		return
	}

	role := realtime.RoleAgent
	if isGuest {
		role = realtime.RoleVisitor
	}
	rtMetrics := realtime.DefaultMetrics()
	rtMetrics.RecordConnect(role, protoVer)

	var disconnectReason atomic.Value
	setDisconnectReason := func(reason string) {
		disconnectReason.CompareAndSwap(nil, reason)
	}

	conn.SetReadLimit(64 * 1024)
	_ = conn.SetReadDeadline(time.Now().Add(wsPongWait))
	conn.SetPongHandler(func(string) error {
		_ = conn.SetReadDeadline(time.Now().Add(wsPongWait))
		return nil
	})

	bufCap := wsOutBufferSize
	if bufCap <= 0 {
		bufCap = 64
	}
	out := make(chan []byte, bufCap)
	done := make(chan struct{})
	resyncCh := make(chan string, 1)
	var closeDoneOnce sync.Once
	closeDone := func() { closeDoneOnce.Do(func() { close(done) }) }

	// 慢消费者策略：写队列/Hub 缓冲满时不再静默丢帧，记录指标并下发 server.resync 后断连，
	// 客户端重连后经 sync(after_seq) 100% 补齐漏帧。
	triggerSlowResync := func(source string) {
		rtMetrics.RecordDroppedFrame(source)
		setDisconnectReason(realtime.DisconnectSlowConsumer)
		select {
		case resyncCh <- source:
		default:
		}
	}

	// 写入协程：统一处理业务帧、慢消费者 resync 断连与协议级 Ping 心跳。
	// 通过 done 信号退出且永不关闭 out，杜绝扇入协程并发 send on closed channel。
	var writeWG sync.WaitGroup
	writeWG.Add(1)
	go func() {
		defer writeWG.Done()
		ping := time.NewTicker(wsPingPeriod)
		defer ping.Stop()
		for {
			select {
			case <-done:
				return
			case afterMs := <-activeConn.drainCh:
				setDisconnectReason(realtime.DisconnectShutdown)
				if frame, err := realtime.EncodeServerEvent(protoVer, realtime.TypeServerReconnect, "", "", 0, gin.H{
					"after_ms": afterMs,
					"reason":   "server_shutdown",
				}); err == nil {
					_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
					_ = conn.WriteMessage(websocket.TextMessage, frame)
				}
				_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
				_ = conn.WriteMessage(websocket.CloseMessage,
					websocket.FormatCloseMessage(websocket.CloseGoingAway, "server shutting down"))
				closeDone()
				_ = conn.Close()
				return
			case src := <-resyncCh:
				if frame, err := realtime.EncodeServerEvent(protoVer, realtime.TypeServerResync, "", "", 0, gin.H{
					"reason": "slow_consumer",
					"source": src,
				}); err == nil {
					_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
					_ = conn.WriteMessage(websocket.TextMessage, frame)
				}
				_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
				_ = conn.WriteMessage(websocket.CloseMessage,
					websocket.FormatCloseMessage(websocket.CloseTryAgainLater, "slow consumer: resync"))
				closeDone()
				_ = conn.Close()
				return
			case b := <-out:
				_ = conn.SetWriteDeadline(time.Now().Add(wsWriteWait))
				if err := conn.WriteMessage(websocket.TextMessage, b); err != nil {
					setDisconnectReason(realtime.DisconnectWriteError)
					closeDone()
					_ = conn.Close()
					return
				}
			case <-ping.C:
				_ = conn.SetWriteDeadline(time.Now().Add(wsWriteWait))
				if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
					setDisconnectReason(realtime.DisconnectWriteError)
					closeDone()
					_ = conn.Close()
					return
				}
			}
		}
	}()

	writeEvent := func(msgType, reqID, conv string, seq int64, data any) {
		b, err := realtime.EncodeServerEvent(protoVer, msgType, reqID, conv, seq, data)
		if err != nil {
			return
		}
		select {
		case <-done:
		case out <- b:
		default:
			triggerSlowResync(realtime.DropSourceConnOut)
		}
	}

	// 扇入订阅：unsub 关闭上游 ch 并监听 done，退出前等待全部扇入和写协程收敛，无泄漏无竞态。
	var mu sync.Mutex
	var globalUnsubs []func()
	convUnsubs := make(map[string]func())
	subscribedConvs := make(map[string]wsConvAuth)
	typingAuthCache := make(map[string]wsConvAuth)
	var subWG sync.WaitGroup
	var agentDedup *recentIDRing
	if !isGuest {
		agentDedup = newRecentIDRing()
	}

	updateVisitorConvRouting := func(pid string, b []byte) {
		if !isGuest {
			return
		}
		if !bytes.Contains(b, []byte(`"conversation.patch"`)) && !bytes.Contains(b, []byte(`"conversation.updated"`)) {
			return
		}
		var env struct {
			Type    string `json:"type"`
			Payload struct {
				AgentUserID  *uint64 `json:"agent_user_id"`
				SkillGroupID *uint64 `json:"skill_group_id"`
			} `json:"payload"`
		}
		if json.Unmarshal(b, &env) != nil {
			return
		}
		if env.Type != realtime.TypeConversationPatch && env.Type != realtime.TypeConversationUpdated {
			return
		}
		mu.Lock()
		if cur, ok := subscribedConvs[pid]; ok {
			cur.agentUserID = agentUserIDValue(env.Payload.AgentUserID)
			cur.skillGroupID = skillGroupIDValue(env.Payload.SkillGroupID)
			subscribedConvs[pid] = cur
		}
		mu.Unlock()
	}

	startFanIn := func(convPID string, ch <-chan []byte) {
		subWG.Add(1)
		go func() {
			defer subWG.Done()
			for {
				select {
				case <-done:
					return
				case b, ok := <-ch:
					if !ok {
						return
					}
					if agentDedup != nil {
						if fid := realtime.ExtractFrameID(b); fid != "" && agentDedup.SeenOrAdd(fid) {
							continue
						}
					}
					if convPID != "" {
						updateVisitorConvRouting(convPID, b)
					}
					framed := realtime.FormatBroadcastFrame(protoVer, b)
					select {
					case <-done:
						return
					case out <- framed:
					default:
						triggerSlowResync(realtime.DropSourceConnOut)
						return
					}
				}
			}
		}()
	}

	var agentConnID string
	var lastPGTouch time.Time
	tracker := s.agentConnTracker()
	if !isGuest {
		agentConnID, _ = tracker.Connect(c.Request.Context(), agentID)
		lastPGTouch = time.Now()
		skillGroupIDs := s.agentSkillGroupsForTenant(agentTenant, agentID)
		ch, unsub := s.AgentHub.SubscribeAgent(hub.AgentSubSpec{
			TenantID:      agentTenant,
			AgentUserID:   agentID,
			SkillGroupIDs: skillGroupIDs,
			Supervisor:    agentSupervisor,
		}, func() {
			triggerSlowResync(realtime.DropSourceAgentHub)
		})
		mu.Lock()
		globalUnsubs = append(globalUnsubs, unsub)
		mu.Unlock()
		startFanIn("", ch)
	}

	defer func() {
		reason, _ := disconnectReason.Load().(string)
		if reason == "" {
			reason = realtime.DisconnectNormal
		}
		rtMetrics.RecordDisconnect(role, protoVer, reason)

		closeDone()
		_ = conn.Close()
		mu.Lock()
		for _, u := range globalUnsubs {
			u()
		}
		for _, u := range convUnsubs {
			u()
		}
		convUnsubs = nil
		mu.Unlock()
		subWG.Wait()
		writeWG.Wait()
		s.unregisterActiveWSConn(activeConn)
		if quotaConnID != "" {
			s.Quotas.ReleaseConnection(context.Background(), quotaTenantID, quotaConnID)
		}
		if !isGuest && tracker.Disconnect(context.Background(), agentID, agentConnID) {
			if changed, err := s.Store.MarkAgentOfflineIfOnline(agentID); err == nil && changed {
				s.edgePublisher().PublishTenant(agentTenant, gin.H{
					"type":    realtime.TypePresenceUpdated,
					"payload": gin.H{"agent_user_id": agentID, "status": "offline"},
				})
			}
		}
	}()

	writeEvent(realtime.TypeAuthOK, "", "", 0, gin.H{
		"role":             role,
		"protocol_version": protoVer,
		"heartbeat_ms":     25000,
	})

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			if !websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
				setDisconnectReason(realtime.DisconnectReadError)
			}
			break
		}
		_ = conn.SetReadDeadline(time.Now().Add(wsPongWait))
		var msg realtime.ClientFrame
		if err := json.Unmarshal(data, &msg); err != nil {
			writeEvent(realtime.TypeError, "", "", 0, gin.H{"message": "bad json"})
			continue
		}
		payloadBytes := msg.EffectivePayload()

		switch msg.Type {
		case realtime.TypePing:
			if quotaConnID != "" {
				s.Quotas.HeartbeatConnection(context.Background(), quotaTenantID, quotaConnID)
			}
			if !isGuest && agentID > 0 {
				tracker.Heartbeat(context.Background(), agentID, agentConnID)
				// Redis 承接高频心跳续约，启用 Redis 时把 PG last_seen_at 写入降频到每 2 分钟一次。
				if !tracker.UsesRedis() || time.Since(lastPGTouch) >= 2*time.Minute {
					_ = s.Store.TouchPresence(agentID)
					lastPGTouch = time.Now()
				}
			}
			writeEvent(realtime.TypePong, msg.RequestID, "", 0, nil)

		case realtime.TypeConversationSubscribe:
			var p struct {
				ConversationPublicID string `json:"conversation_public_id"`
			}
			_ = json.Unmarshal(payloadBytes, &p)
			if p.ConversationPublicID == "" {
				p.ConversationPublicID = strings.TrimSpace(msg.Conv)
			}
			if p.ConversationPublicID == "" {
				continue
			}
			conv, err := s.Store.GetConversationByPublicID(p.ConversationPublicID)
			if err != nil {
				writeEvent(realtime.TypeError, msg.RequestID, p.ConversationPublicID, 0, gin.H{"message": "conversation not found"})
				continue
			}
			if isGuest && conv.VisitorID != visitorID {
				writeEvent(realtime.TypeError, msg.RequestID, p.ConversationPublicID, 0, gin.H{"message": "forbidden"})
				continue
			}
			if !isGuest && conv.TenantID != 0 && conv.TenantID != agentTenant {
				writeEvent(realtime.TypeError, msg.RequestID, p.ConversationPublicID, 0, gin.H{"message": "forbidden"})
				continue
			}
			pid := p.ConversationPublicID
			mu.Lock()
			_, alreadySub := subscribedConvs[pid]
			if !alreadySub && len(subscribedConvs) >= 64 {
				mu.Unlock()
				writeEvent(realtime.TypeError, msg.RequestID, pid, 0, gin.H{"message": "too many subscriptions"})
				continue
			}
			subscribedConvs[pid] = wsConvAuth{
				tenantID:     conv.TenantID,
				visitorID:    conv.VisitorID,
				agentUserID:  agentUserIDValue(conv.AgentUserID),
				skillGroupID: skillGroupIDValue(conv.SkillGroupID),
			}
			var ch chan []byte
			var internalCh chan []byte
			if !alreadySub {
				ch = s.Hub.SubscribeWithSlow(pid, func() {
					triggerSlowResync(realtime.DropSourceHub)
				})
				if !isGuest {
					internalCh = s.Hub.SubscribeInternalWithSlow(pid, func() {
						triggerSlowResync(realtime.DropSourceHub)
					})
					pubCh := ch
					intCh := internalCh
					convUnsubs[pid] = func() {
						s.Hub.Unsubscribe(pid, pubCh)
						s.Hub.UnsubscribeInternal(pid, intCh)
					}
				} else {
					pubCh := ch
					convUnsubs[pid] = func() { s.Hub.Unsubscribe(pid, pubCh) }
				}
			}
			mu.Unlock()
			if ch != nil {
				startFanIn(pid, ch)
			}
			if internalCh != nil {
				startFanIn("", internalCh)
			}
			writeEvent(realtime.TypeSubscribed, msg.RequestID, pid, conv.LastSeq, gin.H{
				"conversation_public_id": pid,
				"last_seq":               conv.LastSeq,
			})

		case realtime.TypeConversationUnsubscribe:
			var p struct {
				ConversationPublicID string `json:"conversation_public_id"`
			}
			_ = json.Unmarshal(payloadBytes, &p)
			if p.ConversationPublicID == "" {
				p.ConversationPublicID = strings.TrimSpace(msg.Conv)
			}
			pid := p.ConversationPublicID
			if pid == "" {
				continue
			}
			mu.Lock()
			unsub := convUnsubs[pid]
			delete(convUnsubs, pid)
			delete(subscribedConvs, pid)
			mu.Unlock()
			if unsub != nil {
				unsub()
			}
			writeEvent(realtime.TypeUnsubscribed, msg.RequestID, pid, 0, gin.H{
				"conversation_public_id": pid,
			})

		case realtime.TypeSync:
			var p wsSyncPayload
			_ = json.Unmarshal(payloadBytes, &p)
			if p.ConversationPublicID == "" {
				p.ConversationPublicID = strings.TrimSpace(msg.Conv)
			}
			actor := realtimeActor{
				isGuest:      isGuest,
				visitorID:    visitorID,
				agentID:      agentID,
				agentTenant:  agentTenant,
				isSupervisor: agentSupervisor,
			}
			syncData, lastSeq, errMsg := s.executeRealtimeSync(actor, p)
			if errMsg != "" {
				writeEvent(realtime.TypeError, msg.RequestID, p.ConversationPublicID, 0, gin.H{"message": errMsg})
				continue
			}
			writeEvent(realtime.TypeSyncResult, msg.RequestID, p.ConversationPublicID, lastSeq, syncData)

		case realtime.TypeTyping:
			var p wsTypingPayload
			if err := json.Unmarshal(payloadBytes, &p); err != nil {
				continue
			}
			if p.ConversationPublicID == "" {
				p.ConversationPublicID = strings.TrimSpace(msg.Conv)
			}
			if p.ConversationPublicID == "" {
				continue
			}
			pid := p.ConversationPublicID
			mu.Lock()
			convAuth, ok := subscribedConvs[pid]
			if !ok {
				convAuth, ok = typingAuthCache[pid]
			}
			mu.Unlock()
			if !ok {
				conv, err := s.Store.GetConversationByPublicID(pid)
				if err != nil {
					continue
				}
				if isGuest {
					if conv.VisitorID != visitorID {
						continue
					}
				} else if conv.TenantID != 0 && conv.TenantID != agentTenant {
					continue
				}
				convAuth = wsConvAuth{
					tenantID:     conv.TenantID,
					visitorID:    conv.VisitorID,
					agentUserID:  agentUserIDValue(conv.AgentUserID),
					skillGroupID: skillGroupIDValue(conv.SkillGroupID),
				}
				mu.Lock()
				if len(typingAuthCache) < 64 {
					typingAuthCache[pid] = convAuth
				}
				mu.Unlock()
			}
			if isGuest {
				if convAuth.visitorID != visitorID {
					continue
				}
				preview := strings.TrimSpace(p.Preview)
				if r := []rune(preview); len(r) > 120 {
					preview = string(r[:120]) + "…"
				}
				s.publishVisitorTyping(convAuth, pid, p.Typing, preview)
			} else {
				if convAuth.tenantID != 0 && convAuth.tenantID != agentTenant {
					continue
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

		case realtime.TypeMessageSend:
			var p wsSendPayload
			if err := json.Unmarshal(payloadBytes, &p); err != nil {
				writeEvent(realtime.TypeError, msg.RequestID, "", 0, gin.H{"message": "bad payload"})
				continue
			}
			if p.ConversationPublicID == "" {
				p.ConversationPublicID = strings.TrimSpace(msg.Conv)
			}
			actor := realtimeActor{
				isGuest:      isGuest,
				visitorID:    visitorID,
				agentID:      agentID,
				agentTenant:  agentTenant,
				isSupervisor: agentSupervisor,
			}
			ackData, seq, errMsg := s.executeRealtimeSend(actor, p)
			if errMsg != "" {
				writeEvent(realtime.TypeError, msg.RequestID, p.ConversationPublicID, 0, gin.H{"message": errMsg})
				continue
			}
			writeEvent(realtime.TypeMessageAck, msg.RequestID, p.ConversationPublicID, seq, ackData)

		case realtime.TypeMessageDelivered:
			var p wsDeliveredPayload
			if err := json.Unmarshal(payloadBytes, &p); err != nil {
				writeEvent(realtime.TypeError, msg.RequestID, "", 0, gin.H{"message": "bad payload"})
				continue
			}
			if p.ConversationPublicID == "" {
				p.ConversationPublicID = strings.TrimSpace(msg.Conv)
			}
			actor := realtimeActor{
				isGuest:      isGuest,
				visitorID:    visitorID,
				siteID:       visitorSiteID,
				agentID:      agentID,
				agentTenant:  agentTenant,
				isSupervisor: agentSupervisor,
			}
			res, seq, errMsg := s.executeRealtimeDelivered(actor, p)
			if errMsg != "" {
				writeEvent(realtime.TypeError, msg.RequestID, p.ConversationPublicID, 0, gin.H{"message": errMsg})
				continue
			}
			if msg.RequestID != "" {
				writeEvent(realtime.TypeMessageDelivered, msg.RequestID, p.ConversationPublicID, seq, res)
			}

		case realtime.TypeCallInvite, realtime.TypeCallAccept, realtime.TypeCallReject, realtime.TypeCallHangup, realtime.TypeCallSignal:
			var p wsCallPayload
			if err := json.Unmarshal(payloadBytes, &p); err != nil {
				writeEvent(realtime.TypeError, msg.RequestID, "", 0, gin.H{"message": "bad payload"})
				continue
			}
			if p.ConversationPublicID == "" {
				p.ConversationPublicID = strings.TrimSpace(msg.Conv)
			}
			actor := realtimeActor{
				isGuest:      isGuest,
				visitorID:    visitorID,
				siteID:       visitorSiteID,
				agentID:      agentID,
				agentTenant:  agentTenant,
				isSupervisor: agentSupervisor,
			}
			res, errMsg := s.executeRealtimeCall(actor, msg.Type, p)
			if errMsg != "" {
				writeEvent(realtime.TypeError, msg.RequestID, p.ConversationPublicID, 0, gin.H{"message": errMsg})
				continue
			}
			if msg.RequestID != "" {
				writeEvent(msg.Type, msg.RequestID, p.ConversationPublicID, 0, res)
			}
		}
	}
}
