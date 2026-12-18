package enterprise

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
)

func TestQuotaManagerLocalAndRedisMultiTenantIsolation(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	overrides, err := ParseTenantQuotasJSON(`{"2":{"max_msg_per_sec":2,"max_connections":1}}`)
	if err != nil {
		t.Fatalf("ParseTenantQuotasJSON: %v", err)
	}

	for _, tc := range []struct {
		name  string
		redis *goredis.Client
	}{
		{name: "local", redis: nil},
		{name: "redis", redis: rdb},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixedNow := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
			qm := NewQuotaManager(QuotaConfig{
				Redis:        tc.redis,
				KeyPrefix:    "test:quota:" + tc.name + ":",
				DefaultQuota: TenantQuota{MaxMsgPerSec: 3, MaxConnections: 2},
				Overrides:    overrides,
				Now:          func() time.Time { return fixedNow },
			})
			ctx := context.Background()

			// Tenant 2 has tight quota: 2 msg/sec, 1 conn
			for i := 0; i < 2; i++ {
				if !qm.AllowMessage(ctx, 2) {
					t.Fatalf("first 2 messages for tenant 2 should be allowed (failed on #%d)", i+1)
				}
			}
			if qm.AllowMessage(ctx, 2) {
				t.Fatalf("3rd message in same second for tenant 2 should be rejected")
			}
			// Noisy tenant 2 must NOT starve tenant 1
			for i := 0; i < 3; i++ {
				if !qm.AllowMessage(ctx, 1) {
					t.Fatalf("tenant 1 should retain its independent 3 msg/sec quota (failed on #%d)", i+1)
				}
			}
			if qm.AllowMessage(ctx, 1) {
				t.Fatalf("4th message for tenant 1 should be rejected")
			}

			// Connection cap for tenant 2 = 1
			if !qm.AcquireConnection(ctx, 2, "c1") {
				t.Fatalf("first connection for tenant 2 should succeed")
			}
			if qm.AcquireConnection(ctx, 2, "c2") {
				t.Fatalf("second connection for tenant 2 should be rejected")
			}
			// Re-acquiring same connID is idempotent
			if !qm.AcquireConnection(ctx, 2, "c1") {
				t.Fatalf("same connID refresh should remain allowed")
			}
			// Tenant 1 can still connect independently
			if !qm.AcquireConnection(ctx, 1, "a1") || !qm.AcquireConnection(ctx, 1, "a2") {
				t.Fatalf("tenant 1 should be allowed 2 concurrent connections")
			}
			qm.ReleaseConnection(ctx, 2, "c1")
			if !qm.AcquireConnection(ctx, 2, "c2") {
				t.Fatalf("after releasing c1, tenant 2 should accept c2")
			}

			if got := qm.RejectedCount(QuotaKindMessage); got != 2 {
				t.Fatalf("expected 2 message rejections, got %d", got)
			}
			if got := qm.RejectedCount(QuotaKindConnection); got != 1 {
				t.Fatalf("expected 1 connection rejection, got %d", got)
			}
			if got := qm.TenantRejected(2, QuotaKindConnection); got != 1 {
				t.Fatalf("expected tenant 2 connection rejections=1, got %d", got)
			}

			var sb strings.Builder
			qm.WritePrometheus(&sb)
			out := sb.String()
			if !strings.Contains(out, `go_admin_kit_im_tenant_quota_rejected_total{kind="message"} 2`) ||
				!strings.Contains(out, `go_admin_kit_im_tenant_quota_rejected_total{kind="connection"} 1`) {
				t.Fatalf("unexpected prometheus output:\n%s", out)
			}
		})
	}
}

func TestCellDirectoryResolution(t *testing.T) {
	raw := `{
		"default": {"cell_id": "cell-shared-01", "region": "cn-east-1", "ws_endpoint": "/im/ws"},
		"tenants": {
			"88": {"cell_id": "cell-vip-88", "region": "cn-north-1", "api_base": "https://vip88.im.example.com", "centrifugo_endpoint": "wss://edge88.im.example.com/connection/websocket"}
		},
		"app_keys": {
			"eu-store": {"cell_id": "cell-eu-01", "region": "eu-central-1", "centrifugo_endpoint": "wss://edge-eu.im.example.com/connection/websocket"}
		}
	}`
	dir, err := ParseCellDirectory(raw)
	if err != nil {
		t.Fatalf("ParseCellDirectory: %v", err)
	}

	if r := dir.Resolve(1, "demo"); r.CellID != "cell-shared-01" || r.Region != "cn-east-1" {
		t.Fatalf("expected default cell, got %+v", r)
	}
	if r := dir.Resolve(88, "any"); r.CellID != "cell-vip-88" || r.APIBase != "https://vip88.im.example.com" {
		t.Fatalf("expected tenant 88 cell, got %+v", r)
	}
	if r := dir.Resolve(88, "eu-store"); r.CellID != "cell-eu-01" || r.Region != "eu-central-1" {
		t.Fatalf("app_key override should take precedence over tenant cell, got %+v", r)
	}
}

func TestSupervisorAggregatorCoalescesHighFrequencyEvents(t *testing.T) {
	var mu sync.Mutex
	var frames []SupervisorMetricsFrame
	agg := NewSupervisorAggregator(40*time.Millisecond, func(tid uint64, f SupervisorMetricsFrame) {
		mu.Lock()
		frames = append(frames, f)
		mu.Unlock()
	})

	stop := agg.Start(context.Background())
	// Fire 100 rapid events for tenant 1 and 20 for tenant 2 within one tick window
	for i := 0; i < 60; i++ {
		agg.RecordMessage(1, "visitor")
	}
	for i := 0; i < 40; i++ {
		agg.RecordMessage(1, "agent")
	}
	agg.RecordQueueEvent(1)
	agg.RecordMention(1, 3)
	agg.RecordQuotaReject(1)
	for i := 0; i < 20; i++ {
		agg.RecordMessage(2, "visitor")
	}

	time.Sleep(110 * time.Millisecond)
	stop()

	mu.Lock()
	defer mu.Unlock()
	if len(frames) == 0 || len(frames) > 4 {
		t.Fatalf("expected coalesced frames (1-4), got %d: %+v", len(frames), frames)
	}
	var t1In, t1Out, t1Queue, t1Mentions, t1Rejects, t2In int64
	for _, f := range frames {
		switch f.TenantID {
		case 1:
			t1In += f.MessagesIn
			t1Out += f.MessagesOut
			t1Queue += f.QueueEvents
			t1Mentions += f.Mentions
			t1Rejects += f.QuotaRejects
		case 2:
			t2In += f.MessagesIn
		}
	}
	if t1In != 60 || t1Out != 40 || t1Queue != 1 || t1Mentions != 3 || t1Rejects != 1 || t2In != 20 {
		t.Fatalf("unexpected coalesced totals: t1=(in:%d out:%d q:%d m:%d r:%d) t2In=%d",
			t1In, t1Out, t1Queue, t1Mentions, t1Rejects, t2In)
	}
}
