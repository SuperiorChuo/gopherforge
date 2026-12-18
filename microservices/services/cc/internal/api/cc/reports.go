package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
)

// 呼叫报表：GET /api/v1/cc/reports/overview?from=&to=（默认今天，最大跨度 90 天）。一个端点全返回
// （总话务/接通率/均长/放弃/时段分布/坐席榜/队列榜），数据源由 cc_calls / cc_qc_results / cc_agent_status_logs 聚合。

// parseDay 解析 YYYY-MM-DD（Asia/Shanghai 时区），失败返回 zero。
func parseDay(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation("2006-01-02", s, store.AsiaShanghai())
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// parseReportDateRange parses optional YYYY-MM-DD from/to query params in Asia/Shanghai
// and clamps to [1 day, MaxReportRange]. defaultDays controls the default window when
// neither from nor to is provided (1 for overview, 7 for quality).
func parseReportDateRange(c *gin.Context, defaultDays int) (time.Time, time.Time, bool) {
	if defaultDays <= 0 {
		defaultDays = 1
	}
	loc := store.AsiaShanghai()
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	from := today.AddDate(0, 0, -(defaultDays - 1))
	to := today.AddDate(0, 0, 1)

	rawFrom := strings.TrimSpace(c.Query("from"))
	rawTo := strings.TrimSpace(c.Query("to"))
	hasFrom := rawFrom != ""
	hasTo := rawTo != ""
	if hasFrom {
		d, ok := parseDay(rawFrom)
		if !ok {
			fail(c, http.StatusBadRequest, "invalid from date (expected YYYY-MM-DD)")
			return time.Time{}, time.Time{}, false
		}
		from = d
	}
	if hasTo {
		d, ok := parseDay(rawTo)
		if !ok {
			fail(c, http.StatusBadRequest, "invalid to date (expected YYYY-MM-DD)")
			return time.Time{}, time.Time{}, false
		}
		// to 是含当天的截止日：右开区间取 to 的次日 00:00
		to = d.AddDate(0, 0, 1)
		if !hasFrom {
			from = d
		}
	} else if hasFrom {
		to = from.AddDate(0, 0, 1)
	}
	if !to.After(from) {
		fail(c, http.StatusBadRequest, "invalid date range: to must be on or after from")
		return time.Time{}, time.Time{}, false
	}
	if to.Sub(from) > store.MaxReportRange {
		fail(c, http.StatusBadRequest, "date range exceeds maximum 90 days")
		return time.Time{}, time.Time{}, false
	}
	return from, to, true
}

// ReportsOverview handles GET /api/v1/cc/reports/overview.
func (s *Server) ReportsOverview(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	from, to, valid := parseReportDateRange(c, 1)
	if !valid {
		return
	}
	report, err := s.Store.ReportOverview(c.Request.Context(), agent.TenantID, from, to)
	if err != nil {
		if errors.Is(err, store.ErrInvalidReportRange) {
			fail(c, http.StatusBadRequest, err.Error())
			return
		}
		fail(c, http.StatusInternalServerError, "build report failed")
		return
	}
	ok(c, report)
}

// ReportsQuality handles GET /api/v1/cc/reports/quality?from=YYYY-MM-DD&to=YYYY-MM-DD
// （默认最近 7 天，最大跨度 90 天，按中继网关聚合通话质量指标）。
func (s *Server) ReportsQuality(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	from, to, valid := parseReportDateRange(c, 7)
	if !valid {
		return
	}
	report, err := s.Store.ReportQuality(c.Request.Context(), agent.TenantID, from, to)
	if err != nil {
		if errors.Is(err, store.ErrInvalidReportRange) {
			fail(c, http.StatusBadRequest, err.Error())
			return
		}
		fail(c, http.StatusInternalServerError, "build quality report failed")
		return
	}
	ok(c, report)
}
