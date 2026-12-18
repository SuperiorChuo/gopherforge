package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/im/internal/bot"
	"github.com/go-admin-kit/services/im/internal/kbclient"
	"github.com/go-admin-kit/services/im/internal/model"
	"github.com/go-admin-kit/services/im/internal/store/im"
	"github.com/go-admin-kit/services/shared/pkg/notifyclient"
)

// QAScorecard 是会话 AI 自动质检的结构化评分卡。
type QAScorecard struct {
	Score       int      `json:"score"`       // 0-100 综合分
	RiskLevel   string   `json:"risk_level"`  // low | medium | high
	Politeness  int      `json:"politeness"`  // 0-100 服务礼貌度
	Resolution  int      `json:"resolution"`  // 0-100 问题解决度
	Compliance  int      `json:"compliance"`  // 0-100 规范合规度
	Issues      []string `json:"issues"`      // 识别到的问题项
	Summary     string   `json:"summary"`     // 简短质检点评
	Source      string   `json:"source"`      // ai | rule
	EvaluatedAt string   `json:"evaluated_at"`
}

func (s *Server) maybeRunAutoQA(conv *model.Conversation) {
	if conv == nil {
		return
	}
	site, err := s.Store.GetSite(conv.SiteID)
	if err == nil && !site.AutoQAEnabled {
		return
	}
	publicID := conv.PublicID.String()
	sem := s.qaSemaphore()
	if !acquireSem(sem, s.asyncSemWait()) {
		log.Printf("im qa worker saturated (cap=%d), skipping auto-QA for conv=%s", cap(sem), publicID)
		return
	}
	timeout := s.qaWorkerTimeout()
	go func() {
		defer func() { <-sem }()
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		c, err := s.Store.GetConversationByPublicID(publicID)
		if err != nil {
			return
		}
		_, _ = s.evaluateConversationQA(ctx, c)
	}()
}

func (s *Server) evaluateConversationQA(ctx context.Context, conv *model.Conversation) (*QAScorecard, error) {
	msgs, err := s.Store.ListMessagesVisible(conv.ID, 0, 80, false)
	if err != nil {
		return nil, err
	}
	var dialog strings.Builder
	nonEventCount := 0
	for _, m := range msgs {
		if m.MsgType == "event" {
			continue
		}
		txt := strings.TrimSpace(bot.ExtractText(m.Content))
		if txt == "" {
			continue
		}
		nonEventCount++
		dialog.WriteString(m.SenderType)
		dialog.WriteString(": ")
		dialog.WriteString(txt)
		dialog.WriteString("\n")
	}

	var card *QAScorecard
	if nonEventCount >= 2 && s.KBVector != nil && s.KBVector.Enabled() {
		var modelID uint64
		if site, err := s.Store.GetSite(conv.SiteID); err == nil && site.BotModelID != nil {
			modelID = *site.BotModelID
		}
		sys := `你是企业客服质检专家。请根据下方客服对话输出严格 JSON 质检报告，格式：
{"score":88,"risk_level":"low","politeness":90,"resolution":85,"compliance":92,"issues":["问题1"],"summary":"简短质检评语"}
规则：score/politeness/resolution/compliance 为 0-100 整数；risk_level 只能是 low、medium 或 high（若存在投诉升级、未解决问题、不礼貌用语或违规承诺请标记 medium/high）；issues 为字符串数组（无问题时输出空数组 []）。只输出 JSON，不要 Markdown 代码块。`
		resp, aiErr := s.KBVector.CompleteBot(ctx, kbclient.BotCompleteReq{
			TenantID: conv.TenantID,
			ModelID:  modelID,
			System:   sys,
			Messages: []kbclient.BotMessage{{Role: "user", Content: dialog.String()}},
			Stream:   false,
		}, nil)
		if aiErr == nil && resp != nil && strings.TrimSpace(resp.Content) != "" {
			if parsed := parseQAScorecard(resp.Content); parsed != nil {
				parsed.Source = "ai"
				card = parsed
			}
		}
	}
	if card == nil {
		card = ruleBasedQA(conv, msgs)
	}
	card.EvaluatedAt = time.Now().Format(time.RFC3339)

	reportJSON := store.JSONText(card)
	score16 := int16(card.Score)
	if err := s.Store.SaveQAResult(conv.ID, score16, card.RiskLevel, reportJSON); err != nil {
		return nil, err
	}
	if refreshed, err := s.Store.GetConversationByPublicID(conv.PublicID.String()); err == nil {
		s.PublishConversationPatch(refreshed, false)
	}
	s.writePipeline().EmitDomainEvent(ctx, "qa.scored", conv.TenantID, conv.PublicID.String(), gin.H{
		"conversation_id": conv.ID,
		"agent_user_id":   agentUserIDValue(conv.AgentUserID),
		"qa_score":        card.Score,
		"qa_risk_level":   card.RiskLevel,
		"source":          card.Source,
	})
	if card.RiskLevel == "high" {
		s.pushHighRiskQANotify(conv, card)
	}
	return card, nil
}

func parseQAScorecard(raw string) *QAScorecard {
	s := strings.TrimSpace(raw)
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start < 0 || end <= start {
		return nil
	}
	var c QAScorecard
	if err := json.Unmarshal([]byte(s[start:end+1]), &c); err != nil {
		return nil
	}
	c.Score = clampScore(c.Score)
	c.Politeness = clampScore(c.Politeness)
	c.Resolution = clampScore(c.Resolution)
	c.Compliance = clampScore(c.Compliance)
	switch strings.ToLower(strings.TrimSpace(c.RiskLevel)) {
	case "high", "medium", "low":
		c.RiskLevel = strings.ToLower(strings.TrimSpace(c.RiskLevel))
	default:
		if c.Score < 65 {
			c.RiskLevel = "high"
		} else if c.Score < 82 {
			c.RiskLevel = "medium"
		} else {
			c.RiskLevel = "low"
		}
	}
	if c.Issues == nil {
		c.Issues = []string{}
	}
	return &c
}

func clampScore(v int) int {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func ruleBasedQA(conv *model.Conversation, msgs []model.Message) *QAScorecard {
	score := 88
	politeness := 90
	resolution := 86
	compliance := 92
	var issues []string
	hasAgentOrBotReply := false
	hasNegativeVisitor := false
	for _, m := range msgs {
		if m.MsgType == "event" {
			continue
		}
		txt := bot.ExtractText(m.Content)
		if m.SenderType == "agent" || m.SenderType == "bot" {
			hasAgentOrBotReply = true
		}
		if m.SenderType == "visitor" && bot.HasNegativeSentiment(txt) {
			hasNegativeVisitor = true
		}
		if m.Feedback == "down" {
			resolution -= 15
			score -= 12
			issues = append(issues, "访客对机器人回复点了踩")
		}
	}
	if !hasAgentOrBotReply {
		resolution = 40
		score -= 35
		issues = append(issues, "会话结束前未产生有效回复")
	}
	if hasNegativeVisitor {
		score -= 18
		politeness -= 10
		issues = append(issues, "检测到访客负面情绪/投诉倾向，建议重点复盘")
	}
	if conv.RatingScore != nil && *conv.RatingScore <= 2 {
		score -= 22
		resolution -= 20
		issues = append(issues, fmt.Sprintf("访客 CSAT 低分评价（%d 星）", *conv.RatingScore))
	}
	score = clampScore(score)
	risk := "low"
	if score < 65 {
		risk = "high"
	} else if score < 82 || len(issues) > 0 {
		risk = "medium"
	}
	summary := "对话流程正常，服务规范。"
	if len(issues) > 0 {
		summary = strings.Join(issues, "；")
	}
	return &QAScorecard{
		Score:      score,
		RiskLevel:  risk,
		Politeness: clampScore(politeness),
		Resolution: clampScore(resolution),
		Compliance: clampScore(compliance),
		Issues:     issues,
		Summary:    summary,
		Source:     "rule",
	}
}

func (s *Server) pushHighRiskQANotify(conv *model.Conversation, card *QAScorecard) {
	if s.Notify == nil || !s.Notify.Enabled() || conv == nil || card == nil {
		return
	}
	agents, err := s.Store.ListPresence(conv.TenantID, "online", "busy")
	if err != nil || len(agents) == 0 {
		return
	}
	ids := make([]uint64, 0, len(agents))
	for _, a := range agents {
		if a.AgentUserID > 0 {
			ids = append(ids, a.AgentUserID)
		}
	}
	if len(ids) == 0 {
		return
	}
	pid := conv.PublicID.String()
	sem := s.notifySemaphore()
	if !acquireSem(sem, 0) {
		log.Printf("im qa high-risk notify saturated (cap=%d), dropping notification for conv=%s", cap(sem), pid)
		return
	}
	go func() {
		defer func() { <-sem }()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, err := s.Notify.Send(ctx, notifyclient.SendInput{
			TenantID:     conv.TenantID,
			UserIDs:      ids,
			TemplateCode: "im.qa_high_risk",
			Type:         "im",
			RefType:      "im_qa",
			RefID:        pid,
			Vars: map[string]string{
				"public_id": pid[:8],
				"score":     strconv.Itoa(card.Score),
				"summary":   card.Summary,
			},
		})
		if err != nil {
			log.Printf("im qa high-risk notify conv=%s: %v", pid, err)
		}
	}()
}

// POST /api/v1/im/agent/conversations/:public_id/qa（手动触发/重新执行 AI 质检）
func (s *Server) AgentRunQA(c *gin.Context) {
	agent, ok := s.requireAgent(c)
	if !ok {
		return
	}
	conv, ok := s.requireAgentConversation(c, agent)
	if !ok {
		return
	}
	card, err := s.evaluateConversationQA(c.Request.Context(), conv)
	if err != nil {
		Fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	refreshed, _ := s.Store.GetConversationByPublicID(conv.PublicID.String())
	if refreshed != nil {
		conv = refreshed
	}
	OK(c, gin.H{"qa": card, "conversation": conv})
}

// GET /api/v1/im/agent/qa-reports（AI 自动质检报告列表）
func (s *Server) AgentListQAReports(c *gin.Context) {
	agent, ok := s.requireAgent(c)
	if !ok {
		return
	}
	risk := strings.TrimSpace(c.Query("risk_level"))
	maxScore, _ := strconv.Atoi(c.DefaultQuery("max_score", "100"))
	days, _ := strconv.Atoi(c.DefaultQuery("days", "30"))
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	ps, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	list, total, err := s.Store.ListQAConversations(agent.TenantID, store.QAFilter{
		RiskLevel: risk,
		MaxScore:  maxScore,
		Days:      days,
		Page:      page,
		PageSize:  ps,
	})
	if err != nil {
		Fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	agentIDs := make([]uint64, 0, len(list))
	visitorIDs := make([]uint64, 0, len(list))
	for i := range list {
		if list[i].AgentUserID != nil {
			agentIDs = append(agentIDs, *list[i].AgentUserID)
		}
		visitorIDs = append(visitorIDs, list[i].VisitorID)
	}
	pres, _ := s.Store.GetPresenceMap(agentIDs)
	visMap, _ := s.Store.GetVisitorMap(visitorIDs)
	type row struct {
		model.Conversation
		AgentDisplayName string `json:"agent_display_name,omitempty"`
		VisitorName      string `json:"visitor_name,omitempty"`
	}
	out := make([]row, 0, len(list))
	for i := range list {
		r := row{Conversation: list[i]}
		if list[i].AgentUserID != nil && pres[*list[i].AgentUserID] != nil {
			r.AgentDisplayName = pres[*list[i].AgentUserID].DisplayName
		}
		if v := visMap[list[i].VisitorID]; v != nil {
			r.VisitorName = v.DisplayName
		}
		out = append(out, r)
	}
	OK(c, gin.H{"list": out, "total": total, "days": days})
}

type translateReq struct {
	Text       string `json:"text"`
	TargetLang string `json:"target_lang"` // zh | en | ja | ko | es | fr | de
}

// POST /api/v1/im/agent/translate（坐席端跨语种实时 AI 翻译）
func (s *Server) AgentTranslateText(c *gin.Context) {
	agent, ok := s.requireAgent(c)
	if !ok {
		return
	}
	var req translateReq
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Text) == "" {
		Fail(c, http.StatusBadRequest, "text is required")
		return
	}
	target := strings.TrimSpace(req.TargetLang)
	if target == "" {
		target = "zh"
	}
	langLabel := map[string]string{
		"zh": "简体中文", "en": "English", "ja": "日本語", "ko": "한국어",
		"es": "Español", "fr": "Français", "de": "Deutsch",
	}[strings.ToLower(target)]
	if langLabel == "" {
		langLabel = target
	}
	sys := fmt.Sprintf("你是精准的企业客服翻译助手。请将用户输入翻译为自然、礼貌的%s。只输出译文，不要任何解释、引号或前缀。", langLabel)
	if s.KBVector != nil && s.KBVector.Enabled() {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 25*time.Second)
		resp, err := s.KBVector.CompleteBot(ctx, kbclient.BotCompleteReq{
			TenantID: agent.TenantID,
			System:   sys,
			Messages: []kbclient.BotMessage{{Role: "user", Content: req.Text}},
			Stream:   false,
		}, nil)
		cancel()
		if err == nil && resp != nil && strings.TrimSpace(resp.Content) != "" {
			OK(c, gin.H{"translated": strings.TrimSpace(resp.Content), "target_lang": target, "model": resp.Model})
			return
		}
	}
	if s.Bot != nil {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 25*time.Second)
		res, err := s.Bot.Complete(ctx, sys, []bot.Message{{Role: "user", Content: req.Text}})
		cancel()
		if err == nil && strings.TrimSpace(res) != "" {
			OK(c, gin.H{"translated": strings.TrimSpace(res), "target_lang": target, "model": s.Bot.Name()})
			return
		}
	}
	Fail(c, http.StatusServiceUnavailable, "AI translation provider not configured")
}

// GET /api/v1/im/agent/supervisor/overview（主管监控：技能组实时负载与 SLA 预警）
func (s *Server) AgentSupervisorOverview(c *gin.Context) {
	agent, ok := s.requireAgent(c)
	if !ok {
		return
	}
	data, err := s.Store.SupervisorOverview(agent.TenantID)
	if err != nil {
		Fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	OK(c, data)
}

type takeoverReq struct {
	Note string `json:"note"`
}

// POST /api/v1/im/agent/conversations/:public_id/takeover（主管一键强接会话）
func (s *Server) AgentTakeover(c *gin.Context) {
	agent, ok := s.requireAgent(c)
	if !ok {
		return
	}
	conv, ok := s.requireAgentConversation(c, agent)
	if !ok {
		return
	}
	var req takeoverReq
	_ = c.ShouldBindJSON(&req)
	prevAgentID := agentUserIDValue(conv.AgentUserID)
	if err := s.Store.ForceTakeover(conv, agent.UserID, strings.TrimSpace(req.Note)); err != nil {
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if refreshed, err := s.Store.GetConversationByPublicID(conv.PublicID.String()); err == nil {
		conv = refreshed
	}
	s.publishConversationPatchToAllParties(conv, true, prevAgentID)
	s.publishQueueUpdated(conv.TenantID, conv.SkillGroupID)
	OK(c, conv)
}

// GET /api/v1/im/agent/stats/export?days=7（导出客服运营统计 CSV，带 UTF-8 BOM）
func (s *Server) AgentStatsExport(c *gin.Context) {
	agent, ok := s.requireAgent(c)
	if !ok {
		return
	}
	days, _ := strconv.Atoi(c.DefaultQuery("days", "7"))
	if days <= 0 || days > 365 {
		days = 7
	}
	since := time.Now().AddDate(0, 0, -days)
	stats, err := s.Store.Stats(agent.TenantID, since)
	if err != nil {
		Fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	var buf bytes.Buffer
	// UTF-8 BOM for Excel Chinese display
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"日期", "新建会话", "已关闭会话", "机器人独立解决", "人工介入会话", "平均满意度"})
	for _, pt := range stats.DailyTrend {
		avg := ""
		if pt.AvgRating != nil {
			avg = fmt.Sprintf("%.2f", *pt.AvgRating)
		}
		_ = w.Write([]string{
			pt.Day,
			strconv.FormatInt(pt.Total, 10),
			strconv.FormatInt(pt.Closed, 10),
			strconv.FormatInt(pt.BotResolved, 10),
			strconv.FormatInt(pt.HumanHandled, 10),
			avg,
		})
	}
	_ = w.Write([]string{})
	_ = w.Write([]string{"坐席 ID", "坐席名称", "关闭会话", "获评数", "平均满意度", "平均首响(秒)", "AI质检均分"})
	for _, ag := range stats.Agents {
		avgR, frt, qa := "", "", ""
		if ag.AvgRating != nil {
			avgR = fmt.Sprintf("%.2f", *ag.AvgRating)
		}
		if ag.AvgFRTSeconds != nil {
			frt = fmt.Sprintf("%.1f", *ag.AvgFRTSeconds)
		}
		if ag.QAAvgScore != nil {
			qa = fmt.Sprintf("%.1f", *ag.QAAvgScore)
		}
		_ = w.Write([]string{
			strconv.FormatUint(ag.AgentUserID, 10),
			ag.DisplayName,
			strconv.FormatInt(ag.Closed, 10),
			strconv.FormatInt(ag.Rated, 10),
			avgR,
			frt,
			qa,
		})
	}
	w.Flush()
	filename := fmt.Sprintf("im-stats-%dd-%s.csv", days, time.Now().Format("20060102"))
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	c.Data(http.StatusOK, "text/csv; charset=utf-8", buf.Bytes())
}

// GET /api/v1/im/admin/sites/:id/secret（管理端按需查看站点 HMAC AppSecret）
func (s *Server) AdminGetSiteSecret(c *gin.Context) {
	agent, ok := s.requireAgent(c)
	if !ok {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		Fail(c, http.StatusBadRequest, "invalid id")
		return
	}
	site, err := s.Store.GetSiteForTenant(id, agent.TenantID)
	if err != nil {
		Fail(c, http.StatusNotFound, "site not found")
		return
	}
	OK(c, gin.H{
		"site_id":             site.ID,
		"app_key":             site.AppKey,
		"app_secret":          site.AppSecret,
		"hmac_secret_enabled": site.HMACSecretEnabled,
	})
}

// verifyVisitorHMAC 校验访客端透传的 HMAC-SHA256 签名：HMAC(app_secret, app_key + ":" + external_user_id)。
func verifyVisitorHMAC(appSecret, appKey, externalUserID, signature string) bool {
	if strings.TrimSpace(appSecret) == "" || strings.TrimSpace(externalUserID) == "" || strings.TrimSpace(signature) == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(appSecret))
	mac.Write([]byte(appKey + ":" + strings.TrimSpace(externalUserID)))
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(strings.ToLower(strings.TrimSpace(signature))), []byte(expected))
}
