---
title: 演示模式（在线 Demo）
description: GopherForge v2.3.0 零后端演示模式架构：15 模块 648 端点内存 Mock、同步菜单树、同源 fetch OpenAPI 钩子、新增 Mock 防正则冲突规范与 114 路由 + 9 分片 E2E 验证。
---

# 演示模式（在线 Demo）

[在线 Demo](https://superiorchuo.github.io/gopherforge/) 使用与生产完全相同的前端源码，通过 `VITE_DEMO=1` 构建出**零后端静态站点**。在 `v2.3.0` 中，演示引擎已拆分为 **15 个领域模块**、覆盖 **648 个 API 端点**，并同时拦截 Axios 请求与同源 `/api/v1/*` 的原生 `window.fetch`（支撑 `/system/api-docs` OpenAPI 在线文档与调试），任意账号均可登录体验全部桌面与移动端页面，增删改仅作用于内存并在刷新后重置。

## 构建入口与零体积侵入

```bash
cd microservices/web

# 生产演示构建（部署到 GitHub Pages 子路径 /gopherforge/）
VITE_DEMO=1 VITE_BASE=/gopherforge/ npm run build
node scripts/prerender-spa.mjs

# 本地根路径构建并预览
VITE_DEMO=1 npm run build && npm run preview
```

- **正常构建零污染**：`src/main.tsx` 中 `if (import.meta.env.VITE_DEMO === '1')` 动态执行 `await import('./demo')` 并调用 `installDemoAdapter()`；常规生产构建时 Vite 静态消除该分支，648 个假数据端点不会进入正式产物。
- **显著角标提示**：`src/App.tsx` 在 `VITE_DEMO === '1'` 时渲染固定角标「演示模式 · 纯前端假数据 · 任意账号可登录」（英文模式下经 `i18n.t(...)` 自动翻译）。
- **子路径预渲染**：GitHub Pages 工作流搭配 `scripts/prerender-spa.mjs` 为子路径深链生成静态入口，配合 `VITE_BASE=/gopherforge/` 与[子路径安全 PWA](/frontend/mobile-pwa) 无缝工作。

## 15 模块架构（`src/demo/`，共 648 端点）

| 模块文件 | 注册端点数 | 职责与核心模拟内容 |
|---------|----------:|-------------------|
| `types.ts` | 0 | 公共工具：`DemoError`、`unsupported()`、`nextID()`、`now()`、`daysAgo()`、`hoursAgo()`、`paged()`、`makeCsvBlob()`、`makeSilentWavBlob()`、`DemoRoute` |
| `menus.ts` | 0 | `menuRows` 完整菜单树，与 `src/layouts/menu-defs.tsx`（`MENU_DEFS`）及 Go 后端 `menu_seed.go` **100% 同步**（覆盖全部 10 个一级菜单分组），并自动收集所有 `permission` 注入 `demoUser` |
| `state.ts` | 0 | 跨模块共享的内存数据底座（用户、角色、租户、部门、工单等可变数组） |
| `openapi.ts` | 0 | `demoOpenApiSpec`（OpenAPI `3.1.0`，版本 `2.3.0`，涵盖 13 个业务 Tag 快照） |
| `auth.ts` | 68 | 登录/验证码、TOTP、Passkey/WebAuthn、OAuth2 授权与设备码（RFC 8628）、企业 SSO、个人中心与强制改密 |
| `system.ts` | 166 | 用户/角色/权限/权限诊断、菜单、部门组织架构图、岗位、租户与套餐、字典、系统配置与快照、审计哈希链、安全事件、Webhook、边缘 TLS 证书、代码生成等 |
| `files.ts` | 18 | 文件列表、存储配额统计、分片上传模拟与下载 |
| `monitor.ts` | 52 | 服务器/MySQL/Redis 指标、定时任务与执行日志、告警规则/事件、网关拓扑与策略 |
| `bpm.ts` | 34 | 审批定义、动态表单发起、待办/已办/抄送、实例时间线、加签/转派/委托 |
| `ticket.ts` | 33 | 工单列表/看板、模板、SLA 策略、路由规则、AI 副驾驶摘要、快捷宏、CSAT 与统计 |
| `ai.ts` | 79 | AI 助手对话、知识库 RAG 文档、模型配置、用量报表、配额管理、Agent Kernel 定义/执行与事件流 |
| `im.ts` | 55 | 坐席工作台、埋码站点、技能组、客服统计、待补充知识、低分会话、敏感词与 AI 自动质检 |
| `cc.ts` | 116 | 坐席台、呼叫话单、FreeSWITCH 控制台、分机、静音 WAV 录音/留言/提示音、SIP 线路、IVR、队列、外呼、报表、计费与质检 |
| `notify.ts` | 26 | 站内信收件箱、未读数、通知模板、Outbox 与偏好设置 |
| `index.ts` | 1 | 汇总全部 `demoRoutes`（加 `GET /api/v1/openapi.json`）、安装 Axios adapter 与同源 `window.fetch` 钩子 |
| **合计** | **648** | 零真实网络外发，覆盖桌面与 `/m` 移动端全业务闭环 |

## 双通道拦截机制（`src/demo/index.ts`）

`installDemoAdapter()` 同时接管两类调用，确保所有业务组件与内置工具零真实请求泄漏：

1. **Axios 自定义 adapter（`request.defaults.adapter`）**：
   - 将 URL query 与 `config.params` 合并为 `URLSearchParams`，模拟 `25–60ms` 轻量延迟使加载态自然可见。
   - 顺序匹配 `demoRoutes` 中的 `[method, RegExp, handler]`：返回 `Blob`（如 CSV 导出、WAV 录音）或 `/api/v1/openapi.json` 时以 `raw: true` 原样返回；抛出 `DemoError(code, msg)` 时返回对应错误信封；正常结果自动包裹 `{ code: 200, message: 'success', data }`。
   - **安全兜底**：未显式注册的 `GET` 返回 `{ list: [], total: 0 }`，写请求返回 `400 演示模式暂不支持该操作`。
2. **同源 `/api/v1/*` `window.fetch` 钩子（`installDemoFetchHook()`）**：
   - 仅拦截 `parsed.origin === window.location.origin && parsed.pathname.startsWith('/api/v1/')` 的原生 `fetch`（静态资源与跨域请求全部直通 `nativeFetch`）。
   - 直接复用同一套 `dispatchDemoRequest()`，使 `/system/api-docs` 页面能够离线加载 `demoOpenApiSpec` 并点击「Try it out」实时调试接口，同时保持 0 后端请求。

## 给新页面 / 新接口补假数据（防踩坑指南）

### 1. 注册菜单行（`src/demo/menus.ts`）

若新增页面需要在左侧栏显示，先确认它已在 `src/router/index.tsx` 与 `src/layouts/menu-defs.tsx` 注册，再在 `src/demo/menus.ts` 的 `menuRows` 中补一条对齐条目：

```ts
{
  id: 58,
  name: 'edge-certs',
  title: '边缘证书',
  icon: 'safety',
  path: '/system/edge-certs',
  component: 'system/edge-certs/index',
  parent_id: 50,
  sort: 8,
  status: 1,
  hidden: 0,
  permission: 'system:edge-cert:list',
}
```

`permission` 会自动聚合进 `demoUser.permissions`，按钮级 `hasPerm(...)` 随之生效。

### 2. 在对应领域模块注册 Mock 路由

打开对应的领域文件（例如 `src/demo/system.ts` 或 `src/demo/monitor.ts`），追加路由元组：

```ts
// 示例：严格匹配静态子路径在前，参数路由在后，精准锚定 ^...$
export const exampleRoutes: DemoRoute[] = [
  // ✅ 静态子路径必须在通配参数路由之前！
  ['post', /^\/api\/v1\/webhooks\/verify-signature$/, (_m, body) => ({
    valid: true,
    signature_provided: Boolean(body.signature),
    expected_signature: 'sha256=demo-verified',
    timestamp: Math.floor(Date.now() / 1000),
    signed_content_preview: String(body.payload || '').slice(0, 64),
    headers: { 'X-Webhook-Signature': 'sha256=demo-verified' },
  })],
  ['get', /^\/api\/v1\/webhooks$/, (_m, _b, q) => paged(webhooks, q)],
  ['post', /^\/api\/v1\/webhooks$/, (_m, body) => {
    const item = { id: nextID(), name: String(body.name || 'New Hook'), created_at: now() }
    webhooks.unshift(item)
    return { subscription: item, secret: 'whsec_demo_once' }
  }],
  // ✅ 数值 ID 明确用 (\d+)，不要用贪婪 (.+) 或宽泛 ([^/]+)
  ['put', /^\/api\/v1\/webhooks\/(\d+)$/, (m, body) => {
    const id = Number(m[1])
    // 更新内存数组并返回对象
    return updateItem(id, body)
  }],
  ['delete', /^\/api\/v1\/webhooks\/(\d+)$/, (m) => {
    removeItem(Number(m[1]))
    return null
  }],
]
```

### 3. 必避的 3 个高频坑

1. **避免贪婪正则抢匹配**：`dispatchDemoRequest()` 按注册顺序首次命中即返回。静态动作子路径（如 `/api/v1/logs/audit/verify-chain`、`/api/v1/webhooks/verify-signature`、`/api/v1/files/stats`）**必须排在** `/api/v1/<resource>/([^/]+)` 之前；所有正则必须以 `^` 开头、`$` 结尾；数字主键用 `(\d+)` 而非 `(.+)`。
2. **非列表响应必须显式注册**：兜底 `GET` 只返回 `{ list: [], total: 0 }`。凡页面消费非标准列表结构（如审计日志的 `{ items, pagination, facets }`、概览统计对象或裸数组），必须在对应领域模块显式 Mock，否则页面可能出现渲染期 `TypeError`。
3. **跨模块链接严禁硬编码根路径**：Mock 数据中若包含跳转链接（如通知 `link`），应用内走 React Router 路径，组件侧遵循 `useNavigate` / `withBaseUrl()`（详见[页面开发规范](/frontend/page-dev)）。

## 自动化验证（114 路由 + 9 分片全检）

改动 `src/demo/` 或新增页面后，直接运行 Demo Playwright 全套回归：

```bash
cd microservices/web

npm run lint
npm run lint:i18n
npm run test:demo
```

`npm run test:demo` 会自动以 `VITE_DEMO=1 VITE_BASE=/gopherforge/` 完成真实构建、预渲染与预览，并依次跑通：

- **`demo-e2e/entry.spec.ts`**：子路径 `/gopherforge/` 登录、守卫回跳不重复拼接 base、跨模块链接留在子路径内。
- **`demo-e2e/demo-routes.spec.ts`**：遍历全部 **114 条真实路由**（桌面业务路由 + 27 条 `/m/*` 移动路由 + 8 条认证/结果页），严格断言 **0 `pageerror`、0 `ErrorBoundary`、0 真实后端 HTTP/WebSocket 请求**，并校验 OpenAPI、审计链、组织架构、Edge Certs、AI/IM/CC 等核心页面数据展示。
- **`demo-e2e/en-locale.spec.ts`**：验证默认中文加载 0 个英文分片，切换英文后 9 个 `en/*.json` 分片按需加载且零中文 Chrome 残留。
