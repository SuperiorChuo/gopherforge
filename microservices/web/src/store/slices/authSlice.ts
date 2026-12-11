import { createSlice, createAsyncThunk, type PayloadAction } from '@reduxjs/toolkit'
import {
  login as loginAPI, getCurrentUser, getUserMenus, logout as logoutAPI,
  enableTotp, disableTotp, type TotpVerification,
} from '@/api/auth'
import type { AppDispatch, RootState } from '@/store'
import { getRefreshToken, getToken, setTokens, clearTokens, clearActTenantId } from '@/utils/request'
import type { LoginRequest, LoginResponse, UserInfo, MenuItem } from '@/types'

interface AuthState {
  token: string | null
  refreshToken: string | null
  userInfo: UserInfo | null
  menus: MenuItem[]
  permissions: string[]
  loading: boolean
  userRevision: number
}

const initialState: AuthState = {
  token: getToken(),
  refreshToken: getRefreshToken(),
  userInfo: null,
  menus: [],
  permissions: [],
  loading: false,
  userRevision: 0,
}

export const login = createAsyncThunk('auth/login', async (data: LoginRequest) => {
  const res = await loginAPI(data)
  if (res.access_token && res.refresh_token) {
    setTokens(res.access_token, res.refresh_token)
  }
  return res
})

export const fetchUserMenus = createAsyncThunk('auth/fetchUserMenus', async (_, { getState }) => {
  const { userRevision } = (getState() as { auth: AuthState }).auth
  const menus = await getUserMenus().catch((): MenuItem[] => [])
  return { menus, userRevision }
})

export const fetchCurrentUser = createAsyncThunk('auth/fetchCurrentUser', async (_, { getState }) => {
  const { userRevision } = (getState() as { auth: AuthState }).auth
  // 并行拉取 /user/me 与 /user/menus（消除 1 跳冷启动串行瀑布），
  // 菜单请求自带 .catch 降级空数组，保证网关/system 瞬时异常仍不阻断身份恢复。
  const [user, menus] = await Promise.all([
    getCurrentUser(),
    getUserMenus().catch((): MenuItem[] => []),
  ])
  return { user, menus, userRevision }
})

export const logout = createAsyncThunk('auth/logout', async (_, { getState }) => {
  const state = getState() as { auth: AuthState }
  // Refresh rotates the shared token pair without necessarily updating Redux.
  const refreshToken = getRefreshToken() || state.auth.refreshToken
  try {
    if (refreshToken) await logoutAPI({ refresh_token: refreshToken })
  } finally {
    clearTokens()
    clearActTenantId()
  }
})

const authSlice = createSlice({
  name: 'auth',
  initialState,
  reducers: {
    setTokenPair(state, action: PayloadAction<{ access: string; refresh: string }>) {
      state.token = action.payload.access
      state.refreshToken = action.payload.refresh
    },
    applyLoginResult(state, action: PayloadAction<LoginResponse>) {
      if (action.payload.access_token) {
        state.userRevision++
        state.token = action.payload.access_token
      }
      if (action.payload.refresh_token) {
        state.refreshToken = action.payload.refresh_token
      }
      if (action.payload.user) {
        state.userInfo = action.payload.user
        state.permissions = action.payload.user.permissions || []
      }
    },
    requiredPasswordChanged(state, action: PayloadAction<number>) {
      if (state.userRevision !== action.payload || !state.userInfo) return
      state.userInfo.must_change_password = false
      // 改密前的资料请求可能仍在等待菜单，不能让旧快照恢复强制改密标记。
      state.userRevision++
    },
    totpStatusChanged(state, action: PayloadAction<boolean>) {
      if (!state.userInfo) return
      state.userInfo.totp_enabled = action.payload
      // 切换前读取的资料可能还在等待菜单，不能让它覆盖刚确认的状态。
      state.userRevision++
    },
    clearAuth(state) {
      clearActTenantId()
      state.userRevision++
      state.token = null
      state.refreshToken = null
      state.userInfo = null
      state.menus = []
      state.permissions = []
    },
  },
  extraReducers: (builder) => {
    builder
      .addCase(login.pending, (state) => { state.loading = true })
      .addCase(login.fulfilled, (state, action) => {
        state.loading = false
        if (action.payload.access_token) {
          state.userRevision++
          state.token = action.payload.access_token
        }
        if (action.payload.refresh_token) state.refreshToken = action.payload.refresh_token
        // 登录响应里的 user 已含 roles/permissions；必须同步 permissions，
        // 否则侧栏按权限过滤时会得到空菜单（fetchCurrentUser 在已有 userInfo 时会被跳过）。
        if (action.payload.user) {
          state.userInfo = action.payload.user
          state.permissions = action.payload.user.permissions || []
        }
      })
      .addCase(login.rejected, (state) => { state.loading = false })
      .addCase(fetchUserMenus.fulfilled, (state, action) => {
        if (action.payload.userRevision !== state.userRevision) return
        state.menus = action.payload.menus || []
      })
      .addCase(fetchCurrentUser.fulfilled, (state, action) => {
        if (action.payload.userRevision !== state.userRevision) return
        const previous = state.userInfo
        const { user } = action.payload
        if (previous && (
          previous.id !== user.id || previous.tenant_id !== user.tenant_id || previous.username !== user.username
        )) {
          state.userRevision++
        }
        state.userInfo = user
        state.menus = action.payload.menus || []
        state.permissions = user.permissions || []
      })
      .addCase(logout.fulfilled, (state) => {
        state.userRevision++
        state.token = null
        state.refreshToken = null
        state.userInfo = null
        state.menus = []
        state.permissions = []
      })
  },
})

export const changeTotpStatus = (enabled: boolean, verification?: TotpVerification, stepUpToken?: string) =>
  async (dispatch: AppDispatch, getState: () => RootState) => {
    const { userRevision } = getState().auth
    const result = enabled
      ? await enableTotp(verification as TotpVerification)
      : await disableTotp(verification, stepUpToken)
    // 账号在提交期间已切换时，旧账号的状态与恢复码都不应进入当前页面。
    if (getState().auth.userRevision !== userRevision) return null
    dispatch(authSlice.actions.totpStatusChanged(enabled))
    void dispatch(fetchCurrentUser())
    return { recoveryCodes: result?.recovery_codes ?? [] }
  }

export const { setTokenPair, applyLoginResult, clearAuth, requiredPasswordChanged } = authSlice.actions
export default authSlice.reducer
