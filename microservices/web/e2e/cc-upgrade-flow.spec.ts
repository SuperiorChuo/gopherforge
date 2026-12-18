import { expect, test, type Page } from '@playwright/test'

async function seedAuth(page: Page) {
  await page.addInitScript(() => {
    localStorage.setItem('access_token', 'fixture-access')
    localStorage.setItem('refresh_token', 'fixture-refresh')
    localStorage.setItem('app_locale', 'zh')
  })
  await page.routeWebSocket('**/api/v1/**', () => {})
}

test('呼叫中心升级：话单话后小结与坐席工作台外呼任务批次拨号池', async ({ page }) => {
  await seedAuth(page)
  let wrapUpSaved = false
  let campaignCreated = false
  let outcomeRecorded = false

  let campaigns = [
    {
      id: 1,
      tenant_id: 1,
      name: '存量 VIP 续费回访',
      description: '即将到期高价值客户',
      script: '您好，这里是专属客户成功顾问，提醒您企业版将于本月到期。',
      caller_ext: '1001',
      status: 'running',
      total_leads: 2,
      dialed_count: 0,
      connected_count: 0,
      created_by: 1,
      created_at: '2026-12-10T08:00:00Z',
      updated_at: '2026-12-10T08:00:00Z',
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
    if (path.endsWith('/cc/fs/status')) {
      return route.fulfill({ json: { code: 200, data: { configured: true, reachable: true } } })
    }
    if (path.endsWith('/cc/calls') && req.method() === 'GET') {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [
              {
                id: 11,
                tenant_id: 1,
                call_id: 'call-e2e-11',
                direction: 'inbound',
                caller: '13800138001',
                callee: '1001',
                agent_ext: '1001',
                status: 'hangup',
                hangup_cause: 'NORMAL_CLEARING',
                hangup_class: 'ok',
                duration_sec: 145,
                recording: '',
                disposition: wrapUpSaved ? 'sales_lead' : '',
                wrap_up_note: wrapUpSaved ? '客户需要下周发正式报价单' : '',
                started_at: '2026-12-11T09:10:00Z',
                created_at: '2026-12-11T09:10:00Z',
                updated_at: '2026-12-11T09:12:25Z',
              },
            ],
            total: 1,
            page: 1,
            page_size: 10,
          },
        },
      })
    }
    if (path.endsWith('/cc/calls/call-e2e-11/wrap-up') && req.method() === 'PUT') {
      wrapUpSaved = true
      return route.fulfill({
        json: { code: 200, data: { id: 11, call_id: 'call-e2e-11', disposition: 'sales_lead' } },
      })
    }
    if (path.endsWith('/cc/agents')) {
      return route.fulfill({
        json: { code: 200, data: { list: [{ id: 1, user_id: 1, extension: '1001', display_name: '管理员' }], total: 1 } },
      })
    }
    if (path.endsWith('/cc/fs/queues') || path.endsWith('/cc/fs/channels')) {
      return route.fulfill({ json: { code: 200, data: { list: [] } } })
    }
    if (path.endsWith('/cc/webphone/config')) {
      return route.fulfill({ json: { code: 200, data: { enabled: false } } })
    }
    if (path.endsWith('/cc/reports/overview')) {
      return route.fulfill({
        json: { code: 200, data: { total: 0, answered: 0, hour_buckets: [], agent_leaderboard: [], queue_leaderboard: [] } },
      })
    }
    if (path.endsWith('/cc/campaigns') && req.method() === 'GET') {
      return route.fulfill({ json: { code: 200, data: { list: campaigns, total: campaigns.length } } })
    }
    if (path.endsWith('/cc/campaigns') && req.method() === 'POST') {
      campaignCreated = true
      const body = req.postDataJSON()
      const created = {
        id: 2,
        tenant_id: 1,
        name: body.name,
        description: body.description || '',
        script: body.script || '',
        caller_ext: body.caller_ext || '1001',
        status: 'running',
        total_leads: 0,
        dialed_count: 0,
        connected_count: 0,
        created_by: 1,
        created_at: new Date().toISOString(),
        updated_at: new Date().toISOString(),
      }
      campaigns = [created, ...campaigns]
      return route.fulfill({ json: { code: 200, data: created } })
    }
    if (path.endsWith('/cc/campaigns/1/next-lead') && req.method() === 'POST') {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            lead: {
              id: 51,
              campaign_id: 1,
              phone: '13900139088',
              customer_name: '陈总',
              extra_note: '年付企业客户',
              status: 'dialing',
              attempts: 1,
            },
            script: '您好，这里是专属客户成功顾问，提醒您企业版将于本月到期。',
            campaign: { id: 1, name: '存量 VIP 续费回访', caller_ext: '1001', total_leads: 2 },
          },
        },
      })
    }
    if (path.endsWith('/cc/campaigns/1/leads/51/outcome') && req.method() === 'POST') {
      outcomeRecorded = true
      campaigns = campaigns.map((c) => (c.id === 1 ? { ...c, dialed_count: 1, connected_count: 1 } : c))
      return route.fulfill({
        json: { code: 200, data: { lead: { id: 51, status: 'connected' }, campaign: campaigns[0] } },
      })
    }
    return route.fulfill({ json: { code: 200, data: [] } })
  })

  // 1. /cc/calls: save Call Wrap-Up
  await page.goto('/cc/calls')
  await expect(page.getByText('13800138001', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: '话后小结' }).first().click()
  await page.locator('.ant-modal textarea').fill('客户需要下周发正式报价单')
  await page.getByRole('button', { name: '保存小结' }).click()
  await expect.poll(() => wrapUpSaved).toBe(true)

  // 2. /cc/workbench: switch to Outbound Campaigns, create campaign, claim lead & submit outcome
  await page.goto('/cc/workbench')
  await page.getByText('外呼任务批次', { exact: true }).click()
  await expect(page.getByText('存量 VIP 续费回访', { exact: true }).first()).toBeVisible()

  await page.getByRole('button', { name: '新建外呼批次' }).click()
  const modal = page.locator('.ant-modal').last()
  await modal.locator('input').first().fill('新客激活活动')
  await modal.getByRole('button', { name: '创建批次' }).click()
  await expect.poll(() => campaignCreated).toBe(true)
  await expect(modal).toBeHidden()

  await page.getByRole('button', { name: '领取下一号' }).last().click()
  await expect(page.getByText('13900139088', { exact: true })).toBeVisible()
  await expect(page.getByText('外呼话术脚本', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: '标记已接通' }).click()
  await expect.poll(() => outcomeRecorded).toBe(true)
})

test('呼叫中心升级：质检人工复核打分卡/申诉与坐席效能综合报表', async ({ page }) => {
  await seedAuth(page)
  let reviewSubmitted = false
  let appealSubmitted = false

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
    if (path.endsWith('/cc/qc/results') && req.method() === 'GET') {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [
              {
                id: 9,
                call_id: 'call-qc-9',
                score: reviewSubmitted ? 100 : 76,
                hits: '[]',
                qc_mode: 'llm+keyword',
                llm_score: 76,
                llm_summary: '坐席解答完整，语气平稳',
                review_status: reviewSubmitted ? 'adjusted' : appealSubmitted ? 'appealed' : 'unreviewed',
                manual_score: reviewSubmitted ? 100 : undefined,
                caller: '13900139000',
                callee: '1002',
                agent_ext: '1002',
                created_at: '2026-12-11T09:00:00Z',
              },
            ],
            total: 1,
            page: 1,
            page_size: 10,
          },
        },
      })
    }
    if (path.endsWith('/cc/qc/results/call-qc-9/review') && req.method() === 'POST') {
      reviewSubmitted = true
      return route.fulfill({ json: { code: 200, data: { id: 9, call_id: 'call-qc-9', score: 100, review_status: 'adjusted' } } })
    }
    if (path.endsWith('/cc/qc/results/call-qc-9/appeal') && req.method() === 'POST') {
      appealSubmitted = true
      return route.fulfill({ json: { code: 200, data: { id: 9, call_id: 'call-qc-9', review_status: 'appealed' } } })
    }
    if (path.endsWith('/cc/reports/overview')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            from: '2026-12-11T00:00:00+08:00',
            to: '2026-12-12T00:00:00+08:00',
            total_inbound: 18,
            total_outbound: 12,
            total: 30,
            answered: 27,
            answer_rate: 90.0,
            abandoned: 3,
            avg_talk_sec: 165,
            avg_wait_sec: 12,
            hour_buckets: [{ hour: 10, inbound: 8, answered: 7 }],
            agent_leaderboard: [{ agent_ext: '1002', answered: 16, total_talk_sec: 2640, avg_talk_sec: 165 }],
            queue_leaderboard: [{ queue: 'vip_support', entered: 18, answered: 15, abandoned: 3 }],
            disposition_breakdown: [
              { disposition: 'resolved', count: 14, ratio: 70 },
              { disposition: 'sales_lead', count: 6, ratio: 30 },
            ],
            agent_presence: [
              {
                agent_ext: '1002',
                available_sec: 7200,
                break_sec: 900,
                talk_sec: 2640,
                occupancy_rate: 26.8,
                avg_qc_score: 91.5,
                qc_count: 6,
              },
            ],
            qc_summary: {
              total_reviewed: 6,
              avg_score: 91.5,
              pass_rate: 100,
              fail_count: 0,
              pending_appeals: 1,
            },
          },
        },
      })
    }
    return route.fulfill({ json: { code: 200, data: [] } })
  })

  // 1. /cc/qc: manual scorecard review
  await page.goto('/cc/qc')
  await expect(page.getByText('坐席解答完整，语气平稳')).toBeVisible()
  await page.getByRole('button', { name: '人工复核' }).first().click()
  await expect(page.getByText('人工质检复核打分卡')).toBeVisible()
  await page.locator('.ant-modal textarea').fill('复听录音礼貌清晰，满分通过')
  await page.getByRole('button', { name: '提交复核评分' }).click()
  await expect.poll(() => reviewSubmitted).toBe(true)

  // 2. /cc/reports: presence efficiency + QC summary + disposition breakdown
  await page.goto('/cc/reports')
  await expect(page.getByText('坐席状态时长与质检效能榜')).toBeVisible()
  await expect(page.getByText('质检均分 91.5 · 达标率 100%')).toBeVisible()
  await expect(page.getByText('话后小结分类分布')).toBeVisible()
  await expect(page.getByText('14 (70%)')).toBeVisible()
})
