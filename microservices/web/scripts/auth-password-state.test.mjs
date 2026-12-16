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
  let totpResult
  export function setTotpResult(value) { totpResult = value }
  export async function enableTotp() { return totpResult }
  export async function disableTotp() { return totpResult }
  export function login() {}
  export function logout() {}
  export function getToken() { return null }
  export function getRefreshToken() { return null }
  export function setTokens() {}
  export function clearTokens() {}
  export function clearActTenantId() {}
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
const { default: auth, login, fetchCurrentUser, requiredPasswordChanged, changeTotpStatus } = await import('../src/store/slices/authSlice.ts')
const { setAccount, setTotpResult } = await import(transport)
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

test('旧会话的两步验证结果不会更新新会话或返回旧恢复码', async () => {
  const store = newStore()
  const verification = { current_password: 'FixturePassword12', code: '123456' }
  for (const account of [user, { ...user, id: 20, username: 'another' }]) {
    for (const enabled of [true, false]) {
      const response = Promise.withResolvers()
      setTotpResult(response.promise)
      store.dispatch(loggedIn({ ...user, totp_enabled: !enabled }, 'first'))
      const change = store.dispatch(changeTotpStatus(enabled, verification))
      const nextUser = { ...account, totp_enabled: !enabled }
      store.dispatch(loggedIn(nextUser, 'next'))
      const before = store.getState().auth
      response.resolve(enabled ? { recovery_codes: ['fixture-code'] } : null)
      assert.equal(await change, null)
      assert.equal(store.getState().auth, before)
    }
  }
})

test('资料与权限先就绪，慢菜单在返回后更新，不覆盖刚完成的改密', async () => {
  const store = newStore()
  const waiting = Promise.withResolvers()
  setAccount({ ...user, permissions: ['profile:read'] }, waiting.promise)
  await store.dispatch(fetchCurrentUser()).unwrap()
  assert.deepEqual(store.getState().auth.permissions, ['profile:read'])
  assert.equal(store.getState().auth.userInfo.must_change_password, true)
  store.dispatch(requiredPasswordChanged(store.getState().auth.userRevision))
  waiting.resolve([{ id: 5, title: '我的菜单' }])
  await new Promise(resolve => setImmediate(resolve))
  assert.equal(store.getState().auth.userInfo.must_change_password, false)
  assert.equal(store.getState().auth.menus[0].id, 5)
})

test('新的登录不暴露旧账号菜单或权限，迟到菜单和失败的菜单均不能恢复它们', async () => {
  const store = newStore()
  const waiting = Promise.withResolvers()
  setAccount({ ...user, permissions: ['old:permission'] }, waiting.promise)
  await store.dispatch(fetchCurrentUser()).unwrap()
  store.dispatch(login.fulfilled({ access_token: 'new', refresh_token: 'next' }, 'login'))
  assert.equal(store.getState().auth.userInfo, null)
  assert.deepEqual(store.getState().auth.permissions, [])
  assert.deepEqual(store.getState().auth.menus, [])
  waiting.resolve([{ id: 7, title: '旧账号菜单' }])
  await new Promise(resolve => setImmediate(resolve))
  assert.deepEqual(store.getState().auth.menus, [])
  const rejected = Promise.withResolvers()
  setAccount({ ...user, id: 20, permissions: [] }, rejected.promise)
  await store.dispatch(fetchCurrentUser()).unwrap()
  rejected.reject(new Error('system unavailable'))
  await new Promise(resolve => setImmediate(resolve))
  assert.equal(store.getState().auth.userInfo.id, 20)
  assert.deepEqual(store.getState().auth.permissions, [])
  assert.deepEqual(store.getState().auth.menus, [])
})
