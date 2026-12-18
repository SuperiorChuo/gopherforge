import { expect, test } from '@playwright/test'

test('Pages subpath retains demo login and deep links without backend requests', async ({ page }) => {
  const errors: string[] = []
  const backendRequests: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  await page.route(/\/(?:api|im)\//, route => {
    backendRequests.push(route.request().url())
    return route.abort()
  })
  await page.routeWebSocket('**/*', socket => {
    backendRequests.push(socket.url())
    socket.close()
  })

  const login = await page.goto('login')
  expect(login?.status()).toBe(200)
  await expect(page.getByText('演示模式 · 纯前端假数据 · 任意账号可登录')).toBeVisible()
  await expect(page.getByRole('img', { name: '图形验证码', exact: true })).toBeVisible()
  await expect(page.locator('.login-shell')).toHaveCSS('animation-name', 'none')
  await page.getByPlaceholder('用户名').fill('demo-release')
  await page.getByPlaceholder('密码', { exact: true }).fill('demo-only')
  await page.getByPlaceholder('验证码').fill('1234')
  await page.locator('form button[type="submit"]').click()
  await expect(page).toHaveURL(/\/gopherforge\/dashboard$/, { timeout: 20_000 })

  const users = await page.goto('system/user')
  expect(users?.status()).toBe(200)
  await expect(page.getByRole('main').getByText('张三', { exact: true })).toBeVisible()
  expect(errors).toEqual([])
  expect(backendRequests).toEqual([])
})

test('guard redirect returns to the source page without double-counting the Pages base', async ({ page }) => {
  // 未登录深链 → 守卫把来源（含部署 base）拼进 ?redirect= → 登录后必须回到来源页，
  // 不能双计 base 落到 /404。
  const entry = await page.goto('system/user')
  expect(entry?.status()).toBe(200)
  await expect(page).toHaveURL(/\/login\?redirect=/)
  await expect(page.getByRole('img', { name: '图形验证码', exact: true })).toBeVisible()
  expect(await page.evaluate(() => matchMedia('(prefers-reduced-motion: reduce)').matches)).toBe(true)
  await expect(page.locator('.login-shell')).toHaveCSS('animation-name', 'none')
  await page.getByPlaceholder('用户名').fill('demo-release')
  await page.getByPlaceholder('密码', { exact: true }).fill('demo-only')
  await page.getByPlaceholder('验证码').fill('1234')
  await page.locator('form button[type="submit"]').click()
  await expect(page).toHaveURL(/\/gopherforge\/system\/user$/, { timeout: 20_000 })
  await expect(page.getByRole('main').getByText('张三', { exact: true })).toBeVisible()
})

test('previously crashing Demo routes render without ErrorBoundary and subpath cross-links stay inside /gopherforge/', async ({ page }) => {
  test.setTimeout(60_000)
  await page.setViewportSize({ width: 1440, height: 900 })
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))

  // Sign in via Demo mode
  await page.goto('login')
  await expect(page.getByRole('img', { name: '图形验证码', exact: true })).toBeVisible()
  await page.getByPlaceholder('用户名').fill('demo-release')
  await page.getByPlaceholder('密码', { exact: true }).fill('demo-only')
  await page.getByPlaceholder('验证码').fill('1234')
  await page.locator('form button[type="submit"]').click()
  await expect(page).toHaveURL(/\/gopherforge\/dashboard$/, { timeout: 20_000 })

  // 1. /system/oauth2: catalog + clients + create modal scopes/grant_types
  await page.goto('system/oauth2')
  await expect(page.getByText('客户自助门户')).toBeVisible()
  await page.getByRole('button', { name: /新建应用/ }).click()
  await expect(page.getByRole('dialog')).toBeVisible()
  await page.getByRole('dialog').getByRole('button', { name: /取\s*消|Close/i }).first().click()

  // 2. /ticket -> Analytics tab
  await page.goto('ticket')
  await page.getByText('统计分析', { exact: true }).click()
  await expect(page.getByText('工单分类与高频标签')).toBeVisible()
  await expect(page.getByText('技术支持')).toBeVisible()

  // 3. /system/setting -> Snapshots drawer
  await page.goto('system/setting')
  await page.getByRole('button', { name: /版本快照/ }).click()
  await expect(page.getByText('配置版本快照与回滚')).toBeVisible()
  await expect(page.getByText('上线前基线 v2.2')).toBeVisible()

  // 4. /monitor/gateway -> overview + routes + trends
  await page.goto('monitor/gateway')
  await expect(page.getByRole('heading', { name: /网关管理/ })).toBeVisible()
  await expect(page.getByText('流量与响应趋势')).toBeVisible()
  await expect(page.getByText('auth@docker').first()).toBeVisible()

  // 5. /ai/agents -> list, detail drawer, publish modal (models+tools), approvals/triggers/evals tabs
  await page.goto('ai/agents')
  await expect(page.getByText('运维巡检与工单分诊助手')).toBeVisible()
  await expect(page.getByText('检查最近 1 小时 AI 服务 P99 波动并给出排查建议')).toBeVisible()
  await page.getByRole('button', { name: '更多操作' }).first().click()
  const publishItem = page.locator('.ant-dropdown:not(.ant-dropdown-hidden)').getByRole('menuitem', { name: '发布版本' })
  await expect(publishItem).toBeVisible()
  await publishItem.dispatchEvent('click')
  const publishDialog = page.getByRole('dialog', { name: /发布版本/ })
  await expect(publishDialog).toBeVisible()
  await expect(publishDialog.getByText('授权工具（内置 / MCP / 自定义）')).toBeVisible()
  await publishDialog.getByRole('combobox', { name: /模型/ }).click()
  await expect(page.getByText('GPT-4o Mini（演示）').first()).toBeVisible()
  await page.keyboard.press('Escape')
  await publishDialog.getByRole('button', { name: /取\s*消|Close/i }).first().click()
  await page.getByRole('tab', { name: /待办审批/ }).click()
  await expect(page.getByText('ticket.create')).toBeVisible()
  await page.getByRole('tab', { name: '高阶运维' }).click()
  await page.getByText('定时与自动触发', { exact: true }).click()
  await expect(page.getByText('每日早间巡检摘要')).toBeVisible()
  await page.getByText('评测回归', { exact: true }).click()
  await expect(page.getByText('知识库问答核心回归集').first()).toBeVisible()

  // 6. Subpath cross-module SPA links preserve /gopherforge/ base (no 404 to root /im/stats)
  await page.goto('im/desk')
  await page.getByRole('button', { name: /^统\s*计$/ }).click()
  await expect(page).toHaveURL(/\/gopherforge\/im\/stats$/)

  // 7. In-page ⌘K navigation on /system/user syncs search input
  await page.goto('system/user')
  const userSearch = page.getByPlaceholder('搜索用户名 / 邮箱 / 手机')
  await expect(userSearch).toBeVisible()
  await page.keyboard.press('Control+k')
  const cmdkInput = page.locator('.cmdk-modal input')
  await expect(cmdkInput).toBeVisible()
  await cmdkInput.fill('zhangsan')
  await page.locator('.cmdk-item').filter({ hasText: '张三 (zhangsan)' }).click()
  await expect(page).toHaveURL(/\/gopherforge\/system\/user\?keyword=zhangsan$/)
  await expect(userSearch).toHaveValue('zhangsan')

  // No ErrorBoundary or uncaught runtime TypeError anywhere
  await expect(page.getByText('页面渲染异常')).toHaveCount(0)
  expect(errors).toEqual([])
})
