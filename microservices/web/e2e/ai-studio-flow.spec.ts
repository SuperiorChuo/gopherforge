import { expect, test, type Page } from '@playwright/test'

async function seedAuth(page: Page) {
  await page.addInitScript(() => {
    localStorage.setItem('access_token', 'fixture-access')
    localStorage.setItem('refresh_token', 'fixture-refresh')
    localStorage.setItem('app_locale', 'zh')
  })
  await page.routeWebSocket('**/api/v1/**', () => {})
}

test('AI 知识库二期：RAG 三路召回调试台与网页 URL 增量同步', async ({ page }) => {
  await seedAuth(page)
  let syncCalled = false

  await page.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const path = url.pathname

    if (path.endsWith('/user/me')) {
      return route.fulfill({ json: { code: 200, data: { id: 1, username: 'admin', roles: [{ code: 'super_admin' }], permissions: ['*'] } } })
    }
    if (path.endsWith('/ai/kb/collections')) {
      return route.fulfill({ json: { code: 200, data: { list: [{ id: 1, name: '售后 FAQ', chunk_size: 500, chunk_overlap: 50, rerank_enabled: true, document_count: 1 }] } } })
    }
    if (path.endsWith('/ai/kb/documents') && req.method() === 'GET') {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [
              {
                id: 11,
                collection_id: 1,
                title: '官方退款政策页',
                source_type: 'url',
                source_uri: 'https://docs.example.com/refund',
                status: 'ready',
                sync_interval_minutes: 60,
                sync_status: 'synced',
                chunk_count: 4,
                created_at: '2026-12-10T09:00:00Z',
              },
            ],
            total: 1,
          },
        },
      })
    }
    if (path.endsWith('/ai/kb/documents/11/sync') && req.method() === 'POST') {
      syncCalled = true
      return route.fulfill({
        json: {
          code: 200,
          data: { id: 11, title: '官方退款政策页', changed: false, sync_status: 'unchanged', chunk_count: 4, content_hash: 'abc', synced_at: '2026-12-11T10:00:00Z' },
        },
      })
    }
    if (path.endsWith('/ai/kb/debug-retrieval') && req.method() === 'POST') {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            query: '退款流程是什么',
            top_k: 6,
            terms: ['退款', '流程'],
            reranked: true,
            rerank_model: 'bge-reranker-v2-m3',
            degraded: false,
            timings: { keyword_ms: 4, embed_ms: 12, vector_ms: 5, rerank_ms: 7, total_ms: 28 },
            keyword_count: 3,
            vector_count: 4,
            items: [
              {
                document_id: 11,
                title: '官方退款政策页',
                chunk_index: 0,
                content: '提交退款申请后 3 个工作日内原路退回至原支付账户。',
                snippet: '提交退款申请后 3 个工作日内原路退回至原支付账户。',
                citation: '[Doc#11 · 官方退款政策页 · #0]',
                match_type: 'hybrid',
                matched_terms: ['退款'],
                vector_rank: 2,
                vector_score: 0.892,
                keyword_rank: 1,
                keyword_score: 0.78,
                rrf_rank: 3,
                rrf_score: 0.0325,
                rerank_rank: 1,
                rerank_score: 0.964,
                final_rank: 1,
                final_score: 0.964,
              },
            ],
          },
        },
      })
    }
    return route.fulfill({ json: { code: 200, data: [] } })
  })

  await page.goto('/ai/knowledge')
  await expect(page.getByText('官方退款政策页')).toBeVisible()
  await expect(page.getByText('定时')).toBeVisible()

  // Trigger URL incremental sync
  await page.getByRole('button', { name: '增量同步' }).first().click()
  await expect.poll(() => syncCalled).toBe(true)

  // Open RAG 3-way Debug Lab
  await page.getByRole('button', { name: 'RAG 调试台' }).click()
  await page.locator('.ant-drawer textarea').fill('退款流程是什么')
  await page.getByRole('button', { name: '运行召回对比' }).click()
  await expect(page.getByTestId('rag-debug-timings')).toBeVisible()
  await expect(page.getByText('总耗时 28ms')).toBeVisible()
  await expect(page.getByText('Rerank ↑2')).toBeVisible()
})

test('AI Agent 工作室二期：Run Trace 瀑布图、触发器与评测集回归', async ({ page }) => {
  await seedAuth(page)

  await page.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const path = url.pathname

    if (path.endsWith('/user/me')) {
      return route.fulfill({ json: { code: 200, data: { id: 1, username: 'admin', roles: [{ code: 'super_admin' }], permissions: ['*'] } } })
    }
    if (path.endsWith('/agent-kernel/agents')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [{ id: 1, agent_key: 'ops-bot', name: '运维巡检 Agent', description: '自动巡检', status: 'active', latest_version_id: 2, created_at: '2026-12-10T08:00:00Z', updated_at: '2026-12-10T08:00:00Z' }],
            total: 1,
          },
        },
      })
    }
    if (path.endsWith('/agent-kernel/approvals')) {
      return route.fulfill({ json: { code: 200, data: { list: [], total: 0 } } })
    }
    if (path.endsWith('/agent-kernel/runs') && req.method() === 'GET') {
      return route.fulfill({ json: { code: 200, data: { list: [], total: 0 } } })
    }
    if (path.endsWith('/agent-kernel/triggers') && req.method() === 'GET') {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [
              {
                id: 5,
                agent_id: 1,
                name: '告警 Webhook 触发器',
                trigger_type: 'webhook',
                webhook_token: 'whk_testtoken123456',
                input_template: '分析告警：{{payload}}',
                enabled: true,
                trigger_count: 3,
                last_run_id: 501,
                created_at: '2026-12-10T08:00:00Z',
              },
            ],
          },
        },
      })
    }
    if (path.endsWith('/agent-kernel/triggers/5/fire') && req.method() === 'POST') {
      return route.fulfill({
        json: { code: 200, data: { run: { id: 501, status: 'succeeded' } } },
      })
    }
    if (path.endsWith('/agent-kernel/runs/501') && req.method() === 'GET') {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            run: {
              id: 501,
              agent_definition_id: 1,
              agent_version_id: 2,
              input: '分析告警：cpu_high',
              status: 'succeeded',
              attempt: 1,
              max_steps: 8,
              timeout_seconds: 120,
              output: '已完成 CPU 告警巡检，当前节点负载正常。',
              started_at: '2026-12-11T10:00:00.000Z',
              finished_at: '2026-12-11T10:00:02.000Z',
              created_at: '2026-12-11T10:00:00.000Z',
              updated_at: '2026-12-11T10:00:02.000Z',
            },
            definition: { id: 1, agent_key: 'ops-bot', name: '运维巡检 Agent', status: 'active' },
            version: { id: 2, version: 1, model_id: 1, tools: ['kb_search'] },
            steps: [
              { id: 1, ordinal: 1, kind: 'model', status: 'succeeded', name: 'gpt-4o', input_tokens: 120, output_tokens: 45, started_at: '2026-12-11T10:00:00.000Z', finished_at: '2026-12-11T10:00:00.800Z' },
              { id: 2, ordinal: 2, kind: 'tool', status: 'succeeded', name: 'kb_search', input_tokens: 0, output_tokens: 0, started_at: '2026-12-11T10:00:00.800Z', finished_at: '2026-12-11T10:00:01.200Z' },
              { id: 3, ordinal: 3, kind: 'model', status: 'succeeded', name: 'gpt-4o', input_tokens: 200, output_tokens: 80, started_at: '2026-12-11T10:00:01.200Z', finished_at: '2026-12-11T10:00:02.000Z' },
            ],
            tool_calls: [{ id: 10, step_id: 2, tool_name: 'kb_search', status: 'succeeded', arguments: { query: 'cpu' }, result: { list: [] }, attempt: 1, started_at: '2026-12-11T10:00:00.800Z', finished_at: '2026-12-11T10:00:01.200Z' }],
            events: [],
            events_has_more: false,
            events_next_cursor: 0,
          },
        },
      })
    }
    if (path.endsWith('/agent-kernel/eval-suites')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [{ id: 7, agent_id: 1, name: '运维巡检回归集', description: '核心巡检校验', cases: [{ id: 'c1', input: '检查告警' }] }],
          },
        },
      })
    }
    if (path.endsWith('/agent-kernel/eval-runs')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [
              { id: 9, suite_id: 7, agent_id: 1, version_id: 2, status: 'completed', total_cases: 1, passed_cases: 1, pass_rate: 1, avg_latency_ms: 1950, total_tokens: 445, started_at: '2026-12-11T10:00:00Z' },
            ],
          },
        },
      })
    }
    if (path.endsWith('/agent-kernel/eval-runs/9')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            id: 9,
            suite_id: 7,
            agent_id: 1,
            status: 'completed',
            total_cases: 1,
            passed_cases: 1,
            pass_rate: 1,
            avg_latency_ms: 1950,
            total_tokens: 445,
            results: [
              { case_id: 'c1', case_name: 'CPU 巡检', run_id: 501, input: '检查告警', output: '节点负载正常', passed: true, score: 100, latency_ms: 1950, total_tokens: 445, matched_keywords: ['正常'], used_tools: ['kb_search'] },
            ],
          },
        },
      })
    }
    return route.fulfill({ json: { code: 200, data: [] } })
  })

  await page.goto('/ai/agents')

  // Tab 1: 高阶运维 -> 定时与自动触发 + Fire -> opens RunDrawer with Trace Waterfall
  await page.getByRole('tab', { name: '高阶运维' }).click()
  await page.getByText('定时与自动触发', { exact: true }).click()
  await expect(page.getByText('告警 Webhook 触发器')).toBeVisible()
  await page.getByRole('button', { name: '测试触发' }).click()
  await expect(page.getByTestId('agent-trace-waterfall')).toBeVisible()
  await expect(page.getByText('Tokens 445 (320/125)')).toBeVisible()

  // Close drawer & Tab 2: 评测回归 + Report Drawer
  await page.locator('.ant-drawer-close').click()
  await page.getByText('评测回归', { exact: true }).click()
  await expect(page.getByText('运维巡检回归集').first()).toBeVisible()
  await page.getByRole('button', { name: '详情' }).click()
  await expect(page.getByText('回归评测报告 #9')).toBeVisible()
  await expect(page.getByText('✓ 正常')).toBeVisible()
})
