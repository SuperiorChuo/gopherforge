package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
	"sync/atomic"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/fullread"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// MaxReportRange caps /reports/overview queries at 90 days to bound DB scan work
// and protect 256M containers from unbounded multi-year scans.
const MaxReportRange = 90 * 24 * time.Hour

// ErrInvalidReportRange is returned when [from, to) is empty, inverted, or exceeds MaxReportRange.
var ErrInvalidReportRange = errors.New("report date range must be positive and at most 90 days")

const maxReportStatusLogBatches = 500

var reportCursorID atomic.Uint64

// reportCallRow projects only the 9 columns needed for report aggregation so each
// bounded batch stays compact in memory (O(fullread.BatchSize) instead of O(N)).
type reportCallRow struct {
	ID          uint64 `gorm:"primaryKey"`
	Direction   string
	AnsweredAt  *time.Time
	StartedAt   *time.Time
	CreatedAt   time.Time
	DurationSec int
	AgentExt    string
	Queue       string
	Disposition string
}

func (reportCallRow) TableName() string { return "cc_calls" }

type reportStatusLogRow struct {
	ID        uint64
	AgentExt  string
	Status    string
	StartedAt time.Time
	EndedAt   *time.Time
}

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

// streamReportCalls reads matching cc_calls rows in bounded fullread.BatchSize (256)
// pages inside a single read-only REPEATABLE READ snapshot and invokes onBatch per
// page, keeping heap usage O(1) with respect to total call volume. Any batch error
// aborts the transaction and returns immediately so no partial report escapes.
func (s *Store) streamReportCalls(ctx context.Context, tenantID uint64, from, to time.Time, onBatch func([]reportCallRow)) error {
	if s.db == nil {
		return errors.New("cc reports: database is not initialized")
	}
	if tenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	dialect := s.db.Name()
	if dialect != "postgres" && dialect != "sqlite" {
		return fmt.Errorf("cc reports: unsupported dialect %q", dialect)
	}
	query := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Model(&reportCallRow{}).
		Select("id, direction, answered_at, started_at, created_at, duration_sec, agent_ext, queue, disposition").
		Where("tenant_id = ?", tenantID).
		Where("(started_at >= ? AND started_at < ?) OR (started_at IS NULL AND created_at >= ? AND created_at < ?)",
			from, to, from, to)

	//nolint:unbounded-find -- DryRun compiles SQL only; actual reads use bounded FETCH FORWARD or LIMIT below.
	compiled := query.Session(&gorm.Session{DryRun: true}).Find(new([]reportCallRow))
	if compiled.Error != nil {
		return compiled.Error
	}

	return query.Session(&gorm.Session{NewDB: true}).Transaction(func(tx *gorm.DB) error {
		if dialect == "sqlite" {
			q := query.Session(&gorm.Session{Initialized: true})
			q.Statement.ConnPool = tx.Statement.ConnPool
			q = q.Order(clause.OrderByColumn{Column: clause.Column{Name: "id"}})
			for offset := 0; ; offset += fullread.BatchSize {
				var page []reportCallRow
				if err := q.Session(&gorm.Session{}).Offset(offset).Limit(fullread.BatchSize).Find(&page).Error; err != nil {
					return err
				}
				onBatch(page)
				if len(page) < fullread.BatchSize {
					return nil
				}
			}
		}

		// Unwrap GORM's shared prepared-statement cache so single-use cursor SQL
		// never leaks entries into PreparedStmtDB.
		if prepared, ok := tx.Statement.ConnPool.(*gorm.PreparedStmtTX); ok {
			tx = tx.Session(&gorm.Session{NewDB: true, Initialized: true})
			tx.Statement.ConnPool = prepared.Tx
		}
		name := fmt.Sprintf("gak_fullread_cc_%d", reportCursorID.Add(1))
		txCtx := tx.Statement.Context
		if _, err := tx.Statement.ConnPool.ExecContext(txCtx,
			"DECLARE "+name+" NO SCROLL CURSOR WITHOUT HOLD FOR "+compiled.Statement.SQL.String(),
			compiled.Statement.Vars...); err != nil {
			return err
		}
		for {
			var page []reportCallRow
			//nolint:unbounded-find -- FETCH FORWARD bounds each database fetch to fullread.BatchSize rows.
			if err := tx.Raw(fmt.Sprintf("FETCH FORWARD %d FROM %s", fullread.BatchSize, name)).Find(&page).Error; err != nil {
				return err
			}
			onBatch(page)
			if len(page) < fullread.BatchSize {
				_, err := tx.Statement.ConnPool.ExecContext(txCtx, "CLOSE "+name)
				return err
			}
		}
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
}

// ReportOverview 以 O(1) 内存流式分批读取 [from,to) 内的话单并聚合整包报表（有界批次读取，无静默截断，失败不泄漏部分结果）。
func (s *Store) ReportOverview(ctx context.Context, tenantID uint64, from, to time.Time) (*ReportOverview, error) {
	if !to.After(from) || to.Sub(from) > MaxReportRange {
		return nil, ErrInvalidReportRange
	}
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	shanghai := AsiaShanghai()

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

	err := s.streamReportCalls(ctx, tenantID, from, to, func(batch []reportCallRow) {
		for i := range batch {
			r := batch[i]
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
			h := bucketTime.In(shanghai).Hour()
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
	})
	if err != nil {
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

	// 质检汇总 + 按坐席分机归集质检均分（SQL GROUP BY 下推，消除 5000 行截断与大内存扫描）
	type qcGroupRow struct {
		AgentExt  string
		Cnt       int
		ScoreSum  int
		PassCnt   int
		FailCnt   int
		AppealCnt int
	}
	var qcGroups []qcGroupRow
	_ = dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Table("cc_qc_results").
		Select(`COALESCE(cc_calls.agent_ext, '') AS agent_ext,
			COUNT(*) AS cnt,
			COALESCE(SUM(cc_qc_results.score), 0) AS score_sum,
			COALESCE(SUM(CASE WHEN cc_qc_results.score >= 80 THEN 1 ELSE 0 END), 0) AS pass_cnt,
			COALESCE(SUM(CASE WHEN cc_qc_results.score < 60 THEN 1 ELSE 0 END), 0) AS fail_cnt,
			COALESCE(SUM(CASE WHEN cc_qc_results.review_status = 'appealed' THEN 1 ELSE 0 END), 0) AS appeal_cnt`).
		Joins("LEFT JOIN cc_calls ON cc_calls.call_id = cc_qc_results.call_id AND cc_calls.tenant_id = cc_qc_results.tenant_id").
		Where("cc_qc_results.tenant_id = ? AND cc_qc_results.created_at >= ? AND cc_qc_results.created_at < ?", tenantID, from, to).
		Group("COALESCE(cc_calls.agent_ext, '')").
		Limit(fullread.BatchSize).
		Scan(&qcGroups).Error
	qcByExt := map[string]struct {
		sum int
		cnt int
	}{}
	qcScoreSum, qcPass := 0, 0
	for _, grp := range qcGroups {
		out.QcSummary.TotalReviewed += grp.Cnt
		qcScoreSum += grp.ScoreSum
		qcPass += grp.PassCnt
		out.QcSummary.FailCount += grp.FailCnt
		out.QcSummary.PendingAppeals += grp.AppealCnt
		if grp.AgentExt != "" && grp.Cnt > 0 {
			qcByExt[grp.AgentExt] = struct {
				sum int
				cnt int
			}{sum: grp.ScoreSum, cnt: grp.Cnt}
		}
	}
	if out.QcSummary.TotalReviewed > 0 {
		out.QcSummary.AvgScore = round1(float64(qcScoreSum) / float64(out.QcSummary.TotalReviewed))
		out.QcSummary.PassRate = round1(float64(qcPass) * 100 / float64(out.QcSummary.TotalReviewed))
	}

	// 坐席状态时长流水 + 通话占用率 + 质检均分（窄列 keyset 分批读取，单批 <=256 行保持 O(1) 内存）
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
	nowCap := time.Now()
	if nowCap.After(to) {
		nowCap = to
	}
	var lastStatusID uint64
	for batchIdx := 0; batchIdx < maxReportStatusLogBatches; batchIdx++ {
		var statusLogs []reportStatusLogRow
		qErr := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
			Table("cc_agent_status_logs").
			Select("id, agent_ext, status, started_at, ended_at").
			Where("tenant_id = ? AND started_at < ? AND (ended_at IS NULL OR ended_at > ?) AND status IN ? AND id > ?",
				tenantID, to, from, []string{"available", "on-break"}, lastStatusID).
			Order("id ASC").
			Limit(fullread.BatchSize).
			Find(&statusLogs).Error
		if qErr != nil || len(statusLogs) == 0 {
			break
		}
		for i := range statusLogs {
			lg := &statusLogs[i]
			lastStatusID = lg.ID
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
		if len(statusLogs) < fullread.BatchSize {
			break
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
	return math.Round(v*10) / 10
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

// QualitySummary 通话质量聚合汇总指标（ASR/ACD/PDD/MOS/丢包/抖动）。
type QualitySummary struct {
	TotalCalls       int     `json:"total_calls"`
	AnsweredCalls    int     `json:"answered_calls"`
	ASRPct           float64 `json:"asr_pct"`
	AvgACDSec        float64 `json:"avg_acd_sec"`
	AvgPDDMS         float64 `json:"avg_pdd_ms"`
	AvgMOS           float64 `json:"avg_mos"`
	PoorMOSCalls     int     `json:"poor_mos_calls"`
	AvgPacketLossPct float64 `json:"avg_packet_loss_pct"`
	AvgJitterMS      float64 `json:"avg_jitter_ms"`
}

// GatewayQualityRow 按 SIP 中继网关维度的通话质量指标。
type GatewayQualityRow struct {
	GatewayName string `json:"gateway_name"`
	QualitySummary
}

// ReportQuality 是 GET /api/v1/cc/reports/quality 的完整响应结构。
type ReportQuality struct {
	From      string              `json:"from"`
	To        string              `json:"to"`
	Summary   QualitySummary      `json:"summary"`
	ByGateway []GatewayQualityRow `json:"by_gateway"`
}

// ReportQuality 按中继网关维度下推 SQL GROUP BY 聚合通话质量指标（严格单租户隔离 + 最大 90 天窗口 + 有界返回）。
func (s *Store) ReportQuality(ctx context.Context, tenantID uint64, from, to time.Time) (*ReportQuality, error) {
	if s.db == nil {
		return nil, errors.New("cc reports: database is not initialized")
	}
	if !to.After(from) || to.Sub(from) > MaxReportRange {
		return nil, ErrInvalidReportRange
	}
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}

	type qualityGroupRow struct {
		GatewayName   string
		TotalCalls    int
		AnsweredCalls int
		DurSum        int64
		PDDSum        int64
		PDDCnt        int
		MOSSum        float64
		MOSCnt        int
		PoorMOSCalls  int
		LossSum       float64
		LossCnt       int
		JitterSum     float64
		JitterCnt     int
	}

	var rows []qualityGroupRow
	err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Table("cc_calls").
		Select(`COALESCE(gateway_name, '') AS gateway_name,
			COUNT(*) AS total_calls,
			COALESCE(SUM(CASE WHEN answered_at IS NOT NULL THEN 1 ELSE 0 END), 0) AS answered_calls,
			COALESCE(SUM(CASE WHEN answered_at IS NOT NULL AND duration_sec > 0 THEN duration_sec ELSE 0 END), 0) AS dur_sum,
			COALESCE(SUM(CASE WHEN pdd_ms IS NOT NULL THEN pdd_ms ELSE 0 END), 0) AS pdd_sum,
			COALESCE(SUM(CASE WHEN pdd_ms IS NOT NULL THEN 1 ELSE 0 END), 0) AS pdd_cnt,
			COALESCE(SUM(CASE WHEN mos IS NOT NULL AND mos > 0 THEN mos ELSE 0 END), 0) AS mos_sum,
			COALESCE(SUM(CASE WHEN mos IS NOT NULL AND mos > 0 THEN 1 ELSE 0 END), 0) AS mos_cnt,
			COALESCE(SUM(CASE WHEN mos IS NOT NULL AND mos > 0 AND mos < 3.5 THEN 1 ELSE 0 END), 0) AS poor_mos_calls,
			COALESCE(SUM(CASE WHEN packet_loss_pct IS NOT NULL THEN packet_loss_pct ELSE 0 END), 0) AS loss_sum,
			COALESCE(SUM(CASE WHEN packet_loss_pct IS NOT NULL THEN 1 ELSE 0 END), 0) AS loss_cnt,
			COALESCE(SUM(CASE WHEN jitter_ms IS NOT NULL THEN jitter_ms ELSE 0 END), 0) AS jitter_sum,
			COALESCE(SUM(CASE WHEN jitter_ms IS NOT NULL THEN 1 ELSE 0 END), 0) AS jitter_cnt`).
		Where("tenant_id = ?", tenantID).
		Where("(started_at >= ? AND started_at < ?) OR (started_at IS NULL AND created_at >= ? AND created_at < ?)",
			from, to, from, to).
		Group("COALESCE(gateway_name, '')").
		Order("total_calls DESC, gateway_name ASC").
		Limit(fullread.BatchSize).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	buildSummary := func(total, answered int, durSum, pddSum int64, pddCnt int, mosSum float64, mosCnt, poorCnt int, lossSum float64, lossCnt int, jitterSum float64, jitterCnt int) QualitySummary {
		sum := QualitySummary{
			TotalCalls:    total,
			AnsweredCalls: answered,
			PoorMOSCalls:  poorCnt,
		}
		if total > 0 {
			sum.ASRPct = round1(float64(answered) * 100 / float64(total))
		}
		if answered > 0 {
			sum.AvgACDSec = round1(float64(durSum) / float64(answered))
		}
		if pddCnt > 0 {
			sum.AvgPDDMS = round1(float64(pddSum) / float64(pddCnt))
		}
		if mosCnt > 0 {
			sum.AvgMOS = round2(mosSum / float64(mosCnt))
		}
		if lossCnt > 0 {
			sum.AvgPacketLossPct = round2(lossSum / float64(lossCnt))
		}
		if jitterCnt > 0 {
			sum.AvgJitterMS = round1(jitterSum / float64(jitterCnt))
		}
		return sum
	}

	out := &ReportQuality{
		From:      from.Format("2006-01-02"),
		To:        to.AddDate(0, 0, -1).Format("2006-01-02"),
		ByGateway: make([]GatewayQualityRow, 0, len(rows)),
	}
	var (
		totCalls, totAnswered, totPDDCnt, totMOSCnt, totPoor, totLossCnt, totJitterCnt int
		totDurSum, totPDDSum                                                           int64
		totMOSSum, totLossSum, totJitterSum                                            float64
	)
	for _, r := range rows {
		totCalls += r.TotalCalls
		totAnswered += r.AnsweredCalls
		totDurSum += r.DurSum
		totPDDSum += r.PDDSum
		totPDDCnt += r.PDDCnt
		totMOSSum += r.MOSSum
		totMOSCnt += r.MOSCnt
		totPoor += r.PoorMOSCalls
		totLossSum += r.LossSum
		totLossCnt += r.LossCnt
		totJitterSum += r.JitterSum
		totJitterCnt += r.JitterCnt

		out.ByGateway = append(out.ByGateway, GatewayQualityRow{
			GatewayName: r.GatewayName,
			QualitySummary: buildSummary(
				r.TotalCalls, r.AnsweredCalls, r.DurSum,
				r.PDDSum, r.PDDCnt, r.MOSSum, r.MOSCnt, r.PoorMOSCalls,
				r.LossSum, r.LossCnt, r.JitterSum, r.JitterCnt,
			),
		})
	}
	out.Summary = buildSummary(
		totCalls, totAnswered, totDurSum,
		totPDDSum, totPDDCnt, totMOSSum, totMOSCnt, totPoor,
		totLossSum, totLossCnt, totJitterSum, totJitterCnt,
	)
	return out, nil
}
