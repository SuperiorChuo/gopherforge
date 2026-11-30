-- +goose Up
-- Platform-wide control-plane records intentionally live in public, outside tenant schemas.
CREATE TABLE public.gateway_revisions (
 id BIGSERIAL PRIMARY KEY,
 policies_json TEXT NOT NULL,
 reason VARCHAR(500) NOT NULL,
 actor_id BIGINT NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 status VARCHAR(16) NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'applied', 'failed')),
 error TEXT NOT NULL DEFAULT ''
);
CREATE TABLE public.gateway_state (
 id INTEGER PRIMARY KEY CHECK (id = 1),
 desired_version BIGINT NOT NULL DEFAULT 0,
 applied_version BIGINT NOT NULL DEFAULT 0,
 status VARCHAR(16) NOT NULL DEFAULT 'applied',
 error TEXT NOT NULL DEFAULT '',
 applied_config TEXT NOT NULL DEFAULT '',
 updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
INSERT INTO public.gateway_state (id) VALUES (1);
INSERT INTO permissions (name, code, type, path, method, parent_id, created_at, updated_at) VALUES
 ('网关监管查看', 'system:gateway:list', 2, '/api/v1/monitor/gateway', 'GET', 0, NOW(), NOW()),
 ('网关策略发布', 'system:gateway:publish', 2, '/api/v1/monitor/gateway/revisions', 'POST', 0, NOW(), NOW())
ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (role_id, permission_id)
 SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
 WHERE r.code = 'super_admin' AND p.code IN ('system:gateway:list', 'system:gateway:publish') ON CONFLICT DO NOTHING;
INSERT INTO menus (name, title, icon, path, component, parent_id, sort, status, hidden, permission, created_at, updated_at)
 SELECT 'monitor-gateway', '网关管理', 'api', '/monitor/gateway', 'monitor/gateway/index', parent.id, 7, 1, 0, 'system:gateway:list', NOW(), NOW()
 FROM menus parent WHERE parent.path = '/monitor' AND parent.parent_id = 0
 AND NOT EXISTS (SELECT 1 FROM menus WHERE path = '/monitor/gateway');
INSERT INTO menu_permissions (menu_id, permission_id)
 SELECT m.id, p.id FROM menus m JOIN permissions p ON p.code = 'system:gateway:list'
 WHERE m.path = '/monitor/gateway' ON CONFLICT DO NOTHING;

-- +goose Down
-- 完整产品升级含数据归属变化，不允许以删表/删除权限模拟回滚；应恢复升级前备份。
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Full product upgrade is forward-only; restore the pre-upgrade backup';
END $$;
-- +goose StatementEnd
