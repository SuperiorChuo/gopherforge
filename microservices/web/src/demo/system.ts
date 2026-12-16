import type { CodegenColumn, CodegenRequest, CodegenSchema, CodegenTable } from '@/api/system/codegen'
import type { EdgeCert, EdgeCertCapabilities, EdgeCertTask } from '@/api/system/edgeCert'
import type { WebhookDelivery, WebhookSubscription } from '@/api/system/webhook'
import type { HeadcountStatus, OrgChartHeadcount } from '@/types'
import { menuRows, menuTree, permissions } from './menus'
import {
  buildDeptTree,
  buildOrgChart,
  departments,
  deptHeadcounts,
  dottedMembers,
  onlineUsers,
  rolePermissionIds,
  roles,
  settings,
  settingSnapshots,
  sysPosts,
  tenantPackages,
  tenants,
  tenantSettings,
  users,
  type DemoDepartment,
  type DemoSettingSnapshot,
  type DemoTenantPackage,
  type DemoUserRow,
} from './state'
import { DemoError, daysAgo, hoursAgo, makeCsvBlob, nextID, now, paged, unsupported, type DemoRoute } from './types'

const dictTypes = [
  { id: 1, name: '用户状态', code: 'user_status', status: 1, created_at: daysAgo(90) },
  { id: 2, name: '公告类型', code: 'notice_type', status: 1, created_at: daysAgo(90) },
  { id: 3, name: '工单优先级', code: 'ticket_priority', status: 1, created_at: daysAgo(60) },
]

const dictItems = [
  { id: 1, label: '启用', value: '1', sort: 1, status: 1, dict_type_id: 1, created_at: daysAgo(90), updated_at: daysAgo(90) },
  { id: 2, label: '停用', value: '0', sort: 2, status: 1, dict_type_id: 1, created_at: daysAgo(90), updated_at: daysAgo(90) },
  { id: 3, label: '通知', value: '1', sort: 1, status: 1, dict_type_id: 2, created_at: daysAgo(90), updated_at: daysAgo(90) },
  { id: 4, label: '公告', value: '2', sort: 2, status: 1, dict_type_id: 2, created_at: daysAgo(90), updated_at: daysAgo(90) },
  { id: 5, label: '紧急', value: 'urgent', sort: 1, status: 1, dict_type_id: 3, created_at: daysAgo(60), updated_at: daysAgo(60) },
  { id: 6, label: '高', value: 'high', sort: 2, status: 1, dict_type_id: 3, created_at: daysAgo(60), updated_at: daysAgo(60) },
]

const notices = [
  { id: 1, title: '🎉 欢迎体验 GopherForge v2.2.0 在线演示', content: '这是纯前端演示模式：任意账号可登录，覆盖 12 大业务域全部桌面与移动端页面，数据为浏览器内存假数据，刷新即重置。完整功能请克隆仓库后 docker compose 一键启动。', type: 2, status: 1, created_at: daysAgo(1) },
  { id: 2, title: '演示环境说明', content: '在线演示支持增删改查交互、配置快照回滚、代码生成预览与 OpenAPI 调试；真实对象存储上传与流式 LLM 输出请本地启动后端。', type: 1, status: 1, created_at: daysAgo(3) },
]

const loginLogs = Array.from({ length: 23 }, (_, i) => ({
  id: 23 - i,
  user_id: (i % 3) + 1,
  username: ['admin', 'zhangsan', 'lisi'][i % 3],
  ip: `203.0.113.${10 + i}`,
  location: ['广东 深圳', '北京', '上海', '浙江 杭州'][i % 4],
  status: i % 7 === 3 ? 0 : 1,
  login_type: 1,
  browser: ['Chrome 126', 'Safari 17', 'Edge 125'][i % 3],
  os: ['macOS 14', 'Windows 11', 'Ubuntu 22.04'][i % 3],
  device_id: `dev-demo-${100 + (i % 5)}`,
  message: i % 7 === 3 ? '密码错误' : '登录成功',
  created_at: daysAgo(Math.floor(i / 2), 9 + (i % 12)),
}))

const operationLogs = Array.from({ length: 18 }, (_, i) => ({
  id: 18 - i,
  user_id: 1,
  username: 'admin',
  method: ['POST', 'PUT', 'DELETE', 'GET'][i % 4],
  path: ['/api/v1/users', '/api/v1/roles/2', '/api/v1/notices/1', '/api/v1/menus'][i % 4],
  status: i % 9 === 5 ? 500 : 200,
  module: ['用户管理', '角色管理', '通知公告', '菜单管理'][i % 4],
  action: ['新增', '修改', '删除', '查询'][i % 4],
  ip: '203.0.113.10',
  latency: 12 + (i % 40),
  request_id: `demo-${1000 + i}`,
  created_at: daysAgo(Math.floor(i / 3), 8 + (i % 10)),
}))

const auditLogs = [
  {
    id: 105,
    actor_type: 'operator',
    actor_id: 'admin',
    action: 'update',
    target_type: 'system_setting',
    target_id: 'security.policy',
    before: { login_limit_max_failures: 10, login_alert_enabled: false },
    after: { login_limit_max_failures: 5, login_alert_enabled: true },
    summary: '收紧登录失败锁定阈值并启用异常登录告警',
    prev_hash: '7c2e19a4f8b6d0c1e3a5b7c9d1e2f3a4b5c6d7e8f9a0b1c2d3e4f5a6b7c8d9e0',
    entry_hash: '9e8d7c6b5a4f3e2d1c0b9a8f7e6d5c4b3a2f1e0d9c8b7a6f5e4d3c2b1a0f9e8d',
    created_at: hoursAgo(2),
  },
  {
    id: 104,
    actor_type: 'operator',
    actor_id: 'admin',
    action: 'create',
    target_type: 'oauth2_client',
    target_id: 'gak_cli_demo_01',
    before: undefined,
    after: { name: 'GopherForge CLI', access_token_format: 'jwt', token_rate_per_minute: 60 },
    summary: '注册 OAuth2 客户端 GopherForge CLI（PKCE + Device Flow）',
    prev_hash: '5b4a3c2d1e0f9a8b7c6d5e4f3a2b1c0d9e8f7a6b5c4d3e2f1a0b9c8d7e6f5a4b',
    entry_hash: '7c2e19a4f8b6d0c1e3a5b7c9d1e2f3a4b5c6d7e8f9a0b1c2d3e4f5a6b7c8d9e0',
    created_at: daysAgo(1, 15),
  },
  {
    id: 103,
    actor_type: 'operator',
    actor_id: 'zhangsan',
    action: 'update',
    target_type: 'role',
    target_id: '2',
    before: { data_scope: 'department' },
    after: { data_scope: 'department_tree' },
    summary: '调整运营管理员数据范围为本部门及下级',
    prev_hash: '3a2b1c0d9e8f7a6b5c4d3e2f1a0b9c8d7e6f5a4b3c2d1e0f9a8b7c6d5e4f3a2b',
    entry_hash: '5b4a3c2d1e0f9a8b7c6d5e4f3a2b1c0d9e8f7a6b5c4d3e2f1a0b9c8d7e6f5a4b',
    created_at: daysAgo(2, 11),
  },
  {
    id: 102,
    actor_type: 'system',
    actor_id: 'scheduler',
    action: 'export',
    target_type: 'audit_log',
    target_id: 'monthly-2026-11',
    before: undefined,
    after: { format: 'csv', rows: 428 },
    summary: '合规月度审计日志归档导出',
    prev_hash: '1a0b9c8d7e6f5a4b3c2d1e0f9a8b7c6d5e4f3a2b1c0d9e8f7a6b5c4d3e2f1a0b',
    entry_hash: '3a2b1c0d9e8f7a6b5c4d3e2f1a0b9c8d7e6f5a4b3c2d1e0f9a8b7c6d5e4f3a2b',
    created_at: daysAgo(4, 3),
  },
  {
    id: 101,
    actor_type: 'operator',
    actor_id: 'admin',
    action: 'delete',
    target_type: 'user',
    target_id: '19',
    before: { username: 'temp_contractor', status: 0 },
    after: undefined,
    summary: '清理已到期外包账号 temp_contractor',
    prev_hash: '',
    entry_hash: '1a0b9c8d7e6f5a4b3c2d1e0f9a8b7c6d5e4f3a2b1c0d9e8f7a6b5c4d3e2f1a0b',
    created_at: daysAgo(6, 17),
  },
]

const securityEvents = [
  { id: 1, tenant_id: 1, rule: 'failure_burst', severity: 'critical', summary: 'IP 198.51.100.42 在 5 分钟内连续登录失败 32 次，已触发自动封禁', actor_id: '198.51.100.42', actor_type: 'anonymous', target: '/api/v1/login', occurred_at: hoursAgo(3), notified_at: hoursAgo(3), created_at: hoursAgo(3) },
  { id: 2, tenant_id: 1, rule: 'permission_storm', severity: 'warning', summary: '管理员 admin 短时间内调整了 4 条角色权限绑定', actor_id: 'admin', actor_type: 'operator', target: 'role:2', occurred_at: daysAgo(1, 16), notified_at: daysAgo(1, 16), created_at: daysAgo(1, 16) },
  { id: 3, tenant_id: 1, rule: 'high_volume_write', severity: 'info', summary: '运营批量导入知识库文档 18 篇', actor_id: 'zhangsan', actor_type: 'operator', target: 'ai_kb_documents', occurred_at: daysAgo(2, 10), notified_at: null, created_at: daysAgo(2, 10) },
]

const blockedIPs = [
  { ip: '198.51.100.42', ttl_seconds: 512 },
  { ip: '192.0.2.88', ttl_seconds: 184 },
]

const loginRiskEvents = [
  { id: 1, tenant_id: 1, user_id: 2, username: 'zhangsan', ip: '198.51.100.15', device_id: 'dev-unknown-9a2', reason: 'new_ip' as const, alerted: true, notified_at: hoursAgo(4), processed: false, processed_by: null as number | null, processed_at: null as string | null, created_at: hoursAgo(4) },
  { id: 2, tenant_id: 1, user_id: 3, username: 'lisi', ip: '203.0.113.55', device_id: 'dev-safari-ipad', reason: 'new_device' as const, alerted: true, notified_at: daysAgo(1, 19), processed: true, processed_by: 1 as number | null, processed_at: daysAgo(1, 20) as string | null, created_at: daysAgo(1, 19) },
]

const errorCodes = [
  { id: 1, code: 'BAD_REQUEST', message: '请求参数有误，请检查后重试', memo: '默认: bad request（通用参数校验失败）', scope: 'global', status: 1, created_at: daysAgo(20), updated_at: daysAgo(20) },
  { id: 2, code: 'UNAUTHORIZED', message: '登录状态已失效，请重新登录', memo: '默认: unauthorized（认证失败/令牌失效）', scope: 'global', status: 1, created_at: daysAgo(20), updated_at: daysAgo(20) },
  { id: 3, code: 'FORBIDDEN', message: '权限不足，无法执行该操作', memo: '默认: insufficient permissions（权限中间件拒绝）', scope: 'global', status: 1, created_at: daysAgo(20), updated_at: daysAgo(20) },
  { id: 4, code: 'NOTICE_NOT_FOUND', message: '公告不存在或已下线', memo: '默认: notice not found（已接入覆盖示例）', scope: 'system', status: 1, created_at: daysAgo(20), updated_at: daysAgo(5) },
  { id: 5, code: 'DICT_TYPE_NOT_FOUND', message: '字典类型不存在', memo: '默认: dict type not found（已接入覆盖示例）', scope: 'system', status: 1, created_at: daysAgo(20), updated_at: daysAgo(20) },
]

type DemoSmsChannel = { id: number; tenant_id: number; name: string; provider: string; config: Record<string, string>; status: number; remark: string; created_at: string; updated_at: string }
const smsChannels: DemoSmsChannel[] = [
  { id: 1, tenant_id: 1, name: '联调直通（debug）', provider: 'debug', config: { sign_name: 'GopherForge' }, status: 1, remark: '不真发短信，直接记成功日志', created_at: daysAgo(30), updated_at: daysAgo(30) },
  { id: 2, tenant_id: 1, name: '阿里云短信', provider: 'aliyun', config: { access_key_id: '******', access_key_secret: '******', sign_name: 'GopherForge' }, status: 1, remark: '密钥读时脱敏为 ******', created_at: daysAgo(25), updated_at: daysAgo(10) },
  { id: 3, tenant_id: 1, name: '腾讯云短信', provider: 'tencent', config: { secret_id: '******', secret_key: '******', sdk_app_id: '1400000000', sign_name: 'GopherForge' }, status: 0, remark: '停用示例', created_at: daysAgo(25), updated_at: daysAgo(25) },
]

const smsTemplates = [
  { id: 1, tenant_id: 1, code: 'login-code', name: '登录验证码', channel_id: 1, content: '您的验证码是 {code}，5 分钟内有效。', type: 1, provider_template_id: '', status: 1, remark: '', created_at: daysAgo(28), updated_at: daysAgo(28) },
  { id: 2, tenant_id: 1, code: 'notify-audit', name: '审核结果通知', channel_id: 2, content: '您提交的 {biz} 已{result}。', type: 2, provider_template_id: 'SMS_10000001', status: 1, remark: '', created_at: daysAgo(20), updated_at: daysAgo(6) },
]

type DemoSmsLog = { id: number; tenant_id: number; mobile: string; template_code: string; content: string; params: Record<string, string>; channel_id: number; channel_name: string; provider: string; status: string; provider_msg_id: string; error: string; created_at: string; updated_at: string }
const smsLogs: DemoSmsLog[] = Array.from({ length: 9 }, (_, i) => ({
  id: 9 - i,
  tenant_id: 1,
  mobile: `1380000${String(1000 + i).slice(1)}`,
  template_code: i % 2 ? 'notify-audit' : 'login-code',
  content: i % 2 ? '您提交的 工单 已通过。' : `您的验证码是 ${314100 + i}，5 分钟内有效。`,
  params: (i % 2 ? { biz: '工单', result: '通过' } : { code: String(314100 + i) }) as Record<string, string>,
  channel_id: (i % 2) + 1,
  channel_name: i % 2 ? '阿里云短信' : '联调直通（debug）',
  provider: i % 2 ? 'aliyun' : 'debug',
  status: i % 7 === 5 ? 'failure' : 'success',
  provider_msg_id: i % 2 ? `msg-${9000 + i}` : '',
  error: i % 7 === 5 ? '模板参数缺失' : '',
  created_at: daysAgo(Math.floor(i / 2), 9 + i),
  updated_at: daysAgo(Math.floor(i / 2), 9 + i),
}))

const codegenTables: CodegenTable[] = [
  { name: 'demo_assets', comment: '企业固定资产台账', primary_key: 'id', column_count: 6, relation_count: 1 },
  { name: 'demo_orders', comment: '演示订单表', primary_key: 'id', column_count: 6, relation_count: 1 },
  { name: 'users', comment: '系统用户表', primary_key: 'id', column_count: 6, relation_count: 2 },
  { name: 'roles', comment: '角色定义表', primary_key: 'id', column_count: 5, relation_count: 1 },
  { name: 'menus', comment: '菜单路由表', primary_key: 'id', column_count: 6, relation_count: 1 },
]

const codegenColumns: CodegenColumn[] = [
  { name: 'id', db_type: 'bigint', go_type: 'int64', ts_type: 'number', nullable: false, primary_key: true, go_field: 'ID', label: 'ID', comment: '主键' },
  { name: 'name', db_type: 'varchar', go_type: 'string', ts_type: 'string', nullable: false, primary_key: false, go_field: 'Name', label: '名称', comment: '资产名称' },
  { name: 'amount_cents', db_type: 'bigint', go_type: 'int64', ts_type: 'number', nullable: true, primary_key: false, go_field: 'AmountCents', label: '金额(分)', comment: '采购金额' },
  { name: 'active', db_type: 'boolean', go_type: 'bool', ts_type: 'boolean', nullable: true, primary_key: false, go_field: 'Active', label: '是否启用', comment: '启停状态' },
  { name: 'created_at', db_type: 'timestamptz', go_type: 'time.Time', ts_type: 'string', nullable: true, primary_key: false, go_field: 'CreatedAt', label: '创建时间', comment: '创建时间' },
  { name: 'updated_at', db_type: 'timestamptz', go_type: 'time.Time', ts_type: 'string', nullable: true, primary_key: false, go_field: 'UpdatedAt', label: '更新时间', comment: '更新时间' },
]

function buildCodegenSchema(tableName: string): CodegenSchema {
  const meta = codegenTables.find((t) => t.name === tableName) ?? codegenTables[0]
  return {
    name: meta.name,
    comment: meta.comment,
    primary_key: meta.primary_key,
    columns: codegenColumns,
    foreign_keys: [],
    relations: [],
  }
}

function buildCodegenPlan(req: Partial<CodegenRequest>) {
  const mod = String(req.module || 'demo')
  const table = String(req.table || 'demo_assets')
  const title = String(req.title || '演示模块')
  const schema = buildCodegenSchema(table)
  return {
    digest: `sha256:demo-${mod}-${table}-v22`,
    request: {
      table,
      module: mod,
      title,
      target_service: req.target_service || 'system',
      enable_data_scope: Boolean(req.enable_data_scope),
      tpl_type: req.tpl_type || 'crud',
      fields: Array.isArray(req.fields) ? req.fields : [],
    },
    schemas: [schema],
    artifacts: [
      {
        path: `microservices/services/system/internal/model/${mod}.go`,
        operation: 'create' as const,
        status: 'ready' as const,
        result_hash: 'a1b2c3d4',
        content: `package model\n\nimport "time"\n\ntype ${mod[0].toUpperCase() + mod.slice(1)} struct {\n\tID uint64 \`gorm:"primaryKey" json:"id"\`\n\tName string \`gorm:"column:name" json:"name"\`\n\tAmountCents int64 \`gorm:"column:amount_cents" json:"amount_cents"\`\n\tActive bool \`gorm:"column:active" json:"active"\`\n\tCreatedAt time.Time \`json:"created_at"\`\n\tUpdatedAt time.Time \`json:"updated_at"\`\n}\n`,
      },
      {
        path: `microservices/services/system/internal/api/system/${mod}.go`,
        operation: 'create' as const,
        status: 'ready' as const,
        result_hash: 'e5f6a7b8',
        content: `package system\n\n// Demo CRUD handlers for ${title} (${table})\n`,
      },
      {
        path: `microservices/web/src/pages/${mod}/index.tsx`,
        operation: 'create' as const,
        status: 'ready' as const,
        result_hash: 'c9d0e1f2',
        content: `// React 列表页：${title}（筛选 + 表格 + 表单弹窗）\n`,
      },
    ],
    diagnostics: [],
  }
}

const demoEdgeCertCapabilities: EdgeCertCapabilities = {
  issue: { enabled: true },
  renew: { enabled: true },
  deploy: { enabled: true },
  probe: { enabled: true },
  export: { enabled: true },
  deployment_mode: 'traefik_file',
  deployment_provider: 'traefik',
  external_tls_managed: false,
}

const demoEdgeCerts: EdgeCert[] = [
  {
    id: 1,
    domain: 'demo.gopherforge.example',
    email: 'ops@gopherforge.example',
    provider: 'letsencrypt',
    is_staging: false,
    certificate: {
      status: 'valid',
      has_certificate: true,
      not_before: daysAgo(25),
      not_after: daysAgo(-65),
      fingerprint_sha256: 'SHA256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08',
    },
    issuance: { status: 'succeeded' },
    deployment: {
      mode: 'traefik_file',
      provider: 'traefik',
      status: 'deployed',
      deployed_fingerprint_sha256: 'SHA256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08',
      deployed_at: daysAgo(25),
    },
    renewal: {
      status: 'scheduled',
      auto_enabled: true,
      renew_at: daysAgo(-35),
      last_renewal_at: daysAgo(25),
    },
    serving: {
      status: 'matched',
      managed_certificate_in_use: true,
      fingerprint_sha256: 'SHA256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08',
      not_after: daysAgo(-65),
      issuer: "Let's Encrypt R11",
      checked_at: hoursAgo(1),
    },
    active_task: null,
    created_at: daysAgo(90),
    updated_at: hoursAgo(1),
  },
  {
    id: 2,
    domain: 'api-staging.gopherforge.example',
    email: 'ops@gopherforge.example',
    provider: 'letsencrypt',
    is_staging: true,
    certificate: {
      status: 'expiring_soon',
      has_certificate: true,
      not_before: daysAgo(78),
      not_after: daysAgo(-12),
      fingerprint_sha256: 'SHA256:4e07408562bedb8b60ce05c1decfe3ad16b72230967de01f640b7e4729b49fce',
    },
    issuance: { status: 'succeeded' },
    deployment: {
      mode: 'external',
      provider: 'caddy',
      status: 'external',
    },
    renewal: {
      status: 'due',
      auto_enabled: true,
      renew_at: daysAgo(-1),
      last_renewal_at: daysAgo(78),
    },
    serving: {
      status: 'external_managed',
      managed_certificate_in_use: false,
      not_after: daysAgo(-12),
      issuer: 'Caddy Internal Staging CA',
      checked_at: hoursAgo(2),
    },
    active_task: null,
    created_at: daysAgo(78),
    updated_at: hoursAgo(2),
  },
]

const demoEdgeCertTasks: EdgeCertTask[] = [
  { id: 1, certificate_id: 1, kind: 'probe', status: 'succeeded', step: 'tls_handshake_verified', environment: 'production', attempt_count: 1, created_at: hoursAgo(1), started_at: hoursAgo(1), finished_at: hoursAgo(1) },
  { id: 2, certificate_id: 1, kind: 'deploy', status: 'succeeded', step: 'traefik_dynamic_reloaded', environment: 'production', attempt_count: 1, created_at: daysAgo(25), started_at: daysAgo(25), finished_at: daysAgo(25) },
]

const demoWebhooks: WebhookSubscription[] = [
  {
    id: 1,
    tenant_id: 1,
    name: 'SIEM 审计事件同步',
    endpoint_url: 'https://siem.demo.example/hooks/audit-ingest',
    event_actions: ['*'],
    status: 1,
    consecutive_failures: 0,
    last_delivered_at: hoursAgo(2),
    created_at: daysAgo(20),
    updated_at: hoursAgo(2),
  },
  {
    id: 2,
    tenant_id: 1,
    name: '权限变更钉钉机器人',
    endpoint_url: 'https://oapi.demo.example/robot/send?token=demo',
    event_actions: ['create', 'update', 'delete'],
    status: 1,
    consecutive_failures: 1,
    last_delivered_at: daysAgo(1, 14),
    last_error: 'HTTP 502 Bad Gateway',
    created_at: daysAgo(12),
    updated_at: daysAgo(1, 14),
  },
]

const demoWebhookDeliveries: WebhookDelivery[] = [
  { id: 1, subscription_id: 1, event_id: 'audit_1_105', event_action: 'update', status: 'sent', attempts: 1, response_status: 200, response_body: '{"ok":true}', delivered_at: hoursAgo(2), created_at: hoursAgo(2) },
  { id: 2, subscription_id: 1, event_id: 'audit_1_104', event_action: 'create', status: 'sent', attempts: 1, response_status: 200, response_body: '{"ok":true}', delivered_at: daysAgo(1, 15), created_at: daysAgo(1, 15) },
  { id: 3, subscription_id: 2, event_id: 'audit_1_103', event_action: 'update', status: 'failed', attempts: 3, response_status: 502, last_error: 'HTTP 502 Bad Gateway', created_at: daysAgo(1, 14) },
]

export const systemRoutes: DemoRoute[] = [
  // 用户
  ['get', /^\/api\/v1\/users\/summary$/, () => ({ users: users.length, roles: roles.length, permissions: permissions.length })],
  ['get', /^\/api\/v1\/users\/(export|import-template)$/, () => makeCsvBlob(['username', 'nickname', 'email', 'phone'], users.map((u) => [u.username, u.nickname, u.email, u.phone]))],
  ['post', /^\/api\/v1\/users\/import$/, () => ({ total: 2, success: 2, failed: 0, errors: [] })],
  ['get', /^\/api\/v1\/users$/, (_m, _b, q) => {
    const kw = (q.get('keyword') || '').trim().toLowerCase()
    const st = q.get('status')
    const filtered = users.filter((u) => {
      if (st !== null && st !== '' && u.status !== Number(st)) return false
      if (kw && !`${u.username} ${u.nickname} ${u.email} ${u.phone}`.toLowerCase().includes(kw)) return false
      return true
    })
    return paged(filtered, q)
  }],
  ['get', /^\/api\/v1\/users\/(\d+)$/, (m) => users.find((u) => u.id === Number(m[1])) ?? users[0]],
  ['post', /^\/api\/v1\/users$/, (_m, body) => {
    const u: DemoUserRow = {
      id: nextID(),
      username: String(body.username || `user_${Date.now()}`),
      nickname: String(body.nickname || body.username || '新用户'),
      email: String(body.email || ''),
      phone: String(body.phone || ''),
      status: Number(body.status ?? 1),
      department_id: Number(body.department_id || 1),
      roles: [roles[2]],
      posts: [],
      post_ids: Array.isArray(body.post_ids) ? body.post_ids.map(Number) : [],
      created_at: now(),
    }
    users.unshift(u)
    return u
  }],
  ['put', /^\/api\/v1\/users\/(\d+)\/status$/, (m, body) => {
    const u = users.find((x) => x.id === Number(m[1]))
    if (u) u.status = Number(body.status ?? u.status)
    return u ?? {}
  }],
  ['put', /^\/api\/v1\/users\/(\d+)\/password$/, () => ({})],
  ['post', /^\/api\/v1\/users\/(\d+)\/roles$/, (m, body) => {
    const u = users.find((x) => x.id === Number(m[1]))
    const rids = Array.isArray(body.role_ids) ? body.role_ids.map(Number) : []
    if (u && rids.length) u.roles = roles.filter((r) => rids.includes(r.id))
    return {}
  }],
  ['put', /^\/api\/v1\/users\/(\d+)$/, (m, body) => {
    const i = users.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) users[i] = { ...users[i], ...body } as DemoUserRow
    return users[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/users\/(\d+)$/, (m) => {
    const i = users.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) users.splice(i, 1)
    return {}
  }],

  // 角色 / 权限 / 权限诊断
  ['get', /^\/api\/v1\/roles\/all$/, () => ({ list: roles, total: roles.length })],
  ['get', /^\/api\/v1\/roles$/, (_m, _b, q) => {
    const kw = (q.get('keyword') || '').trim().toLowerCase()
    const filtered = kw ? roles.filter((r) => r.name.toLowerCase().includes(kw) || r.code.toLowerCase().includes(kw)) : roles
    return paged(filtered, q)
  }],
  ['get', /^\/api\/v1\/roles\/(\d+)$/, (m) => {
    const r = roles.find((x) => x.id === Number(m[1])) ?? roles[0]
    const pids = new Set(rolePermissionIds[r.id] ?? [])
    return { ...r, permissions: permissions.filter((p) => pids.has(p.id)) }
  }],
  ['post', /^\/api\/v1\/roles$/, (_m, body) => {
    const r = { id: nextID(), name: String(body.name || '新角色'), code: String(body.code || `role_${Date.now()}`), description: String(body.description || ''), data_scope: String(body.data_scope || 'self'), created_at: now() }
    roles.push(r)
    rolePermissionIds[r.id] = []
    return r
  }],
  ['post', /^\/api\/v1\/roles\/(\d+)\/permissions$/, (m, body) => {
    rolePermissionIds[Number(m[1])] = Array.isArray(body.permission_ids) ? body.permission_ids.map(Number) : []
    return {}
  }],
  ['put', /^\/api\/v1\/roles\/(\d+)$/, (m, body) => {
    const i = roles.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) roles[i] = { ...roles[i], ...body }
    return roles[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/roles\/(\d+)$/, (m) => {
    const i = roles.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) roles.splice(i, 1)
    return {}
  }],
  ['get', /^\/api\/v1\/permissions\/diagnose\/options$/, (_m, _b, q) => {
    const kw = (q.get('keyword') || '').trim().toLowerCase()
    const limit = Math.max(1, Number(q.get('limit') || 100))
    const filtered = kw
      ? permissions.filter((p) => p.code.toLowerCase().includes(kw) || p.name.toLowerCase().includes(kw))
      : permissions
    return filtered.slice(0, limit).map((p) => ({ id: p.id, name: p.name, code: p.code, path: p.path, method: p.method }))
  }],
  ['post', /^\/api\/v1\/permissions\/diagnose$/, (_m, body) => {
    const userId = Number(body.user_id || 1)
    const perm = String(body.permission || 'system:user:list')
    const user = users.find((u) => u.id === userId) ?? users[0]
    const permRow = permissions.find((p) => p.code === perm)
    const userRoles = (user.roles ?? []).map((r) => {
      const pids = rolePermissionIds[r.id] ?? []
      const codes = permissions.filter((p) => pids.includes(p.id)).map((p) => p.code)
      const isSuper = r.code === 'super_admin'
      const matches = isSuper || codes.includes(perm)
      return {
        id: r.id,
        name: r.name,
        code: r.code,
        data_scope: r.data_scope || 'self',
        permission_ids: pids,
        permissions: codes,
        matches,
        match_reason: isSuper ? 'super_admin_bypass' : matches ? 'direct_grant' : 'not_assigned',
      }
    })
    const allowed = userRoles.some((r) => r.matches)
    const effective = Array.from(new Set(userRoles.flatMap((r) => r.permissions)))
    return {
      allowed,
      reason: allowed ? '角色授权命中' : '用户所属角色未分配该权限码',
      requested_permission: perm,
      matched_by: userRoles.find((r) => r.matches)?.code,
      user: { id: user.id, tenant_id: 1, username: user.username, nickname: user.nickname, department_id: user.department_id, status: user.status },
      roles: userRoles,
      effective_permissions: effective,
      package: { bound: true, id: 2, name: '专业版', status: 1, allows_permission: true, has_existing_overrun: false },
      data_scope: { scope: userRoles[0]?.data_scope || 'self', department_id: user.department_id, department_ids: [user.department_id] },
      resource: permRow
        ? { registered: true, id: permRow.id, name: permRow.name, type: permRow.type, path: permRow.path, method: permRow.method }
        : { registered: false },
    }
  }],
  ['get', /^\/api\/v1\/menus\/permission-diagnostics$/, (_m, _b, q) => {
    const perm = q.get('permission') || ''
    return {
      permission: perm,
      menus: menuRows.filter((m) => m.permission === perm).map((m) => ({
        id: m.id,
        title: m.title,
        path: m.path,
        component: m.component,
        parent_id: m.parent_id,
        status: m.status,
        hidden: m.hidden,
        permission: m.permission,
      })),
    }
  }],
  ['get', /^\/api\/v1\/permissions\/tree$/, () => permissions],
  ['get', /^\/api\/v1\/permissions$/, (_m, _b, q) => {
    const kw = (q.get('keyword') || '').trim().toLowerCase()
    const filtered = kw ? permissions.filter((p) => p.name.toLowerCase().includes(kw) || p.code.toLowerCase().includes(kw)) : permissions
    return paged(filtered, q)
  }],
  ['get', /^\/api\/v1\/permissions\/(\d+)$/, (m) => permissions.find((p) => p.id === Number(m[1])) ?? permissions[0]],
  ['post', /^\/api\/v1\/permissions$/, () => unsupported('新增权限点')],
  ['put', /^\/api\/v1\/permissions\/(\d+)$/, () => unsupported('修改权限点')],
  ['delete', /^\/api\/v1\/permissions\/(\d+)$/, () => unsupported('删除权限点')],

  // 菜单 / 部门 / 组织架构图
  ['get', /^\/api\/v1\/menus\/tree$/, () => menuTree()],
  ['get', /^\/api\/v1\/menus$/, () => ({ list: menuTree(), total: menuRows.length })],
  ['get', /^\/api\/v1\/menus\/(\d+)$/, (m) => menuRows.find((x) => x.id === Number(m[1])) ?? menuRows[0]],
  ['post', /^\/api\/v1\/menus$/, () => unsupported('新增菜单')],
  ['put', /^\/api\/v1\/menus\/(\d+)$/, () => unsupported('修改菜单')],
  ['delete', /^\/api\/v1\/menus\/(\d+)$/, () => unsupported('删除菜单')],
  ['get', /^\/api\/v1\/departments\/org-chart$/, () => buildOrgChart()],
  ['get', /^\/api\/v1\/departments\/tree$/, () => buildDeptTree()],
  ['get', /^\/api\/v1\/departments\/all$/, () => ({ list: departments, total: departments.length })],
  ['get', /^\/api\/v1\/departments$/, (_m, _b, q) => paged(departments, q)],
  ['get', /^\/api\/v1\/departments\/(\d+)\/headcounts$/, (m) => deptHeadcounts.filter((h) => h.department_id === Number(m[1]))],
  ['post', /^\/api\/v1\/departments\/(\d+)\/headcounts$/, (m, body) => {
    const deptId = Number(m[1])
    const postId = Number(body.post_id || 0)
    const post = sysPosts.find((p) => p.id === postId)
    const hc: OrgChartHeadcount = {
      id: nextID(),
      department_id: deptId,
      post_id: postId,
      post_name: post?.name ?? '',
      title: String(body.title || '待招岗位'),
      job_level: body.job_level ? String(body.job_level) : undefined,
      status: (String(body.status || 'open') as HeadcountStatus),
      candidate_name: body.candidate_name ? String(body.candidate_name) : undefined,
      remark: body.remark ? String(body.remark) : undefined,
      sort: Number(body.sort || 10),
    }
    deptHeadcounts.push(hc)
    return hc
  }],
  ['put', /^\/api\/v1\/departments\/(\d+)\/headcounts\/(\d+)$/, (m, body) => {
    const i = deptHeadcounts.findIndex((h) => h.id === Number(m[2]))
    if (i >= 0) deptHeadcounts[i] = { ...deptHeadcounts[i], ...body } as OrgChartHeadcount
    return deptHeadcounts[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/departments\/(\d+)\/headcounts\/(\d+)$/, (m) => {
    const i = deptHeadcounts.findIndex((h) => h.id === Number(m[2]))
    if (i >= 0) deptHeadcounts.splice(i, 1)
    return {}
  }],
  ['post', /^\/api\/v1\/departments\/(\d+)\/members$/, (m, body) => {
    const deptId = Number(m[1])
    const userId = Number(body.user_id || 0)
    const idx = dottedMembers.findIndex((x) => x.department_id === deptId && x.user_id === userId)
    const item = {
      department_id: deptId,
      user_id: userId,
      relation_type: (body.relation_type === 'part_time' ? 'part_time' : 'dotted') as 'dotted' | 'part_time',
      role_title: String(body.role_title || '协作支持'),
      sort: Number(body.sort || 1),
    }
    if (idx >= 0) dottedMembers[idx] = item
    else dottedMembers.push(item)
    return {}
  }],
  ['delete', /^\/api\/v1\/departments\/(\d+)\/members\/(\d+)$/, (m) => {
    const deptId = Number(m[1])
    const userId = Number(m[2])
    const idx = dottedMembers.findIndex((x) => x.department_id === deptId && x.user_id === userId)
    if (idx >= 0) dottedMembers.splice(idx, 1)
    return {}
  }],
  ['get', /^\/api\/v1\/departments\/(\d+)$/, (m) => departments.find((x) => x.id === Number(m[1])) ?? departments[0]],
  ['post', /^\/api\/v1\/departments$/, (_m, body) => {
    const d: DemoDepartment = {
      id: nextID(),
      name: String(body.name || '新部门'),
      code: String(body.code || `DEPT_${Date.now()}`),
      parent_id: Number(body.parent_id || 1),
      node_type: (body.node_type as DemoDepartment['node_type']) || 'dept',
      sort: Number(body.sort || 10),
      status: Number(body.status ?? 1),
      leader: body.leader ? String(body.leader) : undefined,
      leader_user_id: body.leader_user_id ? Number(body.leader_user_id) : undefined,
      created_at: now(),
    }
    departments.push(d)
    return d
  }],
  ['put', /^\/api\/v1\/departments\/(\d+)$/, (m, body) => {
    const i = departments.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) departments[i] = { ...departments[i], ...body } as DemoDepartment
    return departments[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/departments\/(\d+)$/, (m) => {
    const i = departments.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) departments.splice(i, 1)
    return {}
  }],

  // 字典 / 公告
  ['get', /^\/api\/v1\/dict-types\/all$/, () => ({ list: dictTypes, total: dictTypes.length })],
  ['get', /^\/api\/v1\/dict-types$/, (_m, _b, q) => paged(dictTypes, q)],
  ['get', /^\/api\/v1\/dict-types\/(\d+)\/items$/, (m) => {
    const list = dictItems.filter((d) => d.dict_type_id === Number(m[1]))
    return { list, total: list.length }
  }],
  ['get', /^\/api\/v1\/dict-types\/(\d+)$/, (m) => dictTypes.find((x) => x.id === Number(m[1])) ?? dictTypes[0]],
  ['post', /^\/api\/v1\/dict-types$/, (_m, body) => {
    const d = { id: nextID(), status: 1, created_at: now(), ...body } as (typeof dictTypes)[0]
    dictTypes.push(d)
    return d
  }],
  ['put', /^\/api\/v1\/dict-types\/(\d+)$/, (m, body) => {
    const i = dictTypes.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) dictTypes[i] = { ...dictTypes[i], ...body }
    return dictTypes[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/dict-types\/(\d+)$/, (m) => {
    const i = dictTypes.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) dictTypes.splice(i, 1)
    return {}
  }],
  ['get', /^\/api\/v1\/dict-items$/, (_m, _b, q) => {
    const tid = Number(q.get('type_id') || q.get('dict_type_id') || 0)
    return paged(tid ? dictItems.filter((d) => d.dict_type_id === tid) : dictItems, q)
  }],
  ['get', /^\/api\/v1\/dicts\/([^/]+)$/, (m) => {
    const dt = dictTypes.find((t) => t.code === decodeURIComponent(m[1]))
    return dt ? dictItems.filter((d) => d.dict_type_id === dt.id) : []
  }],
  ['get', /^\/api\/v1\/dicts$/, (_m, _b, q) => {
    const codes = (q.get('codes') || '').split(',').map((s) => s.trim()).filter(Boolean)
    const out: Record<string, typeof dictItems> = {}
    for (const code of codes) {
      const dt = dictTypes.find((t) => t.code === code)
      out[code] = dt ? dictItems.filter((d) => d.dict_type_id === dt.id) : []
    }
    return out
  }],
  ['post', /^\/api\/v1\/dict-items$/, (_m, body) => {
    const d = { id: nextID(), sort: 99, status: 1, created_at: now(), updated_at: now(), ...body } as (typeof dictItems)[0]
    dictItems.push(d)
    return d
  }],
  ['put', /^\/api\/v1\/dict-items\/(\d+)$/, (m, body) => {
    const i = dictItems.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) dictItems[i] = { ...dictItems[i], ...body, updated_at: now() }
    return dictItems[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/dict-items\/(\d+)$/, (m) => {
    const i = dictItems.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) dictItems.splice(i, 1)
    return {}
  }],

  // 公告
  ['get', /^\/api\/v1\/notices\/dashboard-summary$/, () => ({
    menu_count: menuRows.length,
    online_count: onlineUsers.length,
    notices: notices.filter((n) => n.status === 1),
  })],
  ['get', /^\/api\/v1\/notices\/active$/, () => notices.filter((n) => n.status === 1)],
  ['get', /^\/api\/v1\/notices$/, (_m, _b, q) => paged(notices, q)],
  ['get', /^\/api\/v1\/notices\/(\d+)$/, (m) => notices.find((x) => x.id === Number(m[1])) ?? notices[0]],
  ['post', /^\/api\/v1\/notices$/, (_m, body) => {
    const n = { id: nextID(), type: 1, status: 1, created_at: now(), ...body } as (typeof notices)[0]
    notices.unshift(n)
    return n
  }],
  ['put', /^\/api\/v1\/notices\/(\d+)\/status$/, (m, body) => {
    const n = notices.find((x) => x.id === Number(m[1]))
    if (n) n.status = Number(body.status ?? n.status)
    return n ?? {}
  }],
  ['put', /^\/api\/v1\/notices\/(\d+)$/, (m, body) => {
    const i = notices.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) notices[i] = { ...notices[i], ...body }
    return notices[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/notices\/(\d+)$/, (m) => {
    const i = notices.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) notices.splice(i, 1)
    return {}
  }],

  // 日志 / 审计哈希链 / 安全事件 / 登录安全 / 在线用户
  ['get', /^\/api\/v1\/login-logs\/last$/, () => loginLogs[0]],
  ['get', /^\/api\/v1\/login-logs\/export$/, () => makeCsvBlob(['id', 'username', 'ip', 'location', 'status', 'created_at'], loginLogs.map((l) => [l.id, l.username, l.ip, l.location, l.status, l.created_at]))],
  ['get', /^\/api\/v1\/login-logs\/trend$/, (_m, _b, q) => {
    const days = Number(q.get('days') || 14)
    return Array.from({ length: days }, (_, i) => {
      const d = new Date()
      d.setDate(d.getDate() - (days - 1 - i))
      const count = 6 + ((i * 7) % 12)
      const failed = i % 4 === 2 ? 2 : 0
      return { date: d.toISOString().slice(0, 10), count, success: count - failed, failed }
    })
  }],
  ['get', /^\/api\/v1\/login-logs\/stats$/, () => ({
    total: loginLogs.length,
    success: loginLogs.filter((l) => l.status === 1).length,
    failed: loginLogs.filter((l) => l.status === 0).length,
    today_users: 3,
    by_device: { Desktop: 18, Mobile: 5 },
    by_browser: { Chrome: 11, Safari: 7, Edge: 5 },
  })],
  ['get', /^\/api\/v1\/login-logs\/geo$/, () => [
    { location: '广东省 深圳市 电信', province: '广东省', city: '深圳市', total: 42, success: 40, failed: 2 },
    { location: '广东省 广州市 联通', province: '广东省', city: '广州市', total: 28, success: 27, failed: 1 },
    { location: '北京 北京市 联通', province: '北京', city: '北京市', total: 35, success: 34, failed: 1 },
    { location: '上海 上海市 电信', province: '上海', city: '上海市', total: 26, success: 26, failed: 0 },
    { location: '浙江省 杭州市 电信', province: '浙江省', city: '杭州市', total: 19, success: 18, failed: 1 },
    { location: '江苏省 南京市 移动', province: '江苏省', city: '南京市', total: 14, success: 14, failed: 0 },
    { location: '四川省 成都市 电信', province: '四川省', city: '成都市', total: 12, success: 11, failed: 1 },
    { location: '湖北省 武汉市 联通', province: '湖北省', city: '武汉市', total: 9, success: 9, failed: 0 },
    { location: '陕西省 西安市 移动', province: '陕西省', city: '西安市', total: 7, success: 5, failed: 2 },
    { location: 'Singapore', province: 'Singapore', city: '', total: 5, success: 5, failed: 0 },
    { location: '内网', province: '内网', city: '', total: 4, success: 4, failed: 0 },
  ]],
  ['get', /^\/api\/v1\/login-logs\/my$/, (_m, _b, q) => paged(loginLogs.filter((l) => l.username === 'admin'), q)],
  ['get', /^\/api\/v1\/login-logs$/, (_m, _b, q) => paged(loginLogs, q)],
  ['delete', /^\/api\/v1\/login-logs\/clear$/, () => unsupported('清空日志')],
  ['get', /^\/api\/v1\/operation-logs\/stats$/, () => ({
    total: operationLogs.length,
    error_count: operationLogs.filter((l) => l.status >= 400).length,
    by_module: { 用户管理: 5, 角色管理: 5, 通知公告: 4, 菜单管理: 4 },
    by_method: { GET: 5, POST: 5, PUT: 4, DELETE: 4 },
  })],
  ['get', /^\/api\/v1\/operation-logs\/export$/, () => makeCsvBlob(['id', 'username', 'method', 'path', 'status', 'latency', 'created_at'], operationLogs.map((l) => [l.id, l.username, l.method, l.path, l.status, l.latency, l.created_at]))],
  ['get', /^\/api\/v1\/operation-logs\/(\d+)$/, (m) => operationLogs.find((x) => x.id === Number(m[1])) ?? operationLogs[0]],
  ['get', /^\/api\/v1\/operation-logs$/, (_m, _b, q) => paged(operationLogs, q)],
  ['delete', /^\/api\/v1\/operation-logs\/clear$/, () => unsupported('清空日志')],
  ['get', /^\/api\/v1\/logs\/audit\/verify-chain$/, () => ({
    checked: auditLogs.length,
    sealed_count: auditLogs.length,
    legacy_unhashed: 0,
    valid: true,
    broken_ids: [],
    head_hash: auditLogs[0]?.entry_hash ?? '',
    verified_at: now(),
  })],
  ['post', /^\/api\/v1\/logs\/audit\/seal-chain$/, () => ({
    sealed_count: auditLogs.length,
    head_hash: auditLogs[0]?.entry_hash ?? '',
    sealed_at: now(),
  })],
  ['get', /^\/api\/v1\/logs\/audit\/export$/, () => makeCsvBlob(['id', 'actor_id', 'action', 'target_type', 'target_id', 'summary', 'created_at'], auditLogs.map((l) => [l.id, l.actor_id, l.action, l.target_type, l.target_id, l.summary, l.created_at]))],
  ['get', /^\/api\/v1\/logs\/audit$/, (_m, _b, q) => {
    const action = q.get('action') || ''
    const targetType = q.get('target_type') || ''
    const kw = (q.get('keyword') || '').trim().toLowerCase()
    const filtered = auditLogs.filter((l) => {
      if (action && l.action !== action) return false
      if (targetType && l.target_type !== targetType) return false
      if (kw && !`${l.actor_id} ${l.action} ${l.target_type} ${l.target_id} ${l.summary}`.toLowerCase().includes(kw)) return false
      return true
    })
    const p = paged(filtered, q)
    return {
      items: p.list,
      pagination: { page: p.page, page_size: p.page_size, total: p.total },
      facets: {
        actions: ['create', 'update', 'delete', 'export'],
        target_types: ['system_setting', 'oauth2_client', 'role', 'audit_log', 'user'],
        actor_types: ['operator', 'system'],
      },
    }
  }],
  ['get', /^\/api\/v1\/security-events$/, (_m, _b, q) => {
    const severity = q.get('severity') || ''
    const rule = q.get('rule') || ''
    const filtered = securityEvents.filter((e) => (!severity || e.severity === severity) && (!rule || e.rule === rule))
    return paged(filtered, q)
  }],
  ['get', /^\/api\/v1\/login-risk-events$/, (_m, _b, q) => {
    const reason = q.get('reason') || ''
    const processed = q.get('processed')
    const filtered = loginRiskEvents.filter((e) => {
      if (reason && e.reason !== reason) return false
      if (processed === 'true' && !e.processed) return false
      if (processed === 'false' && e.processed) return false
      return true
    })
    return paged(filtered, q)
  }],
  ['post', /^\/api\/v1\/login-risk-events\/(\d+)\/process$/, (m) => {
    const ev = loginRiskEvents.find((e) => e.id === Number(m[1]))
    if (ev) {
      ev.processed = true
      ev.processed_by = 1
      ev.processed_at = now()
    }
    return { id: Number(m[1]) }
  }],
  ['get', /^\/api\/v1\/login-security\/blocked-ips$/, () => ({ items: [...blockedIPs] })],
  ['delete', /^\/api\/v1\/login-security\/blocked-ips\/([^/]+)$/, (m) => {
    const ip = decodeURIComponent(m[1])
    const i = blockedIPs.findIndex((b) => b.ip === ip)
    if (i >= 0) blockedIPs.splice(i, 1)
    return { ip }
  }],
  ['get', /^\/api\/v1\/online-users\/count$/, () => ({ count: onlineUsers.length })],
  ['get', /^\/api\/v1\/online-users$/, (_m, _b, q) => paged(onlineUsers, q)],
  ['delete', /^\/api\/v1\/online-users\//, () => unsupported('强制下线')],

  // 岗位 / 错误码 / 短信
  ['get', /^\/api\/v1\/posts\/all$/, (_m, _b, q) => {
    const st = q.get('status')
    return st === null ? sysPosts : sysPosts.filter((p) => p.status === Number(st))
  }],
  ['get', /^\/api\/v1\/posts$/, (_m, _b, q) => paged(sysPosts, q)],
  ['get', /^\/api\/v1\/posts\/(\d+)$/, (m) => sysPosts.find((p) => p.id === Number(m[1])) ?? sysPosts[0]],
  ['post', /^\/api\/v1\/posts$/, (_m, body) => {
    const p = { id: nextID(), tenant_id: 1, sort: 0, status: 1, remark: '', created_at: now(), ...body } as (typeof sysPosts)[0]
    sysPosts.push(p)
    return p
  }],
  ['put', /^\/api\/v1\/posts\/(\d+)$/, (m, body) => {
    const i = sysPosts.findIndex((p) => p.id === Number(m[1]))
    if (i >= 0) sysPosts[i] = { ...sysPosts[i], ...body }
    return sysPosts[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/posts\/(\d+)$/, (m) => {
    const i = sysPosts.findIndex((p) => p.id === Number(m[1]))
    if (i >= 0) sysPosts.splice(i, 1)
    return {}
  }],
  ['get', /^\/api\/v1\/error-codes\/all$/, () => errorCodes.filter((e) => e.status === 1)],
  ['get', /^\/api\/v1\/error-codes$/, (_m, _b, q) => paged(errorCodes, q)],
  ['get', /^\/api\/v1\/error-codes\/(\d+)$/, (m) => errorCodes.find((e) => e.id === Number(m[1])) ?? errorCodes[0]],
  ['post', /^\/api\/v1\/error-codes$/, (_m, body) => {
    const e = { id: nextID(), memo: '', scope: 'global', status: 1, created_at: now(), updated_at: now(), ...body } as (typeof errorCodes)[0]
    errorCodes.unshift(e)
    return e
  }],
  ['put', /^\/api\/v1\/error-codes\/(\d+)$/, (m, body) => {
    const i = errorCodes.findIndex((e) => e.id === Number(m[1]))
    if (i >= 0) errorCodes[i] = { ...errorCodes[i], ...body, code: errorCodes[i].code, updated_at: now() }
    return errorCodes[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/error-codes\/(\d+)$/, (m) => {
    const i = errorCodes.findIndex((e) => e.id === Number(m[1]))
    if (i >= 0) errorCodes.splice(i, 1)
    return {}
  }],
  ['get', /^\/api\/v1\/sms\/channels\/enabled$/, () => smsChannels.filter((c) => c.status === 1)],
  ['get', /^\/api\/v1\/sms\/channels$/, (_m, _b, q) => paged(smsChannels, q)],
  ['post', /^\/api\/v1\/sms\/channels$/, (_m, body) => {
    const c = { id: nextID(), tenant_id: 1, config: {}, status: 1, remark: '', created_at: now(), updated_at: now(), ...body } as DemoSmsChannel
    smsChannels.push(c)
    return c
  }],
  ['put', /^\/api\/v1\/sms\/channels\/(\d+)\/status$/, (m, body) => {
    const c = smsChannels.find((x) => x.id === Number(m[1]))
    if (c) c.status = Number(body.status ?? c.status)
    return {}
  }],
  ['put', /^\/api\/v1\/sms\/channels\/(\d+)$/, (m, body) => {
    const i = smsChannels.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) smsChannels[i] = { ...smsChannels[i], ...body, updated_at: now() }
    return smsChannels[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/sms\/channels\/(\d+)$/, (m) => {
    const i = smsChannels.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) smsChannels.splice(i, 1)
    return {}
  }],
  ['get', /^\/api\/v1\/sms\/templates$/, (_m, _b, q) => paged(smsTemplates, q)],
  ['post', /^\/api\/v1\/sms\/templates$/, (_m, body) => {
    const t = { id: nextID(), tenant_id: 1, type: 1, provider_template_id: '', status: 1, remark: '', created_at: now(), updated_at: now(), ...body } as (typeof smsTemplates)[0]
    smsTemplates.push(t)
    return t
  }],
  ['put', /^\/api\/v1\/sms\/templates\/(\d+)\/status$/, (m, body) => {
    const t = smsTemplates.find((x) => x.id === Number(m[1]))
    if (t) t.status = Number(body.status ?? t.status)
    return {}
  }],
  ['put', /^\/api\/v1\/sms\/templates\/(\d+)$/, (m, body) => {
    const i = smsTemplates.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) smsTemplates[i] = { ...smsTemplates[i], ...body, updated_at: now() }
    return smsTemplates[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/sms\/templates\/(\d+)$/, (m) => {
    const i = smsTemplates.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) smsTemplates.splice(i, 1)
    return {}
  }],
  ['get', /^\/api\/v1\/sms\/logs$/, (_m, _b, q) => paged(smsLogs, q)],
  ['post', /^\/api\/v1\/sms\/send$/, (_m, body) => {
    const tpl = smsTemplates.find((t) => t.code === String(body.template_code || ''))
    const params = (body.params as Record<string, string>) ?? {}
    let content = tpl?.content ?? '演示模式测试短信'
    Object.entries(params).forEach(([k, v]) => { content = content.split(`{${k}}`).join(v) })
    const log: DemoSmsLog = {
      id: nextID(),
      tenant_id: 1,
      mobile: String(body.mobile || ''),
      template_code: String(body.template_code || ''),
      content,
      params,
      channel_id: tpl?.channel_id ?? 1,
      channel_name: smsChannels.find((c) => c.id === (tpl?.channel_id ?? 1))?.name ?? '联调直通（debug）',
      provider: 'debug',
      status: 'success',
      provider_msg_id: '',
      error: '',
      created_at: now(),
      updated_at: now(),
    }
    smsLogs.unshift(log)
    return { log_id: log.id, status: log.status, content: log.content }
  }],

  // 系统设置与快照（snapshots 子路由必须位于 system-settings/:key 通配之前！）
  ['get', /^\/api\/v1\/system-settings\/snapshots$/, (_m, _b, q) => {
    const limit = Math.max(1, Number(q.get('limit') || 50))
    return settingSnapshots.slice(0, limit)
  }],
  ['post', /^\/api\/v1\/system-settings\/snapshots$/, (_m, body) => {
    const snapshotJson: Record<string, Record<string, unknown>> = {}
    for (const s of settings) snapshotJson[s.setting_key] = { ...s.value_json }
    const snap: DemoSettingSnapshot = {
      id: nextID(),
      scope: 'platform',
      name: String(body.name || `快照 #${settingSnapshots.length + 1}`),
      remark: String(body.remark || ''),
      snapshot_json: snapshotJson,
      item_count: Object.keys(snapshotJson).length,
      created_by: 1,
      created_by_name: '演示管理员',
      created_at: now(),
    }
    settingSnapshots.unshift(snap)
    return snap
  }],
  ['post', /^\/api\/v1\/system-settings\/snapshots\/(\d+)\/rollback$/, (m) => {
    const snap = settingSnapshots.find((s) => s.id === Number(m[1]))
    if (!snap) throw new DemoError(404, '配置快照不存在')
    const keys = Object.keys(snap.snapshot_json)
    for (const key of keys) {
      const i = settings.findIndex((s) => s.setting_key === key)
      const row = { setting_key: key, value_json: { ...snap.snapshot_json[key] }, updated_at: now() }
      if (i >= 0) settings[i] = row
      else settings.push(row)
    }
    return { snapshot_id: snap.id, snapshot_name: snap.name, restored_count: keys.length, restored_keys: keys }
  }],
  ['delete', /^\/api\/v1\/system-settings\/snapshots\/(\d+)$/, (m) => {
    const i = settingSnapshots.findIndex((s) => s.id === Number(m[1]))
    if (i >= 0) settingSnapshots.splice(i, 1)
    return {}
  }],
  ['get', /^\/api\/v1\/system-settings$/, (_m, _b, q) => {
    const group = q.get('group') || ''
    return group ? settings.filter((s) => s.setting_key.startsWith(`${group}.`) || s.setting_key === group) : settings
  }],
  ['get', /^\/api\/v1\/system-settings\/([^/]+)$/, (m) => settings.find((s) => s.setting_key === decodeURIComponent(m[1])) ?? { setting_key: decodeURIComponent(m[1]), value_json: {} }],
  ['put', /^\/api\/v1\/system-settings\/([^/]+)$/, (m, body) => {
    const key = decodeURIComponent(m[1])
    const i = settings.findIndex((s) => s.setting_key === key)
    const row = { setting_key: key, value_json: (body.value_json as Record<string, unknown>) ?? {}, updated_at: now() }
    if (i >= 0) settings[i] = row
    else settings.push(row)
    return row
  }],
  ['post', /^\/api\/v1\/system-settings\/batch$/, () => ({})],
  ['delete', /^\/api\/v1\/system-settings\/([^/]+)$/, (m) => {
    const key = decodeURIComponent(m[1])
    const i = settings.findIndex((s) => s.setting_key === key)
    if (i >= 0) settings.splice(i, 1)
    return {}
  }],
  ['get', /^\/api\/v1\/tenant-settings$/, () => tenantSettings],
  ['put', /^\/api\/v1\/tenant-settings\/([^/]+)$/, (m, body) => {
    const key = decodeURIComponent(m[1])
    const i = tenantSettings.findIndex((s) => s.setting_key === key)
    const row = { setting_key: key, value_json: (body.value_json as Record<string, unknown>) ?? {}, updated_at: now() }
    if (i >= 0) tenantSettings[i] = row
    else tenantSettings.push(row)
    return row
  }],
  ['delete', /^\/api\/v1\/tenant-settings\/([^/]+)$/, (m) => {
    const key = decodeURIComponent(m[1])
    const i = tenantSettings.findIndex((s) => s.setting_key === key)
    if (i >= 0) tenantSettings.splice(i, 1)
    return {}
  }],

  // 租户与租户套餐
  ['get', /^\/api\/v1\/tenants$/, (_m, _b, q) => paged(tenants, q)],
  ['get', /^\/api\/v1\/tenants\/(\d+)$/, (m) => {
    const tenant = tenants.find((t) => t.id === Number(m[1])) ?? tenants[0]
    return { tenant, user_count: users.length }
  }],
  ['post', /^\/api\/v1\/tenants$/, () => unsupported('新增租户')],
  ['put', /^\/api\/v1\/tenants\/(\d+)$/, () => unsupported('修改租户')],
  ['delete', /^\/api\/v1\/tenants\/(\d+)$/, () => unsupported('删除租户')],
  ['get', /^\/api\/v1\/tenant-packages\/all$/, () => tenantPackages],
  ['get', /^\/api\/v1\/tenant-packages$/, (_m, _b, q) => paged(tenantPackages, q)],
  ['get', /^\/api\/v1\/tenant-packages\/(\d+)$/, (m) => tenantPackages.find((p) => p.id === Number(m[1])) ?? tenantPackages[0]],
  ['post', /^\/api\/v1\/tenant-packages$/, (_m, body) => {
    const p: DemoTenantPackage = {
      id: nextID(),
      name: String(body.name || '新套餐'),
      permission_codes: Array.isArray(body.permission_codes) ? body.permission_codes.map(String) : [],
      storage_quota_mb: Number(body.storage_quota_mb || 2048),
      status: Number(body.status ?? 1),
      remark: String(body.remark || ''),
      created_at: now(),
      updated_at: now(),
    }
    tenantPackages.unshift(p)
    return p
  }],
  ['put', /^\/api\/v1\/tenant-packages\/(\d+)$/, (m, body) => {
    const i = tenantPackages.findIndex((p) => p.id === Number(m[1]))
    if (i >= 0) tenantPackages[i] = { ...tenantPackages[i], ...body, updated_at: now() } as DemoTenantPackage
    return tenantPackages[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/tenant-packages\/(\d+)$/, (m) => {
    const i = tenantPackages.findIndex((p) => p.id === Number(m[1]))
    if (i >= 0) tenantPackages.splice(i, 1)
    return {}
  }],

  // 天气
  ['get', /^\/api\/v1\/system\/weather$/, () => ({
    city: '深圳市',
    adcode: '440300',
    weather: '晴',
    temperature: '27',
    humidity: '62',
    wind_dir: '东南',
    wind_power: '≤3',
    report_time: now().slice(0, 19).replace('T', ' '),
    temp_high: '30',
    temp_low: '25',
  })],

  // 代码生成器（v2.2.0 现代化 CodegenPlan 契约）
  ['get', /^\/api\/v1\/codegen\/capabilities$/, () => ({ preview_enabled: true, download_enabled: false, write_enabled: false })],
  ['get', /^\/api\/v1\/codegen\/tables$/, () => ({ list: codegenTables, total: codegenTables.length })],
  ['get', /^\/api\/v1\/codegen\/tables\/([^/]+)\/schema$/, (m) => buildCodegenSchema(decodeURIComponent(m[1]))],
  ['get', /^\/api\/v1\/codegen\/tables\/[^/]+\/columns$/, () => ({ list: codegenColumns, total: codegenColumns.length })],
  ['post', /^\/api\/v1\/codegen\/preview$/, (_m, body) => buildCodegenPlan(body as Partial<CodegenRequest>)],
  ['post', /^\/api\/v1\/codegen\/download$/, () => unsupported('zip 下载')],
  ['post', /^\/api\/v1\/codegen\/write$/, () => unsupported('直接写入代码仓')],

  // 边缘证书
  ['get', /^\/api\/v1\/edge-certs\/capabilities$/, () => demoEdgeCertCapabilities],
  ['get', /^\/api\/v1\/edge-certs$/, () => [...demoEdgeCerts]],
  ['post', /^\/api\/v1\/edge-certs$/, (_m, body) => {
    const id = nextID()
    const item: EdgeCert = {
      id,
      domain: String(body.domain || `app-${id}.demo.example`),
      email: String(body.email || 'ops@gopherforge.example'),
      provider: 'letsencrypt',
      is_staging: Boolean(body.is_staging),
      certificate: { status: 'pending', has_certificate: false },
      issuance: { status: 'idle' },
      deployment: { mode: String(body.deployment_mode || 'traefik_file'), provider: String(body.deployment_provider || 'traefik'), status: 'pending' },
      renewal: { status: 'idle', auto_enabled: body.auto_renew_enabled !== false },
      serving: { status: 'unknown' },
      active_task: null,
      created_at: now(),
      updated_at: now(),
    }
    demoEdgeCerts.unshift(item)
    return item
  }],
  ['post', /^\/api\/v1\/edge-certs\/(\d+)\/(issue|renew|deploy|probe)$/, (m) => {
    const certId = Number(m[1])
    const kind = m[2] as EdgeCertTask['kind']
    const task: EdgeCertTask = {
      id: nextID(),
      certificate_id: certId,
      kind,
      status: 'succeeded',
      step: `${kind}_completed_demo`,
      environment: 'production',
      attempt_count: 1,
      created_at: now(),
      started_at: now(),
      finished_at: now(),
    }
    demoEdgeCertTasks.unshift(task)
    return { task, reused: false }
  }],
  ['get', /^\/api\/v1\/edge-certs\/(\d+)\/tasks\/(\d+)$/, (m) => demoEdgeCertTasks.find((t) => t.id === Number(m[2])) ?? demoEdgeCertTasks[0]],
  ['get', /^\/api\/v1\/edge-certs\/(\d+)\/tasks$/, (m) => ({ list: demoEdgeCertTasks.filter((t) => t.certificate_id === Number(m[1])) })],
  ['get', /^\/api\/v1\/edge-certs\/(\d+)\/certificate$/, () => new Blob(['-----BEGIN CERTIFICATE-----\nDEMO-CERTIFICATE-PLACEHOLDER\n-----END CERTIFICATE-----\n'], { type: 'application/x-pem-file' })],
  ['post', /^\/api\/v1\/edge-certs\/(\d+)\/export$/, () => unsupported('导出真实私钥')],
  ['delete', /^\/api\/v1\/edge-certs\/(\d+)$/, (m) => {
    const i = demoEdgeCerts.findIndex((c) => c.id === Number(m[1]))
    if (i >= 0) demoEdgeCerts.splice(i, 1)
    return {}
  }],

  // Webhook 订阅与投递记录
  ['get', /^\/api\/v1\/webhooks$/, (_m, _b, q) => paged(demoWebhooks, q)],
  ['post', /^\/api\/v1\/webhooks\/verify-signature$/, (_m, body) => {
    const ts = Number(body.timestamp || Math.floor(Date.now() / 1000))
    const expected = 'sha256=demo_hmac_9f86d081884c7d659a2feaa0c55ad015a3bf4f1b'
    const provided = Boolean(body.signature && String(body.signature).trim())
    return {
      valid: !provided || String(body.signature).trim() === expected,
      signature_provided: provided,
      expected_signature: expected,
      timestamp: ts,
      signed_content_preview: `${ts}.${String(body.payload || '{}').slice(0, 120)}`,
      headers: { 'X-Webhook-Timestamp': String(ts), 'X-Webhook-Signature': expected },
    }
  }],
  ['post', /^\/api\/v1\/webhooks$/, (_m, body) => {
    const sub: WebhookSubscription = {
      id: nextID(),
      tenant_id: 1,
      name: String(body.name || '新 Webhook 订阅'),
      endpoint_url: String(body.endpoint_url || 'https://hooks.demo.example/events'),
      event_actions: Array.isArray(body.event_actions) ? body.event_actions.map(String) : ['*'],
      status: Number(body.status ?? 1),
      consecutive_failures: 0,
      created_at: now(),
      updated_at: now(),
    }
    demoWebhooks.unshift(sub)
    return { subscription: sub, secret: 'whsec_demo_placeholder_secret_only' }
  }],
  ['put', /^\/api\/v1\/webhooks\/(\d+)$/, (m, body) => {
    const i = demoWebhooks.findIndex((w) => w.id === Number(m[1]))
    if (i < 0) throw new DemoError(404, 'Webhook 订阅不存在')
    demoWebhooks[i] = { ...demoWebhooks[i], ...body, updated_at: now() } as WebhookSubscription
    return demoWebhooks[i]
  }],
  ['post', /^\/api\/v1\/webhooks\/(\d+)\/reset-secret$/, (m) => {
    const sub = demoWebhooks.find((w) => w.id === Number(m[1])) ?? demoWebhooks[0]
    return { subscription: sub, secret: 'whsec_demo_rotated_secret_placeholder' }
  }],
  ['delete', /^\/api\/v1\/webhooks\/(\d+)$/, (m) => {
    const i = demoWebhooks.findIndex((w) => w.id === Number(m[1]))
    if (i >= 0) demoWebhooks.splice(i, 1)
    return {}
  }],
  ['get', /^\/api\/v1\/webhook-deliveries$/, (_m, _b, q) => {
    const subId = Number(q.get('subscription_id') || 0)
    const filtered = subId ? demoWebhookDeliveries.filter((d) => d.subscription_id === subId) : demoWebhookDeliveries
    return paged(filtered, q)
  }],
  ['post', /^\/api\/v1\/webhook-deliveries\/(\d+)\/redeliver$/, (m) => {
    const d = demoWebhookDeliveries.find((x) => x.id === Number(m[1])) ?? demoWebhookDeliveries[0]
    d.status = 'sent'
    d.attempts += 1
    d.response_status = 200
    d.last_error = undefined
    d.delivered_at = now()
    return d
  }],
]
