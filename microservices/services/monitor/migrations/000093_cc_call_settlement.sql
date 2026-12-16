-- +goose Up
-- Existing 109 installations have recorded the previous migration series through
-- version 92. Version 93 also follows the current clean-install baseline (1–18).
-- Keep all existing calls at version zero. Only the new service marks fresh
-- calls for automatic settlement. Pending work and tariff history survive rollbacks.
-- +goose StatementBegin
DO $$
BEGIN
  IF to_regnamespace('cc_svc') IS NULL THEN RETURN; END IF;
  IF to_regclass('cc_svc.cc_calls') IS NOT NULL THEN
    ALTER TABLE cc_svc.cc_calls ADD COLUMN IF NOT EXISTS settlement_version smallint NOT NULL DEFAULT 0;
  END IF;
  CREATE TABLE IF NOT EXISTS cc_svc.cc_prepaid_holds (
    tenant_id bigint NOT NULL, call_id varchar(64) NOT NULL,
    amount_fen bigint, max_duration bigint, active boolean NOT NULL, ended boolean NOT NULL DEFAULT false, pending boolean NOT NULL DEFAULT false,
    expires_at timestamptz NOT NULL, PRIMARY KEY (tenant_id, call_id)
  );
  CREATE INDEX IF NOT EXISTS idx_cc_live_holds ON cc_svc.cc_prepaid_holds (tenant_id, active, expires_at);
  CREATE INDEX IF NOT EXISTS idx_cc_prepaid_holds_expires_at ON cc_svc.cc_prepaid_holds (expires_at);
  CREATE TABLE IF NOT EXISTS cc_svc.cc_call_settlements (
    call_id varchar(64) PRIMARY KEY, tenant_id bigint NOT NULL,
    direction varchar(16), caller varchar(64), callee varchar(64), bill_sec bigint, rate_id bigint, amount bigint,
    status varchar(16) NOT NULL, attempts bigint, next_attempt timestamptz NOT NULL,
    last_error text, created_at timestamptz
  );
  CREATE INDEX IF NOT EXISTS idx_cc_due_settlements ON cc_svc.cc_call_settlements (status, next_attempt);
  CREATE INDEX IF NOT EXISTS idx_cc_call_settlements_tenant_id ON cc_svc.cc_call_settlements (tenant_id);
  CREATE TABLE IF NOT EXISTS cc_svc.cc_rate_versions (
    id bigserial PRIMARY KEY, rate_id bigint, tenant_id bigint NOT NULL,
    prefix varchar(32) NOT NULL, rate_per_min bigint, billing_step bigint, connect_fee bigint,
    valid_from timestamptz, valid_until timestamptz NOT NULL
  );
  CREATE INDEX IF NOT EXISTS idx_cc_tariff_interval ON cc_svc.cc_rate_versions (tenant_id, valid_until);
END $$;
-- +goose StatementEnd

-- +goose Down
-- The previous binary ignores these additive tables/column. Retain the audit
-- history and any pending debits for reconciliation when the service rolls forward.
SELECT 1;
