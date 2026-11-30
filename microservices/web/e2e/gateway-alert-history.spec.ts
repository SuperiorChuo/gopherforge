import { expect, test, type Page, type Route } from '@playwright/test'

const gateway = '/api/v1/monitor/gateway'
const at = '2026-01-10T20:15:00Z'
const events = Array.from({ length: 13 }, (_, i) => ({
  id: 100 - i, rule_id: i < 10 ? 1 : null, rule_name: `归档规则 ${100 - i}`,
  target: 'orders@swarm', created_at: at, metric: i === 12 ? 'gateway.service.unavailable'
    : i === 11 ? 'gateway.service.p99_ms' : 'gateway.service.error_percent',
  status: i === 11 ? 'resolved' : 'firing', severity: 'warning', threshold: 5, value: 8,
  message: '历史事件', notify_status: 'skipped',
}))
const ok = (route: Route, data: unknown) => route.fulfill({ json: { code: 200, data } })

async function fixture(page: Page) {
  await page.addInitScript(() => {
    localStorage.setItem('access_token', 'local-fixture')
    localStorage.setItem('refresh_token', 'local-refresh-fixture')
    localStorage.setItem('app_locale', 'zh')
  })
  await page.routeWebSocket('**/api/v1/**', () => {})
  await page.route('**/api/v1/**', async route => {
    const url = new URL(route.request().url())
    const path = url.pathname
    if (path.endsWith('/user/me')) return ok(route, {
      id: 71, username: 'fixture', nickname: '值班', roles: [], permissions: ['system:gateway:list', 'system:alert:list'], is_platform_admin: true,
    })
    if (path === gateway) return ok(route, { routes: [], policies: [], warnings: [], metrics: {}, state: { status: 'applied' }, checked_at: at })
    if (path.endsWith('/alert-events')) {
      const size = Number(url.searchParams.get('page_size'))
      const start = (Number(url.searchParams.get('page') || 1) - 1) * size
      const query = url.searchParams.get('rule_name') || ''
      const rows = events.filter(event => event.rule_name.includes(query))
      return ok(route, { list: rows.slice(start, start + size), total: rows.length })
    }
    if (path.endsWith('/replay')) {
      const event = events.find(row => row.id === Number(path.split('/').at(-2)))!
      const mid = Date.parse(at)
      return ok(route, { metric: event.metric, target: event.target,
        firing: { ...event, value: 8, threshold: 5 }, resolved: event.status === 'resolved' ? event : null,
        trends: { service: event.target, range: '1h', start: mid - 1800000, end: mid + 1800000, step_seconds: 30,
          points: Array.from({ length: 121 }, (_, i) => ({ timestamp: mid + (i - 60) * 30000, qps: null, error_percent: 8, p99_ms: 8 })) },
      })
    }
    if (path.endsWith('/trends')) return ok(route, { service: '', range: '1h', points: [] })
    if (path.endsWith('/alert-summary')) return ok(route, { enabled: 0, firing: 0, pending: 0, no_data: 0, error: 0, checked_at: at })
    return ok(route, path.includes('/monitor/') ? { list: [], total: 0 } : [])
  })
}

for (const width of [1440, 390]) {
  test(`gateway alert replay from the second history page at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 })
    await fixture(page)
    await page.goto('/monitor/gateway')
    await page.getByRole('link', { name: '全部事件' }).click()
    await expect(page).toHaveURL(/view=events/)
    const list = page.locator('.alert-rules-page')
    await list.locator('.ant-pagination-item-2').click()
    for (const id of [90, 89]) {
      const row = list.getByRole('row').filter({ hasText: `归档规则 ${id}` })
      const response = page.waitForResponse(r => new URL(r.url()).pathname === `${gateway}/alert-events/${id}/replay`)
      await row.getByRole('button', { name: '查看现场' }).click()
      expect((await response).status()).toBe(200)
      const dialog = page.getByRole('dialog')
      await expect(dialog.getByText(`归档规则 ${id}`, { exact: true })).toBeVisible()
      await expect(dialog.locator('.gw-replay-firing')).toBeVisible()
      await expect(dialog.locator('.gw-replay-resolved')).toHaveCount(id === 89 ? 1 : 0)
      await page.keyboard.press('Escape')
      await expect(dialog).toHaveCount(0)
      await expect(list.locator('.ant-pagination-item-active')).toHaveText('2')
    }
    await expect(list.getByRole('row').filter({ hasText: '归档规则 88' }).getByRole('button', { name: '查看现场' })).toHaveCount(0)
  })
}

test('the gateway rule link and the general alerts view keep their existing behavior', async ({ page }) => {
  await fixture(page)
  await page.goto('/monitor/gateway?tab=alerts&rule_id=1')
  const list = page.locator('.alert-rules-page')
  await expect(list.getByText(/当前筛选规则 ID.*1/)).toBeVisible()
  await expect(list.getByRole('row').filter({ hasText: '归档规则 100' }).getByRole('button', { name: '查看现场' })).toBeVisible()
  await page.goto('/monitor/alerts')
  await list.getByText('事件', { exact: true }).click()
  await expect(list.getByRole('row').filter({ hasText: '归档规则 100' })).toBeVisible()
  await expect(list.getByRole('button', { name: '查看现场' })).toHaveCount(0)
})

test('a delayed initial list cannot replace filtered events', async ({ page }) => {
  await fixture(page)
  let hold!: (route: Route) => void
  const pending = new Promise<Route>(resolve => { hold = resolve })
  await page.route('**/gateway/alert-events?**', hold, { times: 1 })
  await page.goto('/monitor/gateway?tab=alerts&view=events')
  const initial = await pending
  const list = page.locator('.alert-rules-page')
  await list.getByPlaceholder('规则名称').fill('归档规则 89')
  await list.getByRole('button', { name: /查\s*询/ }).click()
  const row = list.getByRole('row').filter({ hasText: '归档规则 89' })
  await expect(row.getByRole('button', { name: '查看现场' })).toBeVisible()
  const completed = page.waitForEvent('requestfinished', req => req === initial.request())
  await ok(initial, { list: [events[0]], total: 1 })
  await completed
  await page.evaluate(() => new Promise<void>(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))))
  await expect(row).toBeVisible()
  await expect(list.getByText('归档规则 100', { exact: true })).toHaveCount(0)
})
