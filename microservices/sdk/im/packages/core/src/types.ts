/**
 * @gopherforge/im-sdk-core types — Protocol v2 wire envelope, transport abstraction,
 * reliable outbox, and seq-ordered conversation store.
 */

export type ConnectionState =
  | 'idle'
  | 'connecting'
  | 'connected'
  | 'reconnecting'
  | 'offline'
  | 'closed'

export type ProtocolEnvelope<T = Record<string, unknown>> = {
  v: 2
  type: string
  id: string
  request_id?: string
  conv?: string
  seq?: number
  ts: number
  data?: T
}

export type InboundFrame = {
  v: 1 | 2
  type: string
  id?: string
  requestId?: string
  conv?: string
  seq?: number
  ts?: number
  data: Record<string, unknown>
}

export type OutboundCommand = {
  type: string
  requestId?: string
  conv?: string
  data?: Record<string, unknown>
}

export type ImWireMessage = {
  id: number
  conversation_id: number
  client_msg_id?: string
  sender_type: string
  sender_id?: number
  msg_type: string
  visibility?: 'public' | 'internal' | string
  feedback?: 'up' | 'down' | '' | string
  reply_to_seq?: number
  edited_at?: string
  reactions?: string | Record<string, string[]>
  content: string
  seq: number
  created_at: string
}

export type PendingMessageStatus = 'sending' | 'sent' | 'failed'

export type PendingMessage = {
  clientMsgId: string
  convPublicId: string
  msgType: string
  visibility: 'public' | 'internal'
  replyToSeq?: number
  mentionAgentIds?: number[]
  content: Record<string, unknown>
  status: PendingMessageStatus
  attempts: number
  createdAt: number
  seq?: number
  id?: number
  error?: string
}

export type SendMessageInput = {
  msgType?: string
  visibility?: 'public' | 'internal'
  replyToSeq?: number
  mentionAgentIds?: number[]
  content: Record<string, unknown>
  clientMsgId?: string
}

export type SyncResponseData = {
  conversation_public_id: string
  after_seq: number
  messages: ImWireMessage[]
  has_more: boolean
  last_seq: number
  status?: string
  agent_last_read_seq?: number
  visitor_last_read_seq?: number
  agent_last_delivered_seq?: number
  visitor_last_delivered_seq?: number
}

export type GapEvent = {
  conv: string
  from: number
  to: number
}

export type BotStreamState = {
  typing: boolean
  streamId: string
  text: string
}

export type PeerTypingState = {
  sender: 'visitor' | 'agent' | string
  typing: boolean
  preview: string
}

export type ReadCursorState = {
  agentLastReadSeq: number
  visitorLastReadSeq: number
}

export type DeliveryCursorState = {
  agentLastDeliveredSeq: number
  visitorLastDeliveredSeq: number
}

export type MessageReactionEvent = {
  conversationPublicId: string
  messageId: number
  seq: number
  emoji: string
  actor: string
  added: boolean
  reactions: Record<string, string[]>
  message?: ImWireMessage
}

export type AgentMentionEvent = {
  conversation_public_id: string
  message_id: number
  seq: number
  visibility: string
  from_agent_id: number
  mentioned_agent_ids: number[]
  preview: string
  created_at: string
}

export type SupervisorMetricsEvent = {
  tenant_id: number
  window_ms: number
  ts: number
  messages_in: number
  messages_out: number
  queue_events: number
  mentions: number
  quota_rejects: number
}

export type CallEventType = 'invite' | 'accept' | 'reject' | 'hangup' | 'signal'

export type CallEvent = {
  event: CallEventType
  conversation_public_id: string
  call_id: string
  media?: 'audio' | 'video' | string
  caller_role?: string
  caller_id?: number
  from_role?: string
  from_id?: number
  cc_call_id?: string
  reason?: string
  signal_type?: 'offer' | 'answer' | 'ice' | string
  sdp?: string
  candidate?: unknown
  ice_servers?: unknown[]
}

export type StorageLike = {
  getItem(key: string): string | null
  setItem(key: string, value: string): void
  removeItem(key: string): void
}

export type WebSocketLike = {
  readonly readyState: number
  send(data: string): void
  close(code?: number, reason?: string): void
  onopen: ((ev: unknown) => void) | null
  onmessage: ((ev: { data: unknown }) => void) | null
  onclose: ((ev: { code?: number; reason?: string }) => void) | null
  onerror: ((ev: unknown) => void) | null
}

export type WebSocketFactory = (url: string) => WebSocketLike

export type RealtimeEndpoint = {
  transport: 'embedded' | 'centrifugo'
  url: string
  token?: string
  role?: 'visitor' | 'agent'
}

export type AuthUrlTarget = string | RealtimeEndpoint | null

/**
 * Pluggable real-time transport boundary.
 * S/M tier uses BuiltinWebSocketTransport (/im/ws?v=2); L tier uses CentrifugoTransport
 * via AutoRealtimeTransport without changing ImClient, Outbox, ConversationStore, React Hooks, or Widget UI.
 */
export interface RealtimeTransport {
  readonly connected: boolean
  readonly managesHeartbeat?: boolean
  connect(target: string | RealtimeEndpoint): Promise<void>
  send(cmd: OutboundCommand): boolean
  close(code?: number, reason?: string): void
  onFrame(handler: (frame: InboundFrame) => void): () => void
  onClose(handler: (ev: { code?: number; reason?: string }) => void): () => void
}

export type AuthUrlProvider = () => Promise<AuthUrlTarget> | AuthUrlTarget

export type ImClientOptions = {
  /** Resolves the full WebSocket URL (typically fetching a 60s one-time ticket). */
  resolveUrl: AuthUrlProvider
  /** Optional custom transport (e.g. CentrifugoTransport or MockTransport in tests). */
  transport?: RealtimeTransport
  /** Optional WebSocket constructor override (e.g. Node/MiniProgram/tests). */
  webSocketFactory?: WebSocketFactory
  /** Optional storage for persisting per-conversation lastSeq/cache across reloads. */
  storage?: StorageLike
  storagePrefix?: string
  /** Heartbeat interval in ms (default 25_000). */
  heartbeatMs?: number
  /** Pong watchdog timeout in ms (default 15_000). */
  pongTimeoutMs?: number
  /** Base reconnect delay in ms (default 1_000). */
  reconnectBaseMs?: number
  /** Max reconnect delay in ms (default 30_000). */
  reconnectMaxMs?: number
  /** Ack timeout before automatic idempotent retry (default 5_000). */
  ackTimeoutMs?: number
  /** Max automatic send retries per message (default 3). */
  maxSendRetries?: number
  /** Optional custom random [0,1) generator for deterministic backoff tests. */
  random?: () => number
  /** Disable browser online/visibility listeners (useful in tests / non-DOM runtimes). */
  bindBrowserLifecycle?: boolean
}
