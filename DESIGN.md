---
version: "DESIGN.md Pro"
name: "GopherForge / Go Admin Kit Design System"
description: "Unified Blue-Violet Aurora dual-accent design system governing both the enterprise Go Admin Kit operations console (microservices/web) and the GopherForge VitePress documentation and landing site (website/). Synthesizes Vercel's light neutral ladder and 4px precision spacing, Linear's four-step dark luminance hierarchy with zero dark card drop shadows, Hugging Face's high-density operational toolbars and hairline inspector panes, and Vite/Mintlify's three-column VitePress reading architecture under a Hybrid Obsidian Aurora Glass identity."

colors:
  # Brand & Dual-Accent (Blue + Indigo/Violet)
  primary: "#4f46e5"
  primary-blue: "#2563eb"
  blue-deep: "#1d4ed8"
  aurora-sky: "#0ea5e9"
  cyan-light: "#0e7490"
  cyan-bright: "#22d3ee"
  primary-indigo: "#6366f1"
  indigo-anchor: "#4338ca"
  aurora-violet: "#7c3aed"
  indigo-bright: "#a5b4fc"
  indigo-soft: "#818cf8"
  violet-soft: "#c4b5fd"
  on-primary: "#ffffff"

  # Dark Surface Ladder (Linear-inspired, zero dark card drop shadows)
  dark-canvas: "#0a0b14"
  dark-docs-canvas: "#070812"
  dark-surface-1: "#101222"
  dark-surface-2: "#16182c"
  dark-surface-3: "#1e2138"
  dark-code: "#0b0d1c"
  dark-hairline: "#262b45"
  dark-hairline-strong: "#363d5e"

  # Light Surface Ladder (Vercel-inspired crisp cards over cool atmospheric canvas)
  light-canvas: "#edf3fb"
  light-docs-canvas: "#f6f8ff"
  light-surface: "#ffffff"
  light-surface-soft: "#f5f7ff"
  light-surface-inset: "#eef2f9"
  light-hairline: "#dbe3f2"
  light-hairline-strong: "#cbd5e1"

  # Text Hierarchy
  dark-ink: "#edf1fa"
  dark-ink-muted: "#94a3b8"
  dark-code-ink: "#e2e8f0"
  light-ink: "#0f172a"
  light-ink-muted: "#475569"
  docs-ink: "#172033"
  docs-ink-muted: "#526078"

  # Semantic Status Palette
  success-light: "#047857"
  success-dark: "#34d399"
  success-wash: "#ecfdf5"
  warning-light: "#b45309"
  warning-dark: "#fbbf24"
  warning-wash: "#fffbeb"
  error-light: "#b91c1c"
  error-dark: "#f87171"
  error-wash: "#fef2f2"
  blue-wash: "#eff6ff"
  indigo-wash: "#eef2ff"
  cyan-wash: "#ecfeff"

typography:
  hero-name:
    fontFamily: "Inter, ui-sans-serif, -apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', sans-serif"
    fontSize: 56px
    fontWeight: 600
    lineHeight: 1.08
    letterSpacing: -0.02em
  hero-tagline:
    fontFamily: "Inter, ui-sans-serif, -apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', sans-serif"
    fontSize: 32px
    fontWeight: 600
    lineHeight: 1.2
    letterSpacing: -0.02em
  docs-h1:
    fontFamily: "Inter, ui-sans-serif, -apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', sans-serif"
    fontSize: 36px
    fontWeight: 600
    lineHeight: 1.22
    letterSpacing: -0.02em
  page-title:
    fontFamily: "Inter, ui-sans-serif, -apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', sans-serif"
    fontSize: 22px
    fontWeight: 600
    lineHeight: 1.28
    letterSpacing: -0.015em
  section-title:
    fontFamily: "Inter, ui-sans-serif, -apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', sans-serif"
    fontSize: 18px
    fontWeight: 600
    lineHeight: 1.35
    letterSpacing: -0.01em
  card-title:
    fontFamily: "Inter, ui-sans-serif, -apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', sans-serif"
    fontSize: 16px
    fontWeight: 600
    lineHeight: 1.4
    letterSpacing: 0
  docs-prose:
    fontFamily: "Inter, ui-sans-serif, -apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', sans-serif"
    fontSize: 16px
    fontWeight: 400
    lineHeight: 1.75
    letterSpacing: 0
  body-ui:
    fontFamily: "Inter, ui-sans-serif, -apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', sans-serif"
    fontSize: 14px
    fontWeight: 400
    lineHeight: 1.5
    letterSpacing: 0
  body-ui-strong:
    fontFamily: "Inter, ui-sans-serif, -apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', sans-serif"
    fontSize: 14px
    fontWeight: 500
    lineHeight: 1.45
    letterSpacing: 0
  button-ui:
    fontFamily: "Inter, ui-sans-serif, -apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', sans-serif"
    fontSize: 14px
    fontWeight: 500
    lineHeight: 1.25
    letterSpacing: 0
  table-header:
    fontFamily: "Inter, ui-sans-serif, -apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', sans-serif"
    fontSize: 12px
    fontWeight: 600
    lineHeight: 1.35
    letterSpacing: 0.02em
  metric-value:
    fontFamily: "Inter, ui-sans-serif, -apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', sans-serif"
    fontSize: 28px
    fontWeight: 600
    lineHeight: 1.15
    letterSpacing: -0.015em
    fontFeature: tnum
  table-numeric:
    fontFamily: "ui-monospace, 'SF Mono', 'JetBrains Mono', Menlo, Monaco, Consolas, 'Liberation Mono', monospace"
    fontSize: 13px
    fontWeight: 400
    lineHeight: 1.45
    letterSpacing: 0
    fontFeature: tnum
  code-block:
    fontFamily: "ui-monospace, 'SF Mono', 'JetBrains Mono', Menlo, Monaco, Consolas, 'Liberation Mono', monospace"
    fontSize: 13px
    fontWeight: 400
    lineHeight: 1.65
    letterSpacing: 0
  caption:
    fontFamily: "Inter, ui-sans-serif, -apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', sans-serif"
    fontSize: 12px
    fontWeight: 400
    lineHeight: 1.4
    letterSpacing: 0
  chrome-micro:
    fontFamily: "ui-monospace, 'SF Mono', 'JetBrains Mono', Menlo, Monaco, Consolas, 'Liberation Mono', monospace"
    fontSize: 11px
    fontWeight: 500
    lineHeight: 1.35
    letterSpacing: 0.03em

rounded:
  none: 0px
  xs: 4px
  sm: 6px
  control: 8px
  card: 12px
  lg: 14px
  xl: 16px
  docs-panel: 24px
  pill: 9999px

spacing:
  space-1: 4px
  space-2: 8px
  space-3: 12px
  space-4: 16px
  space-5: 20px
  space-6: 24px
  xl: 32px
  xxl: 48px
  section: 80px

components:
  # Console Primary & Secondary Buttons
  button-primary-light:
    backgroundColor: "{colors.primary-blue}"
    textColor: "{colors.on-primary}"
    typography: "{typography.button-ui}"
    rounded: "{rounded.control}"
    padding: "0px 14px"
    height: 34px
  button-primary-light-pressed:
    backgroundColor: "{colors.blue-deep}"
    textColor: "{colors.on-primary}"
    typography: "{typography.button-ui}"
    rounded: "{rounded.control}"
    padding: "0px 14px"
    height: 34px
  button-primary-dark:
    backgroundColor: "{colors.primary}"
    textColor: "{colors.on-primary}"
    typography: "{typography.button-ui}"
    rounded: "{rounded.control}"
    padding: "0px 14px"
    height: 34px
  button-aurora-violet:
    backgroundColor: "{colors.aurora-violet}"
    textColor: "{colors.on-primary}"
    typography: "{typography.button-ui}"
    rounded: "{rounded.control}"
    padding: "0px 16px"
    height: 36px
  button-secondary-dark:
    backgroundColor: "{colors.dark-surface-2}"
    textColor: "{colors.dark-ink}"
    typography: "{typography.button-ui}"
    rounded: "{rounded.control}"
    padding: "0px 12px"
    height: 32px
  button-secondary-light:
    backgroundColor: "{colors.light-surface}"
    textColor: "{colors.light-ink}"
    typography: "{typography.button-ui}"
    rounded: "{rounded.control}"
    padding: "0px 12px"
    height: 32px

  # Console App Shell & Navigation
  console-header-dark:
    backgroundColor: "{colors.dark-canvas}"
    textColor: "{colors.dark-ink}"
    typography: "{typography.body-ui-strong}"
    rounded: "{rounded.none}"
    padding: "0px 24px"
    height: 60px
  console-header-light:
    backgroundColor: "{colors.light-surface}"
    textColor: "{colors.light-ink}"
    typography: "{typography.body-ui-strong}"
    rounded: "{rounded.none}"
    padding: "0px 24px"
    height: 60px
  console-sider-dark:
    backgroundColor: "{colors.dark-surface-1}"
    textColor: "{colors.dark-ink-muted}"
    typography: "{typography.body-ui}"
    rounded: "{rounded.none}"
    width: 224px
  console-sider-light:
    backgroundColor: "{colors.light-surface}"
    textColor: "{colors.light-ink-muted}"
    typography: "{typography.body-ui}"
    rounded: "{rounded.none}"
    width: 224px
  sider-item-active-dark:
    backgroundColor: "{colors.indigo-anchor}"
    textColor: "{colors.on-primary}"
    typography: "{typography.body-ui-strong}"
    rounded: "{rounded.control}"
    padding: "0px 12px"
    height: 36px
  sider-item-active-light:
    backgroundColor: "{colors.blue-wash}"
    textColor: "{colors.blue-deep}"
    typography: "{typography.body-ui-strong}"
    rounded: "{rounded.control}"
    padding: "0px 12px"
    height: 36px
  search-trigger-dark:
    backgroundColor: "{colors.dark-surface-2}"
    textColor: "{colors.dark-ink-muted}"
    typography: "{typography.body-ui}"
    rounded: "{rounded.control}"
    padding: "0px 12px"
    height: 32px
    width: 240px
  search-trigger-light:
    backgroundColor: "{colors.light-surface-soft}"
    textColor: "{colors.light-ink-muted}"
    typography: "{typography.body-ui}"
    rounded: "{rounded.control}"
    padding: "0px 12px"
    height: 32px
    width: 240px
  kbd-hint-dark:
    backgroundColor: "{colors.dark-surface-3}"
    textColor: "{colors.dark-ink-muted}"
    typography: "{typography.chrome-micro}"
    rounded: "{rounded.xs}"
    padding: "2px 6px"
    height: 20px

  # Console Operational CRUD, Tables & Workspaces
  list-main-card-dark:
    backgroundColor: "{colors.dark-surface-1}"
    textColor: "{colors.dark-ink}"
    typography: "{typography.body-ui}"
    rounded: "{rounded.card}"
    padding: "{spacing.space-5}"
  list-main-card-light:
    backgroundColor: "{colors.light-surface}"
    textColor: "{colors.light-ink}"
    typography: "{typography.body-ui}"
    rounded: "{rounded.card}"
    padding: "{spacing.space-5}"
  table-toolbar-header-dark:
    backgroundColor: "{colors.dark-surface-1}"
    textColor: "{colors.dark-ink}"
    typography: "{typography.section-title}"
    rounded: "{rounded.none}"
    padding: "12px 16px"
  table-toolbar-header-light:
    backgroundColor: "{colors.light-surface}"
    textColor: "{colors.light-ink}"
    typography: "{typography.section-title}"
    rounded: "{rounded.none}"
    padding: "12px 16px"
  data-table-header-dark:
    backgroundColor: "{colors.dark-surface-2}"
    textColor: "{colors.dark-ink-muted}"
    typography: "{typography.table-header}"
    rounded: "{rounded.none}"
    padding: "10px 12px"
  data-table-header-light:
    backgroundColor: "{colors.light-surface-soft}"
    textColor: "{colors.light-ink-muted}"
    typography: "{typography.table-header}"
    rounded: "{rounded.none}"
    padding: "10px 12px"
  data-table-cell-dark:
    backgroundColor: "{colors.dark-surface-1}"
    textColor: "{colors.dark-ink}"
    typography: "{typography.table-numeric}"
    rounded: "{rounded.none}"
    padding: "10px 12px"
  data-table-cell-light:
    backgroundColor: "{colors.light-surface}"
    textColor: "{colors.light-ink}"
    typography: "{typography.table-numeric}"
    rounded: "{rounded.none}"
    padding: "10px 12px"
  filter-input-dark:
    backgroundColor: "{colors.dark-surface-2}"
    textColor: "{colors.dark-ink}"
    typography: "{typography.body-ui}"
    rounded: "{rounded.sm}"
    padding: "0px 12px"
    height: 32px
  filter-input-light:
    backgroundColor: "{colors.light-surface-inset}"
    textColor: "{colors.light-ink}"
    typography: "{typography.body-ui}"
    rounded: "{rounded.sm}"
    padding: "0px 12px"
    height: 32px
  inspector-pane-dark:
    backgroundColor: "{colors.dark-surface-1}"
    textColor: "{colors.dark-ink}"
    typography: "{typography.body-ui}"
    rounded: "{rounded.none}"
    padding: "{spacing.space-4}"
    width: 300px
  inspector-pane-light:
    backgroundColor: "{colors.light-surface}"
    textColor: "{colors.light-ink}"
    typography: "{typography.body-ui}"
    rounded: "{rounded.none}"
    padding: "{spacing.space-4}"
    width: 300px
  metric-card-dark:
    backgroundColor: "{colors.dark-surface-1}"
    textColor: "{colors.dark-ink}"
    typography: "{typography.metric-value}"
    rounded: "{rounded.card}"
    padding: "{spacing.space-4} {spacing.space-5}"
  metric-card-light:
    backgroundColor: "{colors.light-surface}"
    textColor: "{colors.light-ink}"
    typography: "{typography.metric-value}"
    rounded: "{rounded.card}"
    padding: "{spacing.space-4} {spacing.space-5}"
  modal-surface-dark:
    backgroundColor: "{colors.dark-surface-3}"
    textColor: "{colors.dark-ink}"
    typography: "{typography.page-title}"
    rounded: "{rounded.lg}"
    padding: "{spacing.space-6}"
  modal-surface-light:
    backgroundColor: "{colors.light-surface}"
    textColor: "{colors.light-ink}"
    typography: "{typography.page-title}"
    rounded: "{rounded.lg}"
    padding: "{spacing.space-6}"

  # Hairline Structural Dividers
  divider-dark:
    backgroundColor: "{colors.dark-hairline}"
    height: 1px
  divider-dark-strong:
    backgroundColor: "{colors.dark-hairline-strong}"
    height: 1px
  divider-light:
    backgroundColor: "{colors.light-hairline}"
    height: 1px
  divider-light-strong:
    backgroundColor: "{colors.light-hairline-strong}"
    height: 1px

  # Semantic Status Pills & Badges
  status-pill-success-light:
    backgroundColor: "{colors.success-wash}"
    textColor: "{colors.success-light}"
    typography: "{typography.caption}"
    rounded: "{rounded.pill}"
    padding: "2px 10px"
  status-pill-success-dark:
    backgroundColor: "{colors.dark-surface-2}"
    textColor: "{colors.success-dark}"
    typography: "{typography.caption}"
    rounded: "{rounded.pill}"
    padding: "2px 10px"
  status-pill-warning-light:
    backgroundColor: "{colors.warning-wash}"
    textColor: "{colors.warning-light}"
    typography: "{typography.caption}"
    rounded: "{rounded.pill}"
    padding: "2px 10px"
  status-pill-warning-dark:
    backgroundColor: "{colors.dark-surface-2}"
    textColor: "{colors.warning-dark}"
    typography: "{typography.caption}"
    rounded: "{rounded.pill}"
    padding: "2px 10px"
  status-pill-error-light:
    backgroundColor: "{colors.error-wash}"
    textColor: "{colors.error-light}"
    typography: "{typography.caption}"
    rounded: "{rounded.pill}"
    padding: "2px 10px"
  status-pill-error-dark:
    backgroundColor: "{colors.dark-surface-2}"
    textColor: "{colors.error-dark}"
    typography: "{typography.caption}"
    rounded: "{rounded.pill}"
    padding: "2px 10px"
  status-pill-indigo-light:
    backgroundColor: "{colors.indigo-wash}"
    textColor: "{colors.primary}"
    typography: "{typography.caption}"
    rounded: "{rounded.pill}"
    padding: "2px 10px"
  status-pill-cyan-light:
    backgroundColor: "{colors.cyan-wash}"
    textColor: "{colors.cyan-light}"
    typography: "{typography.caption}"
    rounded: "{rounded.pill}"
    padding: "2px 10px"
  status-pill-cyan-dark:
    backgroundColor: "{colors.dark-surface-2}"
    textColor: "{colors.cyan-bright}"
    typography: "{typography.caption}"
    rounded: "{rounded.pill}"
    padding: "2px 10px"
  status-pill-violet-dark:
    backgroundColor: "{colors.dark-surface-2}"
    textColor: "{colors.violet-soft}"
    typography: "{typography.caption}"
    rounded: "{rounded.pill}"
    padding: "2px 10px"
  status-pill-sky-dark:
    backgroundColor: "{colors.dark-canvas}"
    textColor: "{colors.aurora-sky}"
    typography: "{typography.caption}"
    rounded: "{rounded.pill}"
    padding: "2px 10px"

  # Editorial Docs & Landing (website/ VitePress)
  aurora-accent-strip:
    backgroundColor: "{colors.primary-indigo}"
    rounded: "{rounded.pill}"
    width: 46px
    height: 4px
  docs-nav-bar-light:
    backgroundColor: "{colors.light-docs-canvas}"
    textColor: "{colors.docs-ink}"
    typography: "{typography.body-ui-strong}"
    rounded: "{rounded.none}"
    height: 72px
  docs-nav-bar-dark:
    backgroundColor: "{colors.dark-docs-canvas}"
    textColor: "{colors.dark-ink}"
    typography: "{typography.body-ui-strong}"
    rounded: "{rounded.none}"
    height: 72px
  docs-sidebar-light:
    backgroundColor: "{colors.light-docs-canvas}"
    textColor: "{colors.docs-ink-muted}"
    typography: "{typography.body-ui}"
    rounded: "{rounded.none}"
    padding: "{spacing.space-5} {spacing.space-6}"
    width: 272px
  docs-sidebar-dark:
    backgroundColor: "{colors.dark-docs-canvas}"
    textColor: "{colors.indigo-bright}"
    typography: "{typography.body-ui-strong}"
    rounded: "{rounded.none}"
    padding: "{spacing.space-5} {spacing.space-6}"
    width: 272px
  docs-article-card-light:
    backgroundColor: "{colors.light-surface}"
    textColor: "{colors.docs-ink}"
    typography: "{typography.docs-prose}"
    rounded: "{rounded.docs-panel}"
    padding: "{spacing.xl}"
    width: 840px
  docs-article-card-dark:
    backgroundColor: "{colors.dark-surface-1}"
    textColor: "{colors.dark-ink}"
    typography: "{typography.docs-prose}"
    rounded: "{rounded.docs-panel}"
    padding: "{spacing.xl}"
    width: 840px
  docs-toc-rail:
    backgroundColor: "{colors.dark-docs-canvas}"
    textColor: "{colors.indigo-soft}"
    typography: "{typography.caption}"
    rounded: "{rounded.none}"
    width: 200px
  docs-code-block:
    backgroundColor: "{colors.dark-code}"
    textColor: "{colors.dark-code-ink}"
    typography: "{typography.code-block}"
    rounded: "{rounded.xl}"
    padding: "{spacing.space-4} {spacing.space-5}"
  docs-callout-light:
    backgroundColor: "{colors.light-surface-soft}"
    textColor: "{colors.docs-ink-muted}"
    typography: "{typography.body-ui}"
    rounded: "{rounded.lg}"
    padding: "{spacing.space-3} {spacing.space-5}"
  home-hero-band-dark:
    backgroundColor: "{colors.dark-docs-canvas}"
    textColor: "{colors.dark-ink}"
    typography: "{typography.hero-name}"
    rounded: "{rounded.none}"
    padding: "{spacing.section} {spacing.xxl}"
  home-hero-tagline-light:
    backgroundColor: "{colors.light-docs-canvas}"
    textColor: "{colors.docs-ink}"
    typography: "{typography.hero-tagline}"
    rounded: "{rounded.none}"
    padding: "{spacing.space-4} 0px"
  home-feature-card-light:
    backgroundColor: "{colors.light-surface}"
    textColor: "{colors.docs-ink}"
    typography: "{typography.card-title}"
    rounded: "{rounded.xl}"
    padding: "{spacing.space-6}"
  docs-heading-light:
    backgroundColor: "{colors.light-surface}"
    textColor: "{colors.docs-ink}"
    typography: "{typography.docs-h1}"
    rounded: "{rounded.none}"
    padding: "0px 0px {spacing.space-4} 0px"
  home-cta-band-light:
    backgroundColor: "{colors.light-canvas}"
    textColor: "{colors.light-ink}"
    typography: "{typography.section-title}"
    rounded: "{rounded.xl}"
    padding: "{spacing.xxl} {spacing.xl}"
---

## Overview

GopherForge / Go Admin Kit uses a **Blue-Violet Aurora Dual-Accent** design system under a **Hybrid Obsidian Aurora Glass** identity. Rather than forcing a marketing docs site and an enterprise operations console into one rigid template, the system shares a single brand color grammar, typography discipline, and 4px spatial grid across two explicit surface profiles:

- **Profile A — Ops Console (`microservices/web`)**: Translucent aurora glass is reserved for authentication (`AuthShell`), hero backdrops, and outer shell chrome (`MainLayout` header and sidebar). Inside working views — CRUD lists, filter bars, `TableToolbar` headers, settings forms, and multi-pane split workspaces — surfaces flatten onto a crisp **1px hairline** ladder with zero dark card drop shadows and zero glass-in-glass nesting.
- **Profile B — Editorial Docs & Landing (`website/`)**: Dual-theme Obsidian Aurora Glass over VitePress, pairing a unified `1200px` homepage container with a three-column documentation reader (`272px` sidebar, `840px` outer article glass panel delivering `688–760px` readable prose, and `200px` right-hand TOC rail) and unified dark terminal code blocks.

The spatial and visual rules synthesize four proven reference architectures:
1. **Vercel** — crisp light-mode neutral surface ladder (`#f6f8ff` / `#edf3fb` canvas → `#ffffff` cards → `#f5f7ff` inset), strict `4px` base grid, `6–8px` operational control radii, subtle inset hairlines, and `32/34/40px` form control heights.
2. **Linear** — four-step dark surface-luminance hierarchy (`{colors.dark-canvas}` → `{colors.dark-surface-1}` → `{colors.dark-surface-2}` → `{colors.dark-surface-3}`) with **zero drop shadows on dark cards**, relying strictly on surface contrast and `1px` hairlines.
3. **Hugging Face** — high-density operational toolbars (`28–34px` desktop controls), `⌘K`/`Ctrl+K` command search trigger in the top bar, `1px` hairline-delimited inspector panes, tabular monospace resource IDs and metrics, and soft semantic wash pills.
4. **Vite & Mintlify** — structured three-column VitePress documentation grid, hairline-framed landing sections, dark syntax code blocks, horizontal-scrolling reference tables, and clean dual-theme switching.

**Key Characteristics:**
- **Intentional Blue + Indigo/Violet dual-accent**: Blue (`{colors.primary-blue}` `#2563eb`, `{colors.aurora-sky}` `#0ea5e9`) anchors light-mode console actions and sky-cyan aurora highlights; Indigo/Violet (`{colors.primary-indigo}` `#6366f1`, `{colors.primary}` `#4f46e5`, `{colors.aurora-violet}` `#7c3aed`) anchors dark-mode console actions, website brand chrome, and aurora gradients.
- **Offline / intranet-first typography**: zero external Google Fonts or CDN requests; bundled or OS-native sans/CJK + monospace stacks with mandatory `tabular-nums` for operational figures.
- **No shadow soup & no nested glass**: dark cards use zero drop shadows; `TableToolbar` sits inside `ListPageShell` as a hairline-separated header region rather than a second floating glass card.
- **Four canonical console archetypes**: `ListPageShell`, `TabbedPageShell`, `WorkspaceShell`, and `DashboardShell` (+ constrained `960px` settings forms).

## Colors

### Brand & Dual-Accent (Blue + Indigo/Violet)
Both **Blue** and **Indigo/Violet (Purple)** are core, co-equal brand accents with strict functional roles so neither becomes visual noise:

- **Console Blue** (`{colors.primary-blue}` — `#2563eb`) & **Deep Blue** (`{colors.blue-deep}` — `#1d4ed8`): Primary operational action, active sidebar pill, link emphasis, and focus ring in light-mode console (`microservices/web` `[data-theme='light'] --c-primary`). Pressed/hover states step to `#1d4ed8`.
- **Aurora Sky** (`{colors.aurora-sky}` — `#0ea5e9`), **Cyan Light** (`{colors.cyan-light}` — `#0e7490`), **Cyan Bright** (`{colors.cyan-bright}` — `#22d3ee`): Shared sky-cyan aurora highlight across console ambient glows, hero accents, and telemetry/info indicators.
- **Primary Indigo** (`{colors.primary-indigo}` — `#6366f1`): Canonical dark-mode console primary (`microservices/web` `:root --c-primary`), aurora gradient midpoint, and docs light `--vp-c-brand-2`. Preserved verbatim for theme-contract compatibility.
- **Deep Indigo Primary** (`{colors.primary}` — `#4f46e5`) & **Indigo Anchor** (`{colors.indigo-anchor}` — `#4338ca`): Website light-mode primary (`--vp-c-brand-1`), WCAG AA high-contrast filled indigo buttons (`6.29:1` with white), and aurora gradient origin (`#4338ca → #6366f1 → #7c3aed`).
- **Aurora Violet** (`{colors.aurora-violet}` — `#7c3aed`): Brand aurora gradient terminus, website light `--vp-c-brand-3`, and light-mode console `--c-purple`.
- **Dark Docs Indigo / Violet Tints** (`{colors.indigo-bright}` `#a5b4fc`, `{colors.indigo-soft}` `#818cf8`, `{colors.violet-soft}` `#c4b5fd`): High-legibility dark-mode docs links, active sidebar/TOC items, dark hero gradient stops, and dark focus rings (`rgba(129, 140, 248, 0.7)`).

### Dark Surface Ladder (Linear-Inspired)
Dark surfaces convey elevation purely through progressive luminance steps and `1px` hairlines — never drop shadows on cards:
- **Dark Docs Canvas** (`{colors.dark-docs-canvas}` — `#070812`): Deepest page floor for `website/` dark mode (`--vp-c-bg`).
- **Dark Console Canvas** (`{colors.dark-canvas}` — `#0a0b14`): Default admin console viewport floor (`--app-bg`).
- **Dark Code Surface** (`{colors.dark-code}` — `#0b0d1c`): Unified dark terminal code-block surface shared across both light and dark docs themes (`>= 15.6:1` code contrast).
- **Dark Surface 1** (`{colors.dark-surface-1}` — `#101222`): Primary cards, `ListPageShell` main card, sidebar rail, inspector panes, and docs article container (`rgba(18, 20, 34, 0.6)` translucent variant on glass shells).
- **Dark Surface 2** (`{colors.dark-surface-2}` — `#16182c`): Table headers, search triggers, filter inputs, secondary buttons, and dark status pills.
- **Dark Surface 3** (`{colors.dark-surface-3}` — `#1e2138`): Modals, popovers, dropdown menus, and keyboard shortcut hints (`kbd`).
- **Dark Hairline** (`{colors.dark-hairline}` — `#262b45`, translucent `rgba(148, 163, 184, 0.12)`) & **Dark Hairline Strong** (`{colors.dark-hairline-strong}` — `#363d5e`, translucent `rgba(148, 163, 184, 0.22)`): 1px structural borders on cards, table rows, inputs, and pane splits.

### Light Surface Ladder (Vercel-Inspired)
- **Light Console Canvas** (`{colors.light-canvas}` — `#edf3fb`): Cool atmospheric sky-tinted floor (`microservices/web` `[data-theme='light'] --app-bg`).
- **Light Docs Canvas** (`{colors.light-docs-canvas}` — `#f6f8ff`): Cool indigo-tinted paper floor (`website/` `--vp-c-bg`).
- **Light Surface** (`{colors.light-surface}` — `#ffffff`): Crisp pure-white cards, tables, modals, and inputs (`rgba(255, 255, 255, 0.72–0.88)` where glass translucency applies).
- **Light Surface Soft** (`{colors.light-surface-soft}` — `#f5f7ff`) & **Light Surface Inset** (`{colors.light-surface-inset}` — `#eef2f9`): Table header rows, search triggers, docs callout backgrounds, and compact filter fields.
- **Light Hairline** (`{colors.light-hairline}` — `#dbe3f2`, translucent `rgba(15, 23, 42, 0.08)`) & **Light Hairline Strong** (`{colors.light-hairline-strong}` — `#cbd5e1`, translucent `rgba(15, 23, 42, 0.15)`): Card outlines, table row dividers, and input borders.

### Text
- **Dark Ink** (`{colors.dark-ink}` — `#edf1fa`, translucent `rgba(226, 232, 240, 0.88)`): Primary dark-mode headlines, table values, and prose.
- **Dark Ink Muted** (`{colors.dark-ink-muted}` — `#94a3b8`): Secondary metadata, table headers, sidebar inactive links, and placeholders on dark.
- **Dark Code Ink** (`{colors.dark-code-ink}` — `#e2e8f0`): Base foreground inside dark terminal code blocks.
- **Light Ink** (`{colors.light-ink}` — `#0f172a`) & **Docs Ink** (`{colors.docs-ink}` — `#172033`): High-contrast slate-navy primary text on light surfaces (never muddy pure gray).
- **Light Ink Muted** (`{colors.light-ink-muted}` — `#475569`) & **Docs Ink Muted** (`{colors.docs-ink-muted}` — `#526078`): Secondary body, helper descriptions, breadcrumbs, and table headers on light.
- **On Primary** (`{colors.on-primary}` — `#ffffff`): Foreground on filled blue, indigo, and violet buttons.

### Semantic Status Palette
Status hues are calibrated separately for light washes and dark surfaces so every `StatusPill` and alert meets WCAG AA (`>= 4.5:1`):
- **Success**: `{colors.success-light}` (`#047857`) on `{colors.success-wash}` (`#ecfdf5`) in light mode; `{colors.success-dark}` (`#34d399`) on `{colors.dark-surface-2}` in dark mode.
- **Warning**: `{colors.warning-light}` (`#b45309`) on `{colors.warning-wash}` (`#fffbeb`) in light mode; `{colors.warning-dark}` (`#fbbf24`) on `{colors.dark-surface-2}` in dark mode.
- **Error / Destructive**: `{colors.error-light}` (`#b91c1c`) on `{colors.error-wash}` (`#fef2f2`) in light mode; `{colors.error-dark}` (`#f87171`) on `{colors.dark-surface-2}` in dark mode.
- **Informational / Category Washes**: `{colors.blue-wash}` (`#eff6ff`), `{colors.indigo-wash}` (`#eef2ff`), `{colors.cyan-wash}` (`#ecfeff`) paired with `{colors.blue-deep}`, `{colors.primary}`, and `{colors.cyan-light}`.

### Brand Aurora Gradients
- **Brand Wordmark / Hero Light**: `linear-gradient(105deg, #4338ca 4%, #6366f1 44%, #7c3aed 92%)`
- **Brand Wordmark / Hero Dark**: `linear-gradient(105deg, #c7d2fe 0%, #818cf8 42%, #c4b5fd 82%, #67e8f9 115%)`
- **Docs Heading Bar**: `linear-gradient(90deg, #6366f1, #7c3aed 62%, #0ea5e9)`
- **Ambient Backdrop Glows**: Low-opacity (`0.08–0.16`) radial washes combining `{colors.primary-indigo}` (`#6366f1`), `{colors.aurora-violet}` (`#7c3aed`), `{colors.primary-blue}` (`#2563eb`), and `{colors.aurora-sky}` (`#0ea5e9`). Never apply full-saturation gradients to CRUD card backgrounds or data table rows.

### Cross-Surface CSS Token Map

| DESIGN.md Token | Ops Console (`microservices/web/src/styles/tokens.css` & `index.css`) | Editorial Docs (`website/.vitepress/theme/styles/foundation.css`) |
|---|---|---|
| `{colors.primary-indigo}` | `:root --c-primary: #6366f1` | `--vp-c-brand-2: #6366f1` |
| `{colors.primary-blue}` | `[data-theme='light'] --c-primary: #2563eb` | `--gf-shadow` tint `rgba(37, 99, 235, 0.13)` |
| `{colors.primary}` | Dark primary CTA / aurora brand primary | `:root --vp-c-brand-1: #4f46e5` |
| `{colors.aurora-violet}` | `[data-theme='light'] --c-purple: #7c3aed` | `:root --vp-c-brand-3: #7c3aed` |
| `{colors.aurora-sky}` | Ambient sky aurora & cyan highlights | Hero / ambient radial `#0ea5e9` |
| `{colors.dark-canvas}` / `{colors.dark-docs-canvas}` | `:root --app-bg: #0a0b14` | `.dark --vp-c-bg: #070812` |
| `{colors.light-canvas}` / `{colors.light-docs-canvas}` | `[data-theme='light'] --app-bg: #edf3fb` | `:root --vp-c-bg: #f6f8ff` |

## Typography

### Font Family (Offline / Intranet Rule)
Enterprise admin consoles and internal docs run on air-gapped or intranet hosts. **Never load fonts from external CDNs (no Google Fonts `<link>` or remote `@import`).** Use locally bundled or system-native stacks:

1. **UI & Editorial Sans**: `Inter, ui-sans-serif, -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", sans-serif` — uses bundled Inter where shipped in `website/`, and resolves cleanly to OS-native sans and CJK faces without FOIT/network latency.
2. **Technical Monospace**: `ui-monospace, "SF Mono", "JetBrains Mono", Menlo, Monaco, Consolas, "Liberation Mono", monospace` — reserved for code blocks, CLI commands, API paths, resource IDs, log streams, keyboard shortcuts (`⌘K`), and tabular numeric cells.

### Hierarchy

| Token | Size | Weight | Line Height | Letter Spacing | Use |
|---|---|---|---|---|---|
| `{typography.hero-name}` | 56px (`clamp(40px, 4.6vw, 60px)`) | 600 | 1.08 | -0.02em | Website hero brand display name |
| `{typography.docs-h1}` | 36px | 600 | 1.22 | -0.02em | Documentation page title |
| `{typography.hero-tagline}` | 32px (`clamp(24px, 2.8vw, 36px)`) | 600 | 1.20 | -0.02em | Website hero tagline (visually distinct from brand name) |
| `{typography.metric-value}` | 28px | 600 | 1.15 | -0.015em (`tnum`) | Dashboard KPI numbers (`MetricCard` / `StatsGrid`) |
| `{typography.page-title}` | 22px | 600 | 1.28 | -0.015em | Console modal titles, hero greeting, workspace headings |
| `{typography.section-title}` | 18px | 600 | 1.35 | -0.01em | `TableToolbar` headings, docs H3, dashboard panel titles |
| `{typography.card-title}` | 16px | 600 | 1.40 | 0 | Feature card titles, drawer section headers |
| `{typography.docs-prose}` | 16px | 400 | 1.75 | 0 | Long-form documentation body paragraphs & lists |
| `{typography.body-ui}` | 14px | 400 | 1.50 | 0 | Console default UI text, form inputs, table descriptions, sidebar items |
| `{typography.body-ui-strong}` | 14px | 500 | 1.45 | 0 | Active sidebar items, navigation links, emphasized labels |
| `{typography.button-ui}` | 14px | 500 | 1.25 | 0 | All console and website button labels |
| `{typography.table-numeric}` | 13px | 400 | 1.45 | 0 (`tnum`) | Table IDs, timestamps, IP addresses, quotas, API paths |
| `{typography.code-block}` | 13px | 400 | 1.65 | 0 | Fenced code blocks, terminal commands, JSON/SQL payloads |
| `{typography.table-header}` | 12px | 600 | 1.35 | 0.02em | Data table column headers, section eyebrows |
| `{typography.caption}` | 12px | 400 | 1.40 | 0 | Helper text, status pills, TOC links, readable metadata (floor: `12px`) |
| `{typography.chrome-micro}` | 11px | 500 | 1.35 | 0.03em | Keyboard shortcut caps (`⌘K`), compact badges (absolute floor: `11px`) |

### Principles
- **Weight restraint (ceiling `600`–`680`)**: Follow Vercel/Linear restraint — avoid heavy `700`/`800`/`900` weights in console chrome; build hierarchy with size, ink luminance, and `500`/`600` semibold steps.
- **CJK-safe negative tracking (`>= -0.02em`)**: Tight Latin display tracking (`-0.045em` to `-0.055em`) causes CJK ideographs to collide. Cap negative letter-spacing at `-0.02em` across bilingual ZH/EN headings.
- **Mandatory tabular numerals (`tnum`)**: Apply `font-variant-numeric: tabular-nums; font-feature-settings: "tnum";` to all KPI counters, table columns, pagination, timers, and metric charts so digits stay vertically aligned during live updates.
- **Readable micro-typography floors**: Never render readable metadata, commands, or helper labels below `12px`, and never render decorative chrome/badge labels below `11px`.

### Note on Offline Font Substitutes
Because external font CDNs are prohibited, `website/` relies on local bundled Inter + OS CJK fallbacks, and `microservices/web/` relies directly on native OS sans (`-apple-system` / `Segoe UI` / `PingFang SC` / `Microsoft YaHei`) and native OS monospace (`SF Mono` / `Menlo` / `Consolas`). Do not assume any third-party cloud font is reachable at runtime.

## Layout

### Spacing System
Strict **4px base unit** (Vercel/Linear/Carbon cadence) mapped directly to `microservices/web/src/styles/tokens.css`:
- **Tokens**: `{spacing.space-1}` (`--space-1: 4px`) · `{spacing.space-2}` (`--space-2: 8px`) · `{spacing.space-3}` (`--space-3: 12px`) · `{spacing.space-4}` (`--space-4: 16px`) · `{spacing.space-5}` (`--space-5: 20px`) · `{spacing.space-6}` (`--space-6: 24px`) · `{spacing.xl}` (`32px`) · `{spacing.xxl}` (`48px`) · `{spacing.section}` (`80px`).
- **Console density rhythm**: Page outer padding `--shell-content-pad: 24px` (`16px` tablet/mobile), gap between filter bar and table card `12–16px`, card interior `16–20px`, toolbar control gap `8px`, button padding `0px 14px` (height `32–34px`, compact density `28–30px`).
- **Docs editorial rhythm**: Homepage section vertical padding `64–80px`, docs article card interior `32–40px` desktop tightening to `24–28px` at `< 1280px` and `20px` on mobile, docs subsection spacing `24–32px`.

### Grid & Container

#### Profile A — Ops Console (`microservices/web`)
Anchored to CSS custom properties in `microservices/web/src/styles/tokens.css`:
- **Shell Geometry**:
  - Top bar height: `--shell-header-h: 60px` (`56px + env(safe-area-inset-top)` on mobile). Keeps high-frequency items only: breadcrumb, `⌘K` search trigger, theme switch, `.app-lang-trigger`, notification bell, and user pill; low-frequency Density and Fullscreen toggles live inside the user menu.
  - Left sidebar width: `--shell-sider-w: 224px` expanded, `--shell-sider-collapsed-w: 80px` collapsed, drawer below `992px` (`lg`). Uses single-group accordion `openKeys` plus a top quick-filter input when expanded.
  - Content container: `--shell-max-w: 1600px` centered inside `.app-content` with `--shell-content-pad: 24px` gutters.
  - Constrained form measure: `--shell-form-max-w: 960px` for single-column / 2-column settings pages (e.g. `system/setting`) so forms never leave an empty right-hand void inside a `1600px` card.
- **Four Canonical Page Archetypes**:
  1. **`ListPageShell` (CRUD & Tables)**: Compact filter bar + single `.list-main-card` containing a **hairline-separated `TableToolbar`** header region and data table. Target: table row 1 begins within `180–210px` of viewport top on `1440×900`. Never wrap bare `<div>` as `.list-main-card` (use AntD `<Card className="list-main-card">` or `ListPageShell`).
  2. **`TabbedPageShell` (Multi-Tab Config & Modules)**: Top-level `.page-tabs` rail with `16px` bottom gap; each tab renders its own clean surface. Never nest `ListPageShell` around `<Tabs>` or double-wrap cards inside tab panes.
  3. **`WorkspaceShell` (`.app-content--workspace`)**: Full-height flex container `height: calc(100dvh - var(--shell-header-h))`, compact outer padding (`--space-3: 12px` desktop / `--space-2: 8px` mobile), zero double-scrollbar, fluid full-bleed width (`max-width: none`) for split panes and embeds (`/im/desk`, `/ai/assistant`, `/crm/pipeline`, `/bpm/designer`, `/monitor/grafana`, `/monitor/jaeger`). Multi-pane shells cap left conversation/list rails at `264–280px` and auto-collapse right `300px` inspector drawers below `1200px` (`breakpoint="xl"`).
  4. **`DashboardShell` & Mobile `/m/*` Shell**: Slim hero (`~120–145px` height) so 4-column `StatsGrid` (`MetricCard` with `tnum`) + primary trend chart fit above the `1440×900` fold; secondary panels collapse or sit below the fold with flat hairline sub-tiles (no Card-in-Card). Dedicated `/m/*` mobile shell runs a 4-tab layout at `390×844` with `>= 44px` touch targets.

#### Profile B — Editorial Docs & Landing (`website/`)
- **Homepage Container**: Unified `--gf-home-max: 1200px` with consistent responsive `padding-inline` (`24px` mobile, `48px` tablet, `64px` desktop) across `VPHomeHero`, `HomeReleaseBar`, `VPFeatures` (6-card 3×2 desktop / 2×3 tablet / 1-col mobile grid), `HomeJourney` (3-col desktop / 1-col mobile), and `HomeShowcase`.
- **Three-Column VitePress Docs Shell**:
  - Top navbar: `72px` height (`--vp-nav-height: 72px`) with search pill, active-matched section links, language switch, and appearance toggle.
  - Left sidebar: `272px` sticky navigation tree.
  - Center reading pane: `.VPDoc.has-aside .content-container` outer glass card capped at **`840px`** at `>= 1440px` (delivering **`688–760px`** comfortable prose measure after card padding; `688px` matches Vite's benchmark).
  - Right TOC rail: `200px` "On this page" outline with a **single** active indicator bar.

### Whitespace Philosophy
Follow the Hugging Face / Vercel dual-density rule: **wide outer separation, tight operational interior**. Marketing and documentation bands breathe generously (`48–80px` vertical separation on `website/`), while console workspaces compress chrome padding (`12–16px` toolbar and filter spacing) so high-value data rows, logs, and actions dominate the viewport without visual clutter.

### Responsive Strategy

#### Breakpoints

| Tier | Width | Ops Console (`microservices/web`) | Editorial Docs (`website/`) |
|---|---|---|---|
| Wide Desktop | `>= 1440px` | Full `224px` sider, `1600px` max content, 3-pane workspaces open | `1200px` home container, 3-col docs (`272px` + `840px` outer + `200px` TOC) |
| Desktop | `1200–1439px` | Full `224px` sider, right inspector (`300px`) open on `>= 1200px`, full header | Full 3-col docs, slightly tighter card padding (`24–28px`) |
| Compact Desktop / Tablet Landscape | `992–1199px` | Sider `224px` (or collapsible `80px`); header enters medium compaction tier; right `300px` inspector collapses (`breakpoint="xl"`) | Hero stacks cleanly at `<= 1080px` (`min-width: 0`); right TOC drops below `1280px` |
| Tablet Portrait | `768–991px` | Sider collapses to drawer (`breakpoint="lg"` aligned with header compaction); 2-col KPI/feature grids | Sidebar collapses to mobile nav drawer; `48px` home gutters; 2-col feature grid |
| Mobile | `320–767px` | `56px` header, 1-col stacked forms, 2-col compact KPIs (`390px`), `/m/*` 4-tab shell; zero horizontal body overflow | Single-column home (`24px` gutters); `.hero-forge` scales smoothly down to `320px`; `.vp-doc` code blocks `margin: 16px 0`; tables scroll horizontally |

#### Touch Targets
- Desktop console controls: `32–34px` buttons and inputs (`28–30px` in `data-density="compact"` mode), `36px` sidebar nav items.
- Touch / mobile viewports (`<= 767px` and `/m/*`): primary actions, tabs, and nav rows enforce `>= 40–44px` tap height; `TableToolbar` action clusters wrap cleanly without overflowing `390px`.

#### Collapsing Strategy
- **Console header**: Breakpoint aligns with Sider at `992px` (`lg`). Density and Fullscreen live inside the user dropdown menu; `.app-lang-trigger` remains visible at `1280px`; below `992px`, secondary labels collapse to icon triggers.
- **Multi-pane workspaces**: Right inspector (`Customer360Panel` / detail drawer) drops first below `1200px`; left secondary list panel (`ConversationSider` `280px`, `.ai-conv-panel` `264px`) stacks full-width or moves into a drawer below `768px`.
- **Docs tables**: `.vp-doc table` preserves `overflow-x: auto` across **all** viewports (`320px` through `1440px+`) so wide 4–5 column schema/API tables scroll horizontally without clipping, while narrow 2-column tables avoid hollow empty right borders.

#### Image & Media Behavior
- Console showcase screenshots in `website/` sync automatically to `isDark`, maintain native aspect ratio, and never distort at `320px–1440px`.
- Architecture diagram embeds sync `?theme=light|dark&embed=1` dynamically with active theme state and preserve sandbox attributes.
- Observability iframes (Grafana/Jaeger) fill `WorkspaceShell` dynamically and match active dark/light theme without white dark-mode flash.

## Elevation & Depth

| Level | Dark Mode Treatment | Light Mode Treatment | Use |
|---|---|---|---|
| Level 0 — Canvas Floor | `{colors.dark-canvas}` (`#0a0b14`) / `{colors.dark-docs-canvas}` (`#070812`), flat | `{colors.light-canvas}` (`#edf3fb`) / `{colors.light-docs-canvas}` (`#f6f8ff`), flat | Page background, workspace floor |
| Level 1 — Flat Hairline Surface | `{colors.dark-surface-1}` + `1px solid {colors.dark-hairline}`, **ZERO drop shadow** | `{colors.light-surface}` + `1px solid {colors.light-hairline}` + optional inset `0 0 0 1px rgba(15,23,42,0.04)` | `ListPageShell` cards, `MetricCard`, inspector panes, form containers |
| Level 2 — Inset / Interactive Lift | `{colors.dark-surface-2}` + `1px solid {colors.dark-hairline-strong}`, **ZERO drop shadow** | `{colors.light-surface-soft}` + `0 1px 2px rgba(15,23,42,0.04), 0 2px 4px rgba(15,23,42,0.04)` | Table headers, secondary buttons, search triggers, filter inputs, active tabs |
| Level 3 — Translucent Shell Glass | Translucent surface + `backdrop-filter: blur(18–26px) saturate(1.35–1.75)` + `1px` rim highlight (`rgba(255,255,255,0.12)`) | Translucent white (`0.68–0.88`) + `backdrop-filter` + `inset 0 1px 0 rgba(255,255,255,0.95)` + subtle blue-tinted shadow `0 18px 48px rgba(37,99,235,0.07)` | `MainLayout` header/sider, `AuthShell`, Dashboard hero, `website/` `.VPNavBar`, `.VPDoc .content-container`, home showcase |
| Level 4 — Floating Overlay / Modal | `{colors.dark-surface-3}` + `1px solid {colors.dark-hairline-strong}` + `0 16px 48px rgba(0,0,0,0.45)` | `{colors.light-surface}` + `1px solid {colors.light-hairline}` + `0 12px 36px rgba(15,23,42,0.12)` | Modals, drawers, dropdown menus, `CommandPalette`, toasts |

### Decorative Depth & Glass Rules
- **Strict zero-shadow rule on dark console cards**: Following Linear/Raycast/Nuxt, dark-mode CRUD cards, metric tiles, and split panes carry **no `box-shadow`**. Depth comes strictly from `{colors.dark-canvas}` → `{colors.dark-surface-1}` → `{colors.dark-surface-2}` luminance steps plus `1px` hairlines.
- **No glass-in-glass nesting**: Inside a `.list-main-card`, `TableToolbar` and filter regions must be flat hairline-divided zones — never apply a second `backdrop-filter`, inner border-radius box, or outer shadow inside an already framed card.
- **VitePress stacking constraint**: On `website/`, `.VPNav` **must never** carry `backdrop-filter` (breaks mobile fixed-drawer containing block); apply `backdrop-filter` exclusively to `.VPNavBar` and `.VPNavScreen`.
- **Dual-pseudo-element theme cross-fade**: Both ambient background gradients and View Transitions circular theme reveals respect `prefers-reduced-motion: reduce`.

## Shapes

### Border Radius Scale

| Token | Value | CSS Variable / Profile | Use |
|---|---|---|---|
| `{rounded.none}` | `0px` | Structural shells | Full-bleed bars, `WorkspaceShell` panes, inspector rails, `TableToolbar` header region, table rows |
| `{rounded.xs}` | `4px` | Micro chrome | `kbd` shortcut caps (`⌘K`), focus outlines, inline code tags |
| `{rounded.sm}` | `6px` | Compact controls | Compact filter inputs, dense secondary buttons, small tags |
| `{rounded.control}` | `8px` | `--radius-control: 8px` (Console) | Primary/secondary buttons, standard form inputs, sidebar active nav items, dropdowns |
| `{rounded.card}` | `12px` | `--radius-card: 12px` (Console) | `ListPageShell` main card, `MetricCard`, compact dashboard panels |
| `{rounded.lg}` | `14px` | Console modals / Docs callouts | AntD Card/Modal surfaces (`borderRadiusLG: 14`), docs blockquotes & details blocks |
| `{rounded.xl}` | `16px` | Editorial containers | Docs code blocks, website feature cards, home showcase frame |
| `{rounded.docs-panel}` | `24px` | Editorial glass shell | `website/` `.VPDoc .content-container` outer glass article card |
| `{rounded.pill}` | `9999px` | `--radius-pill: 9999px` | `StatusPill`, badge tags, theme toggles, aurora heading accent bar |

### Media & Screenshot Geometry
- Console product screenshots in `website/` sit inside `{rounded.xl}` (`16px`) glass frames with a `1px` hairline border and theme-aware drop shadow.
- User avatars in `MainLayout` and IM Desk render as `{rounded.pill}` circles (`28–36px`); small icon badges inside `TableToolbar` are restrained to `26–28px` tinted squares (`{rounded.control}` `8px`), avoiding oversized `38px` glowing orbs.

## Components

### Buttons
- **`button-primary-light`** / **`button-primary-light-pressed`**: Primary CTA in light-mode console (`{colors.primary-blue}` `#2563eb` → `{colors.blue-deep}` `#1d4ed8` pressed), white label in `{typography.button-ui}`, height `34px`, padding `0px 14px`, `{rounded.control}` (`8px`).
- **`button-primary-dark`**: Primary CTA in dark-mode console and website light brand CTAs (`{colors.primary}` `#4f46e5`, `6.29:1` contrast with `{colors.on-primary}`), height `34px`, `{rounded.control}`. In AntD dark theme tokens, `--c-primary: #6366f1` remains the canonical accent token for indicators, active borders, and aurora glows.
- **`button-aurora-violet`**: Accent brand action (`{colors.aurora-violet}` `#7c3aed`, `{colors.on-primary}` text), reserved for high-emphasis hero or AI-workflow actions (at most one per viewport).
- **`button-secondary-dark`** / **`button-secondary-light`**: Everyday operational toolbar buttons ("Export", "Refresh", "Reset"). Flat surface (`{colors.dark-surface-2}` or `{colors.light-surface}`), `1px` hairline border, `32px` height, `0px 12px` padding, `{rounded.control}`.

### Console App Shell & Navigation
- **`console-header-dark`** / **`console-header-light`**: Sticky `60px` (`--shell-header-h`) bar with `1px` bottom hairline. Left: collapse trigger + breadcrumb trail; right: `search-trigger`, theme switch, `.app-lang-trigger`, notifications, and user pill (housing Density & Fullscreen toggles).
- **`console-sider-dark`** / **`console-sider-light`**: Sticky `224px` (`--shell-sider-w`) navigation rail (`80px` collapsed), `1px` right hairline, single-group accordion menus, and top quick-filter input when expanded. Active item uses `sider-item-active-dark` (`{colors.indigo-anchor}` fill) or `sider-item-active-light` (`{colors.blue-wash}` fill + `{colors.blue-deep}` label).
- **`search-trigger-dark`** / **`search-trigger-light`** + **`kbd-hint-dark`**: `32px` compact command-palette trigger (`⌘K` / `Ctrl+K`) displaying a `20px` `kbd` cap in `{typography.chrome-micro}`.

### Operational CRUD, Tables & Workspaces
- **`list-main-card-dark`** / **`list-main-card-light`**: Single flat hairline container (`{rounded.card}` `12px`, `20px` padding, `1px` hairline, zero dark drop shadow) holding toolbar + data table.
- **`table-toolbar-header-dark`** / **`table-toolbar-header-light`**: Flat, square-cornered (`{rounded.none}`) header strip separated from the table below by a `1px` bottom hairline (`divider-dark` / `divider-light`). Eliminates nested glass-in-glass boxes; preserves `.table-toolbar` and `.table-toolbar-heading` flex-wrap layout at `390px` and `1280px`.
- **`data-table-header-*`** & **`data-table-cell-*`**: `10px 12px` cell padding, `12px` semibold column headers on subtle tinted/elevated row (`{colors.dark-surface-2}` / `{colors.light-surface-soft}`), `13–14px` body rows separated by `1px` horizontal hairlines with `tnum` tabular alignment.
- **`filter-input-dark`** / **`filter-input-light`**: `32px` height, `{rounded.sm}` (`6px`), `1px` hairline border, `0px 12px` horizontal padding, aligned inline in `ListFilterForm`.
- **`inspector-pane-dark`** / **`inspector-pane-light`**: `300px` right-hand detail/context panel (`Customer360Panel`, agent run details) delimited by a `1px` left hairline; collapses automatically below `1200px` (`breakpoint="xl"`).
- **`metric-card-dark`** / **`metric-card-light`**: Unified `StatsGrid` KPI tile with `{typography.metric-value}` (`28px` / `600` / `tnum`), muted caption, and crisp hairline border.
- **`modal-surface-dark`** / **`modal-surface-light`**: Level 4 floating dialog (`{rounded.lg}` `14px`, `24px` padding) with clear visual lift above dimmed backdrop.

### Semantic Status Pills & Dividers
- **`status-pill-*`**: Full-pill (`{rounded.pill}` `9999px`), `2px 10px` padding, `{typography.caption}` (`12px`). Light mode pairs saturated deep text (`success-light`, `warning-light`, `error-light`, `primary`, `cyan-light`) over soft pastel washes; dark mode pairs luminous semantic text (`success-dark`, `warning-dark`, `error-dark`, `cyan-bright`, `violet-soft`, `aurora-sky`) over `{colors.dark-surface-2}`.
- **`divider-dark`**, **`divider-dark-strong`**, **`divider-light`**, **`divider-light-strong`**: Canonical `1px` hairline rules separating regions, table rows, and workspace panes.

### Editorial Docs & Landing (`website/`)
- **`aurora-accent-strip`**: `46×4px` full-pill blue-violet-sky gradient bar above `.vp-doc h1`.
- **`docs-nav-bar-light`** / **`docs-nav-bar-dark`**: `72px` frosted navbar (`.VPNavBar` carries blur; `.VPNav` stays blur-free) with active-matched links and appearance toggle.
- **`docs-sidebar-light`** / **`docs-sidebar-dark`**: `272px` sticky navigation rail with high-contrast active links (`{colors.primary}` light / `{colors.indigo-bright}` dark).
- **`docs-article-card-light`** / **`docs-article-card-dark`**: `840px` outer glass container (`{rounded.docs-panel}` `24px`, `32–40px` padding -> `688–760px` prose measure) with top indigo hairline sheen and `docs-heading-light` H1 hierarchy.
- **`docs-toc-rail`**: `200px` right outline with a single active marker bar (never double active bars).
- **`docs-code-block`**: Always-dark `#0b0d1c` (`{colors.dark-code}`) syntax container (`{rounded.xl}` `16px`, `>= 15.6:1` contrast) with accessible light/dark copy button contrast and zero negative mobile protrusion (`margin: 16px 0` on `<= 639px`).
- **`docs-callout-light`**: `{rounded.lg}` (`14px`) tinted panel with a `3px` vertical indigo-to-violet left indicator bar.
- **`home-hero-band-dark`**, **`home-hero-tagline-light`**, **`home-feature-card-light`**, **`home-cta-band-light`**: Aligned to `--gf-home-max: 1200px` with separated hero display (`hero-name`) and tagline (`hero-tagline`) tiers.

## Do's and Don'ts

### Do
- **Do** preserve both Blue (`#2563eb`, `#0ea5e9`) and Indigo/Violet (`#6366f1`, `#4f46e5`, `#7c3aed`) in their assigned roles — Blue anchors light console actions and sky highlights; Indigo/Violet anchors dark console actions, docs brand chrome, and aurora gradients.
- **Do** define new console layout/surface CSS custom properties in `microservices/web/src/styles/tokens.css` (keep `microservices/web/src/index.css <= 500` lines and preserve `:root --c-primary: #6366f1`).
- **Do** use the four-step dark surface ladder (`#0a0b14` → `#101222` → `#16182c` → `#1e2138`) + `1px` hairlines for dark-mode console hierarchy without card drop shadows.
- **Do** flatten `TableToolbar` into a `1px` hairline-separated header region inside `ListPageShell` so table row 1 appears quickly above the fold.
- **Do** route full-viewport split apps and observability embeds (`/im/desk`, `/ai/assistant`, `/crm/pipeline`, `/bpm/designer`, `/monitor/grafana`, `/monitor/jaeger`) through `WorkspaceShell` (`.app-content--workspace`) with collapsible right inspectors below `1200px`.
- **Do** constrain single/two-column settings forms to `--shell-form-max-w: 960px` inside `1600px` desktop containers.
- **Do** apply `font-variant-numeric: tabular-nums; font-feature-settings: "tnum"` to all KPI counters, table numerals, pagination, and metrics, and monospace to IDs, endpoints, and CLI commands.
- **Do** keep CJK heading letter-spacing at `>= -0.02em`, micro-chrome labels at `>= 11px`, and readable commands/metadata at `>= 12px`.
- **Do** allow horizontal scrolling (`overflow-x: auto`) on `.vp-doc table` across all viewports and verify zero horizontal body overflow at `320px`, `390px`, `768px`, `1024px`, `1280px`, and `1440px`.
- **Do** keep `.app-lang-trigger` visible on desktop (`1280px`) and synchronize every new UI string into `microservices/web/src/i18n/locales/en.json`.

### Don't
- **Don't** add external Google Fonts or third-party CDN font imports — both console and docs must render cleanly in offline/intranet environments.
- **Don't** put `box-shadow` on dark-mode console cards, metric tiles, or list surfaces — drop shadows belong strictly to floating overlays (`Level 4`).
- **Don't** nest glass-in-glass (`backdrop-filter` card inside another `backdrop-filter` card) or Card-in-Card inside `ListPageShell`, `CsLoopPanel`, or `TabbedPageShell`.
- **Don't** put `backdrop-filter` on `.VPNav` in `website/` (causes mobile fixed-menu stacking bugs; apply blur only to `.VPNavBar` and `.VPNavScreen`).
- **Don't** render a bare `<div className="list-main-card">` — always use AntD `<Card className="list-main-card">` or `ListPageShell`.
- **Don't** hardcode dark-only inline `rgba(255, 255, 255, ...)` surfaces or `theme=dark` iframe params that break light mode; always use theme-aware CSS variables.
- **Don't** introduce a third competing primary brand hue (such as neon green, hot pink, or orange CTAs); reserve green, amber, and red strictly for semantic status pills and alerts.
- **Don't** tighten CJK headings below `-0.02em` or drop readable labels below `12px`.
- **Don't** mix marketing pill buttons (`9999px`) with `8px` operational controls in the same console toolbar.
