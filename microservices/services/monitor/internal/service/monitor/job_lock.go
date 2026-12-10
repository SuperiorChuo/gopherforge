package monitor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

const (
	defaultJobLockTTL = 5 * time.Minute
	defaultJobSlotTTL = 2 * time.Second
)

// jobDistributedLocker coordinates scheduled cron execution across multiple
// monitor / allinone replicas so a single cron tick never runs twice.
type jobDistributedLocker interface {
	Acquire(ctx context.Context, key string, token string, ttl time.Duration) (bool, error)
	Release(ctx context.Context, key string, token string) error
}

var jobUnlockScript = goredis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("DEL", KEYS[1])
end
return 0
`)

type redisJobLocker struct {
	client *goredis.Client
}

func newRedisJobLocker(client *goredis.Client) jobDistributedLocker {
	if client == nil {
		return nil
	}
	return &redisJobLocker{client: client}
}

func (l *redisJobLocker) Acquire(ctx context.Context, key string, token string, ttl time.Duration) (bool, error) {
	if l == nil || l.client == nil {
		return true, nil
	}
	return l.client.SetNX(ctx, key, token, ttl).Result()
}

func (l *redisJobLocker) Release(ctx context.Context, key string, token string) error {
	if l == nil || l.client == nil {
		return nil
	}
	_, err := jobUnlockScript.Run(ctx, l.client, []string{key}, token).Result()
	if err == goredis.Nil {
		return nil
	}
	return err
}

func randomJobLockToken() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("fallback-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

// SetRedis attaches a Redis client for multi-replica distributed cron locking.
// Safe to call before or after InitJobService.
func (s *JobService) SetRedis(rdb *goredis.Client) {
	if s == nil {
		return
	}
	s.setLocker(newRedisJobLocker(rdb))
}

func (s *JobService) setLocker(locker jobDistributedLocker) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.locker = locker
	s.mu.Unlock()
}

func (s *JobService) acquireScheduledLock(ctx context.Context, jobID uint, tick time.Time) (func(), bool) {
	s.mu.RLock()
	locker := s.locker
	lockTTL := s.lockTTL
	s.mu.RUnlock()

	if locker == nil || jobID == 0 {
		return func() {}, true
	}
	if lockTTL <= 0 {
		lockTTL = defaultJobLockTTL
	}

	lockCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	token := randomJobLockToken()
	// Per-second tick dedupe prevents a fast job that finishes in milliseconds
	// from running again on a sibling replica during the same cron second.
	slotKey := fmt.Sprintf("monitor:job:slot:%d:%d", jobID, tick.UTC().Unix())
	slotAcquired, err := locker.Acquire(lockCtx, slotKey, token, defaultJobSlotTTL)
	if err != nil {
		log.Printf("monitor job %d distributed slot lock error (continuing fail-open): %v", jobID, err)
		return func() {}, true
	}
	if !slotAcquired {
		return nil, false
	}

	// In-flight mutex prevents overlapping executions when a job runs longer
	// than its cron interval across replicas.
	runKey := fmt.Sprintf("monitor:job:lock:%d", jobID)
	runAcquired, err := locker.Acquire(lockCtx, runKey, token, lockTTL)
	if err != nil {
		log.Printf("monitor job %d distributed run lock error (continuing fail-open): %v", jobID, err)
		return func() {}, true
	}
	if !runAcquired {
		return nil, false
	}

	return func() {
		releaseCtx, releaseCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer releaseCancel()
		if relErr := locker.Release(releaseCtx, runKey, token); relErr != nil {
			log.Printf("monitor job %d distributed lock release error: %v", jobID, relErr)
		}
	}, true
}
