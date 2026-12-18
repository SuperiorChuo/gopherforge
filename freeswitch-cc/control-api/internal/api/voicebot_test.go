package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/config"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/esl"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/metrics"
	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

func makeValidWAV(payloadSize int) []byte {
	if payloadSize < 12 {
		payloadSize = 12
	}
	buf := make([]byte, payloadSize)
	copy(buf[0:4], "RIFF")
	copy(buf[8:12], "WAVE")
	return buf
}

func makeValidMP3ID3(payloadSize int) []byte {
	if payloadSize < 16 {
		payloadSize = 16
	}
	buf := make([]byte, payloadSize)
	copy(buf[0:3], "ID3")
	buf[3] = 0x03
	return buf
}

func makeValidMP3Sync(payloadSize int) []byte {
	if payloadSize < 16 {
		payloadSize = 16
	}
	buf := make([]byte, payloadSize)
	buf[0] = 0xFF
	buf[1] = 0xFB
	buf[2] = 0x90
	return buf
}

func newVoicebotTestServer(t *testing.T, eslClient *esl.Client, cfg config.Config) (*Server, *gin.Engine, *metrics.Metrics) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	m := metrics.New()
	srv := &Server{
		Cfg:     cfg,
		ESL:     eslClient,
		Metrics: m,
	}
	t.Cleanup(srv.waitBotCleanup)
	return srv, srv.Router(), m
}

func TestVoicebotEndpointsRequireTokenAuth(t *testing.T) {
	_, r, _ := newVoicebotTestServer(t, nil, config.Config{APIToken: "bot-secret"})
	callID := "550e8400-e29b-41d4-a716-446655440100"
	for _, tc := range []struct {
		path string
		body string
	}{
		{"/v1/calls/" + callID + "/bot/speak", `{"audio_path":"/etc/freeswitch/prompts/hello.wav"}`},
		{"/v1/calls/" + callID + "/bot/interrupt", `{}`},
		{"/v1/calls/" + callID + "/bot/handoff", `{"queue_id":1}`},
	} {
		w := doJSONReq(r, http.MethodPost, tc.path, tc.body, "")
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s without token: code=%d want 401", tc.path, w.Code)
		}
		wBad := doJSONReq(r, http.MethodPost, tc.path, tc.body, "wrong-tok")
		if wBad.Code != http.StatusUnauthorized {
			t.Errorf("%s wrong token: code=%d want 401", tc.path, wBad.Code)
		}
	}
}

func TestBotSpeakBase64WAVAndMP3OrderingAndFSDirMapping(t *testing.T) {
	callID := "550e8400-e29b-41d4-a716-446655440101"
	ttsDir := t.TempDir()

	eslSrv := newFakeMultiESL(t, func(cmd string) string {
		if strings.HasPrefix(cmd, "bgapi ") {
			return "+OK Job-UUID: job-bot-speak-1"
		}
		return "+OK"
	})
	_, r, m := newVoicebotTestServer(t, eslSrv.client, config.Config{
		APIToken:  "tok",
		BotTTSDir: ttsDir,
	})

	// 1. Default format=wav, barge_in=true, leg=aleg.
	wavBytes := makeValidWAV(64)
	body := fmt.Sprintf(`{"audio_base64":%q}`, base64.StdEncoding.EncodeToString(wavBytes))
	w := doJSONReq(r, http.MethodPost, "/v1/calls/"+callID+"/bot/speak", body, "tok")
	if w.Code != http.StatusOK {
		t.Fatalf("wav speak code=%d body=%s", w.Code, w.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode resp: %v", err)
	}
	resolvedPath, _ := resp["path"].(string)
	if resp["ok"] != true || resp["uuid"] != callID || resp["barge_in"] != true || resp["job_uuid"] != "job-bot-speak-1" {
		t.Fatalf("unexpected resp: %+v", resp)
	}
	if !strings.HasPrefix(resolvedPath, ttsDir) || !strings.HasSuffix(resolvedPath, ".wav") || !strings.Contains(filepath.Base(resolvedPath), "bot-"+callID+"-") {
		t.Fatalf("unexpected wav path: %q", resolvedPath)
	}
	written, err := os.ReadFile(resolvedPath)
	if err != nil {
		t.Fatalf("read written wav: %v", err)
	}
	if !bytes.Equal(written, wavBytes) {
		t.Fatalf("written wav bytes mismatch: len=%d want %d", len(written), len(wavBytes))
	}

	// Verify exact barge-in ordering: uuid_break BEFORE bgapi uuid_broadcast.
	cmds := eslSrv.recorded()
	wantCmds := []string{
		"api uuid_break " + callID + " all",
		"bgapi uuid_broadcast " + callID + " " + resolvedPath + " aleg",
	}
	if len(cmds) != len(wantCmds) {
		t.Fatalf("cmds = %v, want %v", cmds, wantCmds)
	}
	for i := range wantCmds {
		if cmds[i] != wantCmds[i] {
			t.Errorf("cmd[%d] = %q, want %q", i, cmds[i], wantCmds[i])
		}
	}

	// 2. MP3 with ID3 header, barge_in=false, leg=both.
	mp3ID3 := makeValidMP3ID3(48)
	body2 := fmt.Sprintf(`{"audio_base64":%q,"format":"mp3","barge_in":false,"leg":"both"}`, base64.StdEncoding.EncodeToString(mp3ID3))
	w2 := doJSONReq(r, http.MethodPost, "/v1/calls/"+callID+"/bot/speak", body2, "tok")
	if w2.Code != http.StatusOK {
		t.Fatalf("mp3 ID3 speak code=%d body=%s", w2.Code, w2.Body.String())
	}
	var resp2 map[string]any
	_ = json.Unmarshal(w2.Body.Bytes(), &resp2)
	mp3Path, _ := resp2["path"].(string)
	if resp2["barge_in"] != false || !strings.HasSuffix(mp3Path, ".mp3") {
		t.Fatalf("unexpected mp3 resp: %+v", resp2)
	}
	cmds = eslSrv.recorded()
	if len(cmds) != 3 || cmds[2] != "bgapi uuid_broadcast "+callID+" "+mp3Path+" both" {
		t.Fatalf("barge_in=false should skip uuid_break: cmds=%v", cmds)
	}

	// 3. MP3 with raw MPEG frame sync (0xFF 0xFB), leg=bleg.
	mp3Sync := makeValidMP3Sync(48)
	body3 := fmt.Sprintf(`{"audio_base64":%q,"format":"mp3","leg":"bleg"}`, base64.StdEncoding.EncodeToString(mp3Sync))
	w3 := doJSONReq(r, http.MethodPost, "/v1/calls/"+callID+"/bot/speak", body3, "tok")
	if w3.Code != http.StatusOK {
		t.Fatalf("mp3 frame sync speak code=%d body=%s", w3.Code, w3.Body.String())
	}
	if got := testutil.ToFloat64(m.BotSpeaksTotal); got != 3 {
		t.Errorf("fscc_bot_speaks_total = %v, want 3", got)
	}

	// 4. BotTTSFSDir mapping: writes locally to BotTTSDir, passes FS container path to ESL.
	fsDir := "/etc/freeswitch/prompts/bot-tts"
	eslMap := newFakeMultiESL(t, func(cmd string) string {
		if strings.HasPrefix(cmd, "bgapi ") {
			return "+OK Job-UUID: job-fs-map"
		}
		return "+OK"
	})
	_, rMap, _ := newVoicebotTestServer(t, eslMap.client, config.Config{
		BotTTSDir:   ttsDir,
		BotTTSFSDir: fsDir,
	})
	wMap := doJSONReq(rMap, http.MethodPost, "/v1/calls/"+callID+"/bot/speak", body, "")
	if wMap.Code != http.StatusOK {
		t.Fatalf("fs-dir mapped speak code=%d body=%s", wMap.Code, wMap.Body.String())
	}
	var respMap map[string]any
	_ = json.Unmarshal(wMap.Body.Bytes(), &respMap)
	mappedPath, _ := respMap["path"].(string)
	if !strings.HasPrefix(mappedPath, fsDir+"/bot-"+callID+"-") {
		t.Fatalf("mapped path = %q, want prefix %q", mappedPath, fsDir+"/bot-"+callID+"-")
	}
	localMirror := filepath.Join(ttsDir, filepath.Base(mappedPath))
	if _, err := os.Stat(localMirror); err != nil {
		t.Fatalf("expected local file %s to exist: %v", localMirror, err)
	}
}

func TestBotSpeakValidationMagicBytesSizeCapAndPathTraversal(t *testing.T) {
	callID := "550e8400-e29b-41d4-a716-446655440102"
	ttsDir := t.TempDir()
	_, r, _ := newVoicebotTestServer(t, nil, config.Config{BotTTSDir: ttsDir})

	// Invalid UUID.
	if w := doJSONReq(r, http.MethodPost, "/v1/calls/bad;hupall/bot/speak", `{"audio_path":"prompts/a.wav"}`, ""); w.Code != http.StatusBadRequest {
		t.Errorf("bad uuid: code=%d want 400", w.Code)
	}

	// Oversized (>4 MiB) WAV base64 rejected with 400 before ESL or file write.
	overCapWAV := makeValidWAV(maxBotTTSAudioBytes + 1)
	overCapBody := fmt.Sprintf(`{"audio_base64":%q,"format":"wav"}`, base64.StdEncoding.EncodeToString(overCapWAV))

	badBodies := []struct {
		name string
		body string
	}{
		{"malformed json", `{bad`},
		{"empty audio", `{}`},
		{"both path and base64", fmt.Sprintf(`{"audio_path":"prompts/a.wav","audio_base64":%q}`, base64.StdEncoding.EncodeToString(makeValidWAV(32)))},
		{"invalid leg", `{"audio_path":"prompts/a.wav","leg":"all"}`},
		{"leg injection", `{"audio_path":"prompts/a.wav","leg":"aleg;hupall"}`},
		{"invalid format", fmt.Sprintf(`{"audio_base64":%q,"format":"ogg"}`, base64.StdEncoding.EncodeToString(makeValidWAV(32)))},
		{"format injection", `{"audio_path":"prompts/a.wav","format":"wav;hupall"}`},
		{"invalid base64", `{"audio_base64":"!!!not-base64!!!","format":"wav"}`},
		{"wav bad magic", fmt.Sprintf(`{"audio_base64":%q,"format":"wav"}`, base64.StdEncoding.EncodeToString([]byte("NOT_A_WAV_FILE_DATA")))},
		{"mp3 sent as wav", fmt.Sprintf(`{"audio_base64":%q,"format":"wav"}`, base64.StdEncoding.EncodeToString(makeValidMP3ID3(32)))},
		{"wav sent as mp3", fmt.Sprintf(`{"audio_base64":%q,"format":"mp3"}`, base64.StdEncoding.EncodeToString(makeValidWAV(32)))},
		{"mp3 bad magic", fmt.Sprintf(`{"audio_base64":%q,"format":"mp3"}`, base64.StdEncoding.EncodeToString([]byte{0x00, 0x01, 0x02, 0x03}))},
		{"over 4MiB cap", overCapBody},
		{"path traversal rel", `{"audio_path":"../etc/passwd"}`},
		{"path traversal abs", `{"audio_path":"/etc/freeswitch/prompts/../../etc/passwd"}`},
		{"outside allowed dir", `{"audio_path":"/etc/passwd"}`},
		{"control char newline", `{"audio_path":"prompts/a.wav\n\napi hupall"}`},
		{"whitespace arg injection", `{"audio_path":"prompts/a.wav bleg"}`},
		{"shell semicolon", `{"audio_path":"prompts/a.wav;hupall"}`},
		{"shell subshell", `{"audio_path":"prompts/$(id).wav"}`},
		{"shell pipe", `{"audio_path":"prompts/a.wav|cat"}`},
		{"disallowed extension", `{"audio_path":"/etc/freeswitch/prompts/script.sh"}`},
	}

	for _, tc := range badBodies {
		t.Run(tc.name, func(t *testing.T) {
			w := doJSONReq(r, http.MethodPost, "/v1/calls/"+callID+"/bot/speak", tc.body, "")
			if w.Code != http.StatusBadRequest {
				t.Errorf("case %s: code=%d want 400; body=%s", tc.name, w.Code, w.Body.String())
			}
		})
	}

	// Ensure no stray files were written on validation failures.
	entries, err := os.ReadDir(ttsDir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("expected 0 files in ttsDir after rejected requests, got %d", len(entries))
	}

	// Exact 4 MiB boundary check succeeds!
	eslOK := newFakeMultiESL(t, func(cmd string) string {
		if strings.HasPrefix(cmd, "bgapi ") {
			return "+OK Job-UUID: job-exact-4m"
		}
		return "+OK"
	})
	_, rOK, _ := newVoicebotTestServer(t, eslOK.client, config.Config{BotTTSDir: ttsDir})
	exactWAV := makeValidWAV(maxBotTTSAudioBytes)
	exactBody := fmt.Sprintf(`{"audio_base64":%q,"format":"wav","barge_in":false}`, base64.StdEncoding.EncodeToString(exactWAV))
	wExact := doJSONReq(rOK, http.MethodPost, "/v1/calls/"+callID+"/bot/speak", exactBody, "")
	if wExact.Code != http.StatusOK {
		t.Fatalf("exact 4 MiB WAV failed: code=%d body=%s", wExact.Code, wExact.Body.String())
	}
}

func TestBotSpeakAudioPathBestEffortBreakAndESLError(t *testing.T) {
	callID := "550e8400-e29b-41d4-a716-446655440103"
	ttsDir := t.TempDir()

	// Best-effort uuid_break returns -ERR (nothing playing), speak still succeeds via bgapi uuid_broadcast.
	eslSrv := newFakeMultiESL(t, func(cmd string) string {
		if strings.HasPrefix(cmd, "api uuid_break ") {
			return "-ERR nothing playing"
		}
		if strings.HasPrefix(cmd, "bgapi uuid_broadcast ") {
			return "+OK Job-UUID: job-path-ok"
		}
		return "+OK"
	})
	_, r, m := newVoicebotTestServer(t, eslSrv.client, config.Config{BotTTSDir: ttsDir})

	validPaths := []string{
		"/etc/freeswitch/prompts/welcome.wav",
		"prompts/bot_reply.mp3",
		filepath.Join(ttsDir, "bot-"+callID+"-12345.wav"),
	}
	for _, p := range validPaths {
		w := doJSONReq(r, http.MethodPost, "/v1/calls/"+callID+"/bot/speak", fmt.Sprintf(`{"audio_path":%q}`, p), "")
		if w.Code != http.StatusOK {
			t.Fatalf("audio_path %q: code=%d body=%s", p, w.Code, w.Body.String())
		}
	}
	if got := testutil.ToFloat64(m.BotSpeaksTotal); got != float64(len(validPaths)) {
		t.Errorf("fscc_bot_speaks_total = %v, want %d", got, len(validPaths))
	}

	// Broadcast -ERR -> 502 and metric not incremented.
	eslErr := newFakeMultiESL(t, func(cmd string) string {
		if strings.HasPrefix(cmd, "bgapi ") {
			return "-ERR Cannot locate session"
		}
		return "+OK"
	})
	_, rErr, mErr := newVoicebotTestServer(t, eslErr.client, config.Config{BotTTSDir: ttsDir})
	wErr := doJSONReq(rErr, http.MethodPost, "/v1/calls/"+callID+"/bot/speak", `{"audio_path":"/etc/freeswitch/prompts/welcome.wav"}`, "")
	if wErr.Code != http.StatusBadGateway {
		t.Fatalf("broadcast -ERR: code=%d want 502; body=%s", wErr.Code, wErr.Body.String())
	}
	if got := testutil.ToFloat64(mErr.BotSpeaksTotal); got != 0 {
		t.Errorf("fscc_bot_speaks_total on error = %v, want 0", got)
	}
}

func TestBotSpeakTTLCleanupRemovesOnlyExpiredBotFiles(t *testing.T) {
	callID := "550e8400-e29b-41d4-a716-446655440104"
	ttsDir := t.TempDir()
	now := time.Now()

	expiredWAV := filepath.Join(ttsDir, "bot-"+callID+"-100.wav")
	expiredMP3 := filepath.Join(ttsDir, "bot-"+callID+"-101.mp3")
	freshWAV := filepath.Join(ttsDir, "bot-"+callID+"-200.wav")
	unrelatedOld := filepath.Join(ttsDir, "custom-prompt.wav")

	for _, p := range []string{expiredWAV, expiredMP3, freshWAV, unrelatedOld} {
		if err := os.WriteFile(p, makeValidWAV(32), 0o644); err != nil {
			t.Fatalf("seed %s: %v", p, err)
		}
	}
	oldTime := now.Add(-35 * time.Minute)
	freshTime := now.Add(-5 * time.Minute)
	_ = os.Chtimes(expiredWAV, oldTime, oldTime)
	_ = os.Chtimes(expiredMP3, oldTime, oldTime)
	_ = os.Chtimes(unrelatedOld, oldTime, oldTime)
	_ = os.Chtimes(freshWAV, freshTime, freshTime)

	eslSrv := newFakeMultiESL(t, func(cmd string) string {
		if strings.HasPrefix(cmd, "bgapi ") {
			return "+OK Job-UUID: job-ttl"
		}
		return "+OK"
	})
	srv, r, _ := newVoicebotTestServer(t, eslSrv.client, config.Config{BotTTSDir: ttsDir})
	srv.botNowFn = func() time.Time { return now }

	body := fmt.Sprintf(`{"audio_base64":%q}`, base64.StdEncoding.EncodeToString(makeValidWAV(40)))
	w := doJSONReq(r, http.MethodPost, "/v1/calls/"+callID+"/bot/speak", body, "")
	if w.Code != http.StatusOK {
		t.Fatalf("speak code=%d body=%s", w.Code, w.Body.String())
	}
	srv.waitBotCleanup()

	if _, err := os.Stat(expiredWAV); !os.IsNotExist(err) {
		t.Errorf("expected expiredWAV to be cleaned up, stat err=%v", err)
	}
	if _, err := os.Stat(expiredMP3); !os.IsNotExist(err) {
		t.Errorf("expected expiredMP3 to be cleaned up, stat err=%v", err)
	}
	if _, err := os.Stat(freshWAV); err != nil {
		t.Errorf("expected freshWAV to remain, stat err=%v", err)
	}
	if _, err := os.Stat(unrelatedOld); err != nil {
		t.Errorf("expected unrelatedOld to remain untouched, stat err=%v", err)
	}
}

func TestBotInterruptSyncBreakAllAndSingleAndErrors(t *testing.T) {
	callID := "550e8400-e29b-41d4-a716-446655440105"
	eslSrv := newFakeMultiESL(t, func(cmd string) string { return "+OK" })
	_, r, m := newVoicebotTestServer(t, eslSrv.client, config.Config{APIToken: "tok"})

	// Empty body -> default all=true.
	w1 := doJSONReq(r, http.MethodPost, "/v1/calls/"+callID+"/bot/interrupt", "", "tok")
	if w1.Code != http.StatusOK {
		t.Fatalf("empty body code=%d body=%s", w1.Code, w1.Body.String())
	}
	var resp1 map[string]any
	_ = json.Unmarshal(w1.Body.Bytes(), &resp1)
	if resp1["ok"] != true || resp1["uuid"] != callID || resp1["interrupted"] != true {
		t.Fatalf("unexpected resp1: %+v", resp1)
	}

	// Explicit all=false -> `uuid_break <uuid>`.
	w2 := doJSONReq(r, http.MethodPost, "/v1/calls/"+callID+"/bot/interrupt", `{"all":false}`, "tok")
	if w2.Code != http.StatusOK {
		t.Fatalf("all=false code=%d body=%s", w2.Code, w2.Body.String())
	}

	// Explicit all=true -> `uuid_break <uuid> all`.
	w3 := doJSONReq(r, http.MethodPost, "/v1/calls/"+callID+"/bot/interrupt", `{"all":true}`, "tok")
	if w3.Code != http.StatusOK {
		t.Fatalf("all=true code=%d body=%s", w3.Code, w3.Body.String())
	}

	wantCmds := []string{
		"api uuid_break " + callID + " all",
		"api uuid_break " + callID,
		"api uuid_break " + callID + " all",
	}
	got := eslSrv.recorded()
	if len(got) != len(wantCmds) {
		t.Fatalf("cmds = %v, want %v", got, wantCmds)
	}
	for i := range wantCmds {
		if got[i] != wantCmds[i] {
			t.Errorf("cmd[%d] = %q, want %q", i, got[i], wantCmds[i])
		}
	}
	if c := testutil.ToFloat64(m.BotInterruptsTotal); c != 3 {
		t.Errorf("fscc_bot_interrupts_total = %v, want 3", c)
	}

	// Validation & ESL error.
	if w := doJSONReq(r, http.MethodPost, "/v1/calls/bad;uuid/bot/interrupt", `{}`, "tok"); w.Code != http.StatusBadRequest {
		t.Errorf("bad uuid: code=%d want 400", w.Code)
	}
	if w := doJSONReq(r, http.MethodPost, "/v1/calls/"+callID+"/bot/interrupt", `{bad`, "tok"); w.Code != http.StatusBadRequest {
		t.Errorf("bad json: code=%d want 400", w.Code)
	}

	eslErr := newFakeMultiESL(t, func(cmd string) string { return "-ERR No such channel" })
	_, rErr, mErr := newVoicebotTestServer(t, eslErr.client, config.Config{})
	if w := doJSONReq(rErr, http.MethodPost, "/v1/calls/"+callID+"/bot/interrupt", `{}`, ""); w.Code != http.StatusBadGateway {
		t.Fatalf("esl err: code=%d want 502", w.Code)
	}
	if c := testutil.ToFloat64(mErr.BotInterruptsTotal); c != 0 {
		t.Errorf("fscc_bot_interrupts_total on err = %v, want 0", c)
	}
}

func TestBotHandoffFullFlowSanitizationAndValidation(t *testing.T) {
	callID := "550e8400-e29b-41d4-a716-446655440106"
	eslSrv := newFakeMultiESL(t, func(cmd string) string { return "+OK" })
	_, r, m := newVoicebotTestServer(t, eslSrv.client, config.Config{APIToken: "tok"})

	longReason := "customer asked for human\r\n;hupall " + strings.Repeat("x", 200)
	reqBody, _ := json.Marshal(map[string]any{
		"queue_id":          42,
		"moh_path":          "/etc/freeswitch/moh/jazz.wav",
		"announcement_path": "/etc/freeswitch/prompts/transferring.wav",
		"reason":            longReason,
	})
	w := doJSONReq(r, http.MethodPost, "/v1/calls/"+callID+"/bot/handoff", string(reqBody), "tok")
	if w.Code != http.StatusOK {
		t.Fatalf("handoff code=%d body=%s", w.Code, w.Body.String())
	}
	var resp map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["ok"] != true || resp["uuid"] != callID || resp["queue_id"] != float64(42) || resp["transferred"] != true {
		t.Fatalf("unexpected handoff resp: %+v", resp)
	}

	cmds := eslSrv.recorded()
	if len(cmds) != 7 {
		t.Fatalf("cmds (%d) = %v, want 7 commands", len(cmds), cmds)
	}
	if cmds[0] != "api uuid_break "+callID+" all" {
		t.Errorf("cmd[0] = %q", cmds[0])
	}
	if cmds[1] != "api uuid_setvar "+callID+" cc_acd_queue_id 42" {
		t.Errorf("cmd[1] = %q", cmds[1])
	}
	reasonPrefix := "api uuid_setvar " + callID + " cc_bot_handoff_reason "
	if !strings.HasPrefix(cmds[2], reasonPrefix) {
		t.Fatalf("cmd[2] = %q, want prefix %q", cmds[2], reasonPrefix)
	}
	sanitizedReason := strings.TrimPrefix(cmds[2], reasonPrefix)
	if utf8.RuneCountInString(sanitizedReason) > maxBotHandoffReasonLen {
		t.Errorf("sanitized reason too long: %d > %d", utf8.RuneCountInString(sanitizedReason), maxBotHandoffReasonLen)
	}
	if strings.ContainsAny(sanitizedReason, " \r\n\t;{}[]$") {
		t.Errorf("sanitized reason still contains forbidden chars: %q", sanitizedReason)
	}
	if cmds[3] != "api uuid_setvar "+callID+" hold_music /etc/freeswitch/moh/jazz.wav" {
		t.Errorf("cmd[3] = %q", cmds[3])
	}
	if cmds[4] != "api uuid_setvar "+callID+" cc_acd_moh /etc/freeswitch/moh/jazz.wav" {
		t.Errorf("cmd[4] = %q", cmds[4])
	}
	if cmds[5] != "api uuid_broadcast "+callID+" /etc/freeswitch/prompts/transferring.wav aleg" {
		t.Errorf("cmd[5] = %q", cmds[5])
	}
	if cmds[6] != "api uuid_transfer "+callID+" acd_park XML default" {
		t.Errorf("cmd[6] = %q", cmds[6])
	}

	// Minimal handoff (empty body -> break + transfer only).
	eslMin := newFakeMultiESL(t, func(cmd string) string { return "+OK" })
	_, rMin, mMin := newVoicebotTestServer(t, eslMin.client, config.Config{})
	wMin := doJSONReq(rMin, http.MethodPost, "/v1/calls/"+callID+"/bot/handoff", "", "")
	if wMin.Code != http.StatusOK {
		t.Fatalf("minimal handoff code=%d body=%s", wMin.Code, wMin.Body.String())
	}
	minCmds := eslMin.recorded()
	if len(minCmds) != 2 || minCmds[0] != "api uuid_break "+callID+" all" || minCmds[1] != "api uuid_transfer "+callID+" acd_park XML default" {
		t.Fatalf("minimal handoff cmds = %v", minCmds)
	}

	if c := testutil.ToFloat64(m.BotHandoffsTotal); c != 1 {
		t.Errorf("fscc_bot_handoffs_total = %v, want 1", c)
	}
	if c := testutil.ToFloat64(mMin.BotHandoffsTotal); c != 1 {
		t.Errorf("min fscc_bot_handoffs_total = %v, want 1", c)
	}

	// Reject bad paths & invalid UUIDs without touching ESL.
	_, rNil, _ := newVoicebotTestServer(t, nil, config.Config{})
	for _, body := range []string{
		`{bad-json`,
		`{"moh_path":"../etc/passwd"}`,
		`{"moh_path":"/etc/passwd"}`,
		`{"moh_path":"local_stream://moh;hupall"}`,
		`{"announcement_path":"/etc/freeswitch/prompts/../../etc/shadow"}`,
		`{"announcement_path":"prompts/a.wav;hupall"}`,
	} {
		wBad := doJSONReq(rNil, http.MethodPost, "/v1/calls/"+callID+"/bot/handoff", body, "")
		if wBad.Code != http.StatusBadRequest {
			t.Errorf("bad handoff body %s: code=%d want 400", body, wBad.Code)
		}
	}
	if wBad := doJSONReq(rNil, http.MethodPost, "/v1/calls/bad;uuid/bot/handoff", `{}`, ""); wBad.Code != http.StatusBadRequest {
		t.Errorf("bad uuid handoff: code=%d want 400", wBad.Code)
	}

	// ESL transfer error -> 502 and counter stays 0.
	eslErr := newFakeMultiESL(t, func(cmd string) string {
		if strings.Contains(cmd, "uuid_transfer") {
			return "-ERR No such channel"
		}
		return "+OK"
	})
	_, rErr, mErr := newVoicebotTestServer(t, eslErr.client, config.Config{})
	if wErr := doJSONReq(rErr, http.MethodPost, "/v1/calls/"+callID+"/bot/handoff", `{"queue_id":5}`, ""); wErr.Code != http.StatusBadGateway {
		t.Fatalf("esl transfer err: code=%d want 502", wErr.Code)
	}
	if c := testutil.ToFloat64(mErr.BotHandoffsTotal); c != 0 {
		t.Errorf("fscc_bot_handoffs_total on err = %v, want 0", c)
	}
}

func TestVoicebotMetricsExpositionAndConcurrency(t *testing.T) {
	ttsDir := t.TempDir()
	eslSrv := newFakeMultiESL(t, func(cmd string) string {
		if strings.HasPrefix(cmd, "bgapi ") {
			return "+OK Job-UUID: race-bot-job"
		}
		return "+OK"
	})
	srv, r, m := newVoicebotTestServer(t, eslSrv.client, config.Config{
		APIToken:  "race-tok",
		BotTTSDir: ttsDir,
	})

	const workers = 8
	wavB64 := base64.StdEncoding.EncodeToString(makeValidWAV(48))
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		paths = make(map[string]bool)
	)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		idx := i
		go func() {
			defer wg.Done()
			callID := fmt.Sprintf("660e8400-e29b-41d4-a716-44665544%04d", idx)
			wSpeak := doJSONReq(r, http.MethodPost, "/v1/calls/"+callID+"/bot/speak",
				fmt.Sprintf(`{"audio_base64":%q}`, wavB64), "race-tok")
			if wSpeak.Code != http.StatusOK {
				t.Errorf("speak[%d] code=%d body=%s", idx, wSpeak.Code, wSpeak.Body.String())
				return
			}
			var sr map[string]any
			_ = json.Unmarshal(wSpeak.Body.Bytes(), &sr)
			if p, ok := sr["path"].(string); ok {
				mu.Lock()
				paths[p] = true
				mu.Unlock()
			}
			if wInt := doJSONReq(r, http.MethodPost, "/v1/calls/"+callID+"/bot/interrupt", `{}`, "race-tok"); wInt.Code != http.StatusOK {
				t.Errorf("interrupt[%d] code=%d", idx, wInt.Code)
			}
			if wHo := doJSONReq(r, http.MethodPost, "/v1/calls/"+callID+"/bot/handoff",
				fmt.Sprintf(`{"queue_id":%d,"reason":"agent needed"}`, idx+1), "race-tok"); wHo.Code != http.StatusOK {
				t.Errorf("handoff[%d] code=%d", idx, wHo.Code)
			}
		}()
	}
	wg.Wait()
	srv.waitBotCleanup()

	if len(paths) != workers {
		t.Errorf("unique TTS filenames = %d, want %d", len(paths), workers)
	}
	if got := testutil.ToFloat64(m.BotSpeaksTotal); got != workers {
		t.Errorf("fscc_bot_speaks_total = %v, want %d", got, workers)
	}
	if got := testutil.ToFloat64(m.BotInterruptsTotal); got != workers {
		t.Errorf("fscc_bot_interrupts_total = %v, want %d", got, workers)
	}
	if got := testutil.ToFloat64(m.BotHandoffsTotal); got != workers {
		t.Errorf("fscc_bot_handoffs_total = %v, want %d", got, workers)
	}

	// Scrape /metrics and assert all 3 Prometheus counters are exposed with exact counts.
	wMetrics := httptest.NewRecorder()
	r.ServeHTTP(wMetrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if wMetrics.Code != http.StatusOK {
		t.Fatalf("/metrics code=%d", wMetrics.Code)
	}
	body := wMetrics.Body.String()
	for _, want := range []string{
		fmt.Sprintf("fscc_bot_speaks_total %d", workers),
		fmt.Sprintf("fscc_bot_interrupts_total %d", workers),
		fmt.Sprintf("fscc_bot_handoffs_total %d", workers),
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/metrics missing %q:\n%s", want, body)
		}
	}
}

func TestVoicebotXMLCurlDialplanAndAudioStreamBotMode(t *testing.T) {
	// 1. mod_xml_curl dialplan serves ^ai_bot_(\d+)$ cleanly in default context.
	m := metrics.New()
	r := newFSXMLFullServer("tok-xml", fakeExtStore{}, &fakeXMLConfigStore{}, m)

	form := url.Values{
		"section":                   {"dialplan"},
		"Caller-Context":            {"default"},
		"Caller-Destination-Number": {"ai_bot_42"},
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, fsXMLRequest(form, "fs", "tok-xml"))
	if w.Code != http.StatusOK {
		t.Fatalf("fs-xml ai_bot_42 code=%d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	assertValidXML(t, body)
	for _, want := range []string{
		`<extension name="ai_voicebot_entry">`,
		`expression="^ai_bot_(\d+)$"`,
		`data="RECORD_STEREO=true"`,
		`data="cc_voicebot_id=$1"`,
		`data="cc_audio_stream_mode=bot"`,
		`data="hangup_after_bridge=true"`,
		`<action application="answer"/>`,
		`<action application="sleep" data="200"/>`,
		`<action application="park"/>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("fs-xml ai_bot_42 missing %q:\n%s", want, body)
		}
	}

	// Non-numeric ai_bot_abc and public context must return not found.
	for _, tc := range []struct {
		ctx  string
		dest string
	}{
		{"default", "ai_bot_abc"},
		{"default", "ai_bot_"},
		{"public", "ai_bot_42"},
	} {
		f := url.Values{
			"section":                   {"dialplan"},
			"Caller-Context":            {tc.ctx},
			"Caller-Destination-Number": {tc.dest},
		}
		wMiss := httptest.NewRecorder()
		r.ServeHTTP(wMiss, fsXMLRequest(f, "fs", "tok-xml"))
		if !strings.Contains(wMiss.Body.String(), `<result status="not found"/>`) {
			t.Errorf("expected not found for %s/%s, got:\n%s", tc.ctx, tc.dest, wMiss.Body.String())
		}
	}

	// 2. AudioStream supports mode="bot" cleanly.
	callID := "770e8400-e29b-41d4-a716-446655440200"
	eslSrv := newFakeMultiESL(t, func(cmd string) string { return "+OK" })
	_, rBot, mBot := newVoicebotTestServer(t, eslSrv.client, config.Config{
		APIToken:       "tok",
		WebhookSecret:  "sec",
		AudioStreamURL: "ws://cc-service:8089/api/v1/cc/internal/voice-stream",
	})
	wStart := doJSONReq(rBot, http.MethodPost, "/v1/calls/"+callID+"/audio-stream/start", `{"mode":"bot","sample_rate":"16k","mix_type":"mono"}`, "tok")
	if wStart.Code != http.StatusOK {
		t.Fatalf("audio-stream mode=bot code=%d body=%s", wStart.Code, wStart.Body.String())
	}
	if !strings.Contains(wStart.Body.String(), `"mode":"bot"`) {
		t.Fatalf("expected mode=bot in resp: %s", wStart.Body.String())
	}
	if got := testutil.ToFloat64(mBot.AudioStreamsStartedTotal.WithLabelValues("bot")); got != 1 {
		t.Errorf("fscc_audio_streams_started_total{mode=bot} = %v, want 1", got)
	}

	// 3. Config BotTTSDir defaults & env overrides.
	t.Setenv("CC_PROMPTS_DIR", "")
	t.Setenv("CC_BOT_TTS_DIR", "")
	t.Setenv("CC_BOT_TTS_FS_DIR", "")
	defCfg := config.Load()
	if defCfg.BotTTSDir != "/data/prompts/bot-tts" || defCfg.BotTTSFSDir != "/etc/freeswitch/prompts/bot-tts" {
		t.Errorf("default BotTTS dirs = (%q, %q)", defCfg.BotTTSDir, defCfg.BotTTSFSDir)
	}
	t.Setenv("CC_BOT_TTS_DIR", "/tmp/custom-bot-tts")
	customCfg := config.Load()
	if customCfg.BotTTSDir != "/tmp/custom-bot-tts" || customCfg.BotTTSFSDir != "" {
		t.Errorf("custom BotTTS dirs = (%q, %q)", customCfg.BotTTSDir, customCfg.BotTTSFSDir)
	}

	// 4. OS temp fallback when BotTTSDir and PromptsDir are both unset.
	eslTmp := newFakeMultiESL(t, func(cmd string) string {
		if strings.HasPrefix(cmd, "bgapi ") {
			return "+OK Job-UUID: job-os-temp"
		}
		return "+OK"
	})
	_, rTmp, _ := newVoicebotTestServer(t, eslTmp.client, config.Config{})
	wTmp := doJSONReq(rTmp, http.MethodPost, "/v1/calls/"+callID+"/bot/speak",
		fmt.Sprintf(`{"audio_base64":%q}`, base64.StdEncoding.EncodeToString(makeValidWAV(32))), "")
	if wTmp.Code != http.StatusOK {
		t.Fatalf("os temp fallback speak code=%d body=%s", wTmp.Code, wTmp.Body.String())
	}
	var tmpResp map[string]any
	_ = json.Unmarshal(wTmp.Body.Bytes(), &tmpResp)
	tmpPath, _ := tmpResp["path"].(string)
	wantPrefix := filepath.Clean(filepath.Join(os.TempDir(), "fscc-bot-tts"))
	if !strings.HasPrefix(tmpPath, wantPrefix) {
		t.Errorf("os temp path = %q, want prefix %q", tmpPath, wantPrefix)
	}
	t.Cleanup(func() { _ = os.Remove(tmpPath) })

	// 5. HandleAudioStreamEvent honors variable_cc_audio_stream_mode=bot on CHANNEL_ANSWER.
	var autoCmds []string
	autoSrv := &Server{
		Cfg: config.Config{
			WebhookSecret:        "sec",
			AudioStreamURL:       "ws://cc-service:8089/api/v1/cc/internal/voice-stream",
			AudioStreamAutoStart: true,
			AudioStreamMix:       "stereo",
			AudioStreamRate:      "16k",
		},
		audioStreamExec: func(cmd string) (string, error) {
			autoCmds = append(autoCmds, cmd)
			return "+OK", nil
		},
	}
	autoSrv.HandleAudioStreamEvent(map[string]string{
		"Event-Name":                    "CHANNEL_ANSWER",
		"Unique-ID":                     callID,
		"Channel-Call-UUID":             callID,
		"Caller-Destination-Number":     "ai_bot_42",
		"variable_cc_voicebot_id":       "42",
		"variable_cc_audio_stream_mode": "bot",
	})
	if st := autoSrv.AudioStreams().Status(callID); !st.Streaming || st.Mode != AudioStreamModeBot {
		t.Fatalf("auto-start bot status = %+v, want streaming=true mode=bot", st)
	}
	if len(autoCmds) != 1 || !strings.Contains(autoCmds[0], "mode=bot") {
		t.Errorf("auto-start bot cmd = %v", autoCmds)
	}
}
