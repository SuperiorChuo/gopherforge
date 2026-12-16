import { daysAgo } from './types'

export interface DemoMenuRow {
  id: number
  name: string
  title: string
  icon: string
  path: string
  component: string
  parent_id: number
  sort: number
  status: number
  hidden: number
  permission?: string
}

// 与 src/layouts/menu-defs.tsx (MENU_DEFS) 及后端 menu_seed 完整对齐的 v2.2.0 菜单树
export const menuRows: DemoMenuRow[] = [
  // 0. 仪表盘
  { id: 1, name: 'dashboard', title: '仪表盘', icon: 'dashboard', path: '/dashboard', component: 'Layout', parent_id: 0, sort: 0, status: 1, hidden: 0 },
  { id: 2, name: 'dashboard-index', title: '系统概览', icon: 'dashboard', path: '/dashboard/index', component: 'dashboard/index', parent_id: 1, sort: 1, status: 1, hidden: 0, permission: 'dashboard.view' },

  // 1. 系统管理
  { id: 10, name: 'system', title: '系统管理', icon: 'setting', path: '/system', component: 'Layout', parent_id: 0, sort: 1, status: 1, hidden: 0 },
  { id: 11, name: 'user', title: '用户管理', icon: 'user', path: '/system/user', component: 'system/user/index', parent_id: 10, sort: 1, status: 1, hidden: 0, permission: 'system:user:list' },
  { id: 12, name: 'role', title: '角色管理', icon: 'user-safety', path: '/system/role', component: 'system/role/index', parent_id: 10, sort: 2, status: 1, hidden: 0, permission: 'system:role:list' },
  { id: 13, name: 'permission', title: '权限管理', icon: 'secured', path: '/system/permission', component: 'system/permission/index', parent_id: 10, sort: 3, status: 1, hidden: 0, permission: 'system:permission:list' },
  { id: 14, name: 'permission-diagnostics', title: '权限诊断', icon: 'safety', path: '/system/permission-diagnostics', component: 'system/permission-diagnostics/index', parent_id: 10, sort: 4, status: 1, hidden: 0, permission: 'system:permission:diagnose' },
  { id: 15, name: 'menu', title: '菜单管理', icon: 'menu', path: '/system/menu', component: 'system/menu/index', parent_id: 10, sort: 5, status: 1, hidden: 0, permission: 'system:menu:list' },
  { id: 16, name: 'department', title: '部门管理', icon: 'root-list', path: '/system/department', component: 'system/department/index', parent_id: 10, sort: 6, status: 1, hidden: 0, permission: 'system:department:list' },
  { id: 17, name: 'post', title: '岗位管理', icon: 'idcard', path: '/system/post', component: 'system/posts/index', parent_id: 10, sort: 7, status: 1, hidden: 0, permission: 'system:post:list' },
  { id: 18, name: 'tenant', title: '租户管理', icon: 'team', path: '/system/tenant', component: 'system/tenant/index', parent_id: 10, sort: 8, status: 1, hidden: 0, permission: 'system:tenant:list' },
  { id: 19, name: 'tenant-packages', title: '租户套餐', icon: 'appstore', path: '/system/tenant-packages', component: 'system/tenant-packages/index', parent_id: 10, sort: 9, status: 1, hidden: 0, permission: 'system:tenant-package:list' },
  { id: 20, name: 'setting', title: '系统设置', icon: 'setting', path: '/system/setting', component: 'system/setting/index', parent_id: 10, sort: 10, status: 1, hidden: 0, permission: 'system:setting:list' },

  // 2. 消息中心
  { id: 30, name: 'msg', title: '消息中心', icon: 'notification', path: '/msg', component: 'Layout', parent_id: 0, sort: 2, status: 1, hidden: 0 },
  { id: 31, name: 'notice', title: '公告管理', icon: 'notification', path: '/system/notice', component: 'system/notice/index', parent_id: 30, sort: 1, status: 1, hidden: 0, permission: 'system:notice:list' },
  { id: 32, name: 'inbox', title: '站内信', icon: 'mail', path: '/system/inbox', component: 'system/inbox/index', parent_id: 30, sort: 2, status: 1, hidden: 0 },
  { id: 33, name: 'notify-templates', title: '通知模板', icon: 'notification', path: '/system/notify-templates', component: 'system/notify-templates/index', parent_id: 30, sort: 3, status: 1, hidden: 0, permission: 'notify:template:read' },
  { id: 34, name: 'sms', title: '短信管理', icon: 'mail', path: '/system/sms', component: 'system/sms/index', parent_id: 30, sort: 4, status: 1, hidden: 0, permission: 'system:sms-channel:list' },

  // 3. 日志审计
  { id: 40, name: 'logs', title: '日志审计', icon: 'file-text', path: '/logs', component: 'Layout', parent_id: 0, sort: 3, status: 1, hidden: 0 },
  { id: 41, name: 'operation-log', title: '操作日志', icon: 'file-text', path: '/system/operation-log', component: 'system/operation-log/index', parent_id: 40, sort: 1, status: 1, hidden: 0, permission: 'system:log:operation' },
  { id: 42, name: 'login-log', title: '登录日志', icon: 'time', path: '/system/login-log', component: 'system/login-log/index', parent_id: 40, sort: 2, status: 1, hidden: 0, permission: 'system:log:login' },
  { id: 43, name: 'audit-log', title: '审计日志', icon: 'secured', path: '/system/audit-log', component: 'system/audit-log/index', parent_id: 40, sort: 3, status: 1, hidden: 0, permission: 'system:log:audit' },
  { id: 44, name: 'security-events', title: '安全事件', icon: 'warning', path: '/system/security-events', component: 'system/security-events/index', parent_id: 40, sort: 4, status: 1, hidden: 0, permission: 'system:security:list' },
  { id: 45, name: 'login-security', title: '登录安全', icon: 'safety', path: '/system/login-security', component: 'system/login-security/index', parent_id: 40, sort: 5, status: 1, hidden: 0, permission: 'system:login-security:list' },
  { id: 46, name: 'online-user', title: '在线用户', icon: 'user-list', path: '/system/online-user', component: 'system/online-user/index', parent_id: 40, sort: 6, status: 1, hidden: 0, permission: 'system:online-user:list' },

  // 4. 系统工具
  { id: 50, name: 'tools', title: '系统工具', icon: 'tool', path: '/tools', component: 'Layout', parent_id: 0, sort: 4, status: 1, hidden: 0 },
  { id: 51, name: 'codegen', title: '代码生成', icon: 'code', path: '/system/codegen', component: 'system/codegen/index', parent_id: 50, sort: 1, status: 1, hidden: 0, permission: 'system:codegen:list' },
  { id: 52, name: 'dict', title: '字典管理', icon: 'data-base', path: '/system/dict', component: 'system/dict/index', parent_id: 50, sort: 2, status: 1, hidden: 0, permission: 'system:dict:list' },
  { id: 53, name: 'file', title: '文件管理', icon: 'file', path: '/system/file', component: 'system/file/index', parent_id: 50, sort: 3, status: 1, hidden: 0, permission: 'system:file:list' },
  { id: 54, name: 'errcodes', title: '错误码管理', icon: 'warning', path: '/system/errcodes', component: 'system/errcodes/index', parent_id: 50, sort: 4, status: 1, hidden: 0, permission: 'system:errcode:list' },
  { id: 55, name: 'oauth2', title: 'OAuth2 应用', icon: 'api', path: '/system/oauth2', component: 'system/oauth2/index', parent_id: 50, sort: 5, status: 1, hidden: 0, permission: 'system:oauth2-client:list' },
  { id: 56, name: 'sso-providers', title: 'SSO 身份源', icon: 'safety', path: '/system/sso', component: 'system/sso/index', parent_id: 50, sort: 6, status: 1, hidden: 0, permission: 'system:sso-provider:list' },
  { id: 57, name: 'webhooks', title: 'Webhook 订阅', icon: 'api', path: '/system/webhooks', component: 'system/webhooks/index', parent_id: 50, sort: 7, status: 1, hidden: 0, permission: 'system:webhook:list' },
  { id: 58, name: 'edge-certs', title: '边缘证书', icon: 'safety', path: '/system/edge-certs', component: 'system/edge-certs/index', parent_id: 50, sort: 8, status: 1, hidden: 0, permission: 'system:edge-cert:list' },
  { id: 59, name: 'api-docs', title: '接口文档', icon: 'api', path: '/system/api-docs', component: 'system/api-docs/index', parent_id: 50, sort: 9, status: 1, hidden: 0 },

  // 5. 运维监控
  { id: 60, name: 'monitor', title: '运维监控', icon: 'chart-analytics', path: '/monitor', component: 'Layout', parent_id: 0, sort: 5, status: 1, hidden: 0 },
  { id: 61, name: 'monitor-server', title: '服务器监控', icon: 'server', path: '/monitor/server', component: 'monitor/server/index', parent_id: 60, sort: 1, status: 1, hidden: 0, permission: 'system:monitor:server' },
  { id: 62, name: 'monitor-mysql', title: '数据库监控', icon: 'data-base', path: '/monitor/mysql', component: 'monitor/mysql/index', parent_id: 60, sort: 2, status: 1, hidden: 0, permission: 'system:monitor:mysql' },
  { id: 63, name: 'monitor-redis', title: 'Redis 监控', icon: 'data', path: '/monitor/redis', component: 'monitor/redis/index', parent_id: 60, sort: 3, status: 1, hidden: 0, permission: 'system:monitor:redis' },
  { id: 64, name: 'monitor-grafana', title: '实时看板', icon: 'dashboard', path: '/monitor/grafana', component: 'monitor/grafana/index', parent_id: 60, sort: 4, status: 1, hidden: 0 },
  { id: 65, name: 'monitor-job', title: '定时任务', icon: 'time', path: '/monitor/job', component: 'monitor/job/index', parent_id: 60, sort: 5, status: 1, hidden: 0, permission: 'system:job:list' },
  { id: 66, name: 'monitor-alerts', title: '告警规则', icon: 'bell', path: '/monitor/alerts', component: 'monitor/alerts/index', parent_id: 60, sort: 6, status: 1, hidden: 0, permission: 'system:alert:list' },
  { id: 67, name: 'monitor-gateway', title: '网关管理', icon: 'gateway', path: '/monitor/gateway', component: 'monitor/gateway/index', parent_id: 60, sort: 7, status: 1, hidden: 0, permission: 'system:gateway:list' },
  { id: 68, name: 'monitor-jaeger', title: '链路追踪', icon: 'time', path: '/monitor/jaeger', component: 'monitor/jaeger/index', parent_id: 60, sort: 8, status: 1, hidden: 0 },

  // 6. AI 智能
  { id: 70, name: 'ai', title: 'AI 智能', icon: 'robot', path: '/ai', component: 'Layout', parent_id: 0, sort: 6, status: 1, hidden: 0 },
  { id: 71, name: 'ai-assistant', title: 'AI 助手', icon: 'robot', path: '/ai/assistant', component: 'ai/assistant/index', parent_id: 70, sort: 1, status: 1, hidden: 0 },
  { id: 72, name: 'ai-knowledge', title: 'AI 知识库', icon: 'book', path: '/ai/knowledge', component: 'ai/knowledge/index', parent_id: 70, sort: 2, status: 1, hidden: 0 },
  { id: 73, name: 'ai-models', title: 'AI 模型配置', icon: 'control', path: '/system/ai-models', component: 'system/ai-models/index', parent_id: 70, sort: 3, status: 1, hidden: 0, permission: 'ai:model:list' },
  { id: 74, name: 'ai-usage', title: 'AI 用量报表', icon: 'chart', path: '/system/ai-usage', component: 'system/ai-usage/index', parent_id: 70, sort: 4, status: 1, hidden: 0, permission: 'ai:usage:list' },
  { id: 75, name: 'ai-quotas', title: 'AI 配额管理', icon: 'fund', path: '/system/ai-quotas', component: 'system/ai-quotas/index', parent_id: 70, sort: 5, status: 1, hidden: 0, permission: 'ai:quota:list' },
  { id: 76, name: 'ai-agents', title: 'Agent 管理', icon: 'robot', path: '/ai/agents', component: 'ai/agents/index', parent_id: 70, sort: 6, status: 1, hidden: 0, permission: 'ai:agent:list' },

  // 7. 智能客服
  { id: 80, name: 'im', title: '智能客服', icon: 'message', path: '/im', component: 'Layout', parent_id: 0, sort: 7, status: 1, hidden: 0 },
  { id: 81, name: 'im-desk', title: '坐席工作台', icon: 'message', path: '/im/desk', component: 'im/desk/index', parent_id: 80, sort: 1, status: 1, hidden: 0, permission: 'im:agent:access' },
  { id: 82, name: 'im-sites', title: '埋码站点', icon: 'global', path: '/im/sites', component: 'im/sites/index', parent_id: 80, sort: 2, status: 1, hidden: 0, permission: 'im:admin:manage' },
  { id: 83, name: 'im-skills', title: '技能组', icon: 'team', path: '/im/skills', component: 'im/skills/index', parent_id: 80, sort: 3, status: 1, hidden: 0, permission: 'im:admin:manage' },
  { id: 84, name: 'im-stats', title: '客服统计', icon: 'data', path: '/im/stats', component: 'im/stats/index', parent_id: 80, sort: 4, status: 1, hidden: 0, permission: 'im:agent:access' },
  { id: 85, name: 'ticket', title: '工单中心', icon: 'file-text', path: '/ticket', component: 'ticket/index', parent_id: 80, sort: 5, status: 1, hidden: 0, permission: 'ticket:read' },
  { id: 86, name: 'im-kb-misses', title: '待补充知识', icon: 'book', path: '/im/kb-misses', component: 'im/kb-misses/index', parent_id: 80, sort: 6, status: 1, hidden: 0, permission: 'im:agent:access' },
  { id: 87, name: 'im-low-ratings', title: '低分会话', icon: 'message', path: '/im/low-ratings', component: 'im/low-ratings/index', parent_id: 80, sort: 7, status: 1, hidden: 0, permission: 'im:agent:access' },
  { id: 88, name: 'im-sensitive', title: '敏感词', icon: 'secured', path: '/im/sensitive', component: 'im/sensitive/index', parent_id: 80, sort: 8, status: 1, hidden: 0, permission: 'im:admin:manage' },

  // 8. 呼叫中心
  { id: 100, name: 'cc', title: '呼叫中心', icon: 'phone', path: '/cc', component: 'Layout', parent_id: 0, sort: 8, status: 1, hidden: 0 },
  { id: 101, name: 'cc-workbench', title: '坐席工作台', icon: 'desktop', path: '/cc/workbench', component: 'cc/workbench/index', parent_id: 100, sort: 1, status: 1, hidden: 0, permission: 'cc:read' },
  { id: 102, name: 'cc-calls', title: '呼叫话单', icon: 'phone', path: '/cc/calls', component: 'cc/calls/index', parent_id: 100, sort: 2, status: 1, hidden: 0, permission: 'cc:read' },
  { id: 103, name: 'cc-console', title: '呼叫控制台', icon: 'control', path: '/cc/console', component: 'cc/console/index', parent_id: 100, sort: 3, status: 1, hidden: 0, permission: 'cc:read' },
  { id: 104, name: 'cc-extensions', title: '分机管理', icon: 'team', path: '/cc/extensions', component: 'cc/extensions/index', parent_id: 100, sort: 4, status: 1, hidden: 0, permission: 'cc:read' },
  { id: 105, name: 'cc-recordings', title: '通话录音', icon: 'sound', path: '/cc/recordings', component: 'cc/recordings/index', parent_id: 100, sort: 5, status: 1, hidden: 0, permission: 'cc:read' },
  { id: 106, name: 'cc-trunks', title: 'SIP 线路', icon: 'api', path: '/cc/trunks', component: 'cc/trunks/index', parent_id: 100, sort: 6, status: 1, hidden: 0, permission: 'cc:read' },
  { id: 107, name: 'cc-ivr', title: 'IVR 导航', icon: 'fork', path: '/cc/ivr', component: 'cc/ivr/index', parent_id: 100, sort: 7, status: 1, hidden: 0, permission: 'cc:read' },
  { id: 108, name: 'cc-queues', title: '呼叫队列', icon: 'queue', path: '/cc/queues', component: 'cc/queues/index', parent_id: 100, sort: 8, status: 1, hidden: 0, permission: 'cc:read' },
  { id: 109, name: 'cc-moh', title: '排队音乐', icon: 'music', path: '/cc/moh', component: 'cc/moh/index', parent_id: 100, sort: 9, status: 1, hidden: 0, permission: 'cc:read' },
  { id: 110, name: 'cc-blacklist', title: '呼叫风控', icon: 'stop', path: '/cc/blacklist', component: 'cc/blacklist/index', parent_id: 100, sort: 10, status: 1, hidden: 0, permission: 'cc:read' },
  { id: 111, name: 'cc-voice', title: '语音通知', icon: 'audio', path: '/cc/voice', component: 'cc/voice/index', parent_id: 100, sort: 11, status: 1, hidden: 0, permission: 'cc:read' },
  { id: 112, name: 'cc-prompts', title: '提示音库', icon: 'audio', path: '/cc/prompts', component: 'cc/prompts/index', parent_id: 100, sort: 12, status: 1, hidden: 0, permission: 'cc:read' },
  { id: 113, name: 'cc-conference', title: '会议室', icon: 'video', path: '/cc/conference', component: 'cc/conference/index', parent_id: 100, sort: 13, status: 1, hidden: 0, permission: 'cc:read' },
  { id: 114, name: 'cc-monitor', title: '话务监控', icon: 'radar', path: '/cc/monitor', component: 'cc/monitor/index', parent_id: 100, sort: 14, status: 1, hidden: 0, permission: 'cc:read' },
  { id: 115, name: 'cc-voicemail', title: '语音留言', icon: 'mail', path: '/cc/voicemail', component: 'cc/voicemail/index', parent_id: 100, sort: 15, status: 1, hidden: 0, permission: 'cc:read' },
  { id: 116, name: 'cc-timeroutes', title: '时间路由', icon: 'clock', path: '/cc/timeroutes', component: 'cc/timeroutes/index', parent_id: 100, sort: 16, status: 1, hidden: 0, permission: 'cc:read' },
  { id: 117, name: 'cc-ringgroups', title: '响铃组', icon: 'bell', path: '/cc/ringgroups', component: 'cc/ringgroups/index', parent_id: 100, sort: 17, status: 1, hidden: 0, permission: 'cc:read' },
  { id: 118, name: 'cc-reports', title: '呼叫报表', icon: 'chart', path: '/cc/reports', component: 'cc/reports/index', parent_id: 100, sort: 18, status: 1, hidden: 0, permission: 'cc:read' },
  { id: 119, name: 'cc-billing', title: '计费管理', icon: 'money', path: '/cc/billing', component: 'cc/billing/index', parent_id: 100, sort: 19, status: 1, hidden: 0, permission: 'cc:read' },
  { id: 120, name: 'cc-qc', title: '质检中心', icon: 'safety', path: '/cc/qc', component: 'cc/qc/index', parent_id: 100, sort: 20, status: 1, hidden: 0, permission: 'cc:read' },

  // 9. 审批中心
  { id: 130, name: 'bpm', title: '审批中心', icon: 'audit', path: '/bpm', component: 'Layout', parent_id: 0, sort: 9, status: 1, hidden: 0 },
  { id: 131, name: 'bpm-start', title: '发起申请', icon: 'edit', path: '/bpm/start', component: 'bpm/start/index', parent_id: 130, sort: 1, status: 1, hidden: 0 },
  { id: 132, name: 'bpm-tasks', title: '待办中心', icon: 'check', path: '/bpm/tasks', component: 'bpm/tasks/index', parent_id: 130, sort: 2, status: 1, hidden: 0 },
  { id: 133, name: 'bpm-instances', title: '我发起的', icon: 'send', path: '/bpm/instances', component: 'bpm/instances/index', parent_id: 130, sort: 3, status: 1, hidden: 0 },
  { id: 134, name: 'bpm-definitions', title: '流程定义', icon: 'fork', path: '/bpm/definitions', component: 'bpm/definitions/index', parent_id: 130, sort: 4, status: 1, hidden: 0, permission: 'bpm:definition:list' },

  // 隐藏路由：个人中心
  { id: 140, name: 'profile', title: '个人中心', icon: 'user-circle', path: '/profile', component: 'Layout', parent_id: 0, sort: 99, status: 1, hidden: 1 },
  { id: 141, name: 'profile-index', title: '个人中心', icon: 'user', path: '/profile/index', component: 'profile/index', parent_id: 140, sort: 1, status: 1, hidden: 0 },
]

export function menuTree(): unknown[] {
  const byParent = new Map<number, DemoMenuRow[]>()
  menuRows.forEach((m) => {
    const arr = byParent.get(m.parent_id) ?? []
    arr.push(m)
    byParent.set(m.parent_id, arr)
  })
  const build = (pid: number): unknown[] =>
    (byParent.get(pid) ?? [])
      .slice()
      .sort((a, b) => a.sort - b.sort)
      .map((m) => ({ ...m, children: build(m.id) }))
  return build(0)
}

const extraPermissions: Array<{ name: string; code: string; path: string; method: string }> = [
  { name: '边缘证书签发', code: 'system:edge-cert:issue', path: '/api/v1/edge-certs/:id/issue', method: 'POST' },
  { name: '边缘证书删除', code: 'system:edge-cert:delete', path: '/api/v1/edge-certs/:id', method: 'DELETE' },
  { name: '边缘证书导出私钥', code: 'system:edge-cert:export', path: '/api/v1/edge-certs/:id/export', method: 'POST' },
  { name: 'Webhook 订阅管理', code: 'system:webhook:write', path: '/api/v1/webhooks', method: 'POST' },
  { name: 'AI 知识库写入', code: 'ai:kb:write', path: '/api/v1/ai/kb/documents', method: 'POST' },
  { name: '工单管理写入', code: 'ticket:write', path: '/api/v1/ticket/tickets', method: 'POST' },
  { name: '呼叫中心操控', code: 'cc:write', path: '/api/v1/cc/fs/originate', method: 'POST' },
  { name: '用户新增与编辑', code: 'system:user:create', path: '/api/v1/users', method: 'POST' },
  { name: '用户删除', code: 'system:user:delete', path: '/api/v1/users/:id', method: 'DELETE' },
  { name: '角色管理写入', code: 'system:role:write', path: '/api/v1/roles', method: 'POST' },
  { name: '文件上传管理', code: 'system:file:upload', path: '/api/v1/files/upload', method: 'POST' },
  { name: '文件删除管理', code: 'system:file:delete', path: '/api/v1/files/:id', method: 'DELETE' },
  { name: '通知模板管理', code: 'notify:template:write', path: '/api/v1/notify/templates', method: 'PUT' },
]

const seenCodes = new Set<string>()
export const permissions: Array<{
  id: number
  name: string
  code: string
  type: number
  path: string
  method: string
  parent_id: number
  created_at: string
}> = []

for (const m of menuRows) {
  if (!m.permission || seenCodes.has(m.permission)) continue
  seenCodes.add(m.permission)
  permissions.push({
    id: permissions.length + 1,
    name: m.title,
    code: m.permission,
    type: 2,
    path: `/api/v1/${m.name}`,
    method: 'GET',
    parent_id: 0,
    created_at: daysAgo(90),
  })
}

for (const p of extraPermissions) {
  if (seenCodes.has(p.code)) continue
  seenCodes.add(p.code)
  permissions.push({
    id: permissions.length + 1,
    name: p.name,
    code: p.code,
    type: 2,
    path: p.path,
    method: p.method,
    parent_id: 0,
    created_at: daysAgo(60),
  })
}
