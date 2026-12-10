package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	localmodel "github.com/go-admin-kit/services/monitor/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"
)

type memoryJobLocker struct {
	mu      sync.Mutex
	entries map[string]memoryLockEntry
}

type memoryLockEntry struct {
	token     string
	expiresAt time.Time
}

func newMemoryJobLocker() *memoryJobLocker {
	return &memoryJobLocker{entries: map[string]memoryLockEntry{}}
}

func (l *memoryJobLocker) Acquire(_ context.Context, key, token string, ttl time.Duration) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if existing, ok := l.entries[key]; ok && existing.expiresAt.After(now) {
		return false, nil
	}
	l.entries[key] = memoryLockEntry{token: token, expiresAt: now.Add(ttl)}
	return true, nil
}

func (l *memoryJobLocker) Release(_ context.Context, key, token string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if existing, ok := l.entries[key]; ok && existing.token == token {
		delete(l.entries, key)
	}
	return nil
}

func TestDistributedLockPreventsDuplicateExecutionAcrossReplicas(t *testing.T) {
	locker := newMemoryJobLocker()
	daoA := &fakeJobDAO{}
	daoB := &fakeJobDAO{}

	svcA := &JobService{dao: daoA, locker: locker, lockTTL: 30 * time.Second}
	svcB := &JobService{dao: daoB, locker: locker, lockTTL: 30 * time.Second}

	job := localmodel.ScheduledJob{
		ID:           77,
		Name:         "health-sync",
		InvokeTarget: "HealthCheck",
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		svcA.runTaskContext(context.Background(), job, "scheduled")
	}()
	go func() {
		defer wg.Done()
		svcB.runTaskContext(context.Background(), job, "scheduled")
	}()
	wg.Wait()

	totalLogs := len(daoA.logs[77]) + len(daoB.logs[77])
	if totalLogs != 1 {
		t.Fatalf("total scheduled executions across 2 replicas = %d, want 1", totalLogs)
	}

	// Manual trigger is not blocked by the per-second scheduled slot lock.
	svcB.runTaskContext(context.Background(), job, "manual")
	if len(daoA.logs[77])+len(daoB.logs[77]) != 2 {
		t.Fatalf("manual trigger did not execute alongside scheduled slot lock")
	}
}

func TestDistributedLockBlocksOverlappingLongRunningJob(t *testing.T) {
	locker := newMemoryJobLocker()
	started := make(chan struct{}, 1)
	release := make(chan struct{})

	daoA := &fakeJobDAO{cleanupStarted: started, cleanupContinue: release}
	daoB := &fakeJobDAO{}
	svcA := &JobService{dao: daoA, locker: locker, lockTTL: 30 * time.Second}
	svcB := &JobService{dao: daoB, locker: locker, lockTTL: 30 * time.Second}

	job := localmodel.ScheduledJob{
		ID:           88,
		Name:         "slow-cleanup",
		InvokeTarget: "CleanExpiredLogs",
	}

	doneA := make(chan struct{})
	go func() {
		defer close(doneA)
		svcA.runTaskContext(context.Background(), job, "scheduled")
	}()

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("replica A did not start job")
	}

	// Simulate next cron tick while replica A still holds the in-flight lock.
	if _, acquired := svcB.acquireScheduledLock(context.Background(), job.ID, time.Now().Add(5*time.Second)); acquired {
		t.Fatal("replica B unexpectedly acquired in-flight lock while replica A is running")
	}

	close(release)
	<-doneA

	// After replica A finishes and releases the lock, replica B can acquire on a new tick.
	unlockB, acquired := svcB.acquireScheduledLock(context.Background(), job.ID, time.Now().Add(10*time.Second))
	if !acquired {
		t.Fatal("replica B failed to acquire lock after replica A finished")
	}
	unlockB()
}

func TestValidateInvokeTargetWebhookPolicyAndSSRF(t *testing.T) {
	strict := webhookx.Policy{AllowHTTP: false, AllowPrivate: false}

	for _, valid := range []string{
		"https://hooks.example.com/cron",
		"webhook:POST:https://hooks.example.com/cron",
		"webhook:GET:https://api.example.com/ping",
		"webhook:https://hooks.example.com/default-post",
	} {
		if err := validateInvokeTargetWithPolicy(valid, strict); err != nil {
			t.Errorf("valid webhook target %q rejected: %v", valid, err)
		}
	}

	// Plain HTTP rejected under strict policy.
	if err := validateInvokeTargetWithPolicy("http://hooks.example.com/cron", strict); !errors.Is(err, ErrInvalidWebhookTarget) {
		t.Fatalf("http target err = %v, want ErrInvalidWebhookTarget", err)
	}

	// Private/loopback/metadata addresses rejected under strict policy.
	for _, unsafe := range []string{
		"https://127.0.0.1/hook",
		"https://169.254.169.254/latest/meta-data/",
		"https://10.0.0.1/internal",
		"https://localhost/admin",
		"webhook:POST:https://192.168.1.10/run",
	} {
		if err := validateInvokeTargetWithPolicy(unsafe, strict); !errors.Is(err, ErrUnsafeWebhookTarget) {
			t.Errorf("unsafe target %q err = %v, want ErrUnsafeWebhookTarget", unsafe, err)
		}
	}

	// Unsupported method rejected.
	if err := validateInvokeTargetWithPolicy("webhook:TRACE:https://hooks.example.com/x", strict); !errors.Is(err, ErrInvalidWebhookTarget) {
		t.Fatalf("invalid method err = %v, want ErrInvalidWebhookTarget", err)
	}
}

func TestJobServiceExecutesWebhookTargets(t *testing.T) {
	const secret = "cron-webhook-secret"
	var (
		hits       atomic.Int32
		lastMethod string
		lastSig    string
		lastTS     string
		lastBody   []byte
		mu         sync.Mutex
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		lastMethod = r.Method
		lastSig = r.Header.Get("X-GopherForge-Signature")
		lastTS = r.Header.Get("X-GopherForge-Timestamp")
		lastBody = body
		mu.Unlock()

		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("upstream down"))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("accepted"))
	}))
	defer srv.Close()

	dao := &fakeJobDAO{}
	allowLocal := webhookx.Policy{AllowHTTP: true, AllowPrivate: true}
	svc := &JobService{
		dao:           dao,
		webhookPolicy: &allowLocal,
		webhookSecret: secret,
	}

	// 1. POST webhook target with HMAC signature.
	postJob := localmodel.ScheduledJob{
		ID:             101,
		Name:           "billing-sync",
		GroupName:      "ops",
		CronExpression: "0 0 * * * *",
		InvokeTarget:   "webhook:POST:" + srv.URL + "/sync",
	}
	if err := svc.CreateJobContext(context.Background(), &postJob); err != nil {
		t.Fatalf("CreateJobContext(webhook) error = %v", err)
	}
	svc.runTaskContext(context.Background(), postJob, "scheduled")

	if hits.Load() != 1 {
		t.Fatalf("webhook hits = %d, want 1", hits.Load())
	}
	if len(dao.logs[101]) != 1 || dao.logs[101][0].Status != 1 {
		t.Fatalf("expected successful job log, got %+v", dao.logs[101])
	}
	if !strings.Contains(dao.logs[101][0].Message, "HTTP 200 POST") || !strings.Contains(dao.logs[101][0].Message, "accepted") {
		t.Fatalf("unexpected log message: %q", dao.logs[101][0].Message)
	}

	mu.Lock()
	ts, _ := strconv.ParseInt(lastTS, 10, 64)
	if !webhookx.Verify([]byte(secret), ts, lastBody, lastSig) {
		t.Fatalf("HMAC signature verification failed: sig=%q ts=%q body=%s", lastSig, lastTS, string(lastBody))
	}
	var payload map[string]any
	if err := json.Unmarshal(lastBody, &payload); err != nil {
		t.Fatalf("unmarshal webhook payload: %v", err)
	}
	if lastMethod != http.MethodPost || payload["job_name"] != "billing-sync" || payload["trigger"] != "scheduled" {
		t.Fatalf("unexpected webhook request: method=%s payload=%+v", lastMethod, payload)
	}
	mu.Unlock()

	// 2. Non-2xx webhook response records failure.
	failJob := localmodel.ScheduledJob{
		ID:           102,
		Name:         "broken-hook",
		InvokeTarget: "webhook:GET:" + srv.URL + "/fail",
	}
	svc.runTaskContext(context.Background(), failJob, "manual")
	if len(dao.logs[102]) != 1 || dao.logs[102][0].Status != 0 {
		t.Fatalf("expected failed job log, got %+v", dao.logs[102])
	}
	if !strings.Contains(dao.logs[102][0].Message, "HTTP 502") {
		t.Fatalf("expected HTTP 502 in failure log, got %q", dao.logs[102][0].Message)
	}
}
