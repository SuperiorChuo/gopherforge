<script setup lang="ts">
import { computed } from 'vue'
import { useData } from 'vitepress'

const props = defineProps<{
  variant: 'platform' | 'cc'
}>()

const { lang } = useData()
const en = computed(() => lang.value.startsWith('en'))
</script>

<template>
  <figure class="gf-diagram-card" :aria-label="variant === 'cc'
    ? (en ? 'FreeSWITCH Call Center Signaling & Media Architecture' : 'FreeSWITCH 呼叫中心信令与媒体架构图')
    : (en ? 'GopherForge v2.5.0 Platform & Horizontal Engines Topology' : 'GopherForge v2.5.0 全平台与横向引擎拓扑图')">
    <!-- Platform Overview Topology -->
    <svg v-if="variant === 'platform'" viewBox="0 0 960 446" class="gf-diagram-svg" role="img"
      :aria-label="en ? 'GopherForge v2.5.0 Platform & Horizontal Engines Topology' : 'GopherForge v2.5.0 全平台与横向引擎拓扑图'">
      <defs>
        <marker id="gf-arr" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-fill" />
        </marker>
        <marker id="gf-arr-brand" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-brand" />
        </marker>
        <marker id="gf-arr-amber" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-amber" />
        </marker>
      </defs>

      <!-- Row 1: Clients -->
      <rect x="140" y="14" width="680" height="52" rx="11" class="gf-box gf-box-brand" />
      <text x="480" y="36" text-anchor="middle" class="gf-t-title">{{ en ? 'Web Admin Console · Mobile /m PWA · Multi-Platform IM SDKs · WebPhone' : 'Web 管理控制台 · 移动端 /m PWA · 全端 IM SDK · WebRTC 软电话' }}</text>
      <text x="480" y="54" text-anchor="middle" class="gf-t-mono">React 19 · Vite 8 · AntD 6 · WS Protocol v2 · sip.js</text>

      <!-- Edges: Clients -> Edge -->
      <path d="M 350 66 L 350 96" class="gf-edge gf-edge-brand" marker-end="url(#gf-arr-brand)" />
      <text x="340" y="85" text-anchor="end" class="gf-t-edge">HTTP / SSE / WS v2</text>
      <path d="M 760 66 L 760 96" class="gf-edge gf-edge-amber gf-dashed" marker-end="url(#gf-arr-amber)" />
      <text x="772" y="85" text-anchor="start" class="gf-t-edge">SIP / WSS / WebRTC</text>

      <!-- Row 2: Traefik & Kamailio SBC -->
      <rect x="24" y="98" width="600" height="60" rx="11" class="gf-box gf-box-brand" />
      <text x="324" y="122" text-anchor="middle" class="gf-t-title">{{ en ? 'Traefik v3 Edge Gateway (:8000 · ACME TLS · 100 req/s)' : 'Traefik v3 统一网关 (:8000 · ACME TLS · 单 IP 限流)' }}</text>
      <text x="324" y="142" text-anchor="middle" class="gf-t-mono">auth-sanitize · auth-chain ForwardAuth · internal-api-deny (403)</text>

      <rect x="644" y="98" width="292" height="60" rx="11" class="gf-box gf-box-amber" />
      <text x="790" y="122" text-anchor="middle" class="gf-t-title">{{ en ? 'Kamailio 5.8 SBC + rtpengine' : 'Kamailio 5.8 Edge SBC + rtpengine' }}</text>
      <text x="790" y="142" text-anchor="middle" class="gf-t-mono">topoh · DTLS-SRTP ↔ RTP · Stateless FS</text>

      <!-- Edges: Traefik -> Services -->
      <path d="M 180 158 L 180 190" class="gf-edge gf-edge-brand" marker-end="url(#gf-arr-brand)" />
      <path d="M 410 158 L 410 190" class="gf-edge gf-edge-brand" marker-end="url(#gf-arr-brand)" />
      <path d="M 556 158 L 556 176 L 818 176 L 818 190" class="gf-edge gf-edge-brand" marker-end="url(#gf-arr-brand)" />

      <!-- Row 3: Core + 5 Horizontal Engines -->
      <rect x="24" y="192" width="292" height="114" rx="11" class="gf-box" />
      <rect x="25" y="202" width="3" height="94" rx="1.5" class="gf-bar-brand" />
      <text x="40" y="216" class="gf-t-title">{{ en ? 'Platform Core (7 Services · 2+ HA)' : '核心平台底座（7 服务 · 2+ HA）' }}</text>
      <text x="40" y="236" class="gf-t-sub">monitor (:8081) · auth (:8082) · identity (:8083)</text>
      <text x="40" y="254" class="gf-t-sub">system (:8084) · audit (:8085) · file (:8086)</text>
      <text x="40" y="272" class="gf-t-sub">notify (:8095) · migrator (000001–000104)</text>
      <text x="40" y="294" class="gf-t-mono">{{ en ? 'Optional dual-mode allinone-core (6-in-1)' : '可选双模 allinone-core（6 核合一）' }}</text>

      <rect x="332" y="192" width="186" height="52" rx="10" class="gf-box" />
      <text x="344" y="214" class="gf-t-title">ai-service (:8087)</text>
      <text x="344" y="232" class="gf-t-mono">Model Fabric · Kernel v4</text>

      <rect x="530" y="192" width="186" height="52" rx="10" class="gf-box" />
      <text x="542" y="214" class="gf-t-title">im-service (:8088)</text>
      <text x="542" y="232" class="gf-t-mono">WS v2 · Centrifugo/Sink</text>

      <rect x="728" y="192" width="208" height="52" rx="10" class="gf-box" />
      <text x="740" y="214" class="gf-t-title">bpm (:8096) / ticket (:8094)</text>
      <text x="740" y="232" class="gf-t-mono">{{ en ? 'Workflows & SLA Engine' : '审批流与工单 SLA 引擎' }}</text>

      <rect x="332" y="254" width="604" height="52" rx="10" class="gf-box gf-box-amber" />
      <text x="344" y="276" class="gf-t-title">cc-service (:8089) ◄──► freeswitch-cc (control-api :8090 · Kamailio SBC · Stateless FS)</text>
      <text x="344" y="294" class="gf-t-mono">VoiceGW · AI Voicebot (&lt;50ms Barge-In) · Redis Distributed ACD · Redis Pub/Sub WS Hub</text>

      <!-- Kamailio -> CC/FS edge -->
      <path d="M 902 158 L 902 170 L 948 170 L 948 280 L 938 280" class="gf-edge gf-edge-amber" marker-end="url(#gf-arr-amber)" />

      <!-- East-west zero-trust bar -->
      <rect x="24" y="318" width="912" height="28" rx="8" class="gf-bus" />
      <text x="480" y="336" text-anchor="middle" class="gf-t-bus">
        {{ en
          ? 'East-West Zero-Trust: gRPC Mutual TLS Hot Rotation (:9081–:9087) · GRPC_INTERNAL_TOKEN · Reflection Off · leader.RunSingleton HA'
          : '东西向零信任总线：内部 gRPC 双向 mTLS 热轮转 (:9081–:9087) · GRPC_INTERNAL_TOKEN · 生产禁反射 · leader.RunSingleton 选主' }}
      </text>

      <!-- Edges: Services -> Data -->
      <path d="M 180 346 L 180 368" class="gf-edge" marker-end="url(#gf-arr)" />
      <path d="M 480 346 L 480 368" class="gf-edge" marker-end="url(#gf-arr)" />
      <path d="M 780 346 L 780 368" class="gf-edge" marker-end="url(#gf-arr)" />

      <!-- Row 4: Data Plane -->
      <rect x="24" y="370" width="320" height="62" rx="11" class="gf-box gf-box-emerald" />
      <text x="38" y="394" class="gf-t-title">PostgreSQL 18 + pgvector</text>
      <text x="38" y="414" class="gf-t-mono">7/7 FORCE RLS strict · 9 Schemas · gak_rt_*</text>

      <rect x="358" y="370" width="276" height="62" rx="11" class="gf-box gf-box-emerald" />
      <text x="372" y="394" class="gf-t-title">Redis 8 Sentinel</text>
      <text x="372" y="414" class="gf-t-mono">L1 Invalidation · WS Tickets · Leader · ACD</text>

      <rect x="648" y="370" width="288" height="62" rx="11" class="gf-box" />
      <text x="662" y="394" class="gf-t-title">NATS JetStream · MinIO/S3 · Helm</text>
      <text x="662" y="414" class="gf-t-mono">Audit Outbox · IM Sink · cert-manager mTLS</text>
    </svg>

    <!-- FreeSWITCH Call Center Topology -->
    <svg v-else viewBox="0 0 960 400" class="gf-diagram-svg" role="img"
      :aria-label="en ? 'FreeSWITCH Call Center Signaling & Media Architecture' : 'FreeSWITCH 呼叫中心信令与媒体架构图'">
      <defs>
        <marker id="cc-arr" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-fill" />
        </marker>
        <marker id="cc-arr-brand" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-brand" />
        </marker>
        <marker id="cc-arr-amber" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-amber" />
        </marker>
      </defs>

      <!-- Left: Endpoints -->
      <rect x="20" y="30" width="200" height="128" rx="11" class="gf-box gf-box-brand" />
      <text x="34" y="58" class="gf-t-title">{{ en ? 'Telephony Endpoints' : '语音与坐席终端' }}</text>
      <text x="34" y="80" class="gf-t-sub">{{ en ? '· WebRTC WebPhone (sip.js)' : '· 浏览器 WebRTC 软电话' }}</text>
      <text x="34" y="100" class="gf-t-sub">{{ en ? '· Hardware SIP Phones' : '· 企业 SIP 话机 / 分机' }}</text>
      <text x="34" y="120" class="gf-t-sub">{{ en ? '· Carrier SIP Trunks (DID)' : '· 运营商 SIP 中继线' }}</text>
      <text x="34" y="144" class="gf-t-mono">SIP TLS / WSS · DTLS-SRTP</text>

      <!-- Edge SBC & rtpengine -->
      <rect x="278" y="20" width="270" height="64" rx="11" class="gf-box gf-box-amber" />
      <text x="292" y="44" class="gf-t-title">Kamailio 5.8 Edge SBC</text>
      <text x="292" y="64" class="gf-t-mono">5060/5061/7443 · topoh · dispatcher</text>

      <rect x="278" y="108" width="270" height="60" rx="11" class="gf-box gf-box-amber" />
      <text x="292" y="132" class="gf-t-title">{{ en ? 'rtpengine Media Anchor' : 'rtpengine 媒体锚定' }}</text>
      <text x="292" y="152" class="gf-t-mono">DTLS-SRTP ↔ RTP · ng :22222</text>

      <!-- Stateless FreeSWITCH Cluster -->
      <rect x="614" y="20" width="326" height="148" rx="11" class="gf-box gf-box-amber" />
      <text x="628" y="48" class="gf-t-title">{{ en ? 'Stateless FreeSWITCH Cluster' : '无状态 FreeSWITCH 媒体节点池' }}</text>
      <text x="628" y="70" class="gf-t-sub">{{ en ? '· Private subnet only (no public IP)' : '· 内网隔离部署（不直接暴露公网）' }}</text>
      <text x="628" y="90" class="gf-t-sub">· mod_xml_curl (directory / config / dialplan)</text>
      <text x="628" y="110" class="gf-t-sub">· Full-Event JSON ESL + bgapi</text>
      <text x="628" y="130" class="gf-t-sub">· mod_audio_stream (HMAC-SHA256 WS)</text>
      <text x="628" y="152" class="gf-t-mono">Stereo Recording · RFC TURN / coturn</text>

      <!-- Control Plane: control-api & cc-service -->
      <rect x="614" y="216" width="326" height="68" rx="11" class="gf-box" />
      <text x="628" y="242" class="gf-t-title">freeswitch-cc control-api (:8090)</text>
      <text x="628" y="264" class="gf-t-mono">{{ en ? 'Multi-Node ESL Pool · /v1/fs-xml · HMAC Webhooks' : '多节点 ESL 池 · /v1/fs-xml · HMAC 话单回调' }}</text>

      <rect x="20" y="216" width="528" height="68" rx="11" class="gf-box gf-box-brand" />
      <text x="36" y="242" class="gf-t-title">cc-service (:8089 · 2+ HA · CC_DB_SCOPE=strict)</text>
      <text x="36" y="264" class="gf-t-mono">Redis Distributed ACD · Predictive Dialer · VoiceGW/Voicebot · cc:hub:events WS</text>

      <!-- Bottom: Infra & Cross-Engines -->
      <rect x="20" y="324" width="452" height="58" rx="11" class="gf-box gf-box-emerald" />
      <text x="36" y="348" class="gf-t-title">PostgreSQL (cc_svc) · Redis 8 · MinIO / S3</text>
      <text x="36" y="368" class="gf-t-mono">gak_rt_cc FORCE RLS · ACD/Leader · Range 206 Recordings</text>

      <rect x="492" y="324" width="448" height="58" rx="11" class="gf-box" />
      <text x="508" y="348" class="gf-t-title">{{ en ? 'AI Kernel · IM Omnichannel · Ticket · Notify' : 'AI Agent Kernel · IM 全渠道 · 工单 · 通知中心' }}</text>
      <text x="508" y="368" class="gf-t-mono">{{ en ? 'SSE Copilot · KB Assist · Auto-Ticket · Click-to-Dial' : '实时话术副驾驶 · 自动建单 · 并发槽位门控 · 点击外呼' }}</text>

      <!-- Arrows -->
      <path d="M 220 56 L 276 56" class="gf-edge gf-edge-brand" marker-end="url(#cc-arr-brand)" />
      <text x="248" y="48" text-anchor="middle" class="gf-t-edge">SIP/WSS</text>

      <path d="M 220 138 L 276 138" class="gf-edge gf-edge-amber gf-dashed" marker-end="url(#cc-arr-amber)" />
      <text x="248" y="130" text-anchor="middle" class="gf-t-edge">SRTP</text>

      <path d="M 412 84 L 412 106" class="gf-edge gf-edge-amber" marker-start="url(#cc-arr-amber)" marker-end="url(#cc-arr-amber)" />
      <text x="422" y="99" class="gf-t-edge">ng :22222</text>

      <path d="M 548 52 L 612 52" class="gf-edge gf-edge-amber" marker-end="url(#cc-arr-amber)" />
      <text x="580" y="44" text-anchor="middle" class="gf-t-edge">dispatch</text>

      <path d="M 548 138 L 612 138" class="gf-edge gf-edge-amber gf-dashed" marker-end="url(#cc-arr-amber)" />
      <text x="580" y="130" text-anchor="middle" class="gf-t-edge">RTP</text>

      <path d="M 777 168 L 777 214" class="gf-edge" marker-start="url(#cc-arr)" marker-end="url(#cc-arr)" />
      <text x="786" y="196" class="gf-t-edge">xml_curl / ESL</text>

      <path d="M 614 154 L 580 154 L 580 192 L 320 192 L 320 214" class="gf-edge gf-edge-brand" marker-end="url(#cc-arr-brand)" />
      <text x="448" y="186" text-anchor="middle" class="gf-t-edge">mod_audio_stream (HMAC WS)</text>

      <path d="M 612 250 L 550 250" class="gf-edge gf-edge-brand" marker-start="url(#cc-arr-brand)" marker-end="url(#cc-arr-brand)" />
      <text x="581" y="242" text-anchor="middle" class="gf-t-edge">HMAC</text>

      <path d="M 240 284 L 240 322" class="gf-edge" marker-end="url(#cc-arr)" />
      <path d="M 480 284 L 480 304 L 680 304 L 680 322" class="gf-edge gf-edge-brand" marker-start="url(#cc-arr-brand)" marker-end="url(#cc-arr-brand)" />
    </svg>
  </figure>
</template>

<style scoped>
.gf-diagram-card {
  margin: 20px 0 24px;
  padding: 14px;
  border-radius: 14px;
  border: 1px solid var(--vp-c-divider);
  background: var(--vp-c-bg-soft);
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.06);
  overflow: hidden;
}
.gf-diagram-svg {
  display: block;
  width: 100%;
  height: auto;
  font-family: var(--vp-font-family-base);
  font-variant-numeric: tabular-nums;
}
.gf-box {
  fill: var(--vp-c-bg);
  stroke: var(--vp-c-divider);
  stroke-width: 1.15;
}
.gf-box-brand {
  stroke: color-mix(in srgb, var(--vp-c-brand-1), var(--vp-c-divider) 55%);
}
.gf-box-amber {
  stroke: color-mix(in srgb, #f59e0b, var(--vp-c-divider) 55%);
}
.gf-box-emerald {
  stroke: color-mix(in srgb, #10b981, var(--vp-c-divider) 55%);
}
.gf-bar-brand {
  fill: var(--vp-c-brand-1);
}
.gf-bus {
  fill: var(--vp-c-brand-soft);
  stroke: color-mix(in srgb, var(--vp-c-brand-1), transparent 65%);
  stroke-width: 1;
}
.gf-t-title {
  font-size: 13px;
  font-weight: 700;
  fill: var(--vp-c-text-1);
}
.gf-t-sub {
  font-size: 11.5px;
  font-weight: 500;
  fill: var(--vp-c-text-2);
}
.gf-t-mono {
  font-family: var(--vp-font-family-mono);
  font-size: 10.5px;
  font-weight: 600;
  fill: var(--vp-c-text-3);
}
.gf-t-bus {
  font-family: var(--vp-font-family-mono);
  font-size: 11px;
  font-weight: 650;
  fill: var(--vp-c-brand-1);
}
.gf-t-edge {
  font-family: var(--vp-font-family-mono);
  font-size: 10px;
  font-weight: 600;
  fill: var(--vp-c-text-3);
}
.gf-edge {
  fill: none;
  stroke: var(--vp-c-text-3);
  stroke-width: 1.35;
  stroke-linecap: round;
  stroke-linejoin: round;
}
.gf-edge-brand { stroke: var(--vp-c-brand-1); }
.gf-edge-amber { stroke: #d97706; }
:global(.dark) .gf-edge-amber { stroke: #fbbf24; }
.gf-dashed { stroke-dasharray: 5 4; }
.gf-arrow-fill { fill: var(--vp-c-text-3); }
.gf-arrow-brand { fill: var(--vp-c-brand-1); }
.gf-arrow-amber { fill: #d97706; }
:global(.dark) .gf-arrow-amber { fill: #fbbf24; }
</style>
