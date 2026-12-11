-- +goose Up
-- Notification Center & Monitor Alerting Enterprise Upgrade:
--   1. notify_svc.notify_user_preferences: per-user channel opt-out, muted categories, and DND quiet hours
--   2. monitor_svc.monitor_alert_events: on-call incident acknowledgement (ack_status, ack_by, ack_by_name, ack_at, ack_note)
--   3. monitor_svc.monitor_alert_silences: global scheduled maintenance silence windows

-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM information_schema.schemata WHERE schema_name = 'notify_svc') THEN
    CREATE TABLE IF NOT EXISTS notify_svc.notify_user_preferences (
      id bigserial PRIMARY KEY,
      tenant_id bigint NOT NULL DEFAULT 1,
      user_id bigint NOT NULL,
      muted_types_json text NOT NULL DEFAULT '[]',
      disabled_channels_json text NOT NULL DEFAULT '[]',
      dnd_enabled boolean NOT NULL DEFAULT false,
      dnd_start varchar(8) NOT NULL DEFAULT '22:00',
      dnd_end varchar(8) NOT NULL DEFAULT '08:00',
      dnd_timezone varchar(64) NOT NULL DEFAULT 'Asia/Shanghai',
      created_at timestamptz(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
      updated_at timestamptz(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
    );
    CREATE UNIQUE INDEX IF NOT EXISTS ux_notify_user_pref_tenant_user
      ON notify_svc.notify_user_preferences (tenant_id, user_id);
  END IF;

  IF to_regclass('monitor_svc.monitor_alert_events') IS NOT NULL THEN
    ALTER TABLE monitor_svc.monitor_alert_events
      ADD COLUMN IF NOT EXISTS ack_status varchar(16) NOT NULL DEFAULT 'unacked',
      ADD COLUMN IF NOT EXISTS ack_by bigint NOT NULL DEFAULT 0,
      ADD COLUMN IF NOT EXISTS ack_by_name varchar(64) NOT NULL DEFAULT '',
      ADD COLUMN IF NOT EXISTS ack_at timestamptz(3) DEFAULT NULL,
      ADD COLUMN IF NOT EXISTS ack_note text NOT NULL DEFAULT '';
    CREATE INDEX IF NOT EXISTS idx_monitor_alert_events_ack
      ON monitor_svc.monitor_alert_events (ack_status, status, id DESC);
  END IF;

  IF EXISTS (SELECT 1 FROM information_schema.schemata WHERE schema_name = 'monitor_svc') THEN
    CREATE TABLE IF NOT EXISTS monitor_svc.monitor_alert_silences (
      id bigserial PRIMARY KEY,
      name varchar(120) NOT NULL,
      metric_pattern varchar(120) NOT NULL DEFAULT '',
      target_pattern varchar(160) NOT NULL DEFAULT '',
      severity varchar(16) NOT NULL DEFAULT '',
      starts_at timestamptz(3) NOT NULL,
      ends_at timestamptz(3) NOT NULL,
      comment varchar(500) NOT NULL DEFAULT '',
      enabled boolean NOT NULL DEFAULT true,
      created_by bigint NOT NULL DEFAULT 0,
      created_by_name varchar(64) NOT NULL DEFAULT '',
      created_at timestamptz(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
      updated_at timestamptz(3) NOT NULL DEFAULT CURRENT_TIMESTAMP
    );
    CREATE INDEX IF NOT EXISTS idx_monitor_alert_silences_active
      ON monitor_svc.monitor_alert_silences (enabled, starts_at, ends_at);
  END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM information_schema.schemata WHERE schema_name = 'monitor_svc') THEN
    DROP TABLE IF EXISTS monitor_svc.monitor_alert_silences;
  END IF;

  IF to_regclass('monitor_svc.monitor_alert_events') IS NOT NULL THEN
    DROP INDEX IF EXISTS monitor_svc.idx_monitor_alert_events_ack;
    ALTER TABLE monitor_svc.monitor_alert_events
      DROP COLUMN IF EXISTS ack_note,
      DROP COLUMN IF EXISTS ack_at,
      DROP COLUMN IF EXISTS ack_by_name,
      DROP COLUMN IF EXISTS ack_by,
      DROP COLUMN IF EXISTS ack_status;
  END IF;

  IF EXISTS (SELECT 1 FROM information_schema.schemata WHERE schema_name = 'notify_svc') THEN
    DROP TABLE IF EXISTS notify_svc.notify_user_preferences;
  END IF;
END $$;
-- +goose StatementEnd
