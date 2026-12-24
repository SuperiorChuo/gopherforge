---
title: 页面开发规范
description: GopherForge 前端生产级页面开发手册：ListPageShell 与 useTableQuery（SWR + 防竞态）、useUserNameMap 人员展示规范、⌘K 7 实体静默搜索、子路径安全导航、@xyflow 懒加载、AI 预览沙盒 CSP 与 WebSocket 生命周期规范。
---

# 页面开发规范

本页沉淀 GopherForge 管理端在生产实践中总结出的页面工程规范：列表骨架与 SWR 查询、人员姓名映射、全局 `⌘K` 搜索、子路径安全导航、重型拓扑图懒加载、AI 沙盒预览安全与 WebSocket 生命周期纪律。参照范例见 [`pages/system/tenant`](https://github.com/SuperiorChuo/gopherforge/blob/main/microservices/web/src/pages/system/tenant/index.tsx) 与 [`pages/bpm/tasks`](https://github.com/SuperiorChuo/gopherforge/blob/main/microservices/web/src/pages/bpm/tasks/index.tsx)。

## 标准 CRUD 列表页骨架

标准列表页统一采用 **四件套**：`ListPageShell` + `ListFilterForm` + `TableToolbar` + `useTableQuery`（配合 `EntityFormModal`、`useUrlParams`、`useCrudModal`）：

```tsx
import { useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Form, Input, Space, Table } from 'antd'
import type { ColumnsType } from 'antd/es/table'
import { PlusOutlined, ReloadOutlined, SearchOutlined } from '@ant-design/icons'
import ListPageShell from '@/components/common/ListPageShell'
import ListFilterForm from '@/components/common/ListFilterForm'
import TableToolbar from '@/components/common/TableToolbar'
import EntityFormModal from '@/components/common/EntityFormModal'
import StatusPill from '@/components/common/StatusPill'
import { usePermission } from '@/hooks/usePermission'
import { useUrlParams } from '@/hooks/useUrlParams'
import { useTableQuery } from '@/hooks/useTableQuery'
import { useCrudModal } from '@/hooks/useCrudModal'
import { message } from '@/utils/feedback'

interface SearchParams {
  keyword?: string
  page: number
  page_size: number
}

export default function ExampleListPage() {
  const { t } = useTranslation()
  const { hasPerm } = usePermission()
  const [searchForm] = Form.useForm()
  const [editForm] = Form.useForm()
  const [params, setParams] = useUrlParams<SearchParams>({ page: 1, page_size: 20 })
  const editModal = useCrudModal<Item>()

  const fetchList = useCallback(async (p: SearchParams) => {
    const res = await getItemList(p)
    return { list: res.list ?? [], total: res.total ?? 0 }
  }, [])

  const { list, total, loading, reload } = useTableQuery({ params, fetcher: fetchList })

  const handleDelete = async (id: number) => {
    await deleteItem(id)
    message.success(t('已删除'))
    // 删完当前页最后一条且非第 1 页时自动回退一页
    if (list.length === 1 && params.page > 1) {
      setParams({ ...params, page: params.page - 1 })
    } else {
      void reload()
    }
  }

  const columns: ColumnsType<Item> = [
    { title: t('名称'), dataIndex: 'name' },
    { title: t('状态'), dataIndex: 'status', render: (v) => <StatusPill value={v} /> },
    {
      title: t('操作'),
      render: (_, r) => (
        <Space>
          {hasPerm('xxx:update') && (
            <Button type="link" size="small" onClick={() => editModal.openEdit(r)}>
              {t('编辑')}
            </Button>
          )}
          {hasPerm('xxx:delete') && (
            <Button type="link" size="small" danger onClick={() => void handleDelete(r.id)}>
              {t('删除')}
            </Button>
          )}
        </Space>
      ),
    },
  ]

  return (
    <ListPageShell
      filter={
        <ListFilterForm
          form={searchForm}
          onFinish={(values: { keyword?: string }) => setParams({ ...params, page: 1, ...values })}
        >
          <Form.Item name="keyword">
            <Input allowClear placeholder={t('关键字')} />
          </Form.Item>
          <Form.Item>
            <Space>
              <Button type="primary" htmlType="submit" icon={<SearchOutlined />}>
                {t('查询')}
              </Button>
              <Button
                icon={<ReloadOutlined />}
                onClick={() => {
                  searchForm.resetFields()
                  setParams({ page: 1, page_size: 20 })
                }}
              >
                {t('重置')}
              </Button>
            </Space>
          </Form.Item>
        </ListFilterForm>
      }
      toolbar={
        <TableToolbar
          title="示例管理"
          total={total}
          extra={
            hasPerm('xxx:create') && (
              <Button type="primary" icon={<PlusOutlined />} onClick={() => editModal.openCreate()}>
                {t('新增')}
              </Button>
            )
          }
        />
      }
    >
      <Table
        rowKey="id"
        columns={columns}
        dataSource={list}
        loading={loading}
        pagination={{ current: params.page, pageSize: params.page_size, total, showSizeChanger: true }}
        onChange={(pg) => setParams({ ...params, page: pg.current ?? 1, page_size: pg.pageSize ?? 20 })}
      />
      <EntityFormModal
        title={editModal.editing ? t('编辑') : t('新增')}
        open={editModal.open}
        form={editForm}
        submitting={editModal.submitting}
        onClose={editModal.close}
        onSubmit={handleSave}
      >
        {/* 表单项 */}
      </EntityFormModal>
    </ListPageShell>
  )
}
```

### `TableToolbar`、`ListPageShell` 与 `EntityFormModal` 要点

- **`ListPageShell`**（`src/components/common/ListPageShell.tsx`）：提供 `.page-list` 根容器 + 无边框 `.list-main-card`，通过 `filter` / `toolbar` / `children` 插槽统一间距，避免卡片内再套多余阴影。
- **`TableToolbar`**（`src/components/common/TableToolbar.tsx`）：接收 `title`、`total`、`extra`、`icon`、`gradient`、`glow`、`description`。`title` 会自动查表 `TABLE_TOOLBAR_PRESETS[title]` 并内部执行 `t(title)` 与 `t(desc)`。
- **`EntityFormModal`**（`src/components/common/EntityFormModal.tsx`）：统一挂载 `destroyOnHidden`、`confirmLoading={submitting}` 与 `layout="vertical"` 表单，避免弹窗复用残留旧校验态。

## `useTableQuery`：单调请求号与租户隔离 SWR

`src/hooks/useTableQuery.ts` 解决了列表页最常见的三大问题——**慢请求覆盖快请求、切页反复白屏骨架、切租户串缓存**：

1. **单调递增 `requestIDRef` 丢弃过期响应**：每次 `reload()` 生成递增 `currentRequestID`；慢响应回来时若 `currentRequestID !== requestIDRef.current`，自动丢弃结果与错误回调，杜绝筛选条件连点时列表闪烁回跳。
2. **账号 + 租户隔离的内存 SWR 缓存**：缓存 key 由 `token 尾 16 位 : act_tenant_id | pathname | fetcher | stableSerialize(params)` 组成，TTL **60 秒**、上限 **48 条 FIFO**。用户回访最近看过的列表页时瞬间展示缓存数据，同时后台发起 `reload({ silent: true })` 静默回源。
3. **签名比对零多余重绘**：静默回源拿到结果后比对 `${total}:${JSON.stringify(list)}` 签名，若与当前展示一致直接跳过 `setState`，避免无谓的表格整表重渲染。
4. **乐观局部更新 `patchList`**：行内状态开关等操作可直接调用 `patchList((rows) => ...)` 同步更新 UI 与 SWR 缓存。

## 人员姓名展示与选择器规范（`useUserNameMap`）

管理后台涉及审批人、操作人、代理人、转派目标等用户引用字段，**严禁在表格、时间线或卡片里直接裸显数字 ID（如 `10042`），也严禁在弹窗表单里用 `<InputNumber>` 让用户手填 `user_id`**。

统一使用 `src/hooks/useUserNameMap.ts`：

```tsx
import { Select } from 'antd'
import { displayUserName, useUserNameMap } from '@/hooks/useUserNameMap'

export function ApproverCell({ operatorId }: { operatorId?: number }) {
  const userMap = useUserNameMap()
  // id === 0 -> '系统'，未命中/无权限 -> '用户 #id'，命中 -> nickname || username
  return <span>{displayUserName(userMap, operatorId)}</span>
}

export function ApproverSelect({ value, onChange }: { value?: number; onChange?: (v: number) => void }) {
  const userMap = useUserNameMap()
  const options = Object.entries(userMap).map(([id, name]) => ({
    value: Number(id),
    label: `${name} (#${id})`,
  }))
  return (
    <Select
      showSearch
      optionFilterProp="label"
      value={value}
      onChange={onChange}
      options={options}
    />
  )
}
```

- **模块级单飞缓存**：`fetchUserNameMap()` 在模块级缓存 `Promise`，多个展开行/抽屉并发挂载仅触发一次 `/api/v1/users?page=1&page_size=500`。
- **静默权限降级**：请求显式携带 `{ silent: true }`；普通审批人若无 `system:user:list` 权限收到 403 时不弹错，并优雅回退为 `用户 #id`（失败时不缓存，后续挂载可重试）。

## 全局 `⌘K` 命令面板：7 实体权限门控静默搜索

`src/components/common/CommandPalette.tsx`（纯搜索逻辑拆在 `commandPaletteSearch.ts`）不仅支持菜单路由（含拼音首字母如 `gd` / `sp`）与快捷指令，还在输入 `>= 2` 字符后经 **220ms 防抖**并行检索 7 类跨模块业务实体：

| 实体类型 | 权限门控条件 | 调用接口（均带 `{ silent: true, signal }`） |
|---------|-------------|------------------------------------------|
| `ticket`（工单） | `hasPerm('ticket:read')` | `listTickets` |
| `user`（用户） | `hasPerm('system:user:list')` | `getUserList` |
| `bpm_task`（待办审批） | 菜单含 `/bpm/tasks` 或 `hasPerm('bpm:definition:list')` | `listTodoTasks` |
| `bpm_instance`（审批事项） | `isPlatformAdmin` / 含 `/bpm/instances` / `bpm:definition:list` | 平台管理员调 `listAllInstances`，非管理员自动降级调 `listMyInstances`（防 403） |
| `ai_agent`（AI Agent） | `hasPerm('ai:agent:list')` | `listAgentDefinitions` |
| `ai_kb`（知识库） | `hasPerm('ai:kb:write')` 或菜单含 `/ai/knowledge` | `getKbDocuments` |
| `im_conversation`（客服会话） | `hasPerm('im:agent:access')` 或 `hasPerm('im:admin:manage')` | `listAgentConversations` + `searchImMessages` |

并发竞态防护采用 **双保险**：每次 query 变更先 `controller.abort()` 取消旧 HTTP 请求，再递增 `searchReqIdRef.current`，回调中校验 `controller.signal.aborted || searchReqIdRef.current !== reqId` 后才写状态。

## 子路径安全导航（兼容 `VITE_BASE=/gopherforge/`）

`BrowserRouter` 在 `App.tsx` 中挂载了 `basename={import.meta.env.BASE_URL.replace(/\/$/, '')}`。为保证在线 Demo（`/gopherforge/`）与任何子路径反向代理下内部跳转不 404，必须遵守：

- **应用内跳转**：一律使用 React Router 的 `useNavigate()` 或 `<Link to="/ticket?id=7">`。
- **新标签页 / `window.open` / Service Worker / 静态文件**：一律使用 `withBaseUrl()`（`src/utils/baseUrl.ts`）：

```tsx
import { Link, useNavigate } from 'react-router-dom'
import { withBaseUrl } from '@/utils/baseUrl'

// ✅ 应用内 SPA 跳转（自动带 basename）
const navigate = useNavigate()
navigate('/im/desk?cid=abc')
<Link to="/ticket?keyword=TK-1">{t('查看工单')}</Link>

// ✅ 新窗口打开应用内路由（子路径下产出 /gopherforge/im/desk?cid=abc）
window.open(withBaseUrl('/im/desk?cid=abc'), '_blank', 'noopener,noreferrer')

// ❌ 禁止：硬编码根绝对路径会在子路径部署下跳出 /gopherforge/（被 scripts/web-demo-subpath-pwa.test.mjs 拦截）
<a href="/im/desk">...</a>
window.open('/ticket')
```

## 重型 `@xyflow/react` 拓扑/架构图懒加载

`@xyflow/react` 及其样式文件体积较大，不应随列表页首屏一起加载。仓库中 4 个图谱视图均采用 **组件级 `React.lazy()` + `<Suspense>`**，仅当用户切换到拓扑/图谱 Tab 时才异步拉取：

```tsx
import { lazy, Suspense } from 'react'
import { Spin } from 'antd'

const GatewayTopology = lazy(() => import('./GatewayTopology'))
const OrgChartView = lazy(() => import('./org-chart/OrgChartView'))
const MenuSiteMapGraph = lazy(() => import('./MenuSiteMapGraph'))
const IvrFlowGraph = lazy(() => import('./IvrFlowGraph'))

// 仅在激活图谱视图时挂载
{viewMode === 'graph' && (
  <Suspense fallback={<Spin />}>
    <GatewayTopology data={topology} />
  </Suspense>
)}
```

底层 `src/components/canvas/GraphCanvas.tsx` 将 `import '@xyflow/react/dist/style.css'` 收口在异步 chunk 内部，确保纯列表视图零 `@xyflow` JS/CSS 开销；同时会自动把节点 `style.width` / `style.height` 同步为 `@xyflow/react` v13 所需的 `initialWidth` / `initialHeight`（未设置固定 `style` 尺寸的自定义节点也应显式声明 `initialWidth` / `initialHeight`），防止父状态重渲染后节点滞留 `visibility: hidden`。

## AI 沙盒预览 CSP 与 Fast Refresh 拆分规则

AI 助手与 Agent 生成的 Markdown 代码块支持浏览器内实时预览（SVG / HTML / JS / CSV）。`src/components/common/AiCodeBlock.tsx` 与 `src/components/common/aiPreviewUtils.ts` 遵循两条强制规范：

1. **Fast Refresh 与可测性分离**：所有纯解析、CSP 拼装、`srcDoc` 构造与 URL 白名单校验全部放在零 DOM/React 依赖的 `aiPreviewUtils.ts`，使 `AiCodeBlock.tsx` 严格满足 `oxlint` 的 `react/only-export-components` 规则，同时允许 `scripts/ai-preview-utils.test.mjs` 直接在 Node 下做单元测试。
2. **纵深沙盒隔离（严禁 `allow-scripts` + `allow-same-origin` 组合）**：
   - **SVG 预览**：采用 `<iframe sandbox="" />`（零脚本执行）并注入 `PREVIEW_SVG_CSP`（`default-src 'none'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; connect-src 'none'; form-action 'none'; frame-src 'none';`），因此仅 SVG 允许在流式输出闭合后自动预览。
   - **HTML / JS 预览**：采用 `<iframe sandbox="allow-scripts" />`（刻意省略 `allow-same-origin`、`allow-forms`、`allow-modals`、`allow-popups`），注入 `PREVIEW_HTML_CSP` 阻断一切外连（`connect-src 'none'` 防提示词注入数据外泄与内网探测），且**必须由用户显式点击预览按钮**才运行。
   - **受保护的 `postMessage` 桥接**：每次挂载通过 `createPreviewBridgeToken()` 生成加密随机令牌，父窗口监听 `message` 时同时核验 `ev.source === iframe.contentWindow` 与 `ev.data.token === bridgeToken`。

## WebSocket 实时通道生命周期纪律

前端维护 3 条实时 WebSocket 通道，编写或维护实时组件时必须遵守统一的连接纪律：

| 通道模块 | 握手方式 | 重连与降级策略 | 生命周期要点 |
|---------|---------|--------------|-------------|
| `NotificationBell.tsx`（顶栏通知） | `POST /api/v1/ws/notifications/ticket` 换一次性票据 -> `/api/v1/ws/notifications?ticket=...` | 指数退避 5s→60s（最多 5 次）；WS 连通时降频至 5 分钟（300s）兜底轮询，断线时回退 45s 轮询 | `VITE_DEMO === '1'` 直接跳过；`unmountedRef` + `cancelled` 双标记清理 socket 与定时器；`seenRef` 有界 500 条防内存增长 |
| `src/utils/ccSocket.ts`（呼叫中心弹屏） | `POST /api/v1/cc/ws/ticket` 换 60 秒一次性票据 -> `/api/v1/cc/ws?ticket=...` | 引用计数单例连接；25s 心跳 ping；指数退避 2s→30s（最多 8 次）；监听 `visibilitychange` + `online` 自动恢复 | 严禁把长期 Access JWT 拼进 URL Query；最后一个订阅者取消订阅时释放连接与全部监听器 |
| `src/pages/im/desk/useImDeskSocket.ts`（客服坐席台） | 优先 `POST /api/v1/im/ws/ticket`（兼容旧接口 `/api/v1/im/agent/ws/ticket`）-> `/im/ws?ticket=...` | 切会话仅在同一连接上发送 `conversation.subscribe`，不重建连接；列表刷新合并为 1.5s 节流尾部执行 | `active` / `soundOn` / `refreshList` / 回调均经 `useRef` 读取，避免 UI 状态变化引发反复断连重连；卸载时清理所有 timer 与 socket |

## 公共组件速查（`src/components/`）

| 组件 | 路径 | 用途 |
|-----|------|------|
| `ListPageShell` / `ListFilterForm` / `TableToolbar` / `EntityFormModal` | `components/common/` | 标准 CRUD 列表页与编辑弹窗四件套 |
| `StatusPill` / `GlassEmpty` / `CountUpValue` | `components/common/` | 语义状态徽章、玻璃空态占位、数字滚动 |
| `CommandPalette` / `NotificationBell` / `RouteTabsBar` / `TenantSwitcher` | `components/common/` | ⌘K 命令面板、通知铃铛、多标签页栏、租户切换 |
| `AiCodeBlock` / `ExcelImportModal` / `GeoMap` / `ErrorBoundary` | `components/common/` | AI 沙盒代码块、Excel 导入、地理分布图、错误边界 |
| `GraphCanvas` | `components/canvas/` | `@xyflow/react` 通用拓扑画布（务必懒加载） |
| `BpmDynamicForm` / `BpmTaskActions` / `BpmInstanceTimeline` / `BpmDelegationDrawer` | `components/bpm/` | 审批流动态表单、动作栏、时间线与委托抽屉 |
| `TicketDetailDrawer` | `components/ticket/` | 跨模块复用的工单详情抽屉（IM / CC 工作台内嵌） |
| `PrecisionDampedDial` / `FluidToggle` / `SpecularBeamFrame` 等 9 件 | `components/dinggao/` | 定稿光学与物理动效控件（布局壳内直接导入子文件，见[主题与样式](/frontend/theme)） |

## 样式、国际化与反馈底线

- 所有可见文案走 `t('...')`（见[国际化与路由按需分包](/frontend/i18n)）。
- 颜色、间距与表面层次走 CSS 变量与 `tokens.css`（见[主题与样式](/frontend/theme)）。
- 反馈提示与二次确认一律从 `@/utils/feedback` 引入 `message` / `modal` / `notification`（见[请求层与 API 封装](/frontend/request)）。
