---
title: 前端架构总览
description: GopherForge 前端单页应用技术栈、目录结构、构建与质量门禁脚本，以及完整前端开发手册导航。
---

# 前端架构总览

GopherForge 前端是**单页应用**（SPA），与后端 12 个 Go API 服务经 Traefik 网关统一交互。本组手册覆盖完整前端开发链路：技术栈与目录、请求层、路由与权限、页面规范、国际化按需分包、移动端 `/m` 与 PWA、状态、主题与动效、测试与 React Compiler，以及在线演示模式。后端模块见[功能模块](/modules/auth)。

## 技术栈

| 层 | 选型 | 说明 |
|----|------|------|
| 框架 | **React 19** + TypeScript 7 | 函数组件 + Hooks，生产构建启用 **React Compiler 1.0** 自动记忆化 |
| 构建 | **Vite 8** + Tailwind CSS 4 | `@` 别名指向 `src/`，LightningCSS Safari 前缀，按路由与业务域懒加载拆分，构建期 gzip-9 预压缩 |
| UI | **Ant Design 6** + 定稿/Liquid Glass | `ConfigProvider` 双主题 + 持久化 CSS-in-JS 缓存，移动端搭配 WebGL2 液态玻璃 |
| 国际化 | **i18next 26** + react-i18next 17 | message-as-key（中文 0 kB 词典）+ 9 个英文业务域按需分片 |
| 状态 | **Redux Toolkit 2** + react-redux | 仅存全局共享态（认证），列表与局部状态用 `useTableQuery` / `useState` |
| 路由 | **react-router-dom 7** | 静态路由表 + `lazyLoad()` 并行拉取页面 JS、CSS 与英文分片 |
| 校验与测试 | **oxlint** + Node Test + Playwright | `npm run lint`（505 文件零警告）、`npm run lint:i18n`、78 项 Node 单测与多层 E2E |

## 目录结构（`microservices/web/src/`）

| 目录 | 职责 |
|------|------|
| `api/` | 按后端模块分的接口封装（`auth.ts` / `bpm/` / `monitor/` / `system/` …）与 OpenAPI 生成类型 `api/generated/schema.d.ts` |
| `components/` | 公共组件（`common/`、`canvas/`、`bpm/`、`ticket/`、`cc/`、`monitor/`、`dinggao/`、`liquid-glass/`） |
| `demo/` | 演示模式（`VITE_DEMO=1`）15 模块 648 端点假数据适配器，正常构建静态消除 |
| `hooks/` | 自定义 Hooks（`useTableQuery`、`useUserNameMap`、`usePermission`、`useUrlParams`、`useCrudModal`、typed store hooks） |
| `i18n/` | `init.ts` 按需分片加载器、`LocaleContext.ts` 与 `en/*.json` 9 域英文词典 |
| `layouts/` | `MainLayout`：侧栏、顶栏、主题/语言切换、多标签栏、路由守卫与菜单定义 `menu-defs.tsx` |
| `pages/` | 底座与横向引擎页面：核心 `dashboard` / `login` / `system` / `monitor` / `oauth` / `profile` / `mobile`（`/m/*`） / `result`，及横向引擎 `ai` / `bpm` / `cc` / `im` / `ticket` |
| `router/` | 静态路由表 `index.tsx`、`lazyLoad.tsx` 与路由↔权限码映射 `route-permissions.ts` |
| `store/` | Redux Toolkit store 与 slices（`slices/authSlice.ts`） |
| `styles/` | 令牌 `tokens.css`、亮色覆盖 `theme-light.css`、认证壳 `auth-pages.css` 及 `routes/` 路由懒加载样式 |
| `theme/` | 双主题上下文 `ThemeContext.ts` 与防切页重编译缓存 `persistentStyleCache.ts` |
| `types/` | 全局 TS 类型（`PageRequest` / `PageResponse` / `ApiResponse` / 实体定义） |
| `utils/` | `request.ts`（Axios 与跨标签 401 刷新）、`feedback.ts`、`baseUrl.ts`、`ccSocket.ts`、`sse.ts` 等 |
| `App.tsx` | 应用组装：Store → 主题 → 语言 → Persistent Style Cache → ConfigProvider → Router |
| `main.tsx` | 入口：i18n 初始化、演示模式门控 + `createRoot` |

## 常用构建与验证命令

```bash
cd microservices/web

npm run dev              # 本地开发（Vite HMR，默认端口 5174）
npm run dev:lan          # 局域网访问（--host 0.0.0.0 --port 13200）
npm run build            # 提交前必过：tsc -b（类型检查）+ vite build（含 React Compiler 与 gzip 预压缩）
npm run lint             # oxlint（0 errors & 0 warnings）
npm run lint:i18n        # 全量 i18n 零泄露 / 零孤儿 / 分片归属校验
npm test                 # 78 项 Node 原生单元测试
npm run test:demo        # 114 路由 + 9 英文分片无后端 Playwright 验收
npm run preview          # 预览构建产物
```

- `vite.config.ts`：`base` 由 `VITE_BASE` 决定（部署到 GitHub Pages 子路径时为 `/gopherforge/`）；`@` 别名；构建时对懒加载路由包做拆分，并将 React 核心（`react-vendor`）、地图 GeoJSON（`geo-data`）、`sip.js`（`sip`）与 AntD 图标（`icons`）按长缓存策略独立分组。
- 演示模式构建：`VITE_DEMO=1 VITE_BASE=/gopherforge/ npm run build`，见[演示模式](/frontend/demo)。

## 与后端如何协作

1. **统一入口**：所有 `/api/v1/*` 请求打到 Traefik 网关，由网关按路径前缀路由到对应服务（见[架构总览](/guide/architecture)）。
2. **响应信封**：后端统一返回 `{ code, message, data }`，前端 Axios 拦截器解包成 `data`，`code !== 200` 自动报错——业务代码永远拿不到 `code`（见[请求层](/frontend/request#封装惯例)）。
3. **分页约定**：请求带 `{ page, page_size }`，响应 `data` 内是 `{ list, total, page, page_size }`。
4. **OpenAPI 类型契约**：通过 `npm run api:types` 生成 `src/api/generated/schema.d.ts`，新增接口优先使用 `Schema<'...'>`（见[请求层·封装惯例](/frontend/request#封装惯例)）。
5. **菜单与权限由后端下发**：侧栏菜单来自 `/user/menus`（RBAC 已过滤），按钮级权限用 `usePermission`（见[路由与权限](/frontend/routing)）。

## 手册导航

- 基础机制：[请求层与 API 封装](/frontend/request) · [路由与权限](/frontend/routing) · [状态管理](/frontend/state)
- 工程规范：[页面开发规范](/frontend/page-dev) · [国际化与路由按需分包](/frontend/i18n) · [主题、视觉令牌与动效工程](/frontend/theme)
- 专项能力：[移动端 `/m` 与 PWA 开发](/frontend/mobile-pwa) · [前端测试、Lint 与 React Compiler](/frontend/testing) · [演示模式](/frontend/demo)
