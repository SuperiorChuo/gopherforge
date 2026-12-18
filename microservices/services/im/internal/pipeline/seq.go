package pipeline

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

const (
	defaultSeqPrefix     = "gak:im:seq:"
	defaultIdemPrefix    = "gak:im:idem:"
	seqCounterTTLSeconds = 30 * 24 * 3600 // 30 days
	idemKeyTTLSeconds    = 24 * 3600      // 24 hours
	// Custom epoch: 2025-01-01T00:00:00Z.
	// Layout (52 bits total -> strictly < JavaScript Number.MAX_SAFE_INTEGER 2^53-1):
	//   [39 bits ms since epoch (~17.4 years)] [6 bits nodeID (64 nodes)] [7 bits per-ms seq (128/ms)]
	idEpochMs    int64  = 1735689600000
	nodeBits     uint   = 6
	seqBits      uint   = 7
	nodeMask     uint64 = (1 << nodeBits) - 1
	seqMask      uint64 = (1 << seqBits) - 1
	minSafeID    uint64 = 1 << 36 // disjoint from small BIGSERIAL sync IDs
)

// IDGenerator produces monotonic, JavaScript-safe (<= 52-bit) unique uint64 message IDs
// so JetStream async acks can return a permanent message ID before PostgreSQL batch commit.
type IDGenerator struct {
	mu     sync.Mutex
	nodeID uint64
	lastMs int64
	seq    uint64
}

// NewIDGenerator creates a 52-bit JS-safe monotonic ID generator for this replica.
func NewIDGenerator(nodeID uint64) *IDGenerator {
	if nodeID == 0 {
		var buf [8]byte
		if _, err := rand.Read(buf[:]); err == nil {
			nodeID = binary.LittleEndian.Uint64(buf[:]) & nodeMask
		}
	}
	return &IDGenerator{nodeID: nodeID & nodeMask}
}

// Next returns the next strictly increasing JS-safe uint64 ID.
func (g *IDGenerator) Next() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	nowMs := time.Now().UnixMilli()
	if nowMs < g.lastMs {
		nowMs = g.lastMs
	}
	if nowMs == g.lastMs {
		g.seq = (g.seq + 1) & seqMask
		if g.seq == 0 {
			for nowMs <= g.lastMs {
				time.Sleep(time.Millisecond)
				nowMs = time.Now().UnixMilli()
			}
		}
	} else {
		g.seq = 0
	}
	g.lastMs = nowMs
	elapsed := nowMs - idEpochMs
	if elapsed < 1 {
		elapsed = 1
	}
	id := (uint64(elapsed) << (nodeBits + seqBits)) | (g.nodeID << seqBits) | g.seq
	if id < minSafeID {
		id += minSafeID
	}
	return id
}

// allocSeqScript atomically checks client_msg_id idempotency and increments the conversation seq.
// KEYS[1]: seqKey, KEYS[2]: idemKey (empty string if no client_msg_id)
// ARGV[1]: hasIdem ("1"|"0"), ARGV[2]: msgID, ARGV[3]: createdAtMs, ARGV[4]: seqTTLSec, ARGV[5]: idemTTLSec
// Returns:
//   {0, existingJSON} -> replayed client_msg_id
//   {-1, ""}          -> cold seq key (caller must seed from DB MAX(seq) via SET NX and retry)
//   {1, seqStr}       -> newly allocated seq
var allocSeqScript = goredis.NewScript(`
if ARGV[1] == "1" then
  local existing = redis.call("GET", KEYS[2])
  if existing then
    return {0, existing}
  end
end
if redis.call("EXISTS", KEYS[1]) == 0 then
  return {-1, ""}
end
local seq = redis.call("INCR", KEYS[1])
redis.call("EXPIRE", KEYS[1], tonumber(ARGV[4]))
if ARGV[1] == "1" then
  local rec = '{"seq":' .. tostring(seq) .. ',"id":' .. ARGV[2] .. ',"created_at_ms":' .. ARGV[3] .. '}'
  redis.call("SET", KEYS[2], rec, "EX", tonumber(ARGV[5]))
end
return {1, tostring(seq)}
`)

type idemRecord struct {
	Seq         int64  `json:"seq"`
	ID          uint64 `json:"id"`
	CreatedAtMs int64  `json:"created_at_ms"`
}

// SeqResult is the outcome of an atomic conversation seq allocation.
type SeqResult struct {
	Seq       int64
	MsgID     uint64
	CreatedAt time.Time
	Replayed  bool
}

// SeqAllocator assigns strictly monotonic per-conversation seq numbers in Redis with
// atomic client_msg_id idempotency and automatic cold-start seeding from storage MAX(seq).
type SeqAllocator struct {
	redis      goredis.UniversalClient
	seqPrefix  string
	idemPrefix string
	idGen      *IDGenerator
}

// NewSeqAllocator constructs a Redis-backed atomic seq allocator.
func NewSeqAllocator(client goredis.UniversalClient, idGen *IDGenerator) *SeqAllocator {
	if idGen == nil {
		idGen = NewIDGenerator(0)
	}
	return &SeqAllocator{
		redis:      client,
		seqPrefix:  defaultSeqPrefix,
		idemPrefix: defaultIdemPrefix,
		idGen:      idGen,
	}
}

func (a *SeqAllocator) seqKey(convID uint64) string {
	return a.seqPrefix + strconv.FormatUint(convID, 10)
}

func (a *SeqAllocator) idemKey(convID uint64, senderType, clientMsgID string) string {
	return fmt.Sprintf("%s%d:%s:%s", a.idemPrefix, convID, senderType, clientMsgID)
}

// Allocate atomically resolves client_msg_id replay or allocates the next monotonic seq for convID.
// When the Redis seq counter is cold, seedFn is invoked to read storage MAX(seq) and seed via SET NX.
func (a *SeqAllocator) Allocate(
	ctx context.Context,
	convID uint64,
	senderType string,
	clientMsgID string,
	seedFn func(ctx context.Context, convID uint64) (int64, error),
) (SeqResult, error) {
	if a == nil || a.redis == nil {
		return SeqResult{}, errors.New("pipeline: redis seq allocator not configured")
	}
	if convID == 0 {
		return SeqResult{}, errors.New("pipeline: conversation_id is required")
	}

	clientMsgID = strings.TrimSpace(clientMsgID)
	hasIdem := "0"
	idemKey := a.seqPrefix + "noop"
	if clientMsgID != "" {
		hasIdem = "1"
		idemKey = a.idemKey(convID, senderType, clientMsgID)
	}
	seqKey := a.seqKey(convID)
	msgID := a.idGen.Next()
	now := time.Now().UTC()
	nowMs := now.UnixMilli()

	for attempt := 0; attempt < 3; attempt++ {
		rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		raw, err := allocSeqScript.Run(
			rctx,
			a.redis,
			[]string{seqKey, idemKey},
			hasIdem,
			strconv.FormatUint(msgID, 10),
			strconv.FormatInt(nowMs, 10),
			seqCounterTTLSeconds,
			idemKeyTTLSeconds,
		).Slice()
		cancel()
		if err != nil {
			return SeqResult{}, err
		}
		if len(raw) < 2 {
			return SeqResult{}, errors.New("pipeline: unexpected lua seq response")
		}
		status, _ := raw[0].(int64)
		val, _ := raw[1].(string)

		switch status {
		case 0:
			var rec idemRecord
			if err := json.Unmarshal([]byte(val), &rec); err != nil {
				return SeqResult{}, fmt.Errorf("pipeline: corrupt idem record: %w", err)
			}
			return SeqResult{
				Seq:       rec.Seq,
				MsgID:     rec.ID,
				CreatedAt: time.UnixMilli(rec.CreatedAtMs).UTC(),
				Replayed:  true,
			}, nil
		case 1:
			seq, err := strconv.ParseInt(val, 10, 64)
			if err != nil {
				return SeqResult{}, err
			}
			return SeqResult{
				Seq:       seq,
				MsgID:     msgID,
				CreatedAt: now,
				Replayed:  false,
			}, nil
		case -1:
			var baseSeq int64
			if seedFn != nil {
				seeded, serr := seedFn(ctx, convID)
				if serr != nil {
					return SeqResult{}, serr
				}
				baseSeq = seeded
			}
			sctx, scancel := context.WithTimeout(ctx, 2*time.Second)
			_, serr := a.redis.SetNX(sctx, seqKey, baseSeq, time.Duration(seqCounterTTLSeconds)*time.Second).Result()
			scancel()
			if serr != nil {
				return SeqResult{}, serr
			}
		}
	}
	return SeqResult{}, errors.New("pipeline: seq allocation exhausted retries")
}

// SeedMinimum raises the Redis seq counter if it exists and is below minSeq (used when sync fallback writes directly to DB).
func (a *SeqAllocator) SeedMinimum(ctx context.Context, convID uint64, minSeq int64) {
	if a == nil || a.redis == nil || convID == 0 || minSeq <= 0 {
		return
	}
	script := goredis.NewScript(`
local cur = tonumber(redis.call("GET", KEYS[1]) or "-1")
local target = tonumber(ARGV[1])
if cur < target then
  redis.call("SET", KEYS[1], target, "EX", tonumber(ARGV[2]))
end
return 1
`)
	rctx, cancel := context.WithTimeout(ctx, time.Second)
	_, _ = script.Run(rctx, a.redis, []string{a.seqKey(convID)}, minSeq, seqCounterTTLSeconds).Result()
	cancel()
}
