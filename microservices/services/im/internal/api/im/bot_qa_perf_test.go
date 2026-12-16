package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-admin-kit/services/im/internal/bot"
	"github.com/go-admin-kit/services/im/internal/kbclient"
	"github.com/go-admin-kit/services/im/internal/model"
	"github.com/go-admin-kit/services/im/internal/store/im"
)

type blockingTestBot struct {
	name        string
	startedCh   chan struct{}
	releaseCh   chan struct{}
	inFlight    atomic.Int32
	maxInFlight atomic.Int32
	calls       atomic.Int32
	hasDeadline atomic.Bool
	canceledCnt atomic.Int32
}

func (b *blockingTestBot) Name() string {
	if b.name != "" {
		return b.name
	}
	return "blocking-stub"
}

func (b *blockingTestBot) Complete(ctx context.Context, _ string, _ []bot.Message) (string, error) {
	if _, ok := ctx.Deadline(); ok {
		b.hasDeadline.Store(true)
	}
	cur := b.inFlight.Add(1)
	for {
		prev := b.maxInFlight.Load()
		if cur <= prev || b.maxInFlight.CompareAndSwap(prev, cur) {
			break
		}
	}
	defer b.inFlight.Add(-1)
	b.calls.Add(1)

	if b.startedCh != nil {
		select {
		case b.startedCh <- struct{}{}:
		default:
		}
	}
	select {
	case <-ctx.Done():
		b.canceledCnt.Add(1)
		return "", ctx.Err()
	case <-b.releaseCh:
		return "测试机器人回复", nil
	}
}

func TestBotAsyncWorkerBoundedConcurrencyAndSaturation(t *testing.T) {
	_, srv := newTestRouterWithServer(t)
	srv.AIEnabled = true
	srv.BotMaxConcurrent = 2
	srv.AsyncSemWait = 15 * time.Millisecond
	srv.BotWorkerTimeout = 10 * time.Second

	stub := &blockingTestBot{
		startedCh: make(chan struct{}, 10),
		releaseCh: make(chan struct{}),
	}
	srv.Bot = stub

	mkConvAndMsg := func(idx int) (*model.Conversation, *model.Message) {
		v, err := srv.Store.UpsertVisitor(1, fmt.Sprintf("bot-sem-guest-%d", idx), "")
		if err != nil {
			t.Fatal(err)
		}
		conv, err := srv.Store.CreateConversation(1, 1, v.ID, "web_widget", "{}", nil, true)
		if err != nil {
			t.Fatal(err)
		}
		msg := &model.Message{
			ConversationID: conv.ID,
			SenderType:     "visitor",
			MsgType:        "text",
			Content:        store.JSONText(map[string]any{"text": fmt.Sprintf("问题 %d", idx)}),
		}
		if err := srv.Store.CreateMessage(msg); err != nil {
			t.Fatal(err)
		}
		return conv, msg
	}

	// Launch 6 visitor messages across distinct conversations while capacity is 2.
	for i := 0; i < 6; i++ {
		conv, msg := mkConvAndMsg(i)
		srv.afterVisitorMessage(conv, msg)
	}

	// Wait for the 2 allowed workers to enter Bot.Complete.
	for i := 0; i < 2; i++ {
		select {
		case <-stub.startedCh:
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for bounded bot worker %d to start", i+1)
		}
	}
	// Give any erroneously spawned goroutine time to appear.
	time.Sleep(40 * time.Millisecond)

	if got := stub.maxInFlight.Load(); got > 2 {
		t.Fatalf("bot concurrency exceeded cap=2: maxInFlight=%d", got)
	}
	if got := stub.calls.Load(); got != 2 {
		t.Fatalf("expected exactly 2 admitted bot workers and 4 gracefully dropped, got %d calls", got)
	}
	if !stub.hasDeadline.Load() {
		t.Fatalf("expected background bot worker context to carry explicit deadline")
	}

	// Unblock active workers and verify slots are released for subsequent requests.
	close(stub.releaseCh)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && stub.inFlight.Load() > 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if stub.inFlight.Load() != 0 {
		t.Fatalf("expected in-flight bot workers to drain, still %d", stub.inFlight.Load())
	}

	convNext, msgNext := mkConvAndMsg(99)
	srv.afterVisitorMessage(convNext, msgNext)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && stub.calls.Load() < 3 {
		time.Sleep(10 * time.Millisecond)
	}
	if stub.calls.Load() != 3 {
		t.Fatalf("expected semaphore recovery after drain, got calls=%d", stub.calls.Load())
	}
}

func TestBotAsyncWorkerCancelsSupersededSameConversation(t *testing.T) {
	_, srv := newTestRouterWithServer(t)
	srv.AIEnabled = true
	srv.BotMaxConcurrent = 4
	srv.AsyncSemWait = 20 * time.Millisecond

	var mu sync.Mutex
	callIdx := 0
	firstStarted := make(chan struct{})
	firstCanceled := make(chan struct{})
	secondDone := make(chan struct{})

	srv.Bot = botClientFunc(func(ctx context.Context, _ string, _ []bot.Message) (string, error) {
		mu.Lock()
		callIdx++
		n := callIdx
		mu.Unlock()
		if n == 1 {
			close(firstStarted)
			<-ctx.Done()
			close(firstCanceled)
			return "", ctx.Err()
		}
		defer close(secondDone)
		return "最新回复", nil
	})

	v, err := srv.Store.UpsertVisitor(1, "bot-coalesce-guest", "")
	if err != nil {
		t.Fatal(err)
	}
	conv, err := srv.Store.CreateConversation(1, 1, v.ID, "web_widget", "{}", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	m1 := &model.Message{
		ConversationID: conv.ID,
		SenderType:     "visitor",
		MsgType:        "text",
		Content:        store.JSONText(map[string]any{"text": "第一句"}),
	}
	if err := srv.Store.CreateMessage(m1); err != nil {
		t.Fatal(err)
	}
	srv.afterVisitorMessage(conv, m1)
	<-firstStarted

	m2 := &model.Message{
		ConversationID: conv.ID,
		SenderType:     "visitor",
		MsgType:        "text",
		Content:        store.JSONText(map[string]any{"text": "第二句"}),
	}
	if err := srv.Store.CreateMessage(m2); err != nil {
		t.Fatal(err)
	}
	srv.afterVisitorMessage(conv, m2)

	select {
	case <-firstCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("expected superseded first bot worker context to be canceled")
	}
	select {
	case <-secondDone:
	case <-time.After(2 * time.Second):
		t.Fatal("expected second bot worker to finish")
	}

	deadline := time.Now().Add(2 * time.Second)
	var botMsgs []model.Message
	for time.Now().Before(deadline) {
		all, _ := srv.Store.ListMessages(conv.ID, 0, 20)
		botMsgs = botMsgs[:0]
		for _, m := range all {
			if m.SenderType == "bot" {
				botMsgs = append(botMsgs, m)
			}
		}
		if len(botMsgs) > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if len(botMsgs) != 1 || !strings.Contains(botMsgs[0].Content, "最新回复") {
		t.Fatalf("expected exactly 1 up-to-date bot reply (no error bubble from canceled worker), got %+v", botMsgs)
	}
}

type botClientFunc func(ctx context.Context, system string, history []bot.Message) (string, error)

func (f botClientFunc) Complete(ctx context.Context, system string, history []bot.Message) (string, error) {
	return f(ctx, system, history)
}
func (f botClientFunc) Name() string { return "func-stub" }

func TestAutoQABoundedConcurrencyAndSaturation(t *testing.T) {
	_, srv := newTestRouterWithServer(t)
	srv.QAMaxConcurrent = 2
	srv.AsyncSemWait = 15 * time.Millisecond
	srv.QAWorkerTimeout = 10 * time.Second

	var inFlight, maxInFlight, calls atomic.Int32
	startedCh := make(chan struct{}, 10)
	releaseCh := make(chan struct{})

	fakeAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer inFlight.Add(-1)
		calls.Add(1)
		select {
		case startedCh <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
			return
		case <-releaseCh:
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"data":{"content":"{\"score\":92,\"risk_level\":\"low\",\"politeness\":95,\"resolution\":90,\"compliance\":92,\"issues\":[],\"summary\":\"良好\"}","model":"qa-stub"}}`))
	}))
	defer fakeAI.Close()
	srv.KBVector = kbclient.New(fakeAI.URL, "test-qa-token")

	mkClosedConv := func(idx int) *model.Conversation {
		v, err := srv.Store.UpsertVisitor(1, fmt.Sprintf("qa-sem-guest-%d", idx), "")
		if err != nil {
			t.Fatal(err)
		}
		c, err := srv.Store.CreateConversation(1, 1, v.ID, "web_widget", "{}", nil, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, pair := range [][2]string{{"visitor", "咨询订单"}, {"agent", "已处理完成"}} {
			if err := srv.Store.CreateMessage(&model.Message{
				ConversationID: c.ID,
				SenderType:     pair[0],
				MsgType:        "text",
				Content:        store.JSONText(map[string]any{"text": pair[1]}),
			}); err != nil {
				t.Fatal(err)
			}
		}
		return c
	}

	for i := 0; i < 5; i++ {
		srv.maybeRunAutoQA(mkClosedConv(i))
	}

	for i := 0; i < 2; i++ {
		select {
		case <-startedCh:
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for bounded QA worker %d", i+1)
		}
	}
	time.Sleep(40 * time.Millisecond)

	if got := maxInFlight.Load(); got > 2 {
		t.Fatalf("QA concurrency exceeded cap=2: maxInFlight=%d", got)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("expected exactly 2 admitted QA workers and 3 dropped, got %d", got)
	}

	close(releaseCh)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && inFlight.Load() > 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if inFlight.Load() != 0 {
		t.Fatalf("expected QA workers to drain, still %d", inFlight.Load())
	}

	// Verify QA semaphore recovers after drain.
	srv.maybeRunAutoQA(mkClosedConv(99))
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && calls.Load() < 3 {
		time.Sleep(10 * time.Millisecond)
	}
	if calls.Load() != 3 {
		t.Fatalf("expected QA semaphore recovery after drain, got calls=%d", calls.Load())
	}
}

func TestVisionPayloadByteCapProtection(t *testing.T) {
	_, srv := newTestRouterWithServer(t)
	uploadDir := t.TempDir()
	srv.UploadDir = uploadDir

	pngHeader := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D}

	// 1. Small image in Storage (< 2 MiB) should encode to data URI.
	if err := srv.Storage.Save(context.Background(), "202612/small.png", bytes.NewReader(pngHeader), int64(len(pngHeader)), "image/png"); err != nil {
		t.Fatal(err)
	}
	smallURI := srv.readAttachmentDataURI(context.Background(), "/im/uploads/202612/small.png")
	if !strings.HasPrefix(smallURI, "data:image/png;base64,") {
		t.Fatalf("expected valid PNG data URI for small image, got %q", smallURI)
	}

	// 2. Oversized image (> 2 MiB) in Storage MUST be skipped and NOT fall back to UploadDir.
	oversized := make([]byte, maxBotVisionImageBytes+1024)
	copy(oversized, pngHeader)
	if err := srv.Storage.Save(context.Background(), "202612/huge.png", bytes.NewReader(oversized), int64(len(oversized)), "image/png"); err != nil {
		t.Fatal(err)
	}
	// Put a tiny file at the same key in UploadDir to prove oversized Storage object doesn't fall through.
	if err := os.MkdirAll(filepath.Join(uploadDir, "202612"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(uploadDir, "202612", "huge.png"), pngHeader, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := srv.readAttachmentDataURI(context.Background(), "/im/uploads/202612/huge.png"); got != "" {
		t.Fatalf("expected oversized storage image (>2 MiB) to be skipped without UploadDir fallback, got len=%d", len(got))
	}

	// 3. Oversized local fallback image (> 2 MiB) in UploadDir MUST be skipped.
	if err := os.WriteFile(filepath.Join(uploadDir, "202612", "local-huge.png"), oversized, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := srv.readAttachmentDataURI(context.Background(), "/im/uploads/202612/local-huge.png"); got != "" {
		t.Fatalf("expected oversized local image (>2 MiB) to be skipped, got len=%d", len(got))
	}

	// 4. Inline data:image URI exceeding cap MUST be skipped; small inline URI allowed.
	smallInline := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngHeader)
	if got := srv.readAttachmentDataURI(context.Background(), smallInline); got != smallInline {
		t.Fatalf("expected small inline data URI to be preserved")
	}
	hugeInline := "data:image/png;base64," + strings.Repeat("A", maxBotVisionDataURIBytes+128)
	if got := srv.readAttachmentDataURI(context.Background(), hugeInline); got != "" {
		t.Fatalf("expected oversized inline data URI to be rejected, got len=%d", len(got))
	}
}
