package api

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
)

// Phase 4: AI Voicebot media execution primitives (/v1/calls/:uuid/bot/*).
// Provides TTS audio playback with strict magic-byte & size validation,
// synchronous <50ms barge-in interrupt (uuid_break), and seamless handoff to
// Phase 2 Go ACD (acd_park XML default).

const (
	maxBotTTSAudioBytes    = 4 << 20  // 4 MiB decoded audio cap
	maxBotSpeakBodyBytes   = 12 << 20 // HTTP JSON cap above 4 MiB base64 payload
	maxBotMediaPathLen     = 512
	maxBotHandoffReasonLen = 128
	botTTSFileTTL          = 30 * time.Minute
)

var (
	botAudioFileNameRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}\.(wav|mp3|ogg|flac)$`)
	botAudioDirSegRe   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
)

type botSpeakReq struct {
	AudioPath   string `json:"audio_path"`
	AudioBase64 string `json:"audio_base64"`
	Format      string `json:"format"`
	BargeIn     *bool  `json:"barge_in"`
	Leg         string `json:"leg"`
}

type botInterruptReq struct {
	All *bool `json:"all"`
}

type botHandoffReq struct {
	QueueID          uint64 `json:"queue_id"`
	MOHPath          string `json:"moh_path"`
	AnnouncementPath string `json:"announcement_path"`
	Reason           string `json:"reason"`
}

func (s *Server) botNow() time.Time {
	if s.botNowFn != nil {
		return s.botNowFn()
	}
	return time.Now()
}

func (s *Server) recordBotSpeakMetric() {
	if s.Metrics != nil && s.Metrics.BotSpeaksTotal != nil {
		s.Metrics.BotSpeaksTotal.Inc()
	}
}

func (s *Server) recordBotInterruptMetric() {
	if s.Metrics != nil && s.Metrics.BotInterruptsTotal != nil {
		s.Metrics.BotInterruptsTotal.Inc()
	}
}

func (s *Server) recordBotHandoffMetric() {
	if s.Metrics != nil && s.Metrics.BotHandoffsTotal != nil {
		s.Metrics.BotHandoffsTotal.Inc()
	}
}

// resolveBotTTSDirs returns (localDir, fsDir) where control-api writes
// synthesized TTS audio and FreeSWITCH reads it. When fsDir is empty, both
// sides share localDir.
func (s *Server) resolveBotTTSDirs() (string, string) {
	localDir := strings.TrimSpace(s.Cfg.BotTTSDir)
	fsDir := strings.TrimSpace(s.Cfg.BotTTSFSDir)
	if localDir == "" {
		if promptsDir := strings.TrimSpace(s.Cfg.PromptsDir); promptsDir != "" {
			localDir = filepath.Join(promptsDir, "bot-tts")
			if fsDir == "" && filepath.Clean(promptsDir) == "/data/prompts" {
				fsDir = "/etc/freeswitch/prompts/bot-tts"
			}
		} else {
			localDir = filepath.Join(os.TempDir(), "fscc-bot-tts")
		}
	}
	localDir = filepath.Clean(localDir)
	if fsDir != "" {
		fsDir = path.Clean(fsDir)
	}
	return localDir, fsDir
}

func nextMonotonicUnixNano(last *atomic.Int64, now int64) int64 {
	for {
		prev := last.Load()
		next := now
		if next <= prev {
			next = prev + 1
		}
		if last.CompareAndSwap(prev, next) {
			return next
		}
	}
}

func decodeBotAudioBase64(raw string) ([]byte, error) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return nil, errors.New("audio_base64 is empty")
	}
	// Fast upper-bound guard before allocating decode buffer (allows line-wrap whitespace).
	if len(cleaned) > (maxBotTTSAudioBytes/3+2)*4+(maxBotTTSAudioBytes/20) {
		return nil, errors.New("audio_base64 exceeds 4 MiB limit")
	}
	data, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil {
		return nil, errors.New("invalid audio_base64 encoding")
	}
	if len(data) == 0 {
		return nil, errors.New("audio_base64 is empty")
	}
	if len(data) > maxBotTTSAudioBytes {
		return nil, errors.New("audio_base64 exceeds 4 MiB limit")
	}
	return data, nil
}

func validateBotAudioMagic(format string, data []byte) error {
	switch format {
	case "wav":
		if len(data) < 12 || !bytes.Equal(data[0:4], []byte("RIFF")) || !bytes.Equal(data[8:12], []byte("WAVE")) {
			return errors.New("invalid wav audio: missing RIFF/WAVE header")
		}
		return nil
	case "mp3":
		// ID3v2 header or raw MPEG audio frame sync (0xFF followed by 0xE0 mask).
		if len(data) >= 3 && data[0] == 'I' && data[1] == 'D' && data[2] == '3' {
			return nil
		}
		if len(data) >= 2 && data[0] == 0xFF && (data[1]&0xE0) == 0xE0 {
			return nil
		}
		return errors.New("invalid mp3 audio: missing ID3 header or MPEG frame sync")
	default:
		return errors.New("format must be wav or mp3")
	}
}

func (s *Server) validateBotAudioPath(raw string) (string, error) {
	if hasControlChars(raw) {
		return "", errors.New("audio path contains invalid control characters")
	}
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", errors.New("audio path required")
	}
	if len(p) > maxBotMediaPathLen {
		return "", errors.New("audio path too long")
	}
	if strings.Contains(p, "..") || strings.ContainsAny(p, " \t\r\n\\'`\"${}|&<>?*[]") {
		return "", errors.New("invalid audio path")
	}
	if validated, err := validateSafeMediaPath(p); err == nil {
		return validated, nil
	}
	if strings.ContainsAny(p, ",;:") {
		return "", errors.New("invalid audio path")
	}
	localDir, fsDir := s.resolveBotTTSDirs()
	if isSafeAudioFileUnderDir(p, localDir) || (fsDir != "" && isSafeAudioFileUnderDir(p, fsDir)) {
		return p, nil
	}
	return "", errors.New("audio path outside allowed media directories")
}

func isSafeAudioFileUnderDir(candidate, dir string) bool {
	if candidate == "" || dir == "" {
		return false
	}
	cleanDir := filepath.Clean(dir)
	cleanCand := filepath.Clean(candidate)
	if cleanCand != candidate {
		return false
	}
	rel, err := filepath.Rel(cleanDir, cleanCand)
	if err != nil || rel == "" || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for i, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
		if i == len(parts)-1 {
			if !botAudioFileNameRe.MatchString(seg) {
				return false
			}
		} else if !botAudioDirSegRe.MatchString(seg) {
			return false
		}
	}
	return true
}

func sanitizeBotHandoffReason(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	runes := 0
	lastUnderscore := false
	for _, r := range strings.TrimSpace(raw) {
		if runes >= maxBotHandoffReasonLen {
			break
		}
		if r < 0x20 || r == 0x7f {
			continue
		}
		if unicode.IsSpace(r) {
			if b.Len() > 0 && !lastUnderscore {
				b.WriteByte('_')
				runes++
				lastUnderscore = true
			}
			continue
		}
		if strings.ContainsRune(",{}[];'\"\\`$|&<>=", r) {
			continue
		}
		b.WriteRune(r)
		runes++
		lastUnderscore = false
	}
	return strings.Trim(b.String(), "_")
}

func cleanupExpiredBotTTSFiles(dir string, cutoff time.Time) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	removed := 0
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		if !strings.HasPrefix(name, "bot-") || (!strings.HasSuffix(name, ".wav") && !strings.HasSuffix(name, ".mp3")) {
			continue
		}
		info, err := ent.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			if err := os.Remove(filepath.Join(dir, name)); err == nil {
				removed++
			}
		}
	}
	return removed
}

func (s *Server) triggerBotTTSCleanup(dir string, now time.Time) {
	if !s.botCleanupRunning.CompareAndSwap(false, true) {
		return
	}
	s.botCleanupWg.Add(1)
	go func() {
		defer s.botCleanupWg.Done()
		defer s.botCleanupRunning.Store(false)
		cleanupExpiredBotTTSFiles(dir, now.Add(-botTTSFileTTL))
	}()
}

// waitBotCleanup waits for any in-flight background TTS TTL cleanup goroutine
// (used by unit tests for deterministic cleanup assertions and teardown).
func (s *Server) waitBotCleanup() {
	s.botCleanupWg.Wait()
}

// botSpeak handles POST /v1/calls/:uuid/bot/speak — plays synthesized TTS
// (base64 WAV/MP3) or an allowlisted audio file onto the call leg via
// non-blocking `bgapi uuid_broadcast`, optionally stopping active playback first
// when barge_in is enabled (default true).
func (s *Server) botSpeak(c *gin.Context) {
	callUUID := c.Param("uuid")
	if hasControlChars(callUUID) || !uuidRe.MatchString(callUUID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid call_id"})
		return
	}

	if c.Request.Body != nil {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBotSpeakBodyBytes)
	}
	var req botSpeakReq
	if err := c.ShouldBindJSON(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "request body exceeds maximum size"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}

	if hasControlChars(req.Leg) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid leg"})
		return
	}
	leg := strings.ToLower(strings.TrimSpace(req.Leg))
	if leg == "" {
		leg = "aleg"
	}
	if leg != "aleg" && leg != "bleg" && leg != "both" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "leg must be aleg, bleg, or both"})
		return
	}

	if hasControlChars(req.Format) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid format"})
		return
	}
	format := strings.ToLower(strings.TrimSpace(req.Format))
	if format == "" {
		format = "wav"
	}
	if format != "wav" && format != "mp3" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "format must be wav or mp3"})
		return
	}

	bargeIn := req.BargeIn == nil || *req.BargeIn

	audioB64 := strings.TrimSpace(req.AudioBase64)
	audioPathRaw := strings.TrimSpace(req.AudioPath)
	if audioB64 == "" && audioPathRaw == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "audio_path or audio_base64 is required"})
		return
	}
	if audioB64 != "" && audioPathRaw != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "provide either audio_path or audio_base64, not both"})
		return
	}

	var (
		audioBytes   []byte
		resolvedPath string
	)
	if audioB64 != "" {
		decoded, err := decodeBotAudioBase64(audioB64)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if err := validateBotAudioMagic(format, decoded); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		audioBytes = decoded
	} else {
		validated, err := s.validateBotAudioPath(req.AudioPath)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid audio_path: " + err.Error()})
			return
		}
		resolvedPath = validated
	}

	if s.ESL == nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "ESL unavailable"})
		return
	}

	if len(audioBytes) > 0 {
		localDir, fsDir := s.resolveBotTTSDirs()
		if err := os.MkdirAll(localDir, 0o750); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "create bot tts dir: " + err.Error()})
			return
		}
		now := s.botNow()
		ts := nextMonotonicUnixNano(&s.botLastFileTS, now.UnixNano())
		filename := fmt.Sprintf("bot-%s-%d.%s", callUUID, ts, format)
		localPath := filepath.Join(localDir, filename)
		if err := os.WriteFile(localPath, audioBytes, 0o644); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "write bot tts audio: " + err.Error()})
			return
		}
		s.triggerBotTTSCleanup(localDir, now)

		if fsDir != "" {
			resolvedPath = path.Join(fsDir, filename)
		} else {
			resolvedPath = localPath
		}
		if hasControlChars(resolvedPath) || strings.ContainsAny(resolvedPath, " \t\r\n") {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "resolved bot tts path contains unsafe characters"})
			return
		}
	}

	if bargeIn {
		// Best-effort stop of any prior bot utterance before starting the next one.
		if _, err := s.runACDAPI(fmt.Sprintf("uuid_break %s all", callUUID)); err != nil {
			log.Printf("voicebot speak: best-effort uuid_break uuid=%s: %v", callUUID, err)
		}
	}

	_, jobUUID, err := s.runACDBgapi(fmt.Sprintf("uuid_broadcast %s %s %s", callUUID, resolvedPath, leg))
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}

	s.recordBotSpeakMetric()
	c.JSON(http.StatusOK, gin.H{
		"ok":       true,
		"uuid":     callUUID,
		"path":     resolvedPath,
		"barge_in": bargeIn,
		"job_uuid": jobUUID,
	})
}

// botInterrupt handles POST /v1/calls/:uuid/bot/interrupt — executes
// synchronous `uuid_break` for <50ms barge-in latency.
func (s *Server) botInterrupt(c *gin.Context) {
	callUUID := c.Param("uuid")
	if hasControlChars(callUUID) || !uuidRe.MatchString(callUUID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid call_id"})
		return
	}

	var req botInterruptReq
	if c.Request.Body != nil {
		if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
			return
		}
	}
	breakAll := req.All == nil || *req.All

	cmd := fmt.Sprintf("uuid_break %s", callUUID)
	if breakAll {
		cmd = fmt.Sprintf("uuid_break %s all", callUUID)
	}
	if _, err := s.runACDAPI(cmd); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}

	s.recordBotInterruptMetric()
	c.JSON(http.StatusOK, gin.H{
		"ok":          true,
		"uuid":        callUUID,
		"interrupted": true,
	})
}

// botHandoff handles POST /v1/calls/:uuid/bot/handoff — stops active bot
// playback, attaches queue/reason/MOH channel variables, plays an optional
// handoff announcement, and transfers the caller to `acd_park XML default` so
// Phase 2 Go ACD dispatches a human agent.
func (s *Server) botHandoff(c *gin.Context) {
	callUUID := c.Param("uuid")
	if hasControlChars(callUUID) || !uuidRe.MatchString(callUUID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid call_id"})
		return
	}

	var req botHandoffReq
	if c.Request.Body != nil {
		if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
			return
		}
	}

	var mohPath string
	if req.MOHPath != "" {
		if hasControlChars(req.MOHPath) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid moh_path: contains invalid control characters"})
			return
		}
		if strings.TrimSpace(req.MOHPath) != "" {
			validated, err := validateSafeMediaPath(req.MOHPath)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid moh_path: " + err.Error()})
				return
			}
			mohPath = validated
		}
	}

	var announcementPath string
	if req.AnnouncementPath != "" {
		if hasControlChars(req.AnnouncementPath) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid announcement_path: contains invalid control characters"})
			return
		}
		if strings.TrimSpace(req.AnnouncementPath) != "" {
			validated, err := s.validateBotAudioPath(req.AnnouncementPath)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid announcement_path: " + err.Error()})
				return
			}
			announcementPath = validated
		}
	}

	reason := sanitizeBotHandoffReason(req.Reason)

	if s.ESL == nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "ESL unavailable"})
		return
	}

	// 1. Stop any active bot playback (best-effort if idle).
	if _, err := s.runACDAPI(fmt.Sprintf("uuid_break %s all", callUUID)); err != nil {
		log.Printf("voicebot handoff: best-effort uuid_break uuid=%s: %v", callUUID, err)
	}

	// 2. Attach target ACD queue ID when specified.
	if req.QueueID > 0 {
		if _, err := s.runACDAPI(fmt.Sprintf("uuid_setvar %s cc_acd_queue_id %d", callUUID, req.QueueID)); err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
			return
		}
	}

	// 3. Attach sanitized handoff reason.
	if reason != "" {
		if _, err := s.runACDAPI(fmt.Sprintf("uuid_setvar %s cc_bot_handoff_reason %s", callUUID, reason)); err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
			return
		}
	}

	// 4. Configure custom MOH for both FreeSWITCH hold_music and 26_acd_park.xml (${cc_acd_moh}).
	if mohPath != "" {
		if _, err := s.runACDAPI(fmt.Sprintf("uuid_setvar %s hold_music %s", callUUID, mohPath)); err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
			return
		}
		if _, err := s.runACDAPI(fmt.Sprintf("uuid_setvar %s cc_acd_moh %s", callUUID, mohPath)); err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
			return
		}
	}

	// 5. Play optional handoff announcement onto the caller A-leg.
	if announcementPath != "" {
		if _, err := s.runACDAPI(fmt.Sprintf("uuid_broadcast %s %s aleg", callUUID, announcementPath)); err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
			return
		}
	}

	// 6. Transfer caller cleanly into Phase 2 Go ACD park extension.
	if _, err := s.runACDAPI(fmt.Sprintf("uuid_transfer %s acd_park XML default", callUUID)); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}

	s.recordBotHandoffMetric()
	c.JSON(http.StatusOK, gin.H{
		"ok":          true,
		"uuid":        callUUID,
		"queue_id":    req.QueueID,
		"transferred": true,
	})
}
