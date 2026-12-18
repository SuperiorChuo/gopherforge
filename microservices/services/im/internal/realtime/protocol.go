// Package realtime defines the versioned IM real-time WebSocket protocol (v1/v2),
// wire envelope transcoding, and Prometheus observability collectors.
package realtime

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	ProtocolV1 = 1
	ProtocolV2 = 2
)

// Canonical event & command types shared across v1/v2 and SDK clients.
const (
	TypeAuthOK                  = "auth_ok"
	TypePing                    = "ping"
	TypePong                    = "pong"
	TypeConversationSubscribe   = "conversation.subscribe"
	TypeConversationUnsubscribe = "conversation.unsubscribe"
	TypeSubscribed              = "subscribed"
	TypeUnsubscribed            = "unsubscribed"
	TypeSync                    = "sync"
	TypeSyncResult              = "sync.result"
	TypeMessageSend             = "message.send"
	TypeMessageAck              = "message.ack"
	TypeMessageNew              = "message.new"
	TypeMessageEdited           = "message.edited"
	TypeMessageReaction         = "message.reaction"
	TypeMessageDelivered        = "message.delivered"
	TypeMessageRecalled         = "message.recalled"
	TypeMessageFeedback         = "message.feedback"
	TypeMessageDelta            = "message.delta"
	TypeAgentMention            = "agent.mention"
	TypeSupervisorMetrics       = "supervisor.metrics"
	TypeCallInvite              = "call.invite"
	TypeCallAccept              = "call.accept"
	TypeCallReject              = "call.reject"
	TypeCallHangup              = "call.hangup"
	TypeCallSignal              = "call.signal"
	TypeBotTyping               = "bot.typing"
	TypeTyping                  = "typing"
	TypeConversationUpdated     = "conversation.updated"
	TypeConversationPatch       = "conversation.patch"
	TypeConversationRead        = "conversation.read"
	TypeQueueUpdated            = "queue.updated"
	TypePresenceUpdated         = "presence.updated"
	TypeServerResync            = "server.resync"
	TypeServerReconnect         = "server.reconnect"
	TypeError                   = "error"
)

// Envelope is the protocol v2 wire format for all server-to-client events.
type Envelope struct {
	V         int    `json:"v"`
	Type      string `json:"type"`
	ID        string `json:"id"`
	RequestID string `json:"request_id,omitempty"`
	Conv      string `json:"conv,omitempty"`
	Seq       int64  `json:"seq,omitempty"`
	TS        int64  `json:"ts"`
	Data      any    `json:"data,omitempty"`
}

// ClientFrame accepts both v1 ({type, request_id, payload}) and v2 ({v:2, type, request_id, conv, data}).
type ClientFrame struct {
	V         int             `json:"v"`
	Type      string          `json:"type"`
	RequestID string          `json:"request_id"`
	Conv      string          `json:"conv"`
	Data      json.RawMessage `json:"data"`
	Payload   json.RawMessage `json:"payload"`
}

// EffectivePayload returns Data (v2) when non-empty, otherwise Payload (v1).
func (f ClientFrame) EffectivePayload() json.RawMessage {
	if len(f.Data) > 0 && string(f.Data) != "null" {
		return f.Data
	}
	return f.Payload
}

// ParseProtocolVersion parses the negotiated WS protocol version from the `v` query parameter.
// Unspecified or unsupported values default cleanly to v1 for full backward compatibility.
func ParseProtocolVersion(raw string) int {
	switch strings.TrimSpace(raw) {
	case "2", "v2":
		return ProtocolV2
	default:
		return ProtocolV1
	}
}

// VersionLabel returns the Prometheus label string ("v1" | "v2").
func VersionLabel(v int) string {
	if v == ProtocolV2 {
		return "v2"
	}
	return "v1"
}

var eventCounter atomic.Uint64

// NextEventID generates a monotonic process-local unique event identifier (`evt_<ms>_<seq>`).
func NextEventID(now time.Time) string {
	n := eventCounter.Add(1)
	return "evt_" + strconv.FormatInt(now.UnixMilli(), 36) + "_" + strconv.FormatUint(n, 36)
}

// EncodeServerEvent formats a direct server->client message for the connection's negotiated protocol version.
func EncodeServerEvent(version int, msgType, requestID, conv string, seq int64, data any) ([]byte, error) {
	if version == ProtocolV2 {
		now := time.Now()
		return json.Marshal(Envelope{
			V:         ProtocolV2,
			Type:      msgType,
			ID:        NextEventID(now),
			RequestID: requestID,
			Conv:      conv,
			Seq:       seq,
			TS:        now.UnixMilli(),
			Data:      data,
		})
	}
	frame := map[string]any{"type": msgType}
	if requestID != "" {
		frame["request_id"] = requestID
	}
	if data != nil {
		frame["payload"] = data
	}
	return json.Marshal(frame)
}

type rawHubFrame struct {
	V         int             `json:"v"`
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	RequestID string          `json:"request_id"`
	Conv      string          `json:"conv"`
	Seq       int64           `json:"seq"`
	TS        int64           `json:"ts"`
	Data      json.RawMessage `json:"data"`
	Payload   json.RawMessage `json:"payload"`
}

type payloadMetadata struct {
	ConversationPublicID string `json:"conversation_public_id"`
	PublicID             string `json:"public_id"`
	Seq                  int64  `json:"seq"`
	LastSeq              int64  `json:"last_seq"`
	Message              *struct {
		Seq int64 `json:"seq"`
	} `json:"message"`
}

// ExtractFrameID extracts a lightweight top-level "id" field from a broadcast frame
// (used to deduplicate frames delivered over overlapping directed channels).
func ExtractFrameID(raw []byte) string {
	if !bytes.Contains(raw, []byte(`"id"`)) {
		return ""
	}
	var head struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &head) == nil {
		return head.ID
	}
	return ""
}

// FormatBroadcastFrame adapts a hub broadcast frame (internally v1 JSON for rolling-upgrade NATS parity)
// to the target connection's protocol version. For v1 connections it returns raw unchanged with zero allocation,
// except translating v2-introduced "conversation.patch" to "conversation.updated" for legacy client parity.
func FormatBroadcastFrame(version int, raw []byte) []byte {
	if version != ProtocolV2 {
		if bytes.Contains(raw, []byte(`"conversation.patch"`)) {
			var m map[string]any
			if err := json.Unmarshal(raw, &m); err == nil && m["type"] == TypeConversationPatch {
				m["type"] = TypeConversationUpdated
				if out, err := json.Marshal(m); err == nil {
					return out
				}
			}
		}
		return raw
	}
	var f rawHubFrame
	if err := json.Unmarshal(raw, &f); err != nil || f.Type == "" {
		return raw
	}
	// Already v2 envelope
	if f.V == ProtocolV2 && f.ID != "" {
		return raw
	}
	payload := f.Payload
	if len(payload) == 0 {
		payload = f.Data
	}
	conv := f.Conv
	seq := f.Seq
	if len(payload) > 0 && (conv == "" || seq == 0) {
		var meta payloadMetadata
		if json.Unmarshal(payload, &meta) == nil {
			if conv == "" {
				if meta.ConversationPublicID != "" {
					conv = meta.ConversationPublicID
				} else if meta.PublicID != "" {
					conv = meta.PublicID
				}
			}
			if seq == 0 {
				switch {
				case meta.Message != nil && meta.Message.Seq > 0:
					seq = meta.Message.Seq
				case meta.Seq > 0:
					seq = meta.Seq
				case meta.LastSeq > 0:
					seq = meta.LastSeq
				}
			}
		}
	}
	now := time.Now()
	ts := f.TS
	if ts == 0 {
		ts = now.UnixMilli()
	}
	id := f.ID
	if id == "" {
		id = NextEventID(now)
	}
	var dataVal any
	if len(payload) > 0 {
		dataVal = payload
	}
	out, err := json.Marshal(Envelope{
		V:         ProtocolV2,
		Type:      f.Type,
		ID:        id,
		RequestID: f.RequestID,
		Conv:      conv,
		Seq:       seq,
		TS:        ts,
		Data:      dataVal,
	})
	if err != nil {
		return raw
	}
	return out
}
