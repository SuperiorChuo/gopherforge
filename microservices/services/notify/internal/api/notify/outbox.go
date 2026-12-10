package api

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-admin-kit/services/notify/internal/channel"
	"github.com/go-admin-kit/services/notify/internal/model"
	"github.com/go-admin-kit/services/notify/internal/store/notify"
)

// Outbox 把 email/sms/voice 外发从请求路径摘下来，持久化到 notify_outbox_jobs 后
// 由固定 worker 池异步抢单投递：
//   - 持久化防丢：入队先批量落库，突发流量不丢任务，进程重启/崩溃自动恢复补发。
//   - 精准重试：多渠道部分失败时，仅对失败渠道做指数退避重试，避免成功渠道重复发。
//   - 多副本安全：PG 下采用 FOR UPDATE SKIP LOCKED + 悲观续租防双发。
//   - 优雅停机：Shutdown 拒收新任务、排空已到期任务并等待 in-flight 投递完成。
type Outbox struct {
	store        *store.Store
	dispatcher   *channel.Dispatcher
	jobs         chan outboxJob // 仅无 store 的纯内存单测兜底
	wake         chan struct{}
	draining     chan struct{}
	done         chan struct{}
	wg           sync.WaitGroup
	timeout      time.Duration
	pollInterval time.Duration
	lease        time.Duration
	maxAttempts  int

	closeOnce sync.Once
	queueMu   sync.RWMutex // serialize close against the entire check-and-persist/send
	closed    bool         // guarded by queueMu

	enqueued atomic.Uint64
	dropped  atomic.Uint64
	sent     atomic.Uint64
}

// outboxJob 是一个收件人的外发任务（渲染结果整批共享，逐人只带联系方式）。
type outboxJob struct {
	tenantID  uint64
	userID    uint64
	messageID uint64
	code      string
	refType   string
	refID     string
	channels  []string
	contact   channel.Contact
	payload   channel.Payload
}

// OutboxOptions 控制并发、轮询与重试；零值走缺省。
type OutboxOptions struct {
	Workers      int
	QueueSize    int // 保留字段向后兼容（持久化模式下不再受内存队列上限丢弃）
	Timeout      time.Duration
	PollInterval time.Duration
	Lease        time.Duration
	MaxAttempts  int
}

const (
	defaultOutboxWorkers      = 8
	defaultOutboxBatchSize    = 16
	defaultOutboxTimeout      = 20 * time.Second
	defaultOutboxPollInterval = 10 * time.Second
	maxOutboxPollInterval     = 30 * time.Second
	defaultOutboxMaxAttempts  = 5
)

func filterExternalChannels(chs []string) []string {
	out := make([]string, 0, len(chs))
	for _, c := range chs {
		name := strings.ToLower(strings.TrimSpace(c))
		switch name {
		case "email", "sms", "voice", "feishu", "wecom", "dingtalk", "slack", "webhook":
			out = append(out, name)
		}
	}
	return out
}

// NewOutbox 启动持久化外发 worker 池。store 或 dispatcher 为 nil 时返回 nil（外发关闭）。
func NewOutbox(st *store.Store, disp *channel.Dispatcher, opts OutboxOptions) *Outbox {
	if st == nil || disp == nil {
		return nil
	}
	workers := opts.Workers
	if workers <= 0 {
		workers = defaultOutboxWorkers
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultOutboxTimeout
	}
	pollInterval := opts.PollInterval
	if pollInterval <= 0 {
		pollInterval = defaultOutboxPollInterval
	}
	lease := opts.Lease
	if lease <= 0 {
		lease = timeout * 3
		if lease < time.Minute {
			lease = time.Minute
		}
	}
	maxAttempts := opts.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = defaultOutboxMaxAttempts
	}

	o := &Outbox{
		store:        st,
		dispatcher:   disp,
		wake:         make(chan struct{}, 1),
		draining:     make(chan struct{}),
		timeout:      timeout,
		pollInterval: pollInterval,
		lease:        lease,
		maxAttempts:  maxAttempts,
	}
	o.wg.Add(workers + 1)
	for i := 0; i < workers; i++ {
		go o.worker()
	}
	go o.poller()
	log.Printf("notify durable outbox: %d workers, poll %s, timeout %s, max_attempts %d",
		workers, pollInterval, timeout, maxAttempts)
	return o
}

func (o *Outbox) signalWake() {
	if o == nil || o.wake == nil {
		return
	}
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

// Wake nudges an idle outbox worker immediately (used after DLQ replay).
func (o *Outbox) Wake() {
	o.signalWake()
}

func (o *Outbox) toModel(job outboxJob, extChs []string, now time.Time) (model.OutboxJob, error) {
	raw, err := json.Marshal(job.payload)
	if err != nil {
		return model.OutboxJob{}, err
	}
	maxAttempts := o.maxAttempts
	if maxAttempts <= 0 {
		maxAttempts = defaultOutboxMaxAttempts
	}
	return model.OutboxJob{
		TenantID:     job.tenantID,
		UserID:       job.userID,
		MessageID:    job.messageID,
		TemplateCode: job.code,
		RefType:      job.refType,
		RefID:        job.refID,
		Channels:     strings.Join(extChs, ","),
		ContactEmail: job.contact.Email,
		ContactPhone: job.contact.Phone,
		PayloadJSON:  string(raw),
		Status:       "pending",
		Attempts:     0,
		MaxAttempts:  maxAttempts,
		NextAt:       now,
	}, nil
}

// Enqueue 单条投递入队；持久化模式先落 notify_outbox_jobs，返回 false 表示已关闭或持久化失败。
func (o *Outbox) Enqueue(job outboxJob) bool {
	q, _ := o.EnqueueBatch([]outboxJob{job})
	return q == 1
}

// EnqueueBatch 批量持久化外发任务，返回 (queued, dropped)。
func (o *Outbox) EnqueueBatch(jobs []outboxJob) (queued int, dropped int) {
	if len(jobs) == 0 {
		return 0, 0
	}
	valid := make([]outboxJob, 0, len(jobs))
	extList := make([][]string, 0, len(jobs))
	for _, j := range jobs {
		ext := filterExternalChannels(j.channels)
		if len(ext) == 0 {
			continue
		}
		valid = append(valid, j)
		extList = append(extList, ext)
	}
	if len(valid) == 0 {
		return 0, 0
	}
	if o == nil {
		return 0, len(valid)
	}

	o.queueMu.RLock()
	defer o.queueMu.RUnlock()
	if o.closed {
		return 0, len(valid)
	}

	// 持久化模式（生产路径）
	if o.store != nil {
		now := time.Now()
		rows := make([]model.OutboxJob, 0, len(valid))
		for i, j := range valid {
			row, err := o.toModel(j, extList[i], now)
			if err != nil {
				log.Printf("notify outbox: marshal payload failed (user=%d): %v", j.userID, err)
				dropped++
				o.dropped.Add(1)
				continue
			}
			rows = append(rows, row)
		}
		if len(rows) == 0 {
			return 0, dropped
		}
		if err := o.store.CreateOutboxJobs(context.Background(), rows); err != nil {
			n := o.dropped.Add(uint64(len(rows)))
			log.Printf("notify outbox: persist batch (%d) failed (dropped_total=%d): %v", len(rows), n, err)
			return 0, dropped + len(rows)
		}
		o.enqueued.Add(uint64(len(rows)))
		o.signalWake()
		return len(rows), dropped
	}

	// 仅内存 channel 兜底（供不挂 DB 的并发单测使用）
	if o.jobs == nil {
		return 0, len(valid)
	}
	for _, j := range valid {
		select {
		case o.jobs <- j:
			o.enqueued.Add(1)
			queued++
		default:
			o.dropped.Add(1)
			dropped++
		}
	}
	return queued, dropped
}

// Dropped 返回累计因持久化失败或队列满被丢弃的投递数。
func (o *Outbox) Dropped() uint64 {
	if o == nil {
		return 0
	}
	return o.dropped.Load()
}

func (o *Outbox) claimBatch() []model.OutboxJob {
	rows, err := o.store.ClaimOutboxJobs(defaultOutboxBatchSize, o.lease)
	if err != nil {
		log.Printf("notify outbox: claim error: %v", err)
		return nil
	}
	return rows
}

func (o *Outbox) drainDue() {
	for {
		rows := o.claimBatch()
		if len(rows) == 0 {
			return
		}
		if len(rows) >= defaultOutboxBatchSize {
			// 队列仍有积压，立即唤醒其余空闲 worker 并行抢批处理。
			o.signalWake()
		}
		for _, row := range rows {
			o.deliverPersisted(row)
		}
	}
}

// poller 由单协程周期性唤醒 1 个空闲 worker 扫描到期/重试任务，空载时自适应退避至 30s，
// 有新入队或投递活跃时立即重置回基础间隔，避免空载频繁扫库。
func (o *Outbox) poller() {
	defer o.wg.Done()
	interval := o.pollInterval
	maxInterval := maxOutboxPollInterval
	if maxInterval < interval {
		maxInterval = interval
	}
	lastSeen := o.enqueued.Load() + o.sent.Load()
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
			cur := o.enqueued.Load() + o.sent.Load()
			if cur != lastSeen {
				lastSeen = cur
				interval = o.pollInterval
			} else if interval < maxInterval {
				interval *= 2
				if interval > maxInterval {
					interval = maxInterval
				}
			}
			o.signalWake()
			timer.Reset(interval)
		case <-o.draining:
			return
		}
	}
}

func (o *Outbox) worker() {
	defer o.wg.Done()
	for {
		select {
		case <-o.wake:
			o.drainDue()
		case <-o.draining:
			o.drainDue()
			return
		}
	}
}

func (o *Outbox) deliverPersisted(row model.OutboxJob) {
	var payload channel.Payload
	if err := json.Unmarshal([]byte(row.PayloadJSON), &payload); err != nil {
		maxA := row.MaxAttempts
		if maxA <= 0 {
			maxA = o.maxAttempts
		}
		_ = o.store.RetryOutboxJob(row.ID, maxA, maxA, nil, "invalid payload json: "+err.Error())
		return
	}
	channels := channel.ParseChannels(row.Channels)
	contact := channel.Contact{Email: row.ContactEmail, Phone: row.ContactPhone}

	ctx, cancel := context.WithTimeout(context.Background(), o.timeout)
	defer cancel()
	results := o.dispatcher.DeliverExternal(ctx, channels, contact, payload)
	if len(results) > 0 {
		o.store.SaveDeliveryLogs(row.TenantID, row.UserID, row.MessageID,
			row.TemplateCode, row.RefType, row.RefID, results)
	}

	var failedChs []string
	var errMsgs []string
	for _, r := range results {
		if r.Status == "failed" {
			failedChs = append(failedChs, r.Channel)
			detail := r.Detail
			if detail == "" {
				detail = "delivery failed"
			}
			errMsgs = append(errMsgs, r.Channel+": "+detail)
		}
	}
	if len(failedChs) > 0 {
		if err := o.store.RetryOutboxJob(row.ID, row.Attempts+1, row.MaxAttempts, failedChs, strings.Join(errMsgs, "; ")); err != nil {
			log.Printf("notify outbox: retry update failed (id=%d): %v", row.ID, err)
		}
		return
	}
	o.sent.Add(1)
	if err := o.store.FinishOutboxJob(row.ID); err != nil {
		log.Printf("notify outbox: finish delete failed (id=%d): %v", row.ID, err)
	}
}

// Shutdown 停止收新任务，排空当前到期任务并等 in-flight 投递完成（或 ctx 超时）。
func (o *Outbox) Shutdown(ctx context.Context) error {
	if o == nil {
		return nil
	}
	o.closeOnce.Do(func() {
		o.queueMu.Lock()
		o.closed = true
		if o.store == nil && o.jobs != nil {
			close(o.jobs)
		}
		if o.draining != nil {
			close(o.draining)
		}
		o.done = make(chan struct{})
		o.queueMu.Unlock()
		go func() {
			o.wg.Wait()
			close(o.done)
		}()
	})
	select {
	case <-o.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// deliverSyncLogs 同步投递并批量写日志（模板测试发送等运维单发路径仍走请求内，
// 控制台要当场看到 sent/failed 明细）。
func deliverSyncLogs(ctx context.Context, disp *channel.Dispatcher, st *store.Store,
	tenantID, userID, messageID uint64, code, refType, refID string,
	channels []string, contact channel.Contact, p channel.Payload) []channel.Result {
	results := disp.DeliverExternal(ctx, channels, contact, p)
	st.SaveDeliveryLogs(tenantID, userID, messageID, code, refType, refID, results)
	return results
}
