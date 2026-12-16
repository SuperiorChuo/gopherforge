import { expect, test, type Page } from '@playwright/test'
import { discoverScanRoutes } from '../e2e/routes'

const STANDALONE_DESKTOP_ROUTES = new Set([
  '/',
  '/login',
  '/register',
  '/forgot-password',
  '/reset-password',
  '/oauth/device',
  '/oauth2/device',
  '/oauth/sso/callback',
  '/403',
  '/404',
  '/500',
])

function toRelative(route: string): string {
  return route.replace(/^\/+/, '')
}

async function signInDemo(page: Page) {
  await page.goto('login')
  await expect(page.getByRole('img', { name: '图形验证码', exact: true })).toBeVisible({ timeout: 20_000 })
  await page.getByPlaceholder('用户名').fill('demo-release')
  await page.getByPlaceholder('密码', { exact: true }).fill('demo-only')
  await page.getByPlaceholder('验证码').fill('1234')
  await page.locator('form button[type="submit"]').click()
  await expect(page).toHaveURL(/\/gopherforge\/dashboard$/, { timeout: 20_000 })
}

async function installZeroBackendGuards(page: Page, backendRequests: string[]) {
  await page.route(/\/(?:api\/|im\/(?:ws|widget))/, (route) => {
    backendRequests.push(route.request().url())
    return route.abort()
  })
  await page.route(/\/im\//, (route) => {
    const type = route.request().resourceType()
    if (type === 'document' || type === 'script' || type === 'stylesheet' || type === 'font' || type === 'image') {
      return route.continue()
    }
    backendRequests.push(route.request().url())
    return route.abort()
  })
  await page.route(/^https?:\/\/[^/]+(?::3003\/|\/jaeger(?:\/|$))/, (route) => route.abort())
  await page.routeWebSocket('**/*', (socket) => {
    backendRequests.push(socket.url())
    socket.close()
  })
}

async function assertRouteHealthy(page: Page, route: string, isMobile = false) {
  const rel = toRelative(route)
  const resp = await page.goto(rel, { waitUntil: 'domcontentloaded' })
  if (resp) {
    expect(resp.status(), `HTTP status on ${route}`).toBeLessThan(400)
  }

  // Wait for lazy-loaded chunk + initial demo mock requests to render
  await page.waitForFunction(() => {
    const root = document.getElementById('root')
    if (!root) return false
    return (root.innerText || '').trim().length > 12
  }, { timeout: 15_000 })

  // Allow async demo mock responses (25-60ms) to populate tables/cards
  await page.waitForTimeout(160)

  const pathname = new URL(page.url()).pathname
  if (!STANDALONE_DESKTOP_ROUTES.has(route) && route !== '/m/login') {
    expect(pathname, `${route} unexpectedly redirected to ${pathname}`).not.toMatch(/^\/(?:gopherforge\/)?(?:m\/)?login$/)
    expect(pathname, `${route} unexpectedly redirected to ${pathname}`).not.toMatch(/\/(?:403|404|500)$/)
  }

  // Zero React ErrorBoundary fallback
  await expect(page.getByText('页面渲染异常'), `ErrorBoundary on ${route}`).toHaveCount(0)
  await expect(page.getByText('Something went wrong'), `English ErrorBoundary on ${route}`).toHaveCount(0)

  // Non-empty main content
  const contentLength = await page.evaluate((mobile) => {
    const container = mobile
      ? document.querySelector('.m-content, main, #root')
      : document.querySelector('main, #root')
    return ((container as HTMLElement | null)?.innerText || '').trim().length
  }, isMobile)
  expect(contentLength, `Rendered content too short on ${route}`).toBeGreaterThan(10)
}

test('all desktop routes in Demo mode render cleanly with zero pageerror, zero ErrorBoundary, and zero backend requests', async ({ page }) => {
  test.setTimeout(240_000)
  await page.setViewportSize({ width: 1440, height: 900 })

  const pageErrors: string[] = []
  const backendRequests: string[] = []
  page.on('pageerror', (err) => pageErrors.push(`${page.url()}: ${err.message}`))
  await installZeroBackendGuards(page, backendRequests)

  await signInDemo(page)

  const discovered = discoverScanRoutes()
  const desktopRoutes = Array.from(
    new Set([
      ...discovered.desktop.filter((r) => !STANDALONE_DESKTOP_ROUTES.has(r)),
      '/monitor/grafana',
      '/monitor/jaeger',
    ]),
  ).sort()

  expect(desktopRoutes.length).toBeGreaterThanOrEqual(65)

  for (const route of desktopRoutes) {
    await assertRouteHealthy(page, route, false)
  }

  expect(pageErrors, 'Uncaught pageerror exceptions across desktop routes').toEqual([])
  expect(backendRequests, 'Leaked backend requests across desktop routes').toEqual([])
})

test('v2.2.0 Demo sidebar and key domain pages render realistic mock data without fallback crashes', async ({ page }) => {
  test.setTimeout(120_000)
  await page.setViewportSize({ width: 1440, height: 900 })

  const pageErrors: string[] = []
  const backendRequests: string[] = []
  page.on('pageerror', (err) => pageErrors.push(`${page.url()}: ${err.message}`))
  await installZeroBackendGuards(page, backendRequests)

  await signInDemo(page)

  // Verify synced v2.2.0 sidebar top-level groups
  const sider = page.locator('.ant-layout-sider')
  for (const group of ['系统管理', '消息中心', '日志审计', '系统工具', '运维监控', 'AI 智能', '智能客服', '呼叫中心', '审批中心']) {
    await expect(sider.locator('.ant-menu-submenu-title', { hasText: group }).first()).toBeVisible()
  }

  // OpenAPI Docs (/system/api-docs) powered by demo fetch hook (zero backend requests!)
  await page.goto('system/api-docs')
  await expect(page.getByText('GopherForge Platform OpenAPI (Demo)')).toBeVisible()
  await expect(page.getByText('/api/v1/users').first()).toBeVisible()

  // Audit Log (/system/audit-log) with { items, pagination, facets } shape + hash chain
  await page.goto('system/audit-log')
  await expect(page.getByText('收紧登录失败锁定阈值并启用异常登录告警')).toBeVisible()

  // Department Org Chart (/system/department)
  await page.goto('system/department')
  await expect(page.getByText('技术部').first()).toBeVisible()

  // Edge Certs (/system/edge-certs)
  await page.goto('system/edge-certs')
  await expect(page.getByText('demo.gopherforge.example')).toBeVisible()

  // Webhooks (/system/webhooks)
  await page.goto('system/webhooks')
  await expect(page.getByText('SIEM 审计事件同步')).toBeVisible()

  // Notify Inbox & Templates (/system/inbox, /system/notify-templates)
  await page.goto('system/inbox')
  await expect(page.getByText('新工单指派：TK-202612-0001')).toBeVisible()
  await page.goto('system/notify-templates')
  await expect(page.getByText('ticket.assigned').first()).toBeVisible()

  // AI Knowledge, Usage & Quotas
  await page.goto('ai/knowledge')
  await expect(page.getByText('企业 OIDC / SSO 单点登录配置手册')).toBeVisible()
  await page.goto('system/ai-usage')
  await expect(page.getByText('gpt-4o-mini').first()).toBeVisible()
  await page.goto('system/ai-quotas')
  await expect(page.getByText('500K').first()).toBeVisible()

  // IM & CC flagship views
  await page.goto('im/sites')
  await expect(page.getByText('企业官网与文档中心')).toBeVisible()
  await page.goto('im/kb-misses')
  await expect(page.getByText('Okta 多租户自定义域名回调 URI 如何配置？')).toBeVisible()
  await page.goto('cc/calls')
  await expect(page.getByText('13900001001').first()).toBeVisible()
  await page.goto('cc/reports')
  await expect(page.getByText('support@default').first()).toBeVisible()
  await page.goto('cc/qc')
  await expect(page.getByText('开场礼貌，准确指导客户核对 Okta 回调配置并确认恢复正常。')).toBeVisible()

  // Authenticated RFC 8628 device authorization flow
  await page.goto('oauth/device?user_code=BCDF-GHJK')
  await expect(page.getByText('GopherForge CLI').first()).toBeVisible()

  await expect(page.getByText('页面渲染异常')).toHaveCount(0)
  expect(pageErrors).toEqual([])
  expect(backendRequests).toEqual([])
})

test('all mobile /m/* routes in Demo mode render cleanly with zero pageerror and zero ErrorBoundary', async ({ page }) => {
  test.setTimeout(180_000)
  await page.setViewportSize({ width: 390, height: 844 })

  const pageErrors: string[] = []
  const backendRequests: string[] = []
  page.on('pageerror', (err) => pageErrors.push(`${page.url()}: ${err.message}`))
  await installZeroBackendGuards(page, backendRequests)

  await signInDemo(page)

  const mobileRoutes = discoverScanRoutes().mobile.filter((r) => r !== '/m/login')
  expect(mobileRoutes.length).toBeGreaterThanOrEqual(20)

  for (const route of mobileRoutes) {
    await assertRouteHealthy(page, route, true)
  }

  expect(pageErrors, 'Uncaught pageerror exceptions across mobile routes').toEqual([])
  expect(backendRequests, 'Leaked backend requests across mobile routes').toEqual([])
})

test('public auth and result routes render cleanly in Demo mode', async ({ page }) => {
  test.setTimeout(60_000)
  await page.setViewportSize({ width: 1280, height: 800 })

  const pageErrors: string[] = []
  const backendRequests: string[] = []
  page.on('pageerror', (err) => pageErrors.push(`${page.url()}: ${err.message}`))
  await installZeroBackendGuards(page, backendRequests)

  for (const route of ['/login', '/m/login', '/register?invite=demo', '/forgot-password', '/reset-password?token=demo', '/403', '/404', '/500']) {
    await assertRouteHealthy(page, route, false)
  }

  expect(pageErrors).toEqual([])
  expect(backendRequests).toEqual([])
})
