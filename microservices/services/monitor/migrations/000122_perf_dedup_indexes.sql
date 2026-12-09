-- +goose Up
-- 1. 清理历史 SQL 迁移与 GORM AutoMigrate 叠加产生的全库精确重复索引（109 实测命中 225 对），
--    保留全部约束底层索引（PRIMARY/UNIQUE CONSTRAINT）并优先保留 GORM 命名（idx_*/ux_*/ix_*），
--    避免服务重启 AutoMigrate 时重新建出重复索引，显著降低写入放大与 WAL 体积。
-- +goose StatementBegin
DO $$
DECLARE
    rec RECORD;
BEGIN
    FOR rec IN
        WITH idx AS (
            SELECT
                n.nspname AS schema_name,
                i.relname AS index_name,
                ix.indexrelid,
                ix.indrelid,
                ix.indkey::text AS indkey,
                ix.indoption::text AS indoption,
                ix.indcollation::text AS indcollation,
                ix.indisunique,
                coalesce(pg_get_expr(ix.indpred, ix.indrelid), '') AS pred,
                coalesce(pg_get_expr(ix.indexprs, ix.indrelid), '') AS exprs,
                EXISTS (
                    SELECT 1 FROM pg_constraint con WHERE con.conindid = ix.indexrelid
                ) AS is_constraint
            FROM pg_index ix
            JOIN pg_class c ON c.oid = ix.indrelid
            JOIN pg_class i ON i.oid = ix.indexrelid
            JOIN pg_namespace n ON n.oid = c.relnamespace
            WHERE n.nspname NOT IN ('pg_catalog', 'information_schema')
              AND ix.indisvalid
              AND ix.indisready
        ),
        ranked AS (
            SELECT
                schema_name,
                index_name,
                is_constraint,
                row_number() OVER (
                    PARTITION BY indrelid, indkey, indoption, indcollation, indisunique, pred, exprs
                    ORDER BY
                        is_constraint DESC,
                        CASE
                            WHEN index_name LIKE 'idx_%'
                              OR index_name LIKE 'ux_%'
                              OR index_name LIKE 'ix_%'
                            THEN 0
                            ELSE 1
                        END,
                        index_name
                ) AS rn
            FROM idx
        )
        SELECT schema_name, index_name
        FROM ranked
        WHERE rn > 1 AND NOT is_constraint
        ORDER BY schema_name, index_name
    LOOP
        EXECUTE format('DROP INDEX IF EXISTS %I.%I', rec.schema_name, rec.index_name);
    END LOOP;
END
$$;
-- +goose StatementEnd

-- 2. 为 pay_svc.pay_callback_jobs 补齐 pending 轮询局部索引（仅当表存在时创建）。
-- +goose StatementBegin
DO $$
BEGIN
    IF to_regclass('pay_svc.pay_callback_jobs') IS NOT NULL THEN
        EXECUTE 'CREATE INDEX IF NOT EXISTS idx_pay_callback_jobs_pending_poll ON pay_svc.pay_callback_jobs (next_at, id) WHERE status = ''pending''';
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose Down
DROP INDEX IF EXISTS pay_svc.idx_pay_callback_jobs_pending_poll;
