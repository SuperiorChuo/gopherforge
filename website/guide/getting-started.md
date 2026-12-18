---
title: 在本地启动 GopherForge
description: 用 Docker Compose 拉起 GopherForge 网关、12 个 API 服务、独立迁移器 migrator、内嵌 AI worker、React 前端及 PostgreSQL、Redis、NATS，并按需选择全栈、All-in-One、本地开发或纯前端演示模式。
---

# 在本地启动 GopherForge {#快速上手}

用 Docker Compose 拉起网关、Go 微服务与 React 19 管理台，完成首次登录、改密与冒烟验证。

## 选择运行模式

动手前先按目标场景选择合适的启动方式：

| 运行模式 | 适用场景 | 依赖要求 | 启动入口 |
|----------|----------|----------|----------|
| **Compose 全栈（推荐体验）** | 完整体验 12 微服务、Traefik 网关、前后端联调与全链路冒烟 | Docker Engine **24+**、Compose v2、Make | `make compose-up` |
| **All-in-One 双模核心** | 核心域（`auth`/`identity`/`system`/`audit`/`file`/`monitor`）单进程极速调试或低资源部署 | Infra 栈 + Go **1.27.5+** | `make -C microservices dev-allinone` / `dev-air` |
| **本地混合开发** | 仅容器化 PG/Redis/NATS，本机 IDE 断点调试单个 Go 服务 + Vite HMR | Infra 栈 + Go **1.27.5+** + Node.js **24** | `compose-infra` + `go run` + `npm run dev`（见[本地开发指南](/guide/local-dev)） |
| **静态演示模式** | 纯浏览界面或离线写前端页面，零后端/数据库依赖 | Node.js **20.19+ / 22.12+**（推荐 24） | `VITE_DEMO=1 npm run dev` 或访问[在线 Demo](https://superiorchuo.github.io/gopherforge/) |

## 准备环境 {#环境要求}

::: info 运行前检查
准备独立测试环境与空数据库，安装 Git、Make、Docker Engine **24+** 和 Compose v2。macOS 或 Windows 可使用 [Docker Desktop](https://www.docker.com/products/docker-desktop/)。
:::

如需在本机直接运行 Go 后端或 Vite 前端，另请安装 Go **1.27.5+** 和 Node.js **20.19+ / 22.12+**（推荐 **24**）。

## 启动服务 {#一键启动}

以下以 `v2.4.0` 为例。复制配置模板后，检查 `microservices/.env` 中的端口和密钥（macOS Docker Desktop 需同时设置 `DOCKER_SOCK=/var/run/docker.sock.raw`），再执行启动命令：

```bash
git clone --depth 1 --branch v2.4.0 https://github.com/SuperiorChuo/gopherforge.git
cd gopherforge
make setup
cp -n microservices/.env.example microservices/.env
make compose-up
```

`make compose-up` 会自动完成三步：创建共享网络 `go-admin-kit-net`、启动独立有状态栈 `go-admin-kit-infra`（PostgreSQL 18 + pgvector、Redis 8、NATS JetStream），再用 `--profile compose-fallback` 启动 Traefik 网关、一次性迁移任务 `migrator`、12 个 API 服务（AI worker 内嵌于 `ai-service`）与 React 19 管理台。呼叫中心媒体栈（`freeswitch-cc`）需通过 `make fs-up` 另行启动，外部 AI / 短信 / 语音供应商需单独配置。

::: tip 停应用不删数据
停止应用栈请执行 `make compose-down`，该命令只停止应用容器，完整保留 `go-admin-kit-infra` 中的数据库与缓存卷。
:::

## 验证网关与首次登录

```bash
curl -i http://127.0.0.1:8000/api/v1/health/ready
```

首次构建耗时取决于机器资源和网络。收到 `HTTP 200` 且 `data.status` 为 `ok` 后，打开统一网关登录：

| 入口 | 地址 | 说明 |
|------|------|------|
| 统一网关（推荐） | http://localhost:8000 | Traefik 统一入口，含 `auth-chain` 鉴权与前端路由 |
| 前端直连 | http://localhost:3000 | 容器内 Nginx 静态站点端口 |
| 健康检查 | http://localhost:8000/api/v1/health/ready | 探测 PostgreSQL 与 Redis 实时就绪状态 |
| Traefik 管理面板 | `http://127.0.0.1:8090` | 仅回环监听，用于查看路由与中间件状态 |

### 默认账号与首次改密策略

| 用户名 | 密码 | 说明 |
|--------|------|------|
| `admin` | `admin123` | 内置平台超级管理员（仅限本地测试） |

::: warning 首次登录改密与生产密钥轮换
- 启用 `DEFAULT_ADMIN_FORCE_CHANGE_PASSWORD=true`（或对新创建/重置密码用户标记 `must_change_password=true`）后，首次登录会在返回中下发 `must_change_password: true`，控制台会**强制引导完成改密**后才允许继续访问业务页面；同时密码策略默认启用 `PASSWORD_MAX_AGE_DAYS=90` 与 `PASSWORD_HISTORY_COUNT=5`。
- 上线前务必立即修改默认密码，并替换 `microservices/.env` 中的 `JWT_SECRET`、`POSTGRES_PASSWORD`、`REDIS_PASSWORD`、`INTERNAL_TOKEN` 与 `ENCRYPTION_KEY`。完整清单见[生产部署](/reference/deployment)。
:::

## 冒烟验证清单

启动后可按以下清单验证源码门禁、Compose 配置与真实网关全链路：

```bash
# 1. 前端依赖就绪 + 全量源码门禁（Go build/vet/race + 前端/脚本检查）
npm ci --prefix microservices/web
bash scripts/verify-product.sh all

# 2. 校验应用栈与 infra 栈 Compose 渲染无错误
cd microservices
docker compose --profile compose-fallback config --quiet
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml config --quiet

# 3. 真实网关全链路冒烟（含验证码识别、登录、鉴权、核心业务 CRUD）
API_BASE_URL=http://127.0.0.1:8000/api/v1 npm run smoke:api
```

| 检查项 | 预期结果 |
|--------|----------|
| `make status` | `postgres`、`redis`、`nats`、`gateway`、12 个 API 服务与 `frontend` 均处于 `Up (healthy)` |
| `curl -s http://127.0.0.1:8000/api/v1/health/ready` | `HTTP 200`，`data.status == "ok"` 且 `database` / `redis` 均为 `"ok"` |
| 浏览器打开 `http://localhost:8000` | 正常加载验证码，用 `admin` / `admin123` 登录后可见左侧分组菜单并进入仪表盘 |
| `npm run smoke:api` | 全部用例通过，退出码 `0` |

## 本地开发模式（快速入口）

只需跑依赖容器，后端用 `cmd/allinone` 或单服务热更新、前端用 Vite HMR（`:5174`），请分别在三个终端执行：

```bash
# 终端 1：启动 infra 依赖容器
make -C microservices compose-infra

# 终端 2：启动双模核心后端 allinone（或改跑单服务如 make -C microservices dev-auth）
DB_HOST=127.0.0.1 REDIS_HOST=127.0.0.1 NATS_URL=nats://127.0.0.1:4222 make -C microservices dev-allinone

# 终端 3：前端 HMR（直连本地 allinone :8080；走 Traefik 网关时省略 VITE_DEV_API_TARGET）
cd microservices/web
npm ci
VITE_DEV_API_TARGET=http://127.0.0.1:8080 npm run dev
```

更完整的端口映射、Air 热重载、单服务启动参数与排错指南见[本地开发与调试指南](/guide/local-dev)。

## 端口冲突怎么办

默认端口：前端 `3000`（Vite 开发 `5174`）、网关 `8000` / `18443`、Traefik 面板 `8090`、PostgreSQL `5432`、Redis `6379`、NATS `4222`。冲突时只需改 `microservices/.env` 里对应的 `*_PORT` 即可，Compose 会自动读取。

## 开发者进阶路线

| 目标 | 推荐阅读 |
|------|----------|
| 理解 12 微服务划分、请求链路与部署拓扑 | [架构总览](/guide/architecture) |
| 本机混合调试、Air 热重载、12 服务端口表与 FreeSWITCH 联调 | [本地开发与调试指南](/guide/local-dev) |
| Go 微服务目录规范、`bootstrap` 与 54 个 `shared/pkg` 公共库 | [后端工程规范与公共库](/guide/backend-dev) |
| 多 Schema、`dbscope` 租户隔离、`fullread` 与 Goose 迁移 | [数据库、迁移与多租户开发](/guide/database-tenancy) |
| ForwardAuth、Auth v2、SSRF 防护与防篡改审计哈希链 | [安全、鉴权与审计开发规范](/guide/security-dev) |
| 测试金字塔、8 组微基准、Lint 与 OpenAPI 3.1 契约生成 | [测试、Lint 与 OpenAPI 契约开发](/guide/testing-contracts) |
| 从零端到端新增一个前后端业务模块 | [二次开发：新增业务功能](/guide/extend) |
| 前端架构、页面规范、国际化与 Playwright 测试 | [前端开发总览](/frontend/overview) · [国际化](/frontend/i18n) · [前端测试](/frontend/testing) |
| 浏览全部产品功能与横向引擎 | [功能模块总览](/modules/) · [在线 Demo](https://superiorchuo.github.io/gopherforge/) |
