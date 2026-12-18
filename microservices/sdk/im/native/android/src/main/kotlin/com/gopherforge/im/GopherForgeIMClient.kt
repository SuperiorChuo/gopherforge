package com.gopherforge.im

import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import org.json.JSONArray
import org.json.JSONObject
import java.io.IOException
import java.util.UUID
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.Executors
import java.util.concurrent.ScheduledFuture
import java.util.concurrent.TimeUnit
import kotlin.math.min
import kotlin.math.pow
import kotlin.random.Random

enum class IMConnectionState {
    IDLE, CONNECTING, CONNECTED, RECONNECTING, OFFLINE, CLOSED
}

data class IMWireMessage(
    val id: Long,
    val conversationId: Long,
    val clientMsgId: String?,
    val senderType: String,
    val senderId: Long?,
    val msgType: String,
    val visibility: String,
    val replyToSeq: Long?,
    val editedAt: String?,
    val reactions: String?,
    val content: String,
    val seq: Long,
    val createdAt: String,
)

interface GopherForgeIMListener {
    fun onStateChanged(state: IMConnectionState) {}
    fun onMessage(conversationPublicId: String, message: IMWireMessage) {}
    fun onEvent(type: String, conversationPublicId: String, data: JSONObject) {}
}

/**
 * Native Android/JVM Protocol v2 IM client backed by OkHttp WebSocket.
 *
 * Features:
 * - Single-use ticket handshake (`/api/v1/im/visitor/ws/ticket` or `/api/v1/im/ws/ticket`)
 * - Full-jitter exponential backoff reconnect & 25s heartbeat
 * - Per-conversation seq tracking, gap detection & automatic `sync(after_seq)`
 * - Idempotent `client_msg_id` outbox, `reply_to_seq`, `message.delivered`, WebRTC `call.*` signaling
 * - FCM device token registration (`POST /api/v1/im/push/devices`)
 */
class GopherForgeIMClient(
    private val apiBaseUrl: String,
    private val isAgent: Boolean = false,
    private val authTokenProvider: () -> String,
    private val httpClient: OkHttpClient = OkHttpClient.Builder()
        .pingInterval(25, TimeUnit.SECONDS)
        .build(),
) {
    private val jsonMediaType = "application/json; charset=utf-8".toMediaType()
    private val scheduler = Executors.newSingleThreadScheduledExecutor()
    private val subscribedConvs = ConcurrentHashMap.newKeySet<String>()
    private val lastSeqByConv = ConcurrentHashMap<String, Long>()
    private val pendingOutbox = CopyOnWriteArrayList<String>()

    @Volatile private var ws: WebSocket? = null
    @Volatile private var state: IMConnectionState = IMConnectionState.IDLE
    @Volatile private var closed = false
    @Volatile private var reconnectAttempt = 0
    @Volatile private var heartbeatFuture: ScheduledFuture<*>? = null

    var listener: GopherForgeIMListener? = null

    fun connect() {
        closed = false
        scheduler.execute { openConnection() }
    }

    fun close() {
        closed = true
        heartbeatFuture?.cancel(false)
        heartbeatFuture = null
        ws?.close(1000, "client close")
        ws = null
        transition(IMConnectionState.CLOSED)
        scheduler.shutdownNow()
    }

    fun subscribe(conversationPublicId: String, lastKnownSeq: Long = 0L) {
        subscribedConvs.add(conversationPublicId)
        lastSeqByConv.merge(conversationPublicId, lastKnownSeq, ::maxOf)
        sendFrame(
            JSONObject()
                .put("v", 2)
                .put("type", "conversation.subscribe")
                .put("conv", conversationPublicId)
                .put("data", JSONObject().put("conversation_public_id", conversationPublicId))
        )
    }

    fun sendText(
        conversationPublicId: String,
        text: String,
        clientMsgId: String = UUID.randomUUID().toString(),
        replyToSeq: Long? = null,
    ) {
        val data = JSONObject()
            .put("conversation_public_id", conversationPublicId)
            .put("client_msg_id", clientMsgId)
            .put("msg_type", "text")
            .put("visibility", "public")
            .put("content", JSONObject().put("text", text))
        if (replyToSeq != null && replyToSeq > 0) {
            data.put("reply_to_seq", replyToSeq)
        }
        val frame = JSONObject()
            .put("v", 2)
            .put("type", "message.send")
            .put("request_id", clientMsgId)
            .put("conv", conversationPublicId)
            .put("data", data)
        if (state == IMConnectionState.CONNECTED) {
            sendFrame(frame)
        } else {
            pendingOutbox.add(frame.toString())
        }
    }

    fun ackDelivered(conversationPublicId: String, seq: Long) {
        if (seq <= 0) return
        sendFrame(
            JSONObject()
                .put("v", 2)
                .put("type", "message.delivered")
                .put("conv", conversationPublicId)
                .put(
                    "data",
                    JSONObject()
                        .put("conversation_public_id", conversationPublicId)
                        .put("seq", seq)
                )
        )
    }

    fun requestSync(conversationPublicId: String, afterSeq: Long? = null, limit: Int = 100) {
        val cursor = afterSeq ?: (lastSeqByConv[conversationPublicId] ?: 0L)
        sendFrame(
            JSONObject()
                .put("v", 2)
                .put("type", "sync")
                .put("request_id", "sync_${UUID.randomUUID()}")
                .put("conv", conversationPublicId)
                .put(
                    "data",
                    JSONObject()
                        .put("conversation_public_id", conversationPublicId)
                        .put("after_seq", cursor)
                        .put("limit", limit)
                )
        )
    }

    fun sendCallSignal(
        event: String,
        conversationPublicId: String,
        callId: String,
        extra: JSONObject = JSONObject(),
    ) {
        extra.put("conversation_public_id", conversationPublicId)
        extra.put("call_id", callId)
        sendFrame(
            JSONObject()
                .put("v", 2)
                .put("type", "call.$event")
                .put("conv", conversationPublicId)
                .put("data", extra)
        )
    }

    /** Registers an FCM registration token with `POST /api/v1/im/push/devices`. */
    fun registerFCMDeviceToken(deviceToken: String, bundleId: String = "", onDone: ((Throwable?) -> Unit)? = null) {
        scheduler.execute {
            val base = apiBaseUrl.trimEnd('/')
            val body = JSONObject()
                .put("platform", "fcm")
                .put("device_token", deviceToken)
                .put("bundle_id", bundleId)
                .toString()
                .toRequestBody(jsonMediaType)
            val req = Request.Builder()
                .url("$base/api/v1/im/push/devices")
                .header("Authorization", "Bearer ${authTokenProvider()}")
                .post(body)
                .build()
            try {
                httpClient.newCall(req).execute().use { resp ->
                    if (!resp.isSuccessful) {
                        onDone?.invoke(IOException("registerFCMDeviceToken HTTP ${resp.code}"))
                    } else {
                        onDone?.invoke(null)
                    }
                }
            } catch (e: Throwable) {
                onDone?.invoke(e)
            }
        }
    }

    private fun openConnection() {
        if (closed) return
        transition(if (reconnectAttempt > 0) IMConnectionState.RECONNECTING else IMConnectionState.CONNECTING)
        val base = apiBaseUrl.trimEnd('/')
        val ticketPath = if (isAgent) "/api/v1/im/ws/ticket" else "/api/v1/im/visitor/ws/ticket"
        val ticketReq = Request.Builder()
            .url("$base$ticketPath")
            .header("Authorization", "Bearer ${authTokenProvider()}")
            .post("{}".toRequestBody(jsonMediaType))
            .build()

        val ticket: String? = try {
            httpClient.newCall(ticketReq).execute().use { resp ->
                if (!resp.isSuccessful) null
                else JSONObject(resp.body?.string().orEmpty()).optJSONObject("data")?.optString("ticket")
            }
        } catch (_: Throwable) {
            null
        }
        if (ticket.isNullOrBlank()) {
            scheduleReconnect()
            return
        }

        val wsBase = base.replaceFirst("^https://".toRegex(), "wss://")
            .replaceFirst("^http://".toRegex(), "ws://")
        val wsReq = Request.Builder()
            .url("$wsBase/im/ws?v=2&ticket=$ticket")
            .build()

        ws = httpClient.newWebSocket(wsReq, object : WebSocketListener() {
            override fun onOpen(webSocket: WebSocket, response: Response) {
                reconnectAttempt = 0
                transition(IMConnectionState.CONNECTED)
                startHeartbeat()
                for (conv in subscribedConvs) {
                    subscribe(conv)
                    requestSync(conv)
                }
                val queued = pendingOutbox.toList()
                pendingOutbox.clear()
                queued.forEach { webSocket.send(it) }
            }

            override fun onMessage(webSocket: WebSocket, text: String) {
                handleIncoming(text)
            }

            override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                webSocket.close(code, reason)
            }

            override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                handleDisconnect()
            }

            override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                handleDisconnect()
            }
        })
    }

    private fun handleIncoming(raw: String) {
        val frame = try {
            JSONObject(raw)
        } catch (_: Throwable) {
            return
        }
        val type = frame.optString("type")
        val data = frame.optJSONObject("data") ?: frame.optJSONObject("payload") ?: JSONObject()
        val conv = frame.optString("conv").ifEmpty { data.optString("conversation_public_id") }

        when (type) {
            "message.new" -> {
                val msgObj = data.optJSONObject("message") ?: return
                val msg = parseWireMessage(msgObj)
                val prevSeq = lastSeqByConv[conv] ?: 0L
                if (prevSeq > 0 && msg.seq > prevSeq + 1) {
                    requestSync(conv, afterSeq = prevSeq)
                }
                if (msg.seq > prevSeq) {
                    lastSeqByConv[conv] = msg.seq
                }
                ackDelivered(conv, msg.seq)
                listener?.onMessage(conv, msg)
            }

            "sync.result" -> {
                val arr: JSONArray = data.optJSONArray("messages") ?: return
                for (i in 0 until arr.length()) {
                    val msgObj = arr.optJSONObject(i) ?: continue
                    val msg = parseWireMessage(msgObj)
                    lastSeqByConv.merge(conv, msg.seq, ::maxOf)
                    listener?.onMessage(conv, msg)
                }
            }

            "server.reconnect", "server.resync" -> {
                val afterMs = data.optLong("after_ms", 250L).coerceAtLeast(100L)
                handleDisconnect(explicitDelayMs = afterMs)
            }

            else -> listener?.onEvent(type, conv, data)
        }
    }

    private fun parseWireMessage(o: JSONObject): IMWireMessage = IMWireMessage(
        id = o.optLong("id"),
        conversationId = o.optLong("conversation_id"),
        clientMsgId = o.optString("client_msg_id").ifEmpty { null },
        senderType = o.optString("sender_type"),
        senderId = if (o.has("sender_id") && !o.isNull("sender_id")) o.optLong("sender_id") else null,
        msgType = o.optString("msg_type", "text"),
        visibility = o.optString("visibility", "public"),
        replyToSeq = if (o.has("reply_to_seq") && !o.isNull("reply_to_seq")) o.optLong("reply_to_seq") else null,
        editedAt = o.optString("edited_at").ifEmpty { null },
        reactions = o.optString("reactions").ifEmpty { null },
        content = o.optString("content"),
        seq = o.optLong("seq"),
        createdAt = o.optString("created_at"),
    )

    private fun sendFrame(frame: JSONObject) {
        ws?.send(frame.toString())
    }

    private fun startHeartbeat() {
        heartbeatFuture?.cancel(false)
        heartbeatFuture = scheduler.scheduleAtFixedRate(
            { sendFrame(JSONObject().put("v", 2).put("type", "ping")) },
            25, 25, TimeUnit.SECONDS,
        )
    }

    private fun handleDisconnect(explicitDelayMs: Long? = null) {
        heartbeatFuture?.cancel(false)
        heartbeatFuture = null
        ws = null
        if (closed) return
        scheduleReconnect(explicitDelayMs)
    }

    private fun scheduleReconnect(explicitDelayMs: Long? = null) {
        if (closed) return
        transition(IMConnectionState.RECONNECTING)
        val delayMs = explicitDelayMs ?: run {
            val ceilingMs = min(30_000.0, 1000.0 * 2.0.pow(min(reconnectAttempt, 6))).toLong()
            reconnectAttempt++
            Random.nextLong(200L, maxOf(201L, ceilingMs))
        }
        scheduler.schedule({ openConnection() }, delayMs, TimeUnit.MILLISECONDS)
    }

    private fun transition(next: IMConnectionState) {
        if (state == next) return
        state = next
        listener?.onStateChanged(next)
    }
}
