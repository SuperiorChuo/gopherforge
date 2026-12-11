package api

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/ticket/internal/aiclient"
	"github.com/go-admin-kit/services/ticket/internal/model"
	"github.com/go-admin-kit/services/ticket/internal/store/ticket"
)

// ---------- Batch Operations ----------

func (s *Server) BatchTickets(c *gin.Context) {
	u, authed := s.requireUser(c)
	if !authed {
		return
	}
	var req struct {
		IDs            []uint64 `json:"ids"`
		Action         string   `json:"action"` // assign | status | priority | category | add_tags
		AssigneeUserID uint64   `json:"assignee_user_id"`
		Status         string   `json:"status"`
		Priority       string   `json:"priority"`
		Category       string   `json:"category"`
		Tags           []string `json:"tags"`
		Note           string   `json:"note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	res, err := s.Store.BatchUpdateTickets(c.Request.Context(), u.TenantID, u.UserID, store.BatchTicketInput{
		IDs:            req.IDs,
		Action:         req.Action,
		AssigneeUserID: req.AssigneeUserID,
		Status:         req.Status,
		Priority:       req.Priority,
		Category:       req.Category,
		Tags:           req.Tags,
		Note:           req.Note,
	})
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	ok(c, res)
}

// ---------- Merge & CSAT Rating ----------

func (s *Server) MergeTicket(c *gin.Context) {
	u, authed := s.requireUser(c)
	if !authed {
		return
	}
	sourceID, valid := pathID(c, "id")
	if !valid {
		return
	}
	var req struct {
		TargetTicketID uint64 `json:"target_ticket_id"`
		Note           string `json:"note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.TargetTicketID == 0 {
		fail(c, http.StatusBadRequest, "target_ticket_id 必填")
		return
	}
	src, dst, err := s.Store.MergeTickets(c.Request.Context(), sourceID, req.TargetTicketID, u.TenantID, u.UserID, req.Note)
	if err != nil {
		notFoundOr(c, err, "源工单或目标工单不存在")
		return
	}
	ok(c, gin.H{"source": src, "target": dst})
}

func (s *Server) RateTicket(c *gin.Context) {
	u, authed := s.requireUser(c)
	if !authed {
		return
	}
	id, valid := pathID(c, "id")
	if !valid {
		return
	}
	var req struct {
		Score   int    `json:"score"`
		Comment string `json:"comment"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	tk, err := s.Store.RateTicket(c.Request.Context(), id, u.TenantID, u.UserID, req.Score, req.Comment)
	if err != nil {
		notFoundOr(c, err, "工单不存在")
		return
	}
	ok(c, tk)
}

// ---------- Templates ----------

func (s *Server) ListTemplates(c *gin.Context) {
	u, authed := s.requireUser(c)
	if !authed {
		return
	}
	enabledOnly := c.Query("enabled") == "1" || strings.EqualFold(c.Query("enabled"), "true")
	list, err := s.Store.ListTemplates(u.TenantID, enabledOnly)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ok(c, gin.H{"list": list})
}

type templateBody struct {
	Name              string   `json:"name"`
	Description       string   `json:"description"`
	DefaultTitle      string   `json:"default_title"`
	DefaultBody       string   `json:"default_body"`
	DefaultPriority   string   `json:"default_priority"`
	DefaultCategory   string   `json:"default_category"`
	DefaultTags       []string `json:"default_tags"`
	DefaultAssigneeID uint64   `json:"default_assignee_id"`
	Sort              int      `json:"sort"`
	Enabled           *bool    `json:"enabled"`
}

func (s *Server) CreateTemplate(c *gin.Context) {
	u, authed := s.requireUser(c)
	if !authed {
		return
	}
	var req templateBody
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	row, err := s.Store.CreateTemplate(u.TenantID, store.TemplateInput{
		Name:              req.Name,
		Description:       req.Description,
		DefaultTitle:      req.DefaultTitle,
		DefaultBody:       req.DefaultBody,
		DefaultPriority:   req.DefaultPriority,
		DefaultCategory:   req.DefaultCategory,
		DefaultTags:       req.DefaultTags,
		DefaultAssigneeID: req.DefaultAssigneeID,
		Sort:              req.Sort,
		Enabled:           req.Enabled,
		CreatedBy:         u.UserID,
	})
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	ok(c, row)
}

func (s *Server) UpdateTemplate(c *gin.Context) {
	u, authed := s.requireUser(c)
	if !authed {
		return
	}
	id, valid := pathID(c, "id")
	if !valid {
		return
	}
	var req templateBody
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	row, err := s.Store.UpdateTemplate(u.TenantID, id, store.TemplateInput{
		Name:              req.Name,
		Description:       req.Description,
		DefaultTitle:      req.DefaultTitle,
		DefaultBody:       req.DefaultBody,
		DefaultPriority:   req.DefaultPriority,
		DefaultCategory:   req.DefaultCategory,
		DefaultTags:       req.DefaultTags,
		DefaultAssigneeID: req.DefaultAssigneeID,
		Sort:              req.Sort,
		Enabled:           req.Enabled,
	})
	if err != nil {
		notFoundOr(c, err, "模板不存在")
		return
	}
	ok(c, row)
}

func (s *Server) DeleteTemplate(c *gin.Context) {
	u, authed := s.requireUser(c)
	if !authed {
		return
	}
	id, valid := pathID(c, "id")
	if !valid {
		return
	}
	if err := s.Store.DeleteTemplate(u.TenantID, id); err != nil {
		notFoundOr(c, err, "模板不存在")
		return
	}
	ok(c, gin.H{"deleted": true})
}

// ---------- Macros ----------

func (s *Server) ListMacros(c *gin.Context) {
	u, authed := s.requireUser(c)
	if !authed {
		return
	}
	list, err := s.Store.ListMacros(u.TenantID, u.UserID)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ok(c, gin.H{"list": list})
}

type macroBody struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	ReplyContent string   `json:"reply_content"`
	IsInternal   bool     `json:"is_internal"`
	SetStatus    string   `json:"set_status"`
	SetPriority  string   `json:"set_priority"`
	SetCategory  string   `json:"set_category"`
	AddTags      []string `json:"add_tags"`
	AssignUserID uint64   `json:"assign_user_id"`
	Scope        string   `json:"scope"`
	Sort         int      `json:"sort"`
}

func (s *Server) CreateMacro(c *gin.Context) {
	u, authed := s.requireUser(c)
	if !authed {
		return
	}
	var req macroBody
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	row, err := s.Store.CreateMacro(u.TenantID, store.MacroInput{
		Name:         req.Name,
		Description:  req.Description,
		ReplyContent: req.ReplyContent,
		IsInternal:   req.IsInternal,
		SetStatus:    req.SetStatus,
		SetPriority:  req.SetPriority,
		SetCategory:  req.SetCategory,
		AddTags:      req.AddTags,
		AssignUserID: req.AssignUserID,
		Scope:        req.Scope,
		Sort:         req.Sort,
		CreatedBy:    u.UserID,
	})
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	ok(c, row)
}

func (s *Server) UpdateMacro(c *gin.Context) {
	u, authed := s.requireUser(c)
	if !authed {
		return
	}
	id, valid := pathID(c, "id")
	if !valid {
		return
	}
	var req macroBody
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	row, err := s.Store.UpdateMacro(u.TenantID, id, store.MacroInput{
		Name:         req.Name,
		Description:  req.Description,
		ReplyContent: req.ReplyContent,
		IsInternal:   req.IsInternal,
		SetStatus:    req.SetStatus,
		SetPriority:  req.SetPriority,
		SetCategory:  req.SetCategory,
		AddTags:      req.AddTags,
		AssignUserID: req.AssignUserID,
		Scope:        req.Scope,
		Sort:         req.Sort,
	})
	if err != nil {
		notFoundOr(c, err, "快捷宏不存在")
		return
	}
	ok(c, row)
}

func (s *Server) DeleteMacro(c *gin.Context) {
	u, authed := s.requireUser(c)
	if !authed {
		return
	}
	id, valid := pathID(c, "id")
	if !valid {
		return
	}
	if err := s.Store.DeleteMacro(u.TenantID, id); err != nil {
		notFoundOr(c, err, "快捷宏不存在")
		return
	}
	ok(c, gin.H{"deleted": true})
}

func (s *Server) ApplyMacro(c *gin.Context) {
	u, authed := s.requireUser(c)
	if !authed {
		return
	}
	id, valid := pathID(c, "id")
	if !valid {
		return
	}
	var req struct {
		MacroID uint64 `json:"macro_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.MacroID == 0 {
		fail(c, http.StatusBadRequest, "macro_id 必填")
		return
	}
	tk, err := s.Store.ApplyMacro(c.Request.Context(), id, u.TenantID, u.UserID, req.MacroID)
	if err != nil {
		notFoundOr(c, err, "工单或快捷宏不存在")
		return
	}
	ok(c, tk)
}

// ---------- Analytics & Server-Side CSV Export ----------

func (s *Server) Analytics(c *gin.Context) {
	u, authed := s.requireUser(c)
	if !authed {
		return
	}
	days, _ := strconv.Atoi(c.DefaultQuery("days", "30"))
	res, err := s.Store.Analytics(u.TenantID, days)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ok(c, res)
}

func (s *Server) ExportTicketsCSV(c *gin.Context) {
	u, authed := s.requireUser(c)
	if !authed {
		return
	}
	assignee, _ := strconv.ParseUint(c.Query("assignee_user_id"), 10, 64)
	overdue := c.Query("overdue") == "1" || strings.EqualFold(c.Query("overdue"), "true")
	rows, err := s.Store.ExportTickets(u.TenantID, store.TicketFilter{
		Status:         c.Query("status"),
		Priority:       c.Query("priority"),
		Category:       c.Query("category"),
		Tag:            c.Query("tag"),
		Source:         c.Query("source"),
		AssigneeUserID: assignee,
		Keyword:        c.Query("keyword"),
		Scope:          c.Query("scope"),
		Me:             u.UserID,
		OverdueOnly:    overdue,
		IncludeMerged:  true,
	}, 2000)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}

	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF}) // UTF-8 BOM for Excel
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{
		"工单号", "标题", "状态", "优先级", "分类", "标签", "来源",
		"联系人", "联系电话", "处理人ID", "满意度评分", "截止时间", "首次响应时间", "解决时间", "创建时间",
	})
	fmtTime := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.Format("2006-01-02 15:04:05")
	}
	for _, r := range rows {
		rate := ""
		if r.RatingScore != nil {
			rate = fmt.Sprintf("%d", *r.RatingScore)
		}
		_ = w.Write([]string{
			r.TicketNo,
			r.Title,
			r.Status,
			r.Priority,
			r.Category,
			strings.Join(r.Tags, ","),
			r.Source,
			r.ContactName,
			r.ContactPhone,
			strconv.FormatUint(r.AssigneeUserID, 10),
			rate,
			fmtTime(r.DueAt),
			fmtTime(r.FirstResponseAt),
			fmtTime(r.ResolvedAt),
			r.CreatedAt.Format("2006-01-02 15:04:05"),
		})
	}
	w.Flush()
	filename := fmt.Sprintf("tickets-export-%s.csv", time.Now().Format("20060102-1504"))
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	c.Data(http.StatusOK, "text/csv; charset=utf-8", buf.Bytes())
}

// ---------- AI Copilot (Triage / Summarize / Draft Reply) ----------

type triageResult struct {
	Priority string   `json:"priority"`
	Category string   `json:"category"`
	Tags     []string `json:"tags"`
	Reason   string   `json:"reason"`
	Source   string   `json:"source"` // ai | rule
}

func (s *Server) AITriage(c *gin.Context) {
	u, authed := s.requireUser(c)
	if !authed {
		return
	}
	var req struct {
		Title       string `json:"title"`
		Description string `json:"description"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || (strings.TrimSpace(req.Title) == "" && strings.TrimSpace(req.Description) == "") {
		fail(c, http.StatusBadRequest, "标题或描述至少填写一项")
		return
	}
	if s.AI != nil && s.AI.Enabled() {
		sys := `你是企业工单智能分诊助手。请根据工单标题和描述输出严格 JSON（不要 Markdown 代码块）：
{"priority":"urgent|high|normal|low","category":"技术支持|财务开票|账号权限|产品咨询|售后投诉|其他","tags":["标签1","标签2"],"reason":"简短定级依据"}
规则：涉及宕机/无法支付/安全泄露/投诉升级设为 urgent 或 high；tags 2-4 个简洁词。`
		prompt := fmt.Sprintf("标题：%s\n描述：%s", req.Title, req.Description)
		if resp, err := s.AI.Complete(c.Request.Context(), u.TenantID, sys, []aiclient.Message{{Role: "user", Content: prompt}}); err == nil && resp != nil {
			if parsed := parseTriageJSON(resp.Content); parsed != nil {
				parsed.Source = "ai"
				ok(c, parsed)
				return
			}
		}
	}
	ok(c, ruleBasedTriage(req.Title, req.Description))
}

func parseTriageJSON(raw string) *triageResult {
	s := strings.TrimSpace(raw)
	start, end := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if start < 0 || end <= start {
		return nil
	}
	var r triageResult
	if err := json.Unmarshal([]byte(s[start:end+1]), &r); err != nil {
		return nil
	}
	if p, err := store.NormalizePriority(r.Priority); err == nil {
		r.Priority = p
	} else {
		r.Priority = model.PriorityNormal
	}
	r.Category = strings.TrimSpace(r.Category)
	if r.Category == "" {
		r.Category = "技术支持"
	}
	r.Tags = model.NormalizeTags(r.Tags)
	return &r
}

func ruleBasedTriage(title, desc string) triageResult {
	text := strings.ToLower(title + " " + desc)
	prio := model.PriorityNormal
	cat := "技术支持"
	tags := []string{}
	reason := "按常规支持问题归类"

	containsAny := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(text, w) {
				return true
			}
		}
		return false
	}

	if containsAny("宕机", "崩溃", "不可用", "502", "500", "数据丢失", "安全", "泄露", "无法支付", "紧急") {
		prio = model.PriorityUrgent
		tags = append(tags, "线上故障")
		reason = "检测到高危故障/业务阻断关键词，建议紧急响应"
	} else if containsAny("投诉", "退款", "差评", "超时", "报错", "失败", "故障") {
		prio = model.PriorityHigh
		tags = append(tags, "优先处理")
		reason = "检测到客诉或功能异常关键词，建议高优跟进"
	}

	if containsAny("发票", "开票", "账单", "退款", "对账", "付款", "invoice", "billing") {
		cat = "财务开票"
		tags = append(tags, "财务", "发票")
	} else if containsAny("账号", "登录", "密码", "权限", "角色", "sso", "mfa", "冻结") {
		cat = "账号权限"
		tags = append(tags, "账号权限")
	} else if containsAny("投诉", "态度", "索赔", "差评") {
		cat = "售后投诉"
		tags = append(tags, "客诉复盘")
	} else if containsAny("价格", "套餐", "扩容", "试用", "采购", "功能咨询") {
		cat = "产品咨询"
		tags = append(tags, "售前咨询")
	} else {
		tags = append(tags, "技术排查")
	}

	return triageResult{
		Priority: prio,
		Category: cat,
		Tags:     model.NormalizeTags(tags),
		Reason:   reason,
		Source:   "rule",
	}
}

func (s *Server) AISummarizeTicket(c *gin.Context) {
	u, authed := s.requireUser(c)
	if !authed {
		return
	}
	id, valid := pathID(c, "id")
	if !valid {
		return
	}
	tk, err := s.Store.GetTicket(id, u.TenantID)
	if err != nil {
		notFoundOr(c, err, "工单不存在")
		return
	}
	events, err := s.Store.ListEvents(id, u.TenantID)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}

	var transcript strings.Builder
	fmt.Fprintf(&transcript, "工单 %s（状态：%s，优先级：%s，分类：%s）\n标题：%s\n描述：%s\n时间线：\n",
		tk.TicketNo, tk.Status, tk.Priority, tk.Category, tk.Title, tk.Description)
	for _, ev := range events {
		if strings.TrimSpace(ev.Content) == "" {
			continue
		}
		fmt.Fprintf(&transcript, "- [%s] %s\n", ev.Kind, ev.Content)
	}

	summary := ""
	source := "rule"
	if s.AI != nil && s.AI.Enabled() {
		sys := "你是企业工单专家。请用 3 条以内简洁中文要点总结该工单的：1）核心诉求；2）当前排查进展；3）建议下一步动作。控制在 180 字以内。"
		if resp, aerr := s.AI.Complete(c.Request.Context(), u.TenantID, sys, []aiclient.Message{{Role: "user", Content: transcript.String()}}); aerr == nil && resp != nil && strings.TrimSpace(resp.Content) != "" {
			summary = strings.TrimSpace(resp.Content)
			source = "ai"
		}
	}
	if summary == "" {
		lastNote := "暂无最新回复"
		for i := len(events) - 1; i >= 0; i-- {
			if events[i].Kind == model.EventComment && strings.TrimSpace(events[i].Content) != "" {
				lastNote = events[i].Content
				break
			}
		}
		summary = fmt.Sprintf("• 核心问题：%s（优先级 %s）\n• 当前状态：%s，共 %d 条处理记录\n• 最新进展：%s",
			tk.Title, tk.Priority, tk.Status, len(events), lastNote)
	}
	_ = s.Store.SaveAISummary(c.Request.Context(), id, u.TenantID, summary)
	ok(c, gin.H{"summary": summary, "source": source})
}

func (s *Server) AIDraftReply(c *gin.Context) {
	u, authed := s.requireUser(c)
	if !authed {
		return
	}
	id, valid := pathID(c, "id")
	if !valid {
		return
	}
	var req struct {
		Tone  string `json:"tone"` // professional | warm | concise
		UseKB *bool  `json:"use_kb"`
	}
	_ = c.ShouldBindJSON(&req)
	useKB := true
	if req.UseKB != nil {
		useKB = *req.UseKB
	}

	tk, err := s.Store.GetTicket(id, u.TenantID)
	if err != nil {
		notFoundOr(c, err, "工单不存在")
		return
	}
	events, _ := s.Store.ListEvents(id, u.TenantID)

	type kbRef struct {
		DocumentID uint64  `json:"document_id"`
		Title      string  `json:"title"`
		Score      float64 `json:"score"`
	}
	refs := []kbRef{}
	var kbBlock strings.Builder
	if useKB && s.AI != nil && s.AI.Enabled() {
		query := strings.TrimSpace(tk.Title + " " + tk.Description)
		if hits, kerr := s.AI.SearchKB(c.Request.Context(), u.TenantID, query, 3); kerr == nil {
			for _, h := range hits {
				refs = append(refs, kbRef{DocumentID: h.DocumentID, Title: h.Title, Score: h.Score})
				fmt.Fprintf(&kbBlock, "【知识文档：%s】\n%s\n\n", h.Title, h.Content)
			}
		}
	}

	draft := ""
	source := "rule"
	if s.AI != nil && s.AI.Enabled() {
		toneDesc := "专业礼貌"
		switch req.Tone {
		case "warm":
			toneDesc = "亲切安抚"
		case "concise":
			toneDesc = "简明扼要"
		}
		sys := fmt.Sprintf("你是企业资深技术支持工程师。请用%s的中文语气，为下方工单起草一段可直接发给客户的回复。如果提供了知识库参考，请准确引用其中的解决步骤；不要编造未确认的承诺。直接输出回复正文。", toneDesc)
		var ctxMsg strings.Builder
		fmt.Fprintf(&ctxMsg, "工单：%s · %s\n联系人：%s\n描述：%s\n", tk.TicketNo, tk.Title, tk.ContactName, tk.Description)
		for _, ev := range events {
			if ev.Kind == model.EventComment && !ev.IsInternal {
				fmt.Fprintf(&ctxMsg, "历史回复：%s\n", ev.Content)
			}
		}
		if kbBlock.Len() > 0 {
			ctxMsg.WriteString("\n参考知识库：\n")
			ctxMsg.WriteString(kbBlock.String())
		}
		if resp, aerr := s.AI.Complete(c.Request.Context(), u.TenantID, sys, []aiclient.Message{{Role: "user", Content: ctxMsg.String()}}); aerr == nil && resp != nil && strings.TrimSpace(resp.Content) != "" {
			draft = strings.TrimSpace(resp.Content)
			source = "ai"
		}
	}
	if draft == "" {
		greet := "您好"
		if tk.ContactName != "" {
			greet = fmt.Sprintf("%s 您好", tk.ContactName)
		}
		draft = fmt.Sprintf("%s，关于您反馈的「%s」（工单号 %s），我们已收到并正在跟进处理。如有补充截图或操作时间点欢迎随时回复，我们将在 SLA 时限内为您同步最新结果。",
			greet, tk.Title, tk.TicketNo)
	}
	ok(c, gin.H{"draft": draft, "kb_refs": refs, "source": source})
}
