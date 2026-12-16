---
title: Frontend Testing, Linting & React Compiler
description: GopherForge frontend static quality gates (oxlint, lint:i18n, tsc), production-only React Compiler setup, and the five-layer frontend test pyramid from Node unit tests to full-stack gateway E2E.
---

# Frontend Testing, Linting & React Compiler

The GopherForge frontend combines **zero-warning static checks**, **production-only React Compiler auto-memoization**, and a **five-layer test pyramid**. Fast feedback runs on Oxc/oxlint and native Node tests, complex UI races and offline subpath behavior run against zero-backend Playwright fixtures, and end-to-end auth and workflows run against the live Traefik gateway stack. For backend testing and OpenAPI contract checks, see [Testing & Contract Guards](/en/guide/testing-contracts).

## Static Quality Gates (Required Before Commit)

Run all three commands from `microservices/web/`; every gate must finish with **0 errors and 0 warnings**:

```bash
cd microservices/web

npm run lint            # oxlint: 505 files / 116 rules (~1s), must report 0 errors & 0 warnings
npm run lint:i18n       # scripts/i18n/check.mjs: 257 .tsx + 6 metadata .ts files, 0 leaks / 0 orphans
npx tsc -b --noEmit     # TypeScript 7.0 project-reference type check (also run by npm run build)
```

### `oxlint` Rules & Zero-Bailout Discipline (`.oxlintrc.json`)

```json
{
  "plugins": ["react", "typescript", "oxc"],
  "rules": {
    "react/rules-of-hooks": "error",
    "react/only-export-components": ["warn", { "allowConstantExport": true }],
    "react/globals": "error",
    "react/refs": "error",
    "react-hooks/exhaustive-deps": "error"
  }
}
```

Follow these rules in application code—**never disable lint rules with inline suppression hacks**:

1. **Zero `set-state-in-effect` or purity bailouts**: Compute derived values during render instead of syncing state inside `useEffect` (or use React's render-time previous-prop comparison pattern as in `CommandPalette.tsx`). Never read or mutate `ref.current` during render so React Compiler compiles components without bailing out.
2. **Fast Refresh export hygiene (`react/only-export-components`)**: Keep `.tsx` files focused on React components (plus constants/types). Extract pure parsers, search helpers, and builders into sibling `.ts` files (such as `AiCodeBlock.tsx` + `aiPreviewUtils.ts` and `CommandPalette.tsx` + `commandPaletteSearch.ts`). This also allows Node unit tests to import business logic directly without DOM mocks.
3. **Single narrow override**: `.oxlintrc.json` scopes its only `overrides` entry to the verbatim third-party MIT WebGL2 engine in `src/components/liquid-glass/**`. Application directories must remain rule-clean.

## Production-Only React Compiler (`vite.config.ts`)

The build integrates **`babel-plugin-react-compiler@1.0.0`** via `@rolldown/plugin-babel` and `@vitejs/plugin-react`'s `reactCompilerPreset()`, automatically memoizing production components and hooks without manual `useMemo`/`useCallback` boilerplate.

### Why `buildOnly(...)` Scopes It to `vite build`

```ts
// microservices/web/vite.config.ts
async function buildOnly(option: PluginOption): Promise<Awaited<PluginOption>> {
  const resolved = await option
  if (!resolved) return resolved
  if (Array.isArray(resolved)) return Promise.all(resolved.map(buildOnly))
  return Object.assign(resolved, { apply: 'build' as const })
}

export default defineConfig({
  plugins: [
    tailwindcss(),
    react(),
    // React Compiler auto-memoization: production build only, parallel workers, non-React dirs excluded
    buildOnly(
      babel({
        parallel: true,
        exclude: [/[\\/]node_modules[\\/]/, /[\\/]src[\\/](?:api|demo|types|store)[\\/]/],
        presets: [reactCompilerPreset()],
      }),
    ),
    precompressStaticAssets(),
  ],
})
```

This design solves three engineering constraints:

1. **Preserves object-shaped Vite config**: `vite.agent.config.ts` spreads `vite.config.ts`'s default export (`{ ...app }`), so the config cannot become a function (`({ command }) => ...`). `buildOnly()` resolves both `Promise<Plugin>` and plugin arrays and stamps `apply: 'build'` onto each plugin.
2. **Instant Oxc dev & component-test startup**: `npm run dev` and `npm run test:agent-components` run purely on Vite 8 + Oxc without Babel workers contending with dependency pre-bundling.
3. **Controlled production build times & zero runtime gzip CPU**: `parallel: true` and directory exclusions (`node_modules`, `src/{api,demo,types,store}`) keep compile time tight, while companion `precompressStaticAssets()` writes level-9 `.gz` siblings for nginx `gzip_static on` (intentionally skipping `.html` and `version.json` so `40-runtime-config.sh` can inject runtime config on container startup).

## Five-Layer Frontend Test Pyramid

| Layer | Exact Command | Scope | Backend Needed | What It Verifies |
|-------|---------------|-------|:--------------:|------------------|
| **1. Node Unit Tests** | `npm test` | **78 tests** (17 files, ~0.5s) | No | Cross-tab token refresh locks, ⌘K search & pinyin, 9-shard i18n loading, subpath PWA/SW, table SWR queries, AI preview CSP, WebAuthn/Passkey, SIP WebPhone, canvas layouts, motion math |
| **2. Account Bootstrap & Forced Password E2E** | `GAK_ACCOUNT_PREVIEW=1 npm run test:account` | **43 tests** (3 files) | No (HTTP fixtures) | First-login forced password change, desktop & mobile password byte/complexity policy, `AccountBootstrap` stale-response race protection, profile TOTP status |
| **3. Agent Browser Component E2E** | `npm run test:agent-components` | **18 tests** (2 files × desktop/mobile) | No (zero-proxy fixtures) | Rapid Agent detail switching cancellation, event tail append & cursor-preserving retry, browser-level blocking of undeclared writes and external requests |
| **4. Demo Full-Route + EN-Locale E2E** | `npm run test:demo` | **9 suites** (3 files, **114 routes**) | No (`VITE_DEMO=1`) | `/gopherforge/` subpath login & deep links, all desktop/mobile/public routes with 0 errors, on-demand loading of all 9 `en/` shards with 0 CJK chrome leaks |
| **5. Full-Stack Gateway E2E** | `npm run test:e2e` | **454 gateway tests** (31 files; **472 total** with the 18 Agent component specs) | Yes (`:8000` stack) | Live gateway token refresh, 2FA TOTP full lifecycle, full-stack English smoke, AI/BPM/CC/IM/Ticket flows, table geometry/clip/overflow/mobile scans |

> [!NOTE]
> `npm run test:components` (`playwright.components.config.ts`, port `4179`) runs additional non-Agent browser component suites against explicit network fixtures.

### Layer 1: Native Node Unit Tests (`npm test`)

Runs `node --test --experimental-strip-types scripts/*.test.mjs`, importing `.ts` modules directly with zero test-runner build overhead:

- `scripts/request-refresh.test.mjs`: Web Locks, IndexedDB, and `localStorage` lease coordination, single-flight dedup, and legacy key migration.
- `scripts/command-palette.test.mjs`: 7-entity permission gating, pinyin initials, deduplication, debounce, and `AbortSignal` cancellation.
- `scripts/i18n-shards.test.mjs`: `domainsForPath()` route mapping, 0 kB `zh` mode, on-demand `en` shard merging, and the `en/core.json <= 55 KiB` budget invariant.
- `scripts/web-demo-subpath-pwa.test.mjs`: `withBaseUrl()`, `manifest.webmanifest` relative URLs, VM-sandboxed verification of `public/sw.js` (60-entry FIFO, bypass list, HTML-only shell caching), and static check against hardcoded root-relative cross-module links.
- `scripts/table-query.test.mjs`, `scripts/ai-preview-utils.test.mjs`, `scripts/auth-password-state.test.mjs`, `scripts/password-policy.test.mjs`, `scripts/webauthn.test.mjs`, `scripts/webphone-store.test.mjs`, `scripts/canvas-layouts.test.mjs`, `scripts/dinggao-motion.test.mjs`, `scripts/route-permissions.test.mjs`, `scripts/gateway-dashboard.test.mjs`, and 3 Agent helper suites.

### Layer 2: Account Bootstrap & Forced Password E2E (`test:account`)

```bash
# Build production dist first, then run all 43 account security tests in preview mode
npm run build
GAK_ACCOUNT_PREVIEW=1 npm run test:account
```

`playwright.password.config.ts` serves `dist/` on `127.0.0.1:14283` (service workers blocked, 3 parallel workers) and runs `e2e/account-bootstrap.spec.ts`, `e2e/forced-password.spec.ts`, and `component-e2e/profile-totp-status.spec.ts` across both desktop and `/m` mobile routes.

### Layer 3: Agent Browser Component E2E (`test:agent-components`)

```bash
npm run test:agent-components
```

Type-checks the isolated fixture project via `tsc -p tsconfig.agent.json`, boots `vite.agent.config.ts` (`proxy: {}`, `hmr: false`, `VITE_DEMO=0` so unhandled API requests never leak to a local gateway), and runs **18 tests** (`component-e2e/agent-detail-race.spec.ts` and `e2e/agent-events.component.spec.ts`) across **`chromium-desktop` (1280×900)** and **`chromium-mobile` (390×844)**. Custom `e2e/agent-components.reporter.ts` verifies that all 18 required cases pass.

### Layer 4: Demo Full-Route & EN-Locale E2E (`test:demo`)

```bash
npm run test:demo
```

`playwright.demo.config.ts` builds with `VITE_DEMO=1 VITE_BASE=/gopherforge/`, runs `node scripts/prerender-spa.mjs`, previews on `127.0.0.1:4177/gopherforge/`, and executes all 3 specs under `demo-e2e/`:

- **`demo-e2e/entry.spec.ts`**: Verifies subpath login, guard redirects without double-prefixing `/gopherforge/`, and subpath-safe cross-module links.
- **`demo-e2e/demo-routes.spec.ts`**: Auto-discovers **114 concrete routes** via `e2e/routes.ts` (desktop routes + 27 authenticated `/m/*` mobile routes + 8 public auth/result routes), asserting zero `pageerror`, zero `ErrorBoundary`, zero leaked backend HTTP/WebSocket traffic, and realistic mock rendering across flagship pages (OpenAPI, Audit Chain, Org Chart, Edge Certs, AI/IM/CC).
- **`demo-e2e/en-locale.spec.ts`**: Verifies `zh` loads **0 English shards**, and toggling to `en` loads all 9 `en/*.json` shards on demand across 10 core routes with zero visible CJK chrome leaks.

### Layer 5: Full-Stack Gateway E2E (`test:e2e`)

Bring up the full Docker Compose stack on `:8000` (see [Local Development](/en/guide/local-dev)), then run:

```bash
# Install Chromium browser binaries (first time)
npm run test:e2e:install

# Run the full gateway suite (e2e/global-setup.ts logs in and writes storageState)
E2E_BASE_URL=http://127.0.0.1:8000 npm run test:e2e

# Run targeted flows such as full-stack English smoke or 2FA TOTP lifecycle
E2E_BASE_URL=http://127.0.0.1:8000 npx playwright test e2e/en-locale-smoke.spec.ts e2e/totp-flow.spec.ts
```

Key full-stack coverage includes:
- Security & i18n: `en-locale-smoke.spec.ts`, `totp-flow.spec.ts`, `auth-refresh.spec.ts`, `login.spec.ts`, `login-feedback.spec.ts`.
- Horizontal engine flows: `ai-studio-flow.spec.ts`, `bpm-upgrade-flow.spec.ts`, `cc-upgrade-flow.spec.ts`, `im-desk-flow.spec.ts`, `ticket-upgrade-flow.spec.ts`, `notify-monitor-upgrade.spec.ts`, `codegen.spec.ts`, `agent-events.spec.ts`.
- Visual & geometry scans: `layout-scan.spec.ts`, `mobile-scan.spec.ts`, `table-geo.spec.ts`, `clip-scan.spec.ts`, `hoverflow.spec.ts`, `fixed-scan.spec.ts`.
