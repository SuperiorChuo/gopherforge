# `monitor-service`（可观测、网关治理与契约/迁移真源 · `v2.5.0`）

> 完整运维文档见文档站：[监控与可观测](https://superiorchuo.github.io/gopherforge/docs/modules/observability.html) · [API 参考](https://superiorchuo.github.io/gopherforge/docs/reference/api.html)。

**`monitor-service`**（HTTP `:8081` / 内部 gRPC `:9081`，Schema `monitor_svc`）是 GopherForge 核心平台底座的可观测、网关治理与契约真源服务，支持独立 `replicas: 2+` 多副本部署或合入双模 `allinone-core` 运行，并强制启用 **`CORE_DB_SCOPE=strict`**（`gak_rt_core` PostgreSQL `FORCE RLS`）。

## 核心职责

- **主机 / PostgreSQL / Redis / 网关治理**：实时采集服务器与数据库/缓存指标，提供 Traefik 路由健康拓扑、按路由 IP 黑白名单/限流/维护策略发布及告警回放。
- **告警引擎与分布式任务**：支持告警认领、一键规则静默与计划维护静默窗（`monitor_alert_silences`）；定时任务与告警评估经 `leader.RunSingleton`（Redis 分布式租约选主）保障多副本零重复执行。
- **全平台聚合 OpenAPI 3.1 真源**：持有 `docs/openapi.json`（与 `openapi.yaml`），聚合全部 12 个微服务的 **697 条路径 / 864 个操作 / 13 个标签 / 1,452 个组件 Schema**（100% 强类型）。
- **数据库迁移 SQL 真源**：持有 `migrations/000001`–`000104`（其中 `000001`–`000018` 为 `v2.2.0` SHA-256 冻结基线），由独立 `migrator` 容器在应用启动前串行幂等执行。
- **内部 gRPC（`:9081`）**：受 `GRPC_INTERNAL_TOKEN` 恒定时间鉴权与 `tlsutil` 双向 mTLS 零停机热轮转保护，生产默认关闭反射。

## 本地运行

首次启动需先准备共享外部网络与独立 infra 数据栈（PostgreSQL 18 / Redis 8 / NATS），再启动 `monitor-service`：

```bash
cd microservices
docker network inspect go-admin-kit-net >/dev/null 2>&1 || \
  docker network create --subnet 172.28.0.0/16 go-admin-kit-net
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml up -d
cd services/monitor && go run ./cmd/main.go
```
