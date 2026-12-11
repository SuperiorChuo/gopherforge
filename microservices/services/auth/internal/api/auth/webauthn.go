package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/auth/internal/events"
	authsvc "github.com/go-admin-kit/services/auth/internal/service/auth"
	systemsvc "github.com/go-admin-kit/services/auth/internal/service/system"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	"github.com/go-admin-kit/services/shared/pkg/response"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
)

// WebAuthnAPI exposes Passkey registration, management, passwordless login, and hardware 2FA endpoints.
type WebAuthnAPI struct {
	webauthnService   *authsvc.WebAuthnService
	userService       authsvc.UserService
	onlineUserService onlineUserRecorder
	auditService      systemsvc.AuditLogService
}

func NewWebAuthnAPI(
	wa *authsvc.WebAuthnService,
	users authsvc.UserService,
	online onlineUserRecorder,
	audit systemsvc.AuditLogService,
) *WebAuthnAPI {
	return &WebAuthnAPI{
		webauthnService:   wa,
		userService:       users,
		onlineUserService: online,
		auditService:      audit,
	}
}

func (a *WebAuthnAPI) recordAudit(c *gin.Context, action, targetID, summary string, after map[string]any) {
	_ = a.auditService.Record(c, systemsvc.AuditRecordRequest{
		Action:     action,
		TargetType: "webauthn_credential",
		TargetID:   targetID,
		After:      after,
		Summary:    summary,
	})
}

func (a *WebAuthnAPI) writePasskeyError(c *gin.Context, err error) {
	var cloneErr *authsvc.PasskeyCloneError
	switch {
	case errors.As(err, &cloneErr):
		a.recordAudit(c, "passkey.clone_detected", fmt.Sprintf("%d", cloneErr.CredentialID),
			"Potential cloned Passkey detected (SignCount regression)", map[string]any{
				"user_id":         cloneErr.UserID,
				"credential_id":   cloneErr.CredentialID,
				"credential_name": cloneErr.CredentialName,
				"stored_count":    cloneErr.StoredCount,
				"received_count":  cloneErr.ReceivedCount,
			})
		response.Forbidden(c, authsvc.ErrPasskeyCloneDetected.Error())
	case errors.Is(err, authsvc.ErrPasskeyDisabled):
		response.Forbidden(c, authsvc.ErrPasskeyDisabled.Error())
	case errors.Is(err, authsvc.ErrPasskeyNotFound):
		response.NotFound(c, "passkey not found")
	case errors.Is(err, authsvc.ErrPasskeyNoneRegistered):
		response.BadRequest(c, "no passkeys registered for this account")
	case errors.Is(err, authsvc.ErrPasskeyCeremonyInvalid), errors.Is(err, authsvc.ErrTOTPChallengeInvalid):
		response.BadRequest(c, err.Error())
	case errors.Is(err, authsvc.ErrPasskeyValidation), errors.Is(err, authsvc.ErrPasskeyVerificationError):
		response.BadRequest(c, err.Error())
	case errors.Is(err, authsvc.ErrInvalidCredentials):
		response.Unauthorized(c, "invalid credentials")
	case errors.Is(err, authsvc.ErrUserDisabled):
		response.Forbidden(c, "user account is disabled")
	case errors.Is(err, authsvc.ErrTenantDisabled):
		response.Forbidden(c, "tenant is disabled")
	default:
		response.InternalServerError(c, "passkey operation failed")
	}
}

// ---------- Public Status ----------

// GetStatus GET /api/v1/auth/passkeys/status
func (a *WebAuthnAPI) GetStatus(c *gin.Context) {
	enabled := a.webauthnService != nil && a.webauthnService.IsEnabledContext(c.Request.Context())
	response.Success(c, gin.H{"enabled": enabled})
}

// ---------- Authenticated Passkey Management ----------

// BeginRegister POST /api/v1/auth/passkeys/register/begin
func (a *WebAuthnAPI) BeginRegister(c *gin.Context) {
	userID, _, tenantID, ok := currentActor(c)
	if !ok {
		response.Unauthorized(c, "login required")
		return
	}
	res, err := a.webauthnService.BeginRegistrationContext(c.Request.Context(), userID, tenantID)
	if err != nil {
		a.writePasskeyError(c, err)
		return
	}
	response.Success(c, res)
}

// FinishRegister POST /api/v1/auth/passkeys/register/finish
func (a *WebAuthnAPI) FinishRegister(c *gin.Context) {
	userID, _, tenantID, ok := currentActor(c)
	if !ok {
		response.Unauthorized(c, "login required")
		return
	}
	var body struct {
		ChallengeID string          `json:"challenge_id" binding:"required"`
		Name        string          `json:"name"`
		Credential  json.RawMessage `json:"credential" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, "challenge_id and credential are required")
		return
	}
	view, err := a.webauthnService.FinishRegistrationContext(c.Request.Context(), userID, tenantID, body.ChallengeID, body.Name, body.Credential)
	if err != nil {
		a.writePasskeyError(c, err)
		return
	}
	a.recordAudit(c, "passkey.register", fmt.Sprintf("%d", view.ID), "Registered Passkey "+view.Name, map[string]any{
		"user_id":         userID,
		"name":            view.Name,
		"aaguid":          view.AAGUID,
		"backup_eligible": view.BackupEligible,
	})
	response.SuccessWithMessage(c, "passkey registered", view)
}

// ListPasskeys GET /api/v1/auth/passkeys
func (a *WebAuthnAPI) ListPasskeys(c *gin.Context) {
	userID, _, _, ok := currentActor(c)
	if !ok {
		response.Unauthorized(c, "login required")
		return
	}
	list, err := a.webauthnService.ListPasskeysContext(c.Request.Context(), userID)
	if err != nil {
		response.InternalServerError(c, "failed to load passkeys")
		return
	}
	response.Success(c, gin.H{"list": list})
}

// RenamePasskey PATCH /api/v1/auth/passkeys/:id
func (a *WebAuthnAPI) RenamePasskey(c *gin.Context) {
	userID, _, _, ok := currentActor(c)
	if !ok {
		response.Unauthorized(c, "login required")
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "invalid passkey id")
		return
	}
	var body struct {
		Name string `json:"name" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, "name is required")
		return
	}
	if err := a.webauthnService.RenamePasskeyContext(c.Request.Context(), userID, uint(id), body.Name); err != nil {
		a.writePasskeyError(c, err)
		return
	}
	a.recordAudit(c, "passkey.rename", strconv.FormatUint(id, 10), "Renamed Passkey to "+strings.TrimSpace(body.Name), map[string]any{
		"user_id": userID,
		"name":    strings.TrimSpace(body.Name),
	})
	response.SuccessWithMessage(c, "passkey renamed", gin.H{"id": id, "name": strings.TrimSpace(body.Name)})
}

// DeletePasskey DELETE /api/v1/auth/passkeys/:id
func (a *WebAuthnAPI) DeletePasskey(c *gin.Context) {
	userID, _, _, ok := currentActor(c)
	if !ok {
		response.Unauthorized(c, "login required")
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "invalid passkey id")
		return
	}
	if err := a.webauthnService.DeletePasskeyContext(c.Request.Context(), userID, uint(id)); err != nil {
		a.writePasskeyError(c, err)
		return
	}
	a.recordAudit(c, "passkey.delete", strconv.FormatUint(id, 10), "Deleted Passkey", map[string]any{
		"user_id": userID,
	})
	response.SuccessWithMessage(c, "passkey deleted", gin.H{"deleted": true})
}

// ---------- Public Passwordless Passkey Login ----------

// BeginLogin POST /api/v1/auth/passkeys/login/begin
func (a *WebAuthnAPI) BeginLogin(c *gin.Context) {
	var body struct {
		Username   string `json:"username"`
		TenantCode string `json:"tenant_code"`
	}
	_ = c.ShouldBindJSON(&body) // optional body for discoverable login
	if strings.TrimSpace(body.TenantCode) == "" {
		body.TenantCode = tenantCodeFromHost(c.Request.Host)
	}
	res, err := a.webauthnService.BeginLoginContext(c.Request.Context(), body.Username, body.TenantCode)
	if err != nil {
		a.writePasskeyError(c, err)
		return
	}
	response.Success(c, res)
}

// FinishLogin POST /api/v1/auth/passkeys/login/finish
func (a *WebAuthnAPI) FinishLogin(c *gin.Context) {
	var body struct {
		ChallengeID string          `json:"challenge_id" binding:"required"`
		Credential  json.RawMessage `json:"credential" binding:"required"`
		DeviceID    string          `json:"device_id,omitempty"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, "challenge_id and credential are required")
		return
	}
	resp, cred, err := a.webauthnService.FinishLoginContext(c.Request.Context(), body.ChallengeID, body.Credential)
	if err != nil {
		publishLoginFailed(c, "passkey", err.Error(), 1)
		a.writePasskeyError(c, err)
		return
	}
	a.completePasskeyLoginResponse(c, resp, cred.ID, events.LoginTypePasskey, deviceIDFromRequest(c, body.DeviceID))
}

// ---------- Public Passkey Hardware 2FA ----------

// Begin2FA POST /api/v1/auth/passkeys/2fa/begin
func (a *WebAuthnAPI) Begin2FA(c *gin.Context) {
	var body struct {
		ChallengeID string `json:"challenge_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, "challenge_id is required")
		return
	}
	res, err := a.webauthnService.Begin2FAContext(c.Request.Context(), body.ChallengeID)
	if err != nil {
		a.writePasskeyError(c, err)
		return
	}
	response.Success(c, gin.H{
		"ceremony_id": res.ChallengeID,
		"options":     res.Options,
	})
}

// Finish2FA POST /api/v1/auth/passkeys/2fa/finish
func (a *WebAuthnAPI) Finish2FA(c *gin.Context) {
	var body struct {
		CeremonyID string          `json:"ceremony_id" binding:"required"`
		Credential json.RawMessage `json:"credential" binding:"required"`
		DeviceID   string          `json:"device_id,omitempty"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, "ceremony_id and credential are required")
		return
	}
	resp, cred, err := a.webauthnService.Finish2FAContext(c.Request.Context(), body.CeremonyID, body.Credential)
	if err != nil {
		publishLoginFailed(c, "passkey:2fa", err.Error(), 1)
		a.writePasskeyError(c, err)
		return
	}
	a.completePasskeyLoginResponse(c, resp, cred.ID, events.LoginTypePasskey2FA, deviceIDFromRequest(c, body.DeviceID))
}

func (a *WebAuthnAPI) completePasskeyLoginResponse(c *gin.Context, resp *authsvc.LoginResponse, credID uint, loginType, deviceID string) {
	if a.onlineUserService != nil {
		if claims, parseErr := jwt.ParseTokenContext(c.Request.Context(), resp.AccessToken); parseErr == nil && claims.ExpiresAt != nil && claims.ID != "" {
			browser, osName := systemsvc.ParseUserAgent(c.GetHeader("User-Agent"))
			ttl := time.Until(claims.ExpiresAt.Time)
			if ttl <= 0 {
				ttl = time.Hour
			}
			_ = a.onlineUserService.SetOnlineUserContext(c.Request.Context(), systemsvc.OnlineUser{
				TenantID:             jwt.NormalizeTenantID(resp.User.TenantID),
				UserID:               resp.User.ID,
				Username:             resp.User.Username,
				Nickname:             resp.User.Nickname,
				IP:                   c.ClientIP(),
				Browser:              browser,
				OS:                   osName,
				LoginTime:            time.Now(),
				TokenID:              claims.ID,
				FamilyID:             claims.FamilyID,
				AccessTokenExpiresAt: claims.ExpiresAt.Time,
			}, ttl)
		}
	}
	publishLoginSuccess(c, resp.User.ID, resp.User.Username, loginType, resp.User.TenantID, deviceID)
	a.recordAudit(c, "auth.passkey_login", fmt.Sprintf("%d", credID), "Passkey authentication ("+loginType+")", map[string]any{
		"user_id":       resp.User.ID,
		"username":      resp.User.Username,
		"credential_id": credID,
		"login_type":    loginType,
	})

	permissions := a.userService.GetUserPermissions(&resp.User)
	loginResp := LoginResponseData{
		User:         ConvertUserToResponse(&resp.User, permissions),
		AccessToken:  resp.AccessToken,
		RefreshToken: resp.RefreshToken,
	}
	targetUserID := resp.User.ID
	response.SuccessWithMessageMasked(c, "login success", loginResp, sharedapi.ShouldMask(resp.User.ID, &targetUserID, nil))
}

// Keep http import referenced for future status mappings.
var _ = http.StatusOK
