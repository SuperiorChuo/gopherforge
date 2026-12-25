# `migrator`（独立前向数据库迁移执行器与演练工具 · `v2.5.0`）

> 完整迁移策略与数据库目录见文档站：[数据库与租户隔离](https://superiorchuo.github.io/gopherforge/docs/guide/database-tenancy.html) · [数据库表结构与迁移目录](https://superiorchuo.github.io/gopherforge/docs/reference/database.html) · [版本升级指南](https://superiorchuo.github.io/gopherforge/docs/reference/upgrade.html) · [Kubernetes Helm 部署](https://superiorchuo.github.io/gopherforge/docs/reference/kubernetes.html)。

**`migrator`**（镜像 `go-admin-kit-migrate:v2.5.0`，非 root UID `100`）是 GopherForge 唯一持有 PostgreSQL 18 DDL 变更执行权的独立 **forward-only Goose v3** 迁移执行器，负责在业务微服务启动前串行、幂等地完成 `public` 与全部 8 个服务专属 Schema 的结构迁移。

## 核心机制

- **SQL 真源与 `v2.2.0` SHA-256 冻结基线（`000001`–`000104`）**：统一读取 `microservices/services/monitor/migrations/` 下的 30 个迁移 SQL 文件（包含 `000001`–`000018` 与 `000093`–`000104`）。其中 `000001`–`000018` 为 **`v2.2.0` SHA-256 冻结基线**（由 `scripts/release-migrations.py` 锁定校验和），严禁修改、删除或回填历史编号；所有新变更必须按递增版本号 forward-only 追加，并显式限定 Schema 前缀。
- **咨询锁串行化与 DDL 锁超时保护**：`cmd/migrate` 执行前在专用连接上获取 PostgreSQL 咨询锁 `pg_advisory_lock(hashtext('gopherforge_schema_migrations'))`，保证多副本并发启动时串行执行；同时为 DDL 会话设置 `lock_timeout = '5s'`（`connect_timeout=10`），避免迁移长锁拖垮在线业务。
- **生产校验模式（`GAK_SCHEMA_MODE=verify`）**：生产环境中所有应用微服务强制设置 `GAK_SCHEMA_MODE=verify`（由 `shared/pkg/dbschema.StartupDDL` 校验），完全禁止业务进程执行 `AutoMigrate`，启动时核验 `public.goose_db_version` 已达到最低必需版本（`RequiredVersion = 96`）后方可对外提供服务，否则 fail-closed 退出。
- **Helm `pre-install,pre-upgrade` 生命周期钩子**：Helm Chart（`platform/deploy/helm/go-admin-kit/templates/migrator-job.yaml`）将 `migrator` 编排为 `pre-install,pre-upgrade` Hook Job（`hook-weight: "-5"`、`hook-delete-policy: before-hook-creation,hook-succeeded`、`backoffLimit: 3`、`activeDeadlineSeconds: 600`），以管理员账户（`DB_USER=postgres`）自动重试完成迁移后再滚动升级应用 Pod。
- **迁移演练工具（`cmd/migration-rehearsal`）**：面向开发与 CI 门禁，自动创建临时演练库（默认 `go_admin_kit_migration_rehearsal`）并执行全量 `up` 与二次幂等校验（`-forward-only`）或 release tip 回滚重放，完成后自动清理演练库；程序硬性拒绝在 `APP_ENV=production` 下运行。

## 关键环境变量

| 变量 | 默认值 | 说明 |
|------|--------|------|
| `DB_HOST` / `DB_PORT` / `DB_NAME` | `127.0.0.1` / `5432` / `go_admin_kit` | PostgreSQL 18 目标实例与库名 |
| `DB_USER` / `DB_PASSWORD` / `DB_SSLMODE` | `postgres` / — / `disable` | 具备 DDL 权限的管理员凭证（生产校验强口令，支持 `/run/secrets`） |
| `APP_ENV` | `development` | 设为 `production` 时强制拒绝弱库口令并禁止运行 `migration-rehearsal` |
| `GAK_SCHEMA_MODE`（应用服务侧） | `verify`（生产） | 控制业务服务启动行为：`verify` 仅校验 `migrator` 结果，`auto` 仅用于本地开发 |

## 本地运行与常用命令

首次本地运行前可从 `configs/config.example.yaml` 复制配置（或直接通过环境变量覆盖）：

```bash
cd microservices/services/migrator
cp -n configs/config.example.yaml configs/config.yaml

# 执行全部未应用的迁移（默认指向 ../monitor/migrations）
DB_HOST=127.0.0.1 DB_USER=postgres DB_PASSWORD=123456 make migrate-up

# 查看当前迁移版本与状态
DB_HOST=127.0.0.1 DB_USER=postgres DB_PASSWORD=123456 make migrate-status

# 按递增编号创建新 SQL 迁移文件
make migrate-create MIGRATION_NAME=add_example_table

# 在临时演练库执行 forward-only 全量迁移与二次幂等演练
DB_HOST=127.0.0.1 DB_USER=postgres DB_PASSWORD=123456 \
  go run ./cmd/migration-rehearsal -forward-only -config ./configs/config.example.yaml -dir ../monitor/migrations
```
