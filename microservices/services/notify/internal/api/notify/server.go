package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/notify/internal/authjwt"
	"github.com/go-admin-kit/services/notify/internal/channel"
	"github.com/go-admin-kit/services/notify/internal/runtimeconfig"
	"github.com/go-admin-kit/services/notify/internal/store/notify"
	goredis "github.com/redis/go-redis/v9"
)

// NotificationRedisChannel matches system-service's NotificationBroadcaster channel
// so inbox / ticket / BPM alerts push directly to logged-in WebSocket sessions.
const NotificationRedisChannel = "go_admin_kit:notifications"

type realtimePayload struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	Title     string    `json:"title"`
	Content   string    `json:"content"`
	UserID    uint64    `json:"user_id,omitempty"`
	Link      string    `json:"link,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type Server struct {
	Store          *store.Store
	Secret         string
	InternalToken  string
	Dispatcher     *channel.Dispatcher
	WebhooksReader *runtimeconfig.WebhooksReader
	// Outbox 异步外发队列（email/sms/voice/webhooks）；未启动 worker 时外发任务保留在数据库。
	Outbox *Outbox
	// AlertUserID Prometheus 告警站内信收件人（运维管理员），0 时回退 1。
	AlertUserID uint64
	// RedisClient (optional) publishes inbox creation events onto NotificationRedisChannel
	// for real-time WebSocket delivery via system-service's NotificationBroadcaster.
	RedisClient *goredis.Client
}

func (s *Server) publishRealtimeMessage(ctx context.Context, userID, msgID uint64, msgType, title, content, link string) {
	if s == nil || s.RedisClient == nil || userID == 0 || msgID == 0 {
		return
	}
	msgType = store.NormalizeMessageType(msgType, "")
	raw, err := json.Marshal(realtimePayload{
		ID:        fmt.Sprintf("inbox-%d", msgID),
		Type:      msgType,
		Title:     title,
		Content:   content,
		UserID:    userID,
		Link:      link,
		CreatedAt: time.Now(),
	})
	if err != nil {
		return
	}
	pubCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_ = s.RedisClient.Publish(pubCtx, NotificationRedisChannel, string(raw)).Err()
}

func (s *Server) publishInboxSync(ctx context.Context, userID uint64, action string) {
	if s == nil || s.RedisClient == nil || userID == 0 {
		return
	}
	action = strings.TrimSpace(action)
	if action == "" {
		action = "sync"
	}
	raw, err := json.Marshal(realtimePayload{
		ID:        fmt.Sprintf("inbox-sync-%d", time.Now().UnixNano()),
		Type:      "inbox_sync",
		Content:   action,
		UserID:    userID,
		CreatedAt: time.Now(),
	})
	if err != nil {
		return
	}
	pubCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_ = s.RedisClient.Publish(pubCtx, NotificationRedisChannel, string(raw)).Err()
}

func (s *Server) publishRealtimeBatch(ctx context.Context, res *store.BatchSendResult) {
	if s == nil || s.RedisClient == nil || res == nil || len(res.Recipients) == 0 {
		return
	}
	msgType := store.NormalizeMessageType(res.Rendered.Type, res.Rendered.Code)
	for _, rec := range res.Recipients {
		if rec.MessageID > 0 {
			s.publishRealtimeMessage(ctx, rec.UserID, rec.MessageID, msgType, res.Rendered.Title, res.Rendered.Content, res.Rendered.Link)
		}
	}
}

func ok(c *gin.Context, data any) {
	c.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": data})
}

func fail(c *gin.Context, status int, msg string) {
	c.JSON(status, gin.H{"code": status, "message": msg})
}

func (s *Server) HealthLive(c *gin.Context) {
	ok(c, gin.H{"status": "alive", "service": "notify-service", "time": time.Now().Format(time.RFC3339)})
}

func (s *Server) HealthReady(c *gin.Context) {
	sqlDB, err := s.Store.DB().DB()
	if err != nil {
		fail(c, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		fail(c, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	ok(c, gin.H{"status": "ready", "channels": s.channelStatus()})
}

func (s *Server) channelStatus() map[string]any {
	if s.Dispatcher != nil {
		return s.Dispatcher.Status()
	}
	return map[string]any{"inbox": true}
}

func (s *Server) requireUser(c *gin.Context) (*authjwt.AgentClaims, bool) {
	if uid := c.GetHeader("X-Auth-User-ID"); uid != "" {
		if id, err := strconv.ParseUint(uid, 10, 64); err == nil && id > 0 {
			return &authjwt.AgentClaims{
				UserID:   id,
				Username: c.GetHeader("X-Auth-Username"),
				TenantID: tenantFromHeader(c),
			}, true
		}
	}
	tok := bearer(c)
	if tok == "" {
		fail(c, http.StatusUnauthorized, "missing token")
		return nil, false
	}
	claims, err := authjwt.ParseAgent(s.Secret, tok)
	if err != nil {
		fail(c, http.StatusUnauthorized, "invalid token")
		return nil, false
	}
	return claims, true
}

func bearer(c *gin.Context) string {
	h := c.GetHeader("Authorization")
	if strings.HasPrefix(h, "Bearer ") {
		return strings.TrimPrefix(h, "Bearer ")
	}
	return ""
}

func tenantFromHeader(c *gin.Context) uint64 {
	if v := c.GetHeader("X-Auth-Tenant-ID"); v != "" {
		if id, err := strconv.ParseUint(v, 10, 64); err == nil {
			return authjwt.NormalizeTenantID(id)
		}
	}
	return 1
}

func (s *Server) requireInternal(c *gin.Context) bool {
	if s.InternalToken == "" {
		fail(c, http.StatusServiceUnavailable, "internal notify not configured")
		return false
	}
	if subtle.ConstantTimeCompare([]byte(c.GetHeader("X-Internal-Token")), []byte(s.InternalToken)) != 1 {
		fail(c, http.StatusUnauthorized, "invalid internal token")
		return false
	}
	return true
}
