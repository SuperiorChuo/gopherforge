-- +goose Up
-- The original foreign key is cleared on rule deletion. Preserve the rule's
-- identity for replay without changing rule_id or guessing already-lost IDs.
ALTER TABLE monitor_svc.monitor_alert_events ADD COLUMN detached_rule_id BIGINT;
-- +goose StatementBegin
CREATE FUNCTION monitor_svc.preserve_gateway_alert_rule_id() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    NEW.detached_rule_id := OLD.rule_id;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER preserve_gateway_alert_rule_id
    BEFORE UPDATE OF rule_id ON monitor_svc.monitor_alert_events
    FOR EACH ROW WHEN (OLD.rule_id IS NOT NULL AND NEW.rule_id IS NULL AND OLD.metric LIKE 'gateway.%')
    EXECUTE FUNCTION monitor_svc.preserve_gateway_alert_rule_id();
CREATE INDEX idx_monitor_alert_replay_order ON monitor_svc.monitor_alert_events
    ((COALESCE(rule_id, detached_rule_id)), id) WHERE metric LIKE 'gateway.%';

-- +goose Down
-- 完整产品升级含数据归属变化，不允许以删表/删除权限模拟回滚；应恢复升级前备份。
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Full product upgrade is forward-only; restore the pre-upgrade backup';
END $$;
-- +goose StatementEnd
