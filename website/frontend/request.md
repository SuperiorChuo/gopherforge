---
title: 请求层与 API 封装
description: GopherForge 前端 src/utils/request.ts 完整指南：OpenAPI 类型契约、多标签页 401 刷新协调（Web Locks / IndexedDB / localStorage）、silent/AbortSignal/skipAuthRefresh 选项与请求头规范。
---

# 请求层与 API 封装

所有业务 HTTP 请求统一经 `src/utils/request.ts` 导出的 Axios 实例发出。该模块将**请求头注入、延迟进度条、标准信封解包、跨标签页 401 单飞刷新、错误提示与会话广播**收敛到一处，业务 API 与页面组件只关心解包后的 `data`。

## Axios 实例与请求头注入

```ts
const instance: AxiosInstance = axios.create({
  baseURL: '',
  timeout: 15000,
  headers: { 'Content-Type': 'application/json' },
})
```

`baseURL` 置空，业务接口一律使用网关相对路径（`/api/v1/...`）；本地 `vite dev` 通过 `vite.config.ts` 代理到网关（默认 `http://localhost:8000`），生产经 Traefik 网关同源转发。

### 请求拦截器自动注入项

| 请求头 / 行为 | 来源函数 | 说明 |
|--------------|---------|------|
| `Authorization: Bearer <access>` | `readTokenPair()` | 读取原子 token 快照（兼容历史双键），并在 `config` 记录 `_authAccessToken` / `_authRefreshToken` 供 401 精确比对 |
| `X-Act-Tenant-ID` | `getActTenantId()` | 平台管理员「切换租户」（act-as）时注入；未切换时不发此头；服务端仅在 JWT `platform_admin=true` 时生效 |
| `X-Device-ID` | `getDeviceID()`（`src/utils/device.ts`） | 持久设备指纹，登录前即携带，供服务端识别新设备登录与异常告警 |
| **延迟 NProgress 进度条** | `beginProgress()` / `endProgress()` | 基于引用计数 `activeProgressRequests` + **`160ms` 延迟启动**（`PROGRESS_SHOW_DELAY_MS = 160`）：快接口（`<160ms`）与切页秒开完全不触碰 DOM，避免 `NProgress.set` 读 `offsetWidth` 触发强制同步布局回流；`silent: true` 的请求完全跳过进度条 |

### 租户切换与会话清理事件

`src/utils/request.ts` 导出两个全局浏览器事件常量，供长连接或缓存模块订阅：

- `ACT_TENANT_CHANGE_EVENT`（`'gak:act-tenant-changed'`）：调用 `setActTenantId()` / `clearActTenantId()` 时派发，方便组件或缓存重置租户作用域数据。
- `AUTH_SESSION_CLEARED_EVENT`（`'gak:auth-session-cleared'`）：调用 `clearTokens()` 时派发，SIP WebPhone 等模块据此主动注销旧账号 UA 并清空缓存。

## 请求扩展选项（Axios 类型增强）

`src/utils/request.ts` 通过 `declare module 'axios'` 为 `AxiosRequestConfig` 扩展了两个核心字段，同时原生支持 `AbortSignal`：

| 选项 | 类型 | 典型场景与行为 |
|-----|------|---------------|
| `silent` | `boolean` | 关闭全局 `message.error` 弹窗**并跳过 NProgress 进度条**。用于 `⌘K` `CommandPalette` 并行检索、`useUserNameMap()` 映射拉取、仪表盘可选模块与后台轮询，防止 403/瞬时失败刷屏报错 |
| `skipAuthRefresh` | `boolean` | 跳过 401 自动刷新与跳登录页逻辑。用于登录、TOTP 二次验证等需要在表单内直接处理凭据错误（401）的接口 |
| `signal` | `AbortSignal` | 传入 `AbortController.signal`，在用户输入新关键字或组件卸载时中止过期的在途请求（Axios 取消错误不会误触发刷新） |

```ts
// 典型用法：⌘K 实时搜索或可取消的后台查询
const controller = new AbortController()
const res = await request.get<unknown, PageResponse<SystemUser>>('/api/v1/users', {
  params: { keyword, page: 1, page_size: 5 },
  silent: true,
  signal: controller.signal,
})
```

## 响应信封解包

后端统一返回 `{ code, message, data }` 信封结构：

```ts
if (body && typeof body === 'object' && 'code' in body) {
  if (body.code !== 200) {
    if (!response.config?.silent) {
      message.error(body.message || '请求失败')
    }
    return Promise.reject(new Error(body.message || '请求失败'))
  }
  return body.data
}
return body
```

- `code === 200`：直接返回 `body.data`，业务代码 `const data = await listWebhooks()` 拿到的是数据本体。
- `code !== 200` 或 HTTP 非 401 错误：除非传入 `{ silent: true }`，拦截器自动弹出 `message.error` 并 reject，业务侧无需重复弹窗。
- 裸响应（如 `Blob` 文件下载、OpenAPI JSON）：不含 `code` 字段时原样透传。

## 401 无感刷新与跨标签页协调机制

由于后端采用**刷新令牌轮换（Refresh Token Rotation）**（详见[安全与认证开发](/guide/security-dev)），同一时刻若多个请求或多个浏览器标签页同时用旧 `refresh_token` 刷新，后发请求会触发令牌重用检测导致整会话被迫登出。`src/utils/request.ts` + `src/utils/request-refresh.ts` 通过「**页内单飞 + 跨页三级互斥 + 20 秒共享截止时间 + 原子快照广播**」彻底消除竞态：

### 1. 原子 Token 快照与旧双键迁移

token 写入时同时维护原子快照键 `auth_token_pair`（JSON `{ access, refresh }`）与兼容键 `access_token` / `refresh_token`，并用 `auth_token_pair_pending`（5 秒 TTL 保护窗 `AUTH_TOKEN_PAIR_PENDING_TTL_MS = 5_000`）标记写事务进行中：

- **写入（`setTokens`）**：先写 `auth_token_pair_pending` -> 写兼容双键 -> 写原子 `auth_token_pair` -> `finally` 清除 pending 标记 -> 广播变更。
- **清空（`clearTokens`）**：先将 `auth_token_pair` 置为空对，再删兼容双键，确保并发读取方立即感知登出。
- **平滑迁移（`readStoredTokenPair`）**：若旧版本页面仅更新了 `access_token` / `refresh_token` 且当前无活跃写事务（`!hasActiveTokenPairWrite()`），自动把稳定旧双键迁移回 `auth_token_pair`。

### 2. 页内单飞与跨页三级锁（共享 20 秒 Deadline）

收到 HTTP 401 且 `!originalRequest._retry && !originalRequest.skipAuthRefresh` 时，进入 `refreshTokenPair(previous)`：

1. **快速短路与页内单飞**：先比对当前存储 token 是否已相对 `previous` 变更（已由其他标签页刷完则直接返回新对）；若本页已有针对同一旧对（`sameTokenPair`）的 `refreshInFlight`，直接复用该 `Promise`；若已有针对更早登录对的刷新，则等待其结束后重新评估，绝不把旧账号的刷新结果套给新登录账号。
2. **第一级：W3C Web Locks（3 参数写法）**：
   - 调用 `navigator.locks.request('go-admin-kit-auth-refresh', { ifAvailable: true }, callback)`。
   - **遵循 W3C 规范约束**：Web Locks 规范中 `ifAvailable: true` 与 `signal` 互斥（同传会抛 `NotSupportedError`），因此只传 `{ ifAvailable: true }`，并通过 `Promise.race` 与共享的 **20 秒截止时间**（`AUTH_REFRESH_WAIT_MS = 20_000`）绑定，避免异常挂起的锁无限阻塞。
   - 拿到锁后二次检查 token 是否已更新，未更新则以剩余预算（上限 `AUTH_REFRESH_REQUEST_TIMEOUT_MS = 15_000`）向 `/api/v1/refresh` 发起真实刷新。
3. **第二级：IndexedDB 事务租约（`go-admin-kit-auth`）**：
   - 当浏览器不支持 Web Locks 或 API 报错时，回退至 IndexedDB 数据库 `go-admin-kit-auth`（objectStore `leases`，TTL 20 秒），在同一 `readwrite` 事务内原子检查并写入 `{ owner: tabID, expiresAt }` 租约；完成后按 `owner === tabID` 安全删除。
4. **第三级：`localStorage` 租约回退**：
   - 若 IndexedDB 也不可用（如部分隐私模式），回退 `localStorage` 键 `go-admin-kit-auth-refresh-lock`，写入带随机 `nonce` 的租约后等待 **25ms 确认窗**（`AUTH_REFRESH_LEASE_CONFIRM_MS = 25`）二次校验所有权，且在遭遇并发 401 时预留 **1.5 秒恢复宽限窗**（`AUTH_REFRESH_RECOVERY_WAIT_MS = 1_500`）等待胜出页发布新 token。
5. **变更唤醒与自动重放**：
   - 未抢到锁的标签页通过 `waitForTokenPairUpdate()` 同时监听 **`BroadcastChannel('go-admin-kit-auth')`**、`window` **`storage`** 事件（`auth_tokens_changed` / `auth_token_pair` / `refresh_token`）及 **100ms 兜底轮询**，一旦收到新 token 立即以新 `Authorization: Bearer` 重放原请求（`_retry = true` 防止死循环）。
   - 刷新彻底失败或无 `refresh_token` 时，单次触发 `redirectToLogin()`（清空 token 与 `act_tenant_id`，按当前路径区分桌面 `/login` 与移动端 `/m/login` 跳回登录页）。

### 3. 非 Axios 场景复用：`refreshAccessToken()`

SSE 流式对话（如 `src/utils/sse.ts`）直接使用原生 `fetch`，遇到 401 时可调用 `request.ts` 导出的 `refreshAccessToken(previousAccessToken)`，与 Axios 拦截器共享同一套跨标签刷新协调器。

## 封装惯例

### 优先复用 OpenAPI 生成类型（`src/api/generated/schema.d.ts`）

后端 OpenAPI 规范经 `npm run api:types`（执行 `node ../scripts/generate-openapi-types.mjs`）自动生成 `src/api/generated/schema.d.ts` 与工具泛型 `Schema<T>`（`src/api/generated/index.ts`）。**新增或修改接口时优先从 `@/api/generated` 取类型，避免前后端字段手写漂移**（参照 `src/api/system/webhook.ts`）：

```ts
// src/api/system/webhook.ts
import request from '@/utils/request'
import type { Schema } from '@/api/generated'

export type WebhookSubscription = Schema<'WebhookSubscription'>
export type WebhookDelivery = Schema<'WebhookDelivery'>
export type WebhookMutation = Schema<'WebhookMutationRequest'>
export type WebhookSecretResult = Schema<'WebhookSecretResult'>
export type WebhookSubscriptionList = Schema<'WebhookSubscriptionList'>

export const listWebhooks = (params?: { page?: number; page_size?: number }) =>
  request.get<unknown, WebhookSubscriptionList>('/api/v1/webhooks', { params })

export const createWebhook = (data: WebhookMutation) =>
  request.post<unknown, WebhookSecretResult>('/api/v1/webhooks', data)

export const updateWebhook = (id: number, data: WebhookMutation) =>
  request.put<unknown, WebhookSubscription>(`/api/v1/webhooks/${id}`, data)

export const deleteWebhook = (id: number) =>
  request.delete<unknown, void>(`/api/v1/webhooks/${id}`)
```

规范要点：
- **泛型顺序**：`request.get<unknown, ReturnType>(...)` 第二参为响应解包后的 `data` 类型，第一参统一用 `unknown` 占位。
- **透传 `silent` / `signal`**：会被 `CommandPalette`、抽屉搜索或轮询调用的读接口，建议接受可选 `config?: { silent?: boolean; signal?: AbortSignal }` 参数并透传给 Axios。
- **全局公共类型**：分页参数 `PageRequest`、`PageResponse<T>` 与通用实体定义位于 `src/types/index.ts`。

## 反馈工具（`@/utils/feedback`）

业务层弹提示或二次确认**严禁**直接调用 `antd` 静态 `message.error` / `Modal.confirm`（静态方法脱离 `ConfigProvider` 无法感知亮暗主题与国际化），一律使用 `src/utils/feedback.ts`（经 `App.tsx` 内 `<FeedbackBridge />` 绑定到 `<AntApp>` 上下文）：

```ts
import { message, modal, notification } from '@/utils/feedback'

message.success(t('已保存'))
modal.confirm({ title: t('确认删除？'), onOk: handleDelete })
```
