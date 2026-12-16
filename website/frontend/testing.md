---
title: 前端测试、Lint 与 React Compiler
description: GopherForge 前端静态质量门禁（oxlint / lint:i18n / tsc）、生产专用 React Compiler 架构，以及从 Node 单元测试到全栈网关 E2E 的完整测试金字塔。
---

# 前端测试、Lint 与 React Compiler

GopherForge 前端在提交与发布链路中坚持「静态零警告 + 生产自动记忆化 + 五层自动化测试金字塔」：快速反馈交给 Oxc/oxlint 与 Node 原生测试，复杂组件竞态与离线子路径回归交给无后端 Playwright 夹具，端到端鉴权与业务闭环交给网关全栈 E2E。后端测试与契约体系见[测试与契约守护](/guide/testing-contracts)。

## 静态质量门禁（提交前必过）

在 `microservices/web/` 下执行以下三条命令，全部必须 **0 errors & 0 warnings**：

```bash
cd microservices/web

npm run lint            # oxlint：全量 505 个文件 / 116 条规则（约 1 秒），要求 0 errors & 0 warnings
npm run lint:i18n       # scripts/i18n/check.mjs：257 个 .tsx + 6 个元数据 .ts，零泄露/零孤儿/零错位
npx tsc -b --noEmit     # TypeScript 7.0 工程引用严格类型检查（npm run build 亦包含 tsc -b）
```

### `oxlint` 规则与零 bailout 纪律（`.oxlintrc.json`）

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

编写组件与 Hooks 时必须遵守以下铁律，**禁止使用注释绕过或关掉规则**：

1. **零 `set-state-in-effect` 与纯度违规**：不要在 `useEffect` 里同步 `setState` 做派生状态（应在渲染期派生，或如 `CommandPalette.tsx` 使用 React 官方推荐的 `prevOpen !== open` 条件重置模式）；不要在渲染期读写 `ref.current`，防止触发 React Compiler bailout。
2. **遵守 Fast Refresh 导出边界（`react/only-export-components`）**：组件 `.tsx` 文件只导出 React 组件（及常量/类型）；纯工具函数、解析器、类型构造器拆到同级 `.ts` 文件（例如 `AiCodeBlock.tsx` 与 `aiPreviewUtils.ts`、`CommandPalette.tsx` 与 `commandPaletteSearch.ts`）。这同时让 Node 单元测试无需 DOM 即可直接 `import` 纯逻辑模块。
3. **唯一白名单边界**：`.oxlintrc.json` 仅对原样引入的 MIT 协议第三方 WebGL2 引擎目录 `src/components/liquid-glass/**` 配置了窄范围 `overrides`，业务代码严禁新增豁免。

## React Compiler 生产构建配置（`vite.config.ts`）

项目已接入 **`babel-plugin-react-compiler@1.0.0`**（经 `@rolldown/plugin-babel` + `@vitejs/plugin-react` 的 `reactCompilerPreset()`），在生产构建阶段为组件与 Hooks 自动生成细粒度记忆化代码，减少手写 `useMemo`/`useCallback` 漏配带来的重渲染。

### 为什么用 `buildOnly(...)` 仅在生产构建启用？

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
    // React Compiler 自动记忆化：仅生产构建生效，并行 worker + 排除纯非 React 目录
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

这样设计有三个关键原因：

1. **兼容对象解构配置**：`vite.agent.config.ts` 直接通过 `{ ...app }` 解构 `vite.config.ts` 的默认导出对象，因此不能把 `vite.config.ts` 改为函数形式（`({ command }) => ...`）；通过 `buildOnly()` 统一给插件对象（含 `Promise<Plugin>` 与插件数组）挂载 `apply: 'build'` 即可精确控制生效时机。
2. **开发与组件测试保持 Oxc 极速冷启动**：`npm run dev` 和 `npm run test:agent-components` 完全走 Vite 8 / Oxc 原生转译，避免 Babel worker 在冷启动时与依赖预构建争抢 CPU。
3. **控制构建耗时**：生产编译启用 `parallel: true`，并排除无 JSX/Hook 的 `node_modules` 及 `src/{api,demo,types,store}` 目录；配合同文件中的 `precompressStaticAssets()`（gzip level 9 预压缩静态资源，刻意跳过 `.html` 与 `version.json` 以便容器 `40-runtime-config.sh` 启动期注入），兼顾构建速度与运行时零动态压缩开销。

## 前端五层测试金字塔

| 测试层级 | 精确命令 | 用例规模 | 是否需要后端 | 核心覆盖范围 |
|---------|---------|---------|:-----------:|-------------|
| **1. Node 单元测试** | `npm test` | **78 用例**（17 文件，~0.5s） | 否 | 跨标签 token 刷新锁、⌘K 搜索与拼音匹配、i18n 9 分片加载、子路径 PWA/SW、表格 SWR 查询、AI 预览 CSP、Passkey/WebAuthn、SIP WebPhone、画布布局与动效数学 |
| **2. 账号引导与强制改密 E2E** | `GAK_ACCOUNT_PREVIEW=1 npm run test:account` | **43 用例**（3 文件） | 否（HTTP 夹具） | 首次登录强制改密、桌面与手机端密码策略校验、`AccountBootstrap` 竞态防回退、个人中心 TOTP 状态 |
| **3. Agent 浏览器组件 E2E** | `npm run test:agent-components` | **18 用例**（2 文件 × 桌面/移动双视口） | 否（零代理夹具） | Agent 详情页快速切换竞态取消、事件流尾批追加与重试游标保持、未声明写请求与外链网络阻断 |
| **4. Demo 全路由 + 英文分片 E2E** | `npm run test:demo` | **9 套巡检**（3 文件，覆盖 **114 路由**） | 否（`VITE_DEMO=1`） | GitHub Pages `/gopherforge/` 子路径登录与深链、全部桌面/移动/公开路由零报错、9 个 `en/` 分片按需加载与零中文 Chrome 泄露 |
| **5. 全栈网关 E2E** | `npm run test:e2e` | **454 网关用例**（31 文件；含隔离 Agent 组件用例共 **472**） | 是（`:8000` 全栈） | 真实网关鉴权刷新、2FA TOTP 全流程、英文全栈冒烟、AI/BPM/CC/IM/工单升级闭环、表格几何/裁切/横向溢出/移动视口扫描 |

> [!NOTE]
> 仓库还提供 `npm run test:components`（`playwright.components.config.ts`，端口 `4179`）用于运行除 Agent 专属双视口套件外的其他组件级浏览器夹具测试。

### 层级 1：Node 原生单元测试（`npm test`）

底层执行 `node --test --experimental-strip-types scripts/*.test.mjs`，无需打包器或 Jest/Vitest 适配层即可直接运行 `.ts` 纯模块：

- `scripts/request-refresh.test.mjs`：Web Locks / IndexedDB / localStorage 三级刷新租约、单飞合并与旧双键迁移。
- `scripts/command-palette.test.mjs`：7 类实体权限门控、拼音首字母、去重、防抖与 `AbortSignal` 取消。
- `scripts/i18n-shards.test.mjs`：`domainsForPath()` 全路由映射、中文 0 kB 零请求、英文按需合并与 `en/core.json <= 55 KiB` 体积门禁。
- `scripts/web-demo-subpath-pwa.test.mjs`：`withBaseUrl()`、`manifest.webmanifest` 相对路径、VM 沙盒内验证 `public/sw.js` 60 条 FIFO 与旁路规则、跨模块硬编码根路径链接静态扫描。
- `scripts/table-query.test.mjs`、`scripts/ai-preview-utils.test.mjs`、`scripts/auth-password-state.test.mjs`、`scripts/password-policy.test.mjs`、`scripts/webauthn.test.mjs`、`scripts/webphone-store.test.mjs`、`scripts/canvas-layouts.test.mjs`、`scripts/dinggao-motion.test.mjs`、`scripts/route-permissions.test.mjs`、`scripts/gateway-dashboard.test.mjs` 及 Agent 系列 3 个单测文件。

### 层级 2：账号引导与强制改密 E2E（`test:account`）

```bash
# 先构建生产产物，再以预览模式跑完 43 条账号安全夹具测试
npm run build
GAK_ACCOUNT_PREVIEW=1 npm run test:account
```

配置文件 `playwright.password.config.ts` 在 `127.0.0.1:14283` 上启动预览服务（禁用 Service Worker），并发 3 个 worker 跑 `e2e/account-bootstrap.spec.ts`、`e2e/forced-password.spec.ts` 与 `component-e2e/profile-totp-status.spec.ts`，验证桌面和 `/m` 移动端在改密、字节长度校验、延迟资料响应回写时的严格一致性。

### 层级 3：Agent 浏览器组件 E2E（`test:agent-components`）

```bash
npm run test:agent-components
```

该命令先运行 `tsc -p tsconfig.agent.json` 校验隔离测试类型，再通过 `playwright.agent.config.ts` 启动 `vite.agent.config.ts`（`proxy: {}`、`hmr: false`、`VITE_DEMO=0`，彻底阻断向本地网关透传未声明请求），在 **`chromium-desktop`（1280×900）** 与 **`chromium-mobile`（390×844）** 双视口下运行 `component-e2e/agent-detail-race.spec.ts` 与 `e2e/agent-events.component.spec.ts` 共 **18 条测试**，并由自定义 `e2e/agent-components.reporter.ts` 校验 18/18 必过用例全部通过。

### 层级 4：Demo 全路由 + 英文分片 E2E（`test:demo`）

```bash
npm run test:demo
```

`playwright.demo.config.ts` 自动以 `VITE_DEMO=1 VITE_BASE=/gopherforge/` 构建产物、执行 `node scripts/prerender-spa.mjs` 并在 `127.0.0.1:4177/gopherforge/` 启动预览，运行 `demo-e2e/` 下全部 3 个规范文件：

- **`demo-e2e/entry.spec.ts`**：验证 `/gopherforge/` 子路径登录、守卫重定向不重复拼接 base、跨模块链接不逃逸子路径。
- **`demo-e2e/demo-routes.spec.ts`**：基于 `e2e/routes.ts` 自动发现并遍历 **114 条真实路由**（桌面业务路由 + 27 条移动 `/m/*` 路由 + 8 条公开认证/结果页），断言零 `pageerror`、零 `ErrorBoundary`、零真实后端 HTTP/WebSocket 请求泄漏，并核对核心业务页（OpenAPI、审计链、组织架构、Edge Certs、AI/IM/CC）数据渲染。
- **`demo-e2e/en-locale.spec.ts`**：校验默认 `zh` 模式下 **0 个英文分片**被请求；切换到 `en` 后跨越 10 条代表性路由按需命中全部 9 个 `en/*.json` 分片且可见 Chrome 零中文残留。

### 层级 5：全栈网关 E2E（`test:e2e`）

先按[本地开发指南](/guide/local-dev)启动完整 Docker Compose 栈（Traefik 网关在 `:8000`），再运行：

```bash
# 安装 Chromium（首次）
npm run test:e2e:install

# 全量运行（e2e/global-setup.ts 自动登录写入 storageState）
E2E_BASE_URL=http://127.0.0.1:8000 npm run test:e2e

# 按需运行单个关键链路（例如英文全栈冒烟或 2FA TOTP 闭环）
E2E_BASE_URL=http://127.0.0.1:8000 npx playwright test e2e/en-locale-smoke.spec.ts e2e/totp-flow.spec.ts
```

核心全栈用例涵盖：
- 安全与国际化：`en-locale-smoke.spec.ts`、`totp-flow.spec.ts`、`auth-refresh.spec.ts`、`login.spec.ts`、`login-feedback.spec.ts`。
- 横向业务闭环：`ai-studio-flow.spec.ts`、`bpm-upgrade-flow.spec.ts`、`cc-upgrade-flow.spec.ts`、`im-desk-flow.spec.ts`、`ticket-upgrade-flow.spec.ts`、`notify-monitor-upgrade.spec.ts`、`codegen.spec.ts`、`agent-events.spec.ts`。
- 视觉与布局巡检：`layout-scan.spec.ts`、`mobile-scan.spec.ts`、`table-geo.spec.ts`、`clip-scan.spec.ts`、`hoverflow.spec.ts`、`fixed-scan.spec.ts`。
