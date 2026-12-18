package realtime

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
)

func TestAgentConnTrackerMultiReplicaAndExpiry(t *testing.T) {
	mr := miniredis.RunT(t)
	cliA := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	cliB := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() {
		_ = cliA.Close()
		_ = cliB.Close()
	})

	now := time.Unix(1_700_000_000, 0)
	trackerA := NewAgentConnTracker(cliA, "gak:test:im:conns:", 60*time.Second)
	trackerB := NewAgentConnTracker(cliB, "gak:test:im:conns:", 60*time.Second)
	trackerA.now = func() time.Time { return now }
	trackerB.now = func() time.Time { return now }

	ctx := context.Background()
	// Agent 42 opens tab 1 on Replica A and tab 2 on Replica B.
	c1, n1 := trackerA.Connect(ctx, 42)
	if n1 != 1 {
		t.Fatalf("after tab 1 connect: count = %d, want 1", n1)
	}
	c2, n2 := trackerB.Connect(ctx, 42)
	if n2 != 2 {
		t.Fatalf("after tab 2 connect: count = %d, want 2", n2)
	}

	// Closing tab 1 on Replica A MUST NOT mark agent offline while tab 2 is active on Replica B.
	if isLast := trackerA.Disconnect(ctx, 42, c1); isLast {
		t.Fatal("disconnecting tab 1 on Replica A reported isLast=true while tab 2 is still open on Replica B")
	}
	if got := trackerB.ActiveCount(ctx, 42); got != 1 {
		t.Fatalf("active count = %d, want 1", got)
	}

	// Heartbeat refreshes tab 2 before expiry; advancing 50s keeps it alive.
	now = now.Add(50 * time.Second)
	trackerB.Heartbeat(ctx, 42, c2)
	now = now.Add(50 * time.Second)
	if got := trackerA.ActiveCount(ctx, 42); got != 1 {
		t.Fatalf("heartbeat should keep tab 2 alive, got count=%d", got)
	}

	// Closing tab 2 on Replica B drops total count to 0 -> isLast=true.
	if isLast := trackerB.Disconnect(ctx, 42, c2); !isLast {
		t.Fatal("disconnecting last tab on Replica B should report isLast=true")
	}

	// Simulate crashed Replica A (no Disconnect call): expired entry is automatically pruned!
	c3, _ := trackerA.Connect(ctx, 77)
	_ = c3
	now = now.Add(65 * time.Second)
	if got := trackerB.ActiveCount(ctx, 77); got != 0 {
		t.Fatalf("expired crashed replica connection was not pruned, got count=%d", got)
	}
}

func TestAgentConnTrackerLocalFallback(t *testing.T) {
	tracker := NewAgentConnTracker(nil, "", 0)
	if tracker.UsesRedis() {
		t.Fatal("expected UsesRedis() == false for nil client")
	}
	ctx := context.Background()
	c1, n1 := tracker.Connect(ctx, 7)
	c2, n2 := tracker.Connect(ctx, 7)
	if n1 != 1 || n2 != 2 {
		t.Fatalf("unexpected counts n1=%d n2=%d", n1, n2)
	}
	if tracker.Disconnect(ctx, 7, c1) {
		t.Fatal("expected isLast=false after first local disconnect")
	}
	if !tracker.Disconnect(ctx, 7, c2) {
		t.Fatal("expected isLast=true after last local disconnect")
	}
}
