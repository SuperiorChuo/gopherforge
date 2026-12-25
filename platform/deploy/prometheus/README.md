# Prometheus 采集与告警配置（`v2.5.0`）

本目录维护 GopherForge 在 Docker Compose 与 Docker Swarm 场景下的 Prometheus 采集配置、告警规则与 `promtool` 单元测试；Kubernetes 场景请直接使用 Helm Chart 内置的 `ServiceMonitor`（`platform/deploy/helm/go-admin-kit/values.yaml` 中设置 `observability.serviceMonitor.enabled=true`，默认 `interval: 15s`）。

## 配置文件选择

| 部署方式 | 在 `microservices/.env` 设置的 `PROMETHEUS_CONFIG_FILE` | 采集范围说明 |
|---|---|---|
| 默认 Compose | `../platform/deploy/prometheus/prometheus.yml` | 静态容器名抓取 `go-admin-kit-monitor:8081`（`/api/v1/metrics`）、其余 11 服务（`:8082`–`:8096` `/metrics`）及 `postgres` / `redis` / `node` / `traefik` |
| Docker Swarm（经典 12 服务或双模 `allinone-core`） | `../platform/deploy/prometheus/prometheus.swarm.yml` | DNS SD 按副本发现 `tasks.gak-core_allinone-core:8080` 与 `tasks.gak_<svc>-service:<port>`，未部署的服务自动返回 0 目标 |
| 双模 `allinone-core` + 业务服务 + FreeSWITCH | `../platform/deploy/prometheus/prometheus.allinone-fscc.yml` | 拆端口抓取 `tasks.gak-core_allinone-core`（`:8081`–`:8086`）保留各逻辑 `service` 标签，并接入 `fscc-control-api:8090` 与 `rules/profiles/allinone-fscc.yml` |

> `postgres` 与 `redis` exporter 默认采用 `60s` 抓取周期以降低目录与 `INFO` 查询开销；其余业务与主机目标默认 `15s`。

## 告警规则与配套 Grafana 看板

- **通用告警规则（`rules/alerts.yml`，全部配置自动加载，经 Alertmanager 推送至 `notify-service` Webhook 站内信）**：
  - `availability`：`ServiceDown`、`FsccEslDown`
  - `redis`：`RedisMemoryHigh`、`RedisOOMErrors`（配 `instance:redis_oom_errors_total:sum` recording rule）、`RedisDown`
  - `host`：`HostDiskSpaceLow`、`HostMemoryHigh`
  - `errors`：`ServiceHighErrorRate`、`PostgresHighConnections`、`PostgresDown`、`PostgresDeadlocks`、`PostgresSlowQueries`（基于 `pg_stat_statements` 计数器）、`CertificateExpiring`（基于 Traefik `traefik_tls_certs_not_after`）
  - `freeswitch_quality`：MOS（`FreeSWITCHLowCallMOS`）、RTP 丢包率、ESL 事件丢弃、`mod_audio_stream` / VoiceGW / 实时合规告警、分布式 ACD 放弃率与等待时长、AI Voicebot 转人工率与轮次延迟、FreeSWITCH 媒体集群活跃节点与容量
  - `im_realtime_slo`：IM 端到端 P99 延迟（200ms SLO）、慢消费者丢帧/resync、`sync(after_seq)` 错误率、JetStream 异步写降级、Redis 热缓存命中率、多租户配额拒流
- **扩展 Profile 规则（`rules/profiles/allinone-fscc.yml`，仅由 `prometheus.allinone-fscc.yml` 加载）**：
  - `FsccEslMetricsMissing`、`ServiceReplicasMissing`，以及 `gak:required_replicas`、`gak:ready_replicas`、`gak:http_p95_seconds:5m`、`gak:cpu_wait_ratio:5m`。
- **配套自动加载看板（`platform/deploy/grafana/provisioning/dashboards/`）**：
  - `platform-overview.json`（Platform Overview）
  - `services-overview.json`（UID `gak-services`，服务概览：HTTP QPS/错误率/P95、Goroutines、内存、DB 连接池）
  - `fscc.json`（UID `fscc-call-center`，呼叫中心：通道/队列/坐席/网关/MOS/ESL）
  - `im-realtime.json`（UID `gak-im-realtime`，IM 实时消息百万级监控 SLO）

## 合并核心服务与 FreeSWITCH（`allinone-fscc`）

`rules/profiles/allinone-fscc.yml` 默认校验的下限为 `gak-core_allinone-core`（对应 6 个逻辑核心端口）与 `gak_ai-service` 各至少 2 个副本，其余 5 个业务服务（`im` / `cc` / `ticket` / `notify` / `bpm`）各至少 1 个副本（共 19 个业务目标、4 个基础设施目标与 1 个呼叫控制目标）。若按 `v2.5.0` 全量 `2+` 副本 HA 收紧下限，调整副本要求时须同步更新 `rules/profiles/allinone-fscc.yml` 与 `allinone-fscc.test.yml`。

1. 确保已有可挂接的 `go-admin-kit-net` 网络。在 `freeswitch-cc/` 中执行 `docker compose -p go-freeswitch-cc -f docker-compose.yml -f docker-compose.gak.yml up -d --no-deps control-api`，将控制服务同时接入两个网络，保持既有项目名和媒体进程不变。先发布支持传递通话 UUID 的控制服务，确认 ESL 正常后再发布新版 `cc-service`。
2. 在本目录验证规则语法与单元测试（见下方「验证命令」）。额外的副本下限与 ESL 指标缺失规则仅由上表第三个配置加载。
3. 在 `microservices/.env` 设置对应配置路径后，于 `microservices/` 执行 `docker compose -p go-admin-kit --profile monitoring up -d --no-deps prometheus`。已有数据卷继续使用；改回原配置并重新创建该容器即可撤销。
4. 等待目标刷新，确认 `fscc_esl_up == 1`，比较 `gak:ready_replicas` 与 `gak:required_replicas`。配置切换后旧采集样本可能在查询回看窗口中短暂保留。业务服务的每个副本应有独立的实例地址。

## 验证命令

```bash
# 1. Prometheus 规则语法与单元测试（在 platform/deploy/prometheus/ 下执行）
cd platform/deploy/prometheus
promtool check rules rules/alerts.yml
promtool test rules alerts.test.yml allinone-fscc.test.yml

# 2. 离线配置一致性测试（校验 Compose/Swarm/Grafana/Alerts/Promtail/OTel 零漂移）
cd ../../../microservices
node --test tests/monitoring-config.test.mjs
```

## 排查负载

在使用 systemd 和 cgroup v2 的单机 Swarm 主机上执行 `python3 scripts/diagnose-load.py --seconds 120`。该命令只读采样，100% 对应一个逻辑核。对照容器和系统单元的 CPU 用量、定时任务以及每个目标最近 15 分钟 HTTP P95。两秒采样间隔可能漏掉短任务，不能用负载均值给单个容器归因。Prometheus 还提供 `gak:cpu_wait_ratio:5m` 和 `gak:http_p95_seconds:5m`。没有请求的目标没有可用的延迟分位数。
