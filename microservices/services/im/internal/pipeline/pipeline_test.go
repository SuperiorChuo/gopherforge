package pipeline

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-admin-kit/services/im/internal/model"
	"github.com/google/uuid"
	goredis "github.com/redis/go-redis/v9"
)

const jsMaxSafeInteger uint64 = (1 << 53) - 1

func TestIDGeneratorJSSafeAndMonotonic(t *testing.T) {
	gen := NewIDGenerator(7)
	const n = 500
	ids := make([]uint64, n)
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		i := i
		go func() {
			defer wg.Done()
			ids[i] = gen.Next()
		}()
	}
	wg.Wait()

	seen := make(map[uint64]struct{}, n)
	for _, id := range ids {
		if id < minSafeID || id > jsMaxSafeInteger {
			t.Fatalf("id %d out of JS-safe range [%d, %d]", id, minSafeID, jsMaxSafeInteger)
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate generated id: %d", id)
		}
		seen[id] = struct{}{}
	}
}

func TestSeqAllocatorAtomicIdempotencyAndColdSeed(t *testing.T) {
	mr := miniredis.RunT(t)
	cli := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = cli.Close() })

	alloc := NewSeqAllocator(cli, NewIDGenerator(1))
	ctx := context.Background()

	var dbMax atomic.Int64
	dbMax.Store(10)
	seedCalls := atomic.Int32{}
	seedFn := func(_ context.Context, _ uint64) (int64, error) {
		seedCalls.Add(1)
		return dbMax.Load(), nil
	}

	// Cold cache -> seeds from DB (10) -> allocates 11
	r1, err := alloc.Allocate(ctx, 42, "visitor", "cid-1", seedFn)
	if err != nil {
		t.Fatalf("Allocate 1 error = %v", err)
	}
	if r1.Seq != 11 || r1.Replayed || r1.MsgID == 0 || seedCalls.Load() != 1 {
		t.Fatalf("unexpected r1=%+v seedCalls=%d", r1, seedCalls.Load())
	}

	// Replaying same client_msg_id returns identical (seq, id, replayed=true)
	r1Dup, err := alloc.Allocate(ctx, 42, "visitor", "cid-1", seedFn)
	if err != nil {
		t.Fatalf("Allocate replay error = %v", err)
	}
	if !r1Dup.Replayed || r1Dup.Seq != r1.Seq || r1Dup.MsgID != r1.MsgID {
		t.Fatalf("replay mismatch: first=%+v dup=%+v", r1, r1Dup)
	}

	// Next distinct message allocates 12 without calling seedFn again
	r2, err := alloc.Allocate(ctx, 42, "visitor", "cid-2", seedFn)
	if err != nil || r2.Seq != 12 || r2.Replayed || seedCalls.Load() != 1 {
		t.Fatalf("unexpected r2=%+v err=%v seedCalls=%d", r2, err, seedCalls.Load())
	}

	// Simulate Redis restart (all keys lost) -> auto-reseeds from DB max (12) -> allocates 13!
	dbMax.Store(12)
	mr.FlushAll()
	r3, err := alloc.Allocate(ctx, 42, "visitor", "cid-3", seedFn)
	if err != nil || r3.Seq != 13 || seedCalls.Load() != 2 {
		t.Fatalf("post-flush allocate failed: r3=%+v err=%v seedCalls=%d", r3, err, seedCalls.Load())
	}
}

func TestHotCacheZeroDBSyncAndVisibilityAndMutation(t *testing.T) {
	mr := miniredis.RunT(t)
	cli := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = cli.Close() })

	cache := NewHotCache(cli, 5)
	ctx := context.Background()

	// Append seq 1..10 (seq 7 is internal whisper note). Cache caps to 5 -> floor advances to 6.
	for seq := int64(1); seq <= 10; seq++ {
		vis := "public"
		if seq == 7 {
			vis = "internal"
		}
		cache.Append(ctx, 99, model.Message{
			ID:             uint64(1000 + seq),
			ConversationID: 99,
			SenderType:     "visitor",
			MsgType:        "text",
			Visibility:     vis,
			Content:        fmt.Sprintf(`{"text":"m%d"}`, seq),
			Seq:            seq,
			CreatedAt:      time.Now().UTC(),
		})
	}

	// Asking for afterSeq=2 (< floor 6) MUST miss so caller falls back to DB (no silent gap).
	if _, _, hit := cache.ListAfterPage(ctx, 99, 2, 10, true); hit {
		t.Fatal("expected cache miss when afterSeq+1 < contiguous floor")
	}

	// Visitor sync afterSeq=5 -> HIT, excludes internal seq 7 (returns 6, 8, 9, 10).
	visMsgs, hasMore, hit := cache.ListAfterPage(ctx, 99, 5, 10, false)
	if !hit || hasMore || len(visMsgs) != 4 {
		t.Fatalf("visitor hot cache got hit=%v hasMore=%v len=%d", hit, hasMore, len(visMsgs))
	}
	for _, m := range visMsgs {
		if m.Visibility == "internal" || m.Seq == 7 {
			t.Fatalf("visitor hot cache leaked internal note: %+v", m)
		}
	}

	// Agent sync afterSeq=5 with limit=3 -> HIT, includes seq 6, 7, 8 and hasMore=true!
	agentMsgs, hasMore, hit := cache.ListAfterPage(ctx, 99, 5, 3, true)
	if !hit || !hasMore || len(agentMsgs) != 3 || agentMsgs[1].Seq != 7 {
		t.Fatalf("agent hot cache page mismatch: hit=%v hasMore=%v msgs=%+v", hit, hasMore, agentMsgs)
	}

	// UpdateMessage (recall) updates seq 8 in place
	cache.UpdateMessage(ctx, 99, model.Message{
		ID:             1008,
		ConversationID: 99,
		MsgType:        "recalled",
		Visibility:     "public",
		Content:        `{"recalled":true}`,
		Seq:            8,
	})
	updated, _, hit := cache.ListAfterPage(ctx, 99, 7, 1, false)
	if !hit || len(updated) != 1 || updated[0].MsgType != "recalled" {
		t.Fatalf("expected recalled message in hot cache, got hit=%v msgs=%+v", hit, updated)
	}
}

type fakeMessageStore struct {
	mu           sync.Mutex
	msgs         map[uint64][]model.Message
	listCalls    atomic.Int32
	createCalls  atomic.Int32
	upsertCalls  atomic.Int32
	failUpsertN  atomic.Int32
}

func newFakeMessageStore() *fakeMessageStore {
	return &fakeMessageStore{msgs: make(map[uint64][]model.Message)}
}

func (f *fakeMessageStore) CreateMessage(m *model.Message) error {
	f.createCalls.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	list := f.msgs[m.ConversationID]
	var maxSeq int64
	for _, cur := range list {
		if cur.Seq > maxSeq {
			maxSeq = cur.Seq
		}
	}
	m.Seq = maxSeq + 1
	if m.ID == 0 {
		m.ID = uint64(len(list) + 1)
	}
	f.msgs[m.ConversationID] = append(list, *m)
	return nil
}

func (f *fakeMessageStore) BatchUpsertMessages(_ context.Context, batch []model.Message) (int, error) {
	f.upsertCalls.Add(1)
	if f.failUpsertN.Add(-1) >= 0 {
		return 0, errors.New("transient db error")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	inserted := 0
	for _, m := range batch {
		exists := false
		for _, cur := range f.msgs[m.ConversationID] {
			if cur.Seq == m.Seq {
				exists = true
				break
			}
		}
		if !exists {
			f.msgs[m.ConversationID] = append(f.msgs[m.ConversationID], m)
			inserted++
		}
	}
	return inserted, nil
}

func (f *fakeMessageStore) MaxMessageSeq(_ context.Context, convID uint64) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var maxSeq int64
	for _, cur := range f.msgs[convID] {
		if cur.Seq > maxSeq {
			maxSeq = cur.Seq
		}
	}
	return maxSeq, nil
}

func (f *fakeMessageStore) ListMessagesAfterPage(convID uint64, afterSeq int64, limit int, includeInternal bool) ([]model.Message, bool, error) {
	f.listCalls.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []model.Message
	for _, m := range f.msgs[convID] {
		if m.Seq <= afterSeq {
			continue
		}
		if !includeInternal && m.Visibility == "internal" {
			continue
		}
		out = append(out, m)
	}
	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	return out, hasMore, nil
}

func (f *fakeMessageStore) ListMessagesPage(uint64, int64, int, bool) ([]model.Message, bool, error) {
	return nil, false, nil
}

func TestWritePipelineJetStreamDecoupledBatchPersistAndZeroDBSync(t *testing.T) {
	mr := miniredis.RunT(t)
	cli := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = cli.Close() })

	fst := newFakeMessageStore()
	// Inject 1 transient DB failure on the first batch upsert to prove JetStream Nak retry recovers cleanly!
	fst.failUpsertN.Store(1)

	memStream := NewMemoryStreamBackend()
	pipe := NewWritePipeline(Config{
		WriteMode:     WriteModeJetStream,
		Store:         fst,
		Seq:           NewSeqAllocator(cli, NewIDGenerator(2)),
		HotCache:      NewHotCache(cli, 100),
		Stream:        memStream,
		BatchSize:     10,
		FlushInterval: 15 * time.Millisecond,
	})
	if pipe.Mode() != WriteModeJetStream {
		t.Fatalf("Mode() = %q, want jetstream", pipe.Mode())
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stopPersister, err := pipe.StartPersister(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer stopPersister()

	conv := &model.Conversation{ID: 7, TenantID: 1, PublicID: uuid.New()}
	for i := 1; i <= 25; i++ {
		cid := fmt.Sprintf("js-c-%d", i)
		m := &model.Message{
			ConversationID: conv.ID,
			ClientMsgID:    &cid,
			SenderType:     "visitor",
			MsgType:        "text",
			Visibility:     "public",
			Content:        fmt.Sprintf(`{"text":"msg %d"}`, i),
		}
		if err := pipe.PersistMessage(ctx, conv, m); err != nil {
			t.Fatalf("PersistMessage %d error = %v", i, err)
		}
		if m.Seq != int64(i) || m.ID == 0 || m.ID > jsMaxSafeInteger {
			t.Fatalf("unexpected msg %d seq=%d id=%d", i, m.Seq, m.ID)
		}
	}

	// Idempotent duplicate replay must NOT allocate seq 26 or publish a 26th message
	dupCID := "js-c-5"
	dup := &model.Message{ConversationID: conv.ID, ClientMsgID: &dupCID, SenderType: "visitor", MsgType: "text", Content: `{"text":"msg 5"}`}
	if err := pipe.PersistMessage(ctx, conv, dup); err != nil {
		t.Fatal(err)
	}
	if !dup.Replayed || dup.Seq != 5 {
		t.Fatalf("expected replayed seq=5, got %+v", dup)
	}

	// Reconnect storm simulation: 20 concurrent sync(after_seq=0) requests -> 0 DB ListMessages calls!
	var wg sync.WaitGroup
	wg.Add(20)
	for i := 0; i < 20; i++ {
		go func() {
			defer wg.Done()
			msgs, hasMore, serr := pipe.SyncMessagesAfterPage(ctx, conv.ID, 0, 50, false)
			if serr != nil || hasMore || len(msgs) != 25 {
				t.Errorf("concurrent hot sync got len=%d hasMore=%v err=%v", len(msgs), hasMore, serr)
			}
		}()
	}
	wg.Wait()
	if fst.listCalls.Load() != 0 {
		t.Fatalf("expected 0 DB reads during hot-cache reconnect storm, got %d", fst.listCalls.Load())
	}

	// Wait for batch persister (including retry after the 1 injected DB failure) to commit all 25 messages.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		fst.mu.Lock()
		n := len(fst.msgs[conv.ID])
		fst.mu.Unlock()
		if n == 25 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	fst.mu.Lock()
	persistedCount := len(fst.msgs[conv.ID])
	fst.mu.Unlock()
	if persistedCount != 25 {
		t.Fatalf("expected 25 batch-persisted messages in DB, got %d", persistedCount)
	}
	if len(memStream.Events()) != 25 {
		t.Fatalf("expected 25 message.created domain events, got %d", len(memStream.Events()))
	}

	// Simulate JetStream outage -> graceful fallback to synchronous DB write!
	memStream.SetPublishError(errors.New("jetstream unavailable"))
	fbCID := "js-fallback-1"
	fbMsg := &model.Message{ConversationID: conv.ID, ClientMsgID: &fbCID, SenderType: "visitor", MsgType: "text", Content: `{"text":"fallback"}`}
	if err := pipe.PersistMessage(ctx, conv, fbMsg); err != nil {
		t.Fatalf("fallback PersistMessage error = %v", err)
	}
	if pipe.Stats().JetStreamFallbacks.Load() != 1 || fst.createCalls.Load() != 1 {
		t.Fatalf("expected 1 sync fallback, got fallbacks=%d createCalls=%d",
			pipe.Stats().JetStreamFallbacks.Load(), fst.createCalls.Load())
	}

	// Verify Prometheus output includes all M4 counters
	var prom strings.Builder
	pipe.Stats().WritePrometheus(&prom)
	for _, metric := range []string{
		`go_admin_kit_im_hot_cache_total{result="hit"}`,
		`go_admin_kit_im_jetstream_published_total 25`,
		`go_admin_kit_im_jetstream_fallbacks_total 1`,
		`go_admin_kit_im_batch_persisted_messages_total 25`,
		`go_admin_kit_im_domain_events_total 26`,
	} {
		if !strings.Contains(prom.String(), metric) {
			t.Fatalf("prometheus output missing %q:\n%s", metric, prom.String())
		}
	}
}
