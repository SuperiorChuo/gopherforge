import type {
  InboundFrame,
  OutboundCommand,
  RealtimeEndpoint,
  RealtimeTransport,
  WebSocketFactory,
  WebSocketLike,
} from './types.ts'
import { decodeInboundValue } from './transport.ts'

const WS_OPEN = 1

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

type PendingCommand =
  | { kind: 'connect'; resolve: () => void; reject: (err: Error) => void }
  | { kind: 'subscribe'; conv: string; requestId?: string; isInternal: boolean }
  | { kind: 'unsubscribe'; conv: string; requestId?: string; isInternal: boolean }
  | { kind: 'rpc'; method: string; conv?: string; requestId?: string }

/**
 * Zero-dependency Centrifugo v5/v6 JSON WebSocket transport adapter.
 *
 * Wire mapping:
 *  - Edge-terminated heartbeat: replies `{}` to Centrifugo server ping `{}`.
 *  - `conversation.subscribe` -> Centrifugo `subscribe` on `im:conv:<pid>` (and `:internal` for agents).
 *  - `message.send` / `sync` / `typing` -> Centrifugo `rpc` proxied to `im-service`.
 *  - Incoming `push.pub.data` -> normalized Protocol v2 `InboundFrame`.
 */
export class CentrifugoTransport implements RealtimeTransport {
  readonly managesHeartbeat = true

  private readonly wsFactory: WebSocketFactory
  private ws: WebSocketLike | null = null
  private handshaked = false
  private role: 'visitor' | 'agent' = 'visitor'
  private nextCmdId = 1
  private pending = new Map<number, PendingCommand>()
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
    return this.ws !== null && this.ws.readyState === WS_OPEN && this.handshaked
  }

  connect(target: string | RealtimeEndpoint): Promise<void> {
    this.close(1000, 'reconnect')
    const endpoint: RealtimeEndpoint =
      typeof target === 'string'
        ? { transport: 'centrifugo', url: target }
        : target
    this.role = endpoint.role ?? 'visitor'

    return new Promise<void>((resolve, reject) => {
      let settled = false
      const settleResolve = () => {
        if (settled) return
        settled = true
        resolve()
      }
      const settleReject = (err: Error) => {
        if (settled) return
        settled = true
        reject(err)
      }

      let sock: WebSocketLike
      try {
        sock = this.wsFactory(endpoint.url)
      } catch (err) {
        settleReject(err instanceof Error ? err : new Error(String(err)))
        return
      }
      this.ws = sock
      this.handshaked = false

      sock.onopen = () => {
        if (this.ws !== sock) {
          try {
            sock.close(1000, 'stale')
          } catch {
            /* ignore */
          }
          return
        }
        const cmdId = this.nextCmdId++
        this.pending.set(cmdId, { kind: 'connect', resolve: settleResolve, reject: settleReject })
        const connectBody: Record<string, unknown> = { name: 'im-sdk' }
        if (endpoint.token) {
          connectBody.token = endpoint.token
        }
        try {
          sock.send(JSON.stringify({ id: cmdId, connect: connectBody }))
        } catch (err) {
          this.pending.delete(cmdId)
          settleReject(err instanceof Error ? err : new Error(String(err)))
        }
      }

      sock.onmessage = (ev) => {
        if (this.ws !== sock) return
        this.handleRawMessage(ev.data)
      }

      sock.onerror = () => {
        if (this.ws !== sock) return
        settleReject(new Error('Centrifugo WebSocket error'))
        try {
          sock.close()
        } catch {
          /* ignore */
        }
      }

      sock.onclose = (ev) => {
        if (this.ws !== sock) return
        this.ws = null
        this.handshaked = false
        this.rejectAllPending(ev?.reason || `Centrifugo closed (${ev?.code ?? 0})`)
        settleReject(new Error(ev?.reason || `Centrifugo closed (${ev?.code ?? 0})`))
        for (const handler of this.closeHandlers) {
          handler({ code: ev?.code, reason: ev?.reason })
        }
      }
    })
  }

  send(cmd: OutboundCommand): boolean {
    if (!this.connected || !this.ws) return false
    const conv =
      cmd.conv ||
      (typeof cmd.data?.conversation_public_id === 'string' ? cmd.data.conversation_public_id : '')

    switch (cmd.type) {
      case 'ping':
        // Edge-terminated heartbeat; reply locally if caller invokes explicit ping.
        this.emitFrame({ v: 2, type: 'pong', requestId: cmd.requestId, data: {} })
        return true

      case 'conversation.subscribe': {
        if (!conv) return false
        const okMain = this.sendSubCommand('subscribe', `im:conv:${conv}`, conv, cmd.requestId, false)
        if (this.role === 'agent') {
          this.sendSubCommand('subscribe', `im:conv:${conv}:internal`, conv, undefined, true)
        }
        return okMain
      }

      case 'conversation.unsubscribe': {
        if (!conv) return false
        const okMain = this.sendSubCommand('unsubscribe', `im:conv:${conv}`, conv, cmd.requestId, false)
        if (this.role === 'agent') {
          this.sendSubCommand('unsubscribe', `im:conv:${conv}:internal`, conv, undefined, true)
        }
        return okMain
      }

      case 'message.send':
      case 'message.delivered':
      case 'call.invite':
      case 'call.accept':
      case 'call.reject':
      case 'call.hangup':
      case 'call.signal':
      case 'sync':
      case 'typing': {
        const cmdId = this.nextCmdId++
        const rpcData: Record<string, unknown> = { ...(cmd.data || {}) }
        if (conv && !rpcData.conversation_public_id) {
          rpcData.conversation_public_id = conv
        }
        this.pending.set(cmdId, {
          kind: 'rpc',
          method: cmd.type,
          conv: conv || undefined,
          requestId: cmd.requestId,
        })
        return this.sendRaw({
          id: cmdId,
          rpc: {
            method: cmd.type,
            data: rpcData,
          },
        })
      }

      default:
        return false
    }
  }

  close(code = 1000, reason = 'client close'): void {
    const cur = this.ws
    this.ws = null
    this.handshaked = false
    this.rejectAllPending(reason)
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

  private sendSubCommand(
    action: 'subscribe' | 'unsubscribe',
    channel: string,
    conv: string,
    requestId: string | undefined,
    isInternal: boolean,
  ): boolean {
    const cmdId = this.nextCmdId++
    this.pending.set(cmdId, { kind: action, conv, requestId, isInternal })
    return this.sendRaw({ id: cmdId, [action]: { channel } })
  }

  private sendRaw(payload: Record<string, unknown>): boolean {
    if (!this.ws || this.ws.readyState !== WS_OPEN) return false
    try {
      this.ws.send(JSON.stringify(payload))
      return true
    } catch {
      return false
    }
  }

  private rejectAllPending(reason: string): void {
    for (const p of this.pending.values()) {
      if (p.kind === 'connect') {
        p.reject(new Error(reason))
      }
    }
    this.pending.clear()
  }

  private emitFrame(frame: InboundFrame): void {
    for (const handler of this.frameHandlers) {
      handler(frame)
    }
  }

  private handleRawMessage(raw: unknown): void {
    if (typeof raw !== 'string') return
    // Centrifugo JSON protocol batches multiple replies separated by newlines.
    const lines = raw.split('\n')
    for (const line of lines) {
      const trimmed = line.trim()
      if (!trimmed) continue
      let msg: unknown
      try {
        msg = JSON.parse(trimmed)
      } catch {
        continue
      }
      if (!isRecord(msg)) continue

      // Centrifugo v5/v6 server-initiated ping is an empty JSON object `{}` -> reply `{}`.
      if (Object.keys(msg).length === 0) {
        this.sendRaw({})
        continue
      }

      if (isRecord(msg.push)) {
        this.handlePush(msg.push)
        continue
      }

      if (typeof msg.id === 'number') {
        this.handleReply(msg.id, msg)
      }
    }
  }

  private handlePush(push: Record<string, unknown>): void {
    if (isRecord(push.pub)) {
      const frame = decodeInboundValue(push.pub.data)
      if (frame) {
        this.emitFrame(frame)
      }
      return
    }
    if (isRecord(push.disconnect)) {
      const reason = typeof push.disconnect.reason === 'string' ? push.disconnect.reason : 'server_disconnect'
      const shouldReconnect = push.disconnect.reconnect !== false
      if (shouldReconnect) {
        this.emitFrame({
          v: 2,
          type: 'server.reconnect',
          data: { after_ms: 200, reason },
        })
      } else {
        this.close(1000, reason)
      }
    }
  }

  private handleReply(cmdId: number, reply: Record<string, unknown>): void {
    const entry = this.pending.get(cmdId)
    if (!entry) return
    this.pending.delete(cmdId)

    if (isRecord(reply.error)) {
      const message =
        typeof reply.error.message === 'string' ? reply.error.message : 'centrifugo command error'
      const code = typeof reply.error.code === 'number' ? reply.error.code : 500
      if (entry.kind === 'connect') {
        entry.reject(new Error(message))
        return
      }
      if (entry.kind === 'subscribe' && entry.isInternal) {
        return
      }
      this.emitFrame({
        v: 2,
        type: 'error',
        requestId: entry.requestId,
        conv: entry.conv,
        data: { code, message },
      })
      return
    }

    switch (entry.kind) {
      case 'connect': {
        this.handshaked = true
        const connResult = isRecord(reply.connect) ? reply.connect : {}
        const pingSec = typeof connResult.ping === 'number' && connResult.ping > 0 ? connResult.ping : 25
        entry.resolve()
        this.emitFrame({
          v: 2,
          type: 'auth_ok',
          data: {
            role: this.role,
            protocol_version: 2,
            heartbeat_ms: pingSec * 1000,
            transport: 'centrifugo',
          },
        })
        break
      }

      case 'subscribe': {
        if (entry.isInternal) return
        this.emitFrame({
          v: 2,
          type: 'subscribed',
          requestId: entry.requestId,
          conv: entry.conv,
          data: { conversation_public_id: entry.conv },
        })
        break
      }

      case 'unsubscribe': {
        if (entry.isInternal) return
        this.emitFrame({
          v: 2,
          type: 'unsubscribed',
          requestId: entry.requestId,
          conv: entry.conv,
          data: { conversation_public_id: entry.conv },
        })
        break
      }

      case 'rpc': {
        const rpcObj = isRecord(reply.rpc) ? reply.rpc : {}
        const data = isRecord(rpcObj.data) ? rpcObj.data : {}
        const seq =
          typeof data.seq === 'number'
            ? data.seq
            : typeof data.last_seq === 'number'
              ? data.last_seq
              : undefined
        if (entry.method === 'message.send') {
          this.emitFrame({
            v: 2,
            type: 'message.ack',
            requestId: entry.requestId,
            conv: entry.conv,
            seq,
            data,
          })
        } else if (entry.method === 'sync') {
          this.emitFrame({
            v: 2,
            type: 'sync.result',
            requestId: entry.requestId,
            conv: entry.conv,
            seq,
            data,
          })
        }
        break
      }
    }
  }
}
