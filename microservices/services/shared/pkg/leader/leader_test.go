package leader

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
)

func TestRunSingletonRedisExclusivityAndFailover(t *testing.T) {
	mr := miniredis.RunT(t)
	cliA := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	cliB := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() {
		_ = cliA.Close()
		_ = cliB.Close()
	})

	var active atomic.Int32
	var maxActive atomic.Int32
	electedA := make(chan struct{}, 1)
	electedB := make(chan struct{}, 1)

	recordEnter := func(ch chan struct{}) {
		cur := active.Add(1)
		for {
			prev := maxActive.Load()
			if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
				break
			}
		}
		select {
		case ch <- struct{}{}:
		default:
		}
	}

	ctxA, cancelA := context.WithCancel(context.Background())
	ctxB, cancelB := context.WithCancel(context.Background())
	defer cancelB()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		RunSingleton(ctxA, Options{
			Name:          "test-job",
			Key:           "gak:leader:test-job",
			Redis:         cliA,
			LeaseTTL:      150 * time.Millisecond,
			RenewInterval: 30 * time.Millisecond,
			Logger:        func(string, ...any) {},
		}, func(leaderCtx context.Context) {
			recordEnter(electedA)
			defer active.Add(-1)
			<-leaderCtx.Done()
		})
	}()

	// Wait until Replica A becomes leader first.
	select {
	case <-electedA:
	case <-time.After(2 * time.Second):
		t.Fatal("replica A did not acquire leadership")
	}

	// Start Replica B while Replica A holds the lease.
	go func() {
		defer wg.Done()
		RunSingleton(ctxB, Options{
			Name:          "test-job",
			Key:           "gak:leader:test-job",
			Redis:         cliB,
			LeaseTTL:      150 * time.Millisecond,
			RenewInterval: 30 * time.Millisecond,
			Logger:        func(string, ...any) {},
		}, func(leaderCtx context.Context) {
			recordEnter(electedB)
			defer active.Add(-1)
			<-leaderCtx.Done()
		})
	}()

	// Ensure Replica B does NOT run while Replica A is alive.
	select {
	case <-electedB:
		t.Fatal("replica B acquired leadership concurrently with replica A")
	case <-time.After(120 * time.Millisecond):
	}
	if maxActive.Load() != 1 {
		t.Fatalf("expected maxActive=1, got %d", maxActive.Load())
	}

	// Step down Replica A -> Replica B must take over cleanly.
	cancelA()
	select {
	case <-electedB:
	case <-time.After(2 * time.Second):
		t.Fatal("replica B did not take over leadership after replica A stopped")
	}
	if maxActive.Load() != 1 {
		t.Fatalf("expected strict mutual exclusion (maxActive=1), got %d", maxActive.Load())
	}

	cancelB()
	wg.Wait()
	if active.Load() != 0 {
		t.Fatalf("expected 0 active leaders after shutdown, got %d", active.Load())
	}
}

func TestRunSingletonDirectFallback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go RunSingleton(ctx, Options{Name: "local-only"}, func(leaderCtx context.Context) {
		close(ran)
		<-leaderCtx.Done()
	})
	select {
	case <-ran:
	case <-time.After(time.Second):
		t.Fatal("direct fallback worker did not start")
	}
	cancel()
}
