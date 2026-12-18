package edge

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/go-admin-kit/services/im/internal/hub"
	"github.com/go-admin-kit/services/im/internal/realtime"
)

func TestChannelMappingAndSubjectParsing(t *testing.T) {
	if got := ConvChannel("abc"); got != "im:conv:abc" {
		t.Fatalf("ConvChannel = %q", got)
	}
	if got := ConvInternalChannel("abc"); got != "im:conv:abc:internal" {
		t.Fatalf("ConvInternalChannel = %q", got)
	}
	cases := map[string]string{
		hub.TenantScope(2):     "im:tenant:2",
		hub.AgentScope(2, 42):  "im:agent:2:42",
		hub.QueueScope(2, 7):   "im:queue:2:7",
		hub.SupervisorScope(2): "im:sup:2",
	}
	for sc, want := range cases {
		got, ok := ScopeToChannel(sc)
		if !ok || got != want {
			t.Fatalf("ScopeToChannel(%q) = (%q, %v), want (%q, true)", sc, got, ok, want)
		}
	}

	chs := AgentServerChannels(3, 10, []uint64{5, 6, 5}, true)
	want := []string{"im:tenant:3", "im:agent:3:10", "im:queue:3:0", "im:queue:3:5", "im:queue:3:6", "im:sup:3"}
	if len(chs) != len(want) {
		t.Fatalf("AgentServerChannels = %v, want %v", chs, want)
	}
	for i := range want {
		if chs[i] != want[i] {
			t.Fatalf("channel[%d] = %q, want %q", i, chs[i], want[i])
		}
	}

	sub := SubjectForClient(ClientInfo{Role: realtime.RoleVisitor, SiteID: 4, UserID: 99})
	role, scopeID, uid, ok := ParseSubject(sub)
	if !ok || role != realtime.RoleVisitor || scopeID != 4 || uid != 99 {
		t.Fatalf("ParseSubject(%q) = (%q, %d, %d, %v)", sub, role, scopeID, uid, ok)
	}
}

func TestMintAndParseConnectionToken(t *testing.T) {
	secret := "centrifugo-test-secret-at-least-32-chars"
	info := ClientInfo{
		Role:       realtime.RoleAgent,
		TenantID:   2,
		UserID:     42,
		Username:   "alice",
		Supervisor: true,
	}
	channels := AgentServerChannels(2, 42, []uint64{8}, true)
	tok, err := MintConnectionToken(secret, info, channels, 10*time.Minute)
	if err != nil {
		t.Fatalf("MintConnectionToken error = %v", err)
	}
	claims, err := ParseConnectionToken(secret, tok)
	if err != nil {
		t.Fatalf("ParseConnectionToken error = %v", err)
	}
	if claims.Subject != "agent:2:42" || !claims.Info.Supervisor || len(claims.Channels) != len(channels) {
		t.Fatalf("unexpected claims: %+v", claims)
	}
}

func TestCentrifugoAndHybridPublish(t *testing.T) {
	type capturedReq struct {
		Path     string
		APIKey   string
		Channel  string
		Channels []string
		Data     realtime.Envelope
	}
	var (
		mu   sync.Mutex
		reqs []capturedReq
	)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		reqs = append(reqs, capturedReq{
			Path:     r.URL.Path,
			APIKey:   r.Header.Get("X-API-Key"),
			Channel:  body.Channel,
			Channels: body.Channels,
			Data:     body.Data,
		})
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer ts.Close()

	cent := NewCentrifugoPublisher(CentrifugoConfig{
		APIURL:      ts.URL,
		PublicURL:   "/im/edge/connection/websocket",
		APIKey:      "test-api-key",
		TokenSecret: "centrifugo-test-secret-at-least-32-chars",
	})
	h := hub.New()
	ah := hub.NewAgentHub()
	hybrid := &HybridPublisher{
		Embedded:   &EmbeddedPublisher{Hub: h, AgentHub: ah},
		Centrifugo: cent,
	}

	subCh := h.Subscribe("conv-1")
	defer h.Unsubscribe("conv-1", subCh)

	// 1. Single-channel conv publish -> /api/publish + embedded Hub
	hybrid.PublishConv("conv-1", map[string]any{
		"type":    realtime.TypeMessageNew,
		"payload": map[string]any{"conversation_public_id": "conv-1", "message": map[string]any{"seq": 5}},
	})
	select {
	case <-subCh:
	case <-time.After(time.Second):
		t.Fatal("embedded hub did not receive hybrid PublishConv")
	}

	// 2. Multi-scope agent publish -> /api/broadcast
	hybrid.PublishAgentScopes([]string{hub.AgentScope(1, 10), hub.SupervisorScope(1)}, map[string]any{
		"type":    realtime.TypeConversationPatch,
		"payload": map[string]any{"public_id": "conv-1", "status": "assigned", "last_seq": 5},
	})

	// 3. Internal channel publish -> im:conv:conv-1:internal
	hybrid.PublishConvInternal("conv-1", map[string]any{
		"type":    realtime.TypeMessageNew,
		"payload": map[string]any{"conversation_public_id": "conv-1", "message": map[string]any{"seq": 6, "visibility": "internal"}},
	})

	mu.Lock()
	defer mu.Unlock()
	if len(reqs) != 3 {
		t.Fatalf("expected 3 centrifugo HTTP calls, got %d", len(reqs))
	}
	if reqs[0].Path != "/api/publish" || reqs[0].APIKey != "test-api-key" || reqs[0].Channel != "im:conv:conv-1" || reqs[0].Data.V != 2 || reqs[0].Data.Seq != 5 {
		t.Fatalf("unexpected publish req[0]: %+v", reqs[0])
	}
	if reqs[1].Path != "/api/broadcast" || len(reqs[1].Channels) != 2 || reqs[1].Data.Type != realtime.TypeConversationPatch {
		t.Fatalf("unexpected broadcast req[1]: %+v", reqs[1])
	}
	if reqs[2].Path != "/api/publish" || reqs[2].Channel != "im:conv:conv-1:internal" {
		t.Fatalf("unexpected internal publish req[2]: %+v", reqs[2])
	}
}
