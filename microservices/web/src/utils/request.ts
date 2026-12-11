import axios, {
  AxiosHeaders,
  type AxiosInstance,
  type AxiosRequestConfig,
  type AxiosResponse,
  type InternalAxiosRequestConfig,
} from 'axios'
import NProgress from 'nprogress'
import 'nprogress/nprogress.css'
import { message } from './feedback'
import { getDeviceID } from './device'
import { loginPathForCurrentLocation } from './mobile-path'
import {
  createRefreshCoordinator,
  resolveTokenPair,
  tokenPairChanged,
  type AuthLockManager,
  type TokenPair,
} from './request-refresh'

const TOKEN_KEY = 'access_token'
const REFRESH_TOKEN_KEY = 'refresh_token'
const TOKEN_PAIR_SNAPSHOT_KEY = 'auth_token_pair'
const AUTH_TOKEN_CHANGE_KEY = 'auth_tokens_changed'
const AUTH_TOKEN_CHANNEL = 'go-admin-kit-auth'
const AUTH_REFRESH_LOCK_KEY = 'go-admin-kit-auth-refresh-lock'
const AUTH_REFRESH_LOCK_NAME = 'go-admin-kit-auth-refresh'
const AUTH_REFRESH_WAIT_MS = 10_000
const AUTH_REFRESH_RECOVERY_WAIT_MS = 1_500
const AUTH_REFRESH_LOCK_TTL_MS = 20_000
const AUTH_REFRESH_LEASE_CONFIRM_MS = 25
/** Platform admin act-as tenant (M4); honored only when JWT platform_admin=true */
const ACT_TENANT_KEY = 'act_tenant_id'

type AuthRequestConfig = AxiosRequestConfig & {
  _retry?: boolean
  _authAccessToken?: string
  _authRefreshToken?: string
}

const tabID = `${Date.now()}-${Math.random().toString(36).slice(2)}`
let authChannel: BroadcastChannel | null | undefined

function getAuthChannel() {
  if (authChannel !== undefined) return authChannel
  if (typeof BroadcastChannel === 'undefined') {
    authChannel = null
    return authChannel
  }
  try {
    authChannel = new BroadcastChannel(AUTH_TOKEN_CHANNEL)
  } catch {
    authChannel = null
  }
  return authChannel
}

function announceTokenChange() {
  localStorage.setItem(AUTH_TOKEN_CHANGE_KEY, `${Date.now()}:${tabID}:${Math.random()}`)
  getAuthChannel()?.postMessage({ type: 'tokens-updated' })
}

export const ACT_TENANT_CHANGE_EVENT = 'gak:act-tenant-changed'
export const AUTH_SESSION_CLEARED_EVENT = 'gak:auth-session-cleared'

function announceActTenantChange() {
  if (typeof window !== 'undefined') {
    window.dispatchEvent(new CustomEvent(ACT_TENANT_CHANGE_EVENT))
  }
}

function announceAuthSessionCleared() {
  if (typeof window !== 'undefined') {
    window.dispatchEvent(new CustomEvent(AUTH_SESSION_CLEARED_EVENT))
  }
}

export const getActTenantId = () => localStorage.getItem(ACT_TENANT_KEY)
export const setActTenantId = (id: string | number | null) => {
  if (id === null || id === undefined || id === '') {
    localStorage.removeItem(ACT_TENANT_KEY)
    announceActTenantChange()
    return
  }
  localStorage.setItem(ACT_TENANT_KEY, String(id))
  announceActTenantChange()
}
export const clearActTenantId = () => {
  localStorage.removeItem(ACT_TENANT_KEY)
  announceActTenantChange()
}

// 允许单个请求关闭全局错误提示（如仪表盘的可选模块，无权限时静默降级）
declare module 'axios' {
  export interface AxiosRequestConfig {
    silent?: boolean
    /** Login and its second factor handle rejected credentials in the form. */
    skipAuthRefresh?: boolean
  }
}

const readTokenPair = (): TokenPair =>
  resolveTokenPair(
    localStorage.getItem(TOKEN_KEY),
    localStorage.getItem(REFRESH_TOKEN_KEY),
    localStorage.getItem(TOKEN_PAIR_SNAPSHOT_KEY),
  )

export const getToken = () => readTokenPair().access || null
export const getRefreshToken = () => readTokenPair().refresh || null

export const setTokens = (access: string, refresh: string) => {
  // 先写原子快照，再同步单键，防止跨标签在双键更新间隙读到新 access + 旧 refresh 的撕裂状态。
  localStorage.setItem(TOKEN_PAIR_SNAPSHOT_KEY, JSON.stringify({ access, refresh }))
  localStorage.setItem(TOKEN_KEY, access)
  localStorage.setItem(REFRESH_TOKEN_KEY, refresh)
  announceTokenChange()
}

export const clearTokens = () => {
  // 先清快照再清两单键，防止并发读取从快照复活已清除的令牌。
  localStorage.removeItem(TOKEN_PAIR_SNAPSHOT_KEY)
  localStorage.removeItem(TOKEN_KEY)
  localStorage.removeItem(REFRESH_TOKEN_KEY)
  announceTokenChange()
  announceAuthSessionCleared()
}

NProgress.configure({ showSpinner: false })

let loginRedirectStarted = false

function getWebLockManager(): AuthLockManager | null {
  if (typeof navigator === 'undefined') return null
  const locks = (navigator as Navigator & { locks?: AuthLockManager }).locks
  return locks ?? null
}

function waitForTokenPairUpdate(previous: TokenPair, timeoutMs: number): Promise<TokenPair | null> {
  const current = readTokenPair()
  if (tokenPairChanged(current, previous)) return Promise.resolve(current)

  return new Promise((resolve) => {
    let settled = false
    let timer: number | undefined
    let poller: number | undefined
    const channel = getAuthChannel()

    const cleanup = () => {
      window.removeEventListener('storage', onStorage)
      channel?.removeEventListener('message', onMessage)
      if (timer !== undefined) window.clearTimeout(timer)
      if (poller !== undefined) window.clearInterval(poller)
    }

    const finish = () => {
      if (settled) return
      settled = true
      cleanup()
      const updated = readTokenPair()
      resolve(tokenPairChanged(updated, previous) ? updated : null)
    }

    const onStorage = (event: StorageEvent) => {
      if (
        event.key === AUTH_TOKEN_CHANGE_KEY ||
        event.key === TOKEN_PAIR_SNAPSHOT_KEY ||
        event.key === REFRESH_TOKEN_KEY
      ) {
        finish()
      }
    }
    const onMessage = () => finish()

    window.addEventListener('storage', onStorage)
    channel?.addEventListener('message', onMessage)
    poller = window.setInterval(() => {
      if (tokenPairChanged(readTokenPair(), previous)) finish()
    }, 100)
    timer = window.setTimeout(finish, timeoutMs)
  })
}

const refreshCoordinator = createRefreshCoordinator({
  tabID,
  readTokenPair,
  writeTokenPair: (pair) => setTokens(pair.access, pair.refresh),
  readLease: () => localStorage.getItem(AUTH_REFRESH_LOCK_KEY),
  writeLease: (raw) => localStorage.setItem(AUTH_REFRESH_LOCK_KEY, raw),
  clearLease: () => localStorage.removeItem(AUTH_REFRESH_LOCK_KEY),
  waitForTokenUpdate: waitForTokenPairUpdate,
  getWebLocks: getWebLockManager,
  lockName: AUTH_REFRESH_LOCK_NAME,
  waitMs: AUTH_REFRESH_WAIT_MS,
  recoveryWaitMs: AUTH_REFRESH_RECOVERY_WAIT_MS,
  leaseTtlMs: AUTH_REFRESH_LOCK_TTL_MS,
  leaseConfirmMs: AUTH_REFRESH_LEASE_CONFIRM_MS,
  requestRefresh: async (refreshToken) => {
    const res = await axios.post('/api/v1/refresh', { refresh_token: refreshToken })
    const payload = res.data?.data ?? res.data
    const access = payload?.access_token
    const refresh = payload?.refresh_token
    if (typeof access !== 'string' || typeof refresh !== 'string' || !access || !refresh) {
      throw new Error('refresh response did not include a token pair')
    }
    return { access, refresh }
  },
})

function setBearerHeader(config: AuthRequestConfig, accessToken: string) {
  const headers = AxiosHeaders.from(config.headers as Parameters<typeof AxiosHeaders.from>[0])
  headers.set('Authorization', `Bearer ${accessToken}`)
  config.headers = headers
}

function redirectToLogin() {
  if (loginRedirectStarted) return
  loginRedirectStarted = true
  clearTokens()
  clearActTenantId()
  window.location.href = loginPathForCurrentLocation()
}

/**
 * 供非 Axios 调用方（如 SSE fetch）在遇到 401 时复用跨标签令牌刷新协调器；
 * 刷新成功返回新 access_token，失败则返回 null 并跳转登录页。
 */
export async function refreshAccessToken(previousAccessToken?: string | null): Promise<string | null> {
  const current = readTokenPair()
  const previous: TokenPair = {
    access: previousAccessToken || current.access,
    refresh: current.refresh,
  }
  if (!previous.refresh) {
    redirectToLogin()
    return null
  }
  try {
    const tokens = await refreshCoordinator.refreshTokenPair(previous)
    return tokens.access
  } catch {
    const latest = readTokenPair()
    if (tokenPairChanged(latest, previous) && latest.access) {
      return latest.access
    }
    redirectToLogin()
    return null
  }
}

const instance: AxiosInstance = axios.create({
  baseURL: '',
  timeout: 15000,
  headers: { 'Content-Type': 'application/json' },
})

let activeProgressRequests = 0
let progressStarted = false
let progressDelayTimer: ReturnType<typeof setTimeout> | null = null
const PROGRESS_SHOW_DELAY_MS = 160

function beginProgress(config?: { silent?: boolean }) {
  if (config?.silent) return
  if (activeProgressRequests === 0 && !progressStarted && progressDelayTimer === null) {
    // 延迟启动 NProgress：快接口（<160ms）与切页秒开不触碰 DOM，避免 NProgress.set 读 offsetWidth 引发强制同步布局回流
    progressDelayTimer = setTimeout(() => {
      progressDelayTimer = null
      if (activeProgressRequests > 0) {
        progressStarted = true
        NProgress.start()
      }
    }, PROGRESS_SHOW_DELAY_MS)
  }
  activeProgressRequests += 1
}

function endProgress(config?: { silent?: boolean }) {
  if (config?.silent) return
  activeProgressRequests = Math.max(0, activeProgressRequests - 1)
  if (activeProgressRequests === 0) {
    if (progressDelayTimer !== null) {
      clearTimeout(progressDelayTimer)
      progressDelayTimer = null
    }
    if (progressStarted) {
      progressStarted = false
      NProgress.done()
    }
  }
}

instance.interceptors.request.use((config: InternalAxiosRequestConfig) => {
  const authConfig = config as InternalAxiosRequestConfig & AuthRequestConfig
  beginProgress(authConfig)
  const pair = readTokenPair()
  authConfig._authAccessToken = pair.access
  authConfig._authRefreshToken = pair.refresh
  if (pair.access) {
    config.headers.Authorization = `Bearer ${pair.access}`
  }
  const actTenant = getActTenantId()
  if (actTenant) {
    config.headers['X-Act-Tenant-ID'] = actTenant
  }
  // 设备指纹：登录前即携带，供服务端识别新设备登录
  config.headers['X-Device-ID'] = getDeviceID()
  return config
})

instance.interceptors.response.use(
  (response: AxiosResponse) => {
    endProgress(response.config as AuthRequestConfig | undefined)
    const body = response.data
    // Unwrap the standard envelope { code, message, data }. Paginated payloads
    // carry { list, total, page, page_size } inside data already.
    if (body && typeof body === 'object' && 'code' in body) {
      if (body.code !== 200) {
        if (!response.config?.silent) {
          message.error(body.message || '请求失败')
        }
        return Promise.reject(new Error(body.message || '请求失败'))
      }
      return body.data
    }
    return body
  },
  async (error) => {
    endProgress(error.config as AuthRequestConfig | undefined)
    const originalRequest = error.config as AuthRequestConfig

    if (error.response?.status === 401 && originalRequest && !originalRequest._retry && !originalRequest.skipAuthRefresh) {
      const current = readTokenPair()
      const previous: TokenPair = {
        access: originalRequest._authAccessToken || '',
        refresh: originalRequest._authRefreshToken || current.refresh,
      }
      if (!previous.refresh) {
        redirectToLogin()
        return Promise.reject(error)
      }

      originalRequest._retry = true

      try {
        const tokens = await refreshCoordinator.refreshTokenPair(previous)
        setBearerHeader(originalRequest, tokens.access)
        return instance(originalRequest)
      } catch {
        const latest = readTokenPair()
        if (tokenPairChanged(latest, previous)) {
          setBearerHeader(originalRequest, latest.access)
          return instance(originalRequest)
        }
        redirectToLogin()
        return Promise.reject(error)
      }
    }

    const msg = error.response?.data?.message || error.message || '请求失败'
    if (error.response?.status !== 401 && !originalRequest?.silent) {
      message.error(msg)
    }
    return Promise.reject(error)
  },
)

export default instance
