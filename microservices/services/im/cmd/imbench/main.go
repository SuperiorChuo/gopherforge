// Command imbench is a horizontally scalable Go WebSocket benchmark & reliability
// verifier for the IM real-time channel (M0 baseline & M1–M3 regression tool).
//
// Example:
//
//	go run ./im/cmd/imbench --url http://127.0.0.1:8000 --app-key demo --visitors 100 --rate 50 --duration 30s --protocol v2 --verify
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-admin-kit/services/im/internal/realtime"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

type benchConfig struct {
	BaseURL     string
	AppKey      string
	Visitors    int
	RatePerSec  float64
	Duration    time.Duration
	Ramp        time.Duration
	Protocol    int
	UseTicket   bool
	ChurnEvery  time.Duration
	VerifySync  bool
	JSONOutput  bool
	HTTPTimeout time.Duration
}

type benchReport struct {
	Protocol          string  `json:"protocol"`
	VisitorsTarget    int     `json:"visitors_target"`
	VisitorsConnected int64   `json:"visitors_connected"`
	ConnectErrors     int64   `json:"connect_errors"`
	Reconnects        int64   `json:"reconnects"`
	MessagesSent      int64   `json:"messages_sent"`
	MessagesAcked     int64   `json:"messages_acked"`
	MessagesDelivered int64   `json:"messages_delivered"`
	MessagesSynced    int64   `json:"messages_synced"`
	DuplicateEvents   int64   `json:"duplicate_events"`
	LostMessages      int64   `json:"lost_messages"`
	SendErrors        int64   `json:"send_errors"`
	ElapsedSeconds    float64 `json:"elapsed_seconds"`
	AckRatePerSec     float64 `json:"ack_rate_per_sec"`
	LatencyP50Ms      float64 `json:"latency_p50_ms"`
	LatencyP95Ms      float64 `json:"latency_p95_ms"`
	LatencyP99Ms      float64 `json:"latency_p99_ms"`
}

type benchStats struct {
	connected   atomic.Int64
	connErrors  atomic.Int64
	reconnects  atomic.Int64
	sent        atomic.Int64
	acked       atomic.Int64
	delivered   atomic.Int64
	synced      atomic.Int64
	duplicates  atomic.Int64
	lost        atomic.Int64
	sendErrors  atomic.Int64
	latMu       sync.Mutex
	latenciesMs []float64
}

func (s *benchStats) recordLatency(d time.Duration) {
	ms := float64(d.Microseconds()) / 1000.0
	s.latMu.Lock()
	s.latenciesMs = append(s.latenciesMs, ms)
	s.latMu.Unlock()
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil(p/100.0*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return math.Round(sorted[idx]*100) / 100
}

func (s *benchStats) snapshot(cfg benchConfig, elapsed time.Duration) benchReport {
	s.latMu.Lock()
	cp := append([]float64(nil), s.latenciesMs...)
	s.latMu.Unlock()
	sort.Float64s(cp)
	secs := elapsed.Seconds()
	if secs <= 0 {
		secs = 0.001
	}
	acked := s.acked.Load()
	return benchReport{
		Protocol:          realtime.VersionLabel(cfg.Protocol),
		VisitorsTarget:    cfg.Visitors,
		VisitorsConnected: s.connected.Load(),
		ConnectErrors:     s.connErrors.Load(),
		Reconnects:        s.reconnects.Load(),
		MessagesSent:      s.sent.Load(),
		MessagesAcked:     acked,
		MessagesDelivered: s.delivered.Load(),
		MessagesSynced:    s.synced.Load(),
		DuplicateEvents:   s.duplicates.Load(),
		LostMessages:      s.lost.Load(),
		SendErrors:        s.sendErrors.Load(),
		ElapsedSeconds:    math.Round(secs*100) / 100,
		AckRatePerSec:     math.Round(float64(acked)/secs*100) / 100,
		LatencyP50Ms:      percentile(cp, 50),
		LatencyP95Ms:      percentile(cp, 95),
		LatencyP99Ms:      percentile(cp, 99),
	}
}

func httpPostJSON(ctx context.Context, client *http.Client, endpoint, bearerToken string, body any, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("POST %s -> HTTP %d: %s", endpoint, resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}
	if out != nil {
		var env struct {
			Code    int             `json:"code"`
			Message string          `json:"message"`
			Data    json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(respBytes, &env); err != nil {
			return err
		}
		if env.Code != 0 && env.Code != 200 {
			return fmt.Errorf("POST %s -> code=%d msg=%s", endpoint, env.Code, env.Message)
		}
		return json.Unmarshal(env.Data, out)
	}
	return nil
}

func buildWSURL(baseURL string, protoVer int, ticket, token string) (string, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/im/ws"
	q := u.Query()
	if protoVer == realtime.ProtocolV2 {
		q.Set("v", "2")
	}
	if ticket != "" {
		q.Set("ticket", ticket)
	} else if token != "" {
		q.Set("token", token)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

type visitorWorker struct {
	id         int
	cfg        benchConfig
	httpClient *http.Client
	stats      *benchStats
	guestToken string
	convPID    string

	mu          sync.Mutex
	sentAt      map[string]time.Time
	ackedClient map[string]int64
	seenSeqs    map[int64]struct{}
	maxSeq      int64
}

func (w *visitorWorker) bootstrap(ctx context.Context) error {
	var sess struct {
		GuestToken string `json:"guest_token"`
	}
	guestKey := fmt.Sprintf("imbench-%d-%s", w.id, uuid.NewString()[:8])
	if err := httpPostJSON(ctx, w.httpClient, strings.TrimRight(w.cfg.BaseURL, "/")+"/api/v1/im/visitor/session", "", map[string]any{
		"app_key":      w.cfg.AppKey,
		"guest_key":    guestKey,
		"display_name": fmt.Sprintf("BenchVisitor-%d", w.id),
	}, &sess); err != nil {
		return err
	}
	w.guestToken = sess.GuestToken

	var conv struct {
		PublicID string `json:"public_id"`
	}
	if err := httpPostJSON(ctx, w.httpClient, strings.TrimRight(w.cfg.BaseURL, "/")+"/api/v1/im/conversations", w.guestToken, map[string]any{
		"channel": "imbench",
	}, &conv); err != nil {
		return err
	}
	w.convPID = conv.PublicID
	return nil
}

func (w *visitorWorker) dial(ctx context.Context) (*websocket.Conn, error) {
	ticket := ""
	if w.cfg.UseTicket {
		var tResp struct {
			Ticket string `json:"ticket"`
		}
		if err := httpPostJSON(ctx, w.httpClient, strings.TrimRight(w.cfg.BaseURL, "/")+"/api/v1/im/visitor/ws/ticket", w.guestToken, map[string]any{}, &tResp); err == nil && tResp.Ticket != "" {
			ticket = tResp.Ticket
		}
	}
	wsURL, err := buildWSURL(w.cfg.BaseURL, w.cfg.Protocol, ticket, w.guestToken)
	if err != nil {
		return nil, err
	}
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		return nil, err
	}
	return conn, nil
}

func (w *visitorWorker) writeFrame(conn *websocket.Conn, writeMu *sync.Mutex, msgType, reqID string, data map[string]any) error {
	writeMu.Lock()
	defer writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if w.cfg.Protocol == realtime.ProtocolV2 {
		return conn.WriteJSON(map[string]any{
			"v":          realtime.ProtocolV2,
			"type":       msgType,
			"request_id": reqID,
			"conv":       w.convPID,
			"data":       data,
		})
	}
	return conn.WriteJSON(map[string]any{
		"type":       msgType,
		"request_id": reqID,
		"payload":    data,
	})
}

func (w *visitorWorker) handleIncoming(raw []byte) (needResync bool) {
	var frame struct {
		V         int             `json:"v"`
		Type      string          `json:"type"`
		RequestID string          `json:"request_id"`
		Data      json.RawMessage `json:"data"`
		Payload   json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(raw, &frame); err != nil {
		return false
	}
	body := frame.Data
	if len(body) == 0 {
		body = frame.Payload
	}
	switch frame.Type {
	case realtime.TypeMessageAck:
		var ack struct {
			ClientMsgID string `json:"client_msg_id"`
			Seq         int64  `json:"seq"`
		}
		if json.Unmarshal(body, &ack) == nil && ack.ClientMsgID != "" {
			w.mu.Lock()
			started, ok := w.sentAt[ack.ClientMsgID]
			if ok {
				delete(w.sentAt, ack.ClientMsgID)
			}
			_, alreadyAcked := w.ackedClient[ack.ClientMsgID]
			w.ackedClient[ack.ClientMsgID] = ack.Seq
			if ack.Seq > w.maxSeq {
				w.maxSeq = ack.Seq
			}
			w.mu.Unlock()
			if !alreadyAcked {
				w.stats.acked.Add(1)
				if ok {
					w.stats.recordLatency(time.Since(started))
				}
			}
		}
	case realtime.TypeMessageNew:
		var ev struct {
			Message struct {
				Seq int64 `json:"seq"`
			} `json:"message"`
		}
		if json.Unmarshal(body, &ev) == nil && ev.Message.Seq > 0 {
			w.mu.Lock()
			if _, dup := w.seenSeqs[ev.Message.Seq]; dup {
				w.stats.duplicates.Add(1)
			} else {
				w.seenSeqs[ev.Message.Seq] = struct{}{}
				if ev.Message.Seq > w.maxSeq {
					w.maxSeq = ev.Message.Seq
				}
				w.stats.delivered.Add(1)
			}
			w.mu.Unlock()
		}
	case realtime.TypeSyncResult:
		var res struct {
			Messages []struct {
				Seq int64 `json:"seq"`
			} `json:"messages"`
		}
		if json.Unmarshal(body, &res) == nil {
			w.mu.Lock()
			for _, m := range res.Messages {
				if m.Seq > 0 {
					if _, dup := w.seenSeqs[m.Seq]; !dup {
						w.seenSeqs[m.Seq] = struct{}{}
						w.stats.synced.Add(1)
					}
					if m.Seq > w.maxSeq {
						w.maxSeq = m.Seq
					}
				}
			}
			w.mu.Unlock()
		}
	case realtime.TypeServerResync:
		return true
	}
	return false
}

func (w *visitorWorker) run(ctx context.Context, sendInterval time.Duration) {
	if err := w.bootstrap(ctx); err != nil {
		w.stats.connErrors.Add(1)
		return
	}

	var reconnectCount int
	for ctx.Err() == nil {
		conn, err := w.dial(ctx)
		if err != nil {
			w.stats.connErrors.Add(1)
			select {
			case <-ctx.Done():
				return
			case <-time.After(300 * time.Millisecond):
				continue
			}
		}
		if reconnectCount == 0 {
			w.stats.connected.Add(1)
		} else {
			w.stats.reconnects.Add(1)
		}
		reconnectCount++

		var writeMu sync.Mutex
		_ = w.writeFrame(conn, &writeMu, realtime.TypeConversationSubscribe, "", map[string]any{
			"conversation_public_id": w.convPID,
		})
		if w.cfg.VerifySync && reconnectCount > 1 {
			w.mu.Lock()
			afterSeq := w.maxSeq
			w.mu.Unlock()
			_ = w.writeFrame(conn, &writeMu, realtime.TypeSync, "sync-"+uuid.NewString()[:8], map[string]any{
				"conversation_public_id": w.convPID,
				"after_seq":              afterSeq,
				"limit":                  200,
			})
		}

		connCtx, cancelConn := context.WithCancel(ctx)
		readDone := make(chan struct{})
		go func() {
			defer close(readDone)
			defer cancelConn()
			for {
				_, raw, err := conn.ReadMessage()
				if err != nil {
					return
				}
				if w.handleIncoming(raw) {
					return
				}
			}
		}()

		var sendTicker *time.Ticker
		var sendCh <-chan time.Time
		if sendInterval > 0 {
			sendTicker = time.NewTicker(sendInterval)
			sendCh = sendTicker.C
		}
		var churnTimer *time.Timer
		var churnCh <-chan time.Time
		if w.cfg.ChurnEvery > 0 {
			churnTimer = time.NewTimer(w.cfg.ChurnEvery)
			churnCh = churnTimer.C
		}

	loop:
		for {
			select {
			case <-connCtx.Done():
				break loop
			case <-churnCh:
				cancelConn()
				break loop
			case <-sendCh:
				cid := uuid.NewString()
				w.mu.Lock()
				w.sentAt[cid] = time.Now()
				w.mu.Unlock()
				w.stats.sent.Add(1)
				if err := w.writeFrame(conn, &writeMu, realtime.TypeMessageSend, cid, map[string]any{
					"conversation_public_id": w.convPID,
					"client_msg_id":          cid,
					"msg_type":               "text",
					"content":                map[string]any{"text": "bench " + cid[:8]},
				}); err != nil {
					w.stats.sendErrors.Add(1)
					cancelConn()
					break loop
				}
			}
		}

		if sendTicker != nil {
			sendTicker.Stop()
		}
		if churnTimer != nil {
			churnTimer.Stop()
		}
		_ = conn.Close()
		<-readDone
	}

	if w.cfg.VerifySync {
		w.mu.Lock()
		for _, seq := range w.ackedClient {
			if _, ok := w.seenSeqs[seq]; !ok {
				w.stats.lost.Add(1)
			}
		}
		w.mu.Unlock()
	}
}

func runBenchmark(ctx context.Context, cfg benchConfig) benchReport {
	if cfg.Visitors <= 0 {
		cfg.Visitors = 1
	}
	if cfg.Duration <= 0 {
		cfg.Duration = 5 * time.Second
	}
	if cfg.HTTPTimeout <= 0 {
		cfg.HTTPTimeout = 10 * time.Second
	}
	stats := &benchStats{}
	client := &http.Client{Timeout: cfg.HTTPTimeout}
	runCtx, cancel := context.WithTimeout(ctx, cfg.Duration)
	defer cancel()

	var sendInterval time.Duration
	if cfg.RatePerSec > 0 {
		perVisitorRate := cfg.RatePerSec / float64(cfg.Visitors)
		if perVisitorRate > 0 {
			sendInterval = time.Duration(float64(time.Second) / perVisitorRate)
			if sendInterval < 5*time.Millisecond {
				sendInterval = 5 * time.Millisecond
			}
		}
	}

	start := time.Now()
	var wg sync.WaitGroup
	var rampStep time.Duration
	if cfg.Ramp > 0 && cfg.Visitors > 1 {
		rampStep = cfg.Ramp / time.Duration(cfg.Visitors)
	}
	for i := 0; i < cfg.Visitors; i++ {
		if rampStep > 0 && i > 0 {
			select {
			case <-runCtx.Done():
				break
			case <-time.After(rampStep):
			}
		}
		w := &visitorWorker{
			id:          i + 1,
			cfg:         cfg,
			httpClient:  client,
			stats:       stats,
			sentAt:      make(map[string]time.Time),
			ackedClient: make(map[string]int64),
			seenSeqs:    make(map[int64]struct{}),
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			w.run(runCtx, sendInterval)
		}()
	}
	wg.Wait()
	return stats.snapshot(cfg, time.Since(start))
}

func main() {
	var (
		baseURL    = flag.String("url", "http://127.0.0.1:8000", "IM gateway or service base URL")
		appKey     = flag.String("app-key", "demo", "IM site app_key")
		visitors   = flag.Int("visitors", 10, "Concurrent simulated visitor connections")
		rate       = flag.Float64("rate", 20, "Total target messages/sec across all visitors (0 = idle connections)")
		duration   = flag.Duration("duration", 15*time.Second, "Benchmark duration")
		ramp       = flag.Duration("ramp", 2*time.Second, "Connection ramp-up duration")
		proto      = flag.String("protocol", "v2", "WebSocket protocol version: v1 | v2")
		useTicket  = flag.Bool("ticket", true, "Use one-time /api/v1/im/visitor/ws/ticket handshake")
		churnEvery = flag.Duration("churn", 0, "Force disconnect+reconnect per visitor interval (0 = disabled)")
		verify     = flag.Bool("verify", true, "Verify seq delivery & sync after reconnect")
		jsonOut    = flag.Bool("json", false, "Print report as JSON")
	)
	flag.Parse()

	cfg := benchConfig{
		BaseURL:    *baseURL,
		AppKey:     *appKey,
		Visitors:   *visitors,
		RatePerSec: *rate,
		Duration:   *duration,
		Ramp:       *ramp,
		Protocol:   realtime.ParseProtocolVersion(*proto),
		UseTicket:  *useTicket,
		ChurnEvery: *churnEvery,
		VerifySync: *verify,
		JSONOutput: *jsonOut,
	}

	report := runBenchmark(context.Background(), cfg)
	if cfg.JSONOutput {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(report)
		return
	}
	fmt.Printf("IM Benchmark Report (protocol=%s, elapsed=%.2fs)\n", report.Protocol, report.ElapsedSeconds)
	fmt.Printf("  Connections : %d/%d connected (errors=%d, reconnects=%d)\n",
		report.VisitorsConnected, report.VisitorsTarget, report.ConnectErrors, report.Reconnects)
	fmt.Printf("  Messages    : sent=%d acked=%d (%.1f/s) delivered=%d synced=%d dup=%d lost=%d sendErr=%d\n",
		report.MessagesSent, report.MessagesAcked, report.AckRatePerSec,
		report.MessagesDelivered, report.MessagesSynced, report.DuplicateEvents, report.LostMessages, report.SendErrors)
	fmt.Printf("  Latency (ms): p50=%.2f p95=%.2f p99=%.2f\n",
		report.LatencyP50Ms, report.LatencyP95Ms, report.LatencyP99Ms)
}
