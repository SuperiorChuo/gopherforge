---
description: 按架构、技术栈、业务范围与运维成本选择 GopherForge 或同类项目。
---

# 选型与同类项目

GopherForge `v2.5.0` 聚焦**企业级 Go 微服务脚手架 + 横向基础设施引擎**：包含 **12 个全栈多副本 Go API 服务**（7 核心平台底座 + 5 横向引擎：AI Agent Infra / BPM / FreeSWITCH CC / IM / Ticket）、独立迁移器 `migrator`、双模高密度 `allinone-core` 与官方 Kubernetes Helm Chart（含 `cert-manager` 内部 gRPC 双向 mTLS 与 7/7 全域 PostgreSQL RLS `strict`）、React 19 液态玻璃管理台，以及独立部署的 FreeSWITCH 媒体集群栈（`freeswitch-cc/`）。查看 [v2.5.0 发行说明](https://github.com/SuperiorChuo/gopherforge/releases/tag/v2.5.0)。

适合 Go + React 团队，需要多租户、RBAC、OAuth2/OIDC、审计、监控与边缘 TLS 底座，同时希望直接复用 AI 智能体、审批流、呼叫中心、即时通讯与工单等横向引擎，而不被特定行业业务表绑架。多服务运维、外部供应商配置、升级演练和生产容量仍需自行负责。

如果只需要单体原型、团队限定 Vue/MySQL，或期望无需供应商账户即可真实发短信、调用大模型和打电话，应重新评估匹配度。

## 核对入口

比较当前版本的架构、许可证、维护状态、迁移策略和所需业务，而非使用过时功能表：

- [gin-vue-admin](https://github.com/flipped-aurora/gin-vue-admin)
- [go-admin](https://github.com/go-admin-team/go-admin)
- [RuoYi-Cloud](https://gitee.com/y_project/RuoYi-Cloud)
- [Simple Admin](https://github.com/suyuan32/simple-admin-core)

参见[架构与服务范围](/guide/architecture)、[部署](/reference/deployment)和[仓库选型说明](https://github.com/SuperiorChuo/gopherforge/blob/main/docs/comparison.md)。[在线 Demo](https://superiorchuo.github.io/gopherforge/)只使用假数据，不是生产验收环境。
