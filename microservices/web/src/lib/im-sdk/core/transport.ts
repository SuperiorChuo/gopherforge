import type {
  InboundFrame,
  OutboundCommand,
  RealtimeEndpoint,
  RealtimeTransport,
  WebSocketFactory,
  WebSocketLike,
} from './types.ts'
import { CentrifugoTransport } from './centrifugo.ts'

const WS_OPEN = 1

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

/**
 * Decodes an already-parsed object (both Protocol v2 and legacy Protocol v1) into an InboundFrame.
 */
export function decodeInboundValue(parsed: unknown): InboundFrame | null {
  if (!isRecord(parsed) || typeof parsed.type !== 'string' || !parsed.type) {
    return null
  }
  const version: 1 | 2 = parsed.v === 2 ? 2 : 1
  const body = isRecord(parsed.data)
    ? parsed.data
    : isRecord(parsed.payload)
      ? parsed.payload
      : {}

  let conv = typeof parsed.conv === 'string' && parsed.conv ? parsed.conv : undefined
  if (!conv) {
    if (typeof body.conversation_public_id === 'string' && body.conversation_public_id) {
      conv = body.conversation_public_id
    } else if (typeof body.public_id === 'string' && body.public_id) {
      conv = body.public_id
    }
  }

  let seq = typeof parsed.seq === 'number' && parsed.seq > 0 ? parsed.seq : undefined
  if (!seq) {
    const nestedMsg = isRecord(body.message) ? body.message : undefined
    if (nestedMsg && typeof nestedMsg.seq === 'number' && nestedMsg.seq > 0) {
      seq = nestedMsg.seq
    } else if (typeof body.seq === 'number' && body.seq > 0) {
      seq = body.seq
    } else if (typeof body.last_seq === 'number' && body.last_seq > 0) {
      seq = body.last_seq
    }
  }

  return {
    v: version,
    type: parsed.type,
    id: typeof parsed.id === 'string' ? parsed.id : undefined,
    requestId: typeof parsed.request_id === 'string' ? parsed.request_id : undefined,
    conv,
    seq,
    ts: typeof parsed.ts === 'number' ? parsed.ts : undefined,
    data: body,
  }
}

/**
 * Decodes both Protocol v2 ({v:2, type, id, request_id, conv, seq, ts, data})
 * and legacy Protocol v1 ({type, request_id, payload}) JSON text into a normalized InboundFrame.
 */
export function decodeInboundFrame(raw: unknown): InboundFrame | null {
  if (typeof raw !== 'string') return null
  let parsed: unknown
  try {
    parsed = JSON.parse(raw)
  } catch {
    return null
  }
  return decodeInboundValue(parsed)
}

/**
 * Encodes an OutboundCommand as a Protocol v2 wire frame.
 * Server accepts `data` (v2) seamlessly while legacy endpoints still recognize fields inside `data`.
 */
export function encodeOutboundCommand(cmd: OutboundCommand): string {
  const frame: Record<string, unknown> = {
    v: 2,
    type: cmd.type,
  }
  if (cmd.requestId) frame.request_id = cmd.requestId
  if (cmd.conv) frame.conv = cmd.conv
  if (cmd.data) frame.data = cmd.data
  return JSON.stringify(frame)
}

/** Ensures `/im/ws?...` negotiates Protocol v2 (`v=2`) unless caller already specified `v`. */
export function appendProtocolV2Query(url: string): string {
  if (/[?&]v=/.test(url)) return url
  return `${url}${url.includes('?') ? '&' : '?'}v=2`
}

export class BuiltinWebSocketTransport implements RealtimeTransport {
  private readonly wsFactory: WebSocketFactory
  private ws: WebSocketLike | null = null
  private frameHandlers = new Set<(frame: InboundFrame) => void>()
  private closeHandlers = new Set<(ev: { code?: number; reason?: string }) => void>()

  constructor(factory?: WebSocketFactory) {
    this.wsFactory =
      factory ??
      ((url: string) => {
        if (typeof WebSocket === 'undefined') {
          throw new Error('WebSocket is not available in this runtime')
        }
        return new WebSocket(url) as unknown as WebSocketLike
      })
  }

  get connected(): boolean {
    return this.ws !== null && this.ws.readyState === WS_OPEN
  }

  connect(target: string | RealtimeEndpoint): Promise<void> {
    this.close(1000, 'reconnect')
    const url = typeof target === 'string' ? target : target.url
    const targetUrl = appendProtocolV2Query(url)
    return new Promise<void>((resolve, reject) => {
      let settled = false
      let sock: WebSocketLike
      try {
        sock = this.wsFactory(targetUrl)
      } catch (err) {
        reject(err instanceof Error ? err : new Error(String(err)))
        return
      }
      this.ws = sock

      sock.onopen = () => {
        if (this.ws !== sock) {
          try {
            sock.close(1000, 'stale')
          } catch {
            /* ignore */
          }
          return
        }
        if (!settled) {
          settled = true
          resolve()
        }
      }

      sock.onmessage = (ev) => {
        if (this.ws !== sock) return
        const frame = decodeInboundFrame(ev.data)
        if (!frame) return
        for (const handler of this.frameHandlers) {
          handler(frame)
        }
      }

      sock.onerror = () => {
        if (this.ws !== sock) return
        if (!settled) {
          settled = true
          reject(new Error('WebSocket connection error'))
        }
        try {
          sock.close()
        } catch {
          /* ignore */
        }
      }

      sock.onclose = (ev) => {
        if (this.ws !== sock) return
        this.ws = null
        if (!settled) {
          settled = true
          reject(new Error(ev?.reason || `WebSocket closed (${ev?.code ?? 0})`))
        }
        for (const handler of this.closeHandlers) {
          handler({ code: ev?.code, reason: ev?.reason })
        }
      }
    })
  }

  send(cmd: OutboundCommand): boolean {
    if (!this.connected || !this.ws) return false
    try {
      this.ws.send(encodeOutboundCommand(cmd))
      return true
    } catch {
      return false
    }
  }

  close(code = 1000, reason = 'client close'): void {
    const cur = this.ws
    this.ws = null
    if (!cur) return
    cur.onopen = null
    cur.onmessage = null
    cur.onclose = null
    cur.onerror = null
    try {
      cur.close(code, reason)
    } catch {
      /* ignore */
    }
  }

  onFrame(handler: (frame: InboundFrame) => void): () => void {
    this.frameHandlers.add(handler)
    return () => {
      this.frameHandlers.delete(handler)
    }
  }

  onClose(handler: (ev: { code?: number; reason?: string }) => void): () => void {
    this.closeHandlers.add(handler)
    return () => {
      this.closeHandlers.delete(handler)
    }
  }
}

/**
 * Auto-negotiating transport that switches seamlessly between BuiltinWebSocketTransport
 * (S/M tier `/im/ws?v=2`) and CentrifugoTransport (L tier edge cluster) based on the
 * endpoint returned by `resolveUrl` without changing caller business code.
 */
export class AutoRealtimeTransport implements RealtimeTransport {
  private readonly wsFactory?: WebSocketFactory
  private embedded: BuiltinWebSocketTransport | null = null
  private centrifugo: CentrifugoTransport | null = null
  private active: RealtimeTransport | null = null
  private activeCleanups: (() => void)[] = []
  private frameHandlers = new Set<(frame: InboundFrame) => void>()
  private closeHandlers = new Set<(ev: { code?: number; reason?: string }) => void>()

  constructor(factory?: WebSocketFactory) {
    this.wsFactory = factory
  }

  get connected(): boolean {
    return this.active?.connected ?? false
  }

  get managesHeartbeat(): boolean {
    return this.active?.managesHeartbeat ?? false
  }

  connect(target: string | RealtimeEndpoint): Promise<void> {
    const wantCentrifugo = typeof target !== 'string' && target.transport === 'centrifugo'
    const next: RealtimeTransport = wantCentrifugo
      ? (this.centrifugo ??= new CentrifugoTransport(this.wsFactory))
      : (this.embedded ??= new BuiltinWebSocketTransport(this.wsFactory))

    if (this.active !== next) {
      this.detachActive()
      this.active = next
      this.activeCleanups = [
        next.onFrame((f) => {
          for (const h of this.frameHandlers) h(f)
        }),
        next.onClose((ev) => {
          for (const h of this.closeHandlers) h(ev)
        }),
      ]
    }
    return next.connect(target)
  }

  send(cmd: OutboundCommand): boolean {
    return this.active?.send(cmd) ?? false
  }

  close(code = 1000, reason = 'client close'): void {
    this.active?.close(code, reason)
  }

  onFrame(handler: (frame: InboundFrame) => void): () => void {
    this.frameHandlers.add(handler)
    return () => {
      this.frameHandlers.delete(handler)
    }
  }

  onClose(handler: (ev: { code?: number; reason?: string }) => void): () => void {
    this.closeHandlers.add(handler)
    return () => {
      this.closeHandlers.delete(handler)
    }
  }

  private detachActive(): void {
    if (this.active) {
      this.active.close(1000, 'switch transport')
    }
    for (const off of this.activeCleanups) off()
    this.activeCleanups = []
  }
}
