import { expect, test, type Page } from '@playwright/test'

async function seedAuth(page: Page) {
  await page.addInitScript(() => {
    localStorage.setItem('access_token', 'fixture-access')
    localStorage.setItem('refresh_token', 'fixture-refresh')
    localStorage.setItem('app_locale', 'zh')
  })
  await page.routeWebSocket('**/api/v1/**', () => {})
}

const ADMIN_USER = {
  id: 1,
  username: 'admin',
  nickname: '管理员',
  is_platform_admin: true,
  roles: [{ code: 'super_admin' }],
  permissions: ['*'],
}

test('域 1：审计日志字段 Diff 与哈希链补签 + 系统配置版本快照回滚 + Webhook HMAC 验签调试', async ({ page }) => {
  await seedAuth(page)
  let sealed = false
  let rolledBack = false
  let verifiedSig = false

  const snapshots = [
    {
      id: 101,
      scope: 'platform',
      name: '上线基线 v1.0',
      remark: '初始基线',
      snapshot_json: { 'security.policy': { login_limit_max_failures: 5 } },
      item_count: 1,
      created_by: 1,
      created_by_name: 'admin',
      created_at: '2026-12-11T04:00:00Z',
    },
  ]

  await page.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const path = new URL(req.url()).pathname

    if (path.endsWith('/user/me')) return route.fulfill({ json: { code: 200, data: ADMIN_USER } })
    if (path.endsWith('/logs/audit') && req.method() === 'GET') {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            items: [
              {
                id: 501,
                actor_type: 'operator',
                actor_id: 'admin',
                action: 'update',
                target_type: 'user',
                target_id: '42',
                before: { role: 'viewer', status: 1 },
                after: { role: 'admin', status: 1 },
                summary: '提升用户权限',
                entry_hash: 'a1b2c3d4e5f60708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f20',
                prev_hash: '0000111122223333444455556666777788889999aaaabbbbccccddddeeeeffff',
                created_at: '2026-12-11T05:00:00Z',
              },
            ],
            pagination: { page: 1, page_size: 10, total: 1 },
            facets: { actions: ['update'], target_types: ['user'], actor_types: ['operator'] },
          },
        },
      })
    }
    if (path.endsWith('/logs/audit/verify-chain')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            checked: 12,
            sealed_count: sealed ? 12 : 10,
            legacy_unhashed: sealed ? 0 : 2,
            valid: true,
            broken_ids: [],
            head_hash: 'deadbeef1234567890abcdef1234567890abcdef1234567890abcdef12345678',
            verified_at: '2026-12-11T05:10:00Z',
          },
        },
      })
    }
    if (path.endsWith('/logs/audit/seal-chain') && req.method() === 'POST') {
      sealed = true
      return route.fulfill({
        json: {
          code: 200,
          data: {
            sealed_count: 2,
            head_hash: 'deadbeef1234567890abcdef1234567890abcdef1234567890abcdef12345678',
            sealed_at: '2026-12-11T05:11:00Z',
          },
        },
      })
    }
    if (path.endsWith('/system-settings') && req.method() === 'GET') {
      return route.fulfill({
        json: {
          code: 200,
          data: [{ setting_key: 'security.policy', value_json: { login_limit_max_failures: 5 }, updated_at: '2026-12-11T04:00:00Z' }],
        },
      })
    }
    if (path.endsWith('/system-settings/snapshots') && req.method() === 'GET') {
      return route.fulfill({ json: { code: 200, data: snapshots } })
    }
    if (path.endsWith('/system-settings/snapshots') && req.method() === 'POST') {
      const body = req.postDataJSON() as { name: string; remark?: string }
      const created = {
        id: 102,
        scope: 'platform',
        name: body.name,
        remark: body.remark || '',
        snapshot_json: { 'security.policy': { login_limit_max_failures: 5 } },
        item_count: 1,
        created_by: 1,
        created_by_name: 'admin',
        created_at: '2026-12-11T05:12:00Z',
      }
      snapshots.unshift(created)
      return route.fulfill({ json: { code: 200, data: created } })
    }
    if (path.includes('/system-settings/snapshots/') && path.endsWith('/rollback')) {
      rolledBack = true
      return route.fulfill({
        json: { code: 200, data: { snapshot_id: 101, snapshot_name: '上线基线 v1.0', restored_count: 1, restored_keys: ['security.policy'] } },
      })
    }
    if (path.endsWith('/webhooks') && req.method() === 'GET') {
      return route.fulfill({ json: { code: 200, data: { list: [], total: 0 } } })
    }
    if (path.endsWith('/webhooks/verify-signature') && req.method() === 'POST') {
      verifiedSig = true
      return route.fulfill({
        json: {
          code: 200,
          data: {
            valid: true,
            signature_provided: false,
            expected_signature: 'v1=abcdef0123456789',
            timestamp: 1735689600,
            signed_content_preview: '1735689600.{...}',
            headers: { 'X-GAK-Timestamp': '1735689600', 'X-GAK-Signature': 'v1=abcdef0123456789' },
          },
        },
      })
    }
    return route.fulfill({ json: { code: 200, data: [] } })
  })

  // 1) Audit Log: open diff drawer + verify & seal hash chain
  await page.goto('/system/audit-log')
  await expect(page.getByText('提升用户权限')).toBeVisible()
  await page.getByRole('button', { name: '查看审计日志详情' }).click()
  await expect(page.getByText(/变更字段对比/)).toBeVisible()
  await expect(page.getByText('viewer')).toBeVisible()
  await expect(page.getByText('admin').first()).toBeVisible()
  await page.locator('.ant-drawer-close').click()
  await expect(page.locator('.ant-drawer-open')).toHaveCount(0)

  await page.getByRole('button', { name: /哈希链校验/ }).click()
  await expect(page.getByText('哈希链完整性校验通过')).toBeVisible()
  await page.getByRole('button', { name: /补签哈希链/ }).click()
  await expect.poll(() => sealed).toBe(true)

  // 2) System Settings: open snapshot drawer, create snapshot, and rollback
  await page.goto('/system/setting')
  await page.getByRole('button', { name: /版本快照/ }).click()
  await expect(page.getByText('上线基线 v1.0')).toBeVisible()
  await page.getByPlaceholder(/快照名称/).fill('变更前备份 v1.1')
  await page.getByRole('button', { name: /保存版本快照/ }).click()
  await expect(page.getByText('变更前备份 v1.1')).toBeVisible()
  await page.getByRole('button', { name: /回滚/ }).last().click()
  await page.locator('.ant-popconfirm .ant-btn-primary').click()
  await expect.poll(() => rolledBack).toBe(true)

  // 3) Webhooks: open HMAC signature debugger and generate signature
  await page.goto('/system/webhooks')
  await page.getByRole('button', { name: /HMAC 验签调试/ }).click()
  await expect(page.getByText('Webhook HMAC-SHA256 验签调试器')).toBeVisible()
  await page.getByRole('button', { name: /生成标准签名/ }).click()
  await expect.poll(() => verifiedSig).toBe(true)
  await expect(page.getByText('v1=abcdef0123456789')).toBeVisible()
})

test('域 2：文件存储配额进度条 + 分片断点续传弹窗 + 孤儿分片清理治理', async ({ page }) => {
  await seedAuth(page)
  let cleaned = false

  await page.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const path = new URL(req.url()).pathname
    if (path.endsWith('/user/me')) return route.fulfill({ json: { code: 200, data: ADMIN_USER } })
    if (path.endsWith('/files/stats')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            total: 4,
            total_size: 40 * 1024 * 1024,
            storage_quota_mb: 100,
            usage_percent: 40,
            pending_upload_sessions: cleaned ? 0 : 1,
            stale_chunk_bytes: cleaned ? 0 : 5 * 1024 * 1024,
            by_type: { doc: { count: 2, size: 20 * 1024 * 1024 }, image: { count: 2, size: 20 * 1024 * 1024 } },
          },
        },
      })
    }
    if (path.endsWith('/files') && req.method() === 'GET') {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [
              { id: 1, file_name: 'report.pdf', file_type: 'doc', mime_type: 'application/pdf', file_size: 204800, storage_type: 'local', created_at: '2026-12-11T05:00:00Z' },
            ],
            total: 1,
          },
        },
      })
    }
    if (path.endsWith('/files/upload-sessions')) {
      return route.fulfill({
        json: {
          code: 200,
          data: cleaned ? [] : [{
            id: 77, file_name: 'big-archive.tar.gz', file_size: 15 * 1024 * 1024,
            chunk_size: 5 * 1024 * 1024, total_chunks: 3, received_count: 1, status: 'pending',
            expires_at: '2026-12-12T05:00:00Z',
          }],
        },
      })
    }
    if (path.endsWith('/files/cleanup-orphans') && req.method() === 'POST') {
      cleaned = true
      return route.fulfill({ json: { code: 200, data: { expired_sessions: 1, orphan_dirs: 2, freed_bytes: 5 * 1024 * 1024 } } })
    }
    return route.fulfill({ json: { code: 200, data: [] } })
  })

  await page.goto('/system/file')
  await expect(page.getByText('report.pdf')).toBeVisible()
  await expect(page.getByText('1 个会话')).toBeVisible()

  await page.getByRole('button', { name: /分片续传/ }).click()
  await expect(page.getByText('大文件分片断点续传')).toBeVisible()
  await page.locator('.ant-modal-close').click()
  await expect(page.locator('.ant-modal-wrap:visible')).toHaveCount(0)

  await page.getByRole('button', { name: /分片与孤儿治理/ }).click()
  await expect(page.getByText('big-archive.tar.gz')).toBeVisible()
  await page.getByRole('button', { name: /一键清理过期与孤儿分片/ }).click()
  await page.locator('.ant-popconfirm .ant-btn-primary').click()
  await expect.poll(() => cleaned).toBe(true)
  await expect(page.getByText(/本次清理完成/)).toBeVisible()
})

test('域 3：移动端首页工单卡片 + 告警值班静默与认领 + 审批待办批量通过', async ({ page }) => {
  await seedAuth(page)
  await page.setViewportSize({ width: 390, height: 844 })
  let silenced = false
  let acked = false
  let batchApproved = false

  await page.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const path = new URL(req.url()).pathname
    if (path.endsWith('/user/me')) return route.fulfill({ json: { code: 200, data: ADMIN_USER } })
    if (path.endsWith('/tickets')) return route.fulfill({ json: { code: 200, data: { list: [], total: 3 } } })
    if (path.endsWith('/notify/messages/unread-count')) return route.fulfill({ json: { code: 200, data: { count: 2 } } })
    if (path.endsWith('/bpm/tasks/todo')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [
              { id: 901, node_name: '主管审批', instance_title: '云服务器扩容申请', initiator_name: '张三', status: 'pending', created_at: '2026-12-11T05:00:00Z' },
              { id: 902, node_name: '主管审批', instance_title: 'VPN 权限开通', initiator_name: '李四', status: 'pending', created_at: '2026-12-11T05:05:00Z' },
            ],
            total: 2,
          },
        },
      })
    }
    if (path.endsWith('/bpm/tasks/batch') && req.method() === 'POST') {
      batchApproved = true
      return route.fulfill({ json: { code: 200, data: { total: 2, succeeded: 2, succeeded_ids: [901, 902], failed: [] } } })
    }
    if (path.endsWith('/monitor/alert-rules') && req.method() === 'GET') {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [{ id: 31, name: '核心 CPU 飙高', metric: 'system.cpu.used_percent', operator: '>', threshold: 85, severity: 'critical', state: 'firing', last_value: 92, firing_since: '2026-12-11T05:00:00Z' }],
            total: 1,
          },
        },
      })
    }
    if (path.includes('/monitor/alert-rules/') && path.endsWith('/silence')) {
      silenced = true
      return route.fulfill({ json: { code: 200, data: { ok: true } } })
    }
    if (path.endsWith('/monitor/alert-events') && req.method() === 'GET') {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [{ id: 41, rule_name: '核心 CPU 飙高', metric: 'system.cpu.used_percent', value: 92, threshold: 85, severity: 'critical', ack_status: acked ? 'acked' : 'unacked', created_at: '2026-12-11T05:00:00Z' }],
            total: 1,
          },
        },
      })
    }
    if (path.includes('/monitor/alert-events/') && path.endsWith('/ack')) {
      acked = true
      return route.fulfill({ json: { code: 200, data: { id: 41, ack_status: 'acked' } } })
    }
    if (path.endsWith('/monitor/alert-summary')) return route.fulfill({ json: { code: 200, data: { firing: 1 } } })
    if (path.endsWith('/monitor/services-health')) return route.fulfill({ json: { code: 200, data: { total: 6, healthy: 6, list: [] } } })
    if (path.endsWith('/monitor/task-runs/summary')) return route.fulfill({ json: { code: 200, data: { failed: 0 } } })
    if (path.endsWith('/online-users/count')) return route.fulfill({ json: { code: 200, data: 5 } })
    return route.fulfill({ json: { code: 200, data: [] } })
  })

  // Mobile Home has My Tickets metric card
  await page.goto('/m')
  await expect(page.getByText('我的工单')).toBeVisible()
  await expect(page.getByText('名下工单')).toBeVisible()

  // Mobile On-Call Alerts: silence rule + ack incident event
  await page.goto('/m/ops/alerts')
  await expect(page.getByText('核心 CPU 飙高')).toBeVisible()
  await page.getByRole('button', { name: '静默 1h' }).click()
  await expect.poll(() => silenced).toBe(true)

  await page.getByText('值班认领').click()
  await page.getByRole('button', { name: /值班认领/ }).click()
  await page.locator('.ant-modal .ant-btn-primary').click()
  await expect.poll(() => acked).toBe(true)

  // Mobile Tasks: batch approve mode
  await page.goto('/m/tasks')
  await expect(page.getByText('云服务器扩容申请')).toBeVisible()
  await page.getByRole('button', { name: /批量审批/ }).click()
  await page.getByText(/全选/).click()
  await page.getByRole('button', { name: '批量同意' }).click()
  await page.locator('.ant-modal .ant-btn-primary').click()
  await expect.poll(() => batchApproved).toBe(true)
})

test('域 4：代码生成器目标微服务/数据权限配置 + 现代化 E2E/i18n 产物预检', async ({ page }) => {
  await seedAuth(page)
  let previewPayload: Record<string, unknown> | null = null

  await page.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const path = new URL(req.url()).pathname
    if (path.endsWith('/user/me')) return route.fulfill({ json: { code: 200, data: ADMIN_USER } })
    if (path.endsWith('/codegen/capabilities')) {
      return route.fulfill({ json: { code: 200, data: { preview_enabled: true, download_enabled: true, write_enabled: false } } })
    }
    if (path.endsWith('/codegen/tables')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            list: [{ name: 'demo_assets', comment: '资产台账', primary_key: 'id', column_count: 4, relation_count: 0 }],
            total: 1,
          },
        },
      })
    }
    if (path.endsWith('/codegen/tables/demo_assets/schema')) {
      return route.fulfill({
        json: {
          code: 200,
          data: {
            name: 'demo_assets',
            comment: '资产台账',
            primary_key: 'id',
            columns: [
              { name: 'id', db_type: 'bigint', go_type: 'uint64', ts_type: 'number', nullable: false, primary_key: true, go_field: 'ID', label: 'ID', comment: '' },
              { name: 'name', db_type: 'varchar(120)', go_type: 'string', ts_type: 'string', nullable: false, primary_key: false, go_field: 'Name', label: '资产名称', comment: '资产名称' },
            ],
            foreign_keys: [],
            relations: [],
          },
        },
      })
    }
    if (path.endsWith('/codegen/preview') && req.method() === 'POST') {
      previewPayload = req.postDataJSON() as Record<string, unknown>
      return route.fulfill({
        json: {
          code: 200,
          data: {
            digest: 'abc123digest',
            request: previewPayload,
            schemas: [],
            diagnostics: [],
            artifacts: [
              {
                path: 'microservices/web/src/pages/system/demoassets/index.tsx',
                operation: 'create',
                content: "import { useTranslation } from 'react-i18next'\n<Card variant=\"borderless\" />",
                result_hash: 'h1',
                status: 'ready',
              },
              {
                path: 'microservices/web/e2e/demoassets-flow.spec.ts',
                operation: 'create',
                content: "import { test, expect } from '@playwright/test'\ntest('demoassets', async () => {})",
                result_hash: 'h2',
                status: 'ready',
              },
              {
                path: 'microservices/web/src/i18n/locales/demoassets.codegen.json',
                operation: 'create',
                content: '{\n  "资产台账": "Demoassets"\n}',
                result_hash: 'h3',
                status: 'ready',
              },
            ],
          },
        },
      })
    }
    if (path.endsWith('/dict-types')) return route.fulfill({ json: { code: 200, data: { list: [], total: 0 } } })
    return route.fulfill({ json: { code: 200, data: [] } })
  })

  await page.goto('/system/codegen')
  await expect(page.getByText('demo_assets')).toBeVisible()
  await page.getByRole('button', { name: /配置|生成/ }).first().click()

  await expect(page.getByText('目标微服务')).toBeVisible()
  await expect(page.getByText('行级数据权限')).toBeVisible()
  await page.getByRole('switch').first().click()
  await page.getByRole('button', { name: /下一步/ }).click()
  await page.getByRole('button', { name: /预检代码/ }).click()

  await expect.poll(() => previewPayload?.enable_data_scope).toBe(true)
  await expect(page.getByText(/测试与 i18n/)).toBeVisible()
  await page.getByText(/测试与 i18n/).click()
  await expect(page.getByText('@playwright/test')).toBeVisible()
  await expect(page.getByRole('button', { name: /复制代码/ })).toBeVisible()
})
