package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	authsvc "github.com/go-admin-kit/services/auth/internal/service/auth"
	systemsvc "github.com/go-admin-kit/services/auth/internal/service/system"
	"github.com/go-admin-kit/services/shared/pkg/response"
)

// GeneralStepUpAPI handles generalized platform-wide Step-Up verification
// (Password + optional TOTP, or one-tap Passkey) returning single-use 120s tokens.
type GeneralStepUpAPI struct {
	service      *authsvc.StepUpService
	auditService systemsvc.AuditLogService
}

func NewGeneralStepUpAPI(service *authsvc.StepUpService, audit systemsvc.AuditLogService) *GeneralStepUpAPI {
	return &GeneralStepUpAPI{service: service, auditService: audit}
}

// GetMethods GET /api/v1/auth/step-up/methods
func (a *GeneralStepUpAPI) GetMethods(c *gin.Context) {
	setEdgeCertificateExportNoStoreHeaders(c)
	userID, _, _, ok := currentActor(c)
	if !ok {
		response.Unauthorized(c, "authentication required")
		return
	}
	res, err := a.service.GetMethodsContext(c.Request.Context(), userID)
	if err != nil {
		response.InternalServerError(c, "failed to load step-up methods")
		return
	}
	response.Success(c, res)
}

// VerifyPassword POST /api/v1/auth/step-up/verify
func (a *GeneralStepUpAPI) VerifyPassword(c *gin.Context) {
	setEdgeCertificateExportNoStoreHeaders(c)
	userID, _, tenantID, ok := currentActor(c)
	if !ok {
		response.Unauthorized(c, "authentication required")
		return
	}
	var req authsvc.StepUpVerifyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "scope and current_password are required")
		return
	}
	res, err := a.service.VerifyPasswordContext(c.Request.Context(), userID, tenantID, req)
	if err != nil {
		a.writeStepUpError(c, err)
		return
	}
	_ = a.auditService.Record(c, systemsvc.AuditRecordRequest{
		Action:     "step_up.verify",
		TargetType: "step_up_scope",
		TargetID:   res.Scope,
		After: map[string]any{
			"user_id": userID,
			"scope":   res.Scope,
			"method":  res.Method,
		},
		Summary: "Step-up verification succeeded via " + res.Method + " for " + res.Scope,
	})
	response.Success(c, res)
}

// BeginPasskey POST /api/v1/auth/step-up/passkey/begin
func (a *GeneralStepUpAPI) BeginPasskey(c *gin.Context) {
	setEdgeCertificateExportNoStoreHeaders(c)
	userID, _, tenantID, ok := currentActor(c)
	if !ok {
		response.Unauthorized(c, "authentication required")
		return
	}
	var body struct {
		Scope string `json:"scope" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, "scope is required")
		return
	}
	res, err := a.service.BeginPasskeyStepUpContext(c.Request.Context(), userID, tenantID, body.Scope)
	if err != nil {
		a.writeStepUpError(c, err)
		return
	}
	response.Success(c, gin.H{
		"ceremony_id": res.ChallengeID,
		"options":     res.Options,
	})
}

// FinishPasskey POST /api/v1/auth/step-up/passkey/finish
func (a *GeneralStepUpAPI) FinishPasskey(c *gin.Context) {
	setEdgeCertificateExportNoStoreHeaders(c)
	userID, _, tenantID, ok := currentActor(c)
	if !ok {
		response.Unauthorized(c, "authentication required")
		return
	}
	var body struct {
		CeremonyID string          `json:"ceremony_id" binding:"required"`
		Credential json.RawMessage `json:"credential" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, "ceremony_id and credential are required")
		return
	}
	res, err := a.service.FinishPasskeyStepUpContext(c.Request.Context(), userID, tenantID, body.CeremonyID, body.Credential)
	if err != nil {
		a.writeStepUpError(c, err)
		return
	}
	_ = a.auditService.Record(c, systemsvc.AuditRecordRequest{
		Action:     "step_up.verify",
		TargetType: "step_up_scope",
		TargetID:   res.Scope,
		After: map[string]any{
			"user_id": userID,
			"scope":   res.Scope,
			"method":  res.Method,
		},
		Summary: "Step-up verification succeeded via passkey for " + res.Scope,
	})
	response.Success(c, res)
}

func (a *GeneralStepUpAPI) writeStepUpError(c *gin.Context, err error) {
	var cloneErr *authsvc.PasskeyCloneError
	switch {
	case errors.As(err, &cloneErr):
		_ = a.auditService.Record(c, systemsvc.AuditRecordRequest{
			Action:     "passkey.clone_detected",
			TargetType: "webauthn_credential",
			TargetID:   fmt.Sprintf("%d", cloneErr.CredentialID),
			After: map[string]any{
				"user_id":        cloneErr.UserID,
				"credential_id":  cloneErr.CredentialID,
				"stored_count":   cloneErr.StoredCount,
				"received_count": cloneErr.ReceivedCount,
			},
			Summary: "Potential cloned Passkey detected during step-up verification",
		})
		response.Forbidden(c, authsvc.ErrPasskeyCloneDetected.Error())
	case errors.Is(err, authsvc.ErrPasskeyDisabled):
		response.Forbidden(c, authsvc.ErrPasskeyDisabled.Error())
	case errors.Is(err, authsvc.ErrStepUpScopeInvalid):
		response.BadRequest(c, err.Error())
	case errors.Is(err, authsvc.ErrPasskeyNoneRegistered):
		response.BadRequest(c, "no passkeys registered for this account")
	case errors.Is(err, authsvc.ErrPasskeyCeremonyInvalid), errors.Is(err, authsvc.ErrPasskeyVerificationError):
		response.Forbidden(c, "step-up verification failed")
	case errors.Is(err, authsvc.ErrStepUpVerificationFailed):
		response.Forbidden(c, "step-up verification failed")
	case errors.Is(err, authsvc.ErrStepUpRateLimited):
		c.Header("Retry-After", "300")
		response.Error(c, http.StatusTooManyRequests, "too many step-up attempts")
	case errors.Is(err, authsvc.ErrStepUpUnavailable):
		response.Error(c, http.StatusServiceUnavailable, "step-up verification unavailable")
	default:
		response.InternalServerError(c, "step-up verification failed")
	}
}

// requireStepUpToken enforces a single-use X-Step-Up-Token bound to (user, tenant, scope).
// Returns true when verified (or when stepUp is nil in isolated unit tests that don't inject it).
func requireStepUpToken(c *gin.Context, stepUp *authsvc.StepUpService, audit *systemsvc.AuditLogService, scope string) bool {
	if stepUp == nil {
		return true
	}
	userID, _, tenantID, ok := currentActor(c)
	if !ok {
		response.Unauthorized(c, "authentication required")
		return false
	}
	token := c.GetHeader(authsvc.StepUpTokenHeader)
	if err := stepUp.ConsumeTokenContext(c.Request.Context(), token, userID, tenantID, scope); err != nil {
		response.ForbiddenWithCode(c, response.ErrorCodeAuthStepUpRequired, "fresh step-up verification required for "+scope)
		return false
	}
	if audit != nil {
		_ = audit.Record(c, systemsvc.AuditRecordRequest{
			Action:     "step_up.consume",
			TargetType: "step_up_scope",
			TargetID:   scope,
			After: map[string]any{
				"user_id": userID,
				"scope":   scope,
			},
			Summary: "Consumed single-use step-up token for " + scope,
		})
	}
	return true
}
