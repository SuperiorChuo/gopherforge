# 选型与同类项目

GopherForge `v2.5.0` 是企业级 **Go 微服务架构脚手架 + 横向基础设施引擎**：12 个全栈 `2+` 副本 HA Go API 服务（7 核心平台 + 5 横向引擎：AI Agent Infra / BPM / FreeSWITCH CC / IM / Ticket）、独立迁移器 `migrator`、可选双模 `allinone-core` 与官方 Kubernetes Helm Chart、7/7 全域 PostgreSQL RLS `strict`、内部 gRPC 双向 mTLS 热轮转、React 19 管理台与独立 Kamailio SBC + FreeSWITCH 媒体栈，不捆绑任何垂直行业业务表。

## 适合的场景

- 后端选择 Go + Gin + GORM、前端选择 React 19 + Ant Design 6。
- 需要按领域拆分服务（或按需切换到双模 `allinone-core` / Kubernetes Helm 部署），复用 RBAC、7/7 RLS 强隔离多租户、Auth v2（SSO/OTP/Passkey/OIDC）、审计哈希链、监控告警与边缘 TLS 底座。
- 希望开箱复用 AI 智能体基础设施、审批流、呼叫中心、即时通讯与工单等横向引擎，并在其上自由构建自有业务域。
- 以 PostgreSQL 18（pgvector）为主要数据库，愿意维护多服务、网络和异步任务。

## 不适合的场景

- 只需要轻量单体原型，无法承担多服务运维成本。
- 团队限定 Vue 或 MySQL，需要低成本直接适配。
- 希望无需账户、密钥或中继即可真实运行大模型、短信和电话链路。
- 需要已有生产容量或服务等级保证；开源源码与本机门禁不能提供这种保证。

## 对比入口

请按当前版本核对各项目的架构、前端生态、许可证、维护状态、迁移策略和实际所需业务，避免把历史功能表当成实时结论：

- [gin-vue-admin](https://github.com/flipped-aurora/gin-vue-admin)
- [go-admin](https://github.com/go-admin-team/go-admin)
- [RuoYi-Cloud](https://gitee.com/y_project/RuoYi-Cloud)
- [Simple Admin](https://github.com/suyuan32/simple-admin-core)

[GopherForge 产品范围](PRODUCT_LINES.md) · [部署指南](deployment.md) · [Kubernetes 与 Helm](https://superiorchuo.github.io/gopherforge/docs/reference/kubernetes.html) · [在线 Demo](https://superiorchuo.github.io/gopherforge/)（仅假数据）
