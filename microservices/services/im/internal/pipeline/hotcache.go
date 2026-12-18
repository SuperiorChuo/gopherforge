package pipeline

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/go-admin-kit/services/im/internal/model"
	goredis "github.com/redis/go-redis/v9"
)

const (
	defaultHotCachePrefix = "gak:im:recent:"
	defaultHotFloorPrefix = "gak:im:recent:floor:"
	defaultHotMaxItems    = 100
	defaultHotTTLSeconds  = 24 * 3600
)

// hotAppendScript inserts/replaces a message at score=seq, caps the ZSET to maxItems,
// maintains a contiguous lower-bound floor seq so sync never serves a gapped cache, and refreshes TTL.
// KEYS[1]: zset key, KEYS[2]: floor key
// ARGV[1]: seq, ARGV[2]: msgJSON, ARGV[3]: maxItems, ARGV[4]: ttlSeconds
var hotAppendScript = goredis.NewScript(`
local seq = tonumber(ARGV[1])
local maxItems = tonumber(ARGV[3])
local ttl = tonumber(ARGV[4])
redis.call("ZREMRANGEBYSCORE", KEYS[1], seq, seq)
redis.call("ZADD", KEYS[1], seq, ARGV[2])
local count = redis.call("ZCARD", KEYS[1])
if count > maxItems then
  redis.call("ZREMRANGEBYRANK", KEYS[1], 0, count - maxItems - 1)
  local first = redis.call("ZRANGE", KEYS[1], 0, 0, "WITHSCORES")
  if #first >= 2 then
    redis.call("SET", KEYS[2], first[2], "EX", ttl)
  end
elseif redis.call("EXISTS", KEYS[2]) == 0 and seq == 1 then
  redis.call("SET", KEYS[2], "1", "EX", ttl)
end
redis.call("EXPIRE", KEYS[1], ttl)
if redis.call("EXISTS", KEYS[2]) == 1 then
  redis.call("EXPIRE", KEYS[2], ttl)
end
return count
`)

// hotUpdateIfPresentScript updates an already-cached message in place (e.g. recall/feedback)
// without fabricating a partial cache when the conversation is cold.
var hotUpdateIfPresentScript = goredis.NewScript(`
if redis.call("EXISTS", KEYS[1]) == 0 then
  return 0
end
local seq = tonumber(ARGV[1])
if redis.call("ZCOUNT", KEYS[1], seq, seq) == 0 then
  return 0
end
redis.call("ZREMRANGEBYSCORE", KEYS[1], seq, seq)
redis.call("ZADD", KEYS[1], seq, ARGV[2])
redis.call("EXPIRE", KEYS[1], tonumber(ARGV[3]))
return 1
`)

// HotCache stores the latest N messages per conversation in Redis to absorb
// reconnect-storm sync(after_seq) traffic without hitting PostgreSQL.
type HotCache struct {
	redis       goredis.UniversalClient
	prefix      string
	floorPrefix string
	maxItems    int
	ttlSeconds  int
}

// NewHotCache constructs a Redis recent-message cache (nil client -> safe no-op).
func NewHotCache(client goredis.UniversalClient, maxItems int) *HotCache {
	if maxItems <= 0 {
		maxItems = defaultHotMaxItems
	}
	return &HotCache{
		redis:       client,
		prefix:      defaultHotCachePrefix,
		floorPrefix: defaultHotFloorPrefix,
		maxItems:    maxItems,
		ttlSeconds:  defaultHotTTLSeconds,
	}
}

// Enabled reports whether a Redis client is attached.
func (c *HotCache) Enabled() bool {
	return c != nil && c.redis != nil
}

func (c *HotCache) zkey(convID uint64) string {
	return c.prefix + strconv.FormatUint(convID, 10)
}

func (c *HotCache) fkey(convID uint64) string {
	return c.floorPrefix + strconv.FormatUint(convID, 10)
}

// Append adds a newly persisted/sequenced message into the conversation's recent-message ZSET.
func (c *HotCache) Append(ctx context.Context, convID uint64, msg model.Message) {
	if !c.Enabled() || convID == 0 || msg.Seq <= 0 {
		return
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		return
	}
	rctx, cancel := context.WithTimeout(ctx, time.Second)
	_, _ = hotAppendScript.Run(
		rctx,
		c.redis,
		[]string{c.zkey(convID), c.fkey(convID)},
		msg.Seq,
		string(raw),
		c.maxItems,
		c.ttlSeconds,
	).Result()
	cancel()
}

// Warm seeds the recent-message cache after a cold DB read covering [completeFromSeq .. latest].
// Only warm when the fetched batch includes internal messages (full contiguous seq stream)
// so agent syncs never miss internal notes cached by a visitor read!
func (c *HotCache) Warm(ctx context.Context, convID uint64, msgs []model.Message, completeFromSeq int64) {
	if !c.Enabled() || convID == 0 || completeFromSeq <= 0 {
		return
	}
	zkey := c.zkey(convID)
	fkey := c.fkey(convID)
	rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	pipe := c.redis.Pipeline()
	for _, m := range msgs {
		if m.Seq <= 0 {
			continue
		}
		raw, err := json.Marshal(m)
		if err != nil {
			continue
		}
		pipe.ZRemRangeByScore(rctx, zkey, strconv.FormatInt(m.Seq, 10), strconv.FormatInt(m.Seq, 10))
		pipe.ZAdd(rctx, zkey, goredis.Z{Score: float64(m.Seq), Member: string(raw)})
	}
	// Trim oldest if exceeding maxItems and set contiguous floor.
	floor := completeFromSeq
	if len(msgs) > c.maxItems {
		floor = msgs[len(msgs)-c.maxItems].Seq
		pipe.ZRemRangeByRank(rctx, zkey, 0, int64(len(msgs)-c.maxItems-1))
	}
	ttl := time.Duration(c.ttlSeconds) * time.Second
	pipe.Set(rctx, fkey, strconv.FormatInt(floor, 10), ttl)
	pipe.Expire(rctx, zkey, ttl)
	_, _ = pipe.Exec(rctx)
}

// UpdateMessage refreshes an already-cached message in place (used for recall and feedback).
func (c *HotCache) UpdateMessage(ctx context.Context, convID uint64, msg model.Message) {
	if !c.Enabled() || convID == 0 || msg.Seq <= 0 {
		return
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		return
	}
	rctx, cancel := context.WithTimeout(ctx, time.Second)
	_, _ = hotUpdateIfPresentScript.Run(
		rctx,
		c.redis,
		[]string{c.zkey(convID)},
		msg.Seq,
		string(raw),
		c.ttlSeconds,
	).Result()
	cancel()
}

// ListAfterPage tries to serve sync(after_seq, limit) purely from Redis.
// Returns hit=false whenever the cache is cold or afterSeq+1 falls before the cached contiguous floor.
func (c *HotCache) ListAfterPage(
	ctx context.Context,
	convID uint64,
	afterSeq int64,
	limit int,
	includeInternal bool,
) ([]model.Message, bool, bool) {
	if !c.Enabled() || convID == 0 {
		return nil, false, false
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()

	floorStr, err := c.redis.Get(rctx, c.fkey(convID)).Result()
	if err != nil {
		return nil, false, false
	}
	floor, err := strconv.ParseInt(strings.TrimSpace(floorStr), 10, 64)
	if err != nil || floor <= 0 {
		return nil, false, false
	}
	// If the client needs messages strictly older than our contiguous floor, fall back to DB.
	if afterSeq+1 < floor {
		return nil, false, false
	}

	minBound := "(" + strconv.FormatInt(afterSeq, 10)
	rawItems, err := c.redis.ZRangeByScore(rctx, c.zkey(convID), &goredis.ZRangeBy{
		Min: minBound,
		Max: "+inf",
	}).Result()
	if err != nil {
		return nil, false, false
	}

	out := make([]model.Message, 0, min(limit, len(rawItems)))
	hasMore := false
	for _, item := range rawItems {
		var m model.Message
		if err := json.Unmarshal([]byte(item), &m); err != nil {
			// Corrupt entry -> force safe DB fallback
			return nil, false, false
		}
		if !includeInternal && m.Visibility == "internal" {
			continue
		}
		if len(out) >= limit {
			hasMore = true
			break
		}
		out = append(out, m)
	}
	return out, hasMore, true
}
