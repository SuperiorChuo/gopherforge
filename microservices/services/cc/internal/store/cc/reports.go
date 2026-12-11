package store

import (
	"context"
	"sort"
	"time"
)

// 呼叫报表：数据源就是 cc_calls。为避免 Postgres(生产) 与 sqlite(测试) 的时间
// 函数/EPOCH 差异，这里只做"按时间范围拉行 + Go 内聚合"——默认一天的话单量级
// 完全够用，且报表逻辑可在 sqlite 下直接单测。

// ReportOverview 是 /reports/overview 的整包返回。
type ReportOverview struct {
	From                 string                 `json:"from"`
	To                   string                 `json:"to"`
	TotalInbound         int                    `json:"total_inbound"`
	TotalOutbound        int                    `json:"total_outbound"`
	Total                int                    `json:"total"`
	Answered             int                    `json:"answered"`
	AnswerRate           float64                `json:"answer_rate"`  // 接通率 0-100（保留 1 位）
	Abandoned            int                    `json:"abandoned"`    // 呼入未接通数
	AvgTalkSec           int                    `json:"avg_talk_sec"` // 接通通话的平均通话时长
	AvgWaitSec           int                    `json:"avg_wait_sec"` // 接通通话的平均等待（answered-started）
	HourBuckets          []HourBucket           `json:"hour_buckets"` // 24 桶
	AgentLeaderboard     []AgentReportRow       `json:"agent_leaderboard"`
	QueueLeaderboard     []QueueReportRow       `json:"queue_leaderboard"`
	DispositionBreakdown []DispositionReportRow `json:"disposition_breakdown"`
	AgentPresence        []AgentPresenceRow     `json:"agent_presence"`
	QcSummary            QcSummaryReport        `json:"qc_summary"`
}

// DispositionReportRow 话后小结分类统计。
type DispositionReportRow struct {
	Disposition string  `json:"disposition"`
	Count       int     `json:"count"`
	Ratio       float64 `json:"ratio"`
}

// AgentPresenceRow 坐席在线/示忙时长、通话占比与质检均分。
type AgentPresenceRow struct {
	AgentExt      string  `json:"agent_ext"`
	AvailableSec  int     `json:"available_sec"`
	BreakSec      int     `json:"break_sec"`
	TalkSec       int     `json:"talk_sec"`
	OccupancyRate float64 `json:"occupancy_rate"` // talk / (available + talk) * 100
	AvgQcScore    float64 `json:"avg_qc_score"`
	QcCount       int     `json:"qc_count"`
}

// QcSummaryReport 时间窗内质检总览。
type QcSummaryReport struct {
	TotalReviewed  int     `json:"total_reviewed"`
	AvgScore       float64 `json:"avg_score"`
	PassRate       float64 `json:"pass_rate"`
	FailCount      int     `json:"fail_count"`
	PendingAppeals int     `json:"pending_appeals"`
}

// HourBucket 时段分布：每小时呼入量 + 接通量（0-23）。
type HourBucket struct {
	Hour     int `json:"hour"`
	Inbound  int `json:"inbound"`
	Answered int `json:"answered"`
}

// AgentReportRow 坐席榜：按 agent_ext 分组的接听数/总时长/均长。
type AgentReportRow struct {
	AgentExt   string `json:"agent_ext"`
	Answered   int    `json:"answered"`
	TotalTalk  int    `json:"total_talk_sec"`
	AvgTalkSec int    `json:"avg_talk_sec"`
}

// QueueReportRow 队列榜：按 queue 分组的进队数/接通/放弃。
type QueueReportRow struct {
	Queue     string `json:"queue"`
	Entered   int    `json:"entered"`
	Answered  int    `json:"answered"`
	Abandoned int    `json:"abandoned"`
}

// ReportOverview 流式扫描 [from,to) 内的话单并聚合出整包报表（O(1) 内存，适配 256m 容器）。
func (s *Store) ReportOverview(ctx context.Context, tenantID uint64, from, to time.Time) (*ReportOverview, error) {
	rows, err := s.db.WithContext(ctx).
		Model(&Call{}).
		Select("direction, answered_at, started_at, created_at, duration_sec, agent_ext, queue, disposition").
		Where("tenant_id = ?", EnsureTenant(tenantID)).
		Where("(started_at >= ? AND started_at < ?) OR (started_at IS NULL AND created_at >= ? AND created_at < ?)",
			from, to, from, to).
		Rows()
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := &ReportOverview{
		From:        from.Format(time.RFC3339),
		To:          to.Format(time.RFC3339),
		HourBuckets: make([]HourBucket, 24),
	}
	for h := 0; h < 24; h++ {
		out.HourBuckets[h].Hour = h
	}

	var talkSum, talkCount int
	var waitSum, waitCount int
	agents := map[string]*AgentReportRow{}
	queues := map[string]*QueueReportRow{}
	dispositions := map[string]int{}
	dispositionTotal := 0

	type reportRow struct {
		Direction   string
		AnsweredAt  *time.Time
		StartedAt   *time.Time
		CreatedAt   time.Time
		DurationSec int
		AgentExt    string
		Queue       string
		Disposition string
	}
	for rows.Next() {
		var r reportRow
		if err := s.db.ScanRows(rows, &r); err != nil {
			return nil, err
		}
		inbound := r.Direction != "outbound" // 缺省/inbound 都算呼入
		answered := r.AnsweredAt != nil
		if inbound {
			out.TotalInbound++
		} else {
			out.TotalOutbound++
		}
		if answered {
			out.Answered++
		} else if inbound {
			out.Abandoned++ // 呼入未接通=放弃
		}

		// 时段落桶（Asia/Shanghai 小时）：Inbound 与 Answered 均仅统计呼入维度，避免外呼混入导致接通率 >100%。
		bucketTime := r.CreatedAt
		if r.StartedAt != nil {
			bucketTime = *r.StartedAt
		}
		h := bucketTime.In(AsiaShanghai()).Hour()
		if h >= 0 && h < 24 {
			if inbound {
				out.HourBuckets[h].Inbound++
				if answered {
					out.HourBuckets[h].Answered++
				}
			}
		}

		// 通话时长（仅接通计入均值）
		if answered && r.DurationSec > 0 {
			talkSum += r.DurationSec
			talkCount++
		}
		// 等待时长（接通且有 started/answered 时）
		if answered && r.StartedAt != nil && r.AnsweredAt != nil {
			w := int(r.AnsweredAt.Sub(*r.StartedAt).Seconds())
			if w >= 0 {
				waitSum += w
				waitCount++
			}
		}

		// 坐席榜（按分机，接听计数）
		if answered && r.AgentExt != "" {
			a := agents[r.AgentExt]
			if a == nil {
				a = &AgentReportRow{AgentExt: r.AgentExt}
				agents[r.AgentExt] = a
			}
			a.Answered++
			a.TotalTalk += r.DurationSec
		}

		// 队列榜（按队列）
		if r.Queue != "" {
			q := queues[r.Queue]
			if q == nil {
				q = &QueueReportRow{Queue: r.Queue}
				queues[r.Queue] = q
			}
			q.Entered++
			if answered {
				q.Answered++
			} else {
				q.Abandoned++
			}
		}

		// 话后小结分布
		if r.Disposition != "" {
			dispositions[r.Disposition]++
			dispositionTotal++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out.Total = out.TotalInbound + out.TotalOutbound
	if out.Total > 0 {
		out.AnswerRate = round1(float64(out.Answered) * 100 / float64(out.Total))
	}
	if talkCount > 0 {
		out.AvgTalkSec = talkSum / talkCount
	}
	if waitCount > 0 {
		out.AvgWaitSec = waitSum / waitCount
	}

	// 坐席榜：均长 + 排序（接听数降序，前 20）
	for _, a := range agents {
		if a.Answered > 0 {
			a.AvgTalkSec = a.TotalTalk / a.Answered
		}
		out.AgentLeaderboard = append(out.AgentLeaderboard, *a)
	}
	sort.Slice(out.AgentLeaderboard, func(i, j int) bool {
		if out.AgentLeaderboard[i].Answered != out.AgentLeaderboard[j].Answered {
			return out.AgentLeaderboard[i].Answered > out.AgentLeaderboard[j].Answered
		}
		return out.AgentLeaderboard[i].AgentExt < out.AgentLeaderboard[j].AgentExt
	})
	if len(out.AgentLeaderboard) > 20 {
		out.AgentLeaderboard = out.AgentLeaderboard[:20]
	}

	// 队列榜：进队数降序
	for _, q := range queues {
		out.QueueLeaderboard = append(out.QueueLeaderboard, *q)
	}
	sort.Slice(out.QueueLeaderboard, func(i, j int) bool {
		if out.QueueLeaderboard[i].Entered != out.QueueLeaderboard[j].Entered {
			return out.QueueLeaderboard[i].Entered > out.QueueLeaderboard[j].Entered
		}
		return out.QueueLeaderboard[i].Queue < out.QueueLeaderboard[j].Queue
	})

	// 话后小结分类分布
	out.DispositionBreakdown = make([]DispositionReportRow, 0, len(dispositions))
	for disp, cnt := range dispositions {
		ratio := 0.0
		if dispositionTotal > 0 {
			ratio = round1(float64(cnt) * 100 / float64(dispositionTotal))
		}
		out.DispositionBreakdown = append(out.DispositionBreakdown, DispositionReportRow{
			Disposition: disp,
			Count:       cnt,
			Ratio:       ratio,
		})
	}
	sort.Slice(out.DispositionBreakdown, func(i, j int) bool {
		if out.DispositionBreakdown[i].Count != out.DispositionBreakdown[j].Count {
			return out.DispositionBreakdown[i].Count > out.DispositionBreakdown[j].Count
		}
		return out.DispositionBreakdown[i].Disposition < out.DispositionBreakdown[j].Disposition
	})

	// 质检汇总 + 按坐席分机归集质检均分
	tid := EnsureTenant(tenantID)
	type qcAggRow struct {
		Score        int
		ReviewStatus string
		AgentExt     string
	}
	var qcRows []qcAggRow
	_ = s.db.WithContext(ctx).
		Table("cc_qc_results").
		Select("cc_qc_results.score AS score, cc_qc_results.review_status AS review_status, cc_calls.agent_ext AS agent_ext").
		Joins("LEFT JOIN cc_calls ON cc_calls.call_id = cc_qc_results.call_id").
		Where("cc_qc_results.tenant_id = ? AND cc_qc_results.created_at >= ? AND cc_qc_results.created_at < ?", tid, from, to).
		Limit(5000).
		Scan(&qcRows).Error
	qcByExt := map[string]struct {
		sum int
		cnt int
	}{}
	qcScoreSum, qcPass := 0, 0
	for _, qr := range qcRows {
		out.QcSummary.TotalReviewed++
		qcScoreSum += qr.Score
		if qr.Score >= 80 {
			qcPass++
		} else if qr.Score < 60 {
			out.QcSummary.FailCount++
		}
		if qr.ReviewStatus == "appealed" {
			out.QcSummary.PendingAppeals++
		}
		if qr.AgentExt != "" {
			acc := qcByExt[qr.AgentExt]
			acc.sum += qr.Score
			acc.cnt++
			qcByExt[qr.AgentExt] = acc
		}
	}
	if out.QcSummary.TotalReviewed > 0 {
		out.QcSummary.AvgScore = round1(float64(qcScoreSum) / float64(out.QcSummary.TotalReviewed))
		out.QcSummary.PassRate = round1(float64(qcPass) * 100 / float64(out.QcSummary.TotalReviewed))
	}

	// 坐席状态时长流水 + 通话占用率 + 质检均分
	presenceMap := map[string]*AgentPresenceRow{}
	ensurePresence := func(ext string) *AgentPresenceRow {
		row := presenceMap[ext]
		if row == nil {
			row = &AgentPresenceRow{AgentExt: ext}
			presenceMap[ext] = row
		}
		return row
	}
	for ext, ag := range agents {
		ensurePresence(ext).TalkSec = ag.TotalTalk
	}
	for ext, qa := range qcByExt {
		p := ensurePresence(ext)
		p.QcCount = qa.cnt
		if qa.cnt > 0 {
			p.AvgQcScore = round1(float64(qa.sum) / float64(qa.cnt))
		}
	}
	var statusLogs []CCAgentStatusLog
	_ = s.db.WithContext(ctx).
		Where("tenant_id = ? AND started_at < ? AND (ended_at IS NULL OR ended_at > ?)", tid, to, from).
		Order("id DESC").Limit(5000).
		Find(&statusLogs).Error
	nowCap := time.Now()
	if nowCap.After(to) {
		nowCap = to
	}
	for i := range statusLogs {
		lg := &statusLogs[i]
		if lg.AgentExt == "" {
			continue
		}
		segStart := lg.StartedAt
		if segStart.Before(from) {
			segStart = from
		}
		segEnd := nowCap
		if lg.EndedAt != nil && lg.EndedAt.Before(segEnd) {
			segEnd = *lg.EndedAt
		}
		dur := int(segEnd.Sub(segStart).Seconds())
		if dur <= 0 {
			continue
		}
		p := ensurePresence(lg.AgentExt)
		switch lg.Status {
		case "available":
			p.AvailableSec += dur
		case "on-break":
			p.BreakSec += dur
		}
	}
	out.AgentPresence = make([]AgentPresenceRow, 0, len(presenceMap))
	for _, p := range presenceMap {
		denom := p.AvailableSec + p.TalkSec
		if denom > 0 {
			p.OccupancyRate = round1(float64(p.TalkSec) * 100 / float64(denom))
		}
		out.AgentPresence = append(out.AgentPresence, *p)
	}
	sort.Slice(out.AgentPresence, func(i, j int) bool {
		if out.AgentPresence[i].TalkSec != out.AgentPresence[j].TalkSec {
			return out.AgentPresence[i].TalkSec > out.AgentPresence[j].TalkSec
		}
		return out.AgentPresence[i].AvailableSec > out.AgentPresence[j].AvailableSec
	})
	if len(out.AgentPresence) > 20 {
		out.AgentPresence = out.AgentPresence[:20]
	}

	return out, nil
}

func round1(v float64) float64 {
	return float64(int(v*10+0.5)) / 10
}
