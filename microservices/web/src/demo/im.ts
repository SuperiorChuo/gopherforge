import type {
  ImAgentSkill,
  ImConversation,
  ImMessage,
  ImPresence,
  ImQuickReply,
  ImSensitiveWord,
  ImSkillGroup,
} from '@/api/im'
import { daysAgo, hoursAgo, makeCsvBlob, nextID, now, paged, type DemoRoute } from './types'

const skillGroups: ImSkillGroup[] = [
  { id: 1, name: '技术支持组', code: 'tech_support', strategy: 'least_loaded', status: 1, agent_count: 2, created_at: daysAgo(60) },
  { id: 2, name: '售前咨询组', code: 'presales', strategy: 'round_robin', status: 1, agent_count: 1, created_at: daysAgo(45) },
]

const onlineAgents: ImPresence[] = [
  { agent_user_id: 1, status: 'online', display_name: '演示管理员', last_seen_at: now(), assigned_count: 1 },
  { agent_user_id: 2, status: 'online', display_name: '张三', last_seen_at: now(), assigned_count: 1 },
  { agent_user_id: 3, status: 'busy', display_name: '李四', last_seen_at: hoursAgo(0.1), assigned_count: 2 },
]

const agentSkills: ImAgentSkill[] = [
  { id: 1, agent_user_id: 1, skill_group_id: 1, max_concurrent: 5, status: 1, presence: onlineAgents[0], assigned_count: 1, skill_group: skillGroups[0] },
  { id: 2, agent_user_id: 2, skill_group_id: 1, max_concurrent: 5, status: 1, presence: onlineAgents[1], assigned_count: 1, skill_group: skillGroups[0] },
  { id: 3, agent_user_id: 3, skill_group_id: 2, max_concurrent: 4, status: 1, presence: onlineAgents[2], assigned_count: 2, skill_group: skillGroups[1] },
]

const conversations: ImConversation[] = [
  {
    id: 1,
    public_id: 'conv_demo_001',
    status: 'assigned',
    visitor_id: 101,
    visitor_name: '陈经理',
    visitor_phone: '13900001001',
    visitor_tags: 'VIP,企业版',
    agent_user_id: 1,
    skill_group_id: 1,
    channel: 'web',
    context: JSON.stringify({ page_title: 'SSO 单点登录文档', page_url: 'https://demo.example/docs/sso', client_ip: '203.0.113.88', ip_location: '广东 深圳' }),
    summary: '客户咨询 Okta OIDC 组映射到系统角色的配置方法。',
    last_message_preview: '请问 role_mapping_json 里 key 是填 Okta 组名吗？',
    last_message_at: hoursAgo(0.2),
    last_visitor_msg_at: hoursAgo(0.2),
    assigned_at: hoursAgo(0.5),
    first_agent_reply_at: hoursAgo(0.45),
    human_transferred: true,
    qa_score: 94,
    qa_risk_level: 'low',
    unread_count: 1,
    created_at: hoursAgo(0.6),
  },
  {
    id: 2,
    public_id: 'conv_demo_002',
    status: 'queued',
    visitor_id: 102,
    visitor_name: '林女士',
    visitor_phone: '13900001002',
    visitor_tags: '新客户',
    skill_group_id: 2,
    channel: 'web',
    context: JSON.stringify({ page_title: '私有化部署方案', page_url: 'https://demo.example/pricing', client_ip: '203.0.113.91', ip_location: '上海' }),
    last_message_preview: '想了解私有化多租户版是否支持飞书扫码登录？',
    last_message_at: hoursAgo(0.1),
    last_visitor_msg_at: hoursAgo(0.1),
    queued_at: hoursAgo(0.1),
    human_transferred: true,
    unread_count: 1,
    created_at: hoursAgo(0.15),
  },
  {
    id: 3,
    public_id: 'conv_demo_003',
    status: 'closed',
    visitor_id: 103,
    visitor_name: '周先生',
    visitor_phone: '13900001003',
    agent_user_id: 2,
    skill_group_id: 1,
    channel: 'web',
    summary: '知识库 PDF 上传超时反馈，建议升级至分片上传并已转工单。',
    last_message_preview: '等待时间稍微有点长，希望能加快排查。',
    last_message_at: daysAgo(1, 16),
    assigned_at: daysAgo(1, 15),
    closed_at: daysAgo(1, 16),
    rating_score: 2,
    rating_comment: '排队等待时间偏长，建议增加技术坐席。',
    rated_at: daysAgo(1, 16),
    qa_score: 72,
    qa_risk_level: 'medium',
    qa_report: JSON.stringify({ score: 72, risk_level: 'medium', politeness: 22, resolution: 18, compliance: 20, issues: ['首次响应超过 120 秒'], summary: '坐席态度规范但排队与首响偏慢' }),
    created_at: daysAgo(1, 15),
  },
]

const messagesByConv: Record<string, ImMessage[]> = {
  conv_demo_001: [
    { id: 1, conversation_id: 1, sender_type: 'visitor', msg_type: 'text', visibility: 'public', content: JSON.stringify({ text: '您好，我在配置 Okta OIDC 登录，请问 role_mapping_json 里 key 是填 Okta 组名吗？' }), seq: 1, created_at: hoursAgo(0.6) },
    { id: 2, conversation_id: 1, sender_type: 'bot', msg_type: 'text', visibility: 'public', feedback: 'up', content: JSON.stringify({ text: '是的，key 对应 OIDC groups claim 中的分组名称，value 为系统角色 ID。如需要人工协助校验配置，可点击转人工。' }), seq: 2, created_at: hoursAgo(0.55) },
    { id: 3, conversation_id: 1, sender_type: 'agent', sender_id: 1, msg_type: 'text', visibility: 'public', content: JSON.stringify({ text: '您好陈经理，我是技术支持坐席。请确认 Okta 应用的 Groups claim filter 已开启，我们可以一起核对一下。' }), seq: 3, created_at: hoursAgo(0.45) },
  ],
  conv_demo_002: [
    { id: 4, conversation_id: 2, sender_type: 'visitor', msg_type: 'text', visibility: 'public', content: JSON.stringify({ text: '想了解私有化多租户版是否支持飞书扫码登录？' }), seq: 1, created_at: hoursAgo(0.15) },
  ],
  conv_demo_003: [
    { id: 5, conversation_id: 3, sender_type: 'visitor', msg_type: 'text', visibility: 'public', content: JSON.stringify({ text: '上传 30MB PDF 解析很慢，等待时间稍微有点长。' }), seq: 1, created_at: daysAgo(1, 15) },
    { id: 6, conversation_id: 3, sender_type: 'agent', sender_id: 2, msg_type: 'text', visibility: 'public', content: JSON.stringify({ text: '非常抱歉让您久等了，我已为您创建高优工单 TK-202612-0003 跟进优化。' }), seq: 2, created_at: daysAgo(1, 16) },
  ],
}

const quickReplies: ImQuickReply[] = [
  { id: 1, title: '欢迎语', content: '您好！欢迎咨询 GopherForge 技术支持，请问有什么可以帮您？', category: '常用语', scope: 'team', sort: 1, created_by: 1 },
  { id: 2, title: '引导提供 Request ID', content: '为加快排查进度，烦请提供报错页面的 Request ID 或时间点，我们立刻核查日志。', category: '技术排查', scope: 'team', sort: 2, created_by: 1 },
]

const imSites = [
  {
    id: 1,
    app_key: 'site_demo_portal_01',
    name: '企业官网与文档中心',
    welcome_text: '您好！欢迎体验 GopherForge 智能客服，有什么可以帮您？',
    allowed_origins: 'https://demo.gopherforge.example',
    default_skill_group_id: 1,
    status: 1,
    bot_enabled: true,
    bot_kb_enabled: true,
    bot_model_id: 1,
    kb_collection_id: 2,
    auto_transfer_miss_count: 2,
    bot_tools_enabled: true,
    sla_queue_seconds: 60,
    sla_reply_seconds: 120,
    auto_qa_enabled: true,
    hmac_secret_enabled: true,
    widget_config: JSON.stringify({ primary_color: '#2563eb', position: 'right', launcher_text: '在线咨询', pre_chat_enabled: false, quick_questions: ['如何配置 SSO？', '如何私有化部署？'] }),
    snippet: '<script src="/im/widget.js" data-app-key="site_demo_portal_01" async></script>',
  },
]

const kbMisses = [
  { id: 1, site_id: 1, conversation_public_id: 'conv_demo_001', visitor_id: 101, question: 'Okta 多租户自定义域名回调 URI 如何配置？', status: 'open', note: '', created_at: hoursAgo(4) },
  { id: 2, site_id: 1, conversation_public_id: 'conv_demo_002', visitor_id: 102, question: '企业微信私有化版是否支持同步部门主管字段？', status: 'open', note: '', created_at: daysAgo(1, 11) },
  { id: 3, site_id: 1, conversation_public_id: 'conv_demo_003', visitor_id: 103, question: '如何开具增值税电子专用发票？', status: 'resolved', note: '已补充至客服 FAQ 知识库', created_at: daysAgo(3, 10) },
]

const sensitiveWords: ImSensitiveWord[] = [
  { id: 1, word: '私下转账', action: 'block', tag: '交易风控', status: 1, created_by: 1, created_at: daysAgo(30), updated_at: daysAgo(30) },
  { id: 2, word: '测试违禁词', action: 'mask', tag: '演示规则', status: 1, created_by: 1, created_at: daysAgo(10), updated_at: daysAgo(10) },
]

let myPresence: ImPresence = { ...onlineAgents[0] }

export const imRoutes: DemoRoute[] = [
  // WS 票据
  ['post', /^\/api\/v1\/im\/(agent\/)?ws\/ticket$/, () => ({ ticket: 'demo-im-ws-ticket' })],

  // 坐席状态与会话
  ['get', /^\/api\/v1\/im\/agent\/me$/, () => ({
    user_id: 1,
    username: 'admin',
    presence: myPresence,
    skills: agentSkills.filter((s) => s.agent_user_id === 1),
    assigned_count: conversations.filter((c) => c.agent_user_id === 1 && c.status === 'assigned').length,
    skill_groups_all: skillGroups,
  })],
  ['put', /^\/api\/v1\/im\/agent\/presence$/, (_m, body) => {
    myPresence = { ...myPresence, status: String(body.status || 'online'), display_name: body.display_name ? String(body.display_name) : myPresence.display_name, last_seen_at: now() }
    return myPresence
  }],
  ['get', /^\/api\/v1\/im\/agent\/online$/, () => ({ list: onlineAgents })],
  ['get', /^\/api\/v1\/im\/agent\/queue$/, (_m, _b, q) => {
    const sg = Number(q.get('skill_group_id') || 0)
    const list = conversations.filter((c) => c.status === 'queued' && (!sg || c.skill_group_id === sg))
    return { list, queue_size: list.length, online_agents: onlineAgents }
  }],
  ['get', /^\/api\/v1\/im\/agent\/conversations$/, (_m, _b, q) => {
    const scope = q.get('scope') || 'all'
    const sg = Number(q.get('skill_group_id') || 0)
    const list = conversations.filter((c) => {
      if (sg && c.skill_group_id !== sg) return false
      if (scope === 'mine') return c.agent_user_id === 1 && c.status !== 'closed'
      if (scope === 'queue') return c.status === 'queued'
      if (scope === 'closed') return c.status === 'closed'
      if (scope === 'bot') return c.status === 'bot'
      if (scope === 'offline') return Boolean(c.has_offline_message)
      return true
    })
    return { list, scope }
  }],
  ['post', /^\/api\/v1\/im\/agent\/conversations\/([^/]+)\/accept$/, (m) => {
    const c = conversations.find((x) => x.public_id === m[1]) ?? conversations[0]
    c.status = 'assigned'
    c.agent_user_id = 1
    c.assigned_at = now()
    return c
  }],
  ['post', /^\/api\/v1\/im\/agent\/conversations\/([^/]+)\/transfer$/, (m, body) => {
    const c = conversations.find((x) => x.public_id === m[1]) ?? conversations[0]
    if (body.target_agent_user_id) c.agent_user_id = Number(body.target_agent_user_id)
    if (body.skill_group_id) c.skill_group_id = Number(body.skill_group_id)
    return c
  }],
  ['post', /^\/api\/v1\/im\/agent\/conversations\/([^/]+)\/takeover$/, (m) => {
    const c = conversations.find((x) => x.public_id === m[1]) ?? conversations[0]
    c.status = 'assigned'
    c.agent_user_id = 1
    return c
  }],
  ['post', /^\/api\/v1\/im\/agent\/conversations\/([^/]+)\/close$/, (m, body) => {
    const c = conversations.find((x) => x.public_id === m[1]) ?? conversations[0]
    c.status = 'closed'
    c.close_reason = String(body.reason || 'agent')
    c.closed_at = now()
    return c
  }],
  ['post', /^\/api\/v1\/im\/agent\/conversations\/([^/]+)\/read$/, (m, body) => {
    const c = conversations.find((x) => x.public_id === m[1])
    if (c) c.unread_count = 0
    return { reader: 'agent', seq: Number(body.seq || 10) }
  }],
  ['post', /^\/api\/v1\/im\/agent\/conversations\/([^/]+)\/summary$/, (m) => {
    const c = conversations.find((x) => x.public_id === m[1]) ?? conversations[0]
    c.summary = c.summary || '演示模式 AI 会话摘要：客户咨询平台接入配置，坐席已提供清晰操作指引。'
    return { summary: c.summary, conversation: c }
  }],
  ['post', /^\/api\/v1\/im\/agent\/conversations\/([^/]+)\/suggest-reply$/, () => ({
    suggestions: [
      '您好，请进入「系统工具 → SSO 身份源」核对回调 URL 与角色映射配置。',
      '已为您同步排查进度，如仍复现请提供对应的 Request ID 以便我们查日志。',
    ],
    source: 'rule',
  })],
  ['post', /^\/api\/v1\/im\/agent\/conversations\/([^/]+)\/qa$/, (m) => {
    const c = conversations.find((x) => x.public_id === m[1]) ?? conversations[0]
    const qa = { score: 92, risk_level: 'low', politeness: 24, resolution: 23, compliance: 25, issues: [], summary: '礼貌规范，准确解答问题（演示质检）', source: 'demo', evaluated_at: now() }
    c.qa_score = qa.score
    c.qa_risk_level = qa.risk_level
    c.qa_report = JSON.stringify(qa)
    return { qa, conversation: c }
  }],
  ['post', /^\/api\/v1\/im\/conversations\/([^/]+)\/transfer_human$/, (m) => {
    const c = conversations.find((x) => x.public_id === m[1]) ?? conversations[0]
    c.status = 'queued'
    c.human_transferred = true
    return c
  }],

  // 访客信息卡与消息
  ['get', /^\/api\/v1\/im\/agent\/conversations\/([^/]+)\/visitor$/, (m) => {
    const c = conversations.find((x) => x.public_id === m[1]) ?? conversations[0]
    let ctx: Record<string, unknown> = {}
    try {
      ctx = c.context ? (JSON.parse(c.context) as Record<string, unknown>) : {}
    } catch {
      ctx = {}
    }
    return {
      visitor: {
        id: c.visitor_id,
        display_name: c.visitor_name || '访客',
        guest_key: `guest_${c.visitor_id}`,
        phone: c.visitor_phone,
        email: `visitor${c.visitor_id}@demo.example`,
        note: '演示客户，重点关注 SSO 与私有化部署能力',
        tags: c.visitor_tags || '企业版',
        banned: false,
        last_seen_at: now(),
        created_at: daysAgo(5),
      },
      conversation_count: 2,
      context: ctx,
      site_name: imSites[0].name,
      channel: c.channel || 'web',
    }
  }],
  ['put', /^\/api\/v1\/im\/agent\/conversations\/([^/]+)\/visitor-note$/, () => ({ saved: true })],
  ['put', /^\/api\/v1\/im\/agent\/conversations\/([^/]+)\/visitor-tags$/, (m, body) => {
    const tags = Array.isArray(body.tags) ? body.tags.map(String) : []
    const c = conversations.find((x) => x.public_id === m[1])
    if (c) c.visitor_tags = tags.join(',')
    return { tags }
  }],
  ['put', /^\/api\/v1\/im\/agent\/conversations\/([^/]+)\/visitor-contact$/, (m, body) => {
    const c = conversations.find((x) => x.public_id === m[1]) ?? conversations[0]
    if (body.display_name) c.visitor_name = String(body.display_name)
    if (body.phone) c.visitor_phone = String(body.phone)
    return { visitor: { id: c.visitor_id, display_name: c.visitor_name || '访客', guest_key: `guest_${c.visitor_id}`, phone: c.visitor_phone, last_seen_at: now(), created_at: daysAgo(5) } }
  }],
  ['put', /^\/api\/v1\/im\/agent\/conversations\/([^/]+)\/visitor-ban$/, (_m, body) => ({ banned: Boolean(body.banned) })],
  ['get', /^\/api\/v1\/im\/agent\/conversations\/([^/]+)\/visitor-history$/, (m) => {
    const c = conversations.find((x) => x.public_id === m[1]) ?? conversations[0]
    return { list: [c], visitor_id: c.visitor_id }
  }],
  ['get', /^\/api\/v1\/im\/agent\/visitors\/(\d+)\/conversations$/, (m) => {
    const vid = Number(m[1])
    const list = conversations.filter((c) => c.visitor_id === vid)
    return { list, visitor: { id: vid, display_name: list[0]?.visitor_name || `访客 #${vid}`, guest_key: `guest_${vid}` } }
  }],
  ['get', /^\/api\/v1\/im\/conversations\/([^/]+)\/messages$/, (m) => {
    const c = conversations.find((x) => x.public_id === m[1]) ?? conversations[0]
    return { messages: messagesByConv[c.public_id] ?? [], conversation: c, has_more: false }
  }],
  ['post', /^\/api\/v1\/im\/conversations\/([^/]+)\/messages\/(\d+)\/recall$/, (m) => {
    const list = messagesByConv[m[1]] ?? []
    const msg = list.find((x) => x.id === Number(m[2])) ?? list[0]
    if (msg) {
      msg.msg_type = 'recalled'
      msg.content = JSON.stringify({ text: '消息已撤回' })
    }
    return msg ?? { id: Number(m[2]), conversation_id: 1, sender_type: 'agent', msg_type: 'recalled', content: '{}', seq: 1, created_at: now() }
  }],
  ['post', /^\/api\/v1\/im\/conversations\/([^/]+)\/messages$/, (m, body) => {
    const c = conversations.find((x) => x.public_id === m[1]) ?? conversations[0]
    const list = messagesByConv[c.public_id] ?? []
    const msg: ImMessage = {
      id: nextID(),
      conversation_id: c.id,
      sender_type: 'agent',
      sender_id: 1,
      msg_type: String(body.msg_type || 'text'),
      visibility: String(body.visibility || 'public'),
      content: typeof body.content === 'string' ? body.content : JSON.stringify(body.content ?? { text: '' }),
      seq: list.length + 1,
      created_at: now(),
    }
    messagesByConv[c.public_id] = [...list, msg]
    c.last_message_at = now()
    return msg
  }],
  ['post', /^\/api\/v1\/im\/attachments$/, () => ({ url: '/uploads/demo-attachment.png', name: 'demo-attachment.png', size: 12048, mime: 'image/png', msg_type: 'image' })],
  ['get', /^\/api\/v1\/im\/agent\/messages\/search$/, (_m, _b, q) => {
    const kw = (q.get('keyword') || '').trim().toLowerCase()
    const hits = Object.entries(messagesByConv).flatMap(([pubId, msgs]) => {
      const conv = conversations.find((c) => c.public_id === pubId)
      return msgs
        .filter((msg) => !kw || msg.content.toLowerCase().includes(kw))
        .map((msg) => ({ ...msg, conversation_public_id: pubId, conversation_status: conv?.status || 'assigned' }))
    })
    return { list: hits, keyword: kw }
  }],

  // 快捷回复
  ['get', /^\/api\/v1\/im\/agent\/quick-replies$/, () => ({ list: [...quickReplies] })],
  ['post', /^\/api\/v1\/im\/agent\/quick-replies$/, (_m, body) => {
    const item: ImQuickReply = { id: nextID(), title: String(body.title || '新快捷回复'), content: String(body.content || ''), category: String(body.category || '常用语'), scope: String(body.scope || 'team'), sort: quickReplies.length + 1, created_by: 1 }
    quickReplies.push(item)
    return item
  }],
  ['put', /^\/api\/v1\/im\/agent\/quick-replies\/(\d+)$/, (m, body) => {
    const i = quickReplies.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) quickReplies[i] = { ...quickReplies[i], ...body } as ImQuickReply
    return quickReplies[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/im\/agent\/quick-replies\/(\d+)$/, (m) => {
    const i = quickReplies.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) quickReplies.splice(i, 1)
    return { deleted: true }
  }],

  // 客服统计 / 班长监控 / 质检 / 低分 / 翻译
  ['get', /^\/api\/v1\/im\/agent\/stats\/export$/, () => makeCsvBlob(['agent', 'closed', 'avg_rating'], [['演示管理员', 42, 4.9], ['张三', 31, 4.7]])],
  ['get', /^\/api\/v1\/im\/agent\/stats$/, (_m, _b, q) => {
    const days = Number(q.get('days') || 7)
    return {
      days,
      stats: {
        total_open: 2,
        total_queued: 1,
        closed_in_range: 86,
        rated_in_range: 54,
        avg_rating: 4.72,
        score_dist: { '5': 40, '4': 9, '3': 3, '2': 2, '1': 0 },
        avg_frt_seconds: 24,
        avg_aht_seconds: 312,
        avg_queue_wait_seconds: 18,
        bot_total: 120,
        bot_resolved: 82,
        bot_deflection_rate: 0.683,
        bot_feedback_up: 64,
        bot_feedback_down: 7,
        bot_helpful_rate: 0.901,
        qa_evaluated_count: 32,
        qa_avg_score: 91.4,
        qa_high_risk_count: 1,
        offline_count: 3,
        daily_trend: Array.from({ length: Math.min(days, 30) }, (_, i) => ({
          day: daysAgo(Math.min(days, 30) - 1 - i).slice(0, 10),
          total: 14 + ((i * 3) % 10),
          closed: 12 + ((i * 3) % 9),
          bot_resolved: 8 + (i % 5),
          human_handled: 6 + (i % 4),
          avg_rating: 4.6 + (i % 4) * 0.1,
        })),
        agents: [
          { agent_user_id: 1, display_name: '演示管理员', closed: 42, rated: 28, avg_rating: 4.9, avg_frt_seconds: 18, qa_avg_score: 94.5 },
          { agent_user_id: 2, display_name: '张三', closed: 31, rated: 19, avg_rating: 4.6, avg_frt_seconds: 29, qa_avg_score: 89.2 },
          { agent_user_id: 3, display_name: '李四', closed: 13, rated: 7, avg_rating: 4.4, avg_frt_seconds: 34, qa_avg_score: 87.0 },
        ],
      },
    }
  }],
  ['get', /^\/api\/v1\/im\/agent\/supervisor\/overview$/, () => ({
    skill_groups: [
      { skill_group_id: 1, name: '技术支持组', code: 'tech_support', strategy: 'least_loaded', online_agents: 2, busy_agents: 0, total_capacity: 10, current_load: 2, queue_size: 0 },
      { skill_group_id: 2, name: '售前咨询组', code: 'presales', strategy: 'round_robin', online_agents: 0, busy_agents: 1, total_capacity: 4, current_load: 2, queue_size: 1 },
    ],
    sla_breaches: [
      { public_id: 'conv_demo_002', status: 'queued', visitor_name: '林女士', breach_type: 'queue', wait_seconds: 95, threshold_seconds: 60, preview: '想了解私有化多租户版是否支持飞书扫码登录？' },
    ],
    total_online: 2,
    total_busy: 1,
    total_queued: 1,
    total_active: 2,
  })],
  ['get', /^\/api\/v1\/im\/agent\/qa-reports$/, (_m, _b, q) => {
    const list = conversations.filter((c) => c.qa_score !== undefined).map((c) => ({ ...c, agent_display_name: c.agent_user_id === 2 ? '张三' : '演示管理员' }))
    return { ...paged(list, q), days: Number(q.get('days') || 7) }
  }],
  ['get', /^\/api\/v1\/im\/agent\/low-ratings$/, (_m, _b, q) => {
    const maxScore = Number(q.get('max_score') || 3)
    const list = conversations
      .filter((c) => c.rating_score !== undefined && c.rating_score <= maxScore)
      .map((c) => ({ ...c, agent_display_name: c.agent_user_id === 2 ? '张三' : '演示管理员' }))
    return { ...paged(list, q), max_score: maxScore, days: Number(q.get('days') || 30) }
  }],
  ['post', /^\/api\/v1\/im\/agent\/translate$/, (_m, body) => ({
    translated: `[Demo Translation → ${String(body.target_lang || 'zh')}] ${String(body.text || '')}`,
    target_lang: String(body.target_lang || 'zh'),
    model: 'gpt-4o-mini',
  })],

  // 待补充知识 (KB Misses)
  ['get', /^\/api\/v1\/im\/agent\/kb-misses$/, (_m, _b, q) => {
    const status = q.get('status') || ''
    const kw = (q.get('keyword') || '').trim().toLowerCase()
    const filtered = kbMisses.filter((m) => {
      if (status && m.status !== status) return false
      if (kw && !m.question.toLowerCase().includes(kw)) return false
      return true
    })
    return { ...paged(filtered, q), open_count: kbMisses.filter((m) => m.status === 'open').length }
  }],
  ['put', /^\/api\/v1\/im\/agent\/kb-misses\/(\d+)$/, (m, body) => {
    const item = kbMisses.find((x) => x.id === Number(m[1]))
    if (item) {
      if (body.status) item.status = String(body.status)
      if (body.note !== undefined) item.note = String(body.note)
    }
    return item ?? {}
  }],
  ['get', /^\/api\/v1\/im\/agent\/kb-stats$/, (_m, _b, q) => ({
    stats: {
      days: Number(q.get('days') || 7),
      hits: 146,
      misses: 18,
      vector_hits: 118,
      keyword_hits: 28,
      vector_errors: 0,
      hit_rate: 89.0,
      today: { hits: 24, misses: 2, vector_hits: 19, keyword_hits: 5 },
    },
    vector_enabled: true,
  })],

  // 管理面：站点 / 技能组 / 敏感词
  ['get', /^\/api\/v1\/im\/admin\/sites\/(\d+)\/secret$/, (m) => {
    const site = imSites.find((s) => s.id === Number(m[1])) ?? imSites[0]
    return { site_id: site.id, app_key: site.app_key, app_secret: 'im_sec_demo_placeholder_only', hmac_secret_enabled: true }
  }],
  ['get', /^\/api\/v1\/im\/admin\/sites$/, () => ({ list: [...imSites] })],
  ['post', /^\/api\/v1\/im\/admin\/sites$/, (_m, body) => {
    const id = nextID()
    const site = { ...imSites[0], ...body, id, app_key: `site_demo_${id}` }
    imSites.unshift(site)
    return site
  }],
  ['put', /^\/api\/v1\/im\/admin\/sites\/(\d+)$/, (m, body) => {
    const i = imSites.findIndex((s) => s.id === Number(m[1]))
    if (i >= 0) imSites[i] = { ...imSites[i], ...body }
    return imSites[i] ?? {}
  }],
  ['get', /^\/api\/v1\/im\/admin\/skill-groups\/(\d+)\/agents$/, (m) => ({
    list: agentSkills.filter((a) => a.skill_group_id === Number(m[1])),
  })],
  ['get', /^\/api\/v1\/im\/admin\/skill-groups$/, () => ({ list: [...skillGroups] })],
  ['post', /^\/api\/v1\/im\/admin\/skill-groups$/, (_m, body) => {
    const g: ImSkillGroup = { id: nextID(), name: String(body.name || '新技能组'), code: String(body.code || `sg_${Date.now()}`), strategy: String(body.strategy || 'least_loaded'), status: Number(body.status ?? 1), agent_count: 0, created_at: now() }
    skillGroups.push(g)
    return g
  }],
  ['put', /^\/api\/v1\/im\/admin\/skill-groups\/(\d+)$/, (m, body) => {
    const i = skillGroups.findIndex((g) => g.id === Number(m[1]))
    if (i >= 0) skillGroups[i] = { ...skillGroups[i], ...body } as ImSkillGroup
    return skillGroups[i] ?? {}
  }],
  ['post', /^\/api\/v1\/im\/admin\/agent-skills$/, (_m, body) => {
    const item: ImAgentSkill = { id: nextID(), agent_user_id: Number(body.agent_user_id || 1), skill_group_id: Number(body.skill_group_id || 1), max_concurrent: Number(body.max_concurrent || 5), status: Number(body.status ?? 1) }
    agentSkills.push(item)
    return item
  }],
  ['delete', /^\/api\/v1\/im\/admin\/agent-skills\/(\d+)$/, (m) => {
    const i = agentSkills.findIndex((a) => a.id === Number(m[1]))
    if (i >= 0) agentSkills.splice(i, 1)
    return { deleted: 1 }
  }],
  ['post', /^\/api\/v1\/im\/admin\/sensitive-words\/test$/, (_m, body) => {
    const text = String(body.text || '')
    const hits: Array<{ word: string; action: 'mask' | 'block'; start: number; end: number }> = []
    let masked = text
    let blocked = false
    for (const sw of sensitiveWords) {
      if (sw.status !== 1) continue
      const idx = text.indexOf(sw.word)
      if (idx >= 0) {
        hits.push({ word: sw.word, action: sw.action, start: idx, end: idx + sw.word.length })
        if (sw.action === 'block') blocked = true
        masked = masked.split(sw.word).join('*'.repeat(sw.word.length))
      }
    }
    return { masked_text: masked, blocked, hits }
  }],
  ['get', /^\/api\/v1\/im\/admin\/sensitive-words$/, (_m, _b, q) => {
    const kw = (q.get('keyword') || '').trim().toLowerCase()
    const filtered = kw ? sensitiveWords.filter((w) => w.word.toLowerCase().includes(kw) || (w.tag || '').toLowerCase().includes(kw)) : sensitiveWords
    return paged(filtered, q)
  }],
  ['post', /^\/api\/v1\/im\/admin\/sensitive-words$/, (_m, body) => {
    const words = Array.isArray(body.words) ? body.words.map(String).filter(Boolean) : []
    let created = 0
    for (const w of words) {
      if (sensitiveWords.some((x) => x.word === w)) continue
      sensitiveWords.unshift({ id: nextID(), word: w, action: body.action === 'block' ? 'block' : 'mask', tag: String(body.tag || ''), status: 1, created_by: 1, created_at: now(), updated_at: now() })
      created += 1
    }
    return { created, skipped: words.length - created }
  }],
  ['put', /^\/api\/v1\/im\/admin\/sensitive-words\/(\d+)$/, (m, body) => {
    const i = sensitiveWords.findIndex((w) => w.id === Number(m[1]))
    if (i >= 0) sensitiveWords[i] = { ...sensitiveWords[i], ...body, updated_at: now() } as ImSensitiveWord
    return sensitiveWords[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/im\/admin\/sensitive-words\/(\d+)$/, (m) => {
    const i = sensitiveWords.findIndex((w) => w.id === Number(m[1]))
    if (i >= 0) sensitiveWords.splice(i, 1)
    return { deleted: true }
  }],
]
