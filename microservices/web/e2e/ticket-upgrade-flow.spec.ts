import { expect, test, type Page } from '@playwright/test'

async function seedAuth(page: Page) {
  await page.addInitScript(() => {
    localStorage.setItem('access_token', 'fixture-access')
    localStorage.setItem('refresh_token', 'fixture-refresh')
    localStorage.setItem('app_locale', 'zh')
  })
  await page.routeWebSocket('**/api/v1/**', () => {})
}

test('工单中心二期：模板套用、AI 智能定级、看板流转与服务端批量操作', async ({ page }) => {
  await seedAuth(page)

  let createdBody: Record<string, unknown> | null = null
  let batchBody: Record<string, unknown> | null = null
  let movedStatus: string | null = null

  const tickets = [
    {
      id: 101,
      ticket_no: 'TK-101',
      title: '无法开具增值税专票',
      description: '企业抬头校验报错',
      status: 'open',
      priority: 'high',
      category: '财务开票',
      tags: ['发票', 'VIP'],
      source: 'im',
      creator_user_id: 1,
      assignee_user_id: 9,
      contact_name: '陈总',
      created_at: '2026-12-10T09:00:00Z',
      updated_at: '2026-12-10T09:00:00Z',
    },
  ]

  await page.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const path = url.pathname

    if (path.endsWith('/user/me')) {
      return route.fulfill({ json: { code: 200, data: { id: 1, username: 'admin', roles: [{ code: 'super_admin' }], permissions: ['*'] } } })
    }
    if (path.endsWith('/users')) {
      return route.fulfill({ json: { code: 200, data: { list: [{ id: 1, username: 'admin', nickname: '管理员' }, { id: 9, username: 'agent9', nickname: '金牌客服' }], total: 2 } } })
    }
    if (path.endsWith('/ticket/stats')) {
      return route.fulfill({
        json: { code: 200, data: { open: 1, in_progress: 0, resolved: 2, closed: 1, overdue: 0, mine_open: 1, mine_overdue: 0, rated_count: 2, avg_rating: 4.8 } },
      })
    }
    if (path.endsWith('/ticket/sla')) {
      return route.fulfill({ json: { code: 200, data: { urgent_hours: 4, high_hours: 24, normal_hours: 72, low_hours: 168 } } })
    }
    if (path.endsWith('/ticket/templates')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [
              {
                id: 1,
                name: '增值税专票申请',
                default_title: '增值税专票开具申请',
                default_body: '公司抬头：\n税号：',
                default_priority: 'high',
                default_category: '财务开票',
                default_tags: ['发票', '财务'],
                default_assignee_id: 9,
                enabled: true,
              },
            ],
          },
        },
      })
    }
    if (path.endsWith('/ticket/ai/triage') && req.method() === 'POST') {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            priority: 'urgent',
            category: '财务开票',
            tags: ['开票', '加急'],
            reason: '检测到加急开票诉求，建议紧急响应',
            source: 'ai',
          },
        },
      })
    }
    if (path.endsWith('/ticket/tickets') && req.method() === 'GET') {
      return route.fulfill({ json: { code: 200, data: { list: tickets, total: tickets.length } } })
    }
    if (path.endsWith('/ticket/tickets') && req.method() === 'POST') {
      createdBody = req.postDataJSON() as Record<string, unknown>
      const newTk = {
        id: 102,
        ticket_no: 'TK-102',
        title: String(createdBody.title || ''),
        description: String(createdBody.description || ''),
        status: 'open',
        priority: String(createdBody.priority || 'normal'),
        category: String(createdBody.category || ''),
        tags: (createdBody.tags as string[]) || [],
        source: 'manual',
        creator_user_id: 1,
        assignee_user_id: 9,
        created_at: '2026-12-10T10:00:00Z',
        updated_at: '2026-12-10T10:00:00Z',
      }
      tickets.unshift(newTk)
      return route.fulfill({ json: { code: 200, data: newTk } })
    }
    if (path.endsWith('/ticket/tickets/batch') && req.method() === 'POST') {
      batchBody = req.postDataJSON() as Record<string, unknown>
      return route.fulfill({ json: { code: 200, data: { updated: 1, skipped: 0 } } })
    }
    if (path.match(/\/ticket\/tickets\/\d+\/status$/) && req.method() === 'POST') {
      const b = req.postDataJSON() as { status: string }
      movedStatus = b.status
      tickets[0].status = b.status
      return route.fulfill({ json: { code: 200, data: tickets[0] } })
    }
    if (path.match(/\/ticket\/tickets\/\d+$/) && req.method() === 'GET') {
      return route.fulfill({ json: { code: 200, data: { ticket: tickets[0], events: [], children: [] } } })
    }
    if (path.endsWith('/ticket/macros')) {
      return route.fulfill({ json: { code: 200, data: { list: [] } } })
    }
    return route.fulfill({ json: { code: 200, data: [] } })
  })

  await page.goto('/ticket')
  await expect(page.getByText('TK-101')).toBeVisible()
  await expect(page.getByText('财务开票').first()).toBeVisible()

  // Open Create Modal, apply template, run AI Triage, and submit
  await page.getByRole('button', { name: '新建工单' }).click()
  await page.locator('.ant-modal .ant-select').first().click()
  await page.getByTitle('增值税专票申请').click()
  await expect(page.locator('.ant-modal input[placeholder="简要描述问题"]')).toHaveValue('增值税专票开具申请')

  await page.getByRole('button', { name: 'AI 智能定级与分类' }).click()
  await expect(page.getByText('检测到加急开票诉求，建议紧急响应')).toBeVisible()
  await page.locator('.ant-modal-footer button.ant-btn-primary').click()
  await expect.poll(() => createdBody?.priority).toBe('urgent')

  // Close auto-opened detail drawer and test Kanban board status move
  await page.locator('.ant-drawer-close').click()
  await expect(page.locator('.ant-drawer-mask')).toBeHidden()
  await page.getByText('看板', { exact: true }).click()
  await expect(page.getByTestId('ticket-kanban-board')).toBeVisible()
  await page.getByRole('button', { name: '开始处理' }).first().click()
  await expect.poll(() => movedStatus).toBe('in_progress')

  // Switch back to Card view and run server-side bulk resolve
  await page.getByText('卡片', { exact: true }).click()
  await page.locator('.ticket-card .ant-checkbox-input').first().check()
  await expect(page.getByText('已选 1 条工单')).toBeVisible()
  await page.getByRole('button', { name: '批量解决' }).click()
  await expect.poll(() => batchBody?.action).toBe('status')
})

test('工单详情 AI 副驾驶、快捷宏、CSAT 评分与统计分析大盘', async ({ page }) => {
  await seedAuth(page)

  let macroApplied = false
  let ratedScore = 0
  const tk = {
    id: 201,
    ticket_no: 'TK-201',
    title: 'API 限流咨询与配额提升',
    description: '业务高峰触发 429',
    status: 'in_progress',
    priority: 'high',
    category: '技术支持',
    tags: ['API', '限流'],
    source: 'im',
    creator_user_id: 1,
    assignee_user_id: 9,
    contact_name: '林工',
    created_at: '2026-12-10T09:00:00Z',
    updated_at: '2026-12-10T09:30:00Z',
  }

  await page.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const path = url.pathname

    if (path.endsWith('/user/me')) {
      return route.fulfill({ json: { code: 200, data: { id: 1, username: 'admin', roles: [{ code: 'super_admin' }], permissions: ['*'] } } })
    }
    if (path.endsWith('/users')) {
      return route.fulfill({ json: { code: 200, data: { list: [{ id: 1, username: 'admin', nickname: '管理员' }, { id: 9, username: 'agent9', nickname: '金牌客服' }], total: 2 } } })
    }
    if (path.endsWith('/ticket/stats')) {
      return route.fulfill({ json: { code: 200, data: { open: 0, in_progress: 1, resolved: 3, closed: 2, overdue: 0, mine_open: 1, mine_overdue: 0, rated_count: 3, avg_rating: 4.7 } } })
    }
    if (path.endsWith('/ticket/sla')) {
      return route.fulfill({ json: { code: 200, data: { urgent_hours: 4, high_hours: 24, normal_hours: 72, low_hours: 168 } } })
    }
    if (path.endsWith('/ticket/templates')) {
      return route.fulfill({ json: { code: 200, data: { list: [] } } })
    }
    if (path.endsWith('/ticket/macros')) {
      return route.fulfill({
        json: {
          code: 200,
          data: { list: [{ id: 8, name: '已提额并解决', reply_content: '已为您提升至 2000 QPS', is_internal: false, set_status: 'resolved', scope: 'team' }] },
        },
      })
    }
    if (path.endsWith('/ticket/tickets') && req.method() === 'GET') {
      return route.fulfill({ json: { code: 200, data: { list: [tk], total: 1 } } })
    }
    if (path.endsWith('/ticket/tickets/201') && req.method() === 'GET') {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            ticket: tk,
            events: [{ id: 1, ticket_id: 201, kind: 'created', content: '创建工单', by_user_id: 1, created_at: '2026-12-10T09:00:00Z' }],
            children: [],
          },
        },
      })
    }
    if (path.endsWith('/ai/summarize') && req.method() === 'POST') {
      return route.fulfill({ json: { code: 200, data: { summary: '• 核心问题：API 429 限流\n• 建议提升配额至 2000 QPS', source: 'ai' } } })
    }
    if (path.endsWith('/ai/draft-reply') && req.method() === 'POST') {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            draft: '林工您好，根据《API 限流配额指南》，我们已为您提交提额审批。',
            kb_refs: [{ document_id: 33, title: 'API 限流配额指南', score: 0.92 }],
            source: 'ai',
          },
        },
      })
    }
    if (path.endsWith('/apply-macro') && req.method() === 'POST') {
      macroApplied = true
      return route.fulfill({ json: { code: 200, data: { ...tk, status: 'resolved' } } })
    }
    if (path.endsWith('/rate') && req.method() === 'POST') {
      const b = req.postDataJSON() as { score: number }
      ratedScore = b.score
      return route.fulfill({ json: { code: 200, data: { ...tk, rating_score: b.score } } })
    }
    if (path.endsWith('/ticket/analytics')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            days: 30,
            total_created: 18,
            total_resolved: 15,
            total_closed: 12,
            overdue_open: 1,
            escalation_count: 2,
            avg_frt_minutes: 24,
            avg_mttr_minutes: 185,
            frt_met_rate: 0.94,
            sla_met_rate: 0.91,
            rated_count: 10,
            avg_rating: 4.8,
            score_dist: { '5': 8, '4': 2 },
            by_priority: [{ key: 'high', count: 6 }],
            by_source: [{ key: 'im', count: 12 }],
            by_category: [{ key: '技术支持', count: 10 }],
            top_tags: [{ key: 'API', count: 5 }],
            daily_trend: [{ day: '2026-12-10', created: 4, resolved: 3, overdue: 0 }],
            agents: [{ user_id: 9, assigned: 10, resolved: 9, overdue: 0, avg_frt_minutes: 18, avg_mttr_minutes: 150, rated_count: 6, avg_rating: 4.9 }],
          },
        },
      })
    }
    return route.fulfill({ json: { code: 200, data: [] } })
  })

  await page.goto('/ticket?id=201')
  await expect(page.getByText('AI 工单副驾驶')).toBeVisible()

  // AI Summarize + AI Draft Reply with KB reference
  await page.getByRole('button', { name: 'AI 总结' }).click()
  await expect(page.getByText('核心问题：API 429 限流')).toBeVisible()

  await page.getByRole('button', { name: 'AI 起草答复' }).click()
  await expect(page.getByText('API 限流配额指南', { exact: true })).toBeVisible()

  // Execute Macro + Save CSAT Rating
  await page.getByRole('button', { name: '已提额并解决' }).click()
  await expect.poll(() => macroApplied).toBe(true)

  await page.getByRole('button', { name: '记录评价' }).click()
  await expect.poll(() => ratedScore).toBe(5)

  // Open Analytics view
  await page.goto('/ticket?view=analytics')
  await expect(page.getByText('SLA 超时升级 2 次')).toBeVisible()
  await expect(page.getByText('平均解决 MTTR').first()).toBeVisible()
  await expect(page.getByText('91.0%')).toBeVisible()
  await expect(page.getByText('#API · 5')).toBeVisible()
})
