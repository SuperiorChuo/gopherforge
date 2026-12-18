-- +goose Up
-- Create real-time voice AI transcript segment and compliance alert tables
-- in cc_svc, and add streaming AMD and live AI counters to cc_svc.cc_calls.
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
  IF to_regnamespace('cc_svc') IS NULL THEN RETURN; END IF;

  CREATE TABLE IF NOT EXISTS cc_svc.cc_live_transcript_segments (
    id BIGSERIAL PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    call_id VARCHAR(128) NOT NULL,
    seq INTEGER NOT NULL,
    speaker VARCHAR(16) NOT NULL DEFAULT 'unknown',
    text TEXT NOT NULL,
    is_final BOOLEAN NOT NULL DEFAULT TRUE,
    confidence DOUBLE PRECISION NOT NULL DEFAULT 0,
    started_ms INTEGER NOT NULL DEFAULT 0,
    ended_ms INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
  );

  CREATE INDEX IF NOT EXISTS idx_cc_live_transcript_tenant_call_seq
    ON cc_svc.cc_live_transcript_segments (tenant_id, call_id, seq);

  CREATE TABLE IF NOT EXISTS cc_svc.cc_live_alerts (
    id BIGSERIAL PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    call_id VARCHAR(128) NOT NULL,
    kind VARCHAR(32) NOT NULL,
    severity VARCHAR(16) NOT NULL DEFAULT 'warn',
    rule_name VARCHAR(128) NOT NULL DEFAULT '',
    matched_text TEXT NOT NULL DEFAULT '',
    speaker VARCHAR(16) NOT NULL DEFAULT '',
    acknowledged BOOLEAN NOT NULL DEFAULT FALSE,
    acknowledged_by BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
  );

  CREATE INDEX IF NOT EXISTS idx_cc_live_alerts_tenant_call_created
    ON cc_svc.cc_live_alerts (tenant_id, call_id, created_at DESC);

  IF to_regclass('cc_svc.cc_calls') IS NOT NULL THEN
    ALTER TABLE cc_svc.cc_calls
      ADD COLUMN IF NOT EXISTS amd_result VARCHAR(32) NOT NULL DEFAULT '',
      ADD COLUMN IF NOT EXISTS amd_latency_ms INTEGER NOT NULL DEFAULT 0,
      ADD COLUMN IF NOT EXISTS ai_assist_count INTEGER NOT NULL DEFAULT 0,
      ADD COLUMN IF NOT EXISTS live_alert_count INTEGER NOT NULL DEFAULT 0;
  END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
  IF to_regnamespace('cc_svc') IS NULL THEN RETURN; END IF;

  DROP INDEX IF EXISTS cc_svc.idx_cc_live_alerts_tenant_call_created;
  DROP INDEX IF EXISTS cc_svc.idx_cc_live_transcript_tenant_call_seq;
  DROP TABLE IF EXISTS cc_svc.cc_live_alerts;
  DROP TABLE IF EXISTS cc_svc.cc_live_transcript_segments;

  IF to_regclass('cc_svc.cc_calls') IS NOT NULL THEN
    ALTER TABLE cc_svc.cc_calls
      DROP COLUMN IF EXISTS live_alert_count,
      DROP COLUMN IF EXISTS ai_assist_count,
      DROP COLUMN IF EXISTS amd_latency_ms,
      DROP COLUMN IF EXISTS amd_result;
  END IF;
END $$;
-- +goose StatementEnd
