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
    location: { hostname: 'pbx.local', protocol: 'https:' },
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
    export function setMockConfig(cfg) { nextConfig = cfg }
    export function resetMockConfigCount() { configFetchCount = 0 }
    export async function getWebPhoneConfig() {
      configFetchCount += 1
      return nextConfig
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

const { WebPhoneStore, resolveIceServers } = await import('../src/components/cc/webPhoneStore.ts')
const { notifyAuthSessionReset } = await import('../src/utils/authLifecycle.ts')
const { setMockConfig, resetMockConfigCount } = await import(mockModules['@/api/cc'])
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
