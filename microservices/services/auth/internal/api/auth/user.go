package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
	"github.com/go-admin-kit/services/auth/internal/events"
	"github.com/go-admin-kit/services/auth/internal/middleware"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	"github.com/go-admin-kit/services/auth/internal/pkg/runtimeconfig"
	"github.com/go-admin-kit/services/auth/internal/service/auth"
	"github.com/go-admin-kit/services/auth/internal/service/system"
	"github.com/go-admin-kit/services/shared/pkg/consoleauth"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	"github.com/go-admin-kit/services/shared/pkg/response"
)

// UserAPI handles user authentication endpoints.
type UserAPI struct {
	userService           auth.UserService
	consoleRouteService   auth.ConsoleRouteService
	consoleSessionService auth.ConsoleSessionService
	onlineUserService     onlineUserRecorder
	auditService          system.AuditLogService
	stepUpService         *auth.StepUpService
	webauthnService       *auth.WebAuthnService
}

// WithStepUpService attaches generalized Step-Up verification for sensitive account operations.
func (a *UserAPI) WithStepUpService(svc *auth.StepUpService) *UserAPI {
	if a != nil {
		a.stepUpService = svc
	}
	return a
}

// WithWebAuthnService attaches Passkey lookup so 2FA login responses can advertise hardware 2FA.
func (a *UserAPI) WithWebAuthnService(svc *auth.WebAuthnService) *UserAPI {
	if a != nil {
		a.webauthnService = svc
	}
	return a
}

const invalidRequestBodyMessage = "invalid request body"
const onlineUserWriteTimeout = 3 * time.Second

type onlineUserRecorder interface {
	SetOnlineUserContext(ctx context.Context, user system.OnlineUser, expiration time.Duration) error
	RemoveOnlineUserContext(ctx context.Context, tokenID string) error
}

// NewUserAPI creates a UserAPI instance.
func NewUserAPI() *UserAPI {
	return &UserAPI{
		userService:           auth.UserService{},
		consoleRouteService:   auth.ConsoleRouteService{},
		consoleSessionService: auth.ConsoleSessionService{},
		onlineUserService:     &system.OnlineUserService{},
		auditService:          system.AuditLogService{},
	}
}

// NewUserAPIWithServices creates a UserAPI instance from injected services.
func NewUserAPIWithServices(
	userService auth.UserService,
	consoleRouteService auth.ConsoleRouteService,
	consoleSessionService auth.ConsoleSessionService,
	onlineUserService onlineUserRecorder,
	auditService system.AuditLogService,
) *UserAPI {
	return &UserAPI{
		userService:           userService,
		consoleRouteService:   consoleRouteService,
		consoleSessionService: consoleSessionService,
		onlineUserService:     onlineUserService,
		auditService:          auditService,
	}
}

// Login authenticates a user.
func (a *UserAPI) Login(c *gin.Context) {
	var req auth.LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, invalidRequestBodyMessage)
		return
	}
	// M4: resolve tenant from body, then Host subdomain (acme.example.com → acme).
	if strings.TrimSpace(req.TenantCode) == "" {
		req.TenantCode = tenantCodeFromHost(c.Request.Host)
	}

	policy := runtimeconfig.DefaultSecurityPolicyReader().SecurityPolicy(c.Request.Context())
	loginLimitCfg := middleware.LoginLimitConfigFromPolicy(policy)
	loginIdentifier := middleware.LoginIdentifier(req.Username, c.ClientIP())
	if policy.LoginLimitEnabled {
		if locked, ttl := middleware.IsLoginLockedContext(c.Request.Context(), loginIdentifier, loginLimitCfg); locked {
			response.Error(c, 429, "too many failed login attempts, please try again later")
			c.Header("Retry-After", fmt.Sprintf("%.0f", ttl.Seconds()))
			return
		}
		// Coarse IP-wide shield: an IP failing logins across many accounts gets
		// a temporary block (independent of the per-account lock above).
		if middleware.IsIPBlockedContext(c.Request.Context(), c.ClientIP()) {
			response.Error(c, 429, "too many failed login attempts from this network, please try again later")
			return
		}
	}

	resp, err := a.userService.LoginContext(c.Request.Context(), req)
	if err != nil {
		if policy.LoginLimitEnabled {
			middleware.RecordLoginFailureContext(c.Request.Context(), loginIdentifier, c.ClientIP(), loginLimitCfg)
		}
		// Attribute the failure to the tenant the caller targeted (body or
		// host slug), not a hardcoded default.
		publishLoginFailed(c, req.Username, err.Error(), a.userService.ResolveTenantIDByCodeContext(c.Request.Context(), req.TenantCode))
		writeAuthServiceError(c, "login failed", err)
		return
	}
	if policy.LoginLimitEnabled {
		middleware.ClearLoginLimitContext(c.Request.Context(), loginIdentifier, loginLimitCfg)
	}

	// Extract permission codes for the frontend session payload.
	permissions := a.userService.GetUserPermissions(&resp.User)
	if resp.RequiresTOTP {
		loginResp := LoginResponseData{
			RequiresTOTP:    true,
			TOTPChallengeID: resp.TOTPChallengeID,
			HasPasskey:      a.webauthnService != nil && a.webauthnService.HasPasskeysContext(c.Request.Context(), resp.User.ID),
		}
		response.SuccessWithMessage(c, "totp verification required", loginResp)
		return
	}

	// Record the online user in Redis.
	tokenID := ""
	familyID := ""
	browser, os := system.ParseUserAgent(c.GetHeader("User-Agent"))
	tokenTTL := time.Hour
	var accessTokenExpiresAt time.Time
	if claims, err := jwt.ParseTokenContext(c.Request.Context(), resp.AccessToken); err == nil && claims.ExpiresAt != nil {
		tokenID = claims.ID
		familyID = claims.FamilyID
		accessTokenExpiresAt = claims.ExpiresAt.Time
		if ttl := time.Until(accessTokenExpiresAt); ttl > 0 {
			tokenTTL = ttl
		}
	}

	onlineUser := system.OnlineUser{
		TenantID:             jwt.NormalizeTenantID(resp.User.TenantID),
		UserID:               resp.User.ID,
		Username:             resp.User.Username,
		Nickname:             resp.User.Nickname,
		IP:                   c.ClientIP(),
		Location:             "",
		Browser:              browser,
		OS:                   os,
		LoginTime:            time.Now(),
		TokenID:              tokenID,
		FamilyID:             familyID,
		AccessTokenExpiresAt: accessTokenExpiresAt,
	}
	// Write asynchronously so the login response is not blocked.
	if tokenID != "" {
		a.recordOnlineUserAsync(c.Request.Context(), onlineUser, tokenTTL)
	}

	// Build the response payload.
	loginResp := LoginResponseData{
		User:            ConvertUserToResponse(&resp.User, permissions),
		AccessToken:     resp.AccessToken,
		RefreshToken:    resp.RefreshToken,
		RequiresTOTP:    resp.RequiresTOTP,
		TOTPChallengeID: resp.TOTPChallengeID,
	}

	publishLoginSuccess(c, resp.User.ID, resp.User.Username, events.LoginTypeAccount, resp.User.TenantID, deviceIDFromRequest(c, req.DeviceID))

	targetUserID := resp.User.ID
	response.SuccessWithMessageMasked(c, "login success", loginResp, sharedapi.ShouldMask(resp.User.ID, &targetUserID, nil))
}

// VerifyTOTPLogin completes a two-factor login challenge.
func (a *UserAPI) VerifyTOTPLogin(c *gin.Context) {
	var req auth.VerifyTOTPLoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, invalidRequestBodyMessage)
		return
	}

	policy := runtimeconfig.DefaultSecurityPolicyReader().SecurityPolicy(c.Request.Context())
	loginLimitCfg := middleware.LoginLimitConfigFromPolicy(policy)
	loginLimitCfg.KeyPrefix = "totp_login_limit"
	loginIdentifier := totpLoginIdentifier(req.ChallengeID, c.ClientIP())
	if policy.LoginLimitEnabled {
		if locked, ttl := middleware.IsLoginLockedContext(c.Request.Context(), loginIdentifier, loginLimitCfg); locked {
			response.Error(c, 429, "too many failed two-factor verification attempts, please try again later")
			c.Header("Retry-After", fmt.Sprintf("%.0f", ttl.Seconds()))
			return
		}
	}

	resp, err := a.userService.VerifyTOTPLoginContext(c.Request.Context(), req)
	if err != nil {
		if policy.LoginLimitEnabled {
			middleware.RecordLoginFailureContext(c.Request.Context(), loginIdentifier, c.ClientIP(), loginLimitCfg)
		}
		publishLoginFailed(c, consoleTOTPChallengeUsername(req.ChallengeID), err.Error(), consoleTOTPChallengeTenantID(req.ChallengeID))
		writeAuthServiceError(c, "failed to verify totp login", err)
		return
	}
	if policy.LoginLimitEnabled {
		middleware.ClearLoginLimitContext(c.Request.Context(), loginIdentifier, loginLimitCfg)
	}

	publishLoginSuccess(c, resp.User.ID, resp.User.Username, events.LoginTypeTOTP, resp.User.TenantID, c.GetHeader("X-Device-ID"))

	permissions := a.userService.GetUserPermissions(&resp.User)
	loginResp := LoginResponseData{
		User:         ConvertUserToResponse(&resp.User, permissions),
		AccessToken:  resp.AccessToken,
		RefreshToken: resp.RefreshToken,
	}
	targetUserID := resp.User.ID
	response.SuccessWithMessageMasked(c, "login success", loginResp, sharedapi.ShouldMask(resp.User.ID, &targetUserID, nil))
}

func totpLoginIdentifier(challengeID, ip string) string {
	challengeID = strings.TrimSpace(challengeID)
	if claims, err := jwt.ParseTOTPChallenge(challengeID); err == nil && claims.UserID != 0 {
		return middleware.LoginIdentifier(fmt.Sprintf("totp:%d", claims.UserID), ip)
	}
	sum := sha256.Sum256([]byte(challengeID))
	return middleware.LoginIdentifier("totp:"+hex.EncodeToString(sum[:]), ip)
}

// Register creates a new user account.
func (a *UserAPI) Register(c *gin.Context) {
	var req auth.RegisterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, invalidRequestBodyMessage)
		return
	}

	user, err := a.userService.RegisterContext(c.Request.Context(), req)
	if err != nil {
		writeAuthServiceError(c, "failed to register user", err)
		return
	}

	response.SuccessWithMessage(c, "register success", user)
}

// GetCurrentUser returns the authenticated user's profile.
func (a *UserAPI) GetCurrentUser(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		response.Unauthorized(c, "user not found in context")
		return
	}

	// Load the user with roles and permissions.
	user, err := a.userService.GetUserWithRolesAndPermissionsContext(c.Request.Context(), userID.(uint))
	if err != nil {
		internalServerError(c, "failed to get current user", err)
		return
	}

	// Extract permission codes.
	permissions := a.userService.GetUserPermissions(user)

	// Build the response DTO.
	userResp := ConvertUserToResponse(user, permissions)

	targetUserID := user.ID
	response.SuccessMasked(c, userResp, sharedapi.ShouldMask(userID.(uint), &targetUserID, nil))
}

// UpdateProfile updates the authenticated user's profile.
func (a *UserAPI) UpdateProfile(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		response.Unauthorized(c, "user not found in context")
		return
	}

	var req auth.UpdateProfileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, invalidRequestBodyMessage)
		return
	}

	user, err := a.userService.UpdateProfileContext(c.Request.Context(), userID.(uint), req)
	if err != nil {
		var validationErr auth.ProfileValidationError
		switch {
		case errors.As(err, &validationErr):
			response.BadRequest(c, validationErr.Error())
		case errors.Is(err, auth.ErrEmailAlreadyExists):
			response.Error(c, http.StatusConflict, auth.ErrEmailAlreadyExists.Error())
		case errors.Is(err, auth.ErrPhoneAlreadyExists):
			response.Error(c, http.StatusConflict, auth.ErrPhoneAlreadyExists.Error())
		case errors.Is(err, auth.ErrUserNotFound):
			response.NotFound(c, auth.ErrUserNotFound.Error())
		default:
			internalServerError(c, "failed to update profile", err)
		}
		return
	}

	permissions := a.userService.GetUserPermissions(user)
	targetUserID := user.ID
	response.SuccessMasked(c, ConvertUserToResponse(user, permissions), sharedapi.ShouldMask(userID.(uint), &targetUserID, nil))
}

// RefreshToken refreshes the access token and rotates the refresh token.
func (a *UserAPI) RefreshToken(c *gin.Context) {
	var req struct {
		RefreshToken string `json:"refresh_token" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, invalidRequestBodyMessage)
		return
	}

	claims, err := jwt.ParseRefreshClaimsContext(c.Request.Context(), req.RefreshToken)
	if err != nil {
		if errors.Is(err, jwt.ErrRevokedToken) {
			if replayedClaims, replayed := jwt.RevokeRefreshFamilyOnReplayContext(c.Request.Context(), req.RefreshToken); replayed && replayedClaims != nil {
				familyID := replayedClaims.FamilyID
				if familyID == "" {
					familyID = replayedClaims.ID
				}
				_ = a.auditService.Record(c, system.AuditRecordRequest{
					Action:     "auth.refresh_token.replay_detected",
					TargetType: "refresh_token_family",
					TargetID:   familyID,
					After: map[string]any{
						"user_id":   replayedClaims.UserID,
						"username":  replayedClaims.Username,
						"family_id": familyID,
						"token_id":  replayedClaims.ID,
					},
					Summary: fmt.Sprintf("Refresh token replay detected for user %s; revoked token family", replayedClaims.Username),
				})
				if logger.Logger != nil {
					logger.Warn("refresh token replay detected; revoked token family",
						logger.Uint("user_id", replayedClaims.UserID),
						logger.String("family_id", familyID),
					)
				}
			}
		}
		writeJWTUnauthorizedError(c, err)
		return
	}

	// Read the current account from the database before minting or rotating
	// tokens; a valid JWT alone must not revive a deleted or disabled user.
	user, err := a.userService.GetUserWithRolesContext(c.Request.Context(), claims.UserID)
	if err != nil || user == nil || user.Status != 1 {
		response.UnauthorizedWithCode(c, response.ErrorCodeAuthTokenInvalid, "user is unavailable")
		return
	}

	// Reject refresh for a suspended tenant: disabled tenants lose access
	// within one access-token TTL, no global session store needed.
	if err := a.userService.EnsureTenantActiveContext(c.Request.Context(), jwt.NormalizeTenantID(claims.TenantID)); err != nil {
		response.UnauthorizedWithCode(c, response.ErrorCodeAuthTokenInvalid, "tenant is disabled")
		return
	}

	// Refresh the access token and rotate the refresh token.
	accessToken, refreshToken, err := jwt.RefreshTokenContext(c.Request.Context(), req.RefreshToken)
	if err != nil {
		writeJWTUnauthorizedError(c, err)
		return
	}
	a.recordOnlineUser(c, accessToken)

	response.Success(c, gin.H{
		"access_token":  accessToken,
		"refresh_token": refreshToken,
	})
}

// Logout revokes the current access token.
func (a *UserAPI) Logout(c *gin.Context) {
	accessToken := bearerToken(c)
	if accessToken == "" {
		response.Unauthorized(c, "Authorization header format must be Bearer {token}")
		return
	}

	claims, err := jwt.ParseTokenContext(c.Request.Context(), accessToken)
	if err != nil {
		writeJWTUnauthorizedError(c, err)
		return
	}
	if err := jwt.RevokeTokenContext(c.Request.Context(), accessToken, claims); err != nil {
		internalServerError(c, "failed to revoke access token", err)
		return
	}
	if claims.FamilyID != "" {
		_ = jwt.RevokeFamilyContext(c.Request.Context(), claims.FamilyID, jwt.DefaultRefreshTTL())
	}

	_ = a.onlineUserService.RemoveOnlineUserContext(c.Request.Context(), claims.ID)

	var req struct {
		RefreshToken string `json:"refresh_token"`
	}
	if c.Request.ContentLength > 0 {
		_ = c.ShouldBindJSON(&req)
	}
	if req.RefreshToken != "" {
		if refreshClaims, err := jwt.ParseTokenContext(c.Request.Context(), req.RefreshToken); err == nil {
			_ = jwt.RevokeTokenContext(c.Request.Context(), req.RefreshToken, refreshClaims)
		}
	}

	publishLogout(c, claims.UserID, claims.Username)

	response.SuccessWithMessage(c, "logout success", nil)
}

// ChangePassword changes the authenticated user's password.
func (a *UserAPI) ChangePassword(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		response.Unauthorized(c, "user not found in context")
		return
	}

	var req auth.ChangePasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, invalidRequestBodyMessage)
		return
	}

	uid := userID.(uint)
	if err := a.userService.ChangePasswordContext(c.Request.Context(), uid, req); err != nil {
		writeAuthServiceError(c, "failed to change password", err)
		return
	}

	// Revoke other active tokens/sessions for this user while keeping the
	// caller's current session valid (required by forced first-login password change).
	currentTokenID := ""
	if sid, ok := c.Get("session_id"); ok {
		if s, ok := sid.(string); ok && strings.TrimSpace(s) != "" {
			currentTokenID = strings.TrimSpace(s)
		}
	}
	if currentTokenID == "" {
		if token := bearerToken(c); token != "" {
			if claims, err := jwt.ParseTokenContext(c.Request.Context(), token); err == nil && claims != nil {
				currentTokenID = claims.ID
			}
		}
	}
	if revoker, ok := a.onlineUserService.(interface {
		RevokeUserTokensExceptContext(context.Context, uint, string) error
	}); ok && revoker != nil {
		_ = revoker.RevokeUserTokensExceptContext(c.Request.Context(), uid, currentTokenID)
	} else {
		_ = system.NewOnlineUserService().RevokeUserTokensExceptContext(c.Request.Context(), uid, currentTokenID)
	}
	_ = a.consoleSessionService.RevokeAllByUserIDContext(c.Request.Context(), uid, currentTokenID)

	response.SuccessWithMessage(c, "password changed successfully", nil)
}

func (a *UserAPI) SetupTOTP(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		response.Unauthorized(c, "user not found in context")
		return
	}

	var req auth.TOTPSetupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, invalidRequestBodyMessage)
		return
	}

	setup, err := a.userService.GenerateTOTPSetupContext(c.Request.Context(), userID.(uint), req)
	if err != nil {
		writeAuthServiceError(c, "failed to setup totp", err)
		return
	}
	response.Success(c, setup)
}

func (a *UserAPI) EnableTOTP(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		response.Unauthorized(c, "user not found in context")
		return
	}

	var req auth.TOTPVerifyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, invalidRequestBodyMessage)
		return
	}
	recoveryCodes, err := a.userService.EnableTOTPContext(c.Request.Context(), userID.(uint), req)
	if err != nil {
		writeAuthServiceError(c, "failed to enable totp", err)
		return
	}
	response.SuccessWithMessage(c, "totp enabled successfully", recoveryCodes)
}

func (a *UserAPI) DisableTOTP(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		response.Unauthorized(c, "user not found in context")
		return
	}

	if strings.TrimSpace(c.GetHeader(auth.StepUpTokenHeader)) != "" {
		if !requireStepUpToken(c, a.stepUpService, &a.auditService, auth.StepUpScopeTOTPDisable) {
			return
		}
		if err := a.userService.DisableTOTPVerifiedContext(c.Request.Context(), userID.(uint)); err != nil {
			writeAuthServiceError(c, "failed to disable totp", err)
			return
		}
		_ = a.auditService.Record(c, system.AuditRecordRequest{
			Action:     "user.totp_disable",
			TargetType: "user",
			TargetID:   fmt.Sprintf("%d", userID.(uint)),
			Summary:    "Disabled TOTP via step-up verification",
		})
		response.SuccessWithMessage(c, "totp disabled successfully", nil)
		return
	}

	var req auth.TOTPVerifyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, invalidRequestBodyMessage)
		return
	}
	if err := a.userService.DisableTOTPContext(c.Request.Context(), userID.(uint), req); err != nil {
		writeAuthServiceError(c, "failed to disable totp", err)
		return
	}
	_ = a.auditService.Record(c, system.AuditRecordRequest{
		Action:     "user.totp_disable",
		TargetType: "user",
		TargetID:   fmt.Sprintf("%d", userID.(uint)),
		Summary:    "Disabled TOTP via password and authenticator code",
	})
	response.SuccessWithMessage(c, "totp disabled successfully", nil)
}

func (a *UserAPI) RegenerateTOTPRecoveryCodes(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		response.Unauthorized(c, "user not found in context")
		return
	}

	var req auth.TOTPVerifyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, invalidRequestBodyMessage)
		return
	}
	recoveryCodes, err := a.userService.RegenerateTOTPRecoveryCodesContext(c.Request.Context(), userID.(uint), req)
	if err != nil {
		writeAuthServiceError(c, "failed to regenerate totp recovery codes", err)
		return
	}
	response.SuccessWithMessage(c, "totp recovery codes regenerated successfully", recoveryCodes)
}

func bearerToken(c *gin.Context) string {
	return consoleauth.TokenFromGinContext(c)
}

func (a *UserAPI) recordOnlineUser(c *gin.Context, accessToken string) {
	claims, err := jwt.ParseTokenContext(c.Request.Context(), accessToken)
	if err != nil || claims.ExpiresAt == nil {
		return
	}

	user, err := a.userService.GetUserWithRolesAndPermissionsContext(c.Request.Context(), claims.UserID)
	if err != nil {
		return
	}

	browser, os := system.ParseUserAgent(c.GetHeader("User-Agent"))
	expiresAt := claims.ExpiresAt.Time
	tokenTTL := time.Until(expiresAt)
	if tokenTTL <= 0 {
		return
	}

	onlineUser := system.OnlineUser{
		// Normalized so the stored value matches what the console's tenant filter
		// compares against; an unnormalized 0 would make the session invisible.
		TenantID:             jwt.NormalizeTenantID(claims.TenantID),
		UserID:               user.ID,
		Username:             user.Username,
		Nickname:             user.Nickname,
		IP:                   c.ClientIP(),
		Location:             "",
		Browser:              browser,
		OS:                   os,
		LoginTime:            time.Now(),
		TokenID:              claims.ID,
		FamilyID:             claims.FamilyID,
		AccessTokenExpiresAt: expiresAt,
	}
	a.recordOnlineUserAsync(c.Request.Context(), onlineUser, tokenTTL)
}

func (a *UserAPI) recordOnlineUserAsync(ctx context.Context, onlineUser system.OnlineUser, tokenTTL time.Duration) {
	go func() {
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), onlineUserWriteTimeout)
		defer cancel()

		if err := a.onlineUserService.SetOnlineUserContext(writeCtx, onlineUser, tokenTTL); err != nil {
			logAuthOnlineUserError("failed to record online user", err)
		}
	}()
}

func logAuthOnlineUserError(message string, err error) {
	if logger.Logger == nil {
		return
	}
	logger.Error(message, logger.Err(err))
}

// tenantCodeFromHost extracts optional tenant slug from Host.
// Examples: acme.localhost:3000 → acme; acme.example.com → acme; localhost → "".
func tenantCodeFromHost(host string) string {
	host = strings.TrimSpace(strings.ToLower(host))
	if host == "" {
		return ""
	}
	if i := strings.Index(host, ":"); i >= 0 {
		host = host[:i]
	}
	// strip brackets for ipv6
	host = strings.Trim(host, "[]")
	parts := strings.Split(host, ".")
	if len(parts) < 2 {
		return ""
	}
	label := parts[0]
	switch label {
	case "", "www", "api", "app", "admin", "localhost", "127":
		return ""
	}
	// skip pure numeric first labels (IPs)
	allDigit := true
	for _, r := range label {
		if r < '0' || r > '9' {
			allDigit = false
			break
		}
	}
	if allDigit {
		return ""
	}
	return label
}

// deviceIDFromRequest prefers the X-Device-ID header (injected globally by the
// frontend request layer before login) and falls back to the body field.
func deviceIDFromRequest(c *gin.Context, bodyID string) string {
	if id := strings.TrimSpace(c.GetHeader("X-Device-ID")); id != "" {
		return id
	}
	return strings.TrimSpace(bodyID)
}
