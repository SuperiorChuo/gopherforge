-- +goose Up
-- Audit & System Configuration Governance Upgrade:
--   1. public.audit_logs: tamper-evident SHA-256 hash chain columns (prev_hash, entry_hash)
--   2. public.system_setting_snapshots: immutable platform configuration snapshots for version rollback

-- +goose StatementBegin
DO $$
BEGIN
  IF to_regclass('public.audit_logs') IS NOT NULL THEN
    ALTER TABLE public.audit_logs
      ADD COLUMN IF NOT EXISTS prev_hash varchar(64) NOT NULL DEFAULT '',
      ADD COLUMN IF NOT EXISTS entry_hash varchar(64) NOT NULL DEFAULT '';
    CREATE INDEX IF NOT EXISTS idx_audit_logs_tenant_id_asc
      ON public.audit_logs (tenant_id, id ASC);
  END IF;

  CREATE TABLE IF NOT EXISTS public.system_setting_snapshots (
    id bigserial PRIMARY KEY,
    scope varchar(16) NOT NULL DEFAULT 'platform',
    name varchar(120) NOT NULL,
    remark varchar(500) NOT NULL DEFAULT '',
    snapshot_json jsonb NOT NULL DEFAULT '{}'::jsonb,
    item_count integer NOT NULL DEFAULT 0,
    created_by bigint NOT NULL DEFAULT 0,
    created_by_name varchar(64) NOT NULL DEFAULT '',
    created_at timestamptz(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
  );
  CREATE INDEX IF NOT EXISTS idx_system_setting_snapshots_created
    ON public.system_setting_snapshots (created_at DESC, id DESC);
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
  DROP TABLE IF EXISTS public.system_setting_snapshots;

  IF to_regclass('public.audit_logs') IS NOT NULL THEN
    DROP INDEX IF EXISTS public.idx_audit_logs_tenant_id_asc;
    ALTER TABLE public.audit_logs
      DROP COLUMN IF EXISTS entry_hash,
      DROP COLUMN IF EXISTS prev_hash;
  END IF;
END $$;
-- +goose StatementEnd
