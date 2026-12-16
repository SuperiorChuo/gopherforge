import { expect, test } from '@playwright/test'

test.use({ serviceWorkers: 'block' })

test('non-admin ⌘K search skips ticket/user endpoints and shows zero 403 error toasts', async ({ page }) => {
  const errors: string[] = []
  const entityRequests: string[] = []
  page.on('pageerror', error => errors.push(error.message))

  await page.addInitScript(() => {
    localStorage.setItem('access_token', 'fixture-access')
    localStorage.setItem('refresh_token', 'fixture-refresh')
    localStorage.setItem('app_locale', 'zh')
  })
  await page.routeWebSocket('**/api/v1/**', () => {})
  await page.route('**/api/v1/**', async route => {
    const path = new URL(route.request().url()).pathname
    if (path === '/api/v1/user/me') {
      await route.fulfill({
        json: {
          code: 200,
          data: { id: 200, username: 'viewer', nickname: '普通成员', roles: [{ id: 3, name: '访客', code: 'viewer' }], permissions: ['profile:read'] },
        },
      })
      return
    }
    if (path === '/api/v1/user/menus') {
      await route.fulfill({ json: { code: 200, data: [] } })
      return
    }
    if (path === '/api/v1/ticket/tickets' || path === '/api/v1/users') {
      entityRequests.push(path)
      await route.fulfill({ status: 403, json: { code: 403, message: '权限不足' } })
      return
    }
    if (path === '/api/v1/ticket/stats') {
      await route.fulfill({ json: { code: 200, data: { open: 0, in_progress: 0, resolved: 0, closed: 0, overdue: 0, mine_open: 0, mine_overdue: 0 } } })
      return
    }
    if (path === '/api/v1/notify/messages/unread-count') {
      await route.fulfill({ json: { code: 200, data: { count: 0 } } })
      return
    }
    await route.fulfill({ json: { code: 200, data: { list: [], total: 0 } } })
  })

  await page.goto('/profile')
  await expect(page.getByText('普通成员')).toBeVisible()

  await page.keyboard.press('Control+k')
  const cmdkInput = page.locator('.cmdk-modal input')
  await expect(cmdkInput).toBeVisible()
  await cmdkInput.fill('admin')
  await page.waitForTimeout(450)

  expect(entityRequests).toEqual([])
  await expect(page.locator('.ant-message-error')).toHaveCount(0)
  expect(errors).toEqual([])
})

test('⌘K silent mode suppresses 403 toasts and syncs UserPage search input on in-page navigation', async ({ page }) => {
  const errors: string[] = []
  let ticketSearchAttempted = false
  page.on('pageerror', error => errors.push(error.message))

  await page.addInitScript(() => {
    localStorage.setItem('access_token', 'fixture-access')
    localStorage.setItem('refresh_token', 'fixture-refresh')
    localStorage.setItem('app_locale', 'zh')
  })
  await page.routeWebSocket('**/api/v1/**', () => {})
  await page.route('**/api/v1/**', async route => {
    const url = new URL(route.request().url())
    const path = url.pathname
    if (path === '/api/v1/user/me') {
      await route.fulfill({
        json: {
          code: 200,
          data: {
            id: 1,
            username: 'ops',
            nickname: '运营',
            roles: [{ id: 2, name: '运营', code: 'ops' }],
            permissions: ['system:user:list', 'ticket:read'],
          },
        },
      })
      return
    }
    if (path === '/api/v1/user/menus') {
      await route.fulfill({
        json: {
          code: 200,
          data: [
            {
              id: 10,
              name: 'system',
              title: '系统管理',
              path: '/system',
              status: 1,
              hidden: 0,
              children: [{ id: 11, name: 'user', title: '用户管理', path: '/system/user', status: 1, hidden: 0, permission: 'system:user:list', children: [] }],
            },
          ],
        },
      })
      return
    }
    if (path === '/api/v1/ticket/tickets') {
      ticketSearchAttempted = true
      await route.fulfill({ status: 403, json: { code: 403, message: '权限不足' } })
      return
    }
    if (path === '/api/v1/users') {
      const kw = (url.searchParams.get('keyword') || '').toLowerCase()
      const all = [
        { id: 1, username: 'admin', nickname: '管理员', email: 'admin@example.com', status: 1, roles: [], created_at: '2026-01-01T00:00:00Z' },
        { id: 2, username: 'zhangsan', nickname: '张三', email: 'zhangsan@example.com', status: 1, roles: [], created_at: '2026-01-01T00:00:00Z' },
      ]
      const list = kw ? all.filter((u) => u.username.includes(kw) || u.nickname.includes(kw)) : all
      await route.fulfill({ json: { code: 200, data: { list, total: list.length, page: 1, page_size: 10 } } })
      return
    }
    if (path === '/api/v1/ticket/stats') {
      await route.fulfill({ json: { code: 200, data: { open: 0, in_progress: 0, resolved: 0, closed: 0, overdue: 0, mine_open: 0, mine_overdue: 0 } } })
      return
    }
    if (path === '/api/v1/notify/messages/unread-count') {
      await route.fulfill({ json: { code: 200, data: { count: 0 } } })
      return
    }
    await route.fulfill({ json: { code: 200, data: { list: [], total: 0 } } })
  })

  await page.goto('/system/user')
  const searchInput = page.getByPlaceholder('搜索用户名 / 邮箱 / 手机')
  await expect(searchInput).toBeVisible()
  await expect(searchInput).toHaveValue('')

  await page.keyboard.press('Control+k')
  const cmdkInput = page.locator('.cmdk-modal input')
  await expect(cmdkInput).toBeVisible()
  await cmdkInput.fill('zhangsan')

  const userHit = page.locator('.cmdk-item').filter({ hasText: '张三 (zhangsan)' })
  await expect(userHit).toBeVisible()
  expect(ticketSearchAttempted).toBe(true)
  // Even though /api/v1/ticket/tickets returned 403, silent:true prevents global error toast
  await expect(page.locator('.ant-message-error')).toHaveCount(0)

  await userHit.click()
  await expect(page).toHaveURL(/\/system\/user\?keyword=zhangsan$/)
  await expect(searchInput).toHaveValue('zhangsan')
  expect(errors).toEqual([])
})

test('mobile /m offline mode renders only one offline banner without desktop overlap', async ({ page }) => {
  await page.addInitScript(() => {
    localStorage.setItem('access_token', 'fixture-access')
    localStorage.setItem('refresh_token', 'fixture-refresh')
    localStorage.setItem('app_locale', 'zh')
  })
  await page.routeWebSocket('**/api/v1/**', () => {})
  await page.route('**/api/v1/**', async route => {
    const path = new URL(route.request().url()).pathname
    if (path === '/api/v1/user/me') {
      await route.fulfill({
        json: { code: 200, data: { id: 1, username: 'admin', nickname: '管理员', roles: [{ id: 1, name: '超管', code: 'super_admin' }], permissions: [] } },
      })
      return
    }
    if (path === '/api/v1/notify/messages/unread-count') {
      await route.fulfill({ json: { code: 200, data: { count: 0 } } })
      return
    }
    await route.fulfill({ json: { code: 200, data: { list: [], total: 0 } } })
  })

  await page.goto('/m')
  await expect(page.locator('.m-topbar')).toBeVisible()

  await page.evaluate(() => window.dispatchEvent(new Event('offline')))
  await expect(page.getByText('当前处于离线状态，仅可浏览已缓存页面，恢复网络后将自动同步')).toBeVisible()
  await expect(page.getByText('当前网络连接已断开，部分功能可能受限')).toHaveCount(0)
})
