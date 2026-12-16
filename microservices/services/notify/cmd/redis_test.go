package main

import "testing"

func TestNotifyRedisWithoutStandaloneHost(t *testing.T) {
	for _, key := range []string{"REDIS_HOST", "REDIS_PORT", "REDIS_SENTINEL_ADDRS", "REDIS_SENTINEL_MASTER", "REDIS_SENTINEL_PASSWORD", "REDIS_SENTINEL_USERNAME", "REDIS_SENTINEL_ADDRS_FILE", "REDIS_SENTINEL_MASTER_FILE", "REDIS_SENTINEL_PASSWORD_FILE", "REDIS_SENTINEL_USERNAME_FILE"} {
		t.Setenv(key, "")
	}
	client, sentinel, err := newRealtimeRedisClient()
	if client != nil || sentinel || err != nil {
		t.Fatalf("unconfigured optional Redis: client=%v error=%v", client, err)
	}
	t.Setenv("REDIS_SENTINEL_ADDRS", "sentinel:26379")
	if _, _, err := newRealtimeRedisClient(); err == nil {
		t.Fatal("notify ignored incomplete Sentinel config")
	}
	t.Setenv("REDIS_SENTINEL_MASTER", "test-master")
	t.Setenv("REDIS_SENTINEL_PASSWORD", "sentinel-test")
	t.Setenv("REDIS_SENTINEL_USERNAME", "gak-discovery")
	t.Setenv("REDIS_DB", "4")
	client, sentinel, err = newRealtimeRedisClient()
	if err != nil || !sentinel || client == nil {
		t.Fatalf("notify skipped Sentinel without a standalone host: %v", err)
	}
	defer client.Close()
	if client.Options().DB != 4 {
		t.Fatalf("Redis DB=%d, want 4", client.Options().DB)
	}
}
