import { expect, test } from '@playwright/test'

test.use({ serviceWorkers: 'block' })

test('个人页在确认两步验证变更后立即更新，并忽略变更前的资料', async ({ page }) => {
  let enabled = false
  let holdMenus = false
  let pendingMenus = 0
  const oldMenus = Promise.withResolvers<void>()
  const newMenus = Promise.withResolvers<void>()
  const recoveryCode = 'ABCDE-FGHIJ-KLMNO'
  const avatar = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jJv0AAAAASUVORK5CYII=', 'base64')

  await page.addInitScript(() => {
    localStorage.setItem('access_token', 'fixture-access')
    localStorage.setItem('refresh_token', 'fixture-refresh')
    localStorage.setItem('app_locale', 'zh')
  })
  await page.routeWebSocket('**/api/v1/**', () => {})
  await page.route('**/api/v1/**', async route => {
    const path = new URL(route.request().url()).pathname
    let data: unknown = []
    if (path === '/api/v1/user/me') {
      data = { id: 100, username: 'fixture-user', roles: [], permissions: ['profile:read'], totp_enabled: enabled }
    } else if (path === '/api/v1/user/menus' && holdMenus) {
      pendingMenus++
      await (pendingMenus === 1 ? oldMenus : newMenus).promise
    } else if (path === '/api/v1/files/avatar') {
      data = { url: '/avatar/fixture-image' }
    } else if (path === '/api/v1/user/2fa/setup') {
      data = { qr_code: 'data:image/png;base64,' + avatar.toString('base64') }
    } else if (path === '/api/v1/user/2fa/enable' || path === '/api/v1/user/2fa/disable') {
      if (route.request().postDataJSON().code !== '123456') {
        await route.fulfill({ status: 400, json: { code: 400, message: 'fixture rejection' } })
        return
      }
      enabled = path.endsWith('/enable')
      data = enabled ? { recovery_codes: [recoveryCode] } : null
    } else if (path.includes('logs') || path.endsWith('/messages')) {
      data = { list: [], total: 0 }
    }
    await route.fulfill({ json: { code: 200, data } })
  })

  await page.goto('/profile')
  const status = page.locator('.totp-panel-state')
  await expect(status).toHaveText('未启用')
  try {
    // 头像保存会先读取旧资料，再等菜单；清理头像的请求标志着整次刷新已经结束。
    holdMenus = true
    await page.locator('.profile-hero input[type="file"]').setInputFiles({ name: 'avatar.png', mimeType: 'image/png', buffer: avatar })
    await expect.poll(() => pendingMenus).toBe(1)
    await page.getByRole('button', { name: '启用 TOTP' }).click()
    const enable = page.getByRole('dialog', { name: '启用 TOTP' })
    await enable.getByLabel('当前密码').fill('FixturePassword12')
    await enable.getByRole('button', { name: '下一步' }).click()
    const code = enable.getByLabel('验证码', { exact: true })
    await code.fill('000000')
    const rejected = page.waitForResponse(r => r.url().endsWith('/2fa/enable') && r.status() === 400)
    await enable.getByRole('button', { name: '确认启用' }).click()
    await (await rejected).finished()
    await expect(enable).toBeVisible()
    await expect(status).toHaveText('未启用')

    await code.fill('123456')
    await enable.getByRole('button', { name: '确认启用' }).click()
    const recovery = page.getByRole('dialog', { name: '请保存您的恢复码' })
    await expect(recovery).toContainText(recoveryCode)
    await expect(status).toHaveText('已启用')
    const cleaned = page.waitForResponse(r => r.url().endsWith('/files/avatar/cleanup'))
    oldMenus.resolve()
    await (await cleaned).finished()
    await recovery.getByRole('button', { name: '我已保存' }).click()
    await expect(status).toHaveText('已启用')

    await page.getByRole('button', { name: '禁用 TOTP' }).click()
    const disable = page.getByRole('dialog', { name: '禁用 TOTP' })
    await disable.getByLabel('TOTP 验证码').fill('123456')
    await disable.getByLabel('当前密码').fill('FixturePassword12')
    await disable.locator('.ant-modal-footer .ant-btn-primary').click()
    await expect(status).toHaveText('未启用')
    expect(enabled).toBe(false)
  } finally {
    oldMenus.resolve()
    newMenus.resolve()
  }
})
