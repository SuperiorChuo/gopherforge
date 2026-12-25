---
title: 数据库、迁移与多租户开发
description: PostgreSQL 18 按服务分 Schema 布局、dbscope.DefaultGORMConfig、Fail-Closed 租户隔离与 RLS、fullread.All 有界读取、无界 Find 门禁、Goose 迁移规范、7 个受限运行账号与 dbdoc 文档生成。
---

# 数据库、迁移与多租户开发

GopherForge 在单一 PostgreSQL 18（`pgvector/pgvector:0.8.7-pg18`）实例上实现**按服务分 Schema 的逻辑隔离**、**Fail-Closed 多租户作用域（应用层 + PostgreSQL RLS 双层防御）**、**有界分批读取（防 256MB 容器 OOM）**以及**不可变 Forward-Only Goose SQL 迁移管道**。

## 1. PostgreSQL 18 Schema 布局与 GORM 配置

### 按服务分 Schema

平台共规划 `public` + 8 个服务专属 Schema，每个服务在连接 DSN 中通过 `DB_SEARCH_PATH=<domain>_svc,public` 定位本域表，同时在迁移 SQL 与裸表名查询中显式限定 Schema：

| Schema | 归属服务 / 领域 | 典型表前缀 | 受限运行账号（生产） |
|--------|-----------------|------------|----------------------|
| `public` | `auth`、`identity`、`system`、`file` 及共享元数据 | `users`、`roles`、`menus`、`tenants`、`outbox_events`、`goose_db_version` | `gak_rt_core` |
| `audit_svc` | `audit-service` | 审计与安全事件扩展表 | `gak_rt_core` |
| `monitor_svc` | `monitor-service` | `monitor_*`、`ops_job_heartbeats`、`ops_task_runs`、`scheduled_*` | `gak_rt_core` |
| `ai_svc` | `ai-service` | `ai_*`、`agent_*`（含 pgvector 向量列） | `gak_rt_ai` |
| `im_svc` | `im-service` | `im_*` | `gak_rt_im` |
| `cc_svc` | `cc-service` | `cc_*` | `gak_rt_cc` |
| `bpm_svc` | `bpm-service` | `bpm_*` | `gak_rt_bpm` |
| `ticket_svc` | `ticket-service` | `ticket_*` | `gak_rt_ticket` |
| `notify_svc` | `notify-service` | `notify_*`（兼容存量 `public.notify_*`） | `gak_rt_notify` |

### 统一 GORM 配置与连接池护栏

所有服务应通过 `dbscope.Open(dsn)`（或 `database.InitDatabase(cfg)`）打开数据库，自动套用 `dbscope.DefaultGORMConfig()`：

- `PrepareStmt: true`：启用预编译语句缓存，减少高频热查询的解析/规划往返。
- `PrepareStmtMaxSize`：默认 **`256`**（`dbscope.DefaultPrepareStmtMaxSize`），可通过 `DB_PREPARE_STMT_MAX_SIZE` 调整，防止动态 SQL 形状导致内存无界增长。
- `PrepareStmtTTL`：默认 **`15m`**（`dbscope.DefaultPrepareStmtTTL`），可通过 `DB_PREPARE_STMT_TTL`（Go duration 格式如 `10m`）覆盖。
- 刻意**不开启** `SkipDefaultTransaction`，保留 GORM 关联写与审计插件所需的事务原子性。
- 独立引擎服务通过 `connpool.Apply(db)` 应用连接池护栏：默认 `MaxOpenConns=10`、`MaxIdleConns=5`（环境变量 `DB_MAX_OPEN_CONNS` / `DB_MAX_IDLE_CONNS`），对齐 PostgreSQL `max_connections=300` 预算。

## 2. Fail-Closed 严格租户隔离（`shared/pkg/dbscope`）

<TopologyDiagram variant="rls" />

多租户隔离由三层机制协同保障：

1. **请求上下文显式绑定：`dbscope.Tenant(db, tenantID)`**
   - 当 `tenantID == 0` 时，直接返回绑定 `errConnPool` 的失败会话，挂载 **`dbscope.ErrTenantRequired`**（`"dbscope: positive tenant_id required"`），**0 次 SQL 网络往返**，彻底 fail-closed。
   - 当传入的 `tenantID` 与 `ctx` 中已认证的租户不一致时，同样以 0 次 SQL 往返返回 **`dbscope.ErrTenantConflict`**（`"tenant argument conflicts with request"`）。
   - 合法时将正数租户 ID 写入 `tenant.WithContext(ctx, uint(id))`，触发 GORM `tenant` 插件与驱动级 PG RLS 绑定。
2. **Schema 驱动 GORM 插件（`shared/pkg/tenant`）**
   - 凡模型 Schema 含有 `tenant_id` 列，自动在 Query / Row / Update / Delete（仅当已有 `WHERE` 子句时，避免破坏 GORM `ErrMissingWhereClause` 保护）追加 `<table>.tenant_id = ?`，并在 Create 时自动补全零值 `TenantID`。
3. **驱动级 PostgreSQL RLS 绑定（`GAK_DB_SCOPE=strict|mixed`）**
   - `dbscope.Open` 在每次 `ExecContext` / `QueryContext` / `BeginTx` / 预编译语句执行前自动下发 `SELECT set_config('gak.scope', $1, false)`。
   - **事务内防篡改**：事务开启后锁定租户作用域，若事务内试图切换其他租户或扩大作用域，驱动直接拒绝（`"cannot change tenant inside a transaction"`）。
   - **运行模式**：
     - `strict`（**默认全部 7/7 运行域**：`core`、`ticket`、`bpm`、`notify`、`cc`、`im`、`ai`）：未标记租户或后台身份的查询绑定 `gak.scope='deny'`，PostgreSQL `FORCE ROW LEVEL SECURITY` 返回 0 行并拒绝未授权写入。
     - `mixed`（可选过渡兼容模式）：带租户上下文的查询（含原生 SQL）强制受 RLS 隔离；无上下文兼容调用按 `'worker'` 执行。
     - `off`（本地开发默认）：保持直连驱动，不要求创建受限账号。

### 显式、可审计的跨租户逃生口

仅限**后台定时任务（SLA / 保留期清理）、Outbox 投递器、平台管理员聚合视图、启动迁移与认证前公共/Webhook 查询**使用：

| API | 作用 | 典型场景 |
|-----|------|----------|
| `dbscope.Worker(db)` | 在 `db` 上下文注入 `WithCrossTenant`，PG RLS 绑定 `gak.scope='worker'` | Outbox 消费、工单 SLA 扫描、定时清理与结算任务 |
| `dbscope.System(db)` | 等价于 `Worker(db)`，语义上标明系统/平台级跨租户操作 | 平台管理员跨租户统计、登录前租户/Webhook 查找 |
| `dbscope.WithCrossTenant(ctx)` | 返回标记了 `tenant.DisableScope(ctx)` 的 `context.Context` | 透传给底层 DAO/Service 方法 |
| `dbscope.RequireTenant(ctx)` | 读取正数租户 ID，缺失则返回 `ErrTenantRequired` | 业务 Service 入口校验 |

### Do / Don't 示例

```go
// ✅ DO：所有租户业务查询显式绑定 dbscope.Tenant，并传 Request Context
func (s *OrderStore) ListOrders(ctx context.Context, tenantID uint64, req pagination.PageRequest) ([]Order, int64, error) {
    base := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Model(&Order{})
    var total int64
    if err := base.Count(&total).Error; err != nil {
        return nil, 0, err // tenantID == 0 或冲突时零 SQL 往返即返回 ErrTenantRequired / ErrTenantConflict
    }
    var list []Order
    err := base.Order("id DESC").Scopes(pagination.Paginate(req)).Find(&list).Error
    return list, total, err
}

// ✅ DO：后台跨租户扫描显式声明 dbscope.Worker，并在单批内有界读取
func (s *OrderStore) ScanOverdue(ctx context.Context, now time.Time) ([]Order, error) {
    var batch []Order
    err := dbscope.Worker(s.db.WithContext(ctx)).
        Where("status = ? AND due_at < ?", "open", now).
        Order("id ASC").
        Limit(200).
        Find(&batch).Error
    return batch, err
}

// ❌ DON'T：禁止省略租户上下文或静默回退到租户 1
func (s *OrderStore) BadList(ctx context.Context, tenantID uint64) ([]Order, error) {
    if tenantID == 0 {
        tenantID = 1 // 危险！可能把未鉴权或缺陷请求静默路由到默认租户数据
    }
    var list []Order
    err := s.db.Where("tenant_id = ?", tenantID).Find(&list).Error // 危险！未绑定 dbscope 且无 Limit
    return list, err
}
```

## 3. 有界读取（`fullread.All[T]`）与无界 `Find` 门禁

在 `128m`–`256m` 内存限额的微服务容器中，直接对配置表或事件表执行无界 `.Find(&rows)`，或在代码中写死 `.Limit(5000)` 都会带来两种典型事故：前者在数据增长后直接 OOM，后者在超过 5000 行后静默截断业务数据（如路由规则、权限树、派单配置）。

### 正确选型策略

| 场景 | 正确做法 | 禁止做法 |
|------|----------|----------|
| 用户列表 / 分页接口 | `pagination.Paginate(req)`（硬上限 `100` 行/页） | `.Limit(5000)` 或不加 `Limit` |
| 必须读取完整配置/派单集 | **`fullread.All[T](query)`**（每批 `256` 行游标分批抓取） | 无界 `.Find(&rows)` 或人为截断 `Limit(1000)` |
| 统计报表 / 聚合计数 | **SQL `GROUP BY` / `SUM` / `COUNT` 下推到数据库** | 拉全表行到 Go 内存 `for` 循环累加 |

### `fullread.All[T]` 工作原理（`shared/pkg/fullread`）

- 批次大小固定为 `fullread.BatchSize = 256`。
- **PostgreSQL**：在 `REPEATABLE READ` + `READ ONLY` 事务内开启一次性 `DECLARE gak_fullread_<n> NO SCROLL CURSOR WITHOUT HOLD FOR ...`，循环执行 `FETCH FORWARD 256`，所有批次共享同一快照，避免大 `OFFSET` 性能退化，并自动解包 `PreparedStmtTX` 防止一次性游标污染预编译缓存。
- **SQLite**（单元测试）：在同一只读事务内按主键或 `GROUP BY` 列稳定排序分批分页。
- **安全约束**：禁止传入带 `LIMIT`/`OFFSET`、`Preload`、原生 SQL 或 `DryRun` 的查询；若中途任意批次失败（含事务提交失败），返回 `nil, err` 绝不泄漏半成品结果。

```go
// ✅ DO：完整读取租户启用的路由规则（分批 256 行，零静默截断）
rules, err := fullread.All[RoutingRule](
    dbscope.Tenant(db.WithContext(ctx), tenantID).
        Model(&RoutingRule{}).
        Where("enabled = ?", true).
        Order("priority ASC, id ASC"),
)

// ✅ DO：统计报表下推 SQL GROUP BY，避免全表扫入内存
type StatusCount struct {
    Status string
    Total  int64
}
var stats []StatusCount
err := dbscope.Tenant(db.WithContext(ctx), tenantID).
    Model(&Ticket{}).
    Select("status, COUNT(*) AS total").
    Group("status").
    Limit(50).
    Scan(&stats).Error
```

### 无界 `Find` 自动化门禁（`scripts/scan-unbounded-find.sh`）

pre-commit 钩子与 CI 会运行 `scan-unbounded-find.sh`，扫描所有生产 Go 代码中「`.Find(&` 且邻近窗口无 `Limit` / `First` / `Take` / `Count`」的新增查询：

```bash
bash scripts/scan-unbounded-find.sh                 # 列出工作区所有候选
bash scripts/scan-unbounded-find.sh --against HEAD  # 工作区相对 HEAD 新增即退出 1
bash scripts/scan-unbounded-find.sh --staged        # pre-commit 钩子默认检查暂存区
```

仅当查询确实在逻辑上受有限主键集合（如 `WHERE id IN (...)` 最多 `MaxRows` 行）约束时，才可在 `.Find` 行或向上 8 行内添加附带理由的豁免注释：

```go
//nolint:unbounded-find -- primary keys are bounded by MaxRows (<= 100)
if err := query.Find(&rows).Error; err != nil { ... }
```

## 4. Goose 数据库迁移与生产运行账号

### 唯一真源与领号脚本

所有核心及横向引擎 SQL 迁移统一存放在 **`microservices/services/monitor/migrations/`**，由独立二进制 `microservices/services/migrator`（基于 `github.com/pressly/goose/v3`）在业务容器启动前幂等执行。

新增迁移时使用原子领号脚本，避免并行分支撞号：

```bash
# 自动扫描最大 6 位版本号 + 1 并通过 noclobber 原子创建文件
bash scripts/new-migration.sh add_billing_invoices
# 输出：✓ 已领号并建档：microservices/services/monitor/migrations/000105_add_billing_invoices.sql
```

### 编写 Forward-Only 迁移的强制规则

1. **命名与结构**：必须匹配 `^[0-9]{6}_[a-z0-9_]+\.sql$`，且包含 `-- +goose Up`（建议成对写 `-- +goose Down` 以便本地/演练回滚验证，但公开环境严格遵守 **forward-only**，永不对已发布迁移执行 `down`/`reset`）。
2. **业务表显式 Schema 前缀**（`scripts/check-migrations.py` 强制校验）：
   - `ai_*` / `agent_*` → `ai_svc.`
   - `bpm_*` → `bpm_svc.`
   - `cc_*` → `cc_svc.`
   - `im_*` → `im_svc.`
   - `notify_*` → `notify_svc.`
   - `ticket_*` → `ticket_svc.`
3. **租户索引与审批原因强约束**（`scripts/check-migrations.py`）：
   - 任何包含 `tenant_id` 列的新建表，必须在**同一迁移文件内**创建包含 `tenant_id` 的索引。
   - 任何以 `_audit` 或 `_approvals` 结尾的新建表，其 `reason` 列**禁止** `DEFAULT ''`（防止数据库层写入空原因）。
4. **在线无锁建索引**：需要使用 `CREATE INDEX CONCURRENTLY` 时，文件顶部必须添加 `-- +goose NO TRANSACTION`（PostgreSQL 不允许在事务块内执行 `CONCURRENTLY`）。

```sql
-- +goose NO TRANSACTION
-- +goose Up
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_ticket_tickets_tenant_status
    ON ticket_svc.ticket_tickets (tenant_id, status);

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS ticket_svc.idx_ticket_tickets_tenant_status;
```

### 冻结历史基线与校验脚本

`000001`–`000018`（v2.0.0–v2.2.0 已发布迁移）由 **`scripts/release-migrations.py`** 锁死原文 SHA-256（`v2.2.0-frozen-baseline`）：**严禁修改、重命名、删除或向历史编号回填任何 SQL**，新变更只能递增编号向前追加。

```bash
# 校验迁移命名、Schema 限定、tenant_id 索引与审批 reason 规则
python3 -B scripts/check-migrations.py

# 校验 000001..000018 冻结基线 SHA-256 未被篡改
python3 -B scripts/release-migrations.py
```

### `migrator` 并发安全、锁超时与迁移演练

`microservices/services/migrator/internal/migrate/runner.go` 在执行 Goose 前提供两项生产保护：

- **PostgreSQL 会话级 Advisory Lock**：固定独占连接执行 `SELECT pg_advisory_lock(hashtext('gopherforge_schema_migrations'))`（等待同行迁移器释放时不设 5s 锁超时，受 10 分钟 `ctx` 约束），确保多副本并发发布严格串行化 DDL。
- **DDL `lock_timeout = '5s'`**：在执行业务 SQL 迁移前设置 `SET lock_timeout = '5s'`（并写入 DSN `connect_timeout=10 lock_timeout=5s`），防止慢 DDL 长时间阻塞线上业务流量导致锁队列雪崩。

发版前在独立一次性库上运行演练（`APP_ENV=production` 下自动拒绝运行）：

```bash
cd microservices/services/migrator
DB_HOST=127.0.0.1 make migrate-rehearse
```

### 生产 7 个受限运行账号与 `GAK_SCHEMA_MODE=verify`

生产环境不应让业务容器以 `postgres` 超级用户直连数据库。在迁移执行完成后，由特权发布步骤运行 `scripts/ops/provision-db-roles.py`（配合 `scripts/ops/runtime-roles.sql`）：

```bash
python3 scripts/ops/provision-db-roles.py --env-file microservices/.env --container go-admin-kit-postgres
```

该脚本原子完成以下动作：

1. 创建并核验 **7 个非特权、不可绕过 RLS（`NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS`）运行账号**：`gak_rt_core`、`gak_rt_ai`、`gak_rt_im`、`gak_rt_cc`、`gak_rt_bpm`、`gak_rt_ticket`、`gak_rt_notify`（每个账号生成独立 64 位十六进制随机密码写入 `.env`）。
2. 为每个表按归属 Schema 授予最小化 `SELECT/INSERT/UPDATE/DELETE` 与序列权限，并撤销 `public` 的写入建表权。
3. 对所有含 `tenant_id` 的业务表启用 `ENABLE ROW LEVEL SECURITY` 并创建策略 `gak_scope_v1`（及只读全局策略 `gak_global_read_v1`）。
4. 将 `.env` 设为 `GAK_SCHEMA_MODE=verify`（启动时 `dbschema.StartupDDL` 校验 `public.goose_db_version` 已应用所需版本，业务进程不再执行任何 DDL），并将全部 **7 个运行域（`core`/`ticket`/`bpm`/`notify`/`cc`/`im`/`ai`）默认设为 `SCOPE=strict`**。

### 用 `tools/dbdoc` 重新生成数据库文档

当表结构或索引变更后，连接已应用最新迁移的本地数据库运行 `microservices/tools/dbdoc`，即可确定性重新生成表结构文档（相同 Schema 零 diff）：

```bash
cd microservices/tools/dbdoc

# 生成中文参考文档
DB_HOST=127.0.0.1 DB_USER=postgres DB_PASSWORD=123456 DB_NAME=go_admin_kit \
  go run . --public --lang zh --out ../../../website/reference/database.md

# 生成英文参考文档
DB_HOST=127.0.0.1 DB_USER=postgres DB_PASSWORD=123456 DB_NAME=go_admin_kit \
  go run . --public --lang en --out ../../../website/en/reference/database.md
```

## 下一步

- 查看安全、鉴权、SSRF 防护与防篡改审计链规范 → [安全、鉴权与审计开发规范](/guide/security-dev)
- 查看 `internal/testdb` 有界读回归与故障注入测试 → [测试、Lint 与 OpenAPI 契约开发](/guide/testing-contracts)
- 查阅自动生成的完整表结构 → [数据库表结构](/reference/database)
