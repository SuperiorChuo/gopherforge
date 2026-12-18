package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/go-admin-kit/services/im/internal/enterprise"
	"github.com/go-admin-kit/services/im/internal/realtime"
)

func TestM5OfflinePushOmnichannelAndWebRTCCallEscalation(t *testing.T) {
	srv, ts, _ := setupM5Server(t)

	// 1. Mock Push Gateway & Omnichannel outbound webhook receivers
	var pushMu sync.Mutex
	var pushReceived []map[string]any
	pushServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		pushMu.Lock()
		pushReceived = append(pushReceived, body)
		pushMu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(pushServer.Close)
	srv.Push = enterprise.NewPushDispatcher(enterprise.PushConfig{
		WebhookURL:   pushServer.URL,
		WebhookToken: "push-token-123",
	})

	var omniMu sync.Mutex
	var omniOutbound []map[string]any
	var omniSigValid bool
	omniServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		sig := r.Header.Get("X-IM-Signature")
		tsHdr := r.Header.Get("X-IM-Timestamp")
		ok := enterprise.VerifyOmnichannelSignature("cb-secret", tsHdr, sig, raw)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		omniMu.Lock()
		omniSigValid = ok
		omniOutbound = append(omniOutbound, body)
		omniMu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(omniServer.Close)
	relay, err := enterprise.ParseOmnichannelCallbacks(fmt.Sprintf(`{"wecom":{"url":%q,"secret":"cb-secret"}}`, omniServer.URL))
	if err != nil {
		t.Fatalf("ParseOmnichannelCallbacks: %v", err)
	}
	srv.Omnichannel = relay

	// 2. Register push device for offline agent 501 and visitor
	agent501Tok := mintM5AgentToken(t, srv.Secret, 501, 1, "offline-agent")
	const testDevRef = "example-apns-501"
	code, devResp := m5HTTPJSON(t, "POST", ts.URL+"/api/v1/im/push/devices", agent501Tok, map[string]any{
		"platform":     "apns",
		"device_token": testDevRef,
		"bundle_id":    "com.gopherforge.im",
	})
	if code != 200 {
		t.Fatalf("register agent push device: status=%d body=%v", code, devResp)
	}

	// 3. Omnichannel WeCom inbound webhook (bad signature rejected; valid signature creates conv + msg)
	site, err := srv.Store.GetSiteByAppKey("demo")
	if err != nil {
		t.Fatalf("GetSiteByAppKey(demo): %v", err)
	}
	wecomPayload := []byte(`{"FromUserName":"wx_user_001","SenderName":"企微客户","MsgId":"wxm-100","MsgType":"text","Content":"你好，企业微信咨询"}`)

	badReq, _ := http.NewRequest("POST", ts.URL+"/api/v1/im/channels/wecom/webhook?app_key=demo", bytes.NewReader(wecomPayload))
	badReq.Header.Set("X-IM-Signature", "sha256=deadbeef")
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil || badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad omnichannel signature, got err=%v resp=%v", err, badResp)
	}
	_ = badResp.Body.Close()

	tsStr := fmt.Sprintf("%d", time.Now().Unix())
	validSig := "sha256=" + enterprise.SignOmnichannelBody(site.AppSecret, tsStr, wecomPayload)
	goodReq, _ := http.NewRequest("POST", ts.URL+"/api/v1/im/channels/wecom/webhook?app_key=demo", bytes.NewReader(wecomPayload))
	goodReq.Header.Set("Content-Type", "application/json")
	goodReq.Header.Set("X-IM-Timestamp", tsStr)
	goodReq.Header.Set("X-IM-Signature", validSig)
	goodResp, err := http.DefaultClient.Do(goodReq)
	if err != nil {
		t.Fatalf("wecom webhook: %v", err)
	}
	var goodBody map[string]any
	_ = json.NewDecoder(goodResp.Body).Decode(&goodBody)
	_ = goodResp.Body.Close()
	if goodResp.StatusCode != 200 {
		t.Fatalf("expected 200 for valid wecom webhook, got %d %v", goodResp.StatusCode, goodBody)
	}
	omniConvPID := goodBody["data"].(map[string]any)["conversation_public_id"].(string)

	// Agent replies to WeCom conversation -> automatically triggers outbound WeCom relay + offline push on @mention
	code, _ = m5HTTPJSON(t, "POST", fmt.Sprintf("%s/api/v1/im/conversations/%s/messages", ts.URL, omniConvPID), agent501Tok, map[string]any{
		"msg_type":          "text",
		"mention_agent_ids": []uint64{501}, // self-mention ignored; verify agent 502 mentioning 501 triggers push below
		"content":           map[string]any{"text": "您好，企业微信客服已接入"},
	})
	if code != 200 {
		t.Fatalf("agent reply to wecom conv failed: %d", code)
	}
	agent502Tok := mintM5AgentToken(t, srv.Secret, 502, 1, "peer-agent")
	code, _ = m5HTTPJSON(t, "POST", fmt.Sprintf("%s/api/v1/im/conversations/%s/messages", ts.URL, omniConvPID), agent502Tok, map[string]any{
		"msg_type":          "text",
		"visibility":        "internal",
		"mention_agent_ids": []uint64{501},
		"content":           map[string]any{"text": "@offline-agent 请跟进 VIP"},
	})
	if code != 200 {
		t.Fatalf("agent502 mention failed: %d", code)
	}

	// Wait briefly for async outbound omnichannel relay & offline push delivery
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		omniMu.Lock()
		oLen := len(omniOutbound)
		omniMu.Unlock()
		pushMu.Lock()
		pLen := len(pushReceived)
		pushMu.Unlock()
		if oLen > 0 && pLen > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	omniMu.Lock()
	if len(omniOutbound) == 0 || !omniSigValid || omniOutbound[0]["external_user_id"] != "wx_user_001" {
		t.Fatalf("expected signed outbound wecom relay for wx_user_001, got valid=%v items=%+v", omniSigValid, omniOutbound)
	}
	omniMu.Unlock()
	pushMu.Lock()
	if len(pushReceived) == 0 || pushReceived[0]["device_token"] != testDevRef {
		t.Fatalf("expected offline push to %s, got %+v", testDevRef, pushReceived)
	}
	pushMu.Unlock()

	// Unregister push device
	code, _ = m5HTTPJSON(t, "DELETE", ts.URL+"/api/v1/im/push/devices/"+testDevRef, agent501Tok, nil)
	if code != 200 {
		t.Fatalf("unregister push device failed: %d", code)
	}

	// 4. WebRTC Audio/Video Call Escalation (REST invite + WS v2 accept/signal/hangup)
	_, ses := m5HTTPJSON(t, "POST", ts.URL+"/api/v1/im/visitor/session", "", map[string]any{
		"app_key": "demo", "guest_key": "m5-call-guest",
	})
	guestTok := ses["data"].(map[string]any)["guest_token"].(string)
	_, cResp := m5HTTPJSON(t, "POST", ts.URL+"/api/v1/im/conversations", guestTok, map[string]any{"channel": "h5"})
	callConvPID := cResp["data"].(map[string]any)["public_id"].(string)

	visitorWS := m5DialWSV2(t, ts.URL, "token="+guestTok)
	agentWS := m5DialWSV2(t, ts.URL, "token="+agent502Tok)
	for _, ws := range []*struct{ conn interface{ WriteJSON(any) error } }{{visitorWS}, {agentWS}} {
		_ = ws.conn.WriteJSON(map[string]any{"v": 2, "type": realtime.TypeConversationSubscribe, "conv": callConvPID})
	}
	readUntilV2(t, visitorWS, realtime.TypeSubscribed)
	readUntilV2(t, agentWS, realtime.TypeSubscribed)

	// Agent initiates video call escalation via REST
	code, inviteResp := m5HTTPJSON(t, "POST", fmt.Sprintf("%s/api/v1/im/conversations/%s/call/invite", ts.URL, callConvPID), agent502Tok, map[string]any{
		"media": "video",
	})
	if code != 200 {
		t.Fatalf("call invite failed: %d %v", code, inviteResp)
	}
	callID := inviteResp["data"].(map[string]any)["call_id"].(string)
	if callID == "" {
		t.Fatalf("expected non-empty call_id")
	}

	// Visitor receives call.invite frame over WS v2
	invFrame := readUntilV2(t, visitorWS, realtime.TypeCallInvite)
	var invData map[string]any
	_ = json.Unmarshal(invFrame.Data, &invData)
	if invData["call_id"] != callID || invData["media"] != "video" {
		t.Fatalf("unexpected call.invite frame: %+v", invData)
	}

	// Visitor accepts & sends SDP answer via WS v2
	_ = visitorWS.WriteJSON(map[string]any{
		"v": 2, "type": realtime.TypeCallAccept, "conv": callConvPID,
		"data": map[string]any{"call_id": callID},
	})
	readUntilV2(t, agentWS, realtime.TypeCallAccept)

	_ = visitorWS.WriteJSON(map[string]any{
		"v": 2, "type": realtime.TypeCallSignal, "conv": callConvPID,
		"data": map[string]any{"call_id": callID, "signal_type": "answer", "sdp": "v=0\r\nm=video 9"},
	})
	sigFrame := readUntilV2(t, agentWS, realtime.TypeCallSignal)
	var sigData map[string]any
	_ = json.Unmarshal(sigFrame.Data, &sigData)
	if sigData["signal_type"] != "answer" || sigData["sdp"] != "v=0\r\nm=video 9" {
		t.Fatalf("unexpected call.signal frame: %+v", sigData)
	}

	// Agent hangs up
	_ = agentWS.WriteJSON(map[string]any{
		"v": 2, "type": realtime.TypeCallHangup, "conv": callConvPID,
		"data": map[string]any{"call_id": callID, "reason": "completed"},
	})
	readUntilV2(t, visitorWS, realtime.TypeCallHangup)
}
