-- +goose Up
-- Intelligent Customer Service (IM) Phase 2:
--   1. im_conversations: FRT (first_agent_reply_at), Bot Deflection (human_transferred),
--      offline flag (has_offline_message), and AI Auto QA (qa_score, qa_risk_level, qa_report)
--   2. im_sites: SLA queue/reply thresholds, auto_qa_enabled, hmac_secret_enabled

-- +goose StatementBegin
DO $$
BEGIN
  IF to_regclass('im_svc.im_conversations') IS NOT NULL THEN
    ALTER TABLE im_svc.im_conversations
      ADD COLUMN IF NOT EXISTS first_agent_reply_at timestamptz(3) DEFAULT NULL,
      ADD COLUMN IF NOT EXISTS human_transferred boolean NOT NULL DEFAULT false,
      ADD COLUMN IF NOT EXISTS has_offline_message boolean NOT NULL DEFAULT false,
      ADD COLUMN IF NOT EXISTS qa_score smallint DEFAULT NULL,
      ADD COLUMN IF NOT EXISTS qa_risk_level varchar(16) NOT NULL DEFAULT '',
      ADD COLUMN IF NOT EXISTS qa_report text NOT NULL DEFAULT '';
    CREATE INDEX IF NOT EXISTS idx_im_conversations_tenant_qa
      ON im_svc.im_conversations (tenant_id, qa_risk_level, qa_score);
  END IF;

  IF to_regclass('im_svc.im_sites') IS NOT NULL THEN
    ALTER TABLE im_svc.im_sites
      ADD COLUMN IF NOT EXISTS sla_queue_seconds int NOT NULL DEFAULT 60,
      ADD COLUMN IF NOT EXISTS sla_reply_seconds int NOT NULL DEFAULT 90,
      ADD COLUMN IF NOT EXISTS auto_qa_enabled boolean NOT NULL DEFAULT true,
      ADD COLUMN IF NOT EXISTS hmac_secret_enabled boolean NOT NULL DEFAULT false;
  END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
  IF to_regclass('im_svc.im_sites') IS NOT NULL THEN
    ALTER TABLE im_svc.im_sites
      DROP COLUMN IF EXISTS hmac_secret_enabled,
      DROP COLUMN IF EXISTS auto_qa_enabled,
      DROP COLUMN IF EXISTS sla_reply_seconds,
      DROP COLUMN IF EXISTS sla_queue_seconds;
  END IF;

  IF to_regclass('im_svc.im_conversations') IS NOT NULL THEN
    DROP INDEX IF EXISTS im_svc.idx_im_conversations_tenant_qa;
    ALTER TABLE im_svc.im_conversations
      DROP COLUMN IF EXISTS qa_report,
      DROP COLUMN IF EXISTS qa_risk_level,
      DROP COLUMN IF EXISTS qa_score,
      DROP COLUMN IF EXISTS has_offline_message,
      DROP COLUMN IF EXISTS human_transferred,
      DROP COLUMN IF EXISTS first_agent_reply_at;
  END IF;
END $$;
-- +goose StatementEnd
