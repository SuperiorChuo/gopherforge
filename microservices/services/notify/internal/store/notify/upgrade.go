package store

import (
	"encoding/json"
	"errors"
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
	if tenantID == 0 {
		tenantID = 1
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
	if len(userIDs) == 0 {
		return out
	}
	if tenantID == 0 {
		tenantID = 1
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
	if tenantID == 0 {
		tenantID = 1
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

func (s *Store) DeliveryAnalytics(tenantID uint64, days int) (*DeliveryAnalyticsReport, error) {
	if tenantID == 0 {
		tenantID = 1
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

	out := &DeliveryAnalyticsReport{
		Days:       days,
		ByChannel:  make([]ChannelAnalyticsRow, 0),
		ByTemplate: make([]TemplateAnalyticsRow, 0),
		DailyTrend: make([]DailyDeliveryTrend, 0, days),
	}

	_ = s.db.Model(&model.OutboxJob{}).
		Where("tenant_id = ? AND status = ?", tenantID, "pending").
		Count(&out.PendingOutbox).Error
	_ = s.db.Model(&model.OutboxJob{}).
		Where("tenant_id = ? AND status = ?", tenantID, "dead").
		Count(&out.DeadOutbox).Error

	var logs []model.DeliveryLog
	if err := s.db.Model(&model.DeliveryLog{}).
		Select("channel, status, template_code, created_at").
		Where("tenant_id = ? AND created_at >= ?", tenantID, dayStart).
		Order("id DESC").Limit(5000).
		Find(&logs).Error; err != nil {
		return nil, err
	}

	byCh := map[string]*ChannelAnalyticsRow{}
	byTpl := map[string]*TemplateAnalyticsRow{}
	byDaySent := map[string]int64{}
	byDayFailed := map[string]int64{}

	for i := range logs {
		lg := &logs[i]
		ch := lg.Channel
		if ch == "" {
			ch = "unknown"
		}
		chRow := byCh[ch]
		if chRow == nil {
			chRow = &ChannelAnalyticsRow{Channel: ch}
			byCh[ch] = chRow
		}
		tplCode := lg.TemplateCode
		if tplCode == "" {
			tplCode = "(direct)"
		}
		tplRow := byTpl[tplCode]
		if tplRow == nil {
			tplRow = &TemplateAnalyticsRow{TemplateCode: tplCode}
			byTpl[tplCode] = tplRow
		}
		tplRow.Total++
		dayKey := lg.CreatedAt.Format("2006-01-02")

		switch lg.Status {
		case "sent", "stub":
			out.TotalSent++
			chRow.Sent++
			tplRow.Sent++
			byDaySent[dayKey]++
		case "failed":
			out.TotalFailed++
			chRow.Failed++
			tplRow.Failed++
			byDayFailed[dayKey]++
		default:
			out.TotalSkipped++
			chRow.Skipped++
		}
	}

	if attempted := out.TotalSent + out.TotalFailed; attempted > 0 {
		out.SuccessRate = math.Round(float64(out.TotalSent)*1000/float64(attempted)) / 10
	}
	for _, r := range byCh {
		if att := r.Sent + r.Failed; att > 0 {
			r.SuccessRate = math.Round(float64(r.Sent)*1000/float64(att)) / 10
		}
		out.ByChannel = append(out.ByChannel, *r)
	}
	sort.Slice(out.ByChannel, func(i, j int) bool {
		return (out.ByChannel[i].Sent + out.ByChannel[i].Failed) > (out.ByChannel[j].Sent + out.ByChannel[j].Failed)
	})
	for _, r := range byTpl {
		out.ByTemplate = append(out.ByTemplate, *r)
	}
	sort.Slice(out.ByTemplate, func(i, j int) bool {
		return out.ByTemplate[i].Total > out.ByTemplate[j].Total
	})
	if len(out.ByTemplate) > 15 {
		out.ByTemplate = out.ByTemplate[:15]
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
