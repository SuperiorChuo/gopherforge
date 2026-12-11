package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/bpm/internal/engine"
	"github.com/go-admin-kit/services/bpm/internal/model"
)

// ---------- 批量审批 ----------

type batchTaskReq struct {
	TaskIDs []uint64 `json:"task_ids"`
	Action  string   `json:"action"` // approve | reject
	Comment string   `json:"comment"`
}

type batchTaskFailItem struct {
	TaskID uint64 `json:"task_id"`
	Reason string `json:"reason"`
}

// BatchHandleTasks handles POST /api/v1/bpm/tasks/batch —— 批量同意或批量拒绝（单次最多 50 条）。
// 逐条执行引擎动作并分发副作用，部分失败不阻断其余条目，汇总成功/失败明细返回。
func (s *Server) BatchHandleTasks(c *gin.Context) {
	u, authed := s.requireUser(c)
	if !authed {
		return
	}
	var req batchTaskReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action != "approve" && action != "reject" {
		fail(c, http.StatusBadRequest, "action 仅支持 approve 或 reject")
		return
	}
	if len(req.TaskIDs) == 0 {
		fail(c, http.StatusBadRequest, "请至少选择一条待办任务")
		return
	}
	if len(req.TaskIDs) > 50 {
		fail(c, http.StatusBadRequest, "单次批量审批最多处理 50 条待办")
		return
	}
	comment := strings.TrimSpace(req.Comment)
	if action == "reject" && comment == "" {
		fail(c, http.StatusBadRequest, "批量拒绝必须填写意见")
		return
	}

	seen := make(map[uint64]struct{}, len(req.TaskIDs))
	succeededIDs := make([]uint64, 0, len(req.TaskIDs))
	failed := make([]batchTaskFailItem, 0)

	for _, tid := range req.TaskIDs {
		if tid == 0 {
			continue
		}
		if _, dup := seen[tid]; dup {
			continue
		}
		seen[tid] = struct{}{}

		var (
			eff *engine.Effects
			err error
		)
		if action == "approve" {
			eff, err = s.Engine.ApproveWithForm(u.TenantID, tid, u.UserID, comment, nil)
		} else {
			eff, err = s.Engine.Reject(u.TenantID, tid, u.UserID, comment)
		}
		if err != nil {
			failed = append(failed, batchTaskFailItem{TaskID: tid, Reason: err.Error()})
			continue
		}
		s.applyEffects(eff)
		succeededIDs = append(succeededIDs, tid)
	}

	ok(c, gin.H{
		"total":         len(seen),
		"succeeded":     len(succeededIDs),
		"succeeded_ids": succeededIDs,
		"failed":        failed,
	})
}

// ---------- 审批代理人规则（休假/出差自动代理） ----------

type delegationRuleReq struct {
	PrincipalUserID uint64  `json:"principal_user_id"`
	ProxyUserID     uint64  `json:"proxy_user_id"`
	DefinitionKey   *string `json:"definition_key"`
	StartAt         string  `json:"start_at"`
	EndAt           string  `json:"end_at"`
	Reason          *string `json:"reason"`
	Enabled         *bool   `json:"enabled"`
}

func parseFlexTime(raw string) (time.Time, error) {
	s := strings.TrimSpace(raw)
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, http.ErrNotSupported
}

// ListDelegations handles GET /api/v1/bpm/delegations
func (s *Server) ListDelegations(c *gin.Context) {
	u, authed := s.requireUser(c)
	if !authed {
		return
	}
	allScope := u.PlatformAdmin && c.Query("scope") == "all"
	list, err := s.Store.ListDelegationRules(u.TenantID, u.UserID, allScope)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ok(c, gin.H{"list": list, "total": len(list)})
}

// CreateDelegation handles POST /api/v1/bpm/delegations
func (s *Server) CreateDelegation(c *gin.Context) {
	u, authed := s.requireUser(c)
	if !authed {
		return
	}
	var req delegationRuleReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	principalID := u.UserID
	if req.PrincipalUserID > 0 && req.PrincipalUserID != u.UserID {
		if !u.PlatformAdmin {
			fail(c, http.StatusForbidden, "仅平台管理员可为他人配置审批代理")
			return
		}
		principalID = req.PrincipalUserID
	}
	startAt, err := parseFlexTime(req.StartAt)
	if err != nil {
		fail(c, http.StatusBadRequest, "start_at 格式无效（需 RFC3339 或 YYYY-MM-DD HH:mm:ss）")
		return
	}
	endAt, err := parseFlexTime(req.EndAt)
	if err != nil {
		fail(c, http.StatusBadRequest, "end_at 格式无效（需 RFC3339 或 YYYY-MM-DD HH:mm:ss）")
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	defKey := ""
	if req.DefinitionKey != nil {
		defKey = strings.TrimSpace(*req.DefinitionKey)
	}
	reason := ""
	if req.Reason != nil {
		reason = strings.TrimSpace(*req.Reason)
	}
	rule := &model.DelegationRule{
		TenantID:        u.TenantID,
		PrincipalUserID: principalID,
		ProxyUserID:     req.ProxyUserID,
		DefinitionKey:   defKey,
		StartAt:         startAt,
		EndAt:           endAt,
		Reason:          reason,
		Enabled:         enabled,
		CreatedBy:       u.UserID,
	}
	if err := s.Store.CreateDelegationRule(rule); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	ok(c, rule)
}

// UpdateDelegation handles PUT /api/v1/bpm/delegations/:id
func (s *Server) UpdateDelegation(c *gin.Context) {
	u, authed := s.requireUser(c)
	if !authed {
		return
	}
	id, valid := pathID(c, "id")
	if !valid {
		return
	}
	rule, err := s.Store.GetDelegationRule(id, u.TenantID)
	if err != nil {
		notFoundOr(c, err, "代理规则不存在")
		return
	}
	if rule.PrincipalUserID != u.UserID && !u.PlatformAdmin {
		fail(c, http.StatusForbidden, "无权修改该代理规则")
		return
	}
	var req delegationRuleReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	if req.ProxyUserID > 0 {
		rule.ProxyUserID = req.ProxyUserID
	}
	if req.StartAt != "" {
		t, err := parseFlexTime(req.StartAt)
		if err != nil {
			fail(c, http.StatusBadRequest, "start_at 格式无效")
			return
		}
		rule.StartAt = t
	}
	if req.EndAt != "" {
		t, err := parseFlexTime(req.EndAt)
		if err != nil {
			fail(c, http.StatusBadRequest, "end_at 格式无效")
			return
		}
		rule.EndAt = t
	}
	if req.DefinitionKey != nil {
		rule.DefinitionKey = strings.TrimSpace(*req.DefinitionKey)
	}
	if req.Reason != nil {
		rule.Reason = strings.TrimSpace(*req.Reason)
	}
	if req.Enabled != nil {
		rule.Enabled = *req.Enabled
	}
	if err := s.Store.UpdateDelegationRule(rule); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	ok(c, rule)
}

// DeleteDelegation handles DELETE /api/v1/bpm/delegations/:id
func (s *Server) DeleteDelegation(c *gin.Context) {
	u, authed := s.requireUser(c)
	if !authed {
		return
	}
	id, valid := pathID(c, "id")
	if !valid {
		return
	}
	rule, err := s.Store.GetDelegationRule(id, u.TenantID)
	if err != nil {
		notFoundOr(c, err, "代理规则不存在")
		return
	}
	if rule.PrincipalUserID != u.UserID && !u.PlatformAdmin {
		fail(c, http.StatusForbidden, "无权删除该代理规则")
		return
	}
	if err := s.Store.DeleteDelegationRule(id, u.TenantID); err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ok(c, gin.H{"deleted": id})
}
