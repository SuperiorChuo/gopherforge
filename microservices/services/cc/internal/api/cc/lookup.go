package api

// 号码识客聚合（坐席工作台来电弹屏）：把 cc 侧联系人备注与近 5 通历史合到一起返回。

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
)

// lookupContact 是识客卡里的联系人备注块（cc_contacts 命中）。
type lookupContact struct {
	Name   string `json:"name"`
	Remark string `json:"remark"`
}

// lookupRecentCall 是近 5 通历史的精简行（时间/方向/时长/坐席）。
type lookupRecentCall struct {
	CallID      string `json:"call_id"`
	Direction   string `json:"direction"`
	Status      string `json:"status"`
	DurationSec int    `json:"duration_sec"`
	AgentExt    string `json:"agent_ext"`
	StartedAt   string `json:"started_at,omitempty"`
}

// Lookup handles GET /api/v1/cc/lookup?number= — 聚合识客。
func (s *Server) Lookup(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	number := c.Query("number")
	if number == "" {
		fail(c, http.StatusBadRequest, "number is required")
		return
	}
	ctx := c.Request.Context()

	// 1) cc 联系人备注名与备注（LookupContact 已按号码归一）
	var contact *lookupContact
	if cRow, err := s.Store.LookupContact(ctx, agent.TenantID, number); err == nil && cRow != nil && (cRow.Name != "" || cRow.Remark != "") {
		contact = &lookupContact{Name: cRow.Name, Remark: cRow.Remark}
	}

	// 2) 近 5 通历史（caller 或 callee 命中 number）
	calls, _, err := s.Store.ListCalls(ctx, store.ListCallsQuery{
		TenantID: agent.TenantID,
		Number:   number,
		Page:     1,
		PageSize: 5,
	})
	if err != nil {
		fail(c, http.StatusInternalServerError, "list recent calls failed")
		return
	}
	recent := make([]lookupRecentCall, 0, len(calls))
	for _, call := range calls {
		row := lookupRecentCall{
			CallID:      call.CallID,
			Direction:   call.Direction,
			Status:      call.Status,
			DurationSec: call.DurationSec,
			AgentExt:    call.AgentExt,
		}
		if call.StartedAt != nil {
			row.StartedAt = call.StartedAt.In(store.AsiaShanghai()).Format("2006-01-02 15:04:05")
		}
		recent = append(recent, row)
	}

	ok(c, gin.H{
		"number":       number,
		"contact":      contact,
		"recent_calls": recent,
	})
}
