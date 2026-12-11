-- +goose Up
-- Approval Center (BPM) Upgrade:
--   1. bpm_delegation_rule: out-of-office approval proxy rules (automatic task routing with audit trail)

-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM information_schema.schemata WHERE schema_name = 'bpm_svc') THEN
    CREATE TABLE IF NOT EXISTS bpm_svc.bpm_delegation_rule (
      id bigserial PRIMARY KEY,
      tenant_id bigint NOT NULL DEFAULT 1,
      principal_user_id bigint NOT NULL,
      proxy_user_id bigint NOT NULL,
      definition_key varchar(64) NOT NULL DEFAULT '',
      start_at timestamptz(3) NOT NULL,
      end_at timestamptz(3) NOT NULL,
      reason varchar(255) NOT NULL DEFAULT '',
      enabled boolean NOT NULL DEFAULT true,
      created_by bigint NOT NULL DEFAULT 0,
      created_at timestamptz(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
      updated_at timestamptz(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
    );
    CREATE INDEX IF NOT EXISTS idx_bpm_delegation_lookup
      ON bpm_svc.bpm_delegation_rule (tenant_id, principal_user_id, enabled, start_at, end_at);
    CREATE INDEX IF NOT EXISTS idx_bpm_delegation_proxy
      ON bpm_svc.bpm_delegation_rule (tenant_id, proxy_user_id);
  END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM information_schema.schemata WHERE schema_name = 'bpm_svc') THEN
    DROP TABLE IF EXISTS bpm_svc.bpm_delegation_rule;
  END IF;
END $$;
-- +goose StatementEnd
