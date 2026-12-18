package main

import (
	"context"
	"testing"
	"time"

	"github.com/go-admin-kit/services/im/internal/realtime"
)

func TestPercentileAndURLBuilder(t *testing.T) {
	vals := []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 100}
	if got := percentile(vals, 50); got != 5 {
		t.Fatalf("p50 = %.2f, want 5", got)
	}
	if got := percentile(vals, 95); got != 100 {
		t.Fatalf("p95 = %.2f, want 100", got)
	}
	if got := percentile(nil, 99); got != 0 {
		t.Fatalf("empty p99 = %.2f, want 0", got)
	}

	u, err := buildWSURL("https://chat.example.com", realtime.ProtocolV2, "tk-123", "")
	if err != nil {
		t.Fatal(err)
	}
	if u != "wss://chat.example.com/im/ws?ticket=tk-123&v=2" {
		t.Fatalf("unexpected ws url: %s", u)
	}
}

func TestWorkerHandleIncomingV2TracksAckDeliveryAndSync(t *testing.T) {
	stats := &benchStats{}
	w := &visitorWorker{
		cfg:         benchConfig{Protocol: realtime.ProtocolV2, VerifySync: true},
		stats:       stats,
		sentAt:      map[string]time.Time{"c1": time.Now().Add(-15 * time.Millisecond)},
		ackedClient: map[string]int64{},
		seenSeqs:    map[int64]struct{}{},
	}

	if w.handleIncoming([]byte(`{"v":2,"type":"message.ack","data":{"client_msg_id":"c1","seq":10}}`)) {
		t.Fatal("ack should not trigger resync")
	}
	if w.handleIncoming([]byte(`{"v":2,"type":"message.new","seq":10,"data":{"message":{"seq":10}}}`)) {
		t.Fatal("message.new should not trigger resync")
	}
	// Duplicate delivery must increment duplicate counter
	w.handleIncoming([]byte(`{"v":2,"type":"message.new","seq":10,"data":{"message":{"seq":10}}}`))
	w.handleIncoming([]byte(`{"v":2,"type":"sync.result","data":{"messages":[{"seq":11},{"seq":12}]}}`))

	if !w.handleIncoming([]byte(`{"v":2,"type":"server.resync","data":{"reason":"slow_consumer"}}`)) {
		t.Fatal("server.resync should request resync reconnect")
	}

	rep := stats.snapshot(w.cfg, time.Second)
	if rep.MessagesAcked != 1 || rep.MessagesDelivered != 1 || rep.DuplicateEvents != 1 || rep.MessagesSynced != 2 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if rep.LatencyP50Ms < 10 {
		t.Fatalf("expected recorded latency >= 10ms, got %.2f", rep.LatencyP50Ms)
	}

	// Ensure context cancellation returns immediately on unreachable host
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_ = runBenchmark(ctx, benchConfig{BaseURL: "http://127.0.0.1:1", Visitors: 1, Duration: 50 * time.Millisecond})
}
