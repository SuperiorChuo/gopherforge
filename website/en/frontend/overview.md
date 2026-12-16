---
title: Frontend Overview
description: Tech stack, directory structure, build and quality commands, and handbook navigation for the GopherForge frontend SPA.
---

# Frontend Overview

GopherForge's frontend is a **single-page application** (SPA) talking to the 12 Go API services through the Traefik gateway. This handbook covers the complete frontend stack: architecture, request layer, routing & permissions, page playbook, route-sharded i18n, mobile `/m` & PWA, state, theming & motion craft, testing & React Compiler, and zero-backend demo mode. Backend modules live under [Modules](/en/modules/auth).

## Tech Stack

| Layer | Choice | Notes |
|-------|--------|-------|
| Framework | **React 19** + TypeScript 7 | Function components + Hooks, **React Compiler 1.0** auto-memoization in production builds |
| Build | **Vite 8** + Tailwind CSS 4 | `@` alias → `src/`, LightningCSS Safari prefixes, route-level code splitting, level-9 gzip precompression |
| UI | **Ant Design 6** + Dinggao / Liquid Glass | `ConfigProvider` dual themes + persistent CSS-in-JS cache, WebGL2 Liquid Glass on mobile |
| i18n | **i18next 26** + react-i18next 17 | Message-as-key (0 kB Chinese dictionary) + 9 on-demand English domain shards |
| State | **Redux Toolkit 2** + react-redux | Global shared state only (auth); tables & local state use `useTableQuery` / `useState` |
| Routing | **react-router-dom 7** | Static route table + `lazyLoad()` fetching page JS, CSS, and English shards in parallel |
| Lint & Tests | **oxlint** + Node Test + Playwright | `npm run lint` (0 warnings across 505 files), `npm run lint:i18n`, 78 Node unit tests & multi-layer E2E |

## Directory Layout (`microservices/web/src/`)

| Directory | Responsibility |
|-----------|----------------|
| `api/` | Per-module API wrappers (`auth.ts`, `bpm/`, `monitor/`, `system/`, …) plus generated OpenAPI types in `api/generated/schema.d.ts` |
| `components/` | Shared primitives (`common/`, `canvas/`, `bpm/`, `ticket/`, `cc/`, `monitor/`, `dinggao/`, `liquid-glass/`) |
| `demo/` | Demo-mode (`VITE_DEMO=1`) 15-module, 648-endpoint mock adapter; statically eliminated from normal builds |
| `hooks/` | Custom hooks (`useTableQuery`, `useUserNameMap`, `usePermission`, `useUrlParams`, `useCrudModal`, typed store hooks) |
| `i18n/` | `init.ts` on-demand shard loader, `LocaleContext.ts`, and 9 English shards under `en/*.json` |
| `layouts/` | `MainLayout`: sidebar, header, theme/locale toggle, route tabs, route guard, and `menu-defs.tsx` |
| `pages/` | Core pages (`dashboard`, `login`, `system`, `monitor`, `oauth`, `profile`, `mobile` (`/m/*`), `result`) and horizontal engines (`ai`, `bpm`, `cc`, `im`, `ticket`) |
| `router/` | Static route table `index.tsx`, `lazyLoad.tsx`, and route↔permission map `route-permissions.ts` |
| `store/` | Redux Toolkit store and slices (`slices/authSlice.ts`) |
| `styles/` | `tokens.css`, `theme-light.css`, `auth-pages.css`, and lazy per-route stylesheets under `routes/` |
| `theme/` | `ThemeContext.ts` (dark/light) and `persistentStyleCache.ts` preventing Stylis recompile on route switch |
| `types/` | Global TS types (`PageRequest`, `PageResponse`, `ApiResponse`, entity models) |
| `utils/` | `request.ts` (Axios + cross-tab 401 refresh), `feedback.ts`, `baseUrl.ts`, `ccSocket.ts`, `sse.ts`, etc. |
| `App.tsx` | App composition: Store → Theme → Locale → Persistent Style Cache → ConfigProvider → Router |
| `main.tsx` | Entry: i18n bootstrap, demo-mode gate, and `createRoot` |

## Build & Verification Commands

```bash
cd microservices/web

npm run dev              # local dev (Vite HMR, port 5174 by default)
npm run dev:lan          # LAN access (--host 0.0.0.0 --port 13200)
npm run build            # required before commit: tsc -b + vite build (React Compiler + gzip precompression)
npm run lint             # oxlint (0 errors & 0 warnings)
npm run lint:i18n        # full-tree i18n zero-leak / zero-orphan / shard placement gate
npm test                 # 78 native Node unit tests
npm run test:demo        # 114-route + 9-shard zero-backend Playwright verification
npm run preview          # preview built dist/
```

- `vite.config.ts`: `base` comes from `VITE_BASE` (`/gopherforge/` for GitHub Pages subpath deployments); `@` alias; builds split lazy route chunks and group stable `react-vendor`, map GeoJSON (`geo-data`), `sip.js` (`sip`), and AntD icons (`icons`) for optimal long-term caching.
- Demo build: `VITE_DEMO=1 VITE_BASE=/gopherforge/ npm run build` (see [Demo Mode](/en/frontend/demo)).

## How It Talks to the Backend

1. **Single entry**: All `/api/v1/*` requests hit the Traefik gateway, which routes by path prefix (see [Architecture](/en/guide/architecture)).
2. **Envelope**: Every response is `{ code, message, data }`; the Axios interceptor unwraps it to `data` and surfaces errors automatically on `code !== 200`—business code never sees `code` (see [Request Layer](/en/frontend/request#conventions)).
3. **Pagination**: Request `{ page, page_size }`, response `data` is `{ list, total, page, page_size }`.
4. **OpenAPI contract types**: Run `npm run api:types` to generate `src/api/generated/schema.d.ts` and import via `Schema<'...'>` (see [Request Layer · conventions](/en/frontend/request#conventions)).
5. **Menus & permissions from the backend**: The sidebar menu comes from `/user/menus` (RBAC-filtered); button-level gating uses `usePermission` (see [Routing & Permissions](/en/frontend/routing)).

## Handbook Navigation

- Core mechanics: [Request Layer & API](/en/frontend/request) · [Routing & Permissions](/en/frontend/routing) · [State Management](/en/frontend/state)
- Engineering playbooks: [Page Development](/en/frontend/page-dev) · [i18n & Route Shards](/en/frontend/i18n) · [Theme, Tokens & Motion Craft](/en/frontend/theme)
- Specialized areas: [Mobile `/m` & PWA](/en/frontend/mobile-pwa) · [Testing, Linting & React Compiler](/en/frontend/testing) · [Demo Mode](/en/frontend/demo)
