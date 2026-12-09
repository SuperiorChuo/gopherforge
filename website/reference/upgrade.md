# 版本升级

## 版本策略

- 遵循 [SemVer](https://semver.org/lang/zh-CN/)；自 **1.0.0** 起核心平台与公开稳定 API 保持向后兼容，破坏性变更与 `Experimental` 业务域调整会在 [更新日志](/changelog) 与本页明示。
- 数据库迁移用 goose，**只前进不自动回退**——升级前备份是硬要求，回滚代码前先确认新迁移与旧代码兼容。
- 每个正式版都有 GitHub Release（notes 与更新日志同源）和 ghcr.io 版本化镜像。

## 通用升级步骤

升级时，源码和镜像使用同一版本标签。本例使用 [v2.0.0](https://github.com/SuperiorChuo/gopherforge/releases/tag/v2.0.0)。

**使用镜像部署 / 升级（v0.2.0 起）**

```bash
# 0) 先备份并在隔离副本演练，参见部署指南
cd /opt/gopherforge/microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v2.0.0
docker compose --profile compose-fallback pull
docker compose --profile compose-fallback up -d --no-build
docker compose --profile compose-fallback ps
```

应用回退不等于数据库回退。先验证 schema 兼容性；不兼容时按演练方案恢复匹配的数据库备份与应用，不能仅切旧镜像。

从源码构建时，先检出目标版本标签，再运行 `make compose-up`。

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
- **可选切换双模 `allinone-core`**：`1.1.0` 镜像矩阵增至 **19 个多架构镜像**（新增 `go-admin-kit-allinone`）。现有 Compose / Swarm 用户无需改动即可原地升级；如需在 Swarm 启用高密度双模（6 核合一 2×HA + 10 业务微服务），参见 [部署指南](/reference/deployment#双模高密度部署swarm-allinone-core)。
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
