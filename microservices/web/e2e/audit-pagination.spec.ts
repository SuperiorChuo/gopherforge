import { expect, test } from '@playwright/test'

test('审计日志翻页保留筛选项，换条件或手动刷新时重新读取', async ({ page }) => {
  const requests: { page: number; keyword: string; metadata: string | null }[] = []
  await page.addInitScript(() => {
    localStorage.setItem('access_token', 'fixture-access')
    localStorage.setItem('refresh_token', 'fixture-refresh')
    localStorage.setItem('app_locale', 'zh')
  })
  await page.routeWebSocket('**/api/v1/**', () => {})
  await page.route('**/api/v1/**', async route => {
    const { pathname, searchParams } = new URL(route.request().url())
    let data: unknown = []
    if (pathname.endsWith('/user/me')) {
      data = { id: 1, username: 'fixture', roles: [{ code: 'super_admin' }], permissions: ['system:log:audit'] }
    }
    if (pathname.endsWith('/logs/audit')) {
      const current = Number(searchParams.get('page'))
      const keyword = searchParams.get('keyword') ?? ''
      const metadata = searchParams.get('metadata')
      requests.push({ page: current, keyword, metadata })
      data = {
        items: [{ id: current, actor_type: 'user', actor_id: '1', action: 'update', target_type: 'user', target_id: '7', summary: `记录-${keyword}-${current}`, created_at: '2026-01-01T00:00:00Z' }],
        pagination: { page: current, page_size: 10, total: 25 },
        ...(metadata === 'facets' ? { facets: { actions: ['update'], target_types: ['user'], actor_types: ['user'] } } : {}),
      }
    }
    await route.fulfill({ json: { code: 200, data } })
  })

  await page.goto('/system/audit-log')
  await expect(page.getByText('记录--1', { exact: true })).toBeVisible()
  expect(requests.at(-1)).toEqual({ page: 1, keyword: '', metadata: 'facets' })

  await page.locator('.ant-pagination-item-2').click()
  await expect(page.getByText('记录--2', { exact: true })).toBeVisible()
  expect(requests.at(-1)).toEqual({ page: 2, keyword: '', metadata: 'none' })
  await page.getByRole('combobox').first().click()
  await expect(page.locator('.ant-select-item-option-content').filter({ hasText: /^update$/ })).toBeVisible()
  await page.keyboard.press('Escape')

  await page.getByPlaceholder('搜索关键字').fill('用户')
  await page.getByRole('button', { name: '查询' }).click()
  await expect(page.getByText('记录-用户-1', { exact: true })).toBeVisible()
  expect(requests.at(-1)).toEqual({ page: 1, keyword: '用户', metadata: 'facets' })

  await Promise.all([
    page.waitForResponse(response => new URL(response.url()).pathname.endsWith('/logs/audit')),
    page.locator('.table-toolbar-extra').getByRole('button', { name: /刷新/ }).click(),
  ])
  expect(requests.at(-1)).toEqual({ page: 1, keyword: '用户', metadata: 'facets' })
})
