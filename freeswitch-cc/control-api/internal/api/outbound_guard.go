package api

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// 软电话/WebPhone 直拨不走 cc originate，CHANNEL_CREATE 时向中台风控询问。
// 点击外呼已设 cc_risk_checked=1，语音通知已设 cc_announce=1，均跳过以免重复计数。
// HTTP 超时或 5xx：放行（媒体面不能因中台抖动全拒呼）；显式 402/403/429：uuid_kill。
// 放行且命中预付费限额时，注入 cc_tenant_id、execute_on_answer 定时挂断及绝对上限 sched_hangup。

const softphoneRingGraceSec = 60

var (
	guardUUIDRe = regexp.MustCompile(`^[0-9a-fA-F-]{8,64}$`)
	localExtRe  = regexp.MustCompile(`^[0-9]{2,6}$`)
)

type riskCheckDecision struct {
	Allow       bool
	Reason      string
	TenantID    uint64
	MaxDuration int
}

func (s *Server) GuardOutbound(ev map[string]string) {
	if s == nil || strings.TrimSpace(s.Cfg.RiskURL) == "" {
		return
	}
	if ev["Event-Name"] != "CHANNEL_CREATE" {
		return
	}
	uuid := ev["Unique-ID"]
	if uuid == "" || uuid != ev["Channel-Call-UUID"] || !guardUUIDRe.MatchString(uuid) {
		return
	}
	dir := ev["Call-Direction"]
	if dir == "" {
		dir = ev["Caller-Direction"]
	}
	if strings.EqualFold(dir, "inbound") {
		return
	}
	if ev["variable_cc_risk_checked"] == "1" || ev["variable_cc_announce"] == "1" {
		return
	}
	to := strings.TrimSpace(ev["Caller-Destination-Number"])
	if to == "" || localExtRe.MatchString(to) {
		return
	}
	from := strings.TrimSpace(ev["Caller-Username"])
	if from == "" {
		from = strings.TrimSpace(ev["Caller-Caller-ID-Number"])
	}
	go s.enforceSoftphoneRisk(uuid, from, to)
}

func (s *Server) runGuardESL(cmd string) {
	if s.guardESL != nil {
		_ = s.guardESL(cmd)
		return
	}
	if s.ESL != nil {
		if _, err := s.ESL.API(cmd); err != nil {
			log.Printf("outbound guard: esl %q failed: %v", cmd, err)
		}
	}
}

func (s *Server) enforceSoftphoneRisk(uuid, from, to string) {
	dec := s.queryCCRisk(uuid, from, to)
	if !dec.Allow {
		log.Printf("outbound guard: reject uuid=%s from=%s to=%s reason=%s", uuid, from, to, dec.Reason)
		if s.killChannel != nil {
			_ = s.killChannel(uuid)
			return
		}
		if s.ESL != nil {
			_, _ = s.ESL.API("uuid_kill " + uuid + " CALL_REJECTED")
		}
		return
	}
	if dec.TenantID > 0 {
		s.runGuardESL(fmt.Sprintf("uuid_setvar %s cc_tenant_id %d", uuid, dec.TenantID))
	}
	if dec.MaxDuration > 0 {
		// 1) 接通后按精确可通话秒数定时挂断；
		s.runGuardESL(fmt.Sprintf("uuid_setvar %s execute_on_answer sched_hangup +%d alloted_timeout", uuid, dec.MaxDuration))
		// 2) 兜底绝对定时挂断（+60s 振铃宽限）：即使通话在 CHANNEL_CREATE 回调返回前已秒接，仍无法绕过限时。
		s.runGuardESL(fmt.Sprintf("sched_hangup +%d %s alloted_timeout", dec.MaxDuration+softphoneRingGraceSec, uuid))
	}
}

func (s *Server) queryCCRisk(uuid, from, to string) riskCheckDecision {
	body, err := json.Marshal(map[string]string{"from_ext": from, "to": to, "call_id": uuid})
	if err != nil {
		return riskCheckDecision{Allow: true}
	}
	client := s.riskHTTP
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Second}
	}
	req, err := http.NewRequest(http.MethodPost, s.Cfg.RiskURL, bytes.NewReader(body))
	if err != nil {
		return riskCheckDecision{Allow: true}
	}
	req.Header.Set("Content-Type", "application/json")
	if s.Cfg.WebhookSecret != "" {
		mac := hmac.New(sha256.New, []byte(s.Cfg.WebhookSecret))
		_, _ = mac.Write(body)
		req.Header.Set("X-CC-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("outbound guard: risk-check error: %v", err)
		return riskCheckDecision{Allow: true}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode == http.StatusPaymentRequired || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		msg := "forbidden"
		var env struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(raw, &env) == nil && env.Message != "" {
			msg = env.Message
		}
		return riskCheckDecision{Allow: false, Reason: msg}
	}
	if resp.StatusCode >= 300 {
		log.Printf("outbound guard: risk-check status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
		return riskCheckDecision{Allow: true}
	}
	var env struct {
		Data struct {
			Allow       *bool  `json:"allow"`
			TenantID    uint64 `json:"tenant_id"`
			MaxDuration int    `json:"max_duration"`
		} `json:"data"`
	}
	dec := riskCheckDecision{Allow: true}
	if json.Unmarshal(raw, &env) == nil {
		if env.Data.Allow != nil && !*env.Data.Allow {
			dec.Allow = false
			dec.Reason = "denied"
			return dec
		}
		dec.TenantID = env.Data.TenantID
		if env.Data.MaxDuration > 0 {
			dec.MaxDuration = env.Data.MaxDuration
		}
	}
	return dec
}
