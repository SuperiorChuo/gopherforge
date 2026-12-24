# GopherForge 微服务工作区（`microservices/`）

本目录是 GopherForge `v2.5.0` 的核心代码与编排工作区（架构与目录边界由 `services/shared/arch_guard_test.go` 与 `scripts/check-repo-guards.py` 强制守护）。

## 目录结构

| 路径 | 说明 |
|------|------|
| `services/` | 12 个全栈 `2+` 副本 HA Go 微服务（7 核心平台：`monitor`/`auth`/`identity`/`system`/`audit`/`file`/`notify` + 5 横向引擎：`ai`/`im`/`cc`/`ticket`/`bpm`）、独立迁移器 `migrator`、双模入口 `cmd/allinone`、Protobuf 契约 `api/` 与 55 个共享包 `shared/` |
| `web/` | React 19 + TypeScript + Vite 8 + Ant Design 6 管理控制台、移动端 `/m` PWA/Capacitor 壳与 15 模块 648 端点零后端静态 Demo |
| `sdk/im/` | 六端官方 IM SDK Monorepo（Core / React / Widget / 小程序 / iOS / Android） |
| `docker-compose.yml` | 单机应用栈：Traefik 网关 + 12 API 服务 + 独立 `migrate` 任务 + Nginx 前端 |
| `docker-compose.infra.yml` | 独立有状态数据栈：PostgreSQL 18（pgvector）/ Redis 8 / NATS JetStream / 可选 MinIO（独立 Compose project，重建应用栈不触碰数据卷） |
| `docker-stack.yml` / `docker-stack.allinone.yml` | Docker Swarm 经典 12 服务与双模 `allinone-core`（6 核合一 `2+` HA）生产栈 |
| `go.work` | Go Workspace（聚合 `services` 与 `tools/dbdoc`） |
| `tests/` / `scripts/` | 契约校验（OpenAPI 3.1 697 路径）、API 冒烟与 E2E 回归测试 |

生产部署见 [`../docs/deployment.md`](../docs/deployment.md)，Kubernetes Helm 部署见 [`../platform/deploy/helm/go-admin-kit/README.md`](../platform/deploy/helm/go-admin-kit/README.md) 与 [在线文档站](https://superiorchuo.github.io/gopherforge/docs/reference/kubernetes.html)。

## 快速启动（单机开发）

```bash
cp .env.example .env
# 推荐从仓库根目录直接执行：make compose-up
# 或在本目录手工分步启动：
docker network inspect go-admin-kit-net >/dev/null 2>&1 || \
  docker network create --subnet 172.28.0.0/16 go-admin-kit-net
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml up -d
docker compose --profile compose-fallback up -d --build
```

- 统一网关：`http://localhost:8000`（外部探测 `/api/v1/*/internal/*` 自动返回 `403`）
- 前端直连：`http://localhost:3000`
- 开发初始账号：`admin` / `admin123`（首次登录请立即改为强口令）

## 常用验证命令

```bash
npm run api:contract          # 重新生成 OpenAPI 3.1 (697 路径) 与前端 schema.d.ts
npm run test:contract         # OpenAPI 契约与强类型门禁校验
npm run test:smoke:unit       # 冒烟脚本单元测试
API_BASE_URL=http://127.0.0.1:8000/api/v1 npm run smoke:api
```
