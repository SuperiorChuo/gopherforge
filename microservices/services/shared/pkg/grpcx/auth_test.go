package grpcx

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	rpb "google.golang.org/grpc/reflection/grpc_reflection_v1"
	"google.golang.org/grpc/status"
)

func TestGRPCInternalTokenAuthAndHealthExemption(t *testing.T) {
	t.Setenv("GRPC_INTERNAL_TOKEN", "test-zero-trust-grpc-token")
	t.Setenv("APP_ENV", "development")

	srv := NewServer()
	hs := health.NewServer()
	hs.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(srv, hs)

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer lis.Close()
	go func() { _ = srv.Serve(lis) }()
	defer srv.Stop()

	// 1. Raw client without token: Health check is exempted, Reflection is rejected with Unauthenticated.
	rawConn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("raw client: %v", err)
	}
	defer rawConn.Close()

	if _, err := healthpb.NewHealthClient(rawConn).Check(context.Background(), &healthpb.HealthCheckRequest{}); err != nil {
		t.Fatalf("health check should bypass token auth: %v", err)
	}

	refStream, err := rpb.NewServerReflectionClient(rawConn).ServerReflectionInfo(context.Background())
	if err == nil {
		_, err = refStream.Recv()
	}
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("expected Unauthenticated without token, got: %v", err)
	}

	// 2. Wrong token -> Unauthenticated.
	wrongCtx := metadata.AppendToOutgoingContext(context.Background(), InternalTokenMetadataKey, "wrong-token")
	wrongStream, err := rpb.NewServerReflectionClient(rawConn).ServerReflectionInfo(wrongCtx)
	if err == nil {
		_, err = wrongStream.Recv()
	}
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("expected Unauthenticated with wrong token, got: %v", err)
	}

	// 3. grpcx.Dial auto-injects token -> Reflection succeeds.
	t.Setenv("GRPC_DNS_TARGET_TEST_SVC", "passthrough:///"+lis.Addr().String())
	res, err := NewResolver("disabled")
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	authedConn, err := Dial(context.Background(), res, "test-svc")
	if err != nil {
		t.Fatalf("grpcx.Dial: %v", err)
	}
	defer authedConn.Close()

	okStream, err := rpb.NewServerReflectionClient(authedConn).ServerReflectionInfo(context.Background())
	if err != nil {
		t.Fatalf("authed stream open: %v", err)
	}
	if err := okStream.Send(&rpb.ServerReflectionRequest{MessageRequest: &rpb.ServerReflectionRequest_ListServices{}}); err != nil {
		t.Fatalf("authed stream send: %v", err)
	}
	if _, err := okStream.Recv(); err != nil {
		t.Fatalf("authed stream recv failed: %v", err)
	}
}

func TestProductionDisablesReflectionByDefaultAndAuthRequiredFailsClosed(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("GRPC_REFLECTION_ENABLED", "")
	t.Setenv("GRPC_INTERNAL_TOKEN", "")
	t.Setenv("GRPC_AUTH_REQUIRED", "")

	srv := NewServer()
	if _, exists := srv.GetServiceInfo()["grpc.reflection.v1.ServerReflection"]; exists {
		t.Fatalf("expected gRPC reflection disabled in production by default")
	}

	// GRPC_AUTH_REQUIRED=1 without token must fail-closed on both server and client.
	t.Setenv("GRPC_AUTH_REQUIRED", "1")
	exited := 0
	prevExit := exitFunc
	exitFunc = func(code int) { exited = code }
	defer func() { exitFunc = prevExit }()

	if got := NewServer(); got != nil || exited != 1 {
		t.Fatalf("expected NewServer to fail-closed with exit 1 when GRPC_AUTH_REQUIRED=1 and token missing, got srv=%v exited=%d", got, exited)
	}
	res, err := NewResolver("disabled")
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	if _, err := Dial(context.Background(), res, "identity-service"); err == nil {
		t.Fatalf("expected Dial to fail-closed when GRPC_AUTH_REQUIRED=1 and token missing")
	}
}
