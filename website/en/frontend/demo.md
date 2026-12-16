---
title: Demo Mode (Zero-Backend Live Preview)
description: "GopherForge v2.3.0 zero-backend Demo architecture: 15 modular mock files covering 648 endpoints, synced menus, same-origin fetch hook for OpenAPI docs, regex collision hygiene, and 114-route + 9-shard E2E verification."
---

# Demo Mode (Zero-Backend Live Preview)

The [live Demo](https://superiorchuo.github.io/gopherforge/) is built from the exact same frontend codebase using `VITE_DEMO=1` with **zero backend servers**. As of `v2.3.0`, `src/demo/` is organized into **15 domain modules** covering **648 endpoints**, intercepting both Axios requests and same-origin `/api/v1/*` `window.fetch` calls (powering `/system/api-docs` OpenAPI browsing and live "Try it out"). Any username/password signs in, and mutations live purely in memory until page reload.

## Build & Zero-Overhead Tree Shaking

```bash
cd microservices/web

# Production demo build for GitHub Pages subpath (/gopherforge/)
VITE_DEMO=1 VITE_BASE=/gopherforge/ npm run build
node scripts/prerender-spa.mjs

# Local root-path build & preview
VITE_DEMO=1 npm run build && npm run preview
```

- **Zero production bundle impact**: `src/main.tsx` guards `const { installDemoAdapter } = await import('./demo')` behind `if (import.meta.env.VITE_DEMO === '1')`. Standard builds statically eliminate the branch and emit zero demo mock code.
- **Visible demo indicator**: `src/App.tsx` renders a floating translated badge (`Demo Mode · Mock Data · Any account works`) whenever `VITE_DEMO === '1'`.
- **Subpath prerendering**: The GitHub Pages pipeline runs `scripts/prerender-spa.mjs` alongside `VITE_BASE=/gopherforge/` so direct deep links resolve cleanly with the [subpath-safe PWA](/en/frontend/mobile-pwa).

## 15-Module Architecture (`src/demo/`, 648 Endpoints)

| Module File | Registered Endpoints | Scope & Mock Data |
|-------------|---------------------:|-------------------|
| `types.ts` | 0 | Shared utilities: `DemoError`, `unsupported()`, `nextID()`, `now()`, `daysAgo()`, `hoursAgo()`, `paged()`, `makeCsvBlob()`, `makeSilentWavBlob()`, `DemoRoute` |
| `menus.ts` | 0 | `menuRows` synced **100%** with `src/layouts/menu-defs.tsx` (`MENU_DEFS`) and Go `menu_seed.go` across all 10 top-level sidebar groups; automatically collects every `permission` into `demoUser` |
| `state.ts` | 0 | Shared in-memory mutable stores across domains (users, roles, tenants, departments, tickets, etc.) |
| `openapi.ts` | 0 | `demoOpenApiSpec` (OpenAPI `3.1.0`, version `2.3.0`, 13 platform tags) |
| `auth.ts` | 68 | Login/captcha, TOTP, Passkey/WebAuthn, OAuth2 & RFC 8628 device auth, enterprise SSO, profile & forced password change |
| `system.ts` | 166 | Users, roles, permissions & trace diagnostics, menus, org chart, posts, tenants & packages, dicts, settings & snapshots, audit hash chain, security events, webhooks, edge TLS certs, codegen |
| `files.ts` | 18 | File listing, storage quota metrics, chunked upload simulation, downloads |
| `monitor.ts` | 52 | Server/MySQL/Redis telemetry, scheduled jobs & runs, alert rules/events, gateway topology & policies |
| `bpm.ts` | 34 | Workflow definitions, dynamic form start, todo/done/cc tasks, timelines, add-sign/transfer/delegation |
| `ticket.ts` | 33 | Tickets & Kanban, templates, SLA policies, routing rules, AI copilot summaries, macros, CSAT & analytics |
| `ai.ts` | 79 | AI Assistant conversations, RAG knowledge base, model providers, usage reports, quotas, Agent Kernel definitions/runs/events |
| `im.ts` | 55 | Agent desk, embeddable sites, skill groups, stats, KB misses, low ratings, sensitive words, AI auto-QA |
| `cc.ts` | 116 | Agent workbench, CDRs, FreeSWITCH console, extensions, silent WAV recordings/voicemail/prompts, SIP trunks, IVR, queues, campaigns, reports, billing, QC |
| `notify.ts` | 26 | Inbox messages, unread counters, notification templates, outbox, preferences |
| `index.ts` | 1 | Aggregates `demoRoutes` (+ `GET /api/v1/openapi.json`), installs Axios adapter and same-origin `window.fetch` hook |
| **Total** | **648** | Zero real backend traffic across desktop and `/m` mobile routes |

## Dual Interception Architecture (`src/demo/index.ts`)

`installDemoAdapter()` wires two interceptors into the shared `dispatchDemoRequest()` router:

1. **Axios custom adapter (`request.defaults.adapter`)**:
   - Merges URL query params with `config.params` into `URLSearchParams` and simulates a light `25–60ms` network delay so loading states stay visible during QA.
   - Matches `[method, RegExp, handler]` sequentially: passes `Blob` responses (CSV exports, silent WAV audio) and `/api/v1/openapi.json` through with `raw: true`; converts `DemoError(code, msg)` into standard error envelopes; wraps normal values as `{ code: 200, message: 'success', data }`.
   - **Safe fallback**: Unmatched `GET` endpoints return `{ list: [], total: 0 }`; unmatched writes return `400` with a polite demo-mode message.
2. **Same-origin `/api/v1/*` `window.fetch` hook (`installDemoFetchHook()`)**:
   - Intercepts only requests where `parsed.origin === window.location.origin && parsed.pathname.startsWith('/api/v1/')` (static assets and cross-origin URLs pass through to `nativeFetch`).
   - Feeds `/system/api-docs` with `demoOpenApiSpec` and lets visitors execute "Try it out" requests in-browser without triggering any backend calls.

## Adding a New Endpoint Mock (Without Breaking Existing Routes)

### 1. Register the Sidebar Menu Row (`src/demo/menus.ts`)

After registering the real route in `src/router/index.tsx` and `src/layouts/menu-defs.tsx`, add the matching entry to `menuRows` in `src/demo/menus.ts`:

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

Its `permission` string is collected automatically into `demoUser.permissions`, enabling `usePermission().hasPerm(...)` controls.

### 2. Add Route Handlers to the Owning Domain Module

Append handlers to the matching file (e.g., `src/demo/system.ts` or `src/demo/monitor.ts`):

```ts
// Static subpaths first, anchored with ^...$, explicit (\d+) for numeric IDs
export const exampleRoutes: DemoRoute[] = [
  // ✅ Place static subpaths BEFORE parameterized item routes!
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
  // ✅ Use (\d+) for integer IDs rather than greedy (.+) or overly broad ([^/]+)
  ['put', /^\/api\/v1\/webhooks\/(\d+)$/, (m, body) => updateItem(Number(m[1]), body)],
  ['delete', /^\/api\/v1\/webhooks\/(\d+)$/, (m) => {
    removeItem(Number(m[1]))
    return null
  }],
]
```

### 3. Three Pitfalls to Avoid

1. **Greedy regex collisions**: `dispatchDemoRequest()` stops at the first matching entry. Always register static action subpaths (`/api/v1/logs/audit/verify-chain`, `/api/v1/webhooks/verify-signature`, `/api/v1/files/stats`) **before** parameterized routes like `/api/v1/<resource>/([^/]+)`, anchor every regex with `^...$`, and prefer `(\d+)` over `(.+)` for integer IDs.
2. **Non-list response shapes**: The default `GET` fallback returns `{ list: [], total: 0 }`. Endpoints returning custom shapes (such as audit logs `{ items, pagination, facets }`, overview objects, or bare arrays) must have explicit mocks to prevent render-time `TypeError`.
3. **Subpath-safe links in mock data**: Ensure pages navigate mock links via React Router `useNavigate()` or `withBaseUrl()` so links never escape `/gopherforge/` (see [Page Development](/en/frontend/page-dev)).

## Automated Verification (114 Routes + 9 i18n Shards)

After editing `src/demo/` or adding a route, run the full demo Playwright suite:

```bash
cd microservices/web

npm run lint
npm run lint:i18n
npm run test:demo
```

`npm run test:demo` builds with `VITE_DEMO=1 VITE_BASE=/gopherforge/`, runs `scripts/prerender-spa.mjs`, previews locally, and verifies all three specs:

- **`demo-e2e/entry.spec.ts`**: Subpath login under `/gopherforge/`, guard redirect without double base prefix, and subpath-safe cross-module links.
- **`demo-e2e/demo-routes.spec.ts`**: Visits all **114 concrete routes** (desktop routes + 27 authenticated `/m/*` mobile routes + 8 public auth/result routes), asserting **0 `pageerror`, 0 `ErrorBoundary`, and 0 leaked HTTP/WebSocket backend requests**, plus content assertions for OpenAPI, Audit Chain, Org Chart, Edge Certs, and AI/IM/CC views.
- **`demo-e2e/en-locale.spec.ts`**: Confirms `zh` loads 0 English shards and toggling to `en` loads all 9 `en/*.json` shards on demand with zero CJK chrome leaks.
