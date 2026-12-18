import Foundation

/// Connection lifecycle state mirroring @gopherforge/im-sdk-core.
public enum IMConnectionState: String, Sendable {
    case idle
    case connecting
    case connected
    case reconnecting
    case offline
    case closed
}

/// Wire message model matching im-service Protocol v2.
public struct IMWireMessage: Codable, Sendable {
    public let id: Int64
    public let conversationId: Int64
    public let clientMsgId: String?
    public let senderType: String
    public let senderId: Int64?
    public let msgType: String
    public let visibility: String?
    public let replyToSeq: Int64?
    public let editedAt: String?
    public let reactions: String?
    public let content: String
    public let seq: Int64
    public let createdAt: String

    enum CodingKeys: String, CodingKey {
        case id
        case conversationId = "conversation_id"
        case clientMsgId = "client_msg_id"
        case senderType = "sender_type"
        case senderId = "sender_id"
        case msgType = "msg_type"
        case visibility
        case replyToSeq = "reply_to_seq"
        case editedAt = "edited_at"
        case reactions
        case content
        case seq
        case createdAt = "created_at"
    }
}

public protocol GopherForgeIMDelegate: AnyObject {
    func imClient(_ client: GopherForgeIMClient, didChangeState state: IMConnectionState)
    func imClient(_ client: GopherForgeIMClient, didReceiveMessage message: IMWireMessage, conversationPublicId: String)
    func imClient(_ client: GopherForgeIMClient, didReceiveEvent type: String, conversationPublicId: String, data: [String: Any])
}

public extension GopherForgeIMDelegate {
    func imClient(_ client: GopherForgeIMClient, didChangeState state: IMConnectionState) {}
    func imClient(_ client: GopherForgeIMClient, didReceiveMessage message: IMWireMessage, conversationPublicId: String) {}
    func imClient(_ client: GopherForgeIMClient, didReceiveEvent type: String, conversationPublicId: String, data: [String: Any]) {}
}

/// Native iOS/macOS Protocol v2 IM client backed by `URLSessionWebSocketTask`.
///
/// Features:
/// - One-time WS ticket resolution (S/M embedded `/im/ws?v=2&ticket=...`)
/// - Full-jitter exponential backoff reconnect + 25s heartbeat ping
/// - Per-conversation seq tracking, gap detection & automatic `sync(after_seq)`
/// - Idempotent `client_msg_id` sending (with optional `reply_to_seq`), delivery receipts & WebRTC `call.*` signaling
/// - APNs offline device token registration (`POST /api/v1/im/push/devices`)
public final class GopherForgeIMClient {
    public weak var delegate: GopherForgeIMDelegate?

    private let apiBaseURL: URL
    private let authTokenProvider: () -> String
    private let isAgent: Bool
    private let session: URLSession
    private let queue = DispatchQueue(label: "com.gopherforge.im.client")

    private var socket: URLSessionWebSocketTask?
    private var state: IMConnectionState = .idle
    private var closed = false
    private var reconnectAttempt = 0
    private var subscribedConvs = Set<String>()
    private var lastSeqByConv = [String: Int64]()
    private var pendingOutbox = [[String: Any]]()
    private var heartbeatTimer: DispatchSourceTimer?

    public init(
        apiBaseURL: URL,
        isAgent: Bool = false,
        authTokenProvider: @escaping () -> String,
        session: URLSession = .shared
    ) {
        self.apiBaseURL = apiBaseURL
        self.isAgent = isAgent
        self.authTokenProvider = authTokenProvider
        self.session = session
    }

    public func connect() {
        queue.async { [weak self] in
            guard let self else { return }
            self.closed = false
            self.openConnection()
        }
    }

    public func close() {
        queue.async { [weak self] in
            guard let self else { return }
            self.closed = true
            self.stopHeartbeat()
            self.socket?.cancel(with: .normalClosure, reason: nil)
            self.socket = nil
            self.transition(to: .closed)
        }
    }

    public func subscribe(conversationPublicId: String, lastKnownSeq: Int64 = 0) {
        queue.async { [weak self] in
            guard let self else { return }
            self.subscribedConvs.insert(conversationPublicId)
            if lastKnownSeq > (self.lastSeqByConv[conversationPublicId] ?? 0) {
                self.lastSeqByConv[conversationPublicId] = lastKnownSeq
            }
            self.sendFrame([
                "v": 2,
                "type": "conversation.subscribe",
                "conv": conversationPublicId,
                "data": ["conversation_public_id": conversationPublicId],
            ])
        }
    }

    public func sendText(
        conversationPublicId: String,
        text: String,
        clientMsgId: String = UUID().uuidString,
        replyToSeq: Int64? = nil
    ) {
        queue.async { [weak self] in
            guard let self else { return }
            var data: [String: Any] = [
                "conversation_public_id": conversationPublicId,
                "client_msg_id": clientMsgId,
                "msg_type": "text",
                "visibility": "public",
                "content": ["text": text],
            ]
            if let replyToSeq {
                data["reply_to_seq"] = replyToSeq
            }
            let frame: [String: Any] = [
                "v": 2,
                "type": "message.send",
                "request_id": clientMsgId,
                "conv": conversationPublicId,
                "data": data,
            ]
            if self.state == .connected {
                self.sendFrame(frame)
            } else {
                self.pendingOutbox.append(frame)
            }
        }
    }

    public func ackDelivered(conversationPublicId: String, seq: Int64) {
        queue.async { [weak self] in
            guard let self, seq > 0 else { return }
            self.sendFrame([
                "v": 2,
                "type": "message.delivered",
                "conv": conversationPublicId,
                "data": ["conversation_public_id": conversationPublicId, "seq": seq],
            ])
        }
    }

    public func requestSync(conversationPublicId: String, afterSeq: Int64? = nil, limit: Int = 100) {
        queue.async { [weak self] in
            guard let self else { return }
            let cursor = afterSeq ?? (self.lastSeqByConv[conversationPublicId] ?? 0)
            self.sendFrame([
                "v": 2,
                "type": "sync",
                "request_id": "sync_\(UUID().uuidString)",
                "conv": conversationPublicId,
                "data": [
                    "conversation_public_id": conversationPublicId,
                    "after_seq": cursor,
                    "limit": limit,
                ],
            ])
        }
    }

    public func sendCallSignal(
        event: String,
        conversationPublicId: String,
        callId: String,
        extra: [String: Any] = [:]
    ) {
        queue.async { [weak self] in
            guard let self else { return }
            var data = extra
            data["conversation_public_id"] = conversationPublicId
            data["call_id"] = callId
            self.sendFrame([
                "v": 2,
                "type": "call.\(event)",
                "conv": conversationPublicId,
                "data": data,
            ])
        }
    }

    /// Registers an APNs device token with `POST /api/v1/im/push/devices`.
    public func registerAPNsDeviceToken(
        _ deviceTokenHex: String,
        bundleId: String = Bundle.main.bundleIdentifier ?? "",
        completion: ((Error?) -> Void)? = nil
    ) {
        let url = apiBaseURL.appendingPathComponent("api/v1/im/push/devices")
        var req = URLRequest(url: url)
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.setValue("Bearer \(authTokenProvider())", forHTTPHeaderField: "Authorization")
        let body: [String: Any] = [
            "platform": "apns",
            "device_token": deviceTokenHex,
            "bundle_id": bundleId,
        ]
        req.httpBody = try? JSONSerialization.data(withJSONObject: body)
        session.dataTask(with: req) { _, _, err in
            completion?(err)
        }.resume()
    }

    // MARK: - Internal Transport Lifecycle

    private func openConnection() {
        guard !closed else { return }
        transition(to: reconnectAttempt > 0 ? .reconnecting : .connecting)

        let ticketPath = isAgent ? "api/v1/im/ws/ticket" : "api/v1/im/visitor/ws/ticket"
        let ticketURL = apiBaseURL.appendingPathComponent(ticketPath)
        var req = URLRequest(url: ticketURL)
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.setValue("Bearer \(authTokenProvider())", forHTTPHeaderField: "Authorization")
        req.httpBody = Data("{}".utf8)

        session.dataTask(with: req) { [weak self] data, _, err in
            guard let self else { return }
            self.queue.async {
                guard !self.closed else { return }
                guard err == nil,
                      let data,
                      let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
                      let payload = obj["data"] as? [String: Any],
                      let ticket = payload["ticket"] as? String,
                      let wsURL = self.makeWebSocketURL(ticket: ticket)
                else {
                    self.scheduleReconnect()
                    return
                }
                let task = self.session.webSocketTask(with: wsURL)
                self.socket = task
                task.resume()
                self.reconnectAttempt = 0
                self.transition(to: .connected)
                self.startHeartbeat()
                for conv in self.subscribedConvs {
                    self.sendFrame([
                        "v": 2,
                        "type": "conversation.subscribe",
                        "conv": conv,
                        "data": ["conversation_public_id": conv],
                    ])
                    self.requestSync(conversationPublicId: conv)
                }
                let queued = self.pendingOutbox
                self.pendingOutbox.removeAll()
                for frame in queued {
                    self.sendFrame(frame)
                }
                self.receiveNext(on: task)
            }
        }.resume()
    }

    private func makeWebSocketURL(ticket: String) -> URL? {
        guard var comps = URLComponents(url: apiBaseURL, resolvingAgainstBaseURL: false) else {
            return nil
        }
        comps.scheme = (comps.scheme == "https") ? "wss" : "ws"
        comps.path = "/im/ws"
        comps.queryItems = [
            URLQueryItem(name: "v", value: "2"),
            URLQueryItem(name: "ticket", value: ticket),
        ]
        return comps.url
    }

    private func receiveNext(on task: URLSessionWebSocketTask) {
        task.receive { [weak self] result in
            guard let self else { return }
            self.queue.async {
                guard self.socket === task else { return }
                switch result {
                case .success(let message):
                    if case .string(let text) = message {
                        self.handleIncomingText(text)
                    }
                    self.receiveNext(on: task)
                case .failure:
                    self.handleDisconnect()
                }
            }
        }
    }

    private func handleIncomingText(_ text: String) {
        guard let raw = text.data(using: .utf8),
              let frame = try? JSONSerialization.jsonObject(with: raw) as? [String: Any],
              let type = frame["type"] as? String
        else { return }

        let data = (frame["data"] as? [String: Any]) ?? (frame["payload"] as? [String: Any]) ?? [:]
        let conv = (frame["conv"] as? String)
            ?? (data["conversation_public_id"] as? String)
            ?? ""

        if type == "message.new", let msgDict = data["message"],
           let msgBytes = try? JSONSerialization.data(withJSONObject: msgDict),
           let msg = try? JSONDecoder().decode(IMWireMessage.self, from: msgBytes)
        {
            let prevSeq = lastSeqByConv[conv] ?? 0
            if prevSeq > 0 && msg.seq > prevSeq + 1 {
                requestSync(conversationPublicId: conv, afterSeq: prevSeq)
            }
            if msg.seq > prevSeq {
                lastSeqByConv[conv] = msg.seq
            }
            ackDelivered(conversationPublicId: conv, seq: msg.seq)
            DispatchQueue.main.async { [weak self] in
                guard let self else { return }
                self.delegate?.imClient(self, didReceiveMessage: msg, conversationPublicId: conv)
            }
            return
        }

        if type == "sync.result", let list = data["messages"] as? [Any] {
            for item in list {
                if let msgBytes = try? JSONSerialization.data(withJSONObject: item),
                   let msg = try? JSONDecoder().decode(IMWireMessage.self, from: msgBytes)
                {
                    if msg.seq > (lastSeqByConv[conv] ?? 0) {
                        lastSeqByConv[conv] = msg.seq
                    }
                    DispatchQueue.main.async { [weak self] in
                        guard let self else { return }
                        self.delegate?.imClient(self, didReceiveMessage: msg, conversationPublicId: conv)
                    }
                }
            }
            return
        }

        if type == "server.reconnect" || type == "server.resync" {
            let afterMs = (data["after_ms"] as? Double) ?? 250
            handleDisconnect(explicitDelaySec: max(0.1, afterMs / 1000.0))
            return
        }

        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.delegate?.imClient(self, didReceiveEvent: type, conversationPublicId: conv, data: data)
        }
    }

    private func sendFrame(_ obj: [String: Any]) {
        guard let data = try? JSONSerialization.data(withJSONObject: obj),
              let text = String(data: data, encoding: .utf8)
        else { return }
        socket?.send(.string(text)) { _ in }
    }

    private func startHeartbeat() {
        stopHeartbeat()
        let timer = DispatchSource.makeTimerSource(queue: queue)
        timer.schedule(deadline: .now() + 25, repeating: 25)
        timer.setEventHandler { [weak self] in
            self?.sendFrame(["v": 2, "type": "ping"])
        }
        timer.resume()
        heartbeatTimer = timer
    }

    private func stopHeartbeat() {
        heartbeatTimer?.cancel()
        heartbeatTimer = nil
    }

    private func handleDisconnect(explicitDelaySec: TimeInterval? = nil) {
        stopHeartbeat()
        socket?.cancel(with: .goingAway, reason: nil)
        socket = nil
        guard !closed else { return }
        scheduleReconnect(explicitDelaySec: explicitDelaySec)
    }

    private func scheduleReconnect(explicitDelaySec: TimeInterval? = nil) {
        guard !closed else { return }
        transition(to: .reconnecting)
        let delay: TimeInterval
        if let explicitDelaySec {
            delay = explicitDelaySec
        } else {
            let ceiling = min(30.0, pow(2.0, Double(min(reconnectAttempt, 6))))
            reconnectAttempt += 1
            delay = max(0.2, Double.random(in: 0...ceiling))
        }
        queue.asyncAfter(deadline: .now() + delay) { [weak self] in
            self?.openConnection()
        }
    }

    private func transition(to next: IMConnectionState) {
        guard state != next else { return }
        state = next
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.delegate?.imClient(self, didChangeState: next)
        }
    }
}
