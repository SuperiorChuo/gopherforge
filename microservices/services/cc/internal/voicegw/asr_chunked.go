package voicegw

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/observability"
)

const (
	chunkedASRTimeout       = 8 * time.Second
	chunkedASRQueueSize     = 8
	chunkedASRDrainTimeout  = 4 * time.Second
	chunkedASRMaxRespBytes  = 1 << 20
)

// ChunkedHTTPASR implements StreamingASR using pure-Go RMS VAD micro-chunking
// and OpenAI-compatible POST /v1/audio/transcriptions (working out-of-the-box with
// cc-service's hot-reloaded cc.asr configuration).
type ChunkedHTTPASR struct {
	speechFn SpeechConfigFunc
	client   *http.Client
	vadOpt   *VADConfig
}

// NewChunkedHTTPASR creates a VAD micro-chunked HTTP ASR provider.
func NewChunkedHTTPASR(speechFn SpeechConfigFunc, httpClient *http.Client) *ChunkedHTTPASR {
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout:   chunkedASRTimeout,
			Transport: observability.WrapHTTPTransport(nil),
		}
	}
	return &ChunkedHTTPASR{
		speechFn: speechFn,
		client:   httpClient,
	}
}

func (a *ChunkedHTTPASR) Name() string { return "chunked_http" }

func (a *ChunkedHTTPASR) OpenSession(ctx context.Context, cfg ASRSessionConfig) (ASRSession, error) {
	if cfg.SampleRate != 16000 {
		cfg.SampleRate = 8000
	}
	if cfg.Speaker == "" {
		cfg.Speaker = "unknown"
	}
	vadCfg := VADConfig{
		SampleRate:        cfg.SampleRate,
		SpeechThreshold:   0.015,
		MinSpeechMS:       240,
		SilenceHangoverMS: 400,
		MaxUtteranceMS:    3000,
	}
	if strings.EqualFold(cfg.Mode, "amd") {
		// Tighter segmentation window in AMD mode for sub-second detection.
		vadCfg.MinSpeechMS = 200
		vadCfg.SilenceHangoverMS = 240
		vadCfg.MaxUtteranceMS = 900
	}
	if a.vadOpt != nil {
		vadCfg = *a.vadOpt
		vadCfg.SampleRate = cfg.SampleRate
	}

	sessCtx, cancel := context.WithCancel(context.Background())
	// Propagate parent cancellation without coupling drain timeout if caller cancels cleanly.
	stopWatch := make(chan struct{})
	s := &chunkedHTTPSession{
		asr:       a,
		cfg:       cfg,
		vad:       NewVADSegmenter(vadCfg),
		chunkCh:   make(chan AudioChunk, chunkedASRQueueSize),
		events:    make(chan TranscriptEvent, 32),
		ctx:       sessCtx,
		cancel:    cancel,
		stopWatch: stopWatch,
	}
	s.wg.Add(1)
	go s.runWorker()
	go func() {
		select {
		case <-ctx.Done():
			cancel()
		case <-stopWatch:
		}
	}()
	return s, nil
}

type chunkedHTTPSession struct {
	asr       *ChunkedHTTPASR
	cfg       ASRSessionConfig
	vad       *VADSegmenter
	chunkCh   chan AudioChunk
	events    chan TranscriptEvent
	ctx       context.Context
	cancel    context.CancelFunc
	stopWatch chan struct{}

	mu        sync.Mutex
	closed    bool
	closeOnce sync.Once
	wg        sync.WaitGroup
}

func (s *chunkedHTTPSession) SendPCM(_ context.Context, pcm []byte) error {
	if len(pcm) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	chunks := s.vad.Feed(pcm)
	for _, ch := range chunks {
		s.enqueueChunkLocked(ch)
	}
	return nil
}

// enqueueChunkLocked drops oldest queued chunk on backpressure so audio ingestion never stalls.
func (s *chunkedHTTPSession) enqueueChunkLocked(ch AudioChunk) {
	select {
	case s.chunkCh <- ch:
		return
	default:
	}
	select {
	case <-s.chunkCh:
	default:
	}
	select {
	case s.chunkCh <- ch:
	default:
	}
}

func (s *chunkedHTTPSession) Events() <-chan TranscriptEvent {
	return s.events
}

func (s *chunkedHTTPSession) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		if rem := s.vad.Flush(); rem != nil {
			s.enqueueChunkLocked(*rem)
		}
		close(s.chunkCh)
		s.mu.Unlock()

		done := make(chan struct{})
		go func() {
			s.wg.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(chunkedASRDrainTimeout):
			s.cancel()
			<-done
		}
		close(s.stopWatch)
		s.cancel()
	})
	return nil
}

func (s *chunkedHTTPSession) runWorker() {
	defer s.wg.Done()
	defer close(s.events)

	for ch := range s.chunkCh {
		if s.ctx.Err() != nil {
			return
		}
		text, conf, err := s.transcribeChunk(ch)
		if err != nil {
			if s.ctx.Err() == nil {
				log.Printf("voicegw chunked_http asr call=%s speaker=%s: %v", s.cfg.CallID, s.cfg.Speaker, err)
			}
			continue
		}
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		ev := TranscriptEvent{
			Speaker:    s.cfg.Speaker,
			Text:       text,
			IsFinal:    ch.IsFinal,
			Confidence: conf,
			StartedMS:  ch.StartedMS,
			EndedMS:    ch.EndedMS,
		}
		select {
		case s.events <- ev:
		case <-s.ctx.Done():
			return
		}
	}
}

func (s *chunkedHTTPSession) transcribeChunk(ch AudioChunk) (string, float64, error) {
	if s.asr.speechFn == nil {
		return "", 0, nil
	}
	sp := s.asr.speechFn(s.ctx)
	asrURL := strings.TrimRight(strings.TrimSpace(sp.ASRURL), "/")
	if asrURL == "" {
		return "", 0, nil
	}
	model := strings.TrimSpace(sp.ASRModel)
	if model == "" {
		model = "whisper-1"
	}
	wav := EncodePCM16ToWAV(ch.PCM, s.cfg.SampleRate, 1)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "chunk.wav")
	if err != nil {
		return "", 0, err
	}
	if _, err := part.Write(wav); err != nil {
		return "", 0, err
	}
	if err := mw.WriteField("model", model); err != nil {
		return "", 0, err
	}
	if err := mw.WriteField("response_format", "json"); err != nil {
		return "", 0, err
	}
	if err := mw.Close(); err != nil {
		return "", 0, err
	}

	reqCtx, cancel := context.WithTimeout(s.ctx, chunkedASRTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, asrURL+"/v1/audio/transcriptions", &body)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if key := strings.TrimSpace(sp.ASRKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}

	resp, err := s.asr.client.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, chunkedASRMaxRespBytes))
	if err != nil {
		return "", 0, err
	}
	if resp.StatusCode >= 300 {
		return "", 0, fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		Text       string  `json:"text"`
		Confidence float64 `json:"confidence"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", 0, fmt.Errorf("decode asr json: %w", err)
	}
	conf := parsed.Confidence
	if conf <= 0 && strings.TrimSpace(parsed.Text) != "" {
		conf = 0.9
	}
	return parsed.Text, conf, nil
}
