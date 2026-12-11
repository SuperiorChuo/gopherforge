-- +goose Up
-- Intelligent Customer Service (IM) upgrade:
--   1. im_sites: bind AI model & KB collection, auto-transfer threshold, bot tools toggle, intent routing rules
--   2. im_messages: internal whisper visibility & visitor feedback (up/down)
--   3. im_quick_replies: category grouping & team/personal scope
--   4. im_visitors: JSON tag array
-- Note: im-service manages its base tables via AutoMigrate inside im_svc, so guard each ALTER
-- with to_regclass checks to remain safe on fresh DB rehearsal runs.

-- +goose StatementBegin
DO $$
BEGIN
  IF to_regclass('im_svc.im_sites') IS NOT NULL THEN
    ALTER TABLE im_svc.im_sites
      ADD COLUMN IF NOT EXISTS bot_model_id bigint DEFAULT NULL,
      ADD COLUMN IF NOT EXISTS kb_collection_id bigint DEFAULT NULL,
      ADD COLUMN IF NOT EXISTS auto_transfer_miss_count int NOT NULL DEFAULT 3,
      ADD COLUMN IF NOT EXISTS bot_tools_enabled boolean NOT NULL DEFAULT false,
      ADD COLUMN IF NOT EXISTS intent_routing_rules text NOT NULL DEFAULT '';
  END IF;

  IF to_regclass('im_svc.im_messages') IS NOT NULL THEN
    ALTER TABLE im_svc.im_messages
      ADD COLUMN IF NOT EXISTS visibility varchar(16) NOT NULL DEFAULT 'public',
      ADD COLUMN IF NOT EXISTS feedback varchar(16) NOT NULL DEFAULT '';
  END IF;

  IF to_regclass('im_svc.im_quick_replies') IS NOT NULL THEN
    ALTER TABLE im_svc.im_quick_replies
      ADD COLUMN IF NOT EXISTS category varchar(64) NOT NULL DEFAULT '',
      ADD COLUMN IF NOT EXISTS scope varchar(16) NOT NULL DEFAULT 'team';
  END IF;

  IF to_regclass('im_svc.im_visitors') IS NOT NULL THEN
    ALTER TABLE im_svc.im_visitors
      ADD COLUMN IF NOT EXISTS tags text NOT NULL DEFAULT '[]';
  END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
  IF to_regclass('im_svc.im_visitors') IS NOT NULL THEN
    ALTER TABLE im_svc.im_visitors DROP COLUMN IF EXISTS tags;
  END IF;
  IF to_regclass('im_svc.im_quick_replies') IS NOT NULL THEN
    ALTER TABLE im_svc.im_quick_replies
      DROP COLUMN IF EXISTS scope,
      DROP COLUMN IF EXISTS category;
  END IF;
  IF to_regclass('im_svc.im_messages') IS NOT NULL THEN
    ALTER TABLE im_svc.im_messages
      DROP COLUMN IF EXISTS feedback,
      DROP COLUMN IF EXISTS visibility;
  END IF;
  IF to_regclass('im_svc.im_sites') IS NOT NULL THEN
    ALTER TABLE im_svc.im_sites
      DROP COLUMN IF EXISTS intent_routing_rules,
      DROP COLUMN IF EXISTS bot_tools_enabled,
      DROP COLUMN IF EXISTS auto_transfer_miss_count,
      DROP COLUMN IF EXISTS kb_collection_id,
      DROP COLUMN IF EXISTS bot_model_id;
  END IF;
END $$;
-- +goose StatementEnd
