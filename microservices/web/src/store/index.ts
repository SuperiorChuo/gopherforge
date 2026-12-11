import { configureStore } from '@reduxjs/toolkit'
import authReducer from './slices/authSlice'
import { notifyAuthSessionReset } from '@/utils/authLifecycle'

export const store = configureStore({
  reducer: {
    auth: authReducer,
  },
})

export type RootState = ReturnType<typeof store.getState>
export type AppDispatch = typeof store.dispatch

// 监听登出与账号/租户切换（正常 Token 续期不触发），通知 WebPhone 等跨页单例注销并清缓存。
let prevHasToken = Boolean(store.getState().auth.token)
let prevUserKey = ''

function authIdentityKey(user: RootState['auth']['userInfo']): string {
  if (!user) return ''
  return `${user.id}:${user.tenant_id ?? ''}:${user.username ?? ''}`
}

store.subscribe(() => {
  const { token, userInfo } = store.getState().auth
  const hasToken = Boolean(token)
  const userKey = authIdentityKey(userInfo)
  const loggedOut = prevHasToken && !hasToken
  const switchedUser = prevUserKey !== '' && userKey !== prevUserKey

  prevHasToken = hasToken
  if (userKey !== '' || !hasToken) {
    prevUserKey = userKey
  }

  if (loggedOut || switchedUser) {
    notifyAuthSessionReset()
  }
})
