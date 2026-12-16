package main

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	_ "github.com/jackc/pgx/v5/stdlib"
	goredis "github.com/redis/go-redis/v9"
)

func TestModuleLeadershipWaitsForLegacyOwnerAndLostRedisWrites(t *testing.T) {
	ctx := context.Background()
	server := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: server.Addr()})
	defer client.Close()
	admitted := func(want int) {
		t.Helper()
		got, err := admitModuleLeaders.Run(ctx, client, []string{leaderLockKey, leaderWarmupKey}, (2 * legacyLeaseTTL).Milliseconds(), legacyLeaseTTL.Milliseconds()).Int()
		if err != nil || got != want {
			t.Fatalf("admission %d, want %d: %v", got, want, err)
		}
	}
	if err := client.Set(ctx, leaderLockKey, "old-uuid", legacyLeaseTTL).Err(); err != nil {
		t.Fatal(err)
	}
	admitted(0)
	if got := client.Get(ctx, leaderLockKey).Val(); got != "old-uuid" {
		t.Fatalf("replaced old owner %s", got)
	}
	server.FastForward(legacyLeaseTTL)
	admitted(0)
	if oldWins := client.SetNX(ctx, leaderLockKey, "old-uuid", legacyLeaseTTL).Val(); oldWins {
		t.Fatal("old process entered during handover")
	}
	server.FastForward(legacyLeaseTTL)
	admitted(1)
	server.FlushAll() // a promoted follower with no guard must wait again
	admitted(0)
	server.FastForward(legacyLeaseTTL)
	admitted(1)
	server.FastForward(2 * legacyLeaseTTL)
	if !client.SetNX(ctx, leaderLockKey, "rollback-uuid", legacyLeaseTTL).Val() {
		t.Fatal("rollback blocked after new replicas exited")
	}
}

func waitForElection(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(7 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for worker transition")
}

// Optional integration test. It owns its Redis processes and only takes transient
// advisory locks on the test PostgreSQL database. No tables or existing keys change.
func testRedisProcess(t *testing.T, binary string, leaderPort int) (*goredis.Client, int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	args := []string{"--bind", "127.0.0.1", "--port", strconv.Itoa(port), "--dir", t.TempDir(), "--save", "", "--appendonly", "no", "--repl-diskless-sync-delay", "0"}
	if leaderPort > 0 {
		args = append(args, "--replicaof", "127.0.0.1", strconv.Itoa(leaderPort))
	}
	cmd := exec.Command(binary, args...)
	var log bytes.Buffer
	cmd.Stdout = &log
	cmd.Stderr = &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	client := goredis.NewClient(&goredis.Options{Addr: fmt.Sprintf("127.0.0.1:%d", port), MaxRetries: -1, DialTimeout: 100 * time.Millisecond})
	t.Cleanup(func() {
		_ = client.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if t.Failed() {
			t.Log(log.String())
		}
	})
	waitForElection(t, func() bool { return client.Ping(context.Background()).Err() == nil })
	return client, port
}

func TestModuleLeadersSurviveRedisPromotion(t *testing.T) {
	dsn := os.Getenv("ALLINONE_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set ALLINONE_TEST_POSTGRES_DSN and put redis-server on PATH to run the promotion test")
	}
	binary, err := exec.LookPath("redis-server")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	primary, port := testRedisProcess(t, binary, 0)
	replica, promotedPort := testRedisProcess(t, binary, port)
	ctx := context.Background()
	// Complete a real replication cycle before promoting the follower.
	if err = primary.Set(ctx, "test:replicated", "yes", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	waitForElection(t, func() bool { return replica.Get(ctx, "test:replicated").Val() == "yes" })
	type counts struct{ active, starts, peak atomic.Int32 }
	var audit, monitor counts
	launch := func(rdb *goredis.Client, id int, name string, n *counts) func() {
		t.Helper()
		run, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			runWorkerElection(run, pool, rdb, workerGroup{name, id, func(context.Context) func() {
				active := n.active.Add(1)
				for old := n.peak.Load(); active > old && !n.peak.CompareAndSwap(old, active); old = n.peak.Load() {
				}
				n.starts.Add(1)
				return func() { n.active.Add(-1) }
			}}, 20*time.Millisecond, 100*time.Millisecond)
		}()
		stop := sync.OnceFunc(func() { cancel(); <-done })
		t.Cleanup(stop)
		return stop
	}
	// Two deployment profiles contend only within their own module.
	stopAudit := launch(primary, 701, "audit", &audit)
	launch(primary, 702, "monitor", &monitor)
	waitForElection(t, func() bool { return audit.active.Load() == 1 && monitor.active.Load() == 1 })
	if err := replica.Do(ctx, "REPLICAOF", "NO", "ONE").Err(); err != nil {
		t.Fatal(err)
	}
	// Even if the old endpoint remains reachable and the promoted one loses the
	// guard, two module workers must not run while they share the same PostgreSQL.
	if err := replica.Del(ctx, leaderLockKey, leaderWarmupKey).Err(); err != nil {
		t.Fatal(err)
	}
	launch(replica, 701, "audit", &audit)
	launch(replica, 702, "monitor", &monitor)
	time.Sleep(300 * time.Millisecond)
	if audit.starts.Load() != 1 || monitor.starts.Load() != 1 {
		t.Fatalf("dual leaders after promotion: audit=%d monitor=%d", audit.starts.Load(), monitor.starts.Load())
	}
	stopAudit()
	waitForElection(t, func() bool { return audit.starts.Load() == 2 && audit.active.Load() == 1 })
	if monitor.starts.Load() != 1 || monitor.active.Load() != 1 {
		t.Fatal("audit failover interrupted monitor")
	}
	if err := primary.Do(ctx, "REPLICAOF", "127.0.0.1", promotedPort).Err(); err != nil {
		t.Fatal(err)
	}
	waitForElection(t, func() bool { return monitor.starts.Load() == 2 && monitor.active.Load() == 1 })
	if audit.peak.Load() != 1 || monitor.peak.Load() != 1 {
		t.Fatal("overlapping worker groups")
	}
}
