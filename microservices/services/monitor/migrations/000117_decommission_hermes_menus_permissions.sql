-- +goose Up
-- Hermes 模块软下线：仅清理 /hermes/* 菜单与 ai:hermes:* 权限及其关联，
-- 保留 ai_svc.hermes_* 历史业务表数据不动。

DELETE FROM public.menu_permissions
WHERE menu_id IN (
  SELECT id FROM public.menus
  WHERE path = '/hermes' OR path LIKE '/hermes/%' OR path IN ('/ai/hermes', '/profile/hermes')
) OR permission_id IN (
  SELECT id FROM public.permissions WHERE code LIKE 'ai:hermes:%'
);

DELETE FROM public.menus
WHERE path LIKE '/hermes/%' OR path IN ('/ai/hermes', '/profile/hermes');

DELETE FROM public.menus
WHERE path = '/hermes';

DELETE FROM public.role_permissions
WHERE permission_id IN (
  SELECT id FROM public.permissions WHERE code LIKE 'ai:hermes:%'
);

DELETE FROM public.permissions
WHERE code LIKE 'ai:hermes:%';

-- +goose Down
-- 软下线清理迁移为单向收敛：Down 不自动重建已下线菜单与权限，保持幂等可回放（up/down/up）。
SELECT 1;
