import type {
  Ticket,
  TicketEvent,
  TicketMacro,
  TicketRoutingRule,
  TicketSLAPolicyItem,
  TicketTemplate,
} from '@/api/ticket'
import { daysAgo, hoursAgo, makeCsvBlob, nextID, now, paged, type DemoRoute } from './types'

const demoTickets: Ticket[] = [
  {
    id: 1,
    ticket_no: 'TK-202612-0001',
    title: '企业 SSO 登录后角色同步异常',
    description: '测试环境配置 Okta OIDC 组映射后，新登录用户未自动绑定运营管理员角色。',
    status: 'in_progress',
    priority: 'high',
    category: '账号权限',
    tags: ['SSO', 'OIDC'],
    source: 'im',
    creator_user_id: 2,
    assignee_user_id: 1,
    conversation_public_id: 'conv_demo_001',
    contact_name: '陈经理',
    contact_phone: '13900001001',
    due_at: daysAgo(-1, 18),
    first_response_due_at: daysAgo(0, 12),
    first_response_at: daysAgo(0, 9),
    created_at: daysAgo(1, 9),
    updated_at: daysAgo(0, 10),
  },
  {
    id: 2,
    ticket_no: 'TK-202612-0002',
    title: '月度服务费电子专票开具申请',
    description: '请协助核对 11 月账单并补开增值税电子专用发票。',
    status: 'open',
    priority: 'normal',
    category: '财务开票',
    tags: ['发票', '账单'],
    source: 'manual',
    creator_user_id: 3,
    assignee_user_id: 2,
    contact_name: '林财务',
    contact_phone: '13900001002',
    due_at: daysAgo(-2, 18),
    created_at: daysAgo(2, 14),
    updated_at: daysAgo(1, 16),
  },
  {
    id: 3,
    ticket_no: 'TK-202612-0003',
    title: 'RAG 知识库 PDF 文档解析耗时偏高',
    description: '上传 30MB 产品手册后向量索引耗时超过 2 分钟，期望优化分块与并发度。',
    status: 'resolved',
    priority: 'urgent',
    category: '技术支持',
    tags: ['AI', '知识库', '性能'],
    source: 'call',
    creator_user_id: 2,
    assignee_user_id: 1,
    contact_name: '周工',
    contact_phone: '13900001003',
    first_response_at: daysAgo(4, 10),
    resolved_at: daysAgo(3, 15),
    rating_score: 5,
    rating_comment: '响应很快，问题已定位解决',
    rated_at: daysAgo(3, 16),
    created_at: daysAgo(4, 9),
    updated_at: daysAgo(3, 16),
  },
]

const ticketEventsMap: Record<number, TicketEvent[]> = {
  1: [
    { id: 1, ticket_id: 1, kind: 'created', content: '从在线客服会话 conv_demo_001 转建工单', by_user_id: 2, created_at: daysAgo(1, 9) },
    { id: 2, ticket_id: 1, kind: 'comment', content: '已核查 Okta groups claim，正在验证 role_mapping_json 大小写匹配。', is_internal: true, by_user_id: 1, created_at: hoursAgo(3) },
  ],
  2: [
    { id: 3, ticket_id: 2, kind: 'created', content: '创建财务开票工单', by_user_id: 3, created_at: daysAgo(2, 14) },
  ],
  3: [
    { id: 4, ticket_id: 3, kind: 'created', content: '来电反馈知识库索引性能问题', by_user_id: 2, created_at: daysAgo(4, 9) },
    { id: 5, ticket_id: 3, kind: 'status_change', from_status: 'in_progress', to_status: 'resolved', content: '已调整分块并发参数，30MB PDF 索引缩短至 18 秒。', by_user_id: 1, created_at: daysAgo(3, 15) },
  ],
}

const demoTicketSLAPolicy = { urgent_hours: 2, high_hours: 8, normal_hours: 24, low_hours: 72 }

const demoTicketSLAPolicies: TicketSLAPolicyItem[] = [
  { id: 1, priority: 'urgent', frt_minutes: 15, resolution_minutes: 120, business_hours_only: false, escalate_to_user_id: 1, enabled: true, updated_at: daysAgo(10) },
  { id: 2, priority: 'high', frt_minutes: 30, resolution_minutes: 480, business_hours_only: true, escalate_to_user_id: 1, enabled: true, updated_at: daysAgo(10) },
  { id: 3, priority: 'normal', frt_minutes: 120, resolution_minutes: 1440, business_hours_only: true, escalate_to_user_id: 2, enabled: true, updated_at: daysAgo(10) },
  { id: 4, priority: 'low', frt_minutes: 240, resolution_minutes: 4320, business_hours_only: true, escalate_to_user_id: 2, enabled: true, updated_at: daysAgo(10) },
]

const demoRoutingRules: TicketRoutingRule[] = [
  { id: 1, name: 'SSO / 权限类自动派给技术负责人', priority_filter: '', category_filter: '账号权限', source_filter: '', keyword_contains: 'SSO', assign_user_id: 1, sort: 1, enabled: true, created_at: daysAgo(15) },
  { id: 2, name: '财务开票派给运营主管', priority_filter: '', category_filter: '财务开票', source_filter: '', keyword_contains: '发票', assign_user_id: 2, sort: 2, enabled: true, created_at: daysAgo(15) },
]

const demoTemplates: TicketTemplate[] = [
  { id: 1, name: 'SSO / OAuth2 接入排查', description: '收集租户 SSO 配置与回调日志的标准模板', default_title: 'SSO 接入异常排查：', default_body: '1. 身份源类型：\n2. 租户编码：\n3. 报错截图或 Request ID：', default_priority: 'high', default_category: '账号权限', default_tags: ['SSO'], default_assignee_id: 1, sort: 1, enabled: true, created_by: 1, created_at: daysAgo(20) },
  { id: 2, name: '增值税专票申请', description: '客户开票信息登记', default_title: '电子专票开具申请：', default_body: '开票抬头：\n税号：\n账单周期：', default_priority: 'normal', default_category: '财务开票', default_tags: ['发票'], default_assignee_id: 2, sort: 2, enabled: true, created_by: 1, created_at: daysAgo(18) },
]

const demoMacros: TicketMacro[] = [
  { id: 1, name: '请求补充日志与复现步骤', description: '快速回复客户并标记处理中', reply_content: '您好，为加快定位进度，请补充报错时间点、请求 ID 或浏览器控制台截图，感谢配合！', is_internal: false, set_status: 'in_progress', add_tags: ['待补充'], assign_user_id: 0, scope: 'team', sort: 1, created_by: 1, created_at: daysAgo(12) },
  { id: 2, name: '确认已解决并邀请评价', description: '置为已解决并发送满意度回访话术', reply_content: '问题已处理完成，如确认恢复正常欢迎为本次服务打分评价，祝工作顺利！', is_internal: false, set_status: 'resolved', assign_user_id: 0, scope: 'team', sort: 2, created_by: 1, created_at: daysAgo(12) },
]

function buildDemoTicketAnalytics(days: number) {
  const safeDays = Math.min(Math.max(1, Number.isFinite(days) ? days : 30), 90)
  const scale = safeDays <= 7 ? 0.35 : safeDays <= 30 ? 1 : 2.6
  const totalCreated = Math.max(6, Math.round(68 * scale))
  const totalResolved = Math.max(4, Math.round(58 * scale))
  const totalClosed = Math.max(3, Math.round(42 * scale))
  const trendLen = Math.min(safeDays, 30)
  const dailyTrend = Array.from({ length: trendLen }, (_, i) => {
    const day = daysAgo(trendLen - 1 - i).slice(0, 10)
    const created = 1 + ((i * 3 + 1) % 5)
    const resolved = Math.max(0, created - (i % 4 === 0 ? 1 : 0))
    const overdue = i % 7 === 2 ? 1 : 0
    return { day, created, resolved, overdue }
  })
  return {
    days: safeDays,
    total_created: totalCreated,
    total_resolved: totalResolved,
    total_closed: totalClosed,
    overdue_open: 2,
    escalation_count: safeDays <= 7 ? 1 : 3,
    avg_frt_minutes: 18.4,
    avg_mttr_minutes: 164.5,
    frt_met_rate: 0.942,
    sla_met_rate: 0.918,
    rated_count: Math.max(3, Math.round(28 * scale)),
    avg_rating: 4.78,
    score_dist: { '5': 22, '4': 4, '3': 2, '2': 0, '1': 0 },
    by_priority: [
      { key: 'urgent', count: Math.round(7 * scale) },
      { key: 'high', count: Math.round(16 * scale) },
      { key: 'normal', count: Math.round(35 * scale) },
      { key: 'low', count: Math.round(10 * scale) },
    ],
    by_source: [
      { key: 'im', count: Math.round(31 * scale) },
      { key: 'manual', count: Math.round(20 * scale) },
      { key: 'call', count: Math.round(14 * scale) },
      { key: 'other', count: Math.round(3 * scale) },
    ],
    by_category: [
      { key: '技术支持', count: Math.round(28 * scale) },
      { key: '账号权限', count: Math.round(15 * scale) },
      { key: '产品咨询', count: Math.round(12 * scale) },
      { key: '财务开票', count: Math.round(8 * scale) },
      { key: '售后投诉', count: Math.round(5 * scale) },
    ],
    top_tags: [
      { key: 'SSO', count: Math.round(12 * scale) },
      { key: 'AI', count: Math.round(10 * scale) },
      { key: 'SLA', count: Math.round(8 * scale) },
      { key: '性能', count: Math.round(6 * scale) },
      { key: '发票', count: Math.round(5 * scale) },
    ],
    daily_trend: dailyTrend,
    agents: [
      { user_id: 1, assigned: Math.round(34 * scale), resolved: Math.round(31 * scale), overdue: 1, avg_frt_minutes: 14.2, avg_mttr_minutes: 138.0, rated_count: Math.round(16 * scale), avg_rating: 4.9 },
      { user_id: 2, assigned: Math.round(22 * scale), resolved: Math.round(19 * scale), overdue: 1, avg_frt_minutes: 21.5, avg_mttr_minutes: 186.4, rated_count: Math.round(9 * scale), avg_rating: 4.6 },
      { user_id: 3, assigned: Math.round(12 * scale), resolved: Math.round(8 * scale), overdue: 0, avg_frt_minutes: 26.0, avg_mttr_minutes: 210.0, rated_count: Math.round(3 * scale), avg_rating: 4.5 },
    ],
  }
}

export const ticketRoutes: DemoRoute[] = [
  ['get', /^\/api\/v1\/ticket\/stats$/, () => ({
    open: demoTickets.filter((t) => t.status === 'open').length + 4,
    in_progress: demoTickets.filter((t) => t.status === 'in_progress').length + 2,
    resolved: demoTickets.filter((t) => t.status === 'resolved').length + 17,
    closed: 42,
    overdue: 2,
    unassigned: 1,
    mine_open: 3,
    mine_overdue: 1,
    rated_count: 28,
    avg_rating: 4.78,
  })],
  ['get', /^\/api\/v1\/ticket\/analytics$/, (_m, _b, q) => buildDemoTicketAnalytics(Number(q.get('days') || 30))],
  ['get', /^\/api\/v1\/ticket\/export$/, () => makeCsvBlob(['ticket_no', 'title', 'status', 'priority', 'category'], demoTickets.map((t) => [t.ticket_no, t.title, t.status, t.priority, t.category]))],

  // SLA / 路由 / 模板 / 宏
  ['get', /^\/api\/v1\/ticket\/sla$/, () => demoTicketSLAPolicy],
  ['get', /^\/api\/v1\/ticket\/sla\/policies$/, () => ({ list: [...demoTicketSLAPolicies] })],
  ['put', /^\/api\/v1\/ticket\/sla\/policies\/([^/]+)$/, (m, body) => {
    const prio = decodeURIComponent(m[1])
    const idx = demoTicketSLAPolicies.findIndex((p) => p.priority === prio)
    const updated: TicketSLAPolicyItem = {
      ...(demoTicketSLAPolicies[idx] ?? { id: nextID(), priority: prio, frt_minutes: 60, resolution_minutes: 480, business_hours_only: true, escalate_to_user_id: 1, enabled: true }),
      ...body,
      priority: prio,
      updated_at: now(),
    } as TicketSLAPolicyItem
    if (idx >= 0) demoTicketSLAPolicies[idx] = updated
    else demoTicketSLAPolicies.push(updated)
    return updated
  }],
  ['get', /^\/api\/v1\/ticket\/routing-rules$/, () => ({ list: [...demoRoutingRules] })],
  ['post', /^\/api\/v1\/ticket\/routing-rules$/, (_m, body) => {
    const r: TicketRoutingRule = {
      id: nextID(),
      name: String(body.name || '新分派规则'),
      priority_filter: String(body.priority_filter || ''),
      category_filter: String(body.category_filter || ''),
      source_filter: String(body.source_filter || ''),
      keyword_contains: String(body.keyword_contains || ''),
      assign_user_id: Number(body.assign_user_id || 1),
      sort: Number(body.sort || 10),
      enabled: body.enabled !== false,
      created_at: now(),
    }
    demoRoutingRules.push(r)
    return r
  }],
  ['put', /^\/api\/v1\/ticket\/routing-rules\/(\d+)$/, (m, body) => {
    const i = demoRoutingRules.findIndex((r) => r.id === Number(m[1]))
    if (i >= 0) demoRoutingRules[i] = { ...demoRoutingRules[i], ...body } as TicketRoutingRule
    return demoRoutingRules[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/ticket\/routing-rules\/(\d+)$/, (m) => {
    const i = demoRoutingRules.findIndex((r) => r.id === Number(m[1]))
    if (i >= 0) demoRoutingRules.splice(i, 1)
    return { deleted: true }
  }],
  ['get', /^\/api\/v1\/ticket\/templates$/, (_m, _b, q) => {
    const enabledOnly = q.get('enabled') === '1'
    return { list: enabledOnly ? demoTemplates.filter((t) => t.enabled) : [...demoTemplates] }
  }],
  ['post', /^\/api\/v1\/ticket\/templates$/, (_m, body) => {
    const tpl: TicketTemplate = {
      id: nextID(),
      name: String(body.name || '新工单模板'),
      description: String(body.description || ''),
      default_title: String(body.default_title || ''),
      default_body: String(body.default_body || ''),
      default_priority: String(body.default_priority || 'normal'),
      default_category: String(body.default_category || '技术支持'),
      default_tags: Array.isArray(body.default_tags) ? body.default_tags.map(String) : [],
      default_assignee_id: Number(body.default_assignee_id || 1),
      sort: Number(body.sort || 10),
      enabled: body.enabled !== false,
      created_by: 1,
      created_at: now(),
    }
    demoTemplates.push(tpl)
    return tpl
  }],
  ['put', /^\/api\/v1\/ticket\/templates\/(\d+)$/, (m, body) => {
    const i = demoTemplates.findIndex((t) => t.id === Number(m[1]))
    if (i >= 0) demoTemplates[i] = { ...demoTemplates[i], ...body } as TicketTemplate
    return demoTemplates[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/ticket\/templates\/(\d+)$/, (m) => {
    const i = demoTemplates.findIndex((t) => t.id === Number(m[1]))
    if (i >= 0) demoTemplates.splice(i, 1)
    return { deleted: true }
  }],
  ['get', /^\/api\/v1\/ticket\/macros$/, () => ({ list: [...demoMacros] })],
  ['post', /^\/api\/v1\/ticket\/macros$/, (_m, body) => {
    const mac: TicketMacro = {
      id: nextID(),
      name: String(body.name || '新快捷宏'),
      description: String(body.description || ''),
      reply_content: String(body.reply_content || ''),
      is_internal: Boolean(body.is_internal),
      set_status: body.set_status ? String(body.set_status) : undefined,
      set_priority: body.set_priority ? String(body.set_priority) : undefined,
      set_category: body.set_category ? String(body.set_category) : undefined,
      add_tags: Array.isArray(body.add_tags) ? body.add_tags.map(String) : [],
      assign_user_id: Number(body.assign_user_id || 0),
      scope: String(body.scope || 'team'),
      sort: Number(body.sort || 10),
      created_by: 1,
      created_at: now(),
    }
    demoMacros.push(mac)
    return mac
  }],
  ['put', /^\/api\/v1\/ticket\/macros\/(\d+)$/, (m, body) => {
    const i = demoMacros.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) demoMacros[i] = { ...demoMacros[i], ...body } as TicketMacro
    return demoMacros[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/ticket\/macros\/(\d+)$/, (m) => {
    const i = demoMacros.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) demoMacros.splice(i, 1)
    return { deleted: true }
  }],

  // AI 辅助分诊 / 摘要 / 草拟回复
  ['post', /^\/api\/v1\/ticket\/ai\/triage$/, (_m, body) => ({
    priority: String(body.title || '').includes('异常') ? 'high' : 'normal',
    category: String(body.title || '').includes('发票') ? '财务开票' : '技术支持',
    tags: ['AI建议', '演示'],
    reason: '演示模式基于标题与正文语义自动推荐优先级与分类',
    source: 'rule',
  })],

  // 工单 CRUD 与工作流动作
  ['post', /^\/api\/v1\/ticket\/tickets\/batch$/, (_m, body) => {
    const ids = Array.isArray(body.ids) ? body.ids.map(Number) : []
    for (const id of ids) {
      const tk = demoTickets.find((x) => x.id === id)
      if (!tk) continue
      if (body.action === 'status' && body.status) tk.status = String(body.status)
      if (body.action === 'priority' && body.priority) tk.priority = String(body.priority)
      if (body.action === 'assign' && body.assignee_user_id) tk.assignee_user_id = Number(body.assignee_user_id)
      if (body.action === 'category' && body.category) tk.category = String(body.category)
      tk.updated_at = now()
    }
    return { updated: ids.length, skipped: 0 }
  }],
  ['get', /^\/api\/v1\/ticket\/tickets$/, (_m, _b, q) => {
    const kw = (q.get('keyword') || '').trim().toLowerCase()
    const status = q.get('status') || ''
    const priority = q.get('priority') || ''
    const category = q.get('category') || ''
    const filtered = demoTickets.filter((tk) => {
      if (status && tk.status !== status) return false
      if (priority && tk.priority !== priority) return false
      if (category && tk.category !== category) return false
      if (kw && !`${tk.ticket_no} ${tk.title} ${tk.description ?? ''}`.toLowerCase().includes(kw)) return false
      return true
    })
    return paged(filtered, q)
  }],
  ['post', /^\/api\/v1\/ticket\/tickets$/, (_m, body) => {
    const id = nextID()
    const tk: Ticket = {
      id,
      ticket_no: `TK-202612-${String(id).slice(-4)}`,
      title: String(body.title || '新工单'),
      description: body.description ? String(body.description) : '',
      status: 'open',
      priority: String(body.priority || 'normal'),
      category: String(body.category || '技术支持'),
      tags: Array.isArray(body.tags) ? body.tags.map(String) : [],
      source: String(body.source || 'manual'),
      creator_user_id: 1,
      assignee_user_id: Number(body.assignee_user_id || 1),
      contact_name: body.contact_name ? String(body.contact_name) : undefined,
      contact_phone: body.contact_phone ? String(body.contact_phone) : undefined,
      created_at: now(),
      updated_at: now(),
    }
    demoTickets.unshift(tk)
    ticketEventsMap[id] = [{ id: nextID(), ticket_id: id, kind: 'created', content: '创建工单', by_user_id: 1, created_at: now() }]
    return tk
  }],
  ['get', /^\/api\/v1\/ticket\/tickets\/(\d+)\/events$/, (m) => ({
    list: ticketEventsMap[Number(m[1])] ?? [],
  })],
  ['post', /^\/api\/v1\/ticket\/tickets\/(\d+)\/comments$/, (m, body) => {
    const tid = Number(m[1])
    const ev: TicketEvent = {
      id: nextID(),
      ticket_id: tid,
      kind: 'comment',
      content: String(body.content || ''),
      is_internal: Boolean(body.is_internal),
      by_user_id: 1,
      created_at: now(),
    }
    ticketEventsMap[tid] = [...(ticketEventsMap[tid] ?? []), ev]
    return ev
  }],
  ['post', /^\/api\/v1\/ticket\/tickets\/(\d+)\/status$/, (m, body) => {
    const tk = demoTickets.find((x) => x.id === Number(m[1])) ?? demoTickets[0]
    const prev = tk.status
    tk.status = String(body.status || tk.status)
    tk.updated_at = now()
    if (tk.status === 'resolved') tk.resolved_at = now()
    if (tk.status === 'closed') tk.closed_at = now()
    ticketEventsMap[tk.id] = [
      ...(ticketEventsMap[tk.id] ?? []),
      { id: nextID(), ticket_id: tk.id, kind: 'status_change', from_status: prev, to_status: tk.status, content: String(body.note || ''), by_user_id: 1, created_at: now() },
    ]
    return tk
  }],
  ['post', /^\/api\/v1\/ticket\/tickets\/(\d+)\/assign$/, (m, body) => {
    const tk = demoTickets.find((x) => x.id === Number(m[1])) ?? demoTickets[0]
    tk.assignee_user_id = Number(body.assignee_user_id || 1)
    tk.updated_at = now()
    return tk
  }],
  ['post', /^\/api\/v1\/ticket\/tickets\/(\d+)\/apply-macro$/, (m, body) => {
    const tk = demoTickets.find((x) => x.id === Number(m[1])) ?? demoTickets[0]
    const mac = demoMacros.find((x) => x.id === Number(body.macro_id))
    if (mac?.set_status) tk.status = mac.set_status
    tk.updated_at = now()
    return tk
  }],
  ['post', /^\/api\/v1\/ticket\/tickets\/(\d+)\/merge$/, (m, body) => {
    const source = demoTickets.find((x) => x.id === Number(m[1])) ?? demoTickets[0]
    const target = demoTickets.find((x) => x.id === Number(body.target_ticket_id)) ?? demoTickets[0]
    source.status = 'closed'
    source.merged_into_id = target.id
    return { source, target }
  }],
  ['post', /^\/api\/v1\/ticket\/tickets\/(\d+)\/rate$/, (m, body) => {
    const tk = demoTickets.find((x) => x.id === Number(m[1])) ?? demoTickets[0]
    tk.rating_score = Number(body.score || 5)
    tk.rating_comment = String(body.comment || '')
    tk.rated_at = now()
    return tk
  }],
  ['post', /^\/api\/v1\/ticket\/tickets\/(\d+)\/ai\/summarize$/, (m) => {
    const tk = demoTickets.find((x) => x.id === Number(m[1])) ?? demoTickets[0]
    tk.ai_summary = `【AI 摘要】${tk.title}：当前状态 ${tk.status}，已核查主要上下文并给出下一步排查建议。`
    return { summary: tk.ai_summary, source: 'rule' }
  }],
  ['post', /^\/api\/v1\/ticket\/tickets\/(\d+)\/ai\/draft-reply$/, (m) => {
    const tk = demoTickets.find((x) => x.id === Number(m[1])) ?? demoTickets[0]
    return {
      draft: `您好，关于「${tk.title}」我们已完成初步排查，建议确认配置参数并在控制台复测。如有新报错请随时回复。`,
      kb_refs: [{ document_id: 1, title: '企业 OIDC 单点登录配置手册', score: 0.91 }],
      source: 'rule',
    }
  }],
  ['get', /^\/api\/v1\/ticket\/tickets\/(\d+)$/, (m) => {
    const ticket = demoTickets.find((tk) => tk.id === Number(m[1])) ?? demoTickets[0]
    return {
      ticket,
      events: ticketEventsMap[ticket.id] ?? [
        { id: 1, ticket_id: ticket.id, kind: 'created', content: '创建工单', by_user_id: ticket.creator_user_id, created_at: ticket.created_at },
      ],
      children: [],
      parent: null,
      merged_into: null,
    }
  }],
  ['put', /^\/api\/v1\/ticket\/tickets\/(\d+)$/, (m, body) => {
    const i = demoTickets.findIndex((tk) => tk.id === Number(m[1]))
    if (i >= 0) demoTickets[i] = { ...demoTickets[i], ...body, updated_at: now() } as Ticket
    return demoTickets[i] ?? {}
  }],
]
