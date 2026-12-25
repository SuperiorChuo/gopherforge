---
title: 多租户与套餐
description: GopherForge v2.5.0 三层多租户隔离架构（DAO + GORM 插件 + 7/7 全域 PostgreSQL FORCE RLS strict）、套餐权限上限与平台管理员跨租户代管说明。
---

# 多租户与套餐

GopherForge 内置企业级 SaaS 化底座（租户与套餐生命周期由 `identity-service` `:8083` / gRPC `:9083` 承载，支持 `replicas: 2+` 高可用）：**共享库 + 9 Schema 分域 + `tenant_id` 三层纵深隔离（含 7/7 全域 PostgreSQL `FORCE ROW LEVEL SECURITY`）**，登录时带租户码进入对应租户空间，套餐（权限包）与平台保留前缀共同约束每个租户能用的功能上限。

<TopologyDiagram variant="tenant" />

## 三层纵深隔离模型

- 所有租户级表统一带 `tenant_id`（`not null; default:1; index`，并参与业务唯一索引，如「用户名租户内唯一」）。
- **第一道防线（请求入口显式绑定）**：业务层通过 **`dbscope.Tenant(db, tenantID)`** 绑定租户上下文；当 `tenantID == 0` 或与请求上下文租户冲突时 0 次 SQL 往返直接 fail-closed 返回 `ErrTenantRequired` / `ErrTenantConflict`。
- **第二道防线（Schema 驱动 GORM 插件 `shared/pkg/tenant`）**：凡模型带 `tenant_id` 列（自动识别，无需白名单），在四个生命周期钩子上兜底：
  - **查询**（Query/Row 前置）：自动追加 `WHERE tenant_id = 当前租户`；
  - **创建**：`TenantID` 为零值时自动补当前租户；
  - **更新/删除**：在已有 WHERE 上追加租户约束——跨租户按 id 猜测直接打空；空 WHERE 的全局更新/删除仍保留 GORM 的 `ErrMissingWhereClause` 保护。
- **第三道防线（数据库驱动级 7/7 全域 PostgreSQL `FORCE ROW LEVEL SECURITY`）**：生产启用 `GAK_RUNTIME_ROLES=1` 后，`scripts/ops/provision-db-roles.py` 创建 7 个非超管 `NOBYPASSRLS` 账号（`gak_rt_core`/`ai`/`im`/`cc`/`bpm`/`ticket`/`notify`）并默认将**全部 7/7 运行域设为 `GAK_DB_SCOPE=strict`**。`dbscope.Open` 在每次 SQL 执行（含 `Raw()` / `Exec()` 原生 SQL）前自动下发 `set_config('gak.scope', ...)`：未标记作用域的查询绑定 `'deny'`（策略 `gak_scope_v1` 返回 0 行并拒绝写入），事务内严禁切换租户。
- 平台级表（`tenants`、`tenant_packages`、`permissions`、`menus` 等无 `tenant_id` 列）天然豁免；跨租户后台扫描、登录前匿名查询与平台管理员聚合视图必须走显式 **`dbscope.Worker(db)` / `dbscope.System(db)` / `dbscope.WithCrossTenant(ctx)`** 逃生口（详见 [数据库、迁移与租户隔离](/guide/database-tenancy)）。

## 登录与租户上下文

1. 登录请求可带 `tenant_code`（可选）；为空时从访问域名的子域提取（`acme.example.com` → `acme`），再取不到则落 `default` 租户。租户被禁用则拒绝登录。
2. 租户 ID 写入 JWT Claims 随 token 流转。
3. 请求经 Traefik `auth-chain` 校验后，网关把 `X-Auth-Tenant-ID`（以及 `X-Auth-User-ID` / `X-Auth-Platform-Admin` / `X-Auth-Permissions` / `X-Auth-Token-Type`）注入转发头，各服务的鉴权中间件读头写入请求上下文——DAO、GORM 插件与 PG RLS 驱动全部基于同一上下文执行。

> 业务服务端口只绑 loopback（`SERVICES_BIND_IP=127.0.0.1`），Traefik 入口 `auth-sanitize` 无条件剥离外部伪造的 `X-Auth-*` 头且 `internal-api-deny` 以 `403` 拦断 `/api/v1/*/internal/*`，杜绝客户端伪造租户身份。

## 套餐 = 权限包

- 套餐定义一组权限码上限；租户绑定套餐后，其管理员给角色分配权限时**越界即拦截**（`POST /roles/:id/permissions` 校验分配集合 ⊆ 套餐集合，超出的权限码在错误信息里逐个列出）。
- **11 类平台保留权限前缀硬隔离**：`platformOnlyPermissionPrefixes`（`system:tenant:`、`system:setting:`、`system:edge-cert:`、`system:codegen:`、`system:gateway:`、`monitor:gateway:`、`ai:model:` 等）在租户初始化与角色授权时对普通租户强制拒发，即使未绑定套餐亦生效（见 [RBAC 权限体系](/modules/rbac)）。
- 豁免情形：平台管理员操作；未绑定套餐的普通租户仍受上述 11 类平台前缀约束。
- **套餐改小的语义**：不回收租户内已分配的越界权限，只拦截后续新分配——避免一次套餐调整引发存量角色大面积静默失效。

## 操作走查：开一个新租户

1. **建套餐**（系统管理 → 租户套餐）：新增套餐，勾选允许的权限码集合。
2. **建租户**（系统管理 → 租户管理）：填租户码/名称，绑定套餐，设置人数上限与状态。
3. **进入租户开号**：平台管理员通过请求头 `X-Act-Tenant-ID` 以租户身份操作（前端「以租户身份」入口），为租户建管理员角色与账号；或把租户码交给对方，由其管理员自行登录管理。
4. **验证约束**：用租户管理员给角色分配套餐外的权限点，应收到明确的越界报错。

## 接口速查

| 方法 | 路径 | 权限码 | 用途 |
|------|------|--------|------|
| GET | `/api/v1/tenants` | `system:tenant:list` | 租户列表（关键词/状态筛选） |
| POST | `/api/v1/tenants` | `system:tenant:create` | 创建租户（code/name/套餐/人数上限/状态） |
| GET | `/api/v1/tenants/:id` | `system:tenant:detail` | 租户详情（含用户数） |
| PUT | `/api/v1/tenants/:id` | `system:tenant:update` | 更新租户 |
| GET | `/api/v1/tenant-packages` | `system:tenant-package:list` | 套餐列表 |
| GET | `/api/v1/tenant-packages/all` | 同上 | 全量套餐（下拉用） |
| POST | `/api/v1/tenant-packages` | `system:tenant-package:create` | 创建套餐 |
| PUT | `/api/v1/tenant-packages/:id` | `system:tenant-package:update` | 更新套餐 |
| DELETE | `/api/v1/tenant-packages/:id` | `system:tenant-package:delete` | 删除套餐（有租户绑定则拒绝） |

租户与套餐管理页面仅平台侧可见（`/system/tenant`、`/system/tenant-packages`）。

## 给二次开发者的须知

- **新业务表接入隔离**：模型加 `TenantID uint` 字段并在同一迁移文件创建包含 `tenant_id` 的索引（`check-migrations.py` 强校验），ORM 插件与 `provision-db-roles.py` 的 PG RLS 策略均自动接管。
- **跨租户与登录前查询**：严禁在 `strict` 模式下执行无作用域查询；平台级聚合视图、后台扫描与登录前匿名查找必须显式使用 `dbscope.System(db)` / `dbscope.Worker(db)`，并作为敏感代码重点评审。
- **原生 SQL 与 RLS**：尽管 GORM 插件不改写 `Raw()`/`Exec()` 语句，但生产环境下 PostgreSQL `FORCE ROW LEVEL SECURITY` 仍对原生 SQL 强制生效；手写 SQL 仍应自带 `WHERE tenant_id = ?` 以充分利用租户索引并保持本地 `GAK_DB_SCOPE=off` 行为一致。
