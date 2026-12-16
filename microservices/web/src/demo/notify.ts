import type {
  NotifyChannelStatus,
  NotifyDeliveryAdmin,
  NotifyMessage,
  NotifyOutboxJob,
  NotifyTemplate,
  NotifyUserPreference,
  NotifyWebhookChannels,
} from '@/api/notify'
import { daysAgo, hoursAgo, nextID, now, paged, type DemoRoute } from './types'

const notifyMessages: NotifyMessage[] = [
  { id: 1, tenant_id: 1, user_id: 1, template_code: 'ticket.assigned', title: '新工单指派：TK-202612-0001', content: '张三向您指派了高优工单「企业 SSO 登录后角色同步异常」，请及时跟进。', link: '/ticket', type: 'ticket', ref_type: 'ticket', ref_id: '1', read_at: null, created_at: hoursAgo(1) },
  { id: 2, tenant_id: 1, user_id: 1, template_code: 'bpm.task_assigned', title: '待办审批提醒：报销审批', content: '「报销审批：差旅费 1200 元」已流转至部门经理审批节点，请尽快处理。', link: '/bpm/tasks', type: 'bpm', ref_type: 'bpm_task', ref_id: '1', read_at: null, created_at: hoursAgo(3) },
  { id: 3, tenant_id: 1, user_id: 1, template_code: 'ops_alert', title: '告警触发：CPU 使用率过高', content: '节点 demo-node-1 CPU 使用率达到 92.4%，已持续 5 分钟。', link: '/monitor/alerts', type: 'alert', ref_type: 'alert_event', ref_id: '1', read_at: hoursAgo(2), created_at: hoursAgo(5) },
  { id: 4, tenant_id: 1, user_id: 1, template_code: 'im.transfer_human', title: '客服会话转人工通知', content: '访客「陈经理」在企业官网站点请求人工接入，请前往坐席工作台处理。', link: '/im/desk', type: 'im', ref_type: 'im_conv', ref_id: 'conv_demo_001', read_at: daysAgo(1), created_at: daysAgo(1, 14) },
]

const notifyChannels: NotifyChannelStatus = {
  inbox: true,
  email: { enabled: true, provider: 'smtp' },
  sms: { enabled: true, provider: 'debug' },
  voice: { enabled: true, provider: 'freeswitch' },
  feishu: { enabled: true, provider: 'webhook' },
  wecom: { enabled: false, provider: 'webhook' },
  dingtalk: { enabled: false, provider: 'webhook' },
  slack: { enabled: false, provider: 'webhook' },
  webhook: { enabled: true, provider: 'custom' },
}

const notifyTemplates: NotifyTemplate[] = [
  { id: 1, code: 'ticket.assigned', title_tpl: '新工单指派：{{ticket_no}}', body_tpl: '{{actor}} 向您指派了工单「{{title}}」，优先级 {{priority}}。', link_tpl: '/ticket', channel: 'inbox,email', channels: 'inbox,email', enabled: true },
  { id: 2, code: 'ticket.overdue', title_tpl: '工单 SLA 超时预警：{{ticket_no}}', body_tpl: '工单「{{title}}」已超过 SLA 约定时间，请立即处理。', link_tpl: '/ticket', channel: 'inbox,feishu', channels: 'inbox,feishu', enabled: true },
  { id: 3, code: 'bpm.task_assigned', title_tpl: '审批待办：{{title}}', body_tpl: '您有一条新的审批待办节点「{{node_name}}」等待处理。', link_tpl: '/bpm/tasks', channel: 'inbox,email', channels: 'inbox,email', enabled: true },
  { id: 4, code: 'ops_alert', title_tpl: '运维告警：{{rule_name}}', body_tpl: '{{message}}（当前值 {{value}} / 阈值 {{threshold}}）', link_tpl: '/monitor/alerts', channel: 'inbox,email,feishu,webhook', channels: 'inbox,email,feishu,webhook', enabled: true },
  { id: 5, code: 'im.transfer_human', title_tpl: '客服转人工：{{visitor_name}}', body_tpl: '访客请求人工支持，来源站点 {{site_name}}。', link_tpl: '/im/desk', channel: 'inbox', channels: 'inbox', enabled: true },
]

const notifyDeliveries: NotifyDeliveryAdmin[] = [
  { id: 1, user_id: 1, channel: 'inbox', target: 'user:1', status: 'sent', detail: '站内信写入成功', template_code: 'ticket.assigned', ref_type: 'ticket', ref_id: '1', created_at: hoursAgo(1) },
  { id: 2, user_id: 1, channel: 'email', target: 'admin@example.com', status: 'sent', detail: 'SMTP 250 OK', template_code: 'ticket.assigned', ref_type: 'ticket', ref_id: '1', created_at: hoursAgo(1) },
  { id: 3, user_id: 1, channel: 'feishu', target: 'https://open.feishu.cn/open-apis/bot/v2/hook/demo', status: 'sent', detail: 'HTTP 200 OK', template_code: 'ops_alert', ref_type: 'alert_event', ref_id: '1', created_at: hoursAgo(5) },
  { id: 4, user_id: 2, channel: 'webhook', target: 'https://hooks.demo.example/notify', status: 'failed', detail: 'connection timeout after 5s', template_code: 'ops_alert', ref_type: 'alert_event', ref_id: '4', created_at: daysAgo(1, 9) },
]

const notifyOutbox: NotifyOutboxJob[] = [
  { id: 1, tenant_id: 1, user_id: 2, template_code: 'ops_alert', channels: 'webhook', contact_email: 'zhangsan@example.com', status: 'dead', attempts: 5, max_attempts: 5, last_error: 'dial tcp timeout', next_at: hoursAgo(2), created_at: daysAgo(1, 9) },
  { id: 2, tenant_id: 1, user_id: 1, template_code: 'ticket.overdue', channels: 'email,feishu', contact_email: 'admin@example.com', status: 'pending', attempts: 1, max_attempts: 5, last_error: '', next_at: now(), created_at: hoursAgo(0.2) },
]

let webhookChannels: NotifyWebhookChannels = {
  feishu: { enabled: true, url: 'https://open.feishu.cn/open-apis/bot/v2/hook/demo', secret: '******' },
  wecom: { enabled: false, url: '' },
  dingtalk: { enabled: false, url: '' },
  slack: { enabled: false, url: '' },
  webhook: { enabled: true, url: 'https://hooks.demo.example/notify', secret: '******' },
}

let userPreference: NotifyUserPreference = {
  user_id: 1,
  muted_types: [],
  disabled_channels: [],
  dnd_enabled: true,
  dnd_start: '23:00',
  dnd_end: '08:00',
  dnd_timezone: 'Asia/Shanghai',
}

export const notifyRoutes: DemoRoute[] = [
  // 站内信
  ['get', /^\/api\/v1\/notify\/messages\/unread-count$/, () => ({
    count: notifyMessages.filter((m) => !m.read_at).length,
  })],
  ['post', /^\/api\/v1\/notify\/messages\/read-all$/, () => {
    let updated = 0
    for (const m of notifyMessages) {
      if (!m.read_at) {
        m.read_at = now()
        updated += 1
      }
    }
    return { updated }
  }],
  ['post', /^\/api\/v1\/notify\/messages\/batch-read$/, (_m, body) => {
    const ids = new Set(Array.isArray(body.ids) ? body.ids.map(Number) : [])
    let updated = 0
    for (const m of notifyMessages) {
      if (ids.has(m.id) && !m.read_at) {
        m.read_at = now()
        updated += 1
      }
    }
    return { updated }
  }],
  ['post', /^\/api\/v1\/notify\/messages\/batch-delete$/, (_m, body) => {
    const ids = new Set(Array.isArray(body.ids) ? body.ids.map(Number) : [])
    let deleted = 0
    for (let i = notifyMessages.length - 1; i >= 0; i--) {
      if (ids.has(notifyMessages[i].id)) {
        notifyMessages.splice(i, 1)
        deleted += 1
      }
    }
    return { deleted }
  }],
  ['post', /^\/api\/v1\/notify\/messages\/(\d+)\/read$/, (m) => {
    const item = notifyMessages.find((x) => x.id === Number(m[1]))
    if (item && !item.read_at) item.read_at = now()
    return { ok: true }
  }],
  ['get', /^\/api\/v1\/notify\/messages$/, (_m, _b, q) => {
    const unread = q.get('unread')
    const type = q.get('type') || ''
    const filtered = notifyMessages.filter((m) => {
      if (unread === '1' || unread === 'true') {
        if (m.read_at) return false
      }
      if (type && m.type !== type) return false
      return true
    })
    return paged(filtered, q)
  }],

  // 渠道 & 偏好设置
  ['get', /^\/api\/v1\/notify\/channels$/, () => notifyChannels],
  ['get', /^\/api\/v1\/notify\/preferences$/, () => userPreference],
  ['put', /^\/api\/v1\/notify\/preferences$/, (_m, body) => {
    userPreference = { ...userPreference, ...body } as NotifyUserPreference
    return userPreference
  }],

  // 模板管理
  ['get', /^\/api\/v1\/notify\/templates$/, () => ({ list: [...notifyTemplates], channels: notifyChannels })],
  ['get', /^\/api\/v1\/notify\/templates\/(\d+)$/, (m) => notifyTemplates.find((t) => t.id === Number(m[1])) ?? notifyTemplates[0]],
  ['post', /^\/api\/v1\/notify\/templates$/, (_m, body) => {
    const tpl: NotifyTemplate = {
      id: nextID(),
      code: String(body.code || `custom.tpl.${Date.now()}`),
      title_tpl: String(body.title_tpl || '新通知模板'),
      body_tpl: String(body.body_tpl || ''),
      link_tpl: body.link_tpl ? String(body.link_tpl) : '',
      channel: String(body.channels || 'inbox'),
      channels: String(body.channels || 'inbox'),
      enabled: body.enabled !== false,
    }
    notifyTemplates.unshift(tpl)
    return tpl
  }],
  ['put', /^\/api\/v1\/notify\/templates\/(\d+)$/, (m, body) => {
    const i = notifyTemplates.findIndex((t) => t.id === Number(m[1]))
    if (i >= 0) {
      notifyTemplates[i] = {
        ...notifyTemplates[i],
        ...body,
        channel: String(body.channels ?? notifyTemplates[i].channels),
      } as NotifyTemplate
    }
    return notifyTemplates[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/notify\/templates\/(\d+)$/, (m) => {
    const i = notifyTemplates.findIndex((t) => t.id === Number(m[1]))
    if (i >= 0) notifyTemplates.splice(i, 1)
    return { deleted: true }
  }],
  ['post', /^\/api\/v1\/notify\/templates\/(\d+)\/preview$/, (m, body) => {
    const tpl = notifyTemplates.find((t) => t.id === Number(m[1])) ?? notifyTemplates[0]
    const vars = (body.vars as Record<string, string>) || {}
    const render = (s: string) => Object.entries(vars).reduce((acc, [k, v]) => acc.split(`{{${k}}}`).join(v), s)
    return {
      code: tpl.code,
      title: render(tpl.title_tpl),
      content: render(tpl.body_tpl),
      link: tpl.link_tpl || '',
      channels: tpl.channels.split(',').map((s) => s.trim()).filter(Boolean),
    }
  }],
  ['post', /^\/api\/v1\/notify\/templates\/(\d+)\/test-send$/, (m, body) => {
    const tpl = notifyTemplates.find((t) => t.id === Number(m[1])) ?? notifyTemplates[0]
    const vars = (body.vars as Record<string, string>) || {}
    const render = (s: string) => Object.entries(vars).reduce((acc, [k, v]) => acc.split(`{{${k}}}`).join(v), s)
    const chs = tpl.channels.split(',').map((s) => s.trim()).filter(Boolean)
    return {
      title: render(tpl.title_tpl),
      content: render(tpl.body_tpl),
      link: tpl.link_tpl || '',
      channels: chs,
      delivered: chs.map((c) => ({ channel: c, status: 'sent', detail: '演示模式模拟投递成功', target: c === 'email' ? 'admin@example.com' : 'user:1' })),
    }
  }],

  // 投递日志 / Outbox / Webhook 机器人渠道 / 效能分析
  ['get', /^\/api\/v1\/notify\/deliveries\/all$/, (_m, _b, q) => {
    const ch = q.get('channel') || ''
    const st = q.get('status') || ''
    const kw = (q.get('keyword') || '').trim().toLowerCase()
    const filtered = notifyDeliveries.filter((d) => {
      if (ch && d.channel !== ch) return false
      if (st && d.status !== st) return false
      if (kw && !`${d.template_code ?? ''} ${d.target ?? ''} ${d.detail ?? ''}`.toLowerCase().includes(kw)) return false
      return true
    })
    return paged(filtered, q)
  }],
  ['get', /^\/api\/v1\/notify\/deliveries$/, (_m, _b, q) => {
    const limit = Math.max(1, Number(q.get('limit') || 20))
    return { list: notifyDeliveries.slice(0, limit) }
  }],
  ['get', /^\/api\/v1\/notify\/outbox$/, (_m, _b, q) => {
    const st = q.get('status') || ''
    const filtered = st ? notifyOutbox.filter((j) => j.status === st) : notifyOutbox
    return paged(filtered, q)
  }],
  ['post', /^\/api\/v1\/notify\/outbox\/replay-dead$/, () => {
    let replayed = 0
    for (const j of notifyOutbox) {
      if (j.status === 'dead') {
        j.status = 'pending'
        j.attempts = 0
        j.last_error = ''
        replayed += 1
      }
    }
    return { replayed }
  }],
  ['post', /^\/api\/v1\/notify\/outbox\/(\d+)\/replay$/, (m) => {
    const j = notifyOutbox.find((x) => x.id === Number(m[1]))
    if (j) {
      j.status = 'pending'
      j.attempts = 0
      j.last_error = ''
    }
    return { replayed: true }
  }],
  ['delete', /^\/api\/v1\/notify\/outbox\/(\d+)$/, (m) => {
    const i = notifyOutbox.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) notifyOutbox.splice(i, 1)
    return { deleted: true }
  }],
  ['get', /^\/api\/v1\/notify\/webhook-channels$/, () => webhookChannels],
  ['put', /^\/api\/v1\/notify\/webhook-channels$/, (_m, body) => {
    webhookChannels = { ...webhookChannels, ...body } as NotifyWebhookChannels
    return { saved: true, channels: notifyChannels }
  }],
  ['post', /^\/api\/v1\/notify\/webhook-channels\/([^/]+)\/test$/, (m) => ({
    channel: decodeURIComponent(m[1]),
    target: 'https://hooks.demo.example/test',
    status: 'sent',
  })],
  ['get', /^\/api\/v1\/notify\/analytics$/, (_m, _b, q) => {
    const days = Math.min(Math.max(1, Number(q.get('days') || 7)), 90)
    const dailyTrend = Array.from({ length: Math.min(days, 30) }, (_, i) => ({
      date: daysAgo(Math.min(days, 30) - 1 - i).slice(0, 10),
      sent: 18 + ((i * 5) % 14),
      failed: i % 5 === 0 ? 1 : 0,
    }))
    const totalSent = dailyTrend.reduce((s, d) => s + d.sent, 0)
    const totalFailed = dailyTrend.reduce((s, d) => s + d.failed, 0)
    return {
      days,
      total_sent: totalSent,
      total_failed: totalFailed,
      total_skipped: 6,
      success_rate: Number(((totalSent / Math.max(1, totalSent + totalFailed)) * 100).toFixed(1)),
      pending_outbox: notifyOutbox.filter((j) => j.status === 'pending').length,
      dead_outbox: notifyOutbox.filter((j) => j.status === 'dead').length,
      by_channel: [
        { channel: 'inbox', sent: Math.round(totalSent * 0.52), failed: 0, skipped: 2, success_rate: 100 },
        { channel: 'email', sent: Math.round(totalSent * 0.28), failed: Math.max(0, totalFailed - 1), skipped: 3, success_rate: 97.5 },
        { channel: 'feishu', sent: Math.round(totalSent * 0.14), failed: 0, skipped: 1, success_rate: 100 },
        { channel: 'webhook', sent: Math.round(totalSent * 0.06), failed: 1, skipped: 0, success_rate: 92.3 },
      ],
      by_template: [
        { template_code: 'ticket.assigned', total: Math.round(totalSent * 0.35), sent: Math.round(totalSent * 0.35), failed: 0 },
        { template_code: 'bpm.task_assigned', total: Math.round(totalSent * 0.30), sent: Math.round(totalSent * 0.30), failed: 0 },
        { template_code: 'ops_alert', total: Math.round(totalSent * 0.22), sent: Math.round(totalSent * 0.22) - totalFailed, failed: totalFailed },
        { template_code: 'im.transfer_human', total: Math.round(totalSent * 0.13), sent: Math.round(totalSent * 0.13), failed: 0 },
      ],
      daily_trend: dailyTrend,
    }
  }],
]
