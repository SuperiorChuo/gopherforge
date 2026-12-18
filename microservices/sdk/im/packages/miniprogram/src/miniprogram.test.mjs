import assert from 'node:assert/strict'
import test from 'node:test'

import {
  createMiniProgramImClient,
  createMiniProgramStorage,
  createMiniProgramWebSocketFactory,
} from './index.ts'

function createFakeWx() {
  const kv = new Map()
  const sockets = []
  const appShowListeners = new Set()
  const netListeners = new Set()

  const wx = {
    connectSocket(opts) {
      const handlers = { open: null, message: null, close: null, error: null }
      const sent = []
      const task = {
        url: opts.url,
        header: opts.header,
        sent,
        send({ data, success }) {
          sent.push(data)
          success?.()
        },
        close({ code, reason } = {}) {
          queueMicrotask(() => handlers.close?.({ code: code ?? 1000, reason: reason ?? '' }))
        },
        onOpen(cb) {
          handlers.open = cb
        },
        onMessage(cb) {
          handlers.message = cb
        },
        onClose(cb) {
          handlers.close = cb
        },
        onError(cb) {
          handlers.error = cb
        },
        // Test helpers
        triggerOpen() {
          handlers.open?.({})
        },
        triggerMessage(payload) {
          handlers.message?.({ data: typeof payload === 'string' ? payload : JSON.stringify(payload) })
        },
        triggerClose(code = 1006, reason = 'dropped') {
          handlers.close?.({ code, reason })
        },
      }
      sockets.push(task)
      queueMicrotask(() => task.triggerOpen())
      return task
    },
    getStorageSync(key) {
      return kv.get(key) ?? ''
    },
    setStorageSync(key, value) {
      kv.set(key, value)
    },
    removeStorageSync(key) {
      kv.delete(key)
    },
    onAppShow(cb) {
      appShowListeners.add(cb)
    },
    offAppShow(cb) {
      appShowListeners.delete(cb)
    },
    onNetworkStatusChange(cb) {
      netListeners.add(cb)
    },
    offNetworkStatusChange(cb) {
      netListeners.delete(cb)
    },
  }

  return {
    wx,
    kv,
    sockets,
    triggerAppShow: () => {
      for (const fn of appShowListeners) fn({})
    },
    triggerNetwork: (isConnected) => {
      for (const fn of netListeners) fn({ isConnected })
    },
    listenerCounts: () => ({ appShow: appShowListeners.size, net: netListeners.size }),
  }
}

test('createMiniProgramWebSocketFactory + Storage adapt wx API cleanly', async () => {
  const { wx, sockets } = createFakeWx()
  const storage = createMiniProgramStorage(wx)
  storage.setItem('k1', 'v1')
  assert.equal(storage.getItem('k1'), 'v1')
  storage.removeItem('k1')
  assert.equal(storage.getItem('k1'), null)

  const factory = createMiniProgramWebSocketFactory(wx, { header: { 'X-App': 'mini' } })
  const sock = factory('wss://im.example.com/im/ws?v=2')
  assert.equal(sock.readyState, 0)

  let opened = false
  let received = null
  sock.onopen = () => {
    opened = true
  }
  sock.onmessage = (ev) => {
    received = ev.data
  }

  await new Promise((r) => setTimeout(r, 10))
  assert.equal(opened, true)
  assert.equal(sock.readyState, 1)
  assert.deepEqual(sockets[0].header, { 'X-App': 'mini' })

  sock.send('{"type":"ping"}')
  assert.deepEqual(sockets[0].sent, ['{"type":"ping"}'])

  sockets[0].triggerMessage('{"type":"pong"}')
  assert.equal(received, '{"type":"pong"}')

  sock.close(1000, 'bye')
  await new Promise((r) => setTimeout(r, 10))
  assert.equal(sock.readyState, 3)
})

test('createMiniProgramImClient handles embedded WS, storage persistence, onAppShow sync & network recovery', async () => {
  const env = createFakeWx()
  const { client, destroy } = createMiniProgramImClient({
    wx: env.wx,
    resolveUrl: () => 'wss://im.example.com/im/ws?ticket=mini1',
    heartbeatMs: 0,
    reconnectBaseMs: 50,
    reconnectMaxMs: 100,
    random: () => 0.1,
  })

  await client.connect()
  assert.equal(client.state, 'connected')
  assert.equal(env.sockets.length, 1)
  assert.ok(env.sockets[0].url.includes('v=2'))

  const conv = client.conversation('conv-mini-1')
  conv.subscribe()
  conv.seedMessages(
    [
      {
        id: 1,
        conversation_id: 10,
        sender_type: 'visitor',
        msg_type: 'text',
        content: '{"text":"hi from wechat"}',
        seq: 1,
        created_at: '2026-12-17T12:00:00Z',
      },
    ],
    1,
  )
  // Verify snapshot was persisted via wx.setStorageSync
  assert.ok(env.kv.has('gf_im_conv_conv-mini-1'))

  // Foreground resume (`wx.onAppShow`) triggers incremental sync(after_seq=1)
  env.triggerAppShow()
  const syncFrame = env.sockets[0].sent.map((s) => JSON.parse(s)).find((f) => f.type === 'sync')
  assert.ok(syncFrame, 'expected sync command on wx.onAppShow')
  assert.equal(syncFrame.data.after_seq, 1)

  // Drop socket and trigger network recovery (`wx.onNetworkStatusChange`)
  env.sockets[0].triggerClose(1006, 'network lost')
  await new Promise((r) => setTimeout(r, 10))
  env.triggerNetwork(true)
  await new Promise((r) => setTimeout(r, 25))
  assert.ok(env.sockets.length >= 2, 'expected reconnect socket after network recovery')

  destroy()
  assert.equal(client.state, 'closed')
  assert.deepEqual(env.listenerCounts(), { appShow: 0, net: 0 })
})

test('createMiniProgramImClient works natively with Centrifugo edge endpoint', async () => {
  const env = createFakeWx()
  const origConnect = env.wx.connectSocket.bind(env.wx)
  env.wx.connectSocket = (opts) => {
    const task = origConnect(opts)
    const origSend = task.send.bind(task)
    task.send = (sendOpts) => {
      origSend(sendOpts)
      const frame = JSON.parse(sendOpts.data)
      if (frame.connect) {
        queueMicrotask(() =>
          task.triggerMessage({ id: frame.id, connect: { client: 'mini-edge-1', ping: 25 } }),
        )
      }
    }
    return task
  }

  const { client, destroy } = createMiniProgramImClient({
    wx: env.wx,
    resolveUrl: () => ({
      transport: 'centrifugo',
      url: 'wss://edge.example.com/im/edge/connection/websocket',
      token: 'mini-edge-jwt',
      role: 'visitor',
    }),
    heartbeatMs: 0,
  })

  await client.connect()
  assert.equal(client.state, 'connected')
  const firstFrame = JSON.parse(env.sockets[0].sent[0])
  assert.equal(firstFrame.connect.token, 'mini-edge-jwt')

  destroy()
})
