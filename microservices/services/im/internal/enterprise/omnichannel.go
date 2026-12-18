package enterprise

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// InboundChannelMessage is the normalized message produced by any omnichannel adapter
// (WeCom / WeChat MP / DingTalk / Feishu / Generic Webhook).
type InboundChannelMessage struct {
	Channel        string         `json:"channel"`
	AppKey         string         `json:"app_key"`
	ExternalUserID string         `json:"external_user_id"`
	DisplayName    string         `json:"display_name"`
	ExternalMsgID  string         `json:"external_msg_id"`
	MsgType        string         `json:"msg_type"` // text | image | file
	Text           string         `json:"text"`
	MediaURL       string         `json:"media_url"`
	Meta           map[string]any `json:"meta,omitempty"`
}

// NormalizeChannelName normalizes supported omnichannel identifiers.
func NormalizeChannelName(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "wecom", "wxwork":
		return "wecom", true
	case "wechat_mp", "wechat", "mp":
		return "wechat_mp", true
	case "dingtalk", "ding":
		return "dingtalk", true
	case "feishu", "lark":
		return "feishu", true
	case "generic", "webhook", "generic_webhook":
		return "generic_webhook", true
	default:
		return "", false
	}
}

// ParseOmnichannelInbound adapts native JSON payloads from external channels into InboundChannelMessage.
func ParseOmnichannelInbound(channel string, body []byte) (*InboundChannelMessage, error) {
	norm, ok := NormalizeChannelName(channel)
	if !ok {
		return nil, fmt.Errorf("unsupported channel %q", channel)
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("invalid json payload: %w", err)
	}
	str := func(m map[string]any, keys ...string) string {
		for _, k := range keys {
			if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
		return ""
	}

	msg := &InboundChannelMessage{
		Channel: norm,
		AppKey:  str(raw, "app_key", "AppKey"),
		MsgType: "text",
	}

	switch norm {
	case "wecom", "wechat_mp":
		msg.ExternalUserID = str(raw, "FromUserName", "external_user_id", "open_id")
		msg.DisplayName = str(raw, "SenderName", "display_name", "FromUserName")
		msg.ExternalMsgID = str(raw, "MsgId", "external_msg_id")
		if mt := strings.ToLower(str(raw, "MsgType", "msg_type")); mt == "image" {
			msg.MsgType = "image"
			msg.MediaURL = str(raw, "PicUrl", "media_url")
		} else {
			msg.Text = str(raw, "Content", "text")
		}

	case "dingtalk":
		msg.ExternalUserID = str(raw, "senderStaffId", "senderId", "external_user_id")
		msg.DisplayName = str(raw, "senderNick", "display_name")
		msg.ExternalMsgID = str(raw, "msgId", "external_msg_id")
		if textObj, ok := raw["text"].(map[string]any); ok {
			msg.Text = str(textObj, "content")
		} else {
			msg.Text = str(raw, "text", "content")
		}

	case "feishu":
		if ev, ok := raw["event"].(map[string]any); ok {
			if sender, ok := ev["sender"].(map[string]any); ok {
				if sid, ok := sender["sender_id"].(map[string]any); ok {
					msg.ExternalUserID = str(sid, "open_id", "user_id", "union_id")
				}
			}
			if mobj, ok := ev["message"].(map[string]any); ok {
				msg.ExternalMsgID = str(mobj, "message_id")
				rawContent := str(mobj, "content")
				var parsed map[string]any
				if json.Unmarshal([]byte(rawContent), &parsed) == nil {
					msg.Text = str(parsed, "text")
				} else {
					msg.Text = rawContent
				}
			}
		}
		if msg.ExternalUserID == "" {
			msg.ExternalUserID = str(raw, "external_user_id", "open_id")
		}
		if msg.Text == "" {
			msg.Text = str(raw, "text", "content")
		}
		msg.DisplayName = str(raw, "display_name", "sender_name")

	default: // generic_webhook
		msg.ExternalUserID = str(raw, "external_user_id", "user_id", "from")
		msg.DisplayName = str(raw, "display_name", "nickname")
		msg.ExternalMsgID = str(raw, "external_msg_id", "msg_id")
		if mt := strings.ToLower(str(raw, "msg_type")); mt == "image" || mt == "file" {
			msg.MsgType = mt
		}
		msg.Text = str(raw, "text", "content")
		msg.MediaURL = str(raw, "media_url", "url")
	}

	if msg.ExternalUserID == "" {
		return nil, errors.New("external_user_id is required")
	}
	if msg.DisplayName == "" {
		msg.DisplayName = norm + ":" + msg.ExternalUserID
	}
	if msg.MsgType == "text" && msg.Text == "" {
		return nil, errors.New("text content is required")
	}
	if (msg.MsgType == "image" || msg.MsgType == "file") && msg.MediaURL == "" {
		return nil, errors.New("media_url is required")
	}
	return msg, nil
}

// SignOmnichannelBody computes HMAC-SHA256 hex digest over timestamp+"."+body (or body if timestamp empty).
func SignOmnichannelBody(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	if timestamp != "" {
		mac.Write([]byte(timestamp))
		mac.Write([]byte("."))
	}
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifyOmnichannelSignature validates constant-time HMAC-SHA256 webhook signatures.
func VerifyOmnichannelSignature(secret, timestamp, signature string, body []byte) bool {
	secret = strings.TrimSpace(secret)
	signature = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(signature)), "sha256=")
	if secret == "" || signature == "" {
		return false
	}
	expected := SignOmnichannelBody(secret, strings.TrimSpace(timestamp), body)
	if hmac.Equal([]byte(expected), []byte(signature)) {
		return true
	}
	if timestamp != "" {
		// Also accept signature computed directly over raw body
		expectedRaw := SignOmnichannelBody(secret, "", body)
		return hmac.Equal([]byte(expectedRaw), []byte(signature))
	}
	return false
}

// OmnichannelCallback defines an outbound webhook destination for a channel.
type OmnichannelCallback struct {
	URL    string `json:"url"`
	Secret string `json:"secret,omitempty"`
}

// OmnichannelRelay forwards agent/bot replies back to external omnichannel gateways.
type OmnichannelRelay struct {
	callbacks map[string]OmnichannelCallback
	client    *http.Client
}

func ParseOmnichannelCallbacks(raw string) (*OmnichannelRelay, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return &OmnichannelRelay{
			callbacks: make(map[string]OmnichannelCallback),
			client:    &http.Client{Timeout: 5 * time.Second},
		}, nil
	}
	var m map[string]OmnichannelCallback
	if err := json.Unmarshal([]byte(trimmed), &m); err != nil {
		return nil, fmt.Errorf("parse IM_OMNICHANNEL_CALLBACKS_JSON: %w", err)
	}
	norm := make(map[string]OmnichannelCallback, len(m))
	for k, v := range m {
		if ch, ok := NormalizeChannelName(k); ok && strings.TrimSpace(v.URL) != "" {
			norm[ch] = v
		}
	}
	return &OmnichannelRelay{
		callbacks: norm,
		client:    &http.Client{Timeout: 5 * time.Second},
	}, nil
}

func (r *OmnichannelRelay) HasCallback(channel string) bool {
	if r == nil {
		return false
	}
	ch, ok := NormalizeChannelName(channel)
	if !ok {
		return false
	}
	_, exists := r.callbacks[ch]
	return exists
}

// SendOutbound posts an agent/bot reply to the external channel webhook with HMAC signature.
func (r *OmnichannelRelay) SendOutbound(ctx context.Context, channel string, payload map[string]any) error {
	if r == nil {
		return nil
	}
	ch, ok := NormalizeChannelName(channel)
	if !ok {
		return nil
	}
	cb, exists := r.callbacks[ch]
	if !exists || strings.TrimSpace(cb.URL) == "" {
		return nil
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cb.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-IM-Channel", ch)
	req.Header.Set("X-IM-Timestamp", ts)
	if cb.Secret != "" {
		req.Header.Set("X-IM-Signature", "sha256="+SignOmnichannelBody(cb.Secret, ts, body))
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("omnichannel %s callback status %d", ch, resp.StatusCode)
	}
	return nil
}
