package bridge

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/metrics"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/store"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/webhook"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

type fakeStore struct {
	mu    sync.Mutex
	calls []store.Call
}

func (f *fakeStore) UpsertCall(c *store.Call) error {
	f.mu.Lock()
	f.calls = append(f.calls, *c)
	f.mu.Unlock()
	return nil
}

func (f *fakeStore) snapshot() []store.Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]store.Call, len(f.calls))
	copy(out, f.calls)
	return out
}

type webhookCapture struct {
	mu      sync.Mutex
	records []map[string]any
	srv     *httptest.Server
}

func newWebhookCapture(t *testing.T) *webhookCapture {
	t.Helper()
	wc := &webhookCapture{}
	wc.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Event   string         `json:"event"`
			Payload map[string]any `json:"payload"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Payload == nil {
			body.Payload = map[string]any{}
		}
		body.Payload["__event"] = body.Event
		wc.mu.Lock()
		wc.records = append(wc.records, body.Payload)
		wc.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(wc.srv.Close)
	return wc
}

func (w *webhookCapture) list() []map[string]any {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]map[string]any, len(w.records))
	copy(out, w.records)
	return out
}

func aLeg(name string, extra map[string]string) map[string]string {
	ev := map[string]string{
		"Event-Name":                name,
		"Unique-ID":                 "uuid-a",
		"Channel-Call-UUID":         "uuid-a",
		"Call-Direction":            "inbound",
		"Caller-Caller-ID-Number":   "1000",
		"Caller-Destination-Number": "1001",
	}
	for k, v := range extra {
		ev[k] = v
	}
	return ev
}

func TestHandleLifecycle(t *testing.T) {
	fs := &fakeStore{}
	b := New(fs, webhook.New("", "")) // hook disabled

	b.Handle(aLeg("CHANNEL_CREATE", nil))
	b.Handle(aLeg("CHANNEL_ANSWER", nil))
	b.Handle(aLeg("CHANNEL_HANGUP_COMPLETE", map[string]string{
		"Hangup-Cause":     "NORMAL_CLEARING",
		"variable_billsec": "42",
	}))

	if len(fs.calls) != 3 {
		t.Fatalf("want 3 upserts, got %d", len(fs.calls))
	}
	if fs.calls[0].Status != "ringing" || fs.calls[0].StartedAt == nil {
		t.Errorf("ringing: %+v", fs.calls[0])
	}
	if fs.calls[1].Status != "answered" || fs.calls[1].AnsweredAt == nil || fs.calls[1].StartedAt == nil {
		t.Errorf("answered should keep started_at: %+v", fs.calls[1])
	}
	last := fs.calls[2]
	if last.Status != "hangup" || last.DurationSec != 42 || last.EndedAt == nil {
		t.Errorf("hangup: %+v", last)
	}
	if last.Caller != "1000" || last.Callee != "1001" || last.CallID != "uuid-a" {
		t.Errorf("identity fields: %+v", last)
	}

	// state cleaned up after hangup
	b.mu.Lock()
	n := len(b.calls)
	b.mu.Unlock()
	if n != 0 {
		t.Errorf("call state not cleaned: %d", n)
	}
}

func TestHandleSkipsEarlyMediaRecordingStop(t *testing.T) {
	fs := &fakeStore{}
	b := New(fs, webhook.New("", ""))
	b.Handle(aLeg("RECORD_STOP", map[string]string{
		"Record-File-Path": "/var/lib/freeswitch/early-media/early-uuid-a.wav",
	}))
	if len(fs.calls) != 0 {
		t.Fatalf("early-media sample must not become recording.ready: %+v", fs.calls)
	}
}

func TestHandleSkipsBLeg(t *testing.T) {
	fs := &fakeStore{}
	b := New(fs, webhook.New("", ""))

	ev := aLeg("CHANNEL_CREATE", nil)
	ev["Unique-ID"] = "uuid-b"
	ev["Channel-Call-UUID"] = "uuid-a" // bridged B-leg points at A-leg
	b.Handle(ev)

	if len(fs.calls) != 0 {
		t.Fatalf("B-leg must be skipped, got %d upserts", len(fs.calls))
	}
}

func TestHandleBackfillsMidCall(t *testing.T) {
	fs := &fakeStore{}
	b := New(fs, webhook.New("", ""))

	// listener reconnected mid-call: first event seen is the hangup
	b.Handle(aLeg("CHANNEL_HANGUP_COMPLETE", map[string]string{
		"Hangup-Cause":     "NORMAL_CLEARING",
		"variable_billsec": "7",
	}))

	if len(fs.calls) != 1 {
		t.Fatalf("want 1 upsert, got %d", len(fs.calls))
	}
	if fs.calls[0].Caller != "1000" || fs.calls[0].DurationSec != 7 {
		t.Errorf("backfill: %+v", fs.calls[0])
	}
}

func TestHandleCarriesTenantIntoWebhookPayload(t *testing.T) {
	// 捕获 webhook 载荷：export 发生在拨号计划期，CHANNEL_CREATE 无租户变量、
	// ANSWER 起带出 → answered/hangup 载荷应含 tenant_id，ringing 不含。
	var payloads []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Event   string         `json:"event"`
			Payload map[string]any `json:"payload"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		body.Payload["__event"] = body.Event
		payloads = append(payloads, body.Payload)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	fs := &fakeStore{}
	b := New(fs, webhook.New(srv.URL, ""))

	b.Handle(aLeg("CHANNEL_CREATE", nil))
	b.Handle(aLeg("CHANNEL_ANSWER", map[string]string{"variable_cc_tenant_id": "2"}))
	b.Handle(aLeg("CHANNEL_HANGUP_COMPLETE", map[string]string{
		"Hangup-Cause": "NORMAL_CLEARING", "variable_billsec": "9",
	}))

	if len(payloads) != 3 {
		t.Fatalf("want 3 webhook payloads, got %d", len(payloads))
	}
	if _, has := payloads[0]["tenant_id"]; has {
		t.Errorf("ringing payload must not carry tenant yet: %+v", payloads[0])
	}
	for _, p := range payloads[1:] {
		if v, _ := p["tenant_id"].(float64); v != 2 {
			t.Errorf("%s payload tenant_id = %v, want 2", p["__event"], p["tenant_id"])
		}
	}
}

func TestHandleCarriesVoiceIDIntoWebhookPayload(t *testing.T) {
	var payloads []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Event   string         `json:"event"`
			Payload map[string]any `json:"payload"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		body.Payload["__event"] = body.Event
		payloads = append(payloads, body.Payload)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	b := New(&fakeStore{}, webhook.New(srv.URL, ""))
	b.Handle(aLeg("CHANNEL_CREATE", map[string]string{"variable_cc_voice_id": "9"}))
	b.Handle(aLeg("CHANNEL_HANGUP_COMPLETE", map[string]string{
		"Hangup-Cause": "NO_ANSWER", "variable_cc_voice_id": "9",
	}))
	if len(payloads) != 2 {
		t.Fatalf("payloads=%d", len(payloads))
	}
	for _, p := range payloads {
		if v, _ := p["voice_id"].(float64); v != 9 {
			t.Errorf("%s voice_id=%v want 9", p["__event"], p["voice_id"])
		}
	}
}

func TestHandleRichCallAndCustomEvents(t *testing.T) {
	wc := newWebhookCapture(t)
	fs := &fakeStore{}
	b := New(fs, webhook.New(wc.srv.URL, ""))

	b.Handle(aLeg("CHANNEL_CREATE", nil))
	b.Handle(aLeg("CHANNEL_BRIDGE", map[string]string{
		"Other-Leg-Unique-ID":          "uuid-b",
		"Other-Leg-Destination-Number": "1001",
	}))
	b.Handle(aLeg("CHANNEL_HOLD", nil))
	// B-leg unhold should also map back to tracked A-leg uuid-a.
	b.Handle(map[string]string{
		"Event-Name":        "CHANNEL_UNHOLD",
		"Unique-ID":         "uuid-b",
		"Channel-Call-UUID": "uuid-a",
	})
	b.Handle(aLeg("DTMF", map[string]string{
		"DTMF-Digit":    "5",
		"DTMF-Duration": "1600",
	}))
	b.Handle(aLeg("RECORD_START", map[string]string{
		"Record-File-Path": "/var/lib/freeswitch/recordings/uuid-a.wav",
	}))
	if got := b.RecordingPath("uuid-a"); got != "/var/lib/freeswitch/recordings/uuid-a.wav" {
		t.Fatalf("RecordingPath = %q", got)
	}
	b.EmitRecordingPaused("uuid-a", "/var/lib/freeswitch/recordings/uuid-a.wav", true)
	// DTMF while recording is paused must be redacted for PCI/PII compliance.
	b.Handle(aLeg("DTMF", map[string]string{"DTMF-Digit": "9"}))
	b.EmitRecordingPaused("uuid-a", "/var/lib/freeswitch/recordings/uuid-a.wav", false)
	b.Handle(aLeg("CHANNEL_UNBRIDGE", map[string]string{
		"Other-Leg-Unique-ID": "uuid-b",
	}))

	// CUSTOM events must not create CDR rows.
	callsBeforeCustom := len(fs.snapshot())
	b.Handle(map[string]string{
		"Event-Name":     "CUSTOM",
		"Event-Subclass": "sofia::register",
		"from-user":      "1001",
		"realm":          "pbx.local",
		"network-ip":     "10.0.0.5",
	})
	b.Handle(map[string]string{
		"Event-Name":     "CUSTOM",
		"Event-Subclass": "sofia::unregister",
		"from-user":      "1001",
		"realm":          "pbx.local",
	})
	b.Handle(map[string]string{
		"Event-Name":              "CUSTOM",
		"Event-Subclass":          "callcenter::info",
		"CC-Action":               "member-queue-start",
		"CC-Queue":                "sales@default",
		"CC-Member-Session-UUID":  "uuid-a",
		"CC-Member-CID-Number":    "13800001111",
	})
	if len(fs.snapshot()) != callsBeforeCustom {
		t.Errorf("CUSTOM events must not upsert CDR rows")
	}

	got := wc.list()
	wantEvents := []string{
		"call.ringing",
		"call.bridged",
		"call.hold",
		"call.unhold",
		"call.dtmf",
		"recording.paused",
		"call.dtmf",
		"recording.resumed",
		"call.unbridged",
		"agent.registered",
		"agent.unregistered",
		"queue.event",
	}
	if len(got) != len(wantEvents) {
		t.Fatalf("got %d events, want %d: %+v", len(got), len(wantEvents), got)
	}
	for i, want := range wantEvents {
		if got[i]["__event"] != want {
			t.Errorf("event[%d] = %v, want %s", i, got[i]["__event"], want)
		}
	}
	if got[1]["other_leg_uuid"] != "uuid-b" || got[1]["bridged_to"] != "1001" {
		t.Errorf("call.bridged payload = %+v", got[1])
	}
	if got[4]["digit"] != "5" {
		t.Errorf("unredacted dtmf = %+v", got[4])
	}
	if got[5]["recording_paused"] != true || got[5]["path"] != "/var/lib/freeswitch/recordings/uuid-a.wav" {
		t.Errorf("recording.paused payload = %+v", got[5])
	}
	if got[6]["digit"] != "*" || got[6]["redacted"] != true {
		t.Errorf("paused dtmf must be redacted: %+v", got[6])
	}
	if got[7]["recording_paused"] != false {
		t.Errorf("recording.resumed payload = %+v", got[7])
	}
	if got[9]["ext"] != "1001" || got[9]["network_ip"] != "10.0.0.5" {
		t.Errorf("agent.registered payload = %+v", got[9])
	}
	if got[11]["action"] != "member-queue-start" || got[11]["queue"] != "sales@default" {
		t.Errorf("queue.event payload = %+v", got[11])
	}
}

func TestHandleHangupExtractsQualityAndRecordsMetrics(t *testing.T) {
	wc := newWebhookCapture(t)
	fs := &fakeStore{}
	m := metrics.New()
	b := New(fs, webhook.New(wc.srv.URL, ""))
	b.SetMetrics(m)

	b.Handle(aLeg("CHANNEL_CREATE", nil))
	b.Handle(aLeg("CHANNEL_HANGUP_COMPLETE", map[string]string{
		"Hangup-Cause":                              "NORMAL_CLEARING",
		"variable_billsec":                          "65",
		"variable_rtp_audio_in_mos":                 "4.28",
		"variable_rtp_audio_in_quality_percentage":  "98.5",
		"variable_rtp_audio_in_jitter_max_variance": "11.4",
		"variable_rtp_audio_in_packet_count":        "980",
		"variable_rtp_audio_in_skip_packet_count":   "5",
		"variable_rtp_audio_in_flaw_total":          "15",
		"variable_progress_media_msec":              "850",
		"variable_sip_hangup_disposition":           "recv_bye",
		"variable_cc_gateway":                       "gw-cn-1",
	}))

	calls := fs.snapshot()
	last := calls[len(calls)-1]
	if last.MOS == nil || *last.MOS != 4.28 {
		t.Errorf("CDR MOS = %v, want 4.28", last.MOS)
	}
	if last.QualityPct == nil || *last.QualityPct != 98.5 {
		t.Errorf("CDR QualityPct = %v, want 98.5", last.QualityPct)
	}
	if last.JitterMS == nil || *last.JitterMS != 11.4 {
		t.Errorf("CDR JitterMS = %v, want 11.4", last.JitterMS)
	}
	if last.PacketLossPct == nil || *last.PacketLossPct != 2.0 {
		t.Errorf("CDR PacketLossPct = %v, want 2.0", last.PacketLossPct)
	}
	if last.PDDMS == nil || *last.PDDMS != 850 {
		t.Errorf("CDR PDDMS = %v, want 850", last.PDDMS)
	}
	if last.HangupDisposition != "recv_bye" || last.GatewayName != "gw-cn-1" {
		t.Errorf("CDR disp=%q gw=%q", last.HangupDisposition, last.GatewayName)
	}

	got := wc.list()
	hangup := got[len(got)-1]
	if hangup["__event"] != "call.hangup" {
		t.Fatalf("last event = %v", hangup["__event"])
	}
	if hangup["mos"] != 4.28 || hangup["quality_pct"] != 98.5 || hangup["jitter_ms"] != 11.4 ||
		hangup["packet_loss_pct"] != 2.0 || hangup["pdd_ms"] != float64(850) ||
		hangup["hangup_disposition"] != "recv_bye" || hangup["gateway_name"] != "gw-cn-1" {
		t.Errorf("hangup webhook payload = %+v", hangup)
	}

	// Verify Prometheus histograms observed the call quality metrics.
	if c := testutil.CollectAndCount(m.CallMOS); c != 1 {
		t.Errorf("CallMOS collect count = %d", c)
	}
	if c := testutil.CollectAndCount(m.CallPDDSeconds); c != 1 {
		t.Errorf("CallPDDSeconds collect count = %d", c)
	}
	if c := testutil.CollectAndCount(m.CallPacketLossRatio); c != 1 {
		t.Errorf("CallPacketLossRatio collect count = %d", c)
	}
}

func TestHandleHangupOmitsAbsentQualityFields(t *testing.T) {
	wc := newWebhookCapture(t)
	fs := &fakeStore{}
	b := New(fs, webhook.New(wc.srv.URL, ""))

	b.Handle(aLeg("CHANNEL_HANGUP_COMPLETE", map[string]string{
		"Hangup-Cause":     "NO_ANSWER",
		"variable_billsec": "0",
	}))
	hangup := wc.list()[0]
	for _, key := range []string{"mos", "quality_pct", "jitter_ms", "packet_loss_pct", "pdd_ms", "hangup_disposition", "gateway_name"} {
		if _, exists := hangup[key]; exists {
			t.Errorf("absent field %q must be omitted from webhook: %+v", key, hangup)
		}
	}
}

func TestExtractPDDAndJitterFallbacks(t *testing.T) {
	q := extractCallQuality(map[string]string{
		"variable_progress_media_msec":            "0",
		"variable_progresssec":                    "2",
		"variable_rtp_audio_in_jitter_burst_rate": "3.5",
		"variable_sip_gateway_name":               "trunk-b",
	}, "")
	if q.pddMS == nil || *q.pddMS != 2000 {
		t.Errorf("pdd fallback = %v, want 2000", q.pddMS)
	}
	if q.jitterMS == nil || *q.jitterMS != 3.5 {
		t.Errorf("jitter fallback = %v, want 3.5", q.jitterMS)
	}
	if q.gatewayName != "trunk-b" {
		t.Errorf("gateway fallback = %q, want trunk-b", q.gatewayName)
	}
}

func TestReconcileAndEmitFSRestarted(t *testing.T) {
	wc := newWebhookCapture(t)
	fs := &fakeStore{}
	b := New(fs, webhook.New(wc.srv.URL, ""))

	// Start two calls: uuid-alive remains in FreeSWITCH, uuid-orphan vanished during disconnect.
	b.Handle(aLeg("CHANNEL_CREATE", map[string]string{"Unique-ID": "uuid-alive", "Channel-Call-UUID": "uuid-alive"}))
	b.Handle(aLeg("CHANNEL_CREATE", map[string]string{"Unique-ID": "uuid-orphan", "Channel-Call-UUID": "uuid-orphan"}))

	closed := b.Reconcile(map[string]bool{"uuid-alive": true})
	if closed != 1 {
		t.Fatalf("closed = %d, want 1", closed)
	}
	if !b.hasCall("uuid-alive") || b.hasCall("uuid-orphan") {
		t.Errorf("unexpected remaining state: alive=%v orphan=%v", b.hasCall("uuid-alive"), b.hasCall("uuid-orphan"))
	}

	b.EmitFSRestarted("new-core-uuid-99")

	events := wc.list()
	if len(events) != 4 {
		t.Fatalf("want 4 webhook events (2 ringing + 1 reconciled hangup + 1 fs.restarted), got %d: %+v", len(events), events)
	}
	if events[2]["__event"] != "call.hangup" || events[2]["call_id"] != "uuid-orphan" || events[2]["cause"] != "ESL_RECONCILE_ORPHAN" {
		t.Errorf("reconciled event = %+v", events[2])
	}
	if events[3]["__event"] != "fs.restarted" || events[3]["core_uuid"] != "new-core-uuid-99" {
		t.Errorf("fs.restarted event = %+v", events[3])
	}
}

func TestHandleCarriesCampaignLeadAndACDQueueIntoWebhooks(t *testing.T) {
	wc := newWebhookCapture(t)
	fs := &fakeStore{}
	b := New(fs, webhook.New(wc.srv.URL, ""))

	// Predictive dialer outbound call carries campaign_id, lead_id, and acd_queue_id
	// across call.ringing, call.answered, and call.hangup webhooks.
	b.Handle(aLeg("CHANNEL_CREATE", map[string]string{
		"Unique-ID":               "uuid-dial-1",
		"Channel-Call-UUID":       "uuid-dial-1",
		"Call-Direction":          "outbound",
		"variable_cc_tenant_id":   "4",
		"variable_cc_campaign_id": "15",
		"variable_cc_lead_id":     "987",
		"variable_cc_acd_queue":   "6",
	}))
	if meta, ok := b.CallMeta("uuid-dial-1"); !ok || meta.CampaignID != 15 || meta.LeadID != 987 || meta.ACDQueueID != 6 {
		t.Fatalf("CallMeta = %+v, ok=%v", meta, ok)
	}
	b.Handle(aLeg("CHANNEL_ANSWER", map[string]string{
		"Unique-ID":         "uuid-dial-1",
		"Channel-Call-UUID": "uuid-dial-1",
	}))
	b.Handle(aLeg("CHANNEL_HANGUP_COMPLETE", map[string]string{
		"Unique-ID":         "uuid-dial-1",
		"Channel-Call-UUID": "uuid-dial-1",
		"Hangup-Cause":      "NORMAL_CLEARING",
		"variable_billsec":  "21",
	}))

	// Ordinary call without campaign/lead/acd_queue vars must omit those keys.
	b.Handle(aLeg("CHANNEL_CREATE", map[string]string{
		"Unique-ID":               "uuid-plain-2",
		"Channel-Call-UUID":       "uuid-plain-2",
		"variable_cc_campaign_id": "0",
		"variable_cc_lead_id":     "not-a-number",
	}))

	events := wc.list()
	if len(events) != 4 {
		t.Fatalf("want 4 events, got %d: %+v", len(events), events)
	}
	wantNames := []string{"call.ringing", "call.answered", "call.hangup"}
	for i, wantName := range wantNames {
		ev := events[i]
		if ev["__event"] != wantName {
			t.Errorf("events[%d] = %v, want %s", i, ev["__event"], wantName)
		}
		if ev["campaign_id"] != float64(15) || ev["lead_id"] != float64(987) || ev["acd_queue_id"] != float64(6) {
			t.Errorf("%s missing campaign/lead/acd_queue: %+v", wantName, ev)
		}
	}
	plain := events[3]
	for _, k := range []string{"campaign_id", "lead_id", "acd_queue_id"} {
		if _, exists := plain[k]; exists {
			t.Errorf("plain call must omit %q: %+v", k, plain)
		}
	}
}
