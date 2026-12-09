import { test, expect, type Page } from '@playwright/test'

async function installKnowledgeAndAgentRoutes(page: Page) {
  await page.route('**/api/v1/**', async route => {
    const req = route.request()
    const url = new URL(req.url())
    if (url.pathname === '/api/v1/ai/kb/documents' && req.method() === 'GET') {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [{ id: 21, title: '财务退款手册', chunk_count: 2, created_at: '2026-12-04T08:00:00Z' }],
            total: 1,
          },
        },
      })
    }
    if (url.pathname === '/api/v1/ai/kb/search' && req.method() === 'POST') {
      const body = req.postDataJSON() as { query?: string; mode?: string; top_k?: number }
      return route.fulfill({
        json: {
          code: 200,
          data: {
            mode: body.mode ?? 'hybrid',
            effective_mode: 'keyword',
            degraded: true,
            degraded_reason: 'embed_unavailable',
            terms: ['退款流程', '退款'],
            list: [
              {
                document_id: 21,
                title: '财务退款手册',
                chunk_index: 0,
                content: '完整原文前缀说明：用户发起售后退款流程申请后，需由客服核验订单状态并在 3 个工作日内完成原路退款审批与入账确认。完整原文后缀补充条款。',
                snippet: '…发起售后退款流程申请后，需由客服核验订单状态并在 3 个工作日内完成原路退款审批…',
                score: 0.92,
                match_type: 'keyword',
                keyword_score: 0.92,
                matched_terms: ['退款流程', '退款'],
                citation: '[Doc#21 · 财务退款手册 · #0]',
              },
            ],
            citations: [
              {
                document_id: 21,
                title: '财务退款手册',
                chunk_index: 0,
                score: 0.92,
                match_type: 'keyword',
                citation: '[Doc#21 · 财务退款手册 · #0]',
                snippet: '…发起售后退款流程申请后，需由客服核验订单状态并在 3 个工作日内完成原路退款审批…',
                matched_terms: ['退款流程', '退款'],
              },
            ],
          },
        },
      })
    }
    if (url.pathname === '/api/v1/ai/agent-kernel/runs/301' && req.method() === 'GET') {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            run: {
              id: 301,
              tenant_id: 1,
              agent_definition_id: 1,
              agent_version_id: 1,
              requested_by: 1,
              idempotency_key: 'idem-cite-1',
              input: '退款流程要几个工作日？',
              status: 'succeeded',
              attempt: 1,
              max_steps: 4,
              timeout_seconds: 60,
              output: '根据 [Doc#12 · 退款与售后规范 · #1]，标准退款流程在 3 个工作日内原路退回。',
              error_code: '',
              error_message: '',
              created_at: '2026-12-04T08:00:00Z',
              updated_at: '2026-12-04T08:00:02Z',
              finished_at: '2026-12-04T08:00:02Z',
            },
            definition: {
              id: 1, tenant_id: 1, agent_key: 'kb_assistant', name: '知识库客服 Agent',
              description: '', status: 'active', created_by: 1,
              created_at: '2026-12-04T08:00:00Z', updated_at: '2026-12-04T08:00:00Z',
            },
            version: {
              id: 1, tenant_id: 1, agent_definition_id: 1, version: 1,
              schema_version: 'agent-spec/v1', model_id: 1, instructions: '回答必须附带引用',
              tools: ['knowledge_search'], max_steps: 4, timeout_seconds: 60,
              spec_sha256: 'hash', created_by: 1, created_at: '2026-12-04T08:00:00Z',
            },
            steps: [],
            tool_calls: [
              {
                id: 501,
                run_id: 301,
                step_id: 10,
                provider_call_id: 'call_kb_1',
                tool_name: 'knowledge_search',
                arguments: { query: '退款流程', top_k: 5 },
                status: 'succeeded',
                attempt: 1,
                started_at: '2026-12-04T08:00:00Z',
                finished_at: '2026-12-04T08:00:01Z',
                result: {
                  mode: 'hybrid',
                  effective_mode: 'hybrid',
                  terms: ['退款流程', '退款'],
                  citations: [
                    {
                      document_id: 12,
                      title: '退款与售后规范',
                      chunk_index: 1,
                      score: 0.96,
                      match_type: 'hybrid',
                      citation: '[Doc#12 · 退款与售后规范 · #1]',
                      snippet: '标准退款流程将在审批后 3 个工作日内原路退回。',
                      matched_terms: ['退款流程', '退款'],
                    },
                    {
                      document_id: 14,
                      title: '异常赔付补充',
                      chunk_index: 0,
                      score: 0.61,
                      match_type: 'vector',
                      citation: '[Doc#14 · 异常赔付补充 · #0]',
                      snippet: '超时订单支持申请额外补贴。',
                      matched_terms: ['退款'],
                    },
                  ],
                  matches: [],
                },
              },
            ],
            events: [],
            events_has_more: false,
            events_next_cursor: 0,
          },
        },
      })
    }
    return route.fulfill({ json: { code: 200, data: {} } })
  })
}

test('RunDrawer renders structured KB citations, match tags, output link badge, and expandable snippets', async ({ page }) => {
  await installKnowledgeAndAgentRoutes(page)
  await page.route('**/agent-citations-fixture', route => route.fulfill({
    contentType: 'text/html',
    body: `<!doctype html><html><head><meta charset="utf-8"></head><body><div id="root"></div><script type="module">
      const runtime = (await import('/@react-refresh')).default;
      runtime.injectIntoGlobalHook(window); window.$RefreshReg$ = () => {}; window.$RefreshSig$ = () => type => type; window.__vite_plugin_react_preamble_installed__ = true;
      window.__hybridFixture = { kind: 'run', runId: 301 };
      await import('/e2e/fixtures/hybrid-mount.tsx');
    </script></body></html>`,
  }))

  await page.goto('/agent-citations-fixture')
  const panel = page.getByTestId('agent-citations-panel')
  await expect(panel).toBeVisible()
  await expect(panel.getByText('知识库引用溯源 (2)')).toBeVisible()
  await expect(panel.getByText('混合召回 RRF')).toBeVisible()

  const items = panel.getByTestId('agent-citation-item')
  await expect(items).toHaveCount(2)
  await expect(items.first()).toContainText('[Doc#12 · 退款与售后规范 · #1]')
  await expect(items.first()).toContainText('回答已引用')
  await expect(items.first()).toContainText('相关度 96%')
  await expect(items.first().locator('mark.ai-kb-highlight').first()).toHaveText('退款流程')

  // Second citation starts collapsed; clicking 查看片段 reveals its snippet.
  await expect(items.nth(1).getByText('超时订单支持申请额外补贴。')).toBeHidden()
  await items.nth(1).getByRole('button', { name: '查看片段' }).click()
  await expect(items.nth(1).getByText('超时订单支持申请额外补贴。')).toBeVisible()
})

test('KnowledgePage displays hybrid mode selector, keyword fallback alert, citations, and snippet toggle', async ({ page }) => {
  await installKnowledgeAndAgentRoutes(page)
  await page.route('**/kb-hybrid-fixture', route => route.fulfill({
    contentType: 'text/html',
    body: `<!doctype html><html><head><meta charset="utf-8"></head><body><div id="root"></div><script type="module">
      const runtime = (await import('/@react-refresh')).default;
      runtime.injectIntoGlobalHook(window); window.$RefreshReg$ = () => {}; window.$RefreshSig$ = () => type => type; window.__vite_plugin_react_preamble_installed__ = true;
      window.__hybridFixture = { kind: 'knowledge', permissions: ['ai:kb:write'] };
      await import('/e2e/fixtures/hybrid-mount.tsx');
    </script></body></html>`,
  }))

  await page.goto('/kb-hybrid-fixture')
  await expect(page.getByText('财务退款手册')).toBeVisible()
  await page.getByRole('button', { name: '检索测试' }).click()

  const drawer = page.getByRole('dialog', { name: '知识库检索测试' })
  await expect(drawer).toBeVisible()
  await expect(drawer.getByText('混合召回 RRF')).toBeVisible()
  await drawer.getByPlaceholder('输入一句话，检索最相关的文档分块').fill('退款流程怎么审批')
  await drawer.getByRole('button', { name: /检\s*索/ }).click()

  await expect(drawer.getByText('已自动降级为关键词检索')).toBeVisible()
  await expect(drawer.getByText('[Doc#21 · 财务退款手册 · #0]')).toBeVisible()
  await expect(drawer.locator('mark.ai-kb-highlight').first()).toHaveText('退款流程')

  // Expand full chunk and collapse back to highlighted snippet.
  await expect(drawer.getByText('完整原文后缀补充条款')).toBeHidden()
  await drawer.getByRole('button', { name: '展开完整分块' }).click()
  await expect(drawer.getByText(/完整原文后缀补充条款/)).toBeVisible()
  await drawer.getByRole('button', { name: '仅看高亮摘要' }).click()
  await expect(drawer.getByText('完整原文后缀补充条款')).toBeHidden()
})
