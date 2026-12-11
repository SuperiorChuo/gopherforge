package auth

import (
	"errors"
	"fmt"
	"net/http"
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

// OTPAPI exposes Email/SMS OTP send, passwordless login, and password reset endpoints.
type OTPAPI struct {
	otpService        *authsvc.OTPService
	userService       authsvc.UserService
	onlineUserService onlineUserRecorder
	auditService      systemsvc.AuditLogService
	webauthnService   *authsvc.WebAuthnService
}

func (a *OTPAPI) WithWebAuthnService(svc *authsvc.WebAuthnService) *OTPAPI {
	if a != nil {
		a.webauthnService = svc
	}
	return a
}

func NewOTPAPI(
	otp *authsvc.OTPService,
	users authsvc.UserService,
	online onlineUserRecorder,
	audit systemsvc.AuditLogService,
) *OTPAPI {
	return &OTPAPI{
		otpService:        otp,
		userService:       users,
		onlineUserService: online,
		auditService:      audit,
	}
}

func (a *OTPAPI) writeOTPError(c *gin.Context, err error) {
	var valErr authsvc.OTPValidationError
	var cdErr authsvc.OTPCooldownError
	var pwdErr authsvc.PasswordValidationError
	switch {
	case errors.As(err, &cdErr):
		c.Header("Retry-After", fmt.Sprintf("%.0f", cdErr.RetryAfter.Seconds()))
		response.Error(c, http.StatusTooManyRequests, cdErr.Error())
	case errors.Is(err, authsvc.ErrOTPRateLimited):
		response.Error(c, http.StatusTooManyRequests, authsvc.ErrOTPRateLimited.Error())
	case errors.Is(err, authsvc.ErrOTPChannelNotConfigured):
		response.Error(c, http.StatusServiceUnavailable, authsvc.ErrOTPChannelNotConfigured.Error())
	case errors.Is(err, authsvc.ErrInvalidCaptcha):
		response.BadRequestWithCode(c, response.ErrorCodeAuthInvalidCaptcha, authsvc.ErrInvalidCaptcha.Error())
	case errors.Is(err, authsvc.ErrOTPInvalid):
		response.BadRequest(c, authsvc.ErrOTPInvalid.Error())
	case errors.Is(err, authsvc.ErrOTPAttemptsExceeded):
		response.Error(c, http.StatusTooManyRequests, authsvc.ErrOTPAttemptsExceeded.Error())
	case errors.Is(err, authsvc.ErrUserDisabled):
		response.Forbidden(c, "user account is disabled")
	case errors.Is(err, authsvc.ErrTenantDisabled):
		response.Forbidden(c, "tenant is disabled")
	case errors.As(err, &pwdErr):
		response.BadRequestWithCode(c, response.ErrorCodeAuthPasswordValidationFailed, pwdErr.Error())
	case errors.Is(err, authsvc.ErrPasswordRecentlyUsed):
		response.BadRequestWithCode(c, response.ErrorCodeAuthPasswordRecentlyUsed, authsvc.ErrPasswordRecentlyUsed.Error())
	case errors.As(err, &valErr):
		response.BadRequest(c, valErr.Message)
	default:
		response.InternalServerError(c, "OTP operation failed")
	}
}

// Send POST /api/v1/auth/otp/send
func (a *OTPAPI) Send(c *gin.Context) {
	var req authsvc.OTPSendRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "channel, purpose, and target are required")
		return
	}
	if strings.TrimSpace(req.TenantCode) == "" && req.TenantID == 0 {
		req.TenantCode = tenantCodeFromHost(c.Request.Host)
	}
	res, err := a.otpService.SendOTPContext(c.Request.Context(), c.ClientIP(), req)
	if err != nil {
		a.writeOTPError(c, err)
		return
	}
	response.SuccessWithMessage(c, "verification code sent if account is eligible", res)
}

// Login POST /api/v1/auth/otp/login
func (a *OTPAPI) Login(c *gin.Context) {
	var req authsvc.OTPLoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "channel, target, and code are required")
		return
	}
	if strings.TrimSpace(req.TenantCode) == "" && req.TenantID == 0 {
		req.TenantCode = tenantCodeFromHost(c.Request.Host)
	}

	resp, err := a.otpService.LoginWithOTPContext(c.Request.Context(), req)
	if err != nil {
		publishLoginFailed(c, req.Target, err.Error(), a.userService.ResolveTenantIDByCodeContext(c.Request.Context(), req.TenantCode))
		a.writeOTPError(c, err)
		return
	}

	if resp.RequiresTOTP {
		response.SuccessWithMessage(c, "totp verification required", LoginResponseData{
			RequiresTOTP:    true,
			TOTPChallengeID: resp.TOTPChallengeID,
			HasPasskey:      a.webauthnService != nil && a.webauthnService.HasPasskeysContext(c.Request.Context(), resp.User.ID),
		})
		return
	}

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

	publishLoginSuccess(c, resp.User.ID, resp.User.Username, events.LoginTypeOTP+":"+strings.ToLower(strings.TrimSpace(req.Channel)), resp.User.TenantID, deviceIDFromRequest(c, req.DeviceID))
	_ = a.auditService.Record(c, systemsvc.AuditRecordRequest{
		Action:     "auth.otp_login",
		TargetType: "user",
		TargetID:   fmt.Sprintf("%d", resp.User.ID),
		After: map[string]any{
			"channel":  strings.ToLower(strings.TrimSpace(req.Channel)),
			"username": resp.User.Username,
		},
		Summary: "Passwordless OTP login via " + strings.ToLower(strings.TrimSpace(req.Channel)),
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

// ResetPassword POST /api/v1/auth/otp/reset-password
func (a *OTPAPI) ResetPassword(c *gin.Context) {
	var req authsvc.OTPResetPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "channel, target, code, and new_password are required")
		return
	}
	if strings.TrimSpace(req.TenantCode) == "" && req.TenantID == 0 {
		req.TenantCode = tenantCodeFromHost(c.Request.Host)
	}
	user, err := a.otpService.ResetPasswordWithOTPContext(c.Request.Context(), req)
	if err != nil {
		a.writeOTPError(c, err)
		return
	}
	_ = a.auditService.Record(c, systemsvc.AuditRecordRequest{
		Action:     "user.otp_reset_password",
		TargetType: "user",
		TargetID:   fmt.Sprintf("%d", user.ID),
		After: map[string]any{
			"channel":  strings.ToLower(strings.TrimSpace(req.Channel)),
			"username": user.Username,
		},
		Summary: "Reset password via OTP (" + strings.ToLower(strings.TrimSpace(req.Channel)) + ")",
	})
	response.SuccessWithMessage(c, "password has been reset, please sign in", nil)
}
