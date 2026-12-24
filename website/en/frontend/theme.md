---
title: Theme, Visual Tokens & Motion Craft
description: GopherForge dual-theme engineering (Ant Design v6 tokens + PersistentStyleCache), WCAG 2.1 AA contrast standards, Tailwind v4 + LightningCSS, Dinggao direct-import rules, WebGL2 Liquid Glass engine, and battery-aware scheduling.
---

# Theme, Visual Tokens & Motion Craft

GopherForge supports a **Deep-Space Dark (default) / Crisp Blue-White Light** dual theme built on the **Blue-Violet Aurora** visual language. Preferences persist in `localStorage` (`app_theme`) with one-click switching in the top bar. For cross-console and documentation design principles, see the repository root [`DESIGN.md`](https://github.com/SuperiorChuo/gopherforge/blob/main/DESIGN.md).

## Ant Design v6 Dual Theme & Persistent Style Cache (`src/App.tsx`)

### 1. Shared CSS-Variable Scope (`cssVar: { key: 'gak' }`)

`src/App.tsx` defines `darkTheme` (`antdTheme.darkAlgorithm`) and `lightTheme` (`antdTheme.defaultAlgorithm`) sharing `cssVar: { key: 'gak' }` and `hashed: false`, paired with `<html data-theme="dark|light">` so both themes reuse component structural rules and swap only CSS variables:

```tsx
// src/App.tsx root composition
const persistentStyle = createPersistentStyleCache()

<StyleProvider cache={persistentStyle.cache}>
  <ConfigProvider
    locale={locale === 'en' && enAntdLocale ? enAntdLocale : zhCN}
    theme={mode === 'dark' ? darkTheme : lightTheme}
    renderEmpty={renderEmpty}
  >
    <AntApp>
      <FeedbackBridge />
      {/* ... */}
    </AntApp>
  </ConfigProvider>
</StyleProvider>
```

### 2. Zero Stylis Recompile on Route Switch (`createPersistentStyleCache`)

By default, `@ant-design/cssinjs` evicts component styles when their mount ref-count drops to zero during route unmount, forcing expensive `mergeToken -> stylis.compile -> head.insertBefore` cycles when returning to a page.

`src/theme/persistentStyleCache.ts` pins `style%` (theme-agnostic `var(--ant-*)` rules) and active `cssVar%` entries with `+1` ref-count on first write so route transitions never evict styles. Only explicit dark/light toggles call `persistentStyle.flushCssVars()`, purging old `cssVar%` entries and `<style data-token-hash>` tags with zero leftover rules.

### 3. View Transitions API Circular Reveal

`useThemeMode().toggle(point)` (`src/theme/ThemeContext.ts`) computes the maximum viewport corner radius (`--theme-reveal-max-radius`) from the clicked button coordinates `(x, y)`, drives a circular reveal via `document.startViewTransition`, and updates `<meta name="theme-color">` (`#edf3fb` light / `#0a0b14` dark):

- Rapid clicks call `active.skipTransition()` to prevent queued transitions.
- Falls back to an instant swap when `prefers-reduced-motion: reduce` is enabled or View Transitions is unsupported.

## WCAG 2.1 AA Contrast Standards & Surface Hierarchy

Bright dark-mode accents lose legibility on white surfaces, and muted dark captions can easily dip below 4.5:1 contrast. Tokens stay synchronized across `App.tsx`, `src/index.css`, `src/styles/theme-light.css`, and `src/pages/mobile/mobile.css`:

| Semantic Role | Dark Mode (Canvas `#0a0b14` / Card `rgba(17,19,34,0.92)`) | Light Mode (Canvas `#edf3fb` / Card `rgba(255,255,255,0.94)`) | CSS Variable |
|---------------|-----------------------------------------------------------|--------------------------------------------------------------|--------------|
| Primary accent | `#6366f1` (link `#818cf8`) | `#2563eb` | `--c-primary` |
| Success | `#34d399` | `#047857` (standard `#059669`) | `--c-success-strong` / `--c-success` |
| Warning / Gold | `#fbbf24` | `#b45309` (standard `#d97706`) | `--c-gold` / `--c-warning` |
| Error / Danger | `#f87171` | `#dc2626` (high-contrast `#b91c1c`) | `--c-error` / `--c-error-strong` |
| Primary text | `rgba(226, 232, 240, 0.88)` | `rgba(15, 23, 42, 0.88)` | `colorText` |
| Secondary text | `rgba(148, 163, 184, 0.85)` | `#334155` / `rgba(71, 85, 105, 0.9)` | `--text-secondary` |
| Tertiary / Muted KPI | `rgba(148, 163, 184, 0.82)` | `#475569` | `colorTextTertiary` / `.m-card-value.is-muted` |

### Surface Layering & GPU Memory Budget

- **Opaque Level-1 cards**: Elevation between canvas, containers, and overlays relies on luminance steps and `1px` hairline borders (zero outer dark drop shadows; `--card-shadow: inset 0 1px 0 rgba(255,255,255,0.07)`). **Never apply `backdrop-filter` to full-page cards, sidebars, or tables**, which causes GPU VRAM eviction and scroll jank.
- **Targeted overlay blur**: Reserve `backdrop-filter` strictly for small elevated overlays (`Modal`, `Drawer`, `Popover`, and auth card shells).

## Tailwind CSS v4, LightningCSS & Route-Scoped Stylesheets

- **Tailwind v4 + LightningCSS Safari prefixing**: `vite.config.ts` loads `@tailwindcss/vite` and pins LightningCSS targets so Safari 16–17 receive `-webkit-backdrop-filter` automatically:

```ts
css: {
  lightningcss: {
    // Preserve standard backdrop-filter and emit -webkit-backdrop-filter for Safari 16-17
    targets: { chrome: 111 << 16, firefox: 113 << 16, safari: 16 << 16 },
  },
}
```

- **Core vs. route-scoped CSS**:
  - `src/index.css` stays under the **500-line gate** (currently 418 lines) with dark variables, keyboard focus rings, and `tabular-nums` alignment. Light overrides live in `src/styles/theme-light.css`; layout geometry and spacing scales live in `src/styles/tokens.css` (`--shell-header-h`, `--shell-sider-w`, `--space-1..6`, `--radius-control`, `--radius-card`).
  - Domain stylesheets (`dashboard`, `monitor`, `im`, `ai`, `cc`, `ticket`, `auth`, etc.) are lazy-loaded per route through `routeStyles` in `src/router/index.tsx` so they never bloat initial CSS.
- **Offline-safe system typography**: Uses local system sans-serif and monospace stacks with `tabular-nums`, avoiding external font CDN blocking in air-gapped environments.

## Dinggao Optical Motion Components & Direct-Import Rule

`src/components/dinggao/` provides 9 Canvas 2D / spring-damped optical components powered by `motion-math.ts`:

| Component | Primary Usage | Purpose |
|-----------|---------------|---------|
| `SpecularBeamFrame` | `AuthShell`, `CommandPalette`, `SpaceResult`, AI & IM composers | Perimeter specular highlight beam along rounded frames |
| `HarmonicWaveField` | Dashboard, Profile, `SpaceResult` | Low-frequency ambient harmonic wave field |
| `PrecisionDampedDial` | `MonitorGaugeCard`, Redis/IM/CC analytics | Spring-damped precision telemetry dial |
| `FluidToggle` | User/Setting/AI/Gateway/BPM/IM/CC switches | Fluid morphing toggle switch |
| `DynamicIslandPill` | Gateway/PostgreSQL/Redis/Server monitors, CC workbench | Dynamic-island status pill |
| `AiThinkingPill` / `GyroOrb` | AI Assistant thinking state & orb | Live AI activity pulse and gyroscopic orb |
| `LiquidActionPill` / `VernierScrubber` | System settings actions, AI quotas/Agent parameter tuning | Liquid action button and precision vernier scrubber |

### Never Barrel-Import in Shell or Entry Components

Although `src/components/dinggao/index.ts` re-exports all 9 components for convenience, **shell, layout, auth, and always-loaded components (`MainLayout`, `AuthShell`, `CommandPalette`, `SpaceResult`) must import specific component files directly** so bundler chunking never pulls all 9 Canvas modules into the initial shell bundle:

```tsx
// ✅ Good: direct file import in shell / auth / ⌘K components
import SpecularBeamFrame from '@/components/dinggao/SpecularBeamFrame'
import HarmonicWaveField from '@/components/dinggao/HarmonicWaveField'

// ⚠️ Barrel import acceptable only inside already-lazy leaf pages (or prefer direct imports everywhere)
import { FluidToggle, VernierScrubber } from '@/components/dinggao'
```

## WebGL2 Liquid Glass Engine & Battery Discipline

`src/components/liquid-glass/engine.ts` runs **one shared WebGL2 context** for the entire page and copies rendered glass frames into each surface's lightweight 2D `<canvas>`, ensuring glass-rich pages never hit browser WebGL context limits (typically 8–16 contexts).

### On-Demand Rendering & Lifecycle Pausing

1. **Zero idle GPU cost**: The render loop ticks only while a spring moves, a surface is dirty, or cursor light changes. At rest it stops completely and skips redundant GPU submissions.
2. **Three mandatory pause guards (across both `dinggao/*` and `liquid-glass/*`)**:
   - **`IntersectionObserver`**: Pauses rendering when a component scrolls outside the viewport.
   - **`visibilitychange`**: Suspends animation frames whenever the tab becomes hidden.
   - **`prefers-reduced-motion: reduce`** (`usePrefersReducedMotion.ts`): Freezes every spring immediately at its target value and disables ambient loops.
3. **Graceful CSS fallback**: If WebGL2 is unavailable or context is lost, surfaces fall back automatically to plain CSS (e.g., `[data-glass-off]` on the mobile dock) without breaking interactions.

## Auth Backdrop Convention (`src/styles/auth-pages.css`)

Login, registration, password recovery, and OAuth consent pages share `--login-shell-backdrop` (`blur(20px) saturate(1.4)` dark / `blur(20px) saturate(1.5)` light) in `src/styles/auth-pages.css`:

```css
/* src/styles/auth-pages.css */
.auth-shell-card {
  --login-shell-backdrop: blur(20px) saturate(1.4);
  -webkit-backdrop-filter: var(--login-shell-backdrop);
  backdrop-filter: var(--login-shell-backdrop);
}
```

New standalone auth or consent pages should compose `AuthShell` (with `SpecularBeamFrame`) and consume `--login-shell-backdrop` rather than inventing parallel glass rules.

## Visual & Theme Review Checklist

- [ ] Both dark and light modes meet WCAG 2.1 AA contrast with zero hardcoded dark backgrounds or raw `#3b82f6` accents
- [ ] Semantic colors and layout spacing come from `index.css` / `tokens.css`; large Level-1 cards avoid `backdrop-filter`
- [ ] Shell and always-loaded components use direct `@/components/dinggao/<Component>` imports
- [ ] Any new Canvas or animated widget wires `IntersectionObserver`, `visibilitychange`, and `usePrefersReducedMotion`
- [ ] `message` / `modal` / `notification` come from `@/utils/feedback`
- [ ] Zero horizontal overflow at both `1280px` desktop and `390px` mobile viewports
