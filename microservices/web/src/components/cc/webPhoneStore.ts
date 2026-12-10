import { useSyncExternalStore } from 'react'
import type { Invitation, Inviter, Registerer, Session, UserAgent } from 'sip.js'
import i18n from '@/i18n/init'
import { message } from '@/utils/feedback'
import { getWebPhoneConfig, type WebPhoneConfig } from '@/api/cc'

export type PhoneState = 'unregistered' | 'registering' | 'idle' | 'ringing' | 'calling' | 'incall'

export type WebPhoneSnapshot = {
  state: PhoneState
  ext: string
  peer: string
  muted: boolean
  held: boolean
  dtmfSent: string
  consultActive: boolean
  consultPeer: string
  config: WebPhoneConfig | null
  configLoaded: boolean
}

const DEFAULT_ICE_SERVERS: RTCIceServer[] = [
  { urls: ['stun:stun.l.google.com:19302', 'stun:stun1.l.google.com:19302'] },
]

function resolveWsServer(overrideUrl?: string): { server: string; error?: string } {
  const fsHost = window.location.hostname
  const runtimeConfig = (window as typeof window & {
    __GAK_RUNTIME_CONFIG__?: { ccSipWsUrl?: unknown }
  }).__GAK_RUNTIME_CONFIG__
  const runtimeWsServer = typeof runtimeConfig?.ccSipWsUrl === 'string'
    ? runtimeConfig.ccSipWsUrl.trim()
    : ''
  const configuredWsServer =
    (overrideUrl || '').trim() ||
    runtimeWsServer ||
    import.meta.env.VITE_CC_SIP_WS_URL?.trim() ||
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

class WebPhoneStore {
  private snap: WebPhoneSnapshot = {
    state: 'unregistered',
    ext: '',
    peer: '',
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
      if (s === SessionState.Established) {
        this.update({ state: 'incall' })
        this.attachRemoteAudio(session)
      } else if (s === SessionState.Terminated) {
        this.session = null
        this.update({
          peer: '',
          muted: false,
          held: false,
          dtmfSent: '',
          state: this.snap.state === 'unregistered' ? 'unregistered' : 'idle',
        })
      }
    })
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
    this.update({ state: 'registering' })
    const cfg = this.snap.config
    const ws = resolveWsServer(cfg?.wss_url)
    if (ws.error) {
      this.update({ state: 'unregistered' })
      message.error(t(ws.error))
      throw new Error(ws.error)
    }
    const domain = (cfg?.sip_domain || '').trim() || window.location.hostname
    const iceServers = cfg?.ice_servers?.length ? cfg.ice_servers : DEFAULT_ICE_SERVERS
    try {
      const sip = this.sipMod ?? (await import('sip.js'))
      this.sipMod = sip
      const { UserAgent, Registerer, RegistererState, SessionState } = sip
      const ua = new UserAgent({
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
            const from = invitation.remoteIdentity.uri.user ?? t('未知')
            this.wireSession(invitation, from, SessionState)
            this.update({ state: 'ringing' })
            message.info(t('来电：{{from}}', { from }))
          },
        },
      })
      await ua.start()
      const registerer = new Registerer(ua)
      registerer.stateChange.addListener((s) => {
        if (s === RegistererState.Registered) {
          this.update({ state: 'idle' })
          message.success(t('分机 {{ext}} 已上线，切换页面不断线', { ext: values.ext }))
        } else if (s === RegistererState.Terminated || s === RegistererState.Unregistered) {
          this.update({ state: 'unregistered' })
        }
      })
      await registerer.register()
      this.ua = ua
      this.registerer = registerer
      this.activeDomain = domain
      this.update({ ext: values.ext })
    } catch (e) {
      this.update({ state: 'unregistered' })
      message.error(t('注册失败：{{err}}（确认 {{ws}} 可达）', { err: (e as Error).message, ws: ws.server }))
      throw e
    }
  }

  async unregister() {
    try {
      await this.consult?.bye?.().catch(() => {})
      await this.session?.bye?.().catch(() => {})
      await this.registerer?.unregister().catch(() => {})
      await this.ua?.stop()
    } finally {
      this.ua = null
      this.registerer = null
      this.session = null
      this.consult = null
      this.update({
        state: 'unregistered',
        ext: '',
        peer: '',
        muted: false,
        held: false,
        dtmfSent: '',
        consultActive: false,
        consultPeer: '',
      })
    }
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

  async toggleHold() {
    const t = i18n.t.bind(i18n)
    const session = this.session
    if (!session || !this.sipMod || session.state !== this.sipMod.SessionState.Established) return
    const next = !this.snap.held
    try {
      await session.invite(holdInviteOptions(next))
      this.update({ held: next })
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
        if (s === SessionState.Established) {
          this.update({ consultActive: true })
          this.attachRemoteAudio(consult)
        } else if (s === SessionState.Terminated) {
          this.consult = null
          this.update({ consultActive: false, consultPeer: '' })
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
        if (consult.state === this.sipMod.SessionState.Established) await consult.bye()
        else if ('cancel' in consult) await (consult as Inviter).cancel()
      }
      if (main && this.snap.held) {
        await main.invite(holdInviteOptions(false))
        this.update({ held: false })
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
