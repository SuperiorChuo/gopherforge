-- +goose Up
-- Call Center (CC) Enterprise Upgrade:
--   1. cc_calls: call wrap-up disposition, notes, tags, scheduled callback
--   2. cc_qc_results: human QC review status, manual scorecard override, agent appeal loop
--   3. cc_campaigns & cc_campaign_leads: outbound dialing campaigns & lead pool
--   4. cc_agent_status_logs: agent presence status duration audit trail

-- +goose StatementBegin
DO $$
BEGIN
  IF to_regclass('cc_svc.cc_calls') IS NOT NULL THEN
    ALTER TABLE cc_svc.cc_calls
      ADD COLUMN IF NOT EXISTS disposition varchar(32) NOT NULL DEFAULT '',
      ADD COLUMN IF NOT EXISTS wrap_up_note text NOT NULL DEFAULT '',
      ADD COLUMN IF NOT EXISTS tags_json text NOT NULL DEFAULT '[]',
      ADD COLUMN IF NOT EXISTS callback_at timestamptz(3) DEFAULT NULL,
      ADD COLUMN IF NOT EXISTS wrap_up_by bigint NOT NULL DEFAULT 0,
      ADD COLUMN IF NOT EXISTS wrap_up_at timestamptz(3) DEFAULT NULL;
    CREATE INDEX IF NOT EXISTS idx_cc_calls_tenant_disposition
      ON cc_svc.cc_calls (tenant_id, disposition) WHERE disposition <> '';
  END IF;

  IF to_regclass('cc_svc.cc_qc_results') IS NOT NULL THEN
    ALTER TABLE cc_svc.cc_qc_results
      ADD COLUMN IF NOT EXISTS review_status varchar(16) NOT NULL DEFAULT 'unreviewed',
      ADD COLUMN IF NOT EXISTS manual_score int DEFAULT NULL,
      ADD COLUMN IF NOT EXISTS scorecard_json jsonb NOT NULL DEFAULT '{}'::jsonb,
      ADD COLUMN IF NOT EXISTS review_comment text NOT NULL DEFAULT '',
      ADD COLUMN IF NOT EXISTS reviewed_by bigint NOT NULL DEFAULT 0,
      ADD COLUMN IF NOT EXISTS reviewed_at timestamptz(3) DEFAULT NULL,
      ADD COLUMN IF NOT EXISTS appeal_reason text NOT NULL DEFAULT '',
      ADD COLUMN IF NOT EXISTS appealed_by bigint NOT NULL DEFAULT 0,
      ADD COLUMN IF NOT EXISTS appealed_at timestamptz(3) DEFAULT NULL;
    CREATE INDEX IF NOT EXISTS idx_cc_qc_results_tenant_review
      ON cc_svc.cc_qc_results (tenant_id, review_status, id DESC);
  END IF;

  IF EXISTS (SELECT 1 FROM information_schema.schemata WHERE schema_name = 'cc_svc') THEN
    CREATE TABLE IF NOT EXISTS cc_svc.cc_campaigns (
      id bigserial PRIMARY KEY,
      tenant_id bigint NOT NULL DEFAULT 1,
      name varchar(128) NOT NULL,
      description varchar(255) NOT NULL DEFAULT '',
      script text NOT NULL DEFAULT '',
      caller_ext varchar(32) NOT NULL DEFAULT '',
      status varchar(16) NOT NULL DEFAULT 'draft',
      total_leads int NOT NULL DEFAULT 0,
      dialed_count int NOT NULL DEFAULT 0,
      connected_count int NOT NULL DEFAULT 0,
      created_by bigint NOT NULL DEFAULT 0,
      created_at timestamptz(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
      updated_at timestamptz(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
    );
    CREATE INDEX IF NOT EXISTS idx_cc_campaigns_tenant_id_desc
      ON cc_svc.cc_campaigns (tenant_id, id DESC);

    CREATE TABLE IF NOT EXISTS cc_svc.cc_campaign_leads (
      id bigserial PRIMARY KEY,
      tenant_id bigint NOT NULL DEFAULT 1,
      campaign_id bigint NOT NULL,
      phone varchar(64) NOT NULL,
      customer_name varchar(128) NOT NULL DEFAULT '',
      extra_note varchar(255) NOT NULL DEFAULT '',
      status varchar(16) NOT NULL DEFAULT 'pending',
      disposition varchar(32) NOT NULL DEFAULT '',
      attempts int NOT NULL DEFAULT 0,
      assigned_ext varchar(32) NOT NULL DEFAULT '',
      assigned_user_id bigint NOT NULL DEFAULT 0,
      last_call_id varchar(64) NOT NULL DEFAULT '',
      last_dialed_at timestamptz(3) DEFAULT NULL,
      remark text NOT NULL DEFAULT '',
      created_at timestamptz(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
      updated_at timestamptz(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
    );
    CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_campaign_leads_camp_phone
      ON cc_svc.cc_campaign_leads (campaign_id, phone);
    CREATE INDEX IF NOT EXISTS idx_cc_campaign_leads_claim
      ON cc_svc.cc_campaign_leads (tenant_id, campaign_id, status, id ASC);

    CREATE TABLE IF NOT EXISTS cc_svc.cc_agent_status_logs (
      id bigserial PRIMARY KEY,
      tenant_id bigint NOT NULL DEFAULT 1,
      agent_ext varchar(32) NOT NULL,
      user_id bigint NOT NULL DEFAULT 0,
      status varchar(24) NOT NULL,
      started_at timestamptz(3) NOT NULL,
      ended_at timestamptz(3) DEFAULT NULL,
      duration_sec int NOT NULL DEFAULT 0,
      created_at timestamptz(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
    );
    CREATE INDEX IF NOT EXISTS idx_cc_agent_status_logs_lookup
      ON cc_svc.cc_agent_status_logs (tenant_id, agent_ext, started_at DESC);
  END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM information_schema.schemata WHERE schema_name = 'cc_svc') THEN
    DROP TABLE IF EXISTS cc_svc.cc_agent_status_logs;
    DROP TABLE IF EXISTS cc_svc.cc_campaign_leads;
    DROP TABLE IF EXISTS cc_svc.cc_campaigns;
  END IF;

  IF to_regclass('cc_svc.cc_qc_results') IS NOT NULL THEN
    DROP INDEX IF EXISTS cc_svc.idx_cc_qc_results_tenant_review;
    ALTER TABLE cc_svc.cc_qc_results
      DROP COLUMN IF EXISTS appealed_at,
      DROP COLUMN IF EXISTS appealed_by,
      DROP COLUMN IF EXISTS appeal_reason,
      DROP COLUMN IF EXISTS reviewed_at,
      DROP COLUMN IF EXISTS reviewed_by,
      DROP COLUMN IF EXISTS review_comment,
      DROP COLUMN IF EXISTS scorecard_json,
      DROP COLUMN IF EXISTS manual_score,
      DROP COLUMN IF EXISTS review_status;
  END IF;

  IF to_regclass('cc_svc.cc_calls') IS NOT NULL THEN
    DROP INDEX IF EXISTS cc_svc.idx_cc_calls_tenant_disposition;
    ALTER TABLE cc_svc.cc_calls
      DROP COLUMN IF EXISTS wrap_up_at,
      DROP COLUMN IF EXISTS wrap_up_by,
      DROP COLUMN IF EXISTS callback_at,
      DROP COLUMN IF EXISTS tags_json,
      DROP COLUMN IF EXISTS wrap_up_note,
      DROP COLUMN IF EXISTS disposition;
  END IF;
END $$;
-- +goose StatementEnd
