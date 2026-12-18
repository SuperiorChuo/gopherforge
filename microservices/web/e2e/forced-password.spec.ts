import { expect, test, type Locator, type Page } from '@playwright/test'

const current = 'FixtureOld12'
const replacement = 'FixtureNew34'
const user = { id: 100, username: 'fixture-user', nickname: '测试账号', status: 1,
  roles: [{ id: 1, name: '测试管理员', code: 'super_admin' }], permissions: ['profile:read'] }

type Scenario = 'required' | 'already-changed' | 'profile-unavailable' | 'history' | 'incorrect'
const rejection = {
  history: { error_code: 'AUTH_PASSWORD_RECENTLY_USED', message: 'new password was recently used' },
  incorrect: { error_code: 'AUTH_OLD_PASSWORD_INCORRECT', message: 'old password is incorrect' },
}

async function mockAccount(page: Page, path: string, scenario: Scenario, required = scenario !== 'already-changed') {
  const requests: Array<{ old_password: string; new_password: string }> = []
  let saved = false
  await page.addInitScript(() => {
    localStorage.setItem('access_token', 'fixture-access')
    localStorage.setItem('refresh_token', 'fixture-refresh')
    localStorage.setItem('app_locale', 'zh')
  })
  // The account shell also opens notification sockets; fixtures need no backend connection.
  await page.routeWebSocket('**/api/v1/**', () => {})
  await page.route('**/api/v1/**', async route => {
    const req = route.request()
    const endpoint = new URL(req.url()).pathname
    let data: unknown = []
    if (endpoint === '/api/v1/user/password' && req.method() === 'PUT') {
      const body = req.postDataJSON()
      requests.push(body)
      const error = body.old_password !== current ? rejection.incorrect
        : scenario === 'history' && body.new_password === replacement ? rejection.history : null
      if (error) {
        await route.fulfill({ status: 400, json: { code: 400, ...error } })
        return
      }
      saved = true
      data = null
    } else if (endpoint === '/api/v1/user/me') {
      if (saved && scenario === 'profile-unavailable') {
        await route.fulfill({ status: 503, json: { code: 503, message: '账号资料暂时无法读取' } })
        return
      }
      data = { ...user, must_change_password: required && !saved }
    } else if (endpoint === '/api/v1/files/avatar') {
      data = { url: '/avatar/fixture-image' }
    } else if (endpoint.includes('logs')) {
      data = { list: [], total: 0 }
    }
    await route.fulfill({ json: { code: 200, message: 'ok', data } })
  })
  await page.goto(path)
  return requests
}

async function submit(form: Locator, next: string, previous = current, confirm = next) {
  await form.locator('input[id$="old_password"]').fill(previous)
  await form.locator('input[id$="new_password"]').fill(next)
  await form.locator('input[id$="confirm_password"]').fill(confirm)
  await form.getByRole('button', { name: '确认修改' }).click()
}

const layouts = [
  { name: '桌面', path: '/profile', viewport: { width: 1280, height: 850 },
    form: (page: Page) => page.getByRole('dialog', { name: /修改.*密码/ }), ready: '.app-user-name' },
  { name: '手机', path: '/m/me', viewport: { width: 390, height: 844 },
    form: (page: Page) => page.locator('.m-force-card'), ready: '.m-tabbar' },
]

for (const layout of layouts) {
  test.describe(layout.name, () => {
    test.use({ viewport: layout.viewport, serviceWorkers: 'block' })

    test('普通账号正常进入页面', async ({ page }) => {
      const requests = await mockAccount(page, layout.path, 'already-changed')
      await expect(page.locator(layout.ready)).toBeVisible()
      await expect(layout.form(page)).toBeHidden()
      expect(requests).toHaveLength(0)
    })

    for (const [name, scenario, next] of [
      ['8 字节密码', 'required', 'Abcde123'],
      ['128 字节密码', 'required', 'Aa1' + 'x'.repeat(125)],
      ['改密后读取资料失败', 'profile-unavailable', replacement],
    ] as const) {
      test(name, async ({ page }) => {
        const requests = await mockAccount(page, layout.path, scenario)
        const form = layout.form(page)
        await submit(form, next)
        await expect(form).toBeHidden()
        await expect(page.locator(layout.ready)).toBeVisible()
        await expect(page).toHaveURL(url => url.pathname === layout.path)
        expect(requests).toEqual([{ old_password: current, new_password: next }])
      })
    }

    for (const [name, next, confirmation] of [
      ['7 字节', 'Abcd123'], ['129 字节', 'Aa1' + 'x'.repeat(126)],
      ['多字节超过上限', 'Aa1' + '中'.repeat(42)], ['仅数字', '123456789'],
      ['缺大写', 'abcde123'], ['缺小写', 'ABCDE123'], ['缺数字', 'Abcdefgh'],
      ['确认不一致', replacement, 'Different45'],
    ] as const) {
      test(`${name}在表单拦截`, async ({ page }) => {
        const requests = await mockAccount(page, layout.path, 'required')
        const form = layout.form(page)
        await submit(form, next, current, confirmation)
        await expect(form.locator('.ant-form-item-explain-error').first()).toBeVisible()
        await expect(form).toBeVisible()
        expect(requests).toHaveLength(0)
      })
    }

    for (const scenario of ['history', 'incorrect'] as const) {
      test(`服务端拒绝 ${scenario} 只提示一次且可重试`, async ({ page }) => {
        const requests = await mockAccount(page, layout.path, scenario)
        const form = layout.form(page)
        await submit(form, replacement, scenario === 'incorrect' ? 'WrongPassword12' : current)
        const errors = page.locator('.ant-message-error:visible, .ant-form-item-explain-error:visible')
        await expect(errors.first()).toContainText(scenario === 'history'
          ? /recently|最近|近期|历史|使用过/ : /old password|当前密码|原密码|旧密码/i)
        await expect(form.getByRole('button', { name: '确认修改' })).toBeEnabled()
        await expect(errors).toHaveCount(1)
        await expect(form).toBeVisible()
        expect(requests).toHaveLength(1)

        await submit(form, 'RetryPassword78')
        await expect(form).toBeHidden()
        expect(requests).toHaveLength(2)
      })
    }
  })
}

test('改密前发出的同账号资料请求延迟返回，仍保持已改密状态', async ({ page }) => {
  const desktop = layouts[0]
  const requests = await mockAccount(page, desktop.path, 'already-changed')
  const save = page.locator('form').filter({ has: page.getByLabel('昵称') }).getByRole('button', { name: /^保\s*存$/ })
  await expect(save).toBeVisible({ timeout: 15_000 })
  let reads = 0
  let releaseDelayed!: () => void
  const delayed = new Promise<void>(resolve => { releaseDelayed = resolve })
  await page.route('**/api/v1/user/me', async route => {
    const number = ++reads
    if (number > 2) return route.fallback()
    if (number === 1) await delayed
    await route.fulfill({ json: { code: 200, data: { ...user, must_change_password: true } } })
  })

  // Uploading an avatar and saving the profile each starts a fresh /me read.
  const form = desktop.form(page)
  try {
    await page.locator('.profile-hero input[type="file"]').setInputFiles({
      name: 'avatar.png', mimeType: 'image/png', buffer: Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jJv0AAAAASUVORK5CYII=', 'base64'),
    })
    await expect.poll(() => reads).toBe(1)
    await save.click()
    await expect(form).toBeVisible()
    await submit(form, replacement)
    await expect(form).toBeHidden()
    expect(requests).toHaveLength(1)

    // Avatar cleanup runs after the stale profile thunk and its reducer have finished.
    const cleanup = page.waitForResponse(response => new URL(response.url()).pathname === '/api/v1/files/avatar/cleanup')
    releaseDelayed()
    await (await cleanup).finished()
    await page.evaluate(() => new Promise<void>(resolve =>
      requestAnimationFrame(() => requestAnimationFrame(() => resolve()))))
    await expect(form).toBeHidden()
    await expect(page.locator(desktop.ready)).toBeVisible()
  } finally {
    releaseDelayed()
  }
})

for (const mobile of [false, true]) {
  test(`${mobile ? '手机' : '桌面'}个人中心主动改密时校验字节和复杂度，准确提示服务端错误`, async ({ page }) => {
    const requests = await mockAccount(page, mobile ? '/m/me/password' : '/profile', 'history', false)
    const scope = mobile
      ? page.locator('.m-sheet-card').filter({ has: page.getByRole('heading', { name: '修改密码' }) })
      : page.locator('form').filter({ has: page.locator('input[id$="old_password"]') })
    const inputs = scope.locator('input[type="password"]')
    const button = scope.getByRole('button', { name: mobile ? '确认修改' : /^保\s*存$/ })
    await inputs.nth(0).fill(current)
    async function send(next: string) {
      await inputs.nth(1).fill(next)
      await inputs.nth(2).fill(next)
      await button.click()
    }
    for (const next of ['Abcd123', '123456789', 'Aa1' + '界'.repeat(42)]) {
      await send(next)
      await expect(page.locator('.ant-message-error:visible, .ant-form-item-explain-error:visible').last()).toContainText('8–128')
      expect(requests).toHaveLength(0)
    }
    await send(replacement)
    const historyError = page.getByText('这个密码近期使用过，请选择不同的新密码。', { exact: true })
    await expect(historyError).toBeVisible()
    await expect(historyError).toHaveCount(1)
    await expect(page.getByText('new password was recently used', { exact: true })).toHaveCount(0)
    expect(requests).toHaveLength(1)
    await inputs.nth(0).fill('WrongPassword12')
    await send('FreshPassword12')
    await expect(page.getByText('当前密码不正确', { exact: true })).toBeVisible()
    await expect(page.getByText('old password is incorrect', { exact: true })).toHaveCount(0)
    expect(requests).toHaveLength(2)
    await inputs.nth(0).fill(current)
    const max = 'Aa1' + 'x'.repeat(125)
    await send(max)
    await expect.poll(() => requests.length).toBe(3)
    expect(requests[2]).toEqual({ old_password: current, new_password: max })
    if (mobile) await expect(page).toHaveURL(url => url.pathname === '/m/me')
    else await expect(inputs.nth(0)).toHaveValue('')
  })
}
