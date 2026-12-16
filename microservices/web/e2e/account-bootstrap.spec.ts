import { expect, test, type Page } from '@playwright/test'

const account = { id: 10, username: 'fixture', nickname: '离线账号', roles: [], permissions: [] }
const layouts = [
  { name: '桌面', page: '/profile', ready: '.profile-hero', login: '/login' },
  { name: '手机', page: '/m/me', ready: '.m-tabbar', login: '/m/login' },
]

async function fixture(page: Page) {
  const state = { reads: 0, menus: 0, failures: 0, status: 503, required: false, delayMenu: Promise.resolve() }
  await page.addInitScript(() => {
    if (!sessionStorage.getItem('prepared')) {
      localStorage.setItem('access_token', 'fixture-access')
      localStorage.setItem('refresh_token', 'fixture-refresh')
      localStorage.setItem('app_locale', 'zh')
      sessionStorage.setItem('prepared', '1')
    }
  })
  await page.routeWebSocket('**/*', socket => socket.close())
  await page.route('**/api/v1/**', async route => {
    const url = new URL(route.request().url()).pathname
    if (url.endsWith('/user/me') && ++state.reads <= state.failures) {
      return route.fulfill({ status: state.status, json: { code: state.status, message: 'fixture account unavailable' } })
    }
    let data: unknown = []
    if (url.endsWith('/user/me')) data = { ...account, must_change_password: state.required }
    if (url.endsWith('/user/menus')) {
      state.menus++
      await state.delayMenu
    }
    if (url.includes('logs')) data = { list: [], total: 0 }
    if (url.endsWith('/captcha')) data = { key: 'fixture', image: '' }
    return route.fulfill({ json: { code: 200, data } })
  })
  return state
}

for (const layout of layouts) {
  test.describe(layout.name, () => {
    test('资料暂时失败后自动恢复', async ({ page }) => {
      const state = await fixture(page)
      state.failures = 1
      await page.goto(layout.page)
      await expect(page.locator(layout.ready)).toBeVisible()
      expect(state.reads).toBe(2)
    })
    test('有限重试结束，用户可手动重试并留在原页', async ({ page }) => {
      const state = await fixture(page)
      state.failures = 3
      await page.goto(layout.page)
      const retry = page.getByRole('button', { name: /^重\s*试$/ })
      await expect(retry).toBeVisible()
      expect(state.reads).toBe(3)
      await retry.click()
      await expect(page.locator(layout.ready)).toBeVisible()
      expect(state.reads).toBe(4)
      expect(new URL(page.url()).pathname).toBe(layout.page)
    })
    test('拒绝访问后可返回登录入口并清除本地凭据', async ({ page }) => {
      const state = await fixture(page)
      state.status = 403
      state.failures = 1
      await page.goto(layout.page)
      await page.getByRole('button', { name: '重新登录' }).click()
      // The mobile login route forwards to the common login screen.
      await expect(page).toHaveURL(url => url.pathname === layout.login || url.pathname === '/login')
      expect(await page.evaluate(() => localStorage.getItem('access_token'))).toBe(null)
      expect(state.reads).toBe(1)
    })
    test('菜单滞后仍能看到强制改密', async ({ page }) => {
      const state = await fixture(page)
      const waiting = Promise.withResolvers<void>()
      state.delayMenu = waiting.promise
      state.required = true
      try {
        await page.goto(layout.page)
        await expect(page.getByText('首次登录请修改密码', { exact: true })).toBeVisible()
        expect(state.reads).toBe(1)
        expect(state.menus).toBe(1)
      } finally {
        waiting.resolve()
      }
    })
  })
}

for (const layout of layouts) {
  test(`${layout.name}已恢复账号资料时，慢菜单不阻塞原页面`, async ({ page }) => {
    const state = await fixture(page)
    const waiting = Promise.withResolvers<void>()
    state.delayMenu = waiting.promise
    try {
      await page.goto(layout.page)
      await expect(page.locator(layout.ready)).toBeVisible()
      expect(state.reads).toBe(1)
    } finally {
      waiting.resolve()
    }
  })
}

test('桌面菜单未返回时，受保护页面按用户权限拒绝访问', async ({ page }) => {
  const state = await fixture(page)
  const waiting = Promise.withResolvers<void>()
  state.delayMenu = waiting.promise
  try {
    await page.goto('/system/user')
    await expect(page).toHaveURL(url => url.pathname === '/403')
    expect(state.reads).toBe(1)
  } finally {
    waiting.resolve()
  }
})
