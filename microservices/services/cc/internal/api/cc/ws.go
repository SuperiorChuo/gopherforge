package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/cc/internal/authjwt"
	"github.com/go-admin-kit/services/shared/pkg/consoleauth"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	"github.com/go-admin-kit/services/shared/pkg/wsticket"
	"github.com/gorilla/websocket"
)

const ccWSTicketScope = "cc_ws"

const (
	wsWriteWait  = 10 * time.Second
	wsPongWait   = 60 * time.Second
	wsPingPeriod = (wsPongWait * 9) / 10
)

func (s *Server) checkWSOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	for _, allowed := range s.WSAllowedOrigins {
		if allowed == "*" || strings.EqualFold(allowed, origin) {
			return true
		}
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

// CreateWebSocketTicket handles POST /api/v1/cc/ws/ticket — 签发 60 秒一次性
// 握手票据，使浏览器不再将长期 Access JWT 暴露在 /api/v1/cc/ws?token= 日志中。
func (s *Server) CreateWebSocketTicket(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	ticket, err := wsticket.Mint(s.Secret, ccWSTicketScope, agent.UserID, agent.TenantID, agent.Username, wsticket.DefaultTTL)
	if err != nil {
		fail(c, http.StatusInternalServerError, "failed to create websocket ticket")
		return
	}
	ok(c, gin.H{"ticket": ticket})
}

// WebSocket handles GET /api/v1/cc/ws — 坐席浏览器实时话务事件通道（来电弹屏底座）。
//
// 优先消费 POST /api/v1/cc/ws/ticket 签发的 60 秒一次性票据（?ticket=）；
// 网关透传头必须同时携带 cc:read/cc:write 权限；legacy ?token=/Bearer 在配置了
// AuthVerifier 时实时向 auth-service /internal/verify 核验吊销与权限，生产环境
// 未配置 AuthVerifier 时 fail closed，仅接受一次性票据。
func (s *Server) WebSocket(c *gin.Context) {
	if s.Hub == nil {
		fail(c, http.StatusServiceUnavailable, "websocket hub unavailable")
		return
	}
	var userID, tenantID uint64
	if ticket := strings.TrimSpace(c.Query("ticket")); ticket != "" {
		claims, err := s.wsTicketStore().Consume(s.Secret, ccWSTicketScope, ticket)
		if err != nil {
			fail(c, http.StatusUnauthorized, "invalid websocket ticket")
			return
		}
		userID = claims.UserID
		tenantID = claims.TenantID
	} else if id, ok := gatewayauth.IdentityFromGinContext(c); ok {
		if allowed, _ := gatewayauth.HasAnyPermission(c.GetHeader(gatewayauth.HeaderPermissions), "cc:read", "cc:write"); !allowed {
			fail(c, http.StatusForbidden, "insufficient permissions")
			return
		}
		userID = uint64(id.UserID)
		tenantID = authjwt.NormalizeTenantID(uint64(id.TenantID))
	} else {
		token := strings.TrimSpace(c.Query("token"))
		fromCookie := false
		if token == "" {
			token = bearer(c)
		}
		if token == "" {
			if cookieVal, err := c.Cookie(consoleauth.SessionCookieName); err == nil {
				if trimmed := strings.TrimSpace(cookieVal); trimmed != "" {
					token = trimmed
					fromCookie = true
				}
			}
		}
		if token == "" {
			fail(c, http.StatusUnauthorized, "missing token")
			return
		}
		if s.AuthVerifier != nil {
			var (
				claims *authjwt.AgentClaims
				err    error
			)
			if fromCookie {
				claims, err = s.AuthVerifier.VerifyCCAgentCookie(c.Request.Context(), token)
			} else {
				claims, err = s.AuthVerifier.VerifyCCAgent(c.Request.Context(), token)
			}
			if err != nil {
				switch {
				case errors.Is(err, authjwt.ErrForbidden):
					fail(c, http.StatusForbidden, "insufficient permissions")
				case errors.Is(err, authjwt.ErrVerifyUpstream):
					fail(c, http.StatusServiceUnavailable, "auth service unavailable")
				default:
					fail(c, http.StatusUnauthorized, "invalid token")
				}
				return
			}
			userID = claims.UserID
			tenantID = claims.TenantID
		} else if s.ProductionMode {
			fail(c, http.StatusUnauthorized, "websocket ticket required")
			return
		} else {
			claims, err := authjwt.ParseAgent(s.Secret, token)
			if err != nil {
				fail(c, http.StatusUnauthorized, "invalid token")
				return
			}
			userID = claims.UserID
			tenantID = claims.TenantID
		}
	}

	wsUpgrader := websocket.Upgrader{
		CheckOrigin: s.checkWSOrigin,
	}
	conn, err := wsUpgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	send, unregister := s.Hub.Register(userID, tenantID)
	defer unregister()

	// 读协程：处理 ping/关闭并驱动 pong 续期。客户端断开由 ReadMessage 出错感知。
	conn.SetReadDeadline(time.Now().Add(wsPongWait))
	conn.SetPongHandler(func(string) error {
		conn.SetReadDeadline(time.Now().Add(wsPongWait))
		return nil
	})
	readErr := make(chan struct{})
	go func() {
		defer close(readErr)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	// 建连回执，让前端知道通道已就绪。
	_ = conn.WriteJSON(gin.H{"type": "connected"})

	ping := time.NewTicker(wsPingPeriod)
	defer ping.Stop()
	for {
		select {
		case b, ok := <-send:
			if !ok {
				return // 被 hub 踢除（慢消费者）
			}
			conn.SetWriteDeadline(time.Now().Add(wsWriteWait))
			if err := conn.WriteMessage(websocket.TextMessage, b); err != nil {
				return
			}
		case <-ping.C:
			conn.SetWriteDeadline(time.Now().Add(wsWriteWait))
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		case <-readErr:
			return
		}
	}
}
