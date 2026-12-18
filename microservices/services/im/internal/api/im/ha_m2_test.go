package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/im/internal/bot"
	"github.com/go-admin-kit/services/im/internal/hub"
	"github.com/go-admin-kit/services/im/internal/model"
	"github.com/go-admin-kit/services/im/internal/realtime"
	"github.com/go-admin-kit/services/im/internal/storage"
	"github.com/go-admin-kit/services/im/internal/store/im"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	"github.com/go-admin-kit/services/shared/pkg/wsticket"
	"github.com/gorilla/websocket"
	goredis "github.com/redis/go-redis/v9"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// testPubSub implements hub.PubSub in-memory for hermetic multi-replica API tests.
type testPubSub struct {
	mu   sync.RWMutex
	next int
	subs map[int]struct {
		pattern string
		cb      func(string, []byte)
	}
}

func newTestPubSub() *testPubSub {
	return &testPubSub{subs: make(map[int]struct {
		pattern string
		cb      func(string, []byte)
	})}
}

func matchTestSubject(pattern, subj string) bool {
	if pattern == subj {
		return true
	}
	if strings.HasSuffix(pattern, ".*") {
		prefix := strings.TrimSuffix(pattern, "*")
		if strings.HasPrefix(subj, prefix) {
			rest := strings.TrimPrefix(subj, prefix)
			return rest != "" && !strings.Contains(rest, ".")
		}
	}
	return false
}

func (p *testPubSub) Publish(subject string, data []byte) error {
	cp := append([]byte(nil), data...)
	p.mu.RLock()
	cbs := make([]func(string, []byte), 0)
	for _, s := range p.subs {
		if matchTestSubject(s.pattern, subject) {
			cbs = append(cbs, s.cb)
		}
	}
	p.mu.RUnlock()
	for _, cb := range cbs {
		cb(subject, cp)
	}
	return nil
}

func (p *testPubSub) Subscribe(subject string, cb func(string, []byte)) (func() error, error) {
	p.mu.Lock()
	p.next++
	id := p.next
	p.subs[id] = struct {
		pattern string
		cb      func(string, []byte)
	}{pattern: subject, cb: cb}
	p.mu.Unlock()
	return func() error {
		p.mu.Lock()
		delete(p.subs, id)
		p.mu.Unlock()
		return nil
	}, nil
}

func (p *testPubSub) Close() {}

type testReplica struct {
	srv    *Server
	router *gin.Engine
	ts     *httptest.Server
	bridge *hub.Bridge
}

func newTwoReplicaCluster(t *testing.T) (*testReplica, *testReplica, *store.Store) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	dsn := fmt.Sprintf("file:imha%d?mode=memory&cache=shared", testDBSeq.Add(1))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	st, err := store.NewWithDB(db)
	if err != nil {
		t.Fatalf("store: %v", err)
	}

	mr := miniredis.RunT(t)
	broker := newTestPubSub()

	mkReplica := func() *testReplica {
		rcli := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = rcli.Close() })
		h := hub.New()
		ah := hub.NewAgentHub()
		srv := &Server{
			Store:            st,
			Hub:              h,
			AgentHub:         ah,
			Secret:           testSecret,
			Storage:          storage.NewLocal(t.TempDir()),
			WSTickets:        wsticket.NewStoreWithRedis(rcli, "gak:test:im:wsticket:"),
			AgentConns:       realtime.NewAgentConnTracker(rcli, "gak:test:im:conns:", 60*time.Second),
			DrainMaxJitterMs: 250,
		}
		br, err := hub.NewBridge(broker, h, ah, srv.CancelLocalBotWorkerIfOther)
		if err != nil {
			t.Fatal(err)
		}
		srv.BotCancelPublish = br.PublishBotCancel
		t.Cleanup(br.Close)

		r := gin.New()
		srv.RegisterRoutes(r)
		ts := httptest.NewServer(r)
		t.Cleanup(ts.Close)
		return &testReplica{srv: srv, router: r, ts: ts, bridge: br}
	}

	return mkReplica(), mkReplica(), st
}

func mintAgentTicketHTTP(t *testing.T, baseURL string, uid, tenant uint64, perms string) string {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/im/ws/ticket", nil)
	req.Header.Set(gatewayauth.HeaderUserID, fmt.Sprintf("%d", uid))
	req.Header.Set(gatewayauth.HeaderUsername, fmt.Sprintf("agent%d", uid))
	req.Header.Set(gatewayauth.HeaderTenantID, fmt.Sprintf("%d", tenant))
	req.Header.Set(gatewayauth.HeaderPermissions, perms)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("mint ticket: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mint ticket status %d", resp.StatusCode)
	}
	var env struct {
		Data struct {
			Ticket string `json:"ticket"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatal(err)
	}
	return env.Data.Ticket
}

func readUntilV2(t *testing.T, conn *websocket.Conn, wantType string) wsV2Frame {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		f := readV2Frame(t, conn)
		if f.Type == wantType {
			return f
		}
	}
	t.Fatalf("timed out waiting for v2 frame type %q", wantType)
	return wsV2Frame{}
}

func dialWSV2Ticket(t *testing.T, baseURL, ticket string) *websocket.Conn {
	t.Helper()
	u := "ws" + strings.TrimPrefix(baseURL, "http") + "/im/ws?v=2&ticket=" + ticket
	conn, resp, err := websocket.DefaultDialer.Dial(u, nil)
	if err != nil {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		t.Fatalf("dial v2 ticket: %v (status=%d)", err, code)
	}
	t.Cleanup(func() { _ = conn.Close() })
	f := readV2Frame(t, conn)
	if f.Type != realtime.TypeAuthOK || f.V != 2 {
		t.Fatalf("expected v2 auth_ok, got %+v", f)
	}
	return conn
}

func TestM2MultiReplicaTicketReplayBlocked(t *testing.T) {
	repA, repB, _ := newTwoReplicaCluster(t)

	// Mint ticket on Replica A, consume on Replica A.
	ticket := mintAgentTicketHTTP(t, repA.ts.URL, 10, 1, "im:agent:access")
	connA := dialWSV2Ticket(t, repA.ts.URL, ticket)
	_ = connA

	// Replaying the exact same ticket on Replica B MUST be rejected via shared Redis guard!
	u := "ws" + strings.TrimPrefix(repB.ts.URL, "http") + "/im/ws?v=2&ticket=" + ticket
	_, resp, err := websocket.DefaultDialer.Dial(u, nil)
	if err == nil {
		t.Fatal("expected cross-replica ticket replay on Replica B to be rejected")
	}
	if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on cross-replica ticket replay, got %+v", resp)
	}
}

func TestM2MultiReplicaAgentPresenceMultiTab(t *testing.T) {
	repA, repB, st := newTwoReplicaCluster(t)

	if _, err := st.UpsertPresence(42, "online", "Agent 42"); err != nil {
		t.Fatal(err)
	}

	// Open tab 1 on Replica A and tab 2 on Replica B.
	t1 := mintAgentTicketHTTP(t, repA.ts.URL, 42, 1, "im:agent:access")
	t2 := mintAgentTicketHTTP(t, repB.ts.URL, 42, 1, "im:agent:access")
	connA := dialWSV2Ticket(t, repA.ts.URL, t1)
	connB := dialWSV2Ticket(t, repB.ts.URL, t2)

	// Close tab 1 on Replica A -> Agent 42 MUST remain online because tab 2 is alive on Replica B.
	_ = connA.Close()
	time.Sleep(80 * time.Millisecond)
	p, err := st.GetPresence(42)
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != "online" {
		t.Fatalf("expected agent 42 to remain online while tab 2 is on Replica B, got status=%s", p.Status)
	}

	// Close tab 2 on Replica B -> last live connection across cluster gone -> offline!
	_ = connB.Close()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		p, _ = st.GetPresence(42)
		if p != nil && p.Status == "offline" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("expected agent 42 to transition offline after closing last tab on Replica B, got %+v", p)
}

func TestM2MultiReplicaCrossInstanceBotCancel(t *testing.T) {
	repA, repB, st := newTwoReplicaCluster(t)
	repA.srv.AIEnabled = true
	repB.srv.AIEnabled = true

	startedA := make(chan struct{})
	canceledA := make(chan struct{})
	doneB := make(chan struct{})

	repA.srv.Bot = botClientFunc(func(ctx context.Context, _ string, _ []bot.Message) (string, error) {
		close(startedA)
		<-ctx.Done()
		close(canceledA)
		return "", ctx.Err()
	})
	repB.srv.Bot = botClientFunc(func(ctx context.Context, _ string, _ []bot.Message) (string, error) {
		defer close(doneB)
		return "来自副本B的最新回复", nil
	})

	v, err := st.UpsertVisitor(1, "ha-bot-cancel-guest", "")
	if err != nil {
		t.Fatal(err)
	}
	conv, err := st.CreateConversation(1, 1, v.ID, "web_widget", "{}", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	m1 := &model.Message{
		ConversationID: conv.ID,
		SenderType:     "visitor",
		MsgType:        "text",
		Content:        store.JSONText(map[string]any{"text": "第一条提问"}),
	}
	if err := st.CreateMessage(m1); err != nil {
		t.Fatal(err)
	}
	// Message 1 lands on Replica A.
	repA.srv.afterVisitorMessage(conv, m1)
	select {
	case <-startedA:
	case <-time.After(2 * time.Second):
		t.Fatal("replica A bot worker did not start")
	}

	// Message 2 lands on Replica B -> MUST cancel Replica A's superseded worker over broker!
	m2 := &model.Message{
		ConversationID: conv.ID,
		SenderType:     "visitor",
		MsgType:        "text",
		Content:        store.JSONText(map[string]any{"text": "第二条提问"}),
	}
	if err := st.CreateMessage(m2); err != nil {
		t.Fatal(err)
	}
	repB.srv.afterVisitorMessage(conv, m2)

	select {
	case <-canceledA:
	case <-time.After(2 * time.Second):
		t.Fatal("replica A superseded bot worker was not canceled by Replica B")
	}
	select {
	case <-doneB:
	case <-time.After(2 * time.Second):
		t.Fatal("replica B bot worker did not complete")
	}
}

func TestM2DirectedChannelsNoNoiseAndInternalIsolation(t *testing.T) {
	repA, repB, st := newTwoReplicaCluster(t)

	sgA, err := st.CreateSkillGroup(context.Background(), store.SkillGroupInput{TenantID: 1, Name: "VIP", Code: "vip"})
	if err != nil {
		t.Fatal(err)
	}
	sgB, err := st.CreateSkillGroup(context.Background(), store.SkillGroupInput{TenantID: 1, Name: "Tech", Code: "tech"})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.UpsertAgentSkill(context.Background(), 10, sgA.ID, 5, 1)
	_, _ = st.UpsertAgentSkill(context.Background(), 20, sgB.ID, 5, 1)

	guestTok := guestSession(t, repA.router, "directed-guest")
	convPID := createConversation(t, repA.router, guestTok)
	conv, err := st.GetConversationByPublicID(convPID)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AssignConversation(conv, 10); err != nil {
		t.Fatal(err)
	}

	// Connect Agent 10 (assigned) on Replica B, Agent 20 (unrelated) on Replica B, and Visitor on Replica A.
	agent10Conn := dialWSV2Ticket(t, repB.ts.URL, mintAgentTicketHTTP(t, repB.ts.URL, 10, 1, "im:agent:access"))
	agent20Conn := dialWSV2Ticket(t, repB.ts.URL, mintAgentTicketHTTP(t, repB.ts.URL, 20, 1, "im:agent:access"))

	visURL := "ws" + strings.TrimPrefix(repA.ts.URL, "http") + "/im/ws?v=2&token=" + guestTok
	visConn, _, err := websocket.DefaultDialer.Dial(visURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = visConn.Close() })
	_ = readV2Frame(t, visConn) // auth_ok
	send(t, visConn, gin.H{"v": 2, "type": "conversation.subscribe", "conv": convPID})
	_ = readUntilV2(t, visConn, realtime.TypeSubscribed)

	// 1. Visitor sends typing on Replica A -> assigned Agent 10 on Replica B receives it; Agent 20 receives NOTHING.
	send(t, visConn, gin.H{
		"v": 2, "type": "typing", "conv": convPID,
		"data": gin.H{"conversation_public_id": convPID, "typing": true, "preview": "hello agent10"},
	})
	tf := readUntilV2(t, agent10Conn, realtime.TypeTyping)
	if !strings.Contains(string(tf.Data), "hello agent10") {
		t.Fatalf("agent 10 missing typing preview: %s", tf.Data)
	}

	// 2. Visitor sends message -> Agent 10 gets slim conversation.patch (NOT full context/qa_report), Agent 20 gets NOTHING.
	send(t, visConn, gin.H{
		"v": 2, "type": "message.send", "request_id": "m1", "conv": convPID,
		"data": gin.H{"conversation_public_id": convPID, "client_msg_id": "cm-1", "content": gin.H{"text": "hi"}},
	})
	_ = readUntilV2(t, visConn, realtime.TypeMessageAck)
	pf := readUntilV2(t, agent10Conn, realtime.TypeConversationPatch)
	if strings.Contains(string(pf.Data), `"qa_report"`) || strings.Contains(string(pf.Data), `"summary"`) {
		t.Fatalf("conversation.patch leaked bulky fields: %s", pf.Data)
	}

	// 3. Agent 10 sends internal whisper note -> Agent 10 receives it, Visitor & Agent 20 receive NOTHING.
	send(t, agent10Conn, gin.H{
		"v": 2, "type": "message.send", "request_id": "int1", "conv": convPID,
		"data": gin.H{
			"conversation_public_id": convPID,
			"client_msg_id":          "int-cm-1",
			"visibility":             "internal",
			"content":                gin.H{"text": "vip-internal-only"},
		},
	})
	_ = readUntilV2(t, agent10Conn, realtime.TypeMessageAck)

	// Assert Agent 20 got ZERO frames across all 3 actions!
	_ = agent20Conn.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	var noise wsV2Frame
	if err := agent20Conn.ReadJSON(&noise); err == nil {
		t.Fatalf("unrelated agent 20 received unexpected noise frame: %+v", noise)
	}

	// Assert Visitor NEVER receives the internal whisper note!
	_ = visConn.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	for {
		var vf wsV2Frame
		if err := visConn.ReadJSON(&vf); err != nil {
			break
		}
		if strings.Contains(string(vf.Data), "vip-internal-only") {
			t.Fatalf("visitor received leaked internal whisper note: %+v", vf)
		}
	}
}

type streamingTestBot struct {
	chunks []string
}

func (b *streamingTestBot) Name() string { return "stream-stub" }
func (b *streamingTestBot) Complete(_ context.Context, _ string, _ []bot.Message) (string, error) {
	return strings.Join(b.chunks, ""), nil
}
func (b *streamingTestBot) CompleteStream(_ context.Context, _ string, _ []bot.Message, onDelta func(string)) (string, error) {
	var all strings.Builder
	for i, c := range b.chunks {
		if i > 0 {
			time.Sleep(75 * time.Millisecond) // exceed 60ms throttle to test multiple delta frames
		}
		all.WriteString(c)
		if onDelta != nil {
			onDelta(c)
		}
	}
	return all.String(), nil
}

func TestM2BotStreamingSlimDeltaNoAgentStorm(t *testing.T) {
	repA, repB, st := newTwoReplicaCluster(t)
	repA.srv.AIEnabled = true
	repA.srv.Bot = &streamingTestBot{chunks: []string{"你好😀", "世界"}}

	guestTok := guestSession(t, repA.router, "stream-guest")
	v, err := st.UpsertVisitor(1, "stream-guest", "")
	if err != nil {
		t.Fatal(err)
	}
	conv, err := st.CreateConversation(1, 1, v.ID, "web_widget", "{}", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	convPID := conv.PublicID.String()

	// Unrelated agent connected on Replica B (NOT subscribed to convPID).
	agentConn := dialWSV2Ticket(t, repB.ts.URL, mintAgentTicketHTTP(t, repB.ts.URL, 55, 1, "im:agent:access"))

	// Visitor subscribed to convPID on Replica B (cross-replica streaming!).
	visURL := "ws" + strings.TrimPrefix(repB.ts.URL, "http") + "/im/ws?v=2&token=" + guestTok
	visConn, _, err := websocket.DefaultDialer.Dial(visURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = visConn.Close() })
	_ = readV2Frame(t, visConn) // auth_ok
	send(t, visConn, gin.H{"v": 2, "type": "conversation.subscribe", "conv": convPID})
	_ = readUntilV2(t, visConn, realtime.TypeSubscribed)

	msg := &model.Message{
		ConversationID: conv.ID,
		SenderType:     "visitor",
		MsgType:        "text",
		Content:        store.JSONText(map[string]any{"text": "帮我查一下"}),
	}
	if err := st.CreateMessage(msg); err != nil {
		t.Fatal(err)
	}
	repA.srv.afterVisitorMessage(conv, msg)

	type deltaData struct {
		Offset int    `json:"offset"`
		Delta  string `json:"delta"`
		Text   string `json:"text"`
	}
	var deltas []deltaData
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		f := readV2Frame(t, visConn)
		if f.Type == realtime.TypeMessageDelta {
			var d deltaData
			_ = json.Unmarshal(f.Data, &d)
			if d.Text != "" {
				t.Fatalf("slim delta frame should not send O(n^2) full text field: %s", f.Data)
			}
			deltas = append(deltas, d)
		}
		if f.Type == realtime.TypeMessageNew {
			break
		}
	}
	if len(deltas) != 2 {
		t.Fatalf("expected 2 slim delta frames, got %+v", deltas)
	}
	if deltas[0].Offset != 0 || deltas[0].Delta != "你好😀" || deltas[1].Offset != 4 || deltas[1].Delta != "世界" {
		t.Fatalf("unexpected UTF-16 offset deltas: %+v", deltas)
	}

	// Ensure unrelated agent received ZERO bot.typing or message.delta frames!
	_ = agentConn.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	for {
		var af wsV2Frame
		if err := agentConn.ReadJSON(&af); err != nil {
			break
		}
		if af.Type == realtime.TypeBotTyping || af.Type == realtime.TypeMessageDelta {
			t.Fatalf("unrelated agent received bot streaming storm frame: %+v", af)
		}
	}
}

func TestM2GracefulWebSocketDrainSendsReconnectAndBlocksNewUpgrades(t *testing.T) {
	repA, _, _ := newTwoReplicaCluster(t)

	agentConn := dialWSV2Ticket(t, repA.ts.URL, mintAgentTicketHTTP(t, repA.ts.URL, 88, 1, "im:agent:access"))
	guestTok := guestSession(t, repA.router, "drain-guest")
	visURL := "ws" + strings.TrimPrefix(repA.ts.URL, "http") + "/im/ws?v=2&token=" + guestTok
	visConn, _, err := websocket.DefaultDialer.Dial(visURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = visConn.Close() })
	_ = readV2Frame(t, visConn) // auth_ok

	drainDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		drainDone <- repA.srv.DrainWebSockets(ctx)
	}()

	for name, conn := range map[string]*websocket.Conn{"agent": agentConn, "visitor": visConn} {
		rf := readUntilV2(t, conn, realtime.TypeServerReconnect)
		var payload struct {
			AfterMs int    `json:"after_ms"`
			Reason  string `json:"reason"`
		}
		if err := json.Unmarshal(rf.Data, &payload); err != nil {
			t.Fatalf("%s decode server.reconnect: %v", name, err)
		}
		if payload.Reason != "server_shutdown" || payload.AfterMs < 100 || payload.AfterMs > 250 {
			t.Fatalf("%s unexpected server.reconnect payload: %+v", name, payload)
		}
		// Next read must observe close (1001 GoingAway).
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, _, err := conn.ReadMessage()
		if err == nil {
			t.Fatalf("%s expected websocket close after server.reconnect", name)
		}
	}

	if err := <-drainDone; err != nil {
		t.Fatalf("DrainWebSockets returned error: %v", err)
	}

	// Readiness probe must return 503 during drain.
	resp, err := http.Get(repA.ts.URL + "/api/v1/im/health/ready")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on /health/ready while draining, got %d", resp.StatusCode)
	}

	// New WS upgrade must be rejected with 503 during drain.
	_, wsResp, err := websocket.DefaultDialer.Dial(visURL, nil)
	if err == nil {
		t.Fatal("expected new WS upgrade to be rejected during drain")
	}
	if wsResp == nil || wsResp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on new WS upgrade while draining, got %+v", wsResp)
	}
}
