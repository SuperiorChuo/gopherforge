---
title: Mobile /m & PWA Development
description: Architecture of GopherForge's /m mobile admin console, 44px touch and anti-zoom ergonomics, WebGL2 Liquid Glass scroll optimization, Capacitor native bridge, and subpath-safe PWA.
---

# Mobile `/m` & PWA Development

GopherForge ships a dedicated mobile admin console under `/m/*` inside the same frontend repository, tailored for on-the-go approvals, ticket responses, ops alerts, security audit lookups, and read-only directory queries. It shares backend `/api/v1/*` endpoints, the Redux `auth` store, and security guards with the desktop console while isolating its shell, stylesheets, and PWA offline lifecycle.

## Architecture & Route Tree

### Isolated Shell & 27 `/m/*` Authenticated Routes

Mobile routes live under an independent `/m` branch in `src/router/index.tsx` so mobile devices never pull the desktop `MainLayout` dependency tree (`Layout`, `Menu`, `Dropdown`, etc.):

- **Dedicated login entry `/m/login`**: Reuses the desktop login page (password, captcha, TOTP, Passkey) with redirect default `/m` and skips prefetching `MainLayout`.
- **`MobileLayout` (`src/pages/mobile/MobileLayout.tsx`)**: Hosts 27 authenticated child routes (including parameterized `/m/tasks/:id` and `/m/tickets/:id` detail routes), a 4-tab floating bottom dock, and a top bar with automatic back navigation (`mobileBackPath`), translated title (`mobileTitleKey`), theme toggle, and logout.
- **Shared auth & password guards**: Renders `<AccountBootstrap key={token} />` and lazy-loaded `<RequiredPasswordChange mobile />`, ensuring forced password change and silent token refresh behave identically to desktop.

| Tab / Group | Routes | Capabilities | i18n Shards |
|-------------|--------|--------------|-------------|
| **Overview** | `/m` | Pending approvals, open tickets, unread inbox, and service health KPIs | `['mobile']` |
| **Workbench** | `/m/workbench` | 21 quick tiles organized into 5 `WORKBENCH_GROUPS` | `['mobile']` |
| **Action (Workbench)** | `/m/tasks`, `/m/tasks/:id`, `/m/bpm/start`, `/m/bpm/instances` | Pending/done approvals, detail actions, form submission, my requests | `['mobile', 'bpm']` |
| **Action (Workbench)** | `/m/tickets`, `/m/tickets/:id` | Ticket creation, claiming, replies | `['mobile', 'ticket']` |
| **Inbox / Notices** | `/m/inbox`, `/m/notices` | Inbox read/mark-read and read-only announcements | `['mobile']` / `['mobile', 'system']` |
| **Operations (Workbench)** | `/m/ops/health`, `/m/ops/alerts`, `/m/ops/jobs`, `/m/ops/online` | Service health, firing alerts, failed jobs (24h), online user force-logout | `['mobile', 'monitor']` |
| **Security (Workbench)** | `/m/security/login`, `/m/security/events`, `/m/security/operation`, `/m/security/audit` | Read-only login, security event, operation, and audit log search | `['mobile', 'system']` |
| **Directory & Catalog (Read-only)** | `/m/directory/{users,roles,depts,tenants}`, `/m/catalog/{files,dicts,templates}` | Read-only directory and file/dictionary/template lookup | `['mobile', 'system']` |
| **Me** | `/m/me`, `/m/me/password`, `/m/me/totp`, `/m/me/logins` | Password update, 2FA TOTP setup, recent sign-ins | `['mobile']` |

> [!TIP]
> Desktop-style deep links embedded in inbox items or push notifications (such as `/ticket?id=7`, `/bpm/tasks?taskId=12`, or `/monitor/alerts`) are translated to their `/m/*` counterparts by `resolveMobileDeepLink()` (`src/pages/mobile/deeplink.ts`), preventing users from jumping to desktop views or getting bounced to `/m`.

### Capacitor Native Bridge (`src/pages/mobile/native.ts`)

The same `/m` frontend can be packaged into Capacitor iOS/Android shells via `npm run cap:sync`:

- `isNativeApp()`: Detects native execution via `Capacitor.isNativePlatform()`, stamps `data-native-app="1"` on `<html>`, and skips browser Service Worker registration and PWA install prompts.
- `syncNativeStatusBar(mode)`: Keeps native status-bar foreground style and Android background color (`#0a0b14` / `#f8fafc`) synced with the active dark/light theme.
- `attachNativeAppListeners()`: Handles the Android hardware back button (via `mobileBackPath(location.pathname)` or `navigate(-1)`) and native `appUrlOpen` deep links.

## Touch Ergonomics & Mobile CSS Rules (`src/pages/mobile/mobile.css`)

Mobile styles are code-split with `MobileLayout` and never enter the desktop bundle. Key ergonomic invariants:

| Standard | Implementation | Rationale |
|----------|----------------|-----------|
| **Minimum 44px tap targets** | `.m-link-btn` and `.m-input` enforce `min-height: 44px`; `.m-tab` uses `min-height: 50px`; `.m-touch-btn.ant-btn` enforces `min-height: 42px` | Meets Apple HIG & WCAG 2.5.8 touch-target requirements |
| **16px inputs prevent iOS auto-zoom** | `.m-input` explicitly sets `font-size: 16px` | Prevents iOS Safari from auto-zooming the viewport on input focus |
| **Safe areas & dynamic viewport** | `.m-app` uses `min-height: 100dvh`, `overflow-x: clip`, and `env(safe-area-inset-top/bottom, 0px)` padding; `.m-tabbar` offsets `bottom` by safe-area inset | Fits notches, Dynamic Island, home indicators, and collapsible browser bars |
| **Single offline banner** | Desktop `<OfflineBanner />` in `src/App.tsx` suppresses itself on `/m/*` (except `/m/login`), letting `MobileLayout` render one inline offline `<Alert />` | Eliminates double stacked offline banners on mobile |
| **Pointer-gated hover states** | Hover borders apply only inside `@media (hover: hover) and (pointer: fine)`; touch feedback uses `:active { transform: scale(0.985) }` | Avoids sticky hover states after tap on touchscreens |
| **Tabular figures & reduced motion** | KPIs, timestamps, and recovery codes enable `font-variant-numeric: tabular-nums`; `@media (prefers-reduced-motion: reduce)` disables skeleton pulse and press scaling | Prevents numeric jitter and honors accessibility preferences |

## GPU Budget & Liquid Glass Craft

Mobile GPUs have tight memory bandwidth; stacking full-width CSS `backdrop-filter` over scrolling content causes double framebuffer readbacks and dropped frames. `MobileLayout` and `mobile.css` avoid this with a two-tier rendering path:

1. **WebGL2 `<GlassLens>` Dock + `data-glass-off` CSS Fallback**:
   - On mount, `MobileLayout` probes `Boolean(getGlassEngine())`.
   - **When WebGL2 is active**: `<nav data-glass-host="" className="m-tabbar isolate">` renders an opaque surface (`rgba(18, 20, 36, 0.92)` dark / `rgba(255, 255, 255, 0.92)` light) with **no full-width CSS `backdrop-filter`**, letting the shared-context `<GlassLens>` render the refractive sliding pill without double readback during scroll.
   - **When WebGL2 is unavailable or lost**: `data-glass-off=""` activates `.m-tabbar[data-glass-off]`, restoring `backdrop-filter: blur(16px) saturate(1.4)` as a graceful CSS fallback.
2. **Zero-`drawDom` top-bar pills**: Secondary top-bar controls (`GlassButton` / `GlassButtonGroup`) use `material="tinted"` + `MOBILE_GLASS_SECONDARY` (`src/pages/mobile/nav.ts`), avoiding DOM snapshot capture on scroll.
3. **Opaque sheets & forced-password cards**: `.m-force-card` and `.m-sheet-card` explicitly set `backdrop-filter: none` so scrolling and soft-keyboard transitions stay smooth.
4. **Recursive sampling exclusion**: `.m-app-glow` and `.m-tabbar` carry `data-glass-skip=""` so the refraction pass skips ambient backdrop layers.

```tsx
// Dual-mode floating bottom dock in src/pages/mobile/MobileLayout.tsx
const [glassLensActive] = useState(() => Boolean(getGlassEngine()))

<nav
  role="tablist"
  aria-label={t('功能切换')}
  data-glass-host=""
  data-glass-off={glassLensActive ? undefined : ''}
  data-glass-skip=""
  className="m-tabbar isolate"
>
  <GlassLens key={mode} value={activeTab} disabled={!glassLensActive} />
  {/* 4 role="tab" navigation buttons */}
</nav>
```

## Subpath-Safe PWA (`public/sw.js`, `pwa.ts`, `manifest.webmanifest`)

GopherForge supports both root deployments (`/`) and subpath deployments (`VITE_BASE=/gopherforge/` for GitHub Pages). Every PWA artifact avoids hardcoded root-relative URLs:

### 1. Relative-URL `public/manifest.webmanifest`

`start_url`, `scope`, `shortcuts`, and `icons` all use `./`-relative paths (with no absolute `id`) so browsers resolve them cleanly relative to `manifest.webmanifest` regardless of mount prefix:

```json
{
  "start_url": "./m",
  "scope": "./",
  "display": "standalone",
  "shortcuts": [
    { "name": "待办审批", "url": "./m/tasks" },
    { "name": "工单中心", "url": "./m/tickets" },
    { "name": "站内信", "url": "./m/inbox" }
  ],
  "icons": [
    { "src": "./icons/pwa-192.png", "sizes": "192x192", "type": "image/png", "purpose": "any" },
    { "src": "./icons/pwa-512.png", "sizes": "512x512", "type": "image/png", "purpose": "any" },
    { "src": "./icons/pwa-maskable-512.png", "sizes": "512x512", "type": "image/png", "purpose": "maskable" }
  ]
}
```

### 2. Scope-Derived Service Worker & Cache Guards (`public/sw.js`)

`registerMobileServiceWorker()` in `src/pages/mobile/pwa.ts` registers `withBaseUrl('sw.js')` with `{ scope: withBaseUrl('/') }` in production non-native environments. Inside `public/sw.js`:

- **Dynamic subpath derivation**: `resolveBasePath()` inspects `new URL(self.registration.scope).pathname` to compute `BASE_PATH` (`/` or `/gopherforge/`) and derives `SHELL_URL` (`index.html`), `ASSETS_PREFIX` (`assets/`), `ICONS_PREFIX` (`icons/`), and `PRECACHE` entries dynamically.
- **Versioned cache eviction**: Separate `gak-m-precache-v3` and `gak-m-runtime-v3` caches; `activate` deletes every cache key outside that pair and calls `self.clients.claim()`.
- **Strict bypass list (`shouldBypass`)**: Both root-relative and `BASE_PATH`-prefixed paths for `/api/`, `/uploads/`, `/im/ws`, `/runtime-config.js`, and `/version.json` bypass the Service Worker completely—API traffic, auth payloads, runtime-injected config, and version checks are never cached.
- **Bounded FIFO asset cache (60 entries)**: Hashed `/assets/*` and `/icons/*` use cache-first with `MAX_RUNTIME_ENTRIES = 60` FIFO eviction. If a missing hashed chunk triggers an SPA `text/html` fallback (`isHtmlFallback`), `sw.js` refuses to cache it.
- **HTML-only shell caching**: `req.mode === 'navigate'` uses network-first and only writes `SHELL_URL` when `res.ok && !res.redirected && contentType.includes('text/html')`, preventing 302 redirects or error JSON from corrupting the offline shell. When offline, it serves the cached shell or falls back to an inline 503 offline HTML page.

### 3. Install Prompt Flow (`pwa.ts`)

`listenForInstallPrompt()` captures `beforeinstallprompt` and dispatches `gak-pwa-ready`, causing `MobileLayout` to show a dismissible install banner (hidden when `isStandaloneDisplay()` is true or after setting `sessionStorage['gak_pwa_dismissed'] = '1'`).

## Verification

Subpath PWA behavior and mobile routes are verified automatically:

```bash
cd microservices/web

# 1. Unit tests for manifest relative URLs, sw.js subpath scope, bypass list, 60-entry FIFO, and HTML shell guards
npm test

# 2. Playwright 390×844 sweep of all /m/* routes (0 pageerror, 0 ErrorBoundary, 0 backend requests)
npm run test:demo
```

See [Frontend Testing, Linting & React Compiler](/en/frontend/testing) for the complete test pyramid and [Page Development](/en/frontend/page-dev) for subpath-safe navigation helpers.
