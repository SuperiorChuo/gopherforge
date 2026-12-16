package system

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	"github.com/go-admin-kit/services/system/internal/config"
	systemsvc "github.com/go-admin-kit/services/system/internal/service/system"
	"github.com/gorilla/websocket"
)

func TestNotificationTicketFromRequestUsesTicketQuery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/ws/notifications?ticket=query-ticket", nil)
	c.Request.Header.Set("Authorization", "Bearer bearer-token")

	if got := notificationTicketFromRequest(c); got != "query-ticket" {
		t.Fatalf("ticket = %q, want query-ticket", got)
	}
}

func TestNotificationTicketFromRequestIgnoresBearerToken(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/ws/notifications", nil)
	c.Request.Header.Set("Authorization", "Bearer bearer-token")

	if got := notificationTicketFromRequest(c); got != "" {
		t.Fatalf("ticket = %q, want empty", got)
	}
}

func TestNotificationOriginAllowedRequiresSameOriginOrConfiguredOrigin(t *testing.T) {
	gin.SetMode(gin.TestMode)

	sameOrigin := httptest.NewRequest(http.MethodGet, "http://api.example.com/api/v1/ws/notifications", nil)
	sameOrigin.Header.Set("Origin", "http://api.example.com")
	if !notificationOriginAllowed(sameOrigin) {
		t.Fatal("same-origin websocket request should be allowed")
	}

	crossOrigin := httptest.NewRequest(http.MethodGet, "http://api.example.com/api/v1/ws/notifications", nil)
	crossOrigin.Header.Set("Origin", "https://evil.example")
	if notificationOriginAllowed(crossOrigin) {
		t.Fatal("unexpected cross-origin websocket request should be rejected")
	}
}

func TestStartNotificationRedisBridgeStartsOnlyOnce(t *testing.T) {
	var starts int32
	restoreNotificationRedisBridgeStart(t, func(ctx context.Context, broadcaster *systemsvc.NotificationBroadcaster) (notificationRedisBridgeSubscriber, error) {
		atomic.AddInt32(&starts, 1)
		return &fakeNotificationRedisBridgeSubscriber{closed: make(chan struct{})}, nil
	})

	if err := StartNotificationRedisBridge(context.Background(), systemsvc.NewNotificationBroadcaster()); err != nil {
		t.Fatalf("StartNotificationRedisBridge() error = %v", err)
	}
	if err := StartNotificationRedisBridge(context.Background(), systemsvc.NewNotificationBroadcaster()); err != nil {
		t.Fatalf("second StartNotificationRedisBridge() error = %v", err)
	}

	if got := atomic.LoadInt32(&starts); got != 1 {
		t.Fatalf("bridge starts = %d, want 1", got)
	}
}

func TestStopNotificationRedisBridgeClosesSubscriber(t *testing.T) {
	subscriber := &fakeNotificationRedisBridgeSubscriber{closed: make(chan struct{})}
	restoreNotificationRedisBridgeStart(t, func(ctx context.Context, broadcaster *systemsvc.NotificationBroadcaster) (notificationRedisBridgeSubscriber, error) {
		return subscriber, nil
	})

	if err := StartNotificationRedisBridge(context.Background(), systemsvc.NewNotificationBroadcaster()); err != nil {
		t.Fatalf("StartNotificationRedisBridge() error = %v", err)
	}
	if err := StopNotificationRedisBridge(); err != nil {
		t.Fatalf("StopNotificationRedisBridge() error = %v", err)
	}

	select {
	case <-subscriber.closed:
	case <-time.After(time.Second):
		t.Fatal("subscriber was not closed")
	}
	if got := atomic.LoadInt32(&subscriber.closes); got != 1 {
		t.Fatalf("subscriber closes = %d, want 1", got)
	}
}

func TestStartNotificationRedisBridgeContextCancelClosesSubscriber(t *testing.T) {
	subscriber := &fakeNotificationRedisBridgeSubscriber{closed: make(chan struct{})}
	restoreNotificationRedisBridgeStart(t, func(ctx context.Context, broadcaster *systemsvc.NotificationBroadcaster) (notificationRedisBridgeSubscriber, error) {
		return subscriber, nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	if err := StartNotificationRedisBridge(ctx, systemsvc.NewNotificationBroadcaster()); err != nil {
		t.Fatalf("StartNotificationRedisBridge() error = %v", err)
	}
	cancel()

	select {
	case <-subscriber.closed:
	case <-time.After(time.Second):
		t.Fatal("subscriber was not closed after context cancellation")
	}
}

func TestNotificationWebSocketConsumesTicketSendsActiveNoticesAndPublishesTargetedMessages(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setNotificationWebSocketTestJWTConfig(t)
	restoreStore := jwt.SetTokenBlacklistStore(newNotificationWebSocketTicketStore())
	t.Cleanup(restoreStore)
	var bridgeStarts int32
	restoreNotificationRedisBridgeStart(t, func(ctx context.Context, broadcaster *systemsvc.NotificationBroadcaster) (notificationRedisBridgeSubscriber, error) {
		atomic.AddInt32(&bridgeStarts, 1)
		return &fakeNotificationRedisBridgeSubscriber{closed: make(chan struct{})}, nil
	})

	createdAt := time.Date(2026, 5, 23, 9, 30, 0, 0, time.UTC)
	db, mock := setupNoticeAPITestDB(t)
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "notices" WHERE tenant_id = $1 AND status = 1 AND ((start_time IS NULL OR start_time <= NOW())) AND ((end_time IS NULL OR end_time >= NOW())) ORDER BY created_at DESC LIMIT $2`)).
		WithArgs(uint(1), 50).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "content", "type", "status", "created_at", "updated_at"}).
			AddRow(uint(9), "Maintenance", "Maintenance window tonight", int8(2), int8(1), createdAt, createdAt))

	broadcaster := systemsvc.NewNotificationBroadcaster()
	api := &NotificationAPI{
		noticeService: systemsvc.NewNoticeServiceWithDB(db),
		broadcaster:   broadcaster,
	}
	router := gin.New()
	router.GET("/api/v1/ws/notifications", api.Connect)
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)

	ticket, err := jwt.GenerateWebSocketTicket(42, "alice", time.Minute)
	if err != nil {
		t.Fatalf("GenerateWebSocketTicket() error = %v", err)
	}

	conn := dialNotificationWebSocket(t, server.URL, ticket)
	defer conn.Close()

	activeNotice := readNotificationWebSocketMessage(t, conn)
	if activeNotice.ID != "notice:9" {
		t.Fatalf("active notice id = %q, want notice:9", activeNotice.ID)
	}
	if activeNotice.Type != "announcement" {
		t.Fatalf("active notice type = %q, want announcement", activeNotice.Type)
	}
	if activeNotice.Title != "Maintenance" {
		t.Fatalf("active notice title = %q, want Maintenance", activeNotice.Title)
	}

	_, _, err = websocket.DefaultDialer.Dial(notificationWebSocketURL(t, server.URL, ticket), nil)
	if err == nil {
		t.Fatal("second websocket dial with the same ticket succeeded, want failure")
	}
	if !errors.Is(err, websocket.ErrBadHandshake) {
		t.Fatalf("second websocket dial error = %v, want bad handshake", err)
	}

	wantPublished := systemsvc.NotificationMessage{
		ID:      "targeted-message",
		Type:    "notification",
		Title:   "Build finished",
		Content: "Your export is ready",
		UserID:  42,
	}
	if err := broadcaster.PublishContext(context.Background(), wantPublished); err != nil {
		t.Fatalf("PublishContext() error = %v", err)
	}

	published := readNotificationWebSocketMessage(t, conn)
	if published.ID != wantPublished.ID {
		t.Fatalf("published id = %q, want %q", published.ID, wantPublished.ID)
	}
	if published.UserID != 42 {
		t.Fatalf("published user_id = %d, want 42", published.UserID)
	}
	if published.Content != wantPublished.Content {
		t.Fatalf("published content = %q, want %q", published.Content, wantPublished.Content)
	}
	if got := atomic.LoadInt32(&bridgeStarts); got != 0 {
		t.Fatalf("Connect started notification redis bridge %d times, want 0", got)
	}
}

func TestNotificationWebSocketHeartbeatAndStaleReadDeadline(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setNotificationWebSocketTestJWTConfig(t)
	restoreStore := jwt.SetTokenBlacklistStore(newNotificationWebSocketTicketStore())
	t.Cleanup(restoreStore)

	origPong, origPing, origWrite := notificationWSPongWait, notificationWSPingPeriod, notificationWSWriteWait
	notificationWSPongWait = 160 * time.Millisecond
	notificationWSPingPeriod = 50 * time.Millisecond
	notificationWSWriteWait = 100 * time.Millisecond
	t.Cleanup(func() {
		notificationWSPongWait = origPong
		notificationWSPingPeriod = origPing
		notificationWSWriteWait = origWrite
	})

	db, mock := setupNoticeAPITestDB(t)
	for i := 0; i < 2; i++ {
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "notices" WHERE tenant_id = $1 AND status = 1 AND ((start_time IS NULL OR start_time <= NOW())) AND ((end_time IS NULL OR end_time >= NOW())) ORDER BY created_at DESC LIMIT $2`)).
			WithArgs(uint(1), 50).
			WillReturnRows(sqlmock.NewRows([]string{"id", "title", "content", "type", "status", "created_at", "updated_at"}))
	}

	broadcaster := systemsvc.NewNotificationBroadcaster()
	api := &NotificationAPI{
		noticeService: systemsvc.NewNoticeServiceWithDB(db),
		broadcaster:   broadcaster,
	}
	router := gin.New()
	router.GET("/api/v1/ws/notifications", api.Connect)
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)

	// 1. Live client receives server Ping frames and responds with Pong.
	ticket1, err := jwt.GenerateWebSocketTicket(101, "live-user", time.Minute)
	if err != nil {
		t.Fatalf("GenerateWebSocketTicket(1) error = %v", err)
	}
	liveConn := dialNotificationWebSocket(t, server.URL, ticket1)
	defer liveConn.Close()

	var pings int32
	liveConn.SetPingHandler(func(appData string) error {
		atomic.AddInt32(&pings, 1)
		return liveConn.WriteControl(websocket.PongMessage, []byte(appData), time.Now().Add(time.Second))
	})

	_ = liveConn.SetReadDeadline(time.Now().Add(220 * time.Millisecond))
	for {
		if _, _, err := liveConn.ReadMessage(); err != nil {
			break
		}
	}
	if atomic.LoadInt32(&pings) == 0 {
		t.Fatal("expected notification websocket server to emit Ping frames")
	}

	// 2. Unresponsive client (never answers Pong) is disconnected after notificationWSPongWait.
	ticket2, err := jwt.GenerateWebSocketTicket(102, "stale-user", time.Minute)
	if err != nil {
		t.Fatalf("GenerateWebSocketTicket(2) error = %v", err)
	}
	staleConn := dialNotificationWebSocket(t, server.URL, ticket2)
	defer staleConn.Close()
	staleConn.SetPingHandler(func(string) error { return nil }) // drop pings without pong

	_ = staleConn.SetReadDeadline(time.Now().Add(time.Second))
	closed := false
	for {
		if _, _, err := staleConn.ReadMessage(); err != nil {
			closed = true
			break
		}
	}
	if !closed {
		t.Fatal("expected unresponsive notification websocket client to be closed after pong timeout")
	}
}

func dialNotificationWebSocket(t *testing.T, serverURL, ticket string) *websocket.Conn {
	t.Helper()

	conn, _, err := websocket.DefaultDialer.Dial(notificationWebSocketURL(t, serverURL, ticket), nil)
	if err != nil {
		t.Fatalf("websocket dial: %v", err)
	}
	return conn
}

func notificationWebSocketURL(t *testing.T, serverURL, ticket string) string {
	t.Helper()

	u, err := url.Parse(serverURL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}
	u.Scheme = "ws"
	u.Path = "/api/v1/ws/notifications"
	q := u.Query()
	q.Set("ticket", ticket)
	u.RawQuery = q.Encode()
	return u.String()
}

func readNotificationWebSocketMessage(t *testing.T, conn *websocket.Conn) systemsvc.NotificationMessage {
	t.Helper()

	if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatalf("SetReadDeadline() error = %v", err)
	}
	var message systemsvc.NotificationMessage
	if err := conn.ReadJSON(&message); err != nil {
		t.Fatalf("ReadJSON() error = %v", err)
	}
	return message
}

func setNotificationWebSocketTestJWTConfig(t *testing.T) {
	t.Helper()

	oldConfig := config.Cfg.JWT
	config.Cfg.JWT = config.JWTConfig{
		Secret:               "notification-websocket-test-secret",
		AccessTokenExpire:    3600,
		RefreshTokenExpire:   7200,
		RefreshTokenRotation: true,
		Issuer:               "notification-websocket-test",
	}
	t.Cleanup(func() {
		config.Cfg.JWT = oldConfig
	})
}

type fakeNotificationRedisBridgeSubscriber struct {
	closed chan struct{}
	once   sync.Once
	closes int32
}

func (s *fakeNotificationRedisBridgeSubscriber) Close() error {
	s.once.Do(func() {
		atomic.AddInt32(&s.closes, 1)
		close(s.closed)
	})
	return nil
}

func restoreNotificationRedisBridgeStart(t *testing.T, start notificationRedisBridgeStartFunc) {
	t.Helper()

	_ = StopNotificationRedisBridge()
	notificationBridgeMu.Lock()
	oldStart := notificationBridgeStart
	notificationBridgeStart = start
	notificationBridgeMu.Unlock()
	t.Cleanup(func() {
		_ = StopNotificationRedisBridge()
		notificationBridgeMu.Lock()
		notificationBridgeStart = oldStart
		notificationBridgeMu.Unlock()
	})
}

type notificationWebSocketTicketStore struct {
	mu       sync.Mutex
	consumed map[string]time.Duration
}

func newNotificationWebSocketTicketStore() *notificationWebSocketTicketStore {
	return &notificationWebSocketTicketStore{
		consumed: make(map[string]time.Duration),
	}
}

func (s *notificationWebSocketTicketStore) SetTokenID(_ context.Context, tokenID string, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.consumed[tokenID] = ttl
	return nil
}

func (s *notificationWebSocketTicketStore) HasTokenID(_ context.Context, tokenID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.consumed[tokenID]
	return ok, nil
}

func (s *notificationWebSocketTicketStore) ConsumeTokenID(_ context.Context, tokenID string, ttl time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.consumed[tokenID]; ok {
		return false, nil
	}
	s.consumed[tokenID] = ttl
	return true, nil
}
