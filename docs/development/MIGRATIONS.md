# 数据库迁移说明

本项目使用 `github.com/pressly/goose/v3` 管理数据库迁移。迁移命令封装在独立迁移器 `microservices/services/migrator` 中，无需全局安装 goose。

## 真源路径

- SQL 迁移文件：`microservices/services/monitor/migrations/`（`v2.0.0` 起为 4 份干净基线 SQL：`000001_init_core_schema.sql` ~ `000004_init_seed_data.sql`，覆盖 `public` + 8 个服务 Schema 共 73 张表，由 `scripts/release-migrations.py` 冻结 SHA-256 基线）
- 执行与演练入口：`microservices/services/migrator/`

Docker 启动时由独立一次性 `migrate` 容器幂等执行 `./migrate up`，业务服务通过 `depends_on: service_completed_successfully` 等待迁移完成。

## 常用命令

在 `microservices/` 下执行：

```bash
make migrate-status
make migrate-up
make migrate-create NAME=add_example_table
```

或直接在 `microservices/services/` 下通过 `migrator` 运行（需指定 `-dir ../monitor/migrations`）：

```bash
cd microservices/services/migrator
go run ./cmd/migrate -config ./configs/config.yaml -dir ../monitor/migrations status
go run ./cmd/migrate -config ./configs/config.yaml -dir ../monitor/migrations up
```

## 迁移演练

发布前建议在一次性数据库上验证 `Up -> Down -> Up`：

```bash
cd microservices/services/migrator
go run ./cmd/migration-rehearsal -config ./configs/config.yaml -dir ../monitor/migrations -database go_admin_kit_migration_rehearsal
```

`migration-rehearsal` 会创建临时库执行全量 `up`、校验最新可逆迁移（或拒绝不可逆历史回滚），`APP_ENV=production` 下会拒绝运行。公开版严格遵循 forward-only 原则，禁止对已发布的公开迁移执行 `down/reset`。
