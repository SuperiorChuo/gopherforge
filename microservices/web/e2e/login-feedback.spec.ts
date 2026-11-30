import { expect, test } from '@playwright/test'

test.use({ storageState: { cookies: [], origins: [] }, reducedMotion: 'reduce' })

for (const challenge of [false, true]) {
  test(`登录表单保留${challenge ? '动态码' : '密码'}被拒绝的提示`, async ({ page }) => {
    const login = '/api/v1/login'
    const rejected = challenge ? `${login}/2fa/verify` : login
    let refreshCalls = 0
    await page.route('**/api/v1/captcha', route => route.fulfill({
      json: { code: 200, data: { key: 'fixture-image', image: 'data:image/svg+xml,%3Csvg xmlns="http://www.w3.org/2000/svg"/%3E' } },
    }))
    if (challenge) {
      await page.route(`**${login}`, route => route.fulfill({
        json: { code: 200, data: { requires_totp: true, totp_challenge_id: 'fixture-challenge' } },
      }))
    }
    await page.route(`**${rejected}`, route => route.fulfill({ status: 401, json: { code: 401, message: '登录验证失败' } }))
    await page.route('**/api/v1/refresh', async route => {
      refreshCalls++
      await route.fulfill({ status: 401, json: { code: 401 } })
    })

    await page.goto('/login')
    const username = page.getByPlaceholder('用户名')
    const captcha = page.getByRole('textbox', { name: '验证码', exact: true })
    await expect(page.getByAltText('图形验证码')).toBeVisible()
    await expect(username).toBeFocused()
    await username.fill('fixture-user')
    await page.getByPlaceholder('密码', { exact: true }).fill('FixturePassword123')
    await captcha.fill('1234')
    const originalDocument = await page.evaluate(() => performance.timeOrigin)
    await test.step('表单提交收到 401', async () => {
      const submit = async () => {
        await page.locator('form button[type="submit"]').press('Enter')
        if (challenge) {
          const code = page.getByRole('textbox', { name: '6 位动态验证码' })
          await expect(code).toBeFocused()
          await code.fill('123456')
          await page.locator('form button[type="submit"]').press('Enter')
        }
      }
      await Promise.all([
        page.waitForResponse(res => res.request().method() === 'POST' && new URL(res.url()).pathname === rejected && res.status() === 401),
        submit(),
      ])
    })

    await expect(page.locator('.login-error[role="alert"]')).toHaveText(/\S/)
    if (challenge) await expect(page.getByRole('textbox', { name: '6 位动态验证码' })).toBeVisible()
    else await expect(page.getByPlaceholder('用户名')).toHaveValue('fixture-user')
    expect(await page.evaluate(() => performance.timeOrigin)).toBe(originalDocument)
    expect(refreshCalls).toBe(0)
  })
}
