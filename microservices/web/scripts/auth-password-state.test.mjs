import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { test } from 'node:test'
import { configureStore } from '@reduxjs/toolkit'

// The store is exercised with its real actions and thunk. Replace browser storage
// and transport at the import boundary so no login, network or DOM is needed.
const transport = new URL('data:text/javascript,' + encodeURIComponent(`
  export let user, menus
  export function setAccount(value, menuResult = []) { user = value; menus = menuResult }
  export async function getCurrentUser() { return user }
  export async function getUserMenus() { return menus }
  export function login() {}
  export function logout() {}
  export function getToken() { return null }
  export function getRefreshToken() { return null }
  export function setTokens() {}
  export function clearTokens() {}
`)).href
const hooks = registerHooks({
  resolve(specifier, context, next) {
    if (specifier === '@/api/auth' || specifier === '@/utils/request') {
      return { url: transport, shortCircuit: true }
    }
    return next(specifier, context)
  },
})
Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: { getItem: () => null } })
const { default: auth, login, fetchCurrentUser, requiredPasswordChanged } = await import('../src/store/slices/authSlice.ts')
const { setAccount } = await import(transport)
hooks.deregister()

const user = { id: 19, username: 'fixture', tenant_id: 1, must_change_password: true }
const loggedIn = (user, token) => login.fulfilled({ user, access_token: token, refresh_token: 'refresh' }, 'fixture')
const newStore = () => configureStore({ reducer: { auth } })

test('改密成功后忽略更早读取的用户资料，新请求仍可重新要求改密', async () => {
  const store = newStore()
  const waitingMenus = Promise.withResolvers()
  setAccount(user, waitingMenus.promise)
  store.dispatch(loggedIn(user, 'first'))
  const fetching = store.dispatch(fetchCurrentUser())
  const revision = store.getState().auth.userRevision
  store.dispatch(requiredPasswordChanged(revision))
  assert.equal(store.getState().auth.userInfo.must_change_password, false)
  waitingMenus.resolve([])
  await fetching.unwrap()
  assert.equal(store.getState().auth.userInfo.must_change_password, false)

  setAccount(user)
  await store.dispatch(fetchCurrentUser()).unwrap()
  assert.equal(store.getState().auth.userInfo.must_change_password, true)
})

test('旧会话的改密结果不能解除同账号重新登录或其他账号的改密要求', () => {
  const store = newStore()
  store.dispatch(loggedIn(user, 'first'))
  const revision = store.getState().auth.userRevision
  for (const account of [user, { ...user, id: 20, username: 'another' }]) {
    store.dispatch(loggedIn(account, 'next'))
    store.dispatch(requiredPasswordChanged(revision))
    assert.equal(store.getState().auth.userInfo.id, account.id)
    assert.equal(store.getState().auth.userInfo.must_change_password, true)
  }
})
