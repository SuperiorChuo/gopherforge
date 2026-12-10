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

export const getCurrentUser = () =>
  request.get<unknown, UserInfo>('/api/v1/user/me')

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

export const disableTotp = (data: TotpVerification) =>
  request.post<unknown, null>('/api/v1/user/2fa/disable', data)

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

export const createPersonalAccessToken = (data: { name: string; scopes?: string[]; expires_in_days?: number }) =>
  request.post<unknown, { token: PersonalAccessToken; plain_token: string }>('/api/v1/user/tokens', data)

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
