package api

import (
	"crypto/subtle"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
)

// 来显归属：联系人库 CRUD（鉴权组）+ 开放 cid 反查端点（mod_cidlookup 直连，
// 裸文本返回，不走 envelope/ForwardAuth）。

// ListContacts handles GET /api/v1/cc/contacts.
func (s *Server) ListContacts(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	list, total, err := s.Store.ListContacts(c.Request.Context(), agent.TenantID, c.Query("q"), page, pageSize)
	if err != nil {
		fail(c, http.StatusInternalServerError, "list contacts failed")
		return
	}
	ok(c, gin.H{"list": list, "total": total, "page": page, "page_size": pageSize})
}

type contactReq struct {
	Number string `json:"number"`
	Name   string `json:"name"`
	Remark string `json:"remark"`
}

// UpsertContact handles POST /api/v1/cc/contacts — 话单页"备注姓名"按号码 upsert。
func (s *Server) UpsertContact(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	var req contactReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "number and name required")
		return
	}
	saved, err := s.Store.UpsertContact(c.Request.Context(), &store.Contact{
		TenantID: agent.TenantID,
		Number:   req.Number,
		Name:     req.Name,
		Remark:   req.Remark,
	})
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	ok(c, saved)
}

// DeleteContact handles DELETE /api/v1/cc/contacts/:number.
func (s *Server) DeleteContact(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	deleted, err := s.Store.DeleteContact(c.Request.Context(), agent.TenantID, c.Param("number"))
	if err != nil {
		fail(c, http.StatusInternalServerError, "delete contact failed")
		return
	}
	if !deleted {
		fail(c, http.StatusNotFound, "contact not found")
		return
	}
	ok(c, gin.H{"deleted": true})
}

// cidCredential 返回 /api/v1/cc/cid 的有效凭据：优先 CIDAuth，未配时回落 CDRAuth。
func (s *Server) cidCredential() string {
	if cred := strings.TrimSpace(s.CIDAuth); cred != "" {
		return cred
	}
	return strings.TrimSpace(s.CDRAuth)
}

func (s *Server) cidAuthorized(c *gin.Context, cred string) bool {
	if cred == "" {
		return !s.ProductionMode
	}
	want := []byte(cred)
	if user, pass, ok := c.Request.BasicAuth(); ok {
		if strings.Contains(cred, ":") {
			if subtle.ConstantTimeCompare([]byte(user+":"+pass), want) == 1 {
				return true
			}
		} else if subtle.ConstantTimeCompare([]byte(pass), want) == 1 {
			return true
		}
	}
	for _, candidate := range []string{
		bearer(c),
		strings.TrimSpace(c.GetHeader("X-CC-Token")),
		strings.TrimSpace(c.Query("token")),
	} {
		if candidate != "" && subtle.ConstantTimeCompare([]byte(candidate), want) == 1 {
			return true
		}
	}
	return false
}

// CidLookup handles GET /api/v1/cc/cid?number=... — mod_cidlookup 直连反查端点。
// ★ 返回契约：命中返回 200 + 纯文本客户名（非 JSON——mod_cidlookup 不解 JSON）；
// 未命中返回 404，模块不改名。鉴权优先走 CC_CID_AUTH（空时回落 CC_CDR_AUTH，
// 生产均空时 503 fail closed），支持 Basic / Bearer / X-CC-Token / ?token=。
// 租户归属优先按 ?ext= / ?callee= 反查 cc_agents，其次 ?tenant_id=，默认租户 1。
func (s *Server) CidLookup(c *gin.Context) {
	cred := s.cidCredential()
	if s.ProductionMode && cred == "" {
		c.String(http.StatusServiceUnavailable, "")
		return
	}
	if !s.cidAuthorized(c, cred) {
		c.String(http.StatusUnauthorized, "")
		return
	}
	ctx := c.Request.Context()
	tenantID := uint64(1)
	if ext := firstNonEmpty(strings.TrimSpace(c.Query("ext")), strings.TrimSpace(c.Query("callee"))); ext != "" {
		if bound, err := s.Store.GetAgentByExtensionAny(ctx, ext); err == nil && bound != nil {
			tenantID = bound.TenantID
		}
	} else if rawTID := strings.TrimSpace(c.Query("tenant_id")); rawTID != "" {
		if parsed, err := strconv.ParseUint(rawTID, 10, 64); err == nil && parsed > 0 {
			tenantID = parsed
		}
	}
	number := c.Query("number")
	name, err := s.Store.LookupContactName(ctx, tenantID, number)
	if err != nil {
		c.String(http.StatusInternalServerError, "")
		return
	}
	if name == "" {
		c.String(http.StatusNotFound, "")
		return
	}
	c.String(http.StatusOK, name)
}
