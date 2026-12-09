# 产品范围与服务边界说明

本仓库交付 **GopherForge v2.0.0 纯净 Go 微服务脚手架与横向引擎底座**（原旧单体、旧脚手架下游仓以及垂直业务示例已收口或归档至 `v1.1.0` 快照，主线仅聚焦通用平台底座与横向基础设施引擎）。

| 交付面 | 目录 | 启动 |
|--------|------|------|
| 主应用微服务 | `microservices/` | `cd microservices && make compose-up`（自动准备共享网络、infra 和应用栈） |
| 呼叫媒体栈 | `freeswitch-cc/` | `cd freeswitch-cc && docker compose up -d --build` |

## 能力与成熟度边界（12 微服务 = 7 核心平台 + 5 横向引擎）

| 能力 | 服务 | 分类 / 成熟度 |
|------|------|--------------|
| 登录 / JWT / 刷新 / 吊销 / OAuth2 / OIDC | `auth-service` | Core GA |
| RBAC 用户角色权限部门 / 多租户套餐 | `identity-service` | Core GA |
| 菜单字典公告设置、ACME 边缘 TLS 与代码生成 | `system-service` | Core GA |
| 登录/操作/审计日志与 Outbox 消费 | `audit-service` | Core GA |
| 文件上传（本地 / MinIO / S3） | `file-service` | Core GA |
| 网关治理 / 告警 / 监控 / 健康检查 / metrics | `monitor-service` | Core GA |
| 站内信 / 邮件 / 短信与告警触达 | `notify-service` | Core GA（需外部通道配置） |
| 独立 goose 数据库迁移与演练 | `migrator` | Core GA |
| 可选双模高密度核心组合进程 | `allinone-core` | Core GA（Swarm 6 核合一 2×HA） |
| AI Agent Infra（模型治理 / 配额 / Hybrid RAG / Agent Kernel） | `ai-service` | 横向引擎（需模型凭据） |
| 审批流引擎与表单构建器 | `bpm-service` | 横向引擎（Core GA） |
| FreeSWITCH 呼叫中心控制面（坐席 / IVR / 队列 / 话单 / 计费） | `cc-service` + `freeswitch-cc/` | 横向引擎（需 `CC_FS_API_BASE`） |
| 即时通讯与在线工作台（WebSocket / 排队 / 知识库 / 转工单） | `im-service` | 横向引擎 |
| 工单与 SLA 引擎（兼作新增微服务标准参考模板） | `ticket-service` | 横向引擎 |

> `microservices/services/` 下包含 **12 个 API 服务进程**、**1 个独立迁移器 `migrator`**、可选双模入口 `cmd/allinone`，以及跨服务公共库 `shared/`（非独立进程）。数据库迁移 SQL 真源位于 `microservices/services/monitor/migrations/`（v2.0.0 4 份干净基线 SQL），由 `migrator` 容器幂等执行 `up`。
