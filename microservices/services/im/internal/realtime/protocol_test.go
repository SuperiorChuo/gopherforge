package realtime

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestParseProtocolVersion(t *testing.T) {
	if got := ParseProtocolVersion(""); got != ProtocolV1 {
		t.Fatalf("empty -> %d, want v1", got)
	}
	if got := ParseProtocolVersion("1"); got != ProtocolV1 {
		t.Fatalf("1 -> %d, want v1", got)
	}
	if got := ParseProtocolVersion("2"); got != ProtocolV2 {
		t.Fatalf("2 -> %d, want v2", got)
	}
	if got := ParseProtocolVersion("v2"); got != ProtocolV2 {
		t.Fatalf("v2 -> %d, want v2", got)
	}
	if got := ParseProtocolVersion("99"); got != ProtocolV1 {
		t.Fatalf("99 -> %d, want v1 fallback", got)
	}
}

func TestEncodeServerEventV1AndV2(t *testing.T) {
	b1, err := EncodeServerEvent(ProtocolV1, TypeMessageAck, "req-1", "conv-1", 42, map[string]any{"seq": 42})
	if err != nil {
		t.Fatal(err)
	}
	var m1 map[string]any
	if err := json.Unmarshal(b1, &m1); err != nil {
		t.Fatal(err)
	}
	if m1["type"] != TypeMessageAck || m1["request_id"] != "req-1" || m1["payload"] == nil {
		t.Fatalf("unexpected v1 frame: %s", b1)
	}
	if _, hasV := m1["v"]; hasV {
		t.Fatalf("v1 frame should not carry v field: %s", b1)
	}

	b2, err := EncodeServerEvent(ProtocolV2, TypeMessageAck, "req-2", "conv-1", 42, map[string]any{"seq": 42})
	if err != nil {
		t.Fatal(err)
	}
	var env Envelope
	if err := json.Unmarshal(b2, &env); err != nil {
		t.Fatal(err)
	}
	if env.V != ProtocolV2 || env.Type != TypeMessageAck || env.RequestID != "req-2" || env.Conv != "conv-1" || env.Seq != 42 {
		t.Fatalf("unexpected v2 envelope: %+v", env)
	}
	if !strings.HasPrefix(env.ID, "evt_") || env.TS <= 0 {
		t.Fatalf("missing id/ts in v2 envelope: %+v", env)
	}
}

func TestFormatBroadcastFrameUpgradesV1ToV2(t *testing.T) {
	v1Raw := []byte(`{"type":"message.new","payload":{"conversation_public_id":"abc-123","message":{"id":9,"seq":17,"content":"{\"text\":\"hi\"}"}}}`)

	// v1 passes through unchanged
	if got := FormatBroadcastFrame(ProtocolV1, v1Raw); string(got) != string(v1Raw) {
		t.Fatalf("v1 frame mutated: %s", got)
	}

	// v2 upgrades with extracted conv & seq
	v2Raw := FormatBroadcastFrame(ProtocolV2, v1Raw)
	var env Envelope
	if err := json.Unmarshal(v2Raw, &env); err != nil {
		t.Fatalf("unmarshal v2: %v (%s)", err, v2Raw)
	}
	if env.V != ProtocolV2 || env.Type != TypeMessageNew || env.Conv != "abc-123" || env.Seq != 17 {
		t.Fatalf("unexpected upgraded envelope: %+v", env)
	}
	if !strings.HasPrefix(env.ID, "evt_") || env.TS <= 0 {
		t.Fatalf("missing id/ts: %+v", env)
	}
}

func TestFormatBroadcastFrameConversationPatchV1FallbackAndV2Preserved(t *testing.T) {
	patchRaw := []byte(`{"type":"conversation.patch","id":"evt_patch_1","payload":{"public_id":"conv-7","status":"assigned","last_seq":9}}`)

	// v1 translates conversation.patch -> conversation.updated for legacy clients
	v1Out := FormatBroadcastFrame(ProtocolV1, patchRaw)
	var m1 map[string]any
	if err := json.Unmarshal(v1Out, &m1); err != nil {
		t.Fatal(err)
	}
	if m1["type"] != TypeConversationUpdated {
		t.Fatalf("v1 should receive conversation.updated, got %s", v1Out)
	}

	// v2 preserves conversation.patch + frame id + extracted conv & seq
	v2Out := FormatBroadcastFrame(ProtocolV2, patchRaw)
	var env Envelope
	if err := json.Unmarshal(v2Out, &env); err != nil {
		t.Fatal(err)
	}
	if env.V != ProtocolV2 || env.Type != TypeConversationPatch || env.ID != "evt_patch_1" || env.Conv != "conv-7" || env.Seq != 9 {
		t.Fatalf("unexpected v2 patch envelope: %+v", env)
	}
	if ExtractFrameID(patchRaw) != "evt_patch_1" {
		t.Fatalf("ExtractFrameID failed: %q", ExtractFrameID(patchRaw))
	}
}

func TestMetricsWritePrometheus(t *testing.T) {
	m := newMetrics()
	m.RecordConnect(RoleVisitor, ProtocolV2)
	m.RecordConnect(RoleAgent, ProtocolV1)
	m.RecordDroppedFrame(DropSourceHub)
	m.RecordFanoutBytes(HubKindConv, 512)
	m.RecordSync(true, 12)
	m.RecordDeliveryLatency(25 * time.Millisecond)
	m.RecordDisconnect(RoleVisitor, ProtocolV2, DisconnectSlowConsumer)

	var b strings.Builder
	m.WritePrometheus(&b)
	out := b.String()
	for _, want := range []string{
		`go_admin_kit_im_ws_connections{role="visitor",version="v2"} 0`,
		`go_admin_kit_im_ws_connections{role="agent",version="v1"} 1`,
		`go_admin_kit_im_ws_connections_total{role="visitor",version="v2"} 1`,
		`go_admin_kit_im_ws_disconnects_total{role="visitor",reason="slow_consumer"} 1`,
		`go_admin_kit_im_ws_dropped_frames_total{source="hub"} 1`,
		`go_admin_kit_im_ws_fanout_bytes_total{hub="conv"} 512`,
		`go_admin_kit_im_ws_sync_requests_total{status="ok"} 1`,
		`go_admin_kit_im_ws_sync_messages_total 12`,
		`go_admin_kit_im_ws_delivery_latency_seconds_count 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("prometheus output missing %q\n%s", want, out)
		}
	}
}
