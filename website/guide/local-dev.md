---
title: 本地开发与调试指南
description: 在本机配置 Go 1.27+、Node 20+ 与 Docker Engine 24+ 开发环境，单独拉起 infra 栈，以 allinone 或单微服务模式调试后端与 Vite 前端，以及 FreeSWITCH 呼叫媒体联调与排错。
---

# 本地开发与调试指南

本指南面向日常在本机写代码、跑单测与热重载调试的后端 / 全栈工程师。GopherForge 采用**双栈分离**设计：有状态基础设施（PostgreSQL 18 + pgvector、Redis 8、NATS JetStream、MinIO）位于独立 infra 栈 `microservices/docker-compose.infra.yml`，应用层则可以在「`cmd/allinone` 单进程热重载」「按需启动单个领域微服务」与「完整 Compose 应用栈」之间自由切换。

## 1. 开发前置条件与仓库初始化

| 工具 | 最低 / 推荐版本 | 用途 |
|------|-----------------|------|
| **Go** | `1.27.5+` | 编译与运行 `microservices/services` 统一模块及 `tools/dbdoc` |
| **Node.js / npm** | `20.19+` / `22.12+`（推荐 **24**） | React 19 管理台开发、OpenAPI 类型生成与契约测试 |
| **Docker Engine & Compose v2** | Docker Engine **24+** | 运行有状态依赖容器（infra 栈）与 Traefik 网关；macOS / Windows 可用 Docker Desktop |
| **GNU Make** | 3.81+ | 调用根目录及 `microservices/Makefile` 统一任务目标 |
| **Air**（可选） | 最新版 | 配合 `microservices/services/.air.toml` 启动 `allinone` 热重载 |
| **golangci-lint**（可选） | `v2.14.0` | 本地与 CI 一致的静态检查 |

首次克隆后，在仓库根目录执行一次性初始化：

```bash
# 安装受管 git hooks（core.hooksPath=scripts/git-hooks）并生成根 .env
make setup

# 复制微服务环境变量模板
cp -n microservices/.env.example microservices/.env
```

### 关键 `.env` 配置项（`microservices/.env`）

| 变量名 | 默认值 | 说明 |
|--------|--------|------|
| `APP_ENV` | `development` | 设为 `production` 时触发严格密钥与配置校验（`shared/pkg/secretstrength`） |
| `COMPOSE_PROFILES` | `compose-fallback` | 控制单机 Compose 应用服务启用，避免与 Swarm 副本冲突 |
| `GATEWAY_PORT` / `GATEWAY_TLS_PORT` | `8000` / `18443` | Traefik 统一入口 HTTP / HTTPS 端口 |
| `GATEWAY_DASHBOARD_PORT` | `8090` | Traefik 仅回环管理端口（`127.0.0.1:8090`） |
| `POSTGRES_USER` / `POSTGRES_PASSWORD` / `POSTGRES_DB` | `postgres` / `123456` / `go_admin_kit` | PostgreSQL 18 凭据；远程或物理备库切换可通过 `GAK_DB_HOST` / `GAK_DB_PORT` 覆盖 |
| `JWT_SECRET` | `local-dev-secret-change-me-32-chars` | JWT 签名密钥；轮换时通过 `JWT_PREVIOUS_SECRETS` 逗号拼接旧密钥 |
| `INTERNAL_TOKEN` | 空（关闭） | 跨服务 owner API 共享密钥；启用 AI/BPM/Notify 跨服务协作时建议 `openssl rand -hex 32` |
| `GRPC_INTERNAL_TOKEN` / `GRPC_AUTH_REQUIRED` | 空 / `0` | 内部 gRPC 恒定时间元数据鉴权密钥；生产开启 `GRPC_AUTH_REQUIRED=1` 缺配即拒绝启动，配合 `GRPC_TLS_REQUIRED=1` 启用双向 mTLS |
| `NOTIFY_INTERNAL_TOKEN` / `SYSTEM_INTERNAL_TOKEN` | 空 | 通知中心与短信内部端点共享密钥 |
| `CORE_DB_SCOPE` … `AI_DB_SCOPE`（7 域） | `off`（生产 `strict`） | 驱动级 PG RLS 模式；运行 `provision-db-roles.py` 后全部 7 域默认设为 `strict`（DefaultDeny） |
| `ENCRYPTION_KEY` | 空（开发回退） | AI 供应商 API Key 落库 AES-256-GCM 密钥；`production` 必须恰好 32 字节 |
| `DOCKER_SOCK` | `/var/run/docker.sock` | **macOS Docker Desktop** 挂载 Traefik 发现套接字时需改为 `/var/run/docker.sock.raw` |
| `SERVICES_BIND_IP` | `127.0.0.1` | 业务服务宿主机监听绑定地址；默认仅回环以防绕过网关伪造 `X-Auth-*` 头 |

::: warning 严禁提交真实 `.env`
`scripts/git-hooks/pre-commit` 与 `scripts/check-repo-guards.py` 会拦截任何被暂存的 `.env` / `.env.local` 文件与真实密钥模式。仅允许提交 `.env.example`。
:::

## 2. 仅启动基础设施栈（Infra Stack）

本机直接 `go run` 或使用 IDE 断点调试时，只需拉起有状态容器，无需构建全部应用镜像。

```bash
# 方式 A：通过 Make 一键创建共享网络并启动 infra 栈
make -C microservices compose-infra

# 方式 B：显式执行（含可选 MinIO 对象存储时追加 --profile storage）
cd microservices
docker network inspect go-admin-kit-net >/dev/null 2>&1 || \
  docker network create --subnet 172.28.0.0/16 go-admin-kit-net
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml up -d
# 如需 MinIO 对象存储（file / im 附件联调）：
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml --profile storage up -d
```

::: danger 操作 infra 栈必须带 `-p go-admin-kit-infra`
切勿省略 `-p go-admin-kit-infra`。如果外部环境变量 `COMPOSE_PROJECT_NAME=go-admin-kit` 生效，省略 `-p` 会导致应用栈与 infra 栈共用同一 project 名，触发孤儿容器误判或重建空数据卷。
:::

### Infra 栈默认组件与回环端口

| 容器名 | 镜像 | 本机端口（`127.0.0.1`） | 用途 |
|--------|------|--------------------------|------|
| `go-admin-kit-postgres` | `pgvector/pgvector:0.8.7-pg18` | `5432` | PostgreSQL 18 + pgvector + `pg_stat_statements`（`max_connections=300`） |
| `go-admin-kit-redis` | `redis:8-alpine` | `6379` | 限流、在线会话、JWT 黑名单、L1 缓存失效广播（AOF + `noeviction`） |
| `go-admin-kit-nats` | `nats:2.15-alpine` | `4222` | NATS JetStream（审计事件、IM 跨实例广播） |
| `go-admin-kit-consul` | `hashicorp/consul:1.22.7` | `8500` / `8600` | 可选服务发现（默认内部 gRPC 使用原生 `dns:///`） |
| `go-admin-kit-minio`（`--profile storage`） | 本地构建 MinIO | `9000` (API) / `9001` (Console) | S3 兼容对象存储（默认账号 `minioadmin` / `minioadmin`） |
| `go-admin-kit-postgres-exporter` / `redis-exporter` | Exporter 镜像 | `9187` / `9121` | Prometheus 数据库与缓存指标采集 |

若同时希望本机进程前挂 Traefik 统一网关（`:8000`），可单独启动网关容器或在全栈模式中仅停止待调试的服务：

```bash
cd microservices
docker compose up -d gateway
```

### 首次运行数据库迁移

所有核心表与种子数据均通过独立迁移器 `microservices/services/migrator` 执行 `microservices/services/monitor/migrations/` 下的 goose SQL：

```bash
# 查看当前迁移状态
make migrate-status

# 执行增量迁移（本机直连 127.0.0.1:5432 时传入 DB_HOST）
DB_HOST=127.0.0.1 make migrate-up
```

## 3. 运行后端：双模 `allinone` vs 单服务启动

`microservices/services/` 是单一 Go 模块（`module github.com/go-admin-kit/services`，配合 `microservices/go.work`），同时支持**双模核心单体**与**独立领域微服务**两种运行方式。

### 模式 A：`cmd/allinone` 单进程快速调试（推荐用于核心域开发）

`cmd/allinone` 将 6 个核心平台服务（`auth`、`identity`、`system`、`audit`、`file`、`monitor`）合入单个进程，共享 PostgreSQL / Redis 连接池与进程内 16 分片 L1 鉴权缓存（无需额外起 ForwardAuth 跳数）：

```bash
# 方式 1：直接启动（默认加载 core = 全部 6 核心域，监听 :8080）
cd microservices/services
APP_ENV=development \
DB_HOST=127.0.0.1 \
REDIS_HOST=127.0.0.1 \
NATS_URL=nats://127.0.0.1:4222 \
APP_PORT=8080 \
ALLINONE_COMPAT_PORTS=8081,8082,8083,8084,8085,8086 \
go run ./cmd/allinone

# 方式 2：使用 Make 或 Air 热重载（监听 .go/.yaml/.sql 改动自动重编）
DB_HOST=127.0.0.1 REDIS_HOST=127.0.0.1 make -C microservices dev-allinone
DB_HOST=127.0.0.1 REDIS_HOST=127.0.0.1 make -C microservices dev-air
```

`cmd/allinone` 常用开关：

- `--modules` / `ALLINONE_MODULES`：默认 `core`（等价于 `auth,identity,system,audit,file,monitor`），也可按需裁剪为子集（例如 `-modules=auth,identity`）。
- `ALLINONE_COMPAT_PORTS`：额外绑定兼容 HTTP 端口（如 `8081,8082,8083,8084,8085,8086`），让其余独立微服务与 Traefik `auth-verify` 无需修改地址即可直连。
- `ALLINONE_GRPC_ENABLED`：默认 `true`，监听内部 gRPC 端口 `:9081`（monitor）、`:9082`（audit）、`:9083`（identity），可由 `ALLINONE_GRPC_*_PORT` 覆盖。
- `ALLINONE_WORKERS_ENABLED`：默认 `true`，同时启动每副本监听器与基于分布式选主的单例后台任务；本地只需调接口时可设为 `false`。

### 模式 B：启动单个领域微服务

当你在开发横向引擎（`ai`、`im`、`cc`、`bpm`、`ticket`、`notify`）或需要隔离排查某个核心服务时，直接运行对应服务的 `cmd` 入口即可。请务必按 `docker-compose.yml` 传入正确的 `DB_SEARCH_PATH` 与 `APP_PORT`：

```bash
# 示例 1：启动 auth-service（默认 :8082）
DB_HOST=127.0.0.1 REDIS_HOST=127.0.0.1 make -C microservices dev-auth

# 示例 2：启动 monitor-service（默认 :8081）
DB_HOST=127.0.0.1 REDIS_HOST=127.0.0.1 DB_SEARCH_PATH=monitor_svc,public make -C microservices dev-backend

# 示例 3：启动 ticket-service（:8094）
cd microservices/services
APP_ENV=development APP_PORT=8094 DB_HOST=127.0.0.1 DB_SEARCH_PATH=ticket_svc,public \
  go run ./ticket/cmd/main.go

# 示例 4：启动 bpm-service（:8096）
cd microservices/services
APP_ENV=development APP_PORT=8096 DB_HOST=127.0.0.1 DB_SEARCH_PATH=bpm_svc,public \
  IDENTITY_API_BASE=http://127.0.0.1:8083 \
  go run ./bpm/cmd/main.go

# 示例 5：启动 ai-service（:8087，含内嵌 Agent worker）
cd microservices/services
APP_ENV=development APP_PORT=8087 DB_HOST=127.0.0.1 REDIS_HOST=127.0.0.1 \
  DB_SEARCH_PATH=ai_svc,public IDENTITY_API_BASE=http://127.0.0.1:8083 \
  go run ./ai/cmd/main.go
```

### 12 个微服务端口、Schema 与探针总览

| 服务 | 默认端口 | 环境变量 | `DB_SEARCH_PATH` | 存活 / 就绪探针 | 启动命令（`microservices/services` 下） |
|------|----------|----------|------------------|------------------|------------------------------------------|
| `monitor` | `8081` | `BACKEND_PORT` | `monitor_svc,public` | `/api/v1/health/live` · `/api/v1/health/ready` | `go run ./monitor/cmd/main.go` |
| `auth` | `8082` | `AUTH_SERVICE_PORT` | `public` | `/api/v1/health/live` · `/api/v1/health/ready` | `go run ./auth/cmd` |
| `identity` | `8083` | `IDENTITY_SERVICE_PORT` | `public` | `/api/v1/health/live` · `/api/v1/health/ready` | `go run ./identity/cmd` |
| `system` | `8084` | `SYSTEM_SERVICE_PORT` | `public` | `/api/v1/health/live` · `/api/v1/health/ready` | `go run ./system/cmd` |
| `audit` | `8085` | `AUDIT_SERVICE_PORT` | `audit_svc,public` | `/api/v1/health/live` · `/api/v1/health/ready` | `go run ./audit/cmd` |
| `file` | `8086` | `FILE_SERVICE_PORT` | `public` | `/api/v1/health/live` · `/api/v1/health/ready` | `go run ./file/cmd` |
| `ai` | `8087` | `AI_SERVICE_PORT` | `ai_svc,public` | `/api/v1/health/live` · `/api/v1/health/ready` | `go run ./ai/cmd/main.go` |
| `im` | `8088` | `IM_SERVICE_PORT` | `im_svc,public` | `/api/v1/im/health/live` · `/api/v1/im/health/ready` | `go run ./im/cmd/main.go` |
| `cc` | `8089` | `CC_SERVICE_PORT` | `cc_svc,public` | `/api/v1/cc/health/live` · `/api/v1/cc/health/ready` | `go run ./cc/cmd/main.go` |
| `ticket` | `8094` | `TICKET_SERVICE_PORT` | `ticket_svc,public` | `/api/v1/ticket/health/live` · `/api/v1/ticket/health/ready` | `go run ./ticket/cmd/main.go` |
| `notify` | `8095` | `NOTIFY_SERVICE_PORT` | `notify_svc,public` | `/api/v1/notify/health/live` · `/api/v1/notify/health/ready` | `go run ./notify/cmd/main.go` |
| `bpm` | `8096` | `BPM_SERVICE_PORT` | `bpm_svc,public` | `/api/v1/bpm/health/live` · `/api/v1/bpm/health/ready` | `go run ./bpm/cmd/main.go` |

快速检查本机端口与容器运行状态：

```bash
make status          # 运行 microservices/scripts/dev-status.mjs
make logs            # 运行 microservices/scripts/dev-logs.mjs
curl -s http://127.0.0.1:8080/api/v1/health/ready | jq .   # allinone 就绪探针
```

::: tip 存活（live）与就绪（ready）探针的区别
- `/health/live` 只检查进程存活（不探 DB / Redis），用于容器存活监控与防雪崩。
- `/health/ready` 真实探测 PostgreSQL 与 Redis（单次超时 5s），任一依赖不可达或处于 `SHUTDOWN_DRAIN_SECONDS` 摘流窗口时返回 `HTTP 503`。
- `allinone` 额外在 `/internal/lb-health` 与 `/internal/startup-health` 提供面向负载均衡器与 Swarm 启动期的无阻塞缓存探针（后台每 3s 采样一次，15s 过期）。
:::

## 4. 运行前端与 Vite 代理

React 19 + TypeScript + Vite 8 管理台位于 `microservices/web/`，开发服务器默认监听 **`:5174`**（局域网共享调试可用 `npm run dev:lan` 监听 `0.0.0.0:13200`）：

```bash
cd microservices/web
npm ci
npm run dev
# 或从仓库根目录：
make dev-frontend
```

### Vite 代理与环境变量（`microservices/web/vite.config.ts`）

| 环境变量 | 默认值 | 行为 |
|----------|--------|------|
| `VITE_DEV_PORT` | `5174` | 本地 Vite HMR 监听端口 |
| `VITE_DEV_API_TARGET` | `http://localhost:8000` | 将 `/api` 与 `/im`（含 WebSocket `ws: true`）反向代理至 Traefik 网关或本地 `allinone`（如 `http://127.0.0.1:8080`） |
| `VITE_DEMO` | 未设置 | 设为 `1` 时禁用代理，完全使用内存模拟数据离线开发 UI（零后端依赖），详见[演示模式](/frontend/demo) |

直连本地 `allinone`（无需启动 Traefik 网关）时的快捷启动方式：

```bash
cd microservices/web
VITE_DEV_API_TARGET=http://127.0.0.1:8080 npm run dev
```

纯前端离线开发（无需启动 Docker / PostgreSQL / Redis）：

```bash
cd microservices/web
VITE_DEMO=1 npm run dev
```

## 5. FreeSWITCH 呼叫媒体栈（`freeswitch-cc`）本地联调

呼叫中心媒体面独立维护在 `freeswitch-cc/`，通过 `control-api`（Go + ESL）与中台 `cc-service` 交互，避免将 SIP/RTP 媒体进程耦合进主业务集群。

```bash
# 方式 A：根 Makefile 一键起停
make fs-up
make fs-down

# 方式 B：显式配置后启动
cd freeswitch-cc
cp -n .env.example .env
docker compose up -d --build
```

### 关键调试入口与对接要点

| 组件 / 端口 | 地址 | 说明 |
|-------------|------|------|
| FreeSWITCH SIP | `UDP/TCP 5060` | 软电话（Linphone / Zoiper）注册分机 `1000`–`1003`，拨 `5000` 进入演示队列 |
| WebPhone SIP WS | `ws://localhost:5066`（开发）/ `wss://<domain>:7443`（生产） | 在 `microservices/.env` 通过 `CC_SIP_DOMAIN` / `CC_SIP_WSS_URL` 注入，无需重编前端 |
| `control-api` | `http://localhost:8090` | 除 `/health` 与 `/metrics` 外需携带 `X-CC-Token`；若与 Traefik `GATEWAY_DASHBOARD_PORT=8090` 同机冲突，调整 `.env` 中端口 |
| 媒体库 PostgreSQL | `localhost:5434` | 与主库 `5432` 隔离，互不冲突 |

验证媒体面就绪并核对中台对称密钥：

```bash
curl -s http://127.0.0.1:8090/health | jq .
curl -s -H "X-CC-Token: <CC_API_TOKEN>" http://127.0.0.1:8090/ready | jq .
```

::: warning 注意跨仓环境变量的非对称命名
`mod_json_cdr` 话单直投使用 HTTP Basic 认证（`user:pass`）：中台 `microservices/.env` 的变量名为 **`CC_CDR_AUTH`**，而 `freeswitch-cc/.env` 侧为 **`CC_CDR_CRED`**。两边值必须完全一致，否则所有话单写入都会被 `cc-service` 拒绝。Webhook 验签密钥（`CC_WEBHOOK_SECRET`）同样需要两端一致。
:::

## 6. 常见本地开发排错

| 现象 | 常见原因 | 排查与解决 |
|------|----------|------------|
| `gateway` 在 macOS 启动报错 `permission denied` 访问 Docker socket | Docker Desktop for Mac 拒绝容器内访问默认 `/var/run/docker.sock` | 在 `microservices/.env` 设置 `DOCKER_SOCK=/var/run/docker.sock.raw` 后重启 `gateway` |
| 本机 `go run` 报 `dial tcp: lookup go-admin-kit-postgres` | 默认 `DB_HOST` / `REDIS_HOST` 指向 Docker 网络内服务名 | 本机直跑时显式设置 `DB_HOST=127.0.0.1 REDIS_HOST=127.0.0.1 NATS_URL=nats://127.0.0.1:4222` |
| 经网关访问新增接口返回 `404` | Traefik 使用显式 `Path()` / `PathPrefix()` 路由清单，未命中时落入 `monitor` 兜底 | 检查 `microservices/docker-compose.yml` 与 `microservices/docker-stack.yml` 的 router `rule` 标签；注意 `PathPrefix` 必须以尾部 `/` 限定子树 |
| 本地直连单服务端口报 `401 Unauthorized` | 单服务默认优先读取 Traefik ForwardAuth 注入的 `X-Auth-*` 头 | 改走 Traefik 网关 `:8000`、`allinone` 进程内鉴权，或在请求中附带有效 `Authorization: Bearer <token>` 走 JWT 兜底 |
| `relation "ai_..." does not exist` | 未设置 `DB_SEARCH_PATH` 导致查询落到 `public` | 启动横向引擎时显式传入 `DB_SEARCH_PATH=<domain>_svc,public`（如 `ai_svc,public`） |
| `make compose-up` 后端口冲突（`5432` / `6379` / `8000` / `8090`） | 宿主机已有本地 Postgres / Redis 或同机运行 `freeswitch-cc` | 修改 `microservices/.env` 中对应的 `*_PORT`（例如 `GATEWAY_DASHBOARD_PORT=18091`），无需改 compose 文件 |
| `go test` 在 `audit` / `monitor` / `shared` 报 `contains non-English source text` | 命中核心包英文源码单测门禁（`language_test.go`） | 将该包 Go 源码注释与字符串改为英文；详见[后端工程规范与公共库](/guide/backend-dev) |

## 下一步

- 熟悉标准微服务目录布局与 `shared/pkg` 公共库 → [后端工程规范与公共库](/guide/backend-dev)
- 掌握多租户 `dbscope`、有界查询 `fullread` 与 Goose 迁移规范 → [数据库、迁移与多租户开发](/guide/database-tenancy)
- 了解测试金字塔与 OpenAPI 3.1 契约生成 → [测试、Lint 与 OpenAPI 契约开发](/guide/testing-contracts)
