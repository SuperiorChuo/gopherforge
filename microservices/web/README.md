# GopherForge Web Console (`microservices/web` · `v2.5.0`)

> 完整前端工程手册见文档站：[前端架构总览](https://superiorchuo.github.io/gopherforge/docs/frontend/overview.html) · [测试、Lint 与 React Compiler](https://superiorchuo.github.io/gopherforge/docs/frontend/testing.html) · [移动端 `/m` 与 PWA](https://superiorchuo.github.io/gopherforge/docs/frontend/mobile-pwa.html)。

本目录是 GopherForge 全部 **12 个微服务**共用的企业级 React 管理控制台与移动端 `/m` 工作台，支持真实网关模式、离线演示模式（GitHub Pages Demo）与 Capacitor 8 原生移动端壳打包。

## 技术栈

| 类别 | 选型与版本 |
|------|-----------|
| 核心框架 | React `19.3`（启用 `babel-plugin-react-compiler`）· TypeScript `5` · React Router `7` |
| UI 与可视化 | Ant Design `6.7` · Tailwind CSS `4` · `@xyflow/react` `13`（HR 组织图 / 网关拓扑 / 权限溯源 / AI DAG 画布） |
| 状态与请求 | Redux Toolkit `2.16` · Axios · OpenAPI 3.1 强类型契约生成（`src/api/generated/schema.d.ts`） |
| 构建与质量 | Vite `8.4` · `oxlint` · `i18next`（路由级中英分包）· Playwright `1.65` |
| 通信与移动 | `sip.js`（WebRTC 软电话）· IM Protocol v2 · Capacitor `8`（iOS / Android） |

## 本地开发与调试

默认开发端口为 **`5174`**（可通过 `VITE_DEV_PORT` 覆盖），API、上传与 `/im/ws` 由 Vite 代理转发至网关（默认 `http://127.0.0.1:8000`）：

```bash
cd microservices/web
npm ci
npm run dev
```

## 常用脚本

| 命令 | 说明 |
|------|------|
| `npm run dev` / `npm run dev:lan` | 启动本地 HMR（`:5174`）或局域网调试（`:13200`） |
| `npm run build` | `tsc -b` 全量类型检查 + Vite 8 生产打包 |
| `npm run lint` | `oxlint` 静态代码检查 |
| `npm run lint:i18n` | 校验中英文国际化键完整度与分包一致性 |
| `npm run api:types` | 从 `services/monitor/docs/openapi.json` 重新生成 TypeScript 契约类型 |
| `npm test` | Node 原生单元测试（`scripts/*.test.mjs`） |
| `npm run test:agent-components` | 独立隔离 Playwright 浏览器组件验收（18 项双视口零容忍门禁） |
| `npm run test:demo` / `npm run test:e2e` | 演示模式与全栈网关端到端 Playwright E2E 测试 |
| `npm run cap:sync` | 同步 Web 构建产物至 Capacitor 原生工程 |

## 工程约束

- `src/index.css` 受 `scripts/check-repo-guards.py` **≤ 500 行**棘轮保护，新增样式按领域拆分至 `src/styles/` 模块化 CSS。
- 生产容器 `nginx.conf` 仅将 `/api/`、`/uploads/` 与精确路径 `= /im/ws` 代理至共享网关 `go-admin-kit-gateway:80`，避免拦截前端 `/im/*` SPA 路由。
