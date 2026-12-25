# `system-service`（系统配置、菜单字典、代码生成与边缘证书 · `v2.5.0`）

> 完整模块文档见文档站：[系统管理](https://superiorchuo.github.io/gopherforge/docs/modules/system.html) · [代码生成器](https://superiorchuo.github.io/gopherforge/docs/modules/codegen.html) · [API 参考](https://superiorchuo.github.io/gopherforge/docs/reference/api.html)。

**`system-service`**（HTTP `:8084`，Schema `public`）是 GopherForge 核心平台底座的系统配置、菜单字典、实时通知网关、短信通道与边缘 TLS 证书服务，支持独立 `replicas: 2+` 多副本部署或合入双模 `allinone-core`（6 核合一）运行，生产启用 **`CORE_DB_SCOPE=strict`**（映射为 `GAK_DB_SCOPE=strict`，配合 `gak_rt_core` PostgreSQL `FORCE RLS` DefaultDeny）。

## 核心职责

- **菜单、字典、公告与错误码**：独占默认菜单幂等播种（`BootstrapDefaultMenusContext`），提供菜单树与权限诊断、数据字典类型/项（带缓存）、系统公告及全局错误码管理（`/api/v1/error-codes`）。
- **运行时配置中心与快照回滚**：管理平台级配置（`/api/v1/system-settings`）与租户级覆盖配置（`/api/v1/tenant-settings`），支持配置快照创建与一键回滚，并通过 Redis Pub/Sub（`runtimeconfig`）向全平台广播实时配置失效。
- **实时通知 WebSocket 与在线会话**：提供 `/api/v1/ws/notifications`（配合一次性 `wsticket` 票据接口）与 Redis 跨副本广播桥，以及在线用户会话查询与强制踢下线（`/api/v1/online-users`）。
- **统一短信通道与低代码生成器**：集中管理短信渠道、模板与发送日志（`/api/v1/sms/*`），并通过 `/internal/v1/sms/send`（`SYSTEM_INTERNAL_TOKEN` 鉴权）承接 `notify-service` 真实短信投递；内置表结构读取、代码预览与 ZIP 下载（`/api/v1/codegen/*`，默认 `CODEGEN_WRITE_ENABLED=false` 只读安全模式）。
- **边缘 TLS 证书全生命周期**：提供 ACME HTTP-01 质询端点（`/.well-known/acme-challenge/:token`）、私钥 `secretbox` 静态加密（`EDGE_CERT_ENCRYPTION_KEY`）、Traefik 动态证书下发与续期 Worker（`/api/v1/edge-certs/*`，K8s/Helm 环境默认 `EDGE_CERT_WORKER_ENABLED=false` 以配合 `cert-manager`）。

## 关键环境变量

| 变量 | 默认值 | 说明 |
|------|--------|------|
| `APP_PORT` | `8084` | HTTP 监听端口，健康探针 `/api/v1/health/{live,ready}`，指标 `/metrics` |
| `CORE_DB_SCOPE` / `GAK_DB_SCOPE` | `strict`（生产） | 强制启用 PostgreSQL `FORCE RLS` DefaultDeny（配合 `gak_rt_core` 角色） |
| `SYSTEM_INTERNAL_TOKEN` | 空 | 内部短信发送契约 `/internal/v1/sms/send` 鉴权令牌（空值 fail-closed） |
| `EDGE_CERT_ENCRYPTION_KEY` / `EDGE_CERT_WORKER_ENABLED` | 空 / `false` | 边缘证书私钥加密主密钥与自动续期 Worker 开关 |
| `CODEGEN_WRITE_ENABLED` / `CODEGEN_REPO_ROOT` | `false` / 空 | 是否允许代码生成器落盘写入及仓库快照根目录 |
| `REDIS_HOST` / `NATS_URL` | — | 通知 WS 跨副本扇出、运行时配置失效与审计事件发布 |

## 本地运行

先在 `microservices/` 目录启动独立数据栈并完成迁移，再启动本服务：

```bash
export DB_HOST=127.0.0.1 DB_PASSWORD=123456 JWT_SECRET=local-dev-secret-change-me-32-chars
cd microservices/services/system && go run ./cmd/main.go
```

Traefik 路由前缀：`/api/v1/menus`、`/api/v1/dict-*`、`/api/v1/dicts`、`/api/v1/notices`、`/api/v1/system-settings`、`/api/v1/tenant-settings`、`/api/v1/online-users`、`/api/v1/ws/notifications`、`/api/v1/codegen/`、`/api/v1/sms/`、`/api/v1/error-codes`、`/api/v1/edge-certs`、`/.well-known/acme-challenge`。
