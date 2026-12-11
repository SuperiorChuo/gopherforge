import { expect, test, type Page } from '@playwright/test'

async function seedAuth(page: Page) {
  await page.addInitScript(() => {
    localStorage.setItem('access_token', 'fixture-access')
    localStorage.setItem('refresh_token', 'fixture-refresh')
    localStorage.setItem('app_locale', 'zh')
  })
  await page.routeWebSocket('**/api/v1/**', () => {})
}

test('审批待办中心升级：批量同意与外出审批代理人配置', async ({ page }) => {
  await seedAuth(page)
  let batchPayload: { task_ids?: number[]; action?: string; comment?: string } | null = null
  let createdDelegation = false
  let rules = [
    {
      id: 1,
      principal_user_id: 1,
      proxy_user_id: 2,
      definition_key: '',
      start_at: '2026-12-01T00:00:00Z',
      end_at: '2026-12-31T23:59:59Z',
      reason: '年假外出',
      enabled: true,
      created_at: '2026-12-01T00:00:00Z',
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
    if (path.endsWith('/users')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [
              { id: 1, username: 'admin', nickname: '管理员' },
              { id: 2, username: 'zhangsan', nickname: '张三' },
              { id: 3, username: 'lisi', nickname: '李四' },
            ],
            total: 3,
          },
        },
      })
    }
    if (path.endsWith('/bpm/tasks/todo')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [
              {
                id: 101,
                instance_id: 501,
                node_id: 'n-mgr',
                node_name: '部门经理审批',
                assignee_id: 1,
                status: 'pending',
                created_at: '2026-12-10T09:00:00Z',
                instance_title: 'Q4 采购预算申请',
                initiator_id: 2,
                biz_type: 'expense_claim',
              },
              {
                id: 102,
                instance_id: 502,
                node_id: 'n-mgr',
                node_name: '部门经理审批',
                assignee_id: 1,
                status: 'pending',
                created_at: '2026-12-10T10:00:00Z',
                instance_title: '客户差旅报销单',
                initiator_id: 3,
                biz_type: 'expense_claim',
              },
            ],
            total: 2,
          },
        },
      })
    }
    if (/\/bpm\/tasks\/\d+$/.test(path)) {
      const id = Number(path.split('/').pop())
      return route.fulfill({
        json: {
          code: 200,
          data: {
            task: { id, instance_id: id + 400, node_id: 'n-mgr', node_name: '部门经理审批', assignee_id: 1, status: 'pending' },
            instance: { id: id + 400, title: '审批单', status: 'running' },
            actions: ['approve', 'reject', 'transfer'],
          },
        },
      })
    }
    if (path.endsWith('/bpm/tasks/batch') && req.method() === 'POST') {
      batchPayload = req.postDataJSON()
      return route.fulfill({
        json: {
          code: 200,
          data: { total: 2, succeeded: 2, succeeded_ids: [101, 102], failed: [] },
        },
      })
    }
    if (path.endsWith('/bpm/cc/my')) {
      return route.fulfill({ json: { code: 200, data: { list: [], total: 0 } } })
    }
    if (path.endsWith('/bpm/startable')) {
      return route.fulfill({
        json: {
          code: 200,
          data: { list: [{ id: 1, key: 'expense_claim', name: '费用报销审批' }] },
        },
      })
    }
    if (path.endsWith('/bpm/delegations') && req.method() === 'GET') {
      return route.fulfill({ json: { code: 200, data: { list: rules, total: rules.length } } })
    }
    if (path.endsWith('/bpm/delegations') && req.method() === 'POST') {
      createdDelegation = true
      const body = req.postDataJSON()
      const created = {
        id: 2,
        principal_user_id: 1,
        proxy_user_id: body.proxy_user_id,
        definition_key: body.definition_key ?? '',
        start_at: body.start_at,
        end_at: body.end_at,
        reason: body.reason ?? '',
        enabled: true,
        created_at: new Date().toISOString(),
      }
      rules = [created, ...rules]
      return route.fulfill({ json: { code: 200, data: created } })
    }
    return route.fulfill({ json: { code: 200, data: [] } })
  })

  await page.goto('/bpm/tasks')
  await expect(page.getByText('Q4 采购预算申请')).toBeVisible()
  await expect(page.getByText('客户差旅报销单')).toBeVisible()

  // Select all pending tasks via table header checkbox and batch approve
  await page.locator('.ant-table-thead .ant-checkbox-input').check()
  await expect(page.getByText('已选择 2 条待办任务')).toBeVisible()
  await page.getByRole('button', { name: '批量同意' }).click()
  await page.locator('.ant-modal textarea').fill('统一复核无误')
  await page.getByRole('button', { name: '确认批量同意' }).click()
  await expect.poll(() => batchPayload?.action).toBe('approve')
  expect(batchPayload?.task_ids?.length).toBe(2)

  // Open Approval Delegation Rules Drawer and create a rule
  await page.getByRole('button', { name: '审批代理设置' }).click()
  await expect(page.getByText('外出 / 休假自动代理')).toBeVisible()
  await expect(page.getByText('全部流程')).toBeVisible()
  await page.getByRole('button', { name: '新增代理规则' }).click()
  const modal = page.locator('.ant-modal').last()
  await modal.locator('.ant-select').nth(1).click()
  await page.locator('.ant-select-item-option', { hasText: '李四' }).last().click()
  await modal.locator('textarea').fill('华东客户现场支持')
  await modal.getByRole('button', { name: '保存规则' }).click()
  await expect.poll(() => createdDelegation).toBe(true)
})

test('审批实例中心升级：A4 标准化审批单打印归档与耗时瓶颈分析面板', async ({ page }) => {
  await seedAuth(page)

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
    if (path.endsWith('/users')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [
              { id: 1, username: 'admin', nickname: '管理员' },
              { id: 2, username: 'zhangsan', nickname: '张三' },
            ],
            total: 2,
          },
        },
      })
    }
    if (path.endsWith('/bpm/instances/my')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [
              {
                id: 801,
                definition_id: 10,
                definition_key: 'expense_claim',
                title: '年度云服务采购付款申请',
                biz_type: 'expense_claim',
                biz_id: 'exp-801',
                status: 'approved',
                initiator_id: 1,
                form_snapshot: { amount_cents: 1280000, reason: '年度云资源续费' },
                created_at: '2026-12-08T08:00:00Z',
                finished_at: '2026-12-09T14:00:00Z',
              },
            ],
            total: 1,
          },
        },
      })
    }
    if (path.endsWith('/bpm/tasks/todo')) {
      return route.fulfill({ json: { code: 200, data: { list: [], total: 0 } } })
    }
    if (path.endsWith('/bpm/instances/801')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            id: 801,
            definition_id: 10,
            definition_key: 'expense_claim',
            title: '年度云服务采购付款申请',
            biz_type: 'expense_claim',
            biz_id: 'exp-801',
            status: 'approved',
            initiator_id: 1,
            form_snapshot: { amount_cents: 1280000, reason: '年度云资源续费' },
            created_at: '2026-12-08T08:00:00Z',
            finished_at: '2026-12-09T14:00:00Z',
          },
        },
      })
    }
    if (path.endsWith('/bpm/instances/801/timeline')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [
              { id: 1, action: 'submit', operator_id: 1, created_at: '2026-12-08T08:00:00Z' },
              {
                id: 2,
                node_id: 'n-fin',
                node_name: '财务总监复核',
                action: 'approve',
                operator_id: 2,
                detail: { comment: '预算合规，同意放行' },
                created_at: '2026-12-09T14:00:00Z',
              },
            ],
          },
        },
      })
    }
    if (path.endsWith('/bpm/instances/801/diagram')) {
      return route.fulfill({
        json: {
          code: 200,
          data: { node_tree: { version: 1, start: { id: 'n-start', name: '发起', type: 'start' } }, nodes: {} },
        },
      })
    }
    if (path.endsWith('/bpm/stats')) {
      const days = Number(url.searchParams.get('days') || '30')
      return route.fulfill({
        json: {
          code: 200,
          data: {
            days,
            summary: {
              total: 42,
              approved: 36,
              rejected: 4,
              pass_rate: 90,
              avg_completion_hours: 11.4,
              overdue_pending_count: 2,
              active_delegation_count: 3,
            },
            status_counts: { running: 2, approved: 36, rejected: 4, canceled: 0, suspended: 0 },
            trend: [
              { date: '2026-12-09', count: 5 },
              { date: '2026-12-10', count: 8 },
            ],
            definitions: [
              { definition_key: 'expense_claim', name: '费用报销审批', total: 42, approved: 36, rejected: 4, running: 2, avg_hours: 11.4 },
            ],
            node_bottlenecks: [
              { node_name: '财务总监复核', acted: 38, avg_hours: 16.5, max_hours: 48.2, timeout_count: 3, pending_count: 2 },
            ],
            approvers: [
              { user_id: 2, handled: 38, approved: 35, rejected: 3, avg_hours: 8.2, timeout_count: 1 },
            ],
          },
        },
      })
    }
    return route.fulfill({ json: { code: 200, data: [] } })
  })

  await page.goto('/bpm/instances')
  await expect(page.getByText('年度云服务采购付款申请')).toBeVisible()

  // Open standardized printable voucher modal
  await page.getByRole('button', { name: '打印' }).first().click()
  await expect(page.getByText('企业审批归档凭证')).toBeVisible()
  await expect(page.getByText('¥12,800.00')).toBeVisible()
  await expect(page.getByText('预算合规，同意放行')).toBeVisible()
  await expect(page.getByRole('button', { name: '打印 / 导出 PDF' })).toBeVisible()
  await page.getByRole('button', { name: '关闭' }).click()

  // Open Bottleneck & Efficiency Analytics Drawer
  await page.getByRole('button', { name: '耗时瓶颈分析' }).click()
  await expect(page.getByText('总体通过率')).toBeVisible()
  await expect(page.getByText('节点耗时瓶颈排行（Top 10）')).toBeVisible()
  await expect(page.getByText('财务总监复核')).toBeVisible()
  await expect(page.getByText('审批人效率排行（Top 10）')).toBeVisible()
  await expect(page.getByText('48.2 小时')).toBeVisible()
})
