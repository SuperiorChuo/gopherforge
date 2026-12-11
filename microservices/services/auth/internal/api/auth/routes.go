package auth

import (
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/auth/internal/middleware"
	authsvc "github.com/go-admin-kit/services/auth/internal/service/auth"
	systemsvc "github.com/go-admin-kit/services/auth/internal/service/system"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
	"gorm.io/gorm"
)

type authPhase3Bundle struct {
	webauthn *authsvc.WebAuthnService
	stepUp   *authsvc.StepUpService
}

var phase3Bundles sync.Map // map[*gorm.DB]*authPhase3Bundle

func sharedPhase3Bundle(deps sharedapi.Dependencies) *authPhase3Bundle {
	if deps.DB == nil {
		return nil
	}
	if cached, ok := phase3Bundles.Load(deps.DB); ok {
		return cached.(*authPhase3Bundle)
	}
	wa := authsvc.NewWebAuthnServiceWithDB(deps.DB, deps.Redis)
	su := authsvc.NewStepUpServiceWithDB(deps.DB, deps.Redis, wa)
	bundle := &authPhase3Bundle{webauthn: wa, stepUp: su}
	actual, _ := phase3Bundles.LoadOrStore(deps.DB, bundle)
	return actual.(*authPhase3Bundle)
}

var _ *gorm.DB

// newUserAPIFromDeps assembles a UserAPI from injected handles, falling back
// to the legacy zero-value wiring when no database handle is provided.
func newUserAPIFromDeps(deps sharedapi.Dependencies) *UserAPI {
	if deps.DB == nil {
		return NewUserAPI()
	}
	var onlineUserService onlineUserRecorder = &systemsvc.OnlineUserService{}
	if deps.Redis != nil {
		onlineUserService = systemsvc.NewOnlineUserServiceWithClient(deps.Redis)
	}
	api := NewUserAPIWithServices(
		authsvc.NewUserServiceWithDB(deps.DB).WithRedis(deps.Redis),
		authsvc.NewConsoleRouteServiceWithDB(deps.DB),
		authsvc.NewConsoleSessionServiceWithDB(deps.DB),
		onlineUserService,
		systemsvc.NewAuditLogServiceWithDB(deps.DB),
	)
	if bundle := sharedPhase3Bundle(deps); bundle != nil {
		api.WithStepUpService(bundle.stepUp).WithWebAuthnService(bundle.webauthn)
	}
	return api
}

func newOAuthAPIFromDeps(deps sharedapi.Dependencies) *OAuthAPI {
	if deps.DB == nil {
		return NewOAuthAPI()
	}
	return NewOAuthAPIWithService(authsvc.NewOAuthServiceWithDB(deps.DB))
}

func newSSOAPIFromDeps(deps sharedapi.Dependencies) *SSOAPI {
	if deps.DB == nil {
		return nil
	}
	var online onlineUserRecorder = &systemsvc.OnlineUserService{}
	if deps.Redis != nil {
		online = systemsvc.NewOnlineUserServiceWithClient(deps.Redis)
	}
	api := NewSSOAPI(
		authsvc.NewSSOServiceWithDB(deps.DB, deps.Redis),
		authsvc.NewUserServiceWithDB(deps.DB).WithRedis(deps.Redis),
		online,
		systemsvc.NewAuditLogServiceWithDB(deps.DB),
	)
	if bundle := sharedPhase3Bundle(deps); bundle != nil {
		api.WithStepUpService(bundle.stepUp).WithWebAuthnService(bundle.webauthn)
	}
	return api
}

func newOTPAPIFromDeps(deps sharedapi.Dependencies) *OTPAPI {
	if deps.DB == nil {
		return nil
	}
	var online onlineUserRecorder = &systemsvc.OnlineUserService{}
	if deps.Redis != nil {
		online = systemsvc.NewOnlineUserServiceWithClient(deps.Redis)
	}
	api := NewOTPAPI(
		authsvc.NewOTPServiceWithDB(deps.DB, deps.Redis),
		authsvc.NewUserServiceWithDB(deps.DB).WithRedis(deps.Redis),
		online,
		systemsvc.NewAuditLogServiceWithDB(deps.DB),
	)
	if bundle := sharedPhase3Bundle(deps); bundle != nil {
		api.WithWebAuthnService(bundle.webauthn)
	}
	return api
}

func newWebAuthnAPIFromDeps(deps sharedapi.Dependencies) *WebAuthnAPI {
	bundle := sharedPhase3Bundle(deps)
	if bundle == nil {
		return nil
	}
	var online onlineUserRecorder = &systemsvc.OnlineUserService{}
	if deps.Redis != nil {
		online = systemsvc.NewOnlineUserServiceWithClient(deps.Redis)
	}
	return NewWebAuthnAPI(
		bundle.webauthn,
		authsvc.NewUserServiceWithDB(deps.DB).WithRedis(deps.Redis),
		online,
		systemsvc.NewAuditLogServiceWithDB(deps.DB),
	)
}

// RegisterPublicRoutes mounts unauthenticated authentication routes using
// legacy global fallbacks.
func RegisterPublicRoutes(r gin.IRoutes) {
	RegisterPublicRoutesWithDeps(r, sharedapi.Dependencies{})
}

// RegisterPublicRoutesWithDeps mounts unauthenticated authentication routes
// with injected infrastructure handles.
func RegisterPublicRoutesWithDeps(r gin.IRoutes, deps sharedapi.Dependencies) {
	userAPI := newUserAPIFromDeps(deps)
	r.POST("/login", userAPI.Login)
	r.POST("/login/2fa/verify", userAPI.VerifyTOTPLogin)
	r.POST("/auth/login", userAPI.LoginConsole)
	r.POST("/auth/login/2fa/verify", userAPI.VerifyConsoleTOTPLogin)
	r.POST("/register", userAPI.Register)
	r.POST("/refresh", userAPI.RefreshToken)

	RegisterPasswordResetPublicRoutes(r, deps)

	captchaAPI := NewCaptchaAPI()
	r.GET("/captcha", captchaAPI.GetCaptcha)
	r.POST("/captcha/verify", captchaAPI.VerifyCaptcha)

	oauthAPI := newOAuthAPIFromDeps(deps)
	r.GET("/oauth/providers", oauthAPI.GetProviders)
	r.GET("/oauth/github/login", oauthAPI.GithubLogin)
	r.GET("/oauth/github/callback", oauthAPI.GithubCallback)
	r.GET("/oauth/wechat/login", oauthAPI.WechatLogin)
	r.GET("/oauth/wechat/callback", oauthAPI.WechatCallback)

	if ssoAPI := newSSOAPIFromDeps(deps); ssoAPI != nil {
		r.GET("/auth/sso/providers", ssoAPI.ListPublicProviders)
		r.GET("/auth/sso/:slug/authorize", ssoAPI.Authorize)
		r.GET("/auth/sso/:slug/callback", ssoAPI.Callback)
	}
	if otpAPI := newOTPAPIFromDeps(deps); otpAPI != nil {
		r.POST("/auth/otp/send", otpAPI.Send)
		r.POST("/auth/otp/login", otpAPI.Login)
		r.POST("/auth/otp/reset-password", otpAPI.ResetPassword)
	}
	if passkeyAPI := newWebAuthnAPIFromDeps(deps); passkeyAPI != nil {
		r.GET("/auth/passkeys/status", passkeyAPI.GetStatus)
		r.POST("/auth/passkeys/login/begin", passkeyAPI.BeginLogin)
		r.POST("/auth/passkeys/login/finish", passkeyAPI.FinishLogin)
		r.POST("/auth/passkeys/2fa/begin", passkeyAPI.Begin2FA)
		r.POST("/auth/passkeys/2fa/finish", passkeyAPI.Finish2FA)
	}

	// OAuth2 authorization-server protocol endpoints. These authenticate by
	// client credentials / opaque bearer, not the console JWT, so they live in
	// the public group.
	RegisterOAuth2PublicRoutes(r, deps)
}

// RegisterProtectedRoutes mounts authenticated console/user authentication
// routes using legacy global fallbacks.
func RegisterProtectedRoutes(r gin.IRoutes) {
	RegisterProtectedRoutesWithDeps(r, sharedapi.Dependencies{})
}

// RegisterProtectedRoutesWithDeps mounts authenticated console/user
// authentication routes with injected infrastructure handles.
func RegisterProtectedRoutesWithDeps(r gin.IRoutes, deps sharedapi.Dependencies) {
	userAPI := newUserAPIFromDeps(deps)
	edgeCertificateExportStepUpAPI := newEdgeCertificateExportStepUpAPIFromDeps(deps)
	r.GET("/auth/me", userAPI.GetConsoleSession)
	r.GET("/auth/routes", userAPI.GetConsoleRoutes)
	r.POST("/auth/logout", userAPI.LogoutConsole)
	r.POST(
		"/auth/step-up/edge-cert-export",
		middleware.RejectPATMiddleware(),
		edgeCertificateExportNoStoreHeaders(),
		middleware.PlatformAdminMiddleware(),
		middleware.PermissionMiddleware("system:edge-cert:export"),
		edgeCertificateExportStepUpAPI.IssueEdgeCertificateExportProof,
	)
	if bundle := sharedPhase3Bundle(deps); bundle != nil {
		stepUpAPI := NewGeneralStepUpAPI(bundle.stepUp, systemsvc.NewAuditLogServiceWithDB(deps.DB))
		r.GET("/auth/step-up/methods", middleware.RejectPATMiddleware(), stepUpAPI.GetMethods)
		r.POST("/auth/step-up/verify", middleware.RejectPATMiddleware(), stepUpAPI.VerifyPassword)
		r.POST("/auth/step-up/passkey/begin", middleware.RejectPATMiddleware(), stepUpAPI.BeginPasskey)
		r.POST("/auth/step-up/passkey/finish", middleware.RejectPATMiddleware(), stepUpAPI.FinishPasskey)
	}
	if passkeyAPI := newWebAuthnAPIFromDeps(deps); passkeyAPI != nil {
		r.GET("/auth/passkeys", middleware.RejectPATMiddleware(), passkeyAPI.ListPasskeys)
		r.POST("/auth/passkeys/register/begin", middleware.RejectPATMiddleware(), passkeyAPI.BeginRegister)
		r.POST("/auth/passkeys/register/finish", middleware.RejectPATMiddleware(), passkeyAPI.FinishRegister)
		r.PATCH("/auth/passkeys/:id", middleware.RejectPATMiddleware(), passkeyAPI.RenamePasskey)
		r.DELETE("/auth/passkeys/:id", middleware.RejectPATMiddleware(), passkeyAPI.DeletePasskey)
	}
	r.GET("/console-routes", middleware.PermissionMiddleware("settings.write"), userAPI.ListConsoleRoutes)
	r.POST("/console-routes", middleware.PermissionMiddleware("settings.write"), userAPI.CreateConsoleRoute)
	r.GET("/console-routes/:route_key", middleware.PermissionMiddleware("settings.write"), userAPI.GetConsoleRoute)
	r.PUT("/console-routes/:route_key", middleware.PermissionMiddleware("settings.write"), userAPI.UpdateConsoleRoute)
	r.DELETE("/console-routes/:route_key", middleware.PermissionMiddleware("settings.write"), userAPI.DeleteConsoleRoute)

	loginSecurityAPI := NewLoginSecurityAPI(deps.Redis)
	r.GET("/login-security/blocked-ips", middleware.PermissionMiddleware("system:login-security:list"), loginSecurityAPI.ListBlockedIPs)
	r.DELETE("/login-security/blocked-ips/:ip", middleware.PermissionMiddleware("system:login-security:manage"), loginSecurityAPI.UnblockIP)
	r.GET("/user/me", userAPI.GetCurrentUser)
	r.PUT("/user/profile", userAPI.UpdateProfile)
	r.PUT("/user/password", middleware.RejectPATMiddleware(), userAPI.ChangePassword)
	r.POST("/user/2fa/setup", middleware.RejectPATMiddleware(), userAPI.SetupTOTP)
	r.POST("/user/2fa/enable", middleware.RejectPATMiddleware(), userAPI.EnableTOTP)
	r.POST("/user/2fa/disable", middleware.RejectPATMiddleware(), userAPI.DisableTOTP)
	r.POST("/user/2fa/recovery-codes", middleware.RejectPATMiddleware(), userAPI.RegenerateTOTPRecoveryCodes)
	r.POST("/logout", userAPI.Logout)

	oauthAPI := newOAuthAPIFromDeps(deps)
	r.GET("/oauth/bindings", oauthAPI.ListBindings)
	r.POST("/oauth/bind", middleware.RejectPATMiddleware(), oauthAPI.BindOAuth)
	r.POST("/oauth/unbind", middleware.RejectPATMiddleware(), oauthAPI.UnbindOAuth)

	patAPI := NewPATAPI(authsvc.NewPATServiceWithDeps(deps.DB, deps.Redis))
	if deps.DB != nil {
		patAPI.WithAuditService(systemsvc.NewAuditLogServiceWithDB(deps.DB))
		if bundle := sharedPhase3Bundle(deps); bundle != nil {
			patAPI.WithStepUpService(bundle.stepUp)
		}
	}
	r.GET("/user/tokens", middleware.RejectPATMiddleware(), patAPI.List)
	r.POST("/user/tokens", middleware.RejectPATMiddleware(), patAPI.Create)
	r.DELETE("/user/tokens/:id", middleware.RejectPATMiddleware(), patAPI.Revoke)

	onlineSvc := systemsvc.NewOnlineUserService()
	if deps.Redis != nil {
		onlineSvc = systemsvc.NewOnlineUserServiceWithClient(deps.Redis)
	}
	sessionsAPI := NewUserSessionsAPI(onlineSvc, authsvc.NewConsoleSessionServiceWithDB(deps.DB))
	r.GET("/user/sessions", sessionsAPI.List)
	r.DELETE("/user/sessions/:token_id", middleware.RejectPATMiddleware(), sessionsAPI.RevokeOne)
	r.POST("/user/sessions/revoke-others", middleware.RejectPATMiddleware(), sessionsAPI.RevokeOthers)

	// OAuth2 consent (resource owner logs in as a normal user) + tenant-scoped
	// application/token management (behind per-action permission checks).
	RegisterOAuth2AuthorizeRoutes(r, deps)
	RegisterOAuth2AdminRoutes(r, deps)

	// Tenant-level external SSO Identity Provider administration (PAT forbidden).
	if ssoAPI := newSSOAPIFromDeps(deps); ssoAPI != nil {
		r.GET("/auth/sso/admin/presets", middleware.RejectPATMiddleware(), middleware.PermissionMiddleware("system:sso-provider:list"), ssoAPI.ListPresets)
		r.GET("/auth/sso/admin/providers", middleware.RejectPATMiddleware(), middleware.PermissionMiddleware("system:sso-provider:list"), ssoAPI.ListAdminProviders)
		r.GET("/auth/sso/admin/providers/:id", middleware.RejectPATMiddleware(), middleware.PermissionMiddleware("system:sso-provider:list"), ssoAPI.GetAdminProvider)
		r.POST("/auth/sso/admin/providers", middleware.RejectPATMiddleware(), middleware.PermissionMiddleware("system:sso-provider:create"), ssoAPI.CreateAdminProvider)
		r.PUT("/auth/sso/admin/providers/:id", middleware.RejectPATMiddleware(), middleware.PermissionMiddleware("system:sso-provider:update"), ssoAPI.UpdateAdminProvider)
		r.DELETE("/auth/sso/admin/providers/:id", middleware.RejectPATMiddleware(), middleware.PermissionMiddleware("system:sso-provider:delete"), ssoAPI.DeleteAdminProvider)
		r.POST("/auth/sso/admin/providers/discover", middleware.RejectPATMiddleware(), middleware.PermissionMiddleware("system:sso-provider:create"), ssoAPI.DiscoverOIDC)
	}
}
