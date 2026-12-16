import type { AIGatewayKey } from '@/api/ai/gateway'
import type { AIModel } from '@/api/ai/model'
import type { AIQuota } from '@/api/ai/quota'
import type { AiKbCollection, AiKbDocument } from '@/types'
import { DemoError, daysAgo, hoursAgo, nextID, now, paged, type DemoRoute } from './types'

const demoAIModels: AIModel[] = [
  {
    id: 1,
    name: 'gpt-4o-mini',
    display_name: 'GPT-4o Mini（演示）',
    provider: 'openai',
    base_url: 'https://api.openai.com/v1',
    capabilities: ['chat', 'tools', 'vision'],
    status: 1,
    cost_per_1k_input: 0.00015,
    cost_per_1k_output: 0.0006,
    description: '高性价比对话与工具调用模型',
    sort: 1,
    created_at: daysAgo(30),
    updated_at: daysAgo(2),
  },
  {
    id: 2,
    name: 'deepseek-chat',
    display_name: 'DeepSeek Chat（演示）',
    provider: 'deepseek',
    base_url: 'https://api.deepseek.com/v1',
    capabilities: ['chat', 'tools'],
    status: 1,
    cost_per_1k_input: 0.0002,
    cost_per_1k_output: 0.0008,
    description: '中文理解与运维分析推理模型',
    sort: 2,
    created_at: daysAgo(20),
    updated_at: daysAgo(1),
  },
  {
    id: 3,
    name: 'text-embedding-3-small',
    display_name: 'Embedding v3 Small（演示）',
    provider: 'openai',
    base_url: 'https://api.openai.com/v1',
    capabilities: ['embedding'],
    status: 1,
    cost_per_1k_input: 0.00002,
    cost_per_1k_output: 0,
    description: '知识库混合检索向量化模型',
    sort: 3,
    created_at: daysAgo(30),
    updated_at: daysAgo(5),
  },
]

const demoAIQuotas: AIQuota[] = [
  {
    id: 1,
    scope: 'global',
    daily_token_limit: 500000,
    daily_cost_limit: 50,
    daily_request_limit: 2000,
    monthly_token_limit: 10000000,
    monthly_cost_limit: 1000,
    monthly_request_limit: 50000,
    reset_day_of_month: 1,
    enabled: 1,
    created_at: daysAgo(30),
    updated_at: daysAgo(3),
  },
  {
    id: 2,
    scope: 'user',
    scope_id: 2,
    daily_token_limit: 100000,
    daily_cost_limit: 10,
    daily_request_limit: 300,
    monthly_token_limit: 2000000,
    monthly_cost_limit: 200,
    monthly_request_limit: 6000,
    reset_day_of_month: 1,
    enabled: 1,
    created_at: daysAgo(15),
    updated_at: daysAgo(2),
  },
]

const demoAIGatewayKeys: AIGatewayKey[] = [
  {
    id: 1,
    tenant_id: 1,
    user_id: 1,
    name: '客服机器人生产密钥',
    key_prefix: 'gf-ai-demo01',
    scopes: 'chat,embeddings,agents',
    allowed_models: ['gpt-4o-mini', 'deepseek-chat'],
    allowed_agents: [1, 2],
    rpm_limit: 120,
    tpm_limit: 200000,
    monthly_budget: 500,
    spent_this_month: 42.85,
    spent_month: now().slice(0, 7),
    expires_at: daysAgo(-90),
    last_used_at: hoursAgo(1),
    revoked_at: null,
    created_at: daysAgo(18),
  },
]

const demoUsageLogs = Array.from({ length: 16 }, (_, i) => ({
  id: 16 - i,
  model_id: (i % 2) + 1,
  model_name: i % 2 === 0 ? 'gpt-4o-mini' : 'deepseek-chat',
  user_id: (i % 3) + 1,
  username: ['admin', 'zhangsan', 'lisi'][i % 3],
  tenant_id: 1,
  operation: ['chat', 'agent_run', 'kb_search', 'compose'][i % 4],
  prompt_tokens: 420 + i * 35,
  completion_tokens: 210 + i * 24,
  total_tokens: 630 + i * 59,
  image_count: 0,
  cost: Number(((630 + i * 59) * 0.0000005).toFixed(5)),
  latency_ms: 480 + (i % 5) * 140,
  status: i === 11 ? 'error' : 'success',
  error_msg: i === 11 ? 'context_length_exceeded (demo)' : '',
  request_id: `ai-req-${2000 + i}`,
  ip: '203.0.113.10',
  created_at: hoursAgo(i * 3),
}))

const demoConversations = [
  { id: 1, title: 'GopherForge v2.2.0 高可用部署与运维清单', created_at: daysAgo(1, 10), updated_at: hoursAgo(2) },
  { id: 2, title: '排查 Okta OIDC 角色映射问题', created_at: daysAgo(3, 14), updated_at: daysAgo(3, 15) },
]

const demoConvMessages: Record<number, Array<{ id: number; role: 'user' | 'assistant'; content: string; created_at: string }>> = {
  1: [
    { id: 1, role: 'user', content: '请帮我总结 GopherForge v2.2.0 生产上线前最关键的 3 项高可用检查。', created_at: hoursAgo(3) },
    { id: 2, role: 'assistant', content: '建议重点核验以下 3 项：\n1. **数据库与 Redis 高可用**：启用 PostgreSQL 流复制备库 / PITR 归档与 Redis Sentinel 故障切换。\n2. **零停机滚动升级**：在 Docker Swarm 或 Compose 中配置 `start-first` 滚动策略与独立 `/health/ready` 探针。\n3. **安全与审计合规**：开启审计日志防篡改哈希链定时封存、登录风险告警与边缘 TLS 证书自动续期。', created_at: hoursAgo(2) },
  ],
  2: [
    { id: 3, role: 'user', content: 'Okta OIDC 登录后没有绑定运营管理员角色，怎么排查？', created_at: daysAgo(3, 14) },
    { id: 4, role: 'assistant', content: '请检查「系统工具 → SSO 身份源」中的 `role_mapping_json` 键名是否与 Okta ID Token / UserInfo 返回的 `groups` 数组值完全一致，同时确认已勾选「自动 JIT 创建账号」。', created_at: daysAgo(3, 15) },
  ],
}

const demoKbCollections: AiKbCollection[] = [
  { id: 1, name: '产品手册与架构文档', description: 'GopherForge 平台核心使用指南、部署架构与 SOP', chunk_size: 800, chunk_overlap: 120, rerank_enabled: true, document_count: 2, created_at: daysAgo(30), updated_at: daysAgo(1) },
  { id: 2, name: '客服与工单 FAQ', description: '智能客服机器人检索优先命中的标准问答库', chunk_size: 500, chunk_overlap: 80, rerank_enabled: true, document_count: 1, created_at: daysAgo(20), updated_at: daysAgo(2) },
]

const demoKbDocuments: AiKbDocument[] = [
  { id: 1, collection_id: 1, title: '企业 OIDC / SSO 单点登录配置手册', content: '支持 Okta、Keycloak、飞书、企业微信、钉钉与通用 OIDC 身份源，支持自动发现 Well-Known 元数据与基于分组声明的角色映射（role_mapping_json）。', source_type: 'text', tags: ['SSO', 'OIDC', '安全'], status: 'ready', chunk_size: 800, chunk_overlap: 120, chunk_count: 3, created_at: daysAgo(15), updated_at: daysAgo(2) },
  { id: 2, collection_id: 1, title: '生产高可用与零停机升级 SOP', content: '涵盖 PostgreSQL PITR 增量归档、Redis Sentinel 自动故障转移、Traefik 网关动态策略与 Prometheus 告警规则配置。', source_type: 'url', source_uri: 'https://docs.gopherforge.example/ops/ha-guide', tags: ['高可用', '运维'], status: 'ready', sync_interval_minutes: 1440, last_synced_at: hoursAgo(6), sync_status: 'synced', chunk_count: 5, created_at: daysAgo(10), updated_at: hoursAgo(6) },
  { id: 3, collection_id: 2, title: '增值税电子专用发票开具流程 FAQ', content: '客户可在每月 5 日后通过工单中心提交开票申请，财务审核通过后 24 小时内发送至预留邮箱。', source_type: 'file', source_uri: 'invoice-faq.md', tags: ['财务', 'FAQ'], status: 'ready', chunk_count: 2, created_at: daysAgo(8), updated_at: daysAgo(3) },
]

const demoAgentTools = [
  { schema: 'tool-spec/v1', name: 'kb.search', description: '检索租户企业知识库并返回带引用的高相关片段', read_only: true, requires_approval: false, timeout_ms: 8000, input_schema: { type: 'object', properties: { query: { type: 'string' } }, required: ['query'] } },
  { schema: 'tool-spec/v1', name: 'ticket.create', description: '按结构化摘要创建售后或运维工单（需人工审批）', read_only: false, requires_approval: true, timeout_ms: 10000, input_schema: { type: 'object', properties: { title: { type: 'string' }, priority: { type: 'string' } }, required: ['title'] } },
]

const demoAgentDefinitions = [
  { id: 1, tenant_id: 1, agent_key: 'ops_triage_assistant', name: '运维巡检与工单分诊助手', description: '结合知识库与监控指标定位常见告警并生成处理建议', status: 'active', latest_version_id: 101, created_by: 1, created_at: daysAgo(12), updated_at: daysAgo(1) },
  { id: 2, tenant_id: 1, agent_key: 'kb_qa_copilot', name: '企业知识库问答助手', description: '只读检索产品手册与 SOP，输出带引用的规范答复', status: 'active', latest_version_id: 102, created_by: 1, created_at: daysAgo(8), updated_at: daysAgo(2) },
]

const demoAgentVersions = [
  { id: 101, tenant_id: 1, agent_definition_id: 1, version: 1, schema_version: 'agent-spec/v1', model_id: 1, instructions: '你是 GopherForge 运维分诊助手。优先检索知识库定位根因，涉及建单动作前发起人工审批。', tools: ['kb.search', 'ticket.create'], max_steps: 8, timeout_seconds: 120, spec_sha256: 'demo-spec-sha256-v101', created_by: 1, created_at: daysAgo(10) },
  { id: 102, tenant_id: 1, agent_definition_id: 2, version: 1, schema_version: 'agent-spec/v1', model_id: 2, instructions: '依据企业知识库严谨回答问题，找不到依据时明确告知。', tools: ['kb.search'], max_steps: 6, timeout_seconds: 90, spec_sha256: 'demo-spec-sha256-v102', created_by: 1, created_at: daysAgo(7) },
]

const demoAgentRuns = [
  { id: 501, tenant_id: 1, agent_definition_id: 1, agent_version_id: 101, session_id: 301, requested_by: 1, idempotency_key: 'demo-run-501', input: '检查最近 1 小时 AI 服务 P99 波动并给出排查建议', status: 'succeeded', attempt: 1, max_steps: 8, timeout_seconds: 120, output: '已核查监控指标与知识库：当前 ai@docker P99 为 185.2ms，低于 500ms 阈值，建议关注 RAG 批量解析高峰并发。', error_code: '', error_message: '', started_at: daysAgo(0, 3), finished_at: daysAgo(0, 3), created_at: daysAgo(0, 3), updated_at: daysAgo(0, 3) },
  { id: 502, tenant_id: 1, agent_definition_id: 1, agent_version_id: 101, session_id: 301, requested_by: 1, idempotency_key: 'demo-run-502', input: '为重复超时任务创建高优跟进工单', status: 'waiting_approval', attempt: 1, max_steps: 8, timeout_seconds: 120, output: '', error_code: '', error_message: '', started_at: daysAgo(0, 1), created_at: daysAgo(0, 1), updated_at: daysAgo(0, 1) },
]

const demoAgentApprovals = [
  { id: 701, tenant_id: 1, run_id: 502, step_id: 901, tool_call_id: 801, tool_name: 'ticket.create', arguments: { title: '跟进演示超期定时任务告警', priority: 'high' }, status: 'pending', requested_by: 1, decision_reason: '', created_at: daysAgo(0, 1), updated_at: daysAgo(0, 1), agent_definition_id: 1, agent_name: '运维巡检与工单分诊助手', run_status: 'waiting_approval', run_input: '为重复超时任务创建高优跟进工单' },
]

const demoAgentSessions = [
  { id: 301, tenant_id: 1, agent_definition_id: 1, created_by: 1, title: 'AI 网关 P99 波动排查与工单跟进', status: 'active', last_run_id: 502, turn_count: 2, created_at: daysAgo(0, 3), updated_at: daysAgo(0, 1) },
]

const demoMcpServers = [
  { id: 1, tenant_id: 1, name: '内部运维只读 MCP（演示）', transport: 'streamable_http', endpoint: 'https://mcp.demo.example/ops', headers_json: '{}', enabled: true, cached_tools: [{ name: 'get_cluster_summary', tool_key: 'mcp:ops:get_cluster_summary', description: '获取集群节点健康摘要' }], last_synced_at: daysAgo(0, 4), created_at: daysAgo(9), updated_at: daysAgo(0, 4) },
]

const demoCustomTools = [
  { id: 1, tenant_id: 1, name: 'webhook.notify_oncall', description: '通知值班工程师（演示 Webhook 工具）', method: 'POST', endpoint: 'https://hooks.demo.example/oncall', headers_json: '{}', input_schema: { type: 'object', properties: { summary: { type: 'string' } }, required: ['summary'] }, timeout_sec: 10, requires_approval: true, enabled: true, created_at: daysAgo(6), updated_at: daysAgo(1) },
]

const demoAgentTriggers = [
  { id: 1, tenant_id: 1, agent_id: 1, name: '每日早间巡检摘要', description: '每个工作日早 9 点汇总告警与工单状态', trigger_type: 'schedule', interval_minutes: 1440, webhook_token: '', input_template: '汇总过去 24 小时关键告警与超时工单', enabled: true, last_triggered_at: daysAgo(0, 9), next_run_at: daysAgo(-1, 9), last_run_id: 501, trigger_count: 14, created_by: 1, created_at: daysAgo(14), updated_at: daysAgo(0, 9) },
]

const demoAgentEvalSuites = [
  { id: 1, tenant_id: 1, agent_id: 2, name: '知识库问答核心回归集', description: '验证常见安全合规与部署问题回答准确性', cases: [{ id: 'case-1', name: 'SSO 配置说明', input: '如何配置企业 OIDC 单点登录？', expected_keywords: ['OIDC', 'Issuer'], forbidden_keywords: [], expected_tools: ['kb.search'] }], created_by: 1, created_at: daysAgo(5), updated_at: daysAgo(1) },
]

const demoAgentEvalRuns = [
  {
    id: 1,
    tenant_id: 1,
    suite_id: 1,
    agent_id: 2,
    version_id: 102,
    status: 'completed',
    total_cases: 1,
    passed_cases: 1,
    pass_rate: 100,
    avg_latency_ms: 680,
    total_tokens: 420,
    results: [
      { case_id: 'case-1', case_name: 'SSO 配置说明', run_id: 501, input: '如何配置企业 OIDC 单点登录？', output: '进入「系统工具 → SSO 身份源」，填写 OIDC Issuer URL 并执行自动发现后保存启用。', passed: true, score: 1, latency_ms: 680, total_tokens: 420, matched_keywords: ['OIDC', 'Issuer'], missing_keywords: [], hit_forbidden: [], used_tools: ['kb.search'], missing_tools: [] },
    ],
    created_by: 1,
    started_at: daysAgo(1, 10),
    finished_at: daysAgo(1, 10),
    created_at: daysAgo(1, 10),
  },
]

export const aiRoutes: DemoRoute[] = [
  // 状态 / 对话 / 工具 / 文案 / 洞察
  ['get', /^\/api\/v1\/ai\/status$/, () => ({
    configured: true,
    provider: 'openai',
    chat_model: 'gpt-4o-mini',
    embed_model: 'text-embedding-3-small',
    image_model: '',
    has_image_model: false,
    hybrid_mode: true,
    active_models: {
      provider: 'openai',
      chat_model: 'gpt-4o-mini',
      tools_model: 'gpt-4o-mini',
      embed_model: 'text-embedding-3-small',
      enabled_count: demoAIModels.filter((m) => m.status === 1).length,
      hybrid_model_count: 2,
      hybrid_mode: true,
    },
    kb_documents: demoKbDocuments.length,
  })],
  ['get', /^\/api\/v1\/ai\/chat\/tools$/, () => ({
    list: [
      { name: 'kb.search', description: '检索企业知识库文档片段', category: 'knowledge', source: 'builtin', read_only: true, default_enabled: true },
      { name: 'system.health', description: '查询微服务健康状态与告警摘要', category: 'system', source: 'builtin', read_only: true, default_enabled: true },
      { name: 'mcp:ops:get_cluster_summary', description: '获取集群节点健康摘要', category: 'mcp', source: 'mcp', read_only: true, default_enabled: false },
    ],
  })],
  ['get', /^\/api\/v1\/ai\/conversations$/, (_m, _b, q) => paged(demoConversations, q)],
  ['get', /^\/api\/v1\/ai\/conversations\/(\d+)\/messages$/, (m) => ({
    list: demoConvMessages[Number(m[1])] ?? [],
    has_more: false,
    next_before_id: 0,
  })],
  ['delete', /^\/api\/v1\/ai\/conversations\/(\d+)$/, (m) => {
    const i = demoConversations.findIndex((c) => c.id === Number(m[1]))
    if (i >= 0) demoConversations.splice(i, 1)
    return {}
  }],
  ['post', /^\/api\/v1\/ai\/logs\/insight$/, () => ({
    report: '### 近 7 日登录与安全态势洞察（演示）\n- 登录成功率 **94.8%**，峰值集中在工作日 09:00–11:00。\n- 异常 IP `198.51.100.42` 触发失败护盾封禁，其余核心账号均为常用设备登录。\n- 建议：为所有超级管理员启用 Passkey 或 TOTP 双因素认证。',
  })],
  ['post', /^\/api\/v1\/ai\/compose$/, (_m, body) => ({
    content: `【演示模式 AI 生成 · ${String(body.kind || 'notice')}】\n\n根据您的提示「${String(body.prompt || '')}」，已生成规范化草稿：请结合业务实际细节微调后发布。`,
    model: 'gpt-4o-mini',
  })],
  ['post', /^\/api\/v1\/ai\/image$/, () => ({ urls: [], model: 'demo-image' })],

  // 知识库（Collections / Documents / Chunks / Search / Debug Retrieval）
  ['get', /^\/api\/v1\/ai\/kb\/collections$/, () => ({ list: [...demoKbCollections] })],
  ['post', /^\/api\/v1\/ai\/kb\/collections$/, (_m, body) => {
    const col: AiKbCollection = {
      id: nextID(),
      name: String(body.name || '新知识库'),
      description: String(body.description || ''),
      chunk_size: Number(body.chunk_size || 800),
      chunk_overlap: Number(body.chunk_overlap || 120),
      rerank_enabled: body.rerank_enabled !== false,
      document_count: 0,
      created_at: now(),
      updated_at: now(),
    }
    demoKbCollections.unshift(col)
    return col
  }],
  ['put', /^\/api\/v1\/ai\/kb\/collections\/(\d+)$/, (m, body) => {
    const i = demoKbCollections.findIndex((c) => c.id === Number(m[1]))
    if (i >= 0) demoKbCollections[i] = { ...demoKbCollections[i], ...body, updated_at: now() } as AiKbCollection
    return demoKbCollections[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/ai\/kb\/collections\/(\d+)$/, (m) => {
    const i = demoKbCollections.findIndex((c) => c.id === Number(m[1]))
    if (i >= 0) demoKbCollections.splice(i, 1)
    return {}
  }],
  ['post', /^\/api\/v1\/ai\/kb\/documents\/upload$/, () => {
    const id = nextID()
    const doc: AiKbDocument = { id, collection_id: 1, title: `演示上传文档 #${id}.md`, source_type: 'file', status: 'ready', chunk_count: 3, created_at: now(), updated_at: now() }
    demoKbDocuments.unshift(doc)
    return { id, title: doc.title, chunk_count: 3 }
  }],
  ['post', /^\/api\/v1\/ai\/kb\/documents\/import-url$/, (_m, body) => {
    const id = nextID()
    const doc: AiKbDocument = { id, collection_id: Number(body.collection_id || 1), title: String(body.title || body.url || '导入网页'), source_type: 'url', source_uri: String(body.url || ''), status: 'ready', sync_status: 'synced', last_synced_at: now(), chunk_count: 4, created_at: now(), updated_at: now() }
    demoKbDocuments.unshift(doc)
    return { id, title: doc.title, chunk_count: 4 }
  }],
  ['post', /^\/api\/v1\/ai\/kb\/documents\/(\d+)\/sync$/, (m) => {
    const doc = demoKbDocuments.find((d) => d.id === Number(m[1])) ?? demoKbDocuments[0]
    doc.last_synced_at = now()
    doc.sync_status = 'synced'
    return { id: doc.id, title: doc.title, changed: false, sync_status: 'unchanged', chunk_count: doc.chunk_count, content_hash: 'sha256:demo-sync', synced_at: now() }
  }],
  ['post', /^\/api\/v1\/ai\/kb\/documents\/(\d+)\/reindex$/, (m) => {
    const doc = demoKbDocuments.find((d) => d.id === Number(m[1])) ?? demoKbDocuments[0]
    doc.updated_at = now()
    return { id: doc.id, chunk_count: doc.chunk_count }
  }],
  ['get', /^\/api\/v1\/ai\/kb\/documents\/(\d+)\/chunks$/, (m) => {
    const doc = demoKbDocuments.find((d) => d.id === Number(m[1])) ?? demoKbDocuments[0]
    return [
      { id: doc.id * 100 + 1, document_id: doc.id, chunk_index: 0, content: doc.content || `${doc.title} — 第 1 段正文分块内容（演示）。` },
      { id: doc.id * 100 + 2, document_id: doc.id, chunk_index: 1, content: `${doc.title} — 常见问题排查与最佳实践说明（演示分块 #2）。` },
    ]
  }],
  ['get', /^\/api\/v1\/ai\/kb\/documents\/(\d+)$/, (m) => demoKbDocuments.find((d) => d.id === Number(m[1])) ?? demoKbDocuments[0]],
  ['get', /^\/api\/v1\/ai\/kb\/documents$/, (_m, _b, q) => {
    const colId = Number(q.get('collection_id') || 0)
    const kw = (q.get('keyword') || '').trim().toLowerCase()
    const filtered = demoKbDocuments.filter((d) => {
      if (colId && d.collection_id !== colId) return false
      if (kw && !`${d.title} ${d.content ?? ''}`.toLowerCase().includes(kw)) return false
      return true
    })
    return paged(filtered, q)
  }],
  ['post', /^\/api\/v1\/ai\/kb\/documents$/, (_m, body) => {
    const id = nextID()
    const doc: AiKbDocument = {
      id,
      collection_id: body.collection_id ? Number(body.collection_id) : 1,
      title: String(body.title || '新文档'),
      content: String(body.content || ''),
      source_type: 'text',
      tags: Array.isArray(body.tags) ? body.tags.map(String) : [],
      status: 'ready',
      chunk_count: 2,
      created_at: now(),
      updated_at: now(),
    }
    demoKbDocuments.unshift(doc)
    return { id, chunk_count: 2 }
  }],
  ['put', /^\/api\/v1\/ai\/kb\/documents\/(\d+)$/, (m, body) => {
    const i = demoKbDocuments.findIndex((d) => d.id === Number(m[1]))
    if (i >= 0) demoKbDocuments[i] = { ...demoKbDocuments[i], ...body, updated_at: now() } as AiKbDocument
    return { id: Number(m[1]), chunk_count: demoKbDocuments[i]?.chunk_count ?? 2 }
  }],
  ['delete', /^\/api\/v1\/ai\/kb\/documents\/(\d+)$/, (m) => {
    const i = demoKbDocuments.findIndex((d) => d.id === Number(m[1]))
    if (i >= 0) demoKbDocuments.splice(i, 1)
    return {}
  }],
  ['post', /^\/api\/v1\/ai\/kb\/search$/, (_m, body) => {
    const qStr = String(body.query || '')
    const items = demoKbDocuments.slice(0, 2).map((d, idx) => ({
      document_id: d.id,
      title: d.title,
      chunk_id: d.id * 100 + 1,
      chunk_index: 0,
      content: d.content || d.title,
      score: Number((0.92 - idx * 0.08).toFixed(2)),
      match_type: 'hybrid' as const,
      vector_score: 0.89 - idx * 0.07,
      keyword_score: 0.85 - idx * 0.1,
      snippet: (d.content || d.title).slice(0, 120),
      matched_terms: qStr ? [qStr] : ['OIDC'],
      citation: `[#${idx + 1}] ${d.title}`,
    }))
    return { list: items, mode: 'hybrid', effective_mode: 'hybrid', reranked: true, terms: qStr ? [qStr] : [] }
  }],
  ['post', /^\/api\/v1\/ai\/kb\/debug-retrieval$/, (_m, body) => {
    const qStr = String(body.query || 'OIDC')
    return {
      query: qStr,
      top_k: Number(body.top_k || 5),
      terms: qStr.split(/\s+/).filter(Boolean),
      reranked: true,
      rerank_model: 'bge-reranker-v2',
      degraded: false,
      timings: { keyword_ms: 4, embed_ms: 28, vector_ms: 11, rerank_ms: 19, total_ms: 62 },
      keyword_count: 2,
      vector_count: 3,
      items: demoKbDocuments.slice(0, 2).map((d, i) => ({
        document_id: d.id,
        title: d.title,
        chunk_index: 0,
        content: d.content || d.title,
        snippet: (d.content || d.title).slice(0, 100),
        citation: `[#${i + 1}] ${d.title}`,
        match_type: 'hybrid',
        matched_terms: [qStr],
        vector_rank: i + 1,
        vector_score: 0.91 - i * 0.07,
        keyword_rank: i + 1,
        keyword_score: 0.86 - i * 0.09,
        rrf_rank: i + 1,
        rrf_score: 0.032 - i * 0.005,
        rerank_rank: i + 1,
        rerank_score: 0.95 - i * 0.06,
        final_rank: i + 1,
        final_score: 0.95 - i * 0.06,
      })),
    }
  }],

  // AI 模型配置
  ['get', /^\/api\/v1\/ai\/models\/enabled$/, () => demoAIModels.filter((m) => m.status === 1)],
  ['post', /^\/api\/v1\/ai\/models\/discover$/, (_m, body) => ({
    provider: String(body.provider || 'openai'),
    base_url: String(body.base_url || 'https://api.openai.com/v1'),
    total: 2,
    models: [
      { id: 'gpt-4o-mini', display_name: 'GPT-4o Mini', owned_by: 'openai', capabilities: ['chat', 'tools', 'vision'], is_hybrid: true, already_configured: true, configured_id: 1, configured_status: 1 },
      { id: 'gpt-4.1-mini', display_name: 'GPT-4.1 Mini', owned_by: 'openai', capabilities: ['chat', 'tools'], is_hybrid: false, already_configured: false },
    ],
  })],
  ['post', /^\/api\/v1\/ai\/models\/batch$/, (_m, body) => ({
    created: Array.isArray(body.models) ? body.models.length : 0,
    updated: 0,
    skipped: 0,
  })],
  ['post', /^\/api\/v1\/ai\/models\/(\d+)\/test$/, (m) => {
    const model = demoAIModels.find((x) => x.id === Number(m[1])) ?? demoAIModels[0]
    return { ok: true, model_id: model.id, model: model.name, provider: model.provider, capability: model.capabilities[0] || 'chat', latency_ms: 214, reply_preview: 'pong (demo model probe ok)' }
  }],
  ['get', /^\/api\/v1\/ai\/models$/, (_m, _b, q) => paged(demoAIModels, q)],
  ['get', /^\/api\/v1\/ai\/models\/(\d+)$/, (m) => demoAIModels.find((x) => x.id === Number(m[1])) ?? demoAIModels[0]],
  ['post', /^\/api\/v1\/ai\/models$/, (_m, body) => {
    const item: AIModel = {
      id: nextID(),
      name: String(body.name || 'custom-model'),
      display_name: String(body.display_name || body.name || '自定义模型'),
      provider: String(body.provider || 'openai'),
      capabilities: Array.isArray(body.capabilities) ? body.capabilities.map(String) : ['chat'],
      status: Number(body.status ?? 1),
      cost_per_1k_input: Number(body.cost_per_1k_input || 0),
      cost_per_1k_output: Number(body.cost_per_1k_output || 0),
      sort: Number(body.sort || 10),
      created_at: now(),
      updated_at: now(),
    }
    demoAIModels.push(item)
    return item
  }],
  ['put', /^\/api\/v1\/ai\/models\/(\d+)$/, (m, body) => {
    const i = demoAIModels.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) demoAIModels[i] = { ...demoAIModels[i], ...body, updated_at: now() } as AIModel
    return demoAIModels[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/ai\/models\/(\d+)$/, (m) => {
    const i = demoAIModels.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) demoAIModels.splice(i, 1)
    return {}
  }],

  // AI 配额（GET 返回裸数组！）
  ['get', /^\/api\/v1\/ai\/quotas$/, (_m, _b, q) => {
    const scope = q.get('scope') || ''
    return scope ? demoAIQuotas.filter((x) => x.scope === scope) : [...demoAIQuotas]
  }],
  ['post', /^\/api\/v1\/ai\/quotas$/, (_m, body) => {
    const item: AIQuota = {
      id: nextID(),
      scope: String(body.scope || 'global'),
      scope_id: body.scope_id ? Number(body.scope_id) : undefined,
      daily_token_limit: body.daily_token_limit ? Number(body.daily_token_limit) : undefined,
      daily_cost_limit: body.daily_cost_limit ? Number(body.daily_cost_limit) : undefined,
      daily_request_limit: body.daily_request_limit ? Number(body.daily_request_limit) : undefined,
      monthly_token_limit: body.monthly_token_limit ? Number(body.monthly_token_limit) : undefined,
      monthly_cost_limit: body.monthly_cost_limit ? Number(body.monthly_cost_limit) : undefined,
      monthly_request_limit: body.monthly_request_limit ? Number(body.monthly_request_limit) : undefined,
      reset_day_of_month: Number(body.reset_day_of_month || 1),
      enabled: Number(body.enabled ?? 1),
      created_at: now(),
      updated_at: now(),
    }
    const existing = demoAIQuotas.findIndex((q) => q.scope === item.scope && q.scope_id === item.scope_id)
    if (existing >= 0) demoAIQuotas[existing] = { ...demoAIQuotas[existing], ...item, id: demoAIQuotas[existing].id }
    else demoAIQuotas.push(item)
    return item
  }],
  ['delete', /^\/api\/v1\/ai\/quotas\/(\d+)$/, (m) => {
    const i = demoAIQuotas.findIndex((q) => q.id === Number(m[1]))
    if (i >= 0) demoAIQuotas.splice(i, 1)
    return {}
  }],

  // AI 用量报表（daily / top-users 返回裸数组！）
  ['get', /^\/api\/v1\/ai\/usage\/logs$/, (_m, _b, q) => paged(demoUsageLogs, q)],
  ['get', /^\/api\/v1\/ai\/usage\/stats\/daily$/, (_m, _b, q) => {
    const days = Math.min(Math.max(1, Number(q.get('days') || 7)), 90)
    return Array.from({ length: days }, (_, i) => {
      const reqs = 28 + ((i * 11) % 35)
      const tokens = reqs * 980
      return {
        date: daysAgo(days - 1 - i).slice(0, 10),
        total_requests: reqs,
        success_requests: Math.max(0, reqs - (i % 5 === 0 ? 1 : 0)),
        total_tokens: tokens,
        total_cost: Number((tokens * 0.0000018).toFixed(3)),
        avg_latency_ms: 520 + ((i * 73) % 240),
      }
    })
  }],
  ['get', /^\/api\/v1\/ai\/usage\/stats\/top-users$/, () => [
    { user_id: 1, username: 'admin', total_requests: 148, total_tokens: 186400, total_cost: 0.34 },
    { user_id: 2, username: 'zhangsan', total_requests: 94, total_tokens: 112800, total_cost: 0.21 },
    { user_id: 3, username: 'lisi', total_requests: 52, total_tokens: 61500, total_cost: 0.11 },
  ]],
  ['get', /^\/api\/v1\/ai\/usage\/stats\/summary$/, () => ({
    total_requests: 294,
    success_requests: 289,
    total_tokens: 360700,
    total_cost: 0.66,
  })],

  // AI Gateway API Keys
  ['get', /^\/api\/v1\/ai\/api-keys$/, () => ({ list: [...demoAIGatewayKeys] })],
  ['post', /^\/api\/v1\/ai\/api-keys$/, (_m, body) => {
    const id = nextID()
    const key: AIGatewayKey = {
      id,
      tenant_id: 1,
      user_id: 1,
      name: String(body.name || '新 AI 网关密钥'),
      key_prefix: `gf-ai-demo${String(id).slice(-2)}`,
      scopes: String(body.scopes || 'chat,embeddings'),
      allowed_models: Array.isArray(body.allowed_models) ? body.allowed_models.map(String) : ['gpt-4o-mini'],
      allowed_agents: Array.isArray(body.allowed_agents) ? body.allowed_agents.map(Number) : [],
      rpm_limit: Number(body.rpm_limit || 60),
      tpm_limit: Number(body.tpm_limit || 100000),
      monthly_budget: Number(body.monthly_budget || 100),
      spent_this_month: 0,
      spent_month: now().slice(0, 7),
      revoked_at: null,
      created_at: now(),
    }
    demoAIGatewayKeys.unshift(key)
    return { key, plaintext_key: `gf-ai-demo-${id}-placeholder-only` }
  }],
  ['post', /^\/api\/v1\/ai\/api-keys\/(\d+)\/revoke$/, (m) => {
    const k = demoAIGatewayKeys.find((x) => x.id === Number(m[1]))
    if (k) k.revoked_at = now()
    return {}
  }],
  ['delete', /^\/api\/v1\/ai\/api-keys\/(\d+)$/, (m) => {
    const i = demoAIGatewayKeys.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) demoAIGatewayKeys.splice(i, 1)
    return {}
  }],

  // Agent Kernel
  ['get', /^\/api\/v1\/ai\/agent-kernel\/tools$/, () => demoAgentTools],
  ['get', /^\/api\/v1\/ai\/agent-kernel\/agents$/, (_m, _b, q) => paged(demoAgentDefinitions, q)],
  ['get', /^\/api\/v1\/ai\/agent-kernel\/agents\/(\d+)$/, (m) => {
    const id = Number(m[1])
    const definition = demoAgentDefinitions.find((a) => a.id === id)
    if (!definition) throw new DemoError(404, 'Agent 定义不存在')
    return { definition, versions: demoAgentVersions.filter((v) => v.agent_definition_id === id) }
  }],
  ['post', /^\/api\/v1\/ai\/agent-kernel\/agents$/, (_m, body) => {
    const item = { id: nextID(), tenant_id: 1, agent_key: String(body.agent_key || `agent_${Date.now()}`), name: String(body.name || '演示 Agent'), description: String(body.description || ''), status: 'active', latest_version_id: undefined as number | undefined, created_by: 1, created_at: now(), updated_at: now() }
    demoAgentDefinitions.unshift(item as (typeof demoAgentDefinitions)[number])
    return item
  }],
  ['patch', /^\/api\/v1\/ai\/agent-kernel\/agents\/(\d+)$/, (m, body) => {
    const i = demoAgentDefinitions.findIndex((a) => a.id === Number(m[1]))
    if (i < 0) throw new DemoError(404, 'Agent 定义不存在')
    demoAgentDefinitions[i] = { ...demoAgentDefinitions[i], ...body, updated_at: now() } as (typeof demoAgentDefinitions)[number]
    return demoAgentDefinitions[i]
  }],
  ['post', /^\/api\/v1\/ai\/agent-kernel\/agents\/(\d+)\/versions$/, (m, body) => {
    const def = demoAgentDefinitions.find((a) => a.id === Number(m[1]))
    if (!def) throw new DemoError(404, 'Agent 定义不存在')
    const prevCount = demoAgentVersions.filter((v) => v.agent_definition_id === def.id).length
    const ver = {
      id: nextID(),
      tenant_id: 1,
      agent_definition_id: def.id,
      version: prevCount + 1,
      schema_version: 'agent-spec/v1',
      model_id: Number(body.model_id || 1),
      instructions: String(body.instructions || ''),
      tools: Array.isArray(body.tools) ? body.tools.map(String) : [],
      max_steps: Number(body.max_steps || 8),
      timeout_seconds: Number(body.timeout_seconds || 120),
      spec_sha256: `demo-spec-sha256-v${prevCount + 1}`,
      created_by: 1,
      created_at: now(),
    }
    demoAgentVersions.unshift(ver)
    def.latest_version_id = ver.id
    def.updated_at = now()
    return ver
  }],
  ['post', /^\/api\/v1\/ai\/agent-kernel\/agents\/(\d+)\/runs$/, (m, body) => {
    const def = demoAgentDefinitions.find((a) => a.id === Number(m[1])) ?? demoAgentDefinitions[0]
    const run = {
      id: nextID(),
      tenant_id: 1,
      agent_definition_id: def.id,
      agent_version_id: def.latest_version_id ?? 101,
      session_id: 301,
      requested_by: 1,
      idempotency_key: `demo-run-${Date.now()}`,
      input: String(body.input || ''),
      status: 'succeeded',
      attempt: 1,
      max_steps: 8,
      timeout_seconds: 120,
      output: '演示模式已模拟完成本次 Agent 运行。',
      error_code: '',
      error_message: '',
      started_at: now(),
      finished_at: now(),
      created_at: now(),
      updated_at: now(),
    }
    demoAgentRuns.unshift(run)
    return { run, reused: false }
  }],
  ['get', /^\/api\/v1\/ai\/agent-kernel\/runs$/, (_m, _b, q) => {
    const status = q.get('status') || ''
    const agentId = Number(q.get('agent_id') || 0)
    const filtered = demoAgentRuns.filter((r) => {
      if (status && r.status !== status) return false
      if (agentId && r.agent_definition_id !== agentId) return false
      return true
    })
    return paged(filtered, q)
  }],
  ['get', /^\/api\/v1\/ai\/agent-kernel\/runs\/(\d+)$/, (m) => {
    const run = demoAgentRuns.find((r) => r.id === Number(m[1])) ?? demoAgentRuns[0]
    const definition = demoAgentDefinitions.find((a) => a.id === run.agent_definition_id) ?? demoAgentDefinitions[0]
    const version = demoAgentVersions.find((v) => v.id === run.agent_version_id) ?? demoAgentVersions[0]
    return {
      run,
      definition,
      version,
      steps: [
        {
          id: 1,
          tenant_id: 1,
          run_id: run.id,
          ordinal: 1,
          kind: 'model',
          status: run.status === 'waiting_approval' ? 'waiting_approval' : 'succeeded',
          name: 'gpt-4o-mini',
          request: { input: run.input },
          response: { output: run.output || '等待人工审批工具调用' },
          input_tokens: 180,
          output_tokens: 96,
          stop_reason: run.status === 'waiting_approval' ? 'tool_calls' : 'stop',
          error_code: '',
          error_message: '',
          started_at: run.created_at,
          finished_at: run.finished_at,
        },
      ],
      tool_calls: [],
      events: [],
      events_has_more: false,
      events_next_cursor: 0,
      approvals: demoAgentApprovals.filter((a) => a.run_id === run.id),
    }
  }],
  ['post', /^\/api\/v1\/ai\/agent-kernel\/runs\/(\d+)\/cancel$/, (m) => {
    const run = demoAgentRuns.find((r) => r.id === Number(m[1]))
    if (run) {
      run.status = 'cancelled'
      run.updated_at = now()
    }
    return run ?? {}
  }],
  ['post', /^\/api\/v1\/ai\/agent-kernel\/runs\/(\d+)\/(approve|reject)$/, (m, body) => {
    const run = demoAgentRuns.find((r) => r.id === Number(m[1])) ?? demoAgentRuns[0]
    const approved = m[2] === 'approve'
    const approval = demoAgentApprovals.find((a) => a.run_id === run.id) ?? demoAgentApprovals[0]
    if (approval) {
      approval.status = approved ? 'approved' : 'rejected'
      approval.decision_reason = String(body.reason || '')
      approval.updated_at = now()
    }
    run.status = approved ? 'succeeded' : 'cancelled'
    run.output = approved ? '审批已通过，工单已创建（演示模式）。' : '审批已拒绝，运行终止。'
    run.updated_at = now()
    return { run, approval }
  }],
  ['get', /^\/api\/v1\/ai\/agent-kernel\/approvals$/, (_m, _b, q) => {
    const status = q.get('status') || ''
    const filtered = status ? demoAgentApprovals.filter((a) => a.status === status) : demoAgentApprovals
    return paged(filtered, q)
  }],
  ['get', /^\/api\/v1\/ai\/agent-kernel\/sessions$/, (_m, _b, q) => paged(demoAgentSessions, q)],
  ['get', /^\/api\/v1\/ai\/agent-kernel\/sessions\/(\d+)$/, (m) => {
    const session = demoAgentSessions.find((s) => s.id === Number(m[1])) ?? demoAgentSessions[0]
    const runs = demoAgentRuns.filter((r) => r.session_id === session.id).map((r) => ({
      id: r.id,
      status: r.status,
      input: r.input,
      output: r.output,
      created_at: r.created_at,
      finished_at: r.finished_at,
    }))
    return { session, runs }
  }],

  // MCP Servers & Custom Tools
  ['get', /^\/api\/v1\/ai\/mcp-servers$/, () => ({ list: demoMcpServers })],
  ['post', /^\/api\/v1\/ai\/mcp-servers$/, (_m, body) => {
    const item = { id: nextID(), tenant_id: 1, name: String(body.name || '新 MCP 服务'), transport: String(body.transport || 'streamable_http'), endpoint: String(body.endpoint || 'https://mcp.demo.example'), headers_json: String(body.headers_json || '{}'), enabled: body.enabled !== false, cached_tools: [], last_synced_at: now(), created_at: now(), updated_at: now() }
    demoMcpServers.unshift(item)
    return item
  }],
  ['put', /^\/api\/v1\/ai\/mcp-servers\/(\d+)$/, (m, body) => {
    const i = demoMcpServers.findIndex((s) => s.id === Number(m[1]))
    if (i >= 0) demoMcpServers[i] = { ...demoMcpServers[i], ...body, updated_at: now() } as (typeof demoMcpServers)[number]
    return demoMcpServers[i] ?? {}
  }],
  ['post', /^\/api\/v1\/ai\/mcp-servers\/(\d+)\/sync$/, (m) => {
    const s = demoMcpServers.find((x) => x.id === Number(m[1])) ?? demoMcpServers[0]
    s.last_synced_at = now()
    return s
  }],
  ['delete', /^\/api\/v1\/ai\/mcp-servers\/(\d+)$/, (m) => {
    const i = demoMcpServers.findIndex((s) => s.id === Number(m[1]))
    if (i >= 0) demoMcpServers.splice(i, 1)
    return {}
  }],
  ['get', /^\/api\/v1\/ai\/custom-tools$/, () => ({ list: demoCustomTools })],
  ['post', /^\/api\/v1\/ai\/custom-tools$/, (_m, body) => {
    const item = { id: nextID(), tenant_id: 1, name: String(body.name || 'custom.tool'), description: String(body.description || ''), method: String(body.method || 'POST'), endpoint: String(body.endpoint || ''), headers_json: String(body.headers_json || '{}'), input_schema: (body.input_schema as Record<string, unknown>) || {}, timeout_sec: Number(body.timeout_sec || 10), requires_approval: Boolean(body.requires_approval), enabled: body.enabled !== false, created_at: now(), updated_at: now() }
    demoCustomTools.unshift(item as (typeof demoCustomTools)[number])
    return item
  }],
  ['put', /^\/api\/v1\/ai\/custom-tools\/(\d+)$/, (m, body) => {
    const i = demoCustomTools.findIndex((t) => t.id === Number(m[1]))
    if (i >= 0) demoCustomTools[i] = { ...demoCustomTools[i], ...body, updated_at: now() } as (typeof demoCustomTools)[number]
    return demoCustomTools[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/ai\/custom-tools\/(\d+)$/, (m) => {
    const i = demoCustomTools.findIndex((t) => t.id === Number(m[1]))
    if (i >= 0) demoCustomTools.splice(i, 1)
    return {}
  }],

  // Triggers & Eval Suites
  ['get', /^\/api\/v1\/ai\/agent-kernel\/triggers$/, (_m, _b, q) => {
    const agentId = Number(q.get('agent_id') || 0)
    return { list: agentId ? demoAgentTriggers.filter((tr) => tr.agent_id === agentId) : demoAgentTriggers }
  }],
  ['post', /^\/api\/v1\/ai\/agent-kernel\/triggers$/, (_m, body) => {
    const tr = {
      id: nextID(),
      tenant_id: 1,
      agent_id: Number(body.agent_id || 1),
      name: String(body.name || '演示触发器'),
      description: String(body.description || ''),
      trigger_type: String(body.trigger_type || 'schedule'),
      interval_minutes: Number(body.interval_minutes || 60),
      webhook_token: body.trigger_type === 'webhook' ? 'demo-webhook-token-placeholder' : '',
      input_template: String(body.input_template || ''),
      enabled: body.enabled !== false,
      last_triggered_at: undefined as string | undefined,
      next_run_at: daysAgo(-1, 9),
      last_run_id: undefined as number | undefined,
      trigger_count: 0,
      created_by: 1,
      created_at: now(),
      updated_at: now(),
    }
    demoAgentTriggers.unshift(tr as (typeof demoAgentTriggers)[number])
    return tr
  }],
  ['put', /^\/api\/v1\/ai\/agent-kernel\/triggers\/(\d+)$/, (m, body) => {
    const i = demoAgentTriggers.findIndex((tr) => tr.id === Number(m[1]))
    if (i >= 0) demoAgentTriggers[i] = { ...demoAgentTriggers[i], ...body, updated_at: now() } as (typeof demoAgentTriggers)[number]
    return demoAgentTriggers[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/ai\/agent-kernel\/triggers\/(\d+)$/, (m) => {
    const i = demoAgentTriggers.findIndex((tr) => tr.id === Number(m[1]))
    if (i >= 0) demoAgentTriggers.splice(i, 1)
    return { deleted: true }
  }],
  ['post', /^\/api\/v1\/ai\/agent-kernel\/triggers\/(\d+)\/fire$/, (m) => {
    const tr = demoAgentTriggers.find((x) => x.id === Number(m[1]))
    const run = {
      id: nextID(),
      tenant_id: 1,
      agent_definition_id: tr?.agent_id ?? 1,
      agent_version_id: 101,
      session_id: 301,
      requested_by: 1,
      idempotency_key: `demo-trigger-${Date.now()}`,
      input: tr?.input_template || '触发器手动测试执行',
      status: 'succeeded',
      attempt: 1,
      max_steps: 8,
      timeout_seconds: 120,
      output: '演示模式已执行触发器任务。',
      error_code: '',
      error_message: '',
      started_at: now(),
      finished_at: now(),
      created_at: now(),
      updated_at: now(),
    }
    demoAgentRuns.unshift(run)
    if (tr) {
      tr.last_run_id = run.id
      tr.last_triggered_at = now()
      tr.trigger_count += 1
    }
    return { run }
  }],
  ['get', /^\/api\/v1\/ai\/agent-kernel\/eval-suites$/, (_m, _b, q) => {
    const agentId = Number(q.get('agent_id') || 0)
    return { list: agentId ? demoAgentEvalSuites.filter((s) => s.agent_id === agentId) : demoAgentEvalSuites }
  }],
  ['post', /^\/api\/v1\/ai\/agent-kernel\/eval-suites$/, (_m, body) => {
    const suite = { id: nextID(), tenant_id: 1, agent_id: Number(body.agent_id || 1), name: String(body.name || '新评测集'), description: String(body.description || ''), cases: Array.isArray(body.cases) ? body.cases : [], created_by: 1, created_at: now(), updated_at: now() }
    demoAgentEvalSuites.unshift(suite as (typeof demoAgentEvalSuites)[number])
    return suite
  }],
  ['put', /^\/api\/v1\/ai\/agent-kernel\/eval-suites\/(\d+)$/, (m, body) => {
    const i = demoAgentEvalSuites.findIndex((s) => s.id === Number(m[1]))
    if (i >= 0) demoAgentEvalSuites[i] = { ...demoAgentEvalSuites[i], ...body, updated_at: now() } as (typeof demoAgentEvalSuites)[number]
    return demoAgentEvalSuites[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/ai\/agent-kernel\/eval-suites\/(\d+)$/, (m) => {
    const i = demoAgentEvalSuites.findIndex((s) => s.id === Number(m[1]))
    if (i >= 0) demoAgentEvalSuites.splice(i, 1)
    return { deleted: true }
  }],
  ['post', /^\/api\/v1\/ai\/agent-kernel\/eval-suites\/(\d+)\/run$/, (m) => {
    const suite = demoAgentEvalSuites.find((s) => s.id === Number(m[1])) ?? demoAgentEvalSuites[0]
    const run = { ...demoAgentEvalRuns[0], id: nextID(), suite_id: suite.id, agent_id: suite.agent_id, started_at: now(), finished_at: now(), created_at: now() }
    demoAgentEvalRuns.unshift(run)
    return run
  }],
  ['get', /^\/api\/v1\/ai\/agent-kernel\/eval-runs$/, (_m, _b, q) => {
    const suiteId = Number(q.get('suite_id') || 0)
    const agentId = Number(q.get('agent_id') || 0)
    const filtered = demoAgentEvalRuns.filter((r) => {
      if (suiteId && r.suite_id !== suiteId) return false
      if (agentId && r.agent_id !== agentId) return false
      return true
    })
    return { list: filtered }
  }],
  ['get', /^\/api\/v1\/ai\/agent-kernel\/eval-runs\/(\d+)$/, (m) => demoAgentEvalRuns.find((r) => r.id === Number(m[1])) ?? demoAgentEvalRuns[0]],
]
