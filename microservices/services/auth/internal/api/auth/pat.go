package auth

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	authsvc "github.com/go-admin-kit/services/auth/internal/service/auth"
	systemsvc "github.com/go-admin-kit/services/auth/internal/service/system"
	"github.com/go-admin-kit/services/shared/pkg/response"
)

// PATAPI manages user-scoped Personal Access Tokens (`gf_pat_*`).
type PATAPI struct {
	service       *authsvc.PATService
	auditService  *systemsvc.AuditLogService
	stepUpService *authsvc.StepUpService
}

func NewPATAPI(service *authsvc.PATService) *PATAPI {
	return &PATAPI{service: service}
}

// WithStepUpService enforces fresh Step-Up verification when creating privileged PATs.
func (a *PATAPI) WithStepUpService(svc *authsvc.StepUpService) *PATAPI {
	if a != nil {
		a.stepUpService = svc
	}
	return a
}

// WithAuditService attaches an audit log service for PAT create/revoke events.
func (a *PATAPI) WithAuditService(audit systemsvc.AuditLogService) *PATAPI {
	if a != nil {
		a.auditService = &audit
	}
	return a
}

func (a *PATAPI) recordAudit(c *gin.Context, action, targetID, summary string, after map[string]any) {
	if a == nil || a.auditService == nil {
		return
	}
	_ = a.auditService.Record(c, systemsvc.AuditRecordRequest{
		Action:     action,
		TargetType: "personal_access_token",
		TargetID:   targetID,
		After:      after,
		Summary:    summary,
	})
}

func (a *PATAPI) List(c *gin.Context) {
	userID, tenantID, ok := currentUserAndTenant(c)
	if !ok {
		return
	}
	list, err := a.service.ListContext(c.Request.Context(), tenantID, userID)
	if err != nil {
		response.InternalServerError(c, "failed to list personal access tokens")
		return
	}
	response.Success(c, gin.H{"list": list})
}

func (a *PATAPI) Create(c *gin.Context) {
	userID, tenantID, ok := currentUserAndTenant(c)
	if !ok {
		return
	}
	var req authsvc.CreatePATRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid token creation request")
		return
	}
	req.Scopes = authsvc.NormalizePATScopes(req.Scopes)
	if authsvc.IsPrivilegedPATScopes(req.Scopes) {
		if !requireStepUpToken(c, a.stepUpService, a.auditService, authsvc.StepUpScopePATCreatePrivileged) {
			return
		}
	}
	res, err := a.service.CreateContext(c.Request.Context(), tenantID, userID, req)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	a.recordAudit(c, "pat.create", strconv.FormatUint(res.Token.ID, 10), "Created personal access token "+res.Token.Name, map[string]any{
		"id":           res.Token.ID,
		"user_id":      userID,
		"tenant_id":    tenantID,
		"name":         res.Token.Name,
		"token_prefix": res.Token.TokenPrefix,
		"scopes":       res.Token.Scopes,
		"expires_at":   res.Token.ExpiresAt,
	})
	response.SuccessWithMessage(c, "personal access token created", res)
}

func (a *PATAPI) Revoke(c *gin.Context) {
	userID, tenantID, ok := currentUserAndTenant(c)
	if !ok {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "invalid token id")
		return
	}
	if err := a.service.RevokeContext(c.Request.Context(), tenantID, userID, id); err != nil {
		if errors.Is(err, authsvc.ErrPATNotFound) {
			response.NotFound(c, "personal access token not found")
			return
		}
		response.InternalServerError(c, "failed to revoke personal access token")
		return
	}
	a.recordAudit(c, "pat.revoke", strconv.FormatUint(id, 10), "Revoked personal access token", map[string]any{
		"id":        id,
		"user_id":   userID,
		"tenant_id": tenantID,
		"revoked":   true,
	})
	response.SuccessWithMessage(c, "personal access token revoked", gin.H{"revoked": true})
}

func currentUserAndTenant(c *gin.Context) (uint, uint, bool) {
	uidVal, exists := c.Get("user_id")
	if !exists {
		response.Unauthorized(c, "unauthorized")
		return 0, 0, false
	}
	userID, ok := uidVal.(uint)
	if !ok || userID == 0 {
		response.Unauthorized(c, "unauthorized")
		return 0, 0, false
	}
	tenantID := uint(1)
	if tidVal, ok := c.Get("tenant_id"); ok {
		if tid, ok := tidVal.(uint); ok && tid > 0 {
			tenantID = tid
		}
	}
	return userID, tenantID, true
}
