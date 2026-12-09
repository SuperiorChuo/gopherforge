# 部署完整产品

本指南部署 12 个 API 服务（7 核心平台 + 5 横向引擎）、独立迁移器（`migrator`）、内嵌 AI worker 和 React 前端，并支持可选的双模高密度核心部署（`allinone-core`）。呼叫媒体栈（`freeswitch-cc/`）单独启动。源码提交和镜像清单见 [v2.0.0 发行说明](https://github.com/SuperiorChuo/gopherforge/releases/tag/v2.0.0)。

## 准备

- Linux、Docker Engine **24+**、Compose v2；建议至少 4C8G–8C16G，实际容量需压测。
- TLS 域名、强随机密钥、数据库和上传的备份/恢复方案。
- 按 `.env.example` 配置 `APP_ENV=production`、JWT、PG、Redis 和内部令牌；禁止示例密码。
- 服务端口保持 loopback 绑定，公网请求通过 HTTPS 反代到 Traefik，或使用 `system-service` 内置 ACME HTTP-01（`/.well-known/acme-challenge`）为 Traefik `:443` 热加载边缘证书。
- AI、短信和电话供应商需自行配置；源码存在不代表外部链路可用。

## 源码构建

```bash
git clone --branch v2.0.0 https://github.com/SuperiorChuo/gopherforge.git
cd gopherforge
cp microservices/.env.example microservices/.env
# 先编辑安全配置
make compose-up
```

`make compose-up` 创建共享网络、先起独立 infra，再以 `compose-fallback` profile 启动应用。网关默认 `http://localhost:8000`；正式入口需另配 TLS。初始账号 `admin` / `admin123`，立即改密。

## 正式版镜像

发布工作流自动构造镜像矩阵，完整主应用共 **15 个唯一多架构镜像**：12 个 API 服务 + 独立 `migrate`（`services/migrator`）+ `frontend`（Compose 14 个核心编排镜像）+ 双模高密度核心镜像 `allinone`（AI worker 内嵌于 `ai-service`）。FreeSWITCH 媒体栈另行交付。历史上自 **v0.3.0** 起提供双架构，但每次仍须核对实际镜像及公开 SHA。

从 GHCR 拉取 `v2.0.0` 镜像并启动应用。

```bash
cd microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v2.0.0
docker compose --profile compose-fallback pull
docker compose --profile compose-fallback up -d --no-build
```

## 双模高密度部署（Swarm `allinone-core`）

生产 Swarm 环境可按需使用 `microservices/docker-stack.allinone.yml`，将 6 个高频核心服务（`auth`/`identity`/`system`/`audit`/`file`/`monitor`）合入 2 副本高可用 `allinone-core`：

- 核心容器由 10 个降至 **2 个（-80%）**、核心实测总内存降至 ~38 MiB（**-65%**）；
- 核心路由免 Traefik `ForwardAuth` HTTP 子请求，改由进程内 16 分片 L1 缓存直接验签，同时在兼容端口 `8081`–`8086`（含 `:8082/internal/verify`）与 gRPC `9081`–`9083`（原生 `dns:///` 无 Consul 发现）上与其余 6 个独立微服务零改动互通；
- 配合 `SHUTDOWN_DRAIN_SECONDS=5`、`/internal/lb-health` 与 Traefik 1s 主动探活实现真·零停机滚动发布（`./scripts/fast-deploy.sh allinone-core`）。

```bash
cd microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v2.0.0
docker compose -f docker-stack.allinone.yml config \
  | sed -e '/^name:/d' -e 's/\(cpus: \)\([0-9][0-9.]*\)$/\1"\2"/' \
  | docker stack deploy --resolve-image never -c - gak-core
```

## 可观测与独立组件

首次启用 `storage` 时，Compose 会为 Linux AMD64 或 ARM64 构建 MinIO。构建需要访问 Alpine 软件源和 MinIO 的 GitHub 发布文件，会校验服务端和 `mc` 的 SHA-256，并沿用现有 MinIO 数据卷。

```bash
# 应用栈
docker compose --profile compose-fallback --profile monitoring up -d
docker compose --profile compose-fallback --profile tracing up -d
# 数据栈的可选存储
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml --profile storage up -d
```

[完整部署指南](https://github.com/SuperiorChuo/gopherforge/blob/main/docs/deployment.md)包含 Nginx/HTTPS 示例和独立 FreeSWITCH 媒体栈入口；生产零停机滚动更新可使用 `microservices/docker-stack.yml`（Swarm 栈内 `auth-service`、`system-service` 与 `frontend` 已配 2 副本与 `start-first` 滚动策略）。管理面板不得裸露公网。

## 升级与恢复

- 固定版本和完整公开 SHA，先备份，在隔离副本演练。
- **v2.0.0 干净基线（破坏性大版本）**：`v2.0.0` 面向纯净数据库实例全新初始化 4 份干净基线 SQL（`000001`–`000004`，覆盖 `public` + 8 个服务 Schema 共 73 张 SQL 管理表），不再对 `v1.x` 原地增量升级；需要保留旧垂直业务表（CRM / 公众号 / 支付 / AI 可见度 / Hermes）的用户请留在 `v1.1.0`。后续 `2.x` 演进仅顺延追加不可逆前向迁移。
- 应用回退不等于 schema 回退。需要恢复时使用演练过的匹配数据库备份和应用版本，不能只切旧镜像。
- 健康检查不是完整验收：还需 API、worker、UI、实时监控与所需供应商链路。
- 同机隔离环境必须独立网络、卷、容器名、端口与凭据，不可复用生产数据。

参见[升级指南](/reference/upgrade)、[可观测](/modules/observability)和[发行验证](https://github.com/SuperiorChuo/gopherforge/blob/main/docs/release-validation.md)。
