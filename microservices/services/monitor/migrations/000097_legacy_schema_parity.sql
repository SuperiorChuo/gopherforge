-- +goose Up
-- Upgrades that predate the squashed 1-18 baseline can have a newer Goose
-- version without the URL sync, alert acknowledgement or audit columns.
-- Keep the original audit table in its existing namespace.
SET LOCAL lock_timeout = '5s';

ALTER TABLE ai_svc.ai_documents
  ADD COLUMN IF NOT EXISTS sync_interval_minutes int NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS last_synced_at timestamptz(3) DEFAULT NULL,
  ADD COLUMN IF NOT EXISTS content_hash varchar(64) NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS sync_status varchar(24) NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_ai_documents_url_sync
  ON ai_svc.ai_documents (source_type, sync_interval_minutes, last_synced_at);

ALTER TABLE monitor_svc.monitor_alert_events
  ADD COLUMN IF NOT EXISTS ack_status varchar(16) NOT NULL DEFAULT 'unacked',
  ADD COLUMN IF NOT EXISTS ack_by bigint NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS ack_by_name varchar(64) NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS ack_at timestamptz(3) DEFAULT NULL,
  ADD COLUMN IF NOT EXISTS ack_note text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_monitor_alert_events_ack
  ON monitor_svc.monitor_alert_events (ack_status, status, id DESC);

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

-- +goose StatementBegin
DO $audit$
DECLARE
    target regclass;
BEGIN
    FOR target IN
        SELECT rel FROM (VALUES (to_regclass('public.audit_logs')),
                                (to_regclass('audit_svc.audit_logs'))) AS candidates(rel)
        WHERE rel IS NOT NULL
    LOOP
        EXECUTE format($ddl$
            ALTER TABLE %s
              ADD COLUMN IF NOT EXISTS prev_hash varchar(64) NOT NULL DEFAULT '',
              ADD COLUMN IF NOT EXISTS entry_hash varchar(64) NOT NULL DEFAULT ''
        $ddl$, target);
        EXECUTE format('CREATE INDEX IF NOT EXISTS idx_audit_logs_tenant_id_asc ON %s (tenant_id, id ASC)',target);
    END LOOP;
END
$audit$;
-- +goose StatementEnd

-- +goose Down
-- Shared with the baseline and needed by older application binaries.
SELECT 1;
