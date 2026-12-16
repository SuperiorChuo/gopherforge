package store

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/ticket/internal/model"
	"gorm.io/gorm"
)

type KeyCount struct {
	Key   string `json:"key"`
	Count int64  `json:"count"`
}

type TicketDailyPoint struct {
	Day      string `json:"day"`
	Created  int64  `json:"created"`
	Resolved int64  `json:"resolved"`
	Overdue  int64  `json:"overdue"`
}

type TicketAgentMetric struct {
	UserID         uint64   `json:"user_id"`
	Assigned       int64    `json:"assigned"`
	Resolved       int64    `json:"resolved"`
	Overdue        int64    `json:"overdue"`
	AvgFRTMinutes  *float64 `json:"avg_frt_minutes,omitempty"`
	AvgMTTRMinutes *float64 `json:"avg_mttr_minutes,omitempty"`
	RatedCount     int64    `json:"rated_count"`
	AvgRating      *float64 `json:"avg_rating,omitempty"`
}

type TicketAnalytics struct {
	Days            int                 `json:"days"`
	TotalCreated    int64               `json:"total_created"`
	TotalResolved   int64               `json:"total_resolved"`
	TotalClosed     int64               `json:"total_closed"`
	OverdueOpen     int64               `json:"overdue_open"`
	EscalationCount int64               `json:"escalation_count"`
	AvgFRTMinutes   *float64            `json:"avg_frt_minutes,omitempty"`
	AvgMTTRMinutes  *float64            `json:"avg_mttr_minutes,omitempty"`
	FRTMetRate      *float64            `json:"frt_met_rate,omitempty"`
	SLAMetRate      *float64            `json:"sla_met_rate,omitempty"`
	RatedCount      int64               `json:"rated_count"`
	AvgRating       *float64            `json:"avg_rating,omitempty"`
	ScoreDist       map[int]int64       `json:"score_dist"`
	ByPriority      []KeyCount          `json:"by_priority"`
	BySource        []KeyCount          `json:"by_source"`
	ByCategory      []KeyCount          `json:"by_category"`
	TopTags         []KeyCount          `json:"top_tags"`
	DailyTrend      []TicketDailyPoint  `json:"daily_trend"`
	Agents          []TicketAgentMetric `json:"agents"`
}

func isPostgres(db *gorm.DB) bool {
	return db.Name() == "postgres"
}

func tsGTE(db *gorm.DB, col string) string {
	if isPostgres(db) {
		return col + " >= ?"
	}
	return "julianday(" + col + ") >= julianday(?)"
}

func tsLT(db *gorm.DB, col string) string {
	if isPostgres(db) {
		return col + " < ?"
	}
	return "julianday(" + col + ") < julianday(?)"
}

func tsColLTE(db *gorm.DB, a, b string) string {
	if isPostgres(db) {
		return a + " <= " + b
	}
	return "julianday(" + a + ") <= julianday(" + b + ")"
}

func diffMinutesExpr(db *gorm.DB, fromCol, toCol string) string {
	if isPostgres(db) {
		return fmt.Sprintf("EXTRACT(EPOCH FROM (%s - %s)) / 60.0", toCol, fromCol)
	}
	return fmt.Sprintf("(julianday(%s) - julianday(%s)) * 1440.0", toCol, fromCol)
}

func dayBucketExpr(db *gorm.DB, col string, offsetSec int) string {
	if isPostgres(db) {
		return fmt.Sprintf("to_char((%s AT TIME ZONE 'UTC') + (%d * INTERVAL '1 second'), 'YYYY-MM-DD')", col, offsetSec)
	}
	return fmt.Sprintf("strftime('%%Y-%%m-%%d', %s, '%+d seconds')", col, offsetSec)
}

// Analytics computes cross-dialect ticket performance, SLA compliance, CSAT,
// breakdowns, daily trend, and agent leaderboard using SQL GROUP BY / narrow
// aggregate projections without loading full Ticket rows or triggering AfterFind.
func (s *Store) Analytics(tenantID uint64, days int) (*TicketAnalytics, error) {
	if days <= 0 || days > 365 {
		days = 30
	}
	now := time.Now()
	since := now.AddDate(0, 0, -days)
	_, offsetSec := now.Zone()

	db := dbscope.Tenant(s.db, tenantID)
	base := func() *gorm.DB {
		return tenantQ(db.Session(&gorm.Session{}).Table(model.Ticket{}.TableName()), tenantID)
	}

	out := &TicketAnalytics{
		Days:       days,
		ScoreDist:  map[int]int64{1: 0, 2: 0, 3: 0, 4: 0, 5: 0},
		ByPriority: make([]KeyCount, 0),
		BySource:   make([]KeyCount, 0),
		ByCategory: make([]KeyCount, 0),
		TopTags:    make([]KeyCount, 0),
		DailyTrend: make([]TicketDailyPoint, 0),
		Agents:     make([]TicketAgentMetric, 0),
	}

	inCreatedSQL := tsGTE(db, "created_at")
	isOverdueSQL := "status IN (?, ?) AND due_at IS NOT NULL AND " + tsLT(db, "due_at")
	frtInWinSQL := "first_response_at IS NOT NULL AND " + tsGTE(db, "first_response_at")
	frtMins := diffMinutesExpr(db, "created_at", "first_response_at")
	frtValidSQL := frtInWinSQL + " AND " + frtMins + " >= 0 AND " + frtMins + " <= 43200"
	resInWinSQL := "resolved_at IS NOT NULL AND " + tsGTE(db, "resolved_at")
	mttrMins := diffMinutesExpr(db, "created_at", "resolved_at")
	mttrValidSQL := resInWinSQL + " AND " + mttrMins + " >= 0 AND " + mttrMins + " <= 86400"
	closedInWinSQL := "closed_at IS NOT NULL AND " + tsGTE(db, "closed_at")
	ratedInWinSQL := "rating_score IS NOT NULL AND (rated_at IS NULL OR " + tsGTE(db, "rated_at") + ")"

	windowWhere := "(" +
		inCreatedSQL +
		" OR (" + resInWinSQL + ")" +
		" OR (" + closedInWinSQL + ")" +
		" OR (" + frtInWinSQL + ")" +
		" OR (rated_at IS NOT NULL AND " + tsGTE(db, "rated_at") + ")" +
		" OR status IN (?, ?))"
	windowArgs := []any{since, since, since, since, since, model.StatusOpen, model.StatusInProgress}

	// 1. Core KPI summary in one aggregate SQL pass.
	type summaryRow struct {
		TotalCreated    int64   `gorm:"column:total_created"`
		TotalResolved   int64   `gorm:"column:total_resolved"`
		TotalClosed     int64   `gorm:"column:total_closed"`
		OverdueOpen     int64   `gorm:"column:overdue_open"`
		EscalationCount int64   `gorm:"column:escalation_count"`
		FRTSum          float64 `gorm:"column:frt_sum"`
		FRTCnt          int64   `gorm:"column:frt_cnt"`
		FRTTracked      int64   `gorm:"column:frt_tracked"`
		FRTMet          int64   `gorm:"column:frt_met"`
		MTTRSum         float64 `gorm:"column:mttr_sum"`
		MTTRCnt         int64   `gorm:"column:mttr_cnt"`
		SLATracked      int64   `gorm:"column:sla_tracked"`
		SLAMet          int64   `gorm:"column:sla_met"`
		RatedCount      int64   `gorm:"column:rated_count"`
		RateSum         float64 `gorm:"column:rate_sum"`
	}
	var sumParts []string
	var sumArgs []any
	addSum := func(expr string, args ...any) {
		sumParts = append(sumParts, expr)
		sumArgs = append(sumArgs, args...)
	}
	addSum("COALESCE(SUM(CASE WHEN "+inCreatedSQL+" THEN 1 ELSE 0 END), 0) AS total_created", since)
	addSum("COALESCE(SUM(CASE WHEN "+resInWinSQL+" THEN 1 ELSE 0 END), 0) AS total_resolved", since)
	addSum("COALESCE(SUM(CASE WHEN "+closedInWinSQL+" THEN 1 ELSE 0 END), 0) AS total_closed", since)
	addSum("COALESCE(SUM(CASE WHEN "+isOverdueSQL+" THEN 1 ELSE 0 END), 0) AS overdue_open", model.StatusOpen, model.StatusInProgress, now)
	addSum("COALESCE(SUM(CASE WHEN "+inCreatedSQL+" AND escalated_at IS NOT NULL THEN 1 ELSE 0 END), 0) AS escalation_count", since)
	addSum("COALESCE(SUM(CASE WHEN "+frtValidSQL+" THEN "+frtMins+" ELSE 0 END), 0) AS frt_sum", since)
	addSum("COALESCE(SUM(CASE WHEN "+frtValidSQL+" THEN 1 ELSE 0 END), 0) AS frt_cnt", since)
	addSum("COALESCE(SUM(CASE WHEN "+frtInWinSQL+" THEN CASE WHEN first_response_due_at IS NOT NULL THEN 1 ELSE 0 END WHEN "+inCreatedSQL+" AND first_response_due_at IS NOT NULL AND "+tsLT(db, "first_response_due_at")+" THEN 1 ELSE 0 END), 0) AS frt_tracked", since, since, now)
	addSum("COALESCE(SUM(CASE WHEN "+frtInWinSQL+" AND first_response_due_at IS NOT NULL AND "+tsColLTE(db, "first_response_at", "first_response_due_at")+" THEN 1 ELSE 0 END), 0) AS frt_met", since)
	addSum("COALESCE(SUM(CASE WHEN "+mttrValidSQL+" THEN "+mttrMins+" ELSE 0 END), 0) AS mttr_sum", since)
	addSum("COALESCE(SUM(CASE WHEN "+mttrValidSQL+" THEN 1 ELSE 0 END), 0) AS mttr_cnt", since)
	addSum("COALESCE(SUM(CASE WHEN "+resInWinSQL+" THEN CASE WHEN due_at IS NOT NULL THEN 1 ELSE 0 END WHEN "+inCreatedSQL+" AND "+isOverdueSQL+" THEN 1 ELSE 0 END), 0) AS sla_tracked", since, since, model.StatusOpen, model.StatusInProgress, now)
	addSum("COALESCE(SUM(CASE WHEN "+resInWinSQL+" AND due_at IS NOT NULL AND "+tsColLTE(db, "resolved_at", "due_at")+" THEN 1 ELSE 0 END), 0) AS sla_met", since)
	addSum("COALESCE(SUM(CASE WHEN "+ratedInWinSQL+" THEN 1 ELSE 0 END), 0) AS rated_count", since)
	addSum("COALESCE(SUM(CASE WHEN "+ratedInWinSQL+" THEN rating_score ELSE 0 END), 0) AS rate_sum", since)

	var summary summaryRow
	if err := base().
		Where(windowWhere, windowArgs...).
		Select(strings.Join(sumParts, ", "), sumArgs...).
		Scan(&summary).Error; err != nil {
		return nil, err
	}

	out.TotalCreated = summary.TotalCreated
	out.TotalResolved = summary.TotalResolved
	out.TotalClosed = summary.TotalClosed
	out.OverdueOpen = summary.OverdueOpen
	out.EscalationCount = summary.EscalationCount
	out.RatedCount = summary.RatedCount
	if summary.FRTCnt > 0 {
		v := summary.FRTSum / float64(summary.FRTCnt)
		out.AvgFRTMinutes = &v
	}
	if summary.MTTRCnt > 0 {
		v := summary.MTTRSum / float64(summary.MTTRCnt)
		out.AvgMTTRMinutes = &v
	}
	if summary.FRTTracked > 0 {
		v := float64(summary.FRTMet) / float64(summary.FRTTracked)
		out.FRTMetRate = &v
	}
	if summary.SLATracked > 0 {
		v := float64(summary.SLAMet) / float64(summary.SLATracked)
		out.SLAMetRate = &v
	}
	if summary.RatedCount > 0 {
		v := summary.RateSum / float64(summary.RatedCount)
		out.AvgRating = &v
	}

	// 2. CSAT score distribution (GROUP BY rating_score).
	type scoreDistRow struct {
		Score int   `gorm:"column:score"`
		Cnt   int64 `gorm:"column:cnt"`
	}
	var scoreRows []scoreDistRow
	if err := base().
		Where(windowWhere, windowArgs...).
		Where(ratedInWinSQL, since).
		Select("rating_score AS score, COUNT(*) AS cnt").
		Group("rating_score").
		Scan(&scoreRows).Error; err != nil {
		return nil, err
	}
	for _, r := range scoreRows {
		out.ScoreDist[r.Score] = r.Cnt
	}

	// 3. Priority / Source / Category breakdowns (SQL GROUP BY + LIMIT 10).
	type groupCountRow struct {
		K   string `gorm:"column:k"`
		Cnt int64  `gorm:"column:cnt"`
	}
	queryBreakdown := func(keyExpr string, limit int) ([]KeyCount, error) {
		var rows []groupCountRow
		if err := base().
			Where(inCreatedSQL, since).
			Select(keyExpr + " AS k, COUNT(*) AS cnt").
			Group(keyExpr).
			Order("cnt DESC, k ASC").
			Limit(limit).
			Scan(&rows).Error; err != nil {
			return nil, err
		}
		res := make([]KeyCount, 0, len(rows))
		for _, r := range rows {
			res = append(res, KeyCount{Key: r.K, Count: r.Cnt})
		}
		return res, nil
	}
	var err error
	if out.ByPriority, err = queryBreakdown("priority", 10); err != nil {
		return nil, err
	}
	if out.BySource, err = queryBreakdown("source", 10); err != nil {
		return nil, err
	}
	if out.ByCategory, err = queryBreakdown("CASE WHEN category = '' THEN '未分类' ELSE category END", 10); err != nil {
		return nil, err
	}

	// 4. Top tags: group distinct non-empty tags_json payloads in SQL (no full
	// Ticket struct hydration or AfterFind double-decoding).
	type tagGroupRow struct {
		TagsJSON string `gorm:"column:tags_json"`
		Cnt      int64  `gorm:"column:cnt"`
	}
	var tagGroups []tagGroupRow
	if err := base().
		Where(inCreatedSQL, since).
		Where("tags_json <> '' AND tags_json <> '[]'").
		Select("tags_json, COUNT(*) AS cnt").
		Group("tags_json").
		Order("cnt DESC").
		Limit(5000).
		Scan(&tagGroups).Error; err != nil {
		return nil, err
	}
	tagMap := make(map[string]int64)
	for _, g := range tagGroups {
		for _, tg := range model.ParseTagsJSON(g.TagsJSON) {
			tagMap[tg] += g.Cnt
		}
	}
	out.TopTags = make([]KeyCount, 0, len(tagMap))
	for k, v := range tagMap {
		out.TopTags = append(out.TopTags, KeyCount{Key: k, Count: v})
	}
	sort.Slice(out.TopTags, func(i, j int) bool {
		if out.TopTags[i].Count != out.TopTags[j].Count {
			return out.TopTags[i].Count > out.TopTags[j].Count
		}
		return out.TopTags[i].Key < out.TopTags[j].Key
	})
	if len(out.TopTags) > 12 {
		out.TopTags = out.TopTags[:12]
	}

	// 5. Daily trend (created/overdue by created day + resolved by resolved day).
	type dayAgg struct {
		created, resolved, overdue int64
	}
	dayMap := map[string]*dayAgg{}
	getDay := func(k string) *dayAgg {
		if b, ok := dayMap[k]; ok {
			return b
		}
		b := &dayAgg{}
		dayMap[k] = b
		return b
	}
	createdDayExpr := dayBucketExpr(db, "created_at", offsetSec)
	type createdDayRow struct {
		Day     string `gorm:"column:day"`
		Created int64  `gorm:"column:created"`
		Overdue int64  `gorm:"column:overdue"`
	}
	var createdDays []createdDayRow
	if err := base().
		Where(inCreatedSQL, since).
		Select(createdDayExpr+" AS day, COUNT(*) AS created, COALESCE(SUM(CASE WHEN "+isOverdueSQL+" THEN 1 ELSE 0 END), 0) AS overdue",
			model.StatusOpen, model.StatusInProgress, now).
		Group(createdDayExpr).
		Order("day ASC").
		Scan(&createdDays).Error; err != nil {
		return nil, err
	}
	for _, r := range createdDays {
		if r.Day == "" {
			continue
		}
		b := getDay(r.Day)
		b.created += r.Created
		b.overdue += r.Overdue
	}

	resolvedDayExpr := dayBucketExpr(db, "resolved_at", offsetSec)
	type resolvedDayRow struct {
		Day      string `gorm:"column:day"`
		Resolved int64  `gorm:"column:resolved"`
	}
	var resolvedDays []resolvedDayRow
	if err := base().
		Where(resInWinSQL, since).
		Select(resolvedDayExpr + " AS day, COUNT(*) AS resolved").
		Group(resolvedDayExpr).
		Order("day ASC").
		Scan(&resolvedDays).Error; err != nil {
		return nil, err
	}
	for _, r := range resolvedDays {
		if r.Day == "" {
			continue
		}
		getDay(r.Day).resolved += r.Resolved
	}

	dayKeys := make([]string, 0, len(dayMap))
	for k := range dayMap {
		dayKeys = append(dayKeys, k)
	}
	sort.Strings(dayKeys)
	out.DailyTrend = make([]TicketDailyPoint, 0, len(dayKeys))
	for _, k := range dayKeys {
		b := dayMap[k]
		out.DailyTrend = append(out.DailyTrend, TicketDailyPoint{
			Day:      k,
			Created:  b.created,
			Resolved: b.resolved,
			Overdue:  b.overdue,
		})
	}

	// 6. Agent leaderboard (SQL GROUP BY assignee_user_id).
	type agentRow struct {
		UserID   uint64  `gorm:"column:assignee_user_id"`
		Assigned int64   `gorm:"column:assigned"`
		Resolved int64   `gorm:"column:resolved"`
		Overdue  int64   `gorm:"column:overdue"`
		FRTSum   float64 `gorm:"column:frt_sum"`
		FRTCnt   int64   `gorm:"column:frt_cnt"`
		MTTRSum  float64 `gorm:"column:mttr_sum"`
		MTTRCnt  int64   `gorm:"column:mttr_cnt"`
		RateSum  float64 `gorm:"column:rate_sum"`
		RateCnt  int64   `gorm:"column:rate_cnt"`
	}
	var agParts []string
	var agArgs []any
	addAg := func(expr string, args ...any) {
		agParts = append(agParts, expr)
		agArgs = append(agArgs, args...)
	}
	addAg("assignee_user_id")
	addAg("COALESCE(SUM(CASE WHEN "+inCreatedSQL+" THEN 1 ELSE 0 END), 0) AS assigned", since)
	addAg("COALESCE(SUM(CASE WHEN "+mttrValidSQL+" THEN 1 ELSE 0 END), 0) AS resolved", since)
	addAg("COALESCE(SUM(CASE WHEN "+inCreatedSQL+" AND "+isOverdueSQL+" THEN 1 ELSE 0 END), 0) AS overdue", since, model.StatusOpen, model.StatusInProgress, now)
	addAg("COALESCE(SUM(CASE WHEN "+frtValidSQL+" THEN "+frtMins+" ELSE 0 END), 0) AS frt_sum", since)
	addAg("COALESCE(SUM(CASE WHEN "+frtValidSQL+" THEN 1 ELSE 0 END), 0) AS frt_cnt", since)
	addAg("COALESCE(SUM(CASE WHEN "+mttrValidSQL+" THEN "+mttrMins+" ELSE 0 END), 0) AS mttr_sum", since)
	addAg("COALESCE(SUM(CASE WHEN "+mttrValidSQL+" THEN 1 ELSE 0 END), 0) AS mttr_cnt", since)
	addAg("COALESCE(SUM(CASE WHEN "+ratedInWinSQL+" THEN rating_score ELSE 0 END), 0) AS rate_sum", since)
	addAg("COALESCE(SUM(CASE WHEN "+ratedInWinSQL+" THEN 1 ELSE 0 END), 0) AS rate_cnt", since)

	var agentRows []agentRow
	if err := base().
		Where("assignee_user_id > 0").
		Where(windowWhere, windowArgs...).
		Select(strings.Join(agParts, ", "), agArgs...).
		Group("assignee_user_id").
		Order("resolved DESC, assigned DESC, assignee_user_id ASC").
		Scan(&agentRows).Error; err != nil {
		return nil, err
	}
	out.Agents = make([]TicketAgentMetric, 0, len(agentRows))
	for _, a := range agentRows {
		if a.Assigned == 0 && a.Resolved == 0 && a.Overdue == 0 && a.FRTCnt == 0 && a.MTTRCnt == 0 && a.RateCnt == 0 {
			continue
		}
		m := TicketAgentMetric{
			UserID:     a.UserID,
			Assigned:   a.Assigned,
			Resolved:   a.Resolved,
			Overdue:    a.Overdue,
			RatedCount: a.RateCnt,
		}
		if a.FRTCnt > 0 {
			v := a.FRTSum / float64(a.FRTCnt)
			m.AvgFRTMinutes = &v
		}
		if a.MTTRCnt > 0 {
			v := a.MTTRSum / float64(a.MTTRCnt)
			m.AvgMTTRMinutes = &v
		}
		if a.RateCnt > 0 {
			v := a.RateSum / float64(a.RateCnt)
			m.AvgRating = &v
		}
		out.Agents = append(out.Agents, m)
	}

	return out, nil
}
