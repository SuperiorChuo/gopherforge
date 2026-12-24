---
title: Page Development Playbook
description: "Production page development guide for GopherForge: ListPageShell and useTableQuery (SWR + race protection), useUserNameMap identity rendering, ⌘K 7-entity silent search, subpath-safe navigation, lazy @xyflow graphs, AI sandbox CSP, and WebSocket lifecycle discipline."
---

# Page Development Playbook

This playbook documents the production patterns used across GopherForge admin pages: standardized CRUD shells with SWR caching, human-readable user identity pickers, ⌘K multi-entity search, subpath-safe navigation, lazy-loaded graph views, AI preview sandboxing, and WebSocket lifecycle discipline. Reference implementations: [`pages/system/tenant`](https://github.com/SuperiorChuo/gopherforge/blob/main/microservices/web/src/pages/system/tenant/index.tsx) and [`pages/bpm/tasks`](https://github.com/SuperiorChuo/gopherforge/blob/main/microservices/web/src/pages/bpm/tasks/index.tsx).

## Standard CRUD List Skeleton

Standard list pages compose four primitives—`ListPageShell`, `ListFilterForm`, `TableToolbar`, and `EntityFormModal`—driven by `useTableQuery`, `useUrlParams`, and `useCrudModal`:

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
    // Step back one page when deleting the last remaining row on page > 1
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
        {/* Form items */}
      </EntityFormModal>
    </ListPageShell>
  )
}
```

### Shell & Modal Primitives

- **`ListPageShell`** (`src/components/common/ListPageShell.tsx`): Wraps `.page-list` and a borderless `.list-main-card` with `filter`, `toolbar`, and `children` slots—avoiding nested cards and stacked box shadows.
- **`TableToolbar`** (`src/components/common/TableToolbar.tsx`): Accepts `title`, `total`, `extra`, `icon`, `gradient`, `glow`, and `description`. It looks up icon/gradient/description defaults in `TABLE_TOOLBAR_PRESETS[title]` and translates `title` and `description` via `t(...)` internally.
- **`EntityFormModal`** (`src/components/common/EntityFormModal.tsx`): Standardizes `destroyOnHidden`, `confirmLoading={submitting}`, and `layout="vertical"` forms so reopened modals never retain stale validation state.

## `useTableQuery`: Monotonic Race Guard & Scoped SWR

`src/hooks/useTableQuery.ts` eliminates three recurring list-page bugs—out-of-order responses, repetitive loading flashes, and cross-tenant cache leaks:

1. **Monotonic `requestIDRef` stale-response discard**: Each `reload()` increments `requestIDRef.current`; late-arriving responses whose ID no longer matches the latest counter are discarded silently alongside their error callbacks.
2. **Auth- and tenant-scoped in-memory SWR cache**: Keys combine `tokenTail16:actTenantId | pathname | fetcherTag | stableSerialize(params)` with a **60s TTL** and **48-entry FIFO** cap. Returning to a recently visited list renders immediately from cache while issuing `reload({ silent: true })` in the background.
3. **Signature diffing prevents redundant re-renders**: Silent revalidation compares `${total}:${JSON.stringify(list)}` against `lastSignatureRef` and skips `setState` when data is unchanged.
4. **Optimistic local patching (`patchList`)**: Inline status toggles can update both React state and the SWR entry atomically via `patchList((rows) => ...)`.

## User Identity Rendering & Pickers (`useUserNameMap`)

When displaying operators, approvers, delegates, or assignees, **never render raw numeric IDs (such as `10042`) in tables/timelines, and never use `<InputNumber>` as a user picker**.

Use `src/hooks/useUserNameMap.ts` together with searchable `<Select>` controls:

```tsx
import { Select } from 'antd'
import { displayUserName, useUserNameMap } from '@/hooks/useUserNameMap'

export function ApproverCell({ operatorId }: { operatorId?: number }) {
  const userMap = useUserNameMap()
  // id === 0 -> system label, missing/403 -> fallback #id, hit -> nickname || username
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

- **Module-level shared cache**: `fetchUserNameMap()` shares a single in-flight/cached `Promise` across drawers and expanded table rows so `/api/v1/users?page=1&page_size=500` is fetched once.
- **Silent 403 degradation**: Uses `{ silent: true }`; approvers without `system:user:list` never see error toasts and fall back cleanly to `#id` labels (failures reset the cache so later mounts can retry).

## Global `⌘K` `CommandPalette`: 7-Entity Permission-Gated Search

`src/components/common/CommandPalette.tsx` (with pure matching/aggregation extracted to `commandPaletteSearch.ts`) combines fuzzy route/action search (including Chinese pinyin initials such as `gd`/`sp`) with debounced (**220ms**, `>= 2` chars) parallel silent search across 7 business entities:

| Entity Type | Permission Gate | Fetcher(s) (all pass `{ silent: true, signal }`) |
|-------------|-----------------|--------------------------------------------------|
| `ticket` | `hasPerm('ticket:read')` | `listTickets` |
| `user` | `hasPerm('system:user:list')` | `getUserList` |
| `bpm_task` | Menu includes `/bpm/tasks` or `hasPerm('bpm:definition:list')` | `listTodoTasks` |
| `bpm_instance` | `isPlatformAdmin`, `/bpm/instances`, or `bpm:definition:list` | Platform admins call `listAllInstances`; non-admins call `listMyInstances` (prevents 403) |
| `ai_agent` | `hasPerm('ai:agent:list')` | `listAgentDefinitions` |
| `ai_kb` | `hasPerm('ai:kb:write')` or menu includes `/ai/knowledge` | `getKbDocuments` |
| `im_conversation` | `hasPerm('im:agent:access')` or `hasPerm('im:admin:manage')` | `listAgentConversations` + `searchImMessages` |

Race safety uses **two layers**: every query update aborts the previous `AbortController` and bumps `searchReqIdRef.current`, ignoring any resolved batch if either check fails.

## Subpath-Safe Navigation (`VITE_BASE=/gopherforge/`)

`BrowserRouter` mounts with `basename={import.meta.env.BASE_URL.replace(/\/$/, '')}` in `App.tsx`. To keep links working both at `/` and under subpath deployments such as GitHub Pages (`/gopherforge/`):

- **In-app SPA navigation**: Always use `useNavigate()` or `<Link to="/ticket?id=7">`.
- **New tabs, `window.open`, Service Worker & static URLs**: Always wrap paths with `withBaseUrl()` (`src/utils/baseUrl.ts`):

```tsx
import { Link, useNavigate } from 'react-router-dom'
import { withBaseUrl } from '@/utils/baseUrl'

// ✅ In-app navigation (basename applied automatically)
const navigate = useNavigate()
navigate('/im/desk?cid=abc')
<Link to="/ticket?keyword=TK-1">{t('查看工单')}</Link>

// ✅ Opening an internal route in a new tab -> /gopherforge/im/desk?cid=abc
window.open(withBaseUrl('/im/desk?cid=abc'), '_blank', 'noopener,noreferrer')

// ❌ Forbidden: hardcoded root-relative links escape /gopherforge/ (blocked by scripts/web-demo-subpath-pwa.test.mjs)
<a href="/im/desk">...</a>
window.open('/ticket')
```

## Lazy-Loading Heavy `@xyflow/react` Graph Views

`@xyflow/react` and its stylesheet are isolated from initial list views. All 4 graph views use component-level `React.lazy()` + `<Suspense>` so the graph bundle loads only when a user opens the topology/diagram tab:

```tsx
import { lazy, Suspense } from 'react'
import { Spin } from 'antd'

const GatewayTopology = lazy(() => import('./GatewayTopology'))
const OrgChartView = lazy(() => import('./org-chart/OrgChartView'))
const MenuSiteMapGraph = lazy(() => import('./MenuSiteMapGraph'))
const IvrFlowGraph = lazy(() => import('./IvrFlowGraph'))

{viewMode === 'graph' && (
  <Suspense fallback={<Spin />}>
    <GatewayTopology data={topology} />
  </Suspense>
)}
```

`src/components/canvas/GraphCanvas.tsx` imports `@xyflow/react/dist/style.css` inside that lazy boundary, keeping list views free of graph JS and CSS. It also propagates numeric `style.width` / `style.height` to `initialWidth` / `initialHeight` for `@xyflow/react` v13 (custom nodes without fixed style dimensions should declare `initialWidth` / `initialHeight` explicitly) so sibling re-renders never leave nodes stuck at `visibility: hidden`.

## AI Sandbox Preview CSP & Fast Refresh Separation

`src/components/common/AiCodeBlock.tsx` and `src/components/common/aiPreviewUtils.ts` render live browser previews for AI-generated SVG, HTML, JS, and CSV blocks under two strict engineering rules:

1. **Fast Refresh & testability boundary**: All pure parsing, CSP constants, `srcDoc` builders, and image-URL allowlists live in DOM-free `aiPreviewUtils.ts`. This keeps `AiCodeBlock.tsx` compliant with `oxlint`'s `react/only-export-components` rule while allowing `scripts/ai-preview-utils.test.mjs` to unit-test every security invariant directly in Node.
2. **Defense-in-depth sandboxing (never combine `allow-scripts` + `allow-same-origin`)**:
   - **SVG previews**: Mount inside `<iframe sandbox="" />` (zero script execution) with `PREVIEW_SVG_CSP` (`default-src 'none'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; connect-src 'none'; form-action 'none'; frame-src 'none';`). Only SVG auto-previews when streaming completes.
   - **HTML / JS previews**: Mount inside `<iframe sandbox="allow-scripts" />` (deliberately omitting `allow-same-origin`, `allow-forms`, `allow-modals`, and `allow-popups`) with `PREVIEW_HTML_CSP` blocking all outbound traffic (`connect-src 'none'`), and **require an explicit user click** before execution.
   - **Authenticated `postMessage` console bridge**: Each instance generates a random `bridgeToken` via `createPreviewBridgeToken()`; the parent listener verifies both `ev.source === iframe.contentWindow` and `ev.data.token === bridgeToken`.

## WebSocket Lifecycle Discipline

Three real-time channels follow a unified reliability and security standard:

| Channel Module | Handshake | Reconnect & Fallback | Lifecycle Invariants |
|----------------|-----------|----------------------|----------------------|
| `NotificationBell.tsx` (header bell) | One-time ticket via `createNotificationTicket()` -> `/api/v1/ws/notifications?ticket=...` | Exponential backoff 5s→60s (max 5 retries); 300s fallback poll while connected, 45s poll when disconnected | Skipped when `VITE_DEMO === '1'`; `unmountedRef` + `cancelled` tear down sockets/timers; `seenRef` bounded to 500 IDs |
| `src/utils/ccSocket.ts` (call-center screen-pop) | 60s one-time ticket via `POST /api/v1/cc/ws/ticket` -> `/api/v1/cc/ws?ticket=...` | Reference-counted singleton; 25s ping; backoff 2s→30s (max 8 retries); auto-recovers on `visibilitychange` + `online` | Never puts long-lived Access JWTs in URL query params; closes socket and removes listeners when subscriber count drops to 0 |
| `src/pages/im/desk/useImDeskSocket.ts` (IM agent desk) | `POST /api/v1/im/ws/ticket` (with legacy fallback `/api/v1/im/agent/ws/ticket`) -> `/im/ws?ticket=...` | Single persistent connection across conversation switches via `conversation.subscribe`; list reloads throttled to 1.5s trailing edge | Reads `active`, `soundOn`, `refreshList`, and callbacks via refs so UI state updates never trigger reconnect loops; cleans up all timers on unmount |

## Shared Component Inventory (`src/components/`)

| Component(s) | Location | Purpose |
|--------------|----------|---------|
| `ListPageShell`, `ListFilterForm`, `TableToolbar`, `EntityFormModal` | `components/common/` | Standard CRUD list and modal shell |
| `StatusPill`, `GlassEmpty`, `CountUpValue` | `components/common/` | Semantic status badges, glass empty states, animated counters |
| `CommandPalette`, `NotificationBell`, `RouteTabsBar`, `TenantSwitcher` | `components/common/` | ⌘K search, real-time bell, route tabs, tenant switcher |
| `AiCodeBlock`, `ExcelImportModal`, `GeoMap`, `ErrorBoundary` | `components/common/` | AI sandbox preview, Excel import modal, geo map, page error boundary |
| `GraphCanvas` | `components/canvas/` | Shared `@xyflow/react` canvas (always lazy-load) |
| `BpmDynamicForm`, `BpmTaskActions`, `BpmInstanceTimeline`, `BpmDelegationDrawer` | `components/bpm/` | BPM dynamic form, task actions, timeline, delegation drawer |
| `TicketDetailDrawer` | `components/ticket/` | Cross-module ticket detail drawer (embedded in IM & CC workbenches) |
| `PrecisionDampedDial`, `FluidToggle`, `SpecularBeamFrame` (9 components) | `components/dinggao/` | Optical & damped-physics controls (direct-import in shell code; see [Theme & Styling](/en/frontend/theme)) |

## Styling, i18n & Feedback Baseline

- Wrap all user-facing strings with `t('...')` (see [Internationalization & Route Shards](/en/frontend/i18n)).
- Consume semantic tokens and spacing from CSS variables and `tokens.css` (see [Theme & Styling](/en/frontend/theme)).
- Trigger toasts and confirm dialogs exclusively via `@/utils/feedback` (see [Request Layer](/en/frontend/request)).
