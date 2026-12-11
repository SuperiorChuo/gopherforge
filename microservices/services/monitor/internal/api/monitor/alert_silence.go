package monitor

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	monitorsvc "github.com/go-admin-kit/services/monitor/internal/service/monitor"
	"github.com/go-admin-kit/services/shared/pkg/response"
	"gorm.io/gorm"
)

func alertActorFromContext(c *gin.Context) (uint64, string) {
	var uid uint64
	if v := c.GetUint("user_id"); v > 0 {
		uid = uint64(v)
	} else if raw := strings.TrimSpace(c.GetHeader("X-Auth-User-ID")); raw != "" {
		if parsed, err := strconv.ParseUint(raw, 10, 64); err == nil {
			uid = parsed
		}
	}
	name := strings.TrimSpace(c.GetString("username"))
	if name == "" {
		name = strings.TrimSpace(c.GetHeader("X-Auth-Username"))
	}
	return uid, name
}

func (a *AlertAPI) AckEvent(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "invalid alert event id")
		return
	}
	var req struct {
		AckStatus string `json:"ack_status"`
		AckNote   string `json:"ack_note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil && c.Request.ContentLength > 0 {
		response.BadRequest(c, invalidRequestBodyMessage)
		return
	}
	actorID, actorName := alertActorFromContext(c)
	event, err := a.service.AckEventContext(c.Request.Context(), id, a.scope, req.AckStatus, actorID, actorName, req.AckNote)
	if err != nil {
		if errors.Is(err, monitorsvc.ErrInvalidAlertAckStatus) {
			response.BadRequest(c, "invalid ack status")
			return
		}
		a.handleError(c, err)
		return
	}
	response.Success(c, event)
}

func (a *AlertAPI) SilenceRule(c *gin.Context) {
	id, ok := parseAlertRuleID(c)
	if !ok || !a.checkRuleScope(c, id) {
		return
	}
	var req struct {
		DurationMinutes int `json:"duration_minutes"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, invalidRequestBodyMessage)
		return
	}
	rule, err := a.service.SilenceRuleContext(c.Request.Context(), id, req.DurationMinutes)
	if err != nil {
		if errors.Is(err, monitorsvc.ErrInvalidAlertSilence) {
			response.BadRequest(c, "invalid silence duration")
			return
		}
		a.handleError(c, err)
		return
	}
	response.Success(c, rule)
}

func (a *AlertAPI) ListSilences(c *gin.Context) {
	list, err := a.service.ListSilencesContext(c.Request.Context())
	if err != nil {
		a.handleError(c, err)
		return
	}
	response.Success(c, gin.H{"list": list, "total": len(list)})
}

func (a *AlertAPI) CreateSilence(c *gin.Context) {
	var req struct {
		Name          string     `json:"name"`
		MetricPattern string     `json:"metric_pattern"`
		TargetPattern string     `json:"target_pattern"`
		Severity      string     `json:"severity"`
		StartsAt      *time.Time `json:"starts_at"`
		EndsAt        *time.Time `json:"ends_at"`
		Comment       string     `json:"comment"`
		Enabled       *bool      `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.StartsAt == nil || req.EndsAt == nil {
		response.BadRequest(c, invalidRequestBodyMessage)
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	actorID, actorName := alertActorFromContext(c)
	silence, err := a.service.CreateSilenceContext(c.Request.Context(), monitorsvc.AlertSilenceInput{
		Name:          req.Name,
		MetricPattern: req.MetricPattern,
		TargetPattern: req.TargetPattern,
		Severity:      req.Severity,
		StartsAt:      *req.StartsAt,
		EndsAt:        *req.EndsAt,
		Comment:       req.Comment,
		Enabled:       enabled,
		CreatedBy:     actorID,
		CreatedByName: actorName,
	})
	if err != nil {
		if errors.Is(err, monitorsvc.ErrInvalidAlertSilence) || errors.Is(err, monitorsvc.ErrInvalidAlertSeverity) {
			response.BadRequest(c, "invalid silence window")
			return
		}
		a.handleError(c, err)
		return
	}
	response.Success(c, silence)
}

func (a *AlertAPI) UpdateSilence(c *gin.Context) {
	id, ok := parseAlertRuleID(c)
	if !ok {
		return
	}
	var req struct {
		Name          *string    `json:"name"`
		MetricPattern *string    `json:"metric_pattern"`
		TargetPattern *string    `json:"target_pattern"`
		Severity      *string    `json:"severity"`
		StartsAt      *time.Time `json:"starts_at"`
		EndsAt        *time.Time `json:"ends_at"`
		Comment       *string    `json:"comment"`
		Enabled       *bool      `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, invalidRequestBodyMessage)
		return
	}
	updates := map[string]any{}
	if req.Name != nil {
		n := strings.TrimSpace(*req.Name)
		if n == "" || len(n) > 120 {
			response.BadRequest(c, "invalid silence name")
			return
		}
		updates["name"] = n
	}
	if req.MetricPattern != nil {
		updates["metric_pattern"] = strings.TrimSpace(*req.MetricPattern)
	}
	if req.TargetPattern != nil {
		updates["target_pattern"] = strings.TrimSpace(*req.TargetPattern)
	}
	if req.Severity != nil {
		sev := strings.ToLower(strings.TrimSpace(*req.Severity))
		if err := monitorsvc.ValidateAlertSeverity(sev); err != nil {
			response.BadRequest(c, "invalid severity")
			return
		}
		updates["severity"] = sev
	}
	if req.StartsAt != nil {
		updates["starts_at"] = req.StartsAt.UTC()
	}
	if req.EndsAt != nil {
		updates["ends_at"] = req.EndsAt.UTC()
	}
	if req.Comment != nil {
		updates["comment"] = strings.TrimSpace(*req.Comment)
	}
	if req.Enabled != nil {
		updates["enabled"] = *req.Enabled
	}
	updated, err := a.service.UpdateSilenceContext(c.Request.Context(), id, updates)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.NotFound(c, "alert silence not found")
			return
		}
		a.handleError(c, err)
		return
	}
	response.Success(c, updated)
}

func (a *AlertAPI) DeleteSilence(c *gin.Context) {
	id, ok := parseAlertRuleID(c)
	if !ok {
		return
	}
	if err := a.service.DeleteSilenceContext(c.Request.Context(), id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.NotFound(c, "alert silence not found")
			return
		}
		a.handleError(c, err)
		return
	}
	response.Success(c, gin.H{"deleted": id})
}
