package main

import (
	"context"
	"fmt"
	"net"
	"sync"

	auditmod "github.com/go-admin-kit/services/audit/module"
	authmod "github.com/go-admin-kit/services/auth/module"
	filemod "github.com/go-admin-kit/services/file/module"
	identitymod "github.com/go-admin-kit/services/identity/module"
	monitormod "github.com/go-admin-kit/services/monitor/module"
	"github.com/go-admin-kit/services/shared/pkg/bootstrap"
	"github.com/go-admin-kit/services/shared/pkg/grpcx"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
	systemmod "github.com/go-admin-kit/services/system/module"
	"google.golang.org/grpc"
)

func hasModule(modules []string, target string) bool {
	for _, m := range modules {
		if m == target {
			return true
		}
	}
	return false
}

// startPerReplicaWorkers starts stateless/per-replica listeners (Redis->WS bridge,
// operation-log processors, cache invalidation subscribers) on every allinone replica.
func startPerReplicaWorkers(ctx context.Context, deps sharedapi.Dependencies, modules []string) func() {
	var cleanups []func()
	if hasModule(modules, "auth") {
		cleanups = append(cleanups, authmod.StartWorkers(ctx, deps))
	}
	if hasModule(modules, "identity") {
		cleanups = append(cleanups, identitymod.StartWorkers(ctx, deps))
	}
	if hasModule(modules, "system") {
		cleanups = append(cleanups, systemmod.StartWorkers(ctx, deps))
	}
	if hasModule(modules, "audit") {
		cleanups = append(cleanups, auditmod.StartWorkers(ctx, deps))
	}
	if hasModule(modules, "file") {
		cleanups = append(cleanups, filemod.StartWorkers(ctx, deps))
	}
	if hasModule(modules, "monitor") {
		cleanups = append(cleanups, monitormod.StartWorkers(ctx, deps))
	}
	return func() {
		for i := len(cleanups) - 1; i >= 0; i-- {
			cleanups[i]()
		}
	}
}

// startAllInOneGRPCServers binds standard internal gRPC ports (:9081 monitor,
// :9082 audit, :9083 identity) so remaining external domain services (ai/im/cc/
// crm/ticket/pay/bpm/notify) can call allinone-core via native DNS gRPC seamlessly.
func startAllInOneGRPCServers(deps sharedapi.Dependencies, modules []string, ready *replicaReadiness) (func(), error) {
	type grpcBinding struct {
		name     string
		port     int
		register func(*grpc.Server)
	}
	var bindings []grpcBinding
	if hasModule(modules, "monitor") {
		bindings = append(bindings, grpcBinding{
			name:     "monitor",
			port:     bootstrap.EnvInt("ALLINONE_GRPC_MONITOR_PORT", 9081),
			register: func(s *grpc.Server) { monitormod.RegisterGRPC(s) },
		})
	}
	if hasModule(modules, "audit") && deps.DB != nil {
		bindings = append(bindings, grpcBinding{
			name:     "audit",
			port:     bootstrap.EnvInt("ALLINONE_GRPC_AUDIT_PORT", 9082),
			register: func(s *grpc.Server) { auditmod.RegisterGRPC(s, deps.DB) },
		})
	}
	if hasModule(modules, "identity") && deps.DB != nil {
		bindings = append(bindings, grpcBinding{
			name:     "identity",
			port:     bootstrap.EnvInt("ALLINONE_GRPC_IDENTITY_PORT", 9083),
			register: func(s *grpc.Server) { identitymod.RegisterGRPC(s, deps.DB) },
		})
	}

	var servers []*grpc.Server
	var mu sync.Mutex
	stopAll := func() {
		mu.Lock()
		defer mu.Unlock()
		for _, srv := range servers {
			srv.GracefulStop()
		}
		servers = nil
	}

	for _, b := range bindings {
		if b.port <= 0 {
			continue
		}
		lis, err := net.Listen("tcp", fmt.Sprintf(":%d", b.port))
		if err != nil {
			stopAll()
			return nil, fmt.Errorf("allinone grpc listen %s(:%d): %w", b.name, b.port, err)
		}
		srv := grpcx.NewServer()
		b.register(srv)
		mu.Lock()
		servers = append(servers, srv)
		mu.Unlock()
		ready.startingRPC.Add(1)
		go serveInternalGRPC(srv, lis, b.name, ready)
		logger.Info("allinone grpc server started", logger.String("module", b.name), logger.Int("port", b.port))
	}
	return stopAll, nil
}

// Once Serve returns this binding cannot accept new RPCs. On a running replica,
// report the lost listener even if its HTTP port and data dependencies are healthy.
func serveInternalGRPC(srv *grpc.Server, lis net.Listener, name string, ready *replicaReadiness) {
	err := srv.Serve(&grpcListener{Listener: lis, firstAccept: sync.OnceFunc(func() { ready.startingRPC.Add(-1) })})
	ready.listenerFailed.Store(true)
	if err != nil {
		logger.Error("allinone grpc listener stopped", logger.String("module", name), logger.Err(err))
	}
}

type grpcListener struct {
	net.Listener
	firstAccept func()
}

func (l *grpcListener) Accept() (net.Conn, error) {
	l.firstAccept()
	return l.Listener.Accept()
}
