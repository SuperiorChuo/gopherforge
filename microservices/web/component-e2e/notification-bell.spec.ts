import { expect, test, type WebSocketRoute } from '@playwright/test'

test('announcement unread survives inbox polls; opening only clears announcements', async ({ page }) => {
  const errors: string[] = []
  const unexpected: string[] = []
  const sockets: WebSocketRoute[] = []
  let inboxCount = 2
  let countRequests = 0
  page.on('pageerror', error => errors.push(error.message))
  await page.clock.install()
  await page.route(url => url.pathname.startsWith('/api/'), async route => {
    const path = new URL(route.request().url()).pathname
    let data: unknown
    if (path === '/api/v1/ws/notifications/ticket') data = { ticket: 'test-notification-ticket' }
    else if (path === '/api/v1/notify/messages') data = { list: [], total: 0 }
    else if (path === '/api/v1/notify/messages/unread-count') {
      countRequests++
      data = { count: inboxCount }
    } else if (path === '/api/v1/notify/messages/read-all') {
      inboxCount = 0
      data = { updated: 2 }
    } else {
      unexpected.push(path)
      await route.abort()
      return
    }
    await route.fulfill({ json: { code: 200, message: 'ok', data } })
  })
  await page.routeWebSocket('**/api/v1/ws/notifications?*', socket => sockets.push(socket))
  await page.goto('/component-e2e/fixtures/notification-bell.html')
  const badge = page.locator('[data-testid="notification-bell-count"]')
  await expect(badge).toHaveAttribute('title', '2')
  await expect.poll(() => sockets.length).toBe(1)
  await page.clock.fastForward(2_000) // Leave the bounded initial announcement replay window.
  sockets[0].send(JSON.stringify({
    id: 'test-announcement', type: 'announcement', title: 'Test notice', content: 'Unread notice',
    created_at: new Date().toISOString(),
  }))
  await expect(badge).toHaveAttribute('title', '3')

  let before = countRequests
  await page.clock.fastForward(315_000)
  await expect.poll(() => countRequests).toBeGreaterThan(before)
  await expect(badge).toHaveAttribute('title', '3')

  inboxCount = 0
  before = countRequests
  await page.clock.fastForward(315_000)
  await expect.poll(() => countRequests).toBeGreaterThan(before)
  await expect(badge).toHaveAttribute('title', '1')

  inboxCount = 2
  before = countRequests
  await page.clock.fastForward(315_000)
  await expect.poll(() => countRequests).toBeGreaterThan(before)
  await expect(badge).toHaveAttribute('title', '3')
  await page.locator('.app-trigger').click()
  await expect(badge).toHaveAttribute('title', '2')
  await page.getByRole('button', { name: '全部已读', exact: true }).click()
  await expect(badge).toHaveCount(0)
  expect(unexpected).toEqual([])
  expect(errors).toEqual([])
})

test('supports bpm/ops_alert/cc labels, inbox_sync WS events, and bidirectional notify-inbox-changed sync', async ({ page }) => {
  const errors: string[] = []
  const sockets: WebSocketRoute[] = []
  let inboxCount = 3
  page.on('pageerror', error => errors.push(error.message))

  await page.route(url => url.pathname.startsWith('/api/'), async route => {
    const path = new URL(route.request().url()).pathname
    let data: unknown
    if (path === '/api/v1/ws/notifications/ticket') data = { ticket: 'test-notification-ticket-2' }
    else if (path === '/api/v1/notify/messages') {
      data = {
        list: [
          { id: 101, type: 'bpm', title: '报销审批待办', content: '请及时审批', created_at: new Date().toISOString() },
          { id: 102, type: 'ops_alert', title: 'CPU 告警', content: 'CPU > 90%', created_at: new Date().toISOString() },
          { id: 103, type: 'cc', title: '未接来电', content: '分机 1001', created_at: new Date().toISOString() },
        ],
        total: 3,
      }
    } else if (path === '/api/v1/notify/messages/unread-count') {
      data = { count: inboxCount }
    } else {
      await route.abort()
      return
    }
    await route.fulfill({ json: { code: 200, message: 'ok', data } })
  })
  await page.routeWebSocket('**/api/v1/ws/notifications?*', socket => sockets.push(socket))

  await page.goto('/component-e2e/fixtures/notification-bell.html')
  const badge = page.locator('[data-testid="notification-bell-count"]')
  await expect(badge).toHaveAttribute('title', '3')
  await expect.poll(() => sockets.length).toBe(1)

  // Listen for outgoing domain refresh events triggered by WS inbox pushes.
  await page.evaluate(() => {
    const w = window as unknown as { __events?: string[] }
    w.__events = []
    for (const name of ['bpm-tasks-refresh', 'monitor-alerts-refresh', 'notify-inbox-changed']) {
      window.addEventListener(name, () => w.__events!.push(name))
    }
  })

  sockets[0].send(JSON.stringify({
    id: 'inbox-201', type: 'bpm', title: '新审批单', content: '待审批',
    created_at: new Date().toISOString(),
  }))
  await expect(badge).toHaveAttribute('title', '4')
  const eventsAfterBpm = await page.evaluate(() => (window as unknown as { __events: string[] }).__events)
  expect(eventsAfterBpm).toContain('bpm-tasks-refresh')
  expect(eventsAfterBpm).toContain('notify-inbox-changed')

  // External inbox page marks items read -> bell refreshes unread count immediately.
  inboxCount = 1
  await page.evaluate(() => {
    window.dispatchEvent(new CustomEvent('notify-inbox-changed', { detail: { source: 'inbox' } }))
  })
  await expect(badge).toHaveAttribute('title', '1')

  // WS inbox_sync event refreshes unread count without creating a fake announcement item.
  inboxCount = 0
  sockets[0].send(JSON.stringify({
    id: 'inbox-sync-1', type: 'inbox_sync', title: '', content: 'read_all',
    created_at: new Date().toISOString(),
  }))
  await expect(badge).toHaveCount(0)

  // Open popover and verify bpm / ops_alert / cc type tags render with distinct labels.
  await page.locator('.app-trigger').click()
  await expect(page.locator('.notice-bell-panel').getByText('审批', { exact: true })).toBeVisible()
  await expect(page.locator('.notice-bell-panel').getByText('告警', { exact: true })).toBeVisible()
  await expect(page.locator('.notice-bell-panel').getByText('呼叫', { exact: true })).toBeVisible()
  expect(errors).toEqual([])
})
