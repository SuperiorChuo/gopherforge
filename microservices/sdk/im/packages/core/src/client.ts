import { generateClientMsgId, MessageOutbox } from './outbox.ts'
import { ConversationStore } from './store.ts'
import { AutoRealtimeTransport } from './transport.ts'
import type {
  AgentMentionEvent,
  AuthUrlTarget,
  BotStreamState,
  CallEvent,
  CallEventType,
  ConnectionState,
  DeliveryCursorState,
  GapEvent,
  ImClientOptions,
  ImWireMessage,
  InboundFrame,
  MessageReactionEvent,
  PeerTypingState,
  PendingMessage,
  ReadCursorState,
  RealtimeTransport,
  SendMessageInput,
  SupervisorMetricsEvent,
  SyncResponseData,
} from './types.ts'

type Listener<T> = (payload: T) => void

class Emitter<Events extends Record<string, unknown>> {
  private map = new Map<keyof Events, Set<Listener<unknown>>>()

  on<K extends keyof Events>(event: K, fn: Listener<Events[K]>): () => void {
    let set = this.map.get(event)
    if (!set) {
      set = new Set()
      this.map.set(event, set)
    }
    set.add(fn as Listener<unknown>)
    return () => {
      set?.delete(fn as Listener<unknown>)
    }
  }

  emit<K extends keyof Events>(event: K, payload: Events[K]): void {
    const set = this.map.get(event)
    if (!set) return
    for (const fn of [...set]) {
      fn(payload)
    }
  }

  clear(): void {
    this.map.clear()
  }
}

export type ClientEvents = {
  state: ConnectionState
  frame: InboundFrame
  auth_ok: { role: string; protocolVersion: number; heartbeatMs: number }
  'conversation.updated': Record<string, unknown>
  'conversation.patch': Record<string, unknown>
  'conversation.read': { conv: string; reader: string; seq: number }
  'queue.updated': Record<string, unknown>
  'presence.updated': Record<string, unknown>
  'agent.mention': AgentMentionEvent
  'supervisor.metrics': SupervisorMetricsEvent
  call: CallEvent
  'server.resync': { reason: string }
  error: { requestId?: string; conv?: string; message: string }
}

export type ConversationEvents = {
  message: ImWireMessage
  messages: ImWireMessage[]
  pending: PendingMessage[]
  ack: PendingMessage
  gap: GapEvent
  synced: { added: number; lastSeq: number }
  edited: ImWireMessage
  reaction: MessageReactionEvent
  recalled: ImWireMessage
  feedback: { messageId: number; feedback: string }
  typing: PeerTypingState
  botStream: BotStreamState
  read: ReadCursorState
  delivered: DeliveryCursorState
  call: CallEvent
  updated: Record<string, unknown>
}

type PendingSyncWaiter = {
  resolve: (data: SyncResponseData) => void
  reject: (err: Error) => void
  timer: ReturnType<typeof setTimeout>
}

export class ConversationHandle {
  public readonly publicId: string
  public readonly store: ConversationStore
  private readonly client: ImClient
  private readonly emitter = new Emitter<ConversationEvents>()
  private subscribed = false
  private syncingPromise: Promise<{ added: number; lastSeq: number }> | null = null
  private botStreamState: BotStreamState = { typing: false, streamId: '', text: '' }
  private peerTypingState: PeerTypingState = { sender: '', typing: false, preview: '' }
  private readCursorState: ReadCursorState = { agentLastReadSeq: 0, visitorLastReadSeq: 0 }
  private deliveryCursorState: DeliveryCursorState = {
    agentLastDeliveredSeq: 0,
    visitorLastDeliveredSeq: 0,
  }

  constructor(client: ImClient, publicId: string, store: ConversationStore) {
    this.client = client
    this.publicId = publicId
    this.store = store
  }

  on<K extends keyof ConversationEvents>(event: K, fn: Listener<ConversationEvents[K]>): () => void {
    return this.emitter.on(event, fn)
  }

  get messages(): ImWireMessage[] {
    return this.store.list()
  }

  get pending(): PendingMessage[] {
    return this.client.outbox.list(this.publicId)
  }

  get lastSeq(): number {
    return this.store.lastSeq
  }

  get readCursor(): ReadCursorState {
    return { ...this.readCursorState }
  }

  get deliveryCursor(): DeliveryCursorState {
    return { ...this.deliveryCursorState }
  }

  get isSubscribed(): boolean {
    return this.subscribed
  }

  subscribe(): void {
    this.subscribed = true
    this.client._sendSubscribe(this.publicId)
  }

  unsubscribe(): void {
    if (!this.subscribed) return
    this.subscribed = false
    this.client._sendUnsubscribe(this.publicId)
  }

  seedMessages(messages: ImWireMessage[], lastSeq?: number): void {
    const changed = this.store.seed(messages, lastSeq)
    if (changed) {
      this.emitter.emit('messages', this.store.list())
    }
  }

  setReadCursors(agentLastReadSeq?: number, visitorLastReadSeq?: number): void {
    let changed = false
    if (typeof agentLastReadSeq === 'number' && agentLastReadSeq > this.readCursorState.agentLastReadSeq) {
      this.readCursorState.agentLastReadSeq = agentLastReadSeq
      changed = true
    }
    if (
      typeof visitorLastReadSeq === 'number' &&
      visitorLastReadSeq > this.readCursorState.visitorLastReadSeq
    ) {
      this.readCursorState.visitorLastReadSeq = visitorLastReadSeq
      changed = true
    }
    if (changed) {
      this.emitter.emit('read', { ...this.readCursorState })
    }
  }

  setDeliveryCursors(agentLastDeliveredSeq?: number, visitorLastDeliveredSeq?: number): void {
    let changed = false
    if (
      typeof agentLastDeliveredSeq === 'number' &&
      agentLastDeliveredSeq > this.deliveryCursorState.agentLastDeliveredSeq
    ) {
      this.deliveryCursorState.agentLastDeliveredSeq = agentLastDeliveredSeq
      changed = true
    }
    if (
      typeof visitorLastDeliveredSeq === 'number' &&
      visitorLastDeliveredSeq > this.deliveryCursorState.visitorLastDeliveredSeq
    ) {
      this.deliveryCursorState.visitorLastDeliveredSeq = visitorLastDeliveredSeq
      changed = true
    }
    if (changed) {
      this.emitter.emit('delivered', { ...this.deliveryCursorState })
    }
  }

  /** Sends a delivery receipt (`message.delivered`) up to `seq` (default: latest known seq). */
  ackDelivered(seq?: number): void {
    const targetSeq = seq ?? this.store.lastSeq
    if (targetSeq <= 0) return
    this.client._sendDelivered(this.publicId, targetSeq)
  }

  /** Sends a WebRTC call lifecycle / signaling command (`call.invite|accept|reject|hangup|signal`). */
  sendCall(
    event: CallEventType,
    payload: {
      callId?: string
      media?: 'audio' | 'video'
      ccCallId?: string
      reason?: string
      signalType?: 'offer' | 'answer' | 'ice'
      sdp?: string
      candidate?: unknown
    },
  ): void {
    this.client._sendCall(this.publicId, event, payload)
  }

  send(input: SendMessageInput): PendingMessage {
    return this.client.outbox.enqueue(this.publicId, input)
  }

  retry(clientMsgId: string): PendingMessage | null {
    return this.client.outbox.retry(clientMsgId)
  }

  discard(clientMsgId: string): boolean {
    return this.client.outbox.discard(clientMsgId)
  }

  typing(isTyping: boolean, preview = ''): void {
    this.client._sendTyping(this.publicId, isTyping, preview)
  }

  /**
   * Paginated seq-based catch-up (`sync(after_seq)`).
   * Coalesces concurrent calls for the same conversation so reconnect storms never spam the server.
   */
  sync(afterSeqOverride?: number): Promise<{ added: number; lastSeq: number }> {
    if (this.syncingPromise) return this.syncingPromise
    this.syncingPromise = this.runSyncLoop(afterSeqOverride).finally(() => {
      this.syncingPromise = null
    })
    return this.syncingPromise
  }

  private async runSyncLoop(afterSeqOverride?: number): Promise<{ added: number; lastSeq: number }> {
    let cursor = afterSeqOverride ?? this.store.lastSeq
    let totalAdded = 0
    const maxPages = 20

    for (let page = 0; page < maxPages; page += 1) {
      const res = await this.client._requestSync(this.publicId, cursor, 100)
      const list = Array.isArray(res.messages) ? res.messages : []
      const added = this.store.applySync(list, res.has_more ? undefined : res.last_seq)
      totalAdded += added

      this.setReadCursors(res.agent_last_read_seq, res.visitor_last_read_seq)
      this.setDeliveryCursors(res.agent_last_delivered_seq, res.visitor_last_delivered_seq)

      if (added > 0) {
        this.emitter.emit('messages', this.store.list())
      }

      if (!res.has_more || list.length === 0) {
        break
      }
      const nextCursor = list[list.length - 1]?.seq ?? cursor
      if (nextCursor <= cursor) {
        break
      }
      cursor = nextCursor
    }

    const result = { added: totalAdded, lastSeq: this.store.lastSeq }
    this.emitter.emit('synced', result)
    return result
  }

  /** @internal */
  _handleLiveMessage(msg: ImWireMessage): void {
    if (msg.client_msg_id) {
      const acked = this.client.outbox.ack(msg.client_msg_id, msg.seq, msg.id)
      if (acked) {
        this.emitter.emit('ack', acked)
      }
    }
    const res = this.store.ingestLive(msg)
    if (res.isNew) {
      this.emitter.emit('message', msg)
    }
    if (res.changed) {
      this.emitter.emit('messages', this.store.list())
    }
    if (msg.sender_type === 'bot' && this.botStreamState.typing) {
      this.botStreamState = { typing: false, streamId: '', text: '' }
      this.emitter.emit('botStream', { ...this.botStreamState })
    }
    if (res.gap) {
      const gapEvent: GapEvent = { conv: this.publicId, from: res.gap.from, to: res.gap.to }
      this.emitter.emit('gap', gapEvent)
      void this.sync(res.gap.from).catch(() => {
        /* next reconnect will retry */
      })
    }
  }

  /** @internal */
  _handleAck(item: PendingMessage, serverMsg?: ImWireMessage): void {
    if (serverMsg && serverMsg.id > 0) {
      const res = this.store.ingestLive(serverMsg)
      if (res.isNew) {
        this.emitter.emit('message', serverMsg)
      }
      if (res.changed) {
        this.emitter.emit('messages', this.store.list())
      }
    } else if (item.seq) {
      this.store.advanceLastSeq(item.seq)
    }
    this.emitter.emit('ack', item)
    this.emitter.emit('pending', this.pending)
  }

  /** @internal */
  _handlePendingChanged(): void {
    this.emitter.emit('pending', this.pending)
  }

  /** @internal */
  _handleEdited(msg: ImWireMessage): void {
    if (this.store.replaceMessage(msg)) {
      this.emitter.emit('messages', this.store.list())
    }
    this.emitter.emit('edited', msg)
  }

  /** @internal */
  _handleReaction(ev: MessageReactionEvent): void {
    if (ev.message && ev.message.id > 0) {
      if (this.store.replaceMessage(ev.message)) {
        this.emitter.emit('messages', this.store.list())
      }
    } else if (ev.messageId > 0) {
      if (this.store.patchMessage(ev.messageId, { reactions: JSON.stringify(ev.reactions) })) {
        this.emitter.emit('messages', this.store.list())
      }
    }
    this.emitter.emit('reaction', ev)
  }

  /** @internal */
  _handleRecalled(msg: ImWireMessage): void {
    if (this.store.replaceMessage(msg)) {
      this.emitter.emit('messages', this.store.list())
    }
    this.emitter.emit('recalled', msg)
  }

  /** @internal */
  _handleFeedback(messageId: number, feedback: string): void {
    if (this.store.patchMessage(messageId, { feedback })) {
      this.emitter.emit('messages', this.store.list())
    }
    this.emitter.emit('feedback', { messageId, feedback })
  }

  /** @internal */
  _handleBotTyping(typing: boolean, streamId: string): void {
    this.botStreamState = {
      typing,
      streamId,
      text: typing ? this.botStreamState.text : '',
    }
    this.emitter.emit('botStream', { ...this.botStreamState })
  }

  /** @internal */
  _handleBotDelta(streamId: string, text: string, delta: string, offset?: number): void {
    let nextText: string
    if (text) {
      nextText = text
    } else if (this.botStreamState.streamId !== streamId) {
      nextText = delta
    } else if (typeof offset === 'number' && offset >= 0 && offset <= this.botStreamState.text.length) {
      nextText = this.botStreamState.text.slice(0, offset) + delta
    } else {
      nextText = this.botStreamState.text + delta
    }
    this.botStreamState = { typing: true, streamId, text: nextText }
    this.emitter.emit('botStream', { ...this.botStreamState })
  }

  /** @internal */
  _handleTyping(sender: string, typing: boolean, preview: string): void {
    this.peerTypingState = { sender, typing, preview }
    this.emitter.emit('typing', { ...this.peerTypingState })
  }

  /** @internal */
  _handleCall(ev: CallEvent): void {
    this.emitter.emit('call', ev)
  }

  /** @internal */
  _handleConversationUpdated(data: Record<string, unknown>): void {
    const agentRead = typeof data.agent_last_read_seq === 'number' ? data.agent_last_read_seq : undefined
    const visitorRead =
      typeof data.visitor_last_read_seq === 'number' ? data.visitor_last_read_seq : undefined
    this.setReadCursors(agentRead, visitorRead)
    const agentDelivered =
      typeof data.agent_last_delivered_seq === 'number' ? data.agent_last_delivered_seq : undefined
    const visitorDelivered =
      typeof data.visitor_last_delivered_seq === 'number' ? data.visitor_last_delivered_seq : undefined
    this.setDeliveryCursors(agentDelivered, visitorDelivered)
    this.emitter.emit('updated', data)
  }
}

export class ImClient {
  public readonly outbox: MessageOutbox
  private readonly opts: ImClientOptions
  private resolveUrlFn: ImClientOptions['resolveUrl']
  private readonly transport: RealtimeTransport
  private readonly emitter = new Emitter<ClientEvents>()
  private readonly conversations = new Map<string, ConversationHandle>()
  private readonly syncWaiters = new Map<string, PendingSyncWaiter>()

  private _state: ConnectionState = 'idle'
  private closed = false
  private connecting = false
  private reconnectAttempt = 0
  private hasConnectedOnce = false
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null
  private heartbeatTimer: ReturnType<typeof setInterval> | null = null
  private pongWatchdogTimer: ReturnType<typeof setTimeout> | null = null
  private heartbeatMs: number
  private readonly pongTimeoutMs: number
  private readonly reconnectBaseMs: number
  private readonly reconnectMaxMs: number
  private readonly randomFn: () => number
  private cleanupTransport: (() => void)[] = []
  private cleanupBrowser: (() => void)[] = []

  constructor(opts: ImClientOptions) {
    this.opts = opts
    this.resolveUrlFn = opts.resolveUrl
    this.transport = opts.transport ?? new AutoRealtimeTransport(opts.webSocketFactory)
    this.heartbeatMs = opts.heartbeatMs ?? 25_000
    this.pongTimeoutMs = opts.pongTimeoutMs ?? 15_000
    this.reconnectBaseMs = opts.reconnectBaseMs ?? 1_000
    this.reconnectMaxMs = opts.reconnectMaxMs ?? 30_000
    this.randomFn = opts.random ?? Math.random

    this.outbox = new MessageOutbox({
      ackTimeoutMs: opts.ackTimeoutMs ?? 5_000,
      maxRetries: opts.maxSendRetries ?? 3,
      dispatch: (item) =>
        this.transport.send({
          type: 'message.send',
          requestId: item.clientMsgId,
          conv: item.convPublicId,
          data: {
            conversation_public_id: item.convPublicId,
            client_msg_id: item.clientMsgId,
            msg_type: item.msgType,
            visibility: item.visibility,
            ...(item.replyToSeq !== undefined ? { reply_to_seq: item.replyToSeq } : {}),
            ...(item.mentionAgentIds && item.mentionAgentIds.length > 0
              ? { mention_agent_ids: item.mentionAgentIds }
              : {}),
            content: item.content,
          },
        }),
      onChange: (convPublicId) => {
        this.conversations.get(convPublicId)?._handlePendingChanged()
      },
    })

    this.cleanupTransport.push(
      this.transport.onFrame((frame) => this.handleFrame(frame)),
      this.transport.onClose(() => this.handleTransportClosed()),
    )

    if (opts.bindBrowserLifecycle !== false && typeof window !== 'undefined' && typeof document !== 'undefined') {
      const onOnline = () => {
        if (this.closed) return
        if (!this.transport.connected) {
          this.reconnectNow()
        } else {
          this.syncAllSubscribed()
        }
      }
      const onOffline = () => {
        if (!this.closed) this.setState('offline')
      }
      const onVisible = () => {
        if (this.closed || document.visibilityState !== 'visible') return
        if (!this.transport.connected) {
          this.reconnectNow()
        } else {
          this.syncAllSubscribed()
        }
      }
      window.addEventListener('online', onOnline)
      window.addEventListener('offline', onOffline)
      document.addEventListener('visibilitychange', onVisible)
      this.cleanupBrowser.push(() => {
        window.removeEventListener('online', onOnline)
        window.removeEventListener('offline', onOffline)
        document.removeEventListener('visibilitychange', onVisible)
      })
    }
  }

  get state(): ConnectionState {
    return this._state
  }

  on<K extends keyof ClientEvents>(event: K, fn: Listener<ClientEvents[K]>): () => void {
    return this.emitter.on(event, fn)
  }

  conversation(publicId: string): ConversationHandle {
    let handle = this.conversations.get(publicId)
    if (!handle) {
      const store = new ConversationStore(publicId, {
        storage: this.opts.storage,
        storagePrefix: this.opts.storagePrefix,
      })
      handle = new ConversationHandle(this, publicId, store)
      this.conversations.set(publicId, handle)
    }
    return handle
  }

  setUrlProvider(fn: ImClientOptions['resolveUrl']): void {
    this.resolveUrlFn = fn
  }

  async connect(): Promise<void> {
    if (this.closed) {
      this.closed = false
    }
    if (this.connecting || this.transport.connected) return
    this.clearReconnectTimer()
    this.connecting = true
    this.setState(this.hasConnectedOnce ? 'reconnecting' : 'connecting')

    let target: AuthUrlTarget = null
    try {
      target = await this.resolveUrlFn()
    } catch {
      this.connecting = false
      if (!this.closed) this.scheduleReconnect()
      return
    }
    if (this.closed || !target) {
      this.connecting = false
      if (!this.closed && !target) this.setState('offline')
      return
    }

    try {
      await this.transport.connect(target)
    } catch {
      this.connecting = false
      if (!this.closed) this.scheduleReconnect()
      return
    }

    this.connecting = false
    if (this.closed) {
      this.transport.close(1000, 'closed during connect')
      return
    }

    const isReconnect = this.hasConnectedOnce
    this.hasConnectedOnce = true
    this.reconnectAttempt = 0
    this.setState('connected')
    this.startHeartbeat()

    // Resubscribe every active conversation and trigger gap-free sync on reconnect
    for (const handle of this.conversations.values()) {
      if (handle.isSubscribed) {
        this._sendSubscribe(handle.publicId)
        if (isReconnect || handle.lastSeq > 0) {
          void handle.sync().catch(() => {
            /* retry on next reconnect */
          })
        }
      }
    }

    // Flush queued / unacked outbox items idempotently
    this.outbox.flush()
  }

  reconnectNow(delayMs = 0): void {
    if (this.closed) return
    this.stopHeartbeat()
    this.clearReconnectTimer()
    this.transport.close(1000, 'client reconnect')
    this.reconnectAttempt = 0
    if (delayMs > 0) {
      this.setState('reconnecting')
      this.reconnectTimer = setTimeout(() => {
        this.reconnectTimer = null
        void this.connect()
      }, delayMs)
    } else {
      void this.connect()
    }
  }

  close(): void {
    if (this.closed) return
    this.closed = true
    this.connecting = false
    this.stopHeartbeat()
    this.clearReconnectTimer()
    this.outbox.clearAllTimers()
    this.rejectAllSyncWaiters(new Error('client closed'))
    this.transport.close(1000, 'client closed')
    for (const fn of this.cleanupTransport) fn()
    for (const fn of this.cleanupBrowser) fn()
    this.cleanupTransport = []
    this.cleanupBrowser = []
    this.setState('closed')
    this.emitter.clear()
  }

  syncAllSubscribed(): void {
    if (!this.transport.connected) return
    for (const handle of this.conversations.values()) {
      if (handle.isSubscribed) {
        void handle.sync().catch(() => {
          /* ignore */
        })
      }
    }
  }

  /** @internal */
  _sendSubscribe(convPublicId: string): void {
    this.transport.send({
      type: 'conversation.subscribe',
      conv: convPublicId,
      data: { conversation_public_id: convPublicId },
    })
  }

  /** @internal */
  _sendUnsubscribe(convPublicId: string): void {
    this.transport.send({
      type: 'conversation.unsubscribe',
      conv: convPublicId,
      data: { conversation_public_id: convPublicId },
    })
  }

  /** @internal */
  _sendTyping(convPublicId: string, typing: boolean, preview: string): void {
    this.transport.send({
      type: 'typing',
      conv: convPublicId,
      data: {
        conversation_public_id: convPublicId,
        typing,
        ...(preview ? { preview: preview.slice(0, 120) } : {}),
      },
    })
  }

  /** @internal */
  _sendDelivered(convPublicId: string, seq: number): void {
    this.transport.send({
      type: 'message.delivered',
      conv: convPublicId,
      data: {
        conversation_public_id: convPublicId,
        seq,
      },
    })
  }

  /** @internal */
  _sendCall(
    convPublicId: string,
    event: CallEventType,
    payload: {
      callId?: string
      media?: 'audio' | 'video'
      ccCallId?: string
      reason?: string
      signalType?: 'offer' | 'answer' | 'ice'
      sdp?: string
      candidate?: unknown
    },
  ): void {
    this.transport.send({
      type: `call.${event}`,
      conv: convPublicId,
      data: {
        conversation_public_id: convPublicId,
        ...(payload.callId ? { call_id: payload.callId } : {}),
        ...(payload.media ? { media: payload.media } : {}),
        ...(payload.ccCallId ? { cc_call_id: payload.ccCallId } : {}),
        ...(payload.reason ? { reason: payload.reason } : {}),
        ...(payload.signalType ? { signal_type: payload.signalType } : {}),
        ...(payload.sdp ? { sdp: payload.sdp } : {}),
        ...(payload.candidate !== undefined ? { candidate: payload.candidate } : {}),
      },
    })
  }

  /** @internal */
  _requestSync(convPublicId: string, afterSeq: number, limit = 100): Promise<SyncResponseData> {
    return new Promise<SyncResponseData>((resolve, reject) => {
      if (!this.transport.connected) {
        reject(new Error('not connected'))
        return
      }
      const reqId = `sync_${generateClientMsgId()}`
      const timer = setTimeout(() => {
        this.syncWaiters.delete(reqId)
        reject(new Error('sync timeout'))
      }, 10_000)

      this.syncWaiters.set(reqId, { resolve, reject, timer })
      const ok = this.transport.send({
        type: 'sync',
        requestId: reqId,
        conv: convPublicId,
        data: {
          conversation_public_id: convPublicId,
          after_seq: afterSeq,
          limit,
        },
      })
      if (!ok) {
        clearTimeout(timer)
        this.syncWaiters.delete(reqId)
        reject(new Error('failed to send sync'))
      }
    })
  }

  private setState(next: ConnectionState): void {
    if (this._state === next) return
    this._state = next
    this.emitter.emit('state', next)
  }

  private handleTransportClosed(): void {
    this.stopHeartbeat()
    this.rejectAllSyncWaiters(new Error('connection closed'))
    if (this.closed) return
    this.scheduleReconnect()
  }

  private scheduleReconnect(explicitDelayMs?: number): void {
    if (this.closed || this.reconnectTimer !== null) return
    this.setState('reconnecting')
    let delay: number
    if (explicitDelayMs !== undefined && explicitDelayMs >= 0) {
      delay = explicitDelayMs
    } else {
      // Exponential backoff with full jitter to prevent million-client reconnect storms.
      const ceiling = Math.min(this.reconnectMaxMs, this.reconnectBaseMs * 2 ** this.reconnectAttempt)
      this.reconnectAttempt = Math.min(this.reconnectAttempt + 1, 8)
      delay = Math.max(100, Math.floor(this.randomFn() * ceiling))
    }
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null
      void this.connect()
    }, delay)
  }

  private clearReconnectTimer(): void {
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer)
      this.reconnectTimer = null
    }
  }

  private startHeartbeat(): void {
    this.stopHeartbeat()
    if (this.heartbeatMs <= 0 || this.transport.managesHeartbeat) return
    this.heartbeatTimer = setInterval(() => {
      if (!this.transport.connected) return
      const ok = this.transport.send({ type: 'ping' })
      if (!ok) return
      if (this.pongWatchdogTimer === null && this.pongTimeoutMs > 0) {
        this.pongWatchdogTimer = setTimeout(() => {
          this.pongWatchdogTimer = null
          // Half-open TCP connection detected: close and reconnect cleanly.
          this.transport.close(4000, 'pong timeout')
          this.handleTransportClosed()
        }, this.pongTimeoutMs)
      }
    }, this.heartbeatMs)
  }

  private stopHeartbeat(): void {
    if (this.heartbeatTimer !== null) {
      clearInterval(this.heartbeatTimer)
      this.heartbeatTimer = null
    }
    if (this.pongWatchdogTimer !== null) {
      clearTimeout(this.pongWatchdogTimer)
      this.pongWatchdogTimer = null
    }
  }

  private clearPongWatchdog(): void {
    if (this.pongWatchdogTimer !== null) {
      clearTimeout(this.pongWatchdogTimer)
      this.pongWatchdogTimer = null
    }
  }

  private rejectAllSyncWaiters(err: Error): void {
    for (const waiter of this.syncWaiters.values()) {
      clearTimeout(waiter.timer)
      waiter.reject(err)
    }
    this.syncWaiters.clear()
  }

  private handleFrame(frame: InboundFrame): void {
    // Any inbound frame proves the TCP connection is alive.
    this.clearPongWatchdog()
    this.emitter.emit('frame', frame)

    const d = frame.data
    const convPid =
      frame.conv ||
      (typeof d.conversation_public_id === 'string' ? d.conversation_public_id : '') ||
      (typeof d.public_id === 'string' ? d.public_id : '')

    switch (frame.type) {
      case 'auth_ok': {
        const hb = typeof d.heartbeat_ms === 'number' && d.heartbeat_ms > 0 ? d.heartbeat_ms : this.heartbeatMs
        if (hb !== this.heartbeatMs) {
          this.heartbeatMs = hb
          this.startHeartbeat()
        }
        this.emitter.emit('auth_ok', {
          role: typeof d.role === 'string' ? d.role : 'visitor',
          protocolVersion: typeof d.protocol_version === 'number' ? d.protocol_version : frame.v,
          heartbeatMs: this.heartbeatMs,
        })
        break
      }

      case 'pong':
        break

      case 'subscribed': {
        if (convPid) {
          const handle = this.conversations.get(convPid)
          const serverLastSeq = typeof d.last_seq === 'number' ? d.last_seq : frame.seq ?? 0
          if (handle && serverLastSeq > handle.lastSeq && handle.store.isHydrated) {
            void handle.sync().catch(() => {
              /* ignore */
            })
          }
        }
        break
      }

      case 'sync.result': {
        if (frame.requestId) {
          const waiter = this.syncWaiters.get(frame.requestId)
          if (waiter) {
            clearTimeout(waiter.timer)
            this.syncWaiters.delete(frame.requestId)
            waiter.resolve(d as unknown as SyncResponseData)
          }
        }
        break
      }

      case 'message.ack': {
        const clientMsgId =
          (typeof d.client_msg_id === 'string' && d.client_msg_id) || frame.requestId || ''
        const seq = typeof d.seq === 'number' ? d.seq : frame.seq ?? 0
        const id = typeof d.id === 'number' ? d.id : undefined
        const acked = clientMsgId ? this.outbox.ack(clientMsgId, seq, id) : null
        const serverMsg =
          typeof d.message === 'object' && d.message !== null
            ? (d.message as ImWireMessage)
            : undefined
        const targetPid = convPid || acked?.convPublicId || ''
        if (acked && targetPid) {
          this.conversations.get(targetPid)?._handleAck(acked, serverMsg)
        }
        break
      }

      case 'message.new': {
        const msg = d.message as ImWireMessage | undefined
        if (msg && convPid) {
          this.conversations.get(convPid)?._handleLiveMessage(msg)
        }
        break
      }

      case 'message.edited': {
        const msg = d.message as ImWireMessage | undefined
        if (msg && convPid) {
          this.conversations.get(convPid)?._handleEdited(msg)
        }
        break
      }

      case 'message.reaction': {
        if (convPid) {
          const ev: MessageReactionEvent = {
            conversationPublicId: convPid,
            messageId: typeof d.message_id === 'number' ? d.message_id : 0,
            seq: typeof d.seq === 'number' ? d.seq : frame.seq ?? 0,
            emoji: typeof d.emoji === 'string' ? d.emoji : '',
            actor: typeof d.actor === 'string' ? d.actor : '',
            added: Boolean(d.added),
            reactions:
              typeof d.reactions === 'object' && d.reactions !== null
                ? (d.reactions as Record<string, string[]>)
                : {},
            message:
              typeof d.message === 'object' && d.message !== null
                ? (d.message as ImWireMessage)
                : undefined,
          }
          this.conversations.get(convPid)?._handleReaction(ev)
        }
        break
      }

      case 'message.delivered': {
        if (convPid) {
          const handle = this.conversations.get(convPid)
          const agentDel =
            typeof d.agent_last_delivered_seq === 'number' ? d.agent_last_delivered_seq : undefined
          const visitorDel =
            typeof d.visitor_last_delivered_seq === 'number' ? d.visitor_last_delivered_seq : undefined
          if (agentDel !== undefined || visitorDel !== undefined) {
            handle?.setDeliveryCursors(agentDel, visitorDel)
          } else {
            const receiver = typeof d.receiver === 'string' ? d.receiver : ''
            const seq = typeof d.seq === 'number' ? d.seq : frame.seq ?? 0
            if (receiver === 'agent') handle?.setDeliveryCursors(seq, undefined)
            if (receiver === 'visitor') handle?.setDeliveryCursors(undefined, seq)
          }
        }
        break
      }

      case 'message.recalled': {
        const msg = d.message as ImWireMessage | undefined
        if (msg && convPid) {
          this.conversations.get(convPid)?._handleRecalled(msg)
        }
        break
      }

      case 'message.feedback': {
        const mid = typeof d.message_id === 'number' ? d.message_id : 0
        const fb = typeof d.feedback === 'string' ? d.feedback : ''
        if (mid > 0 && convPid) {
          this.conversations.get(convPid)?._handleFeedback(mid, fb)
        }
        break
      }

      case 'bot.typing': {
        if (convPid) {
          this.conversations
            .get(convPid)
            ?._handleBotTyping(Boolean(d.typing), typeof d.stream_id === 'string' ? d.stream_id : '')
        }
        break
      }

      case 'message.delta': {
        if (convPid) {
          this.conversations
            .get(convPid)
            ?._handleBotDelta(
              typeof d.stream_id === 'string' ? d.stream_id : '',
              typeof d.text === 'string' ? d.text : '',
              typeof d.delta === 'string' ? d.delta : '',
              typeof d.offset === 'number' ? d.offset : undefined,
            )
        }
        break
      }

      case 'typing': {
        if (convPid) {
          this.conversations
            .get(convPid)
            ?._handleTyping(
              typeof d.sender === 'string' ? d.sender : '',
              Boolean(d.typing),
              typeof d.preview === 'string' ? d.preview : '',
            )
        }
        break
      }

      case 'conversation.read': {
        const reader = typeof d.reader === 'string' ? d.reader : ''
        const seq = typeof d.seq === 'number' ? d.seq : frame.seq ?? 0
        if (convPid && reader) {
          const handle = this.conversations.get(convPid)
          if (reader === 'agent') handle?.setReadCursors(seq, undefined)
          if (reader === 'visitor') handle?.setReadCursors(undefined, seq)
          this.emitter.emit('conversation.read', { conv: convPid, reader, seq })
        }
        break
      }

      case 'conversation.updated':
      case 'conversation.patch': {
        if (convPid) {
          this.conversations.get(convPid)?._handleConversationUpdated(d)
        }
        if (frame.type === 'conversation.patch') {
          this.emitter.emit('conversation.patch', d)
        }
        this.emitter.emit('conversation.updated', d)
        break
      }

      case 'queue.updated':
        this.emitter.emit('queue.updated', d)
        break

      case 'presence.updated':
        this.emitter.emit('presence.updated', d)
        break

      case 'agent.mention':
        this.emitter.emit('agent.mention', d as unknown as AgentMentionEvent)
        break

      case 'supervisor.metrics':
        this.emitter.emit('supervisor.metrics', d as unknown as SupervisorMetricsEvent)
        break

      case 'call.invite':
      case 'call.accept':
      case 'call.reject':
      case 'call.hangup':
      case 'call.signal': {
        const event = frame.type.slice(5) as CallEventType
        const ev: CallEvent = {
          ...(d as Record<string, unknown>),
          event,
          conversation_public_id: convPid,
          call_id: typeof d.call_id === 'string' ? d.call_id : '',
        }
        if (convPid) {
          this.conversations.get(convPid)?._handleCall(ev)
        }
        this.emitter.emit('call', ev)
        break
      }

      case 'server.resync': {
        const reason = typeof d.reason === 'string' ? d.reason : 'resync'
        this.emitter.emit('server.resync', { reason })
        // Server is about to close or asks us to resync; reconnect quickly with jitter and catch up.
        this.reconnectNow(Math.floor(this.randomFn() * 300))
        break
      }

      case 'server.reconnect': {
        const afterMs = typeof d.after_ms === 'number' && d.after_ms >= 0 ? d.after_ms : 200
        this.reconnectNow(afterMs)
        break
      }

      case 'error': {
        const message = typeof d.message === 'string' ? d.message : 'unknown error'
        if (frame.requestId) {
          const waiter = this.syncWaiters.get(frame.requestId)
          if (waiter) {
            clearTimeout(waiter.timer)
            this.syncWaiters.delete(frame.requestId)
            waiter.reject(new Error(message))
          } else {
            this.outbox.handleError(frame.requestId, message)
          }
        }
        this.emitter.emit('error', { requestId: frame.requestId, conv: convPid || undefined, message })
        break
      }
    }
  }
}

export function createClient(opts: ImClientOptions): ImClient {
  return new ImClient(opts)
}
