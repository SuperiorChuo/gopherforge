import { expect, test, type Page } from '@playwright/test'

async function seedAuth(page: Page) {
  await page.addInitScript(() => {
    localStorage.setItem('access_token', 'fixture-access')
    localStorage.setItem('refresh_token', 'fixture-refresh')
    localStorage.setItem('app_locale', 'zh')
  })
  await page.routeWebSocket('**/api/v1/**', () => {})
}

test('消息中心升级：站内信偏好与夜间免打扰 + 投递效能统计面板', async ({ page }) => {
  await seedAuth(page)
  let savedPref = false

  await page.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const path = url.pathname

    if (path.endsWith('/user/me')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            id: 1,
            username: 'admin',
            nickname: '管理员',
            is_platform_admin: true,
            roles: [{ code: 'super_admin' }],
            permissions: ['*'],
          },
        },
      })
    }
    if (path.endsWith('/notify/messages')) {
      return route.fulfill({ json: { code: 200, data: { list: [], total: 0 } } })
    }
    if (path.endsWith('/notify/messages/unread-count')) {
      return route.fulfill({ json: { code: 200, data: { count: 0 } } })
    }
    if (path.endsWith('/notify/channels')) {
      return route.fulfill({ json: { code: 200, data: { inbox: true, email: { enabled: true } } } })
    }
    if (path.endsWith('/notify/deliveries')) {
      return route.fulfill({ json: { code: 200, data: { list: [] } } })
    }
    if (path.endsWith('/notify/preferences') && req.method() === 'GET') {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            user_id: 1,
            muted_types: [],
            disabled_channels: [],
            dnd_enabled: false,
            dnd_start: '22:00',
            dnd_end: '08:00',
            dnd_timezone: 'Asia/Shanghai',
          },
        },
      })
    }
    if (path.endsWith('/notify/preferences') && req.method() === 'PUT') {
      savedPref = true
      return route.fulfill({ json: { code: 200, data: req.postDataJSON() } })
    }
    if (path.endsWith('/notify/templates')) {
      return route.fulfill({ json: { code: 200, data: { list: [], channels: { inbox: true } } } })
    }
    if (path.endsWith('/notify/analytics')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            days: 7,
            total_sent: 128,
            total_failed: 2,
            total_skipped: 9,
            success_rate: 98.5,
            pending_outbox: 0,
            dead_outbox: 1,
            by_channel: [
              { channel: 'email', sent: 88, failed: 1, skipped: 4, success_rate: 98.9 },
              { channel: 'feishu', sent: 40, failed: 1, skipped: 5, success_rate: 97.6 },
            ],
            by_template: [{ template_code: 'bpm.task_assigned', total: 64, sent: 63, failed: 1 }],
            daily_trend: [
              { date: '2026-12-10', sent: 60, failed: 1 },
              { date: '2026-12-11', sent: 68, failed: 1 },
            ],
          },
        },
      })
    }
    return route.fulfill({ json: { code: 200, data: [] } })
  })

  // 1. /system/inbox: open Preferences & DND drawer and save
  await page.goto('/system/inbox')
  await page.getByRole('button', { name: '偏好与免打扰' }).click()
  await expect(page.getByText('站内信始终留档')).toBeVisible()
  await page.locator('.ant-drawer .ant-switch').click()
  await page.getByRole('button', { name: '保存偏好' }).click()
  await expect.poll(() => savedPref).toBe(true)

  // 2. /system/notify-templates: switch to Delivery Analytics tab
  await page.goto('/system/notify-templates')
  await page.getByRole('tab', { name: '投递效能统计' }).click()
  await expect(page.getByText('投递成功率')).toBeVisible()
  await expect(page.getByText('98.5')).toBeVisible()
  await expect(page.getByText('bpm.task_assigned')).toBeVisible()
})

test('监控告警升级：规则一键静默、事件认领处置与全局维护静默窗口', async ({ page }) => {
  await seedAuth(page)
  let ruleSilenced = false
  let eventAcked = false
  let silenceCreated = false

  let silences = [
    {
      id: 1,
      name: '周日凌晨巡检维护',
      metric_pattern: 'cpu*',
      target_pattern: '',
      severity: 'warning',
      starts_at: '2026-12-11T00:00:00Z',
      ends_at: '2026-12-11T23:59:59Z',
      comment: '变更窗口抑制',
      enabled: true,
      created_at: '2026-12-11T00:00:00Z',
    },
  ]

  await page.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const path = url.pathname

    if (path.endsWith('/user/me')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            id: 1,
            username: 'admin',
            nickname: '管理员',
            is_platform_admin: true,
            roles: [{ code: 'super_admin' }],
            permissions: ['*'],
          },
        },
      })
    }
    if (path.endsWith('/monitor/alert-metrics')) {
      return route.fulfill({
        json: {
          code: 200,
          data: { list: [{ key: 'cpu_usage', title: 'CPU 使用率', unit: 'percent', description: 'Host CPU', operators: ['gt', 'gte'] }] },
        },
      })
    }
    if (path.endsWith('/monitor/alert-summary')) {
      return route.fulfill({
        json: {
          code: 200,
          data: { total: 1, enabled: 1, firing: 1, pending: 0, error: 0, unacked_firing: eventAcked ? 0 : 1, checked_at: new Date().toISOString() },
        },
      })
    }
    if (path.endsWith('/monitor/alert-rules') && req.method() === 'GET') {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [
              {
                id: 10,
                name: '主机 CPU 过载',
                metric: 'cpu_usage',
                operator: 'gte',
                threshold: 85,
                duration_seconds: 60,
                severity: 'critical',
                enabled: true,
                notify_on_resolve: true,
                notify_channels: ['station'],
                silence_until: ruleSilenced ? new Date(Date.now() + 3600_000).toISOString() : null,
                state: 'firing',
                last_value: 92.3,
                last_error: '',
                created_at: '2026-12-10T08:00:00Z',
                updated_at: '2026-12-11T08:00:00Z',
              },
            ],
            total: 1,
          },
        },
      })
    }
    if (path.endsWith('/monitor/alert-rules/10/silence') && req.method() === 'POST') {
      ruleSilenced = true
      return route.fulfill({ json: { code: 200, data: { id: 10, silence_until: new Date(Date.now() + 3600_000).toISOString() } } })
    }
    if (path.endsWith('/monitor/alert-events') && req.method() === 'GET') {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [
              {
                id: 201,
                rule_id: 10,
                rule_name: '主机 CPU 过载',
                metric: 'cpu_usage',
                severity: 'critical',
                status: 'firing',
                value: 92.3,
                threshold: 85,
                message: 'CPU reached 92.3%',
                notify_status: 'sent',
                notify_error: '',
                ack_status: eventAcked ? 'acked' : 'unacked',
                ack_by_name: eventAcked ? 'admin' : '',
                ack_note: eventAcked ? '正在扩容节点' : '',
                created_at: '2026-12-11T10:00:00Z',
              },
            ],
            total: 1,
          },
        },
      })
    }
    if (path.endsWith('/monitor/alert-events/201/ack') && req.method() === 'POST') {
      eventAcked = true
      return route.fulfill({ json: { code: 200, data: { id: 201, ack_status: 'acked' } } })
    }
    if (path.endsWith('/monitor/alert-silences') && req.method() === 'GET') {
      return route.fulfill({ json: { code: 200, data: { list: silences, total: silences.length } } })
    }
    if (path.endsWith('/monitor/alert-silences') && req.method() === 'POST') {
      silenceCreated = true
      const body = req.postDataJSON()
      silences = [{ id: 2, ...body, enabled: true, created_at: new Date().toISOString() }, ...silences]
      return route.fulfill({ json: { code: 200, data: silences[0] } })
    }
    return route.fulfill({ json: { code: 200, data: [] } })
  })

  await page.goto('/monitor/alerts')
  await expect(page.getByText('主机 CPU 过载')).toBeVisible()

  // 1. One-click silence rule 1h
  await page.locator('[aria-label="静默 1 小时"], button:has-text("静默 1 小时")').first().click()
  await expect.poll(() => ruleSilenced).toBe(true)

  // 2. Switch to Events tab and Ack incident
  await page.getByText('事件', { exact: true }).click()
  await expect(page.getByText('未认领')).toBeVisible()
  await page.getByRole('button', { name: '认领' }).first().click()
  await page.locator('.ant-modal textarea').fill('正在扩容节点')
  await page.getByRole('button', { name: '保存处置' }).click()
  await expect.poll(() => eventAcked).toBe(true)

  // 3. Switch to Silence Windows tab and create maintenance window
  await page.getByText('静默窗口', { exact: true }).click()
  await expect(page.getByText('周日凌晨巡检维护')).toBeVisible()
  await page.getByRole('button', { name: '新建静默窗口' }).click()
  const modal = page.locator('.ant-modal').last()
  await modal.locator('input').first().fill('晚间版本发布维护')
  await modal.getByRole('button', { name: '创建窗口' }).click()
  await expect.poll(() => silenceCreated).toBe(true)
})
