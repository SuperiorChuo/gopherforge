package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/im/internal/authjwt"
	"github.com/go-admin-kit/services/im/internal/enterprise"
	"github.com/go-admin-kit/services/im/internal/hub"
	"github.com/go-admin-kit/services/im/internal/pipeline"
	"github.com/go-admin-kit/services/im/internal/realtime"
	"github.com/golang-jwt/jwt/v5"
	"github.com/gorilla/websocket"
	goredis "github.com/redis/go-redis/v9"
)

func setupM5Server(t *testing.T) (*Server, *httptest.Server, *miniredis.Miniredis) {
	t.Helper()
	r, srv := newTestRouterWithServer(t)

	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	srv.Pipeline = pipeline.NewWritePipeline(pipeline.Config{
		WriteMode: pipeline.WriteModeSync,
		Store:     srv.Store,
		HotCache:  pipeline.NewHotCache(rdb, 50),
	})
	cells, err := enterprise.ParseCellDirectory(`{
		"default": {"cell_id":"cell-default","region":"cn-east-1","ws_endpoint":"/im/ws"},
		"tenants": {"1": {"cell_id":"cell-vip-1","region":"cn-north-1","api_base":"https://vip1.example.com","centrifugo_endpoint":"wss://edge-vip1.example.com/connection/websocket"}}
	}`)
	if err != nil {
		t.Fatalf("ParseCellDirectory: %v", err)
	}
	srv.Cells = cells
	srv.SensitiveWords = []string{"badword"}
	srv.SupervisorAgg = enterprise.NewSupervisorAggregator(time.Second, func(tid uint64, frame enterprise.SupervisorMetricsFrame) {
		srv.edgePublisher().PublishAgentScopes([]string{hub.SupervisorScope(tid)}, gin.H{
			"type":    realtime.TypeSupervisorMetrics,
			"id":      realtime.NextEventID(time.Now()),
			"payload": frame,
		})
	})

	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)
	return srv, ts, mr
}

func m5HTTPJSON(t *testing.T, method, url, bearerToken string, body any) (int, map[string]any) {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func m5DialWSV2(t *testing.T, tsURL, query string) *websocket.Conn {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(tsURL, "http") + "/im/ws?v=2&" + query
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial ws %s: %v", wsURL, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	readUntilV2(t, conn, realtime.TypeAuthOK)
	return conn
}

func mintM5AgentToken(t *testing.T, secret string, userID, tenantID uint64, username string) string {
	t.Helper()
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, authjwt.AgentClaims{
		UserID:    userID,
		TenantID:  tenantID,
		Username:  username,
		TokenType: "access",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}).SignedString([]byte(secret))
	if err != nil {
		t.Fatalf("sign agent jwt: %v", err)
	}
	return tok
}

func TestM5RichMessagingEditReplyReactionDeliveryAndMentions(t *testing.T) {
	srv, ts, _ := setupM5Server(t)

	// 1. Visitor session & conversation
	code, ses := m5HTTPJSON(t, "POST", ts.URL+"/api/v1/im/visitor/session", "", map[string]any{
		"app_key":      "demo",
		"guest_key":    "m5-guest-1",
		"display_name": "VIP Visitor",
	})
	if code != 200 {
		t.Fatalf("visitor session status=%d body=%v", code, ses)
	}
	guestToken := ses["data"].(map[string]any)["guest_token"].(string)

	code, convResp := m5HTTPJSON(t, "POST", ts.URL+"/api/v1/im/conversations", guestToken, map[string]any{"channel": "h5"})
	if code != 200 {
		t.Fatalf("create conv status=%d body=%v", code, convResp)
	}
	convPID := convResp["data"].(map[string]any)["public_id"].(string)

	agent1Tok := mintM5AgentToken(t, srv.Secret, 101, 1, "agent-one")
	agent2Tok := mintM5AgentToken(t, srv.Secret, 102, 1, "agent-two")
	agent3Tok := mintM5AgentToken(t, srv.Secret, 103, 1, "agent-three")

	visitorWS := m5DialWSV2(t, ts.URL, "token="+guestToken)
	agent1WS := m5DialWSV2(t, ts.URL, "token="+agent1Tok)
	agent2WS := m5DialWSV2(t, ts.URL, "token="+agent2Tok)
	agent3WS := m5DialWSV2(t, ts.URL, "token="+agent3Tok)

	// Subscribe visitor + agent1 to conversation
	for _, c := range []*websocket.Conn{visitorWS, agent1WS} {
		_ = c.WriteJSON(map[string]any{
			"v": 2, "type": realtime.TypeConversationSubscribe, "conv": convPID,
		})
		readUntilV2(t, c, realtime.TypeSubscribed)
	}

	// 2. Visitor sends message #1 over WS v2
	_ = visitorWS.WriteJSON(map[string]any{
		"v": 2, "type": realtime.TypeMessageSend, "request_id": "req-1", "conv": convPID,
		"data": map[string]any{"client_msg_id": "m5-c1", "msg_type": "text", "content": map[string]any{"text": "Original hello"}},
	})
	ack1 := readUntilV2(t, visitorWS, realtime.TypeMessageAck)
	var ackData map[string]any
	_ = json.Unmarshal(ack1.Data, &ackData)
	msg1ID := uint64(ackData["id"].(float64))
	msg1Seq := int64(ackData["seq"].(float64))
	readUntilV2(t, agent1WS, realtime.TypeMessageNew)

	// 3. Agent1 quotes/replies to msg1Seq and @mentions agent2 (NOT agent3)
	_ = agent1WS.WriteJSON(map[string]any{
		"v": 2, "type": realtime.TypeMessageSend, "request_id": "req-2", "conv": convPID,
		"data": map[string]any{
			"client_msg_id":     "m5-c2",
			"msg_type":          "text",
			"reply_to_seq":      msg1Seq,
			"mention_agent_ids": []uint64{102},
			"content":           map[string]any{"text": "@agent-two please assist"},
		},
	})
	ack2 := readUntilV2(t, agent1WS, realtime.TypeMessageAck)
	var ack2Data map[string]any
	_ = json.Unmarshal(ack2.Data, &ack2Data)
	msg2Map := ack2Data["message"].(map[string]any)
	if int64(msg2Map["reply_to_seq"].(float64)) != msg1Seq {
		t.Fatalf("expected reply_to_seq=%d, got %v", msg1Seq, msg2Map["reply_to_seq"])
	}
	msg2Seq := int64(ack2Data["seq"].(float64))

	// Agent2 receives directed `agent.mention`
	mentionFrame := readUntilV2(t, agent2WS, realtime.TypeAgentMention)
	var mentionData map[string]any
	_ = json.Unmarshal(mentionFrame.Data, &mentionData)
	if mentionData["conversation_public_id"] != convPID {
		t.Fatalf("unexpected mention payload: %+v", mentionData)
	}
	// Agent3 MUST NOT receive agent.mention
	_ = agent3WS.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	for {
		_, raw, rerr := agent3WS.ReadMessage()
		if rerr != nil {
			break
		}
		if strings.Contains(string(raw), realtime.TypeAgentMention) {
			t.Fatalf("unmentioned agent3 unexpectedly received agent.mention: %s", string(raw))
		}
	}
	_ = agent3WS.SetReadDeadline(time.Time{})

	// 4. Visitor edits message #1 (sensitive word masked, edited_at set, hot cache updated, WS pushed)
	// First verify agent1 cannot edit visitor's message
	code, _ = m5HTTPJSON(t, "PUT", fmt.Sprintf("%s/api/v1/im/conversations/%s/messages/%d", ts.URL, convPID, msg1ID), agent1Tok, map[string]any{
		"text": "hijacked",
	})
	if code != 400 {
		t.Fatalf("expected 400 when non-sender edits message, got %d", code)
	}
	// Visitor edits own message
	code, editResp := m5HTTPJSON(t, "PUT", fmt.Sprintf("%s/api/v1/im/conversations/%s/messages/%d", ts.URL, convPID, msg1ID), guestToken, map[string]any{
		"text": "Edited badword text",
	})
	if code != 200 {
		t.Fatalf("edit message failed: status=%d body=%v", code, editResp)
	}
	editedMsg := editResp["data"].(map[string]any)
	if !strings.Contains(editedMsg["content"].(string), "*******") || editedMsg["edited_at"] == nil {
		t.Fatalf("expected masked content and edited_at, got %+v", editedMsg)
	}
	readUntilV2(t, agent1WS, realtime.TypeMessageEdited)

	// 5. Emoji reaction toggle (agent1 adds 👍, then toggles off; internal note isolation)
	code, reactResp := m5HTTPJSON(t, "POST", fmt.Sprintf("%s/api/v1/im/conversations/%s/messages/%d/reactions", ts.URL, convPID, msg1ID), agent1Tok, map[string]any{
		"emoji": "👍",
	})
	if code != 200 || reactResp["data"].(map[string]any)["added"] != true {
		t.Fatalf("expected reaction added=true, status=%d body=%v", code, reactResp)
	}
	readUntilV2(t, visitorWS, realtime.TypeMessageReaction)

	code, reactResp2 := m5HTTPJSON(t, "POST", fmt.Sprintf("%s/api/v1/im/conversations/%s/messages/%d/reactions", ts.URL, convPID, msg1ID), agent1Tok, map[string]any{
		"emoji": "👍",
	})
	if code != 200 || reactResp2["data"].(map[string]any)["added"] != false {
		t.Fatalf("expected reaction toggle-off added=false, status=%d body=%v", code, reactResp2)
	}

	// Internal note cannot be reacted to by visitor
	code, intResp := m5HTTPJSON(t, "POST", fmt.Sprintf("%s/api/v1/im/conversations/%s/messages", ts.URL, convPID), agent1Tok, map[string]any{
		"msg_type":   "text",
		"visibility": "internal",
		"content":    map[string]any{"text": "secret internal note"},
	})
	if code != 200 {
		t.Fatalf("create internal note failed: %d", code)
	}
	intMsgID := uint64(intResp["data"].(map[string]any)["id"].(float64))
	code, _ = m5HTTPJSON(t, "POST", fmt.Sprintf("%s/api/v1/im/conversations/%s/messages/%d/reactions", ts.URL, convPID, intMsgID), guestToken, map[string]any{
		"emoji": "👀",
	})
	if code != 403 {
		t.Fatalf("visitor reacting to internal note must be 403, got %d", code)
	}

	// 6. Delivery receipt over WS v2 (`message.delivered`)
	_ = visitorWS.WriteJSON(map[string]any{
		"v": 2, "type": realtime.TypeMessageDelivered, "request_id": "del-1", "conv": convPID,
		"data": map[string]any{"seq": msg2Seq},
	})
	delFrame := readUntilV2(t, agent1WS, realtime.TypeMessageDelivered)
	var delData map[string]any
	_ = json.Unmarshal(delFrame.Data, &delData)
	if delData["receiver"] != "visitor" || int64(delData["visitor_last_delivered_seq"].(float64)) != msg2Seq {
		t.Fatalf("unexpected delivery receipt payload: %+v", delData)
	}

	// Verify sync response reflects updated hot-cache content & delivery cursor
	_ = visitorWS.WriteJSON(map[string]any{
		"v": 2, "type": realtime.TypeSync, "request_id": "sync-m5", "conv": convPID,
		"data": map[string]any{"after_seq": 0, "limit": 50},
	})
	syncFrame := readUntilV2(t, visitorWS, realtime.TypeSyncResult)
	var syncData map[string]any
	_ = json.Unmarshal(syncFrame.Data, &syncData)
	if int64(syncData["visitor_last_delivered_seq"].(float64)) != msg2Seq {
		t.Fatalf("expected sync visitor_last_delivered_seq=%d, got %v", msg2Seq, syncData["visitor_last_delivered_seq"])
	}
	msgs := syncData["messages"].([]any)
	foundEdited := false
	for _, raw := range msgs {
		m := raw.(map[string]any)
		if uint64(m["id"].(float64)) == msg1ID && strings.Contains(m["content"].(string), "*******") {
			foundEdited = true
		}
	}
	if !foundEdited {
		t.Fatalf("sync result did not reflect edited message from hot cache: %+v", msgs)
	}
}

func TestM5TenantQuotasCellRoutingAndSupervisorCoalescing(t *testing.T) {
	srv, ts, _ := setupM5Server(t)
	fixedNow := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	srv.Quotas = enterprise.NewQuotaManager(enterprise.QuotaConfig{
		DefaultQuota: enterprise.TenantQuota{MaxMsgPerSec: 2, MaxConnections: 1},
		Now:          func() time.Time { return fixedNow },
	})
	srv.Quotas.OnRejected = func(tid uint64, _ string) {
		srv.SupervisorAgg.RecordQuotaReject(tid)
	}

	// 1. Cell routing API + WidgetConfig
	code, cellResp := m5HTTPJSON(t, "GET", ts.URL+"/api/v1/im/routing/cell?app_key=demo", "", nil)
	if code != 200 {
		t.Fatalf("routing/cell failed: %d %v", code, cellResp)
	}
	cellData := cellResp["data"].(map[string]any)
	if cellData["cell_id"] != "cell-vip-1" || cellData["region"] != "cn-north-1" {
		t.Fatalf("expected cell-vip-1, got %+v", cellData)
	}
	code, wcfg := m5HTTPJSON(t, "GET", ts.URL+"/api/v1/im/widget/config?app_key=demo", "", nil)
	if code != 200 || wcfg["data"].(map[string]any)["cell_id"] != "cell-vip-1" {
		t.Fatalf("expected cell_id in widget config, got %d %v", code, wcfg)
	}

	// 2. Connection quota: tenant 1 capped at 1 concurrent WS connection
	supTok := mintM5AgentToken(t, srv.Secret, 200, 1, "sup")
	req, _ := http.NewRequest("POST", ts.URL+"/api/v1/im/ws/ticket", nil)
	req.Header.Set("X-Auth-User-ID", "200")
	req.Header.Set("X-Auth-Username", "sup")
	req.Header.Set("X-Auth-Tenant-ID", "1")
	req.Header.Set("X-Auth-Permissions", "im:admin:manage,im:agent:access")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("ticket req: %v", err)
	}
	var supTicketBody map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&supTicketBody)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("supervisor ticket failed: %d %v", resp.StatusCode, supTicketBody)
	}
	supTicketData := supTicketBody["data"].(map[string]any)
	if supTicketData["cell_id"] != "cell-vip-1" {
		t.Fatalf("expected cell_id on ticket response, got %+v", supTicketData)
	}
	supWS := m5DialWSV2(t, ts.URL, "ticket="+supTicketData["ticket"].(string))

	// 2nd WS connection for tenant 1 MUST be rejected with 429
	wsURL2 := "ws" + strings.TrimPrefix(ts.URL, "http") + "/im/ws?v=2&token=" + supTok
	_, httpResp, dialErr := websocket.DefaultDialer.Dial(wsURL2, nil)
	if dialErr == nil || httpResp == nil || httpResp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on 2nd tenant-1 WS conn, got err=%v resp=%v", dialErr, httpResp)
	}

	// 3. Message quota on REST: 2 allowed, 3rd returns 429
	_, ses := m5HTTPJSON(t, "POST", ts.URL+"/api/v1/im/visitor/session", "", map[string]any{
		"app_key": "demo", "guest_key": "m5-quota-guest",
	})
	guestTok := ses["data"].(map[string]any)["guest_token"].(string)
	_, convResp := m5HTTPJSON(t, "POST", ts.URL+"/api/v1/im/conversations", guestTok, map[string]any{"channel": "h5"})
	convPID := convResp["data"].(map[string]any)["public_id"].(string)

	for i := 1; i <= 2; i++ {
		c, _ := m5HTTPJSON(t, "POST", fmt.Sprintf("%s/api/v1/im/conversations/%s/messages", ts.URL, convPID), guestTok, map[string]any{
			"msg_type": "text", "content": map[string]any{"text": fmt.Sprintf("msg-%d", i)},
		})
		if c != 200 {
			t.Fatalf("msg %d expected 200, got %d", i, c)
		}
	}
	c3, body3 := m5HTTPJSON(t, "POST", fmt.Sprintf("%s/api/v1/im/conversations/%s/messages", ts.URL, convPID), guestTok, map[string]any{
		"msg_type": "text", "content": map[string]any{"text": "msg-3-over-quota"},
	})
	if c3 != http.StatusTooManyRequests {
		t.Fatalf("expected 429 when tenant message quota exceeded, got %d body=%v", c3, body3)
	}

	// 4. Supervisor 1s coalesced metrics frame arrives on supWS after FlushNow()
	if emitted := srv.SupervisorAgg.FlushNow(); emitted != 1 {
		t.Fatalf("expected 1 coalesced supervisor frame emitted, got %d", emitted)
	}
	metricsFrame := readUntilV2(t, supWS, realtime.TypeSupervisorMetrics)
	var mData map[string]any
	_ = json.Unmarshal(metricsFrame.Data, &mData)
	if int64(mData["messages_in"].(float64)) != 2 || int64(mData["quota_rejects"].(float64)) < 2 {
		t.Fatalf("unexpected supervisor.metrics payload: %+v", mData)
	}
}
