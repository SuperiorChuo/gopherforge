import { test, expect, type Page } from '@playwright/test'

// 组件 lane：本地 Vite 挂 RunDrawer，不需要登录态。用于验证事件流驱动的两个行为：
// ① 逐帧刷新必须被节流（后端单轮最多推 200 条事件）；
// ② 流"正常结束"（干净 EOF、无 done 帧）也必须收尾，不能永远停在"实时跟踪中"。
const componentURL = process.env.E2E_COMPONENT_BASE_URL || 'http://127.0.0.1:13201'

const RUN_ID = 920001

function detailsPayload(events: Array<{ id: number; type: string }>, status = 'running') {
  return {
    run: { id: RUN_ID, status, definition_id: 1, version_id: 1, requested_by: 1, input: 'x', error_message: '', created_at: '2026-09-08T00:00:00Z' },
    definition: { id: 1, name: '定义' },
    version: { id: 1, version: 1 },
    steps: [],
    events: events.map(event => ({ ...event, run_id: RUN_ID, occurred_at: '2026-09-08T00:00:00Z' })),
    events_has_more: false,
    events_next_cursor: events.at(-1)?.id ?? 0,
  }
}

async function mountDrawer(page: Page, options: { frames: number; endWithoutDone: boolean; detailRequests: number[]; streamDelayMs?: number }) {
  await page.route(`**/api/v1/ai/agent-kernel/runs/${RUN_ID}?*`, route => {
    options.detailRequests.push(Number(new URL(route.request().url()).searchParams.get('after_id')))
    return route.fulfill({ json: { code: 200, data: detailsPayload([{ id: 1, type: 'run.queued' }]) } })
  })
  await page.route(`**/api/v1/ai/agent-kernel/runs/${RUN_ID}/events*`, async route => {
    // 延迟返回：让"已开始跟踪"这一中间态可被观测，避免流太快导致断言竞态。
    if (options.streamDelayMs) await new Promise(resolve => setTimeout(resolve, options.streamDelayMs))
    // 一次给出 N 条数据帧；endWithoutDone 时**不发** done 帧，模拟网关干净收流。
    const frames = Array.from({ length: options.frames }, (_, i) =>
      `data: ${JSON.stringify({ id: i + 2, run_id: RUN_ID, type: `run.step.${i + 2}`, occurred_at: '2026-09-08T00:00:00Z' })}\n\n`).join('')
    const tail = options.endWithoutDone ? '' : 'event: done\ndata: {"run_id":920001}\n\n'
    return route.fulfill({ status: 200, headers: { 'Content-Type': 'text/event-stream' }, body: frames + tail })
  })
  await page.route('**/agent-run-component', route => route.fulfill({
    contentType: 'text/html',
    body: `<!doctype html><div id="root"></div><script type="module">
    const runtime = (await import('/@react-refresh')).default;
    runtime.injectIntoGlobalHook(window); window.$RefreshReg$ = () => {}; window.$RefreshSig$ = () => type => type; window.__vite_plugin_react_preamble_installed__ = true;
    const React = (await import('/node_modules/.vite/deps/react.js')).default;
    const { createRoot } = (await import('/node_modules/.vite/deps/react-dom_client.js')).default;
    const { Provider } = (await import('/node_modules/.vite/deps/react-redux.js'));
    const { store } = await import('/src/store/index.ts');
    await import('/src/i18n/init.ts');
    const { App } = await import('/node_modules/.vite/deps/antd.js');
    const FeedbackBridge = (await import('/src/utils/feedback.ts')).default;
    const Drawer = (await import('/src/pages/ai/agents/run-drawer.tsx')).default;
    createRoot(document.getElementById('root')).render(
      React.createElement(Provider, { store },
        React.createElement(App, null,
          React.createElement(FeedbackBridge),
          React.createElement(Drawer, { runId: ${RUN_ID}, open: true, onClose: () => {} })))
    );
  </script>`,
  }))
  await page.goto(new URL('/agent-run-component', componentURL).href)
  await expect(page.getByRole('dialog')).toBeVisible()
}

test('逐帧事件不得各自触发一次详情请求（请求风暴）', async ({ page }) => {
  const detailRequests: number[] = []
  await mountDrawer(page, { frames: 50, endWithoutDone: false, detailRequests })
  // 等流跑完（done 分支会再刷一次）
  await page.waitForTimeout(2500)
  // 未节流时这里会是 50+ 次；节流后应是个位数（首帧 + 尾沿 + done 各一次量级）。
  expect(detailRequests.length).toBeLessThan(6)
})

test('流正常结束（无 done 帧）也必须停止实时跟踪', async ({ page }) => {
  const detailRequests: number[] = []
  await mountDrawer(page, { frames: 3, endWithoutDone: true, detailRequests, streamDelayMs: 1200 })
  // 这一步同时是防空洞断言：能观察到"跟踪中"才证明流真的开起来了。
  await expect(page.getByText('实时跟踪中…')).toBeVisible()
  // 干净 EOF 后必须收尾；只挂 .catch 的实现会永远停在"实时跟踪中"。
  await expect(page.getByText('未连接实时流')).toBeVisible({ timeout: 5000 })
})

test('model.delta 增量帧实时渲染且不触发详情请求风暴', async ({ page }) => {
  const detailRequests: number[] = []
  await page.route(`**/api/v1/ai/agent-kernel/runs/${RUN_ID}?*`, route => {
    detailRequests.push(Number(new URL(route.request().url()).searchParams.get('after_id')))
    return route.fulfill({ json: { code: 200, data: detailsPayload([{ id: 1, type: 'run.started' }]) } })
  })
  await page.route(`**/api/v1/ai/agent-kernel/runs/${RUN_ID}/events*`, async route => {
    const body = [
      `event: model.delta\ndata: ${JSON.stringify({ run_id: RUN_ID, step_ordinal: 1, delta: '增量' })}\n\n`,
      `event: model.delta\ndata: ${JSON.stringify({ run_id: RUN_ID, step_ordinal: 1, delta: '流式回复' })}\n\n`,
    ].join('')
    return route.fulfill({ status: 200, headers: { 'Content-Type': 'text/event-stream' }, body })
  })
  await page.route('**/agent-run-component', route => route.fulfill({
    contentType: 'text/html',
    body: `<!doctype html><div id="root"></div><script type="module">
    const runtime = (await import('/@react-refresh')).default;
    runtime.injectIntoGlobalHook(window); window.$RefreshReg$ = () => {}; window.$RefreshSig$ = () => type => type; window.__vite_plugin_react_preamble_installed__ = true;
    const React = (await import('/node_modules/.vite/deps/react.js')).default;
    const { createRoot } = (await import('/node_modules/.vite/deps/react-dom_client.js')).default;
    const { Provider } = (await import('/node_modules/.vite/deps/react-redux.js'));
    const { store } = await import('/src/store/index.ts');
    await import('/src/i18n/init.ts');
    const { App } = await import('/node_modules/.vite/deps/antd.js');
    const FeedbackBridge = (await import('/src/utils/feedback.ts')).default;
    const Drawer = (await import('/src/pages/ai/agents/run-drawer.tsx')).default;
    createRoot(document.getElementById('root')).render(
      React.createElement(Provider, { store },
        React.createElement(App, null,
          React.createElement(FeedbackBridge),
          React.createElement(Drawer, { runId: ${RUN_ID}, open: true, onClose: () => {} })))
    );
  </script>`,
  }))
  await page.goto(new URL('/agent-run-component', componentURL).href)
  await expect(page.getByText('实时生成中…')).toBeVisible()
  await expect(page.getByText('增量流式回复')).toBeVisible()
  expect(detailRequests.length).toBe(1)
})

test('已完成会话 Run 支持查看多轮并发送追问切换到新 Run', async ({ page }) => {
  const NEXT_RUN_ID = 920002
  const SESSION_ID = 77
  const postedRuns: Array<{ body: unknown; idempotencyKey: string | null }> = []

  await page.route(`**/api/v1/ai/agent-kernel/runs/${RUN_ID}?*`, route => route.fulfill({
    json: {
      code: 200,
      data: {
        run: {
          id: RUN_ID, status: 'succeeded', agent_definition_id: 1, agent_version_id: 1,
          session_id: SESSION_ID, requested_by: 1, input: '第一轮问题', output: '第一轮回答',
          error_message: '', created_at: '2026-09-08T00:00:00Z',
        },
        definition: { id: 1, name: '多轮助手', status: 'active' },
        version: { id: 1, version: 1 },
        steps: [],
        tool_calls: [],
        events: [{ id: 1, run_id: RUN_ID, type: 'run.completed', occurred_at: '2026-09-08T00:00:00Z' }],
        events_has_more: false,
        events_next_cursor: 1,
        session: { id: SESSION_ID, agent_definition_id: 1, title: '第一轮问题', status: 'active', turn_count: 1 },
        session_runs: [{ id: RUN_ID, status: 'succeeded', input: '第一轮问题', output: '第一轮回答', created_at: '2026-09-08T00:00:00Z' }],
      },
    },
  }))
  await page.route('**/api/v1/ai/agent-kernel/agents/1/runs', async route => {
    const req = route.request()
    postedRuns.push({
      body: req.postDataJSON(),
      idempotencyKey: req.headers()['idempotency-key'] ?? null,
    })
    return route.fulfill({
      json: {
        code: 200,
        data: {
          reused: false,
          run: { id: NEXT_RUN_ID, session_id: SESSION_ID, status: 'queued', input: '继续追问细节' },
        },
      },
    })
  })
  await page.route(`**/api/v1/ai/agent-kernel/runs/${NEXT_RUN_ID}?*`, route => route.fulfill({
    json: {
      code: 200,
      data: {
        run: {
          id: NEXT_RUN_ID, status: 'succeeded', agent_definition_id: 1, agent_version_id: 1,
          session_id: SESSION_ID, parent_run_id: RUN_ID, requested_by: 1, input: '继续追问细节',
          output: '第二轮详细回答', error_message: '', created_at: '2026-09-08T00:01:00Z',
        },
        definition: { id: 1, name: '多轮助手', status: 'active' },
        version: { id: 1, version: 1 },
        steps: [],
        tool_calls: [],
        events: [{ id: 2, run_id: NEXT_RUN_ID, type: 'run.completed', occurred_at: '2026-09-08T00:01:00Z' }],
        events_has_more: false,
        events_next_cursor: 2,
        session: { id: SESSION_ID, agent_definition_id: 1, title: '第一轮问题', status: 'active', turn_count: 2 },
        session_runs: [
          { id: RUN_ID, status: 'succeeded', input: '第一轮问题', output: '第一轮回答', created_at: '2026-09-08T00:00:00Z' },
          { id: NEXT_RUN_ID, status: 'succeeded', input: '继续追问细节', output: '第二轮详细回答', created_at: '2026-09-08T00:01:00Z' },
        ],
      },
    },
  }))
  await page.route('**/agent-run-component', route => route.fulfill({
    contentType: 'text/html',
    body: `<!doctype html><div id="root"></div><script type="module">
    const runtime = (await import('/@react-refresh')).default;
    runtime.injectIntoGlobalHook(window); window.$RefreshReg$ = () => {}; window.$RefreshSig$ = () => type => type; window.__vite_plugin_react_preamble_installed__ = true;
    const React = (await import('/node_modules/.vite/deps/react.js')).default;
    const { createRoot } = (await import('/node_modules/.vite/deps/react-dom_client.js')).default;
    const { Provider } = (await import('/node_modules/.vite/deps/react-redux.js'));
    const { store } = await import('/src/store/index.ts');
    const { login } = await import('/src/store/slices/authSlice.ts');
    store.dispatch(login.fulfilled({ user: { id: 1, username: 'admin', permissions: ['ai:agent:list', 'ai:agent:run'], roles: [] } }, 'test-auth', {}));
    await import('/src/i18n/init.ts');
    const { App } = await import('/node_modules/.vite/deps/antd.js');
    const FeedbackBridge = (await import('/src/utils/feedback.ts')).default;
    const Drawer = (await import('/src/pages/ai/agents/run-drawer.tsx')).default;
    createRoot(document.getElementById('root')).render(
      React.createElement(Provider, { store },
        React.createElement(App, null,
          React.createElement(FeedbackBridge),
          React.createElement(Drawer, { runId: ${RUN_ID}, open: true, onClose: () => {} })))
    );
  </script>`,
  }))

  await page.goto(new URL('/agent-run-component', componentURL).href)
  await expect(page.getByText(`会话 #${SESSION_ID} · 1 轮`)).toBeVisible()
  await expect(page.getByText('第一轮回答')).toBeVisible()
  await page.getByPlaceholder(/输入下一轮追问/).fill('继续追问细节')
  await page.getByRole('button', { name: /发送追问/ }).click()

  await expect(page.getByText('第二轮详细回答')).toBeVisible()
  await expect(page.getByText(`会话 #${SESSION_ID} · 2 轮`)).toBeVisible()
  expect(postedRuns).toHaveLength(1)
  expect(postedRuns[0].body).toEqual({ input: '继续追问细节', session_id: SESSION_ID })
  expect(postedRuns[0].idempotencyKey).toBeTruthy()
})

test('等待人工审批 Run 可查看参数并批准继续，且展示工具调用明细', async ({ page }) => {
  const APPROVAL_ID = 501
  const approveCalls: Array<unknown> = []
  let approved = false

  await page.route(`**/api/v1/ai/agent-kernel/runs/${RUN_ID}?*`, route => {
    const status = approved ? 'succeeded' : 'waiting_approval'
    const toolStatus = approved ? 'succeeded' : 'waiting_approval'
    return route.fulfill({
      json: {
        code: 200,
        data: {
          run: {
            id: RUN_ID, status, agent_definition_id: 1, agent_version_id: 1,
            requested_by: 1, input: '整理并归档 SOP',
            output: approved ? 'SOP 已审批并保存到文档 #88' : '',
            paused_ms: approved ? 12000 : 0,
            error_message: '', created_at: '2026-09-08T00:00:00Z',
          },
          definition: { id: 1, name: '文档助手', status: 'active' },
          version: { id: 1, version: 1 },
          steps: [{
            id: 1, tenant_id: 1, run_id: RUN_ID, ordinal: 1, kind: 'tool', status: toolStatus,
            name: 'kb_save_document', request: {}, response: {}, input_tokens: 0, output_tokens: 0,
            stop_reason: '', error_code: '', error_message: '', started_at: '2026-09-08T00:00:00Z',
          }],
          tool_calls: [{
            id: 10, run_id: RUN_ID, step_id: 1, provider_call_id: 'call_save',
            tool_name: 'kb_save_document',
            arguments: { title: '发布 SOP v2', content: '上线前检查清单' },
            status: toolStatus,
            result: approved ? { saved: true, document_id: 88 } : {},
            attempt: 1,
            started_at: '2026-09-08T00:00:00Z',
            ...(approved ? { finished_at: '2026-09-08T00:00:02Z' } : {}),
          }],
          approvals: [{
            id: APPROVAL_ID, tenant_id: 1, run_id: RUN_ID, step_id: 1, tool_call_id: 10,
            tool_name: 'kb_save_document',
            arguments: { title: '发布 SOP v2', content: '上线前检查清单' },
            status: approved ? 'approved' : 'pending',
            requested_by: 1,
            decided_by: approved ? 1 : undefined,
            decision_reason: approved ? '审核通过' : '',
            created_at: '2026-09-08T00:00:00Z',
            updated_at: '2026-09-08T00:00:00Z',
          }],
          events: [{ id: 1, run_id: RUN_ID, type: 'run.waiting_approval', occurred_at: '2026-09-08T00:00:00Z' }],
          events_has_more: false,
          events_next_cursor: 1,
        },
      },
    })
  })
  await page.route(`**/api/v1/ai/agent-kernel/runs/${RUN_ID}/events*`, route =>
    route.fulfill({
      status: 200,
      headers: { 'Content-Type': 'text/event-stream' },
      body: approved ? 'event: done\ndata: {"run_id":920001}\n\n' : ': keepalive\n\n',
    }))
  await page.route(`**/api/v1/ai/agent-kernel/runs/${RUN_ID}/approve`, async route => {
    approveCalls.push(route.request().postDataJSON())
    approved = true
    return route.fulfill({ json: { code: 200, data: { run: { id: RUN_ID, status: 'queued' } } } })
  })
  await page.route('**/agent-run-component', route => route.fulfill({
    contentType: 'text/html',
    body: `<!doctype html><div id="root"></div><script type="module">
    const runtime = (await import('/@react-refresh')).default;
    runtime.injectIntoGlobalHook(window); window.$RefreshReg$ = () => {}; window.$RefreshSig$ = () => type => type; window.__vite_plugin_react_preamble_installed__ = true;
    const React = (await import('/node_modules/.vite/deps/react.js')).default;
    const { createRoot } = (await import('/node_modules/.vite/deps/react-dom_client.js')).default;
    const { Provider } = (await import('/node_modules/.vite/deps/react-redux.js'));
    const { store } = await import('/src/store/index.ts');
    const { login } = await import('/src/store/slices/authSlice.ts');
    store.dispatch(login.fulfilled({ user: { id: 1, username: 'admin', permissions: ['ai:agent:list', 'ai:agent:run'], roles: [] } }, 'test-auth', {}));
    await import('/src/i18n/init.ts');
    const { App } = await import('/node_modules/.vite/deps/antd.js');
    const FeedbackBridge = (await import('/src/utils/feedback.ts')).default;
    const Drawer = (await import('/src/pages/ai/agents/run-drawer.tsx')).default;
    createRoot(document.getElementById('root')).render(
      React.createElement(Provider, { store },
        React.createElement(App, null,
          React.createElement(FeedbackBridge),
          React.createElement(Drawer, { runId: ${RUN_ID}, open: true, onClose: () => {} })))
    );
  </script>`,
  }))

  await page.goto(new URL('/agent-run-component', componentURL).href)
  await expect(page.getByText('等待人工审批 · kb_save_document')).toBeVisible()
  await expect(page.getByText(/"title": "发布 SOP v2"/)).toBeVisible()
  await page.getByPlaceholder(/审批备注或拒绝原因/).fill('审核通过')
  await page.getByRole('button', { name: /批准并继续/ }).click()

  await expect.poll(() => approveCalls.length).toBe(1)
  expect(approveCalls[0]).toEqual({ approval_id: APPROVAL_ID, reason: '审核通过' })
  await expect(page.getByText('SOP 已审批并保存到文档 #88')).toBeVisible()
  await expect(page.getByText('工具调用明细 (1)')).toBeVisible()
  await page.getByText('#1 kb_save_document').click()
  await expect(page.getByText(/"document_id": 88/)).toBeVisible()
})
