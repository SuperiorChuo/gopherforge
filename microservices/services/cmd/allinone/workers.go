package main

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"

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
	"github.com/google/uuid"
	goredis "github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
)

const (
	leaderLockKey   = "gak:allinone:workers:leader"
	leaderLeaseTTL  = 30 * time.Second
	leaderRenewTick = 10 * time.Second
)

var releaseLeaderScript = goredis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("DEL", KEYS[1])
end
return 0
`)

var renewLeaderScript = goredis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("PEXPIRE", KEYS[1], ARGV[2])
end
return 0
`)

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

// startSingletonWorkersWithLeaderElection guarantees that even when allinone-core
// runs with replicas >= 2, exactly ONE leader replica runs singleton schedulers
// (NATS audit consumer, outbox publisher, webhook worker, security detector,
// edge-cert worker, metric sampler, alert evaluator, cron jobs, gateway policy
// reconciler), with automatic failover if the leader exits.
func startSingletonWorkersWithLeaderElection(
	ctx context.Context,
	deps sharedapi.Dependencies,
	modules []string,
	natsURL string,
) func() {
	needSystem := hasModule(modules, "system")
	needAudit := hasModule(modules, "audit")
	needMonitor := hasModule(modules, "monitor")
	if !needSystem && !needAudit && !needMonitor {
		return func() {}
	}

	workerCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	instanceID := uuid.NewString()

	startSelected := func(runCtx context.Context) func() {
		var stops []func()
		if needSystem {
			stops = append(stops, systemmod.StartSingletonWorkers(runCtx, deps))
		}
		if needAudit {
			stops = append(stops, auditmod.StartSingletonWorkers(runCtx, deps, natsURL))
		}
		if needMonitor {
			stops = append(stops, monitormod.StartSingletonWorkers(runCtx, deps))
		}
		logger.Info("allinone singleton workers active (leader elected)",
			logger.String("instance_id", instanceID),
			logger.Bool("system", needSystem),
			logger.Bool("audit", needAudit),
			logger.Bool("monitor", needMonitor),
		)
		return func() {
			for i := len(stops) - 1; i >= 0; i-- {
				stops[i]()
			}
		}
	}

	// Single-node / Redis-unavailable fallback: start immediately.
	if deps.Redis == nil {
		stop := startSelected(workerCtx)
		close(done)
		return func() {
			cancel()
			stop()
		}
	}

	go func() {
		defer close(done)
		var (
			isLeader  bool
			stopLocal func()
		)
		stopAndRelease := func() {
			if stopLocal != nil {
				stopLocal()
				stopLocal = nil
			}
			if isLeader {
				relCtx, relCancel := context.WithTimeout(context.Background(), 2*time.Second)
				_, _ = releaseLeaderScript.Run(relCtx, deps.Redis, []string{leaderLockKey}, instanceID).Result()
				relCancel()
				isLeader = false
			}
		}
		defer stopAndRelease()

		tryAcquire := func() {
			ok, err := deps.Redis.SetNX(workerCtx, leaderLockKey, instanceID, leaderLeaseTTL).Result()
			if err == nil && ok {
				isLeader = true
				stopLocal = startSelected(workerCtx)
			}
		}

		tryAcquire()
		ticker := time.NewTicker(leaderRenewTick)
		defer ticker.Stop()

		for {
			select {
			case <-workerCtx.Done():
				return
			case <-ticker.C:
				if isLeader {
					res, err := renewLeaderScript.Run(workerCtx, deps.Redis, []string{leaderLockKey}, instanceID, leaderLeaseTTL.Milliseconds()).Int()
					if err != nil || res != 1 {
						logger.Warn("allinone leader lease lost, stopping singleton workers", logger.String("instance_id", instanceID))
						if stopLocal != nil {
							stopLocal()
							stopLocal = nil
						}
						isLeader = false
					}
				} else {
					tryAcquire()
				}
			}
		}
	}()

	return func() {
		cancel()
		<-done
	}
}

// startAllInOneGRPCServers binds standard internal gRPC ports (:9081 monitor,
// :9082 audit, :9083 identity) so remaining external domain services (ai/im/cc/
// crm/ticket/pay/bpm/notify) can call allinone-core via native DNS gRPC seamlessly.
func startAllInOneGRPCServers(deps sharedapi.Dependencies, modules []string) (func(), error) {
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
		go func(s *grpc.Server, l net.Listener) {
			_ = s.Serve(l)
		}(srv, lis)
		logger.Info("allinone grpc server started", logger.String("module", b.name), logger.Int("port", b.port))
	}
	return stopAll, nil
}
