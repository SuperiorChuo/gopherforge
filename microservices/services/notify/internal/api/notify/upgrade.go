package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/notify/internal/store/notify"
)

// GetMyPreference handles GET /api/v1/notify/preferences
func (s *Server) GetMyPreference(c *gin.Context) {
	u, okU := s.requireUser(c)
	if !okU {
		return
	}
	pref, err := s.Store.GetUserPreference(u.TenantID, u.UserID)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ok(c, pref)
}

type savePreferenceReq struct {
	MutedTypes       []string `json:"muted_types"`
	DisabledChannels []string `json:"disabled_channels"`
	DndEnabled       bool     `json:"dnd_enabled"`
	DndStart         string   `json:"dnd_start"`
	DndEnd           string   `json:"dnd_end"`
	DndTimezone      string   `json:"dnd_timezone"`
}

// SaveMyPreference handles PUT /api/v1/notify/preferences
func (s *Server) SaveMyPreference(c *gin.Context) {
	u, okU := s.requireUser(c)
	if !okU {
		return
	}
	var req savePreferenceReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	pref, err := s.Store.SaveUserPreference(u.TenantID, u.UserID, store.UserPreferenceDTO{
		UserID:           u.UserID,
		MutedTypes:       req.MutedTypes,
		DisabledChannels: req.DisabledChannels,
		DndEnabled:       req.DndEnabled,
		DndStart:         strings.TrimSpace(req.DndStart),
		DndEnd:           strings.TrimSpace(req.DndEnd),
		DndTimezone:      strings.TrimSpace(req.DndTimezone),
	})
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ok(c, pref)
}

// DeliveryAnalytics handles GET /api/v1/notify/analytics?days=7
func (s *Server) DeliveryAnalytics(c *gin.Context) {
	u, okU := s.requireUser(c)
	if !okU {
		return
	}
	days := 7
	if raw := strings.TrimSpace(c.Query("days")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			days = n
		}
	}
	report, err := s.Store.DeliveryAnalytics(u.TenantID, days)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ok(c, report)
}
