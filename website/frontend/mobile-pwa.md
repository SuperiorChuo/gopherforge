---
title: 移动端 /m 与 PWA 开发
description: GopherForge 管理员随身控制台（/m）路由架构、44px 触控与防缩放规范、WebGL2 Liquid Glass 滚动性能设计、Capacitor 原生壳适配与子路径安全 PWA 指南。
---

# 移动端 `/m` 与 PWA 开发

GopherForge 在同一套前端工程内提供独立的管理员随身控制台（`/m/*`），聚焦「审批处理、工单响应、运行告警、安全审计、组织目录只读查询」等高频移动场景。移动端与桌面端共用后端 `/api/v1/*` 接口、Redux `auth` 状态和强制改密/认证守卫，但拥有独立的轻量化外壳、样式与 PWA 离线能力。

## 架构与路由布局

### 壳层与 27 个 `/m/*` 业务路由

移动端路由在 `src/router/index.tsx` 中挂载于独立的 `/m` 路由树，不拉取桌面端 `MainLayout` 依赖树（`Layout`/`Menu`/`Dropdown` 等大组件）：

- **独立登录入口 `/m/login`**：复用桌面端登录页（账号密码 / 验证码 / TOTP / Passkey），登录后默认跳回 `/m`，且不预取桌面 `MainLayout`。
- **`MobileLayout`（`src/pages/mobile/MobileLayout.tsx`）**：承载 27 个需登录的业务子路由（含 `/m/tasks/:id`、`/m/tickets/:id` 详情动态路由），底部固定 4 个一级导航 Tab，顶部提供自动回退按钮（`mobileBackPath`）、页面标题（`mobileTitleKey`）、主题切换与退出。
- **共享认证与安全守卫**：直接复用 `<AccountBootstrap key={token} />` 与懒加载 `<RequiredPasswordChange mobile />`，确保首次登录强制改密、token 无感刷新与桌面端语义 100% 一致。

| 底部 Tab / 分组 | 路由路径 | 权限与能力 | 配套 i18n 分片 |
|----------------|---------|-----------|--------------|
| **态势** | `/m` | 待办/工单/未读/健康概览卡片 | `['mobile']` |
| **工作台** | `/m/workbench` | 5 组 21 个快捷入口（`WORKBENCH_GROUPS`） | `['mobile']` |
| **处理（工作台）** | `/m/tasks`、`/m/tasks/:id`、`/m/bpm/start`、`/m/bpm/instances` | 审批待办/详情/在线发起/我的申请 | `['mobile', 'bpm']` |
| **处理（工作台）** | `/m/tickets`、`/m/tickets/:id` | 工单建单、接单、回复 | `['mobile', 'ticket']` |
| **消息 / 公告** | `/m/inbox`、`/m/notices` | 站内信读信标已读、公告只读 | `['mobile']` / `['mobile', 'system']` |
| **运行（工作台）** | `/m/ops/health`、`/m/ops/alerts`、`/m/ops/jobs`、`/m/ops/online` | 服务健康、活跃告警、失败任务、在线用户踢人 | `['mobile', 'monitor']` |
| **安全（工作台）** | `/m/security/login`、`/m/security/events`、`/m/security/operation`、`/m/security/audit` | 登录/安全/操作/审计只读检索 | `['mobile', 'system']` |
| **组织与系统（只读）** | `/m/directory/{users,roles,depts,tenants}`、`/m/catalog/{files,dicts,templates}` | 组织目录与文件/字典/模板只读查看 | `['mobile', 'system']` |
| **我的** | `/m/me`、`/m/me/password`、`/m/me/totp`、`/m/me/logins` | 密码修改、2FA TOTP 绑定、最近登录 | `['mobile']` |

> [!TIP]
> 站内信、通知铃铛或原生推送携带桌面端链接（如 `/ticket?id=7`、`/bpm/tasks?taskId=12`、`/monitor/alerts`）时，统一由 `resolveMobileDeepLink()`（`src/pages/mobile/deeplink.ts`）翻译为对应的 `/m/*` 路由，避免在手机端误跳桌面端或被踢回首页。

### Capacitor 原生壳集成（`src/pages/mobile/native.ts`）

同一套 `/m` 前端可通过 `npm run cap:sync` 封装进 Capacitor iOS/Android 容器：

- `isNativeApp()`：通过 `Capacitor.isNativePlatform()` 识别原生运行态，并在 `<html>` 写入 `data-native-app="1"`，自动跳过浏览器 Service Worker 注册与 PWA 安装横幅。
- `syncNativeStatusBar(mode)`：随亮暗主题同步原生状态栏图标色调与 Android 背景色（`#0a0b14` / `#f8fafc`）。
- `attachNativeAppListeners()`：接管 Android 物理返回键（优先走 `mobileBackPath(location.pathname)`，次之 `navigate(-1)`）与原生 `appUrlOpen` Deep Link。

## 移动端人机工程学与样式规范（`src/pages/mobile/mobile.css`）

移动端样式完全独立于桌面控制台（仅在 `MobileLayout` 挂载时随 chunk 加载），严格遵循以下触控与无障碍约束：

| 规范项 | 仓库实现 | 原因 |
|-------|---------|------|
| **最小触控热区 ≥ 44px** | `.m-link-btn` / `.m-input` 强制 `min-height: 44px`；底部 `.m-tab` 为 `min-height: 50px`；`.m-touch-btn.ant-btn` 为 `min-height: 42px` | 满足 Apple HIG 与 WCAG 2.5.8 触控目标尺寸，杜绝误触 |
| **输入框 16px 防自动缩放** | `.m-input` 固定 `font-size: 16px` | iOS Safari 聚焦 `< 16px` 输入框会强制放大视口，导致布局错位 |
| **安全区与动态视口** | `.m-app` 使用 `min-height: 100dvh`、`overflow-x: clip`，顶部与底部 Dock 叠加 `env(safe-area-inset-top/bottom, 0px)` | 适配刘海屏、灵动岛、Home Indicator 及 Safari 底部工具栏伸缩 |
| **单一离线提示条** | `src/App.tsx` 中桌面 `<OfflineBanner />` 对 `/m/*`（除 `/m/login` 外）返回 `null`，由 `MobileLayout` 渲染内联离线 `<Alert />` | 防止移动离线时顶栏固定条与内联提示双渲染重叠 |
| **精准指针 Hover 隔离** | 仅在 `@media (hover: hover) and (pointer: fine)` 下启用 hover 样式，触屏按下反馈用 `:active { transform: scale(0.985) }` | 避免移动端点击后 hover 态“粘滞” |
| **等宽数字与减动效** | KPI 数值、时间戳、恢复码启用 `font-variant-numeric: tabular-nums`；`@media (prefers-reduced-motion: reduce)` 关闭骨架屏与按压缩放 | 数值对齐不跳动，尊重系统无障碍偏好 |

## GPU 预算与 Liquid Glass 液态玻璃工艺

移动 GPU 带宽与显存远低于桌面端，全宽滚动容器叠加 CSS `backdrop-filter` 极易触发双重帧缓冲读回（readback）并导致掉帧。`MobileLayout` 与 `mobile.css` 采用分层降级策略：

1. **WebGL2 `<GlassLens>` 底部 Dock + `data-glass-off` 兜底**：
   - 挂载时通过 `Boolean(getGlassEngine())` 探测 WebGL2 引擎可用性。
   - **WebGL2 可用时**：`<nav data-glass-host="" className="m-tabbar isolate">` 使用高不透明表面（`rgba(18, 20, 36, 0.92)` / 亮色 `rgba(255, 255, 255, 0.92)`），**不叠加全宽 CSS `backdrop-filter`**，由单共享上下文 `<GlassLens>` 绘制折射滑块，彻底消除滚动期双重读回。
   - **WebGL2 不可用或上下文丢失时**：自动挂上 `data-glass-off=""` 并切回半透明毛玻璃 CSS 兜底（`.m-tabbar[data-glass-off]` 启用 `backdrop-filter: blur(16px) saturate(1.4)`）。
2. **顶栏次级胶囊零 `drawDom` 开销**：顶栏返回按钮与主题/退出胶囊统一使用 `material="tinted"` 与 `MOBILE_GLASS_SECONDARY`（`src/pages/mobile/nav.ts`），仅做轻量着色描边，滚动时零 DOM 截屏快照开销。
3. **浮层与强改密卡片禁模糊**：`.m-force-card`、`.m-sheet-card` 显式声明 `backdrop-filter: none`（纯不透明卡片），确保弹出键盘和滚屏时的帧率稳定。
4. **背景光晕跳过采样**：`.m-app-glow` 与 `.m-tabbar` 标注 `data-glass-skip=""`，防止液态玻璃采集自身引发递归失真。

```tsx
// src/pages/mobile/MobileLayout.tsx 底部 Dock 的双模式切换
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
  {/* 4 个 role="tab" 导航按钮 */}
</nav>
```

## 子路径安全 PWA（`public/sw.js` + `pwa.ts` + `manifest.webmanifest`）

GopherForge 需要同时支持根路径部署（`/`）与 GitHub Pages 等子路径部署（`VITE_BASE=/gopherforge/`）。PWA 全链路严禁写死根绝对路径：

### 1. 相对路径 `public/manifest.webmanifest`

所有入口、作用域、快捷方式与图标均采用相对路径（`./`），由浏览器按 `manifest.webmanifest` 所在目录自动解析（且不硬编码绝对 `id`）：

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

### 2. Service Worker 作用域派生与缓存安全规则（`public/sw.js`）

`src/pages/mobile/pwa.ts` 仅在生产构建且非原生壳时通过 `withBaseUrl('sw.js')` 与 `{ scope: withBaseUrl('/') }` 注册 Service Worker。`public/sw.js` 内部遵循以下铁律：

- **自动推导部署子路径**：通过 `new URL(self.registration.scope).pathname` 计算 `BASE_PATH`（如 `/` 或 `/gopherforge/`），动态拼出 `SHELL_URL`（`index.html`）、`ASSETS_PREFIX`（`assets/`）、`ICONS_PREFIX`（`icons/`）和 `PRECACHE` 列表。
- **版本化缓存与自动驱逐**：预缓存 `gak-m-precache-v3` 与运行期缓存 `gak-m-runtime-v3` 分离；`activate` 阶段自动清理一切非当前版本缓存并执行 `self.clients.claim()`。
- **敏感与动态路径严格旁路（`shouldBypass`）**：同时对根路径和 `BASE_PATH` 前缀路径放行 `/api/`、`/uploads/`、`/im/ws`、`/runtime-config.js` 和 `/version.json`——**绝不缓存鉴权响应、业务接口、运行期注入配置或版本检测文件**。
- **有界 FIFO 哈希资源缓存**：仅对 `/assets/*` 与 `/icons/*` 走 cache-first，上限 **60 条 FIFO**（`MAX_RUNTIME_ENTRIES = 60`）；若网关对缺失 chunk 返回了 `text/html` 的 SPA 回退页（`isHtmlFallback`），**拒绝写入缓存**，防止旧 HTML 污染 JS/CSS 缓存槽。
- **HTML 专属应用壳校验**：`req.mode === 'navigate'` 走 network-first；仅当 `res.ok && !res.redirected && contentType.includes('text/html')` 时才更新 `SHELL_URL`，避免 302 重定向或 JSON 错误覆盖离线壳；离线时回退缓存的 `index.html`，无缓存时返回内置 503 离线提示页。

### 3. 安装引导提示（`pwa.ts`）

`listenForInstallPrompt()` 拦截 `beforeinstallprompt` 并派发 `gak-pwa-ready` 事件，由 `MobileLayout` 展示一次性「添加到手机主屏幕」提示条；用户点「暂不」后写入 `sessionStorage.setItem('gak_pwa_dismissed', '1')`，当前会话不再打扰；已以独立模式（`isStandaloneDisplay()`）运行时自动隐藏。

## 移动端与 PWA 回归验证

所有子路径 PWA 契约均由自动化测试守护：

```bash
cd microservices/web

# 1. 验证 manifest 相对路径、sw.js 子路径派生、旁路清单、60 条 FIFO 驱逐与 HTML 壳校验
npm test

# 2. 在 390×844 移动端视口全量巡检全部 /m/* 路由（零 pageerror / 零 ErrorBoundary / 零后端泄漏）
npm run test:demo
```

更多测试层说明见[前端测试、Lint 与 React Compiler](/frontend/testing)，路由与导航工具见[页面开发规范](/frontend/page-dev)。
