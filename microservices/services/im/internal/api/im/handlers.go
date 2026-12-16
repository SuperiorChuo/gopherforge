package api

import (
	"context"
	"errors"
	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/im/internal/authjwt"
	"github.com/go-admin-kit/services/im/internal/bot"
	"github.com/go-admin-kit/services/im/internal/hub"
	"github.com/go-admin-kit/services/im/internal/kbclient"
	"github.com/go-admin-kit/services/im/internal/sensitive"
	"github.com/go-admin-kit/services/im/internal/storage"
	"github.com/go-admin-kit/services/im/internal/store/im"
	"github.com/go-admin-kit/services/shared/pkg/consoleauth"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	"github.com/go-admin-kit/services/shared/pkg/notifyclient"
	"github.com/go-admin-kit/services/shared/pkg/wsticket"
	"gorm.io/gorm"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultBotMaxConcurrent = 16
	defaultQAMaxConcurrent  = 16
	defaultNotifyConcurrent = 16
	defaultAsyncSemWait     = 50 * time.Millisecond
	defaultBotWorkerTimeout = 45 * time.Second
	defaultQAWorkerTimeout  = 45 * time.Second
)

type botCancelEntry struct {
	token  string
	cancel context.CancelFunc
}

type Server struct {
	Store    *store.Store
	Hub      *hub.Hub
	AgentHub *hub.AgentHub
	Secret   string
	// Bot 是可选的 AI / stub 客户端（M4）。
	Bot             bot.Client
	BotSystemPrompt string
	AIEnabled       bool
	// KBVector 可选的 ai-service 向量检索（M1.5）；nil = 仅关键词。
	KBVector *kbclient.Client
	// Notify 可选的站内信推送（转人工站内信）；nil = 禁用。
	Notify *notifyclient.Client
	// Storage 持有附件对象（栈内为 MinIO，开发环境为本地）。
	Storage storage.Store
	// UploadDir 是遗留本地目录，作为对象存储前上传文件
	// 的读回退保留。
	UploadDir string
	// Limits 对公开嵌入端点做频率限制；nil 禁用（单元测试）。
	Limits *Limits
	// SensitiveWords 对文本消息中命中的子串打码（M6）。
	// 进程级 env 兜底词，仅打码；控制台词库见 Sensitive。
	SensitiveWords []string
	// Sensitive 是基于数据库的租户词库缓存（控制台管理、
	// 打码/拦截、热生效）。nil = 仅 env 词。
	Sensitive *sensitive.Cache
	// WSTickets 签发与单次消费坐席 /im/ws 握手票据（避免长期 JWT 进入 URL/日志）。
	WSTickets     *wsticket.Store
	wsTicketsOnce sync.Once
	// AuthVerifier 向 auth-service /internal/verify 核验非 ForwardAuth 路径的 JWT 吊销与 RBAC。
	AuthVerifier *authjwt.Verifier
	// ProductionMode 为 true 且未配置 AuthVerifier 时，拒绝回退至仅验签的本地 ParseAgent。
	ProductionMode bool

	// activeAgentConns 跟踪每个坐席当前活跃 WS 连接数；最后一条断开时自动置 offline。
	agentConnMu      sync.Mutex
	activeAgentConns map[uint64]int

	// BotMaxConcurrent / QAMaxConcurrent 限制异步机器人回复与 AI 质检的最大并发 worker 数（默认 16）。
	// AsyncSemWait 为槽位饱和时的短暂等待上限（默认 50ms，负数表示不等待直接丢弃）；
	// BotWorkerTimeout / QAWorkerTimeout 限制后台 worker 的总上下文超时（默认 45s）。
	BotMaxConcurrent int
	QAMaxConcurrent  int
	AsyncSemWait     time.Duration
	BotWorkerTimeout time.Duration
	QAWorkerTimeout  time.Duration

	asyncOnce   sync.Once
	botSem      chan struct{}
	qaSem       chan struct{}
	notifySem   chan struct{}
	botCancelMu sync.Mutex
	botCancels  map[uint64]botCancelEntry
}

func (s *Server) initAsyncControls() {
	s.asyncOnce.Do(func() {
		botCap := s.BotMaxConcurrent
		if botCap <= 0 {
			botCap = defaultBotMaxConcurrent
		}
		qaCap := s.QAMaxConcurrent
		if qaCap <= 0 {
			qaCap = defaultQAMaxConcurrent
		}
		s.botSem = make(chan struct{}, botCap)
		s.qaSem = make(chan struct{}, qaCap)
		s.notifySem = make(chan struct{}, defaultNotifyConcurrent)
	})
}

func (s *Server) botSemaphore() chan struct{} {
	s.initAsyncControls()
	return s.botSem
}

func (s *Server) qaSemaphore() chan struct{} {
	s.initAsyncControls()
	return s.qaSem
}

func (s *Server) notifySemaphore() chan struct{} {
	s.initAsyncControls()
	return s.notifySem
}

func (s *Server) asyncSemWait() time.Duration {
	if s.AsyncSemWait < 0 {
		return 0
	}
	if s.AsyncSemWait == 0 {
		return defaultAsyncSemWait
	}
	return s.AsyncSemWait
}

func (s *Server) botWorkerTimeout() time.Duration {
	if s.BotWorkerTimeout > 0 {
		return s.BotWorkerTimeout
	}
	return defaultBotWorkerTimeout
}

func (s *Server) qaWorkerTimeout() time.Duration {
	if s.QAWorkerTimeout > 0 {
		return s.QAWorkerTimeout
	}
	return defaultQAWorkerTimeout
}

func acquireSem(sem chan struct{}, wait time.Duration) bool {
	select {
	case sem <- struct{}{}:
		return true
	default:
	}
	if wait <= 0 {
		return false
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case sem <- struct{}{}:
		return true
	case <-timer.C:
		return false
	}
}

func (s *Server) registerBotWorker(convID uint64, token string, cancel context.CancelFunc) {
	s.botCancelMu.Lock()
	if s.botCancels == nil {
		s.botCancels = make(map[uint64]botCancelEntry)
	}
	prev, exists := s.botCancels[convID]
	s.botCancels[convID] = botCancelEntry{token: token, cancel: cancel}
	s.botCancelMu.Unlock()
	if exists && prev.cancel != nil {
		prev.cancel()
	}
}

func (s *Server) finishBotWorker(convID uint64, token string, cancel context.CancelFunc) {
	cancel()
	s.botCancelMu.Lock()
	if cur, ok := s.botCancels[convID]; ok && cur.token == token {
		delete(s.botCancels, convID)
	}
	s.botCancelMu.Unlock()
}

func (s *Server) trackAgentWSConnect(agentID uint64) {
	if agentID == 0 {
		return
	}
	s.agentConnMu.Lock()
	if s.activeAgentConns == nil {
		s.activeAgentConns = make(map[uint64]int)
	}
	s.activeAgentConns[agentID]++
	s.agentConnMu.Unlock()
}

func (s *Server) trackAgentWSDisconnect(agentID uint64) bool {
	if agentID == 0 {
		return false
	}
	s.agentConnMu.Lock()
	defer s.agentConnMu.Unlock()
	if s.activeAgentConns == nil {
		return false
	}
	if s.activeAgentConns[agentID] > 1 {
		s.activeAgentConns[agentID]--
		return false
	}
	delete(s.activeAgentConns, agentID)
	return true
}

func (s *Server) wsTicketStore() *wsticket.Store {
	s.wsTicketsOnce.Do(func() {
		if s.WSTickets == nil {
			s.WSTickets = wsticket.NewStore()
		}
	})
	return s.WSTickets
}

func OK(c *gin.Context, data any) {
	// 与脚手架前端约定：业务成功 code == 200
	c.JSON(http.StatusOK, gin.H{"code": 200, "message": "ok", "data": data})
}

func errorsIsNotFound(err error) bool {
	return err != nil && errors.Is(err, gorm.ErrRecordNotFound)
}

func Fail(c *gin.Context, httpCode int, msg string) {
	c.JSON(httpCode, gin.H{"code": httpCode, "message": msg, "data": nil})
}

func bearer(c *gin.Context) string {
	h := c.GetHeader("Authorization")
	if strings.HasPrefix(strings.ToLower(h), "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func (s *Server) requireGuest(c *gin.Context) (*authjwt.GuestClaims, bool) {
	tok := bearer(c)
	if tok == "" {
		Fail(c, http.StatusUnauthorized, "missing guest token")
		return nil, false
	}
	claims, err := authjwt.ParseGuest(s.Secret, tok)
	if err != nil {
		Fail(c, http.StatusUnauthorized, "invalid guest token")
		return nil, false
	}
	return claims, true
}

// resolveAgentTenantID 优先取 X-Auth-Tenant-ID（网关），其次 JWT claim，否则默认 1。
func resolveAgentTenantID(c *gin.Context, jwtTenant uint64) uint64 {
	if h := c.GetHeader("X-Auth-Tenant-ID"); h != "" {
		if n, err := strconv.ParseUint(h, 10, 64); err == nil && n > 0 {
			return n
		}
	}
	return authjwt.NormalizeTenantID(jwtTenant)
}

func hasIMAgentGatewayPermission(c *gin.Context) bool {
	if allowed, _ := gatewayauth.HasAnyPermission(c.GetHeader(gatewayauth.HeaderPermissions), "im:agent:access", "im:admin:manage"); allowed {
		return true
	}
	if id, ok := gatewayauth.IdentityFromGinContext(c); ok && id.PlatformAdmin {
		return true
	}
	return false
}

func (s *Server) verifyAgentToken(c *gin.Context, tok string, fromCookie bool, failClosedMsg string) (*authjwt.AgentClaims, bool) {
	if s.AuthVerifier != nil {
		var (
			claims *authjwt.AgentClaims
			err    error
		)
		if fromCookie {
			claims, err = s.AuthVerifier.VerifyIMAgentCookie(c.Request.Context(), tok)
		} else {
			claims, err = s.AuthVerifier.VerifyIMAgent(c.Request.Context(), tok)
		}
		if err != nil {
			switch {
			case errors.Is(err, authjwt.ErrForbidden):
				Fail(c, http.StatusForbidden, "insufficient permissions")
			case errors.Is(err, authjwt.ErrVerifyUpstream):
				Fail(c, http.StatusServiceUnavailable, "auth service unavailable")
			default:
				Fail(c, http.StatusUnauthorized, "invalid agent token")
			}
			return nil, false
		}
		claims.TenantID = resolveAgentTenantID(c, claims.TenantID)
		return claims, true
	}
	if s.ProductionMode {
		Fail(c, http.StatusUnauthorized, failClosedMsg)
		return nil, false
	}
	claims, err := authjwt.ParseAgent(s.Secret, tok)
	if err != nil {
		Fail(c, http.StatusUnauthorized, "invalid agent token")
		return nil, false
	}
	claims.TenantID = resolveAgentTenantID(c, claims.TenantID)
	return claims, true
}

func (s *Server) requireAgent(c *gin.Context) (*authjwt.AgentClaims, bool) {
	// 优先使用网关 ForwardAuth 注入的身份与权限头（若存在）
	if id, ok := gatewayauth.IdentityFromGinContext(c); ok {
		if !hasIMAgentGatewayPermission(c) {
			Fail(c, http.StatusForbidden, "insufficient permissions")
			return nil, false
		}
		return &authjwt.AgentClaims{
			UserID:        uint64(id.UserID),
			Username:      id.Username,
			TenantID:      authjwt.NormalizeTenantID(uint64(id.TenantID)),
			PlatformAdmin: id.PlatformAdmin,
			TokenType:     "access",
		}, true
	}
	tok := bearer(c)
	fromCookie := false
	if tok == "" {
		if cookieVal, err := c.Cookie(consoleauth.SessionCookieName); err == nil {
			if trimmed := strings.TrimSpace(cookieVal); trimmed != "" {
				tok = trimmed
				fromCookie = true
			}
		}
	}
	if tok == "" {
		Fail(c, http.StatusUnauthorized, "missing agent token")
		return nil, false
	}
	return s.verifyAgentToken(c, tok, fromCookie, "auth verifier required")
}

// sameHostOrigin 报告 origin 是否指向服务本请求的主机
// （demo 页与自托管嵌入）；这些场景无需加入白名单。
func sameHostOrigin(c *gin.Context, origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, c.Request.Host)
}

func originDenied(c *gin.Context, allowedJSON, origin string) bool {
	if origin == "" || origin == "null" {
		return false
	}
	if sameHostOrigin(c, origin) {
		return false
	}
	return !store.OriginAllowed(allowedJSON, origin)
}

func parentOrigin(c *gin.Context, bodyOrigin string) string {
	if bodyOrigin != "" {
		return bodyOrigin
	}
	if v := c.Query("parent_origin"); v != "" {
		return v
	}
	if v := c.GetHeader("X-Parent-Origin"); v != "" {
		return v
	}
	return c.GetHeader("Origin")
}

// GET /api/v1/im/health/*（健康探针）
func (s *Server) HealthLive(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) }

func (s *Server) HealthReady(c *gin.Context) {
	if s.Store == nil || s.Store.Ping(c.Request.Context()) != nil {
		Fail(c, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ready"})
}
