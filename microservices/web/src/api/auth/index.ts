import request from '@/utils/request'
import type {
  LoginRequest,
  LoginResponse,
  VerifyTOTPLoginRequest,
  ChangePasswordRequest,
  UpdateProfileRequest,
  UserInfo,
  MenuItem,
} from '@/types'

export const login = (data: LoginRequest) =>
  request.post<unknown, LoginResponse>('/api/v1/login', data, { skipAuthRefresh: true })

export const verifyTotpLogin = (data: VerifyTOTPLoginRequest) =>
  request.post<unknown, LoginResponse>('/api/v1/login/2fa/verify', data, { skipAuthRefresh: true })

// 邀请注册：必须携带邀请链接里的 invite_token（无公开自注册）
export const register = (data: { username: string; password: string; email: string; invite_token: string }) =>
  request.post<unknown, { user: UserInfo }>('/api/v1/register', data)

export const logout = (data?: { refresh_token: string }) =>
  request.post('/api/v1/logout', data)

export const getCurrentUser = (options?: { signal?: AbortSignal; silent?: boolean }) =>
  request.get<unknown, UserInfo>('/api/v1/user/me', options)

export const getUserMenus = () =>
  request.get<unknown, MenuItem[]>('/api/v1/user/menus', { silent: true })

export const changePassword = (data: ChangePasswordRequest, options?: { silent: boolean }) =>
  request.put('/api/v1/user/password', data, options)

// 忘记密码：请求发送重置邮件；服务端对未知邮箱也返回成功（防枚举）。
export const forgotPassword = (data: { email: string }) =>
  request.post<unknown, { message: string }>('/api/v1/password/forgot', data)

export const resetPassword = (data: { token: string; new_password: string }) =>
  request.post<unknown, { message: string }>('/api/v1/password/reset', data)

export const updateProfile = (data: UpdateProfileRequest) =>
  request.put('/api/v1/user/profile', data)

export const refreshToken = (data: { refresh_token: string }) =>
  request.post<unknown, LoginResponse>('/api/v1/refresh', data)

export const generateTotpSetup = (data: { current_password: string }) =>
  request.post('/api/v1/user/2fa/setup', data)

export interface TotpVerification {
  code: string
  current_password: string
}

export const enableTotp = (data: TotpVerification) =>
  request.post<unknown, { recovery_codes: string[] }>('/api/v1/user/2fa/enable', data)

export const disableTotp = (data?: TotpVerification, stepUpToken?: string) =>
  request.post<unknown, null>(
    '/api/v1/user/2fa/disable',
    data ?? {},
    stepUpToken ? { headers: { 'X-Step-Up-Token': stepUpToken } } : undefined,
  )

export const regenerateTotpRecoveryCodes = (data: TotpVerification) =>
  request.post('/api/v1/user/2fa/recovery-codes', data)

export interface CaptchaData {
  key: string
  type: string
  image: string
  width: number
  height: number
}

export const getCaptcha = () =>
  request.get<unknown, CaptchaData>('/api/v1/captcha')

export interface PersonalAccessToken {
  id: number
  name: string
  token_prefix: string
  scopes: string
  expires_at?: string | null
  last_used_at?: string | null
  last_used_ip?: string
  revoked_at?: string | null
  created_at: string
}

export const listPersonalAccessTokens = () =>
  request.get<unknown, { list: PersonalAccessToken[] }>('/api/v1/user/tokens')

export const createPersonalAccessToken = (
  data: { name: string; scopes?: string[]; expires_in_days?: number },
  stepUpToken?: string,
) =>
  request.post<unknown, { token: PersonalAccessToken; plain_token: string }>(
    '/api/v1/user/tokens',
    data,
    stepUpToken ? { headers: { 'X-Step-Up-Token': stepUpToken } } : undefined,
  )

export function isPrivilegedPATScopes(scopes: string[]): boolean {
  if (!scopes || scopes.length === 0) return true
  for (const raw of scopes) {
    for (const part of raw.split(',')) {
      const sc = part.trim().toLowerCase()
      if (!sc) continue
      if (
        sc === '*' ||
        sc === '*:*' ||
        sc.startsWith('admin:') ||
        sc.startsWith('system:') ||
        sc.startsWith('auth:') ||
        sc.endsWith(':*') ||
        sc.endsWith(':write') ||
        sc.endsWith(':delete') ||
        sc.endsWith(':manage') ||
        sc.endsWith(':admin') ||
        sc.endsWith(':export')
      ) {
        return true
      }
    }
  }
  return false
}

export const revokePersonalAccessToken = (id: number) =>
  request.delete<unknown, { revoked: boolean }>(`/api/v1/user/tokens/${id}`)

export interface ActiveSessionItem {
  token_id: string
  ip: string
  location: string
  browser: string
  os: string
  login_time: string
  is_current: boolean
}

export const listMyActiveSessions = () =>
  request.get<unknown, { list: ActiveSessionItem[]; total: number }>('/api/v1/user/sessions')

export const revokeMySession = (tokenId: string) =>
  request.delete<unknown, { revoked: boolean }>(`/api/v1/user/sessions/${encodeURIComponent(tokenId)}`)

export const revokeOtherSessions = () =>
  request.post<unknown, { revoked_others: boolean }>('/api/v1/user/sessions/revoke-others')

export interface OAuthBindingItem {
  provider: string
  provider_user_id: string
  created_at: string
}

export const getOAuthProviders = () =>
  request.get<unknown, { providers: { github: boolean; wechat: boolean } }>('/api/v1/oauth/providers', { silent: true })

export const listOAuthBindings = () =>
  request.get<unknown, { list: OAuthBindingItem[] }>('/api/v1/oauth/bindings', { silent: true })

export const unbindOAuthProvider = (provider: string) =>
  request.post<unknown, null>('/api/v1/oauth/unbind', { provider })

// ---------- Tenant External SSO Identity Providers ----------

export type SSOProviderType = 'oidc' | 'wecom' | 'feishu' | 'dingtalk' | 'github' | 'google' | 'keycloak' | 'okta'

export interface PublicSSOProvider {
  slug: string
  name: string
  provider_type: SSOProviderType | string
  icon: string
  authorize_path: string
  legacy?: boolean
}

export interface SSOProviderPreset {
  provider_type: SSOProviderType
  label: string
  issuer_url: string
  auth_url: string
  token_url: string
  userinfo_url: string
  jwks_url: string
  scopes: string
  icon: string
  supports_oidc: boolean
}

export interface SSOProviderItem {
  id: number
  tenant_id: number
  slug: string
  name: string
  provider_type: SSOProviderType | string
  enabled: boolean
  issuer_url: string
  auth_url: string
  token_url: string
  userinfo_url: string
  jwks_url: string
  client_id: string
  has_client_secret: boolean
  scopes: string
  jit_enabled: boolean
  default_role_id: number
  role_mapping_json: Record<string, number>
  icon: string
  sort_order: number
  created_at: string
  updated_at: string
}

export interface SSOProviderMutation {
  slug: string
  name: string
  provider_type: SSOProviderType | string
  enabled?: boolean
  issuer_url?: string
  auth_url: string
  token_url: string
  userinfo_url?: string
  jwks_url?: string
  client_id: string
  client_secret?: string
  clear_client_secret?: boolean
  scopes?: string
  jit_enabled?: boolean
  default_role_id?: number
  role_mapping_json?: Record<string, number>
  icon?: string
  sort_order?: number
}

export interface OIDCDiscoveryResult {
  issuer_url: string
  auth_url: string
  token_url: string
  userinfo_url: string
  jwks_url: string
  scopes_supported: string[]
}

export const listPublicSSOProviders = (params?: { tenant_id?: number; tenant_code?: string }) =>
  request.get<unknown, { list: PublicSSOProvider[] }>('/api/v1/auth/sso/providers', {
    params,
    silent: true,
    skipAuthRefresh: true,
  })

export const getSSOAuthorizeURL = (
  slug: string,
  params?: { tenant_id?: number; tenant_code?: string; redirect_uri?: string },
) =>
  request.get<unknown, { authorize_url: string; state: string }>(
    `/api/v1/auth/sso/${encodeURIComponent(slug)}/authorize`,
    { params: { ...params, mode: 'json' }, skipAuthRefresh: true },
  )

export const exchangeSSOCallback = (slug: string, params: { code: string; state: string }) =>
  request.get<unknown, LoginResponse>(
    `/api/v1/auth/sso/${encodeURIComponent(slug)}/callback`,
    { params, skipAuthRefresh: true },
  )

export const listSSOProviderPresets = () =>
  request.get<unknown, { list: SSOProviderPreset[] }>('/api/v1/auth/sso/admin/presets')

export const listAdminSSOProviders = (params: { page?: number; page_size?: number; keyword?: string }) =>
  request.get<unknown, { list: SSOProviderItem[]; total: number; page: number; page_size: number }>(
    '/api/v1/auth/sso/admin/providers',
    { params },
  )

export const createAdminSSOProvider = (data: SSOProviderMutation, stepUpToken?: string) =>
  request.post<unknown, SSOProviderItem>(
    '/api/v1/auth/sso/admin/providers',
    data,
    stepUpToken ? { headers: { 'X-Step-Up-Token': stepUpToken } } : undefined,
  )

export const updateAdminSSOProvider = (id: number, data: SSOProviderMutation, stepUpToken?: string) =>
  request.put<unknown, SSOProviderItem>(
    `/api/v1/auth/sso/admin/providers/${id}`,
    data,
    stepUpToken ? { headers: { 'X-Step-Up-Token': stepUpToken } } : undefined,
  )

export const deleteAdminSSOProvider = (id: number, stepUpToken?: string) =>
  request.delete<unknown, null>(
    `/api/v1/auth/sso/admin/providers/${id}`,
    stepUpToken ? { headers: { 'X-Step-Up-Token': stepUpToken } } : undefined,
  )

export const discoverOIDCProvider = (issuer_url: string) =>
  request.post<unknown, OIDCDiscoveryResult>('/api/v1/auth/sso/admin/providers/discover', { issuer_url })

// ---------- Email / SMS OTP Passwordless Login & Password Reset ----------

export type OTPChannel = 'email' | 'sms'
export type OTPPurpose = 'login' | 'reset_password'

export interface OTPSendPayload {
  channel: OTPChannel
  purpose: OTPPurpose
  target: string
  tenant_id?: number
  tenant_code?: string
  captcha_id?: string
  captcha_code?: string
}

export interface OTPSendResult {
  expires_in: number
  cooldown_seconds: number
}

export const sendAuthOTP = (data: OTPSendPayload) =>
  request.post<unknown, OTPSendResult>('/api/v1/auth/otp/send', data, { skipAuthRefresh: true })

export const loginWithOTP = (data: {
  channel: OTPChannel
  target: string
  code: string
  tenant_id?: number
  tenant_code?: string
}) => request.post<unknown, LoginResponse>('/api/v1/auth/otp/login', data, { skipAuthRefresh: true })

export const resetPasswordWithOTP = (data: {
  channel: OTPChannel
  target: string
  code: string
  new_password: string
  tenant_id?: number
  tenant_code?: string
}) => request.post<unknown, null>('/api/v1/auth/otp/reset-password', data, { skipAuthRefresh: true })

// ---------- Passkey / WebAuthn ----------

export interface PasskeyItem {
  id: number
  name: string
  aaguid: string
  transports: string[]
  backup_eligible: boolean
  backup_state: boolean
  sign_count: number
  clone_warning: boolean
  last_used_at?: string | null
  created_at: string
}

export interface PasskeyChallengeResult {
  challenge_id: string
  options: Record<string, unknown>
}

export interface PasskeyCeremonyResult {
  ceremony_id: string
  options: Record<string, unknown>
}

export const getPasskeyStatus = () =>
  request.get<unknown, { enabled: boolean }>('/api/v1/auth/passkeys/status', {
    skipAuthRefresh: true,
    silent: true,
  })

export const listMyPasskeys = () =>
  request.get<unknown, { list: PasskeyItem[] }>('/api/v1/auth/passkeys', { silent: true })

export const beginPasskeyRegister = () =>
  request.post<unknown, PasskeyChallengeResult>('/api/v1/auth/passkeys/register/begin')

export const finishPasskeyRegister = (data: {
  challenge_id: string
  name: string
  credential: unknown
}) => request.post<unknown, PasskeyItem>('/api/v1/auth/passkeys/register/finish', data)

export const renamePasskey = (id: number, name: string) =>
  request.patch<unknown, { id: number; name: string }>(`/api/v1/auth/passkeys/${id}`, { name })

export const deletePasskey = (id: number) =>
  request.delete<unknown, { deleted: boolean }>(`/api/v1/auth/passkeys/${id}`)

export const beginPasskeyLogin = (data?: { username?: string; tenant_code?: string }) =>
  request.post<unknown, PasskeyChallengeResult>('/api/v1/auth/passkeys/login/begin', data ?? {}, {
    skipAuthRefresh: true,
  })

export const finishPasskeyLogin = (data: {
  challenge_id: string
  credential: unknown
}) =>
  request.post<unknown, LoginResponse>('/api/v1/auth/passkeys/login/finish', data, {
    skipAuthRefresh: true,
  })

export const beginPasskey2FA = (challenge_id: string) =>
  request.post<unknown, PasskeyCeremonyResult>(
    '/api/v1/auth/passkeys/2fa/begin',
    { challenge_id },
    { skipAuthRefresh: true },
  )

export const finishPasskey2FA = (data: {
  ceremony_id: string
  credential: unknown
}) =>
  request.post<unknown, LoginResponse>('/api/v1/auth/passkeys/2fa/finish', data, {
    skipAuthRefresh: true,
  })

// ---------- Platform-Wide Step-Up Verification ----------

export type StepUpScope =
  | 'edge-cert-export'
  | 'totp.disable'
  | 'oauth2.client.rotate_secret'
  | 'pat.create.privileged'
  | 'sso.provider.manage'

export interface StepUpMethodsResult {
  has_passkey: boolean
  has_totp: boolean
  has_password: boolean
  methods: string[]
}

export interface StepUpTokenResult {
  step_up_token: string
  scope: string
  method: string
  expires_in: number
}

export const getStepUpMethods = () =>
  request.get<unknown, StepUpMethodsResult>('/api/v1/auth/step-up/methods', { silent: true })

export const verifyStepUpPassword = (data: {
  scope: StepUpScope
  current_password: string
  totp_code?: string
}) => request.post<unknown, StepUpTokenResult>('/api/v1/auth/step-up/verify', data)

export const beginStepUpPasskey = (scope: StepUpScope) =>
  request.post<unknown, PasskeyCeremonyResult>('/api/v1/auth/step-up/passkey/begin', { scope })

export const finishStepUpPasskey = (data: {
  ceremony_id: string
  credential: unknown
}) => request.post<unknown, StepUpTokenResult>('/api/v1/auth/step-up/passkey/finish', data)
