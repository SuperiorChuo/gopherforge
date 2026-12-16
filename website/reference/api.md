---
title: API 参考与 OpenAPI 3.1 规范
description: GopherForge 全平台聚合 OpenAPI 3.1 契约（615 路径 / 767 端点 / 1,251 Schema）、Traefik auth-chain 鉴权与请求头约定、公开/受保护/PAT/Step-Up 路由分类、响应信封与错误码目录及 SDK 契约工作流。
---

# API 参考与 OpenAPI 3.1 规范

GopherForge 的 12 个微服务全部通过 **Traefik 网关统一入口**对外暴露（本地默认 `http://localhost:8000/api/v1/...`，Swarm 常见网关端口 `18100`），严禁客户端直连业务容器端口。本页汇总 **v2.3.0 全平台 OpenAPI 3.1.0 契约覆盖指标**、网关 `auth-chain` 鉴权头约定、四级路由安全策略、统一信封与错误码，以及前后端强类型 SDK 生成工作流。

## OpenAPI 3.1 契约覆盖总览（`v2.3.0`）

| 指标 | 实测值（`openapi.json`） | 门禁与说明 |
|---|---:|---|
| 规范版本与标题 | OpenAPI `3.1.0` / `v2.3.0` | `GopherForge Platform API`，聚合全部 12 个微服务路由 |
| 路径数 / 端点操作数 | **`615` 路径 / `767` 操作** | 含 `62` 个公开操作（省略 `security`）与 `705` 个 `BearerAuth` 受保护操作 |
| 领域标签与 Schema 数 | **`13` 个标签 / `1,251` 个组件 Schema** | 覆盖 6 核心底座 + 6 独立业务/通知引擎 + `common` 基础设施 |
| 类型完整性 | **100% 强类型 `200` 响应 / 100% 强类型请求体 / `0` 悬空 `$ref`** | 由 `openapi-contract.test.mjs` 与 Go `coverage_test.go` 在 CI 强制断言 |
| 契约传输体积 | `2.14 MiB` 原始 → **`92.9 KiB` Gzip** | 开启 `Accept-Encoding: gzip` 减少 95.8% 流量（见 [性能基线](/reference/benchmarks)） |

**在线与内置查阅入口**：

- **控制台内置文档**：登录管理后台直接访问 `/system/api-docs`（网关亦提供 `GET /api/v1/docs` 交互页）。
- **公开 Scalar 交互参考**：[GopherForge OpenAPI 3.1 全平台契约](https://superiorchuo.github.io/gopherforge/docs/api-reference.html)（`website/public/api-reference.html` 直读 `main` 分支契约文件，零拷贝不漂移）。
- **运行时实时契约**：`GET /api/v1/openapi.json`；仓库源码真源位于 [`microservices/services/monitor/docs/openapi.json`](https://github.com/SuperiorChuo/gopherforge/blob/main/microservices/services/monitor/docs/openapi.json)（同步导出 `openapi.yaml`）。

## 网关鉴权链（`auth-chain`）与请求头约定

Traefik 在入口层先无条件剥离外部客户端伪造的 `X-Auth-*` 头，再对业务路由挂载 **`auth-chain`**（`auth-sanitize` + `auth-verify` ForwardAuth，指向 `http://go-admin-kit-auth:8082/internal/verify`）：

- **统一鉴权语义**：全部业务微服务（含 `identity`、`system`、`audit`、`file`、`monitor`、`notify`、`ai`、`bpm`、`im`、`ticket`、`cc`）的受保护路由均走 `auth-chain` 鉴权并由服务内中间件校验接口权限码（内网直连兜底验证 Bearer JWT）。
- **双模 `allinone-core` 零跳执行**：在 `allinone-core` 模式下，核心 6 域通过 `verify.go` 中的 `InProcessAuthMiddleware` 在进程内执行与 `ForwardAuth` 完全一致的头清洗、令牌验签、PAT 裁剪与 16 分片 L1 权限解析，免除跨容器 HTTP 子请求。
- **匿名透传与下游强制鉴权**：携带空凭据的请求在 `verify` 阶段返回 `200` 透传给公开路由；下游受保护路由遇到缺失 `X-Auth-User-ID` 时返回 `401`。

### 网关注入的受信任上下文头（`X-Auth-*`）

以下 **6 个头部**在进入网关时一律先由 `auth-sanitize` 清空，仅在 `auth-verify`（或 `InProcessAuthMiddleware`）校验凭据通过后重新写入上游请求：

| 请求头 | 取值说明 | 备注 |
|---|---|---|
| `X-Auth-User-ID` | 已认证用户的数字 ID | 缺失即视为未认证请求 |
| `X-Auth-Username` | 已认证用户名 | 用于操作日志、审计与会话归属 |
| `X-Auth-Tenant-ID` | 当前生效租户 ID（默认 `1`） | 平台超管可配合 `X-Act-Tenant-ID` 切换目标租户 |
| `X-Auth-Platform-Admin` | `"1"` 或 `"0"` | 凭据为 PAT 时，仅当用户为平台超管**且** PAT 具备 `*` 通配作用域才下发 `"1"` |
| `X-Auth-Permissions` | 逗号分隔的排序权限码（上限 `16 KiB`），或 `super_admin` 对应的 `"*"` | 凭据为 PAT 时，已按 PAT 允许作用域做交集裁剪（`RestrictPermissionsHeader`） |
| `X-Auth-Token-Type` | 凭据类型：`"jwt"`、`"cookie"` 或 `"pat"` | 供下游区分控制台会话与个人访问令牌（角色级校验复用 `X-Auth-Permissions: *` 与 Redis/DB 角色缓存，且拒绝非通配 PAT） |

### 客户端请求与全链路追踪头

| 请求/响应头 | 方向 | 用途与规则 |
|---|---|---|
| `Authorization` | 请求 | `Bearer <access_token>` 或个人访问令牌 `Bearer gf_pat_<token>`；浏览器控制台亦支持 HttpOnly 会话 Cookie |
| `X-Act-Tenant-ID` | 请求 | 平台管理员跨租户代管切换目标租户 ID；普通租户用户与受限作用域 PAT 传入时会被静默忽略 |
| `X-Step-Up-Token` | 请求 | 高敏操作一次性二次确认令牌（`stepup_*`，有效期 `120s`，严格绑定 `user_id + tenant_id + scope`） |
| `X-Device-ID` | 请求 | 匿名设备指纹，用于异地/新设备登录风险识别与登录日志记录 |
| `traceparent` / `tracestate` / `baggage` | 请求 | W3C Trace Context 透传，串联网关、Go 服务内部调用与出站 Webhook |
| `X-Trace-Id` | 响应 | 网关与各服务回写的 Trace ID，便于前端排障、Loki 日志与 Jaeger 链路直接关联 |

## 路由安全分级：公开、Bearer、PAT 与 Step-Up

| 安全级别 | 认证要求 | 覆盖范围与典型端点 |
|---|---|---|
| **公开路由**（62 操作） | 无需凭据（OpenAPI 省略 `security`） | Auth v2 入口（`/api/v1/login`、`/api/v1/auth/login`、`/api/v1/login/2fa/verify`、`/api/v1/register`、`/api/v1/refresh`、`/api/v1/captcha*`、`/api/v1/password/forgot\|reset`、`/api/v1/auth/otp/*`、`/api/v1/auth/passkeys/status\|login/*\|2fa/*`、`/api/v1/auth/sso/providers\|{slug}/authorize\|callback`、`/api/v1/oauth/providers\|github/*\|wechat/*`）、OIDC/OAuth2 发现与令牌端点（`/api/v1/oauth2/.well-known/openid-configuration`、`jwks`、`token`、`introspect`、`revoke`、`logout`、`device_authorization`）、健康/指标/契约/ACME（`/api/v1/health*`、各引擎 `/health/*`、`/api/v1/metrics*`、`/api/v1/openapi.json`、`/api/v1/docs`、`/.well-known/acme-challenge/{token}`）、IM 访客与挂件（`/api/v1/im/widget/config`、`/api/v1/im/visitor/*`）、CC 外部回调（`/api/v1/cc/webhook` HMAC、`/api/v1/cc/cdr` 与 `/api/v1/cc/cid` Basic/Token） |
| **Bearer 受保护路由**（705 操作） | `BearerAuth`（JWT Access Token 或有效 Console Cookie） | 全部管理端与业务端 API；经 `auth-chain` 验签并按模块 RBAC 权限码校验，列表类查询遵循角色数据范围与租户隔离 |
| **PAT 个人访问令牌**（`gf_pat_*`） | `Authorization: Bearer gf_pat_...` | 适合脚本与 CI 集成，权限严格收口至 `用户权限 ∩ PAT 作用域`；受限 PAT 不能使用 `X-Act-Tenant-ID` 或通过角色中间件。**网关与服务端双重禁止（`403`）访问高敏账号端点**：`/user/password`、`/user/2fa/*`、`/user/tokens*`、非 GET `/user/sessions/*`、`/oauth/bind\|unbind`、`/auth/step-up/*`、`/auth/passkeys/*`、`/auth/sso/admin/*`、非 GET `/auth/oauth2/consents/*`、`/oauth2/authorize`、`/oauth2/jwks/rotate`、`/oauth2/device/*`、`/oauth2/clients/*/reset-secret`、`/users/*/password\|reset-password` |
| **Step-Up 二次确认路由** | `BearerAuth` + 一次性 `X-Step-Up-Token` | 先调 `GET /api/v1/auth/step-up/methods` 查询可用因子，再经 `POST /api/v1/auth/step-up/verify`（密码 + 可选 TOTP）或 Passkey（`POST /api/v1/auth/step-up/passkey/begin\|finish`）换取 `120s` 一次性令牌（消费时由 Redis `GETDEL` 原子销毁）。缺令牌、过期或 Scope 不匹配统一返回 `HTTP 403` 与 `error_code: "AUTH_STEP_UP_REQUIRED"`。支持 5 类受控 Scope：`edge-cert-export`（导出边缘证书私钥）、`totp.disable`（关闭 2FA）、`oauth2.client.rotate_secret`（重置 OAuth2 客户端密钥）、`pat.create.privileged`（签发高权限/写/通配 PAT）、`sso.provider.manage`（管理企业 SSO 身份源） |

## 统一响应信封、分页与错误码

所有 JSON 业务接口统一返回 `ApiResponse` 结构；列表查询使用 `page`（默认 `1`）与 `page_size`（默认 `10`）参数，分页体由 `response.PageSuccess` 输出：

```json
// 成功单对象响应（HTTP 200）
{ "code": 200, "message": "success", "data": { "id": 1, "username": "admin" } }

// 标准分页响应（HTTP 200）
{ "code": 200, "message": "success", "data": { "list": [], "total": 42, "page": 1, "page_size": 10 } }

// 错误响应（HTTP 401 / 403 / 400 / 404 / 429 / 500）
{ "code": 401, "message": "Token has been revoked", "error_code": "AUTH_TOKEN_REVOKED" }
```

### HTTP 状态码与稳定 `error_code` 目录

对外展示文案支持在控制台「错误码管理」在线热改，程序判断必须始终依赖稳定的 `error_code` 字段（定义于 `microservices/services/shared/pkg/response/error_codes.go`）：

| HTTP 状态 | 默认 `error_code` | 典型细粒度业务 `error_code` | 处置建议 |
|---:|---|---|---|
| `400` | `BAD_REQUEST` | `AUTH_INVALID_CAPTCHA`、`AUTH_PASSWORD_VALIDATION_FAILED`、`AUTH_PASSWORD_RECENTLY_USED`、`FILE_TOO_LARGE`、`FILE_TYPE_NOT_ALLOWED` | 核对入参格式、密码策略或文件类型大小限制 |
| `401` | `UNAUTHORIZED` | `AUTH_HEADER_MISSING`、`AUTH_HEADER_INVALID`、`AUTH_TOKEN_EXPIRED`、`AUTH_TOKEN_INVALID`、`AUTH_TOKEN_REVOKED`、`AUTH_INVALID_CREDENTIALS`、`AUTH_TOTP_INVALID`、`CONSOLE_LOGIN_REQUIRED` | 过期时走 `/api/v1/refresh` 轮转；吊销/无效时引导重新登录 |
| `403` | `FORBIDDEN` | `AUTH_STEP_UP_REQUIRED`、`AUTH_USER_DISABLED`、`FILE_NOT_FOUND_OR_PERMISSION_DENIED` | `AUTH_STEP_UP_REQUIRED` 触发二次确认流程；其余检查 RBAC 权限码或 PAT 禁区限制 |
| `404` | `NOT_FOUND` | `USER_NOT_FOUND`、`ROLE_NOT_FOUND`、`MENU_NOT_FOUND`、`AI_CONVERSATION_NOT_FOUND`、`AI_DOCUMENT_NOT_FOUND` | 确认资源 ID 与当前租户上下文 |
| `429` | `TOO_MANY_REQUESTS` | `RATE_LIMITED`、`LOGIN_LOCKED` | 遵循 `Retry-After` 退避重试（Traefik 默认单 IP 100 req/s、突发 200） |
| `500` / `503` | `INTERNAL_SERVER_ERROR` / `SERVICE_UNAVAILABLE` | `AI_NOT_CONFIGURED`、`AI_PROVIDER_ERROR` | 携带响应头 `X-Trace-Id` 在 Loki/Jaeger 检索根因或检查外部依赖配置 |

## 全平台 13 个领域标签目录

以下统计与 `microservices/services/monitor/docs/openapi.json`（`v2.3.0`）完全一致，合计 **615 条路径 / 767 个操作**；点击模块文档可查阅带权限码的详细端点表：

| OpenAPI 标签 | 路径数 | 操作数 | 主要路径前缀 | 对应模块文档 |
|---|---:|---:|---|---|
| `auth` | 63 | 72 | `/api/v1/auth/*`、`/api/v1/login*`、`/api/v1/oauth*`、`/api/v1/oauth2/*`、`/api/v1/captcha*` | [认证与安全（Auth v2）](/modules/auth) |
| `identity` | 35 | 58 | `/api/v1/users*`、`/api/v1/roles*`、`/api/v1/permissions*`、`/api/v1/departments*`、`/api/v1/posts*`、`/api/v1/tenants*`、`/api/v1/tenant-packages*` | [RBAC 权限体系](/modules/rbac) · [多租户与套餐](/modules/tenant) |
| `system` | 97 | 130 | `/api/v1/menus*`、`/api/v1/dicts*`、`/api/v1/system-settings*`、`/api/v1/notices*`、`/api/v1/sms/*`、`/api/v1/webhooks*`、`/api/v1/edge-certs*`、`/api/v1/codegen/*`、`/api/v1/user/*` | [系统配置与边缘 TLS](/modules/system) · [代码生成器](/modules/codegen) |
| `audit` | 26 | 26 | `/api/v1/login-logs*`、`/api/v1/operation-logs*`、`/api/v1/logs/audit`、`/api/v1/security-events*`、`/api/v1/online-users*` | [审计日志](/modules/audit) |
| `file` | 22 | 23 | `/api/v1/files*`（分片上传、预签名直传、头像、通用导出） | [文件存储与导入导出](/modules/file) · [Excel 导入导出](/modules/excel) |
| `monitor` | 44 | 53 | `/api/v1/monitor/*`（主机/DB/Redis 监控、网关治理策略、告警规则、任务中心） | [监控与网关治理](/modules/observability) |
| `notify` | 25 | 30 | `/api/v1/notify/*`（站内信、多通道模板、偏好 DND、Outbox 与投递分析） | [消息与通知中心](/modules/notify) |
| `ai` | 71 | 92 | `/api/v1/ai/*`（多模型、配额、Hybrid RAG 知识库、会话、Agent Kernel 与评测） | [AI Agent Infra](/modules/ai) |
| `bpm` | 37 | 43 | `/api/v1/bpm/*`（流程定义、实例、审批任务、外出代理、超时升级与抄送） | [审批流 BPM](/modules/bpm) |
| `im` | 60 | 68 | `/api/v1/im/*`、`/im/ws`（访客悬浮窗、坐席工作台、客户 360、质检与知识盲区） | [智能客服 IM](/modules/im) |
| `ticket` | 27 | 35 | `/api/v1/ticket/*`（工单状态机、看板、宏模板、SLA 工作日历与 CSAT） | [工单与 SLA](/modules/ticket) |
| `cc` | 97 | 126 | `/api/v1/cc/*`（WebPhone、FreeSWITCH 控制、话单计费、外呼风控与 4 维质检） | [呼叫中心 CC](/modules/cc) |
| `common` | 11 | 11 | `/api/v1/health*`、`/api/v1/metrics*`、`/api/v1/openapi.json`、`/api/v1/docs`、`/api/v1/ip/*` | [监控与网关治理](/modules/observability) |

## 实时协议（WebSocket / SSE）与 AI 兼容网关

除标准 REST JSON 接口外，网关同时承载三类实时与协议兼容入口：

| 通道类型 | 票据 / 鉴权方式 | 典型端点 |
|---|---|---|
| **通知中心 WebSocket** | 先凭 Bearer 调用一次性票据接口换取短时票据（避免把长效 JWT 暴露在 URL Query） | `POST /api/v1/ws/notifications/ticket` → `GET /api/v1/ws/notifications` |
| **智能客服 IM WebSocket** | 坐席或访客先换取一次性票据，再建立长连接（OpenAPI 标注 `x-websocket: true`） | `POST /api/v1/im/agent/ws/ticket` / `POST /api/v1/im/ws/ticket` → `GET /im/ws` |
| **呼叫中心 CC WebSocket** | 坐席侧换取一次性票据后建连，实时推送来电弹屏与坐席状态（`x-websocket: true`） | `POST /api/v1/cc/ws/ticket` → `GET /api/v1/cc/ws` |
| **AI Agent SSE 与 OpenAI 兼容网关** | 控制台流式对话与 Agent 运行走 BearerAuth；外部 OpenAI 兼容客户端走独立高优先级路由（`ai-gateway`）携 API Key 调用 | `/v1/chat/completions`、`/v1/embeddings`、`/v1/models`、`/v1/agents/*`、`/api/v1/ai/gateway/*` |

## 端到端调用示例（登录、分页、Step-Up 与 PAT）

```bash
GATEWAY="http://localhost:8000"

# 1) 登录获取 access_token（含可选租户码与设备指纹）
curl -fsS -X POST "$GATEWAY/api/v1/login" \
  -H "Content-Type: application/json" \
  -H "X-Device-ID: dev-cli-01" \
  -d '{"username":"admin","password":"<PASSWORD>","tenant_code":"default"}'

# 2) 携带 Bearer 令牌分页查询用户（平台管理员可附带 X-Act-Tenant-ID 切换租户）
curl -fsS "$GATEWAY/api/v1/users?page=1&page_size=10" \
  -H "Authorization: Bearer $ACCESS_TOKEN" \
  -H "X-Act-Tenant-ID: 1"

# 3) 高敏操作 Step-Up：先换取 120s 一次性 X-Step-Up-Token，再签发带写权限的 PAT
STEP_UP=$(curl -fsS -X POST "$GATEWAY/api/v1/auth/step-up/verify" \
  -H "Authorization: Bearer $ACCESS_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"scope":"pat.create.privileged","current_password":"<PASSWORD>"}' \
  | jq -r '.data.step_up_token')

curl -fsS -X POST "$GATEWAY/api/v1/user/tokens" \
  -H "Authorization: Bearer $ACCESS_TOKEN" \
  -H "X-Step-Up-Token: $STEP_UP" \
  -H "Content-Type: application/json" \
  -d '{"name":"ci-automation","scopes":["system:user:write"],"expires_in_days":30}'
```

## SDK 类型生成与契约门禁工作流

GopherForge 将 OpenAPI 3.1 契约作为前后端类型与 CI 漂移门禁的唯一真源。新增或调整任何 API 端点时按以下四步闭环执行：

1. **注册强类型 Go DTO 与路由契约**：在 `microservices/services/monitor/internal/openapi/schemas_*.go` 对应域文件（`schemas_auth.go`、`schemas_identity.go`、`schemas_system.go`、`schemas_audit_file.go`、`schemas_common_monitor.go`、`schemas_ai.go`、`schemas_notify.go`、`schemas_bpm_ticket.go`、`schemas_im.go`、`schemas_cc.go`）中声明 Schema 与 `routeContract`。注意契约源码要求纯英文元数据（由 `TestOpenAPIPackageHasNoHanCharacters` 强制检查）。
2. **重新生成 OpenAPI 3.1 与前端 TypeScript 类型**：一键刷新 `openapi.json`、`openapi.yaml` 及 `microservices/web/src/api/generated/schema.d.ts`。
3. **运行 Go 规范测试与 Node 契约断言**：验证全平台 100% 强类型请求/响应、零重复 Schema 与零悬空 `$ref`。
4. **提交同步产物**：CI 漂移门禁会在源码路由与 `openapi.json` / `schema.d.ts` 不一致时直接阻断合并。

```bash
# 1) 聚合 12 服务路由生成 openapi.json / openapi.yaml 并自动同步前端 schema.d.ts
make -C microservices openapi

# 2) 如仅需单独重新生成前端 TypeScript 类型定义
cd microservices/web && npm run api:types

# 3) 运行 Go OpenAPI 覆盖测试与全平台契约门禁测试
(cd microservices/services && go test ./monitor/internal/openapi/...)
node --test microservices/tests/openapi-contract.test.mjs
```

前端与 TypeScript 集成方可直接引用生成的 `paths` 与 `components["schemas"]`，避免手写重复 DTO：

```ts
import type { components, paths } from '@/api/generated/schema'

type LoginBody = components['schemas']['LoginRequest']
type SystemUser = components['schemas']['SystemUser']
type ListUsersResponse = paths['/api/v1/users']['get']['responses']['200']['content']['application/json']
```

::: tip 生产客户端消费建议
拉取 `/api/v1/openapi.json` 时请携带 `Accept-Encoding: gzip`，可将传输体积由 `2.14 MiB` 压缩至 `92.9 KiB`；高并发文档站或 SDK 工具链建议前置 CDN 缓存或直接读取仓库固定发布标签下的静态 `openapi.json`。
:::
