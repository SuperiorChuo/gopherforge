package voicegw

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	funASRDialTimeout  = 5 * time.Second
	funASRWriteTimeout = 5 * time.Second
	funASRQueueSize    = 64
	funASRCloseWait    = 500 * time.Millisecond
)

// FunASRConfig configures the native FunASR 2-pass WebSocket ASR provider.
type FunASRConfig struct {
	WSURL  string
	APIKey string
	Dialer *websocket.Dialer
}

// FunASRWebSocketASR streams raw PCM16LE frames to a FunASR 2-pass WebSocket server
// and consumes partial (2pass-online) and finalized (2pass-offline) transcript events.
type FunASRWebSocketASR struct {
	cfg FunASRConfig
}

// NewFunASRWebSocketASR creates a FunASR WebSocket streaming ASR provider.
func NewFunASRWebSocketASR(cfg FunASRConfig) *FunASRWebSocketASR {
	return &FunASRWebSocketASR{cfg: cfg}
}

func (a *FunASRWebSocketASR) Name() string { return "funasr" }

func (a *FunASRWebSocketASR) OpenSession(ctx context.Context, cfg ASRSessionConfig) (ASRSession, error) {
	wsURL := strings.TrimSpace(a.cfg.WSURL)
	if wsURL == "" {
		return nil, fmt.Errorf("funasr ws url is empty")
	}
	if cfg.SampleRate != 16000 {
		cfg.SampleRate = 8000
	}
	if cfg.Speaker == "" {
		cfg.Speaker = "unknown"
	}

	dialer := a.cfg.Dialer
	if dialer == nil {
		dialer = &websocket.Dialer{HandshakeTimeout: funASRDialTimeout}
	}
	headers := http.Header{}
	if key := strings.TrimSpace(a.cfg.APIKey); key != "" {
		headers.Set("Authorization", "Bearer "+key)
	}
	conn, _, err := dialer.DialContext(ctx, wsURL, headers)
	if err != nil {
		return nil, fmt.Errorf("funasr dial: %w", err)
	}

	// Send FunASR 2-pass JSON start handshake.
	handshake := map[string]any{
		"mode":        "2pass",
		"chunk_size":  []int{5, 10, 5},
		"wav_name":    fmt.Sprintf("%s-%s", cfg.CallID, cfg.Speaker),
		"is_speaking": true,
		"wav_format":  "pcm",
		"audio_fs":    cfg.SampleRate,
		"itn":         true,
	}
	_ = conn.SetWriteDeadline(time.Now().Add(funASRWriteTimeout))
	if err := conn.WriteJSON(handshake); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("funasr handshake: %w", err)
	}

	sessCtx, cancel := context.WithCancel(context.Background())
	s := &funASRSession{
		cfg:       cfg,
		conn:      conn,
		audioCh:   make(chan []byte, funASRQueueSize),
		events:    make(chan TranscriptEvent, 32),
		startedAt: time.Now(),
		ctx:       sessCtx,
		cancel:    cancel,
		readDone:  make(chan struct{}),
		stopWatch: make(chan struct{}),
	}
	s.wg.Add(2)
	go s.writeLoop()
	go s.readLoop()
	go func() {
		select {
		case <-ctx.Done():
			_ = s.Close()
		case <-s.stopWatch:
		}
	}()
	return s, nil
}

type funASRSession struct {
	cfg       ASRSessionConfig
	conn      *websocket.Conn
	audioCh   chan []byte
	events    chan TranscriptEvent
	startedAt time.Time
	ctx       context.Context
	cancel    context.CancelFunc
	readDone  chan struct{}
	stopWatch chan struct{}

	mu        sync.Mutex
	closed    bool
	closeOnce sync.Once
	wg        sync.WaitGroup
}

func (s *funASRSession) SendPCM(_ context.Context, pcm []byte) error {
	if len(pcm) == 0 {
		return nil
	}
	buf := make([]byte, len(pcm))
	copy(buf, pcm)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	select {
	case s.audioCh <- buf:
		return nil
	default:
	}
	select {
	case <-s.audioCh:
	default:
	}
	select {
	case s.audioCh <- buf:
	default:
	}
	return nil
}

func (s *funASRSession) Events() <-chan TranscriptEvent {
	return s.events
}

func (s *funASRSession) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		close(s.audioCh)
		s.mu.Unlock()

		// Give the reader a short window to receive final 2pass-offline text after is_speaking:false.
		select {
		case <-s.readDone:
		case <-time.After(funASRCloseWait):
		}
		s.cancel()
		_ = s.conn.Close()
		s.wg.Wait()
		close(s.stopWatch)
		close(s.events)
	})
	return nil
}

func (s *funASRSession) writeLoop() {
	defer s.wg.Done()
	for frame := range s.audioCh {
		if s.ctx.Err() != nil {
			return
		}
		_ = s.conn.SetWriteDeadline(time.Now().Add(funASRWriteTimeout))
		if err := s.conn.WriteMessage(websocket.BinaryMessage, frame); err != nil {
			return
		}
	}
	// Send end-of-speech marker cleanly when audioCh is closed.
	_ = s.conn.SetWriteDeadline(time.Now().Add(funASRWriteTimeout))
	_ = s.conn.WriteJSON(map[string]any{"is_speaking": false})
}

func (s *funASRSession) readLoop() {
	defer s.wg.Done()
	defer close(s.readDone)

	for {
		_, data, err := s.conn.ReadMessage()
		if err != nil {
			return
		}
		var msg struct {
			Mode       string  `json:"mode"`
			Text       string  `json:"text"`
			IsFinal    bool    `json:"is_final"`
			Confidence float64 `json:"confidence"`
			StartedMS  int     `json:"started_ms"`
			EndedMS    int     `json:"ended_ms"`
		}
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		text := strings.TrimSpace(msg.Text)
		if text == "" {
			continue
		}
		mode := strings.ToLower(strings.TrimSpace(msg.Mode))
		isFinal := msg.IsFinal || mode == "2pass-offline" || mode == "offline"
		conf := msg.Confidence
		if conf <= 0 {
			if isFinal {
				conf = 0.92
			} else {
				conf = 0.7
			}
		}
		endedMS := msg.EndedMS
		if endedMS <= 0 {
			endedMS = int(time.Since(s.startedAt).Milliseconds())
		}
		ev := TranscriptEvent{
			Speaker:    s.cfg.Speaker,
			Text:       text,
			IsFinal:    isFinal,
			Confidence: conf,
			StartedMS:  msg.StartedMS,
			EndedMS:    endedMS,
		}
		select {
		case s.events <- ev:
		case <-s.ctx.Done():
			return
		}
	}
}
