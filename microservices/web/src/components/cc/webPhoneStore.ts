import { useSyncExternalStore } from 'react'
import type { Invitation, Inviter, Registerer, Session, UserAgent } from 'sip.js'
import i18n from '@/i18n/init'
import { message } from '@/utils/feedback'
import { getWebPhoneConfig, type WebPhoneConfig } from '@/api/cc'
import { onAuthSessionReset } from '@/utils/authLifecycle'
import { ACT_TENANT_CHANGE_EVENT, AUTH_SESSION_CLEARED_EVENT } from '@/utils/request'

export type PhoneState = 'unregistered' | 'registering' | 'idle' | 'ringing' | 'calling' | 'incall'

export type WebPhoneSnapshot = {
  state: PhoneState
  ext: string
  peer: string
  activeCallId: string
  recordingPaused: boolean
  recordingBusy: boolean
  muted: boolean
  held: boolean
  dtmfSent: string
  consultActive: boolean
  consultPeer: string
  config: WebPhoneConfig | null
  configLoaded: boolean
}

type RuntimeConfigWindow = typeof window & {
  __GAK_RUNTIME_CONFIG__?: {
    ccSipWsUrl?: unknown
    ccIceServers?: unknown
  }
}

const DEFAULT_ICE_SERVERS: RTCIceServer[] = [
  { urls: ['stun:stun.cloudflare.com:3478', 'stun:stun.l.google.com:19302'] },
]

function parseIceServersValue(raw: unknown): RTCIceServer[] | null {
  if (Array.isArray(raw)) {
    return raw as RTCIceServer[]
  }
  if (typeof raw === 'string' && raw.trim() !== '') {
    try {
      const parsed: unknown = JSON.parse(raw)
      if (Array.isArray(parsed)) {
        return parsed as RTCIceServer[]
      }
    } catch {
      return null
    }
  }
  return null
}

function normalizeIceServers(servers: RTCIceServer[]): RTCIceServer[] {
  return servers
    .filter((entry) => {
      if (!entry || entry.urls == null) return false
      if (typeof entry.urls === 'string') return entry.urls.trim() !== ''
      if (Array.isArray(entry.urls)) return entry.urls.some((u) => typeof u === 'string' && u.trim() !== '')
      return false
    })
    .map((entry) => {
      const urls = typeof entry.urls === 'string'
        ? entry.urls.trim()
        : entry.urls.map((u) => u.trim()).filter(Boolean)
      const normalized: RTCIceServer = { urls }
      if (entry.username) normalized.username = entry.username
      if (entry.credential) normalized.credential = entry.credential
      return normalized
    })
}

export function hasExpiredTurnCredentials(
  iceServers?: WebPhoneConfig['ice_servers'],
  nowSec = Math.floor(Date.now() / 1000),
): boolean {
  if (!Array.isArray(iceServers) || iceServers.length === 0) return false
  for (const server of iceServers) {
    const username = typeof server?.username === 'string' ? server.username : ''
    const match = /^(\d{9,11}):/.exec(username)
    if (match) {
      const exp = Number(match[1])
      // 提前 60 秒刷新临时 TURN 凭据，避免通话建立时凭据过期导致 ICE 失败。
      if (Number.isFinite(exp) && exp <= nowSec + 60) {
        return true
      }
    }
  }
  return false
}

/**
 * 解析 WebRTC ICE 服务器列表（支持后端显式下发 `[]` 关闭公共 STUN，适用于纯内网部署）：
 * 1. 后端 `/api/v1/cc/webphone/config` 下发的 `ice_servers`（含动态 TURN 凭据或空数组）
 * 2. 运行时注入 `window.__GAK_RUNTIME_CONFIG__.ccIceServers`
 * 3. 构建期 `VITE_CC_ICE_SERVERS_JSON`
 * 4. 兜底多服务商 STUN（不再单一硬编码且无法覆盖）
 */
export function resolveIceServers(cfg?: WebPhoneConfig | null): RTCIceServer[] {
  if (cfg && Array.isArray(cfg.ice_servers)) {
    return normalizeIceServers(cfg.ice_servers)
  }
  if (typeof window !== 'undefined') {
    const runtimeConfig = (window as RuntimeConfigWindow).__GAK_RUNTIME_CONFIG__
    const runtimeIce = parseIceServersValue(runtimeConfig?.ccIceServers)
    if (runtimeIce !== null) {
      return normalizeIceServers(runtimeIce)
    }
  }
  const envIce = parseIceServersValue(
    (import.meta as ImportMeta & { env?: Record<string, string | undefined> }).env?.VITE_CC_ICE_SERVERS_JSON,
  )
  if (envIce !== null) {
    return normalizeIceServers(envIce)
  }
  return DEFAULT_ICE_SERVERS
}

function resolveWsServer(overrideUrl?: string): { server: string; error?: string } {
  const fsHost = window.location.hostname
  const runtimeConfig = (window as RuntimeConfigWindow).__GAK_RUNTIME_CONFIG__
  const runtimeWsServer = typeof runtimeConfig?.ccSipWsUrl === 'string'
    ? runtimeConfig.ccSipWsUrl.trim()
    : ''
  const envWsServer = (
    (import.meta as ImportMeta & { env?: Record<string, string | undefined> }).env?.VITE_CC_SIP_WS_URL || ''
  ).trim()
  const configuredWsServer =
    (overrideUrl || '').trim() ||
    runtimeWsServer ||
    envWsServer ||
    ''
  const isHttps = window.location.protocol === 'https:'
  // HTTPS 默认指向 FreeSWITCH WSS 端口 :7443，HTTP 指向 WS :5066
  const fallback = isHttps ? `wss://${fsHost}:7443` : `ws://${fsHost}:5066`
  const candidate = configuredWsServer || fallback
  try {
    const parsed = new URL(candidate)
    if (parsed.protocol !== 'ws:' && parsed.protocol !== 'wss:') {
      return { server: candidate, error: 'SIP WebSocket 地址必须使用 ws:// 或 wss://' }
    }
    if (isHttps && parsed.protocol !== 'wss:') {
      return { server: candidate, error: 'HTTPS 页面必须配置 wss:// SIP WebSocket 地址' }
    }
    return { server: parsed.toString() }
  } catch {
    return { server: candidate, error: 'SIP WebSocket 地址格式无效' }
  }
}

function holdInviteOptions(hold: boolean) {
  return { sessionDescriptionHandlerOptions: { hold } } as unknown as Parameters<Session['invite']>[0]
}

export class WebPhoneStore {
  private snap: WebPhoneSnapshot = {
    state: 'unregistered',
    ext: '',
    peer: '',
    activeCallId: '',
    recordingPaused: false,
    recordingBusy: false,
    muted: false,
    held: false,
    dtmfSent: '',
    consultActive: false,
    consultPeer: '',
    config: null,
    configLoaded: false,
  }

  private listeners = new Set<() => void>()
  private ua: UserAgent | null = null
  private registerer: Registerer | null = null
  private session: Session | null = null
  private consult: Session | null = null
  private audioEl: HTMLAudioElement | null = null
  private sipMod: typeof import('sip.js') | null = null
  private activeDomain = ''
  private registerSeq = 0

  constructor(options?: { bindAuthEvents?: boolean }) {
    if (options?.bindAuthEvents !== false) {
      onAuthSessionReset(() => {
        void this.resetSession()
      })
      if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
        const handleReset = () => {
          void this.resetSession()
        }
        window.addEventListener(AUTH_SESSION_CLEARED_EVENT, handleReset)
        window.addEventListener(ACT_TENANT_CHANGE_EVENT, handleReset)
      }
    }
  }

  subscribe = (fn: () => void) => {
    this.listeners.add(fn)
    return () => {
      this.listeners.delete(fn)
    }
  }

  getSnapshot = () => this.snap

  private update(patch: Partial<WebPhoneSnapshot>) {
    this.snap = { ...this.snap, ...patch }
    this.listeners.forEach((fn) => fn())
  }

  private ensureAudioEl(): HTMLAudioElement {
    if (!this.audioEl) {
      const el = document.createElement('audio')
      el.autoplay = true
      el.style.display = 'none'
      document.body.appendChild(el)
      this.audioEl = el
    }
    return this.audioEl
  }

  private attachRemoteAudio(session: Session) {
    const sdh = session.sessionDescriptionHandler as unknown as { peerConnection?: RTCPeerConnection }
    const pc = sdh?.peerConnection
    if (!pc) return
    const stream = new MediaStream()
    pc.getReceivers().forEach((r) => {
      if (r.track) stream.addTrack(r.track)
    })
    const el = this.ensureAudioEl()
    el.srcObject = stream
    el.play().catch(() => {})
  }

  private wireSession(session: Session, remote: string, SessionState: typeof import('sip.js').SessionState) {
    this.session = session
    this.update({ peer: remote })
    session.stateChange.addListener((s) => {
      if (this.session !== session) return
      if (s === SessionState.Established) {
        this.update({ state: 'incall' })
        this.attachRemoteAudio(session)
      } else if (s === SessionState.Terminated) {
        this.session = null
        this.update({
          peer: '',
          activeCallId: '',
          recordingPaused: false,
          recordingBusy: false,
          muted: false,
          held: false,
          dtmfSent: '',
          state: this.snap.state === 'unregistered' ? 'unregistered' : 'idle',
        })
      }
    })
  }

  private async teardownTransport() {
    const consult = this.consult
    const session = this.session
    const registerer = this.registerer
    const ua = this.ua
    this.consult = null
    this.session = null
    this.registerer = null
    this.ua = null
    if (this.audioEl) {
      this.audioEl.srcObject = null
    }
    try {
      await consult?.bye?.().catch(() => {})
      await session?.bye?.().catch(() => {})
      await registerer?.unregister().catch(() => {})
      await ua?.stop().catch(() => {})
    } finally {
      this.update({
        state: 'unregistered',
        ext: '',
        peer: '',
        activeCallId: '',
        recordingPaused: false,
        recordingBusy: false,
        muted: false,
        held: false,
        dtmfSent: '',
        consultActive: false,
        consultPeer: '',
      })
    }
  }

  async loadConfig(force = false): Promise<WebPhoneConfig | null> {
    if (this.snap.configLoaded && !force) return this.snap.config
    try {
      const cfg = await getWebPhoneConfig()
      this.update({ config: cfg, configLoaded: true })
      return cfg
    } catch {
      this.update({ configLoaded: true })
      return null
    }
  }

  async register(values: { ext: string; password: string }) {
    const t = i18n.t.bind(i18n)
    const seq = ++this.registerSeq

    // 重复注册前先优雅注销并停止旧 UserAgent，避免后台残留僵尸注册与重复响铃。
    if (this.ua || this.registerer || this.session || this.consult) {
      await this.teardownTransport()
      if (seq !== this.registerSeq) return
    }

    this.update({ state: 'registering' })
    const shouldReloadConfig = !this.snap.configLoaded || hasExpiredTurnCredentials(this.snap.config?.ice_servers)
    const cfg = shouldReloadConfig ? await this.loadConfig(true) : this.snap.config
    if (seq !== this.registerSeq) return

    const ws = resolveWsServer(cfg?.wss_url)
    if (ws.error) {
      this.update({ state: 'unregistered' })
      message.error(t(ws.error))
      throw new Error(ws.error)
    }
    const domain = (cfg?.sip_domain || '').trim() || window.location.hostname
    const iceServers = resolveIceServers(cfg)
    let ua: UserAgent | null = null
    let registerer: Registerer | null = null
    try {
      const sip = this.sipMod ?? (await import('sip.js'))
      this.sipMod = sip
      if (seq !== this.registerSeq) return

      const { UserAgent, Registerer, RegistererState, SessionState } = sip
      ua = new UserAgent({
        uri: UserAgent.makeURI(`sip:${values.ext}@${domain}`),
        transportOptions: { server: ws.server },
        authorizationUsername: values.ext,
        authorizationPassword: values.password,
        sessionDescriptionHandlerFactoryOptions: {
          peerConnectionConfiguration: {
            iceServers,
          },
        },
        delegate: {
          onInvite: (invitation: Invitation) => {
            if (this.ua !== ua) return
            const from = invitation.remoteIdentity.uri.user ?? t('未知')
            const req = (invitation as unknown as { request?: { getHeader?: (name: string) => string | undefined } }).request
            const sipCallUuid = (req?.getHeader?.('X-FS-UUID') || req?.getHeader?.('X-Call-UUID') || '').trim()
            this.wireSession(invitation, from, SessionState)
            this.update({
              state: 'ringing',
              ...(sipCallUuid ? { activeCallId: sipCallUuid, recordingPaused: false } : {}),
            })
            message.info(t('来电：{{from}}', { from }))
          },
        },
      })
      await ua.start()
      if (seq !== this.registerSeq) {
        await ua.stop().catch(() => {})
        return
      }
      registerer = new Registerer(ua)
      const activeRegisterer = registerer
      this.ua = ua
      this.registerer = activeRegisterer
      this.activeDomain = domain
      activeRegisterer.stateChange.addListener((s) => {
        if (this.registerer !== activeRegisterer) return
        if (s === RegistererState.Registered) {
          this.update({ state: 'idle' })
          message.success(t('分机 {{ext}} 已上线，切换页面不断线', { ext: values.ext }))
        } else if (s === RegistererState.Terminated || s === RegistererState.Unregistered) {
          this.update({ state: 'unregistered' })
        }
      })
      await activeRegisterer.register()
      if (seq !== this.registerSeq) {
        await activeRegisterer.unregister().catch(() => {})
        await ua.stop().catch(() => {})
        return
      }
      this.update({ ext: values.ext })
    } catch (e) {
      if (this.registerer === registerer) this.registerer = null
      if (this.ua === ua) this.ua = null
      await registerer?.unregister().catch(() => {})
      await ua?.stop().catch(() => {})
      if (seq === this.registerSeq) {
        this.update({ state: 'unregistered' })
        message.error(t('注册失败：{{err}}（确认 {{ws}} 可达）', { err: (e as Error).message, ws: ws.server }))
      }
      throw e
    }
  }

  async unregister() {
    this.registerSeq++
    await this.teardownTransport()
  }

  /**
   * 账号登出或切换账号/租户时调用：注销当前 SIP UA 并清空配置缓存，
   * 防止下一个账号复用上一账号的分机注册与缓存凭据。
   */
  async resetSession() {
    this.registerSeq++
    await this.teardownTransport()
    this.activeDomain = ''
    this.update({
      config: null,
      configLoaded: false,
    })
  }

  async dial(to: string) {
    const t = i18n.t.bind(i18n)
    if (!this.ua || !this.sipMod || !to) return
    const { UserAgent, Inviter, SessionState } = this.sipMod
    const domain = this.activeDomain || window.location.hostname
    const target = UserAgent.makeURI(`sip:${to}@${domain}`)
    if (!target) return
    const inviter = new Inviter(this.ua, target, {
      sessionDescriptionHandlerOptions: { constraints: { audio: true, video: false } },
    })
    this.wireSession(inviter, to, SessionState)
    this.update({ state: 'calling' })
    try {
      await inviter.invite()
    } catch (e) {
      message.error(t('呼叫失败：{{err}}', { err: (e as Error).message }))
      this.update({ state: 'idle' })
    }
  }

  async answer() {
    const session = this.session
    if (session && 'accept' in session) {
      await (session as Invitation).accept({
        sessionDescriptionHandlerOptions: { constraints: { audio: true, video: false } },
      })
    }
  }

  async hangup() {
    const session = this.session
    if (!session || !this.sipMod) return
    const { SessionState } = this.sipMod
    if (session.state === SessionState.Established) {
      await session.bye()
    } else if ('reject' in session && session.state === SessionState.Initial) {
      await (session as Invitation).reject()
    } else if ('cancel' in session) {
      await (session as Inviter).cancel()
    }
  }

  toggleMute() {
    const session = this.session
    if (!session) return
    const sdh = session.sessionDescriptionHandler as unknown as { peerConnection?: RTCPeerConnection }
    const nextMuted = !this.snap.muted
    sdh?.peerConnection?.getSenders().forEach((s) => {
      if (s.track?.kind === 'audio') s.track.enabled = !nextMuted
    })
    this.update({ muted: nextMuted })
  }

  setActiveCall(callId: string, recordingPaused?: boolean) {
    const cid = callId.trim()
    if (!cid) return
    const nextPaused = typeof recordingPaused === 'boolean'
      ? recordingPaused
      : this.snap.activeCallId === cid
        ? this.snap.recordingPaused
        : false
    if (this.snap.activeCallId === cid && this.snap.recordingPaused === nextPaused) return
    this.update({ activeCallId: cid, recordingPaused: nextPaused })
  }

  syncRecordingPaused(callId: string, paused: boolean) {
    const cid = callId.trim()
    if (!cid) return
    const isCurrentCall = this.snap.activeCallId === cid
    const canAdoptCall = !this.snap.activeCallId && (this.snap.state === 'incall' || this.snap.state === 'ringing' || this.snap.state === 'calling')
    if (!isCurrentCall && !canAdoptCall) return
    if (this.snap.activeCallId === cid && this.snap.recordingPaused === paused) return
    this.update({ activeCallId: cid, recordingPaused: paused })
  }

  clearActiveCall(callId?: string) {
    const cid = callId?.trim() || ''
    if (cid && this.snap.activeCallId && this.snap.activeCallId !== cid) return
    if (!this.snap.activeCallId && !this.snap.recordingPaused && !this.snap.recordingBusy) return
    this.update({ activeCallId: '', recordingPaused: false, recordingBusy: false })
  }

  async toggleRecordingPause(callIdOverride?: string): Promise<boolean | null> {
    const t = i18n.t.bind(i18n)
    const callId = (callIdOverride || this.snap.activeCallId).trim()
    if (!callId || this.snap.recordingBusy) return null
    const nextPaused = !this.snap.recordingPaused
    this.update({ recordingBusy: true })
    try {
      const api = await import('@/api/cc')
      const res = nextPaused
        ? await api.pauseCallRecording(callId)
        : await api.resumeCallRecording(callId)
      const paused = Boolean(res?.recording_paused ?? nextPaused)
      this.update({ activeCallId: callId, recordingPaused: paused, recordingBusy: false })
      message.success(paused ? t('已暂停录音（隐私保护）') : t('已恢复录音'))
      return paused
    } catch (e) {
      this.update({ recordingBusy: false })
      message.error(t('录音隐私控制失败：{{err}}', { err: (e as Error)?.message || t('请重试') }))
      return null
    }
  }

  async toggleHold() {
    const t = i18n.t.bind(i18n)
    const session = this.session
    if (!session || !this.sipMod || session.state !== this.sipMod.SessionState.Established) return
    const next = !this.snap.held
    try {
      await session.invite(holdInviteOptions(next))
      this.update({ held: next })
      if (!next) {
        this.attachRemoteAudio(session)
      }
      message.success(next ? t('已保持通话') : t('已恢复通话'))
    } catch (e) {
      message.error(t('保持操作失败：{{err}}', { err: (e as Error).message }))
    }
  }

  sendDtmf(tone: string) {
    const session = this.session
    if (!session || !this.sipMod || session.state !== this.sipMod.SessionState.Established) return
    const sdh = session.sessionDescriptionHandler as unknown as { sendDtmf?: (tone: string) => boolean }
    if (sdh?.sendDtmf?.(tone)) {
      this.update({ dtmfSent: (this.snap.dtmfSent + tone).slice(-32) })
    }
  }

  async doBlindTransfer(to: string) {
    const t = i18n.t.bind(i18n)
    const session = this.session
    if (!session || !this.sipMod || session.state !== this.sipMod.SessionState.Established) return
    const domain = this.activeDomain || window.location.hostname
    const target = this.sipMod.UserAgent.makeURI(`sip:${to}@${domain}`)
    if (!target) {
      message.error(t('目标号码非法'))
      return
    }
    try {
      await session.refer(target)
      message.success(t('已盲转到 {{to}}', { to }))
    } catch (e) {
      message.error(t('盲转失败：{{err}}', { err: (e as Error).message }))
    }
  }

  async startConsult(to: string) {
    const t = i18n.t.bind(i18n)
    const main = this.session
    if (!this.ua || !main || !this.sipMod || main.state !== this.sipMod.SessionState.Established) return
    const { UserAgent, Inviter, SessionState } = this.sipMod
    const domain = this.activeDomain || window.location.hostname
    const target = UserAgent.makeURI(`sip:${to}@${domain}`)
    if (!target) {
      message.error(t('目标号码非法'))
      return
    }
    try {
      if (!this.snap.held) {
        await main.invite(holdInviteOptions(true))
        this.update({ held: true })
      }
      const consult = new Inviter(this.ua, target, {
        sessionDescriptionHandlerOptions: { constraints: { audio: true, video: false } },
      })
      this.consult = consult
      consult.stateChange.addListener((s) => {
        if (this.consult !== consult) return
        if (s === SessionState.Established) {
          this.update({ consultActive: true })
          this.attachRemoteAudio(consult)
        } else if (s === SessionState.Terminated) {
          this.consult = null
          this.update({ consultActive: false, consultPeer: '' })
          // 咨询腿先挂断且主通话未保持时，把 <audio> 切回主通话远端流。
          if (this.session && this.session.state === SessionState.Established && !this.snap.held) {
            this.attachRemoteAudio(this.session)
          }
        }
      })
      this.update({ consultPeer: to })
      await consult.invite()
      message.info(t('正在咨询 {{to}}，接通后可「完成转接」或「取消咨询」', { to }))
    } catch (e) {
      message.error(t('发起咨询失败：{{err}}', { err: (e as Error).message }))
    }
  }

  async completeAttended() {
    const t = i18n.t.bind(i18n)
    if (!this.session || !this.consult) return
    try {
      await this.session.refer(this.consult)
      message.success(t('已完成协商转接'))
    } catch (e) {
      message.error(t('完成转接失败：{{err}}', { err: (e as Error).message }))
    }
  }

  async cancelConsult() {
    const consult = this.consult
    const main = this.session
    try {
      if (consult && this.sipMod) {
        try {
          if (consult.state === this.sipMod.SessionState.Established) await consult.bye()
          else if ('cancel' in consult) await (consult as Inviter).cancel()
        } catch {
          /* 咨询腿可能已由对端挂断，不阻断恢复主通话 */
        }
      }
      if (main && this.snap.held) {
        await main.invite(holdInviteOptions(false))
        this.update({ held: false })
      }
      // 恢复主通话时必须把 <audio>.srcObject 重新绑定回主通话远端流，否则保持恢复后无声音。
      if (main && this.sipMod && main.state === this.sipMod.SessionState.Established) {
        this.attachRemoteAudio(main)
      }
    } catch {
      /* ignore */
    } finally {
      this.consult = null
      this.update({ consultActive: false, consultPeer: '' })
    }
  }
}

export const webPhoneStore = new WebPhoneStore()

export function useWebPhone() {
  return useSyncExternalStore(webPhoneStore.subscribe, webPhoneStore.getSnapshot)
}
