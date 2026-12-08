import { expect, test, type Page, type Route } from '@playwright/test'

async function openAssistant(page: Page) {
  const conversations = [1, 2].map(id => ({ id, title: `对话 ${id}`, updated_at: '2026-01-01T00:00:00Z' }))
  const pending = new Map<string, Route>()
  await page.addInitScript(() => {
    localStorage.setItem('access_token', 'fixture-access')
    localStorage.setItem('refresh_token', 'fixture-refresh')
    localStorage.setItem('app_locale', 'zh')
  })
  await page.routeWebSocket('**/api/v1/**', () => {})
  await page.route('**/api/v1/**', async route => {
    const url = new URL(route.request().url())
    if (url.pathname.endsWith('/messages')) {
      pending.set(url.pathname + url.search, route)
      return
    }
    let data: unknown = []
    if (url.pathname.endsWith('/user/me')) data = { id: 1, username: 'fixture', roles: [{ code: 'super_admin' }], permissions: [] }
    if (url.pathname.endsWith('/ai/status')) data = { configured: true }
    if (url.pathname.endsWith('/ai/conversations')) data = { list: conversations, total: conversations.length }
    await route.fulfill({ json: { code: 200, data } })
  })
  await page.goto('/ai/assistant')
  async function take(id: number, cursor?: number) {
    const path = `/api/v1/ai/conversations/${id}/messages` + (cursor ? `?before_id=${cursor}` : '')
    await expect.poll(() => pending.has(path)).toBe(true)
    const route = pending.get(path)!
    pending.delete(path)
    return route
  }
  return take
}

async function reply(page: Page, route: Route, text: string, more = false) {
  const received = page.waitForResponse(response => response.request() === route.request())
  await route.fulfill({ json: { code: 200, data: { list: [{ id: 10, role: 'user', content: text }], has_more: more, next_before_id: more ? 10 : 0 } } })
  await (await received).finished()
  await page.evaluate(() => new Promise<void>(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))))
}

test('切换会话后迟到的首屏响应不能替换当前正文', async ({ page }) => {
  const take = await openAssistant(page)
  await page.getByText('对话 1', { exact: true }).click()
  const stale = await take(1)
  await page.getByText('对话 2', { exact: true }).click()
  await reply(page, await take(2), '当前正文')
  await expect(page.getByText('当前正文', { exact: true })).toBeVisible()
  await reply(page, stale, '旧会话正文')
  await expect(page.getByText('当前正文', { exact: true })).toBeVisible()
  await expect(page.getByText('旧会话正文', { exact: true })).toHaveCount(0)
})

test('离开再进入同一会话会丢弃上一轮的历史分页', async ({ page }) => {
  const take = await openAssistant(page)
  await page.getByText('对话 1', { exact: true }).click()
  await reply(page, await take(1), '初次加载', true)
  await page.getByRole('button', { name: '加载更早消息' }).click()
  const stale = await take(1, 10)
  await page.getByRole('button', { name: '新建会话' }).click()
  await page.getByText('对话 1', { exact: true }).click()
  await reply(page, await take(1), '重新进入')
  await reply(page, stale, '迟到旧页', true)
  await expect(page.getByText('重新进入', { exact: true })).toBeVisible()
  await expect(page.getByText('迟到旧页', { exact: true })).toHaveCount(0)
  await expect(page.getByRole('button', { name: '加载更早消息' })).toHaveCount(0)
})
