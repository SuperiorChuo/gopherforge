---
title: 主题、视觉令牌与动效工程
description: GopherForge 前端双主题（AntD v6 Token + PersistentStyleCache）、WCAG 2.1 AA 对比度标准、Tailwind v4 + LightningCSS、定稿（Dinggao）直接导入规范、WebGL2 Liquid Glass 引擎与省电调度指南。
---

# 主题、视觉令牌与动效工程

GopherForge 前端采用**深空暗色（默认）/ 白蓝液态玻璃（亮色）**双主题体系与**蓝紫双主色极光（Blue-Violet Aurora）**视觉语言。用户偏好存于 `localStorage`（键 `app_theme`），顶栏一键切换；跨管理台与文档站的完整色彩阶梯与布局规范见仓库根目录 [`DESIGN.md`](https://github.com/SuperiorChuo/gopherforge/blob/main/DESIGN.md)。

## Ant Design v6 双主题与持久化样式缓存（`src/App.tsx`）

### 1. 共享 CSS 变量作用域（`cssVar: { key: 'gak' }`）

`src/App.tsx` 定义 `darkTheme`（`antdTheme.darkAlgorithm`）与 `lightTheme`（`antdTheme.defaultAlgorithm`），两者共享 `cssVar: { key: 'gak' }` 与 `hashed: false`，通过 `<html data-theme="dark|light">` 驱动 CSS 变量切换，显著减少两套主题重复生成的样式体积：

```tsx
// src/App.tsx 核心组装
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

### 2. 路由切页零 Stylis 重编译：`createPersistentStyleCache`

Ant Design 默认 `@ant-design/cssinjs` 在页面卸载、组件引用计数归零后会驱逐缓存并移除 `<style>` 标签，再次切回列表页时重新执行 `mergeToken -> stylis.compile -> head.insertBefore`，造成切页卡顿。

`src/theme/persistentStyleCache.ts` 对首次写入的 `style%`（暗/亮共用的 `var(--ant-*)` 组件样式）与 `cssVar%` 施加 `+1` 常驻引用，确保切页永不驱逐；仅在用户显式调用 `toggle()` 切换主题时执行 `persistentStyle.flushCssVars()` 清理旧主题的 `cssVar%` 缓存与对应 `<style data-token-hash>` 节点，实现主题切换零残留。

### 3. View Transitions API 液面漫开切换

`useThemeMode().toggle(point)`（`src/theme/ThemeContext.ts`）从按钮点击坐标 `(x, y)` 计算到视口最远角半径 `--theme-reveal-max-radius`，经 `document.startViewTransition` 播放圆形漫开动画，并同步更新 `<meta name="theme-color">`（亮色 `#edf3fb` / 暗色 `#0a0b14`）：

- 连续快点时自动调用 `active.skipTransition()` 防止过渡堆积。
- 命中 `prefers-reduced-motion: reduce` 或浏览器不支持时自动退化为瞬时无动画切换。

## WCAG 2.1 AA 对比度标准与表面阶梯

暗色模式下亮色高饱和度语义字在白底上极易失真或对比度不足（< 4.5:1），亮色模式必须使用压深后的 AA 级语义色；暗色辅助文案同样不可过暗。以下数值在 `App.tsx`、`src/index.css`、`src/styles/theme-light.css` 与 `src/pages/mobile/mobile.css` 之间保持同步：

| 语义角色 | 暗色模式（底色 `#0a0b14` / 卡片 `rgba(17,19,34,0.92)`） | 亮色模式（底色 `#edf3fb` / 卡片 `rgba(255,255,255,0.94)`） | 对应 CSS 变量 |
|---------|-------------------------------------------------------|----------------------------------------------------------|--------------|
| 主强调色 | `#6366f1`（链接 `#818cf8`） | `#2563eb` | `--c-primary` |
| 成功 / 正常 | `#34d399` | `#047857`（常规 `#059669`） | `--c-success-strong` / `--c-success` |
| 警告 / 待处理 | `#fbbf24` | `#b45309`（常规 `#d97706`） | `--c-gold` / `--c-warning` |
| 错误 / 危险 | `#f87171` | `#dc2626`（强对比 `#b91c1c`） | `--c-error` / `--c-error-strong` |
| 主正文 | `rgba(226, 232, 240, 0.88)` | `rgba(15, 23, 42, 0.88)` | `colorText` |
| 次级文案 | `rgba(148, 163, 184, 0.85)` | `#334155` / `rgba(71, 85, 105, 0.9)` | `--text-secondary` |
| 三级 / 静音指标 | `rgba(148, 163, 184, 0.82)` | `#475569` | `colorTextTertiary` / `.m-card-value.is-muted` |

### 表面分层与 GPU 显存纪律

- **Level-1 卡片高不透明表面**：页面底 `<` 容器 `<` 悬浮层靠亮度与 `1px` 细描边分层（暗色零外投阴影，`--card-shadow: inset 0 1px 0 rgba(255,255,255,0.07)`）。**大面积卡片、桌面侧栏、表格容器严禁叠加 `backdrop-filter`**，避免巨型图层触发 GPU 显存驱逐与滚动掉帧。
- **小面积浮层按需毛玻璃**：仅 `Modal`、`Drawer`、`Popover` 与登录壳层等小面积悬浮元素保留 `backdrop-filter`。

## Tailwind CSS v4、LightningCSS 与分包样式架构

- **Tailwind v4 + LightningCSS Safari 前缀**：`vite.config.ts` 启用 `@tailwindcss/vite` 并配置 LightningCSS 编译目标：

```ts
css: {
  lightningcss: {
    // 保留标准 backdrop-filter 并为 Safari 16-17 自动生成 -webkit-backdrop-filter 前缀
    targets: { chrome: 111 << 16, firefox: 113 << 16, safari: 16 << 16 },
  },
}
```

- **核心与路由样式拆分**：
  - `src/index.css` 严格控制在 **500 行门禁以内**（当前 418 行），只放全局暗色变量、焦点环、等宽数字（`tabular-nums`）与基础复位；亮色覆盖在 `src/styles/theme-light.css`，布局与间距标尺统一取自 `src/styles/tokens.css`（`--shell-header-h`、`--shell-sider-w`、`--space-1..6`、`--radius-control`、`--radius-card`）。
  - 业务模块样式（`dashboard`、`monitor`、`im`、`ai`、`cc`、`ticket`、`auth` 等）全部挂在 `src/router/index.tsx` 的 `routeStyles` 懒加载器中，随对应路由 Chunk 并行加载，不污染首屏 CSS。
- **离线无外链字体**：全程使用本地系统无衬线与等宽字体栈（`tabular-nums`），保障内网/离线环境首屏零字体阻塞。

## 定稿（Dinggao）光学动效组件与直接导入规范

`src/components/dinggao/` 提供 9 个基于 Canvas 2D 与弹簧阻尼物理（`motion-math.ts`）的高精度交互组件：

| 组件 | 典型落点 | 作用 |
|-----|---------|------|
| `SpecularBeamFrame` | `AuthShell`、`CommandPalette`、`SpaceResult`、AI 对话框、IM 输入栏 | 沿圆角周长运行的镜面高光光束边框 |
| `HarmonicWaveField` | 仪表盘、个人中心、`SpaceResult` | 低频谐波背景光场 |
| `PrecisionDampedDial` | `MonitorGaugeCard`、Redis/IM/CC 统计页 | 物理阻尼指针表盘 |
| `FluidToggle` | 用户/设置/模型/配额/网关/BPM/IM/CC 开关 | 流体形变开关 |
| `DynamicIslandPill` | 网关/PostgreSQL/Redis/服务器监控、CC 工作台 | 灵动岛状态胶囊 |
| `AiThinkingPill` / `GyroOrb` | AI 助手思考态与悬浮球 | AI 实时思考脉冲与陀螺光球 |
| `LiquidActionPill` / `VernierScrubber` | 系统设置操作胶囊、AI 配额/Agent 参数微调 | 液态动作按钮与游标精密刻度滑块 |

### 严禁在布局壳与入口组件中使用 Barrel 导入

`src/components/dinggao/index.ts` 是便利桶文件，但**在 `MainLayout`、`AuthShell`、`CommandPalette`、`SpaceResult` 或首屏关键路径中，必须直接导入具体子文件，禁止从 `@/components/dinggao` 桶导入**：

```tsx
// ✅ 正确：外壳/登录/命令面板直接导入单文件，避免把全部 9 个 Canvas 组件拽入首屏 Chunk
import SpecularBeamFrame from '@/components/dinggao/SpecularBeamFrame'
import HarmonicWaveField from '@/components/dinggao/HarmonicWaveField'

// ⚠️ 仅允许在已懒加载的业务子页面按需使用（或统一直接导入）
import { FluidToggle, VernierScrubber } from '@/components/dinggao'
```

## WebGL2 Liquid Glass 引擎与省电调度

`src/components/liquid-glass/engine.ts` 实现单共享 WebGL2 上下文折射引擎：页面上所有玻璃表面共享**唯一一个 WebGL2 context**，渲染后将结果 blit 到各自轻量 2D `<canvas>`，彻底避免触发浏览器的 WebGL 上下文数量上限（通常为 8–16 个）。

### 按需渲染与自动降级

1. **静止零 GPU 消耗**：动画循环仅在弹簧运动、表面标记 dirty 或光标高光变化时运行；静止帧自动停止 `requestAnimationFrame`，且与上一帧结果一致时跳过 GPU 提交。
2. **三件套节能护栏（覆盖 `dinggao/*` 与 `liquid-glass/*`）**：
   - **`IntersectionObserver`**：组件滚出视口时立即暂停绘制，回到视口再恢复。
   - **`visibilitychange`**：浏览器标签页切到后台（`document.hidden`）时暂停所有 Canvas/WebGL 渲染循环。
   - **`prefers-reduced-motion: reduce`**（`usePrefersReducedMotion.ts`）：所有弹簧直接冻结在目标态，关闭持续波形与描边扫描动画。
3. **WebGL2 不可用兜底**：探测不到 WebGL2 或发生 context lost 时自动回退到纯 CSS 样式（如移动 Dock 的 `[data-glass-off]` 规则），业务功能不受任何影响。

## 认证页毛玻璃约定（`src/styles/auth-pages.css`）

登录页、注册页、忘记/重置密码页及 OAuth 授权确认页统一共用 `src/styles/auth-pages.css` 中的 `--login-shell-backdrop` 变量（暗色 `blur(20px) saturate(1.4)`，亮色 `blur(20px) saturate(1.5)`）：

```css
/* src/styles/auth-pages.css */
.auth-shell-card {
  --login-shell-backdrop: blur(20px) saturate(1.4);
  -webkit-backdrop-filter: var(--login-shell-backdrop);
  backdrop-filter: var(--login-shell-backdrop);
}
```

新增独立认证或授权落地页时，复用 `AuthShell`（内含 `SpecularBeamFrame`）与 `--login-shell-backdrop`，不要自造平行毛玻璃类或覆盖登录/结果页的深空品牌基调。

## 视觉与主题自检清单

- [ ] 暗色与亮色模式下文字与徽章均满足 WCAG 2.1 AA 对比度，无硬编码 `#3b82f6` 或仅适配暗色的内联底色
- [ ] 使用 `tokens.css` / `index.css` CSS 变量与 `ListPageShell` 骨架，大卡片无全宽 `backdrop-filter`
- [ ] 外壳与常驻组件直接导入 `@/components/dinggao/<Component>`，不走桶文件
- [ ] 新增 Canvas / 动效组件接入 `IntersectionObserver`、`visibilitychange` 与 `usePrefersReducedMotion`
- [ ] `message` / `modal` / `notification` 统一走 `@/utils/feedback`
- [ ] `1280px` 桌面端与 `390px` 移动端均无横向溢出
