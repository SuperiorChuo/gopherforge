package voicebot

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/go-admin-kit/services/cc/internal/config"
	"github.com/go-admin-kit/services/shared/pkg/observability"
)

const (
	ttsRequestTimeout  = 15 * time.Second
	ttsMaxAudioBytes   = 4 << 20 // matches freeswitch-cc control-api 4 MiB BotSpeak cap
	minSentenceRunes   = 6
	maxSoftChunkRunes  = 80
	defaultSpeakWindow = 3 * time.Second
)

// SpeechSettingsFunc reads hot-reloaded cc.tts / cc.asr runtime settings.
type SpeechSettingsFunc func(ctx context.Context) config.SpeechSettings

// TTSSynthesizer synthesizes text chunks to WAV/MP3 audio for FreeSWITCH BotSpeak.
type TTSSynthesizer interface {
	Enabled(ctx context.Context) bool
	Synthesize(ctx context.Context, text, model, voice string) (audio []byte, format string, err error)
}

// OpenAITTSSynthesizer calls an OpenAI-compatible POST /v1/audio/speech endpoint.
type OpenAITTSSynthesizer struct {
	speechFn SpeechSettingsFunc
	http     *http.Client
}

// NewOpenAITTSSynthesizer constructs a streaming-friendly TTS synthesizer backed by config.SpeechReader.
func NewOpenAITTSSynthesizer(speechFn SpeechSettingsFunc, httpClient *http.Client) *OpenAITTSSynthesizer {
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout:   ttsRequestTimeout,
			Transport: observability.WrapHTTPTransport(nil),
		}
	}
	return &OpenAITTSSynthesizer{
		speechFn: speechFn,
		http:     httpClient,
	}
}

// Enabled reports whether a TTS base URL is currently configured in system_settings or env.
func (s *OpenAITTSSynthesizer) Enabled(ctx context.Context) bool {
	if s == nil || s.speechFn == nil {
		return false
	}
	return strings.TrimSpace(s.speechFn(ctx).TTSURL) != ""
}

// Synthesize calls POST {TTSURL}/v1/audio/speech with response_format="wav" and validates magic bytes.
func (s *OpenAITTSSynthesizer) Synthesize(ctx context.Context, text, model, voice string) ([]byte, string, error) {
	if s == nil || s.speechFn == nil {
		return nil, "", errors.New("tts synthesizer not configured")
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, "", errors.New("tts text is empty")
	}
	sp := s.speechFn(ctx)
	baseURL := strings.TrimRight(strings.TrimSpace(sp.TTSURL), "/")
	if baseURL == "" {
		return nil, "", errors.New("tts url is not configured")
	}
	if strings.TrimSpace(model) == "" {
		model = sp.TTSModel
	}
	if strings.TrimSpace(model) == "" {
		model = "tts-1"
	}
	if strings.TrimSpace(voice) == "" {
		voice = sp.TTSVoice
	}
	if strings.TrimSpace(voice) == "" {
		voice = "alloy"
	}

	payload, err := json.Marshal(map[string]any{
		"model":           model,
		"input":           text,
		"voice":           voice,
		"response_format": "wav",
	})
	if err != nil {
		return nil, "", err
	}

	reqCtx, cancel := context.WithTimeout(ctx, ttsRequestTimeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, baseURL+"/v1/audio/speech", bytes.NewReader(payload))
	if err != nil {
		return nil, "", err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(sp.TTSKey) != "" {
		httpReq.Header.Set("Authorization", "Bearer "+strings.TrimSpace(sp.TTSKey))
	}

	resp, err := s.http.Do(httpReq)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	// Read at most ttsMaxAudioBytes+1 so oversized responses are explicitly detected.
	data, err := io.ReadAll(io.LimitReader(resp.Body, ttsMaxAudioBytes+1))
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(data))
		if len(msg) > 256 {
			msg = msg[:256]
		}
		return nil, "", fmt.Errorf("tts status %d: %s", resp.StatusCode, msg)
	}
	if len(data) == 0 {
		return nil, "", errors.New("tts returned empty audio")
	}
	if len(data) > ttsMaxAudioBytes {
		return nil, "", fmt.Errorf("tts audio exceeds %d byte cap", ttsMaxAudioBytes)
	}
	format, ok := DetectAudioFormat(data)
	if !ok {
		return nil, "", errors.New("tts returned unsupported audio format (expected wav or mp3)")
	}
	return data, format, nil
}

// DetectAudioFormat inspects WAV/MP3 magic bytes matching freeswitch-cc control-api validation.
func DetectAudioFormat(data []byte) (string, bool) {
	if len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WAVE" {
		return "wav", true
	}
	if len(data) >= 3 && string(data[0:3]) == "ID3" {
		return "mp3", true
	}
	if len(data) >= 2 && data[0] == 0xFF && (data[1]&0xE0) == 0xE0 {
		return "mp3", true
	}
	return "", false
}

// EstimateAudioDuration estimates playback duration for barge-in tracking.
func EstimateAudioDuration(audio []byte, format string) time.Duration {
	if format == "wav" && len(audio) > 44 {
		byteRate := binary.LittleEndian.Uint32(audio[28:32])
		if byteRate > 0 {
			sec := float64(len(audio)-44) / float64(byteRate)
			dur := time.Duration(sec * float64(time.Second))
			if dur < 500*time.Millisecond {
				return 500 * time.Millisecond
			}
			if dur > 30*time.Second {
				return 30 * time.Second
			}
			return dur
		}
	}
	return defaultSpeakWindow
}

// SplitSentences extracts complete speakable sentences from a streaming LLM buffer
// on Chinese/English sentence terminators (。！？.!?\n；;) with min-chunk buffering
// so tiny fragments do not over-invoke TTS, and soft clause splitting for long runs.
func SplitSentences(buf string, flush bool) (sentences []string, remainder string) {
	runes := []rune(buf)
	n := len(runes)
	if n == 0 {
		return nil, ""
	}

	start := 0
	var pending string
	emit := func(seg string, force bool) {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			return
		}
		if pending != "" {
			if needsSpaceJoin(pending, seg) {
				pending = pending + " " + seg
			} else {
				pending += seg
			}
		} else {
			pending = seg
		}
		if force || len([]rune(pending)) >= minSentenceRunes {
			sentences = append(sentences, pending)
			pending = ""
		}
	}

	for i := 0; i < n; i++ {
		r := runes[i]
		if isSentenceTerminator(runes, i) {
			// Consume trailing closing quotes/brackets/consecutive punctuation into the same sentence.
			end := i + 1
			for end < n && isTrailingPunct(runes[end]) {
				end++
			}
			emit(string(runes[start:end]), false)
			start = end
			i = end - 1
			continue
		}
		// Prevent unbounded wait on long unpunctuated utterances by breaking at the latest soft separator.
		if i-start+1 >= maxSoftChunkRunes {
			splitAt := -1
			for j := i; j >= start+minSentenceRunes; j-- {
				if isSoftBreak(runes[j]) {
					splitAt = j + 1
					break
				}
			}
			if splitAt > start {
				emit(string(runes[start:splitAt]), false)
				start = splitAt
			}
		}
		_ = r
	}

	tail := string(runes[start:])
	if flush {
		emit(tail, true)
		if pending != "" {
			sentences = append(sentences, pending)
			pending = ""
		}
		return sentences, ""
	}

	// Keep any buffered tiny prefix merged in front of the remaining partial sentence.
	if pending != "" {
		trimmedTail := strings.TrimLeftFunc(tail, unicode.IsSpace)
		if trimmedTail == "" {
			remainder = pending
		} else if needsSpaceJoin(pending, trimmedTail) {
			remainder = pending + " " + trimmedTail
		} else {
			remainder = pending + trimmedTail
		}
	} else {
		remainder = tail
	}
	return sentences, remainder
}

func isSentenceTerminator(runes []rune, idx int) bool {
	r := runes[idx]
	switch r {
	case '。', '！', '？', '；', '!', '?', ';', '\n':
		return true
	case '.':
		// Avoid splitting decimal numbers like 3.14 or version numbers like 2.0.
		if idx > 0 && idx+1 < len(runes) && unicode.IsDigit(runes[idx-1]) && unicode.IsDigit(runes[idx+1]) {
			return false
		}
		return true
	default:
		return false
	}
}

func isTrailingPunct(r rune) bool {
	switch r {
	case '”', '’', '」', '』', '）', ')', '"', '\'', '!', '?', '！', '？', '。':
		return true
	default:
		return false
	}
}

func isSoftBreak(r rune) bool {
	switch r {
	case '，', ',', '、', '：', ':', ' ':
		return true
	default:
		return false
	}
}

func needsSpaceJoin(a, b string) bool {
	ra := []rune(a)
	rb := []rune(b)
	if len(ra) == 0 || len(rb) == 0 {
		return false
	}
	last := ra[len(ra)-1]
	first := rb[0]
	return last < 128 && first < 128 && !unicode.IsSpace(last) && !unicode.IsSpace(first)
}
