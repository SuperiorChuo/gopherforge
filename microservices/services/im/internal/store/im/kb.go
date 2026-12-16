package store

import (
	"fmt"
	"strings"
	"time"

	"github.com/go-admin-kit/services/im/internal/model"
	"gorm.io/gorm"
)

// KBHit 是用于 bot RAG / 引用 UI 的一条知识库片段。
type KBHit struct {
	DocumentID uint64  `json:"document_id"`
	Title      string  `json:"title"`
	Snippet    string  `json:"snippet"`
	Score      float64 `json:"score"`
}

// BuildKBSystemPrompt 追加检索到的片段用于 RAG。
func BuildKBSystemPrompt(base string, hits []KBHit) string {
	if len(hits) == 0 {
		return base
	}
	if strings.TrimSpace(base) == "" {
		base = "你是企业在线客服助手，回答简洁、礼貌、可用中文。"
	}
	var b strings.Builder
	b.WriteString(base)
	b.WriteString("\n\n请优先依据下列知识库片段回答访客问题；若片段不足，请如实说明不确定，并建议转人工。不要编造业务数据。\n\n【知识库】\n")
	for i, h := range hits {
		fmt.Fprintf(&b, "\n[%d] %s\n%s\n", i+1, h.Title, h.Snippet)
	}
	return b.String()
}

// ---------- KB 未命中 ----------

func (s *Store) CreateKBMiss(m *model.KBMiss) error {
	s = s.withTenant(s.db, m.TenantID)
	if s.db.Error != nil {
		return s.db.Error
	}
	if m.Status == "" {
		m.Status = "open"
	}
	return s.db.Create(m).Error
}

type KBMissFilter struct {
	Status  string
	Keyword string
	Page    int
	Size    int
}

func (s *Store) ListKBMisses(tenantID uint64, f KBMissFilter) ([]model.KBMiss, int64, error) {
	s = s.withTenant(s.db, tenantID)
	if s.db.Error != nil {
		return nil, 0, s.db.Error
	}
	q := s.db.Model(&model.KBMiss{}).Where("tenant_id = ?", tenantID)
	if f.Status != "" {
		q = q.Where("status = ?", f.Status)
	}
	if kw := strings.TrimSpace(f.Keyword); kw != "" {
		like := "%" + kw + "%"
		q = q.Where("question ILIKE ? OR note ILIKE ?", like, like)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page, size := f.Page, f.Size
	if page <= 0 {
		page = 1
	}
	if size <= 0 || size > 100 {
		size = 20
	}
	var list []model.KBMiss
	err := q.Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&list).Error
	return list, total, err
}

func (s *Store) UpdateKBMiss(id, tenantID uint64, status, note *string) (*model.KBMiss, error) {
	s = s.withTenant(s.db, tenantID)
	if s.db.Error != nil {
		return nil, s.db.Error
	}
	var m model.KBMiss
	if err := s.db.Where("id = ? AND tenant_id = ?", id, tenantID).First(&m).Error; err != nil {
		return nil, err
	}
	if status != nil && *status != "" {
		m.Status = *status
	}
	if note != nil {
		m.Note = *note
	}
	if err := s.db.Save(&m).Error; err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *Store) CountOpenKBMisses(tenantID uint64) (int64, error) {
	s = s.withTenant(s.db, tenantID)
	if s.db.Error != nil {
		return 0, s.db.Error
	}
	var n int64
	err := s.db.Model(&model.KBMiss{}).Where("tenant_id = ? AND status = ?", tenantID, "open").Count(&n).Error
	return n, err
}

// RecordKBSearch 递增每日计数器。source: vector | keyword | miss | vector_error
func (s *Store) RecordKBSearch(tenantID uint64, source string) {
	if tenantID == 0 {
		return
	}
	s = s.withTenant(s.db, tenantID)
	if s.db.Error != nil {
		return
	}
	day := time.Now().Format("2006-01-02")
	var st model.KBDailyStat
	_ = s.db.Where(model.KBDailyStat{TenantID: tenantID, Day: day}).
		Attrs(model.KBDailyStat{TenantID: tenantID, Day: day}).
		FirstOrCreate(&st).Error
	if st.ID == 0 {
		return
	}
	updates := map[string]any{}
	switch source {
	case "vector":
		updates["hits"] = gorm.Expr("hits + 1")
		updates["vector_hits"] = gorm.Expr("vector_hits + 1")
	case "keyword":
		updates["hits"] = gorm.Expr("hits + 1")
		updates["keyword_hits"] = gorm.Expr("keyword_hits + 1")
	case "miss":
		updates["misses"] = gorm.Expr("misses + 1")
	case "vector_error":
		updates["vector_errors"] = gorm.Expr("vector_errors + 1")
	default:
		return
	}
	_ = s.db.Model(&model.KBDailyStat{}).Where("id = ?", st.ID).Updates(updates).Error
}

// KBStatsSummary 汇总最近几天数据供坐席 UI 使用。
type KBStatsSummary struct {
	Days         int                `json:"days"`
	Hits         int64              `json:"hits"`
	Misses       int64              `json:"misses"`
	VectorHits   int64              `json:"vector_hits"`
	KeywordHits  int64              `json:"keyword_hits"`
	VectorErrors int64              `json:"vector_errors"`
	HitRate      float64            `json:"hit_rate"`
	Today        *model.KBDailyStat `json:"today,omitempty"`
}

func (s *Store) KBStats(tenantID uint64, days int) (KBStatsSummary, error) {
	s = s.withTenant(s.db, tenantID)
	if s.db.Error != nil {
		return KBStatsSummary{}, s.db.Error
	}
	if days <= 0 {
		days = 7
	}
	if days > 90 {
		days = 90
	}
	since := time.Now().AddDate(0, 0, -days+1).Format("2006-01-02")
	var rows []model.KBDailyStat
	// 一天一行；days 已封顶 90，再加 Limit 防止脏数据把日报一次拉爆。
	err := s.db.Where("tenant_id = ? AND day >= ?", tenantID, since).Order("day ASC").Limit(days).Find(&rows).Error
	if err != nil {
		return KBStatsSummary{}, err
	}
	sum := KBStatsSummary{Days: days}
	today := time.Now().Format("2006-01-02")
	for _, r := range rows {
		sum.Hits += r.Hits
		sum.Misses += r.Misses
		sum.VectorHits += r.VectorHits
		sum.KeywordHits += r.KeywordHits
		sum.VectorErrors += r.VectorErrors
		if r.Day == today {
			cp := r
			sum.Today = &cp
		}
	}
	total := sum.Hits + sum.Misses
	if total > 0 {
		sum.HitRate = float64(sum.Hits) / float64(total)
	}
	return sum, nil
}
