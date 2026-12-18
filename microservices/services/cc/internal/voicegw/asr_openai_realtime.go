package voicegw

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	openaiRTDialTimeout  = 5 * time.Second
	openaiRTWriteTimeout = 5 * time.Second
	openaiRTQueueSize    = 64
	openaiRTCloseWait    = 500 * time.Millisecond
)

// OpenAIRealtimeConfig configures the OpenAI Realtime / DashScope compatible WebSocket ASR provider.
type OpenAIRealtimeConfig struct {
	WSURL  string
	APIKey string
	Model  string
	Dialer *websocket.Dialer
}

// OpenAIRealtimeASR streams base64-encoded PCM16LE audio via input_audio_buffer.append
// over WebSocket and consumes transcription delta / completed server events.
type OpenAIRealtimeASR struct {
	cfg OpenAIRealtimeConfig
}

// NewOpenAIRealtimeASR creates an OpenAI Realtime compatible streaming ASR provider.
func NewOpenAIRealtimeASR(cfg OpenAIRealtimeConfig) *OpenAIRealtimeASR {
	return &OpenAIRealtimeASR{cfg: cfg}
}

func (a *OpenAIRealtimeASR) Name() string { return "openai_realtime" }

func (a *OpenAIRealtimeASR) OpenSession(ctx context.Context, cfg ASRSessionConfig) (ASRSession, error) {
	wsURL := strings.TrimSpace(a.cfg.WSURL)
	if wsURL == "" {
		return nil, fmt.Errorf("openai_realtime ws url is empty")
	}
	if cfg.Speaker == "" {
		cfg.Speaker = "unknown"
	}
	model := strings.TrimSpace(a.cfg.Model)
	if model == "" {
		model = "whisper-1"
	}

	dialer := a.cfg.Dialer
	if dialer == nil {
		dialer = &websocket.Dialer{HandshakeTimeout: openaiRTDialTimeout}
	}
	headers := http.Header{}
	headers.Set("OpenAI-Beta", "realtime=v1")
	if key := strings.TrimSpace(a.cfg.APIKey); key != "" {
		headers.Set("Authorization", "Bearer "+key)
	}
	conn, _, err := dialer.DialContext(ctx, wsURL, headers)
	if err != nil {
		return nil, fmt.Errorf("openai_realtime dial: %w", err)
	}

	// Configure transcription session for PCM16 input audio.
	sessionUpdate := map[string]any{
		"type": "session.update",
		"session": map[string]any{
			"input_audio_format": "pcm16",
			"input_audio_transcription": map[string]any{
				"model": model,
			},
			"turn_detection": map[string]any{
				"type": "server_vad",
			},
		},
	}
	_ = conn.SetWriteDeadline(time.Now().Add(openaiRTWriteTimeout))
	if err := conn.WriteJSON(sessionUpdate); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("openai_realtime session.update: %w", err)
	}

	sessCtx, cancel := context.WithCancel(context.Background())
	s := &openaiRTSession{
		cfg:       cfg,
		conn:      conn,
		audioCh:   make(chan []byte, openaiRTQueueSize),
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

type openaiRTSession struct {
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

func (s *openaiRTSession) SendPCM(_ context.Context, pcm []byte) error {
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

func (s *openaiRTSession) Events() <-chan TranscriptEvent {
	return s.events
}

func (s *openaiRTSession) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		close(s.audioCh)
		s.mu.Unlock()

		select {
		case <-s.readDone:
		case <-time.After(openaiRTCloseWait):
		}
		s.cancel()
		_ = s.conn.Close()
		s.wg.Wait()
		close(s.stopWatch)
		close(s.events)
	})
	return nil
}

func (s *openaiRTSession) writeLoop() {
	defer s.wg.Done()
	for frame := range s.audioCh {
		if s.ctx.Err() != nil {
			return
		}
		msg := map[string]string{
			"type":  "input_audio_buffer.append",
			"audio": base64.StdEncoding.EncodeToString(frame),
		}
		_ = s.conn.SetWriteDeadline(time.Now().Add(openaiRTWriteTimeout))
		if err := s.conn.WriteJSON(msg); err != nil {
			return
		}
	}
	_ = s.conn.SetWriteDeadline(time.Now().Add(openaiRTWriteTimeout))
	_ = s.conn.WriteJSON(map[string]string{"type": "input_audio_buffer.commit"})
}

func (s *openaiRTSession) readLoop() {
	defer s.wg.Done()
	defer close(s.readDone)

	var partial strings.Builder
	for {
		_, data, err := s.conn.ReadMessage()
		if err != nil {
			return
		}
		var msg struct {
			Type       string `json:"type"`
			Delta      string `json:"delta"`
			Transcript string `json:"transcript"`
		}
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		var (
			text    string
			isFinal bool
		)
		switch msg.Type {
		case "conversation.item.input_audio_transcription.delta", "response.audio_transcript.delta":
			if msg.Delta == "" {
				continue
			}
			partial.WriteString(msg.Delta)
			text = strings.TrimSpace(partial.String())
			isFinal = false
		case "conversation.item.input_audio_transcription.completed", "response.audio_transcript.done":
			partial.Reset()
			text = strings.TrimSpace(msg.Transcript)
			isFinal = true
		default:
			continue
		}
		if text == "" {
			continue
		}
		conf := 0.92
		if !isFinal {
			conf = 0.72
		}
		ev := TranscriptEvent{
			Speaker:    s.cfg.Speaker,
			Text:       text,
			IsFinal:    isFinal,
			Confidence: conf,
			EndedMS:    int(time.Since(s.startedAt).Milliseconds()),
		}
		select {
		case s.events <- ev:
		case <-s.ctx.Done():
			return
		}
	}
}
