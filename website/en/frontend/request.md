---
title: Request Layer & API Conventions
description: "Complete guide to GopherForge's src/utils/request.ts: generated OpenAPI schema types, cross-tab 401 refresh coordination (Web Locks, IndexedDB, localStorage), silent/AbortSignal/skipAuthRefresh options, and headers."
---

# Request Layer & API Conventions

Every business HTTP request goes through the Axios instance exported by `src/utils/request.ts`. It centralizes **auth/tenant/device header injection, delayed progress feedback, standard envelope unwrapping, cross-tab single-flight 401 token refresh, and themed error reporting**, leaving API wrappers and pages to work strictly with unwrapped `data`.

## Axios Instance & Header Injection

```ts
const instance: AxiosInstance = axios.create({
  baseURL: '',
  timeout: 15000,
  headers: { 'Content-Type': 'application/json' },
})
```

`baseURL` stays empty; API wrappers always target gateway-relative paths (`/api/v1/...`). In local development `vite.config.ts` proxies `/api` and `/im` to the gateway (default `http://localhost:8000`); in production Traefik routes them on the same origin.

### Request Interceptor Responsibilities

| Header / Behavior | Source | Details |
|-------------------|--------|---------|
| `Authorization: Bearer <access>` | `readTokenPair()` | Reads the atomic token snapshot (migrating legacy dual keys if needed) and stamps `_authAccessToken` / `_authRefreshToken` on the request config for accurate 401 comparison |
| `X-Act-Tenant-ID` | `getActTenantId()` | Injected when a platform admin switches into an act-as tenant; omitted otherwise; honored server-side only when JWT `platform_admin=true` |
| `X-Device-ID` | `getDeviceID()` (`src/utils/device.ts`) | Persistent device fingerprint sent even before login so the server can detect new-device sign-ins |
| **Delayed `NProgress` bar** | `beginProgress()` / `endProgress()` | Reference-counted (`activeProgressRequests`) with a **160ms start delay** (`PROGRESS_SHOW_DELAY_MS = 160`): fast responses (`<160ms`) never touch the DOM, avoiding forced synchronous layout reflows from `NProgress.set` reading `offsetWidth`; requests with `silent: true` skip progress completely |

### Tenant & Session Browser Events

`src/utils/request.ts` dispatches two custom `window` events for stateful modules and persistent connections:

- `ACT_TENANT_CHANGE_EVENT` (`'gak:act-tenant-changed'`): Fired by `setActTenantId()` / `clearActTenantId()` so tenant-scoped caches or widgets can reset.
- `AUTH_SESSION_CLEARED_EVENT` (`'gak:auth-session-cleared'`): Fired by `clearTokens()` so modules such as the SIP WebPhone store can gracefully unregister and clear cached credentials.

## Extended Request Config Options

`src/utils/request.ts` augments `AxiosRequestConfig` via `declare module 'axios'` and pairs cleanly with standard `AbortSignal`:

| Option | Type | When to Use |
|--------|------|-------------|
| `silent` | `boolean` | Suppresses both `message.error` toasts **and** `NProgress`. Required for `⌘K` `CommandPalette` searches, `useUserNameMap()`, optional dashboard widgets, and background polling |
| `skipAuthRefresh` | `boolean` | Bypasses automatic 401 refresh and login redirect. Used by login and TOTP second-factor calls that surface credential rejections inline inside the form |
| `signal` | `AbortSignal` | Cancels stale in-flight requests when search input changes or components unmount |

```ts
// Typical pattern for ⌘K entity search or cancellable background lookups
const controller = new AbortController()
const res = await request.get<unknown, PageResponse<SystemUser>>('/api/v1/users', {
  params: { keyword, page: 1, page_size: 5 },
  silent: true,
  signal: controller.signal,
})
```

## Response Envelope Unwrapping

Backend services return `{ code, message, data }`:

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

- `code === 200`: Returns `body.data` directly so callers receive the domain payload.
- `code !== 200` or non-401 HTTP errors: Automatically displays `message.error` (unless `silent: true`) and rejects—callers do not need boilerplate `try/catch` toast handlers.
- Non-envelope payloads (`Blob` downloads, raw OpenAPI JSON): Passed through untouched when `'code' in body` is false.

## Cross-Tab 401 Token Refresh Coordination

Because the backend enforces **Refresh Token Rotation** (see [Security & Auth Development](/en/guide/security-dev)), concurrent refreshes across requests or tabs would trigger replay detection and invalidate the session. `src/utils/request.ts` and `src/utils/request-refresh.ts` prevent races via **in-tab single-flight + 3-tier cross-tab mutual exclusion + shared 20s deadline + atomic token snapshots**:

### 1. Atomic Token Snapshot & Legacy Migration

Token storage maintains an atomic JSON snapshot (`auth_token_pair`) alongside legacy compatibility keys (`access_token`, `refresh_token`), guarded by an in-progress write marker `auth_token_pair_pending` (`AUTH_TOKEN_PAIR_PENDING_TTL_MS = 5_000`):

- **`setTokens(access, refresh)`**: Writes `auth_token_pair_pending` -> writes legacy keys -> commits `auth_token_pair` -> clears pending marker in `finally` -> broadcasts change.
- **`clearTokens()`**: Commits an empty `{ access: '', refresh: '' }` snapshot *before* removing legacy keys so concurrent readers stop using the session immediately.
- **Legacy migration (`readStoredTokenPair`)**: If an older page updated only the two legacy keys and no write is active (`!hasActiveTokenPairWrite()`), the reader migrates the stable legacy pair into `auth_token_pair`.

### 2. Three-Tier Cross-Tab Lock Strategy (Shared 20s Deadline)

On HTTP 401 (when `!originalRequest._retry && !originalRequest.skipAuthRefresh`), `refreshTokenPair(previous)` executes:

1. **Fast-path & in-tab single-flight**: Returns immediately if another tab already rotated the pair; deduplicates concurrent 401s for the same pair via `refreshInFlight` (and never leaks an older login's refresh result to a newer login).
2. **Tier 1 — W3C Web Locks (3-argument API)**:
   - Calls `navigator.locks.request('go-admin-kit-auth-refresh', { ifAvailable: true }, callback)`.
   - **W3C spec compliance**: Because `ifAvailable: true` and `signal` are mutually exclusive in the Web Locks spec (passing both rejects with `NotSupportedError`), the coordinator passes `{ ifAvailable: true }` alone and bounds non-settling locks via `Promise.race` against the shared **20s deadline** (`AUTH_REFRESH_WAIT_MS = 20_000`).
   - Once acquired, re-reads storage and posts `/api/v1/refresh` with timeout capped by `min(15_000, remaining)`.
3. **Tier 2 — IndexedDB Lease (`go-admin-kit-auth`)**:
   - Falls back to an IndexedDB `readwrite` transaction on database `go-admin-kit-auth` (object store `leases`, `AUTH_REFRESH_LOCK_TTL_MS = 20_000`) when Web Locks is unavailable or errors, atomically checking expiry and claiming `{ owner: tabID, expiresAt }`.
4. **Tier 3 — `localStorage` Lease Fallback**:
   - When IndexedDB is unsupported, acquires `go-admin-kit-auth-refresh-lock` with a random `nonce`, waits `25ms` (`AUTH_REFRESH_LEASE_CONFIRM_MS = 25`) to confirm ownership against simultaneous writers, and gives losing contenders a `1.5s` recovery window (`AUTH_REFRESH_RECOVERY_WAIT_MS = 1_500`) on 401 to pick up the winning tab's published pair.
5. **Broadcast Wakeup & Replay**:
   - Waiting tabs subscribe to **`BroadcastChannel('go-admin-kit-auth')`**, **`window` `storage`** events (`auth_tokens_changed`, `auth_token_pair`, `refresh_token`), and a **100ms fallback poller**, then replay the original request with the new `Authorization: Bearer` header (`_retry = true`).
   - On terminal failure or missing refresh token, `redirectToLogin()` runs once, clearing tokens and `act_tenant_id` and redirecting to `/m/login` (mobile) or `/login` (desktop).

### 3. Reusing Refresh Outside Axios: `refreshAccessToken()`

Non-Axios callers such as SSE `fetch` streams (`src/utils/sse.ts`) call `refreshAccessToken(previousAccessToken)` on 401 to share the exact same cross-tab refresh coordinator.

## Conventions

### Prefer Generated OpenAPI Types (`src/api/generated/schema.d.ts`)

Run `npm run api:types` (`node ../scripts/generate-openapi-types.mjs`) to regenerate `src/api/generated/schema.d.ts` from backend OpenAPI contracts, and consume schemas via the `Schema<T>` helper in `src/api/generated/index.ts` instead of duplicating entity interfaces by hand (example from `src/api/system/webhook.ts`):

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

Key conventions:
- **Generic arguments**: Always pass `unknown` first and the unwrapped `data` type second (`request.get<unknown, ReturnType>`).
- **Forward `silent` and `signal`**: Read endpoints invoked by `CommandPalette`, typeahead selects, or background refreshers should accept an optional `{ silent?: boolean; signal?: AbortSignal }` config parameter.
- **Shared types**: Pagination (`PageRequest`, `PageResponse<T>`) and common entities live in `src/types/index.ts`.

## Feedback Bridge (`@/utils/feedback`)

Never call Ant Design's static `message.error` or `Modal.confirm` directly—they mount outside `ConfigProvider` and ignore dark/light themes and locale context. Import `message`, `notification`, and `modal` from `@/utils/feedback` (wired via `<FeedbackBridge />` inside `<AntApp>`):

```ts
import { message, modal, notification } from '@/utils/feedback'

message.success(t('已保存'))
modal.confirm({ title: t('确认删除？'), onOk: handleDelete })
```
