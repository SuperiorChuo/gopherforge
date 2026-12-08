# Theme & Styling

The console supports **dark / light** themes built on a deliberate **Blue-Violet Aurora** dual-accent palette: dark mode leads with Indigo / Violet (`#6366f1` / `#7c3aed`) accented by sky cyan (`#0ea5e9`), while light mode leads with Royal Blue / Sky (`#2563eb` / `#0ea5e9`) paired with indigo-violet aurora accents. User preference is persisted in `localStorage` (`app_theme`, dark by default) and toggled from the header.

For the shared cross-surface design contract covering both `microservices/web` and `website/` (surface ladders, spacing scale, typography, and layout archetypes), see [`DESIGN.md`](https://github.com/SuperiorChuo/gopherforge/blob/main/DESIGN.md) at the repository root.

## How Theming Works

1. **Root data attribute**: `App.tsx` writes the active mode to `<html data-theme="dark|light">`; stylesheets switch token sets via `[data-theme]`.
2. **antd theme**: `ConfigProvider theme={mode === 'dark' ? darkTheme : lightTheme}` configures antd tokens, locale, and the unified `GlassEmpty` empty state.
3. **Toggle animation**: `toggle(point)` uses the [View Transitions API](https://developer.mozilla.org/docs/Web/API/View_Transitions_API) for a circular reveal from the pointer coordinates, falling back to an instant swap under `prefers-reduced-motion: reduce` or unsupported browsers.
4. **Hook**: `useThemeMode()` (`src/theme/ThemeContext.ts`) exposes `mode` and `toggle`.

## Tokens & Layout Conventions (Read Before Writing a Page)

- **Never hardcode colors or spacing**:
  - Read semantic colors from CSS variables in `src/index.css` (dark) and `src/styles/theme-light.css` (light overrides), such as `--c-primary`, `--c-success`, `--c-warning`, `--c-error`, `--text-secondary`, `--text-tertiary`, and `--card-bg`.
  - Read shell geometry, spacing, radius, and surface tokens from `src/styles/tokens.css` (`--shell-header-h`, `--shell-sider-w`, `--shell-content-pad`, `--shell-max-w`, `--shell-form-max-w`, `--space-1..6`, `--radius-control`, `--radius-card`).
  - Avoid hardcoding hex values like `#3b82f6` or dark-only inline `rgba(255, 255, 255, ...)` backgrounds.
- **Use shared page shells**:
  - Build standard CRUD views with `ListPageShell` + `ListFilterForm` + `TableToolbar` (`.page-list` / `.list-main-card` in `list-pages.css`) with flat hairline separation instead of stacking glass-in-glass boxes.
  - Keep `src/index.css` lean (guarded at ≤ 500 lines); place new styles in `src/styles/*.css` or route-scoped stylesheets.
- **Intranet-safe typography**: use local system sans/mono stacks with `tabular-nums` (no external font CDN dependencies).
- Style antd via `ConfigProvider` tokens rather than `!important` overrides.

## Checklist

- [ ] Readable in both dark and light themes with zero dark-only inline backgrounds
- [ ] Uses `--c-primary` / `tokens.css` tokens and `ListPageShell` conventions
- [ ] Uses `message` / `modal` from `@/utils/feedback` (theme-aware) instead of static antd methods
- [ ] Zero horizontal overflow at `1280px` desktop and `390px` mobile
