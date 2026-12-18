import type { ImWireMessage, StorageLike } from './types.ts'

export type UpsertResult = {
  changed: boolean
  isNew: boolean
  gap?: { from: number; to: number }
}

type PersistedConvSnapshot = {
  lastSeq: number
  messages: ImWireMessage[]
}

const DEFAULT_PERSIST_LIMIT = 50

/**
 * Per-conversation seq-ordered, deduplicated message store.
 * - Deduplicates by both server `id` and `client_msg_id`
 * - Maintains strict ascending `seq` ordering
 * - Detects sequence gaps (`incoming.seq > lastSeq + 1`) to trigger `sync(after_seq)`
 * - Optionally persists a bounded recent snapshot in StorageLike (localStorage / custom)
 */
export class ConversationStore {
  private readonly storage?: StorageLike
  private readonly storageKey: string
  private readonly persistLimit: number

  private messages: ImWireMessage[] = []
  private byId = new Map<number, number>() // id -> index (rebuilt on sort)
  private byClientMsgId = new Map<string, number>() // client_msg_id -> id
  private _lastSeq = 0
  private hydrated = false

  constructor(
    convPublicId: string,
    opts?: { storage?: StorageLike; storagePrefix?: string; persistLimit?: number },
  ) {
    this.storage = opts?.storage
    this.storageKey = `${opts?.storagePrefix ?? 'gf_im_conv_'}${convPublicId}`
    this.persistLimit = opts?.persistLimit ?? DEFAULT_PERSIST_LIMIT
    this.restore()
  }

  get lastSeq(): number {
    return this._lastSeq
  }

  get isHydrated(): boolean {
    return this.hydrated
  }

  list(): ImWireMessage[] {
    return this.messages.slice()
  }

  /** Seeds initial history (e.g. from REST initial page or older page) without triggering gap alerts. */
  seed(list: ImWireMessage[], authoritativeLastSeq?: number): boolean {
    let changed = false
    for (const msg of list) {
      if (this.insertOrReplace(msg)) {
        changed = true
      }
    }
    if (authoritativeLastSeq !== undefined && authoritativeLastSeq > this._lastSeq) {
      this._lastSeq = authoritativeLastSeq
    }
    this.hydrated = true
    if (changed) {
      this.sortAndIndex()
      this.persist()
    }
    return changed
  }

  /**
   * Inserts a live pushed message (`message.new`) and checks whether `msg.seq > prevLastSeq + 1`
   * indicates missed frames requiring `sync(after_seq)`.
   */
  ingestLive(msg: ImWireMessage): UpsertResult {
    const prevLastSeq = this._lastSeq
    const hadBefore =
      (msg.id > 0 && this.byId.has(msg.id)) ||
      (!!msg.client_msg_id && this.byClientMsgId.has(msg.client_msg_id))

    const changed = this.insertOrReplace(msg)
    if (changed) {
      this.sortAndIndex()
      this.persist()
    }

    let gap: { from: number; to: number } | undefined
    if (prevLastSeq > 0 && msg.seq > prevLastSeq + 1) {
      gap = { from: prevLastSeq, to: msg.seq }
    }
    return { changed, isNew: !hadBefore, gap }
  }

  /** Applies a `sync.result` batch; never triggers recursive gap alerts. */
  applySync(list: ImWireMessage[], serverLastSeq?: number): number {
    let added = 0
    let changed = false
    for (const msg of list) {
      const existed = msg.id > 0 && this.byId.has(msg.id)
      if (this.insertOrReplace(msg)) {
        changed = true
        if (!existed) added += 1
      }
    }
    if (serverLastSeq !== undefined && serverLastSeq > this._lastSeq) {
      // Only advance _lastSeq to the highest seq actually received (if messages exist),
      // or serverLastSeq when no more messages remain.
      if (list.length === 0) {
        this._lastSeq = serverLastSeq
      }
    }
    this.hydrated = true
    if (changed) {
      this.sortAndIndex()
      this.persist()
    }
    return added
  }

  /** Patches an existing message (e.g. recalled or feedback update). */
  patchMessage(id: number, patch: Partial<ImWireMessage>): boolean {
    const idx = this.byId.get(id)
    if (idx === undefined) return false
    this.messages[idx] = { ...this.messages[idx], ...patch }
    this.persist()
    return true
  }

  /** Replaces an entire message by id (e.g. `message.recalled` payload). */
  replaceMessage(msg: ImWireMessage): boolean {
    const idx = this.byId.get(msg.id)
    if (idx === undefined) return false
    this.messages[idx] = msg
    this.persist()
    return true
  }

  advanceLastSeq(seq: number): void {
    if (seq > this._lastSeq) {
      this._lastSeq = seq
      this.persist()
    }
  }

  clear(): void {
    this.messages = []
    this.byId.clear()
    this.byClientMsgId.clear()
    this._lastSeq = 0
    this.hydrated = false
    try {
      this.storage?.removeItem(this.storageKey)
    } catch {
      /* ignore */
    }
  }

  private insertOrReplace(msg: ImWireMessage): boolean {
    if (!msg) return false
    let existingIdx: number | undefined
    if (msg.id > 0) {
      existingIdx = this.byId.get(msg.id)
    }
    if (existingIdx === undefined && msg.client_msg_id) {
      const knownId = this.byClientMsgId.get(msg.client_msg_id)
      if (knownId !== undefined) {
        existingIdx = this.byId.get(knownId)
      }
    }

    if (msg.seq > this._lastSeq) {
      this._lastSeq = msg.seq
    }

    if (existingIdx !== undefined) {
      const prev = this.messages[existingIdx]
      if (
        prev.seq === msg.seq &&
        prev.content === msg.content &&
        prev.msg_type === msg.msg_type &&
        prev.feedback === msg.feedback
      ) {
        return false
      }
      this.messages[existingIdx] = { ...prev, ...msg }
      return true
    }

    this.messages.push(msg)
    return true
  }

  private sortAndIndex(): void {
    this.messages.sort((a, b) => {
      if (a.seq !== b.seq) return a.seq - b.seq
      return a.id - b.id
    })
    this.byId.clear()
    this.byClientMsgId.clear()
    for (let i = 0; i < this.messages.length; i += 1) {
      const m = this.messages[i]
      if (m.id > 0) this.byId.set(m.id, i)
      if (m.client_msg_id && m.id > 0) this.byClientMsgId.set(m.client_msg_id, m.id)
    }
  }

  private restore(): void {
    if (!this.storage) return
    try {
      const raw = this.storage.getItem(this.storageKey)
      if (!raw) return
      const parsed = JSON.parse(raw) as Partial<PersistedConvSnapshot>
      if (Array.isArray(parsed.messages) && parsed.messages.length > 0) {
        this.seed(parsed.messages, typeof parsed.lastSeq === 'number' ? parsed.lastSeq : undefined)
      } else if (typeof parsed.lastSeq === 'number' && parsed.lastSeq > 0) {
        this._lastSeq = parsed.lastSeq
      }
    } catch {
      /* ignore corrupt cache */
    }
  }

  private persist(): void {
    if (!this.storage) return
    try {
      const tail =
        this.messages.length > this.persistLimit
          ? this.messages.slice(this.messages.length - this.persistLimit)
          : this.messages
      const snapshot: PersistedConvSnapshot = {
        lastSeq: this._lastSeq,
        messages: tail,
      }
      this.storage.setItem(this.storageKey, JSON.stringify(snapshot))
    } catch {
      /* ignore quota errors */
    }
  }
}
