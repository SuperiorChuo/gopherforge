---
title: 生产部署与高可用运维指南
description: GopherForge 生产部署拓扑（Compose / Swarm 双模 / 多节点 HA）、零停机滚动与资源调优、热更新与回滚 SOP、备份恢复与高可用演练及可观测安全基线。
---

# 生产部署与高可用运维指南

本手册面向生产环境部署与日常运维，覆盖 **12 个 API 微服务**（7 核心平台 + 5 横向引擎）、独立迁移器 `migrator`、内嵌于 `ai-service` 的 AI Worker、React 管理前端，以及可选的**双模高密度核心（`allinone-core`）**。呼叫中心媒体栈（`freeswitch-cc/`）另行独立部署。对应发布提交与镜像清单见 [v2.5.0 发行说明](https://github.com/SuperiorChuo/gopherforge/releases/tag/v2.5.0) 与仓库 [完整部署文档](https://github.com/SuperiorChuo/gopherforge/blob/main/docs/deployment.md)（Kubernetes 生产部署见官方 Helm Chart [platform/deploy/helm/go-admin-kit/](https://github.com/SuperiorChuo/gopherforge/tree/main/platform/deploy/helm/go-admin-kit) 与 [K8s 指南](https://github.com/SuperiorChuo/gopherforge/blob/main/docs/deploy-k8s.md)）。

## 生产前置条件

- **宿主与运行时**：Linux、Docker Engine **24+**、Compose v2；推荐 4C8G–8C16G 起步，具体容量以实际业务压测为准（参考 [性能基线与 SLO](/reference/benchmarks)）。
- **密钥与环境**：基于 `microservices/.env.example` 配置 `.env`（权限 `0600`），必须设置 `APP_ENV=production`、`JWT_SECRET`（≥ 32 位强随机值，如 `openssl rand -base64 48`），并为 PostgreSQL、Redis、内部服务令牌、MinIO/Grafana（启用时）配置独立强密码；禁止保留示例值。
- **网络与 TLS**：保持 `SERVICES_BIND_IP=127.0.0.1`，禁止将业务端口、数据库或监控面板直接暴露公网；公网统一经 HTTPS 反代到 Traefik，或由 `system-service` 内置 ACME HTTP-01（`/.well-known/acme-challenge`）为 Traefik `:443` 签发并热加载边缘证书。
- **外部集成与基线**：AI、短信、电话等外部供应商需自行配置凭据；首次登录账号 `admin` / `admin123` 必须立即修改密码。

## 部署拓扑对比

发布工作流共构建 **15 个唯一多架构镜像**（`linux/amd64,linux/arm64`，历史上自 **v0.3.0** 起提供双架构，每次发版仍须核对实际 Manifest 与公开 SHA）：12 个 API 服务 + 独立 `migrate`（`services/migrator`）+ `frontend`（对应 Compose 的 **14 个核心编排镜像**）+ 双模高密度核心镜像 `allinone`。

| 拓扑形态 | 编排文件 / 工具 | 镜像与服务规模 | 适用场景 | 运维特征 |
|---|---|---|---|---|
| **单机 Docker Compose** | `microservices/docker-compose.yml` + `docker-compose.infra.yml` | **14 个主应用镜像**（12 API + `migrate` + `frontend`）+ 独立 infra 栈 | 快速交付、测试验收、小型单机环境 | 应用栈任意 `down/up/rebuild` 不触碰有状态 infra 栈，经 `go-admin-kit-net`（`172.28.0.0/16`）互通 |
| **双模高密度 Swarm（推荐）** | `microservices/docker-stack.allinone.yml` + `docker-stack.yml` | 消费 **15 个 GHCR 镜像**（含 `allinone`）；`gak-core_allinone-core`（2 副本）+ 7 个 `gak_*` 业务/前端服务 | **8–16 GB 内存生产宿主**、零停机滚动发布 | 6 个高频核心域合入 2 副本，核心容器 `10 → 2`（**-80%**）、核心常驻内存降至 ~38 MiB（**-65%**） |
| **Kubernetes Helm（企业云原生）** | `platform/deploy/helm/go-admin-kit/` + `values-prod.yaml` | 支持 `allinone` 与 `microservices` 双模，全栈 `2+` 副本 + PDB/HPA + NetworkPolicy + `cert-manager` gRPC mTLS | **生产级 K8s 集群**、多租户强隔离与东西向零信任加密 | 一键开启 `GRPC_TLS_REQUIRED=1` + `GRPC_AUTH_REQUIRED=1`、边缘 `internal-api-deny` 与 7/7 RLS `strict` |
| **多节点高可用 Swarm** | `scripts/ops/ha/swarm-ha.py` | 固定私有仓库 `@sha256:` 摘要的双栈发布包（`gak-core.json` + `gak.json`） | ≥ 2 台 `gak.app=ha` 节点跨机容灾 | 共享存储（NFS/CephFS/GlusterFS）+ 节点取证预检 + 完整双栈版本切换/回退；自动阻断单机脚本误操作 |

### 单机 Docker Compose 快速部署

```bash
# 方式 A：源码构建启动（自动建网 → 起独立 infra → 以 compose-fallback 起应用）
git clone --branch v2.5.0 https://github.com/SuperiorChuo/gopherforge.git /opt/gopherforge
cd /opt/gopherforge
cp microservices/.env.example microservices/.env && chmod 600 microservices/.env
# 编辑安全配置后启动
make compose-up

# 方式 B：拉取 GHCR 正式版多架构镜像（固定版本标签，跳过本地编译）
cd /opt/gopherforge/microservices
docker network inspect go-admin-kit-net >/dev/null 2>&1 || \
  docker network create --subnet 172.28.0.0/16 go-admin-kit-net
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml up -d
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v2.5.0
docker compose --profile compose-fallback pull
docker compose --profile compose-fallback up -d --no-build
```

## 双模高密度部署（Swarm `allinone-core`）

在生产 Swarm 环境推荐启用 `microservices/docker-stack.allinone.yml`，将 6 个高频核心域（`auth`、`identity`、`system`、`audit`、`file`、`monitor`）合入 2 副本高可用 `gak-core_allinone-core`，并与 `docker-stack.yml` 中的 7 个全量 `2` 副本高可用服务（`ai`/`im`/`cc`/`ticket`/`notify`/`bpm`/`frontend` 均已通过 Redis Pub/Sub 扇出与 `leader.RunSingleton` 解锁双副本）组成无单点双栈：

- **零跳进程内鉴权**：Traefik 将核心域路由直达 `allinone-core:8080`，通过进程内 16 分片 L1 缓存（经 Redis Pub/Sub `gak:auth:invalidate` 跨副本失效）直接完成验签，消除核心路由的外部 `ForwardAuth` HTTP 子请求。
- **100% 兼容独立微服务**：`allinone-core` 注册 `go-admin-kit-{allinone,auth,identity,system,audit,file,monitor}` 网络别名，同时暴露兼容 HTTP 端口 `8081`–`8086`（含 `:8082/internal/verify`）与内部 gRPC 端口 `9081`–`9083`（原生 `dns:///` 发现，`CONSUL_ADDR=disabled`），并通过 Redis 分布式锁（`gak:allinone:workers:leader`）保证定时任务、Webhook、EdgeCert 与 NATS 消费者仅在单 Leader 副本运行。
- **零停机切回独立 6 核**：随时可通过 `ALLOW_LEGACY_CORE_COEXIST=1` 切回拆分模式。

```bash
cd /opt/gopherforge/microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v2.5.0

# 1) 部署 2×HA 双模核心栈（独立栈名 gak-core）
docker compose -f docker-stack.allinone.yml config \
  | sed -e '/^name:/d' -e 's/\(cpus: \)\([0-9][0-9.]*\)$/\1"\2"/' \
  | docker stack deploy --resolve-image never -c - gak-core

# 2) 如需无损切回 6 个独立核心服务：
ALLOW_LEGACY_CORE_COEXIST=1 bash ../scripts/swarm-redeploy.sh \
  auth-service identity-service system-service audit-service file-service monitor-service \
  && docker stack rm gak-core
```

### 多节点高可用 Swarm 发布流水线

跨节点发布由 `scripts/ops/ha/swarm-ha.py` 托管，要求至少 2 台标记 `gak.app=ha` 的 Ready/Active Linux 节点、私有镜像仓库摘要（`@sha256:...`）与统一路径的读写共享挂载（`core_uploads`、`im_uploads`、`edge_cert`）：

```bash
umask 077
tool=scripts/ops/ha/swarm-ha.py
release=/srv/gak-release/release-01

# 1) 渲染固定摘要的双栈声明（0600 权限，保留 $ 转义）
python3 "$tool" render --plan /srv/gak-release/source.json \
  --env-file /srv/gak-release/production.env --out "$release"

# 2) 在每台候选节点本机取证（镜像摘要、挂载权限、TCP 依赖探针）
python3 /srv/gak-release/swarm-ha.py node-check \
  --plan /srv/gak-release/plan.json --out "/srv/gak-release/$(hostname)-before.json"

# 3) Manager 汇总报告通过门禁后显式部署双栈并验收
python3 "$tool" preflight --plan "$release/plan.json" --nodes /srv/gak-release/before
docker stack deploy --detach=false --resolve-image never --with-registry-auth -c "$release/gak-core.json" gak-core
docker stack deploy --detach=false --resolve-image never --with-registry-auth -c "$release/gak.json" gak
python3 "$tool" verify --plan "$release/plan.json" --nodes /srv/gak-release/after \
  --gateway-url https://admin.example.org

# 4) 完整双栈版本回退（先只读预览，确认后带日志锁执行）
python3 "$tool" rollback --current /srv/gak-release/release-02/plan.json \
  --current-nodes /srv/gak-release/check-current \
  --plan "$release/plan.json" --nodes /srv/gak-release/check-good \
  --gateway-url https://admin.example.org --apply --journal /srv/gak-release/rollback.json
```

::: warning 多节点锁保护
凡由 `swarm-ha.py` 发布的受管服务均带有 `gak.ha.release` 标签。单机脚本 `scripts/swarm-redeploy.sh` 与 `scripts/ops/rollback.sh` 启动前会自动扫描该标签并直接拒绝执行，防止本地 `:latest` 覆盖摘要钉死、共享挂载与调度约束。
:::

## 零停机滚动与资源调优

| 维度 | 关键参数 / 机制 | 生产配置值与工程目的 |
|---|---|---|
| **滚动与排空** | `order` / `parallelism` / `delay` / `failure_action` | `start-first`、`parallelism: 1`、`delay: 3s`、`failure_action: rollback`；配合 `stop_grace_period: 25s`（前端 `15s`）与 `SHUTDOWN_DRAIN_SECONDS=5`，在途请求排空后再终止旧容器 |
| **主动探活** | Traefik LB Healthcheck | `allinone-core` 每 `1s` 探测 `/internal/lb-health`（健康窗口 `monitor: 45s`）；独立服务每 `2s` 探测 `/api/v1/health/live`（`monitor: 5s`），实现真·零 502 滚动 |
| **Go 运行时与内存** | `GOMAXPROCS` / `GOMEMLIMIT` / Limits | `allinone-core`：`GOMAXPROCS=4`、`GOMEMLIMIT=512MiB`（限制 `4.0 CPU / 576M`）；独立微服务：`GOMAXPROCS=2`、`GOMEMLIMIT=230MiB`（限制 `2.0 CPU / 256M`），关闭容器内文件日志改为 `json-file` 轮转 |
| **数据库连接池余量** | `DB_MAX_OPEN_CONNS` vs `max_connections` | PostgreSQL 18 设为 `max_connections=300`（`shared_buffers=1GB`、`effective_cache_size=3GB`）；`allinone-core` 单副本 `DB_MAX_OPEN_CONNS=25`（`DB_MAX_IDLE_CONNS=12`，`REDIS_POOL_SIZE=64`），为业务服务、迁移器、`psql` 与监控预留充足余量 |
| **Redis 安全内存护栏** | `--maxmemory` / `--maxmemory-policy` | `512mb` + **`noeviction`**（禁止 `volatile-lru`，避免内存吃紧时淘汰 JWT 黑名单、单次 WS 票据与限流键导致安全语义失效）；开启 AOF 并关闭默认 RDB（`--save ""`）避免 BGSAVE fork 内存翻倍 |
| **迁移并发与锁保护** | `migrator` 咨询锁 + 超时 | 独占会话执行 `pg_advisory_lock(hashtext('gopherforge_schema_migrations'))` 串行化并发迁移，并设置 `SET lock_timeout = '5s'` 与 `connect_timeout=10`，避免 DDL 长等锁拖垮线上读写 |
| **最小权限 DB 运行账号** | `GAK_RUNTIME_ROLES=1` | 配合 `GAK_SCHEMA_MODE=verify`，`scripts/ops/provision-db-roles.py` 幂等创建并校准 **7 组非超管登录角色**（`gak_rt_core` / `ai` / `im` / `cc` / `bpm` / `ticket` / `notify`），默认**全部 7/7 运行域强制 `strict`（DefaultDeny）**租户作用域；对接外部 PG 写入端时通过 `--via-compose` 临时容器执行 |

## 热更新、核验与回滚 SOP

日常发布遵循「部署前快照 → 预编译/滚动 → 自动化指纹核验 → 异常即时回滚」闭环：

```bash
# 1) 部署前为当前运行镜像打 :prev 快照（目标主机 microservices/ 目录）
../scripts/ops/rollback.sh snapshot

# 2) 快路径热更新：本地交叉编译 Go（linux/amd64）或本地前端构建 → 同步 → Swarm 滚动
./scripts/fast-deploy.sh allinone-core
./scripts/fast-deploy.sh frontend ai-service

# 3) 或在目标主机执行容器内编译与精细控制
bash scripts/swarm-redeploy.sh frontend                  # 局部更新，不滚动其他服务
bash scripts/swarm-redeploy.sh --sync-all allinone-core  # 改动 .env 后同步全栈配置
bash scripts/swarm-redeploy.sh --repair-gateway allinone-core  # 入口故障修复时跳过滚前基线

# 4) 异常回滚（两阶段预校验，支持 --dry-run、:prev 或固定版本标签）
../scripts/ops/rollback.sh rollback --dry-run allinone-core cc-service
../scripts/ops/rollback.sh rollback allinone-core cc-service
../scripts/ops/rollback.sh rollback --tag v2.2.0 --pull allinone-core
```

- **自动发布校验与留痕**：`swarm-redeploy.sh` 在滚动前后自动运行 `swarm-ha.py probe`（默认单次收敛上限 `GAK_ROLLOUT_TIMEOUT=900` 秒），完成后调用 `scripts/verify-deployment.py` 逐一核对 `BUILD_INFO.json` 的 `source_sha256`、网关与静态端口 `/version.json` 及全部运行副本的镜像 Digest，全部一致后追加写入 `deploy-log.jsonl`。
- **回滚边界**：应用镜像回滚**不等于**数据库 Schema 回退。`v2.0.0` 起采用 4 份干净基线 SQL（`000001`–`000004`）与不可逆前向迁移（`v2.4.0` 到达 `000104`）；如目标旧版本与当前表结构不兼容，必须使用演练通过的匹配数据库备份整体恢复，详见 [升级指南](/reference/upgrade)。

## 高可用、备份与灾备演练

### 备份与异地加密拉取体系

1. **本地每日全量逻辑备份（`scripts/ops/pg-backup.sh`）**：通过 `pg_dumpall` 备份主库 `go-admin-kit-postgres`（必需）与呼叫中心库 `fscc-postgres`（可选），严格检查 `PIPESTATUS`、`gzip -t` 完整性与解压后最小字节数，原子落盘后**仅在本次全部成功时**按 `RETAIN_DAYS`（默认 7 天）清理过期归档，避免失败时误删历史健康备份；支持 `BACKUP_STAMP` 生成发版前带标签快照与可选 `OFFSITE_RSYNC_TARGET` 同步。
2. **自动化隔离恢复演练（`scripts/ops/restore-drill.sh` / `restore-verify.py`）**：拉起 `--network=none` 临时 PG 容器，恢复最新定时备份或指定 `--stamp` 发布快照，校验零 SQL 错误、`goose_db_version`、Schema/表数量及核心业务行后自动销毁临时资源。
3. **异地加密备份拉取（全介质覆盖）**：
   - **数据库 SQL 归档（`scripts/ops/pg-pull.py`）**：由异地备份接收机通过严格校验主机密钥的 SSH 主动拉取，流式直入 `age` 加密并在文件名绑定源端 SHA-256，接收端仅落盘密文并完成全流解密校验。
   - **PITR 物理归档（`scripts/ops/pitr/age-pull.sh`）**：拉取自包含物理基线与已封段 WAL 流并加密为 `.tar.age`，校验 `cluster`、`backup_manifest`、`base.tar`、`pg_wal.tar` 与 WAL 完整性。
   - **上传文件、MinIO 与 NATS JetStream（`scripts/ops/assets/assets.py` + `pull.py` + `minio.go`）**：统一打包本机上传卷、MinIO 非版本化桶对象与 JetStream 流/消费者元数据，通过异地加密拉取落盘，并支持 `--drill` 隔离容器回放核验对象摘要与流序号。

### 按需启用高可用与时间点恢复（Opt-In）

- **PG 18 / pgvector 物理流复制备库与受控提升（`scripts/ops/ha/pg-standby.sh` / `pg-docker-drill.sh`）**：支持 `init`（`pg_basebackup` + `pg_verifybackup` + 承接 `max_connections=300`）、`status`、`source-position` 与受控 `promote`；强制校验源端系统标识、时间线、旧主无响应、WAL 重放追平及人工隔离凭证，拦截脑裂误提升。
- **PG 时间点恢复 PITR（`scripts/ops/pitr/pitr.sh` / `retention.py` / `docker-drill.sh`）**：使用有界物理复制槽（强制 `max_slot_wal_keep_size` 为有限正值，拒绝 `-1`）与 `pg_receivewal --synchronous` 持续封段归档；可在独立空卷恢复至精确微秒级 UTC 提交边界，启动后处于 `paused` + 只读状态供人工核验，本地保留清理前强制校验已恢复验证回执。
- **Redis 8 Sentinel 自动切换（`scripts/ops/ha/redis-ha.py`）**：提供 `render`（1 主 2 从 + 3 Sentinel、`min-replicas-to-write 1`，数据/管理/最小权限发现账号 `gak-discovery` 三权分立）与隔离演练 `drill`；应用侧通过 `docker-stack.sentinel.yml` 与 `docker-stack.allinone.sentinel.yml` 接入外部 Swarm Secret。

### 实测隔离演练 RTO / RPO 汇总

以下数据采自 [高可用、灾备与恢复演练报告](https://github.com/SuperiorChuo/gopherforge/blob/main/docs/ha-drill-report.md)（`v2.3.0`，共享多项目 Linux Docker 宿主，全程 `--pull=never` 与 `--network=none`/`--internal` 隔离执行，演练后遗留容器/网络/卷均为 **0**）：

| 演练项 | 入口脚本 | 实测耗时 / RTO | RPO 语义 | 核心校验结果 |
|---|---|---|---|---|
| **全量备份恢复** | `scripts/ops/restore-drill.sh` | **`93.9s`**（`main` 16.00 MiB + `fscc` 13.52 KiB） | 备份时间点快照（每日定时 + 发版前标签快照） | `main` 30/30 + `fscc` 10/10 项全通过；0 SQL 错误；`goose_db_version=97` |
| **PG 流复制备库与提升** | `scripts/ops/ha/pg-docker-drill.sh` | **`178.0s`**（含建备、验包、4 项防误升负测与 `pg_promote`） | 受控切换 **`0 B`**（零字节延迟追平） | 流复制 `streaming`、只读拒写、3 类误升拦截生效、新主向量读写正常 |
| **Redis Sentinel 自动切换** | `scripts/ops/ha/redis-ha.py drill` | 整机故障 **`8.7s`**（总 `36.2s`）；单进程故障 **`71.6s`**（总 `99.0s`） | 异步复制（`min-replicas-to-write 1`，已同步副本零丢失） | 存活法定人数自动选主、旧值保留、新主可写、`gak-discovery` 拒改配置 |
| **PG 时间点恢复（PITR）** | `scripts/ops/pitr/docker-drill.sh` | **`88.1s`**（含基线、封段、导出/导入与目标时间恢复） | 精确至已封段 WAL 内的微秒级 UTC 提交边界 | 恢复库精准剔除误操作后提交、`vector` 完整、`paused` + 只读 + `max_connections=300` |

## 可观测性栈、边缘 TLS 与生产安全清单

```bash
# 启动完整监控、日志与追踪栈（Prometheus + Alertmanager + Node Exporter + Loki + Promtail + Grafana + OTel + Jaeger）
docker compose --profile compose-fallback --profile monitoring up -d

# 按需在独立 infra 栈启用 MinIO 对象存储（首次按本机架构构建并校验服务端与 mc 的 SHA-256）
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml --profile storage up -d
```

- **Prometheus（`v3.16.0`，7 天 / 8 GB 保留）**：内置 **31 条规则**（15 条告警规则 + 16 条记录规则，分布在 `platform/deploy/prometheus/rules/alerts.yml` 与 `rules/profiles/allinone-fscc.yml`），按部署模式通过 `PROMETHEUS_CONFIG_FILE` 选择 `prometheus.yml`（Compose）、`prometheus.swarm.yml`（按任务 DNS 抓取 `tasks.gak-core_allinone-core:8080` 与独立 Swarm 服务）或 `prometheus.allinone-fscc.yml`（含 FreeSWITCH 副本与 ESL 规则）。`postgres-exporter` 默认关闭全表扫描采集器，`redis-exporter` 关闭 `LATENCY HISTOGRAM` 与 `CONFIG GET` 以免冲击主库。
- **日志与追踪加固**：Promtail（`3.6.11`）采集全容器 `stdout` 写入 Loki（`3.7.11`，保留 7 天）；OTel Collector（`0.166.0`）仅配置 `memory_limiter`（256 MiB）+ `batch` → `otlp/jaeger` 导出器（**无 `debug` 导出器**，避免日志膨胀与敏感信息外泄）；Jaeger v2（`2.23.0`）严格仅绑定回环 `127.0.0.1:16686`，**绝不经 Traefik 公网暴露 `/jaeger`**，运维经 SSH 隧道或 Grafana 内网数据源查询。
- **Traefik 边缘 TLS 与安全响应头**：Traefik `v3.8.1` 全局入口链强制执行 `auth-sanitize` → 单 IP 限流（默认均速 100 req/s、突发 200）→ 安全响应头（CSP、`nosniff`、`SAMEORIGIN`、`Referrer-Policy`）→ 响应压缩。`system-service` / `allinone-core` 作为唯一 ACME HTTP-01 签发者将证书原子写入 `/var/lib/go-admin-kit/edgecert/traefik-dynamic` 供 Traefik 热加载；真证书就绪后再在 `.env` 启用 `GATEWAY_HSTS_SECONDS=31536000` 与 `GATEWAY_HTTPS_REDIRECT_SCHEME=https`。

### 上线安全与验收清单

- [ ] 修改默认管理员 `admin` / `admin123`，配置强随机 `JWT_SECRET`、`AUTH_SECRET_ENCRYPTION_KEY`、`ENCRYPTION_KEY`、`GRPC_INTERNAL_TOKEN`（开启 `GRPC_AUTH_REQUIRED=1`，K8s 推荐同时启用 `cert-manager` 双向 mTLS）及 Swarm Secrets（`go-admin-kit-edge-cert-encryption-key`、`go-admin-kit-webhook-encryption-key`）。
- [ ] 收紧 `CORS_ALLOW_ORIGINS` 为正式 HTTPS 域名，确认边缘网关 `internal-api-deny` 对 `/api/v1/ai/internal/health` 返回 `403`，所有管理端口（Traefik `:8090`、Prometheus `:9090`、Alertmanager `:9093`、Grafana `:3003`、Jaeger `:16686`、PG/Redis/NATS/MinIO）仅绑定 `127.0.0.1` 或受控内网；若对外提供 Grafana 访问必须关闭匿名 Viewer。
- [ ] 核对 `GAK_RUNTIME_ROLES=1` 与 7/7 运行域 `*_DB_SCOPE=strict` 生效，配置每日定时备份（`scripts/ops/install-ops-cron.sh`）与异地加密拉取，并在上线前在隔离副本完成至少一次 `restore-drill.sh` 演练。
- [ ] 执行全链路就绪探针与 SLO 冒烟校验：`curl --fail http://127.0.0.1:8000/api/v1/health/ready` 与 `BASE_URL=http://127.0.0.1:8000 bash scripts/slo-probe.sh`，核对 API、AI Worker、前端 UI、监控指标与所需外部供应商链路全部正常。

延伸阅读：[Kubernetes 与 Helm 部署](/reference/kubernetes) · [升级指南](/reference/upgrade) · [性能基线与 SLO](/reference/benchmarks) · [监控与网关治理](/modules/observability) · [发行验证](https://github.com/SuperiorChuo/gopherforge/blob/main/docs/release-validation.md)。
