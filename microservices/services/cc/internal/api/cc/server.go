// Package api wires cc-service HTTP handlers: the freeswitch-cc webhook
// receiver (HMAC-signed, no JWT) and admin endpoints (gateway/JWT auth).
package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/cc/internal/acd"
	"github.com/go-admin-kit/services/cc/internal/authjwt"
	"github.com/go-admin-kit/services/cc/internal/config"
	"github.com/go-admin-kit/services/cc/internal/dialer"
	"github.com/go-admin-kit/services/cc/internal/fsclient"
	"github.com/go-admin-kit/services/cc/internal/hub"
	ccstorage "github.com/go-admin-kit/services/cc/internal/storage"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"github.com/go-admin-kit/services/cc/internal/voicebot"
	"github.com/go-admin-kit/services/cc/internal/voicegw"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	"github.com/go-admin-kit/services/shared/pkg/wsticket"
)

type Server struct {
	Store            *store.Store
	FS               *fsclient.Client
	Secret           string // JWT secret（auth-service 同源）
	WebhookSecret    string // HMAC secret（freeswitch-cc 同源）
	CDRAuth          string // mod_json_cdr Basic 凭据 "user:pass"；空=不鉴权（dev）
	CIDAuth          string // mod_cidlookup 凭据（"user:pass" 或 token）；空时生产回落 CDRAuth，均空 fail closed
	AuthVerifier     *authjwt.Verifier
	WSAllowedOrigins []string
	// ProductionMode 生产环境标记。为 true 时，上面几个密钥缺失的端点直接
	// 拒绝请求（fail closed），不再沿用开发环境"空密钥即免鉴权"的便利——
	// 否则少配一个变量就等于把写话单/写账/查通讯录的入口开放给任何人。
	ProductionMode bool

	// Hub 把话务事件实时推坐席浏览器（来电弹屏底座）。为空时推送静默跳过，
	// 便于单测复用 newTestServer 不必装 hub。
	Hub *hub.Hub

	// Speech TTS/ASR 运行时配置：system_settings（cc.tts/cc.asr）热生效，
	// CC_TTS_*/CC_ASR_* 环境变量兜底（控制台「系统设置→呼叫中心」页配置）。
	Speech *config.SpeechReader
	// QCLLM 语义质检 LLM 热配置读取器（system_settings cc.qc_llm → CC_QC_LLM_* → ai.provider）。
	QCLLM *config.QCLLMReader
	// WebPhone 软电话热配置读取器（system_settings cc.webphone → CC_SIP_*/CC_ICE_SERVERS_JSON）。
	WebPhone *config.WebPhoneReader
	// InternalToken 给 notify-service 调语音通知内部端点（X-Internal-Token）。
	// 空=内部端点 503，拒绝裸奔。
	InternalToken string
	// WebPhone 软电话配置与自动质检/LLM 质检选项
	SIPDomain         string
	SIPWSSURL         string
	ICEServersJSON    string
	TurnURLs          []string
	TurnSecret        string
	TurnTTL           time.Duration
	AutoQCEnabled     bool
	QCLLMURL          string
	QCLLMKey          string
	QCLLMModel        string
	RecordingStore    ccstorage.RecordingStore
	RecordingArchiver *RecordingArchiver
	// WSTickets 签发与单次消费 /api/v1/cc/ws 握手票据（避免长期 JWT 暴露在 URL Query 中）。
	WSTickets     *wsticket.Store
	wsTicketsOnce sync.Once
	// VoiceGW handles FreeSWITCH mod_audio_stream real-time audio AI sessions.
	VoiceGW     *voicegw.Gateway
	voiceGWOnce sync.Once
	// ACD drives distributed queueing, omnichannel agent capacity, and routing.
	ACD     *acd.Engine
	acdOnce sync.Once
	// Dialer drives progressive/predictive outbound pacing and caller-ID pool rotation.
	Dialer     *dialer.Worker
	dialerOnce sync.Once
	// VoiceBot orchestrates Phase 4 AI Voicebot sessions, streaming TTS, barge-in, and ACD handoff.
	VoiceBot     *voicebot.Engine
	voiceBotOnce sync.Once
	// Phase 3 Kamailio SBC / rtpengine topology metadata & tenant concurrent call quota metrics.
	SBCEnabled              bool
	SBCHost                 string
	SBCWSSURL               string
	RTPEngineEnabled        bool
	RTPEngineHost           string
	tenantCallLimitRejected atomic.Uint64
}

func (s *Server) acdEngine() *acd.Engine {
	s.acdOnce.Do(func() {
		if s.ACD == nil {
			s.ACD = acd.NewEngine(acd.EngineConfig{
				Store: s.Store,
				FS:    s.FS,
				Hub:   s.Hub,
			})
		}
	})
	return s.ACD
}

func (s *Server) dialerWorker() *dialer.Worker {
	s.dialerOnce.Do(func() {
		if s.Dialer == nil {
			s.Dialer = dialer.NewWorker(dialer.WorkerConfig{
				Store: s.Store,
				ACD:   s.acdEngine(),
				FS:    s.FS,
				Hub:   s.Hub,
			})
		}
	})
	return s.Dialer
}

func (s *Server) voiceBotEngine() *voicebot.Engine {
	s.voiceBotOnce.Do(func() {
		if s.VoiceBot == nil {
			var tts voicebot.TTSSynthesizer
			if s.Speech != nil {
				tts = voicebot.NewOpenAITTSSynthesizer(s.Speech.Settings, nil)
			}
			s.VoiceBot = voicebot.NewEngine(voicebot.EngineConfig{
				Store: s.Store,
				FS:    s.FS,
				Hub:   s.Hub,
				ACD:   s.acdEngine(),
				TTS:   tts,
			})
		}
	})
	return s.VoiceBot
}

func (s *Server) voiceGateway() *voicegw.Gateway {
	s.voiceGWOnce.Do(func() {
		if s.VoiceGW == nil {
			var speechFn voicegw.SpeechConfigFunc
			if s.Speech != nil {
				speechFn = s.Speech.Settings
			}
			vb := s.voiceBotEngine()
			s.VoiceGW = voicegw.NewGateway(voicegw.GatewayConfig{
				Store:           s.Store,
				Hub:             s.Hub,
				ASR:             voicegw.NewChunkedHTTPASR(speechFn, nil),
				FS:              s.FS,
				OnCustomerAudio: vb.OnCustomerAudioActivity,
				OnTranscript:    vb.OnLiveTranscript,
			})
		}
	})
	return s.VoiceGW
}

func (s *Server) wsTicketStore() *wsticket.Store {
	s.wsTicketsOnce.Do(func() {
		if s.WSTickets == nil {
			s.WSTickets = wsticket.NewStore()
		}
	})
	return s.WSTickets
}

// ---- envelope helpers (统一 {code,message,data}，与核心服务一致) ----

func ok(c *gin.Context, data any) {
	c.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": data})
}

func fail(c *gin.Context, status int, msg string) {
	c.JSON(status, gin.H{"code": status, "message": msg})
}

// ---- health ----

func (s *Server) HealthLive(c *gin.Context) {
	ok(c, gin.H{"status": "alive", "service": "cc-service", "time": time.Now().Format(time.RFC3339)})
}

func (s *Server) HealthReady(c *gin.Context) {
	sqlDB, err := s.Store.DB().DB()
	if err != nil {
		fail(c, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		fail(c, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	ok(c, gin.H{"status": "ready"})
}

// ---- webhook (freeswitch-cc → 本服务；HMAC 验签，非 JWT) ----

type webhookEnvelope struct {
	Event   string         `json:"event"`
	Source  string         `json:"source"`
	SentAt  string         `json:"sent_at"`
	Payload map[string]any `json:"payload"`
}

// Webhook handles POST /api/v1/cc/webhook.
func (s *Server) Webhook(c *gin.Context) {
	// 生产环境没配 HMAC 密钥：验签无从进行，直接关端点而不是放行明文事件。
	if s.ProductionMode && s.WebhookSecret == "" {
		fail(c, http.StatusServiceUnavailable, "webhook disabled: CC_WEBHOOK_SECRET is not configured")
		return
	}

	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
	if err != nil {
		fail(c, http.StatusBadRequest, "read body failed")
		return
	}

	if s.WebhookSecret != "" {
		sig := strings.TrimPrefix(c.GetHeader("X-CC-Signature"), "sha256=")
		mac := hmac.New(sha256.New, []byte(s.WebhookSecret))
		_, _ = mac.Write(raw)
		want := hex.EncodeToString(mac.Sum(nil))
		if sig == "" || !hmac.Equal([]byte(sig), []byte(want)) {
			fail(c, http.StatusUnauthorized, "invalid signature")
			return
		}
	}

	var env webhookEnvelope
	if err := json.Unmarshal(raw, &env); err != nil || env.Event == "" {
		fail(c, http.StatusBadRequest, "invalid envelope")
		return
	}
	if env.Payload == nil {
		env.Payload = map[string]any{}
	}
	callID, _ := env.Payload["call_id"].(string)

	// 原始事件留档（含 call.test 等非话单事件）
	_ = s.Store.LogWebhook(c.Request.Context(), env.Event, callID, string(raw))

	if env.Event == "call.test" {
		ok(c, gin.H{"accepted": true, "stored": false})
		return
	}

	now := time.Now()
	switch env.Event {
	case "fs.restarted":
		s.pushRealtimePayload(c.Request.Context(), env.Event, env.Payload, now)
		ok(c, gin.H{"accepted": true, "stored": false, "broadcast": true})
		return
	case "agent.registered", "agent.unregistered", "queue.event",
		"call.bridged", "call.unbridged", "call.hold", "call.unhold", "call.dtmf",
		"voice.stream.started", "voice.stream.stopped":
		s.pushRealtimePayload(c.Request.Context(), env.Event, env.Payload, now)
		ok(c, gin.H{"accepted": true, "stored": false, "broadcast": true})
		return
	case "call.amd":
		if callID != "" && s.Dialer != nil {
			tid := store.EnsureTenant(uintFrom(env.Payload["tenant_id"]))
			s.Dialer.OnCallEvent(c.Request.Context(), "call.amd", tid, callID, env.Payload)
		}
		s.pushRealtimePayload(c.Request.Context(), env.Event, env.Payload, now)
		ok(c, gin.H{"accepted": true, "stored": false, "broadcast": true})
		return
	case "call.ringing", "call.answered", "call.hangup", "call.early_media",
		"recording.ready", "recording.paused", "recording.resumed":
		if callID == "" {
			ok(c, gin.H{"accepted": true, "stored": false})
			return
		}
	default:
		ok(c, gin.H{"accepted": true, "stored": false})
		return
	}

	rec := &store.Call{
		TenantID:  store.EnsureTenant(uintFrom(env.Payload["tenant_id"])),
		CallID:    callID,
		Direction: strFrom(env.Payload["direction"]),
		Caller:    strFrom(env.Payload["caller"]),
		Callee:    strFrom(env.Payload["callee"]),
		AgentExt:  strFrom(env.Payload["agent_ext"]),
		Queue:     strFrom(env.Payload["queue"]),
		Recording: strFrom(env.Payload["recording"]),
	}
	// 租户归属：payload 未带 tenant_id 时先按已有话单，再按分机跨租户反查（坐席分机 > 主叫分机，
	// 与 CDR 路径 resolveCDRTenant 同口径），保证话单/计费归对租户账。
	if uintFrom(env.Payload["tenant_id"]) == 0 {
		if existing, err := s.Store.GetCallAny(c.Request.Context(), callID); err == nil && existing != nil && existing.TenantID > 0 {
			rec.TenantID = existing.TenantID
		} else {
			for _, ext := range []string{rec.AgentExt, rec.Caller} {
				if ext == "" {
					continue
				}
				if bound, err := s.Store.GetAgentByExtensionAny(c.Request.Context(), ext); err == nil && bound != nil {
					rec.TenantID = bound.TenantID
					break
				}
			}
		}
	}
	// 话单归因：分机绑定了用户就带上 agent_user_id；查失败不阻塞话单入库。
	if rec.AgentExt != "" {
		if bound, err := s.Store.GetAgentByExtension(c.Request.Context(), rec.TenantID, rec.AgentExt); err == nil && bound != nil {
			rec.AgentUserID = &bound.UserID
		}
	}
	switch env.Event {
	case "call.ringing":
		rec.Status = "ringing"
		rec.StartedAt = &now
	case "call.answered":
		rec.Status = "answered"
		rec.AnsweredAt = &now
	case "call.hangup":
		rec.Status = "hangup"
		rec.EndedAt = &now
		rec.HangupCause = strFrom(env.Payload["cause"])
		if d, ok := env.Payload["duration_sec"].(float64); ok {
			rec.DurationSec = int(d)
		}
		applyWebhookQuality(rec, env.Payload)
	case "recording.ready":
		rec.Status = "recording_ready"
	case "recording.paused":
		rec.RecordingPaused = true
	case "recording.resumed":
		rec.RecordingPaused = false
	case "call.early_media":
		rec.HangupClass = strFrom(env.Payload["class"])
		if !validEarlyMediaClass(rec.HangupClass) {
			fail(c, http.StatusBadRequest, "invalid early media class")
			return
		}
	default:
		ok(c, gin.H{"accepted": true, "stored": false})
		return
	}

	saved, err := s.Store.ApplyEvent(c.Request.Context(), env.Event, rec)
	if err != nil {
		fail(c, http.StatusInternalServerError, "persist call failed")
		return
	}
	if vid := uintFrom(env.Payload["voice_id"]); vid > 0 {
		if env.Event == "call.early_media" {
			_ = s.Store.SetVoiceNotifyHangupClass(c.Request.Context(), vid, saved.HangupClass)
		} else {
			s.syncVoiceFromCall(c.Request.Context(), env.Event, saved, vid)
		}
	}
	if env.Event == "recording.ready" {
		s.maybeEnqueueVoiceQC(c.Request.Context(), saved)
		s.maybeEnqueueRecordingArchive(saved)
	}
	// Positive or absent billsec keeps the call budget until durable CDR settlement.
	billsec, hasBillsec := env.Payload["duration_sec"].(float64)
	if env.Event == "call.hangup" && strings.EqualFold(saved.Direction, "outbound") {
		if err := s.Store.ObserveHangup(c.Request.Context(), saved.TenantID, saved.CallID, hasBillsec && billsec == 0); err != nil {
			fail(c, http.StatusServiceUnavailable, "release call reservation failed")
			return
		}
	}
	// Drive distributed ACD and predictive dialer state machines from real FreeSWITCH webhooks.
	switch env.Event {
	case "call.answered":
		if s.ACD != nil {
			s.ACD.OnCallAnswered(c.Request.Context(), saved.TenantID, saved.CallID, saved.AgentExt)
		}
		if s.Dialer != nil {
			s.Dialer.OnCallEvent(c.Request.Context(), "call.answered", saved.TenantID, saved.CallID, env.Payload)
		}
		if vbID := uintFrom(env.Payload["voicebot_id"]); vbID > 0 && s.VoiceBot != nil && !s.VoiceBot.HasActiveSession(saved.TenantID, saved.CallID) {
			go func(tid uint64, cid, caller string, botID uint64) {
				bgCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				if _, err := s.VoiceBot.StartSession(bgCtx, tid, cid, caller, botID); err != nil {
					log.Printf("webhook auto-start voicebot call=%s bot=%d: %v", cid, botID, err)
				}
			}(saved.TenantID, saved.CallID, saved.Caller, vbID)
		}
	case "call.hangup":
		if s.VoiceBot != nil {
			s.VoiceBot.OnCallHangup(c.Request.Context(), saved.TenantID, saved.CallID)
		}
		if s.ACD != nil {
			s.ACD.OnCallHangup(c.Request.Context(), saved.TenantID, saved.CallID, saved.AgentExt)
		}
		if s.Dialer != nil {
			s.Dialer.OnCallEvent(c.Request.Context(), "call.hangup", saved.TenantID, saved.CallID, env.Payload)
		}
	}
	// 入库成功后推 WS（毫秒弹屏与实时状态同步）。recording.ready 等非实时事件不推。
	if pushType := realtimeEventType(env.Event); pushType != "" {
		s.pushCallEvent(pushType, saved)
	}
	ok(c, gin.H{"accepted": true, "stored": true, "call_id": saved.CallID})
}

// realtimeEventType 把 webhook event 映射为推给前端的实时事件类型；非实时事件返回空。
func realtimeEventType(event string) string {
	switch event {
	case "call.ringing", "call.answered", "call.hangup", "recording.paused", "recording.resumed":
		return event
	default:
		return ""
	}
}

// pushRealtimePayload broadcasts non-persisted Phase 0 real-time events
// (bridged/unbridged/hold/unhold/dtmf/agent.registered/unregistered/queue.event/fs.restarted)
// to the resolved tenant (or all connections for global fs.restarted).
func (s *Server) pushRealtimePayload(ctx context.Context, eventType string, payload map[string]any, now time.Time) {
	if s.Hub == nil {
		return
	}
	ev := hub.Event{
		Type:      eventType,
		CallID:    strFrom(payload["call_id"]),
		Direction: strFrom(payload["direction"]),
		Caller:    strFrom(payload["caller"]),
		Callee:    strFrom(payload["callee"]),
		AgentExt:  firstNonEmpty(strFrom(payload["agent_ext"]), strFrom(payload["ext"]), strFrom(payload["user"]), strFrom(payload["reg_user"])),
		Queue:     firstNonEmpty(strFrom(payload["queue"]), strFrom(payload["cc_queue"])),
		Digit:     firstNonEmpty(strFrom(payload["digit"]), strFrom(payload["dtmf_digit"])),
		Mode:      strFrom(payload["mode"]),
		Payload:   clonePayloadMap(payload),
		TS:        now.UnixMilli(),
	}
	switch eventType {
	case "voice.stream.started":
		v := true
		ev.Streaming = &v
	case "voice.stream.stopped":
		v := false
		ev.Streaming = &v
	}
	explicitTenant := uintFrom(payload["tenant_id"])
	if eventType == "fs.restarted" && explicitTenant == 0 {
		s.Hub.BroadcastAll(ev)
		return
	}
	go func() {
		bgCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		tenantID := explicitTenant
		if ev.CallID != "" && s.Store != nil {
			if existing, err := s.Store.GetCallAny(bgCtx, ev.CallID); err == nil && existing != nil {
				if tenantID == 0 && existing.TenantID > 0 {
					tenantID = existing.TenantID
				}
				ev.Direction = firstNonEmpty(ev.Direction, existing.Direction)
				ev.Caller = firstNonEmpty(ev.Caller, existing.Caller)
				ev.Callee = firstNonEmpty(ev.Callee, existing.Callee)
				ev.AgentExt = firstNonEmpty(ev.AgentExt, existing.AgentExt)
				ev.Queue = firstNonEmpty(ev.Queue, existing.Queue)
				if existing.AgentUserID != nil && *existing.AgentUserID > 0 {
					ev.AgentUserID = *existing.AgentUserID
				}
			}
		}
		if s.Store != nil && (tenantID == 0 || ev.AgentUserID == 0) {
			for _, ext := range []string{ev.AgentExt, ev.Caller} {
				if ext == "" {
					continue
				}
				if bound, err := s.Store.GetAgentByExtensionAny(bgCtx, ext); err == nil && bound != nil {
					if tenantID == 0 {
						tenantID = bound.TenantID
					}
					if ev.AgentUserID == 0 && ext == ev.AgentExt {
						ev.AgentUserID = bound.UserID
					}
					break
				}
			}
		}
		tenantID = store.EnsureTenant(tenantID)
		s.Hub.BroadcastTenant(tenantID, ev)
	}()
}

// pushCallEvent 组装并按事件归属租户投递一条话务事件（含号码/客户名，绝不全平台
// 广播）。caller_name 从 cc_contacts 富化（入方向按主叫号，出方向按被叫号；查不到
// 留空）。放 goroutine 里跑，绝不阻塞 webhook 热路径；Hub 为空（单测）直接跳过。
func (s *Server) pushCallEvent(eventType string, rec *store.Call) {
	if s.Hub == nil || rec == nil {
		return
	}
	ev := hub.Event{
		Type:        eventType,
		CallID:      rec.CallID,
		Direction:   rec.Direction,
		Caller:      rec.Caller,
		Callee:      rec.Callee,
		AgentExt:    rec.AgentExt,
		Queue:       rec.Queue,
		BillSec:     rec.DurationSec,
		GatewayName: rec.GatewayName,
		TS:          time.Now().UnixMilli(),
	}
	if rec.AgentUserID != nil && *rec.AgentUserID > 0 {
		ev.AgentUserID = *rec.AgentUserID
	}
	if rec.MOS != nil {
		mosVal := *rec.MOS
		ev.MOS = &mosVal
	}
	switch eventType {
	case "recording.paused":
		paused := true
		ev.RecordingPaused = &paused
	case "recording.resumed":
		paused := false
		ev.RecordingPaused = &paused
	}
	// 弹屏显名：入方向查主叫、出方向查被叫。查库放同一 goroutine，用后台 ctx。
	lookupNum := rec.Caller
	if strings.EqualFold(rec.Direction, "outbound") {
		lookupNum = rec.Callee
	}
	tenantID := store.EnsureTenant(rec.TenantID)
	go func() {
		ctx := context.Background()
		if ev.AgentUserID == 0 && ev.AgentExt != "" && s.Store != nil {
			if a, err := s.Store.GetAgentByExtension(ctx, tenantID, ev.AgentExt); err == nil && a != nil {
				ev.AgentUserID = a.UserID
			}
		}
		if lookupNum != "" && s.Store != nil {
			if name, err := s.Store.LookupContactName(ctx, tenantID, lookupNum); err == nil {
				ev.CallerName = name
			}
		}
		// 来电振铃且已命中绑定坐席时，仅定向投递给对应坐席，不广播全租户造成无关弹屏。
		if eventType == "call.ringing" && ev.AgentUserID > 0 {
			s.Hub.BroadcastUser(tenantID, ev.AgentUserID, ev)
			return
		}
		s.Hub.BroadcastTenant(tenantID, ev)
	}()
}

// ---- admin endpoints (网关头优先，JWT 兜底；与核心服务同源) ----

func (s *Server) requireAgent(c *gin.Context) (*authjwt.AgentClaims, bool) {
	if id, ok := gatewayauth.IdentityFromGinContext(c); ok {
		return &authjwt.AgentClaims{
			UserID:        uint64(id.UserID),
			Username:      id.Username,
			TenantID:      authjwt.NormalizeTenantID(uint64(id.TenantID)),
			PlatformAdmin: id.PlatformAdmin,
			TokenType:     "access",
		}, true
	}
	tok := bearer(c)
	if tok == "" {
		fail(c, http.StatusUnauthorized, "missing token")
		return nil, false
	}
	claims, err := authjwt.ParseAgent(s.Secret, tok)
	if err != nil {
		fail(c, http.StatusUnauthorized, "invalid token")
		return nil, false
	}
	return claims, true
}

// isPlatformAdmin 严格以 auth-service 颁发的 PlatformAdmin 标识判定平台管理员，
// 绝不把平台租户（tenant=1）内的普通坐席误当成平台管理员。
func isPlatformAdmin(agent *authjwt.AgentClaims) bool {
	return agent != nil && agent.PlatformAdmin
}

// ListCalls handles GET /api/v1/cc/calls.
func (s *Server) ListCalls(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	list, total, err := s.Store.ListCalls(c.Request.Context(), store.ListCallsQuery{
		TenantID:    agent.TenantID,
		Status:      c.Query("status"),
		Caller:      c.Query("caller"),
		AgentExt:    c.Query("agent_ext"),
		Disposition: c.Query("disposition"),
		Number:      c.Query("number"),
		Page:        page,
		PageSize:    pageSize,
	})
	if err != nil {
		fail(c, http.StatusInternalServerError, "list calls failed")
		return
	}
	ok(c, gin.H{"list": list, "total": total, "page": page, "page_size": pageSize})
}

// FSStatus handles GET /api/v1/cc/fs/status — proxies control-api readiness
// plus FreeSWITCH ESL status so运维不用直连媒体面。
func (s *Server) FSStatus(c *gin.Context) {
	if _, authorized := s.requireAgent(c); !authorized {
		return
	}
	if !s.FS.Enabled() {
		ok(c, gin.H{"configured": false})
		return
	}
	out, err := s.FS.Get(c.Request.Context(), "/v1/esl/status")
	if err != nil {
		ok(c, gin.H{"configured": true, "reachable": false, "error": err.Error()})
		return
	}
	ok(c, gin.H{"configured": true, "reachable": true, "status": out})
}

// WebhookTest handles POST /api/v1/cc/fs/webhook-test — asks control-api to
// fire a call.test back at us, verifying the full loop in one click（纯运维
// 动作，仅平台管理员）.
func (s *Server) WebhookTest(c *gin.Context) {
	if _, authorized := s.requirePlatformAdmin(c); !authorized {
		return
	}
	if !s.FS.Enabled() {
		fail(c, http.StatusBadRequest, "CC_FS_API_BASE is not configured")
		return
	}
	out, err := s.FS.Post(c.Request.Context(), "/v1/webhooks/test", gin.H{})
	if err != nil {
		fail(c, http.StatusBadGateway, err.Error())
		return
	}
	ok(c, out)
}

// ---- helpers ----

func bearer(c *gin.Context) string {
	h := c.GetHeader("Authorization")
	if strings.HasPrefix(h, "Bearer ") {
		return strings.TrimPrefix(h, "Bearer ")
	}
	return ""
}

func strFrom(v any) string {
	if s, isStr := v.(string); isStr {
		return s
	}
	return ""
}

func uintFrom(v any) uint64 {
	switch n := v.(type) {
	case float64:
		if n > 0 {
			return uint64(n)
		}
	case string:
		if id, err := strconv.ParseUint(n, 10, 64); err == nil {
			return id
		}
	}
	return 0
}

func floatFrom(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		if !math.IsNaN(n) && !math.IsInf(n, 0) {
			return n, true
		}
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(n), 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f, true
		}
	}
	return 0, false
}

func intFrom(v any) (int, bool) {
	f, ok := floatFrom(v)
	if !ok {
		return 0, false
	}
	return int(math.Round(f)), true
}

func applyWebhookQuality(rec *store.Call, payload map[string]any) {
	if rec == nil || len(payload) == 0 {
		return
	}
	if mos, ok := floatFrom(payload["mos"]); ok && mos > 0 && mos <= 5.0 {
		v := math.Round(mos*100) / 100
		rec.MOS = &v
	}
	if jitter, ok := floatFrom(payload["jitter_ms"]); ok && jitter >= 0 {
		v := math.Round(jitter*100) / 100
		rec.JitterMS = &v
	}
	if loss, ok := floatFrom(payload["packet_loss_pct"]); ok && loss >= 0 && loss <= 100 {
		v := math.Round(loss*100) / 100
		rec.PacketLossPct = &v
	}
	if pdd, ok := intFrom(payload["pdd_ms"]); ok && pdd >= 0 {
		v := pdd
		rec.PDDMS = &v
	}
	if disp := strings.TrimSpace(strFrom(payload["hangup_disposition"])); disp != "" {
		rec.HangupDisposition = store.TruncateRunes(disp, 64)
	}
	if gw := strings.TrimSpace(strFrom(payload["gateway_name"])); gw != "" {
		rec.GatewayName = store.TruncateRunes(gw, 128)
	}
}

func clonePayloadMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
