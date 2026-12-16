package middleware

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	localmodel "github.com/go-admin-kit/services/system/internal/model"
)

func TestOperationLoggerKeepsTenantThroughQueue(t *testing.T) {
	router := gin.New()
	router.Use(OperationLogger())
	router.POST("/gin", func(c *gin.Context) { c.Set("tenant_id", uint(41)) })
	router.POST("/request", func(c *gin.Context) {})

	ctx, cancel := context.WithCancel(context.Background())
	recorder := &operationLogRecorderSpy{}
	done := StartOperationLogProcessor(ctx, recorder)
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/gin", nil))
	req := httptest.NewRequest(http.MethodPost, "/request", nil)
	req = req.WithContext(tenant.WithContext(req.Context(), 42))
	router.ServeHTTP(httptest.NewRecorder(), req)
	cancel()
	<-done

	if len(recorder.logs) != 2 {
		t.Fatalf("recorded %d requests, want 2", len(recorder.logs))
	}
	if first, second := recorder.logs[0].TenantID, recorder.logs[1].TenantID; first != 41 || second != 42 {
		t.Fatalf("recorded tenant IDs %d, %d, want 41, 42", first, second)
	}
}

func TestReadRequestBodyForLogLimitsPreviewAndRestoresFullBody(t *testing.T) {
	body := strings.Repeat("a", 16)
	tracked := &trackingReadCloser{reader: strings.NewReader(body)}

	logBody, restored, err := readRequestBodyForLog(tracked, 4)
	if err != nil {
		t.Fatalf("read request body for log: %v", err)
	}
	if tracked.bytesRead != 5 {
		t.Fatalf("bytes read before handler = %d, want 5", tracked.bytesRead)
	}
	if logBody != "aaaa...[truncated]" {
		t.Fatalf("logged body = %q, want truncated preview", logBody)
	}

	restoredBytes, err := io.ReadAll(restored)
	if err != nil {
		t.Fatalf("read restored body: %v", err)
	}
	if string(restoredBytes) != body {
		t.Fatalf("restored body = %q, want original body", string(restoredBytes))
	}
}

func TestFilterSensitiveFieldsMasksCurrentPassword(t *testing.T) {
	body := `{"current_password":"Secret123","totp":{"current_password":"NestedSecret1"},"code":"123456"}`

	got := filterSensitiveFields(body)
	if strings.Contains(got, "Secret123") || strings.Contains(got, "NestedSecret1") {
		t.Fatalf("filterSensitiveFields() leaked current_password: %s", got)
	}
	if !strings.Contains(got, `"current_password":"********"`) {
		t.Fatalf("filterSensitiveFields() did not mask current_password: %s", got)
	}
}

func TestGetActionScopesEdgeCertificateActions(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
		want   string
	}{
		{name: "edge export", method: "POST", path: "/api/v1/edge-certs/7/export", want: "Export Private Key"},
		{name: "edge issue", method: "POST", path: "/api/v1/edge-certs/7/issue", want: "Queue Certificate Issue"},
		{name: "unrelated export", method: "POST", path: "/api/v1/audit-logs/export", want: "Create"},
		{name: "unrelated deploy", method: "POST", path: "/api/v1/releases/7/deploy", want: "Create"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := getAction(test.method, test.path); got != test.want {
				t.Fatalf("getAction(%q, %q) = %q, want %q", test.method, test.path, got, test.want)
			}
		})
	}
}

func TestOperationLogProcessorExitsAfterContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	queue := make(chan *localmodel.OperationLog)
	recorder := &operationLogRecorderSpy{}

	done := processLogs(ctx, queue, recorder, 50*time.Millisecond)
	cancel()

	select {
	case <-done:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("processor did not exit after context cancellation")
	}
}

func TestOperationLogProcessorDrainsQueuedLogsAfterCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	queue := make(chan *localmodel.OperationLog, 2)
	queue <- &localmodel.OperationLog{Path: "/queued/1"}
	queue <- &localmodel.OperationLog{Path: "/queued/2"}
	cancel()

	recorder := &operationLogRecorderSpy{}
	done := processLogs(ctx, queue, recorder, 50*time.Millisecond)

	select {
	case <-done:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("processor did not exit while draining queued logs")
	}

	if got := recorder.count(); got != 2 {
		t.Fatalf("processed logs = %d, want 2", got)
	}
}

func TestOperationLogProcessorUsesTimeoutForRecordContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	queue := make(chan *localmodel.OperationLog, 1)
	queue <- &localmodel.OperationLog{Path: "/slow-write"}

	recorder := newBlockingOperationLogRecorder()
	done := processLogsBatched(ctx, queue, recorder, 20*time.Millisecond, operationLogBatchSize, 5*time.Millisecond)

	select {
	case <-recorder.started:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("recorder was not called")
	}

	select {
	case <-recorder.finished:
	case <-time.After(150 * time.Millisecond):
		t.Fatal("RecordContext did not finish via write timeout")
	}

	if !recorder.hadDeadline {
		t.Fatal("RecordContext context did not include a deadline")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("processor did not exit after cancel")
	}
}

type trackingReadCloser struct {
	reader    *strings.Reader
	bytesRead int
	closed    bool
}

func (r *trackingReadCloser) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	r.bytesRead += n
	return n, err
}

func (r *trackingReadCloser) Close() error {
	r.closed = true
	return nil
}

type operationLogRecorderSpy struct {
	mu   sync.Mutex
	logs []*localmodel.OperationLog
}

func (r *operationLogRecorderSpy) RecordContext(ctx context.Context, log *localmodel.OperationLog) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.logs = append(r.logs, log)
	return ctx.Err()
}

func (r *operationLogRecorderSpy) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.logs)
}

type blockingOperationLogRecorder struct {
	started     chan struct{}
	finished    chan struct{}
	hadDeadline bool
}

func newBlockingOperationLogRecorder() *blockingOperationLogRecorder {
	return &blockingOperationLogRecorder{
		started:  make(chan struct{}),
		finished: make(chan struct{}),
	}
}

func (r *blockingOperationLogRecorder) RecordContext(ctx context.Context, log *localmodel.OperationLog) error {
	if _, ok := ctx.Deadline(); ok {
		r.hadDeadline = true
	}
	close(r.started)
	<-ctx.Done()
	close(r.finished)
	return ctx.Err()
}
