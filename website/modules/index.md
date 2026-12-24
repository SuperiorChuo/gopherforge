---
description: GopherForge v2.5.0 7 项核心平台底座与 5 大横向基础设施引擎的能力矩阵、全栈多副本 HA、7/7 RLS strict 及生产边界总览。
---

# 模块总览与边界

GopherForge `v2.5.0` 将全部能力纯净收口为两层：**核心平台底座（7 个全栈多副本微服务）**（覆盖 `000001`–`000104` 前向迁移、网关统一 `auth-chain` + `internal-api-deny`、内部 gRPC 双向 mTLS 与 7/7 全域 PostgreSQL RLS `strict`）与**横向基础设施引擎（5 个可插拔多副本微服务）**（按需编排，无任何垂直行业业务耦合）。

## 核心平台底座（7 微服务）

| 模块 | 承载服务 / 包 | 稳定性 | 核心能力 |
|------|---------------|--------|----------|
| [认证与安全](/modules/auth) | `auth` | 稳定 | Auth v2（密码/OTP/Passkey/WebAuthn/企业 SSO）、双 JWT 轮转、TOTP 2FA、PAT、Step-Up、OAuth2/OIDC 服务端、ForwardAuth |
| [RBAC 权限体系](/modules/rbac) | `identity` + `system` | 稳定 | 用户/角色/权限/菜单/部门/岗位、HR 混合布局组织架构图、权限裁决溯源图、接口/按钮/六档数据范围控制 |
| [多租户与套餐](/modules/tenant) | `identity` + `shared` | 稳定 | 三层租户隔离（DAO + GORM 插件 + 7/7 全域 PG `FORCE RLS` `strict`）、套餐权限上限、`X-Act-Tenant-ID` 代管 |
| [系统配置与运营](/modules/system) | `system` | 稳定 | DB 热配置与版本快照回滚、字典、公告、短信渠道、错误码、在线用户、WS 通知、ACME 边缘 TLS、OpenAPI 3.1 浏览器 |
| [代码生成器](/modules/codegen) | `system` | 稳定 | 单表/树表/主子表元数据反射，一键生成 10+ 份全栈 Go/React/测试/i18n/Traefik 代码 |
| [Excel 导入导出](/modules/excel) | `shared/pkg/excel` | 稳定 | 流式导出、模板批量导入、部分成功逐行错误回报与前端 `ExcelImportModal` |
| [文件服务](/modules/file) | `file` | 稳定 | Local / MinIO / 任意 S3 兼容云存储抽象、分片续传、预签名直传、类型白名单与孤儿清理 |
| [审计日志](/modules/audit) | `audit` | 稳定 | 操作日志、NATS 持久消费登录日志（事务回执去重）、SHA-256 防篡改哈希链、合规导出与出站 Webhook |
| [监控与可观测](/modules/observability) | `monitor` | 稳定 | 主机/PG/Redis 监控、Traefik 网关拓扑与回放、告警认领/静默窗、任务心跳、Prometheus/OTel 与 `leader.RunSingleton` |
| [通知中心](/modules/notify) | `notify` | 稳定 / 外部渠道自配 | 站内信、多渠道通知模板、个人偏好免打扰 DND、事务性 Outbox 投递与告警接收端 |

## 横向基础设施引擎（5 微服务）

以下 5 个引擎均属于跨行业通用的横向能力模块，已全部解锁 `replicas: 2+` 多副本高可用，可根据项目需求自由裁剪组合：

| 模块 | 承载服务 | 状态与外部依赖边界 | 核心能力 |
|------|----------|--------------------|----------|
| [AI Agent Infra](/modules/ai) | `ai`（内嵌 worker） | 🧪 引擎 / 模型 API 自配 | Model Fabric 多厂商路由、Agent Kernel v4（记忆/子 Agent/MCP/A2A/评测）、RAG v2 混合检索、可视化 DAG 工作流画布 |
| [审批流引擎（BPM）](/modules/bpm) | `bpm` | 稳定 | 自研 Go 审批引擎（并行网关/会签/或签/Webhook/AI 预审/外出代理/超时升级）、零代码表单、A4 打印、统一 `auth-chain` |
| [呼叫中心（CC）](/modules/cc) | `cc` + `freeswitch-cc` | 🧪 引擎 / 独立媒体栈 | Kamailio SBC + 无状态 FS 集群、MOS 与合规录音、实时 VoiceGW 副驾驶、分布式 ACD 与预测外呼、AI 语音机器人、Redis 跨副本 WS 广播 |
| [即时通讯（IM）](/modules/im) | `im` | 🧪 引擎 | Protocol v2 零丢消息补偿、无状态 HA、可选 Centrifugo + JetStream/Sink 百万级管道、富消息/离线推送与六端 IM SDK |
| [工单引擎（Ticket）](/modules/ticket) | `ticket` | 🧪 引擎 / 标准业务模板 | 工单状态机、看板、宏模板、工作日历 SLA 自动升级、CSAT 满意度与多副本选主（同时作为新增微服务的参考模板） |

> 历史垂直业务示例（CRM / 公众号 / 支付 mock / AI 可见度 / 旧版 Hermes）已保留在 [`v1.1.0`](https://github.com/SuperiorChuo/gopherforge/releases/tag/v1.1.0) 里程碑快照中，v2 主线保持纯净企业级脚手架定位。

## 下一步

- 查看服务拆分、7/7 RLS 与零信任链路 → [架构总览](/guide/architecture)
- 查看网关规则与 697 路径 OpenAPI 3.1 契约 → [API 参考](/reference/api)
- 查看生产部署与官方 Helm Chart → [生产部署](/reference/deployment) · [Kubernetes 与 Helm](/reference/kubernetes)
- 新增自己的领域服务 → [二次开发：加一个业务服务](/guide/extend)
