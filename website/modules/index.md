---
description: GopherForge 核心平台底座与可插拔实验业务域能力矩阵、所属微服务及生产边界总览。
---

# 模块总览与边界

GopherForge 将全部功能拆分为两层：**平台核心底座**（1.x 稳定合同，支持前向迁移与网关统一 `auth-chain` 鉴权）与**可插拔业务域**（按域独立服务部署，多数标注 🧪 实验线或需外部供应商配置）。

## 平台核心底座

| 模块 | 承载服务 / 包 | 稳定性 | 核心能力 |
|------|---------------|--------|----------|
| [认证与安全](/modules/auth) | `auth` | 稳定 | 登录验证码、双 JWT 轮转、TOTP 2FA、OAuth2/OIDC 服务端、网关 ForwardAuth |
| [RBAC 权限体系](/modules/rbac) | `identity` + `system` | 稳定 | 用户/角色/权限/菜单/部门/岗位、接口/按钮/六档数据范围控制 |
| [多租户与套餐](/modules/tenant) | `identity` + `shared` | 稳定 | 行级 `tenant_id` 隔离、套餐权限上限、租户状态与配额治理 |
| [系统配置与运营](/modules/system) | `system` | 稳定 | DB 热配置、字典、公告、短信渠道、错误码、在线用户、WS 通知、ACME 边缘 TLS |
| [代码生成器](/modules/codegen) | `system` | 稳定 | 单表/树表/主子表元数据反射与前后端 CRUD 代码一键导出 |
| [审批流（BPM）](/modules/bpm) | `bpm` | 稳定 | 自研 Go 审批引擎（会签/或签/依次/分支/超时）、零代码表单、统一 `auth-chain` |
| [Excel 导入导出](/modules/excel) | `shared/pkg/excel` | 稳定 | 流式导出、模板批量导入、部分成功逐行错误回报与前端 `ExcelImportModal` |
| [文件服务](/modules/file) | `file` | 稳定 | Local / MinIO / 任意 S3 兼容云存储抽象、类型白名单与缩略图 |
| [审计日志](/modules/audit) | `audit` | 稳定 | 操作日志、NATS 持久消费登录日志、业务审计快照、安全事件与出站 Webhook |
| [监控与可观测](/modules/observability) | `monitor` | 稳定 | 主机/PG/Redis 监控、Traefik 网关治理与回放、任务心跳、内置告警与 Prometheus/OTel |

## 业务域（实验 / 可选）

以下服务按业务域解耦部署，可根据场景裁剪；标注 🧪 的实验业务线在生产采用前建议单独评估 API 与数据表稳定性。

| 模块 | 承载服务 | 状态与外部依赖边界 | 核心能力 |
|------|----------|--------------------|----------|
| [通知中心](/modules/notify) | `notify` | 稳定 / 外部渠道自配 | 站内信、多渠道通知模板、投递日志与告警接收端 |
| [AI 与智能体](/modules/ai) | `ai`（内嵌 worker） | 🧪 实验 / 模型 API 自配 | AI 对话、pgvector RAG、多模型 AES-GCM 热切、Agent Kernel 与配额治理 |
| [IM 智能客服](/modules/im) | `im` | 🧪 实验 | 访客端、坐席工作台、排队分配、知识库回流与敏感词治理 |
| [呼叫中心](/modules/cc) | `cc` + `freeswitch-cc` | 🧪 实验 / 独立媒体栈 | 坐席、话单、计费报表、语音配置（FreeSWITCH 媒体栈独立启动） |
| [销售 CRM](/modules/crm) | `crm` | 🧪 实验 | 线索/公海、客户、联系人、商机、合同、回款与 BPM/IM 联动 |
| [公众号运营](/modules/mp) | `mp` | 🧪 实验 / 微信凭据自配 | 公众号账号、粉丝、菜单、素材群发与回调处理 |
| [工单](/modules/ticket) | `ticket` | 🧪 实验 | 工单创建、流转、SLA 与事件参与者记录 |
| [AI 可见度](/modules/visibility) | `visibility` | 🧪 实验 / 检索源自配 | 品牌 SEO 排名与 GEO AI 回答可见度分析看板 |
| [支付中心（mock）](/modules/pay) | `pay` | 🧪 仅内置 mock 渠道 | 订单、收银台、退款与回调闭环（真实支付渠道需自行接入） |

## 下一步

- 查看服务拆分与请求链路 → [架构总览](/guide/architecture)
- 查看网关规则与 OpenAPI 契约 → [API 参考](/reference/api)
- 新增自己的领域服务 → [二次开发：加一个业务服务](/guide/extend)
