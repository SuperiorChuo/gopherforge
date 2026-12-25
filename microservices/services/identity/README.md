# `identity-service`（组织架构、RBAC 权限与多租户中心 · `v2.5.0`）

> 完整权限与多租户文档见文档站：[RBAC 权限体系](https://superiorchuo.github.io/gopherforge/docs/modules/rbac.html) · [多租户管理](https://superiorchuo.github.io/gopherforge/docs/modules/tenant.html) · [数据库与租户隔离](https://superiorchuo.github.io/gopherforge/docs/guide/database-tenancy.html)。

**`identity-service`**（HTTP `:8083` / 内部 gRPC `:9083`，Schema `public`）是 GopherForge 核心平台底座的用户、角色权限、组织架构与多租户管理服务，支持独立 `replicas: 2+` 多副本部署（Helm 启用 `headlessGrpc`）或合入双模 `allinone-core`（6 核合一）运行，生产启用 **`CORE_DB_SCOPE=strict`**（映射为 `GAK_DB_SCOPE=strict`，配合 `gak_rt_core` PostgreSQL `FORCE RLS` DefaultDeny）。

## 核心职责

- **用户、角色与细粒度 RBAC**：提供用户全生命周期管理（含 Excel 模板批量导入/导出、状态启停、重置密码与邀请链接 `/api/v1/invites`）、角色与权限树维护以及权限链路诊断器（`/api/v1/permissions/diagnose`）。
- **多租户与套餐治理**：提供平台级租户管理（`/api/v1/tenants`）与租户套餐配额（`/api/v1/tenant-packages`）；内置 GORM `tenant` 自动隔离插件、`authz` 6 级数据权限（DataScope：`all` / `department` / `department_tree` / `self` / `custom` / `none`）插件与 `audittrail` 数据变更追踪，并经 Redis Pub/Sub 跨副本同步部门树与 Auth L1 缓存失效。
- **组织架构与 HR 编制**：提供部门树、可视化组织架构图（`/api/v1/departments/org-chart`）、部门编制（`headcounts`）、虚线汇报成员（`members`）及岗位管理（`/api/v1/posts`）。
- **内部 Owner 契约与 gRPC（`:9083`）**：实现 `identity.v1.IdentityService`（`BatchUserContacts`、`BatchUserDisplayNames`、`AdminUserIDs`、`UserDepartment`、`UsersByRoles`、`UserDataScope`、`DepartmentMembers`、`DepartmentInfo`、`Org`）及对应内部 HTTP 端点，供 `notify`/`bpm`/`ai` 等服务解析身份与组织关系（受 `GRPC_INTERNAL_TOKEN` / `INTERNAL_TOKEN` 与可选 `tlsutil` 双向 mTLS 保护，缺令牌 fail-closed `503`）。

## 关键环境变量

| 变量 | 默认值 | 说明 |
|------|--------|------|
| `APP_PORT` / `GRPC_PORT` | `8083` / `9083` | HTTP 与内部 gRPC 端口，健康探针 `/api/v1/health/{live,ready}`，指标 `/metrics` |
| `CORE_DB_SCOPE` / `GAK_DB_SCOPE` | `strict`（生产） | 强制启用 PostgreSQL `FORCE RLS` DefaultDeny（配合 `gak_rt_core` 角色） |
| `INTERNAL_TOKEN` | 空 | 内部 HTTP Owner API 鉴权令牌（未配置时 fail-closed `503`） |
| `GRPC_INTERNAL_TOKEN` / `GRPC_DISCOVERY_MODE` | — / `dns` | 内部 gRPC 恒定时间鉴权令牌与服务发现模式（`dns` / `consul`） |
| `REDIS_HOST` / `NATS_URL` | — | 部门树/权限缓存、跨副本失效监听与审计事件发布 |

## 本地运行

先在 `microservices/` 目录启动独立数据栈并完成迁移，再启动本服务：

```bash
export DB_HOST=127.0.0.1 DB_PASSWORD=123456 JWT_SECRET=local-dev-secret-change-me-32-chars
cd microservices/services/identity && go run ./cmd/main.go
```

Traefik 路由前缀：`/api/v1/users`、`/api/v1/roles`、`/api/v1/permissions`、`/api/v1/departments`、`/api/v1/posts`、`/api/v1/tenants`、`/api/v1/tenant-packages`、`/api/v1/invites`。
