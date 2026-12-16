package redis

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

// Start five disposable loopback-only processes. Set GAK_TEST_REDIS_SERVER to
// the Redis 7.2+ binary when it is not on PATH.
func TestAuthenticatedSentinelFailover(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test starts local Redis processes")
	}
	bin := os.Getenv("GAK_TEST_REDIS_SERVER")
	if bin == "" {
		var err error
		bin, err = exec.LookPath("redis-server")
		if err != nil {
			t.Skip("put redis-server on PATH or set GAK_TEST_REDIS_SERVER")
		}
	}

	t.Run("default-user", func(t *testing.T) { testSentinelFailover(t, bin, "") })
	t.Run("discovery-user", func(t *testing.T) { testSentinelFailover(t, bin, "gak-discovery") })
}

func testSentinelFailover(t *testing.T, bin, username string) {
	cleanSentinelEnv(t)
	const dataPass = "data-node-test-password"
	const sentinelPass = "sentinel-test-password"
	const master = "gak-test"
	dataConfig := "requirepass " + dataPass + "\nmasterauth " + dataPass + "\nrepl-diskless-sync-delay 0\n"
	initial, stopPrimary := startRedisNode(t, bin, dataConfig, false)
	_, primaryPort, _ := net.SplitHostPort(initial)
	promoted, _ := startRedisNode(t, bin, dataConfig+"replicaof 127.0.0.1 "+primaryPort+"\n", false)

	configuration := fmt.Sprintf("requirepass %s\nsentinel monitor %s 127.0.0.1 %s 2\nsentinel auth-pass %s %s\nsentinel down-after-milliseconds %s 1000\nsentinel failover-timeout %s 10000\n", sentinelPass, master, primaryPort, master, dataPass, master, master)
	clientPass := sentinelPass
	if username != "" {
		clientPass = "discovery-test-password"
		configuration += fmt.Sprintf("user %s reset on #%x resetchannels &+switch-master &+slave-reconf-done +auth +hello +ping +client|setinfo +subscribe +sentinel|get-master-addr-by-name +sentinel|sentinels\n", username, sha256.Sum256([]byte(clientPass)))
	}
	var sentinels []string
	ctx := context.Background()
	for range 3 {
		addr, _ := startRedisNode(t, bin, configuration, true)
		sentinels = append(sentinels, addr)
	}
	for _, addr := range []string{initial, sentinels[0]} {
		unauthenticated := goredis.NewClient(&goredis.Options{Addr: addr, MaxRetries: -1})
		err := unauthenticated.Ping(ctx).Err()
		_ = unauthenticated.Close()
		if err == nil || !strings.Contains(err.Error(), "NOAUTH") {
			t.Fatalf("expected authentication requirement on %s, got %v", addr, err)
		}
	}
	observer := goredis.NewSentinelClient(&goredis.Options{Addr: sentinels[0], Password: sentinelPass, MaxRetries: -1})
	t.Cleanup(func() { _ = observer.Close() })
	waitForRedis(t, "three voting Sentinels and one replica", func() bool {
		info, err := observer.Master(ctx, master).Result()
		return err == nil && info["num-other-sentinels"] == "2" && info["num-slaves"] == "1" && observer.CkQuorum(ctx, master).Err() == nil
	})
	if username != "" {
		reader := goredis.NewSentinelClient(&goredis.Options{Addr: sentinels[0], Username: username, Password: clientPass})
		t.Cleanup(func() { _ = reader.Close() })
		if addr, err := reader.GetMasterAddrByName(ctx, master).Result(); err != nil || len(addr) != 2 || net.JoinHostPort(addr[0], addr[1]) != initial {
			t.Fatalf("discovery lookup: address=%v error=%v", addr, err)
		}
		if peers, err := reader.Sentinels(ctx, master).Result(); err != nil || len(peers) != 2 {
			t.Fatalf("discovery peers=%v error=%v", peers, err)
		}
		if err := reader.Set(ctx, master, "down-after-milliseconds", "1000").Err(); err == nil || !strings.HasPrefix(err.Error(), "NOPERM") {
			t.Fatalf("expected SENTINEL SET to be denied for discovery user, got %v", err)
		}
		events := reader.Subscribe(ctx, "+switch-master", "+slave-reconf-done")
		t.Cleanup(func() { _ = events.Close() })
		for range 2 {
			msg, err := events.ReceiveTimeout(ctx, time.Second)
			sub, ok := msg.(*goredis.Subscription)
			if err != nil || !ok || sub.Kind != "subscribe" {
				t.Fatalf("discovery subscription: %v error=%v", msg, err)
			}
		}
		t.Log("discovery user resolved the primary, discovered both peers, subscribed to failover events and received NOPERM for SENTINEL SET")
		userFile := filepath.Join(t.TempDir(), "sentinel-user")
		if err := os.WriteFile(userFile, []byte(username+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("REDIS_SENTINEL_USERNAME_FILE", userFile)
	}
	t.Setenv("REDIS_SENTINEL_ADDRS", strings.Join(sentinels, ","))
	t.Setenv("REDIS_SENTINEL_MASTER", master)
	pwFile := filepath.Join(t.TempDir(), "sentinel-password")
	if err := os.WriteFile(pwFile, []byte(clientPass+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REDIS_SENTINEL_PASSWORD_FILE", pwFile)

	previous := Client
	if err := InitRedis(Config{Password: dataPass, DB: 5, PoolSize: 3}); err != nil {
		t.Fatal(err)
	}
	client := Client
	t.Cleanup(func() { _ = client.Close(); Client = previous })
	if err := client.Set(ctx, "before-promotion", "replicated", 0).Err(); err != nil {
		t.Fatal(err)
	}
	replica := goredis.NewClient(&goredis.Options{Addr: promoted, Password: dataPass, DB: 5})
	t.Cleanup(func() { _ = replica.Close() })
	waitForRedis(t, "replication of pre-failure write", func() bool {
		return replica.Get(ctx, "before-promotion").Val() == "replicated"
	})

	stopPrimary()
	switchAt := time.Now()
	waitForRedis(t, "Sentinel quorum promotion", func() bool {
		address, err := observer.GetMasterAddrByName(ctx, master).Result()
		return err == nil && len(address) == 2 && net.JoinHostPort(address[0], address[1]) == promoted
	})
	waitForRedis(t, "same client writing to promoted primary", func() bool {
		return client.Set(ctx, "after-promotion", "ok", 0).Err() == nil
	})
	if client.Get(ctx, "before-promotion").Val() != "replicated" ||
		client.Get(ctx, "after-promotion").Val() != "ok" || replica.Get(ctx, "after-promotion").Val() != "ok" {
		t.Fatal("pre-failure data or post-failure write missing on promoted primary")
	}
	t.Logf("3 authenticated Sentinels, client retained, primary %s -> %s, confirmed read/write after %v", initial, promoted, time.Since(switchAt).Round(time.Millisecond))
}

func startRedisNode(t *testing.T, binary, settings string, sentinel bool) (string, func()) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().(*net.TCPAddr)
	dir := t.TempDir()
	path := filepath.Join(dir, "redis.conf")
	config := "bind 127.0.0.1\nport " + strconv.Itoa(address.Port) + "\ndir .\nsave \"\"\nappendonly no\n" + settings
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		_ = listener.Close()
		t.Fatal(err)
	}
	args := []string{path}
	if sentinel {
		args = append(args, "--sentinel")
	}
	cmd := exec.Command(binary, args...)
	cmd.Dir = dir
	var output bytes.Buffer
	cmd.Stderr = &output
	cmd.Stdout = &output
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop := sync.OnceFunc(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	t.Cleanup(func() {
		stop()
		if t.Failed() {
			t.Log(output.String())
		}
	})
	waitForRedis(t, "process startup", func() bool {
		conn, err := net.DialTimeout("tcp", address.String(), 100*time.Millisecond)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	})
	return address.String(), stop
}

func waitForRedis(t *testing.T, event string, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		if ready() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", event)
}
