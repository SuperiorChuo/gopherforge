package store

import (
	"github.com/go-admin-kit/services/im/internal/model"
	"time"
)

// LowRatedFilter 列出 CSAT 较差的已关闭会话供质检（QC）。
type LowRatedFilter struct {
	// MaxScore 含该值；默认 3（1–3 星）。
	MaxScore int
	// Days 回溯天数；0 = 30。
	Days int
	// AgentUserID 可选过滤条件。
	AgentUserID uint64
	Page        int
	PageSize    int
}

// ListLowRatedConversations 返回已关闭且已评分、分数 ≤ max 的会话。
func (s *Store) ListLowRatedConversations(tenantID uint64, f LowRatedFilter) ([]model.Conversation, int64, error) {
	s = s.withTenant(s.db, tenantID)
	if s.db.Error != nil {
		return nil, 0, s.db.Error
	}
	maxScore := f.MaxScore
	if maxScore <= 0 || maxScore > 5 {
		maxScore = 3
	}
	days := f.Days
	if days <= 0 || days > 365 {
		days = 30
	}
	page, ps := f.Page, f.PageSize
	if page <= 0 {
		page = 1
	}
	if ps <= 0 || ps > 50 {
		ps = 20
	}
	since := time.Now().AddDate(0, 0, -days)
	q := s.db.Model(&model.Conversation{}).
		Where("tenant_id = ? AND status = ? AND rating_score IS NOT NULL AND rating_score <= ? AND closed_at >= ?",
			tenantID, "closed", maxScore, since)
	if f.AgentUserID > 0 {
		q = q.Where("agent_user_id = ?", f.AgentUserID)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []model.Conversation
	err := q.Order("rating_score ASC, closed_at DESC").
		Offset((page - 1) * ps).Limit(ps).Find(&list).Error
	return list, total, err
}

type AgentStat struct {
	AgentUserID   uint64   `json:"agent_user_id"`
	DisplayName   string   `json:"display_name"`
	Closed        int64    `json:"closed"`
	Rated         int64    `json:"rated"`
	AvgRating     *float64 `json:"avg_rating,omitempty"`
	AvgFRTSeconds *float64 `json:"avg_frt_seconds,omitempty"`
	QAAvgScore    *float64 `json:"qa_avg_score,omitempty"`
}

type DailyStatPoint struct {
	Day          string   `json:"day"`
	Total        int64    `json:"total"`
	Closed       int64    `json:"closed"`
	BotResolved  int64    `json:"bot_resolved"`
	HumanHandled int64    `json:"human_handled"`
	AvgRating    *float64 `json:"avg_rating,omitempty"`
}

type StatsOverview struct {
	TotalOpen           int64            `json:"total_open"`
	TotalQueued         int64            `json:"total_queued"`
	ClosedInRange       int64            `json:"closed_in_range"`
	RatedInRange        int64            `json:"rated_in_range"`
	AvgRating           *float64         `json:"avg_rating,omitempty"`
	ScoreDist           map[int]int      `json:"score_dist"`
	AvgFRTSeconds       *float64         `json:"avg_frt_seconds,omitempty"`
	AvgAHTSeconds       *float64         `json:"avg_aht_seconds,omitempty"`
	AvgQueueWaitSeconds *float64         `json:"avg_queue_wait_seconds,omitempty"`
	BotTotal            int64            `json:"bot_total"`
	BotResolved         int64            `json:"bot_resolved"`
	BotDeflectionRate   float64          `json:"bot_deflection_rate"`
	BotFeedbackUp       int64            `json:"bot_feedback_up"`
	BotFeedbackDown     int64            `json:"bot_feedback_down"`
	BotHelpfulRate      float64          `json:"bot_helpful_rate"`
	QAEvaluatedCount    int64            `json:"qa_evaluated_count"`
	QAAvgScore          *float64         `json:"qa_avg_score,omitempty"`
	QAHighRiskCount     int64            `json:"qa_high_risk_count"`
	OfflineCount        int64            `json:"offline_count"`
	DailyTrend          []DailyStatPoint `json:"daily_trend"`
	Agents              []AgentStat      `json:"agents"`
}

// Stats 汇总租户在 [since, now] 区间内的工作量、SLA（FRT/AHT/排队）、机器人独立解决率、
// 访客点赞率、AI 质检与按日趋势。统计口径兼容 SQLite 与 PostgreSQL。
func (s *Store) Stats(tenantID uint64, since time.Time) (*StatsOverview, error) {
	s = s.withTenant(s.db, tenantID)
	if s.db.Error != nil {
		return nil, s.db.Error
	}
	out := &StatsOverview{ScoreDist: map[int]int{}}

	// 单次条件聚合统计活跃会话与排队数（命中 idx_im_conversations_wb_list）
	type openAggRow struct {
		TotalOpen   int64
		TotalQueued int64
	}
	var openAgg openAggRow
	if err := s.db.Model(&model.Conversation{}).
		Select("COUNT(*) AS total_open, COALESCE(SUM(CASE WHEN status = 'queued' THEN 1 ELSE 0 END), 0) AS total_queued").
		Where("tenant_id = ? AND status IN ?", tenantID, []string{"queued", "assigned", "bot_serving"}).
		Scan(&openAgg).Error; err != nil {
		return nil, err
	}
	out.TotalOpen = openAgg.TotalOpen
	out.TotalQueued = openAgg.TotalQueued

	// 离线留言数（命中 idx_im_conversations_tenant_created_at）
	_ = s.db.Model(&model.Conversation{}).
		Where("tenant_id = ? AND has_offline_message = ? AND created_at >= ?", tenantID, true, since).
		Count(&out.OfflineCount).Error

	// 单次 SQL 聚合区间内关闭会话的关闭数、获评数、平均评分及机器人独立解决数
	// （命中 idx_im_conversations_tenant_closed_at，避免多次扫描及 5000 行截断）
	type closedAggRow struct {
		ClosedInRange int64
		RatedInRange  int64
		AvgRating     *float64
		BotResolved   int64
	}
	var closedAgg closedAggRow
	if err := s.db.Model(&model.Conversation{}).
		Select(
			"COUNT(*) AS closed_in_range, "+
				"COUNT(rating_score) AS rated_in_range, "+
				"AVG(rating_score) AS avg_rating, "+
				"COALESCE(SUM(CASE WHEN human_transferred = ? AND agent_user_id IS NULL THEN 1 ELSE 0 END), 0) AS bot_resolved",
			false,
		).
		Where("tenant_id = ? AND status = ? AND closed_at >= ?", tenantID, "closed", since).
		Scan(&closedAgg).Error; err != nil {
		return nil, err
	}
	out.ClosedInRange = closedAgg.ClosedInRange
	out.RatedInRange = closedAgg.RatedInRange
	if closedAgg.RatedInRange > 0 && closedAgg.AvgRating != nil {
		v := *closedAgg.AvgRating
		out.AvgRating = &v
	}
	out.BotTotal = closedAgg.ClosedInRange
	out.BotResolved = closedAgg.BotResolved
	if out.BotTotal > 0 {
		out.BotDeflectionRate = float64(out.BotResolved) / float64(out.BotTotal)
	}

	if out.RatedInRange > 0 {
		type distRow struct {
			Score int
			N     int
		}
		var dist []distRow
		if err := s.db.Model(&model.Conversation{}).
			Where("tenant_id = ? AND status = ? AND closed_at >= ? AND rating_score IS NOT NULL", tenantID, "closed", since).
			Select("rating_score AS score, COUNT(*) AS n").Group("rating_score").Scan(&dist).Error; err != nil {
			return nil, err
		}
		for _, d := range dist {
			out.ScoreDist[d.Score] = d.N
		}
	}

	// 机器人回复点赞/点踩统计
	type fbRow struct {
		Feedback string
		N        int64
	}
	var fbRows []fbRow
	_ = s.db.Table("im_messages AS m").
		Select("m.feedback AS feedback, COUNT(*) AS n").
		Joins("JOIN im_conversations c ON c.id = m.conversation_id").
		Where("c.tenant_id = ? AND m.sender_type = ? AND m.feedback IN ? AND m.created_at >= ?", tenantID, "bot", []string{"up", "down"}, since).
		Group("m.feedback").
		Scan(&fbRows).Error
	for _, r := range fbRows {
		switch r.Feedback {
		case "up":
			out.BotFeedbackUp = r.N
		case "down":
			out.BotFeedbackDown = r.N
		}
	}
	if totalFB := out.BotFeedbackUp + out.BotFeedbackDown; totalFB > 0 {
		out.BotHelpfulRate = float64(out.BotFeedbackUp) / float64(totalFB)
	}

	// 仅投影窄标量列（不加载 context/summary/qa_report/rating_comment/last_message_preview 等宽 TEXT 列），
	// 谓词显式带 status='closed' 以便 PG BitmapOr 命中 (tenant_id, created_at) + (tenant_id, closed_at WHERE status='closed') 索引。
	type convSample struct {
		Status            string
		CreatedAt         time.Time
		QueuedAt          *time.Time
		AssignedAt        *time.Time
		FirstAgentReplyAt *time.Time
		ClosedAt          *time.Time
		HumanTransferred  bool
		AgentUserID       *uint64
		RatingScore       *int16
		QAScore           *int16
		QARiskLevel       string
	}
	var samples []convSample
	_ = s.db.Model(&model.Conversation{}).
		Select("status, created_at, queued_at, assigned_at, first_agent_reply_at, closed_at, human_transferred, agent_user_id, rating_score, qa_score, qa_risk_level").
		Where("tenant_id = ? AND (created_at >= ? OR (status = ? AND closed_at >= ?))", tenantID, since, "closed", since).
		Order("id DESC").Limit(5000).Scan(&samples).Error

	var frtSum, ahtSum, queueSum float64
	var frtCnt, ahtCnt, queueCnt int64
	var qaSum float64
	type agentExtra struct {
		frtSum float64
		frtCnt int64
		qaSum  float64
		qaCnt  int64
	}
	agentExtras := map[uint64]*agentExtra{}
	type dayBucket struct {
		total, closed, botResolved, humanHandled int64
		ratingSum                                float64
		ratingCnt                                int64
	}
	dayMap := map[string]*dayBucket{}
	getDay := func(t time.Time) *dayBucket {
		k := t.Format("2006-01-02")
		if b, ok := dayMap[k]; ok {
			return b
		}
		b := &dayBucket{}
		dayMap[k] = b
		return b
	}

	for _, c := range samples {
		if !c.CreatedAt.Before(since) {
			b := getDay(c.CreatedAt)
			b.total++
			if c.HumanTransferred || c.AgentUserID != nil {
				b.humanHandled++
			}
		}
		if c.Status == "closed" && c.ClosedAt != nil && !c.ClosedAt.Before(since) {
			isBotOnly := !c.HumanTransferred && c.AgentUserID == nil
			b := getDay(*c.ClosedAt)
			b.closed++
			if isBotOnly {
				b.botResolved++
			}
			if c.RatingScore != nil {
				b.ratingSum += float64(*c.RatingScore)
				b.ratingCnt++
			}
			startRef := c.CreatedAt
			if c.AssignedAt != nil {
				startRef = *c.AssignedAt
			}
			if d := c.ClosedAt.Sub(startRef).Seconds(); d >= 0 && d <= 86400*7 {
				ahtSum += d
				ahtCnt++
			}
		}
		if c.QueuedAt != nil && c.AssignedAt != nil && !c.AssignedAt.Before(since) {
			if d := c.AssignedAt.Sub(*c.QueuedAt).Seconds(); d >= 0 && d <= 86400 {
				queueSum += d
				queueCnt++
			}
		}
		if c.FirstAgentReplyAt != nil && !c.FirstAgentReplyAt.Before(since) {
			baseTime := c.CreatedAt
			if c.QueuedAt != nil {
				baseTime = *c.QueuedAt
			}
			if d := c.FirstAgentReplyAt.Sub(baseTime).Seconds(); d >= 0 && d <= 86400 {
				frtSum += d
				frtCnt++
				if c.AgentUserID != nil {
					ae := agentExtras[*c.AgentUserID]
					if ae == nil {
						ae = &agentExtra{}
						agentExtras[*c.AgentUserID] = ae
					}
					ae.frtSum += d
					ae.frtCnt++
				}
			}
		}
		if c.QAScore != nil {
			out.QAEvaluatedCount++
			qaSum += float64(*c.QAScore)
			if c.QARiskLevel == "high" {
				out.QAHighRiskCount++
			}
			if c.AgentUserID != nil {
				ae := agentExtras[*c.AgentUserID]
				if ae == nil {
					ae = &agentExtra{}
					agentExtras[*c.AgentUserID] = ae
				}
				ae.qaSum += float64(*c.QAScore)
				ae.qaCnt++
			}
		}
	}
	if frtCnt > 0 {
		v := frtSum / float64(frtCnt)
		out.AvgFRTSeconds = &v
	}
	if ahtCnt > 0 {
		v := ahtSum / float64(ahtCnt)
		out.AvgAHTSeconds = &v
	}
	if queueCnt > 0 {
		v := queueSum / float64(queueCnt)
		out.AvgQueueWaitSeconds = &v
	}
	if out.QAEvaluatedCount > 0 {
		v := qaSum / float64(out.QAEvaluatedCount)
		out.QAAvgScore = &v
	}

	// 按日期连续补齐趋势序列
	curDay := time.Date(since.Year(), since.Month(), since.Day(), 0, 0, 0, 0, since.Location())
	today := time.Now()
	endDay := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, today.Location())
	for !curDay.After(endDay) {
		key := curDay.Format("2006-01-02")
		pt := DailyStatPoint{Day: key}
		if b, ok := dayMap[key]; ok {
			pt.Total = b.total
			pt.Closed = b.closed
			pt.BotResolved = b.botResolved
			pt.HumanHandled = b.humanHandled
			if b.ratingCnt > 0 {
				v := b.ratingSum / float64(b.ratingCnt)
				pt.AvgRating = &v
			}
		}
		out.DailyTrend = append(out.DailyTrend, pt)
		curDay = curDay.AddDate(0, 0, 1)
		if len(out.DailyTrend) >= 95 {
			break
		}
	}

	// 按坐席：区间内的关闭数 + 评分统计 + FRT + QA 均分
	type agentRow struct {
		AgentUserID uint64
		Closed      int64
		Rated       int64
		AvgRating   *float64
	}
	var rows []agentRow
	if err := s.db.Model(&model.Conversation{}).
		Where("tenant_id = ? AND status = ? AND closed_at >= ? AND agent_user_id IS NOT NULL", tenantID, "closed", since).
		Select("agent_user_id, COUNT(*) AS closed, COUNT(rating_score) AS rated, AVG(rating_score) AS avg_rating").
		Group("agent_user_id").
		Order("closed DESC").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	names := map[uint64]string{}
	agentIDs := make([]uint64, 0, len(rows))
	for _, r := range rows {
		agentIDs = append(agentIDs, r.AgentUserID)
	}
	if len(agentIDs) > 0 {
		if presences, err := s.GetPresenceMap(agentIDs); err == nil {
			for id, p := range presences {
				names[id] = p.DisplayName
			}
		}
	}
	for _, r := range rows {
		st := AgentStat{
			AgentUserID: r.AgentUserID,
			DisplayName: names[r.AgentUserID],
			Closed:      r.Closed,
			Rated:       r.Rated,
			AvgRating:   r.AvgRating,
		}
		if ae := agentExtras[r.AgentUserID]; ae != nil {
			if ae.frtCnt > 0 {
				v := ae.frtSum / float64(ae.frtCnt)
				st.AvgFRTSeconds = &v
			}
			if ae.qaCnt > 0 {
				v := ae.qaSum / float64(ae.qaCnt)
				st.QAAvgScore = &v
			}
		}
		out.Agents = append(out.Agents, st)
	}
	return out, nil
}

// SkillGroupMonitor 描述主管实时监控视角下的单个技能组负载。
type SkillGroupMonitor struct {
	SkillGroupID  uint64 `json:"skill_group_id"`
	Name          string `json:"name"`
	Code          string `json:"code"`
	Strategy      string `json:"strategy"`
	OnlineAgents  int    `json:"online_agents"`
	BusyAgents    int    `json:"busy_agents"`
	TotalCapacity int    `json:"total_capacity"`
	CurrentLoad   int64  `json:"current_load"`
	QueueSize     int64  `json:"queue_size"`
}

// SLABreachRow 描述当前触发 SLA 排队或响应超时的活跃会话。
type SLABreachRow struct {
	PublicID    string `json:"public_id"`
	Status      string `json:"status"`
	VisitorName string `json:"visitor_name"`
	AgentUserID uint64 `json:"agent_user_id,omitempty"`
	BreachType  string `json:"breach_type"` // queue | reply
	WaitSeconds int64  `json:"wait_seconds"`
	Threshold   int    `json:"threshold_seconds"`
	Preview     string `json:"preview"`
}

// SupervisorOverviewData 主管监控实时概览。
type SupervisorOverviewData struct {
	SkillGroups []SkillGroupMonitor `json:"skill_groups"`
	SLABreaches []SLABreachRow      `json:"sla_breaches"`
	TotalOnline int                 `json:"total_online"`
	TotalBusy   int                 `json:"total_busy"`
	TotalQueued int                 `json:"total_queued"`
	TotalActive int                 `json:"total_active"`
}

// SupervisorOverview 聚合技能组实时负载与当前 SLA 预警会话。
func (s *Store) SupervisorOverview(tenantID uint64) (*SupervisorOverviewData, error) {
	s = s.withTenant(s.db, tenantID)
	if s.db.Error != nil {
		return nil, s.db.Error
	}
	groups, err := s.ListSkillGroups(tenantID)
	if err != nil {
		return nil, err
	}
	skills, _ := s.ListAgentSkills(0, 0)
	sites, _ := s.ListSites(tenantID)
	siteMap := make(map[uint64]model.Site, len(sites))
	for _, st := range sites {
		siteMap[st.ID] = st
	}

	groupOwned := make(map[uint64]bool, len(groups))
	for _, g := range groups {
		groupOwned[g.ID] = true
	}
	agentIDSet := make([]uint64, 0, len(skills))
	for _, sk := range skills {
		if sk.Status == 1 && groupOwned[sk.SkillGroupID] {
			agentIDSet = append(agentIDSet, sk.AgentUserID)
		}
	}
	presMap, _ := s.GetPresenceMap(agentIDSet)
	loadMap, _ := s.CountAssignedForAgents(agentIDSet)

	// 打开中的会话（最多 200 条用于实时监控与 SLA 检测）
	openConvs, _ := s.ListAgentConversations(tenantID, 0, "all", 0, 200)
	queueBySG := map[uint64]int64{}
	openIDs := make([]uint64, 0, len(openConvs))
	visitorIDs := make([]uint64, 0, len(openConvs))
	for _, c := range openConvs {
		openIDs = append(openIDs, c.ID)
		visitorIDs = append(visitorIDs, c.VisitorID)
		if c.Status == "queued" && c.SkillGroupID != nil {
			queueBySG[*c.SkillGroupID]++
		}
	}
	visMap, _ := s.GetVisitorMap(visitorIDs)
	waitMap, _ := s.LastVisitorWaitingTimes(openIDs)

	res := &SupervisorOverviewData{
		SkillGroups: make([]SkillGroupMonitor, 0, len(groups)),
		SLABreaches: []SLABreachRow{},
		TotalActive: len(openConvs),
	}
	seenOnline := map[uint64]bool{}
	seenBusy := map[uint64]bool{}
	for _, g := range groups {
		m := SkillGroupMonitor{
			SkillGroupID: g.ID,
			Name:         g.Name,
			Code:         g.Code,
			Strategy:     g.Strategy,
			QueueSize:    queueBySG[g.ID],
		}
		for _, sk := range skills {
			if sk.Status != 1 || sk.SkillGroupID != g.ID {
				continue
			}
			p := presMap[sk.AgentUserID]
			if p == nil {
				continue
			}
			switch p.Status {
			case "online":
				m.OnlineAgents++
				m.TotalCapacity += sk.MaxConcurrent
				m.CurrentLoad += loadMap[sk.AgentUserID]
				seenOnline[sk.AgentUserID] = true
			case "busy":
				m.BusyAgents++
				m.CurrentLoad += loadMap[sk.AgentUserID]
				seenBusy[sk.AgentUserID] = true
			}
		}
		res.SkillGroups = append(res.SkillGroups, m)
	}
	res.TotalOnline = len(seenOnline)
	res.TotalBusy = len(seenBusy)

	now := time.Now()
	for _, c := range openConvs {
		if c.Status == "queued" {
			res.TotalQueued++
		}
		qSLA, rSLA := 60, 90
		if st, ok := siteMap[c.SiteID]; ok {
			if st.SLAQueueSeconds > 0 {
				qSLA = st.SLAQueueSeconds
			}
			if st.SLAReplySeconds > 0 {
				rSLA = st.SLAReplySeconds
			}
		}
		vName := ""
		if v := visMap[c.VisitorID]; v != nil {
			vName = v.DisplayName
		}
		if c.Status == "queued" && c.QueuedAt != nil {
			sec := int64(now.Sub(*c.QueuedAt).Seconds())
			if sec >= int64(qSLA) {
				res.SLABreaches = append(res.SLABreaches, SLABreachRow{
					PublicID:    c.PublicID.String(),
					Status:      c.Status,
					VisitorName: vName,
					BreachType:  "queue",
					WaitSeconds: sec,
					Threshold:   qSLA,
					Preview:     c.LastMessagePreview,
				})
				continue
			}
		}
		if c.Status == "assigned" {
			if wt, ok := waitMap[c.ID]; ok {
				sec := int64(now.Sub(wt).Seconds())
				if sec >= int64(rSLA) {
					var aid uint64
					if c.AgentUserID != nil {
						aid = *c.AgentUserID
					}
					res.SLABreaches = append(res.SLABreaches, SLABreachRow{
						PublicID:    c.PublicID.String(),
						Status:      c.Status,
						VisitorName: vName,
						AgentUserID: aid,
						BreachType:  "reply",
						WaitSeconds: sec,
						Threshold:   rSLA,
						Preview:     c.LastMessagePreview,
					})
				}
			}
		}
	}
	return res, nil
}

// QueuePosition 返回 conv 在排队会话中的 1 基位置
// （同租户；按 queued_at 再按 id 的 FIFO）。
func (s *Store) QueuePosition(conv *model.Conversation) int64 {
	s = s.withTenant(s.db, conv.TenantID)
	if s.db.Error != nil || conv.Status != "queued" {
		return 0
	}
	var ahead int64
	q := s.db.Model(&model.Conversation{}).
		Where("tenant_id = ? AND status = ?", conv.TenantID, "queued")
	if conv.QueuedAt != nil {
		q = q.Where("(queued_at < ?) OR (queued_at = ? AND id < ?)", *conv.QueuedAt, *conv.QueuedAt, conv.ID)
	} else {
		q = q.Where("id < ?", conv.ID)
	}
	if err := q.Count(&ahead).Error; err != nil {
		return 0
	}
	return ahead + 1
}

// OnlineAgentCount 报告指定租户下 online/busy 且活跃的坐席数，用于离线通知决策（tenantID==0 fail-closed）。
func (s *Store) OnlineAgentCount(tenantID uint64) (int64, error) {
	s = s.withTenant(s.db, tenantID)
	if s.db.Error != nil {
		return 0, s.db.Error
	}
	var n int64
	q := s.db.Model(&model.AgentPresence{}).Where("status IN ?", []string{"online", "busy"}).
		Where(`EXISTS (SELECT 1 FROM im_agent_skills sk
			JOIN im_skill_groups sg ON sg.id = sk.skill_group_id
			WHERE sk.agent_user_id = im_agent_presence.agent_user_id AND sg.tenant_id = ?)`, tenantID)
	err := q.Count(&n).Error
	return n, err
}

// CloseIdleConversations 关闭最后一条消息早于 cutoff 的未关闭非 bot 会话。
// 返回已关闭的会话供事件/广播使用。
func (s *Store) CloseIdleConversations(idle time.Duration, limit int) ([]model.Conversation, error) {
	if limit <= 0 {
		limit = 100
	}
	cutoff := time.Now().Add(-idle)
	var list []model.Conversation
	// bot_serving 不超时：无人工占用成本；last_message_at 为空按 created_at 算
	//nolint:unbounded-find -- 查询由后台任务传入的 limit 显式约束。
	if err := s.withWorker(s.db).db.Where("status IN ?", []string{"queued", "assigned"}).
		Where("COALESCE(last_message_at, created_at) < ?", cutoff).
		Limit(limit).Find(&list).Error; err != nil {
		return nil, err
	}
	closed := make([]model.Conversation, 0, len(list))
	for i := range list {
		c := &list[i]
		ts := s.withTenant(s.db, c.TenantID)
		if err := ts.CloseConversation(c, CloseOpts{Reason: "timeout"}); err != nil {
			continue
		}
		_ = ts.AppendSystemEvent(c.ID, "closed", map[string]any{"reason": "timeout", "auto": true})
		closed = append(closed, *c)
	}
	return closed, nil
}
