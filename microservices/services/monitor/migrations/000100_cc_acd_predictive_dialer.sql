-- +goose Up
-- Create distributed ACD queues, skills, agent skill matrix, omnichannel agent
-- capacity, queue event telemetry, outbound caller-ID pool tables in cc_svc,
-- and extend cc_svc.cc_campaigns with predictive/progressive dialer settings.
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
  IF to_regnamespace('cc_svc') IS NULL THEN RETURN; END IF;

  CREATE TABLE IF NOT EXISTS cc_svc.cc_acd_queues (
    id BIGSERIAL PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 1,
    name VARCHAR(128) NOT NULL,
    code VARCHAR(64) NOT NULL,
    strategy VARCHAR(32) NOT NULL DEFAULT 'longest_idle',
    service_level_sec INTEGER NOT NULL DEFAULT 20,
    max_wait_sec INTEGER NOT NULL DEFAULT 180,
    ring_timeout_sec INTEGER NOT NULL DEFAULT 25,
    wrap_up_sec INTEGER NOT NULL DEFAULT 15,
    sticky_agent_days INTEGER NOT NULL DEFAULT 7,
    overflow_action VARCHAR(32) NOT NULL DEFAULT 'voicemail',
    overflow_target VARCHAR(128) NOT NULL DEFAULT '',
    moh_prompt VARCHAR(256) NOT NULL DEFAULT 'local_stream://moh',
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    description VARCHAR(255) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
  );

  CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_acd_queues_tenant_code
    ON cc_svc.cc_acd_queues (tenant_id, code);
  CREATE INDEX IF NOT EXISTS idx_cc_acd_queues_tenant_enabled
    ON cc_svc.cc_acd_queues (tenant_id, enabled, id DESC);

  CREATE TABLE IF NOT EXISTS cc_svc.cc_acd_skills (
    id BIGSERIAL PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 1,
    name VARCHAR(128) NOT NULL,
    code VARCHAR(64) NOT NULL,
    description VARCHAR(255) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
  );

  CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_acd_skills_tenant_code
    ON cc_svc.cc_acd_skills (tenant_id, code);

  CREATE TABLE IF NOT EXISTS cc_svc.cc_acd_agent_skills (
    id BIGSERIAL PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 1,
    user_id BIGINT NOT NULL,
    skill_id BIGINT NOT NULL,
    proficiency INTEGER NOT NULL DEFAULT 5,
    queue_id BIGINT NOT NULL DEFAULT 0,
    priority INTEGER NOT NULL DEFAULT 10,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
  );

  CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_acd_agent_skills_unique
    ON cc_svc.cc_acd_agent_skills (tenant_id, user_id, skill_id, queue_id);
  CREATE INDEX IF NOT EXISTS idx_cc_acd_agent_skills_tenant_queue
    ON cc_svc.cc_acd_agent_skills (tenant_id, queue_id, skill_id);

  CREATE TABLE IF NOT EXISTS cc_svc.cc_acd_agent_capacity (
    id BIGSERIAL PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 1,
    user_id BIGINT NOT NULL,
    extension VARCHAR(32) NOT NULL DEFAULT '',
    state VARCHAR(24) NOT NULL DEFAULT 'offline',
    max_voice_slots INTEGER NOT NULL DEFAULT 1,
    active_voice_slots INTEGER NOT NULL DEFAULT 0,
    max_im_slots INTEGER NOT NULL DEFAULT 3,
    active_im_slots INTEGER NOT NULL DEFAULT 0,
    voice_blocks_im BOOLEAN NOT NULL DEFAULT TRUE,
    state_changed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_call_ended_at TIMESTAMPTZ DEFAULT NULL,
    wrap_up_until TIMESTAMPTZ DEFAULT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
  );

  CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_acd_agent_capacity_tenant_user
    ON cc_svc.cc_acd_agent_capacity (tenant_id, user_id);
  CREATE INDEX IF NOT EXISTS idx_cc_acd_agent_capacity_tenant_state
    ON cc_svc.cc_acd_agent_capacity (tenant_id, state);

  CREATE TABLE IF NOT EXISTS cc_svc.cc_acd_queue_events (
    id BIGSERIAL PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 1,
    queue_id BIGINT NOT NULL,
    call_id VARCHAR(128) NOT NULL,
    caller_number VARCHAR(64) NOT NULL DEFAULT '',
    agent_user_id BIGINT NOT NULL DEFAULT 0,
    agent_ext VARCHAR(32) NOT NULL DEFAULT '',
    outcome VARCHAR(24) NOT NULL,
    wait_ms INTEGER NOT NULL DEFAULT 0,
    within_sl BOOLEAN NOT NULL DEFAULT FALSE,
    overflow_action VARCHAR(32) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
  );

  CREATE INDEX IF NOT EXISTS idx_cc_acd_queue_events_tenant_queue_created
    ON cc_svc.cc_acd_queue_events (tenant_id, queue_id, created_at DESC);
  CREATE INDEX IF NOT EXISTS idx_cc_acd_queue_events_tenant_caller
    ON cc_svc.cc_acd_queue_events (tenant_id, caller_number, created_at DESC);
  CREATE INDEX IF NOT EXISTS idx_cc_acd_queue_events_tenant_call
    ON cc_svc.cc_acd_queue_events (tenant_id, call_id);

  CREATE TABLE IF NOT EXISTS cc_svc.cc_caller_id_pool (
    id BIGSERIAL PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 1,
    number VARCHAR(64) NOT NULL,
    label VARCHAR(128) NOT NULL DEFAULT '',
    gateway_name VARCHAR(128) NOT NULL DEFAULT '',
    daily_limit INTEGER NOT NULL DEFAULT 500,
    used_today INTEGER NOT NULL DEFAULT 0,
    used_date VARCHAR(10) NOT NULL DEFAULT '',
    cooldown_sec INTEGER NOT NULL DEFAULT 60,
    weight INTEGER NOT NULL DEFAULT 10,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    last_used_at TIMESTAMPTZ DEFAULT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
  );

  CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_caller_id_pool_tenant_number
    ON cc_svc.cc_caller_id_pool (tenant_id, number);
  CREATE INDEX IF NOT EXISTS idx_cc_caller_id_pool_tenant_enabled
    ON cc_svc.cc_caller_id_pool (tenant_id, enabled, id DESC);

  IF to_regclass('cc_svc.cc_campaigns') IS NOT NULL THEN
    ALTER TABLE cc_svc.cc_campaigns
      ADD COLUMN IF NOT EXISTS dial_mode VARCHAR(24) NOT NULL DEFAULT 'preview',
      ADD COLUMN IF NOT EXISTS acd_queue_id BIGINT NOT NULL DEFAULT 0,
      ADD COLUMN IF NOT EXISTS max_concurrency INTEGER NOT NULL DEFAULT 10,
      ADD COLUMN IF NOT EXISTS pacing_ratio DOUBLE PRECISION NOT NULL DEFAULT 1.5,
      ADD COLUMN IF NOT EXISTS target_abandon_rate DOUBLE PRECISION NOT NULL DEFAULT 3.0,
      ADD COLUMN IF NOT EXISTS enable_amd BOOLEAN NOT NULL DEFAULT FALSE,
      ADD COLUMN IF NOT EXISTS call_window_start VARCHAR(8) NOT NULL DEFAULT '',
      ADD COLUMN IF NOT EXISTS call_window_end VARCHAR(8) NOT NULL DEFAULT '',
      ADD COLUMN IF NOT EXISTS max_attempts_per_lead INTEGER NOT NULL DEFAULT 3,
      ADD COLUMN IF NOT EXISTS retry_interval_min INTEGER NOT NULL DEFAULT 30,
      ADD COLUMN IF NOT EXISTS dialer_running BOOLEAN NOT NULL DEFAULT FALSE;

    CREATE INDEX IF NOT EXISTS idx_cc_campaigns_dialer_running
      ON cc_svc.cc_campaigns (dialer_running, status, tenant_id);
  END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
  IF to_regnamespace('cc_svc') IS NULL THEN RETURN; END IF;

  IF to_regclass('cc_svc.cc_campaigns') IS NOT NULL THEN
    DROP INDEX IF EXISTS cc_svc.idx_cc_campaigns_dialer_running;
    ALTER TABLE cc_svc.cc_campaigns
      DROP COLUMN IF EXISTS dialer_running,
      DROP COLUMN IF EXISTS retry_interval_min,
      DROP COLUMN IF EXISTS max_attempts_per_lead,
      DROP COLUMN IF EXISTS call_window_end,
      DROP COLUMN IF EXISTS call_window_start,
      DROP COLUMN IF EXISTS enable_amd,
      DROP COLUMN IF EXISTS target_abandon_rate,
      DROP COLUMN IF EXISTS pacing_ratio,
      DROP COLUMN IF EXISTS max_concurrency,
      DROP COLUMN IF EXISTS acd_queue_id,
      DROP COLUMN IF EXISTS dial_mode;
  END IF;

  DROP INDEX IF EXISTS cc_svc.idx_cc_caller_id_pool_tenant_enabled;
  DROP INDEX IF EXISTS cc_svc.ux_cc_caller_id_pool_tenant_number;
  DROP TABLE IF EXISTS cc_svc.cc_caller_id_pool;

  DROP INDEX IF EXISTS cc_svc.idx_cc_acd_queue_events_tenant_call;
  DROP INDEX IF EXISTS cc_svc.idx_cc_acd_queue_events_tenant_caller;
  DROP INDEX IF EXISTS cc_svc.idx_cc_acd_queue_events_tenant_queue_created;
  DROP TABLE IF EXISTS cc_svc.cc_acd_queue_events;

  DROP INDEX IF EXISTS cc_svc.idx_cc_acd_agent_capacity_tenant_state;
  DROP INDEX IF EXISTS cc_svc.ux_cc_acd_agent_capacity_tenant_user;
  DROP TABLE IF EXISTS cc_svc.cc_acd_agent_capacity;

  DROP INDEX IF EXISTS cc_svc.idx_cc_acd_agent_skills_tenant_queue;
  DROP INDEX IF EXISTS cc_svc.ux_cc_acd_agent_skills_unique;
  DROP TABLE IF EXISTS cc_svc.cc_acd_agent_skills;

  DROP INDEX IF EXISTS cc_svc.ux_cc_acd_skills_tenant_code;
  DROP TABLE IF EXISTS cc_svc.cc_acd_skills;

  DROP INDEX IF EXISTS cc_svc.idx_cc_acd_queues_tenant_enabled;
  DROP INDEX IF EXISTS cc_svc.ux_cc_acd_queues_tenant_code;
  DROP TABLE IF EXISTS cc_svc.cc_acd_queues;
END $$;
-- +goose StatementEnd
