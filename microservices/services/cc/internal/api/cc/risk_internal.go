package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type internalRiskReq struct {
	CallID  string `json:"call_id"`
	FromExt string `json:"from_ext"`
	To      string `json:"to"`
}

// InternalRiskCheck handles POST /api/v1/cc/internal/risk-check
// 给 control-api 软电话出局用：HMAC 与 webhook 同源（X-CC-Signature）。
func (s *Server) InternalRiskCheck(c *gin.Context) {
	if s.ProductionMode && s.WebhookSecret == "" {
		fail(c, http.StatusServiceUnavailable, "risk-check disabled: CC_WEBHOOK_SECRET is not configured")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<16))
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
	var req internalRiskReq
	if err := json.Unmarshal(raw, &req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	req.FromExt = strings.TrimSpace(req.FromExt)
	req.To = strings.TrimSpace(req.To)
	if req.CallID != "" && !fsUUIDRe.MatchString(req.CallID) {
		fail(c, http.StatusBadRequest, "invalid call_id")
		return
	}
	if !fsNumberRe.MatchString(req.To) {
		fail(c, http.StatusBadRequest, "invalid to")
		return
	}
	ctx := c.Request.Context()
	tenantID := uint64(1)
	if req.FromExt != "" {
		if bound, err := s.Store.GetAgentByExtensionAny(ctx, req.FromExt); err == nil && bound != nil {
			tenantID = bound.TenantID
		}
	}
	rate, err := s.Store.MatchRate(ctx, tenantID, req.To)
	if err != nil {
		fail(c, http.StatusInternalServerError, "match rate failed")
		return
	}
	callID := req.CallID
	if callID == "" {
		callID = uuid.NewString()
	} // Compatibility with pre-upgrade control-api.
	_, maxSec, status, msg := s.prepaidQuota(ctx, tenantID, rate, callID, &req)
	if status != 0 {
		fail(c, status, msg)
		return
	}
	resp := gin.H{
		"allow":        true,
		"tenant_id":    tenantID,
		"max_duration": maxSec,
	}
	if maxSec > 0 {
		resp["execute_on_answer"] = fmt.Sprintf("sched_hangup +%d alloted_timeout", maxSec)
	}
	ok(c, resp)
}
