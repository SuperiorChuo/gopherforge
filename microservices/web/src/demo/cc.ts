import type {
  BlacklistEntry,
  CcAccountTxn,
  CcAgent,
  CcBill,
  CcBillingAccount,
  CcCall,
  CcCallCharge,
  CcCampaign,
  CcCampaignLead,
  CcConference,
  CcContact,
  CcQueue,
  CcRate,
  CcRingGroup,
  CcRiskListEntry,
  CcRiskPolicy,
  CcTimeRoute,
  CcVoiceNotify,
  FsChannel,
  FsExtension,
  FsGateway,
  FsIVR,
  FsRecording,
  FsRegistration,
  FsVoicemail,
  MohFile,
  PromptFile,
  QcKeyword,
  QcResult,
} from '@/api/cc'
import { daysAgo, hoursAgo, makeCsvBlob, makeSilentWavBlob, nextID, now, paged, type DemoRoute } from './types'

const ccCalls: CcCall[] = [
  { id: 1, tenant_id: 1, call_id: 'call-demo-20261216-001', direction: 'inbound', caller: '13900001001', callee: '4008001000', agent_ext: '1001', queue: 'support@default', status: 'answered', hangup_cause: 'NORMAL_CLEARING', hangup_class: 'ok', duration_sec: 214, recording: '/recordings/call-demo-001.wav', collected_digits: '1', disposition: 'resolved', wrap_up_note: '已协助完成 SSO 回调地址核对', started_at: hoursAgo(2), answered_at: hoursAgo(2), ended_at: hoursAgo(1.9), created_at: hoursAgo(2), updated_at: hoursAgo(1.9) },
  { id: 2, tenant_id: 1, call_id: 'call-demo-20261216-002', direction: 'outbound', caller: '1002', callee: '13900001002', agent_ext: '1002', queue: '', status: 'answered', hangup_cause: 'NORMAL_CLEARING', hangup_class: 'ok', duration_sec: 148, recording: '/recordings/call-demo-002.wav', disposition: 'callback', wrap_up_note: '客户下午 3 点需要再次回访报价', started_at: hoursAgo(4), answered_at: hoursAgo(4), ended_at: hoursAgo(3.9), created_at: hoursAgo(4), updated_at: hoursAgo(3.9) },
  { id: 3, tenant_id: 1, call_id: 'call-demo-20261215-009', direction: 'inbound', caller: '13900001003', callee: '4008001000', agent_ext: '1001', queue: 'sales@default', status: 'missed', hangup_cause: 'ORIGINATOR_CANCEL', hangup_class: 'noanswer', duration_sec: 0, recording: '', started_at: daysAgo(1, 17), ended_at: daysAgo(1, 17), created_at: daysAgo(1, 17), updated_at: daysAgo(1, 17) },
]

const ccAgents: CcAgent[] = [
  { id: 1, tenant_id: 1, user_id: 1, extension: '1001', display_name: '演示管理员', created_at: daysAgo(60), updated_at: daysAgo(2) },
  { id: 2, tenant_id: 1, user_id: 2, extension: '1002', display_name: '张三', created_at: daysAgo(45), updated_at: daysAgo(5) },
  { id: 3, tenant_id: 1, user_id: 3, extension: '1003', display_name: '李四', created_at: daysAgo(30), updated_at: daysAgo(5) },
]

const fsRegistrations: FsRegistration[] = [
  { reg_user: '1001', realm: 'demo.sip.local', url: 'sip:1001@10.0.1.21:5060', expires: '240', network_ip: '10.0.1.21', network_port: '5060', network_proto: 'wss', hostname: 'fs-node-1' },
  { reg_user: '1002', realm: 'demo.sip.local', url: 'sip:1002@10.0.1.22:5060', expires: '310', network_ip: '10.0.1.22', network_port: '5060', network_proto: 'udp', hostname: 'fs-node-1' },
]

const fsChannels: FsChannel[] = [
  { uuid: 'chan-demo-live-001', direction: 'inbound', created: now().slice(0, 19).replace('T', ' '), name: 'sofia/external/13900001001@trunk', state: 'CS_EXECUTE', cid_num: '13900001001', cid_name: '陈经理', dest: '1001', callstate: 'ACTIVE', application: 'bridge' },
]

const fsExtensions: FsExtension[] = [
  { ext: '1001', label: '管理员分机', source: 'dynamic', vm_enabled: true, dir_first_name: 'admin', dir_last_name: 'demo' },
  { ext: '1002', label: '技术支持 1002', source: 'dynamic', vm_enabled: true, dir_first_name: 'zhang', dir_last_name: 'san' },
  { ext: '1003', label: '售前顾问 1003', source: 'static', vm_enabled: false, dir_first_name: 'li', dir_last_name: 'si' },
]

const fsRecordings: FsRecording[] = [
  { name: 'call-demo-001.wav', size: 1712044, modified_at: hoursAgo(2) },
  { name: 'call-demo-002.wav', size: 1184044, modified_at: hoursAgo(4) },
]

const fsVoicemails: FsVoicemail[] = [
  { ext: '1001', file: 'msg_demo_001.wav', size: 164044, modified_at: daysAgo(1, 19) },
]

const fsGateways: FsGateway[] = [
  { id: 1, name: 'ctcc-primary', username: 'sip_demo_01', realm: 'sip.ctcc.demo.example', proxy: 'sip.ctcc.demo.example:5060', register: true, from_user: '4008001000', from_domain: 'sip.ctcc.demo.example', extension: '5000', register_transport: 'udp', expire_seconds: 3600, retry_seconds: 30, ping_seconds: 30, caller_id_in_from: true, dial_prefix: '9', prepend: '', caller_number: '4008001000', max_concurrent: 30, rate_per_min: 12, sort_weight: 10, tenant_id: 1, disabled: false, created_at: daysAgo(60), state: 'REGED' },
  { id: 2, name: 'cucc-backup', username: 'sip_demo_02', realm: 'sip.cucc.demo.example', proxy: 'sip.cucc.demo.example:5060', register: true, from_user: '4008001001', from_domain: 'sip.cucc.demo.example', extension: '5000', register_transport: 'udp', expire_seconds: 3600, retry_seconds: 30, ping_seconds: 30, caller_id_in_from: true, dial_prefix: '9', prepend: '0', caller_number: '4008001001', max_concurrent: 20, rate_per_min: 15, sort_weight: 20, tenant_id: 1, disabled: false, created_at: daysAgo(40), state: 'REGED' },
]

const fsIVRs: FsIVR[] = [
  {
    id: 1,
    name: 'main_welcome',
    access_number: '5000',
    greeting: '/prompts/welcome.wav',
    timeout_ms: 5000,
    entry_list: [
      { digits: '1', action: 'transfer', target: '6001' },
      { digits: '2', action: 'transfer', target: '6002' },
      { digits: '0', action: 'replay' },
    ],
    created_at: daysAgo(45),
  },
]

const ccQueues: CcQueue[] = [
  {
    id: 1,
    name: 'support@default',
    access_number: '6001',
    strategy: 'longest-idle-agent',
    moh_sound: '/moh/ambient-piano.wav',
    max_wait_time: 120,
    timeout_number: '1001',
    tier_rules_apply: false,
    tier_rule_wait_sec: 30,
    announce_sound: '',
    announce_frequency: 0,
    record_template: true,
    abandoned_resume_allowed: false,
    ring_progressively_delay: 10,
    skip_agents_with_external_calls: true,
    agent_no_answer_status: 'On Break',
    members: 1,
    members_detail: [{ cid_number: '13900001009', wait_sec: 28, position: 1 }],
    agents: [
      { queue_name: 'support@default', ext: '1001', level: 1, position: 1, wrap_up_time: 15, max_no_answer: 3, reject_delay_time: 10, busy_delay_time: 60, no_answer_delay_time: 60, status: 'Available', state: 'In a queue call' },
      { queue_name: 'support@default', ext: '1002', level: 1, position: 2, wrap_up_time: 15, max_no_answer: 3, reject_delay_time: 10, busy_delay_time: 60, no_answer_delay_time: 60, status: 'Available', state: 'Waiting' },
    ],
  },
]

const mohFiles: MohFile[] = [
  { name: 'ambient-piano.wav', size: 924044, modified_at: daysAgo(30), path: '/moh/ambient-piano.wav' },
]

const promptFiles: PromptFile[] = [
  { name: 'welcome.wav', size: 214044, modified_at: daysAgo(30), path: '/prompts/welcome.wav' },
  { name: 'after_hours.wav', size: 186044, modified_at: daysAgo(20), path: '/prompts/after_hours.wav' },
]

const fsBlacklist: BlacklistEntry[] = [
  { id: 1, number: '17000009999', remark: '高频骚扰来电（演示）', created_at: daysAgo(12) },
]

let riskPolicy: CcRiskPolicy = {
  id: 1,
  tenant_id: 1,
  outbound_start: '08:30',
  outbound_end: '21:00',
  outbound_weekdays: '1,2,3,4,5,6',
  max_calls_per_number_per_hour: 3,
  max_calls_per_agent_per_hour: 60,
  max_calls_per_tenant_per_min: 30,
  blocked_prefixes: '00,95,400',
  max_rate_per_min: 100,
  created_at: daysAgo(30),
  updated_at: daysAgo(5),
}

const riskLists: CcRiskListEntry[] = [
  { id: 1, tenant_id: 1, number: '17000009999', match: 'exact', list_type: 'black', remark: '恶意拨测号码', created_at: daysAgo(10) },
  { id: 2, tenant_id: 1, number: '1390000', match: 'prefix', list_type: 'white', remark: '企业 VIP 客户号段', created_at: daysAgo(15) },
]

const conferences: CcConference[] = [
  {
    id: 1,
    name: 'ops-bridge',
    number: '7001',
    pin: '8888',
    max_members: 16,
    auto_record: true,
    description: '应急故障多方语音桥接室',
    active: true,
    member_count: 2,
    recording: true,
    locked: false,
    dynamic: false,
    members: [
      { member_id: '1', caller_id_name: '演示管理员', caller_id_number: '1001', muted: false },
      { member_id: '2', caller_id_name: '张三', caller_id_number: '1002', muted: true },
    ],
  },
]

const timeRoutes: CcTimeRoute[] = [
  { id: 1, name: '工作日客服时间', access_number: '5001', wdays: '2-6', time_ranges: '09:00-12:00,13:30-18:00', open_target: '5000', closed_target: '', closed_prompt: '/prompts/after_hours.wav', created_at: daysAgo(30) },
]

const ringGroups: CcRingGroup[] = [
  { id: 1, name: '值班技术同振组', access_number: '6501', strategy: 'simultaneous', exts: '1001,1002', ring_timeout: 25, failover_target: '6001', created_at: daysAgo(25) },
]

const campaigns: CcCampaign[] = [
  { id: 1, tenant_id: 1, name: 'v2.2.0 升级客户回访任务', description: '向重点政企客户回访版本升级满意度与培训需求', script: '您好，这里是 GopherForge 客户成功团队，致电回访您近期使用 v2.2.0 的体验。', caller_ext: '1001', status: 'running', total_leads: 20, dialed_count: 8, connected_count: 6, created_by: 1, created_at: daysAgo(5), updated_at: hoursAgo(2) },
]

const campaignLeads: CcCampaignLead[] = [
  { id: 1, tenant_id: 1, campaign_id: 1, phone: '13900001001', customer_name: '陈经理', extra_note: '已启用 Okta SSO', status: 'connected', disposition: 'resolved', attempts: 1, assigned_ext: '1001', assigned_user_id: 1, last_call_id: 'call-demo-20261216-001', last_dialed_at: hoursAgo(2), remark: '客户反馈体验顺畅', created_at: daysAgo(5), updated_at: hoursAgo(2) },
  { id: 2, tenant_id: 1, campaign_id: 1, phone: '13900001002', customer_name: '林财务', extra_note: '待回访', status: 'pending', disposition: '', attempts: 0, assigned_ext: '', assigned_user_id: 0, last_call_id: '', remark: '', created_at: daysAgo(5), updated_at: daysAgo(5) },
]

const contacts: CcContact[] = [
  { id: 1, tenant_id: 1, number: '13900001001', name: '陈经理', remark: '极光科技 IT 负责人', created_at: daysAgo(20) },
  { id: 2, tenant_id: 1, number: '13900001002', name: '林财务', remark: '财务对接人', created_at: daysAgo(15) },
]

const voiceNotifies: CcVoiceNotify[] = [
  { id: 1, tenant_id: 1, to: '13900001001', text: '告警通知：生产节点 CPU 使用率已超过阈值，请尽快登录平台处理。', gateway: 'ctcc-primary', status: 'completed', call_id: 'voice-demo-001', hangup_class: 'ok', created_at: hoursAgo(3), updated_at: hoursAgo(3), finished_at: hoursAgo(3) },
  { id: 2, tenant_id: 1, to: '13900001002', text: '工单催办提醒：您有一条高优工单即将超过 SLA 时限。', gateway: 'ctcc-primary', status: 'answered', call_id: 'voice-demo-002', hangup_class: 'ok', created_at: daysAgo(1, 14), updated_at: daysAgo(1, 14), finished_at: daysAgo(1, 14) },
]

const ccRates: CcRate[] = [
  { id: 1, tenant_id: 1, prefix: '1', name: '国内手机直拨', rate_per_min: 12, billing_step: 60, connect_fee: 0, created_at: daysAgo(60), updated_at: daysAgo(10) },
  { id: 2, tenant_id: 1, prefix: '0', name: '国内长途固话', rate_per_min: 10, billing_step: 60, connect_fee: 0, created_at: daysAgo(60), updated_at: daysAgo(10) },
]

const ccAccount: CcBillingAccount = {
  id: 1,
  tenant_id: 1,
  balance: 48620,
  credit_limit: 10000,
  status: 'normal',
  created_at: daysAgo(90),
  updated_at: hoursAgo(2),
}

const ccAccountTxns: CcAccountTxn[] = [
  { id: 1, tenant_id: 1, kind: 'recharge', amount: 50000, balance_after: 50000, operator_id: 1, remark: '初始演示话费充值 ¥500', created_at: daysAgo(15) },
  { id: 2, tenant_id: 1, kind: 'adjust', amount: -1380, balance_after: 48620, operator_id: 2, remark: '月度对账调账', created_at: daysAgo(2) },
]

const ccCharges: CcCallCharge[] = [
  { id: 1, tenant_id: 1, call_id: 'call-demo-20261216-001', caller: '13900001001', callee: '4008001000', bill_sec: 214, rate_id: 1, amount: 48, balance_after: 48620, created_at: hoursAgo(2) },
  { id: 2, tenant_id: 1, call_id: 'call-demo-20261216-002', caller: '1002', callee: '13900001002', bill_sec: 148, rate_id: 1, amount: 36, balance_after: 48668, created_at: hoursAgo(4) },
]

const ccBills: CcBill[] = [
  { id: 1, tenant_id: 1, period: now().slice(0, 7), call_count: 128, total_bill_sec: 19420, total_amount: 3884, generated_at: daysAgo(1, 2) },
]

const qcKeywords: QcKeyword[] = [
  { id: 1, word: '您好', type: 'required', remark: '开场规范问候必说词', created_at: daysAgo(30) },
  { id: 2, word: '管不着', type: 'forbidden', remark: '禁止使用推诿服务用语', created_at: daysAgo(30) },
]

const qcResults: QcResult[] = [
  {
    id: 1,
    call_id: 'call-demo-20261216-001',
    score: 94,
    hits: JSON.stringify([{ word: '您好', type: 'required', count: 2 }]),
    qc_mode: 'hybrid',
    llm_score: 95,
    llm_summary: '开场礼貌，准确指导客户核对 Okta 回调配置并确认恢复正常。',
    speaker_analysis: JSON.stringify({
      sentiment: 'positive',
      agent_ratio: 0.56,
      customer_ratio: 0.44,
      turn_count: 6,
      compliance_issues: [],
      highlights: ['主动复述问题并给出分步引导'],
      turns: [
        { speaker: 'agent', start: 0, end: 5, text: '您好，GopherForge 技术支持，请问有什么可以帮您？' },
        { speaker: 'customer', start: 6, end: 18, text: '我配置 Okta OIDC 角色映射后没有自动生效，麻烦帮看看。' },
      ],
    }),
    review_status: 'confirmed',
    manual_score: 95,
    scorecard: JSON.stringify({ greeting: 25, discovery: 24, solution: 23, compliance: 23 }),
    review_comment: '优秀服务示范案例',
    reviewed_by: 1,
    reviewed_at: hoursAgo(1),
    caller: '13900001001',
    callee: '4008001000',
    agent_ext: '1001',
    recording: '/recordings/call-demo-001.wav',
    duration_sec: 214,
    created_at: hoursAgo(1.8),
  },
  {
    id: 2,
    call_id: 'call-demo-20261216-002',
    score: 82,
    hits: JSON.stringify([{ word: '您好', type: 'required', count: 1 }]),
    qc_mode: 'keyword',
    review_status: 'unreviewed',
    caller: '1002',
    callee: '13900001002',
    agent_ext: '1002',
    recording: '/recordings/call-demo-002.wav',
    duration_sec: 148,
    created_at: hoursAgo(3.8),
  },
]

export const ccRoutes: DemoRoute[] = [
  // 话单 / 识客 / 坐席绑定 / WebPhone / WS
  ['get', /^\/api\/v1\/cc\/calls$/, (_m, _b, q) => {
    const status = q.get('status') || ''
    const disp = q.get('disposition') || ''
    const num = (q.get('number') || q.get('caller') || '').trim()
    const filtered = ccCalls.filter((c) => {
      if (status && c.status !== status) return false
      if (disp && c.disposition !== disp) return false
      if (num && !c.caller.includes(num) && !c.callee.includes(num)) return false
      return true
    })
    return paged(filtered, q)
  }],
  ['put', /^\/api\/v1\/cc\/calls\/([^/]+)\/wrap-up$/, (m, body) => {
    const cid = decodeURIComponent(m[1])
    const call = ccCalls.find((c) => c.call_id === cid) ?? ccCalls[0]
    call.disposition = String(body.disposition || 'resolved')
    call.wrap_up_note = String(body.wrap_up_note || '')
    call.wrap_up_by = 1
    call.wrap_up_at = now()
    return call
  }],
  ['get', /^\/api\/v1\/cc\/lookup$/, (_m, _b, q) => {
    const number = q.get('number') || ''
    const contact = contacts.find((c) => c.number === number)
    const recent = ccCalls.filter((c) => c.caller === number || c.callee === number).slice(0, 5).map((c) => ({
      call_id: c.call_id,
      direction: c.direction,
      status: c.status,
      duration_sec: c.duration_sec,
      agent_ext: c.agent_ext,
      started_at: c.started_at,
    }))
    return { number, contact: contact ? { name: contact.name, remark: contact.remark } : null, recent_calls: recent }
  }],
  ['post', /^\/api\/v1\/cc\/agents\/status-log$/, () => ({ ok: true })],
  ['get', /^\/api\/v1\/cc\/agents$/, () => ({ list: [...ccAgents], total: ccAgents.length })],
  ['put', /^\/api\/v1\/cc\/agents\/(\d+)$/, (m, body) => {
    const uid = Number(m[1])
    const existing = ccAgents.find((a) => a.user_id === uid)
    if (existing) {
      existing.extension = String(body.extension || existing.extension)
      existing.display_name = String(body.display_name || existing.display_name)
      existing.updated_at = now()
      return existing
    }
    const item: CcAgent = { id: nextID(), tenant_id: 1, user_id: uid, extension: String(body.extension || '1009'), display_name: String(body.display_name || ''), created_at: now(), updated_at: now() }
    ccAgents.push(item)
    return item
  }],
  ['delete', /^\/api\/v1\/cc\/agents\/(\d+)$/, (m) => {
    const uid = Number(m[1])
    const i = ccAgents.findIndex((a) => a.user_id === uid)
    if (i >= 0) ccAgents.splice(i, 1)
    return { removed: true, user_id: uid }
  }],
  ['post', /^\/api\/v1\/cc\/ws\/ticket$/, () => ({ ticket: 'demo-cc-ws-ticket' })],
  ['get', /^\/api\/v1\/cc\/webphone\/config$/, () => ({
    extension: '1001',
    display_name: '演示管理员',
    sip_password: 'demo-sip-placeholder',
    sip_domain: 'demo.sip.local',
    wss_url: '',
    ice_servers: [],
    fs_enabled: false,
  })],

  // FreeSWITCH 状态 / 控制 / 话务盯盘
  ['get', /^\/api\/v1\/cc\/fs\/status$/, () => ({ configured: true, reachable: true, status: { version: 'FreeSWITCH 1.10.12 (Demo)', sessions: 1, max_sessions: 1000, uptime: '14d 06h 22m' } })],
  ['post', /^\/api\/v1\/cc\/fs\/webhook-test$/, () => ({ ok: true, latency_ms: 14, note: '演示模式模拟回调链路正常' })],
  ['get', /^\/api\/v1\/cc\/fs\/registrations$/, () => ({ list: [...fsRegistrations], total: fsRegistrations.length })],
  ['get', /^\/api\/v1\/cc\/fs\/channels$/, () => ({ list: [...fsChannels], total: fsChannels.length })],
  ['post', /^\/api\/v1\/cc\/fs\/originate$/, (_m, body) => ({ queued: true, reply: `+OK demo-originate ${String(body.from_ext || '1001')} -> ${String(body.to || '')}` })],
  ['post', /^\/api\/v1\/cc\/fs\/hangup$/, () => ({ ok: true, reply: '+OK' })],
  ['post', /^\/api\/v1\/cc\/fs\/transfer$/, () => ({ ok: true, reply: '+OK' })],
  ['post', /^\/api\/v1\/cc\/fs\/hold$/, () => ({ ok: true, reply: '+OK' })],
  ['post', /^\/api\/v1\/cc\/fs\/park$/, (_m, body) => ({ ok: true, slot: String(body.slot || '6101'), reply: '+OK' })],
  ['post', /^\/api\/v1\/cc\/fs\/dtmf$/, () => ({ ok: true, reply: '+OK' })],
  ['get', /^\/api\/v1\/cc\/fs\/parked$/, () => ({ list: [{ slot: '6101', caller: '13900001008' }], total: 1 })],
  ['post', /^\/api\/v1\/cc\/fs\/agent-status$/, (_m, body) => ({ ok: true, status: String(body.status || 'available') })],
  ['post', /^\/api\/v1\/cc\/fs\/supervise$/, () => ({ queued: true })],
  ['post', /^\/api\/v1\/cc\/fs\/uuid-record$/, () => ({ ok: true, file: '/recordings/manual-demo.wav' })],
  ['get', /^\/api\/v1\/cc\/fs\/monitor$/, () => ({
    queues: [
      {
        name: 'support@default',
        strategy: 'longest-idle-agent',
        members: [{ cid_number: '13900001009', wait_sec: 28, position: 1, state: 'Waiting' }],
        longest_wait_sec: 28,
        calls_answered: 42,
        calls_abandoned: 2,
      },
    ],
    agents: [
      { ext: '1001', status: 'Available', state: 'In a queue call' },
      { ext: '1002', status: 'Available', state: 'Waiting' },
      { ext: '1003', status: 'On Break', state: 'Waiting' },
    ],
    channels: fsChannels.map((c) => ({ uuid: c.uuid, direction: c.direction, cid_num: c.cid_num, dest: c.dest, callstate: c.callstate, application: c.application, created: c.created })),
    ts: Math.floor(Date.now() / 1000),
  })],

  // 分机 / 录音 / 语音留言 / SIP 线路 / IVR / 队列 / MOH / 提示音 / 会议室 / 时间路由 / 响铃组
  ['get', /^\/api\/v1\/cc\/fs\/extensions$/, () => ({ list: [...fsExtensions], total: fsExtensions.length })],
  ['post', /^\/api\/v1\/cc\/fs\/extensions$/, (_m, body) => {
    fsExtensions.push({ ext: String(body.ext || nextID()), label: String(body.label || '新分机'), source: 'dynamic', vm_enabled: Boolean(body.vm_enabled) })
    return { ok: true, reloaded: true }
  }],
  ['put', /^\/api\/v1\/cc\/fs\/extensions\/([^/]+)$/, (m, body) => {
    const i = fsExtensions.findIndex((e) => e.ext === m[1])
    if (i >= 0) fsExtensions[i] = { ...fsExtensions[i], ...body } as FsExtension
    return { ok: true, reloaded: true }
  }],
  ['delete', /^\/api\/v1\/cc\/fs\/extensions\/([^/]+)$/, (m) => {
    const i = fsExtensions.findIndex((e) => e.ext === m[1])
    if (i >= 0) fsExtensions.splice(i, 1)
    return { ok: true, reloaded: true }
  }],
  ['get', /^\/api\/v1\/cc\/fs\/recordings\/([^/]+)$/, () => makeSilentWavBlob()],
  ['get', /^\/api\/v1\/cc\/fs\/recordings$/, () => ({ list: [...fsRecordings], total: fsRecordings.length })],
  ['get', /^\/api\/v1\/cc\/fs\/voicemails\/([^/]+)\/([^/]+)$/, () => makeSilentWavBlob()],
  ['delete', /^\/api\/v1\/cc\/fs\/voicemails\/([^/]+)\/([^/]+)$/, (m) => {
    const i = fsVoicemails.findIndex((v) => v.ext === decodeURIComponent(m[1]) && v.file === decodeURIComponent(m[2]))
    if (i >= 0) fsVoicemails.splice(i, 1)
    return { ok: true }
  }],
  ['get', /^\/api\/v1\/cc\/fs\/voicemails$/, (_m, _b, q) => {
    const ext = q.get('ext') || ''
    const list = ext ? fsVoicemails.filter((v) => v.ext === ext) : fsVoicemails
    return { list, total: list.length }
  }],
  ['get', /^\/api\/v1\/cc\/fs\/lcr-preview$/, (_m, _b, q) => ({
    number: q.get('number') || '13900001001',
    matched: true,
    list: fsGateways.map((g, idx) => ({ order: idx + 1, gateway: g.name, rate_per_min: g.rate_per_min, prepend: g.prepend })),
    total: fsGateways.length,
  })],
  ['get', /^\/api\/v1\/cc\/fs\/gateways$/, () => ({ list: [...fsGateways], total: fsGateways.length })],
  ['post', /^\/api\/v1\/cc\/fs\/gateways$/, (_m, body) => {
    fsGateways.push({ ...fsGateways[0], ...body, id: nextID(), name: String(body.name || `gw-${Date.now()}`), created_at: now(), state: 'REGED' } as FsGateway)
    return { ok: true, applied: true }
  }],
  ['put', /^\/api\/v1\/cc\/fs\/gateways\/([^/]+)$/, (m, body) => {
    const i = fsGateways.findIndex((g) => g.name === m[1])
    if (i >= 0) fsGateways[i] = { ...fsGateways[i], ...body } as FsGateway
    return { ok: true, applied: true }
  }],
  ['delete', /^\/api\/v1\/cc\/fs\/gateways\/([^/]+)$/, (m) => {
    const i = fsGateways.findIndex((g) => g.name === m[1])
    if (i >= 0) fsGateways.splice(i, 1)
    return { ok: true, applied: true }
  }],
  ['get', /^\/api\/v1\/cc\/fs\/ivrs$/, () => ({ list: [...fsIVRs], total: fsIVRs.length })],
  ['post', /^\/api\/v1\/cc\/fs\/ivrs$/, (_m, body) => {
    fsIVRs.push({ id: nextID(), name: String(body.name || 'new_ivr'), access_number: String(body.access_number || '5009'), greeting: String(body.greeting || ''), timeout_ms: Number(body.timeout_ms || 5000), entry_list: Array.isArray(body.entries) ? body.entries : [], created_at: now() })
    return { ok: true, reloaded: true }
  }],
  ['put', /^\/api\/v1\/cc\/fs\/ivrs\/([^/]+)$/, (m, body) => {
    const i = fsIVRs.findIndex((x) => x.name === m[1])
    if (i >= 0) fsIVRs[i] = { ...fsIVRs[i], ...body, entry_list: Array.isArray(body.entries) ? body.entries : fsIVRs[i].entry_list } as FsIVR
    return { ok: true, reloaded: true }
  }],
  ['delete', /^\/api\/v1\/cc\/fs\/ivrs\/([^/]+)$/, (m) => {
    const i = fsIVRs.findIndex((x) => x.name === m[1])
    if (i >= 0) fsIVRs.splice(i, 1)
    return { ok: true, reloaded: true }
  }],
  ['get', /^\/api\/v1\/cc\/fs\/queues$/, () => ({ list: [...ccQueues], total: ccQueues.length })],
  ['post', /^\/api\/v1\/cc\/fs\/queues$/, (_m, body) => {
    ccQueues.push({ ...ccQueues[0], ...body, id: nextID(), name: String(body.name || `q_${Date.now()}`), members: 0, members_detail: [], agents: [] } as CcQueue)
    return { ok: true }
  }],
  ['put', /^\/api\/v1\/cc\/fs\/queues\/([^/]+)\/agents$/, () => ({ ok: true })],
  ['delete', /^\/api\/v1\/cc\/fs\/queues\/([^/]+)\/agents\/([^/]+)$/, () => ({ ok: true })],
  ['put', /^\/api\/v1\/cc\/fs\/queues\/([^/]+)$/, (m, body) => {
    const i = ccQueues.findIndex((q) => q.name === decodeURIComponent(m[1]))
    if (i >= 0) ccQueues[i] = { ...ccQueues[i], ...body } as CcQueue
    return { ok: true }
  }],
  ['delete', /^\/api\/v1\/cc\/fs\/queues\/([^/]+)$/, (m) => {
    const i = ccQueues.findIndex((q) => q.name === decodeURIComponent(m[1]))
    if (i >= 0) ccQueues.splice(i, 1)
    return { ok: true }
  }],
  ['get', /^\/api\/v1\/cc\/fs\/moh\/([^/]+)$/, () => makeSilentWavBlob()],
  ['delete', /^\/api\/v1\/cc\/fs\/moh\/([^/]+)$/, (m) => {
    const i = mohFiles.findIndex((f) => f.name === decodeURIComponent(m[1]))
    if (i >= 0) mohFiles.splice(i, 1)
    return { ok: true }
  }],
  ['get', /^\/api\/v1\/cc\/fs\/moh$/, () => ({ list: [...mohFiles], total: mohFiles.length })],
  ['post', /^\/api\/v1\/cc\/fs\/moh$/, () => ({ ok: true, name: 'demo-moh.wav', path: '/moh/demo-moh.wav' })],
  ['post', /^\/api\/v1\/cc\/fs\/prompts\/tts$/, (_m, body) => {
    const name = `${String(body.name || 'tts-demo').replace(/\.wav$/i, '')}.wav`
    const file = { name, size: 128044, modified_at: now(), path: `/prompts/${name}` }
    promptFiles.unshift(file)
    return { ok: true, name, path: file.path }
  }],
  ['get', /^\/api\/v1\/cc\/fs\/prompts\/([^/]+)$/, () => makeSilentWavBlob()],
  ['delete', /^\/api\/v1\/cc\/fs\/prompts\/([^/]+)$/, (m) => {
    const i = promptFiles.findIndex((f) => f.name === decodeURIComponent(m[1]))
    if (i >= 0) promptFiles.splice(i, 1)
    return { ok: true }
  }],
  ['get', /^\/api\/v1\/cc\/fs\/prompts$/, () => ({ list: [...promptFiles], total: promptFiles.length })],
  ['post', /^\/api\/v1\/cc\/fs\/prompts$/, () => ({ ok: true, name: 'demo-prompt.wav', path: '/prompts/demo-prompt.wav' })],
  ['get', /^\/api\/v1\/cc\/fs\/blacklist$/, () => ({ list: [...fsBlacklist], total: fsBlacklist.length })],
  ['post', /^\/api\/v1\/cc\/fs\/blacklist$/, (_m, body) => {
    fsBlacklist.unshift({ id: nextID(), number: String(body.number || ''), remark: String(body.remark || ''), created_at: now() })
    return { ok: true }
  }],
  ['delete', /^\/api\/v1\/cc\/fs\/blacklist\/([^/]+)$/, (m) => {
    const num = decodeURIComponent(m[1])
    const i = fsBlacklist.findIndex((b) => b.number === num)
    if (i >= 0) fsBlacklist.splice(i, 1)
    return { ok: true }
  }],
  ['post', /^\/api\/v1\/cc\/fs\/conferences\/([^/]+)\/action$/, () => ({ ok: true, output: '+OK' })],
  ['get', /^\/api\/v1\/cc\/fs\/conferences$/, () => ({ list: [...conferences], total: conferences.length })],
  ['post', /^\/api\/v1\/cc\/fs\/conferences$/, (_m, body) => {
    conferences.push({ id: nextID(), name: String(body.name || 'conf'), number: String(body.number || '7002'), pin: String(body.pin || ''), max_members: Number(body.max_members || 16), auto_record: Boolean(body.auto_record), description: String(body.description || ''), active: false, member_count: 0, recording: false, locked: false, dynamic: false, members: [] })
    return { ok: true }
  }],
  ['put', /^\/api\/v1\/cc\/fs\/conferences\/([^/]+)$/, (m, body) => {
    const i = conferences.findIndex((c) => c.name === m[1])
    if (i >= 0) conferences[i] = { ...conferences[i], ...body } as CcConference
    return { ok: true }
  }],
  ['delete', /^\/api\/v1\/cc\/fs\/conferences\/([^/]+)$/, (m) => {
    const i = conferences.findIndex((c) => c.name === m[1])
    if (i >= 0) conferences.splice(i, 1)
    return { ok: true }
  }],
  ['get', /^\/api\/v1\/cc\/fs\/time-routes$/, () => ({ list: [...timeRoutes], total: timeRoutes.length })],
  ['post', /^\/api\/v1\/cc\/fs\/time-routes$/, (_m, body) => {
    timeRoutes.push({ id: nextID(), name: String(body.name || '新时间路由'), access_number: String(body.access_number || '5002'), wdays: String(body.wdays || '2-6'), time_ranges: String(body.time_ranges || '09:00-18:00'), open_target: String(body.open_target || '5000'), closed_target: String(body.closed_target || ''), closed_prompt: String(body.closed_prompt || ''), created_at: now() })
    return { ok: true }
  }],
  ['put', /^\/api\/v1\/cc\/fs\/time-routes\/([^/]+)$/, (m, body) => {
    const i = timeRoutes.findIndex((r) => r.name === decodeURIComponent(m[1]))
    if (i >= 0) timeRoutes[i] = { ...timeRoutes[i], ...body } as CcTimeRoute
    return { ok: true }
  }],
  ['delete', /^\/api\/v1\/cc\/fs\/time-routes\/([^/]+)$/, (m) => {
    const i = timeRoutes.findIndex((r) => r.name === decodeURIComponent(m[1]))
    if (i >= 0) timeRoutes.splice(i, 1)
    return { ok: true }
  }],
  ['get', /^\/api\/v1\/cc\/fs\/ring-groups$/, () => ({ list: [...ringGroups], total: ringGroups.length })],
  ['post', /^\/api\/v1\/cc\/fs\/ring-groups$/, (_m, body) => {
    ringGroups.push({ id: nextID(), name: String(body.name || '新响铃组'), access_number: String(body.access_number || '6502'), strategy: body.strategy === 'sequential' ? 'sequential' : 'simultaneous', exts: String(body.exts || '1001,1002'), ring_timeout: Number(body.ring_timeout || 25), failover_target: String(body.failover_target || ''), created_at: now() })
    return { ok: true }
  }],
  ['put', /^\/api\/v1\/cc\/fs\/ring-groups\/([^/]+)$/, (m, body) => {
    const i = ringGroups.findIndex((g) => g.name === decodeURIComponent(m[1]))
    if (i >= 0) ringGroups[i] = { ...ringGroups[i], ...body } as CcRingGroup
    return { ok: true }
  }],
  ['delete', /^\/api\/v1\/cc\/fs\/ring-groups\/([^/]+)$/, (m) => {
    const i = ringGroups.findIndex((g) => g.name === decodeURIComponent(m[1]))
    if (i >= 0) ringGroups.splice(i, 1)
    return { ok: true }
  }],

  // 风控 / 外呼活动 / 联系人 / 语音通知
  ['get', /^\/api\/v1\/cc\/risk\/policy$/, () => riskPolicy],
  ['put', /^\/api\/v1\/cc\/risk\/policy$/, (_m, body) => {
    riskPolicy = { ...riskPolicy, ...body, updated_at: now() } as CcRiskPolicy
    return riskPolicy
  }],
  ['get', /^\/api\/v1\/cc\/risk\/lists$/, () => ({ list: [...riskLists], total: riskLists.length })],
  ['post', /^\/api\/v1\/cc\/risk\/lists$/, (_m, body) => {
    const item: CcRiskListEntry = { id: nextID(), tenant_id: 1, number: String(body.number || ''), match: body.match === 'prefix' ? 'prefix' : 'exact', list_type: body.list_type === 'white' ? 'white' : 'black', remark: String(body.remark || ''), created_at: now() }
    riskLists.unshift(item)
    return item
  }],
  ['delete', /^\/api\/v1\/cc\/risk\/lists\/(\d+)$/, (m) => {
    const i = riskLists.findIndex((r) => r.id === Number(m[1]))
    if (i >= 0) riskLists.splice(i, 1)
    return { deleted: true }
  }],
  ['get', /^\/api\/v1\/cc\/campaigns\/(\d+)\/leads$/, (m, _b, q) => paged(campaignLeads.filter((l) => l.campaign_id === Number(m[1])), q)],
  ['post', /^\/api\/v1\/cc\/campaigns\/(\d+)\/leads\/import$/, (m, body) => {
    const cid = Number(m[1])
    const arr = Array.isArray(body.leads) ? (body.leads as Array<{ phone?: string; customer_name?: string; extra_note?: string }>) : []
    for (const row of arr) {
      campaignLeads.unshift({ id: nextID(), tenant_id: 1, campaign_id: cid, phone: String(row.phone || ''), customer_name: String(row.customer_name || ''), extra_note: String(row.extra_note || ''), status: 'pending', disposition: '', attempts: 0, assigned_ext: '', assigned_user_id: 0, last_call_id: '', remark: '', created_at: now(), updated_at: now() })
    }
    return { inserted: arr.length, skipped: 0 }
  }],
  ['post', /^\/api\/v1\/cc\/campaigns\/(\d+)\/next-lead$/, (m) => {
    const camp = campaigns.find((c) => c.id === Number(m[1])) ?? campaigns[0]
    const lead = campaignLeads.find((l) => l.campaign_id === camp.id && l.status === 'pending') ?? campaignLeads[0]
    return { lead, script: camp.script, campaign: { id: camp.id, name: camp.name, caller_ext: camp.caller_ext, total_leads: camp.total_leads } }
  }],
  ['post', /^\/api\/v1\/cc\/campaigns\/(\d+)\/leads\/(\d+)\/outcome$/, (m, body) => {
    const camp = campaigns.find((c) => c.id === Number(m[1])) ?? campaigns[0]
    const lead = campaignLeads.find((l) => l.id === Number(m[2])) ?? campaignLeads[0]
    lead.status = String(body.status || 'connected')
    lead.disposition = String(body.disposition || '')
    lead.remark = String(body.remark || '')
    lead.updated_at = now()
    return { lead, campaign: camp }
  }],
  ['get', /^\/api\/v1\/cc\/campaigns$/, (_m, _b, q) => paged(campaigns, q)],
  ['post', /^\/api\/v1\/cc\/campaigns$/, (_m, body) => {
    const item: CcCampaign = { id: nextID(), tenant_id: 1, name: String(body.name || '新外呼任务'), description: String(body.description || ''), script: String(body.script || ''), caller_ext: String(body.caller_ext || '1001'), status: String(body.status || 'draft'), total_leads: 0, dialed_count: 0, connected_count: 0, created_by: 1, created_at: now(), updated_at: now() }
    campaigns.unshift(item)
    return item
  }],
  ['put', /^\/api\/v1\/cc\/campaigns\/(\d+)$/, (m, body) => {
    const i = campaigns.findIndex((c) => c.id === Number(m[1]))
    if (i >= 0) campaigns[i] = { ...campaigns[i], ...body, updated_at: now() } as CcCampaign
    return campaigns[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/cc\/campaigns\/(\d+)$/, (m) => {
    const i = campaigns.findIndex((c) => c.id === Number(m[1]))
    if (i >= 0) campaigns.splice(i, 1)
    return { deleted: 1 }
  }],
  ['get', /^\/api\/v1\/cc\/contacts$/, (_m, _b, q) => paged(contacts, q)],
  ['post', /^\/api\/v1\/cc\/contacts$/, (_m, body) => {
    const num = String(body.number || '')
    const existing = contacts.find((c) => c.number === num)
    if (existing) {
      existing.name = String(body.name || existing.name)
      existing.remark = String(body.remark || existing.remark)
      return existing
    }
    const item: CcContact = { id: nextID(), tenant_id: 1, number: num, name: String(body.name || ''), remark: String(body.remark || ''), created_at: now() }
    contacts.unshift(item)
    return item
  }],
  ['delete', /^\/api\/v1\/cc\/contacts\/([^/]+)$/, (m) => {
    const num = decodeURIComponent(m[1])
    const i = contacts.findIndex((c) => c.number === num)
    if (i >= 0) contacts.splice(i, 1)
    return { deleted: true }
  }],
  ['get', /^\/api\/v1\/cc\/voice$/, (_m, _b, q) => paged(voiceNotifies, q)],
  ['post', /^\/api\/v1\/cc\/voice$/, (_m, body) => {
    const item: CcVoiceNotify = { id: nextID(), tenant_id: 1, to: String(body.to || ''), text: String(body.text || ''), gateway: body.gateway ? String(body.gateway) : 'ctcc-primary', status: 'queued', call_id: `voice-demo-${Date.now()}`, created_at: now(), updated_at: now() }
    voiceNotifies.unshift(item)
    return item
  }],

  // 呼叫报表
  ['get', /^\/api\/v1\/cc\/reports\/overview$/, (_m, _b, q) => ({
    from: q.get('from') || now().slice(0, 10),
    to: q.get('to') || now().slice(0, 10),
    total_inbound: 86,
    total_outbound: 42,
    total: 128,
    answered: 118,
    answer_rate: 92.2,
    abandoned: 10,
    avg_talk_sec: 164,
    avg_wait_sec: 14,
    hour_buckets: Array.from({ length: 24 }, (_, hour) => {
      const busy = hour >= 9 && hour <= 18 ? 6 + ((hour * 3) % 9) : hour % 4 === 0 ? 1 : 0
      return { hour, inbound: busy, answered: Math.max(0, busy - (busy > 8 ? 1 : 0)) }
    }),
    agent_leaderboard: [
      { agent_ext: '1001', answered: 52, total_talk_sec: 8840, avg_talk_sec: 170 },
      { agent_ext: '1002', answered: 41, total_talk_sec: 6560, avg_talk_sec: 160 },
      { agent_ext: '1003', answered: 25, total_talk_sec: 3925, avg_talk_sec: 157 },
    ],
    queue_leaderboard: [
      { queue: 'support@default', entered: 56, answered: 52, abandoned: 4 },
      { queue: 'sales@default', entered: 30, answered: 27, abandoned: 3 },
    ],
    disposition_breakdown: [
      { disposition: 'resolved', count: 74, ratio: 0.627 },
      { disposition: 'callback', count: 22, ratio: 0.186 },
      { disposition: 'sales_lead', count: 16, ratio: 0.136 },
      { disposition: 'complaint', count: 6, ratio: 0.051 },
    ],
    agent_presence: [
      { agent_ext: '1001', available_sec: 14400, break_sec: 1200, talk_sec: 8840, occupancy_rate: 61.4, avg_qc_score: 94, qc_count: 12 },
      { agent_ext: '1002', available_sec: 12600, break_sec: 1800, talk_sec: 6560, occupancy_rate: 52.1, avg_qc_score: 86, qc_count: 9 },
    ],
    qc_summary: { total_reviewed: 21, avg_score: 90.4, pass_rate: 95.2, fail_count: 1, pending_appeals: 0 },
  })],

  // 计费管理
  ['get', /^\/api\/v1\/cc\/billing\/rates$/, () => ({ list: [...ccRates] })],
  ['post', /^\/api\/v1\/cc\/billing\/rates$/, (_m, body) => {
    const r: CcRate = { id: nextID(), tenant_id: 1, prefix: String(body.prefix || ''), name: String(body.name || '自定义费率'), rate_per_min: Number(body.rate_per_min || 10), billing_step: Number(body.billing_step || 60), connect_fee: Number(body.connect_fee || 0), created_at: now(), updated_at: now() }
    ccRates.unshift(r)
    return r
  }],
  ['delete', /^\/api\/v1\/cc\/billing\/rates\/(\d+)$/, (m) => {
    const i = ccRates.findIndex((r) => r.id === Number(m[1]))
    if (i >= 0) ccRates.splice(i, 1)
    return { deleted: true }
  }],
  ['get', /^\/api\/v1\/cc\/billing\/account$/, () => ({ account: ccAccount, month_spent: 3884, today_spent: 284 })],
  ['post', /^\/api\/v1\/cc\/billing\/recharge$/, (_m, body) => {
    const amt = Number(body.amount_fen || 0)
    ccAccount.balance += amt
    ccAccount.updated_at = now()
    ccAccountTxns.unshift({ id: nextID(), tenant_id: 1, kind: amt >= 0 ? 'recharge' : 'adjust', amount: amt, balance_after: ccAccount.balance, operator_id: 1, remark: String(body.remark || ''), created_at: now() })
    return ccAccount
  }],
  ['get', /^\/api\/v1\/cc\/billing\/txns$/, (_m, _b, q) => paged(ccAccountTxns, q)],
  ['get', /^\/api\/v1\/cc\/billing\/bills\/(\d+)\/export$/, () => makeCsvBlob(['call_id', 'caller', 'callee', 'bill_sec', 'amount_fen'], ccCharges.map((c) => [c.call_id, c.caller, c.callee, c.bill_sec, c.amount]))],
  ['get', /^\/api\/v1\/cc\/billing\/bills$/, () => ({ list: [...ccBills], total: ccBills.length })],
  ['get', /^\/api\/v1\/cc\/billing\/charges$/, (_m, _b, q) => paged(ccCharges, q)],
  ['get', /^\/api\/v1\/cc\/billing\/admin\/overview$/, () => ({ list: [{ ...ccAccount, month_spent: 3884, today_spent: 284 }], total: 1 })],
  ['post', /^\/api\/v1\/cc\/billing\/admin\/recharge$/, (_m, body) => {
    ccAccount.balance += Number(body.amount_fen || 0)
    return ccAccount
  }],
  ['post', /^\/api\/v1\/cc\/billing\/admin\/status$/, (_m, body) => {
    ccAccount.status = body.status === 'frozen' ? 'frozen' : 'normal'
    return ccAccount
  }],
  ['post', /^\/api\/v1\/cc\/billing\/admin\/bills\/generate$/, (_m, body) => ({ period: String(body.period || now().slice(0, 7)), generated: 1 })],

  // 质检中心
  ['post', /^\/api\/v1\/cc\/qc\/transcribe$/, (_m, body) => ({ job_id: 1, call_id: String(body.call_id || ''), status: 'done', created: false })],
  ['get', /^\/api\/v1\/cc\/qc\/transcribe\/jobs\/(\d+)$/, () => ({ job: { id: 1, call_id: qcResults[0].call_id, status: 'done', attempts: 1, max_attempts: 3, score: 94, created_at: hoursAgo(2) }, text: '您好，GopherForge 技术支持，请问有什么可以帮您？', score: 94, hits: [{ word: '您好', type: 'required', count: 2 }] })],
  ['get', /^\/api\/v1\/cc\/qc\/transcribe\/jobs$/, (_m, _b, q) => ({ job: { id: 1, call_id: q.get('call_id') || qcResults[0].call_id, status: 'done', attempts: 1, max_attempts: 3, score: 94, created_at: hoursAgo(2) }, text: '您好，GopherForge 技术支持，请问有什么可以帮您？', score: 94, hits: [{ word: '您好', type: 'required', count: 2 }] })],
  ['get', /^\/api\/v1\/cc\/qc\/transcripts$/, (_m, _b, q) => ({ id: 1, call_id: q.get('call_id') || qcResults[0].call_id, text: '坐席：您好，GopherForge 技术支持，请问有什么可以帮您？\n客户：我配置 Okta OIDC 角色映射后没有自动生效，麻烦帮看看。\n坐席：好的，请您核对一下 Groups claim filter 配置。', status: 'done', created_at: hoursAgo(2) })],
  ['get', /^\/api\/v1\/cc\/qc\/results$/, (_m, _b, q) => paged(qcResults, q)],
  ['post', /^\/api\/v1\/cc\/qc\/results\/([^/]+)\/review$/, (m, body) => {
    const cid = decodeURIComponent(m[1])
    const r = qcResults.find((x) => x.call_id === cid) ?? qcResults[0]
    r.review_status = String(body.review_status || 'confirmed')
    if (body.manual_score !== undefined) r.manual_score = Number(body.manual_score)
    if (body.scorecard) r.scorecard = JSON.stringify(body.scorecard)
    if (body.review_comment !== undefined) r.review_comment = String(body.review_comment)
    r.reviewed_by = 1
    r.reviewed_at = now()
    return r
  }],
  ['post', /^\/api\/v1\/cc\/qc\/results\/([^/]+)\/appeal$/, (m, body) => {
    const cid = decodeURIComponent(m[1])
    const r = qcResults.find((x) => x.call_id === cid) ?? qcResults[0]
    r.review_status = 'appealed'
    r.appeal_reason = String(body.reason || '')
    r.appealed_by = 1
    r.appealed_at = now()
    return r
  }],
  ['post', /^\/api\/v1\/cc\/qc\/results\/([^/]+)\/re-evaluate$/, (m) => {
    const cid = decodeURIComponent(m[1])
    const r = qcResults.find((x) => x.call_id === cid) ?? qcResults[0]
    return { score: r.score, hits: [{ word: '您好', type: 'required', count: 2 }], result: r }
  }],
  ['get', /^\/api\/v1\/cc\/qc\/keywords$/, () => ({ list: [...qcKeywords], total: qcKeywords.length })],
  ['post', /^\/api\/v1\/cc\/qc\/keywords$/, (_m, body) => {
    const kw: QcKeyword = { id: nextID(), word: String(body.word || ''), type: body.type === 'required' ? 'required' : 'forbidden', remark: String(body.remark || ''), created_at: now() }
    qcKeywords.unshift(kw)
    return kw
  }],
  ['delete', /^\/api\/v1\/cc\/qc\/keywords\/(\d+)$/, (m) => {
    const i = qcKeywords.findIndex((k) => k.id === Number(m[1]))
    if (i >= 0) qcKeywords.splice(i, 1)
    return { ok: true }
  }],
]
