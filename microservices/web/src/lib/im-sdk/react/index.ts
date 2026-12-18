import { useCallback, useEffect, useMemo, useState } from 'react'
import {
  createClient,
  type BotStreamState,
  type ConnectionState,
  type ConversationHandle,
  type ImClient,
  type ImClientOptions,
  type ImWireMessage,
  type PeerTypingState,
  type PendingMessage,
  type ReadCursorState,
  type SendMessageInput,
} from '@gopherforge/im-sdk-core'

export type UseImClientOptions = Omit<ImClientOptions, 'resolveUrl'> & {
  resolveUrl: ImClientOptions['resolveUrl']
  enabled?: boolean
}

const EMPTY_BOT_STREAM: BotStreamState = { typing: false, streamId: '', text: '' }
const EMPTY_TYPING: PeerTypingState = { sender: '', typing: false, preview: '' }
const EMPTY_READ: ReadCursorState = { agentLastReadSeq: 0, visitorLastReadSeq: 0 }

/**
 * Manages a singleton ImClient connection tied to component lifecycle.
 * Uses a ref for `resolveUrl` so token/ticket fetcher updates never tear down an open socket.
 */
export function useImClient(options: UseImClientOptions): {
  client: ImClient | null
  state: ConnectionState
  reconnect: () => void
} {
  const {
    enabled = true,
    resolveUrl,
    heartbeatMs,
    pongTimeoutMs,
    reconnectBaseMs,
    reconnectMaxMs,
    ackTimeoutMs,
    maxSendRetries,
    storage,
    storagePrefix,
    bindBrowserLifecycle,
  } = options

  const client = useMemo<ImClient | null>(() => {
    if (!enabled) return null
    return createClient({
      resolveUrl: () => null,
      heartbeatMs,
      pongTimeoutMs,
      reconnectBaseMs,
      reconnectMaxMs,
      ackTimeoutMs,
      maxSendRetries,
      storage,
      storagePrefix,
      bindBrowserLifecycle,
    })
  }, [
    enabled,
    heartbeatMs,
    pongTimeoutMs,
    reconnectBaseMs,
    reconnectMaxMs,
    ackTimeoutMs,
    maxSendRetries,
    storage,
    storagePrefix,
    bindBrowserLifecycle,
  ])

  const [state, setState] = useState<ConnectionState>('idle')

  useEffect(() => {
    if (!client) return
    client.setUrlProvider(resolveUrl)
  }, [client, resolveUrl])

  useEffect(() => {
    if (!client) return
    const offState = client.on('state', (next) => setState(next))
    void client.connect()
    return () => {
      offState()
      client.close()
    }
  }, [client])

  const reconnect = useCallback(() => {
    client?.reconnectNow()
  }, [client])

  return {
    client,
    state: client ? state : 'idle',
    reconnect,
  }
}

type ConvSnapshot = {
  publicId: string
  messages: ImWireMessage[]
  pending: PendingMessage[]
  botStream: BotStreamState
  peerTyping: PeerTypingState
  readCursor: ReadCursorState
}

/**
 * Subscribes to a single IM conversation on an existing ImClient with gap-free seq sync,
 * outbox pending state, bot streaming, typing indicators, and read cursors.
 */
export function useImConversation(client: ImClient | null, publicId: string | null) {
  const handle = useMemo<ConversationHandle | null>(() => {
    if (!client || !publicId) return null
    return client.conversation(publicId)
  }, [client, publicId])

  const [snapshot, setSnapshot] = useState<ConvSnapshot | null>(null)

  useEffect(() => {
    if (!handle) return
    const pid = handle.publicId
    const baseSnapshot = (): ConvSnapshot => ({
      publicId: pid,
      messages: handle.messages,
      pending: handle.pending,
      botStream: EMPTY_BOT_STREAM,
      peerTyping: EMPTY_TYPING,
      readCursor: handle.readCursor,
    })

    const offs = [
      handle.on('messages', (list) =>
        setSnapshot((prev) => ({ ...(prev?.publicId === pid ? prev : baseSnapshot()), messages: list })),
      ),
      handle.on('pending', (list) =>
        setSnapshot((prev) => ({ ...(prev?.publicId === pid ? prev : baseSnapshot()), pending: list })),
      ),
      handle.on('botStream', (st) =>
        setSnapshot((prev) => ({ ...(prev?.publicId === pid ? prev : baseSnapshot()), botStream: st })),
      ),
      handle.on('typing', (st) =>
        setSnapshot((prev) => ({ ...(prev?.publicId === pid ? prev : baseSnapshot()), peerTyping: st })),
      ),
      handle.on('read', (rc) =>
        setSnapshot((prev) => ({ ...(prev?.publicId === pid ? prev : baseSnapshot()), readCursor: rc })),
      ),
    ]
    handle.subscribe()

    return () => {
      for (const off of offs) off()
      handle.unsubscribe()
    }
  }, [handle])

  const activeSnap = handle && snapshot?.publicId === handle.publicId ? snapshot : null

  const send = useCallback(
    (input: SendMessageInput) => handle?.send(input) ?? null,
    [handle],
  )

  const retry = useCallback(
    (clientMsgId: string) => handle?.retry(clientMsgId) ?? null,
    [handle],
  )

  const discard = useCallback(
    (clientMsgId: string) => handle?.discard(clientMsgId) ?? false,
    [handle],
  )

  const sendTyping = useCallback(
    (typing: boolean, preview = '') => {
      handle?.typing(typing, preview)
    },
    [handle],
  )

  const sync = useCallback(
    () => handle?.sync() ?? Promise.resolve({ added: 0, lastSeq: 0 }),
    [handle],
  )

  return {
    handle,
    messages: activeSnap?.messages ?? handle?.messages ?? [],
    pending: activeSnap?.pending ?? handle?.pending ?? [],
    botStream: activeSnap?.botStream ?? EMPTY_BOT_STREAM,
    peerTyping: activeSnap?.peerTyping ?? EMPTY_TYPING,
    readCursor: activeSnap?.readCursor ?? handle?.readCursor ?? EMPTY_READ,
    send,
    retry,
    discard,
    sendTyping,
    sync,
  }
}
