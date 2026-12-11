-- +goose Up
-- Ticket Center Phase 2 upgrade:
--   1. ticket_tickets: tags_json, parent_ticket_id, merged_into_id, rating_score, rating_comment, rated_at, ai_summary
--   2. ticket_templates: reusable ticket creation templates
--   3. ticket_macros: one-click ticket reply + status/priority/tags macros

-- +goose StatementBegin
DO $$
BEGIN
  IF to_regclass('ticket_svc.ticket_tickets') IS NOT NULL THEN
    ALTER TABLE ticket_svc.ticket_tickets
      ADD COLUMN IF NOT EXISTS tags_json text NOT NULL DEFAULT '[]',
      ADD COLUMN IF NOT EXISTS parent_ticket_id bigint NOT NULL DEFAULT 0,
      ADD COLUMN IF NOT EXISTS merged_into_id bigint NOT NULL DEFAULT 0,
      ADD COLUMN IF NOT EXISTS rating_score smallint DEFAULT NULL,
      ADD COLUMN IF NOT EXISTS rating_comment text NOT NULL DEFAULT '',
      ADD COLUMN IF NOT EXISTS rated_at timestamptz(3) DEFAULT NULL,
      ADD COLUMN IF NOT EXISTS ai_summary text NOT NULL DEFAULT '';
    CREATE INDEX IF NOT EXISTS idx_ticket_tickets_parent
      ON ticket_svc.ticket_tickets (tenant_id, parent_ticket_id);
    CREATE INDEX IF NOT EXISTS idx_ticket_tickets_merged
      ON ticket_svc.ticket_tickets (tenant_id, merged_into_id);
  END IF;

  IF EXISTS (SELECT 1 FROM information_schema.schemata WHERE schema_name = 'ticket_svc') THEN
    CREATE TABLE IF NOT EXISTS ticket_svc.ticket_templates (
      id bigserial PRIMARY KEY,
      tenant_id bigint NOT NULL DEFAULT 1,
      name varchar(120) NOT NULL,
      description varchar(255) NOT NULL DEFAULT '',
      default_title varchar(256) NOT NULL DEFAULT '',
      default_body text NOT NULL DEFAULT '',
      default_priority varchar(16) NOT NULL DEFAULT 'normal',
      default_category varchar(64) NOT NULL DEFAULT '',
      default_tags_json text NOT NULL DEFAULT '[]',
      default_assignee_id bigint NOT NULL DEFAULT 0,
      sort int NOT NULL DEFAULT 100,
      enabled boolean NOT NULL DEFAULT true,
      created_by bigint NOT NULL DEFAULT 0,
      created_at timestamptz(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
      updated_at timestamptz(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
    );
    CREATE INDEX IF NOT EXISTS idx_ticket_templates_tenant ON ticket_svc.ticket_templates (tenant_id, sort);

    CREATE TABLE IF NOT EXISTS ticket_svc.ticket_macros (
      id bigserial PRIMARY KEY,
      tenant_id bigint NOT NULL DEFAULT 1,
      name varchar(120) NOT NULL,
      description varchar(255) NOT NULL DEFAULT '',
      reply_content text NOT NULL DEFAULT '',
      is_internal boolean NOT NULL DEFAULT false,
      set_status varchar(32) NOT NULL DEFAULT '',
      set_priority varchar(16) NOT NULL DEFAULT '',
      set_category varchar(64) NOT NULL DEFAULT '',
      add_tags_json text NOT NULL DEFAULT '[]',
      assign_user_id bigint NOT NULL DEFAULT 0,
      scope varchar(16) NOT NULL DEFAULT 'team',
      sort int NOT NULL DEFAULT 100,
      created_by bigint NOT NULL DEFAULT 0,
      created_at timestamptz(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
      updated_at timestamptz(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
    );
    CREATE INDEX IF NOT EXISTS idx_ticket_macros_tenant ON ticket_svc.ticket_macros (tenant_id, scope, sort);
  END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM information_schema.schemata WHERE schema_name = 'ticket_svc') THEN
    DROP TABLE IF EXISTS ticket_svc.ticket_macros;
    DROP TABLE IF EXISTS ticket_svc.ticket_templates;
  END IF;

  IF to_regclass('ticket_svc.ticket_tickets') IS NOT NULL THEN
    DROP INDEX IF EXISTS ticket_svc.idx_ticket_tickets_merged;
    DROP INDEX IF EXISTS ticket_svc.idx_ticket_tickets_parent;
    ALTER TABLE ticket_svc.ticket_tickets
      DROP COLUMN IF EXISTS ai_summary,
      DROP COLUMN IF EXISTS rated_at,
      DROP COLUMN IF EXISTS rating_comment,
      DROP COLUMN IF EXISTS rating_score,
      DROP COLUMN IF EXISTS merged_into_id,
      DROP COLUMN IF EXISTS parent_ticket_id,
      DROP COLUMN IF EXISTS tags_json;
  END IF;
END $$;
-- +goose StatementEnd
