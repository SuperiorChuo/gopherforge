# 主题与样式

前端支持**深空暗色 / 白蓝亮色**双主题，采用**蓝紫双主色极光（Blue-Violet Aurora）**视觉体系：暗色模式以靛蓝 / 紫罗兰（`#6366f1` / `#7c3aed`）配天青高光（`#0ea5e9`），亮色模式以皇家蓝 / 天蓝（`#2563eb` / `#0ea5e9`）配靛紫极光点缀。用户选择存 `localStorage`（键 `app_theme`，默认暗色），顶栏一键切换。

跨管理控制台（`microservices/web`）与文档站（`website/`）的完整设计规范、色彩阶梯、间距与页面骨架约定见仓库根目录 [`DESIGN.md`](https://github.com/SuperiorChuo/gopherforge/blob/main/DESIGN.md)。

## 主题怎么工作的

1. **根元素数据属性**：`App.tsx` 把当前模式写到 `<html data-theme="dark|light">`（`document.documentElement.dataset.theme`），全局 CSS 用 `[data-theme]` 选择器区分两套变量。
2. **antd 主题**：`ConfigProvider theme={mode === 'dark' ? darkTheme : lightTheme}` 给 antd 组件套对应 token；`locale` 跟随当前语言，`renderEmpty` 统一空态（`GlassEmpty`）。
3. **切换动画**：`toggle(point)` 用 [View Transitions API](https://developer.mozilla.org/docs/Web/API/View_Transitions_API) 从点击处做圆形「液面」漫开；`prefers-reduced-motion: reduce` 或浏览器不支持时直接切换。
4. **Hook**：`useThemeMode()`（`src/theme/ThemeContext.ts`）读当前 `mode` 与 `toggle`。

## 样式令牌与骨架约定（写页面必读）

- **不要写死颜色或间距**：
  - 语义色一律取 `src/index.css`（暗色）与 `src/styles/theme-light.css`（亮色覆盖）中的变量，例如 `--c-primary`、`--c-success`、`--c-warning`、`--c-error`、`--text-secondary`、`--text-tertiary`、`--card-bg`。
  - 布局尺寸、圆角、间距与表面阶梯取 `src/styles/tokens.css` 中的令牌（`--shell-header-h`、`--shell-sider-w`、`--shell-content-pad`、`--shell-max-w`、`--shell-form-max-w`、`--space-1..6`、`--radius-control`、`--radius-card`）。
  - 不要硬编码 `#3b82f6` 或仅适配暗色的 `rgba(255, 255, 255, ...)` 内联底色。
- **使用统一页面骨架**：
  - 标准 CRUD 列表页优先复用 `ListPageShell` + `ListFilterForm` + `TableToolbar`（对应 `list-pages.css` 中的 `.page-list` 与 `.list-main-card`），避免在卡片内再嵌套多层玻璃边框或阴影。
  - 保持 `src/index.css` 精简（仓库门禁上限 500 行），新增样式一律放在 `src/styles/*.css` 或模块路由样式中。
- **字体与离线兼容**：使用本地系统无衬线 / 等宽字体栈并启用 `tabular-nums`，不依赖外部字体 CDN，保证内网环境首屏不阻塞。
- antd 组件样式优先走 `ConfigProvider` token，避免滥用 `!important` 覆盖。

## 检查清单

- [ ] 页面在暗色 / 亮色下都可读且无硬编码暗色底
- [ ] 使用 `--c-primary` / `tokens.css` 变量与 `ListPageShell` 统一骨架
- [ ] `message` / `modal` 走 `@/utils/feedback`（跟随主题），而非 antd 静态方法
- [ ] `1280px` 桌面端与 `390px` 移动端均无横向溢出
