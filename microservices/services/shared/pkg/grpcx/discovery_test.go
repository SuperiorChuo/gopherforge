package grpcx

import (
	"context"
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
	t.Setenv("GRPC_DNS_TARGET_CRM_SERVICE", "127.0.0.1:19081")
	addr, err = r.Resolve(context.Background(), "crm-service")
	if err != nil {
		t.Fatalf("Resolve crm-service failed: %v", err)
	}
	if addr != "dns:///127.0.0.1:19081" {
		t.Fatalf("unexpected override target: %s", addr)
	}

	// Register in disabled/dns mode is a clean no-op without talking to Consul.
	deregister, err := Register("disabled", Instance{ServiceName: "identity-service", Host: "127.0.0.1", Port: 9083})
	if err != nil {
		t.Fatalf("Register disabled failed: %v", err)
	}
	deregister()
}
