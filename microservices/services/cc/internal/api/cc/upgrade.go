package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/cc/internal/dialer"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"gorm.io/gorm"
)

// ---------- 话后小结（Call Wrap-Up） ----------

type callWrapUpReq struct {
	Disposition string   `json:"disposition"`
	WrapUpNote  string   `json:"wrap_up_note"`
	Tags        []string `json:"tags"`
	CallbackAt  string   `json:"callback_at"`
}

func parseOptionalTime(raw string) (*time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return &t, nil
		}
	}
	return nil, errors.New("invalid callback_at format")
}

// SaveCallWrapUp handles PUT /api/v1/cc/calls/:call_id/wrap-up
func (s *Server) SaveCallWrapUp(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	callID := strings.TrimSpace(c.Param("call_id"))
	if callID == "" || len(callID) > 64 {
		fail(c, http.StatusBadRequest, "invalid call_id")
		return
	}
	var req callWrapUpReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	cbAt, err := parseOptionalTime(req.CallbackAt)
	if err != nil {
		fail(c, http.StatusBadRequest, "callback_at 格式无效（需 RFC3339 或 YYYY-MM-DD HH:mm:ss）")
		return
	}
	call, err := s.Store.SaveCallWrapUp(c.Request.Context(), agent.TenantID, callID, store.CallWrapUpInput{
		Disposition: req.Disposition,
		WrapUpNote:  req.WrapUpNote,
		Tags:        req.Tags,
		CallbackAt:  cbAt,
		OperatorID:  agent.UserID,
	})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "call not found")
			return
		}
		fail(c, http.StatusInternalServerError, "save wrap-up failed")
		return
	}
	ok(c, call)
}

// ---------- 质检人工复核打分卡 & 坐席申诉闭环 ----------

type qcReviewReq struct {
	ManualScore   *int           `json:"manual_score"`
	Scorecard     map[string]int `json:"scorecard"`
	ReviewComment string         `json:"review_comment"`
	ReviewStatus  string         `json:"review_status"`
}

// QcReview handles POST /api/v1/cc/qc/results/:call_id/review
func (s *Server) QcReview(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	callID := strings.TrimSpace(c.Param("call_id"))
	if callID == "" || len(callID) > 64 {
		fail(c, http.StatusBadRequest, "invalid call_id")
		return
	}
	var req qcReviewReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	scorecardJSON := "{}"
	manualScore := req.ManualScore
	if len(req.Scorecard) > 0 {
		sum := 0
		for _, v := range req.Scorecard {
			if v < 0 {
				v = 0
			}
			sum += v
		}
		if sum > 100 {
			sum = 100
		}
		if manualScore == nil {
			manualScore = &sum
		}
		if b, err := json.Marshal(req.Scorecard); err == nil {
			scorecardJSON = string(b)
		}
	}
	if manualScore != nil && (*manualScore < 0 || *manualScore > 100) {
		fail(c, http.StatusBadRequest, "manual_score 需在 0-100 之间")
		return
	}
	res, err := s.Store.ReviewQcResult(c.Request.Context(), agent.TenantID, callID, store.QcReviewInput{
		ManualScore:   manualScore,
		ScorecardJSON: scorecardJSON,
		ReviewComment: req.ReviewComment,
		ReviewStatus:  req.ReviewStatus,
		ReviewerID:    agent.UserID,
	})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "qc result not found")
			return
		}
		fail(c, http.StatusInternalServerError, "review qc result failed")
		return
	}
	ok(c, res)
}

type qcAppealReq struct {
	Reason string `json:"reason"`
}

// QcAppeal handles POST /api/v1/cc/qc/results/:call_id/appeal
func (s *Server) QcAppeal(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	callID := strings.TrimSpace(c.Param("call_id"))
	if callID == "" || len(callID) > 64 {
		fail(c, http.StatusBadRequest, "invalid call_id")
		return
	}
	var req qcAppealReq
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Reason) == "" {
		fail(c, http.StatusBadRequest, "请填写申诉原因")
		return
	}
	res, err := s.Store.AppealQcResult(c.Request.Context(), agent.TenantID, callID, agent.UserID, req.Reason)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "qc result not found")
			return
		}
		fail(c, http.StatusInternalServerError, "appeal qc result failed")
		return
	}
	ok(c, res)
}

// ---------- 外呼任务批次 & 名单拨号池 ----------

type campaignReq struct {
	Name               string  `json:"name"`
	Description        string  `json:"description"`
	Script             string  `json:"script"`
	CallerExt          string  `json:"caller_ext"`
	Status             string  `json:"status"`
	DialMode           string  `json:"dial_mode"`
	ACDQueueID         uint64  `json:"acd_queue_id"`
	MaxConcurrency     int     `json:"max_concurrency"`
	PacingRatio        float64 `json:"pacing_ratio"`
	TargetAbandonRate  float64 `json:"target_abandon_rate"`
	EnableAMD          bool    `json:"enable_amd"`
	CallWindowStart    string  `json:"call_window_start"`
	CallWindowEnd      string  `json:"call_window_end"`
	MaxAttemptsPerLead int     `json:"max_attempts_per_lead"`
	RetryIntervalMin   int     `json:"retry_interval_min"`
}

func validCampaignStatus(st string) bool {
	switch st {
	case "draft", "running", "paused", "completed":
		return true
	}
	return false
}

// ListCampaigns handles GET /api/v1/cc/campaigns
func (s *Server) ListCampaigns(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	list, total, err := s.Store.ListCampaigns(c.Request.Context(), agent.TenantID, c.Query("status"), page, pageSize)
	if err != nil {
		fail(c, http.StatusInternalServerError, "list campaigns failed")
		return
	}
	ok(c, gin.H{"list": list, "total": total, "page": page, "page_size": pageSize})
}

// CreateCampaign handles POST /api/v1/cc/campaigns
func (s *Server) CreateCampaign(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	var req campaignReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		fail(c, http.StatusBadRequest, "外呼批次名称不能为空")
		return
	}
	status := strings.TrimSpace(req.Status)
	if status == "" {
		status = "running"
	}
	if !validCampaignStatus(status) {
		fail(c, http.StatusBadRequest, "invalid status")
		return
	}
	dialMode, okMode := dialer.NormalizeDialMode(req.DialMode)
	if !okMode {
		fail(c, http.StatusBadRequest, "invalid dial_mode")
		return
	}
	if req.MaxConcurrency < 0 || req.MaxConcurrency > 500 {
		fail(c, http.StatusBadRequest, "invalid max_concurrency")
		return
	}
	if req.PacingRatio != 0 && (req.PacingRatio < 1.0 || req.PacingRatio > 4.0) {
		fail(c, http.StatusBadRequest, "pacing_ratio must be between 1.0 and 4.0")
		return
	}
	if req.TargetAbandonRate != 0 && (req.TargetAbandonRate < 0.1 || req.TargetAbandonRate > 50.0) {
		fail(c, http.StatusBadRequest, "target_abandon_rate must be between 0.1 and 50.0")
		return
	}
	if cwStart := strings.TrimSpace(req.CallWindowStart); cwStart != "" && !riskHMRe.MatchString(cwStart) {
		fail(c, http.StatusBadRequest, "invalid call_window_start")
		return
	}
	if cwEnd := strings.TrimSpace(req.CallWindowEnd); cwEnd != "" && !riskHMRe.MatchString(cwEnd) {
		fail(c, http.StatusBadRequest, "invalid call_window_end")
		return
	}
	if req.MaxAttemptsPerLead < 0 || req.MaxAttemptsPerLead > 20 {
		fail(c, http.StatusBadRequest, "invalid max_attempts_per_lead")
		return
	}
	if req.RetryIntervalMin < 0 || req.RetryIntervalMin > 10080 {
		fail(c, http.StatusBadRequest, "invalid retry_interval_min")
		return
	}
	camp := &store.CCCampaign{
		TenantID:           agent.TenantID,
		Name:               store.TruncateRunes(name, 128),
		Description:        store.TruncateRunes(strings.TrimSpace(req.Description), 255),
		Script:             store.TruncateRunes(strings.TrimSpace(req.Script), 4000),
		CallerExt:          strings.TrimSpace(req.CallerExt),
		Status:             status,
		DialMode:           dialMode,
		ACDQueueID:         req.ACDQueueID,
		MaxConcurrency:     req.MaxConcurrency,
		PacingRatio:        req.PacingRatio,
		TargetAbandonRate:  req.TargetAbandonRate,
		EnableAMD:          req.EnableAMD,
		CallWindowStart:    strings.TrimSpace(req.CallWindowStart),
		CallWindowEnd:      strings.TrimSpace(req.CallWindowEnd),
		MaxAttemptsPerLead: req.MaxAttemptsPerLead,
		RetryIntervalMin:   req.RetryIntervalMin,
		CreatedBy:          agent.UserID,
	}
	if err := s.Store.CreateCampaign(c.Request.Context(), camp); err != nil {
		fail(c, http.StatusInternalServerError, "create campaign failed")
		return
	}
	ok(c, camp)
}

// UpdateCampaign handles PUT /api/v1/cc/campaigns/:id
func (s *Server) UpdateCampaign(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return
	}
	var req struct {
		Name               *string  `json:"name"`
		Description        *string  `json:"description"`
		Script             *string  `json:"script"`
		CallerExt          *string  `json:"caller_ext"`
		Status             *string  `json:"status"`
		DialMode           *string  `json:"dial_mode"`
		ACDQueueID         *uint64  `json:"acd_queue_id"`
		MaxConcurrency     *int     `json:"max_concurrency"`
		PacingRatio        *float64 `json:"pacing_ratio"`
		TargetAbandonRate  *float64 `json:"target_abandon_rate"`
		EnableAMD          *bool    `json:"enable_amd"`
		CallWindowStart    *string  `json:"call_window_start"`
		CallWindowEnd      *string  `json:"call_window_end"`
		MaxAttemptsPerLead *int     `json:"max_attempts_per_lead"`
		RetryIntervalMin   *int     `json:"retry_interval_min"`
		DialerRunning      *bool    `json:"dialer_running"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	updates := map[string]any{}
	if req.Name != nil {
		n := strings.TrimSpace(*req.Name)
		if n == "" {
			fail(c, http.StatusBadRequest, "外呼批次名称不能为空")
			return
		}
		updates["name"] = store.TruncateRunes(n, 128)
	}
	if req.Description != nil {
		updates["description"] = store.TruncateRunes(strings.TrimSpace(*req.Description), 255)
	}
	if req.Script != nil {
		updates["script"] = store.TruncateRunes(strings.TrimSpace(*req.Script), 4000)
	}
	if req.CallerExt != nil {
		updates["caller_ext"] = strings.TrimSpace(*req.CallerExt)
	}
	if req.Status != nil {
		st := strings.TrimSpace(*req.Status)
		if !validCampaignStatus(st) {
			fail(c, http.StatusBadRequest, "invalid status")
			return
		}
		updates["status"] = st
		if st != "running" {
			updates["dialer_running"] = false
		}
	}
	if req.DialMode != nil {
		mode, okMode := dialer.NormalizeDialMode(*req.DialMode)
		if !okMode {
			fail(c, http.StatusBadRequest, "invalid dial_mode")
			return
		}
		updates["dial_mode"] = mode
	}
	if req.ACDQueueID != nil {
		updates["acd_queue_id"] = *req.ACDQueueID
	}
	if req.MaxConcurrency != nil {
		if *req.MaxConcurrency < 1 || *req.MaxConcurrency > 500 {
			fail(c, http.StatusBadRequest, "invalid max_concurrency")
			return
		}
		updates["max_concurrency"] = *req.MaxConcurrency
	}
	if req.PacingRatio != nil {
		if *req.PacingRatio < 1.0 || *req.PacingRatio > 4.0 {
			fail(c, http.StatusBadRequest, "pacing_ratio must be between 1.0 and 4.0")
			return
		}
		updates["pacing_ratio"] = *req.PacingRatio
	}
	if req.TargetAbandonRate != nil {
		if *req.TargetAbandonRate < 0.1 || *req.TargetAbandonRate > 50.0 {
			fail(c, http.StatusBadRequest, "target_abandon_rate must be between 0.1 and 50.0")
			return
		}
		updates["target_abandon_rate"] = *req.TargetAbandonRate
	}
	if req.EnableAMD != nil {
		updates["enable_amd"] = *req.EnableAMD
	}
	if req.CallWindowStart != nil {
		cw := strings.TrimSpace(*req.CallWindowStart)
		if cw != "" && !riskHMRe.MatchString(cw) {
			fail(c, http.StatusBadRequest, "invalid call_window_start")
			return
		}
		updates["call_window_start"] = cw
	}
	if req.CallWindowEnd != nil {
		cw := strings.TrimSpace(*req.CallWindowEnd)
		if cw != "" && !riskHMRe.MatchString(cw) {
			fail(c, http.StatusBadRequest, "invalid call_window_end")
			return
		}
		updates["call_window_end"] = cw
	}
	if req.MaxAttemptsPerLead != nil {
		if *req.MaxAttemptsPerLead < 1 || *req.MaxAttemptsPerLead > 20 {
			fail(c, http.StatusBadRequest, "invalid max_attempts_per_lead")
			return
		}
		updates["max_attempts_per_lead"] = *req.MaxAttemptsPerLead
	}
	if req.RetryIntervalMin != nil {
		if *req.RetryIntervalMin < 1 || *req.RetryIntervalMin > 10080 {
			fail(c, http.StatusBadRequest, "invalid retry_interval_min")
			return
		}
		updates["retry_interval_min"] = *req.RetryIntervalMin
	}
	if req.DialerRunning != nil {
		updates["dialer_running"] = *req.DialerRunning
	}
	camp, err := s.Store.UpdateCampaign(c.Request.Context(), agent.TenantID, id, updates)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "campaign not found")
			return
		}
		fail(c, http.StatusInternalServerError, "update campaign failed")
		return
	}
	ok(c, camp)
}

// DeleteCampaign handles DELETE /api/v1/cc/campaigns/:id
func (s *Server) DeleteCampaign(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.Store.DeleteCampaign(c.Request.Context(), agent.TenantID, id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "campaign not found")
			return
		}
		fail(c, http.StatusInternalServerError, "delete campaign failed")
		return
	}
	ok(c, gin.H{"deleted": id})
}

// ListCampaignLeads handles GET /api/v1/cc/campaigns/:id/leads
func (s *Server) ListCampaignLeads(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	list, total, err := s.Store.ListCampaignLeads(c.Request.Context(), agent.TenantID, id, c.Query("status"), page, pageSize)
	if err != nil {
		fail(c, http.StatusInternalServerError, "list leads failed")
		return
	}
	ok(c, gin.H{"list": list, "total": total, "page": page, "page_size": pageSize})
}

// ImportCampaignLeads handles POST /api/v1/cc/campaigns/:id/leads/import
func (s *Server) ImportCampaignLeads(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return
	}
	var req struct {
		Leads []store.ImportLeadItem `json:"leads"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Leads) == 0 {
		fail(c, http.StatusBadRequest, "请提供待导入的号码列表")
		return
	}
	if len(req.Leads) > 500 {
		fail(c, http.StatusBadRequest, "单次最多导入 500 条外呼名单")
		return
	}
	inserted, skipped, err := s.Store.ImportCampaignLeads(c.Request.Context(), agent.TenantID, id, req.Leads)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "campaign not found")
			return
		}
		fail(c, http.StatusInternalServerError, "import leads failed")
		return
	}
	ok(c, gin.H{"inserted": inserted, "skipped": skipped})
}

// ClaimNextCampaignLead handles POST /api/v1/cc/campaigns/:id/next-lead
func (s *Server) ClaimNextCampaignLead(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return
	}
	var req struct {
		AgentExt string `json:"agent_ext"`
	}
	_ = c.ShouldBindJSON(&req)
	camp, lead, err := s.Store.ClaimNextCampaignLead(c.Request.Context(), agent.TenantID, id, agent.UserID, req.AgentExt)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "campaign not found")
			return
		}
		if errors.Is(err, store.ErrNoPendingLeads) || errors.Is(err, store.ErrCampaignNotActive) {
			fail(c, http.StatusBadRequest, err.Error())
			return
		}
		fail(c, http.StatusInternalServerError, "claim next lead failed")
		return
	}
	ok(c, gin.H{
		"lead":   lead,
		"script": camp.Script,
		"campaign": gin.H{
			"id":          camp.ID,
			"name":        camp.Name,
			"caller_ext":  camp.CallerExt,
			"total_leads": camp.TotalLeads,
		},
	})
}

// RecordCampaignLeadOutcome handles POST /api/v1/cc/campaigns/:id/leads/:lead_id/outcome
func (s *Server) RecordCampaignLeadOutcome(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	campID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || campID == 0 {
		fail(c, http.StatusBadRequest, "invalid campaign id")
		return
	}
	leadID, err := strconv.ParseUint(c.Param("lead_id"), 10, 64)
	if err != nil || leadID == 0 {
		fail(c, http.StatusBadRequest, "invalid lead id")
		return
	}
	var req struct {
		Status      string `json:"status"`
		Disposition string `json:"disposition"`
		Remark      string `json:"remark"`
		CallID      string `json:"call_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	switch req.Status {
	case "connected", "no_answer", "busy", "failed", "skipped", "pending":
	default:
		fail(c, http.StatusBadRequest, "invalid outcome status")
		return
	}
	lead, camp, err := s.Store.RecordCampaignLeadOutcome(c.Request.Context(), agent.TenantID, campID, leadID, store.LeadOutcomeInput{
		Status:      req.Status,
		Disposition: req.Disposition,
		Remark:      req.Remark,
		CallID:      req.CallID,
	})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "lead not found")
			return
		}
		fail(c, http.StatusInternalServerError, "record outcome failed")
		return
	}
	ok(c, gin.H{"lead": lead, "campaign": camp})
}

// ---------- 坐席状态时长手动/独立记录入口 ----------

// RecordAgentStatusLog handles POST /api/v1/cc/agents/status-log
func (s *Server) RecordAgentStatusLog(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	var req struct {
		Ext    string `json:"ext"`
		Status string `json:"status"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Ext) == "" {
		fail(c, http.StatusBadRequest, "invalid ext or status")
		return
	}
	switch strings.ToLower(strings.TrimSpace(req.Status)) {
	case "available", "on-break", "logged-out":
	default:
		fail(c, http.StatusBadRequest, "status must be available, on-break or logged-out")
		return
	}
	rec, err := s.Store.RecordAgentStatus(c.Request.Context(), agent.TenantID, req.Ext, agent.UserID, req.Status)
	if err != nil {
		fail(c, http.StatusInternalServerError, "record agent status failed")
		return
	}
	ok(c, rec)
}
