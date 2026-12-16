package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-admin-kit/services/notify/internal/model"
	"gorm.io/gorm"
)

// UserPreferenceDTO is the parsed representation of UserPreference exposed via HTTP API.
type UserPreferenceDTO struct {
	UserID           uint64   `json:"user_id"`
	MutedTypes       []string `json:"muted_types"`
	DisabledChannels []string `json:"disabled_channels"`
	DndEnabled       bool     `json:"dnd_enabled"`
	DndStart         string   `json:"dnd_start"`
	DndEnd           string   `json:"dnd_end"`
	DndTimezone      string   `json:"dnd_timezone"`
}

func defaultUserPreference(userID uint64) UserPreferenceDTO {
	return UserPreferenceDTO{
		UserID:           userID,
		MutedTypes:       []string{},
		DisabledChannels: []string{},
		DndEnabled:       false,
		DndStart:         "22:00",
		DndEnd:           "08:00",
		DndTimezone:      "Asia/Shanghai",
	}
}

func parseStringSlice(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return []string{}
	}
	return out
}

func toPrefDTO(p *model.UserPreference) UserPreferenceDTO {
	dto := defaultUserPreference(p.UserID)
	dto.MutedTypes = parseStringSlice(p.MutedTypesJSON)
	dto.DisabledChannels = parseStringSlice(p.DisabledChannelsJSON)
	dto.DndEnabled = p.DndEnabled
	if p.DndStart != "" {
		dto.DndStart = p.DndStart
	}
	if p.DndEnd != "" {
		dto.DndEnd = p.DndEnd
	}
	if p.DndTimezone != "" {
		dto.DndTimezone = p.DndTimezone
	}
	return dto
}

func (s *Store) GetUserPreference(tenantID, userID uint64) (UserPreferenceDTO, error) {
	s = s.withTenant(s.db, tenantID)
	if s.db.Error != nil {
		return UserPreferenceDTO{}, s.db.Error
	}
	var row model.UserPreference
	err := s.db.Where("tenant_id = ? AND user_id = ?", tenantID, userID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return defaultUserPreference(userID), nil
	}
	if err != nil {
		return UserPreferenceDTO{}, err
	}
	return toPrefDTO(&row), nil
}

func (s *Store) GetUserPreferencesMap(tenantID uint64, userIDs []uint64) map[uint64]UserPreferenceDTO {
	out := make(map[uint64]UserPreferenceDTO)
	if len(userIDs) == 0 || tenantID == 0 {
		return out
	}
	s = s.withTenant(s.db, tenantID)
	if s.db.Error != nil {
		return out
	}
	if len(userIDs) > 500 {
		userIDs = userIDs[:500]
	}
	var rows []model.UserPreference
	if err := s.db.Where("tenant_id = ? AND user_id IN ?", tenantID, userIDs).Limit(500).Find(&rows).Error; err != nil {
		return out
	}
	for i := range rows {
		out[rows[i].UserID] = toPrefDTO(&rows[i])
	}
	return out
}

func (s *Store) SaveUserPreference(tenantID, userID uint64, in UserPreferenceDTO) (UserPreferenceDTO, error) {
	s = s.withTenant(s.db, tenantID)
	if s.db.Error != nil {
		return UserPreferenceDTO{}, s.db.Error
	}
	mutedJSON, _ := json.Marshal(dedupeLower(in.MutedTypes))
	disabledJSON, _ := json.Marshal(dedupeLower(in.DisabledChannels))
	dndStart := strings.TrimSpace(in.DndStart)
	if dndStart == "" {
		dndStart = "22:00"
	}
	dndEnd := strings.TrimSpace(in.DndEnd)
	if dndEnd == "" {
		dndEnd = "08:00"
	}
	tz := strings.TrimSpace(in.DndTimezone)
	if tz == "" {
		tz = "Asia/Shanghai"
	}

	var row model.UserPreference
	err := s.db.Where("tenant_id = ? AND user_id = ?", tenantID, userID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		row = model.UserPreference{
			TenantID:             tenantID,
			UserID:               userID,
			MutedTypesJSON:       string(mutedJSON),
			DisabledChannelsJSON: string(disabledJSON),
			DndEnabled:           in.DndEnabled,
			DndStart:             dndStart,
			DndEnd:               dndEnd,
			DndTimezone:          tz,
		}
		if err := s.db.Create(&row).Error; err != nil {
			return UserPreferenceDTO{}, err
		}
		return toPrefDTO(&row), nil
	}
	if err != nil {
		return UserPreferenceDTO{}, err
	}
	if err := s.db.Model(&model.UserPreference{}).Where("id = ?", row.ID).Updates(map[string]any{
		"muted_types_json":       string(mutedJSON),
		"disabled_channels_json": string(disabledJSON),
		"dnd_enabled":            in.DndEnabled,
		"dnd_start":              dndStart,
		"dnd_end":                dndEnd,
		"dnd_timezone":           tz,
		"updated_at":             time.Now(),
	}).Error; err != nil {
		return UserPreferenceDTO{}, err
	}
	if err := s.db.First(&row, row.ID).Error; err != nil {
		return UserPreferenceDTO{}, err
	}
	return toPrefDTO(&row), nil
}

func dedupeLower(list []string) []string {
	out := make([]string, 0, len(list))
	seen := make(map[string]struct{}, len(list))
	for _, s := range list {
		v := strings.ToLower(strings.TrimSpace(s))
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func parseHHMM(s string) (int, bool) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return 0, false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

// IsInQuietHours evaluates whether now falls within the user's configured DND quiet window
// (supporting overnight ranges such as 22:00 -> 08:00).
func IsInQuietHours(pref UserPreferenceDTO, now time.Time) bool {
	if !pref.DndEnabled {
		return false
	}
	startMin, ok1 := parseHHMM(pref.DndStart)
	endMin, ok2 := parseHHMM(pref.DndEnd)
	if !ok1 || !ok2 || startMin == endMin {
		return false
	}
	loc, err := time.LoadLocation(pref.DndTimezone)
	if err != nil {
		loc = time.FixedZone("CST", 8*3600)
	}
	localNow := now.In(loc)
	curMin := localNow.Hour()*60 + localNow.Minute()
	if startMin < endMin {
		return curMin >= startMin && curMin < endMin
	}
	return curMin >= startMin || curMin < endMin
}

// ---------- 通知投递效能统计 ----------

type ChannelAnalyticsRow struct {
	Channel     string  `json:"channel"`
	Sent        int64   `json:"sent"`
	Failed      int64   `json:"failed"`
	Skipped     int64   `json:"skipped"`
	SuccessRate float64 `json:"success_rate"`
}

type TemplateAnalyticsRow struct {
	TemplateCode string `json:"template_code"`
	Total        int64  `json:"total"`
	Sent         int64  `json:"sent"`
	Failed       int64  `json:"failed"`
}

type DailyDeliveryTrend struct {
	Date   string `json:"date"`
	Sent   int64  `json:"sent"`
	Failed int64  `json:"failed"`
}

type DeliveryAnalyticsReport struct {
	Days          int                    `json:"days"`
	TotalSent     int64                  `json:"total_sent"`
	TotalFailed   int64                  `json:"total_failed"`
	TotalSkipped  int64                  `json:"total_skipped"`
	SuccessRate   float64                `json:"success_rate"`
	PendingOutbox int64                  `json:"pending_outbox"`
	DeadOutbox    int64                  `json:"dead_outbox"`
	ByChannel     []ChannelAnalyticsRow  `json:"by_channel"`
	ByTemplate    []TemplateAnalyticsRow `json:"by_template"`
	DailyTrend    []DailyDeliveryTrend   `json:"daily_trend"`
}

func deliveryTSGTE(db *gorm.DB, col string) string {
	if db.Name() == "postgres" {
		return col + " >= ?"
	}
	return "julianday(" + col + ") >= julianday(?)"
}

func deliveryDayBucketExpr(db *gorm.DB, col string, offsetSec int) string {
	if db.Name() == "postgres" {
		return fmt.Sprintf("to_char((%s AT TIME ZONE 'UTC') + (%d * INTERVAL '1 second'), 'YYYY-MM-DD')", col, offsetSec)
	}
	return fmt.Sprintf("strftime('%%Y-%%m-%%d', %s, '%+d seconds')", col, offsetSec)
}

func (s *Store) DeliveryAnalytics(tenantID uint64, days int) (*DeliveryAnalyticsReport, error) {
	s = s.withTenant(s.db, tenantID)
	if s.db.Error != nil {
		return nil, s.db.Error
	}
	if days < 1 {
		days = 7
	}
	if days > 90 {
		days = 90
	}
	now := time.Now()
	since := now.AddDate(0, 0, -(days - 1))
	dayStart := time.Date(since.Year(), since.Month(), since.Day(), 0, 0, 0, 0, since.Location())
	_, offsetSec := now.Zone()

	out := &DeliveryAnalyticsReport{
		Days:       days,
		ByChannel:  make([]ChannelAnalyticsRow, 0),
		ByTemplate: make([]TemplateAnalyticsRow, 0),
		DailyTrend: make([]DailyDeliveryTrend, 0, days),
	}

	type outboxStatusRow struct {
		Status string `gorm:"column:status"`
		Cnt    int64  `gorm:"column:cnt"`
	}
	var outboxRows []outboxStatusRow
	if err := s.db.Session(&gorm.Session{}).
		Table(model.OutboxJob{}.TableName()).
		Where("tenant_id = ? AND status IN ?", tenantID, []string{"pending", "dead"}).
		Select("status, COUNT(*) AS cnt").
		Group("status").
		Scan(&outboxRows).Error; err == nil {
		for _, r := range outboxRows {
			switch r.Status {
			case "pending":
				out.PendingOutbox = r.Cnt
			case "dead":
				out.DeadOutbox = r.Cnt
			}
		}
	}

	logBase := func() *gorm.DB {
		return s.db.Session(&gorm.Session{}).
			Table(model.DeliveryLog{}.TableName()).
			Where("tenant_id = ? AND "+deliveryTSGTE(s.db, "created_at"), tenantID, dayStart)
	}

	// 1. Per-channel and overall totals via SQL GROUP BY.
	const channelExpr = "CASE WHEN channel = '' THEN 'unknown' ELSE channel END"
	type chAggRow struct {
		Channel string `gorm:"column:ch"`
		Sent    int64  `gorm:"column:sent"`
		Failed  int64  `gorm:"column:failed"`
		Skipped int64  `gorm:"column:skipped"`
	}
	var chRows []chAggRow
	if err := logBase().
		Select(channelExpr + " AS ch, " +
			"COALESCE(SUM(CASE WHEN status IN ('sent', 'stub') THEN 1 ELSE 0 END), 0) AS sent, " +
			"COALESCE(SUM(CASE WHEN status = 'failed' THEN 1 ELSE 0 END), 0) AS failed, " +
			"COALESCE(SUM(CASE WHEN status NOT IN ('sent', 'stub', 'failed') THEN 1 ELSE 0 END), 0) AS skipped").
		Group(channelExpr).
		Scan(&chRows).Error; err != nil {
		return nil, err
	}
	for _, r := range chRows {
		out.TotalSent += r.Sent
		out.TotalFailed += r.Failed
		out.TotalSkipped += r.Skipped
		row := ChannelAnalyticsRow{
			Channel: r.Channel,
			Sent:    r.Sent,
			Failed:  r.Failed,
			Skipped: r.Skipped,
		}
		if att := r.Sent + r.Failed; att > 0 {
			row.SuccessRate = math.Round(float64(r.Sent)*1000/float64(att)) / 10
		}
		out.ByChannel = append(out.ByChannel, row)
	}
	if attempted := out.TotalSent + out.TotalFailed; attempted > 0 {
		out.SuccessRate = math.Round(float64(out.TotalSent)*1000/float64(attempted)) / 10
	}
	sort.Slice(out.ByChannel, func(i, j int) bool {
		attI := out.ByChannel[i].Sent + out.ByChannel[i].Failed
		attJ := out.ByChannel[j].Sent + out.ByChannel[j].Failed
		if attI != attJ {
			return attI > attJ
		}
		return out.ByChannel[i].Channel < out.ByChannel[j].Channel
	})

	// 2. Top-15 templates via SQL GROUP BY + LIMIT.
	const tplExpr = "CASE WHEN template_code = '' THEN '(direct)' ELSE template_code END"
	type tplAggRow struct {
		TemplateCode string `gorm:"column:tpl"`
		Total        int64  `gorm:"column:total"`
		Sent         int64  `gorm:"column:sent"`
		Failed       int64  `gorm:"column:failed"`
	}
	var tplRows []tplAggRow
	if err := logBase().
		Select(tplExpr + " AS tpl, COUNT(*) AS total, " +
			"COALESCE(SUM(CASE WHEN status IN ('sent', 'stub') THEN 1 ELSE 0 END), 0) AS sent, " +
			"COALESCE(SUM(CASE WHEN status = 'failed' THEN 1 ELSE 0 END), 0) AS failed").
		Group(tplExpr).
		Order("total DESC, tpl ASC").
		Limit(15).
		Scan(&tplRows).Error; err != nil {
		return nil, err
	}
	for _, r := range tplRows {
		out.ByTemplate = append(out.ByTemplate, TemplateAnalyticsRow(r))
	}

	// 3. Daily delivery trend via SQL GROUP BY calendar day.
	dayExpr := deliveryDayBucketExpr(s.db, "created_at", offsetSec)
	type dayAggRow struct {
		Day    string `gorm:"column:day"`
		Sent   int64  `gorm:"column:sent"`
		Failed int64  `gorm:"column:failed"`
	}
	var dayRows []dayAggRow
	if err := logBase().
		Select(dayExpr + " AS day, " +
			"COALESCE(SUM(CASE WHEN status IN ('sent', 'stub') THEN 1 ELSE 0 END), 0) AS sent, " +
			"COALESCE(SUM(CASE WHEN status = 'failed' THEN 1 ELSE 0 END), 0) AS failed").
		Group(dayExpr).
		Order("day ASC").
		Scan(&dayRows).Error; err != nil {
		return nil, err
	}
	byDaySent := make(map[string]int64, len(dayRows))
	byDayFailed := make(map[string]int64, len(dayRows))
	for _, r := range dayRows {
		byDaySent[r.Day] = r.Sent
		byDayFailed[r.Day] = r.Failed
	}
	for d := 0; d < days; d++ {
		day := dayStart.AddDate(0, 0, d).Format("2006-01-02")
		out.DailyTrend = append(out.DailyTrend, DailyDeliveryTrend{
			Date:   day,
			Sent:   byDaySent[day],
			Failed: byDayFailed[day],
		})
	}
	return out, nil
}
