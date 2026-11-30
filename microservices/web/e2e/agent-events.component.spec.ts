import type { Page } from '@playwright/test'
import { test, expect, isolateRequests, mountAgent } from './fixtures/agent-component'

function details(count: number, after = 0) {
  const events = Array.from({ length: count }, (_, i) => ({ id: i + 1, run_id: 77, type: `event.${i + 1}`, occurred_at: '2026-09-08T00:00:00Z' }))
    .filter(event => event.id > after).slice(0, 200)
  return {
    run: { id: 77, status: count === 201 ? 'running' : 'failed' },
    events, events_has_more: (events.at(-1)?.id ?? after) < count,
    events_next_cursor: events.at(-1)?.id ?? after,
  }
}

async function mountEvents(page: Page, state: { count: number; fail: boolean }) {
  const cursors: number[] = []
  await page.route('**/api/v1/ai/agent-kernel/runs/77?*', route => {
    const cursor = Number(new URL(route.request().url()).searchParams.get('after_id'))
    cursors.push(cursor)
    if (state.fail) {
      state.fail = false
      return route.fulfill({ status: 500, json: { code: 500, message: 'fixture page failure' } })
    }
    return route.fulfill({ json: { code: 200, data: details(state.count, cursor) } })
  })
  await mountAgent(page, { kind: 'events', details: details(state.count) })
  const panel = page.getByRole('region', { name: '事件分页' })
  await expect(panel.getByText('event.1', { exact: true })).toBeVisible()
  await expect(panel.locator('.ant-timeline-item')).toHaveCount(200)
  return { panel, cursors }
}

test('[events-tail] 尾批追加事件原位刷新，父详情刷新不重置游标', async ({ page }) => {
  const state = { count: 201, fail: false }
  const { panel, cursors } = await mountEvents(page, state)
  await panel.getByRole('button', { name: '下一批事件' }).click()
  await expect(panel.getByText('event.201', { exact: true })).toBeVisible()
  await expect(panel.locator('.ant-timeline-item')).toHaveCount(1)
  await expect(panel.getByRole('button', { name: '下一批事件' })).toBeDisabled()
  state.count = 203
  await page.evaluate(value => window.renderEvents(value as Parameters<typeof window.renderEvents>[0]), details(203))
  await expect(panel.getByText('event.201', { exact: true })).toBeVisible()
  await expect(panel.getByText('event.1', { exact: true })).toHaveCount(0)
  await panel.getByRole('button', { name: '刷新当前批次' }).click()
  await expect(panel.getByText('event.203', { exact: true })).toBeVisible()
  await expect(panel.locator('.ant-timeline-item')).toHaveCount(3)
  expect(cursors).toEqual([200, 200])
})

test('[events-retry] 分页失败保留旧批，重试同游标并保持DOM有界', async ({ page }) => {
  const { panel, cursors } = await mountEvents(page, { count: 401, fail: true })
  await panel.getByRole('button', { name: '下一批事件' }).click()
  await expect(panel.getByText('事件加载失败，已保留当前批次')).toBeVisible()
  await expect(panel.getByText('event.1', { exact: true })).toBeVisible()
  await expect(panel.locator('.ant-timeline-item')).toHaveCount(200)
  await panel.getByRole('button', { name: /重\s*试/ }).click()
  await expect(panel.getByText('event.201', { exact: true })).toBeVisible()
  await expect(panel.getByText('事件加载失败，已保留当前批次')).toHaveCount(0)
  await expect(panel.getByText('event.1', { exact: true })).toHaveCount(0)
  await expect(panel.locator('.ant-timeline-item')).toHaveCount(200)
  await panel.getByRole('button', { name: '下一批事件' }).click()
  await expect(panel.getByText('event.401', { exact: true })).toBeVisible()
  await expect(panel.locator('.ant-timeline-item')).toHaveCount(1)
  await expect(panel.getByRole('button', { name: '下一批事件' })).toBeDisabled()
  await panel.getByRole('button', { name: '返回首批' }).click()
  await expect(panel.getByText('event.1', { exact: true })).toBeVisible()
  await expect(panel.locator('.ant-timeline-item')).toHaveCount(200)
  expect(cursors).toEqual([200, 200, 400])
})

test('[network-isolation] 未声明API、写请求和外部请求在浏览器内阻断', async ({ browser, baseURL }) => {
  const context = await browser.newContext({ serviceWorkers: 'block' })
  try {
    const rejected = await isolateRequests(context, baseURL!)
    const page = await context.newPage()
    await page.route('**/isolation-probe', route => route.fulfill({ contentType: 'text/html', body: '<!doctype html><title>Fixture</title>' }))
    await page.goto(`${baseURL}/isolation-probe`)
    const outcomes = await page.evaluate(async () => {
      const results: boolean[] = []
      for (const [url, method] of [
        ['/api/unhandled', 'GET'], ['/api/forbidden-write', 'POST'], ['https://example.invalid/blocked', 'GET'],
      ]) {
        try { await fetch(url, { method }); results.push(true) } catch { results.push(false) }
      }
      return results
    })
    expect(outcomes).toEqual([false, false, false])
    expect(rejected).toEqual([
      `GET ${baseURL}/api/unhandled`, `POST ${baseURL}/api/forbidden-write`, 'GET https://example.invalid/blocked',
    ])
  } finally {
    await context.close()
  }
})
