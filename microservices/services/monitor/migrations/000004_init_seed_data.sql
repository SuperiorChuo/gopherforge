-- +goose Up
-- GopherForge v2.0.0 Initial Seed Data (Default Tenant, Admin, RBAC, Menus, Dicts, Error Codes, Gateway)

INSERT INTO public.tenants (id, code, name, status, plan, max_users, created_at, updated_at)
VALUES (1, 'default', '默认租户', 1, 'free', 0, NOW(), NOW())
ON CONFLICT DO NOTHING;

INSERT INTO public.departments (id, tenant_id, name, code, parent_id, leader, sort, status, created_at, updated_at)
VALUES (1, 1, 'Headquarters', 'HQ', 0, 'admin', 1, 1, NOW(), NOW())
ON CONFLICT DO NOTHING;

INSERT INTO public.users (id, tenant_id, username, password, nickname, email, phone, avatar, department_id, must_change_password, password_changed_at, is_platform_admin, status, created_at, updated_at)
VALUES (1, 1, 'admin', '$2a$10$x.kr72XCSvMcgkM0etydcOLlVPxYcjR8bK4sRYdf0VQmMxz8LskBe', '管理员', 'admin@example.com', NULL, '', 1, false, NOW(), true, 1, NOW(), NOW())
ON CONFLICT DO NOTHING;

INSERT INTO public.roles (id, tenant_id, name, code, description, data_scope, created_at, updated_at) VALUES
(1, 1, '超级管理员', 'super_admin', '全部系统权限', 'all', NOW(), NOW()),
(2, 1, '管理员', 'admin', '系统管理员', 'department_and_children', NOW(), NOW()),
(3, 1, '普通用户', 'user', '标准用户权限', 'self', NOW(), NOW())
ON CONFLICT DO NOTHING;

INSERT INTO public.user_roles (user_id, role_id) VALUES (1, 1) ON CONFLICT DO NOTHING;

-- ==================== Permissions ====================

INSERT INTO public.permissions (id, name, code, description, type, path, method, parent_id, created_at, updated_at) VALUES
(1,  '仪表盘', 'dashboard.view', '', 1, '/dashboard', 'GET', 0, NOW(), NOW()),
(2,  '系统管理', 'system', '', 1, '/system', '', 0, NOW(), NOW()),
(3,  '用户列表', 'system:user:list', '', 2, '/api/v1/users', 'GET', 2, NOW(), NOW()),
(4,  '用户详情', 'system:user:detail', '', 2, '/api/v1/users/:id', 'GET', 2, NOW(), NOW()),
(5,  '创建用户', 'system:user:create', '', 2, '/api/v1/users', 'POST', 2, NOW(), NOW()),
(6,  '更新用户', 'system:user:update', '', 2, '/api/v1/users/:id', 'PUT', 2, NOW(), NOW()),
(7,  '删除用户', 'system:user:delete', '', 2, '/api/v1/users/:id', 'DELETE', 2, NOW(), NOW()),
(8,  '角色列表', 'system:role:list', '', 2, '/api/v1/roles', 'GET', 2, NOW(), NOW()),
(9,  '创建角色', 'system:role:create', '', 2, '/api/v1/roles', 'POST', 2, NOW(), NOW()),
(10, '更新角色', 'system:role:update', '', 2, '/api/v1/roles/:id', 'PUT', 2, NOW(), NOW()),
(11, '删除角色', 'system:role:delete', '', 2, '/api/v1/roles/:id', 'DELETE', 2, NOW(), NOW()),
(12, '权限列表', 'system:permission:list', '', 2, '/api/v1/permissions', 'GET', 2, NOW(), NOW()),
(13, '创建权限', 'system:permission:create', '', 2, '/api/v1/permissions', 'POST', 2, NOW(), NOW()),
(14, '更新权限', 'system:permission:update', '', 2, '/api/v1/permissions/:id', 'PUT', 2, NOW(), NOW()),
(15, '删除权限', 'system:permission:delete', '', 2, '/api/v1/permissions/:id', 'DELETE', 2, NOW(), NOW()),
(16, '菜单列表', 'system:menu:list', '', 2, '/api/v1/menus', 'GET', 2, NOW(), NOW()),
(17, '创建菜单', 'system:menu:create', '', 2, '/api/v1/menus', 'POST', 2, NOW(), NOW()),
(18, '更新菜单', 'system:menu:update', '', 2, '/api/v1/menus/:id', 'PUT', 2, NOW(), NOW()),
(19, '删除菜单', 'system:menu:delete', '', 2, '/api/v1/menus/:id', 'DELETE', 2, NOW(), NOW()),
(20, '部门列表', 'system:department:list', '', 2, '/api/v1/departments', 'GET', 2, NOW(), NOW()),
(21, '创建部门', 'system:department:create', '', 2, '/api/v1/departments', 'POST', 2, NOW(), NOW()),
(22, '更新部门', 'system:department:update', '', 2, '/api/v1/departments/:id', 'PUT', 2, NOW(), NOW()),
(23, '删除部门', 'system:department:delete', '', 2, '/api/v1/departments/:id', 'DELETE', 2, NOW(), NOW()),
(24, '操作日志', 'system:log:operation', '', 2, '/api/v1/operation-logs', 'GET', 2, NOW(), NOW()),
(25, '审计日志', 'system:log:audit', '', 2, '/api/v1/logs/audit', 'GET', 2, NOW(), NOW()),
(26, '登录日志', 'system:log:login', '', 2, '/api/v1/login-logs', 'GET', 2, NOW(), NOW()),
(27, '在线用户', 'system:online-user:list', '', 2, '/api/v1/online-users', 'GET', 2, NOW(), NOW()),
(28, '强制下线', 'system:online-user:kick', '', 2, '/api/v1/online-users/:token_id', 'DELETE', 2, NOW(), NOW()),
(29, '通知公告', 'system:notice:list', '', 2, '/api/v1/notices', 'GET', 2, NOW(), NOW()),
(30, '创建公告', 'system:notice:create', '', 2, '/api/v1/notices', 'POST', 2, NOW(), NOW()),
(31, '更新公告', 'system:notice:update', '', 2, '/api/v1/notices/:id', 'PUT', 2, NOW(), NOW()),
(32, '删除公告', 'system:notice:delete', '', 2, '/api/v1/notices/:id', 'DELETE', 2, NOW(), NOW()),
(33, '文件列表', 'system:file:list', '', 2, '/api/v1/files', 'GET', 2, NOW(), NOW()),
(34, '上传文件', 'system:file:upload', '', 2, '/api/v1/files/upload', 'POST', 2, NOW(), NOW()),
(35, '删除文件', 'system:file:delete', '', 2, '/api/v1/files/:id', 'DELETE', 2, NOW(), NOW()),
(36, '字典列表', 'system:dict:list', '', 2, '/api/v1/dict-types', 'GET', 2, NOW(), NOW()),
(37, '创建字典', 'system:dict:create', '', 2, '/api/v1/dict-types', 'POST', 2, NOW(), NOW()),
(38, '更新字典', 'system:dict:update', '', 2, '/api/v1/dict-types/:id', 'PUT', 2, NOW(), NOW()),
(39, '删除字典', 'system:dict:delete', '', 2, '/api/v1/dict-types/:id', 'DELETE', 2, NOW(), NOW()),
(40, '服务器监控', 'system:monitor:server', '', 2, '/api/v1/monitor/server', 'GET', 2, NOW(), NOW()),
(41, '数据库监控', 'system:monitor:mysql', '', 2, '/api/v1/monitor/mysql', 'GET', 2, NOW(), NOW()),
(42, '缓存监控', 'system:monitor:redis', '', 2, '/api/v1/monitor/redis', 'GET', 2, NOW(), NOW()),
(43, '定时任务', 'system:job:list', '', 2, '/api/v1/monitor/jobs', 'GET', 2, NOW(), NOW()),
(44, '创建任务', 'system:job:create', '', 2, '/api/v1/monitor/jobs', 'POST', 2, NOW(), NOW()),
(45, '更新任务', 'system:job:update', '', 2, '/api/v1/monitor/jobs/:id', 'PUT', 2, NOW(), NOW()),
(46, '删除任务', 'system:job:delete', '', 2, '/api/v1/monitor/jobs/:id', 'DELETE', 2, NOW(), NOW()),
(47, '执行任务', 'system:job:run', '', 2, '/api/v1/monitor/jobs/:id/run', 'POST', 2, NOW(), NOW()),
(48, '控制台设置读取', 'settings.read', '', 2, '/api/v1/auth/routes', 'GET', 2, NOW(), NOW()),
(49, '控制台设置写入', 'settings.write', '', 2, '/api/v1/console-routes', 'POST', 2, NOW(), NOW()),
(50, '权限治理读取', 'rbac.read', '', 2, '/api/v1/users', 'GET', 2, NOW(), NOW()),
(51, '权限治理写入', 'rbac.write', '', 2, '/api/v1/users', 'POST', 2, NOW(), NOW()),
(52, '日志读取', 'logs.read', '', 2, '/api/v1/operation-logs', 'GET', 2, NOW(), NOW()),
(53, '系统设置读取', 'system:setting:list', '', 2, '/api/v1/system-settings', 'GET', 2, NOW(), NOW()),
(54, '系统设置写入', 'system:setting:update', '', 2, '/api/v1/system-settings/:key', 'PUT', 2, NOW(), NOW()),
(55, '系统设置删除', 'system:setting:delete', '', 2, '/api/v1/system-settings/:key', 'DELETE', 2, NOW(), NOW()),
(56, '操作日志清理', 'system:log:operation:clear', '', 2, '/api/v1/operation-logs/clear', 'DELETE', 24, NOW(), NOW()),
-- Multi-tenant & Packages
(57, '租户列表', 'system:tenant:list', '', 2, '/api/v1/tenants', 'GET', 2, NOW(), NOW()),
(58, '租户详情', 'system:tenant:detail', '', 2, '/api/v1/tenants/:id', 'GET', 2, NOW(), NOW()),
(59, '创建租户', 'system:tenant:create', '', 2, '/api/v1/tenants', 'POST', 2, NOW(), NOW()),
(60, '更新租户', 'system:tenant:update', '', 2, '/api/v1/tenants/:id', 'PUT', 2, NOW(), NOW()),
(61, '删除租户', 'system:tenant:delete', '', 2, '/api/v1/tenants/:id', 'DELETE', 2, NOW(), NOW()),
(62, '租户套餐查看', 'system:tenant-package:list', '', 2, '/api/v1/tenant-packages', 'GET', 2, NOW(), NOW()),
(63, '租户套餐新建', 'system:tenant-package:create', '', 2, '/api/v1/tenant-packages', 'POST', 2, NOW(), NOW()),
(64, '租户套餐更新', 'system:tenant-package:update', '', 2, '/api/v1/tenant-packages/:id', 'PUT', 2, NOW(), NOW()),
(65, '租户套餐删除', 'system:tenant-package:delete', '', 2, '/api/v1/tenant-packages/:id', 'DELETE', 2, NOW(), NOW()),
-- Posts
(66, '岗位列表', 'system:post:list', '', 2, '/api/v1/posts', 'GET', 2, NOW(), NOW()),
(67, '创建岗位', 'system:post:create', '', 2, '/api/v1/posts', 'POST', 2, NOW(), NOW()),
(68, '更新岗位', 'system:post:update', '', 2, '/api/v1/posts/:id', 'PUT', 2, NOW(), NOW()),
(69, '删除岗位', 'system:post:delete', '', 2, '/api/v1/posts/:id', 'DELETE', 2, NOW(), NOW()),
-- Codegen & Error Codes
(70, '代码生成查看', 'system:codegen:list', '', 2, '/api/v1/codegen/tables', 'GET', 2, NOW(), NOW()),
(71, '代码生成执行', 'system:codegen:generate', '', 2, '/api/v1/codegen/preview', 'POST', 2, NOW(), NOW()),
(72, '代码生成仓库写入', 'system:codegen:write', '', 2, '/api/v1/codegen/write', 'POST', 2, NOW(), NOW()),
(73, '错误码查看', 'system:errcode:list', '', 2, '/api/v1/error-codes', 'GET', 2, NOW(), NOW()),
(74, '错误码新增', 'system:errcode:create', '', 2, '/api/v1/error-codes', 'POST', 2, NOW(), NOW()),
(75, '错误码修改', 'system:errcode:update', '', 2, '/api/v1/error-codes/:id', 'PUT', 2, NOW(), NOW()),
(76, '错误码删除', 'system:errcode:delete', '', 2, '/api/v1/error-codes/:id', 'DELETE', 2, NOW(), NOW()),
-- SMS
(77, '短信渠道查看', 'system:sms-channel:list', '', 2, '/api/v1/sms/channels', 'GET', 2, NOW(), NOW()),
(78, '短信渠道新建', 'system:sms-channel:create', '', 2, '/api/v1/sms/channels', 'POST', 2, NOW(), NOW()),
(79, '短信渠道更新', 'system:sms-channel:update', '', 2, '/api/v1/sms/channels/:id', 'PUT', 2, NOW(), NOW()),
(80, '短信渠道删除', 'system:sms-channel:delete', '', 2, '/api/v1/sms/channels/:id', 'DELETE', 2, NOW(), NOW()),
(81, '短信模板查看', 'system:sms-template:list', '', 2, '/api/v1/sms/templates', 'GET', 2, NOW(), NOW()),
(82, '短信模板新建', 'system:sms-template:create', '', 2, '/api/v1/sms/templates', 'POST', 2, NOW(), NOW()),
(83, '短信模板更新', 'system:sms-template:update', '', 2, '/api/v1/sms/templates/:id', 'PUT', 2, NOW(), NOW()),
(84, '短信模板删除', 'system:sms-template:delete', '', 2, '/api/v1/sms/templates/:id', 'DELETE', 2, NOW(), NOW()),
(85, '短信日志查看', 'system:sms-log:list', '', 2, '/api/v1/sms/logs', 'GET', 2, NOW(), NOW()),
(86, '短信发送', 'system:sms:send', '', 2, '/api/v1/sms/send', 'POST', 2, NOW(), NOW()),
-- OAuth2 Server
(87, 'OAuth2 应用查看', 'system:oauth2-client:list', '', 2, '/api/v1/oauth2/clients', 'GET', 2, NOW(), NOW()),
(88, 'OAuth2 应用新建', 'system:oauth2-client:create', '', 2, '/api/v1/oauth2/clients', 'POST', 2, NOW(), NOW()),
(89, 'OAuth2 应用更新', 'system:oauth2-client:update', '', 2, '/api/v1/oauth2/clients/:id', 'PUT', 2, NOW(), NOW()),
(90, 'OAuth2 应用删除', 'system:oauth2-client:delete', '', 2, '/api/v1/oauth2/clients/:id', 'DELETE', 2, NOW(), NOW()),
(91, 'OAuth2 重置密钥', 'system:oauth2-client:reset-secret', '', 2, '/api/v1/oauth2/clients/:id/reset-secret', 'POST', 2, NOW(), NOW()),
(92, 'OAuth2 令牌查看', 'system:oauth2-token:list', '', 2, '/api/v1/oauth2/tokens', 'GET', 2, NOW(), NOW()),
(93, 'OAuth2 令牌吊销', 'system:oauth2-token:delete', '', 2, '/api/v1/oauth2/tokens/:id', 'DELETE', 2, NOW(), NOW()),
-- Alerts, Gateway, Security, Edge TLS, Webhooks, Diagnostics
(94,  '告警规则查看', 'system:alert:list', '', 2, '/api/v1/monitor/alert-rules', 'GET', 2, NOW(), NOW()),
(95,  '告警规则创建', 'system:alert:create', '', 2, '/api/v1/monitor/alert-rules', 'POST', 2, NOW(), NOW()),
(96,  '告警规则更新', 'system:alert:update', '', 2, '/api/v1/monitor/alert-rules', 'PUT', 2, NOW(), NOW()),
(97,  '告警规则删除', 'system:alert:delete', '', 2, '/api/v1/monitor/alert-rules', 'DELETE', 2, NOW(), NOW()),
(98,  '告警规则评估', 'system:alert:evaluate', '', 2, '/api/v1/monitor/alert-rules', 'POST', 2, NOW(), NOW()),
(99,  '网关监管查看', 'system:gateway:list', '', 2, '/api/v1/monitor/gateway', 'GET', 2, NOW(), NOW()),
(100, '网关策略发布', 'system:gateway:publish', '', 2, '/api/v1/monitor/gateway/revisions', 'POST', 2, NOW(), NOW()),
(101, '安全事件查看', 'system:security:list', '', 2, '/api/v1/security-events', 'GET', 2, NOW(), NOW()),
(102, '登录安全读取', 'system:login-security:list', '', 2, '/api/v1/login-security/blocked-ips', 'GET', 2, NOW(), NOW()),
(103, '登录安全管理', 'system:login-security:manage', '', 2, '/api/v1/login-risk-events/:id/process', 'POST', 2, NOW(), NOW()),
(104, '边缘证书查看', 'system:edge-cert:list', '', 2, '/api/v1/edge-certs', 'GET', 2, NOW(), NOW()),
(105, '边缘证书申请', 'system:edge-cert:issue', '', 2, '/api/v1/edge-certs', 'POST', 2, NOW(), NOW()),
(106, '边缘证书删除', 'system:edge-cert:delete', '', 2, '/api/v1/edge-certs/:id', 'DELETE', 2, NOW(), NOW()),
(107, '边缘证书私钥导出', 'system:edge-cert:export', '', 2, '/api/v1/edge-certs/:id/export', 'POST', 2, NOW(), NOW()),
(108, '权限诊断', 'system:permission:diagnose', '查看用户角色、权限、套餐与数据范围诊断链', 3, '/api/v1/permissions/diagnose', 'POST', 12, NOW(), NOW()),
(109, 'Webhook 订阅查看', 'system:webhook:list', '查看开放平台 Webhook 订阅与投递记录', 3, '/api/v1/webhooks', 'GET', 2, NOW(), NOW()),
(110, 'Webhook 订阅新建', 'system:webhook:create', '创建开放平台 Webhook 订阅', 3, '/api/v1/webhooks', 'POST', 2, NOW(), NOW()),
(111, 'Webhook 订阅更新', 'system:webhook:update', '更新或启停开放平台 Webhook 订阅', 3, '/api/v1/webhooks/:id', 'PUT', 2, NOW(), NOW()),
(112, 'Webhook 订阅删除', 'system:webhook:delete', '删除开放平台 Webhook 订阅', 3, '/api/v1/webhooks/:id', 'DELETE', 2, NOW(), NOW()),
(113, 'Webhook 密钥重置', 'system:webhook:reset-secret', '重置 Webhook HMAC 签名密钥', 3, '/api/v1/webhooks/:id/reset-secret', 'POST', 2, NOW(), NOW()),
-- Notify
(114, '通知模板查看', 'notify:template:read', '', 2, '/api/v1/notify/templates', 'GET', 0, NOW(), NOW()),
(115, '通知模板操作', 'notify:template:write', '', 2, '/api/v1/notify/templates', '*', 0, NOW(), NOW()),
-- AI Agent Infra
(116, 'AI 模型查看', 'ai:model:list', '', 2, '/api/v1/ai/models', 'GET', 0, NOW(), NOW()),
(117, 'AI 模型新建', 'ai:model:create', '', 2, '/api/v1/ai/models', 'POST', 0, NOW(), NOW()),
(118, 'AI 模型修改', 'ai:model:update', '', 2, '/api/v1/ai/models/:id', 'PUT', 0, NOW(), NOW()),
(119, 'AI 模型删除', 'ai:model:delete', '', 2, '/api/v1/ai/models/:id', 'DELETE', 0, NOW(), NOW()),
(120, 'AI 用量查看', 'ai:usage:list', '', 2, '/api/v1/ai/usage', 'GET', 0, NOW(), NOW()),
(121, 'AI 配额查看', 'ai:quota:list', '', 2, '/api/v1/ai/quotas', 'GET', 0, NOW(), NOW()),
(122, 'AI 配额修改', 'ai:quota:update', '', 2, '/api/v1/ai/quotas', 'POST', 0, NOW(), NOW()),
(123, 'AI 配额删除', 'ai:quota:delete', '', 2, '/api/v1/ai/quotas/:id', 'DELETE', 0, NOW(), NOW()),
(124, '知识库管理', 'ai:kb:write', '', 2, '/api/v1/ai/kb/documents', 'POST', 0, NOW(), NOW()),
(125, 'Agent 查看', 'ai:agent:list', '', 2, '/api/v1/ai/agent-kernel/*', 'GET', 0, NOW(), NOW()),
(126, 'Agent 管理', 'ai:agent:write', '', 2, '/api/v1/ai/agent-kernel/agents/*', 'POST,PATCH', 0, NOW(), NOW()),
(127, 'Agent 运行', 'ai:agent:run', '', 2, '/api/v1/ai/agent-kernel/runs/*', 'POST', 0, NOW(), NOW()),
-- BPM Workflow Engine
(128, '流程定义查看', 'bpm:definition:list', '', 2, '/api/v1/bpm/definitions', 'GET', 2, NOW(), NOW()),
(129, '流程定义新建', 'bpm:definition:create', '', 2, '/api/v1/bpm/definitions', 'POST', 2, NOW(), NOW()),
(130, '流程定义编辑', 'bpm:definition:update', '', 2, '/api/v1/bpm/definitions/:id', 'PUT', 2, NOW(), NOW()),
(131, '流程定义发布', 'bpm:definition:publish', '', 2, '/api/v1/bpm/definitions/:id/publish', 'POST', 2, NOW(), NOW()),
-- FreeSWITCH Telephony (CC), IM & Ticket
(132, '呼叫中心查看', 'cc:read', '', 2, '/api/v1/cc', 'GET', 0, NOW(), NOW()),
(133, '呼叫中心操作', 'cc:write', '', 2, '/api/v1/cc', '*', 0, NOW(), NOW()),
(134, '智能客服坐席访问', 'im:agent:access', '', 2, '/api/v1/im/agent', '*', 0, NOW(), NOW()),
(135, '智能客服后台管理', 'im:admin:manage', '', 2, '/api/v1/im/admin', '*', 0, NOW(), NOW()),
(136, '工单查看', 'ticket:read', '', 2, '/api/v1/ticket', 'GET', 0, NOW(), NOW()),
(137, '工单操作', 'ticket:write', '', 2, '/api/v1/ticket', '*', 0, NOW(), NOW())
ON CONFLICT DO NOTHING;

INSERT INTO public.role_permissions (role_id, permission_id)
SELECT 1, id FROM public.permissions
ON CONFLICT DO NOTHING;

INSERT INTO public.role_permissions (role_id, permission_id)
SELECT 2, id FROM public.permissions
WHERE code IN (
  'dashboard.view', 'system:user:list', 'system:role:list', 'system:permission:list',
  'system:menu:list', 'system:department:list', 'system:log:operation', 'system:log:login',
  'system:file:list', 'system:dict:list', 'system:notice:list', 'system:online-user:list',
  'system:monitor:server', 'system:monitor:mysql', 'system:monitor:redis', 'system:job:list',
  'system:setting:list', 'system:login-security:list',
  'settings.read', 'rbac.read', 'logs.read'
)
ON CONFLICT DO NOTHING;

-- ==================== Menus ====================

INSERT INTO public.menus (id, name, title, icon, path, component, parent_id, sort, status, hidden, permission, created_at, updated_at) VALUES
(1,   'dashboard', '仪表盘', 'dashboard', '/dashboard', 'Layout', 0, 0, 1, 0, '', NOW(), NOW()),
(2,   'dashboard-index', '系统概览', 'dashboard', '/dashboard/index', 'dashboard/index', 1, 1, 1, 0, 'dashboard.view', NOW(), NOW()),
-- System Management
(10,  'system', '系统管理', 'setting', '/system', 'Layout', 0, 1, 1, 0, '', NOW(), NOW()),
(11,  'user', '用户管理', 'user', '/system/user', 'system/user/index', 10, 1, 1, 0, 'system:user:list', NOW(), NOW()),
(12,  'role', '角色管理', 'user-safety', '/system/role', 'system/role/index', 10, 2, 1, 0, 'system:role:list', NOW(), NOW()),
(13,  'permission', '权限管理', 'secured', '/system/permission', 'system/permission/index', 10, 3, 1, 0, 'system:permission:list', NOW(), NOW()),
(14,  'menu', '菜单管理', 'menu', '/system/menu', 'system/menu/index', 10, 4, 1, 0, 'system:menu:list', NOW(), NOW()),
(15,  'department', '部门管理', 'root-list', '/system/department', 'system/department/index', 10, 5, 1, 0, 'system:department:list', NOW(), NOW()),
(121, 'posts', '岗位管理', 'idcard', '/system/post', 'system/posts/index', 10, 6, 1, 0, 'system:post:list', NOW(), NOW()),
(138, 'tenant', '租户管理', 'CloudServerOutlined', '/system/tenant', 'system/tenant', 10, 7, 1, 0, 'system:tenant:list', NOW(), NOW()),
(126, 'tenant-packages', '租户套餐', 'appstore', '/system/tenant-packages', 'system/tenant-packages/index', 10, 8, 1, 0, 'system:tenant-package:list', NOW(), NOW()),
(22,  'setting', '系统设置', 'setting', '/system/setting', 'system/setting/index', 10, 9, 1, 0, 'system:setting:list', NOW(), NOW()),
(139, 'edge-certs', '边缘证书', 'safety-certificate', '/system/edge-certs', 'system/edge-certs/index', 10, 10, 1, 0, 'system:edge-cert:list', NOW(), NOW()),
-- Message Center
(135, 'msg-center', '消息中心', 'notification', '/msg', 'Layout', 0, 2, 1, 0, '', NOW(), NOW()),
(18,  'notice', '通知公告', 'notification', '/system/notice', 'system/notice/index', 135, 1, 1, 0, 'system:notice:list', NOW(), NOW()),
(115, 'inbox', '我的站内信', 'mail', '/system/inbox', 'system/inbox/index', 135, 2, 1, 0, '', NOW(), NOW()),
(112, 'notify-templates', '通知模板', 'mail', '/system/notify-templates', 'system/notify-templates/index', 135, 3, 1, 0, 'notify:template:read', NOW(), NOW()),
(119, 'sms', '短信管理', 'message', '/system/sms', 'system/sms/index', 135, 4, 1, 0, 'system:sms-channel:list', NOW(), NOW()),
-- Logs & Security
(134, 'log-audit', '日志审计', 'file-text', '/logs', 'Layout', 0, 3, 1, 0, '', NOW(), NOW()),
(20,  'operation-log', '操作日志', 'time', '/system/operation-log', 'system/operation-log/index', 134, 1, 1, 0, 'system:log:operation', NOW(), NOW()),
(21,  'login-log', '登录日志', 'time', '/system/login-log', 'system/login-log/index', 134, 2, 1, 0, 'system:log:login', NOW(), NOW()),
(23,  'audit-log', '审计日志', 'secured', '/system/audit-log', 'system/audit-log/index', 134, 3, 1, 0, 'system:log:audit', NOW(), NOW()),
(19,  'online-user', '在线用户', 'user-list', '/system/online-user', 'system/online-user/index', 134, 4, 1, 0, 'system:online-user:list', NOW(), NOW()),
(140, 'security-events', '安全事件', 'safety', '/system/security-events', 'system/security-events/index', 134, 5, 1, 0, 'system:security:list', NOW(), NOW()),
(141, 'login-security', '登录安全', 'lock', '/system/login-security', 'system/login-security/index', 134, 6, 1, 0, 'system:login-security:list', NOW(), NOW()),
-- System Tools
(136, 'sys-tools', '系统工具', 'tool', '/tools', 'Layout', 0, 4, 1, 0, '', NOW(), NOW()),
(118, 'codegen', '代码生成', 'code', '/system/codegen', 'system/codegen/index', 136, 1, 1, 0, 'system:codegen:list', NOW(), NOW()),
(17,  'dict', '字典管理', 'data-base', '/system/dict', 'system/dict/index', 136, 2, 1, 0, 'system:dict:list', NOW(), NOW()),
(16,  'file', '文件管理', 'file', '/system/file', 'system/file/index', 136, 3, 1, 0, 'system:file:list', NOW(), NOW()),
(120, 'errcodes', '错误码管理', 'warning', '/system/errcodes', 'system/errcodes/index', 136, 4, 1, 0, 'system:errcode:list', NOW(), NOW()),
(142, 'OAuth2App', 'OAuth2 应用', 'ApiOutlined', '/system/oauth2', 'system/oauth2', 136, 5, 1, 0, 'system:oauth2-client:list', NOW(), NOW()),
(143, 'webhooks', 'Webhook 订阅', 'api', '/system/webhooks', 'system/webhooks/index', 136, 6, 1, 0, 'system:webhook:list', NOW(), NOW()),
-- Monitor
(30,  'monitor', '系统监控', 'chart-analytics', '/monitor', 'Layout', 0, 5, 1, 0, '', NOW(), NOW()),
(31,  'monitor-job', '任务中心', 'time', '/monitor/job', 'monitor/job/index', 30, 1, 1, 0, 'system:job:list', NOW(), NOW()),
(32,  'monitor-server', '服务器监控', 'server', '/monitor/server', 'monitor/server/index', 30, 2, 1, 0, 'system:monitor:server', NOW(), NOW()),
(33,  'monitor-mysql', '数据库监控', 'data-base', '/monitor/mysql', 'monitor/mysql/index', 30, 3, 1, 0, 'system:monitor:mysql', NOW(), NOW()),
(34,  'monitor-redis', '缓存监控', 'data', '/monitor/redis', 'monitor/redis/index', 30, 4, 1, 0, 'system:monitor:redis', NOW(), NOW()),
(110, 'monitor-grafana', '实时看板', 'dashboard', '/monitor/grafana', 'monitor/grafana/index', 30, 5, 1, 0, '', NOW(), NOW()),
(144, 'monitor-alerts', '告警规则', 'alert', '/monitor/alerts', 'monitor/alerts/index', 30, 6, 1, 0, 'system:alert:list', NOW(), NOW()),
(145, 'monitor-gateway', '网关管理', 'api', '/monitor/gateway', 'monitor/gateway/index', 30, 7, 1, 0, 'system:gateway:list', NOW(), NOW()),
-- AI Agent Infra
(50,  'ai', 'AI 智能', 'robot', '/ai', 'Layout', 0, 6, 1, 0, '', NOW(), NOW()),
(51,  'ai-assistant', 'AI 助手', 'robot', '/ai/assistant', 'ai/assistant/index', 50, 1, 1, 0, '', NOW(), NOW()),
(52,  'ai-knowledge', 'AI 知识库', 'book', '/ai/knowledge', 'ai/knowledge/index', 50, 2, 1, 0, '', NOW(), NOW()),
(131, 'ai-models', 'AI 模型配置', 'control', '/system/ai-models', 'system/ai-models/index', 50, 3, 1, 0, 'ai:model:list', NOW(), NOW()),
(132, 'ai-usage', 'AI 用量报表', 'chart', '/system/ai-usage', 'system/ai-usage/index', 50, 4, 1, 0, 'ai:usage:list', NOW(), NOW()),
(133, 'ai-quotas', 'AI 配额管理', 'fund', '/system/ai-quotas', 'system/ai-quotas/index', 50, 5, 1, 0, 'ai:quota:list', NOW(), NOW()),
(146, 'ai-agents', 'Agent 管理', 'robot', '/ai/agents', 'ai/agents/index', 50, 6, 1, 0, 'ai:agent:list', NOW(), NOW()),
-- IM & Ticket
(60,  'im', '智能客服', 'message', '/im', 'Layout', 0, 7, 1, 0, '', NOW(), NOW()),
(61,  'im-desk', '坐席工作台', 'message', '/im/desk', 'im/desk/index', 60, 1, 1, 0, 'im:agent:access', NOW(), NOW()),
(62,  'im-sites', '埋码站点', 'global', '/im/sites', 'im/sites/index', 60, 2, 1, 0, 'im:admin:manage', NOW(), NOW()),
(63,  'im-skills', '技能组', 'team', '/im/skills', 'im/skills/index', 60, 3, 1, 0, 'im:admin:manage', NOW(), NOW()),
(64,  'im-stats', '客服统计', 'data', '/im/stats', 'im/stats/index', 60, 4, 1, 0, 'im:agent:access', NOW(), NOW()),
(113, 'ticket', '工单中心', 'file-list', '/ticket', 'ticket/index', 60, 5, 1, 0, 'ticket:read', NOW(), NOW()),
(114, 'im-kb-misses', '待补充知识', 'book', '/im/kb-misses', 'im/kb-misses/index', 60, 6, 1, 0, 'im:agent:access', NOW(), NOW()),
(116, 'im-low-ratings', '低分会话', 'star', '/im/low-ratings', 'im/low-ratings/index', 60, 7, 1, 0, 'im:agent:access', NOW(), NOW()),
(117, 'im-sensitive', '敏感词', 'safety', '/im/sensitive', 'im/sensitive/index', 60, 8, 1, 0, 'im:admin:manage', NOW(), NOW()),
-- FreeSWITCH Telephony (CC)
(70,  'cc', '呼叫中心', 'phone', '/cc', 'Layout', 0, 8, 1, 0, '', NOW(), NOW()),
(200, 'cc-group-work', '工作台', 'desktop', '/cc/work', 'Layout', 70, 0, 1, 0, '', NOW(), NOW()),
(111, 'cc-workbench', '坐席工作台', 'desktop', '/cc/workbench', 'cc/workbench/index', 200, 0, 1, 0, 'cc:read', NOW(), NOW()),
(72,  'cc-console', '呼叫控制台', 'control', '/cc/console', 'cc/console/index', 200, 1, 1, 0, 'cc:read', NOW(), NOW()),
(99,  'cc-monitor', '话务监控', 'radar', '/cc/monitor', 'cc/monitor/index', 200, 2, 1, 0, 'cc:read', NOW(), NOW()),
(201, 'cc-group-calls', '通话', 'phone', '/cc/calls-grp', 'Layout', 70, 1, 1, 0, '', NOW(), NOW()),
(71,  'cc-calls', '呼叫话单', 'phone', '/cc/calls', 'cc/calls/index', 201, 0, 1, 0, 'cc:read', NOW(), NOW()),
(74,  'cc-recordings', '通话录音', 'sound', '/cc/recordings', 'cc/recordings/index', 201, 1, 1, 0, 'cc:read', NOW(), NOW()),
(106, 'cc-voicemail', '语音留言', 'mail', '/cc/voicemail', 'cc/voicemail/index', 201, 2, 1, 0, 'cc:read', NOW(), NOW()),
(79,  'cc-blacklist', '呼叫风控', 'stop', '/cc/blacklist', 'cc/blacklist/index', 201, 3, 1, 0, 'cc:read', NOW(), NOW()),
(205, 'cc-voice', '语音通知', 'audio', '/cc/voice', 'cc/voice/index', 201, 4, 1, 0, 'cc:read', NOW(), NOW()),
(202, 'cc-group-routing', '呼叫路由', 'fork', '/cc/routing', 'Layout', 70, 2, 1, 0, '', NOW(), NOW()),
(77,  'cc-queues', '呼叫队列', 'queue', '/cc/queues', 'cc/queues/index', 202, 0, 1, 0, 'cc:read', NOW(), NOW()),
(76,  'cc-ivr', 'IVR 导航', 'fork', '/cc/ivr', 'cc/ivr/index', 202, 1, 1, 0, 'cc:read', NOW(), NOW()),
(101, 'cc-time-routes', '时间路由', 'clock', '/cc/timeroutes', 'cc/timeroutes/index', 202, 2, 1, 0, 'cc:read', NOW(), NOW()),
(102, 'cc-ring-groups', '响铃组', 'bell', '/cc/ringgroups', 'cc/ringgroups/index', 202, 3, 1, 0, 'cc:read', NOW(), NOW()),
(98,  'cc-conference', '会议室', 'video', '/cc/conference', 'cc/conference/index', 202, 4, 1, 0, 'cc:read', NOW(), NOW()),
(203, 'cc-group-lines', '线路与资源', 'gateway', '/cc/lines', 'Layout', 70, 3, 1, 0, '', NOW(), NOW()),
(75,  'cc-trunks', 'SIP 线路', 'gateway', '/cc/trunks', 'cc/trunks/index', 203, 0, 1, 0, 'cc:read', NOW(), NOW()),
(73,  'cc-extensions', '分机管理', 'team', '/cc/extensions', 'cc/extensions/index', 203, 1, 1, 0, 'cc:read', NOW(), NOW()),
(78,  'cc-moh', '排队音乐', 'music', '/cc/moh', 'cc/moh/index', 203, 2, 1, 0, 'cc:read', NOW(), NOW()),
(97,  'cc-prompts', '提示音库', 'audio', '/cc/prompts', 'cc/prompts/index', 203, 3, 1, 0, 'cc:read', NOW(), NOW()),
(204, 'cc-group-qa', '质检报表', 'chart', '/cc/qa', 'Layout', 70, 4, 1, 0, '', NOW(), NOW()),
(105, 'cc-qc', '质检中心', 'safety', '/cc/qc', 'cc/qc/index', 204, 0, 1, 0, 'cc:read', NOW(), NOW()),
(103, 'cc-reports', '呼叫报表', 'chart', '/cc/reports', 'cc/reports/index', 204, 1, 1, 0, 'cc:read', NOW(), NOW()),
(104, 'cc-billing', '计费管理', 'money', '/cc/billing', 'cc/billing/index', 204, 2, 1, 0, 'cc:read', NOW(), NOW()),
-- BPM Workflow Engine
(122, 'bpm', '审批中心', 'audit', '/bpm', 'Layout', 0, 9, 1, 0, '', NOW(), NOW()),
(130, 'bpm-start', '发起申请', 'form', '/bpm/start', 'bpm/start/index', 122, 0, 1, 0, '', NOW(), NOW()),
(123, 'bpm-tasks', '待办中心', 'check', '/bpm/tasks', 'bpm/tasks/index', 122, 1, 1, 0, '', NOW(), NOW()),
(124, 'bpm-instances', '我发起的', 'send', '/bpm/instances', 'bpm/instances/index', 122, 2, 1, 0, '', NOW(), NOW()),
(125, 'bpm-definitions', '流程定义', 'fork', '/bpm/definitions', 'bpm/definitions/index', 122, 3, 1, 0, 'bpm:definition:list', NOW(), NOW()),
-- Profile (hidden)
(40,  'profile', '个人中心', 'user-circle', '/profile', 'Layout', 0, 99, 1, 1, '', NOW(), NOW()),
(41,  'profile-index', '个人中心', 'user', '/profile/index', 'profile/index', 40, 1, 1, 0, '', NOW(), NOW())
ON CONFLICT DO NOTHING;

INSERT INTO public.menu_permissions (menu_id, permission_id)
SELECT m.id, p.id
FROM public.menus m
JOIN public.permissions p ON p.code = m.permission
WHERE m.permission <> ''
ON CONFLICT DO NOTHING;

-- ==================== Dicts, Notices, Console Routes, Error Codes & Gateway State ====================

INSERT INTO public.dict_types (id, name, code, description, status, created_at, updated_at) VALUES
(1, '用户状态', 'user_status', '常用用户状态值', 1, NOW(), NOW()),
(2, '公告类型', 'notice_type', '通知公告类型值', 1, NOW(), NOW())
ON CONFLICT DO NOTHING;

INSERT INTO public.dict_items (dict_type_id, label, value, sort, status, remark, created_at, updated_at) VALUES
(1, '启用', '1', 1, 1, '', NOW(), NOW()),
(1, '禁用', '0', 2, 1, '', NOW(), NOW()),
(2, '通知', '1', 1, 1, '', NOW(), NOW()),
(2, '公告', '2', 2, 1, '', NOW(), NOW())
ON CONFLICT DO NOTHING;

INSERT INTO public.notices (id, tenant_id, title, content, type, status, creator_id, creator, created_at, updated_at) VALUES
(1, 1, '欢迎使用', 'GopherForge v2.0 后台管理系统数据库已准备就绪。', 1, 1, 1, 'admin', NOW(), NOW())
ON CONFLICT DO NOTHING;

INSERT INTO public.console_routes (route_key, path, name, component_key, sort_order, enabled, permissions_json, roles_json, meta_json, created_at, updated_at) VALUES
('dashboard',        '/dashboard',        'Dashboard',       'DashboardPage',      100, true, '["dashboard.view"]',          '[]', '{"title":"仪表盘","navTitle":"仪表盘","groupId":"monitor","icon":"SettingIcon","permissions":["dashboard.view"],"seedVersion":6}', NOW(), NOW()),
('rbac-users',       '/rbac/users',       'RbacUsers',       'RbacGovernancePage', 210, true, '["rbac.read","logs.read"]',   '[]', '{"title":"用户管理","navTitle":"用户管理","groupId":"rbac","icon":"SettingIcon","permissions":["rbac.read","logs.read"],"seedVersion":6}', NOW(), NOW()),
('rbac-roles',       '/rbac/roles',       'RbacRoles',       'RbacGovernancePage', 220, true, '["rbac.read","logs.read"]',   '[]', '{"title":"角色管理","navTitle":"角色管理","groupId":"rbac","icon":"SettingIcon","permissions":["rbac.read","logs.read"],"seedVersion":6}', NOW(), NOW()),
('rbac-policies',    '/rbac/policies',    'RbacPolicies',    'RbacGovernancePage', 230, true, '["rbac.read","logs.read"]',   '[]', '{"title":"权限管理","navTitle":"权限管理","groupId":"rbac","icon":"SettingIcon","permissions":["rbac.read","logs.read"],"seedVersion":6}', NOW(), NOW()),
('rbac-departments', '/rbac/departments', 'RbacDepartments', 'RbacGovernancePage', 240, true, '["rbac.read","logs.read"]',   '[]', '{"title":"部门管理","navTitle":"部门管理","groupId":"rbac","icon":"SettingIcon","permissions":["rbac.read","logs.read"],"seedVersion":6}', NOW(), NOW()),
('audit',            '/audit',            'Audit',           'AuditPage',          270, true, '["logs.read"]',               '[]', '{"title":"审计日志","navTitle":"审计日志","groupId":"security","icon":"SettingIcon","permissions":["logs.read"],"seedVersion":6}', NOW(), NOW()),
('security-logins',  '/security/logins',  'SecurityLogins',  'SecurityLoginsPage', 280, true, '["logs.read"]',               '[]', '{"title":"登录日志","navTitle":"登录日志","groupId":"security","icon":"SettingIcon","permissions":["logs.read"],"seedVersion":6}', NOW(), NOW()),
('settings-routes',  '/settings/routes',  'ConsoleRoutes',   'ConsoleRoutesPage',  315, true, '["settings.write"]',          '[]', '{"title":"路由设置","navTitle":"路由设置","groupId":"settings","icon":"SettingIcon","permissions":["settings.write"],"seedVersion":6}', NOW(), NOW())
ON CONFLICT DO NOTHING;

INSERT INTO public.error_codes (code, message, memo, scope, status, created_at, updated_at) VALUES
('BAD_REQUEST', '请求参数有误，请检查后重试', '默认: bad request（通用参数校验失败）', 'global', 1, NOW(), NOW()),
('UNAUTHORIZED', '登录状态已失效，请重新登录', '默认: unauthorized（认证失败/令牌失效）', 'global', 1, NOW(), NOW()),
('FORBIDDEN', '权限不足，无法执行该操作', '默认: insufficient permissions（权限中间件拒绝）', 'global', 1, NOW(), NOW()),
('NOT_FOUND', '请求的资源不存在', '默认: not found（通用 404）', 'global', 1, NOW(), NOW()),
('INTERNAL_SERVER_ERROR', '系统繁忙，请稍后重试', '默认: internal server error（通用 500）', 'global', 1, NOW(), NOW()),
('DICT_TYPE_CODE_ALREADY_EXISTS', '字典编码已存在', '默认: dict type code already exists（system 字典模块）', 'system', 1, NOW(), NOW()),
('DICT_TYPE_NOT_FOUND', '字典类型不存在', '默认: dict type not found（system 字典模块）', 'system', 1, NOW(), NOW()),
('DICT_ITEM_NOT_FOUND', '字典项不存在', '默认: dict item not found（system 字典模块）', 'system', 1, NOW(), NOW()),
('NOTICE_NOT_FOUND', '公告不存在或已下线', '默认: notice not found（system 公告模块）', 'system', 1, NOW(), NOW()),
('MENU_NOT_FOUND', '菜单不存在', '默认: menu not found（system 菜单模块）', 'system', 1, NOW(), NOW())
ON CONFLICT (code) DO NOTHING;

INSERT INTO public.gateway_state (id) VALUES (1) ON CONFLICT DO NOTHING;

-- Realign identity sequences after explicit-ID seed inserts.
SELECT setval(pg_get_serial_sequence('public.tenants',     'id'), (SELECT COALESCE(MAX(id), 1) FROM public.tenants));
SELECT setval(pg_get_serial_sequence('public.departments', 'id'), (SELECT COALESCE(MAX(id), 1) FROM public.departments));
SELECT setval(pg_get_serial_sequence('public.users',       'id'), (SELECT COALESCE(MAX(id), 1) FROM public.users));
SELECT setval(pg_get_serial_sequence('public.roles',       'id'), (SELECT COALESCE(MAX(id), 1) FROM public.roles));
SELECT setval(pg_get_serial_sequence('public.permissions', 'id'), (SELECT COALESCE(MAX(id), 1) FROM public.permissions));
SELECT setval(pg_get_serial_sequence('public.menus',       'id'), (SELECT COALESCE(MAX(id), 1) FROM public.menus));
SELECT setval(pg_get_serial_sequence('public.dict_types',  'id'), (SELECT COALESCE(MAX(id), 1) FROM public.dict_types));
SELECT setval(pg_get_serial_sequence('public.notices',     'id'), (SELECT COALESCE(MAX(id), 1) FROM public.notices));

-- +goose Down
DELETE FROM public.gateway_state WHERE id = 1;
DELETE FROM public.error_codes WHERE code IN (
  'BAD_REQUEST','UNAUTHORIZED','FORBIDDEN','NOT_FOUND','INTERNAL_SERVER_ERROR',
  'DICT_TYPE_CODE_ALREADY_EXISTS','DICT_TYPE_NOT_FOUND','DICT_ITEM_NOT_FOUND',
  'NOTICE_NOT_FOUND','MENU_NOT_FOUND'
);
DELETE FROM public.console_routes WHERE route_key IN (
  'dashboard','rbac-users','rbac-roles','rbac-policies','rbac-departments',
  'audit','security-logins','settings-routes'
);
DELETE FROM public.notices WHERE id = 1;
DELETE FROM public.dict_items WHERE dict_type_id IN (1, 2);
DELETE FROM public.dict_types WHERE id IN (1, 2);
DELETE FROM public.menu_permissions;
DELETE FROM public.menus WHERE id <= 205;
DELETE FROM public.role_permissions WHERE role_id IN (1, 2);
DELETE FROM public.permissions WHERE id <= 137;
DELETE FROM public.user_roles WHERE user_id = 1 AND role_id = 1;
DELETE FROM public.roles WHERE id IN (1, 2, 3);
DELETE FROM public.users WHERE id = 1;
DELETE FROM public.departments WHERE id = 1;
DELETE FROM public.tenants WHERE id = 1;
