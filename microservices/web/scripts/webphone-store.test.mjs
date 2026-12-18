import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { after, test } from 'node:test'

// Minimal browser-like shims for MediaStream, HTMLAudioElement, and window events.
class FakeMediaStream {
  constructor() {
    this.tracks = []
  }
  addTrack(track) {
    this.tracks.push(track)
  }
  getTracks() {
    return this.tracks
  }
}

const audioElements = []
const windowListeners = new Map()

Object.defineProperty(globalThis, 'MediaStream', {
  configurable: true,
  value: FakeMediaStream,
})

Object.defineProperty(globalThis, 'document', {
  configurable: true,
  value: {
    createElement(tag) {
      assert.equal(tag, 'audio')
      const el = {
        autoplay: false,
        style: {},
        srcObject: null,
        playCalls: 0,
        play() {
          this.playCalls += 1
          return Promise.resolve()
        },
      }
      audioElements.push(el)
      return el
    },
    body: {
      appendChild() {},
    },
  },
})

Object.defineProperty(globalThis, 'window', {
  configurable: true,
  value: {
    location: { host: 'pbx.local', hostname: 'pbx.local', protocol: 'https:' },
    __GAK_RUNTIME_CONFIG__: {},
    addEventListener(type, fn) {
      if (!windowListeners.has(type)) windowListeners.set(type, new Set())
      windowListeners.get(type).add(fn)
    },
    removeEventListener(type, fn) {
      windowListeners.get(type)?.delete(fn)
    },
    dispatchEvent(event) {
      const fns = windowListeners.get(event.type)
      if (!fns) return true
      for (const fn of fns) fn(event)
      return true
    },
  },
})

Object.defineProperty(globalThis, 'CustomEvent', {
  configurable: true,
  value: class FakeCustomEvent {
    constructor(type) {
      this.type = type
    }
  },
})

const mockModules = {
  '@/i18n/init': new URL('data:text/javascript,' + encodeURIComponent(`
    export default { t: (k) => k }
  `)).href,
  '@/utils/feedback': new URL('data:text/javascript,' + encodeURIComponent(`
    export const messages = []
    export const message = {
      success: (m) => messages.push(['success', m]),
      error: (m) => messages.push(['error', m]),
      info: (m) => messages.push(['info', m]),
      warning: (m) => messages.push(['warning', m]),
    }
  `)).href,
  '@/api/cc': new URL('data:text/javascript,' + encodeURIComponent(`
    let nextConfig = null
    export let configFetchCount = 0
    export const recordingCalls = []
    export function setMockConfig(cfg) { nextConfig = cfg }
    export function resetMockConfigCount() { configFetchCount = 0 }
    export function resetRecordingCalls() { recordingCalls.length = 0 }
    export async function getWebPhoneConfig() {
      configFetchCount += 1
      return nextConfig
    }
    export async function pauseCallRecording(uuid) {
      recordingCalls.push(['pause', uuid])
      return { call_id: uuid, recording_paused: true }
    }
    export async function resumeCallRecording(uuid) {
      recordingCalls.push(['resume', uuid])
      return { call_id: uuid, recording_paused: false }
    }
    export async function createCcWsTicket() {
      return { ticket: 'test-ws-ticket-001' }
    }
  `)).href,
  '@/utils/request': new URL('data:text/javascript,' + encodeURIComponent(`
    export const ACT_TENANT_CHANGE_EVENT = 'gak:act-tenant-changed'
    export const AUTH_SESSION_CLEARED_EVENT = 'gak:auth-session-cleared'
  `)).href,
  'sip.js': new URL('data:text/javascript,' + encodeURIComponent(`
    export const SessionState = {
      Initial: 'Initial',
      Establishing: 'Establishing',
      Established: 'Established',
      Terminating: 'Terminating',
      Terminated: 'Terminated',
    }
    export const RegistererState = {
      Initial: 'Initial',
      Registered: 'Registered',
      Unregistered: 'Unregistered',
      Terminated: 'Terminated',
    }

    export const createdUAs = []
    export const createdRegisterers = []
    export const createdInviters = []

    export function resetSipMocks() {
      createdUAs.length = 0
      createdRegisterers.length = 0
      createdInviters.length = 0
    }

    class Emitter {
      constructor() { this.listeners = [] }
      addListener(fn) { this.listeners.push(fn) }
      emit(v) { for (const fn of [...this.listeners]) fn(v) }
    }

    export class UserAgent {
      static makeURI(uri) { return { raw: uri, user: uri.split(':')[1]?.split('@')[0] } }
      constructor(opts) {
        this.opts = opts
        this.started = false
        this.stopped = false
        this.stopCalls = 0
        createdUAs.push(this)
      }
      async start() { this.started = true }
      async stop() { this.stopped = true; this.stopCalls += 1 }
    }

    export class Registerer {
      constructor(ua) {
        this.ua = ua
        this.stateChange = new Emitter()
        this.registerCalls = 0
        this.unregisterCalls = 0
        createdRegisterers.push(this)
      }
      async register() {
        this.registerCalls += 1
        this.stateChange.emit(RegistererState.Registered)
      }
      async unregister() {
        this.unregisterCalls += 1
        this.stateChange.emit(RegistererState.Unregistered)
      }
    }

    export class Inviter {
      constructor(ua, target, opts) {
        this.ua = ua
        this.target = target
        this.opts = opts
        this.state = SessionState.Initial
        this.stateChange = new Emitter()
        this.inviteCalls = []
        this.byeCalls = 0
        this.cancelCalls = 0
        this.remoteTrack = { id: 'track-' + target.user, kind: 'audio' }
        this.sessionDescriptionHandler = {
          peerConnection: {
            getReceivers: () => [{ track: this.remoteTrack }],
            getSenders: () => [],
          },
        }
        createdInviters.push(this)
      }
      async invite(options) {
        this.inviteCalls.push(options)
        if (this.state === SessionState.Initial) {
          this.state = SessionState.Established
          this.stateChange.emit(SessionState.Established)
        }
      }
      async bye() {
        this.byeCalls += 1
        this.state = SessionState.Terminated
        this.stateChange.emit(SessionState.Terminated)
      }
      async cancel() {
        this.cancelCalls += 1
        this.state = SessionState.Terminated
        this.stateChange.emit(SessionState.Terminated)
      }
    }
  `)).href,
}

const hooks = registerHooks({
  resolve(specifier, context, next) {
    if (specifier in mockModules) {
      return { url: mockModules[specifier], shortCircuit: true }
    }
    if (specifier === '@/utils/authLifecycle') {
      return { url: new URL('../src/utils/authLifecycle.ts', import.meta.url).href, shortCircuit: true }
    }
    return next(specifier, context)
  },
})

const { WebPhoneStore, resolveIceServers, hasExpiredTurnCredentials } = await import('../src/components/cc/webPhoneStore.ts')
const { subscribeCcEvents, CC_WS_EVENT_TYPES } = await import('../src/utils/ccSocket.ts')
const { notifyAuthSessionReset } = await import('../src/utils/authLifecycle.ts')
const { setMockConfig, resetMockConfigCount, recordingCalls, resetRecordingCalls } = await import(mockModules['@/api/cc'])
const { createdUAs, createdRegisterers, createdInviters, resetSipMocks } = await import(mockModules['sip.js'])
after(() => hooks.deregister())

test('cancelConsult 取消咨询后把 <audio>.srcObject 切回主通话远端音轨', async () => {
  resetSipMocks()
  audioElements.length = 0
  setMockConfig({
    extension: '1001',
    sip_password: 'secret',
    sip_domain: 'pbx.example.com',
    wss_url: 'wss://pbx.example.com:7443',
    ice_servers: [],
    fs_enabled: true,
  })

  const phone = new WebPhoneStore({ bindAuthEvents: false })
  await phone.register({ ext: '1001', password: 'secret' })
  await phone.dial('13800000001')

  const mainSession = createdInviters[0]
  assert.equal(audioElements.length, 1)
  assert.deepEqual(audioElements[0].srcObject.getTracks(), [mainSession.remoteTrack])

  // 发起协商转咨询：主通话保持，音频切到咨询腿
  await phone.startConsult('1002')
  const consultSession = createdInviters[1]
  assert.equal(phone.getSnapshot().held, true)
  assert.equal(phone.getSnapshot().consultActive, true)
  assert.deepEqual(audioElements[0].srcObject.getTracks(), [consultSession.remoteTrack])

  // 取消咨询：挂断咨询腿、解除主通话保持，并把音频恢复到主通话远端音轨
  await phone.cancelConsult()
  assert.equal(consultSession.byeCalls, 1)
  assert.equal(phone.getSnapshot().held, false)
  assert.equal(phone.getSnapshot().consultActive, false)
  assert.deepEqual(audioElements[0].srcObject.getTracks(), [mainSession.remoteTrack])
})

test('ICE 服务器配置支持后端自定义 TURN、空数组内网覆盖与运行时兜底', async () => {
  resetSipMocks()
  // 1) 后端返回空数组 []（内网直连禁用公共 STUN）必须原样透传，绝不回落 Google STUN
  const emptyIceCfg = {
    extension: '1001',
    sip_password: 'secret',
    sip_domain: 'lan.pbx',
    wss_url: 'wss://lan.pbx:7443',
    ice_servers: [],
    fs_enabled: true,
  }
  assert.deepEqual(resolveIceServers(emptyIceCfg), [])
  setMockConfig(emptyIceCfg)
  const phone = new WebPhoneStore({ bindAuthEvents: false })
  await phone.register({ ext: '1001', password: 'secret' })
  assert.deepEqual(
    createdUAs[0].opts.sessionDescriptionHandlerFactoryOptions.peerConnectionConfiguration.iceServers,
    [],
  )

  // 2) 后端返回自定义 TURN 配置
  const customTurn = [{ urls: ['turn:turn.example.com:3478'], username: 'u', credential: 'p' }]
  assert.deepEqual(resolveIceServers({ ...emptyIceCfg, ice_servers: customTurn }), customTurn)

  // 3) 无后端配置时支持 window.__GAK_RUNTIME_CONFIG__.ccIceServers 覆盖
  window.__GAK_RUNTIME_CONFIG__ = { ccIceServers: '[{"urls":["stun:corp.pbx:3478"]}]' }
  assert.deepEqual(resolveIceServers(null), [{ urls: ['stun:corp.pbx:3478'] }])
  window.__GAK_RUNTIME_CONFIG__ = {}

  // 4) 均未配置时的默认兜底包含非 Google 的多服务商 STUN
  const fallback = resolveIceServers(null)
  assert.ok(fallback.length > 0)
  const urls = fallback.flatMap((s) => (Array.isArray(s.urls) ? s.urls : [s.urls]))
  assert.ok(urls.some((u) => !u.includes('google.com')), `expected non-Google STUN fallback, got ${urls}`)
})

test('重复 register 先优雅注销并停止旧 UserAgent，避免残留僵尸注册', async () => {
  resetSipMocks()
  setMockConfig({
    extension: '1001',
    sip_password: 'p1',
    sip_domain: 'pbx.example.com',
    wss_url: 'wss://pbx.example.com:7443',
    ice_servers: [],
    fs_enabled: true,
  })

  const phone = new WebPhoneStore({ bindAuthEvents: false })
  await phone.register({ ext: '1001', password: 'p1' })
  assert.equal(createdUAs.length, 1)
  assert.equal(phone.getSnapshot().ext, '1001')

  // 第二次 register 换分机：必须先对第一个 Registerer/UA 调 unregister + stop
  await phone.register({ ext: '1002', password: 'p2' })
  assert.equal(createdUAs.length, 2)
  assert.equal(createdRegisterers[0].unregisterCalls, 1)
  assert.equal(createdUAs[0].stopCalls, 1)
  assert.equal(createdUAs[1].stopCalls, 0)
  assert.equal(phone.getSnapshot().state, 'idle')
  assert.equal(phone.getSnapshot().ext, '1002')
})

test('账号登出/切换触发 auth 会话重置时自动注销 SIP UA 并清空 configLoaded 缓存', async () => {
  resetSipMocks()
  resetMockConfigCount()
  setMockConfig({
    extension: '1001',
    sip_password: 'p1',
    sip_domain: 'pbx.example.com',
    wss_url: 'wss://pbx.example.com:7443',
    ice_servers: [],
    fs_enabled: true,
  })

  const phone = new WebPhoneStore({ bindAuthEvents: true })
  await phone.loadConfig()
  assert.equal(phone.getSnapshot().configLoaded, true)
  assert.equal(phone.getSnapshot().config?.extension, '1001')

  await phone.register({ ext: '1001', password: 'p1' })
  assert.equal(phone.getSnapshot().state, 'idle')

  // 触发登出/切号通知
  notifyAuthSessionReset()
  await new Promise((r) => setTimeout(r, 10))

  assert.equal(createdRegisterers[0].unregisterCalls, 1)
  assert.equal(createdUAs[0].stopCalls, 1)
  assert.equal(phone.getSnapshot().state, 'unregistered')
  assert.equal(phone.getSnapshot().ext, '')
  assert.equal(phone.getSnapshot().config, null)
  assert.equal(phone.getSnapshot().configLoaded, false)

  // 下一个账号登录时重新拉取新配置而非命中旧缓存
  setMockConfig({
    extension: '2002',
    sip_password: 'p2',
    sip_domain: 'pbx.example.com',
    wss_url: 'wss://pbx.example.com:7443',
    ice_servers: [],
    fs_enabled: true,
  })
  const nextCfg = await phone.loadConfig()
  assert.equal(nextCfg?.extension, '2002')
})

test('动态 TURN 凭据透传、临期自动刷新与通话录音隐私暂停/恢复状态同步', async () => {
  resetSipMocks()
  resetMockConfigCount()
  resetRecordingCalls()

  const expiredExp = Math.floor(Date.now() / 1000) - 10
  const freshExp = Math.floor(Date.now() / 1000) + 3600
  const expiredTurn = [{ urls: 'turn:turn.example.com:3478?transport=udp', username: `${expiredExp}:1001`, credential: 'old-hmac' }]
  const freshTurn = [{ urls: ['turn:turn.example.com:3478?transport=udp', 'turns:turn.example.com:5349?transport=tcp'], username: `${freshExp}:1001`, credential: 'fresh-hmac' }]

  assert.equal(hasExpiredTurnCredentials(expiredTurn), true)
  assert.equal(hasExpiredTurnCredentials(freshTurn), false)

  // 先加载一份临期 TURN 配置，register 时必须自动重拉新凭据再传给 sip.js UserAgent
  setMockConfig({
    extension: '1001',
    sip_password: 'p1',
    sip_domain: 'pbx.example.com',
    wss_url: 'wss://pbx.example.com:7443',
    ice_servers: expiredTurn,
    fs_enabled: true,
  })
  const phone = new WebPhoneStore({ bindAuthEvents: false })
  await phone.loadConfig()

  setMockConfig({
    extension: '1001',
    sip_password: 'p1',
    sip_domain: 'pbx.example.com',
    wss_url: 'wss://pbx.example.com:7443',
    ice_servers: freshTurn,
    fs_enabled: true,
  })
  await phone.register({ ext: '1001', password: 'p1' })
  assert.deepEqual(
    createdUAs[0].opts.sessionDescriptionHandlerFactoryOptions.peerConnectionConfiguration.iceServers,
    freshTurn,
  )

  // 建立通话并测试录音暂停/恢复与 WS 同步
  await phone.dial('13900001001')
  phone.setActiveCall('call-uuid-privacy-1')
  assert.equal(phone.getSnapshot().activeCallId, 'call-uuid-privacy-1')
  assert.equal(phone.getSnapshot().recordingPaused, false)

  await phone.toggleRecordingPause()
  assert.equal(phone.getSnapshot().recordingPaused, true)
  assert.deepEqual(recordingCalls, [['pause', 'call-uuid-privacy-1']])

  // 远端 WS 事件推送恢复录音
  phone.syncRecordingPaused('call-uuid-privacy-1', false)
  assert.equal(phone.getSnapshot().recordingPaused, false)

  await phone.toggleRecordingPause()
  assert.equal(phone.getSnapshot().recordingPaused, true)
  await phone.toggleRecordingPause()
  assert.equal(phone.getSnapshot().recordingPaused, false)
  assert.deepEqual(recordingCalls, [
    ['pause', 'call-uuid-privacy-1'],
    ['pause', 'call-uuid-privacy-1'],
    ['resume', 'call-uuid-privacy-1'],
  ])

  // 挂断清理活动通话 UUID 与隐私状态
  await phone.hangup()
  assert.equal(phone.getSnapshot().activeCallId, '')
  assert.equal(phone.getSnapshot().recordingPaused, false)
})

test('ccSocket 白名单放行全部 7 类 Phase 1 实时 AI 语音事件并拦截未知事件', async () => {
  const phase1Types = [
    'call.transcript',
    'call.assist',
    'call.alert',
    'call.alert.acked',
    'call.amd',
    'voice.stream.started',
    'voice.stream.stopped',
  ]
  for (const t of phase1Types) {
    assert.equal(CC_WS_EVENT_TYPES.has(t), true, `missing Phase 1 WS event type: ${t}`)
  }

  const createdSockets = []
  class FakeWebSocket {
    static CONNECTING = 0
    static OPEN = 1
    static CLOSING = 2
    static CLOSED = 3

    constructor(url) {
      this.url = url
      this.readyState = FakeWebSocket.OPEN
      this.closed = false
      this.onopen = null
      this.onmessage = null
      this.onclose = null
      this.onerror = null
      createdSockets.push(this)
    }

    send() {}

    close() {
      this.closed = true
      this.readyState = FakeWebSocket.CLOSED
    }
  }

  const prevWs = globalThis.WebSocket
  Object.defineProperty(globalThis, 'WebSocket', {
    configurable: true,
    value: FakeWebSocket,
  })

  const received = []
  let unsub = null
  try {
    unsub = subscribeCcEvents((ev) => {
      received.push(ev)
    })
    await new Promise((r) => setTimeout(r, 15))
    assert.equal(createdSockets.length, 1)
    const sock = createdSockets[0]
    assert.ok(sock.url.includes('/api/v1/cc/ws?ticket=test-ws-ticket-001'))
    sock.onopen?.()

    // 逐条派发 7 类 Phase 1 事件 + 1 条未注册事件 + 1 条非法 JSON
    const samples = [
      { type: 'voice.stream.started', call_id: 'call-ai-1', ts: 1001, payload: { streaming: true } },
      { type: 'call.amd', call_id: 'call-ai-1', ts: 1002, payload: { amd_result: 'human', amd_latency_ms: 380 } },
      { type: 'call.transcript', call_id: 'call-ai-1', ts: 1003, payload: { seq: 1, speaker: 'customer', text: '请问如何配置 SSO？', is_final: true } },
      { type: 'call.assist', call_id: 'call-ai-1', ts: 1004, payload: { suggestions: [{ document_id: 11, title: 'SSO 指南', content: '核对回调 URL', score: 0.92 }] } },
      { type: 'call.alert', call_id: 'call-ai-1', ts: 1005, payload: { id: 501, kind: 'compliance', severity: 'critical', rule_name: '禁止绝对承诺', matched_text: '保证百分百', acknowledged: false } },
      { type: 'call.alert.acked', call_id: 'call-ai-1', ts: 1006, payload: { id: 501, acknowledged: true, acknowledged_by: 1 } },
      { type: 'voice.stream.stopped', call_id: 'call-ai-1', ts: 1007, payload: { streaming: false } },
    ]
    for (const ev of samples) {
      sock.onmessage?.({ data: JSON.stringify(ev) })
    }
    sock.onmessage?.({ data: JSON.stringify({ type: 'unknown.custom.event', call_id: 'call-ai-1', ts: 1008 }) })
    sock.onmessage?.({ data: 'not-json' })

    assert.deepEqual(
      received.map((e) => e.type),
      samples.map((e) => e.type),
    )
    assert.deepEqual(
      received.map((e) => e.type).sort(),
      [...phase1Types].sort(),
    )
    assert.equal(received[2].payload.text, '请问如何配置 SSO？')
    assert.equal(received[4].payload.rule_name, '禁止绝对承诺')
  } finally {
    unsub?.()
    Object.defineProperty(globalThis, 'WebSocket', {
      configurable: true,
      value: prevWs,
    })
  }
})

test('ccSocket 白名单放行全部 4 类 Phase 2 ACD 与预测式外呼事件并拦截未知事件', async () => {
  const phase2Types = [
    'acd.queue.updated',
    'acd.call.assigned',
    'acd.agent.state',
    'dialer.pacing.updated',
  ]
  for (const t of phase2Types) {
    assert.equal(CC_WS_EVENT_TYPES.has(t), true, `missing Phase 2 WS event type: ${t}`)
  }

  const createdSockets = []
  class FakeWebSocket {
    static CONNECTING = 0
    static OPEN = 1
    static CLOSING = 2
    static CLOSED = 3

    constructor(url) {
      this.url = url
      this.readyState = FakeWebSocket.OPEN
      this.closed = false
      this.onopen = null
      this.onmessage = null
      this.onclose = null
      this.onerror = null
      createdSockets.push(this)
    }

    send() {}

    close() {
      this.closed = true
      this.readyState = FakeWebSocket.CLOSED
    }
  }

  const prevWs = globalThis.WebSocket
  Object.defineProperty(globalThis, 'WebSocket', {
    configurable: true,
    value: FakeWebSocket,
  })

  const received = []
  let unsub = null
  try {
    unsub = subscribeCcEvents((ev) => {
      received.push(ev)
    })
    await new Promise((r) => setTimeout(r, 15))
    assert.equal(createdSockets.length, 1)
    const sock = createdSockets[0]
    sock.onopen?.()

    const samples = [
      {
        type: 'acd.queue.updated',
        call_id: '',
        ts: 2001,
        payload: { queue_id: 1, queue_name: 'VIP 技术支持', waiting_count: 3, service_level_pct: 91.5, abandon_rate_pct: 2.1 },
      },
      {
        type: 'acd.call.assigned',
        call_id: 'call-acd-101',
        agent_ext: '1001',
        agent_user_id: 1,
        queue: 'vip_support',
        ts: 2002,
        payload: { call_id: 'call-acd-101', queue_id: 1, queue_name: 'VIP 技术支持', agent_user_id: 1, agent_ext: '1001', caller_number: '13900001001' },
      },
      {
        type: 'acd.agent.state',
        call_id: '',
        agent_ext: '1001',
        agent_user_id: 1,
        ts: 2003,
        payload: { user_id: 1, extension: '1001', state: 'busy', max_voice_slots: 1, active_voice_slots: 1, max_im_slots: 3, active_im_slots: 1, voice_blocks_im: true },
      },
      {
        type: 'dialer.pacing.updated',
        call_id: '',
        ts: 2004,
        payload: { campaign_id: 2, name: 'Q4 预测外呼', dial_mode: 'predictive', running: true, current_pacing_ratio: 1.8, abandon_rate_pct: 2.4, throttled: false },
      },
    ]
    for (const ev of samples) {
      sock.onmessage?.({ data: JSON.stringify(ev) })
    }
    sock.onmessage?.({ data: JSON.stringify({ type: 'acd.unknown.event', call_id: '', ts: 2005 }) })

    assert.deepEqual(
      received.map((e) => e.type),
      samples.map((e) => e.type),
    )
    assert.deepEqual(
      received.map((e) => e.type).sort(),
      [...phase2Types].sort(),
    )
    assert.equal(received[0].payload.waiting_count, 3)
    assert.equal(received[2].payload.voice_blocks_im, true)
    assert.equal(received[3].payload.current_pacing_ratio, 1.8)
  } finally {
    unsub?.()
    Object.defineProperty(globalThis, 'WebSocket', {
      configurable: true,
      value: prevWs,
    })
  }
})
