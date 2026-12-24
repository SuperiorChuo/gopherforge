# 产品范围与服务边界说明

本仓库交付 **GopherForge v2.5.0 企业级 Go 微服务脚手架与横向引擎底座**（原旧单体、旧脚手架下游仓以及垂直业务示例已收口或归档至 `v1.1.0` 快照，主线仅聚焦通用平台底座与横向基础设施引擎）。

| 交付面 | 目录 | 启动 |
|--------|------|------|
| 主应用微服务（Compose / Swarm） | `microservices/` | `make compose-up`（自动准备共享网络、infra 和应用栈） |
| 云原生双模 Helm 部署包（Kubernetes） | `platform/deploy/helm/go-admin-kit/` | `helm upgrade --install gak platform/deploy/helm/go-admin-kit -f values-prod.yaml` |
| 呼叫媒体栈（Kamailio SBC + FreeSWITCH） | `freeswitch-cc/` | `cd freeswitch-cc && docker compose up -d --build` |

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
| 可选双模高密度核心组合进程 | `allinone-core` | Core GA（Swarm / Kubernetes 6 核合一 2+ 副本 HA） |
| AI Agent Infra（Model Fabric / Agent Kernel v4 / RAG v2 / DAG 画布） | `ai-service` | 横向引擎（需模型凭据） |
| 审批流引擎与表单构建器（并行网关 / Webhook / AI 预审） | `bpm-service` | 横向引擎（Core GA） |
| FreeSWITCH 呼叫中心控制面（Kamailio SBC / VoiceGW / 分布式 ACD / AI Voicebot） | `cc-service` + `freeswitch-cc/` | 横向引擎（需 `CC_FS_API_BASE`） |
| 即时通讯与在线工作台（WS 协议 v2 / 可选 Centrifugo & JetStream / 六端 SDK） | `im-service` | 横向引擎 |
| 工单与 SLA 引擎（兼作新增微服务标准参考模板） | `ticket-service` | 横向引擎 |

> `microservices/services/` 下包含 **12 个全栈 `2+` 副本 HA API 服务**、**1 个独立迁移器 `migrator`**、可选双模入口 `cmd/allinone`，以及跨服务公共库 `shared/`（55 个共享包，非独立进程）。数据库迁移 SQL 真源位于 `microservices/services/monitor/migrations/`（`000001`–`000104`，其中 `000001`–`000018` 为 `v2.2.0` SHA-256 冻结基线），由 `migrator` 容器串行幂等执行 `up`，并全面启用 **7/7 全域 PostgreSQL `FORCE RLS strict`**。
