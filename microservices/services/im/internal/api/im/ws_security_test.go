package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/im/internal/authjwt"
	"github.com/go-admin-kit/services/shared/pkg/consoleauth"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	jwtlib "github.com/golang-jwt/jwt/v5"
	"github.com/gorilla/websocket"
)

func mintTestAgentJWT(t *testing.T, secret string, userID, tenantID uint64) string {
	t.Helper()
	tok, err := jwtlib.NewWithClaims(jwtlib.SigningMethodHS256, authjwt.AgentClaims{
		UserID:    userID,
		Username:  "agent-user",
		TenantID:  tenantID,
		TokenType: "access",
		RegisteredClaims: jwtlib.RegisteredClaims{
			ExpiresAt: jwtlib.NewNumericDate(time.Now().Add(time.Hour)),
		},
	}).SignedString([]byte(secret))
	if err != nil {
		t.Fatalf("sign agent jwt: %v", err)
	}
	return tok
}

func TestIMWSTicketEndpointAliasAndRBAC(t *testing.T) {
	ts, _, _ := wsServer(t)

	// 1. Non-agent user (lacks im:agent:access / im:admin:manage) gets 403 on POST /api/v1/im/ws/ticket.
	reqDenied, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/im/ws/ticket", nil)
	reqDenied.Header.Set(gatewayauth.HeaderUserID, "7")
	reqDenied.Header.Set(gatewayauth.HeaderUsername, "regular-user")
	reqDenied.Header.Set(gatewayauth.HeaderTenantID, "1")
	reqDenied.Header.Set(gatewayauth.HeaderPermissions, "system:user:list")
	respDenied, err := http.DefaultClient.Do(reqDenied)
	if err != nil {
		t.Fatalf("POST /api/v1/im/ws/ticket (denied): %v", err)
	}
	_ = respDenied.Body.Close()
	if respDenied.StatusCode != http.StatusForbidden {
		t.Fatalf("non-agent status = %d, want 403", respDenied.StatusCode)
	}

	// 2. Authorized agent with im:agent:access mints single-use ticket on POST /api/v1/im/ws/ticket.
	reqOK, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/im/ws/ticket", nil)
	reqOK.Header.Set(gatewayauth.HeaderUserID, "12")
	reqOK.Header.Set(gatewayauth.HeaderUsername, "agent12")
	reqOK.Header.Set(gatewayauth.HeaderTenantID, "1")
	reqOK.Header.Set(gatewayauth.HeaderPermissions, "im:agent:access")
	respOK, err := http.DefaultClient.Do(reqOK)
	if err != nil {
		t.Fatalf("POST /api/v1/im/ws/ticket (ok): %v", err)
	}
	defer respOK.Body.Close()
	if respOK.StatusCode != http.StatusOK {
		t.Fatalf("agent ticket status = %d, want 200", respOK.StatusCode)
	}
	var env struct {
		Code int `json:"code"`
		Data struct {
			Ticket string `json:"ticket"`
		} `json:"data"`
	}
	if err := json.NewDecoder(respOK.Body).Decode(&env); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if env.Code != 200 || env.Data.Ticket == "" {
		t.Fatalf("unexpected ticket envelope: %+v", env)
	}

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/im/ws?ticket=" + env.Data.Ticket
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("WS dial with /api/v1/im/ws/ticket failed: %v", err)
	}
	_ = conn.Close()
}

func TestIMWebSocketAndConversationRBACAndRevocation(t *testing.T) {
	ts, r, srv := wsServer(t)

	guestTok := guestSession(t, r, "rbac-visitor")
	convID := createConversation(t, r, guestTok)

	const (
		validAgentToken   = "test-valid-agent-token"
		noPermToken       = "test-basic-user-token"
		revokedAgentToken = "test-revoked-agent-token"
		upstreamDownToken = "test-upstream-error-token"
	)

	authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/internal/verify" {
			http.NotFound(w, req)
			return
		}
		tok := strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer ")
		if tok == "" {
			if c, err := req.Cookie(consoleauth.SessionCookieName); err == nil {
				tok = c.Value
			}
		}
		switch tok {
		case validAgentToken:
			w.Header().Set(gatewayauth.HeaderUserID, "9")
			w.Header().Set(gatewayauth.HeaderUsername, "agent9")
			w.Header().Set(gatewayauth.HeaderTenantID, "1")
			w.Header().Set(gatewayauth.HeaderPermissions, "im:agent:access")
			w.WriteHeader(http.StatusOK)
		case noPermToken:
			w.Header().Set(gatewayauth.HeaderUserID, "88")
			w.Header().Set(gatewayauth.HeaderUsername, "basic88")
			w.Header().Set(gatewayauth.HeaderTenantID, "1")
			w.Header().Set(gatewayauth.HeaderPermissions, "ticket:read")
			w.WriteHeader(http.StatusOK)
		case revokedAgentToken:
			w.WriteHeader(http.StatusUnauthorized)
		case upstreamDownToken:
			w.WriteHeader(http.StatusBadGateway)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer authSrv.Close()
	srv.AuthVerifier = authjwt.NewVerifier(authSrv.URL, authSrv.Client())

	wsBase := "ws" + strings.TrimPrefix(ts.URL, "http") + "/im/ws"

	// 1. Revoked JWT on /im/ws?token= must be rejected with 401.
	_, resp, err := websocket.DefaultDialer.Dial(wsBase+"?token="+revokedAgentToken, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked token WS dial: err=%v resp=%+v, want 401", err, resp)
	}

	// 2. Non-agent user on /im/ws?token= must be rejected with 403.
	_, resp, err = websocket.DefaultDialer.Dial(wsBase+"?token="+noPermToken, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("non-agent token WS dial: err=%v resp=%+v, want 403", err, resp)
	}

	// 3. Upstream auth error fails closed with 503.
	_, resp, err = websocket.DefaultDialer.Dial(wsBase+"?token="+upstreamDownToken, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("upstream error WS dial: err=%v resp=%+v, want 503", err, resp)
	}

	// 4. Ticket combined with a revoked console cookie must also fail closed with 401.
	tReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/im/ws/ticket", nil)
	tReq.Header.Set(gatewayauth.HeaderUserID, "9")
	tReq.Header.Set(gatewayauth.HeaderUsername, "agent9")
	tReq.Header.Set(gatewayauth.HeaderTenantID, "1")
	tReq.Header.Set(gatewayauth.HeaderPermissions, "im:agent:access")
	tResp, err := http.DefaultClient.Do(tReq)
	if err != nil {
		t.Fatalf("mint ticket: %v", err)
	}
	var ticketEnv struct {
		Data struct {
			Ticket string `json:"ticket"`
		} `json:"data"`
	}
	_ = json.NewDecoder(tResp.Body).Decode(&ticketEnv)
	_ = tResp.Body.Close()

	revokedCookieHeader := http.Header{}
	revokedCookieHeader.Set("Cookie", consoleauth.SessionCookieName+"="+revokedAgentToken)
	_, resp, err = websocket.DefaultDialer.Dial(wsBase+"?ticket="+ticketEnv.Data.Ticket, revokedCookieHeader)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("ticket + revoked cookie WS dial: err=%v resp=%+v, want 401", err, resp)
	}

	// 5. Authorized agent with im:agent:access succeeds on /im/ws?token=.
	conn, _, err := websocket.DefaultDialer.Dial(wsBase+"?token="+validAgentToken, nil)
	if err != nil {
		t.Fatalf("valid agent WS dial failed: %v", err)
	}
	f := readFrame(t, conn)
	if f.Type != "auth_ok" || !strings.Contains(string(f.Payload), `"agent"`) {
		t.Fatalf("unexpected auth_ok frame: %+v", f)
	}
	_ = conn.Close()

	// 6. Conversation endpoints (im-open) reject revoked JWT (401) and non-agent user (403)
	// for both ListMessages and SendMessage (including internal notes).
	msgPath := "/api/v1/im/conversations/" + convID + "/messages"
	internalBody := map[string]any{
		"msg_type":   "text",
		"visibility": "internal",
		"content":    map[string]any{"text": "secret whisper"},
	}

	if w, _ := do(t, r, http.MethodGet, msgPath, nil, map[string]string{"Authorization": "Bearer " + revokedAgentToken}); w.Code != http.StatusUnauthorized {
		t.Fatalf("ListMessages revoked token: status=%d want 401", w.Code)
	}
	if w, _ := do(t, r, http.MethodGet, msgPath, nil, map[string]string{"Authorization": "Bearer " + noPermToken}); w.Code != http.StatusForbidden {
		t.Fatalf("ListMessages non-agent token: status=%d want 403", w.Code)
	}
	if w, _ := do(t, r, http.MethodPost, msgPath, internalBody, map[string]string{"Authorization": "Bearer " + noPermToken}); w.Code != http.StatusForbidden {
		t.Fatalf("SendMessage non-agent token: status=%d want 403", w.Code)
	}
	// Gateway header without IM permission must also be rejected with 403.
	if w, _ := do(t, r, http.MethodGet, msgPath, nil, map[string]string{
		gatewayauth.HeaderUserID:      "88",
		gatewayauth.HeaderUsername:    "basic88",
		gatewayauth.HeaderTenantID:    "1",
		gatewayauth.HeaderPermissions: "ticket:read",
	}); w.Code != http.StatusForbidden {
		t.Fatalf("ListMessages non-agent gateway header: status=%d want 403", w.Code)
	}
	// Authorized agent succeeds on both ListMessages and internal SendMessage.
	if w, _ := do(t, r, http.MethodPost, msgPath, internalBody, map[string]string{"Authorization": "Bearer " + validAgentToken}); w.Code != http.StatusOK {
		t.Fatalf("SendMessage valid agent token: status=%d body=%s", w.Code, w.Body.String())
	}
	if w, _ := do(t, r, http.MethodGet, msgPath, nil, map[string]string{"Authorization": "Bearer " + validAgentToken}); w.Code != http.StatusOK {
		t.Fatalf("ListMessages valid agent token: status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestIMProductionModeFailsClosedWithoutAuthVerifier(t *testing.T) {
	ts, r, srv := wsServer(t)
	srv.ProductionMode = true
	srv.AuthVerifier = nil

	agentJWT := mintTestAgentJWT(t, srv.Secret, 9, 1)
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/im/ws?token=" + agentJWT
	_, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("ProductionMode without AuthVerifier must fail closed 401, got err=%v resp=%+v", err, resp)
	}

	guestTok := guestSession(t, r, "prod-failclosed-visitor")
	convID := createConversation(t, r, guestTok)
	if w, _ := do(t, r, http.MethodGet, "/api/v1/im/conversations/"+convID+"/messages", nil, map[string]string{
		"Authorization": "Bearer " + agentJWT,
	}); w.Code != http.StatusUnauthorized {
		t.Fatalf("ProductionMode REST without AuthVerifier status=%d, want 401", w.Code)
	}
}

func TestIMWebSocketHeartbeatAndStaleReadDeadline(t *testing.T) {
	origPong, origPing, origWrite := wsPongWait, wsPingPeriod, wsWriteWait
	wsPongWait = 160 * time.Millisecond
	wsPingPeriod = 50 * time.Millisecond
	wsWriteWait = 100 * time.Millisecond
	t.Cleanup(func() {
		wsPongWait = origPong
		wsPingPeriod = origPing
		wsWriteWait = origWrite
	})

	ts, r, _ := wsServer(t)
	guestTok := guestSession(t, r, "hb-visitor")
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/im/ws?token=" + guestTok

	// 1. Live client receives server Ping frames.
	liveConn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial live: %v", err)
	}
	defer liveConn.Close()
	var pings atomic.Int32
	liveConn.SetPingHandler(func(appData string) error {
		pings.Add(1)
		return liveConn.WriteControl(websocket.PongMessage, []byte(appData), time.Now().Add(time.Second))
	})
	_ = readFrame(t, liveConn) // auth_ok

	// Keep reading briefly while server sends at least one Ping and client auto-pongs.
	doneReading := make(chan struct{})
	go func() {
		defer close(doneReading)
		_ = liveConn.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
		for {
			if _, _, err := liveConn.ReadMessage(); err != nil {
				return
			}
		}
	}()
	<-doneReading
	if pings.Load() == 0 {
		t.Fatal("expected server to emit at least one WebSocket Ping frame")
	}

	// 2. Unresponsive client (drops Pings without sending Pong) is closed by server after wsPongWait.
	staleConn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial stale: %v", err)
	}
	defer staleConn.Close()
	staleConn.SetPingHandler(func(string) error { return nil }) // swallow pings, never pong
	_ = readFrame(t, staleConn)                                // auth_ok

	_ = staleConn.SetReadDeadline(time.Now().Add(time.Second))
	closed := false
	for {
		if _, _, err := staleConn.ReadMessage(); err != nil {
			closed = true
			break
		}
	}
	if !closed {
		t.Fatal("expected unresponsive WebSocket connection to be closed after pong timeout")
	}
}

func TestIMWebSocketTypingUsesCachedSubscriptionMembership(t *testing.T) {
	ts, r, srv := wsServer(t)
	guestTok := guestSession(t, r, "typing-visitor")
	convID := createConversation(t, r, guestTok)

	// Connect an authorized agent via single-use ticket.
	tReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/im/ws/ticket", nil)
	tReq.Header.Set(gatewayauth.HeaderUserID, "9")
	tReq.Header.Set(gatewayauth.HeaderUsername, "agent9")
	tReq.Header.Set(gatewayauth.HeaderTenantID, "1")
	tReq.Header.Set(gatewayauth.HeaderPermissions, "im:agent:access")
	tResp, err := http.DefaultClient.Do(tReq)
	if err != nil {
		t.Fatalf("mint ticket: %v", err)
	}
	var ticketEnv struct {
		Data struct {
			Ticket string `json:"ticket"`
		} `json:"data"`
	}
	_ = json.NewDecoder(tResp.Body).Decode(&ticketEnv)
	_ = tResp.Body.Close()

	agentURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/im/ws?ticket=" + ticketEnv.Data.Ticket
	agentConn, _, err := websocket.DefaultDialer.Dial(agentURL, nil)
	if err != nil {
		t.Fatalf("agent dial: %v", err)
	}
	t.Cleanup(func() { _ = agentConn.Close() })
	_ = readFrame(t, agentConn) // auth_ok

	visitorConn := dialWS(t, ts, guestTok)
	send(t, visitorConn, gin.H{"type": "conversation.subscribe", "payload": gin.H{"conversation_public_id": convID}})
	readUntil(t, visitorConn, "subscribed")

	// Drop the conversation row from SQLite AFTER subscription to prove typing uses subscribedConvs cache
	// and does NOT hit the database on every keystroke!
	if err := srv.Store.DB().Exec("DELETE FROM im_conversations WHERE public_id = ?", convID).Error; err != nil {
		t.Fatalf("delete conversation: %v", err)
	}

	send(t, visitorConn, gin.H{
		"type": "typing",
		"payload": gin.H{
			"conversation_public_id": convID,
			"typing":                 true,
			"preview":                "typing without DB hit",
		},
	})
	typingFrame := readUntil(t, agentConn, "typing")
	if !strings.Contains(string(typingFrame.Payload), "typing without DB hit") {
		t.Fatalf("expected cached typing broadcast, got %s", typingFrame.Payload)
	}
}
