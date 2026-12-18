// Package fsclient calls the freeswitch-cc control-api (X-CC-Token auth).
package fsclient

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/observability"
)

type Client struct {
	base       string
	token      string
	http       *http.Client
	streamHTTP *http.Client
}

func New(base, token string) *Client {
	transport := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   1500 * time.Millisecond,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ResponseHeaderTimeout: 6 * time.Second,
		MaxIdleConns:          32,
		IdleConnTimeout:       60 * time.Second,
	}
	streamTransport := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ResponseHeaderTimeout: 15 * time.Second,
		MaxIdleConns:          32,
		IdleConnTimeout:       60 * time.Second,
	}
	return &Client{
		base:  strings.TrimRight(base, "/"),
		token: token,
		http:  &http.Client{Timeout: 8 * time.Second, Transport: observability.WrapHTTPTransport(transport)},
		// 流式拉录音/上传不设客户端硬总超时，由调用方 request ctx 截止时间控制（如 5 分钟转写流）。
		streamHTTP: &http.Client{Transport: observability.WrapHTTPTransport(streamTransport)},
	}
}

func (c *Client) Enabled() bool { return c != nil && c.base != "" }

// Get proxies a GET and decodes the JSON body into a generic map.
func (c *Client) Get(ctx context.Context, path string) (map[string]any, error) {
	return c.do(ctx, http.MethodGet, path, nil)
}

// Post proxies a POST with a JSON body.
func (c *Client) Post(ctx context.Context, path string, body any) (map[string]any, error) {
	return c.do(ctx, http.MethodPost, path, body)
}

// Put proxies a PUT with a JSON body.
func (c *Client) Put(ctx context.Context, path string, body any) (map[string]any, error) {
	return c.do(ctx, http.MethodPut, path, body)
}

// Delete proxies a DELETE.
func (c *Client) Delete(ctx context.Context, path string) (map[string]any, error) {
	return c.do(ctx, http.MethodDelete, path, nil)
}

// PauseRecording asks control-api to mask (pause) active call recording for PCI/PII privacy.
// W3C traceparent is propagated automatically by observability.WrapHTTPTransport.
func (c *Client) PauseRecording(ctx context.Context, callUUID string) (map[string]any, error) {
	id := strings.TrimSpace(callUUID)
	if id == "" {
		return nil, fmt.Errorf("call uuid is required")
	}
	return c.Post(ctx, "/v1/calls/"+url.PathEscape(id)+"/recording/pause", map[string]any{})
}

// ResumeRecording asks control-api to unmask (resume) active call recording.
// W3C traceparent is propagated automatically by observability.WrapHTTPTransport.
func (c *Client) ResumeRecording(ctx context.Context, callUUID string) (map[string]any, error) {
	id := strings.TrimSpace(callUUID)
	if id == "" {
		return nil, fmt.Errorf("call uuid is required")
	}
	return c.Post(ctx, "/v1/calls/"+url.PathEscape(id)+"/recording/resume", map[string]any{})
}

// AudioStreamStartRequest configures POST /v1/calls/:uuid/audio-stream/start on control-api.
type AudioStreamStartRequest struct {
	WSURL      string `json:"ws_url,omitempty"`
	MixType    string `json:"mix_type,omitempty"`
	SampleRate string `json:"sample_rate,omitempty"`
	Mode       string `json:"mode,omitempty"`
	TenantID   uint64 `json:"tenant_id,omitempty"`
	Caller     string `json:"caller,omitempty"`
	Callee     string `json:"callee,omitempty"`
	AgentExt   string `json:"agent_ext,omitempty"`
	Direction  string `json:"direction,omitempty"`
}

// StartAudioStream asks control-api to start mod_audio_stream on an active call UUID.
func (c *Client) StartAudioStream(ctx context.Context, callUUID string, req AudioStreamStartRequest) (map[string]any, error) {
	id := strings.TrimSpace(callUUID)
	if id == "" {
		return nil, fmt.Errorf("call uuid is required")
	}
	return c.Post(ctx, "/v1/calls/"+url.PathEscape(id)+"/audio-stream/start", req)
}

// StopAudioStream asks control-api to stop mod_audio_stream on an active call UUID.
func (c *Client) StopAudioStream(ctx context.Context, callUUID string) (map[string]any, error) {
	id := strings.TrimSpace(callUUID)
	if id == "" {
		return nil, fmt.Errorf("call uuid is required")
	}
	return c.Post(ctx, "/v1/calls/"+url.PathEscape(id)+"/audio-stream/stop", map[string]any{})
}

// PauseAudioStream asks control-api to pause mod_audio_stream (e.g. PCI/PII privacy mask).
func (c *Client) PauseAudioStream(ctx context.Context, callUUID string) (map[string]any, error) {
	id := strings.TrimSpace(callUUID)
	if id == "" {
		return nil, fmt.Errorf("call uuid is required")
	}
	return c.Post(ctx, "/v1/calls/"+url.PathEscape(id)+"/audio-stream/pause", map[string]any{})
}

// ResumeAudioStream asks control-api to resume a paused mod_audio_stream.
func (c *Client) ResumeAudioStream(ctx context.Context, callUUID string) (map[string]any, error) {
	id := strings.TrimSpace(callUUID)
	if id == "" {
		return nil, fmt.Errorf("call uuid is required")
	}
	return c.Post(ctx, "/v1/calls/"+url.PathEscape(id)+"/audio-stream/resume", map[string]any{})
}

// Hangup asks control-api to terminate an active channel by call UUID.
func (c *Client) Hangup(ctx context.Context, callUUID string) (map[string]any, error) {
	id := strings.TrimSpace(callUUID)
	if id == "" {
		return nil, fmt.Errorf("call uuid is required")
	}
	return c.Post(ctx, "/v1/calls/hangup", map[string]any{"call_id": id})
}

// ParkMOHRequest configures POST /v1/calls/:uuid/park-moh on control-api.
type ParkMOHRequest struct {
	MOHPath          string `json:"moh_path,omitempty"`
	AnnouncementPath string `json:"announcement_path,omitempty"`
}

// ParkCallWithMOH parks an active call and plays hold music while waiting in distributed ACD.
func (c *Client) ParkCallWithMOH(ctx context.Context, callUUID string, req ParkMOHRequest) (map[string]any, error) {
	id := strings.TrimSpace(callUUID)
	if id == "" {
		return nil, fmt.Errorf("call uuid is required")
	}
	return c.Post(ctx, "/v1/calls/"+url.PathEscape(id)+"/park-moh", req)
}

// BroadcastRequest configures POST /v1/calls/:uuid/broadcast on control-api.
type BroadcastRequest struct {
	MediaPath string `json:"media_path"`
	Leg       string `json:"leg,omitempty"` // aleg | bleg | both
}

// BroadcastCall plays an announcement or media file into an active call leg.
func (c *Client) BroadcastCall(ctx context.Context, callUUID string, req BroadcastRequest) (map[string]any, error) {
	id := strings.TrimSpace(callUUID)
	if id == "" {
		return nil, fmt.Errorf("call uuid is required")
	}
	if strings.TrimSpace(req.MediaPath) == "" {
		return nil, fmt.Errorf("media_path is required")
	}
	return c.Post(ctx, "/v1/calls/"+url.PathEscape(id)+"/broadcast", req)
}

// BridgeAgentRequest configures POST /v1/calls/:uuid/bridge-agent on control-api.
type BridgeAgentRequest struct {
	AgentExt       string `json:"agent_ext"`
	RingTimeoutSec int    `json:"ring_timeout_sec,omitempty"`
	CallerIDName   string `json:"caller_id_name,omitempty"`
	CallerIDNumber string `json:"caller_id_number,omitempty"`
	TenantID       uint64 `json:"tenant_id,omitempty"`
	QueueID        uint64 `json:"queue_id,omitempty"`
}

// BridgeAgent rings an agent SIP extension and bridges them to a parked ACD call UUID.
func (c *Client) BridgeAgent(ctx context.Context, callUUID string, req BridgeAgentRequest) (map[string]any, error) {
	id := strings.TrimSpace(callUUID)
	if id == "" {
		return nil, fmt.Errorf("call uuid is required")
	}
	if strings.TrimSpace(req.AgentExt) == "" {
		return nil, fmt.Errorf("agent_ext is required")
	}
	return c.Post(ctx, "/v1/calls/"+url.PathEscape(id)+"/bridge-agent", req)
}

// DialerOriginateRequest configures POST /v1/dialer/originate on control-api.
type DialerOriginateRequest struct {
	CallID         string `json:"call_id,omitempty"`
	Number         string `json:"number"`
	Gateway        string `json:"gateway,omitempty"`
	CallerID       string `json:"caller_id,omitempty"`
	CampaignID     uint64 `json:"campaign_id"`
	LeadID         uint64 `json:"lead_id"`
	TenantID       uint64 `json:"tenant_id"`
	QueueID        uint64 `json:"queue_id,omitempty"`
	RingTimeoutSec int    `json:"ring_timeout_sec,omitempty"`
	EnableAMD      bool   `json:"enable_amd,omitempty"`
	ParkOnAnswer   bool   `json:"park_on_answer"`
}

// DialerOriginate originates an outbound progressive/predictive dialer leg via control-api.
func (c *Client) DialerOriginate(ctx context.Context, req DialerOriginateRequest) (map[string]any, error) {
	if strings.TrimSpace(req.Number) == "" {
		return nil, fmt.Errorf("number is required")
	}
	return c.Post(ctx, "/v1/dialer/originate", req)
}

// BotSpeakRequest configures POST /v1/calls/:uuid/bot/speak on control-api.
type BotSpeakRequest struct {
	AudioPath   string `json:"audio_path,omitempty"`
	AudioBase64 string `json:"audio_base64,omitempty"`
	Format      string `json:"format,omitempty"`   // wav | mp3
	BargeIn     *bool  `json:"barge_in,omitempty"` // default true
	Leg         string `json:"leg,omitempty"`      // aleg | bleg | both
}

// BotSpeakResponse is returned by POST /v1/calls/:uuid/bot/speak.
type BotSpeakResponse struct {
	OK      bool   `json:"ok"`
	UUID    string `json:"uuid"`
	Path    string `json:"path"`
	BargeIn bool   `json:"barge_in"`
	JobUUID string `json:"job_uuid"`
}

// BotSpeak plays synthesized or pre-recorded bot audio into an active call leg.
func (c *Client) BotSpeak(ctx context.Context, callUUID string, req BotSpeakRequest) (*BotSpeakResponse, error) {
	id := strings.TrimSpace(callUUID)
	if id == "" {
		return nil, fmt.Errorf("call uuid is required")
	}
	if strings.TrimSpace(req.AudioPath) == "" && strings.TrimSpace(req.AudioBase64) == "" {
		return nil, fmt.Errorf("audio_path or audio_base64 is required")
	}
	var out BotSpeakResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/calls/"+url.PathEscape(id)+"/bot/speak", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// BotInterrupt stops active bot audio playback immediately for low-latency barge-in.
func (c *Client) BotInterrupt(ctx context.Context, callUUID string, all bool) error {
	id := strings.TrimSpace(callUUID)
	if id == "" {
		return fmt.Errorf("call uuid is required")
	}
	_, err := c.Post(ctx, "/v1/calls/"+url.PathEscape(id)+"/bot/interrupt", map[string]any{"all": all})
	return err
}

// BotHandoffRequest configures POST /v1/calls/:uuid/bot/handoff on control-api.
type BotHandoffRequest struct {
	QueueID          uint64 `json:"queue_id,omitempty"`
	MOHPath          string `json:"moh_path,omitempty"`
	AnnouncementPath string `json:"announcement_path,omitempty"`
	Reason           string `json:"reason,omitempty"`
}

// BotHandoffResponse is returned by POST /v1/calls/:uuid/bot/handoff.
type BotHandoffResponse struct {
	OK          bool   `json:"ok"`
	UUID        string `json:"uuid"`
	QueueID     uint64 `json:"queue_id"`
	Transferred bool   `json:"transferred"`
}

// BotHandoff interrupts bot speech, tags queue/reason channel variables, and transfers the call to acd_park.
func (c *Client) BotHandoff(ctx context.Context, callUUID string, req BotHandoffRequest) (*BotHandoffResponse, error) {
	id := strings.TrimSpace(callUUID)
	if id == "" {
		return nil, fmt.Errorf("call uuid is required")
	}
	var out BotHandoffResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/calls/"+url.PathEscape(id)+"/bot/handoff", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ClusterNodeStatus mirrors freeswitch-cc control-api's /v1/cluster/nodes entry.
type ClusterNodeStatus struct {
	Name            string     `json:"name"`
	ESLHost         string     `json:"esl_host"`
	ESLPort         int        `json:"esl_port"`
	SIPURI          string     `json:"sip_uri"`
	Weight          int        `json:"weight"`
	Status          string     `json:"status"`
	ActiveCalls     int        `json:"active_calls"`
	MaxCalls        int        `json:"max_calls"`
	Region          string     `json:"region"`
	Healthy         bool       `json:"healthy"`
	CoreUUID        string     `json:"core_uuid,omitempty"`
	LastHeartbeatAt *time.Time `json:"last_heartbeat_at,omitempty"`
}

// ClusterNodeUpsertRequest configures POST /v1/cluster/nodes on control-api.
type ClusterNodeUpsertRequest struct {
	Name     string `json:"name"`
	ESLHost  string `json:"esl_host"`
	ESLPort  int    `json:"esl_port,omitempty"`
	SIPURI   string `json:"sip_uri,omitempty"`
	Weight   int    `json:"weight,omitempty"`
	Status   string `json:"status,omitempty"`
	MaxCalls int    `json:"max_calls,omitempty"`
	Region   string `json:"region,omitempty"`
}

// ListClusterNodes queries GET /v1/cluster/nodes from control-api.
func (c *Client) ListClusterNodes(ctx context.Context) ([]ClusterNodeStatus, error) {
	var resp struct {
		Nodes []ClusterNodeStatus `json:"nodes"`
		Items []ClusterNodeStatus `json:"items"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/v1/cluster/nodes", nil, &resp); err != nil {
		return nil, err
	}
	out := resp.Nodes
	if out == nil {
		out = resp.Items
	}
	if out == nil {
		out = []ClusterNodeStatus{}
	}
	return out, nil
}

// UpsertClusterNode registers or updates a FreeSWITCH node via POST /v1/cluster/nodes.
func (c *Client) UpsertClusterNode(ctx context.Context, req ClusterNodeUpsertRequest) (*ClusterNodeStatus, error) {
	if strings.TrimSpace(req.Name) == "" {
		return nil, fmt.Errorf("node name is required")
	}
	if strings.TrimSpace(req.ESLHost) == "" {
		return nil, fmt.Errorf("esl_host is required")
	}
	var resp struct {
		Node *ClusterNodeStatus `json:"node"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/v1/cluster/nodes", req, &resp); err != nil {
		return nil, err
	}
	if resp.Node == nil {
		return &ClusterNodeStatus{
			Name:     req.Name,
			ESLHost:  req.ESLHost,
			ESLPort:  req.ESLPort,
			SIPURI:   req.SIPURI,
			Weight:   req.Weight,
			Status:   req.Status,
			MaxCalls: req.MaxCalls,
			Region:   req.Region,
		}, nil
	}
	return resp.Node, nil
}

// DeleteClusterNode removes a FreeSWITCH node via DELETE /v1/cluster/nodes/{name}.
func (c *Client) DeleteClusterNode(ctx context.Context, name string) error {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return fmt.Errorf("node name is required")
	}
	_, err := c.Delete(ctx, "/v1/cluster/nodes/"+url.PathEscape(trimmed))
	return err
}

// DrainClusterNode toggles drain/active state via POST /v1/cluster/nodes/{name}/drain.
func (c *Client) DrainClusterNode(ctx context.Context, name string, drain bool) (*ClusterNodeStatus, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil, fmt.Errorf("node name is required")
	}
	var resp struct {
		Node *ClusterNodeStatus `json:"node"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/v1/cluster/nodes/"+url.PathEscape(trimmed)+"/drain", map[string]any{"drain": drain}, &resp); err != nil {
		return nil, err
	}
	if resp.Node == nil {
		status := "active"
		if drain {
			status = "draining"
		}
		return &ClusterNodeStatus{Name: trimmed, Status: status}, nil
	}
	return resp.Node, nil
}

// GetClusterDispatcher fetches the live Kamailio dispatcher.list text via GET /v1/cluster/dispatcher.
func (c *Client) GetClusterDispatcher(ctx context.Context) (string, error) {
	if !c.Enabled() {
		return "", fmt.Errorf("fs control-api is not configured (CC_FS_API_BASE empty)")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/v1/cluster/dispatcher", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("X-CC-Token", c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", fmt.Errorf("control-api status %d: read: %w", resp.StatusCode, err)
	}
	if resp.StatusCode >= 300 {
		var errBody map[string]any
		_ = json.Unmarshal(raw, &errBody)
		msg, _ := errBody["error"].(string)
		if msg == "" {
			msg = strings.TrimSpace(string(raw))
		}
		return "", fmt.Errorf("control-api status %d: %s", resp.StatusCode, msg)
	}
	return string(raw), nil
}

// PostMultipart 透传 multipart 表单（MOH 上传）。contentType 是入站请求原始
// Content-Type（含 boundary），body 直接透传不落盘。
func (c *Client) PostMultipart(ctx context.Context, path, contentType string, body io.Reader) (map[string]any, error) {
	if !c.Enabled() {
		return nil, fmt.Errorf("fs control-api is not configured (CC_FS_API_BASE empty)")
	}
	reqCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		reqCtx, cancel = context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-CC-Token", c.token)
	resp, err := c.streamClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	out := map[string]any{}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("control-api status %d: decode: %w", resp.StatusCode, err)
	}
	if resp.StatusCode >= 300 {
		msg, _ := out["error"].(string)
		return out, fmt.Errorf("control-api status %d: %s", resp.StatusCode, msg)
	}
	return out, nil
}

// Stream issues a GET and returns the raw response for streaming bodies
// (录音 wav 透传)。Caller must Close the body. 非 2xx 也原样返回，由调用方转发状态码。
func (c *Client) Stream(ctx context.Context, path string) (*http.Response, error) {
	return c.StreamWithHeaders(ctx, path, nil)
}

// StreamWithHeaders issues a streaming GET while forwarding optional client
// headers such as Range / If-Range / If-None-Match so HTML5 audio seek (206) works.
func (c *Client) StreamWithHeaders(ctx context.Context, path string, headers map[string]string) (*http.Response, error) {
	if !c.Enabled() {
		return nil, fmt.Errorf("fs control-api is not configured (CC_FS_API_BASE empty)")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-CC-Token", c.token)
	for k, v := range headers {
		if strings.TrimSpace(v) != "" {
			req.Header.Set(k, v)
		}
	}
	// 录音文件可能较大且转写链路可达 5 分钟：复用无整体超时限制的 streamHTTP，
	// 仅靠 ResponseHeaderTimeout 与调用方 req ctx 截止时间控制生命周期。
	return c.streamClient().Do(req)
}

func (c *Client) streamClient() *http.Client {
	if c.streamHTTP != nil {
		return c.streamHTTP
	}
	return &http.Client{Transport: observability.WrapHTTPTransport(&http.Transport{ResponseHeaderTimeout: 15 * time.Second})}
}

func (c *Client) do(ctx context.Context, method, path string, body any) (map[string]any, error) {
	out := map[string]any{}
	if err := c.doJSON(ctx, method, path, body, &out); err != nil {
		return out, err
	}
	return out, nil
}

func (c *Client) doJSON(ctx context.Context, method, path string, body any, dst any) error {
	if !c.Enabled() {
		return fmt.Errorf("fs control-api is not configured (CC_FS_API_BASE empty)")
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = strings.NewReader(string(raw))
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-CC-Token", c.token)

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return fmt.Errorf("control-api status %d: read: %w", resp.StatusCode, err)
	}
	if resp.StatusCode >= 300 {
		var errBody map[string]any
		_ = json.Unmarshal(raw, &errBody)
		if dstMap, ok := dst.(*map[string]any); ok && errBody != nil {
			*dstMap = errBody
		}
		msg, _ := errBody["error"].(string)
		return fmt.Errorf("control-api status %d: %s", resp.StatusCode, msg)
	}
	if dst != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, dst); err != nil {
			return fmt.Errorf("control-api status %d: decode: %w", resp.StatusCode, err)
		}
	}
	return nil
}
