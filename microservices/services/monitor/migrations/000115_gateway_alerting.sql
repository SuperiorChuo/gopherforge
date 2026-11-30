-- +goose Up
ALTER TABLE monitor_svc.monitor_alert_rules
    ADD COLUMN target VARCHAR(160) NOT NULL DEFAULT '',
    ADD COLUMN min_requests INTEGER NOT NULL DEFAULT 0,
    DROP CONSTRAINT chk_monitor_alert_rule_metric,
    ADD CONSTRAINT chk_monitor_alert_rule_metric CHECK (metric IN (
        'system.cpu.used_percent', 'system.memory.used_percent', 'system.disk.used_percent',
        'postgres.connections.percent', 'redis.memory.used_bytes', 'redis.clients.connected',
        'pg.slow_queries', 'redis.keys_evicted_per_sec', 'redis.keys_expired_per_sec',
        'system.disk.read_bytes_per_sec', 'system.disk.write_bytes_per_sec',
        'system.net.bytes_recv_per_sec', 'system.net.bytes_sent_per_sec',
        'gateway.service.unavailable', 'gateway.service.error_percent',
        'gateway.service.p99_ms', 'gateway.policy.failed'
    )),
    DROP CONSTRAINT chk_monitor_alert_rule_state,
    ADD CONSTRAINT chk_monitor_alert_rule_state CHECK (state IN ('ok', 'pending', 'firing', 'error', 'no_data')),
    ADD CONSTRAINT chk_monitor_alert_gateway_target CHECK (
        (metric IN ('gateway.service.unavailable', 'gateway.service.error_percent', 'gateway.service.p99_ms') AND target ~ '^[^@[:space:]]+@(docker|swarm)$')
        OR (metric NOT IN ('gateway.service.unavailable', 'gateway.service.error_percent', 'gateway.service.p99_ms') AND target = '')
    ),
    ADD CONSTRAINT chk_monitor_alert_gateway_samples CHECK (
        (metric IN ('gateway.service.error_percent', 'gateway.service.p99_ms') AND min_requests BETWEEN 1 AND 1000000)
        OR (metric NOT IN ('gateway.service.error_percent', 'gateway.service.p99_ms') AND min_requests = 0)
    ),
    ADD CONSTRAINT chk_monitor_alert_gateway_threshold CHECK (
        (metric <> 'gateway.service.error_percent' OR threshold <= 100)
        AND (metric NOT IN ('gateway.service.unavailable', 'gateway.policy.failed') OR threshold = FLOOR(threshold))
        AND (metric NOT LIKE 'gateway.%' OR operator IN ('gt', 'gte'))
    );

ALTER TABLE monitor_svc.monitor_alert_events
    ADD COLUMN target VARCHAR(160) NOT NULL DEFAULT '',
    ADD COLUMN notify_channels TEXT NOT NULL DEFAULT '[]',
    ADD COLUMN delivered_channels TEXT NOT NULL DEFAULT '[]',
    ADD COLUMN notify_attempts INTEGER NOT NULL DEFAULT 0 CHECK (notify_attempts >= 0),
    ADD COLUMN next_notify_at TIMESTAMPTZ,
    ADD COLUMN notify_lease_token VARCHAR(36) NOT NULL DEFAULT '',
    ADD COLUMN notify_lease_until TIMESTAMPTZ;
-- NULL schedules on existing history deliberately prevent upgrade-time replay.
CREATE INDEX idx_monitor_alert_delivery_due ON monitor_svc.monitor_alert_events (next_notify_at, id)
    WHERE notify_status IN ('pending', 'failed') AND next_notify_at IS NOT NULL;
CREATE INDEX idx_monitor_alert_delivery_order ON monitor_svc.monitor_alert_events (rule_id, id)
    WHERE notify_status IN ('pending', 'failed') AND next_notify_at IS NOT NULL;

-- +goose Down
-- 完整产品升级含数据归属变化，不允许以删表/删除权限模拟回滚；应恢复升级前备份。
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Full product upgrade is forward-only; restore the pre-upgrade backup';
END $$;
-- +goose StatementEnd
