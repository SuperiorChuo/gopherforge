/**
 * @gopherforge/im-sdk-miniprogram — WeChat / Alipay / UniApp Mini-Program adapter.
 *
 * Bridges Mini-Program `wx.connectSocket`, `wx.getStorageSync/setStorageSync`,
 * `wx.onAppShow`, and `wx.onNetworkStatusChange` onto `@gopherforge/im-sdk-core`,
 * enabling both S/M embedded WebSocket (/im/ws?v=2) and L-tier Centrifugo edge
 * transports inside Mini-Program runtimes with zero browser DOM dependencies.
 */
import { createClient } from '../../core/src/index.ts'
import type {
  ImClient,
  ImClientOptions,
  StorageLike,
  WebSocketFactory,
  WebSocketLike,
} from '../../core/src/index.ts'

const WS_CONNECTING = 0
const WS_OPEN = 1
const WS_CLOSING = 2
const WS_CLOSED = 3

export type WxSocketTaskLike = {
  send(opts: {
    data: string
    success?: () => void
    fail?: (err: unknown) => void
  }): void
  close(opts?: { code?: number; reason?: string }): void
  onOpen(cb: (res?: unknown) => void): void
  onMessage(cb: (res: { data: unknown }) => void): void
  onClose(cb: (res?: { code?: number; reason?: string }) => void): void
  onError(cb: (err: unknown) => void): void
}

export type WxMiniProgramAPI = {
  connectSocket(opts: {
    url: string
    header?: Record<string, string>
    protocols?: string[]
  }): WxSocketTaskLike
  getStorageSync?: (key: string) => unknown
  setStorageSync?: (key: string, data: string) => void
  removeStorageSync?: (key: string) => void
  onAppShow?: (cb: (res?: unknown) => void) => void
  offAppShow?: (cb: (res?: unknown) => void) => void
  onNetworkStatusChange?: (cb: (res: { isConnected: boolean; networkType?: string }) => void) => void
  offNetworkStatusChange?: (cb: (res: { isConnected: boolean; networkType?: string }) => void) => void
}

export type MiniProgramSocketOptions = {
  header?: Record<string, string>
  protocols?: string[]
}

/**
 * Adapts `wx.connectSocket` (WeChat / Alipay / UniApp SocketTask) into a standard
 * `WebSocketFactory` consumable by both `BuiltinWebSocketTransport` and `CentrifugoTransport`.
 */
export function createMiniProgramWebSocketFactory(
  wxApi: Pick<WxMiniProgramAPI, 'connectSocket'>,
  socketOpts?: MiniProgramSocketOptions,
): WebSocketFactory {
  return (url: string): WebSocketLike => {
    let state = WS_CONNECTING
    const task = wxApi.connectSocket({
      url,
      ...(socketOpts?.header ? { header: socketOpts.header } : {}),
      ...(socketOpts?.protocols ? { protocols: socketOpts.protocols } : {}),
    })

    const wrapper: WebSocketLike = {
      get readyState() {
        return state
      },
      send(data: string) {
        if (state !== WS_OPEN) {
          throw new Error('MiniProgram socket is not open')
        }
        task.send({
          data,
          fail: (err) => {
            wrapper.onerror?.(err)
          },
        })
      },
      close(code?: number, reason?: string) {
        if (state === WS_CLOSED || state === WS_CLOSING) return
        state = WS_CLOSING
        try {
          task.close({
            ...(code !== undefined ? { code } : {}),
            ...(reason !== undefined ? { reason } : {}),
          })
        } catch {
          state = WS_CLOSED
        }
      },
      onopen: null,
      onmessage: null,
      onclose: null,
      onerror: null,
    }

    task.onOpen((ev) => {
      state = WS_OPEN
      wrapper.onopen?.(ev)
    })
    task.onMessage((res) => {
      wrapper.onmessage?.({ data: res?.data })
    })
    task.onError((err) => {
      wrapper.onerror?.(err)
    })
    task.onClose((res) => {
      state = WS_CLOSED
      wrapper.onclose?.({ code: res?.code, reason: res?.reason })
    })

    return wrapper
  }
}

/**
 * Adapts `wx.getStorageSync` / `setStorageSync` / `removeStorageSync` into `StorageLike`
 * for persisting per-conversation `lastSeq` and recent messages across Mini-Program relaunches.
 */
export function createMiniProgramStorage(
  wxApi: Pick<WxMiniProgramAPI, 'getStorageSync' | 'setStorageSync' | 'removeStorageSync'>,
): StorageLike | undefined {
  if (!wxApi.getStorageSync || !wxApi.setStorageSync || !wxApi.removeStorageSync) {
    return undefined
  }
  const getSync = wxApi.getStorageSync
  const setSync = wxApi.setStorageSync
  const removeSync = wxApi.removeStorageSync
  return {
    getItem(key: string): string | null {
      try {
        const val = getSync(key)
        return typeof val === 'string' && val.length > 0 ? val : null
      } catch {
        return null
      }
    },
    setItem(key: string, value: string): void {
      try {
        setSync(key, value)
      } catch {
        /* ignore quota errors */
      }
    },
    removeItem(key: string): void {
      try {
        removeSync(key)
      } catch {
        /* ignore */
      }
    },
  }
}

export type MiniProgramImClientOptions = Omit<
  ImClientOptions,
  'webSocketFactory' | 'bindBrowserLifecycle'
> & {
  wx: WxMiniProgramAPI
  socketOptions?: MiniProgramSocketOptions
  /** Automatically bind `wx.onAppShow` and `wx.onNetworkStatusChange` (default true). */
  bindMiniProgramLifecycle?: boolean
}

export type MiniProgramImClientHandle = {
  client: ImClient
  /** Closes the IM client and unregisters Mini-Program lifecycle listeners. */
  destroy: () => void
}

/**
 * Creates a fully configured IM client for WeChat / Alipay / UniApp Mini-Programs.
 * Works seamlessly with embedded WS (`/im/ws?v=2`), Centrifugo edge, reliable outbox,
 * offline storage, and foreground/network recovery.
 */
export function createMiniProgramImClient(
  opts: MiniProgramImClientOptions,
): MiniProgramImClientHandle {
  const { wx: wxApi, socketOptions, bindMiniProgramLifecycle = true, ...coreOpts } = opts

  const storage = coreOpts.storage ?? createMiniProgramStorage(wxApi)
  const webSocketFactory = createMiniProgramWebSocketFactory(wxApi, socketOptions)

  const client = createClient({
    ...coreOpts,
    webSocketFactory,
    storage,
    bindBrowserLifecycle: false,
  })

  const cleanups: (() => void)[] = []
  if (bindMiniProgramLifecycle) {
    if (typeof wxApi.onAppShow === 'function') {
      const handleAppShow = () => {
        if (client.state === 'closed') return
        if (client.state === 'connected') {
          client.syncAllSubscribed()
        } else {
          client.reconnectNow()
        }
      }
      wxApi.onAppShow(handleAppShow)
      cleanups.push(() => {
        wxApi.offAppShow?.(handleAppShow)
      })
    }
    if (typeof wxApi.onNetworkStatusChange === 'function') {
      const handleNet = (res: { isConnected: boolean }) => {
        if (client.state === 'closed') return
        if (res?.isConnected) {
          if (client.state === 'connected') {
            client.syncAllSubscribed()
          } else {
            client.reconnectNow()
          }
        }
      }
      wxApi.onNetworkStatusChange(handleNet)
      cleanups.push(() => {
        wxApi.offNetworkStatusChange?.(handleNet)
      })
    }
  }

  return {
    client,
    destroy: () => {
      for (const fn of cleanups) fn()
      cleanups.length = 0
      client.close()
    },
  }
}
