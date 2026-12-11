import type { Page, Route } from '@playwright/test'
import { test, expect, mountAgent } from '../e2e/fixtures/agent-component'

const definitionA = {
  id: 910001, tenant_id: 1, agent_key: 'definition_a', name: '定义A',
  description: '', status: 'active', latest_version_id: 910009, created_at: '2026-09-08T00:00:00Z',
}
const definitionB = { ...definitionA, id: 910002, agent_key: 'definition_b', name: '定义B' }

async function mountPage(page: Page, pending: Record<number, Route[]>, permissions: string[] = []) {
  await page.route('**/api/v1/ai/models/enabled', route => route.fulfill({ json: { code: 200, data: [] } }))
  await page.route('**/api/v1/ai/agent-kernel/tools', route => route.fulfill({ json: { code: 200, data: [] } }))
  await page.route('**/api/v1/ai/agent-kernel/approvals*', route => route.fulfill({ json: { code: 200, data: { list: [], total: 0 } } }))
  await page.route('**/api/v1/ai/agent-kernel/runs?*', route => route.fulfill({ json: { code: 200, data: { list: [], total: 0 } } }))
  await page.route('**/api/v1/ai/agent-kernel/agents?*', route =>
    route.fulfill({ json: { code: 200, data: { list: [definitionA, definitionB], total: 2 } } }))
  for (const id of [910001, 910002]) {
    await page.route(`**/api/v1/ai/agent-kernel/agents/${id}`, route => {
      pending[id] = pending[id] || []
      pending[id].push(route)
    })
  }
  await mountAgent(page, { kind: 'detail', permissions })
  const rows = page.getByRole('button', { name: '详情', exact: true })
  await expect(rows).toHaveCount(2)
  return rows
}

async function settle(page: Page) {
  await page.evaluate(() => new Promise<void>(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))))
}

async function closeDetail(page: Page) {
  const drawer = page.getByRole('dialog', { name: /^Agent 详情/ })
  // The request can arrive while the drawer is still sliding into the viewport.
  await expect(drawer).toBeInViewport({ ratio: 1 })
  await drawer.getByRole('button', { name: 'Close', exact: true }).click()
  await expect(drawer).toBeHidden()
}

async function fulfillDetail(route: Route, definition = definitionB) {
  await route.fulfill({ json: { code: 200, data: { definition, versions: [] } } })
}

test('[detail-race] 两个详情GET乱序返回时以最后点击的定义为准', async ({ page }) => {
  const pending: Record<number, Route[]> = {}
  const rows = await mountPage(page, pending)
  await rows.first().click()
  await expect.poll(() => pending[910001]?.length ?? 0).toBe(1)
  await closeDetail(page)
  await rows.nth(1).click()
  await expect.poll(() => pending[910002]?.length ?? 0).toBe(1)
  await fulfillDetail(pending[910002][0])
  await expect(page.getByRole('dialog', { name: 'Agent 详情 · 定义B', exact: true })).toBeVisible()
  await fulfillDetail(pending[910001][0], definitionA)
  await settle(page)
  await expect(page.getByRole('dialog', { name: 'Agent 详情 · 定义B', exact: true })).toBeVisible()
  await expect(page.getByRole('dialog', { name: /定义A/ })).toHaveCount(0)
})

test('[detail-switch] 切换定义期间不展示上一个定义的版本列表', async ({ page }) => {
  const pending: Record<number, Route[]> = {}
  const rows = await mountPage(page, pending)
  await rows.first().click()
  await expect.poll(() => pending[910001]?.length ?? 0).toBe(1)
  await pending[910001][0].fulfill({ json: { code: 200, data: { definition: definitionA, versions: [{ id: 910009, version: 1, model_id: 2, tools: [], max_steps: 8, timeout_seconds: 120, created_at: definitionA.created_at }] } } })
  await expect(page.getByRole('dialog', { name: 'Agent 详情 · 定义A', exact: true })).toBeVisible()
  await closeDetail(page)
  await rows.nth(1).click()
  await expect.poll(() => pending[910002]?.length ?? 0).toBe(1)
  await settle(page)
  await expect(page.getByRole('dialog', { name: /定义A/ })).toHaveCount(0)
  await fulfillDetail(pending[910002][0])
  await expect(page.getByRole('dialog', { name: 'Agent 详情 · 定义B', exact: true })).toBeVisible()
})

test('[model-retry] 模型加载失败后重试恢复真实选项', async ({ page }) => {
  await mountPage(page, {}, ['ai:agent:write', 'ai:agent:list'])
  let calls = 0
  await page.route('**/api/v1/ai/models/enabled', route => {
    calls++
    return route.fulfill(calls === 1
      ? { status: 500, json: { code: 500, message: 'fixture model failure' } }
      : { json: { code: 200, data: [{ id: 2, name: 'fixture-model', display_name: '恢复模型' }] } })
  })
  await page.getByRole('button', { name: '更多操作' }).first().click()
  await page.getByRole('menuitem', { name: '发布版本' }).click()
  await page.getByRole('combobox', { name: '* 模型' }).click()
  await expect(page.getByText('模型加载失败')).toBeVisible()
  await expect(page.getByText('暂无已启用模型，请先到「AI 模型配置」添加')).toHaveCount(0)
  await page.getByRole('button', { name: /重\s*试/ }).click()
  // Ant Design's virtual Select keeps an invisible ARIA option alongside the visible item.
  const restoredOption = page.getByText('恢复模型', { exact: true }).filter({ visible: true })
  await expect(restoredOption).toBeVisible()
  await restoredOption.click()
  await expect(page.getByText('模型加载失败')).toHaveCount(0)
  await expect(page.getByRole('dialog', { name: '发布版本 · 定义A', exact: true })
    .getByTitle('恢复模型', { exact: true })).toBeVisible()
  expect(calls).toBe(2)
})

test('[detail-retry] 详情失败重试后恢复内容并清除错误', async ({ page }) => {
  const pending: Record<number, Route[]> = {}
  const rows = await mountPage(page, pending)
  await rows.first().click()
  await expect.poll(() => pending[910001]?.length ?? 0).toBe(1)
  await pending[910001][0].fulfill({ status: 500, json: { code: 500, message: 'fixture detail failure' } })
  await expect(page.getByText('详情加载失败')).toBeVisible()
  await page.getByRole('button', { name: /重\s*试/ }).click()
  await expect.poll(() => pending[910001]?.length ?? 0).toBe(2)
  await fulfillDetail(pending[910001][1], definitionA)
  await expect(page.getByRole('dialog', { name: 'Agent 详情 · 定义A', exact: true })).toBeVisible()
  await expect(page.getByText('详情加载失败')).toHaveCount(0)
  expect(pending[910002]).toBeUndefined()
})

test('[detail-late-failure] A迟到失败不污染已经显示的B详情', async ({ page }) => {
  const pending: Record<number, Route[]> = {}
  const rows = await mountPage(page, pending)
  await rows.first().click()
  await expect.poll(() => pending[910001]?.length ?? 0).toBe(1)
  await closeDetail(page)
  await rows.nth(1).click()
  await expect.poll(() => pending[910002]?.length ?? 0).toBe(1)
  await fulfillDetail(pending[910002][0])
  await expect(page.getByRole('dialog', { name: 'Agent 详情 · 定义B', exact: true })).toBeVisible()
  await pending[910001][0].fulfill({ status: 500, json: { code: 500, message: 'fixture late failure' } })
  await settle(page)
  await expect(page.getByRole('dialog', { name: 'Agent 详情 · 定义B', exact: true })).toBeVisible()
  await expect(page.getByText('详情加载失败')).toHaveCount(0)
})

test('[read-only-controls] 只读权限可查看但不显示写入和运行入口', async ({ page }) => {
  const pending: Record<number, Route[]> = {}
  const rows = await mountPage(page, pending, ['ai:agent:list'])
  await expect(page.getByRole('button', { name: '新建 Agent', exact: true })).toHaveCount(0)
  await expect(page.getByRole('button', { name: '编辑', exact: true })).toHaveCount(0)
  await expect(page.getByRole('button', { name: '运行', exact: true })).toHaveCount(0)
  await expect(page.getByRole('button', { name: '更多操作', exact: true })).toHaveCount(0)
  await expect(page.getByRole('menuitem', { name: '发布版本', exact: true })).toHaveCount(0)
  await rows.first().click()
  await expect.poll(() => pending[910001]?.length ?? 0).toBe(1)
  await fulfillDetail(pending[910001][0], definitionA)
  await expect(page.getByRole('dialog', { name: 'Agent 详情 · 定义A', exact: true })).toBeVisible()
})
