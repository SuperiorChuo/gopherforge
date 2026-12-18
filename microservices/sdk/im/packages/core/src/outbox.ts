import type { PendingMessage, SendMessageInput } from './types.ts'

export type OutboxOptions = {
  ackTimeoutMs?: number
  maxRetries?: number
  dispatch: (item: PendingMessage) => boolean
  onChange?: (convPublicId: string, item: PendingMessage) => void
}

const PERMANENT_ERROR_PATTERNS = [
  /forbidden/i,
  /not found/i,
  /bad payload/i,
  /限制发言/,
  /敏感词/,
  /invalid card/i,
  /card title is required/i,
]

export function isPermanentSendError(msg: string): boolean {
  return PERMANENT_ERROR_PATTERNS.some((re) => re.test(msg))
}

export function generateClientMsgId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID()
  }
  return `im_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 10)}`
}

/**
 * Reliable client-side Outbox:
 * - Immediately produces an optimistic `PendingMessage` (`status: 'sending'`)
 * - Retries automatically on ack timeout using the EXACT same `clientMsgId` (server idempotency)
 * - Flushes queued items in FIFO order upon reconnect
 * - Transitions to `failed` on permanent errors or retry exhaustion, supporting manual `retry()` / `discard()`
 */
export class MessageOutbox {
  private readonly ackTimeoutMs: number
  private readonly maxRetries: number
  private readonly dispatchFn: (item: PendingMessage) => boolean
  private readonly onChange?: (convPublicId: string, item: PendingMessage) => void

  private readonly items = new Map<string, PendingMessage>()
  private readonly timers = new Map<string, ReturnType<typeof setTimeout>>()

  constructor(opts: OutboxOptions) {
    this.ackTimeoutMs = Math.max(200, opts.ackTimeoutMs ?? 5000)
    this.maxRetries = Math.max(0, opts.maxRetries ?? 3)
    this.dispatchFn = opts.dispatch
    this.onChange = opts.onChange
  }

  enqueue(convPublicId: string, input: SendMessageInput): PendingMessage {
    const clientMsgId = input.clientMsgId?.trim() || generateClientMsgId()
    const existing = this.items.get(clientMsgId)
    if (existing) return { ...existing }

    const item: PendingMessage = {
      clientMsgId,
      convPublicId,
      msgType: input.msgType || 'text',
      visibility: input.visibility ?? 'public',
      ...(input.replyToSeq !== undefined ? { replyToSeq: input.replyToSeq } : {}),
      ...(input.mentionAgentIds && input.mentionAgentIds.length > 0
        ? { mentionAgentIds: input.mentionAgentIds.slice() }
        : {}),
      content: { ...input.content },
      status: 'sending',
      attempts: 0,
      createdAt: Date.now(),
    }
    this.items.set(clientMsgId, item)
    this.attemptSend(item)
    return { ...item }
  }

  list(convPublicId?: string): PendingMessage[] {
    const out: PendingMessage[] = []
    for (const item of this.items.values()) {
      if (convPublicId && item.convPublicId !== convPublicId) continue
      out.push({ ...item })
    }
    out.sort((a, b) => a.createdAt - b.createdAt)
    return out
  }

  get(clientMsgId: string): PendingMessage | undefined {
    const item = this.items.get(clientMsgId)
    return item ? { ...item } : undefined
  }

  /** Flushes all pending `sending` messages in FIFO order (called on WS reconnect). */
  flush(): void {
    const ordered = [...this.items.values()].sort((a, b) => a.createdAt - b.createdAt)
    for (const item of ordered) {
      if (item.status !== 'sending') continue
      this.clearTimer(item.clientMsgId)
      this.attemptSend(item)
    }
  }

  /** Marks a message acknowledged by server and removes it from active pending timers. */
  ack(clientMsgId: string, seq: number, id?: number): PendingMessage | null {
    const item = this.items.get(clientMsgId)
    if (!item) return null
    this.clearTimer(clientMsgId)
    item.status = 'sent'
    item.seq = seq
    if (id !== undefined) item.id = id
    item.error = undefined
    const snap = { ...item }
    this.items.delete(clientMsgId)
    this.onChange?.(snap.convPublicId, snap)
    return snap
  }

  /** Handles a server error frame tied to a request_id / clientMsgId. */
  handleError(clientMsgId: string, message: string): PendingMessage | null {
    const item = this.items.get(clientMsgId)
    if (!item) return null
    if (isPermanentSendError(message)) {
      this.clearTimer(clientMsgId)
      item.status = 'failed'
      item.error = message
      const snap = { ...item }
      this.onChange?.(snap.convPublicId, snap)
      return snap
    }
    // Transient error (e.g. rate limited / temporary DB error): keep retrying via timeout backoff
    item.error = message
    return { ...item }
  }

  /** Manually retries a failed message with the SAME clientMsgId. */
  retry(clientMsgId: string): PendingMessage | null {
    const item = this.items.get(clientMsgId)
    if (!item) return null
    this.clearTimer(clientMsgId)
    item.status = 'sending'
    item.attempts = 0
    item.error = undefined
    this.attemptSend(item)
    return { ...item }
  }

  /** Discards a failed/pending optimistic message from the outbox. */
  discard(clientMsgId: string): boolean {
    const item = this.items.get(clientMsgId)
    if (!item) return false
    this.clearTimer(clientMsgId)
    this.items.delete(clientMsgId)
    this.onChange?.(item.convPublicId, { ...item })
    return true
  }

  clearAllTimers(): void {
    for (const timer of this.timers.values()) {
      clearTimeout(timer)
    }
    this.timers.clear()
  }

  private attemptSend(item: PendingMessage): void {
    if (item.status !== 'sending') return
    const dispatched = this.dispatchFn(item)
    if (dispatched) {
      item.attempts += 1
      this.scheduleAckTimeout(item)
    }
    this.onChange?.(item.convPublicId, { ...item })
  }

  private scheduleAckTimeout(item: PendingMessage): void {
    this.clearTimer(item.clientMsgId)
    const delay = this.ackTimeoutMs * Math.min(2 ** Math.max(0, item.attempts - 1), 4)
    const timer = setTimeout(() => {
      this.timers.delete(item.clientMsgId)
      const current = this.items.get(item.clientMsgId)
      if (!current || current.status !== 'sending') return
      if (current.attempts > this.maxRetries) {
        current.status = 'failed'
        current.error = current.error || '发送超时，请重试'
        this.onChange?.(current.convPublicId, { ...current })
        return
      }
      this.attemptSend(current)
    }, delay)
    this.timers.set(item.clientMsgId, timer)
  }

  private clearTimer(clientMsgId: string): void {
    const timer = this.timers.get(clientMsgId)
    if (timer !== undefined) {
      clearTimeout(timer)
      this.timers.delete(clientMsgId)
    }
  }
}
