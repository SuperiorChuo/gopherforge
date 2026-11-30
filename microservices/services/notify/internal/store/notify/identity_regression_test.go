package store

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	identityv1 "github.com/go-admin-kit/services/api/gen/identity/v1"
	"github.com/go-admin-kit/services/shared/pkg/grpcx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type identityRPC struct {
	identityv1.UnimplementedIdentityServiceServer
	response *identityv1.BatchUserContactsResponse
	failure  error
	calls    atomic.Int64
}

func (s *identityRPC) BatchUserContacts(_ context.Context, req *identityv1.BatchUserContactsRequest) (*identityv1.BatchUserContactsResponse, error) {
	s.calls.Add(1)
	if req.TenantId != 1 || len(req.Ids) != 1 || req.Ids[0] != 10 {
		return nil, status.Error(codes.InvalidArgument, "unexpected tenant/ids")
	}
	return s.response, s.failure
}

func TestIdentityRPCSuccessAndHTTPFallback(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		failRPC, emptyRPC, failHTTP bool
		wantHTTP                    int64
		wantAllowed                 bool
	}{
		{name: "RPC contacts", wantAllowed: true},
		{name: "RPC authoritative empty", emptyRPC: true},
		{name: "RPC unavailable HTTP success", failRPC: true, wantHTTP: 1, wantAllowed: true},
		{name: "both unavailable", failRPC: true, failHTTP: true, wantHTTP: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TLS_CA_PATH", "")
			st := newTestStore(t)
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			rpc := &identityRPC{response: &identityv1.BatchUserContactsResponse{}}
			if tc.failRPC {
				rpc.failure = status.Error(codes.Unavailable, "injected RPC outage")
			}
			if !tc.emptyRPC {
				rpc.response.Contacts = map[uint64]*identityv1.Contact{10: {Email: " rpc@example.invalid ", Phone: " 13800000001 "}}
			}
			server := grpc.NewServer()
			identityv1.RegisterIdentityServiceServer(server, rpc)
			done := make(chan struct{})
			go func() { defer close(done); _ = server.Serve(listener) }()
			t.Cleanup(func() { server.Stop(); _ = listener.Close(); <-done })
			consul := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/health/service/identity-service" {
					w.WriteHeader(404)
					return
				}
				_ = json.NewEncoder(w).Encode([]any{map[string]any{"Service": map[string]any{"Address": "127.0.0.1", "Port": listener.Addr().(*net.TCPAddr).Port}}})
			}))
			t.Cleanup(consul.Close)
			st.identityResolver, err = grpcx.NewResolver(consul.URL)
			if err != nil {
				t.Fatal(err)
			}
			st.identityPool = grpcx.NewConnPool(st.identityResolver, "identity-service")
			t.Cleanup(st.identityPool.Invalidate)
			var httpCalls atomic.Int64
			owner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				httpCalls.Add(1)
				if tc.failHTTP {
					w.WriteHeader(503)
					return
				}
				if r.Header.Get("X-Internal-Token") != "test-token" {
					w.WriteHeader(401)
					return
				}
				_, _ = w.Write([]byte(`{"contacts":{"10":{"email":" http@example.invalid ","phone":" 13800000001 "}}}`))
			}))
			t.Cleanup(owner.Close)
			st.SetIdentity(owner.URL, "test-token")
			allowed, contacts, err := st.userContacts(context.Background(), 1, []uint64{10})
			if tc.failHTTP {
				if !errors.Is(err, ErrIdentityUnavailable) {
					t.Fatalf("dependency error=%v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if allowed[10] != tc.wantAllowed || httpCalls.Load() != tc.wantHTTP || rpc.calls.Load() == 0 {
				t.Fatalf("allowed=%v HTTP=%d RPC=%d err=%v", allowed, httpCalls.Load(), rpc.calls.Load(), err)
			}
			if tc.wantAllowed {
				wantEmail := "rpc@example.invalid"
				if tc.failRPC {
					wantEmail = "http@example.invalid"
				}
				if contacts[10].Email != wantEmail || contacts[10].Phone != "13800000001" {
					t.Fatalf("contacts=%+v", contacts)
				}
			}
		})
	}
}
