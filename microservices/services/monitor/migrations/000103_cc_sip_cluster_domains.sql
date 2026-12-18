-- +goose Up
-- Create multi-tenant SIP domain isolation and stateless FreeSWITCH cluster node tables in cc_svc.
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
  IF to_regnamespace('cc_svc') IS NULL THEN RETURN; END IF;

  CREATE TABLE IF NOT EXISTS cc_svc.cc_sip_domains (
    id BIGSERIAL PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    domain VARCHAR(128) NOT NULL,
    display_name VARCHAR(128) NOT NULL DEFAULT '',
    max_concurrent_calls INTEGER NOT NULL DEFAULT 50,
    max_registrations INTEGER NOT NULL DEFAULT 100,
    sbc_wss_url VARCHAR(256) NOT NULL DEFAULT '',
    rtp_profile VARCHAR(32) NOT NULL DEFAULT 'rtpengine',
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
  );

  CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_sip_domains_tenant
    ON cc_svc.cc_sip_domains (tenant_id);
  CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_sip_domains_domain
    ON cc_svc.cc_sip_domains (domain);
  CREATE INDEX IF NOT EXISTS idx_cc_sip_domains_tenant_enabled
    ON cc_svc.cc_sip_domains (tenant_id, enabled);

  CREATE TABLE IF NOT EXISTS cc_svc.cc_fs_nodes (
    id BIGSERIAL PRIMARY KEY,
    name VARCHAR(64) NOT NULL,
    esl_host VARCHAR(128) NOT NULL,
    esl_port INTEGER NOT NULL DEFAULT 8021,
    sip_uri VARCHAR(128) NOT NULL DEFAULT '',
    weight INTEGER NOT NULL DEFAULT 100,
    status VARCHAR(24) NOT NULL DEFAULT 'active',
    active_calls INTEGER NOT NULL DEFAULT 0,
    max_calls INTEGER NOT NULL DEFAULT 300,
    region VARCHAR(64) NOT NULL DEFAULT 'default',
    last_heartbeat_at TIMESTAMPTZ DEFAULT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
  );

  CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_fs_nodes_name
    ON cc_svc.cc_fs_nodes (name);
  CREATE INDEX IF NOT EXISTS idx_cc_fs_nodes_status_weight
    ON cc_svc.cc_fs_nodes (status, weight DESC);
END $$;
-- +goose StatementEnd

-- +goose Down
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
  IF to_regnamespace('cc_svc') IS NULL THEN RETURN; END IF;

  DROP INDEX IF EXISTS cc_svc.idx_cc_fs_nodes_status_weight;
  DROP INDEX IF EXISTS cc_svc.ux_cc_fs_nodes_name;
  DROP TABLE IF EXISTS cc_svc.cc_fs_nodes;

  DROP INDEX IF EXISTS cc_svc.idx_cc_sip_domains_tenant_enabled;
  DROP INDEX IF EXISTS cc_svc.ux_cc_sip_domains_domain;
  DROP INDEX IF EXISTS cc_svc.ux_cc_sip_domains_tenant;
  DROP TABLE IF EXISTS cc_svc.cc_sip_domains;
END $$;
-- +goose StatementEnd
