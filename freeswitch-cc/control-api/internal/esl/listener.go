package esl

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// DefaultEventQueueSize bounds the asynchronous event dispatch buffer so slow
	// downstream handlers (e.g. webhooks) never stall ESL socket reads.
	DefaultEventQueueSize = 2048

	defaultReconnectGrace = 1 * time.Second
	defaultInitialBackoff = 2 * time.Second
	earlyJobMaxEntries    = 64
	earlyJobTTL           = 30 * time.Second
)

type earlyJob struct {
	body      string
	arrivedAt time.Time
}

// Listener keeps a persistent inbound connection to the FreeSWITCH event
// socket, subscribes to the given events and delivers each parsed event to
// handler asynchronously via a bounded dispatch queue (FS-M2 / Phase 0).
// Run reconnects with capped backoff until ctx is cancelled.
type Listener struct {
	addr         string
	fallbackAddr string
	password     string
	events       []string
	handler      func(map[string]string)

	queueSize      int
	reconnectGrace time.Duration
	initialBackoff time.Duration

	eventsDropped  atomic.Uint64
	reconnectCount atomic.Uint64
	coreUUID       atomic.Value // stores string

	cbMu           sync.RWMutex
	onReconnect    func(coreUUIDChanged bool)
	onEventDropped func()

	mu            sync.Mutex
	connected     bool
	everConnected bool
	lastEventAt   time.Time
	lastError     string

	jobsMu    sync.Mutex
	jobs      map[string]chan string
	earlyJobs map[string]earlyJob
}

func NewListener(host, port, password string, events []string, handler func(map[string]string)) *Listener {
	return &Listener{
		addr:           net.JoinHostPort(host, port),
		fallbackAddr:   eslFallbackAddr(host, port),
		password:       password,
		events:         events,
		handler:        handler,
		queueSize:      DefaultEventQueueSize,
		reconnectGrace: defaultReconnectGrace,
		initialBackoff: defaultInitialBackoff,
		jobs:           make(map[string]chan string),
		earlyJobs:      make(map[string]earlyJob),
	}
}

// SetQueueSize configures the bounded async dispatch buffer size before Run starts.
func (l *Listener) SetQueueSize(size int) {
	if size > 0 {
		l.queueSize = size
	}
}

// SetOnReconnect registers a callback invoked after an ESL reconnect completes.
// coreUUIDChanged is true when FreeSWITCH reports a different Core-UUID than
// before (indicating a FreeSWITCH process restart).
func (l *Listener) SetOnReconnect(fn func(coreUUIDChanged bool)) {
	l.cbMu.Lock()
	l.onReconnect = fn
	l.cbMu.Unlock()
}

// SetOnEventDropped registers an optional hook called whenever an inbound event
// is dropped because the bounded async dispatch queue is full.
func (l *Listener) SetOnEventDropped(fn func()) {
	l.cbMu.Lock()
	l.onEventDropped = fn
	l.cbMu.Unlock()
}

// EventsDropped returns the cumulative number of events dropped due to a full
// dispatch queue.
func (l *Listener) EventsDropped() uint64 {
	return l.eventsDropped.Load()
}

// ReconnectCount returns the number of times the listener has reconnected after
// its initial connection.
func (l *Listener) ReconnectCount() uint64 {
	return l.reconnectCount.Load()
}

// CoreUUID returns the most recently observed FreeSWITCH Core-UUID header.
func (l *Listener) CoreUUID() string {
	if v := l.coreUUID.Load(); v != nil {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

func (l *Listener) swapCoreUUID(id string) string {
	if id == "" {
		return l.CoreUUID()
	}
	old := l.coreUUID.Swap(id)
	if s, ok := old.(string); ok {
		return s
	}
	return ""
}

// Status reports connection state for /ready and /v1/esl/status.
func (l *Listener) Status() (connected bool, lastEventAt time.Time, lastError string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.connected, l.lastEventAt, l.lastError
}

func (l *Listener) setState(connected bool, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.connected = connected
	if err != nil {
		l.lastError = err.Error()
	} else if connected {
		l.lastError = ""
	}
}

// WaitJob waits for the BACKGROUND_JOB event matching jobUUID and returns its body.
func (l *Listener) WaitJob(ctx context.Context, jobUUID string) (string, error) {
	if jobUUID == "" {
		return "", fmt.Errorf("esl wait job: empty job uuid")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	l.jobsMu.Lock()
	l.pruneEarlyJobsLocked(time.Now())
	if early, ok := l.earlyJobs[jobUUID]; ok {
		delete(l.earlyJobs, jobUUID)
		l.jobsMu.Unlock()
		return early.body, nil
	}
	ch := make(chan string, 1)
	l.jobs[jobUUID] = ch
	l.jobsMu.Unlock()

	defer func() {
		l.jobsMu.Lock()
		if l.jobs[jobUUID] == ch {
			delete(l.jobs, jobUUID)
		}
		l.jobsMu.Unlock()
	}()

	select {
	case body := <-ch:
		return body, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (l *Listener) deliverJob(jobUUID, body string) {
	l.jobsMu.Lock()
	if ch, ok := l.jobs[jobUUID]; ok {
		delete(l.jobs, jobUUID)
		l.jobsMu.Unlock()
		select {
		case ch <- body:
		default:
		}
		return
	}
	now := time.Now()
	l.pruneEarlyJobsLocked(now)
	if len(l.earlyJobs) >= earlyJobMaxEntries {
		// Evict oldest entry to keep cache bounded.
		var oldestKey string
		var oldestTime time.Time
		for k, v := range l.earlyJobs {
			if oldestKey == "" || v.arrivedAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.arrivedAt
			}
		}
		if oldestKey != "" {
			delete(l.earlyJobs, oldestKey)
		}
	}
	l.earlyJobs[jobUUID] = earlyJob{body: body, arrivedAt: now}
	l.jobsMu.Unlock()
}

func (l *Listener) pruneEarlyJobsLocked(now time.Time) {
	for k, v := range l.earlyJobs {
		if now.Sub(v.arrivedAt) > earlyJobTTL {
			delete(l.earlyJobs, k)
		}
	}
}

// Run blocks until ctx is cancelled, redialing with capped backoff.
func (l *Listener) Run(ctx context.Context) {
	qSize := l.queueSize
	if qSize <= 0 {
		qSize = DefaultEventQueueSize
	}
	dispatchCh := make(chan map[string]string, qSize)
	var dispatchWG sync.WaitGroup
	dispatchWG.Add(1)
	go func() {
		defer dispatchWG.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-dispatchCh:
				if !ok {
					return
				}
				if l.handler != nil {
					l.handler(ev)
				}
			}
		}
	}()
	defer func() {
		close(dispatchCh)
		dispatchWG.Wait()
	}()

	initialBackoff := l.initialBackoff
	if initialBackoff <= 0 {
		initialBackoff = defaultInitialBackoff
	}
	backoff := initialBackoff
	for {
		start := time.Now()
		err := l.listenOnce(ctx, dispatchCh)
		l.setState(false, err)
		if ctx.Err() != nil {
			return
		}
		// A connection that survived a while earns a fresh backoff.
		if time.Since(start) > time.Minute {
			backoff = initialBackoff
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
	}
}

func (l *Listener) listenOnce(ctx context.Context, dispatchCh chan<- map[string]string) error {
	d := net.Dialer{Timeout: 5 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", l.addr)
	if err != nil && l.fallbackAddr != "" {
		conn, err = d.DialContext(ctx, "tcp", l.fallbackAddr)
	}
	if err != nil {
		return fmt.Errorf("esl dial: %w", err)
	}
	defer conn.Close()
	// Blocking reads below don't observe ctx; close the socket to unblock.
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()

	br := bufio.NewReader(conn)
	greet, _, err := readMessage(br)
	if err != nil {
		return fmt.Errorf("esl greeting: %w", err)
	}
	if ct := greet["Content-Type"]; ct != "auth/request" {
		return fmt.Errorf("esl unexpected greeting %q", ct)
	}
	if _, err := fmt.Fprintf(conn, "auth %s\n\n", l.password); err != nil {
		return err
	}
	reply, _, err := readMessage(br)
	if err != nil {
		return fmt.Errorf("esl auth reply: %w", err)
	}
	if !strings.HasPrefix(reply["Reply-Text"], "+OK") {
		return fmt.Errorf("esl auth failed: %s", reply["Reply-Text"])
	}
	eventSpec := strings.Join(l.events, " ")
	if strings.TrimSpace(eventSpec) == "" {
		eventSpec = "ALL"
	}
	if _, err := fmt.Fprintf(conn, "event json %s\n\n", eventSpec); err != nil {
		return err
	}
	reply, _, err = readMessage(br)
	if err != nil {
		return fmt.Errorf("esl subscribe reply: %w", err)
	}
	if !strings.HasPrefix(reply["Reply-Text"], "+OK") {
		return fmt.Errorf("esl subscribe failed: %s", reply["Reply-Text"])
	}

	l.mu.Lock()
	wasConnected := l.everConnected
	l.everConnected = true
	l.connected = true
	l.lastError = ""
	l.mu.Unlock()

	fireReconnect := func(changed bool) {
		l.cbMu.RLock()
		fn := l.onReconnect
		l.cbMu.RUnlock()
		if fn != nil {
			go fn(changed)
		}
	}

	var pendingMu sync.Mutex
	pendingReconnect := false
	var graceTimer *time.Timer
	defer func() {
		if graceTimer != nil {
			graceTimer.Stop()
		}
	}()

	handshakeUUID := greet["Core-UUID"]
	if handshakeUUID == "" {
		handshakeUUID = reply["Core-UUID"]
	}
	if wasConnected {
		l.reconnectCount.Add(1)
		if handshakeUUID != "" {
			prev := l.swapCoreUUID(handshakeUUID)
			fireReconnect(prev != "" && prev != handshakeUUID)
		} else {
			pendingReconnect = true
			grace := l.reconnectGrace
			if grace <= 0 {
				grace = defaultReconnectGrace
			}
			graceTimer = time.AfterFunc(grace, func() {
				pendingMu.Lock()
				shouldFire := pendingReconnect
				pendingReconnect = false
				pendingMu.Unlock()
				if shouldFire && ctx.Err() == nil {
					fireReconnect(false)
				}
			})
		}
	} else if handshakeUUID != "" {
		l.swapCoreUUID(handshakeUUID)
	}

	for {
		hdr, body, err := readMessage(br)
		if err != nil {
			return fmt.Errorf("esl read: %w", err)
		}
		var ev map[string]string
		switch hdr["Content-Type"] {
		case "text/event-json":
			parsed, perr := parseEventJSON(body)
			if perr != nil {
				continue
			}
			ev = parsed
		case "text/event-plain":
			ev = parseEventBody(body)
		case "text/disconnect-notice":
			return fmt.Errorf("esl disconnect notice")
		default:
			continue
		}

		l.mu.Lock()
		l.lastEventAt = time.Now()
		l.mu.Unlock()

		// Track Core-UUID to detect FreeSWITCH restarts and reconcile after reconnect.
		coreID := ev["Core-UUID"]
		if coreID == "" {
			coreID = hdr["Core-UUID"]
		}
		pendingMu.Lock()
		wasPending := pendingReconnect
		pendingReconnect = false
		pendingMu.Unlock()
		if wasPending && graceTimer != nil {
			graceTimer.Stop()
		}
		if coreID != "" {
			prev := l.swapCoreUUID(coreID)
			changed := prev != "" && prev != coreID
			if wasPending {
				fireReconnect(changed)
			} else if changed {
				fireReconnect(true)
			}
		} else if wasPending {
			fireReconnect(false)
		}

		// Deliver BACKGROUND_JOB responses directly so BgAPI callers are never
		// delayed or dropped by slow event handlers.
		if ev["Event-Name"] == "BACKGROUND_JOB" {
			if jobUUID := ev["Job-UUID"]; jobUUID != "" {
				l.deliverJob(jobUUID, strings.TrimSpace(ev["_body"]))
			}
		}

		if l.handler != nil {
			select {
			case dispatchCh <- ev:
			default:
				l.eventsDropped.Add(1)
				l.cbMu.RLock()
				onDrop := l.onEventDropped
				l.cbMu.RUnlock()
				if onDrop != nil {
					onDrop()
				}
			}
		}
	}
}

// readMessage reads one ESL frame: MIME-ish headers up to a blank line plus
// an optional Content-Length body.
func readMessage(r *bufio.Reader) (map[string]string, []byte, error) {
	headers := map[string]string{}
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		if k, v, ok := strings.Cut(line, ":"); ok {
			headers[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	var body []byte
	if n, _ := strconv.Atoi(headers["Content-Length"]); n > 0 {
		body = make([]byte, n)
		if _, err := io.ReadFull(r, body); err != nil {
			return nil, nil, err
		}
	}
	return headers, body, nil
}

// parseEventJSON decodes a text/event-json body into a flat map[string]string.
// FreeSWITCH JSON values are already UTF-8 unescaped; arrays are comma-joined.
func parseEventJSON(body []byte) (map[string]string, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil {
		return nil, err
	}
	ev := make(map[string]string, len(raw))
	for k, v := range raw {
		switch val := v.(type) {
		case string:
			ev[k] = val
		case json.Number:
			ev[k] = val.String()
		case bool:
			ev[k] = strconv.FormatBool(val)
		case []any:
			parts := make([]string, 0, len(val))
			for _, item := range val {
				if item != nil {
					parts = append(parts, fmt.Sprint(item))
				}
			}
			ev[k] = strings.Join(parts, ",")
		case nil:
			// omit nil
		default:
			ev[k] = fmt.Sprint(val)
		}
	}
	return ev, nil
}

// parseEventBody decodes a text/event-plain body: "Key: value" lines with
// URL-encoded values (PathUnescape — literal '+' must survive in numbers),
// plus optional trailing body (e.g. BACKGROUND_JOB output) stored in "_body".
func parseEventBody(body []byte) map[string]string {
	ev := make(map[string]string, 64)
	s := string(body)
	headerPart := s
	innerBody := ""
	if idx := strings.Index(s, "\r\n\r\n"); idx >= 0 {
		headerPart = s[:idx]
		innerBody = s[idx+4:]
	} else if idx := strings.Index(s, "\n\n"); idx >= 0 {
		headerPart = s[:idx]
		innerBody = s[idx+2:]
	}
	for _, line := range strings.Split(headerPart, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if dec, err := url.PathUnescape(v); err == nil {
			v = dec
		}
		ev[strings.TrimSpace(k)] = v
	}
	if innerBody != "" {
		ev["_body"] = innerBody
	}
	return ev
}
