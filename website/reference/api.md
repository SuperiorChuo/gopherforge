---
description: GopherForge 网关调用约定、认证与分页规则、各模块接口入口，以及 OpenAPI 3.1 契约覆盖范围。
---

# API 参考

GopherForge 的 API 全部走 **Traefik 网关统一入口**，形态一致、约定统一。本页是总入口：调用总则 + 各模块接口速查 + 机器可读契约。

## 调用总则

| 约定 | 说明 |
|------|------|
| 入口 | 一律经网关：`http://<网关>/api/v1/...`（本地默认 `localhost:8000`），不要直连服务端口 |
| 认证 | `Authorization: Bearer <access_token>`；登录 `POST /api/v1/login`（用户名/密码/验证码，租户码可选），刷新走 refresh token 轮转 |
| 鉴权 | 网关 `auth-chain`（`auth-sanitize` 剥离外部头 + `auth-verify` ForwardAuth 校验后注入 `X-Auth-*` 头）；接口级权限由各服务按权限码中间件校验（内网直连兜底 Bearer JWT） |
| 响应信封 | 统一 `{ "code": 200, "message": "success", "data": ... }`；列表类 `data` 为 `{ list, total }` |
| 分页 | `page` / `page_size` 查询参数（默认 1 / 10） |
| 错误码 | `code` 非 200 即业务错误；对外文案可在「错误码管理」在线热改 |

## 各模块接口速查

模块文档里维护着**带权限码的端点表**（从路由注册代码提取），按域查最快：

| 模块 | 覆盖 |
|------|------|
| [认证与安全（Auth v2）](/modules/auth) | 登录 / 令牌轮转 / TOTP / 企业 SSO / OTP / Passkey / Step-Up / OAuth2 & OIDC / PAT |
| [RBAC 权限体系](/modules/rbac) | 用户 / 角色 / 权限 / 菜单 / 部门与组织架构图 / 岗位 + Excel 导入导出 |
| [多租户与套餐](/modules/tenant) | 租户 / 租户套餐 |
| [系统配置与边缘 TLS](/modules/system) | 字典 / 公告 / 热配置与快照 / 短信 / Webhook / 错误码 / 边缘 TLS |
| [代码生成器](/modules/codegen) | 表反射 / 预览 / 下载（含 Playwright E2E 与 i18n） |
| [审计日志](/modules/audit) | 操作日志 / 登录日志 / 业务审计日志 / 防篡改哈希链与合规导出 |
| [文件存储与导入导出](/modules/file) | 分片断点续传 / 签名短链 / 孤儿清理 / 通用 Excel 导入导出 |
| [监控与网关治理](/modules/observability) | 路由健康 / 网关策略发布回滚 / 告警认领与静默窗 / 主机与 DB 监控 |
| [消息与通知中心](/modules/notify) | 站内信 / 多通道模板 / 个人偏好 DND / Outbox 重试与投递分析 |
| [AI Agent Infra](/modules/ai) | AI 对话 / pgvector Hybrid RAG / 召回调试 / 多模型 / Agent Studio 与评测 |
| [审批流 BPM](/modules/bpm) | 流程定义 / 实例 / 任务 / 代理与超时升级 / 抄送 / internal 业务接入 |
| [智能客服 IM](/modules/im) | 访客悬浮窗 / 坐席工作台 / 客户 360 / AI 自动质检 / 知识盲区 |
| [工单与 SLA](/modules/ticket) | 工单状态机 / 看板 / 模板与宏 / 工作日历 SLA / AI 副驾驶 / CSAT 分析 |
| [呼叫中心 CC](/modules/cc) | 全局 WebPhone / IVR / 话后小结 / 外呼线索池 / 4 维质检与计费 |

## 机器可读契约（OpenAPI 3.1）

- **在线浏览**：[全平台聚合 OpenAPI 3.1 契约（交互式）](https://superiorchuo.github.io/gopherforge/docs/api-reference.html)（控制台内也可直接访问 `/system/api-docs`）——直读仓库 main 分支的契约文件，永远与代码同步。
- 契约源文件：[`microservices/services/monitor/docs/openapi.json`](https://github.com/SuperiorChuo/gopherforge/blob/main/microservices/services/monitor/docs/openapi.json)，由代码生成（`make api-contract` = 生成契约 + 生成前端 TS 类型 `schema.d.ts`）。
- **CI 漂移门禁**：契约与代码不一致时 CI 直接红——契约不是文档摆设，是被强制执行的约定。

::: tip 覆盖说明（如实）
OpenAPI 3.1 契约已全量聚合 **全部 12 个微服务 / 13 个分组（614+ 条路径）**，覆盖 6 大核心底座（`auth`/`identity`/`system`/`audit`/`file`/`monitor`）+ 6 个独立引擎与通知服务（`notify`/`ai`/`bpm`/`im`/`ticket`/`cc`）及公共端点（`common`），并准确区分公开端点（登录 / SSO / OTP / Passkey / OIDC 发现 / 健康探针）与 `BearerAuth` 受保护端点。其中 `monitor` 与 `webhooks` 已提供完整强类型 Schema，其余域的细粒度请求/响应 Schema 持续随版本演进补充。
:::
