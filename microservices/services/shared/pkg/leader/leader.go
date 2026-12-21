// Package leader coordinates singleton background workers across multiple
// service replicas using PostgreSQL session advisory locks (preferred) or
// Redis atomic CAS leases, with graceful single-node fallback.
package leader

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"log"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/google/uuid"
	goredis "github.com/redis/go-redis/v9"
)

const (
	// DefaultNamespace is the PostgreSQL two-int32 advisory lock namespace ("GAK").
	DefaultNamespace int32 = 0x47414b
	defaultLeaseTTL        = 30 * time.Second
	defaultRenewInterval   = 5 * time.Second
)

var (
	redisRenewScript = goredis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
  return redis.call("PEXPIRE", KEYS[1], ARGV[2])
end
return 0
`)
	redisReleaseScript = goredis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
  return redis.call("DEL", KEYS[1])
end
return 0
`)
)

// Options configures a singleton worker leader election loop.
type Options struct {
	Name          string
	Namespace     int32
	LockID        int32
	Key           string
	DB            *sql.DB
	DriverName    string
	Redis         goredis.UniversalClient
	LeaseTTL      time.Duration
	RenewInterval time.Duration
	Logger        func(format string, args ...any)
}

func (o Options) logf(format string, args ...any) {
	if o.Logger != nil {
		o.Logger(format, args...)
		return
	}
	log.Printf(format, args...)
}

func (o Options) normalized() Options {
	if o.Name == "" {
		o.Name = "singleton"
	}
	if o.Namespace == 0 {
		o.Namespace = DefaultNamespace
	}
	if o.Key == "" {
		o.Key = "gak:leader:" + o.Name
	}
	if o.LeaseTTL <= 0 {
		o.LeaseTTL = defaultLeaseTTL
	}
	if o.RenewInterval <= 0 {
		o.RenewInterval = defaultRenewInterval
	}
	if o.RenewInterval >= o.LeaseTTL {
		o.RenewInterval = o.LeaseTTL / 3
		if o.RenewInterval < 10*time.Millisecond {
			o.RenewInterval = 10 * time.Millisecond
		}
	}
	return o
}

// RunSingleton executes worker exclusively on the elected leader replica until ctx is cancelled.
// Priority:
//  1. PostgreSQL session advisory lock (when DB != nil && DriverName == "postgres" && LockID != 0)
//  2. Redis atomic CAS lease (when Redis != nil)
//  3. Direct local execution (single-node / SQLite dev & tests)
func RunSingleton(ctx context.Context, opts Options, worker func(leaderCtx context.Context)) {
	if worker == nil {
		return
	}
	opts = opts.normalized()

	if opts.DB != nil && strings.EqualFold(opts.DriverName, "postgres") && opts.LockID != 0 {
		runPostgresSingleton(ctx, opts, worker)
		return
	}
	if opts.Redis != nil {
		runRedisSingleton(ctx, opts, worker)
		return
	}
	worker(ctx)
}

// discardSession forces the physical connection closed so its session advisory lock
// is guaranteed to be released rather than returned idle to the pool.
func discardSession(conn *sql.Conn) {
	if conn == nil {
		return
	}
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	_ = conn.Close()
}

func tryAcquirePGSession(ctx context.Context, db *sql.DB, ns, lockID int32) (*sql.Conn, error) {
	ctx = dbscope.WithCrossTenant(ctx)
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	var acquired bool
	if err := conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1, $2)", ns, lockID).Scan(&acquired); err != nil {
		discardSession(conn)
		return nil, err
	}
	if !acquired {
		_ = conn.Close()
		return nil, nil
	}
	return conn, nil
}

func startWorker(parent context.Context, worker func(context.Context)) (stop func(), done <-chan struct{}) {
	runCtx, cancel := context.WithCancel(parent)
	ch := make(chan struct{})
	go func() {
		defer close(ch)
		worker(runCtx)
	}()
	return func() {
		cancel()
		<-ch
	}, ch
}

func runPostgresSingleton(ctx context.Context, opts Options, worker func(context.Context)) {
	var (
		session *sql.Conn
		stop    func()
		done    <-chan struct{}
	)
	release := func() {
		if stop != nil {
			stop()
			stop = nil
			done = nil
		}
		if session != nil {
			discardSession(session)
			session = nil
		}
	}
	defer release()

	tick := time.NewTicker(opts.RenewInterval)
	defer tick.Stop()

	for ctx.Err() == nil {
		checkCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		if session != nil {
			if err := session.PingContext(checkCtx); err != nil {
				opts.logf("leader %s: pg session lost, stepping down: %v", opts.Name, err)
				cancel()
				release()
			} else {
				cancel()
			}
		} else {
			s, err := tryAcquirePGSession(checkCtx, opts.DB, opts.Namespace, opts.LockID)
			cancel()
			if err != nil {
				opts.logf("leader %s: pg acquire error: %v", opts.Name, err)
			} else if s != nil {
				session = s
				stop, done = startWorker(ctx, worker)
				opts.logf("leader %s: elected (pg lock=%d)", opts.Name, opts.LockID)
			}
		}

		if done != nil {
			select {
			case <-ctx.Done():
				return
			case <-done:
				// Worker exited voluntarily; release lock and stop.
				release()
				return
			case <-tick.C:
			}
		} else {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}
}

func runRedisSingleton(ctx context.Context, opts Options, worker func(context.Context)) {
	owner := uuid.NewString()
	var (
		held bool
		stop func()
		done <-chan struct{}
	)
	release := func() {
		if stop != nil {
			stop()
			stop = nil
			done = nil
		}
		if held {
			held = false
			relCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_, _ = redisReleaseScript.Run(relCtx, opts.Redis, []string{opts.Key}, owner).Result()
			cancel()
		}
	}
	defer release()

	tick := time.NewTicker(opts.RenewInterval)
	defer tick.Stop()
	ttlMs := opts.LeaseTTL.Milliseconds()

	for ctx.Err() == nil {
		checkCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		if held {
			ok, err := redisRenewScript.Run(checkCtx, opts.Redis, []string{opts.Key}, owner, ttlMs).Int()
			cancel()
			if err != nil || ok != 1 {
				opts.logf("leader %s: redis lease lost (ok=%d err=%v), stepping down", opts.Name, ok, err)
				release()
			}
		} else {
			acquired, err := opts.Redis.SetNX(checkCtx, opts.Key, owner, opts.LeaseTTL).Result()
			cancel()
			if err != nil {
				opts.logf("leader %s: redis acquire error: %v", opts.Name, err)
			} else if acquired {
				held = true
				stop, done = startWorker(ctx, worker)
				opts.logf("leader %s: elected (redis key=%s)", opts.Name, opts.Key)
			}
		}

		if done != nil {
			select {
			case <-ctx.Done():
				return
			case <-done:
				release()
				return
			case <-tick.C:
			}
		} else {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}
}
