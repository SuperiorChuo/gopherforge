package redis

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/go-admin-kit/services/shared/pkg/envsecret"
)

func cleanSentinelEnv(t *testing.T) {
	t.Helper()
	previous := envsecret.SecretsDir
	envsecret.SecretsDir = t.TempDir()
	t.Cleanup(func() { envsecret.SecretsDir = previous })
	for _, key := range []string{"REDIS_SENTINEL_ADDRS", "REDIS_SENTINEL_MASTER", "REDIS_SENTINEL_PASSWORD", "REDIS_SENTINEL_USERNAME"} {
		t.Setenv(key, "")
		t.Setenv(key+"_FILE", "")
	}
}

func TestStandaloneRedisConfig(t *testing.T) {
	cleanSentinelEnv(t)
	client, sentinel, err := NewClient(Config{})
	if err != nil || client != nil || sentinel {
		t.Fatalf("unconfigured optional Redis: client=%v err=%v", client, err)
	}
	server := miniredis.RunT(t)
	server.RequireAuth("data-secret")
	host, port, _ := net.SplitHostPort(server.Addr())
	n, _ := strconv.Atoi(port)
	client, sentinel, err = NewClient(Config{Host: host, Port: n, Password: "data-secret", DB: 2, PoolSize: 3})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if sentinel || client.Options().Addr != server.Addr() || client.Options().PoolSize != 3 {
		t.Fatal("direct connection settings not preserved")
	}
	if err := client.Set(t.Context(), "key", "value", 0).Err(); err != nil {
		t.Fatal(err)
	}
	if value, err := server.DB(2).Get("key"); err != nil || value != "value" {
		t.Fatalf("standalone DB 2 value=%v err=%v", value, err)
	}
}

func TestIncompleteSentinelFailsEvenWithStandaloneAddress(t *testing.T) {
	cleanSentinelEnv(t)
	for _, tc := range []struct{ addrs, master, password string }{
		{"", "master", ""}, {"host:26379", "", ""}, {"", "", "secret"},
		{"", "master", "secret"}, {"host:26379", "", "secret"}, {"host:26379", "master", ""},
		{"host:not-a-port", "master", "secret"}, {"host:0", "master", "secret"},
		{"host:65536", "master", "secret"}, {"valid:26379,", "master", "secret"},
		{":26379", "master", "secret"}, {"redis://host:26379", "master", "secret"},
	} {
		t.Setenv("REDIS_SENTINEL_ADDRS", tc.addrs)
		t.Setenv("REDIS_SENTINEL_MASTER", tc.master)
		t.Setenv("REDIS_SENTINEL_PASSWORD", tc.password)
		client, sentinel, err := NewClient(Config{Host: "localhost", Port: 6379})
		if client != nil || sentinel || err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("addrs=%q master=%q client=%v error=%v", tc.addrs, tc.master, client, err)
		}
	}
}

func TestSentinelUsernameRequiresDiscoverySettings(t *testing.T) {
	cleanSentinelEnv(t)
	t.Setenv("REDIS_SENTINEL_USERNAME", "gak-discovery")
	client, _, err := NewClient(Config{Host: "localhost", Port: 6379})
	if err == nil || client != nil || !strings.Contains(err.Error(), "REDIS_SENTINEL_ADDRS") {
		t.Fatalf("username alone must reject direct fallback: client=%v error=%v", client, err)
	}
}

func TestSentinelFilesAndMountedSecret(t *testing.T) {
	cleanSentinelEnv(t)
	dir := t.TempDir()
	for key, value := range map[string]string{"REDIS_SENTINEL_ADDRS": "a:26379, [::1]:26380", "REDIS_SENTINEL_MASTER": "group"} {
		path := filepath.Join(dir, key)
		if err := os.WriteFile(path, []byte(value+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv(key+"_FILE", path)
	}
	if err := os.WriteFile(filepath.Join(envsecret.SecretsDir, "redis_sentinel_password"), []byte("mounted-password"), 0600); err != nil {
		t.Fatal(err)
	}
	client, sentinel, err := NewClient(Config{Host: "unused-direct", Port: 1, DB: 4, PoolSize: 7})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	opt := client.Options()
	if !sentinel || opt.Addr == "unused-direct:1" || opt.DB != 4 || opt.PoolSize != 7 {
		t.Fatal("Sentinel topology, database, or pool size not preserved")
	}
	t.Setenv("REDIS_SENTINEL_PASSWORD", "fallback-must-not-be-used")
	path := filepath.Join(dir, "missing")
	t.Setenv("REDIS_SENTINEL_PASSWORD_FILE", path)
	if _, _, err := NewClient(Config{}); err == nil {
		t.Fatal("explicit missing secret file was ignored")
	}
	if err := os.WriteFile(path, []byte(" \n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := NewClient(Config{}); err == nil {
		t.Fatal("explicit empty secret file was ignored")
	}
}
