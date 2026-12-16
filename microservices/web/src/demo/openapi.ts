export const demoOpenApiSpec = {
  openapi: '3.1.0',
  info: {
    title: 'GopherForge Platform OpenAPI (Demo)',
    description: '全平台 12 业务域聚合 OpenAPI 3.1 规范（演示模式内置快照，支持在线调试）',
    version: '2.3.0',
  },
  tags: [
    { name: 'auth', description: '认证、Passkey、OTP 与企业 SSO' },
    { name: 'oauth2', description: 'OAuth2 / OIDC 授权服务与设备授权' },
    { name: 'identity', description: '用户、角色、权限、部门与租户' },
    { name: 'system', description: '系统配置、快照、字典、公告、Webhook 与边缘证书' },
    { name: 'audit', description: '审计哈希链、操作日志、登录日志与安全事件' },
    { name: 'file', description: '文件管理、分片续传与孤儿清理' },
    { name: 'monitor', description: '服务器/数据库/Redis 监控、定时任务、告警与网关' },
    { name: 'bpm', description: '审批流定义、动态表单发起、待办与实例' },
    { name: 'ticket', description: '工单中心、SLA 策略、路由规则与效能分析' },
    { name: 'ai', description: 'AI 模型、知识库 RAG、配额用量与 Agent Kernel' },
    { name: 'im', description: '在线客服坐席工作台、站点、技能组与质检' },
    { name: 'cc', description: '呼叫中心话单、FreeSWITCH 管控、外呼活动与计费' },
    { name: 'notify', description: '站内信、通知模板、Outbox 与偏好设置' },
  ],
  paths: {
    '/api/v1/captcha': {
      get: { tags: ['auth'], summary: '获取图形验证码', operationId: 'authGetCaptcha', security: [], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/login': {
      post: { tags: ['auth'], summary: '账号密码登录', operationId: 'authLogin', security: [], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/user/me': {
      get: { tags: ['auth'], summary: '获取当前登录用户信息', operationId: 'authGetCurrentUser', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/auth/passkeys': {
      get: { tags: ['auth'], summary: '查询我的 Passkey 凭证', operationId: 'authListPasskeys', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/auth/sso/admin/providers': {
      get: { tags: ['auth'], summary: '查询企业 SSO 身份源列表', operationId: 'ssoListProviders', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/oauth2/clients': {
      get: { tags: ['oauth2'], summary: '查询 OAuth2 应用列表', operationId: 'oauth2ListClients', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
      post: { tags: ['oauth2'], summary: '新建 OAuth2 应用', operationId: 'oauth2CreateClient', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/oauth2/catalog': {
      get: { tags: ['oauth2'], summary: '获取 OAuth2 Scope 与授权模式目录', operationId: 'oauth2GetCatalog', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/users': {
      get: {
        tags: ['identity'],
        summary: '分页查询用户列表',
        operationId: 'identityListUsers',
        security: [{ BearerAuth: [] }],
        parameters: [
          { name: 'page', in: 'query', schema: { type: 'integer' } },
          { name: 'page_size', in: 'query', schema: { type: 'integer' } },
          { name: 'keyword', in: 'query', schema: { type: 'string' } },
        ],
        responses: { '200': { description: 'OK' } },
      },
    },
    '/api/v1/roles': {
      get: { tags: ['identity'], summary: '分页查询角色列表', operationId: 'identityListRoles', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/departments/org-chart': {
      get: { tags: ['identity'], summary: '获取组织架构图与编制汇总', operationId: 'identityGetOrgChart', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/permissions/diagnose': {
      post: { tags: ['identity'], summary: '执行用户权限链路诊断', operationId: 'identityDiagnosePermission', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/system-settings': {
      get: { tags: ['system'], summary: '获取平台配置项列表', operationId: 'systemListSettings', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/system-settings/snapshots': {
      get: { tags: ['system'], summary: '查询系统配置版本快照', operationId: 'systemListSettingSnapshots', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
      post: { tags: ['system'], summary: '创建系统配置快照', operationId: 'systemCreateSettingSnapshot', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/webhooks': {
      get: { tags: ['system'], summary: '查询 Webhook 订阅列表', operationId: 'systemListWebhooks', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/edge-certs': {
      get: { tags: ['system'], summary: '查询边缘 TLS 证书列表', operationId: 'systemListEdgeCerts', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/logs/audit': {
      get: { tags: ['audit'], summary: '查询审计日志与 Facets', operationId: 'auditListLogs', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/logs/audit/verify-chain': {
      get: { tags: ['audit'], summary: '校验审计日志防篡改哈希链', operationId: 'auditVerifyChain', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/files/stats': {
      get: { tags: ['file'], summary: '获取文件存储与配额统计', operationId: 'fileGetStats', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/monitor/services': {
      get: { tags: ['monitor'], summary: '探测全部微服务就绪健康状态', operationId: 'monitorGetServicesHealth', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/monitor/gateway': {
      get: { tags: ['monitor'], summary: '获取网关路由、指标与限流策略总览', operationId: 'monitorGetGatewayOverview', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/monitor/alert-summary': {
      get: { tags: ['monitor'], summary: '获取告警引擎实时汇总', operationId: 'monitorGetAlertSummary', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/bpm/tasks/todo': {
      get: { tags: ['bpm'], summary: '查询我的审批待办列表', operationId: 'bpmListTodoTasks', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/bpm/stats': {
      get: { tags: ['bpm'], summary: '获取审批中心统计与节点瓶颈分析', operationId: 'bpmGetStats', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/ticket/tickets': {
      get: { tags: ['ticket'], summary: '分页查询工单列表', operationId: 'ticketList', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/ticket/analytics': {
      get: { tags: ['ticket'], summary: '获取工单多维统计分析', operationId: 'ticketGetAnalytics', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/ai/agent-kernel/agents': {
      get: { tags: ['ai'], summary: '查询 Agent 定义列表', operationId: 'aiListAgents', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/ai/kb/documents': {
      get: { tags: ['ai'], summary: '查询知识库文档列表', operationId: 'aiListKbDocuments', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/im/agent/conversations': {
      get: { tags: ['im'], summary: '查询在线客服会话列表', operationId: 'imListConversations', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/im/agent/stats': {
      get: { tags: ['im'], summary: '获取客服坐席与机器人拦截统计', operationId: 'imGetStats', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/cc/calls': {
      get: { tags: ['cc'], summary: '分页查询呼叫中心话单', operationId: 'ccListCalls', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/cc/reports/overview': {
      get: { tags: ['cc'], summary: '获取呼叫中心综合报表', operationId: 'ccGetReportOverview', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/notify/messages': {
      get: { tags: ['notify'], summary: '查询站内信消息列表', operationId: 'notifyListMessages', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
    '/api/v1/notify/analytics': {
      get: { tags: ['notify'], summary: '获取消息投递渠道效能报表', operationId: 'notifyGetAnalytics', security: [{ BearerAuth: [] }], responses: { '200': { description: 'OK' } } },
    },
  },
}
