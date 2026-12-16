import { createAction, createSlice, createAsyncThunk, type PayloadAction } from '@reduxjs/toolkit'
import {
  login as loginAPI, getCurrentUser, getUserMenus, logout as logoutAPI,
  enableTotp, disableTotp, type TotpVerification,
} from '@/api/auth'
import { isAxiosError } from 'axios'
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
  menuRequestId: string | null
}

const initialState: AuthState = {
  token: getToken(),
  refreshToken: getRefreshToken(),
  userInfo: null,
  menus: [],
  permissions: [],
  loading: false,
  userRevision: 0,
  menuRequestId: null,
}

export const login = createAsyncThunk('auth/login', async (data: LoginRequest) => {
  const res = await loginAPI(data)
  if (res.access_token && res.refresh_token) {
    setTokens(res.access_token, res.refresh_token)
  }
  return res
})

export const fetchUserMenus = createAsyncThunk('auth/fetchUserMenus', () => getUserMenus())

const profileReceived = createAction<{ user: UserInfo; userRevision: number }>('auth/profileReceived')

export const fetchCurrentUser = createAsyncThunk(
  'auth/fetchCurrentUser',
  async (options: { silent?: boolean } | undefined, { getState, dispatch, signal, rejectWithValue }) => {
    const revision = () => (getState() as { auth: AuthState }).auth.userRevision
    const userRevision = revision()
    try {
      const user = await getCurrentUser({ signal, silent: options?.silent })
      if (!signal.aborted && revision() === userRevision) {
        // 身份和权限先就绪；菜单延迟、超时或临时失败不会阻塞工作区。
        dispatch(profileReceived({ user, userRevision }))
        void dispatch(fetchUserMenus())
      }
      return { user, userRevision }
    } catch (error) {
      if (options?.silent && isAxiosError(error)) {
        return rejectWithValue({ status: error.response?.status ?? 0 })
      }
      throw error
    }
  },
)

function clearAccountMenus(state: AuthState) {
  state.menus = []
  state.menuRequestId = null
}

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
        clearAccountMenus(state)
        state.userInfo = null
        state.permissions = []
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
      // 改密前发出的资料请求不能恢复强制改密标记。
      state.userRevision++
    },
    totpStatusChanged(state, action: PayloadAction<boolean>) {
      if (!state.userInfo) return
      state.userInfo.totp_enabled = action.payload
      // 切换前发出的资料请求不能覆盖刚确认的状态。
      state.userRevision++
    },
    clearAuth(state) {
      clearActTenantId()
      state.userRevision++
      state.token = null
      state.refreshToken = null
      state.userInfo = null
      clearAccountMenus(state)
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
          clearAccountMenus(state)
          state.userInfo = null
          state.permissions = []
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
      .addCase(fetchUserMenus.pending, (state, action) => {
        state.menuRequestId = action.meta.requestId
      })
      .addCase(fetchUserMenus.fulfilled, (state, action) => {
        if (state.menuRequestId !== action.meta.requestId) return
        state.menus = action.payload || []
        state.menuRequestId = null
      })
      .addCase(fetchUserMenus.rejected, (state, action) => {
        if (state.menuRequestId === action.meta.requestId) state.menuRequestId = null
      })
      .addCase(profileReceived, (state, action) => {
        if (action.payload.userRevision !== state.userRevision) return
        const previous = state.userInfo
        const { user } = action.payload
        if (previous && (
          previous.id !== user.id || previous.tenant_id !== user.tenant_id || previous.username !== user.username
        )) {
          state.userRevision++
          clearAccountMenus(state)
        }
        state.userInfo = user
        state.permissions = user.permissions || []
      })
      .addCase(logout.fulfilled, (state) => {
        state.userRevision++
        state.token = null
        state.refreshToken = null
        state.userInfo = null
        clearAccountMenus(state)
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
