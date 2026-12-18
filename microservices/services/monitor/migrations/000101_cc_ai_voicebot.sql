-- +goose Up
-- Create AI voicebot configuration and live session tables in cc_svc.
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
  IF to_regnamespace('cc_svc') IS NULL THEN RETURN; END IF;

  CREATE TABLE IF NOT EXISTS cc_svc.cc_voicebots (
    id BIGSERIAL PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 1,
    code VARCHAR(64) NOT NULL,
    name VARCHAR(128) NOT NULL,
    agent_id BIGINT NOT NULL DEFAULT 0,
    model_id BIGINT NOT NULL DEFAULT 0,
    collection_id BIGINT NOT NULL DEFAULT 0,
    system_prompt TEXT NOT NULL DEFAULT '',
    greeting TEXT NOT NULL DEFAULT '',
    voice_name VARCHAR(64) NOT NULL DEFAULT '',
    tts_model VARCHAR(64) NOT NULL DEFAULT '',
    asr_provider VARCHAR(32) NOT NULL DEFAULT 'chunked_http',
    enable_tools BOOLEAN NOT NULL DEFAULT TRUE,
    max_turns INTEGER NOT NULL DEFAULT 12,
    silence_timeout_ms INTEGER NOT NULL DEFAULT 1200,
    barge_in_enabled BOOLEAN NOT NULL DEFAULT TRUE,
    handoff_queue_id BIGINT NOT NULL DEFAULT 0,
    handoff_keywords TEXT NOT NULL DEFAULT 'human,agent,operator,representative',
    auto_create_ticket BOOLEAN NOT NULL DEFAULT TRUE,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
  );

  CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_voicebots_tenant_code
    ON cc_svc.cc_voicebots (tenant_id, code);
  CREATE INDEX IF NOT EXISTS idx_cc_voicebots_tenant_enabled
    ON cc_svc.cc_voicebots (tenant_id, enabled, id DESC);

  CREATE TABLE IF NOT EXISTS cc_svc.cc_voicebot_sessions (
    id BIGSERIAL PRIMARY KEY,
    tenant_id BIGINT NOT NULL DEFAULT 1,
    call_id VARCHAR(128) NOT NULL,
    bot_id BIGINT NOT NULL,
    bot_name VARCHAR(128) NOT NULL DEFAULT '',
    agent_id BIGINT NOT NULL DEFAULT 0,
    caller_number VARCHAR(64) NOT NULL DEFAULT '',
    status VARCHAR(32) NOT NULL DEFAULT 'active',
    turn_count INTEGER NOT NULL DEFAULT 0,
    barge_in_count INTEGER NOT NULL DEFAULT 0,
    tool_calls_json TEXT NOT NULL DEFAULT '[]',
    turns_json TEXT NOT NULL DEFAULT '[]',
    summary TEXT NOT NULL DEFAULT '',
    handoff_reason VARCHAR(128) NOT NULL DEFAULT '',
    handoff_queue_id BIGINT NOT NULL DEFAULT 0,
    ticket_id BIGINT NOT NULL DEFAULT 0,
    started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ended_at TIMESTAMPTZ DEFAULT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
  );

  CREATE INDEX IF NOT EXISTS idx_cc_voicebot_sessions_tenant_call
    ON cc_svc.cc_voicebot_sessions (tenant_id, call_id);
  CREATE INDEX IF NOT EXISTS idx_cc_voicebot_sessions_tenant_bot_started
    ON cc_svc.cc_voicebot_sessions (tenant_id, bot_id, started_at DESC);
  CREATE INDEX IF NOT EXISTS idx_cc_voicebot_sessions_tenant_status
    ON cc_svc.cc_voicebot_sessions (tenant_id, status, id DESC);
END $$;
-- +goose StatementEnd

-- +goose Down
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
  IF to_regnamespace('cc_svc') IS NULL THEN RETURN; END IF;

  DROP INDEX IF EXISTS cc_svc.idx_cc_voicebot_sessions_tenant_status;
  DROP INDEX IF EXISTS cc_svc.idx_cc_voicebot_sessions_tenant_bot_started;
  DROP INDEX IF EXISTS cc_svc.idx_cc_voicebot_sessions_tenant_call;
  DROP TABLE IF EXISTS cc_svc.cc_voicebot_sessions;

  DROP INDEX IF EXISTS cc_svc.idx_cc_voicebots_tenant_enabled;
  DROP INDEX IF EXISTS cc_svc.ux_cc_voicebots_tenant_code;
  DROP TABLE IF EXISTS cc_svc.cc_voicebots;
END $$;
-- +goose StatementEnd
