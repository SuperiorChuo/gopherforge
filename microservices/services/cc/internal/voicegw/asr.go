package voicegw

import (
	"context"
	"log"
	"strings"

	"github.com/go-admin-kit/services/cc/internal/config"
)

// TranscriptEvent is a partial or final transcription emitted by an ASRSession.
type TranscriptEvent struct {
	Speaker    string
	Text       string
	IsFinal    bool
	Confidence float64
	StartedMS  int
	EndedMS    int
}

// ASRSessionConfig configures a single mono PCM16LE recognition track.
type ASRSessionConfig struct {
	CallID     string
	Speaker    string // "customer" | "agent" | "unknown"
	SampleRate int    // 8000 | 16000
	Mode       string // "live" | "amd"
}

// ASRSession represents one active audio recognition stream for a single speaker track.
type ASRSession interface {
	SendPCM(ctx context.Context, pcm []byte) error
	Events() <-chan TranscriptEvent
	Close() error
}

// StreamingASR creates per-track streaming ASR sessions.
type StreamingASR interface {
	Name() string
	OpenSession(ctx context.Context, cfg ASRSessionConfig) (ASRSession, error)
}

// SpeechConfigFunc resolves hot-reloaded ASR settings (system_settings cc.asr + env fallback).
type SpeechConfigFunc func(ctx context.Context) config.SpeechSettings

// ASRFactoryConfig selects and configures the active StreamingASR implementation.
type ASRFactoryConfig struct {
	Provider string // "" | "chunked_http" | "funasr" | "openai_realtime"
	WSURL    string // WebSocket URL for funasr / openai_realtime
	APIKey   string // optional bearer token for WS providers
	Model    string // optional model override for openai_realtime
	SpeechFn SpeechConfigFunc
}

// NewStreamingASR constructs the configured StreamingASR provider with graceful
// fallback to ChunkedHTTPASR when WebSocket providers lack required configuration.
func NewStreamingASR(cfg ASRFactoryConfig) StreamingASR {
	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	wsURL := strings.TrimSpace(cfg.WSURL)
	switch provider {
	case "funasr":
		if wsURL != "" {
			return NewFunASRWebSocketASR(FunASRConfig{
				WSURL:  wsURL,
				APIKey: cfg.APIKey,
			})
		}
		log.Printf("voicegw: CC_STREAM_ASR_PROVIDER=funasr requires CC_STREAM_ASR_WS_URL; falling back to chunked_http")
	case "openai_realtime":
		if wsURL != "" {
			return NewOpenAIRealtimeASR(OpenAIRealtimeConfig{
				WSURL:  wsURL,
				APIKey: cfg.APIKey,
				Model:  cfg.Model,
			})
		}
		log.Printf("voicegw: CC_STREAM_ASR_PROVIDER=openai_realtime requires CC_STREAM_ASR_WS_URL; falling back to chunked_http")
	case "", "chunked_http", "http":
		// Default provider below.
	default:
		log.Printf("voicegw: unknown CC_STREAM_ASR_PROVIDER=%q; falling back to chunked_http", provider)
	}
	return NewChunkedHTTPASR(cfg.SpeechFn, nil)
}
