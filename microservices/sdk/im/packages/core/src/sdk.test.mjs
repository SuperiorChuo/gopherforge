import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  AutoRealtimeTransport,
  CentrifugoTransport,
  appendProtocolV2Query,
  createClient,
  decodeInboundFrame,
  encodeOutboundCommand,
} from './index.ts'

class MockTransport {
  connected = false
  sent = []
  connectUrls = []
  failNextConnect = false
  frameHandlers = new Set()
  closeHandlers = new Set()

  async connect(url) {
    this.connectUrls.push(url)
    if (this.failNextConnect) {
      this.failNextConnect = false
      throw new Error('simulated dial failure')
    }
    this.connected = true
  }

  send(cmd) {
    if (!this.connected) return false
    this.sent.push(cmd)
    return true
  }

  close() {
    this.connected = false
  }

  simulateDisconnect(code = 1006, reason = 'dropped') {
    this.connected = false
    for (const h of [...this.closeHandlers]) h({ code, reason })
  }

  emitFrame(frame) {
    for (const h of [...this.frameHandlers]) h(frame)
  }

  onFrame(h) {
    this.frameHandlers.add(h)
    return () => this.frameHandlers.delete(h)
  }

  onClose(h) {
    this.closeHandlers.add(h)
    return () => this.closeHandlers.delete(h)
  }
}

function makeMsg(seq, text, extra = {}) {
  return {
    id: 1000 + seq,
    conversation_id: 1,
    sender_type: 'agent',
    msg_type: 'text',
    visibility: 'public',
    content: JSON.stringify({ text }),
    seq,
    created_at: new Date().toISOString(),
    ...extra,
  }
}

test('protocol v2/v1 codec encodes v2 and decodes both v1 and v2 frames', () => {
  assert.equal(appendProtocolV2Query('wss://x.test/im/ws?ticket=abc'), 'wss://x.test/im/ws?ticket=abc&v=2')
  assert.equal(appendProtocolV2Query('wss://x.test/im/ws?v=2&ticket=abc'), 'wss://x.test/im/ws?v=2&ticket=abc')

  const wire = JSON.parse(
    encodeOutboundCommand({ type: 'sync', requestId: 'r1', conv: 'c1', data: { after_seq: 5 } }),
  )
  assert.deepEqual(wire, { v: 2, type: 'sync', request_id: 'r1', conv: 'c1', data: { after_seq: 5 } })

  const v1 = decodeInboundFrame(
    JSON.stringify({
      type: 'message.new',
      payload: { conversation_public_id: 'c1', message: { id: 1, seq: 9, content: '{}' } },
    }),
  )
  assert.equal(v1?.v, 1)
  assert.equal(v1?.conv, 'c1')
  assert.equal(v1?.seq, 9)

  const v2 = decodeInboundFrame(
    JSON.stringify({
      v: 2,
      type: 'message.new',
      id: 'evt_1',
      conv: 'c2',
      seq: 12,
      ts: 1700000000000,
      data: { message: { id: 2, seq: 12 } },
    }),
  )
  assert.equal(v2?.v, 2)
  assert.equal(v2?.id, 'evt_1')
  assert.equal(v2?.conv, 'c2')
  assert.equal(v2?.seq, 12)
})

test('outbox sends optimistically, retries on ack timeout with same client_msg_id, and reconciles without duplicates', async () => {
  const transport = new MockTransport()
  const client = createClient({
    resolveUrl: () => 'ws://im.test/im/ws?ticket=t1',
    transport,
    heartbeatMs: 0,
    ackTimeoutMs: 210,
    maxSendRetries: 1,
    bindBrowserLifecycle: false,
  })
  await client.connect()

  const conv = client.conversation('conv-1')
  conv.subscribe()

  const pending = conv.send({ content: { text: 'hello reliable' }, clientMsgId: 'cid-fixed' })
  assert.equal(pending.status, 'sending')
  assert.equal(conv.pending.length, 1)

  // First dispatch happens immediately
  const sends1 = transport.sent.filter((c) => c.type === 'message.send')
  assert.equal(sends1.length, 1)
  assert.equal(sends1[0].data.client_msg_id, 'cid-fixed')

  // Wait for ack timeout -> automatic idempotent retry with IDENTICAL client_msg_id
  await new Promise((r) => setTimeout(r, 270))
  const sends2 = transport.sent.filter((c) => c.type === 'message.send')
  assert.equal(sends2.length, 2)
  assert.equal(sends2[1].data.client_msg_id, 'cid-fixed')

  // Server finally sends ack + broadcast message.new (plus a duplicate message.new!)
  const serverMsg = makeMsg(1, 'hello reliable', { sender_type: 'visitor', client_msg_id: 'cid-fixed' })
  transport.emitFrame({
    v: 2,
    type: 'message.ack',
    requestId: 'cid-fixed',
    conv: 'conv-1',
    seq: 1,
    data: { client_msg_id: 'cid-fixed', seq: 1, id: serverMsg.id, message: serverMsg },
  })
  transport.emitFrame({
    v: 2,
    type: 'message.new',
    conv: 'conv-1',
    seq: 1,
    data: { conversation_public_id: 'conv-1', message: serverMsg },
  })
  transport.emitFrame({
    v: 2,
    type: 'message.new',
    conv: 'conv-1',
    seq: 1,
    data: { conversation_public_id: 'conv-1', message: serverMsg },
  })

  assert.equal(conv.pending.length, 0)
  assert.equal(conv.messages.length, 1)
  assert.equal(conv.lastSeq, 1)

  // Permanent error marks failed immediately; manual retry re-dispatches with same client_msg_id
  const p2 = conv.send({ content: { text: 'blocked' }, clientMsgId: 'cid-perm' })
  transport.emitFrame({
    v: 2,
    type: 'error',
    requestId: p2.clientMsgId,
    conv: 'conv-1',
    data: { message: '包含敏感词' },
  })
  assert.equal(conv.pending[0].status, 'failed')
  assert.match(conv.pending[0].error || '', /敏感词/)
  conv.retry('cid-perm')
  assert.equal(conv.pending[0].status, 'sending')
  const permSends = transport.sent.filter((c) => c.data?.client_msg_id === 'cid-perm')
  assert.equal(permSends.length, 2)

  client.close()
})

test('offline queued messages flush automatically in FIFO order when connection opens', async () => {
  const transport = new MockTransport()
  const client = createClient({
    resolveUrl: () => 'ws://im.test/im/ws?ticket=t1',
    transport,
    heartbeatMs: 0,
    ackTimeoutMs: 5000,
    bindBrowserLifecycle: false,
  })
  const conv = client.conversation('conv-offline')
  conv.send({ content: { text: 'first' }, clientMsgId: 'q1' })
  conv.send({ content: { text: 'second' }, clientMsgId: 'q2' })
  assert.equal(transport.sent.length, 0)

  await client.connect()
  const sentIds = transport.sent
    .filter((c) => c.type === 'message.send')
    .map((c) => c.data.client_msg_id)
  assert.deepEqual(sentIds, ['q1', 'q2'])
  client.close()
})

test('seq gap triggers automatic paginated sync(after_seq) and produces strictly ordered zero-duplicate list', async () => {
  const transport = new MockTransport()
  const client = createClient({
    resolveUrl: () => 'ws://im.test/im/ws?ticket=t1',
    transport,
    heartbeatMs: 0,
    bindBrowserLifecycle: false,
  })
  await client.connect()

  const conv = client.conversation('conv-gap')
  conv.subscribe()
  conv.seedMessages([makeMsg(1, 'm1')], 1)

  const gaps = []
  conv.on('gap', (g) => gaps.push(g))

  // Incoming seq=4 skips seq 2 and 3!
  transport.emitFrame({
    v: 2,
    type: 'message.new',
    conv: 'conv-gap',
    seq: 4,
    data: { conversation_public_id: 'conv-gap', message: makeMsg(4, 'm4') },
  })
  assert.equal(gaps.length, 1)
  assert.deepEqual(gaps[0], { conv: 'conv-gap', from: 1, to: 4 })

  // Respond to page 1 of sync(after_seq=1) with seq=2 + has_more=true
  const sync1 = transport.sent.find((c) => c.type === 'sync')
  assert.ok(sync1, 'expected automatic sync command on gap')
  assert.equal(sync1.data.after_seq, 1)
  transport.emitFrame({
    v: 2,
    type: 'sync.result',
    requestId: sync1.requestId,
    conv: 'conv-gap',
    seq: 4,
    data: {
      conversation_public_id: 'conv-gap',
      after_seq: 1,
      messages: [makeMsg(2, 'm2')],
      has_more: true,
      last_seq: 4,
    },
  })

  // Wait a microtask for page 2 sync(after_seq=2)
  await new Promise((r) => setTimeout(r, 10))
  const syncs = transport.sent.filter((c) => c.type === 'sync')
  assert.equal(syncs.length, 2)
  assert.equal(syncs[1].data.after_seq, 2)
  transport.emitFrame({
    v: 2,
    type: 'sync.result',
    requestId: syncs[1].requestId,
    conv: 'conv-gap',
    seq: 4,
    data: {
      conversation_public_id: 'conv-gap',
      after_seq: 2,
      messages: [makeMsg(3, 'm3'), makeMsg(4, 'm4')],
      has_more: false,
      last_seq: 4,
    },
  })

  await new Promise((r) => setTimeout(r, 10))
  assert.deepEqual(
    conv.messages.map((m) => m.seq),
    [1, 2, 3, 4],
  )
  client.close()
})

test('server.resync and disconnect trigger automatic reconnect + sync(after_seq) with zero message loss', async () => {
  const transport = new MockTransport()
  let ticketCounter = 0
  const client = createClient({
    resolveUrl: () => `ws://im.test/im/ws?ticket=t${++ticketCounter}`,
    transport,
    heartbeatMs: 0,
    reconnectBaseMs: 20,
    reconnectMaxMs: 50,
    random: () => 0.1,
    bindBrowserLifecycle: false,
  })
  await client.connect()

  const conv = client.conversation('conv-resync')
  conv.subscribe()
  conv.seedMessages([makeMsg(1, 'before-drop')], 1)

  const resyncEvents = []
  client.on('server.resync', (e) => resyncEvents.push(e))

  // Server tells slow consumer to resync -> SDK reconnects with fresh ticket & issues sync(after_seq=1)
  transport.emitFrame({
    v: 2,
    type: 'server.resync',
    data: { reason: 'slow_consumer' },
  })
  assert.equal(resyncEvents.length, 1)

  await new Promise((r) => setTimeout(r, 80))
  assert.ok(ticketCounter >= 2, `expected fresh ticket on reconnect, got ${ticketCounter}`)
  const syncCmd = transport.sent.find((c) => c.type === 'sync')
  assert.ok(syncCmd, 'expected sync after reconnect')
  assert.equal(syncCmd.data.after_seq, 1)

  transport.emitFrame({
    v: 2,
    type: 'sync.result',
    requestId: syncCmd.requestId,
    conv: 'conv-resync',
    seq: 3,
    data: {
      conversation_public_id: 'conv-resync',
      after_seq: 1,
      messages: [makeMsg(2, 'missed-1'), makeMsg(3, 'missed-2')],
      has_more: false,
      last_seq: 3,
    },
  })

  await new Promise((r) => setTimeout(r, 10))
  assert.deepEqual(
    conv.messages.map((m) => m.seq),
    [1, 2, 3],
  )
  client.close()
})

test('persistence restores cached messages and lastSeq across reloads', () => {
  const mem = new Map()
  const storage = {
    getItem: (k) => mem.get(k) ?? null,
    setItem: (k, v) => mem.set(k, v),
    removeItem: (k) => mem.delete(k),
  }

  const c1 = createClient({
    resolveUrl: () => null,
    storage,
    bindBrowserLifecycle: false,
  })
  const conv1 = c1.conversation('conv-persist')
  conv1.seedMessages([makeMsg(1, 'a'), makeMsg(2, 'b')], 2)
  c1.close()

  const c2 = createClient({
    resolveUrl: () => null,
    storage,
    bindBrowserLifecycle: false,
  })
  const conv2 = c2.conversation('conv-persist')
  assert.equal(conv2.lastSeq, 2)
  assert.deepEqual(
    conv2.messages.map((m) => m.seq),
    [1, 2],
  )
  c2.close()
})

test('message.delta offset+delta slim streaming and conversation.patch handling', async () => {
  const transport = new MockTransport()
  const client = createClient({
    resolveUrl: () => 'ws://im.test/im/ws?v=2',
    transport,
    heartbeatMs: 0,
    bindBrowserLifecycle: false,
  })
  await client.connect()

  const conv = client.conversation('conv-m2')
  conv.subscribe()

  const streamSnapshots = []
  conv.on('botStream', (st) => streamSnapshots.push(st))

  // UTF-16 emoji "😀" has length 2 in JS (matching Go utf16Len)
  transport.emitFrame({
    v: 2,
    type: 'message.delta',
    conv: 'conv-m2',
    data: { conversation_public_id: 'conv-m2', stream_id: 's1', offset: 0, delta: '你好😀' },
  })
  transport.emitFrame({
    v: 2,
    type: 'message.delta',
    conv: 'conv-m2',
    data: { conversation_public_id: 'conv-m2', stream_id: 's1', offset: 4, delta: '世界' },
  })
  // Idempotent replay of the second chunk at same offset does not duplicate text
  transport.emitFrame({
    v: 2,
    type: 'message.delta',
    conv: 'conv-m2',
    data: { conversation_public_id: 'conv-m2', stream_id: 's1', offset: 4, delta: '世界' },
  })
  assert.equal(streamSnapshots.at(-1).text, '你好😀世界')

  // conversation.patch emits both conversation.patch and conversation.updated + updates handle cursors
  const patches = []
  const updates = []
  client.on('conversation.patch', (p) => patches.push(p))
  client.on('conversation.updated', (u) => updates.push(u))
  transport.emitFrame({
    v: 2,
    type: 'conversation.patch',
    conv: 'conv-m2',
    seq: 7,
    data: {
      public_id: 'conv-m2',
      status: 'assigned',
      last_seq: 7,
      agent_last_read_seq: 6,
      visitor_last_read_seq: 7,
    },
  })
  assert.equal(patches.length, 1)
  assert.equal(updates.length, 1)
  assert.equal(conv.readCursor.agentLastReadSeq, 6)
  assert.equal(conv.readCursor.visitorLastReadSeq, 7)

  client.close()
})

class FakeCentrifugoSocket {
  constructor(url) {
    this.url = url
    this.readyState = 0
    this.sent = []
    this.onopen = null
    this.onmessage = null
    this.onclose = null
    this.onerror = null
    queueMicrotask(() => {
      this.readyState = 1
      this.onopen?.({})
    })
  }
  send(data) {
    this.sent.push(JSON.parse(data))
  }
  emitRaw(raw) {
    this.onmessage?.({ data: raw })
  }
  close(code = 1000, reason = '') {
    this.readyState = 3
    this.onclose?.({ code, reason })
  }
}

test('CentrifugoTransport handles v5/v6 JSON handshake, batched replies, edge ping, subscribe, RPC, and push', async () => {
  const sockets = []
  const transport = new CentrifugoTransport((url) => {
    const s = new FakeCentrifugoSocket(url)
    sockets.push(s)
    return s
  })
  const frames = []
  transport.onFrame((f) => frames.push(f))

  const connectPromise = transport.connect({
    transport: 'centrifugo',
    url: 'wss://edge.im.test/connection/websocket',
    token: 'cent-jwt-123',
    role: 'agent',
  })

  await new Promise((r) => setTimeout(r, 10))
  const sock = sockets[0]
  assert.equal(sock.sent.length, 1)
  assert.equal(sock.sent[0].connect.token, 'cent-jwt-123')

  // Server replies with connect + edge ping `{}` batched in one newline-delimited WS frame
  sock.emitRaw(
    JSON.stringify({ id: sock.sent[0].id, connect: { client: 'c1', ping: 25, pong: true } }) + '\n{}',
  )
  await connectPromise
  assert.equal(transport.connected, true)
  assert.equal(transport.managesHeartbeat, true)
  assert.deepEqual(sock.sent[1], {})
  assert.equal(frames[0].type, 'auth_ok')
  assert.equal(frames[0].data.transport, 'centrifugo')

  // Agent subscribes to conv-9 -> subscribes BOTH im:conv:conv-9 AND im:conv:conv-9:internal
  assert.equal(transport.send({ type: 'conversation.subscribe', conv: 'conv-9', requestId: 'sub1' }), true)
  const subMain = sock.sent[2]
  const subInt = sock.sent[3]
  assert.equal(subMain.subscribe.channel, 'im:conv:conv-9')
  assert.equal(subInt.subscribe.channel, 'im:conv:conv-9:internal')
  sock.emitRaw(JSON.stringify({ id: subMain.id, subscribe: {} }))
  assert.equal(frames.at(-1).type, 'subscribed')
  assert.equal(frames.at(-1).conv, 'conv-9')

  // RPC message.send -> message.ack
  assert.equal(
    transport.send({
      type: 'message.send',
      conv: 'conv-9',
      requestId: 'cid-1',
      data: { client_msg_id: 'cid-1', content: { text: 'hi edge' } },
    }),
    true,
  )
  const rpcSend = sock.sent[4]
  assert.equal(rpcSend.rpc.method, 'message.send')
  assert.equal(rpcSend.rpc.data.conversation_public_id, 'conv-9')
  sock.emitRaw(JSON.stringify({ id: rpcSend.id, rpc: { data: { client_msg_id: 'cid-1', seq: 12, id: 500 } } }))
  assert.equal(frames.at(-1).type, 'message.ack')
  assert.equal(frames.at(-1).requestId, 'cid-1')
  assert.equal(frames.at(-1).seq, 12)

  // Incoming Centrifugo push.pub with Protocol v2 envelope
  sock.emitRaw(
    JSON.stringify({
      push: {
        channel: 'im:conv:conv-9',
        pub: {
          data: {
            v: 2,
            type: 'message.new',
            id: 'evt_edge_1',
            conv: 'conv-9',
            seq: 13,
            ts: 1700000000000,
            data: { conversation_public_id: 'conv-9', message: makeMsg(13, 'from edge') },
          },
        },
      },
    }),
  )
  assert.equal(frames.at(-1).type, 'message.new')
  assert.equal(frames.at(-1).seq, 13)

  // Push disconnect with reconnect=true maps to server.reconnect
  sock.emitRaw(JSON.stringify({ push: { disconnect: { code: 3001, reason: 'shutdown', reconnect: true } } }))
  assert.equal(frames.at(-1).type, 'server.reconnect')

  transport.close()
})

test('AutoRealtimeTransport switches transparently between embedded WS and Centrifugo', async () => {
  const createdUrls = []
  const transport = new AutoRealtimeTransport((url) => {
    createdUrls.push(url)
    const sock = new FakeCentrifugoSocket(url)
    const origSend = sock.send.bind(sock)
    sock.send = (data) => {
      origSend(data)
      const parsed = JSON.parse(data)
      if (parsed.connect) {
        queueMicrotask(() => sock.emitRaw(JSON.stringify({ id: parsed.id, connect: { client: 'auto1', ping: 25 } })))
      }
    }
    return sock
  })

  await transport.connect('ws://im.test/im/ws?ticket=t1')
  assert.equal(transport.managesHeartbeat, false)
  assert.ok(createdUrls[0].includes('v=2'))

  await transport.connect({
    transport: 'centrifugo',
    url: 'wss://edge.im.test/connection/websocket',
    token: 'jwt-auto',
    role: 'visitor',
  })
  assert.equal(transport.managesHeartbeat, true)
  assert.equal(createdUrls[1], 'wss://edge.im.test/connection/websocket')

  transport.close()
})

test('M5 rich messaging: replyToSeq, mentionAgentIds, edited, reaction, delivered, mention, supervisor.metrics', async () => {
  const transport = new MockTransport()
  const client = createClient({
    resolveUrl: () => 'ws://im.test/im/ws?v=2',
    transport,
    heartbeatMs: 0,
    bindBrowserLifecycle: false,
  })
  try {
    await client.connect()

    const conv = client.conversation('conv-m5')
    conv.subscribe()
    const seedMsg = makeMsg(1, 'hello')
    conv.seedMessages([seedMsg], 1)

    // Send with quote/reply and @mention
    conv.send({
      content: { text: '@agent2 check this' },
      replyToSeq: 1,
      mentionAgentIds: [202],
    })
    const sendCmd = transport.sent.find((c) => c.type === 'message.send')
    assert.equal(sendCmd.data.reply_to_seq, 1)
    assert.deepEqual(sendCmd.data.mention_agent_ids, [202])

    // Receive edited frame -> store updates in place & emits 'edited'
    const editedEvents = []
    conv.on('edited', (m) => editedEvents.push(m))
    transport.emitFrame({
      v: 2,
      type: 'message.edited',
      conv: 'conv-m5',
      seq: 1,
      data: {
        conversation_public_id: 'conv-m5',
        message: { ...makeMsg(1, 'hello edited'), edited_at: '2026-12-17T12:00:00Z' },
      },
    })
    assert.equal(editedEvents.length, 1)
    assert.ok(conv.messages[0].content.includes('hello edited'))
    assert.equal(conv.messages[0].edited_at, '2026-12-17T12:00:00Z')

    // Receive reaction frame -> updates reactions & emits 'reaction'
    const reactionEvents = []
    conv.on('reaction', (ev) => reactionEvents.push(ev))
    transport.emitFrame({
      v: 2,
      type: 'message.reaction',
      conv: 'conv-m5',
      seq: 1,
      data: {
        conversation_public_id: 'conv-m5',
        message_id: seedMsg.id,
        seq: 1,
        emoji: '👍',
        actor: 'agent:10',
        added: true,
        reactions: { '👍': ['agent:10'] },
      },
    })
    assert.equal(reactionEvents.length, 1)
    assert.equal(reactionEvents[0].emoji, '👍')
    assert.ok(String(conv.messages[0].reactions).includes('agent:10'))

    // Client ackDelivered -> sends message.delivered; inbound updates cursor
    const deliveryEvents = []
    conv.on('delivered', (d) => deliveryEvents.push(d))
    conv.ackDelivered(1)
    const delCmd = transport.sent.find((c) => c.type === 'message.delivered')
    assert.ok(delCmd)
    assert.equal(delCmd.data.seq, 1)
    transport.emitFrame({
      v: 2,
      type: 'message.delivered',
      conv: 'conv-m5',
      seq: 1,
      data: {
        conversation_public_id: 'conv-m5',
        receiver: 'visitor',
        seq: 1,
        visitor_last_delivered_seq: 1,
      },
    })
    assert.equal(conv.deliveryCursor.visitorLastDeliveredSeq, 1)
    assert.equal(deliveryEvents.length, 1)

    // Client-level agent.mention and supervisor.metrics
    const mentions = []
    const supMetrics = []
    client.on('agent.mention', (m) => mentions.push(m))
    client.on('supervisor.metrics', (s) => supMetrics.push(s))

    transport.emitFrame({
      v: 2,
      type: 'agent.mention',
      data: {
        conversation_public_id: 'conv-m5',
        message_id: 2,
        seq: 2,
        visibility: 'internal',
        from_agent_id: 101,
        mentioned_agent_ids: [202],
        preview: '@agent2 check this',
        created_at: '2026-12-17T12:00:01Z',
      },
    })
    transport.emitFrame({
      v: 2,
      type: 'supervisor.metrics',
      data: {
        tenant_id: 1,
        window_ms: 1000,
        ts: Date.now(),
        messages_in: 42,
        messages_out: 39,
        queue_events: 5,
        mentions: 2,
        quota_rejects: 0,
      },
    })
    assert.equal(mentions.length, 1)
    assert.deepEqual(mentions[0].mentioned_agent_ids, [202])
    assert.equal(supMetrics.length, 1)
    assert.equal(supMetrics[0].messages_in, 42)
  } finally {
    client.close()
  }
})
