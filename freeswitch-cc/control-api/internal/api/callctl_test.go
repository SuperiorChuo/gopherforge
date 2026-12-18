package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/bridge"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/config"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/webhook"
	"github.com/gin-gonic/gin"
)

func TestParseParked(t *testing.T) {
	// 典型 valet_info 返回：extension 节点带 id + 主叫属性
	raw := `<valet_lot name="cclot">
  <extension id="6101" uuid="abc-1" caller_id_number="18800001111" caller_id_name="Alice"/>
  <extension id="6102" cid_num="18800002222"/>
  <extension ext="6103"/>
</valet_lot>`
	got := parseParked(raw)
	if len(got) != 3 {
		t.Fatalf("want 3 slots, got %d (%+v)", len(got), got)
	}
	if got[0].Slot != "6101" || got[0].Caller != "18800001111" {
		t.Errorf("slot0 = %+v", got[0])
	}
	if got[1].Slot != "6102" || got[1].Caller != "18800002222" {
		t.Errorf("slot1 = %+v", got[1])
	}
	if got[2].Slot != "6103" || got[2].Caller != "" {
		t.Errorf("slot2 = %+v", got[2])
	}
}

func TestParseParkedEmptyAndError(t *testing.T) {
	for _, raw := range []string{"", "  ", "-ERR no such lot", "not xml at all"} {
		if got := parseParked(raw); len(got) != 0 {
			t.Errorf("raw %q: want empty, got %+v", raw, got)
		}
	}
}

func TestTransferValidatesInput(t *testing.T) {
	r := newControlServer(nil) // 校验不通过不应触达 ESL
	bad := []string{
		`{"call_id":"x; hupall","to":"1001"}`,                     // 非法 uuid
		`{"call_id":"fee34799-dc2c-4b04","to":"1001 XML public"}`, // 注入 to
		`{"call_id":"fee34799-dc2c-4b04"}`,                        // 缺 to
	}
	for _, body := range bad {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/calls/transfer", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("body %q: code = %d, want 400", body, w.Code)
		}
	}
}

func TestTransferHappyPath(t *testing.T) {
	eslc := fakeESL(t, func(cmd string) string {
		want := "api uuid_transfer fee34799-dc2c-4b04-94aa-4aeec9891d3c 1001 XML default"
		if cmd != want {
			t.Errorf("cmd = %q", cmd)
		}
		return "+OK"
	})
	r := newControlServer(eslc)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/calls/transfer",
		strings.NewReader(`{"call_id":"fee34799-dc2c-4b04-94aa-4aeec9891d3c","to":"1001"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
}

func TestTransferBoth(t *testing.T) {
	eslc := fakeESL(t, func(cmd string) string {
		want := "api uuid_transfer fee34799-dc2c-4b04-94aa-4aeec9891d3c -both 5000 XML default"
		if cmd != want {
			t.Errorf("cmd = %q", cmd)
		}
		return "+OK"
	})
	r := newControlServer(eslc)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/calls/transfer",
		strings.NewReader(`{"call_id":"fee34799-dc2c-4b04-94aa-4aeec9891d3c","to":"5000","both":true}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
}

func TestHoldActions(t *testing.T) {
	cases := map[string]string{
		"on":     "api uuid_hold fee34799-dc2c-4b04-94aa-4aeec9891d3c",
		"off":    "api uuid_hold off fee34799-dc2c-4b04-94aa-4aeec9891d3c",
		"toggle": "api uuid_hold toggle fee34799-dc2c-4b04-94aa-4aeec9891d3c",
	}
	for action, wantCmd := range cases {
		eslc := fakeESL(t, func(cmd string) string {
			if cmd != wantCmd {
				t.Errorf("action %s: cmd = %q, want %q", action, cmd, wantCmd)
			}
			return "+OK"
		})
		r := newControlServer(eslc)
		w := httptest.NewRecorder()
		body := `{"call_id":"fee34799-dc2c-4b04-94aa-4aeec9891d3c","action":"` + action + `"}`
		req := httptest.NewRequest(http.MethodPost, "/v1/calls/hold", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("action %s: code=%d body=%s", action, w.Code, w.Body.String())
		}
	}

	// 非法 action 直接 400
	r := newControlServer(nil)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/calls/hold",
		strings.NewReader(`{"call_id":"fee34799-dc2c-4b04-94aa-4aeec9891d3c","action":"nope"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid action: code=%d", w.Code)
	}
}

func TestParkValidatesSlot(t *testing.T) {
	r := newControlServer(nil)
	for _, body := range []string{
		`{"call_id":"fee34799-dc2c-4b04-94aa-4aeec9891d3c","slot":"6000"}`, // 不在 61xx 段
		`{"call_id":"fee34799-dc2c-4b04-94aa-4aeec9891d3c","slot":"6200"}`,
		`{"call_id":"fee34799-dc2c-4b04-94aa-4aeec9891d3c","slot":"abc"}`,
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/calls/park", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("body %q: code = %d, want 400", body, w.Code)
		}
	}
}

func TestParkHappyPath(t *testing.T) {
	eslc := fakeESL(t, func(cmd string) string {
		want := "api uuid_transfer fee34799-dc2c-4b04-94aa-4aeec9891d3c 6101 XML default"
		if cmd != want {
			t.Errorf("cmd = %q", cmd)
		}
		return "+OK"
	})
	r := newControlServer(eslc)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/calls/park",
		strings.NewReader(`{"call_id":"fee34799-dc2c-4b04-94aa-4aeec9891d3c","slot":"6101"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
}

func TestDTMFValidatesInput(t *testing.T) {
	r := newControlServer(nil)
	for _, body := range []string{
		`{"call_id":"fee34799-dc2c-4b04-94aa-4aeec9891d3c","digits":"12a"}`, // 含字母
		`{"call_id":"fee34799-dc2c-4b04-94aa-4aeec9891d3c","digits":""}`,    // 空
		`{"call_id":"x; hupall","digits":"123"}`,                            // 非法 uuid
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/calls/dtmf", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("body %q: code = %d, want 400", body, w.Code)
		}
	}
}

func TestDTMFHappyPath(t *testing.T) {
	eslc := fakeESL(t, func(cmd string) string {
		want := "api uuid_send_dtmf fee34799-dc2c-4b04-94aa-4aeec9891d3c 1234#"
		if cmd != want {
			t.Errorf("cmd = %q", cmd)
		}
		return "+OK"
	})
	r := newControlServer(eslc)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/calls/dtmf",
		strings.NewReader(`{"call_id":"fee34799-dc2c-4b04-94aa-4aeec9891d3c","digits":"1234#"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
}

func TestListParkedEmpty(t *testing.T) {
	eslc := fakeESL(t, func(cmd string) string {
		if cmd != "api valet_info cclot" {
			t.Errorf("cmd = %q", cmd)
		}
		return `<valet_lot name="cclot"></valet_lot>`
	})
	r := newControlServer(eslc)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/parked", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"list":[]`) {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
}

func TestRecordingPauseResumeAndManualStereo(t *testing.T) {
	const callID = "fee34799-dc2c-4b04-94aa-4aeec9891d3c"
	var mu sync.Mutex
	var cmds []string
	eslc := fakeESL(t, func(cmd string) string {
		mu.Lock()
		cmds = append(cmds, cmd)
		mu.Unlock()
		return "+OK"
	})

	var hookEvents []map[string]any
	var hookMu sync.Mutex
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Event   string         `json:"event"`
			Payload map[string]any `json:"payload"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		env.Payload["__event"] = env.Event
		hookMu.Lock()
		hookEvents = append(hookEvents, env.Payload)
		hookMu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer hookSrv.Close()

	hook := webhook.New(hookSrv.URL, "")
	br := bridge.New(nil, hook)

	gin.SetMode(gin.TestMode)
	srv := &Server{
		Cfg:    config.Config{APIToken: "tok-rec"},
		ESL:    eslc,
		Hook:   hook,
		Bridge: br,
	}
	r := srv.Router()

	// Auth protection check: missing X-CC-Token -> 401.
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/calls/"+callID+"/recording/pause", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("missing token status = %d, want 401", w.Code)
	}

	// Start manual recording: sets RECORD_STEREO=true and tracks manual-<uuid>.wav in Bridge.
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/calls/record", strings.NewReader(`{"call_id":"`+callID+`","action":"start"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CC-Token", "tok-rec")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("record start status=%d body=%s", w.Code, w.Body.String())
	}

	wantPath := "/var/lib/freeswitch/recordings/manual-" + callID + ".wav"

	// Pause recording (empty body): uses tracked manual recording path from Bridge!
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/v1/calls/"+callID+"/recording/pause", nil)
	req.Header.Set("X-CC-Token", "tok-rec")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("pause status=%d body=%s", w.Code, w.Body.String())
	}
	var pauseResp struct {
		CallID          string `json:"call_id"`
		RecordingPaused bool   `json:"recording_paused"`
		Path            string `json:"path"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &pauseResp); err != nil {
		t.Fatalf("decode pause resp: %v", err)
	}
	if pauseResp.CallID != callID || !pauseResp.RecordingPaused || pauseResp.Path != wantPath {
		t.Fatalf("pause resp = %+v", pauseResp)
	}

	// Resume recording: unmasks the same recording path.
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/v1/calls/"+callID+"/recording/resume", nil)
	req.Header.Set("X-CC-Token", "tok-rec")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("resume status=%d body=%s", w.Code, w.Body.String())
	}
	var resumeResp struct {
		CallID          string `json:"call_id"`
		RecordingPaused bool   `json:"recording_paused"`
		Path            string `json:"path"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resumeResp); err != nil {
		t.Fatalf("decode resume resp: %v", err)
	}
	if resumeResp.CallID != callID || resumeResp.RecordingPaused || resumeResp.Path != wantPath {
		t.Fatalf("resume resp = %+v", resumeResp)
	}

	// Verify ESL commands issued in order.
	mu.Lock()
	gotCmds := append([]string(nil), cmds...)
	mu.Unlock()
	wantCmds := []string{
		"api uuid_setvar " + callID + " RECORD_STEREO true",
		"api uuid_setvar " + callID + " cc_record_path " + wantPath,
		"api uuid_record " + callID + " start " + wantPath,
		"api uuid_record " + callID + " mask " + wantPath,
		"api uuid_record " + callID + " unmask " + wantPath,
	}
	if len(gotCmds) != len(wantCmds) {
		t.Fatalf("cmds = %v, want %v", gotCmds, wantCmds)
	}
	for i := range wantCmds {
		if gotCmds[i] != wantCmds[i] {
			t.Errorf("cmd[%d] = %q, want %q", i, gotCmds[i], wantCmds[i])
		}
	}

	// Verify recording.paused and recording.resumed webhooks were emitted via Bridge.
	hookMu.Lock()
	gotHooks := append([]map[string]any(nil), hookEvents...)
	hookMu.Unlock()
	if len(gotHooks) != 2 {
		t.Fatalf("webhook count = %d, want 2: %+v", len(gotHooks), gotHooks)
	}
	if gotHooks[0]["__event"] != "recording.paused" || gotHooks[0]["recording_paused"] != true || gotHooks[0]["path"] != wantPath {
		t.Errorf("hook[0] = %+v", gotHooks[0])
	}
	if gotHooks[1]["__event"] != "recording.resumed" || gotHooks[1]["recording_paused"] != false || gotHooks[1]["path"] != wantPath {
		t.Errorf("hook[1] = %+v", gotHooks[1])
	}
}

func TestRecordingPauseValidatesUUIDAndPathAndFallback(t *testing.T) {
	const callID = "11111111-2222-3333-4444-555555555555"
	var gotCmd string
	eslc := fakeESL(t, func(cmd string) string {
		gotCmd = cmd
		return "+OK"
	})
	r := newControlServer(eslc)

	// Invalid UUID -> 400
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/calls/bad;uuid/recording/pause", nil))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad uuid code=%d, want 400", w.Code)
	}

	// Path traversal in explicit path -> 400
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/calls/"+callID+"/recording/pause", strings.NewReader(`{"path":"/etc/passwd"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad path code=%d, want 400", w.Code)
	}

	// Dialplan convention fallback when Bridge has no tracked path
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/calls/"+callID+"/recording/pause", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("fallback pause code=%d body=%s", w.Code, w.Body.String())
	}
	wantCmd := "api uuid_record " + callID + " mask /var/lib/freeswitch/recordings/" + callID + ".wav"
	if gotCmd != wantCmd {
		t.Errorf("cmd = %q, want %q", gotCmd, wantCmd)
	}
}
