// Package voicegw implements the pluggable real-time voice AI gateway for cc-service:
// PCM16LE stereo de-interleaving, RMS VAD micro-chunking, pluggable streaming ASR
// providers, real-time KB agent assist, compliance/sentiment alerting, and streaming AMD.
package voicegw

import (
	"encoding/binary"
	"math"
)

// DeinterleaveStereoPCM16LE splits interleaved stereo PCM16LE bytes ([L0, R0, L1, R1, ...])
// into separate mono PCM16LE tracks: left (customer) and right (agent).
// Any trailing incomplete stereo frame (<4 bytes) is safely ignored.
func DeinterleaveStereoPCM16LE(pcm []byte) (left, right []byte) {
	frames := len(pcm) / 4
	if frames == 0 {
		return nil, nil
	}
	left = make([]byte, frames*2)
	right = make([]byte, frames*2)
	for i := 0; i < frames; i++ {
		off := i * 4
		dst := i * 2
		left[dst] = pcm[off]
		left[dst+1] = pcm[off+1]
		right[dst] = pcm[off+2]
		right[dst+1] = pcm[off+3]
	}
	return left, right
}

// FrameRMS computes the normalized Root-Mean-Square amplitude in [0, 1] of a mono
// signed 16-bit little-endian PCM frame.
func FrameRMS(pcm []byte) float64 {
	n := len(pcm) / 2
	if n == 0 {
		return 0
	}
	var sum float64
	for i := 0; i < n; i++ {
		s := int16(binary.LittleEndian.Uint16(pcm[i*2 : i*2+2]))
		f := float64(s)
		sum += f * f
	}
	return math.Sqrt(sum/float64(n)) / 32768.0
}

// EncodePCM16ToWAV wraps raw PCM16LE audio bytes in a standard 44-byte RIFF/WAVE header.
func EncodePCM16ToWAV(pcm []byte, sampleRate, channels int) []byte {
	if sampleRate <= 0 {
		sampleRate = 8000
	}
	if channels <= 0 {
		channels = 1
	}
	dataLen := len(pcm)
	byteRate := sampleRate * channels * 2
	blockAlign := channels * 2

	wav := make([]byte, 44+dataLen)
	copy(wav[0:4], "RIFF")
	binary.LittleEndian.PutUint32(wav[4:8], uint32(36+dataLen))
	copy(wav[8:12], "WAVE")
	copy(wav[12:16], "fmt ")
	binary.LittleEndian.PutUint32(wav[16:20], 16) // PCM fmt chunk size
	binary.LittleEndian.PutUint16(wav[20:22], 1)  // PCM linear quantization
	binary.LittleEndian.PutUint16(wav[22:24], uint16(channels))
	binary.LittleEndian.PutUint32(wav[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(wav[28:32], uint32(byteRate))
	binary.LittleEndian.PutUint16(wav[32:34], uint16(blockAlign))
	binary.LittleEndian.PutUint16(wav[34:36], 16) // bits per sample
	copy(wav[36:40], "data")
	binary.LittleEndian.PutUint32(wav[40:44], uint32(dataLen))
	copy(wav[44:], pcm)
	return wav
}

// AudioChunk is one VAD-segmented utterance slice in mono PCM16LE format.
type AudioChunk struct {
	PCM       []byte
	StartedMS int
	EndedMS   int
	IsFinal   bool
}

// VADConfig tunes energy/RMS speech onset, silence hangover, and bounded flushing.
type VADConfig struct {
	SampleRate        int     // 8000 or 16000 Hz (default 8000)
	SpeechThreshold   float64 // normalized RMS threshold in [0, 1] (default 0.015)
	MinSpeechMS       int     // minimum active speech to emit (default 240ms)
	SilenceHangoverMS int     // trailing silence before finalizing utterance (default 400ms)
	MaxUtteranceMS    int     // hard flush bound for continuous speech (default 3000ms)
}

func (c VADConfig) normalized() VADConfig {
	if c.SampleRate != 16000 {
		c.SampleRate = 8000
	}
	if c.SpeechThreshold <= 0 {
		c.SpeechThreshold = 0.015
	}
	if c.MinSpeechMS <= 0 {
		c.MinSpeechMS = 240
	}
	if c.SilenceHangoverMS <= 0 {
		c.SilenceHangoverMS = 400
	}
	if c.MaxUtteranceMS <= 0 {
		c.MaxUtteranceMS = 3000
	}
	if c.MaxUtteranceMS < c.MinSpeechMS {
		c.MaxUtteranceMS = c.MinSpeechMS
	}
	return c
}

// VADSegmenter splits a continuous mono PCM16LE stream into bounded speech utterances
// using 20ms RMS energy analysis with silence hangover and hard max-duration flushing.
type VADSegmenter struct {
	cfg           VADConfig
	frameMS       int
	frameBytes    int
	pending       []byte
	preRoll       []byte
	buf           []byte
	inSpeech      bool
	offsetMS      int
	utterStartMS  int
	speechMS      int
	silenceMS     int
	bufferedMS    int
}

// NewVADSegmenter creates a stateful VAD micro-chunker for a single mono PCM16LE track.
func NewVADSegmenter(cfg VADConfig) *VADSegmenter {
	c := cfg.normalized()
	const frameMS = 20
	frameBytes := (c.SampleRate * frameMS / 1000) * 2
	maxBytes := (c.SampleRate * c.MaxUtteranceMS / 1000) * 2
	return &VADSegmenter{
		cfg:        c,
		frameMS:    frameMS,
		frameBytes: frameBytes,
		buf:        make([]byte, 0, maxBytes+frameBytes),
	}
}

// Feed ingests raw mono PCM16LE bytes and returns any finalized utterance chunks.
func (v *VADSegmenter) Feed(pcm []byte) []AudioChunk {
	if len(pcm) == 0 {
		return nil
	}
	v.pending = append(v.pending, pcm...)
	var out []AudioChunk
	for len(v.pending) >= v.frameBytes {
		frame := v.pending[:v.frameBytes]
		v.pending = v.pending[v.frameBytes:]
		if chunk := v.processFrame(frame); chunk != nil {
			out = append(out, *chunk)
		}
	}
	// Compact pending slice so backing array never grows unboundedly.
	if len(v.pending) == 0 {
		v.pending = v.pending[:0]
	} else if cap(v.pending) > v.frameBytes*8 {
		rem := make([]byte, len(v.pending))
		copy(rem, v.pending)
		v.pending = rem
	}
	return out
}

func (v *VADSegmenter) processFrame(frame []byte) *AudioChunk {
	rms := FrameRMS(frame)
	isSpeech := rms >= v.cfg.SpeechThreshold
	frameStartMS := v.offsetMS
	v.offsetMS += v.frameMS

	if !v.inSpeech {
		if !isSpeech {
			// Retain a single 20ms pre-roll frame so initial consonant onset is preserved.
			v.preRoll = append(v.preRoll[:0], frame...)
			return nil
		}
		v.inSpeech = true
		v.buf = v.buf[:0]
		v.speechMS = 0
		v.silenceMS = 0
		v.bufferedMS = 0
		if len(v.preRoll) > 0 {
			v.buf = append(v.buf, v.preRoll...)
			v.utterStartMS = frameStartMS - v.frameMS
			if v.utterStartMS < 0 {
				v.utterStartMS = 0
			}
			v.bufferedMS += v.frameMS
			v.preRoll = v.preRoll[:0]
		} else {
			v.utterStartMS = frameStartMS
		}
	}

	v.buf = append(v.buf, frame...)
	v.bufferedMS += v.frameMS
	if isSpeech {
		v.speechMS += v.frameMS
		v.silenceMS = 0
	} else {
		v.silenceMS += v.frameMS
	}

	// Finalize on trailing silence hangover.
	if v.silenceMS >= v.cfg.SilenceHangoverMS {
		if v.speechMS >= v.cfg.MinSpeechMS {
			return v.emit(true)
		}
		v.resetUtterance()
		return nil
	}

	// Hard flush bound for continuous speech without pauses.
	if v.bufferedMS >= v.cfg.MaxUtteranceMS {
		if v.speechMS >= v.cfg.MinSpeechMS {
			return v.emit(true)
		}
		v.resetUtterance()
		return nil
	}
	return nil
}

// Flush emits any buffered active speech remaining when the stream ends.
func (v *VADSegmenter) Flush() *AudioChunk {
	if len(v.pending) >= 2 && v.inSpeech {
		even := len(v.pending) &^ 1
		v.buf = append(v.buf, v.pending[:even]...)
		v.offsetMS += even * 1000 / (v.cfg.SampleRate * 2)
		v.pending = v.pending[:0]
	}
	if !v.inSpeech || v.speechMS < v.cfg.MinSpeechMS || len(v.buf) == 0 {
		v.resetUtterance()
		return nil
	}
	return v.emit(true)
}

func (v *VADSegmenter) emit(isFinal bool) *AudioChunk {
	pcmCopy := make([]byte, len(v.buf))
	copy(pcmCopy, v.buf)
	chunk := &AudioChunk{
		PCM:       pcmCopy,
		StartedMS: v.utterStartMS,
		EndedMS:   v.offsetMS,
		IsFinal:   isFinal,
	}
	v.resetUtterance()
	return chunk
}

func (v *VADSegmenter) resetUtterance() {
	v.inSpeech = false
	v.buf = v.buf[:0]
	v.speechMS = 0
	v.silenceMS = 0
	v.bufferedMS = 0
}
