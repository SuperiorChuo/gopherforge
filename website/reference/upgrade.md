---
title: 版本升级
description: GopherForge 版本策略、镜像升级步骤与跨版本前向迁移清单（涵盖 v2.0.0 至 v2.5.0 的 7/7 RLS strict、双模 Helm 与 gRPC mTLS 升级要点）。
---

# 版本升级

## 版本策略

- 遵循 [SemVer](https://semver.org/lang/zh-CN/)；自 **1.0.0** 起核心平台与公开稳定 API 保持向后兼容，破坏性变更与 `Experimental` 业务域调整会在 [更新日志](/changelog) 与本页明示。
- 数据库迁移用 goose，**只前进不自动回退**——升级前备份是硬要求，回滚代码前先确认新迁移与旧代码兼容。
- 每个正式版都有 GitHub Release（notes 与更新日志同源）和 ghcr.io 版本化镜像。

## 通用升级步骤

升级时，源码和镜像使用同一版本标签。本例使用 [v2.5.0](https://github.com/SuperiorChuo/gopherforge/releases/tag/v2.5.0)。

**使用镜像部署 / 升级（v0.2.0 起）**

```bash
# 0) 先备份并在隔离副本演练，参见部署指南
cd /opt/gopherforge/microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v2.5.0
docker compose --profile compose-fallback pull
docker compose --profile compose-fallback up -d --no-build
docker compose --profile compose-fallback ps
```

应用回退不等于数据库回退。先验证 schema 兼容性；不兼容时按演练方案恢复匹配的数据库备份与应用，不能仅切旧镜像。

从源码构建时，先检出目标版本标签，再运行 `make compose-up`。

## 从 2.4.0 升级到 2.5.0

**零新增数据库迁移（Schema 保持在 `000104`）**，100% 向后兼容 `v2.4.0` 数据结构、12 微服务拓扑与双模 `allinone-core`：

- **7/7 全域 PostgreSQL RLS `strict` 默认启用**：`scripts/ops/provision-db-roles.py` 现将 `core`、`ticket`、`bpm`、`notify`、`cc`、`im`、`ai` **全部 7 个受限运行域**默认配置为 `GAK_DB_SCOPE=strict`（PostgreSQL `FORCE ROW LEVEL SECURITY` DefaultDeny）。升级前若存在自研未标记租户上下文的 DAO 查询，请先按 [数据库、迁移与租户隔离](/guide/database-tenancy) 显式标注 `dbscope.Tenant` 或 `dbscope.System`/`Worker`；升级后无需改表，直接同步 `.env` 并滚动更新即可。
- **内部 gRPC 双向 mTLS 热轮转与 `GRPC_INTERNAL_TOKEN` 零信任鉴权**：生产环境建议统一在 `.env` 或 Helm Secret 注入随机 32+ 字节 `GRPC_INTERNAL_TOKEN` 并开启 `GRPC_AUTH_REQUIRED=1`；Kubernetes 部署可直接使用新增的官方 Helm Chart（`platform/deploy/helm/go-admin-kit/` + `values-prod.yaml`），一键启用 `cert-manager` 内部 CA 与工作负载双向 mTLS 自动续期（`templates/grpc-mtls.yaml`），证书文件变更时服务端/客户端自动免重启热加载。
- **全栈 12 服务多副本无单点高可用**：`cc-service` 新增 Redis Pub/Sub 跨副本 WebSocket 广播与票据防重放，`monitor`/`audit`/`cc`/`ticket`/`bpm` 后台任务全部接入 `leader.RunSingleton` 选主，Swarm 与 Helm 默认 `replicas: 2` 平滑零停机滚动；Compose/Swarm/Helm Traefik 网关同步拦截外部请求 `/api/v1/*/internal/*`（返回 `403`）。
- **升级后验收**：检查全栈服务双副本 `2/2` 就绪、`/api/v1/health/ready` 与各域就绪探针返回 `200`、外部探测 `/api/v1/ai/internal/health` 返回 `403`，以及各服务日志零 `SQLSTATE 42501` / RLS 异常。

## 从 2.3.0 升级到 2.4.0

无破坏性变更，100% 向后兼容 `v2.0.0`–`v2.3.0` 冻结数据库基线（`000001`–`000018`）、12 微服务拓扑与双模 `allinone-core`：

- **7 份前向增量迁移（`000098`–`000104`）**：升级前务必先做 PostgreSQL 备份并在隔离副本演练，由独立 `migrator` 按序执行：
  - `000098_cc_quality_recording_compliance.sql`：呼叫中心逐通话 MOS/抖动/丢包/PDD 质量指标、隐私录音与 MinIO/S3 归档元数据。
  - `000099_cc_realtime_voice_ai.sql`：实时语音 AI 流、坐席副驾驶转写/话术建议与情绪合规告警表。
  - `000100_cc_acd_predictive_dialer.sql`：自研分布式 ACD 技能矩阵、路由策略、预测外呼与外显号码池表。
  - `000101_cc_ai_voicebot.sql`：AI 语音机器人配置、对话日志、工具调用轨迹与转人工交接记录表。
  - `000102_ai_agent_foundation_upgrade.sql`：AI Agent Kernel v4 长期记忆、发布通道、RAG v2 中文分词/多维向量异步入库任务（`ai_kb_ingest_jobs`）与可视化 DAG 工作流（`ai_workflows` / `ai_workflow_runs`）。
  - `000103_cc_sip_cluster_domains.sql`：多节点无状态 FreeSWITCH 集群、SBC 拓扑与多租户 SIP 域并发配额表。
  - `000104_im_million_scale_rich_and_push.sql`：IM 富消息列（引用/编辑/表情/`@`）、双端送达游标（`agent_last_delivered_seq` / `visitor_last_delivered_seq`）与离线推送设备表 `im_push_devices`。
- **呼叫中心与 IM 升级说明**：
  - 启用呼叫中心模块时，先升级 `freeswitch-cc`（含 `control-api`、`voicegw` 与可选 Kamailio/`rtpengine` SBC 栈），再运行迁移 `000098`–`000104` 并升级 `cc-service`；未启用 SBC 集群的既有单机拓扑保持零改动兼容。
  - IM 默认继续使用 `embedded` 内置 WebSocket 传输与直写模式（零配置升级）；需要 L 档百万级接入或零停机切流时，可按需配置 `IM_TRANSPORT=hybrid|centrifugo` 与 `IM_WRITE_MODE=jetstream`（配合独立 `imsink`）。
- **OpenAPI 3.1 与 AI / 租户边界收口**：
  - OpenAPI 3.1 扩展至 **697 条路径 / 864 个端点 / 13 个分组 / 1,452 个组件 Schema**（100% 强类型契约），同步更新 `schema.d.ts`。
  - 全服务完成 `dbscope` 租户隔离收口，请核对任何自定义后台任务是否显式传入租户上下文。
- **升级后验收**：确认 `migrator` 到达 `000104`，检查 `/api/v1/health/ready`、`/system/api-docs`、AI 助手与 Agent Studio、IM 协议 v2 连接及呼叫中心工作台与质量报表正常。

## 从 2.2.0 升级到 2.3.0

无破坏性变更，100% 向后兼容 `v2.0.0`–`v2.2.0` 冻结数据库基线（`000001`–`000018`）、12 微服务拓扑与双模 `allinone-core`：

- **5 份前向增量迁移（`000093`–`000097`）**：继续保留 `000001`–`000018` 冻结迁移原字节不变与 `19`–`92` 历史兼容号段。升级前务必先做 PostgreSQL 备份并在隔离副本演练，由独立 `migrator`（内置 PostgreSQL 咨询锁）按序执行：
  - `000093_cc_call_settlement.sql`：呼叫中心话单与结算任务原子入库、按通话 ID 去重与并发额度保护。
  - `000094_audit_event_receipts.sql`：审计日志 JetStream 消费回执同事务提交去重表。
  - `000095_ai_schedule_occurrences.sql`：AI Agent 定时任务按计划时刻去重与失败重试记录。
  - `000096_runtime_schema.sql`：收敛各业务域运行时表结构至迁移器统一管理。
  - `000097_legacy_schema_parity.sql`：补齐历史库知识库同步、告警认领、维护静默窗、配置快照与审计哈希链字段。
- **呼叫中心升级顺序（关键）**：启用呼叫中心模块时，**必须先升级 FreeSWITCH `control-api`，再执行增量迁移 `000093`–`000097` 并升级 `cc-service`**；历史已完成话单保留版本 `0`，不会重复回扣。
- **可选高可用、灾备与受限账号（Opt-In）**：默认单机 Compose 与 Swarm 拓扑零改动平滑升级。生产可按需启用 PostgreSQL 异机物理备库 / PITR / 异地加密备份拉取与隔离演练、Redis Sentinel、Swarm 双栈多节点发布/完整包回退以及 7 组受限数据库运行账号；注意工单（`ticket`）与审批（`bpm`）已默认拒绝无租户上下文查询，升级前请核对自定义后台调用。
- **OpenAPI 3.1、国际化与认证策略更新**：
  - OpenAPI 3.1 升级至 100% 强类型契约（615 路径 / 767 端点 / 1,251 Schema）并开放内置 `/system/api-docs` 菜单，前端 `schema.d.ts` 全同步。
  - 英文词典拆分为 9 个路由按需分包（`en/core` 首包体积下降 85.5%，中文界面保持 0 kB 额外加载开销），全站清扫 132 处英文漏译。
  - 首次改密与个人中心密码校验改为严格按 8–128 个 UTF-8 字节及英文大小写、数字执行；`allinone-core` 接入 OTel 链路追踪中间件与就绪/存活分离探针。
- **升级后验收**：确认 `migrator` 到达 `000097`，检查 `/api/v1/health/live` 与 `/api/v1/health/ready`、`/system/api-docs`、呼叫中心话单结算、通知分类实时同步与 Prometheus/Grafana 指标采集正常。

## 从 2.1.0 升级到 2.2.0

无破坏性变更，100% 向后兼容 `v2.0.0` / `v2.1.0` 数据库基线、12 微服务拓扑与双模 `allinone-core`：

- **11 份前向增量迁移（`000008`–`000018`）**：升级前务必先做 `pg_dump` 备份并在隔离副本演练，由独立 `migrator` 自动按序执行：
  - **Auth v2 现代认证（`000008_auth_sso_otp_oidc.sql`、`000009_auth_passkey_stepup.sql`）**：新增多租户外部 SSO 身份源（`auth_identity_providers`）、邮箱/短信 OTP 无密码登录与重置、OIDC `end_session` 与 RFC 8628 设备授权流、Passkey/WebAuthn 凭证表（`user_webauthn_credentials`）及全平台通用 Step-Up 二次确认。生产建议在 `.env` 配置 `AUTH_SECRET_ENCRYPTION_KEY`（静态加密 OIDC 私钥/TOTP/SSO 密钥）并在「系统设置 → 安全设置」或 `WEBAUTHN_RP_*` 确认 Passkey Relying Party 域名。
  - **12 模块全面打磨升级（`000010`–`000018`）**：覆盖 AI 生图与 Agent Studio / RAG 调试（`000010`、`000014`）、IM 客户 360 / 质检 / 知识盲区（`000011`、`000012`）、工单看板 / 模板 / CSAT（`000013`）、BPM 外出代理与超时升级（`000015`）、CC 话后小结 / 外呼线索池 / 4 维质检与坐席状态（`000016`）、消息个人偏好 DND 与监控告警认领/静默窗（`000017`）、审计防篡改哈希链 / 配置快照 / 文件孤儿清理（`000018`）。
- **密码与会话安全行为升级**：新密码自动使用 Argon2id 哈希并在登录时对历史 bcrypt 透明升级；Refresh Token 启用令牌族（`family_id`）重放吊销；禁用 2FA、重置 OAuth2 客户端密钥、创建高权限 PAT 与修改企业 SSO 均强制 Step-Up 二次确认。
- **升级后验收**：检查 `migrator` 迁移日志确认到达 `000018`，核对 `/api/v1/health/ready`、Auth v2（SSO / OTP / Passkey / Step-Up）、`/system/api-docs` OpenAPI 3.1 契约及核心业务页面可用性。

## 从 2.0.0 升级到 2.1.0

无破坏性变更，顺延追加 3 份前向迁移（`000005_personal_access_tokens.sql`、`000006_ai_wave2_infra.sql`、`000007_hr_org_chart.sql`）：

- 引入个人访问令牌 PAT、AI Wave 2（OpenAI 兼容 API 网关 / Hybrid RAG / MCP 工具 / Agent 审批台）、HR 混合布局组织架构图与编制管理、全站 `GraphCanvas` 拓扑画布及四大横向引擎（工单 SLA / IM 悬浮窗与 AI 建议 / CC 全局 WebPhone / BPM 并行网关与动态表单）深度闭环。

## v2.0.0 破坏性大版本（纯净 12 微服务脚手架 + 4 份干净基线 SQL）

**`v2.0.0` 是破坏性架构重塑大版本（Breaking Major Release），面向纯净数据库实例全新初始化，不支持从 `v1.x` 原地增量迁移：**

- **纯净脚手架定位（12 微服务 = 7 核心底座 + 5 横向引擎）**：移除 4 个垂直行业业务域（`crm` / `mp` / `pay` / `visibility`）与历史 Hermes（`clients/hermes-manager`、3D 办公室与 Three.js 依赖），保留全部 7 项核心平台服务（`auth`/`identity`/`system`/`audit`/`file`/`monitor`/`notify`）与 5 大可插拔横向引擎（`ai` / `bpm` / `cc`+`freeswitch-cc` / `im` / `ticket`）。
- **数据库重置为 4 份干净基线 SQL**：`microservices/services/monitor/migrations/` 由历史 89 份补丁重置为 4 份干净基线文件（`000001_init_core_schema.sql` ~ `000004_init_seed_data.sql`），覆盖 `public` + 8 个服务专属 Schema 共 73 张 SQL 管理表，并由 `scripts/release-migrations.py` 冻结 SHA-256 基线。
- **GHCR 镜像矩阵收口为 15 个多架构镜像**：12 个 API 服务 + 独立 `migrate` + `frontend`（Compose 14 个核心编排镜像）+ 可选双模 `allinone`（6 核合一 2×HA + 6 独立微服务）。
- **如何选择版本**：
  - 全新项目、专注微服务底座 + AI/BPM/CC/IM/Ticket 横向引擎 → 直接使用 **`v2.0.0`**（全新空库启动，`migrate` 自动初始化 4 份基线 SQL）。
  - 现有 `v1.x` 生产环境、依赖旧 CRM / 公众号 / 支付 mock / AI 可见度业务表 → 停留在 **`v1.1.0`** 历史完整快照；如需迁移至 `v2.0.0`，请在隔离环境初始化新库后按表迁移核心身份与配置数据。

## 从 1.0.0 升级到 1.1.0

无破坏性变更，100% 向后兼容既有 API、gRPC 契约与独立 16 服务部署形态：

- **两份无损前向性能迁移**：按 `release-map.json` 顺延追加 `perf_hot_path_indexes`（热点查询复合索引）与 `perf_dedup_indexes`（清理 225 个历史精确重复索引并补齐 `pay_svc.pay_callback_jobs` 待处理部分索引）。均为 forward-only，`Down` 明确拒绝执行，不触碰任何业务数据行。
- **可选切换双模 `allinone-core`**：`1.1.0` 镜像矩阵增至 **19 个多架构镜像**（新增 `go-admin-kit-allinone`）。现有 Compose / Swarm 用户无需改动即可原地升级；如需在 Swarm 启用高密度双模（6 核合一 2×HA + 10 业务微服务），参见 [部署指南](/reference/deployment#双模高密度部署-swarm-allinone-core)。
- **默认无 Consul 发现与日志瘦身**：Swarm 栈默认 `CONSUL_ADDR=disabled`、`GRPC_DISCOVERY_MODE=dns` 与 `LOG_FILE_ENABLED=false`（容器日志统一由 Docker `json-file` 轮转）；如现有环境仍依赖 Consul，可在 `.env` 显式覆盖。
- **全站液态玻璃 UI 与前端预压缩**：浏览器端自动生效，Nginx 启用 `gzip_static` 直出 9 级预压缩资源；支付中心在 `1.1.0` 仍保持 `mock` 渠道边界。

## 从 0.9.0 升级到 1.0.0

- **Agent Kernel v1/v2/v3（多轮会话、HITL 审批与混合检索 RRF）**：新增三份前向迁移（`agent_kernel_sessions`、`agent_kernel_hitl`、`agent_kernel_hybrid_rag`），引入会话历史表、人工审批门控与 `ai_document_chunks.tsv` 全文 GIN 索引；确认 PostgreSQL 已启用 `pgvector` 并先在隔离副本演练。

- **独立迁移器 `migrator`**：数据库迁移与演练从 `monitor` 拆为独立服务 `microservices/services/migrator`，正式镜像矩阵由 17 个增至 **18 个**（新增独立 `migrate` 镜像；SQL 迁移真源仍保留在 `monitor/migrations/`）。
- **底座与网关 `ForwardAuth` 收敛**：`shared/pkg/bootstrap` 与 `shared/pkg/middleware` 收敛各服务 HTTP 引导与双模鉴权；全部受保护业务路由（含 `bpm`）在网关统一挂 `auth-chain`（`auth-sanitize` + `auth-verify`）。
- **`system-service` 双副本高可用**：Swarm 栈 `docker-stack.yml` 中 `system-service` 启用 2 副本与 `start-first` 零停机滚动更新（配合去重后的菜单种子保护）。
- **Hermes 控制面软下线**：移除 `ai-service` 的 `/ai/hermes/*` 路由与前端 `/hermes/*` 菜单入口，新增单向迁移 `decommission_hermes_menus_permissions` 清理相关菜单与 `ai:hermes:*` 权限并保留 `hermes_*` 历史业务表数据；AI 治理聚焦通用模型、用量与配额。
- **单仓文档与演示收口**：文档站 `website/`、静态 Demo 与双语 README 并入单一微服务主仓维护，退役旧单体与旧脚手架下游仓。
- **支付边界不变**：`pay-service` 在 `1.0.0` 仍仅提供隔离测试/演示用 `mock` 渠道，生产保持 `PAY_DEMO_MODE` 关闭；真实支付渠道按 `1.1.0` 规划。

## 从 0.8.0 升级到 0.9.0

- **历史冻结**：monitor 已发布的 84 份 SQL，最高编号为 `000113`，保持原路径、原字节；其他已发布 SQL 同样不得覆盖。编号有历史间隔，84 是文件数量，不是最高迁移编号。
- **仅追加三份网关迁移**：`000114_gateway_governance.sql` 添加网关策略版本、状态、菜单和权限；`000115_gateway_alerting.sql` 添加服务目标、最小样本数、样本不足状态及通知投递重试字段；`000116_gateway_alert_replay.sql` 保留删除规则后的事件关联并建立回放索引。monitor 迁移合计 87 份，最高编号 `000116`。
- **禁止数据库 down/reset**：三份新增迁移的 `Down` 会明确报错。升级前备份数据库、上传、配置和密钥，在隔离副本演练 0.8.0 带数据升级及恢复；失败时恢复升级前备份和匹配的应用版本，不能只切旧镜像继续使用新 schema。
- **验收网关与会话链路**：核对网关菜单/权限、策略发布、服务目标与告警历史、通知失败重试、事件回放，以及公开 cookie、WS ticket 和请求刷新行为；健康检查不替代这些验收。

## 0.7.0 → 0.8.0 注意事项

- 发行范围扩展为完整业务产品，主应用 16 个 API 服务＋AI worker；资源、路由、权限与外部供应商配置需重新核对。
- 保留全部公开历史 SQL 原路径和字节，追加 32 份 forward-only 迁移；不要用源码迁移目录覆盖既有历史。
- 必须先备份，在隔离副本验证带数据升级、菜单/权限、序列、API、worker、UI 与监控；禁止生产 `goose down/reset`。
- 媒体与客户端独立启动；源码可用不表示支付、短信、AI 或电话外部链路已开通。
- 候选尚不等于正式发行，镜像、Release 和 Pages 状态分别核对。

## 0.6.0 → 0.7.0 注意事项

**1. 源码构建者：Go 工具链基线提升至 Go 1.27.0。** `go.work` 与各模块基线统一；shared 弹性调用真实采用了 Go 1.27 的 `Options.DoResult[T]` generic method，旧版本 Go 无法编译当前源码。使用官方镜像部署的用户不受影响。

**2. 前端路由 CSS 按需分包与组件拆分。** 认证、仪表盘、监控与日志样式随路由异步加载，首屏 CSS 大幅缩减；BPM 设计器与短信管理完成职责拆分，对外 API 与数据格式完全向后兼容。

**3. 公共 shared 底座收敛。** 数据库、缓存、Redis、验证码、健康检查、链路追踪与运行时配置订阅统一下沉到 `shared/pkg`，删除了各服务内的冗余副本。

## 0.5.0 → 0.6.0 注意事项

**1. 边缘证书生命周期 V2 与私钥加密。** ACME 账户私钥与证书私钥在数据库中启用 AES-256-GCM 封装加密；证书签发后由 `system-service` 写入 Traefik 动态配置目录，网关自动热重载，无需重启容器。

**2. 核心运行时与存储基线升级。** PostgreSQL 18、Redis 8、NATS 2.12、Traefik 3.7、Prometheus 3.13 与 Grafana 13。升级前请完成 `pg_dump` 备份。

**3. gRPC 契约与服务发现。** 服务间调用引入 Consul 服务发现与带连接池的 gRPC 客户端；BPM 审批发起支持幂等键。

## 0.4.0 → 0.5.0 注意事项

**1. 密码重置邮件链路。** 新增 `POST /password/forgot` 与 `POST /password/reset` 接口（迁移 `000060`）；启用该功能需在后台配置 SMTP 邮件服务。

**2. 租户存储配额。** 新增 `tenant_packages.storage_quota_mb` 字段（迁移 `000061`），默认 0 代表不限额度。

**3. 审计日志 CSV 导出。** 支持按筛选条件流式导出 UTF-8 BOM CSV 文件。

## 0.3.0 → 0.4.0 注意事项

**1. 统一任务中心。** 统一任务账本与服务心跳监控（迁移 `000050` 系列），离散任务逐次留痕。

**2. 通知模板体系。** 支持站内信、邮件与短信模板的集中管理与渠道路由。

## 0.2.0 → 0.3.0 注意事项

无破坏性变更，平滑升级；按影响排序：

**1. 安全依赖升级（建议尽快跟进）。** grpc 1.82.1（GHSA-hrxh-6v49-42gf）与 bpm 的 x/crypto 0.54 / x/net 0.56（2026-07-25 披露的 ssh/agent/knownhosts 与 html/idna 系列 HIGH CVE）。v0.2.0 镜像仍带漏洞版本依赖，这是切到 v0.3.0 最直接的理由。

**2. bpm 弱凭据判定收紧（唯一可能被感知的行为变化）。** 生产环境下 `dev-` 前缀形态的 token（如 `dev-xxx` 的 `BPM_INTERNAL_TOKEN`）将被视为占位符并 fail-closed 归零——internal 端点会返回 503。如果你确实在生产用这种形态的 token，升级前换成强随机值即可。

**3. 新增审计日志保留策略（opt-in，默认关闭）。** 设 `AUDIT_LOG_RETENTION_DAYS=N` 才生效，不设则行为与 0.2.0 完全一致；详见[审计日志](/modules/audit)。

**4. 官方镜像自本版起双架构**（`linux/amd64` + `linux/arm64`），arm64 部署不再需要本地构建。

## 0.1.0 → 0.2.0 注意事项

按影响从大到小：

**1. 生产弱凭据会被拒绝启动（行为变化，最容易踩）。** 0.2.0 给全部服务加了 `APP_ENV=production` 启动期校验：`JWT_SECRET` ≥32 位非占位、DB/Redis 密码非弱值、对象存储凭据（仅 s3/minio 模式）、OAuth client_secret 与 SMTP 密码（仅对应功能开启时）。**升级前先检查 `.env`**——0.1.0 带弱密码能跑，0.2.0 直接拒绝启动，报错信息会指明哪项不合格。这是护栏不是故障，把凭据换强即可。

**2. Compose 拆成双栈（首次切换有一步）。** 有状态服务移入 `docker-compose.infra.yml`（project 固定 `go-admin-kit-infra`），两栈经外部网络 `go-admin-kit-net` 互通。从 0.1.0 升级：先建网络（`make compose-up` 已内置该步骤），数据卷名不变、**数据零迁移**；此后操作 infra 栈必须显式 `-p go-admin-kit-infra`。

**3. 新增 bpm-service（审批流）。** 新服务 + 新表（迁移 000023/000025/000026/000027 自动跑）+ 网关新路由。内存预算加一个 Go 进程；不用审批流可以不配 `BPM_INTERNAL_TOKEN`（internal 端点会 503，其余功能不受影响）。

**4. 镜像名版本化（无感，但值得知道）。** compose 镜像名变为 `${IMAGE_PREFIX:-go-admin-kit}-<服务名>:${IMAGE_TAG:-latest}`——两个变量都不设时与 0.1.0 行为完全一致；设了即可用 ghcr 官方镜像部署与按版本回滚。

**5. 源码构建者：Go 工具链升至 1.26.5。** `go.work` 与各模块声明了 `toolchain go1.26.5`（消除 stdlib 可达漏洞）；`go` 语言版本指令未抬高，下游模块不被强迫升级。

**6. 新能力（选用）。** OAuth2/OIDC 授权服务端（含 PKCE、token 内省、JWKS）、运维管理面（任务心跳 / 服务健康总览 / Prometheus 告警闭环）、审批流加签与委派、全服务 `/metrics`、部门主管选人、Kubernetes 部署指南（`docs/deploy-k8s.md`）。功能清单详见[更新日志](/changelog)。

## rc 版本说明

`-rc.N` 预发布仅供尝鲜：CHANGELOG 可以没有对应段落（release notes 退化为提交摘要）、`latest` 镜像不更新。生产环境永远只跟正式版 tag。
