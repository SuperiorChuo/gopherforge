---
description: GopherForge 7 项核心平台底座与 5 大横向基础设施引擎的能力矩阵、所属微服务及生产边界总览。
---

# 模块总览与边界

GopherForge v2.0.0 将全部能力纯净收口为两层：**核心平台底座（7 个微服务）**（稳定合同，支持 v2.0.0 4 份干净基线迁移与网关统一 `auth-chain` 鉴权）与**横向基础设施引擎（5 个可插拔微服务）**（按需编排，无任何垂直行业业务耦合）。

## 核心平台底座（7 微服务）

| 模块 | 承载服务 / 包 | 稳定性 | 核心能力 |
|------|---------------|--------|----------|
| [认证与安全](/modules/auth) | `auth` | 稳定 | 登录验证码、双 JWT 轮转、TOTP 2FA、OAuth2/OIDC 服务端、网关 ForwardAuth |
| [RBAC 权限体系](/modules/rbac) | `identity` + `system` | 稳定 | 用户/角色/权限/菜单/部门/岗位、接口/按钮/六档数据范围控制 |
| [多租户与套餐](/modules/tenant) | `identity` + `shared` | 稳定 | 行级 `tenant_id` 隔离、套餐权限上限、租户状态与配额治理 |
| [系统配置与运营](/modules/system) | `system` | 稳定 | DB 热配置、字典、公告、短信渠道、错误码、在线用户、WS 通知、ACME 边缘 TLS |
| [代码生成器](/modules/codegen) | `system` | 稳定 | 单表/树表/主子表元数据反射与前后端 CRUD 代码一键导出 |
| [Excel 导入导出](/modules/excel) | `shared/pkg/excel` | 稳定 | 流式导出、模板批量导入、部分成功逐行错误回报与前端 `ExcelImportModal` |
| [文件服务](/modules/file) | `file` | 稳定 | Local / MinIO / 任意 S3 兼容云存储抽象、类型白名单与缩略图 |
| [审计日志](/modules/audit) | `audit` | 稳定 | 操作日志、NATS 持久消费登录日志、业务审计快照、安全事件与出站 Webhook |
| [监控与可观测](/modules/observability) | `monitor` | 稳定 | 主机/PG/Redis 监控、Traefik 网关治理与回放、任务心跳、内置告警与 Prometheus/OTel |
| [通知中心](/modules/notify) | `notify` | 稳定 / 外部渠道自配 | 站内信、多渠道通知模板、投递日志与告警接收端 |

## 横向基础设施引擎（5 微服务）

以下 5 个引擎均属于跨行业通用的横向能力模块，按服务解耦部署，可根据项目需求自由裁剪组合：

| 模块 | 承载服务 | 状态与外部依赖边界 | 核心能力 |
|------|----------|--------------------|----------|
| [AI Agent Infra](/modules/ai) | `ai`（内嵌 worker） | 🧪 引擎 / 模型 API 自配 | 多模型 AES-GCM 热切、用量与配额、pgvector Hybrid RAG、Agent Kernel 智能体运行时 |
| [审批流引擎（BPM）](/modules/bpm) | `bpm` | 稳定 | 自研 Go 审批引擎（会签/或签/依次/分支/超时）、零代码表单、统一 `auth-chain` |
| [呼叫中心（CC）](/modules/cc) | `cc` + `freeswitch-cc` | 🧪 引擎 / 独立媒体栈 | 坐席、技能组、IVR/队列、话单与计费报表、通讯录与黑名单（FreeSWITCH 媒体栈独立启动） |
| [即时通讯（IM）](/modules/im) | `im` | 🧪 引擎 | 访客组件、坐席工作台、WebSocket 实时收发、排队分配、知识库回流与转工单 |
| [工单引擎（Ticket）](/modules/ticket) | `ticket` | 🧪 引擎 / 标准业务模板 | 工单创建、指派、流转、SLA 超时监控与事件流（同时作为新增微服务的参考模板） |

> 历史垂直业务示例（CRM / 公众号 / 支付 mock / AI 可见度 / 旧版 Hermes）已保留在 [`v1.1.0`](https://github.com/SuperiorChuo/gopherforge/releases/tag/v1.1.0) 里程碑快照中，v2.0.0 主线保持纯净脚手架定位。

## 下一步

- 查看服务拆分与请求链路 → [架构总览](/guide/architecture)
- 查看网关规则与 OpenAPI 契约 → [API 参考](/reference/api)
- 新增自己的领域服务 → [二次开发：加一个业务服务](/guide/extend)
