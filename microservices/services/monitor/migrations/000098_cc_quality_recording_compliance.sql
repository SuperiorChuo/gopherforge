-- +goose Up
-- Add per-call RTP quality telemetry and recording compliance archive columns
-- to cc_svc.cc_calls, plus a composite index for per-gateway quality reports.
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
  IF to_regnamespace('cc_svc') IS NULL THEN RETURN; END IF;
  IF to_regclass('cc_svc.cc_calls') IS NULL THEN RETURN; END IF;

  ALTER TABLE cc_svc.cc_calls
    ADD COLUMN IF NOT EXISTS mos DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS jitter_ms DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS packet_loss_pct DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS pdd_ms INTEGER,
    ADD COLUMN IF NOT EXISTS hangup_disposition VARCHAR(64) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS gateway_name VARCHAR(128) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS recording_storage_key VARCHAR(512) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS recording_sha256 VARCHAR(64) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS recording_size_bytes BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS recording_paused BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS recording_expires_at TIMESTAMPTZ;

  CREATE INDEX IF NOT EXISTS idx_cc_calls_tenant_gw_started
    ON cc_svc.cc_calls (tenant_id, gateway_name, started_at DESC);
END $$;
-- +goose StatementEnd

-- +goose Down
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
  IF to_regnamespace('cc_svc') IS NULL THEN RETURN; END IF;

  DROP INDEX IF EXISTS cc_svc.idx_cc_calls_tenant_gw_started;

  IF to_regclass('cc_svc.cc_calls') IS NOT NULL THEN
    ALTER TABLE cc_svc.cc_calls
      DROP COLUMN IF EXISTS recording_expires_at,
      DROP COLUMN IF EXISTS recording_paused,
      DROP COLUMN IF EXISTS recording_size_bytes,
      DROP COLUMN IF EXISTS recording_sha256,
      DROP COLUMN IF EXISTS recording_storage_key,
      DROP COLUMN IF EXISTS gateway_name,
      DROP COLUMN IF EXISTS hangup_disposition,
      DROP COLUMN IF EXISTS pdd_ms,
      DROP COLUMN IF EXISTS packet_loss_pct,
      DROP COLUMN IF EXISTS jitter_ms,
      DROP COLUMN IF EXISTS mos;
  END IF;
END $$;
-- +goose StatementEnd
