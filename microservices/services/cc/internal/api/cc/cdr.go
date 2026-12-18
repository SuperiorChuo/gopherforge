package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
)

// mod_json_cdr 话单接收：挂机后 FS POST 完整 CDR（Basic 认证，不走网关
// ForwardAuth）。作为 ESL webhook 链路的补充数据源——字段更全（billsec、
// hangup 原因、完整 variables），按 uuid 幂等回填 cc_calls。

type jsonCDR struct {
	Variables map[string]string `json:"variables"`
	Callflow  []struct {
		CallerProfile struct {
			Caller      string `json:"caller_id_number"`
			Destination string `json:"destination_number"`
		} `json:"caller_profile"`
	} `json:"callflow"`
}

// CDRAuth 形如 "user:pass"（与 FS 侧 CC_CDR_CRED 一致）；开发环境空值禁用
// 鉴权，生产环境空值改为关端点（见 ReceiveCDR），不再无条件放行。
func (s *Server) cdrAuthorized(c *gin.Context) bool {
	if s.CDRAuth == "" {
		return !s.ProductionMode
	}
	user, pass, ok := c.Request.BasicAuth()
	if !ok {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(user+":"+pass), []byte(s.CDRAuth)) == 1
}

// ReceiveCDR handles POST /api/v1/cc/cdr.
func (s *Server) ReceiveCDR(c *gin.Context) {
	// 生产环境没配 Basic 凭据：话单是计费依据，关端点而不是任人投递。
	if s.ProductionMode && s.CDRAuth == "" {
		fail(c, http.StatusServiceUnavailable, "cdr intake disabled: CC_CDR_AUTH is not configured")
		return
	}
	if !s.cdrAuthorized(c) {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 2<<20))
	if err != nil {
		fail(c, http.StatusBadRequest, "read body failed")
		return
	}
	var cdr jsonCDR
	if err := json.Unmarshal(raw, &cdr); err != nil || cdr.Variables == nil {
		fail(c, http.StatusBadRequest, "invalid cdr json")
		return
	}
	v := cdr.Variables
	uuid := firstNonEmpty(v["channel_call_uuid"], v["call_uuid"], v["uuid"])
	if uuid == "" {
		ok(c, gin.H{"accepted": true, "stored": false})
		return
	}

	rec := &store.Call{
		CallID:    uuid,
		Direction: firstNonEmpty(v["direction"], v["call_direction"]),
		Caller:    firstNonEmpty(v["caller_id_number"], v["effective_caller_id_number"]),
		Callee:    firstNonEmpty(v["destination_number"], v["dialed_extension"]),
		AgentExt:  v["dialed_extension"],
		Queue:     v["cc_queue_joined"],
		Status:    "hangup",
		Recording: v["execute_on_answer_recording"],
		// IVR 收号：play_and_get_digits 存 cc_collected（export 到 A-leg），
		// mod_json_cdr 的 variables 里自然带出。
		CollectedDigits: v["cc_collected"],
	}
	for _, flow := range cdr.Callflow {
		rec.Caller = firstNonEmpty(rec.Caller, flow.CallerProfile.Caller)
		rec.Callee = firstNonEmpty(rec.Callee, flow.CallerProfile.Destination)
	}
	rec.TenantID, err = s.resolveCDRTenant(c.Request.Context(), v["cc_tenant_id"], rec.Caller, firstNonEmpty(rec.AgentExt, rec.Callee))
	if err != nil {
		log.Printf("cc CDR tenant lookup call=%s: %v", uuid, err)
		fail(c, http.StatusServiceUnavailable, "resolve cdr tenant failed")
		return
	}
	billSec := -1
	rec.HangupCause = v["hangup_cause"]
	if sec, err := strconv.Atoi(v["billsec"]); err == nil && sec >= 0 {
		billSec = sec
		rec.DurationSec = sec
	}
	if ts := epochField(v, "start_epoch"); ts != nil {
		rec.StartedAt = ts
	}
	if ts := epochField(v, "answer_epoch"); ts != nil {
		rec.AnsweredAt = ts
	}
	if ts := epochField(v, "end_epoch"); ts != nil {
		rec.EndedAt = ts
	}
	applyCDRQuality(rec, v)
	saved, err := s.Store.AcceptCDR(c.Request.Context(), rec, string(raw), billSec)
	if err != nil {
		log.Printf("cc accept CDR call=%s: %v", uuid, err)
		fail(c, http.StatusServiceUnavailable, "persist cdr failed")
		return
	}
	// 挂机后的三个挂钩统一用 saved（ApplyEvent 与既有 ESL 事件合并后的完整行）：
	// mod_json_cdr 顶层 variables 常缺 caller_id_number/destination_number（在
	// callflow 里），rec 的号码可能为空——用 rec 会让入账/推送/跟进静默漏掉。
	if saved.DurationSec == 0 {
		saved.DurationSec = rec.DurationSec
	}
	// 先尝试立即入账；失败时任务已持久化，后台按首次接收时的金额重试。
	if err := s.Store.SettleCall(c.Request.Context(), uuid); err != nil {
		log.Printf("cc charge queued call=%s: %v", uuid, err)
	}
	// 挂机也推一条 call.hangup（带 billsec），坐席弹屏/监控台即时收尾。
	s.pushCallEvent("call.hangup", saved)
	if s.ACD != nil {
		s.ACD.OnCallHangup(c.Request.Context(), saved.TenantID, saved.CallID, saved.AgentExt)
	}
	if s.Dialer != nil {
		cdrPayload := map[string]any{
			"cause":        saved.HangupCause,
			"campaign_id":  v["cc_campaign_id"],
			"lead_id":      v["cc_lead_id"],
			"acd_queue_id": v["cc_acd_queue"],
			"callee":       saved.Callee,
			"caller":       saved.Caller,
		}
		s.Dialer.OnCallEvent(c.Request.Context(), "call.hangup", saved.TenantID, saved.CallID, cdrPayload)
	}
	if vid, err := strconv.ParseUint(v["cc_voice_id"], 10, 64); err == nil && vid > 0 {
		s.syncVoiceFromCall(c.Request.Context(), "cdr.json", saved, vid)
	}
	s.maybeEnqueueVoiceQC(c.Request.Context(), saved)
	ok(c, gin.H{"accepted": true, "stored": true, "call_id": saved.CallID})
}

// resolveCDRTenant 解析一通话单的租户归属，优先级：
//  1. CDR variables 里显式的 cc_tenant_id（拨号计划/originate 注入时最可信）；
//  2. 主叫分机（caller_id_number，坐席外呼的源分机）在 cc_agents 的跨租户绑定；
//  3. 被叫分机（dialed_extension，呼入落到的坐席分机）的绑定；
//  4. 都查不到回默认租户 1。
//
// A failed binding lookup cannot establish ownership; let the PBX retry delivery.
func (s *Server) resolveCDRTenant(ctx context.Context, explicit, caller, destination string) (uint64, error) {
	if id, err := strconv.ParseUint(explicit, 10, 64); err == nil && id > 0 {
		return id, nil
	}
	for _, ext := range []string{caller, destination} {
		if ext == "" {
			continue
		}
		bound, err := s.Store.GetAgentByExtensionAny(ctx, ext)
		if err != nil {
			return 0, err
		}
		if bound != nil {
			return bound.TenantID, nil
		}
	}
	return 1, nil
}

func (s *Server) RunSettlementLoop(ctx context.Context) {
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		if err := s.Store.ReconcileSettlements(ctx); err != nil && ctx.Err() == nil {
			log.Printf("cc settle reconciliation: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func epochField(v map[string]string, key string) *time.Time {
	sec, err := strconv.ParseInt(v[key], 10, 64)
	if err != nil || sec <= 0 {
		return nil
	}
	t := time.Unix(sec, 0)
	return &t
}

func firstNonEmpty(vals ...string) string {
	for _, s := range vals {
		if s != "" {
			return s
		}
	}
	return ""
}

// applyCDRQuality parses RTP quality telemetry (MOS, jitter, packet loss, PDD,
// hangup disposition, SIP gateway) from mod_json_cdr variables into rec.
func applyCDRQuality(rec *store.Call, v map[string]string) {
	if rec == nil || len(v) == 0 {
		return
	}
	if mos, ok := parseValidMOS(v["rtp_audio_in_mos"]); ok {
		rec.MOS = &mos
	}
	if jitter, ok := parseCDRJitterMS(v); ok {
		rec.JitterMS = &jitter
	}
	if loss, ok := parseCDRPacketLossPct(v); ok {
		rec.PacketLossPct = &loss
	}
	if pdd, ok := parseCDRPDDMS(v); ok {
		rec.PDDMS = &pdd
	}
	if disp := strings.TrimSpace(v["sip_hangup_disposition"]); disp != "" {
		rec.HangupDisposition = store.TruncateRunes(disp, 64)
	}
	if gw := strings.TrimSpace(firstNonEmpty(v["cc_gateway"], v["sip_gateway_name"])); gw != "" {
		rec.GatewayName = store.TruncateRunes(gw, 128)
	}
}

func parseValidMOS(raw string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 || f > 5.0 {
		return 0, false
	}
	return math.Round(f*100) / 100, true
}

func parseCDRJitterMS(v map[string]string) (float64, bool) {
	if raw := strings.TrimSpace(v["cc_jitter_ms"]); raw != "" {
		if f, err := strconv.ParseFloat(raw, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 {
			return math.Round(f*100) / 100, true
		}
	}
	for _, key := range []string{"rtp_audio_in_jitter_max_variance", "rtp_audio_in_jitter_min_variance"} {
		raw := strings.TrimSpace(v[key])
		if raw == "" {
			continue
		}
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
			continue
		}
		return math.Round(math.Sqrt(f)*100) / 100, true
	}
	return 0, false
}

func parseCDRPacketLossPct(v map[string]string) (float64, bool) {
	pkt, err := strconv.ParseFloat(strings.TrimSpace(v["rtp_audio_in_packet_count"]), 64)
	if err != nil || math.IsNaN(pkt) || math.IsInf(pkt, 0) || pkt <= 0 {
		return 0, false
	}
	skip, _ := strconv.ParseFloat(strings.TrimSpace(v["rtp_audio_in_skip_packet_count"]), 64)
	flaw, _ := strconv.ParseFloat(strings.TrimSpace(v["rtp_audio_in_flaw_total"]), 64)
	if math.IsNaN(skip) || math.IsInf(skip, 0) || skip < 0 {
		skip = 0
	}
	if math.IsNaN(flaw) || math.IsInf(flaw, 0) || flaw < 0 {
		flaw = 0
	}
	lost := skip + flaw
	total := pkt + lost
	if total <= 0 {
		return 0, false
	}
	pct := lost * 100 / total
	if pct > 100 {
		pct = 100
	}
	return math.Round(pct*100) / 100, true
}

func parseCDRPDDMS(v map[string]string) (int, bool) {
	for _, key := range []string{"progress_media_msec", "progress_msec"} {
		if raw := strings.TrimSpace(v[key]); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
				return n, true
			}
		}
	}
	for _, key := range []string{"progress_mediasec", "progresssec"} {
		if raw := strings.TrimSpace(v[key]); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
				return n * 1000, true
			}
		}
	}
	return 0, false
}
