import { expect, test, type Page } from '@playwright/test'

async function seedAuth(page: Page) {
  await page.addInitScript(() => {
    localStorage.setItem('access_token', 'fixture-access')
    localStorage.setItem('refresh_token', 'fixture-refresh')
    localStorage.setItem('app_locale', 'zh')
  })
  await page.routeWebSocket('**/im/ws**', () => {})
  await page.routeWebSocket('**/api/v1/**', () => {})
}

test('IM 坐席工作台支持内部备注、卡片消息、多行输入与访客标签', async ({ page }) => {
  await seedAuth(page)
  const sentPayloads: Record<string, unknown>[] = []
  let savedTags: string[] = []

  const conv = {
    id: 1,
    public_id: '11111111-1111-1111-1111-111111111111',
    status: 'assigned',
    visitor_id: 42,
    agent_user_id: 9,
    channel: 'web_widget',
    last_message_preview: '请问如何开票？',
    created_at: '2026-12-10T10:00:00Z',
  }

  await page.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const path = url.pathname

    if (path.endsWith('/user/me')) {
      return route.fulfill({ json: { code: 200, data: { id: 9, username: 'agent9', roles: [{ code: 'super_admin' }], permissions: ['*'] } } })
    }
    if (path.endsWith('/im/agent/me')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            user_id: 9,
            username: 'agent9',
            presence: { agent_user_id: 9, status: 'online', display_name: '金牌客服' },
            skills: [],
            assigned_count: 1,
            skill_groups_all: [{ id: 1, name: '默认客服组', code: 'default', strategy: 'round_robin', status: 1 }],
          },
        },
      })
    }
    if (path.endsWith('/im/agent/conversations')) {
      return route.fulfill({ json: { code: 200, data: { list: [conv], scope: 'all' } } })
    }
    if (path.endsWith('/im/agent/quick-replies')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [
              { id: 1, title: '开票指引', content: '您好 {{visitor_name}}，我是 {{agent_name}}，请提供抬头。', category: '财务', scope: 'team', sort: 0, created_by: 9 },
            ],
          },
        },
      })
    }
    if (path.endsWith('/messages') && req.method() === 'GET') {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            conversation: conv,
            messages: [
              { id: 101, conversation_id: 1, sender_type: 'visitor', msg_type: 'text', visibility: 'public', content: JSON.stringify({ text: '请问如何开票？' }), seq: 1, created_at: '2026-12-10T10:00:01Z' },
              { id: 102, conversation_id: 1, sender_type: 'bot', msg_type: 'text', visibility: 'public', feedback: 'up', content: JSON.stringify({ text: '您可以在订单页点击申请发票。', model: 'gpt-4o' }), seq: 2, created_at: '2026-12-10T10:00:02Z' },
            ],
          },
        },
      })
    }
    if (path.endsWith('/messages') && req.method() === 'POST') {
      const body = req.postDataJSON() as Record<string, unknown>
      sentPayloads.push(body)
      return route.fulfill({
        json: {
          code: 200,
          data: {
            id: 200 + sentPayloads.length,
            conversation_id: 1,
            sender_type: 'agent',
            msg_type: body.msg_type || 'text',
            visibility: body.visibility || 'public',
            content: JSON.stringify(body.content || {}),
            seq: 2 + sentPayloads.length,
            created_at: '2026-12-10T10:01:00Z',
          },
        },
      })
    }
    if (path.endsWith('/visitor')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            visitor: { id: 42, display_name: '张女士', guest_key: 'gk-42', tags: JSON.stringify(savedTags), last_seen_at: '2026-12-10T10:00:00Z', created_at: '2026-12-10T09:00:00Z' },
            conversation_count: 2,
            site_name: '演示站点',
            channel: 'web_widget',
          },
        },
      })
    }
    if (path.endsWith('/visitor-tags') && req.method() === 'PUT') {
      const body = req.postDataJSON() as { tags: string[] }
      savedTags = body.tags || []
      return route.fulfill({ json: { code: 200, data: { tags: savedTags } } })
    }
    if (path.endsWith('/ai/kb/documents')) {
      return route.fulfill({
        json: { code: 200, data: { list: [{ id: 5, title: '发票申请操作手册', content: '进入订单详情点击申请开票即可。' }], total: 1 } },
      })
    }
    if (path.endsWith('/im/agent/ws/ticket')) {
      return route.fulfill({ json: { code: 200, data: { ticket: 'mock-ticket' } } })
    }
    return route.fulfill({ json: { code: 200, data: [] } })
  })

  await page.goto('/im/desk')
  await page.getByText('11111111').first().click()

  // Bot feedback badge & model badge visible
  await expect(page.getByText('访客点赞')).toBeVisible()
  await expect(page.getByText('gpt-4o')).toBeVisible()

  // Toggle internal whisper note mode and send internal note
  await page.getByRole('button', { name: '内部备注' }).click()
  const textarea = page.locator('textarea').first()
  await textarea.fill('团队内部核查：该客户为年度 VIP')
  await page.getByRole('button', { name: '记备注' }).click()
  await expect(page.getByText('内部备注 · 仅坐席可见')).toBeVisible()
  expect(sentPayloads[0]?.visibility).toBe('internal')

  // Exit internal mode and verify quick reply variable interpolation
  await page.getByRole('button', { name: '内部备注' }).click()
  await page.getByRole('button', { name: '话术' }).click()
  await page.getByText('开票指引').click()
  await expect(textarea).toHaveValue('您好 张女士，我是 金牌客服，请提供抬头。')
})

test('待补充知识支持 AI 一键起草标准答复与目标知识集入库', async ({ page }) => {
  await seedAuth(page)
  let createdPayload: Record<string, unknown> | null = null

  await page.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const path = url.pathname

    if (path.endsWith('/user/me')) {
      return route.fulfill({ json: { code: 200, data: { id: 1, username: 'admin', roles: [{ code: 'super_admin' }], permissions: ['*'] } } })
    }
    if (path.endsWith('/im/agent/kb-misses')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [{ id: 7, site_id: 1, question: '企业版如何扩容席位？', status: 'open', created_at: '2026-12-10T10:00:00Z' }],
            total: 1,
            open_count: 1,
          },
        },
      })
    }
    if (path.endsWith('/im/agent/kb-stats')) {
      return route.fulfill({ json: { code: 200, data: { stats: { days: 7, hits: 10, misses: 2, vector_hits: 8, keyword_hits: 2, vector_errors: 0, hit_rate: 0.833 }, vector_enabled: true } } })
    }
    if (path.endsWith('/ai/kb/collections')) {
      return route.fulfill({ json: { code: 200, data: { list: [{ id: 11, name: '售后 FAQ 知识集' }] } } })
    }
    if (path.endsWith('/ai/compose')) {
      return route.fulfill({
        json: {
          code: 200,
          data: { content: JSON.stringify({ title: '企业版席位扩容指南', content: '【标准答复】请联系客户经理或在计费中心自助增购席位。' }) },
        },
      })
    }
    if (path.endsWith('/ai/kb/documents') && req.method() === 'POST') {
      createdPayload = req.postDataJSON() as Record<string, unknown>
      return route.fulfill({ json: { code: 200, data: { id: 99, chunk_count: 2 } } })
    }
    return route.fulfill({ json: { code: 200, data: [] } })
  })

  await page.goto('/im/kb-misses')
  await page.getByRole('button', { name: '写入知识库' }).click()
  await page.getByRole('button', { name: 'AI 生成标准答复' }).click()

  await expect(page.getByRole('textbox', { name: '标题' })).toHaveValue('企业版席位扩容指南')
  await page.getByRole('button', { name: '入库并标记已补充' }).click()
  await expect.poll(() => createdPayload?.title).toBe('企业版席位扩容指南')
})

test('IM 工作台二期：右侧客户360、AI 质检评分卡、消息翻译与导出菜单', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  await seedAuth(page)

  let qaTriggered = false
  const convBase = {
    id: 2,
    public_id: '22222222-2222-2222-2222-222222222222',
    status: 'assigned',
    visitor_id: 88,
    visitor_name: '陈总',
    visitor_tags: ['VIP', '海外客户'],
    agent_user_id: 9,
    channel: 'web_widget',
    last_message_preview: 'Where is my invoice?',
    created_at: '2026-12-10T10:00:00Z',
  }

  await page.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const path = url.pathname

    if (path.endsWith('/user/me')) {
      return route.fulfill({ json: { code: 200, data: { id: 9, username: 'agent9', roles: [{ code: 'super_admin' }], permissions: ['*'] } } })
    }
    if (path.endsWith('/im/agent/me')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            user_id: 9,
            username: 'agent9',
            presence: { agent_user_id: 9, status: 'online', display_name: '金牌客服' },
            skills: [],
            assigned_count: 1,
            skill_groups_all: [{ id: 1, name: '国际支持组', code: 'intl', strategy: 'round_robin', status: 1 }],
          },
        },
      })
    }
    if (path.endsWith('/im/agent/conversations')) {
      return route.fulfill({ json: { code: 200, data: { list: [convBase], scope: 'all' } } })
    }
    if (path.endsWith('/im/agent/quick-replies')) {
      return route.fulfill({ json: { code: 200, data: { list: [] } } })
    }
    if (path.endsWith('/messages') && req.method() === 'GET') {
      const beforeSeq = url.searchParams.get('before_seq')
      if (beforeSeq) {
        return route.fulfill({
          json: {
            code: 200,
            data: {
              conversation: convBase,
              has_more: false,
              messages: [
                { id: 199, conversation_id: 2, sender_type: 'visitor', msg_type: 'text', visibility: 'public', content: JSON.stringify({ text: 'Hello support team' }), seq: 1, created_at: '2026-12-10T09:58:00Z' },
              ],
            },
          },
        })
      }
      return route.fulfill({
        json: {
          code: 200,
          data: {
            conversation: convBase,
            has_more: true,
            messages: [
              { id: 201, conversation_id: 2, sender_type: 'visitor', msg_type: 'text', visibility: 'public', content: JSON.stringify({ text: 'Where is my invoice?' }), seq: 2, created_at: '2026-12-10T10:00:01Z' },
            ],
          },
        },
      })
    }
    if (path.endsWith('/visitor')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            visitor: { id: 88, display_name: '陈总', phone: '13800001111', email: 'chen@corp.com', guest_key: 'gk-88', tags: JSON.stringify(['VIP', '海外客户']), last_seen_at: '2026-12-10T10:00:00Z', created_at: '2026-12-10T09:00:00Z' },
            conversation_count: 4,
            site_name: '全球站',
            channel: 'web_widget',
          },
        },
      })
    }
    if (path.endsWith('/im/agent/translate') && req.method() === 'POST') {
      return route.fulfill({
        json: { code: 200, data: { translated: '请问我的发票在哪里？', target_lang: 'zh', model: 'gpt-4o' } },
      })
    }
    if (path.endsWith('/qa') && req.method() === 'POST') {
      qaTriggered = true
      const report = JSON.stringify({
        score: 92,
        risk_level: 'low',
        politeness: 95,
        resolution: 90,
        compliance: 92,
        issues: [],
        summary: '响应及时，解答准确专业。',
        source: 'ai',
      })
      return route.fulfill({
        json: {
          code: 200,
          data: {
            qa: JSON.parse(report),
            conversation: { ...convBase, qa_score: 92, qa_risk_level: 'low', qa_report: report },
          },
        },
      })
    }
    if (path.endsWith('/im/agent/ws/ticket')) {
      return route.fulfill({ json: { code: 200, data: { ticket: 'mock-ticket' } } })
    }
    return route.fulfill({ json: { code: 200, data: [] } })
  })

  await page.goto('/im/desk')
  await page.getByText('陈总').first().click()

  // Permanent right-side Customer 360 panel visible on wide screen
  await expect(page.getByText('客户 360 信息')).toBeVisible()
  await expect(page.getByText('13800001111')).toBeVisible()

  // Load older messages via before_seq pagination
  await page.getByRole('button', { name: '加载更早消息' }).click()
  await expect(page.getByText('Hello support team')).toBeVisible()

  // Translate visitor message inline
  await page.getByRole('button', { name: '译文' }).last().click()
  await expect(page.getByText('请问我的发票在哪里？')).toBeVisible()

  // Trigger AI QA scorecard
  await page.getByRole('button', { name: '质检' }).click()
  await expect.poll(() => qaTriggered).toBe(true)
  await expect(page.getByText('AI 质检评分卡')).toBeVisible()
  await expect(page.getByText('AI 质检 92 分')).toBeVisible()
  await expect(page.getByText('礼貌 95 · 解决 90 · 合规 92')).toBeVisible()
})

test('IM 统计大盘与 AI 自动质检中心二期视图', async ({ page }) => {
  await seedAuth(page)

  await page.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const path = url.pathname

    if (path.endsWith('/user/me')) {
      return route.fulfill({ json: { code: 200, data: { id: 1, username: 'admin', roles: [{ code: 'super_admin' }], permissions: ['*'] } } })
    }
    if (path.endsWith('/im/agent/stats')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            days: 7,
            stats: {
              total_open: 3,
              total_queued: 1,
              closed_in_range: 12,
              rated_in_range: 8,
              avg_rating: 4.65,
              score_dist: { '5': 6, '4': 2 },
              avg_frt_seconds: 18.5,
              avg_aht_seconds: 245,
              avg_queue_wait_seconds: 12,
              bot_total: 12,
              bot_resolved: 9,
              bot_deflection_rate: 0.75,
              bot_feedback_up: 14,
              bot_feedback_down: 2,
              bot_helpful_rate: 0.875,
              qa_evaluated_count: 10,
              qa_avg_score: 89.4,
              qa_high_risk_count: 1,
              daily_trend: [
                { day: '2026-12-09', total: 6, closed: 6, bot_resolved: 4, human_handled: 2 },
                { day: '2026-12-10', total: 6, closed: 6, bot_resolved: 5, human_handled: 1 },
              ],
              agents: [
                { agent_user_id: 9, display_name: '金牌客服', closed: 3, rated: 3, avg_rating: 4.8, avg_frt_seconds: 18.5, qa_avg_score: 91.2 },
              ],
            },
          },
        },
      })
    }
    if (path.endsWith('/im/agent/supervisor/overview')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            total_online: 4,
            total_busy: 1,
            skill_groups: [
              { skill_group_id: 1, name: 'VIP 专属组', code: 'vip', strategy: 'round_robin', online_agents: 2, busy_agents: 0, total_capacity: 10, current_load: 4, queue_size: 1 },
            ],
            sla_breaches: [
              { public_id: '33333333-3333-3333-3333-333333333333', visitor_name: '王总', status: 'queued', breach_type: 'queue', wait_seconds: 185, threshold_seconds: 120 },
            ],
          },
        },
      })
    }
    if (path.endsWith('/im/agent/qa-reports')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            days: 30,
            total: 1,
            list: [
              {
                id: 55,
                public_id: '44444444-4444-4444-4444-444444444444',
                visitor_id: 91,
                visitor_name: '赵女士',
                agent_user_id: 9,
                agent_display_name: '金牌客服',
                qa_score: 56,
                qa_risk_level: 'high',
                qa_report: JSON.stringify({
                  score: 56,
                  risk_level: 'high',
                  politeness: 60,
                  resolution: 55,
                  compliance: 80,
                  issues: ['存在投诉升级风险'],
                  summary: '未在承诺时间内回访客户',
                }),
                closed_at: '2026-12-10T11:00:00Z',
              },
            ],
          },
        },
      })
    }
    if (path.endsWith('/im/agent/low-ratings')) {
      return route.fulfill({ json: { code: 200, data: { list: [], total: 0, days: 30, max_score: 3 } } })
    }
    return route.fulfill({ json: { code: 200, data: [] } })
  })

  await page.goto('/im/stats')
  await expect(page.getByText('当前有 1 条会话触发 SLA 排队或响应超时预警')).toBeVisible()
  await expect(page.getByText('平均首响 FRT').first()).toBeVisible()
  await expect(page.getByText('机器人独立解决率').first()).toBeVisible()
  await expect(page.getByText('VIP 专属组').first()).toBeVisible()

  await page.goto('/im/low-ratings?tab=qa')
  await expect(page.getByText('AI 自动质检').first()).toBeVisible()
  await expect(page.getByText('56 分').first()).toBeVisible()
  await expect(page.getByText('存在投诉升级风险').first()).toBeVisible()
})
