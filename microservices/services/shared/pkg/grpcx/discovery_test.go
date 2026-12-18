package grpcx

import (
	"context"
	"errors"
	"testing"
)

func TestDNSResolverMode(t *testing.T) {
	t.Setenv("GRPC_DISCOVERY_MODE", "dns")

	r, err := NewResolver("")
	if err != nil {
		t.Fatalf("NewResolver dns mode failed: %v", err)
	}
	addr, err := r.Resolve(context.Background(), "identity-service")
	if err != nil {
		t.Fatalf("Resolve identity-service failed: %v", err)
	}
	if addr != "dns:///go-admin-kit-identity:9083" {
		t.Fatalf("unexpected dns target: %s", addr)
	}

	// Prefix support for Docker Swarm tasks.<alias> multi-IP round-robin.
	t.Setenv("GRPC_DNS_PREFIX", "tasks.")
	addr, err = r.Resolve(context.Background(), "notify-service")
	if err != nil {
		t.Fatalf("Resolve notify-service failed: %v", err)
	}
	if addr != "dns:///tasks.go-admin-kit-notify:9085" {
		t.Fatalf("unexpected prefixed dns target: %s", addr)
	}

	// Explicit per-service override.
	t.Setenv("GRPC_DNS_TARGET_BPM_SERVICE", "127.0.0.1:19086")
	addr, err = r.Resolve(context.Background(), "bpm-service")
	if err != nil {
		t.Fatalf("Resolve bpm-service failed: %v", err)
	}
	if addr != "dns:///127.0.0.1:19086" {
		t.Fatalf("unexpected override target: %s", addr)
	}

	// Register in disabled/dns mode is a clean no-op without talking to Consul.
	deregister, err := Register("disabled", Instance{ServiceName: "identity-service", Host: "127.0.0.1", Port: 9083})
	if err != nil {
		t.Fatalf("Register disabled failed: %v", err)
	}
	deregister()
}

func TestDNSResolverAutoPrefix(t *testing.T) {
	t.Setenv("GRPC_DISCOVERY_MODE", "dns")
	t.Setenv("GRPC_DNS_PREFIX", "auto")

	origLookup := dnsLookupHost
	t.Cleanup(func() { dnsLookupHost = origLookup })

	r, err := NewResolver("")
	if err != nil {
		t.Fatalf("NewResolver auto mode failed: %v", err)
	}

	// When Swarm resolves tasks.<alias> to task IPs, auto selects tasks.<alias>.
	dnsLookupHost = func(_ context.Context, host string) ([]string, error) {
		if host == "tasks.go-admin-kit-identity" {
			return []string{"10.0.1.10", "10.0.1.11"}, nil
		}
		return nil, errors.New("nxdomain")
	}
	addr, err := r.Resolve(context.Background(), "identity-service")
	if err != nil {
		t.Fatalf("Resolve identity-service failed: %v", err)
	}
	if addr != "dns:///tasks.go-admin-kit-identity:9083" {
		t.Fatalf("auto mode should prefer tasks.<alias> when resolvable, got %s", addr)
	}

	// When tasks.<alias> is unresolvable (e.g. Compose / K8s / non-aliased task DNS), fall back safely to VIP/alias.
	addr, err = r.Resolve(context.Background(), "ai-service")
	if err != nil {
		t.Fatalf("Resolve ai-service failed: %v", err)
	}
	if addr != "dns:///go-admin-kit-ai:9087" {
		t.Fatalf("auto mode should fall back to alias when tasks.<alias> fails, got %s", addr)
	}

	// Explicit per-service target still takes precedence over auto probing.
	t.Setenv("GRPC_DNS_TARGET_AI_SERVICE", "tasks.gak_ai-service:9087")
	addr, err = r.Resolve(context.Background(), "ai-service")
	if err != nil {
		t.Fatalf("Resolve overridden ai-service failed: %v", err)
	}
	if addr != "dns:///tasks.gak_ai-service:9087" {
		t.Fatalf("explicit override should beat auto mode, got %s", addr)
	}
}
