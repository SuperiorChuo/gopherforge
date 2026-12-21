package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"sync"
	"time"

	auditmod "github.com/go-admin-kit/services/audit/module"
	monitormod "github.com/go-admin-kit/services/monitor/module"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	"github.com/go-admin-kit/services/shared/pkg/sharedapi"
	systemmod "github.com/go-admin-kit/services/system/module"
	goredis "github.com/redis/go-redis/v9"
)

const (
	leaderLockKey   = "gak:allinone:workers:leader" // SET NX by releases predating module leadership
	leaderWarmupKey = "{gak:allinone:workers:leader}:handover"
	legacyLeaseTTL  = 30 * time.Second
	leaderRenewTick = 5 * time.Second
	// PostgreSQL's two-integer key space, scoped to this application and module.
	workerLockNamespace = 0x47414b
)

// Old instances use a UUID as owner. Keep their original key occupied while any
// new instance participates. A promoted Redis replica may lack the most recent
// write: on a missing guard, wait out the old lease before starting any workers.
var admitModuleLeaders = goredis.NewScript(`
local owner = redis.call("GET", KEYS[1])
if not owner then
 redis.call("SET", KEYS[1], "module-leaders:v1", "PX", ARGV[1])
 redis.call("SET", KEYS[2], "handover", "PX", ARGV[2])
 return 0
end
if owner ~= "module-leaders:v1" then return 0 end
redis.call("PEXPIRE", KEYS[1], ARGV[1])
return 1 - redis.call("EXISTS", KEYS[2])
`)

type workerGroup struct {
	name   string
	lockID int
	start  func(context.Context) func()
}

func startSingletonWorkersWithLeaderElection(ctx context.Context, deps sharedapi.Dependencies, modules []string, natsURL string) func() {
	groups := []workerGroup{
		{"system", 1, func(ctx context.Context) func() { return systemmod.StartSingletonWorkers(ctx, deps) }},
		{"audit", 2, func(ctx context.Context) func() { return auditmod.StartSingletonWorkers(ctx, deps, natsURL) }},
		{"monitor", 3, func(ctx context.Context) func() { return monitormod.StartSingletonWorkers(ctx, deps) }},
	}
	if deps.DB == nil || deps.Redis == nil {
		return func() {}
	}
	pool, err := deps.DB.DB()
	if err != nil {
		logger.Error("allinone workers cannot obtain database pool", logger.Err(err))
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	for _, group := range groups {
		if hasModule(modules, group.name) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				runWorkerElection(ctx, pool, deps.Redis, group, leaderRenewTick, legacyLeaseTTL)
			}()
		}
	}
	return func() {
		cancel()
		wg.Wait()
	}
}

// Independent PG sessions provide exclusivity even when Redis promotion loses
// lease writes. Never put a connection that might hold a session lock back into
// the pool: closing the physical connection also releases its advisory lock.
func discardLeaderSession(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	_ = conn.Close()
}

func claimWorkerSession(ctx context.Context, pool *sql.DB, lockID int) (*sql.Conn, error) {
	ctx = dbscope.WithCrossTenant(ctx)
	conn, err := pool.Conn(ctx)
	if err != nil {
		return nil, err
	}
	var acquired bool
	err = conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1, $2)", workerLockNamespace, lockID).Scan(&acquired)
	if err != nil {
		discardLeaderSession(conn)
		return nil, err
	}
	if !acquired {
		_ = conn.Close()
		return nil, nil
	}
	return conn, nil
}

// Start may perform I/O. Monitor the lease while the module initializes and
// wait for its cleanup before releasing the session to another replica.
func (group workerGroup) run(ctx context.Context) func() {
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		cleanup := group.start(runCtx)
		<-runCtx.Done()
		cleanup()
	}()
	return func() {
		cancel()
		<-done
	}
}

func runWorkerElection(ctx context.Context, pool *sql.DB, redis goredis.Scripter, group workerGroup, interval, legacyTTL time.Duration) {
	var session *sql.Conn
	var stop func()
	release := func() {
		if session == nil {
			return
		}
		stop()
		discardLeaderSession(session)
		session = nil
	}
	defer release()
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for ctx.Err() == nil {
		check, cancel := context.WithTimeout(ctx, 2*time.Second)
		admitted, err := admitModuleLeaders.Run(check, redis, []string{leaderLockKey, leaderWarmupKey}, (2 * legacyTTL).Milliseconds(), legacyTTL.Milliseconds()).Int()
		if err == nil && admitted == 1 {
			if session != nil {
				err = session.PingContext(check)
			} else {
				session, err = claimWorkerSession(check, pool, group.lockID)
				if session != nil {
					stop = group.run(ctx)
					logger.Info("allinone worker elected", logger.String("module", group.name))
				}
			}
		}
		cancel()
		if session != nil && (err != nil || admitted != 1) {
			logger.Warn("allinone worker leadership lost", logger.String("module", group.name), logger.Err(err))
			release()
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
