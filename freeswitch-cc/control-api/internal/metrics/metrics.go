// Package metrics 暴露 FreeSWITCH 呼叫中心的 Prometheus 指标。
// 采集器（collector.go）每 10s 拉一轮 ESL，把结果写进这些 gauge；
// /metrics 由 promhttp 直接读当前值（无副作用）。
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Metrics 持有全部 gauge。用独立 Registry 而非默认全局，避免测试/多实例串味，
// 也方便只暴露本项目关心的指标（不带 go_* / process_* 噪声，除非显式注册）。
type Metrics struct {
	reg *prometheus.Registry

	// 全局并发
	ChannelsTotal prometheus.Gauge
	CallsTotal    prometheus.Gauge

	// 队列维度（label: queue）
	QueueMembers         *prometheus.GaugeVec
	QueueLongestWaitSecs *prometheus.GaugeVec
	QueueCallsAnswered   *prometheus.GaugeVec
	QueueCallsAbandoned  *prometheus.GaugeVec

	// 坐席状态分布（label: status，如 Available / On Break / Logged Out）
	Agents *prometheus.GaugeVec

	// 网关注册状态（label: gateway；REGED/NOREG=1，其余=0）
	GatewayUp *prometheus.GaugeVec

	// ESL 采集健康：一轮全部失败=0，否则=1
	ESLUp prometheus.Gauge

	// Phase 0: 通话质量直方图（由 bridge 在 CHANNEL_HANGUP_COMPLETE 写入）
	CallMOS             prometheus.Histogram
	CallPDDSeconds      prometheus.Histogram
	CallPacketLossRatio prometheus.Histogram

	// Phase 0: ESL 可靠性与 mod_xml_curl 计数器
	ESLEventsDroppedTotal prometheus.Counter
	ESLReconnectsTotal    prometheus.Counter
	XMLCurlRequestsTotal  *prometheus.CounterVec

	// Phase 1: mod_audio_stream 实时音频流指标
	AudioStreamsActive       prometheus.Gauge
	AudioStreamsStartedTotal *prometheus.CounterVec
	AudioStreamErrorsTotal   *prometheus.CounterVec

	// Phase 2: 分布式 ACD 桥接与预测式外呼执行原语指标
	ACDBridgeAttemptsTotal *prometheus.CounterVec
	DialerOriginatesTotal  *prometheus.CounterVec

	// Phase 4: AI 语音机器人播音/打断/转人工执行原语指标
	BotSpeaksTotal     prometheus.Counter
	BotInterruptsTotal prometheus.Counter
	BotHandoffsTotal   prometheus.Counter

	// Phase 3: 多节点 FreeSWITCH 媒体集群容量与状态指标
	ClusterNodesTotal       *prometheus.GaugeVec
	ClusterActiveCallsTotal prometheus.Gauge
	ClusterCapacityTotal    prometheus.Gauge
}

// New 建一套指标并注册到自带 Registry。
func New() *Metrics {
	reg := prometheus.NewRegistry()
	factory := promauto.With(reg)
	return &Metrics{
		reg: reg,
		ChannelsTotal: factory.NewGauge(prometheus.GaugeOpts{
			Name: "fscc_channels_total",
			Help: "当前 FreeSWITCH 活动通道数（show channels count）。",
		}),
		CallsTotal: factory.NewGauge(prometheus.GaugeOpts{
			Name: "fscc_calls_total",
			Help: "当前 FreeSWITCH 活动呼叫数（show calls count）。",
		}),
		QueueMembers: factory.NewGaugeVec(prometheus.GaugeOpts{
			Name: "fscc_queue_members",
			Help: "各队列当前排队人数（callcenter_config queue list members）。",
		}, []string{"queue"}),
		QueueLongestWaitSecs: factory.NewGaugeVec(prometheus.GaugeOpts{
			Name: "fscc_queue_longest_wait_seconds",
			Help: "各队列当前最长等待时长（秒）。",
		}, []string{"queue"}),
		QueueCallsAnswered: factory.NewGaugeVec(prometheus.GaugeOpts{
			Name: "fscc_queue_calls_answered_total",
			Help: "各队列累计接通数（来自 callcenter_config queue count，非严格单调）。",
		}, []string{"queue"}),
		QueueCallsAbandoned: factory.NewGaugeVec(prometheus.GaugeOpts{
			Name: "fscc_queue_calls_abandoned_total",
			Help: "各队列累计放弃数（来自 callcenter_config queue count，非严格单调）。",
		}, []string{"queue"}),
		Agents: factory.NewGaugeVec(prometheus.GaugeOpts{
			Name: "fscc_agents",
			Help: "按状态统计的坐席数（Available / On Break / Logged Out 等）。",
		}, []string{"status"}),
		GatewayUp: factory.NewGaugeVec(prometheus.GaugeOpts{
			Name: "fscc_gateway_up",
			Help: "SIP 网关注册状态：REGED/NOREG=1（进程在跑），其余=0。",
		}, []string{"gateway"}),
		ESLUp: factory.NewGauge(prometheus.GaugeOpts{
			Name: "fscc_esl_up",
			Help: "最近一轮 ESL 采集是否成功：1=成功，0=全部失败（保留上轮指标值）。",
		}),
		CallMOS: factory.NewHistogram(prometheus.HistogramOpts{
			Name:    "fscc_call_mos",
			Help:    "Per-call inbound RTP audio MOS score (1.0-4.5) observed on CHANNEL_HANGUP_COMPLETE.",
			Buckets: []float64{1.0, 2.0, 2.5, 3.0, 3.5, 3.8, 4.0, 4.2, 4.4, 4.5},
		}),
		CallPDDSeconds: factory.NewHistogram(prometheus.HistogramOpts{
			Name:    "fscc_call_pdd_seconds",
			Help:    "Per-call post-dial delay in seconds observed on CHANNEL_HANGUP_COMPLETE.",
			Buckets: []float64{0.1, 0.25, 0.5, 1.0, 2.0, 3.0, 5.0, 8.0, 12.0, 15.0},
		}),
		CallPacketLossRatio: factory.NewHistogram(prometheus.HistogramOpts{
			Name:    "fscc_call_packet_loss_ratio",
			Help:    "Per-call inbound RTP packet loss ratio (0.0-1.0) observed on CHANNEL_HANGUP_COMPLETE.",
			Buckets: []float64{0.001, 0.005, 0.01, 0.02, 0.05, 0.1, 0.2, 0.5},
		}),
		ESLEventsDroppedTotal: factory.NewCounter(prometheus.CounterOpts{
			Name: "fscc_esl_events_dropped_total",
			Help: "Total ESL events dropped because the bounded async dispatch buffer was full.",
		}),
		ESLReconnectsTotal: factory.NewCounter(prometheus.CounterOpts{
			Name: "fscc_esl_reconnects_total",
			Help: "Total ESL event listener reconnections after initial connect.",
		}),
		XMLCurlRequestsTotal: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "fscc_xml_curl_requests_total",
			Help: "Total mod_xml_curl requests served by /v1/fs-xml grouped by section and result.",
		}, []string{"section", "result"}),
		AudioStreamsActive: factory.NewGauge(prometheus.GaugeOpts{
			Name: "fscc_audio_streams_active",
			Help: "Number of active FreeSWITCH mod_audio_stream sessions currently tracked.",
		}),
		AudioStreamsStartedTotal: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "fscc_audio_streams_started_total",
			Help: "Total mod_audio_stream sessions started, labeled by mode (live, amd, or bot).",
		}, []string{"mode"}),
		AudioStreamErrorsTotal: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "fscc_audio_stream_errors_total",
			Help: "Total mod_audio_stream operation errors, labeled by op (start, stop, pause, resume).",
		}, []string{"op"}),
		ACDBridgeAttemptsTotal: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "fscc_acd_bridge_attempts_total",
			Help: "Total ACD agent bridge originate attempts, labeled by result (ok or error).",
		}, []string{"result"}),
		DialerOriginatesTotal: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "fscc_dialer_originates_total",
			Help: "Total predictive/progressive dialer originate attempts, labeled by result (ok or error).",
		}, []string{"result"}),
		BotSpeaksTotal: factory.NewCounter(prometheus.CounterOpts{
			Name: "fscc_bot_speaks_total",
			Help: "Total AI voicebot playback commands dispatched via /v1/calls/:uuid/bot/speak.",
		}),
		BotInterruptsTotal: factory.NewCounter(prometheus.CounterOpts{
			Name: "fscc_bot_interrupts_total",
			Help: "Total AI voicebot barge-in interrupts executed via /v1/calls/:uuid/bot/interrupt.",
		}),
		BotHandoffsTotal: factory.NewCounter(prometheus.CounterOpts{
			Name: "fscc_bot_handoffs_total",
			Help: "Total AI voicebot ACD handoff transfers executed via /v1/calls/:uuid/bot/handoff.",
		}),
		ClusterNodesTotal: factory.NewGaugeVec(prometheus.GaugeOpts{
			Name: "fscc_cluster_nodes_total",
			Help: "Number of FreeSWITCH cluster nodes grouped by status (active, draining, offline).",
		}, []string{"status"}),
		ClusterActiveCallsTotal: factory.NewGauge(prometheus.GaugeOpts{
			Name: "fscc_cluster_active_calls_total",
			Help: "Total active calls currently tracked across FreeSWITCH cluster nodes.",
		}),
		ClusterCapacityTotal: factory.NewGauge(prometheus.GaugeOpts{
			Name: "fscc_cluster_capacity_total",
			Help: "Total concurrent call capacity across healthy active FreeSWITCH cluster nodes.",
		}),
	}
}

// Registry 供 promhttp.HandlerFor 使用。
func (m *Metrics) Registry() *prometheus.Registry {
	return m.reg
}
