package api

import (
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/im/internal/authjwt"
	"github.com/go-admin-kit/services/im/internal/model"
	"github.com/go-admin-kit/services/im/internal/store/im"
	"github.com/go-admin-kit/services/shared/pkg/consoleauth"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	"github.com/go-admin-kit/services/shared/pkg/wsticket"
	"github.com/gorilla/websocket"
)

const imWSTicketScope = "im_ws"

var (
	wsWriteWait  = 10 * time.Second
	wsPongWait   = 60 * time.Second
	wsPingPeriod = (wsPongWait * 9) / 10
)

type wsConvAuth struct {
	tenantID  uint64
	visitorID uint64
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

type wsClientMsg struct {
	Type      string          `json:"type"`
	RequestID string          `json:"request_id"`
	Payload   json.RawMessage `json:"payload"`
}

type wsSendPayload struct {
	ConversationPublicID string         `json:"conversation_public_id"`
	ClientMsgID          string         `json:"client_msg_id"`
	MsgType              string         `json:"msg_type"`
	Visibility           string         `json:"visibility"`
	Content              map[string]any `json:"content"`
}

type wsTypingPayload struct {
	ConversationPublicID string `json:"conversation_public_id"`
	Typing               bool   `json:"typing"`
	Preview              string `json:"preview,omitempty"`
}

// CreateWebSocketTicket handles POST /api/v1/im/ws/ticket and POST /api/v1/im/agent/ws/ticket —
// 签发 60 秒一次性坐席 WS 握手票据，使坐席端不再把长期 Access JWT 拼在 /im/ws?token= URL 中。
func (s *Server) CreateWebSocketTicket(c *gin.Context) {
	agent, ok := s.requireAgent(c)
	if !ok {
		return
	}
	ticket, err := wsticket.Mint(s.Secret, imWSTicketScope, agent.UserID, agent.TenantID, agent.Username, wsticket.DefaultTTL)
	if err != nil {
		Fail(c, http.StatusInternalServerError, "failed to create websocket ticket")
		return
	}
	OK(c, gin.H{"ticket": ticket})
}

// GET /im/ws?ticket=...（坐席一次性票据）或 ?token=...（访客 guest token / 坐席受控回退）
func (s *Server) WebSocket(c *gin.Context) {
	var (
		isGuest     bool
		visitorID   uint64
		agentID     uint64
		agentTenant uint64
	)
	if ticket := strings.TrimSpace(c.Query("ticket")); ticket != "" {
		claims, err := s.wsTicketStore().Consume(s.Secret, imWSTicketScope, ticket)
		if err != nil {
			Fail(c, http.StatusUnauthorized, "invalid websocket ticket")
			return
		}
		// 若握手同时经过网关 ForwardAuth 或携带 Bearer/控制台 Cookie，继续校验权限与吊销状态，
		// 防止已吊销会话或越权账号借用未过期票据。
		if id, ok := gatewayauth.IdentityFromGinContext(c); ok {
			if !hasIMAgentGatewayPermission(c) {
				Fail(c, http.StatusForbidden, "insufficient permissions")
				return
			}
			if uint64(id.UserID) != claims.UserID {
				Fail(c, http.StatusForbidden, "ticket identity mismatch")
				return
			}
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
				}
			}
		}
		agentID = claims.UserID
		agentTenant = resolveAgentTenantID(c, claims.TenantID)
	} else {
		token := strings.TrimSpace(c.Query("token"))
		if token == "" {
			token = bearer(c)
		}
		if token != "" {
			if g, err := authjwt.ParseGuest(s.Secret, token); err == nil {
				isGuest = true
				visitorID = g.VisitorID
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
			}
		}
	}

	upgrader := websocket.Upgrader{
		CheckOrigin: s.checkWSOrigin,
	}
	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(64 * 1024)
	_ = conn.SetReadDeadline(time.Now().Add(wsPongWait))
	conn.SetPongHandler(func(string) error {
		_ = conn.SetReadDeadline(time.Now().Add(wsPongWait))
		return nil
	})

	out := make(chan []byte, 64)
	done := make(chan struct{})
	var closeDoneOnce sync.Once
	closeDone := func() { closeDoneOnce.Do(func() { close(done) }) }

	// 写入协程：统一处理业务帧与协议级 Ping 心跳，设置写超时并在写失败时主动断连。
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
			case b := <-out:
				_ = conn.SetWriteDeadline(time.Now().Add(wsWriteWait))
				if err := conn.WriteMessage(websocket.TextMessage, b); err != nil {
					closeDone()
					_ = conn.Close()
					return
				}
			case <-ping.C:
				_ = conn.SetWriteDeadline(time.Now().Add(wsWriteWait))
				if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
					closeDone()
					_ = conn.Close()
					return
				}
			}
		}
	}()

	writeJSON := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		select {
		case <-done:
		case out <- b:
		default:
		}
	}

	// 扇入订阅：unsub 关闭上游 ch 并监听 done，退出前等待全部扇入和写协程收敛，无泄漏无竞态。
	var mu sync.Mutex
	var unsubs []func()
	subscribedConvs := make(map[string]wsConvAuth)
	typingAuthCache := make(map[string]wsConvAuth)
	var subWG sync.WaitGroup

	addSub := func(ch <-chan []byte, unsub func()) {
		mu.Lock()
		unsubs = append(unsubs, unsub)
		mu.Unlock()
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
					select {
					case <-done:
						return
					case out <- b:
					default:
					}
				}
			}
		}()
	}

	if !isGuest {
		s.trackAgentWSConnect(agentID)
		ch := s.AgentHub.Subscribe(agentTenant)
		addSub(ch, func() { s.AgentHub.Unsubscribe(agentTenant, ch) })
	}

	defer func() {
		closeDone()
		_ = conn.Close()
		mu.Lock()
		for _, u := range unsubs {
			u()
		}
		mu.Unlock()
		subWG.Wait()
		writeWG.Wait()
		if !isGuest && s.trackAgentWSDisconnect(agentID) {
			if changed, err := s.Store.MarkAgentOfflineIfOnline(agentID); err == nil && changed {
				s.AgentHub.Publish(agentTenant, gin.H{
					"type":    "presence.updated",
					"payload": gin.H{"agent_user_id": agentID, "status": "offline"},
				})
			}
		}
	}()

	writeJSON(gin.H{
		"type": "auth_ok",
		"payload": gin.H{
			"role": map[bool]string{true: "visitor", false: "agent"}[isGuest],
		},
	})

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			break
		}
		_ = conn.SetReadDeadline(time.Now().Add(wsPongWait))
		var msg wsClientMsg
		if err := json.Unmarshal(data, &msg); err != nil {
			writeJSON(gin.H{"type": "error", "payload": gin.H{"message": "bad json"}})
			continue
		}
		switch msg.Type {
		case "ping":
			if !isGuest && agentID > 0 {
				_ = s.Store.TouchPresence(agentID)
			}
			writeJSON(gin.H{"type": "pong"})
		case "conversation.subscribe":
			var p struct {
				ConversationPublicID string `json:"conversation_public_id"`
			}
			_ = json.Unmarshal(msg.Payload, &p)
			if p.ConversationPublicID == "" {
				continue
			}
			conv, err := s.Store.GetConversationByPublicID(p.ConversationPublicID)
			if err != nil {
				writeJSON(gin.H{"type": "error", "payload": gin.H{"message": "conversation not found"}})
				continue
			}
			if isGuest && conv.VisitorID != visitorID {
				writeJSON(gin.H{"type": "error", "payload": gin.H{"message": "forbidden"}})
				continue
			}
			if !isGuest && conv.TenantID != 0 && conv.TenantID != agentTenant {
				writeJSON(gin.H{"type": "error", "payload": gin.H{"message": "forbidden"}})
				continue
			}
			pid := p.ConversationPublicID
			mu.Lock()
			_, alreadySub := subscribedConvs[pid]
			if !alreadySub && len(subscribedConvs) >= 64 {
				mu.Unlock()
				writeJSON(gin.H{"type": "error", "payload": gin.H{"message": "too many subscriptions"}})
				continue
			}
			subscribedConvs[pid] = wsConvAuth{tenantID: conv.TenantID, visitorID: conv.VisitorID}
			mu.Unlock()
			if !alreadySub {
				ch := s.Hub.Subscribe(pid)
				addSub(ch, func() { s.Hub.Unsubscribe(pid, ch) })
			}
			writeJSON(gin.H{"type": "subscribed", "payload": gin.H{"conversation_public_id": p.ConversationPublicID}})
		case "typing":
			var p wsTypingPayload
			if err := json.Unmarshal(msg.Payload, &p); err != nil || p.ConversationPublicID == "" {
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
				convAuth = wsConvAuth{tenantID: conv.TenantID, visitorID: conv.VisitorID}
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
				s.AgentHub.Publish(convAuth.tenantID, gin.H{
					"type": "typing",
					"payload": gin.H{
						"conversation_public_id": pid,
						"sender":                 "visitor",
						"typing":                 p.Typing,
						"preview":                preview,
					},
				})
			} else {
				if convAuth.tenantID != 0 && convAuth.tenantID != agentTenant {
					continue
				}
				s.Hub.Publish(pid, gin.H{
					"type": "typing",
					"payload": gin.H{
						"conversation_public_id": pid,
						"sender":                 "agent",
						"typing":                 p.Typing,
					},
				})
			}
		case "message.send":
			var p wsSendPayload
			if err := json.Unmarshal(msg.Payload, &p); err != nil || p.ConversationPublicID == "" || p.Content == nil {
				writeJSON(gin.H{"type": "error", "request_id": msg.RequestID, "payload": gin.H{"message": "bad payload"}})
				continue
			}
			if p.MsgType == "" {
				p.MsgType = "text"
			}
			conv, err := s.Store.GetConversationByPublicID(p.ConversationPublicID)
			if err != nil {
				writeJSON(gin.H{"type": "error", "request_id": msg.RequestID, "payload": gin.H{"message": "conversation not found"}})
				continue
			}
			var senderType string
			var senderID uint64
			visibility := "public"
			if isGuest {
				if conv.VisitorID != visitorID {
					writeJSON(gin.H{"type": "error", "request_id": msg.RequestID, "payload": gin.H{"message": "forbidden"}})
					continue
				}
				if !s.allowVisitorWS(visitorID) {
					writeJSON(gin.H{"type": "error", "request_id": msg.RequestID, "payload": gin.H{"message": "rate limited"}})
					continue
				}
				if s.visitorBanned(visitorID) {
					writeJSON(gin.H{"type": "error", "request_id": msg.RequestID, "payload": gin.H{"message": "您已被限制发言"}})
					continue
				}
				senderType = "visitor"
				senderID = visitorID
			} else {
				if conv.TenantID != 0 && conv.TenantID != agentTenant {
					writeJSON(gin.H{"type": "error", "request_id": msg.RequestID, "payload": gin.H{"message": "forbidden"}})
					continue
				}
				senderType = "agent"
				senderID = agentID
				if strings.EqualFold(strings.TrimSpace(p.Visibility), "internal") || p.MsgType == "internal_note" {
					visibility = "internal"
					if p.MsgType == "internal_note" {
						p.MsgType = "text"
					}
				}
				if visibility != "internal" && (conv.Status == "queued" || conv.AgentUserID == nil) {
					_ = s.Store.AssignConversation(conv, agentID)
				}
			}
			if p.MsgType == "card" {
				if err := sanitizeCardContent(p.Content); err != nil {
					writeJSON(gin.H{"type": "error", "request_id": msg.RequestID, "payload": gin.H{"message": err.Error()}})
					continue
				}
			}
			var clientID *string
			if p.ClientMsgID != "" {
				clientID = &p.ClientMsgID
			}
			// 敏感词：与 REST 路径同规则（block 拒发 / mask 打码），内部备注跳过
			if p.MsgType == "text" && visibility != "internal" {
				if t, ok := p.Content["text"].(string); ok {
					masked, blocked := s.applySensitive(conv.TenantID, t)
					if blocked {
						writeJSON(gin.H{"type": "error", "request_id": msg.RequestID, "payload": gin.H{"message": sensitiveBlockedMsg}})
						continue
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
				Content:        store.JSONText(p.Content),
			}
			if err := s.Store.CreateMessage(m); err != nil {
				writeJSON(gin.H{"type": "error", "request_id": msg.RequestID, "payload": gin.H{"message": err.Error()}})
				continue
			}
			// 幂等重放：只回 ack（同 seq/id），不重播事件、不再触发 bot
			if m.Replayed {
				writeJSON(gin.H{
					"type":       "message.ack",
					"request_id": msg.RequestID,
					"payload":    gin.H{"client_msg_id": p.ClientMsgID, "seq": m.Seq, "id": m.ID},
				})
				continue
			}
			if visibility != "internal" {
				if senderType == "agent" {
					s.Store.MarkFirstAgentReply(conv.ID, m.CreatedAt)
				}
				// 发消息隐含已读之前的所有消息
				if _, err := s.Store.MarkRead(conv, senderType, m.Seq); err == nil {
					s.publishRead(conv, senderType, m.Seq)
				}
				conv.LastSeq = m.Seq
				conv.LastMessageAt = &m.CreatedAt
				conv.LastMessagePreview = store.MessagePreview(m)
			} else {
				conv.LastSeq = m.Seq
			}
			conv2 := conv
			outMsg := gin.H{
				"type": "message.new",
				"payload": gin.H{
					"message":                m,
					"conversation_public_id": p.ConversationPublicID,
				},
			}
			if visibility == "internal" {
				s.AgentHub.Publish(conv.TenantID, outMsg)
			} else {
				s.Hub.Publish(p.ConversationPublicID, outMsg)
				s.AgentHub.Publish(conv.TenantID, gin.H{"type": "conversation.updated", "payload": conv2})
			}
			writeJSON(gin.H{
				"type":       "message.ack",
				"request_id": msg.RequestID,
				"payload":    gin.H{"client_msg_id": p.ClientMsgID, "seq": m.Seq, "id": m.ID},
			})
			// M4+ bot 路径（与 HTTP 发送相同，支持文本与图片 Vision）
			if senderType == "visitor" && conv2 != nil {
				s.afterVisitorMessage(conv2, m)
			}
		}
	}
}
