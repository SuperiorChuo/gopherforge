package store

import (
	"sort"
	"time"

	"github.com/go-admin-kit/services/ticket/internal/model"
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

// Analytics computes cross-dialect ticket performance, SLA compliance, CSAT,
// breakdowns, daily trend, and agent leaderboard over a bounded 5000-row window.
func (s *Store) Analytics(tenantID uint64, days int) (*TicketAnalytics, error) {
	if days <= 0 || days > 365 {
		days = 30
	}
	since := time.Now().AddDate(0, 0, -days)
	now := time.Now()

	var rows []model.Ticket
	if err := tenantQ(s.db.Model(&model.Ticket{}), tenantID).
		Where("created_at >= ? OR resolved_at >= ? OR status IN ?", since, since, []string{model.StatusOpen, model.StatusInProgress}).
		Order("id DESC").Limit(5000).Find(&rows).Error; err != nil {
		return nil, err
	}

	out := &TicketAnalytics{
		Days:      days,
		ScoreDist: map[int]int64{1: 0, 2: 0, 3: 0, 4: 0, 5: 0},
	}

	prioMap := map[string]int64{}
	srcMap := map[string]int64{}
	catMap := map[string]int64{}
	tagMap := map[string]int64{}

	type dayAgg struct {
		created, resolved, overdue int64
	}
	dayMap := map[string]*dayAgg{}
	getDay := func(t time.Time) *dayAgg {
		k := t.Format("2006-01-02")
		if b, ok := dayMap[k]; ok {
			return b
		}
		b := &dayAgg{}
		dayMap[k] = b
		return b
	}

	type agentAcc struct {
		assigned, resolved, overdue int64
		frtSum, mttrSum, rateSum    float64
		frtCnt, mttrCnt, rateCnt    int64
	}
	agentMap := map[uint64]*agentAcc{}
	getAgent := func(uid uint64) *agentAcc {
		if a, ok := agentMap[uid]; ok {
			return a
		}
		a := &agentAcc{}
		agentMap[uid] = a
		return a
	}

	var frtSum, mttrSum, rateSum float64
	var frtCnt, mttrCnt int64
	var frtTracked, frtMet, slaTracked, slaMet int64

	for _, t := range rows {
		inCreated := !t.CreatedAt.Before(since)
		isOpenish := t.Status == model.StatusOpen || t.Status == model.StatusInProgress
		isOverdueNow := isOpenish && t.DueAt != nil && t.DueAt.Before(now)

		if isOverdueNow {
			out.OverdueOpen++
		}

		if inCreated {
			out.TotalCreated++
			prioMap[t.Priority]++
			srcMap[t.Source]++
			cat := t.Category
			if cat == "" {
				cat = "未分类"
			}
			catMap[cat]++
			for _, tg := range model.ParseTagsJSON(t.TagsJSON) {
				tagMap[tg]++
			}
			db := getDay(t.CreatedAt)
			db.created++
			if isOverdueNow {
				db.overdue++
			}
			if t.EscalatedAt != nil {
				out.EscalationCount++
			}
			if t.AssigneeUserID > 0 {
				ag := getAgent(t.AssigneeUserID)
				ag.assigned++
				if isOverdueNow {
					ag.overdue++
				}
			}
		}

		if t.FirstResponseAt != nil && !t.FirstResponseAt.Before(since) {
			mins := t.FirstResponseAt.Sub(t.CreatedAt).Minutes()
			if mins >= 0 && mins <= 60*24*30 {
				frtSum += mins
				frtCnt++
				if t.AssigneeUserID > 0 {
					ag := getAgent(t.AssigneeUserID)
					ag.frtSum += mins
					ag.frtCnt++
				}
			}
			if t.FirstResponseDueAt != nil {
				frtTracked++
				if !t.FirstResponseAt.After(*t.FirstResponseDueAt) {
					frtMet++
				}
			}
		} else if inCreated && t.FirstResponseDueAt != nil && t.FirstResponseDueAt.Before(now) {
			frtTracked++
		}

		if t.ResolvedAt != nil && !t.ResolvedAt.Before(since) {
			out.TotalResolved++
			getDay(*t.ResolvedAt).resolved++
			mins := t.ResolvedAt.Sub(t.CreatedAt).Minutes()
			if mins >= 0 && mins <= 60*24*60 {
				mttrSum += mins
				mttrCnt++
				if t.AssigneeUserID > 0 {
					ag := getAgent(t.AssigneeUserID)
					ag.resolved++
					ag.mttrSum += mins
					ag.mttrCnt++
				}
			}
			if t.DueAt != nil {
				slaTracked++
				if !t.ResolvedAt.After(*t.DueAt) {
					slaMet++
				}
			}
		} else if isOverdueNow && inCreated {
			slaTracked++
		}

		if t.ClosedAt != nil && !t.ClosedAt.Before(since) {
			out.TotalClosed++
		}

		if t.RatingScore != nil && (t.RatedAt == nil || !t.RatedAt.Before(since)) {
			out.RatedCount++
			rateSum += float64(*t.RatingScore)
			out.ScoreDist[int(*t.RatingScore)]++
			if t.AssigneeUserID > 0 {
				ag := getAgent(t.AssigneeUserID)
				ag.rateSum += float64(*t.RatingScore)
				ag.rateCnt++
			}
		}
	}

	if frtCnt > 0 {
		v := frtSum / float64(frtCnt)
		out.AvgFRTMinutes = &v
	}
	if mttrCnt > 0 {
		v := mttrSum / float64(mttrCnt)
		out.AvgMTTRMinutes = &v
	}
	if frtTracked > 0 {
		v := float64(frtMet) / float64(frtTracked)
		out.FRTMetRate = &v
	}
	if slaTracked > 0 {
		v := float64(slaMet) / float64(slaTracked)
		out.SLAMetRate = &v
	}
	if out.RatedCount > 0 {
		v := rateSum / float64(out.RatedCount)
		out.AvgRating = &v
	}

	toSorted := func(m map[string]int64, limit int) []KeyCount {
		list := make([]KeyCount, 0, len(m))
		for k, v := range m {
			list = append(list, KeyCount{Key: k, Count: v})
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].Count != list[j].Count {
				return list[i].Count > list[j].Count
			}
			return list[i].Key < list[j].Key
		})
		if limit > 0 && len(list) > limit {
			list = list[:limit]
		}
		return list
	}

	out.ByPriority = toSorted(prioMap, 10)
	out.BySource = toSorted(srcMap, 10)
	out.ByCategory = toSorted(catMap, 10)
	out.TopTags = toSorted(tagMap, 12)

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

	out.Agents = make([]TicketAgentMetric, 0, len(agentMap))
	for uid, a := range agentMap {
		m := TicketAgentMetric{
			UserID:     uid,
			Assigned:   a.assigned,
			Resolved:   a.resolved,
			Overdue:    a.overdue,
			RatedCount: a.rateCnt,
		}
		if a.frtCnt > 0 {
			v := a.frtSum / float64(a.frtCnt)
			m.AvgFRTMinutes = &v
		}
		if a.mttrCnt > 0 {
			v := a.mttrSum / float64(a.mttrCnt)
			m.AvgMTTRMinutes = &v
		}
		if a.rateCnt > 0 {
			v := a.rateSum / float64(a.rateCnt)
			m.AvgRating = &v
		}
		out.Agents = append(out.Agents, m)
	}
	sort.Slice(out.Agents, func(i, j int) bool {
		if out.Agents[i].Resolved != out.Agents[j].Resolved {
			return out.Agents[i].Resolved > out.Agents[j].Resolved
		}
		return out.Agents[i].Assigned > out.Agents[j].Assigned
	})

	return out, nil
}
