# 端到端测试与契约验证（`v2.5.0`）

本目录作为 E2E 验证入口说明；实际自动化用例按职责分布在 `microservices/tests/` 与 `microservices/web/` 中：

| 目录 / 文件 | 覆盖范围 | 是否需要在线后端 |
|------|------|------|
| `microservices/tests/*.test.mjs` | OpenAPI 3.1 契约、代码生成契约、Compose/Swarm/监控配置、前端运行时注入、IM SDK 零漂移、WSS 校验单测 | 否（离线秒级运行） |
| `microservices/web/component-e2e/` | Playwright 组件级验收（命令面板、通知铃铛、Agent 流式输出与混合引用、TOTP 状态等） | 否（零后端 Mock） |
| `microservices/web/e2e/` | 全栈浏览器 Playwright E2E（登录/刷新/强制改密、TOTP、RBAC、AI Studio、BPM、CC、IM、工单、代码生成、双语与布局扫描等） | Demo 套件免后端；全栈套件需在线栈 |
| `microservices/tests/api-smoke.mjs` / `cc-smoke.mjs` | 真实网关 API 全链路冒烟（认证/RBAC/审计/文件/OAuth2/通知/呼叫中心） | 是（需启动网关与后端） |

## 1. 离线契约、配置与组件验收（无需后端）

```bash
cd microservices

# 契约与配置单测
npm run test:contract                 # OpenAPI 3.1 真源与前端 schema.d.ts 零漂移
npm run test:codegen:contract         # 代码生成模板与产物契约
npm run test:im-sdk                   # IM SDK 单测 + web/src/lib/im-sdk 零漂移
npm run test:compose:config           # Compose 配置校验
npm run test:smoke:unit               # api-smoke 工具库单测
npm run test:frontend-runtime-config  # 前端 runtime-config 注入校验
npm run test:cc-wss                   # WebPhone WSS 校验器单测
node --test tests/monitoring-config.test.mjs  # Prometheus / Grafana / OTel / Swarm 监控一致性

# 前端静态检查、单测、构建与离线 Playwright 套件
cd web
npm run lint && npm run lint:i18n && npm test && npm run build
npm run test:components               # component-e2e 组件级验收
npm run test:demo                     # 648 端点零后端 Demo 模式 E2E
npm run test:account                  # 账号初始化与强制改密流程验收
```

## 2. 在线 API 冒烟与全栈浏览器 E2E

先启动中台网关与后端栈（例如仓库根目录执行 `make compose-up`；默认网关为 `http://127.0.0.1:8000`，Swarm 常用 `http://127.0.0.1:18100`）：

```bash
cd microservices

# API 全链路冒烟（按需覆盖 API_BASE_URL / SMOKE_USERNAME / SMOKE_PASSWORD）
API_BASE_URL=http://127.0.0.1:8000/api/v1 npm run smoke:api

# 呼叫中心控制面冒烟（需已部署 freeswitch-cc 与 cc-service）
npm run smoke:cc

# 生产 WebPhone WSS 严格握手验收（校验证书链、SAN、TLS 与 SIP WS 握手）
npm run smoke:cc-wss -- wss://pbx.example.com:7443

# 全栈 Playwright E2E（首次运行可先安装浏览器：npm run test:e2e:install）
cd web
npm run test:e2e
```

完整的全仓验证矩阵（含 Go 单测、安全扫描与发版门禁）见 [`docs/verification-checks.md`](../../../docs/verification-checks.md)。
