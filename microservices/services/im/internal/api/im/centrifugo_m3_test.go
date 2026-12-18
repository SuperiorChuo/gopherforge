package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/im/internal/edge"
	"github.com/go-admin-kit/services/im/internal/realtime"
	"github.com/go-admin-kit/services/im/internal/store/im"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	goredis "github.com/redis/go-redis/v9"
)

const (
	testCentSecret     = "centrifugo-token-secret-32-chars!!"
	testCentAPIKey     = "centrifugo-api-key-32-characters!!"
	testCentProxyToken = "centrifugo-proxy-token-32-chars!!!"
)

type capturedCentPush struct {
	Path     string
	Channel  string
	Channels []string
	Env      realtime.Envelope
}

func newCentrifugoTestServer(t *testing.T, mode string) (*gin.Engine, *Server, *[]capturedCentPush, *sync.Mutex) {
	t.Helper()
	var (
		mu     sync.Mutex
		pushes []capturedCentPush
	)
	fakeCent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != testCentAPIKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body struct {
			Channel  string            `json:"channel"`
			Channels []string          `json:"channels"`
			Data     realtime.Envelope `json:"data"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		pushes = append(pushes, capturedCentPush{
			Path:     r.URL.Path,
			Channel:  body.Channel,
			Channels: body.Channels,
			Env:      body.Data,
		})
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(fakeCent.Close)

	r, srv := newTestRouterWithServer(t)
	mr := miniredis.RunT(t)
	rcli := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rcli.Close() })
	srv.AgentConns = realtime.NewAgentConnTracker(rcli, "gak:test:cent:conns:", 60*time.Second)

	cent := edge.NewCentrifugoPublisher(edge.CentrifugoConfig{
		APIURL:      fakeCent.URL,
		PublicURL:   "/im/edge/connection/websocket",
		APIKey:      testCentAPIKey,
		TokenSecret: testCentSecret,
		ProxyToken:  testCentProxyToken,
		TokenTTL:    10 * time.Minute,
	})
	srv.Centrifugo = cent
	srv.CentrifugoProxyToken = testCentProxyToken
	switch mode {
	case edge.ModeHybrid:
		srv.Edge = &edge.HybridPublisher{
			Embedded:   &edge.EmbeddedPublisher{Hub: srv.Hub, AgentHub: srv.AgentHub},
			Centrifugo: cent,
		}
	case edge.ModeCentrifugo:
		srv.Edge = cent
	default:
		srv.Edge = &edge.EmbeddedPublisher{Hub: srv.Hub, AgentHub: srv.AgentHub}
	}
	return r, srv, &pushes, &mu
}

func TestM3TicketNegotiatesEmbeddedAndCentrifugo(t *testing.T) {
	// 1. Default embedded mode -> transport=embedded, no Centrifugo token
	rEmb, _ := newTestRouterWithServer(t)
	wEmb, envEmb := do(t, rEmb, http.MethodPost, "/api/v1/im/ws/ticket", nil, map[string]string{
		gatewayauth.HeaderUserID:      "10",
		gatewayauth.HeaderUsername:    "agent10",
		gatewayauth.HeaderTenantID:    "1",
		gatewayauth.HeaderPermissions: "im:agent:access",
	})
	if wEmb.Code != http.StatusOK {
		t.Fatalf("embedded ticket status = %d", wEmb.Code)
	}
	var embData struct {
		Ticket    string `json:"ticket"`
		Transport string `json:"transport"`
		Token     string `json:"token"`
	}
	decodeInto(t, envEmb.Data, &embData)
	if embData.Ticket == "" || embData.Transport != edge.ModeEmbedded || embData.Token != "" {
		t.Fatalf("unexpected embedded ticket payload: %+v", embData)
	}

	// 2. Centrifugo mode -> agent & visitor tickets carry signed Centrifugo JWT + endpoint + channels
	rCent, srv, _, _ := newCentrifugoTestServer(t, edge.ModeCentrifugo)
	sg, err := srv.Store.CreateSkillGroup(context.Background(), store.SkillGroupInput{TenantID: 1, Name: "VIP", Code: "vip-m3"})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = srv.Store.UpsertAgentSkill(context.Background(), 10, sg.ID, 5, 1)

	wAgent, envAgent := do(t, rCent, http.MethodPost, "/api/v1/im/ws/ticket", nil, map[string]string{
		gatewayauth.HeaderUserID:      "10",
		gatewayauth.HeaderUsername:    "sup10",
		gatewayauth.HeaderTenantID:    "1",
		gatewayauth.HeaderPermissions: "im:admin:manage",
	})
	if wAgent.Code != http.StatusOK {
		t.Fatalf("centrifugo agent ticket status = %d", wAgent.Code)
	}
	var agentData struct {
		Transport string   `json:"transport"`
		Endpoint  string   `json:"endpoint"`
		Token     string   `json:"token"`
		Channels  []string `json:"channels"`
	}
	decodeInto(t, envAgent.Data, &agentData)
	if agentData.Transport != edge.ModeCentrifugo || agentData.Endpoint != "/im/edge/connection/websocket" || agentData.Token == "" {
		t.Fatalf("unexpected centrifugo agent ticket: %+v", agentData)
	}
	claims, err := edge.ParseConnectionToken(testCentSecret, agentData.Token)
	if err != nil {
		t.Fatalf("ParseConnectionToken error = %v", err)
	}
	if claims.Subject != "agent:1:10" || !claims.Info.Supervisor || len(claims.Channels) < 4 {
		t.Fatalf("unexpected agent centrifugo claims: %+v", claims)
	}

	// Visitor ticket
	guestTok := guestSession(t, rCent, "m3-vis-ticket")
	wVis, envVis := do(t, rCent, http.MethodPost, "/api/v1/im/visitor/ws/ticket", map[string]any{}, map[string]string{
		"Authorization": "Bearer " + guestTok,
	})
	if wVis.Code != http.StatusOK {
		t.Fatalf("centrifugo visitor ticket status = %d", wVis.Code)
	}
	var visData struct {
		Transport string `json:"transport"`
		Endpoint  string `json:"endpoint"`
		Token     string `json:"token"`
	}
	decodeInto(t, envVis.Data, &visData)
	if visData.Transport != edge.ModeCentrifugo || visData.Token == "" {
		t.Fatalf("unexpected centrifugo visitor ticket: %+v", visData)
	}
	vClaims, err := edge.ParseConnectionToken(testCentSecret, visData.Token)
	if err != nil || vClaims.Info.Role != realtime.RoleVisitor || len(vClaims.Channels) != 0 {
		t.Fatalf("unexpected visitor centrifugo claims: %+v err=%v", vClaims, err)
	}
}

func TestM3CentrifugoProxyFailClosedAndStrictSubscribeACL(t *testing.T) {
	// Fail-closed when proxy token is unset
	rDisabled, _ := newTestRouterWithServer(t)
	wDis, _ := do(t, rDisabled, http.MethodPost, "/internal/im/centrifugo/subscribe", map[string]any{
		"user": "agent:1:10", "channel": "im:tenant:1",
	}, nil)
	if wDis.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when proxy token unset, got %d", wDis.Code)
	}

	r, srv, _, _ := newCentrifugoTestServer(t, edge.ModeCentrifugo)
	// Wrong proxy token -> 401
	wBad, _ := do(t, r, http.MethodPost, "/internal/im/centrifugo/subscribe", map[string]any{
		"user": "agent:1:10", "channel": "im:tenant:1",
	}, map[string]string{centrifugoProxyHeader: "wrong"})
	if wBad.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong proxy token, got %d", wBad.Code)
	}

	// Setup conversations & skill groups
	sgA, _ := srv.Store.CreateSkillGroup(context.Background(), store.SkillGroupInput{TenantID: 1, Name: "A", Code: "sga-m3"})
	sgB, _ := srv.Store.CreateSkillGroup(context.Background(), store.SkillGroupInput{TenantID: 1, Name: "B", Code: "sgb-m3"})
	_, _ = srv.Store.UpsertAgentSkill(context.Background(), 10, sgA.ID, 5, 1)

	g1 := guestSession(t, r, "acl-v1")
	g2 := guestSession(t, r, "acl-v2")
	conv1PID := createConversation(t, r, g1)
	conv2PID := createConversation(t, r, g2)
	conv1, _ := srv.Store.GetConversationByPublicID(conv1PID)

	proxyHeaders := map[string]string{centrifugoProxyHeader: testCentProxyToken}
	checkSub := func(user string, info edge.ClientInfo, channel string, wantAllow bool) {
		t.Helper()
		w, _ := do(t, r, http.MethodPost, "/internal/im/centrifugo/subscribe", map[string]any{
			"user": user, "info": info, "channel": channel,
		}, proxyHeaders)
		if w.Code != http.StatusOK {
			t.Fatalf("subscribe %s %s http=%d", user, channel, w.Code)
		}
		var res struct {
			Result map[string]any `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &res)
		allowed := res.Error == nil && res.Result != nil
		if allowed != wantAllow {
			t.Fatalf("subscribe(%s, %s) allowed=%v, want %v (body=%s)", user, channel, allowed, wantAllow, w.Body.String())
		}
	}

	vInfo := edge.ClientInfo{Role: realtime.RoleVisitor, SiteID: conv1.SiteID, UserID: conv1.VisitorID}
	vUser := edge.SubjectForClient(vInfo)
	checkSub(vUser, vInfo, edge.ConvChannel(conv1PID), true)
	checkSub(vUser, vInfo, edge.ConvChannel(conv2PID), false)
	checkSub(vUser, vInfo, edge.ConvInternalChannel(conv1PID), false)
	checkSub(vUser, vInfo, edge.AgentChannel(1, 10), false)
	checkSub(vUser, vInfo, edge.QueueChannel(1, 0), false)
	checkSub(vUser, vInfo, edge.SupervisorChannel(1), false)

	aInfo := edge.ClientInfo{Role: realtime.RoleAgent, TenantID: 1, UserID: 10, Supervisor: false}
	aUser := edge.SubjectForClient(aInfo)
	checkSub(aUser, aInfo, edge.ConvChannel(conv1PID), true)
	checkSub(aUser, aInfo, edge.ConvInternalChannel(conv1PID), true)
	checkSub(aUser, aInfo, edge.AgentChannel(1, 10), true)
	checkSub(aUser, aInfo, edge.AgentChannel(1, 20), false)
	checkSub(aUser, aInfo, edge.QueueChannel(1, sgA.ID), true)
	checkSub(aUser, aInfo, edge.QueueChannel(1, sgB.ID), false)
	checkSub(aUser, aInfo, edge.SupervisorChannel(1), false)
	checkSub(aUser, aInfo, edge.TenantChannel(2), false)

	sInfo := edge.ClientInfo{Role: realtime.RoleAgent, TenantID: 1, UserID: 99, Supervisor: true}
	checkSub(edge.SubjectForClient(sInfo), sInfo, edge.SupervisorChannel(1), true)
}

func TestM3CentrifugoRPCSendSyncInternalAndConnectDisconnectPresence(t *testing.T) {
	r, srv, pushesPtr, mu := newCentrifugoTestServer(t, edge.ModeCentrifugo)
	proxyHeaders := map[string]string{centrifugoProxyHeader: testCentProxyToken}

	guestTok := guestSession(t, r, "rpc-guest")
	convPID := createConversation(t, r, guestTok)
	conv, _ := srv.Store.GetConversationByPublicID(convPID)
	_ = srv.Store.AssignConversation(conv, 10)
	_, _ = srv.Store.UpsertPresence(10, "online", "Agent 10")

	vInfo := edge.ClientInfo{Role: realtime.RoleVisitor, SiteID: conv.SiteID, UserID: conv.VisitorID}
	aInfo := edge.ClientInfo{Role: realtime.RoleAgent, TenantID: 1, UserID: 10}

	// Reset pushes accumulated during setup
	mu.Lock()
	*pushesPtr = nil
	mu.Unlock()

	// 1. Visitor sends public message via Centrifugo RPC
	rpcSendBody := map[string]any{
		"client": "v-client-1",
		"user":   edge.SubjectForClient(vInfo),
		"info":   vInfo,
		"method": realtime.TypeMessageSend,
		"data": map[string]any{
			"conversation_public_id": convPID,
			"client_msg_id":          "cent-c1",
			"content":                map[string]any{"text": "hello via centrifugo"},
		},
	}
	w1, _ := do(t, r, http.MethodPost, "/internal/im/centrifugo/rpc", rpcSendBody, proxyHeaders)
	var rpcRes1 struct {
		Result struct {
			Data struct {
				ClientMsgID string `json:"client_msg_id"`
				Seq         int64  `json:"seq"`
				Replayed    bool   `json:"replayed"`
			} `json:"data"`
		} `json:"result"`
	}
	_ = json.Unmarshal(w1.Body.Bytes(), &rpcRes1)
	if rpcRes1.Result.Data.ClientMsgID != "cent-c1" || rpcRes1.Result.Data.Seq == 0 || rpcRes1.Result.Data.Replayed {
		t.Fatalf("unexpected first rpc send result: %s", w1.Body.String())
	}

	mu.Lock()
	pushesAfterSend := len(*pushesPtr)
	sawConvMsg := false
	sawDirectedPatch := false
	for _, p := range *pushesPtr {
		if p.Channel == edge.ConvChannel(convPID) && p.Env.Type == realtime.TypeMessageNew && p.Env.V == 2 {
			sawConvMsg = true
		}
		if p.Path == "/api/broadcast" && p.Env.Type == realtime.TypeConversationPatch &&
			strings.Contains(strings.Join(p.Channels, ","), edge.AgentChannel(1, 10)) {
			sawDirectedPatch = true
		}
	}
	mu.Unlock()
	if !sawConvMsg || !sawDirectedPatch {
		t.Fatalf("missing expected centrifugo publishes: sawConvMsg=%v sawDirectedPatch=%v", sawConvMsg, sawDirectedPatch)
	}

	// 2. Idempotent replay via RPC -> replayed=true, same seq, ZERO extra publishes!
	wReplay, _ := do(t, r, http.MethodPost, "/internal/im/centrifugo/rpc", rpcSendBody, proxyHeaders)
	var rpcRes2 struct {
		Result struct {
			Data struct {
				Seq      int64 `json:"seq"`
				Replayed bool  `json:"replayed"`
			} `json:"data"`
		} `json:"result"`
	}
	_ = json.Unmarshal(wReplay.Body.Bytes(), &rpcRes2)
	if !rpcRes2.Result.Data.Replayed || rpcRes2.Result.Data.Seq != rpcRes1.Result.Data.Seq {
		t.Fatalf("expected idempotent replay seq=%d, got %s", rpcRes1.Result.Data.Seq, wReplay.Body.String())
	}
	mu.Lock()
	if len(*pushesPtr) != pushesAfterSend {
		mu.Unlock()
		t.Fatalf("idempotent RPC replay triggered extra Centrifugo publishes (%d -> %d)", pushesAfterSend, len(*pushesPtr))
	}
	mu.Unlock()

	// 3. Agent sends internal whisper note via RPC -> publishes ONLY to :internal + agent scopes, NEVER public im:conv:<pid>
	mu.Lock()
	*pushesPtr = nil
	mu.Unlock()
	wInt, _ := do(t, r, http.MethodPost, "/internal/im/centrifugo/rpc", map[string]any{
		"client": "a-client-1",
		"user":   edge.SubjectForClient(aInfo),
		"info":   aInfo,
		"method": realtime.TypeMessageSend,
		"data": map[string]any{
			"conversation_public_id": convPID,
			"client_msg_id":          "cent-int-1",
			"visibility":             "internal",
			"content":                map[string]any{"text": "edge-secret-note"},
		},
	}, proxyHeaders)
	if wInt.Code != http.StatusOK || strings.Contains(wInt.Body.String(), `"error"`) {
		t.Fatalf("internal note RPC failed: %s", wInt.Body.String())
	}
	mu.Lock()
	sawInternal := false
	for _, p := range *pushesPtr {
		if p.Channel == edge.ConvChannel(convPID) {
			mu.Unlock()
			t.Fatalf("internal whisper leaked to public conversation channel: %+v", p)
		}
		if p.Channel == edge.ConvInternalChannel(convPID) {
			sawInternal = true
		}
	}
	mu.Unlock()
	if !sawInternal {
		t.Fatal("expected internal whisper publish on im:conv:<pid>:internal")
	}

	// 4. Sync RPC visibility isolation: visitor must NOT see internal note; agent MUST see it.
	wVisSync, _ := do(t, r, http.MethodPost, "/internal/im/centrifugo/rpc", map[string]any{
		"client": "v-client-1",
		"user":   edge.SubjectForClient(vInfo),
		"info":   vInfo,
		"method": realtime.TypeSync,
		"data":   map[string]any{"conversation_public_id": convPID, "after_seq": 0, "limit": 50},
	}, proxyHeaders)
	if strings.Contains(wVisSync.Body.String(), "edge-secret-note") || !strings.Contains(wVisSync.Body.String(), "hello via centrifugo") {
		t.Fatalf("visitor sync visibility violation: %s", wVisSync.Body.String())
	}
	wAgentSync, _ := do(t, r, http.MethodPost, "/internal/im/centrifugo/rpc", map[string]any{
		"client": "a-client-1",
		"user":   edge.SubjectForClient(aInfo),
		"info":   aInfo,
		"method": realtime.TypeSync,
		"data":   map[string]any{"conversation_public_id": convPID, "after_seq": 0, "limit": 50},
	}, proxyHeaders)
	if !strings.Contains(wAgentSync.Body.String(), "edge-secret-note") {
		t.Fatalf("agent sync missing internal note: %s", wAgentSync.Body.String())
	}

	// 5. Connect + Disconnect proxy multi-tab presence across Centrifugo nodes
	// Also disconnect the earlier RPC client ("a-client-1") so we test 3 -> 2 -> 1 -> 0 tabs cleanly!
	wT1, envT1 := do(t, r, http.MethodPost, "/api/v1/im/ws/ticket", nil, map[string]string{
		gatewayauth.HeaderUserID: "10", gatewayauth.HeaderUsername: "agent10", gatewayauth.HeaderTenantID: "1", gatewayauth.HeaderPermissions: "im:agent:access",
	})
	wT2, envT2 := do(t, r, http.MethodPost, "/api/v1/im/ws/ticket", nil, map[string]string{
		gatewayauth.HeaderUserID: "10", gatewayauth.HeaderUsername: "agent10", gatewayauth.HeaderTenantID: "1", gatewayauth.HeaderPermissions: "im:agent:access",
	})
	if wT1.Code != http.StatusOK || wT2.Code != http.StatusOK {
		t.Fatalf("ticket status %d/%d", wT1.Code, wT2.Code)
	}
	var tk1, tk2 struct {
		Ticket string `json:"ticket"`
	}
	decodeInto(t, envT1.Data, &tk1)
	decodeInto(t, envT2.Data, &tk2)

	do(t, r, http.MethodPost, "/internal/im/centrifugo/connect", map[string]any{
		"client": "edge-c1", "data": map[string]any{"ticket": tk1.Ticket},
	}, proxyHeaders)
	do(t, r, http.MethodPost, "/internal/im/centrifugo/connect", map[string]any{
		"client": "edge-c2", "data": map[string]any{"ticket": tk2.Ticket},
	}, proxyHeaders)

	// Disconnect RPC tab + tab 1 -> agent 10 MUST remain online while tab 2 is still open
	do(t, r, http.MethodPost, "/internal/im/centrifugo/disconnect", map[string]any{
		"client": "a-client-1", "user": edge.SubjectForClient(aInfo), "info": aInfo,
	}, proxyHeaders)
	do(t, r, http.MethodPost, "/internal/im/centrifugo/disconnect", map[string]any{
		"client": "edge-c1", "user": edge.SubjectForClient(aInfo), "info": aInfo,
	}, proxyHeaders)
	if p, _ := srv.Store.GetPresence(10); p == nil || p.Status != "online" {
		t.Fatalf("agent 10 should stay online while edge-c2 is still open, got %+v", p)
	}

	// Disconnect last tab (edge-c2) -> agent 10 MUST transition offline & publish presence.updated to im:tenant:1
	mu.Lock()
	*pushesPtr = nil
	mu.Unlock()
	do(t, r, http.MethodPost, "/internal/im/centrifugo/disconnect", map[string]any{
		"client": "edge-c2", "user": edge.SubjectForClient(aInfo), "info": aInfo,
	}, proxyHeaders)
	if p, _ := srv.Store.GetPresence(10); p == nil || p.Status != "offline" {
		t.Fatalf("agent 10 should transition offline after last edge tab closes, got %+v", p)
	}
	mu.Lock()
	sawOfflinePush := false
	for _, p := range *pushesPtr {
		if p.Channel == edge.TenantChannel(1) && p.Env.Type == realtime.TypePresenceUpdated {
			sawOfflinePush = true
		}
	}
	mu.Unlock()
	if !sawOfflinePush {
		t.Fatal("expected presence.updated push on im:tenant:1 after last edge disconnect")
	}
}
