<script setup lang="ts">
import { computed } from 'vue'
import { useData } from 'vitepress'

const props = defineProps<{
  variant:
    | 'platform'
    | 'cc'
    | 'kubernetes'
    | 'ai'
    | 'im'
    | 'security'
    | 'rls'
    | 'ticket'
    | 'notify'
    | 'bpm'
    | 'system'
    | 'file'
    | 'excel'
    | 'auth'
    | 'rbac'
    | 'tenant'
    | 'audit'
    | 'observability'
    | 'codegen'
}>()

const { lang } = useData()
const en = computed(() => lang.value.startsWith('en'))

const figureLabel = computed(() => {
  switch (props.variant) {
    case 'cc':
      return en.value ? 'FreeSWITCH Call Center Signaling & Media Architecture' : 'FreeSWITCH 呼叫中心信令与媒体架构图'
    case 'kubernetes':
      return en.value ? 'GopherForge v2.5.0 Dual-Mode Kubernetes & Helm Zero-Trust Topology' : 'GopherForge v2.5.0 双模 Kubernetes Helm 零信任集群拓扑'
    case 'ai':
      return en.value ? 'GopherForge AI Agent Infra (Model Fabric, Kernel v4, RAG v2) Architecture' : 'GopherForge AI Agent 基座（Model Fabric / Kernel v4 / RAG v2）架构图'
    case 'im':
      return en.value ? 'GopherForge IM Million-Scale 3-Tier Real-Time Architecture' : 'GopherForge IM 百万级三档实时通信架构图'
    case 'security':
      return en.value ? 'GopherForge Zero-Trust Gateway, Auth v2 & Internal gRPC mTLS Chain' : 'GopherForge 零信任网关鉴权、Auth v2 与内部 gRPC 双向 mTLS 链路'
    case 'rls':
      return en.value ? 'GopherForge 3-Layer Fail-Closed Multi-Tenant Isolation & 7/7 PostgreSQL FORCE RLS' : 'GopherForge 三层 Fail-Closed 多租户隔离与 7/7 PostgreSQL FORCE RLS 架构'
    case 'ticket':
      return en.value ? 'GopherForge Ticket & SLA Escalation Engine Architecture' : 'GopherForge 工单与 SLA 锁安全升级引擎架构图'
    case 'notify':
      return en.value ? 'GopherForge Notification Hub Transactional Outbox Delivery Pipeline' : 'GopherForge 通知中心事务外发箱多渠道投递链路'
    case 'bpm':
      return en.value ? 'GopherForge Native Go BPM Approval Workflow Engine Architecture' : 'GopherForge 自研 Go BPM 审批流引擎架构图'
    case 'system':
      return en.value ? 'GopherForge System Config Hot-Reload, Edge ACME TLS & Webhook Ops Topology' : 'GopherForge 系统配置热生效、ACME 边缘证书与 Webhook 运营架构图'
    case 'file':
      return en.value ? 'GopherForge File Service 5MB Resumable Chunked Upload & Storage Pipeline' : 'GopherForge 文件服务 5MB 断点续传、秒传去重与多存储架构图'
    case 'excel':
      return en.value ? 'GopherForge Bounded Streaming Excel/CSV Export & Partial-Success Import Pipeline' : 'GopherForge 有界流式 Excel/CSV 导出与部分成功导入架构图'
    case 'auth':
      return en.value ? 'GopherForge Auth v2 Identity, OAuth2/OIDC, Step-Up & ForwardAuth Chain' : 'GopherForge Auth v2 多因子认证、OAuth2/OIDC、Step-Up 与统一验签链路'
    case 'rbac':
      return en.value ? 'GopherForge identity-service RBAC, 6-Tier DataScope, HR Org Chart & Permission Trace Architecture' : 'GopherForge identity-service RBAC、6 档数据范围、HR 组织架构与权限诊断架构图'
    case 'tenant':
      return en.value ? 'GopherForge Multi-Tenant Lifecycle, Package Quota Ceiling & 7/7 FORCE RLS Architecture' : 'GopherForge 多租户生命周期、套餐权限上限与 7/7 FORCE RLS 隔离架构图'
    case 'audit':
      return en.value ? 'GopherForge audit-service Async Outbox, SHA-256 Hash Chain, Webhooks & Compliance Export Architecture' : 'GopherForge audit-service 异步外发箱、SHA-256 防篡改哈希链、Webhook 与合规导出架构图'
    case 'observability':
      return en.value ? 'GopherForge Observability Stack, Traefik Gateway Governance, Prometheus/Grafana & OTel Topology' : 'GopherForge 监控可观测栈、Traefik 网关治理、Prometheus/Grafana 与 OTel 拓扑图'
    case 'codegen':
      return en.value ? 'GopherForge Code Generator Schema Introspection, Guarded Delivery & Full-Stack Output Pipeline' : 'GopherForge 代码生成器表结构反射、安全交付与全栈产物流水线'
    default:
      return en.value ? 'GopherForge v2.5.0 Platform & Horizontal Engines Topology' : 'GopherForge v2.5.0 全平台与横向引擎拓扑图'
  }
})
</script>

<template>
  <figure class="gf-diagram-card" :aria-label="figureLabel">
    <!-- 1. Platform Overview Topology -->
    <svg v-if="variant === 'platform'" viewBox="0 0 960 446" class="gf-diagram-svg" role="img" :aria-label="figureLabel">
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

      <rect x="140" y="14" width="680" height="52" rx="11" class="gf-box gf-box-brand" />
      <text x="480" y="36" text-anchor="middle" class="gf-t-title">{{ en ? 'Web Admin Console · Mobile /m PWA · Multi-Platform IM SDKs · WebPhone' : 'Web 管理控制台 · 移动端 /m PWA · 全端 IM SDK · WebRTC 软电话' }}</text>
      <text x="480" y="54" text-anchor="middle" class="gf-t-mono">React 19 · Vite 8 · AntD 6 · WS Protocol v2 · sip.js</text>

      <path d="M 350 66 L 350 96" class="gf-edge gf-edge-brand" marker-end="url(#gf-arr-brand)" />
      <text x="340" y="85" text-anchor="end" class="gf-t-edge">HTTP / SSE / WS v2</text>
      <path d="M 760 66 L 760 96" class="gf-edge gf-edge-amber gf-dashed" marker-end="url(#gf-arr-amber)" />
      <text x="772" y="85" text-anchor="start" class="gf-t-edge">SIP / WSS / WebRTC</text>

      <rect x="24" y="98" width="600" height="60" rx="11" class="gf-box gf-box-brand" />
      <text x="324" y="122" text-anchor="middle" class="gf-t-title">{{ en ? 'Traefik v3 Edge Gateway (:8000 · ACME TLS · 100 req/s)' : 'Traefik v3 统一网关 (:8000 · ACME TLS · 单 IP 限流)' }}</text>
      <text x="324" y="142" text-anchor="middle" class="gf-t-mono">auth-sanitize · auth-chain ForwardAuth · internal-api-deny (403)</text>

      <rect x="644" y="98" width="292" height="60" rx="11" class="gf-box gf-box-amber" />
      <text x="790" y="122" text-anchor="middle" class="gf-t-title">{{ en ? 'Kamailio 5.8 SBC + rtpengine' : 'Kamailio 5.8 Edge SBC + rtpengine' }}</text>
      <text x="790" y="142" text-anchor="middle" class="gf-t-mono">topoh · DTLS-SRTP ↔ RTP · Stateless FS</text>

      <path d="M 180 158 L 180 190" class="gf-edge gf-edge-brand" marker-end="url(#gf-arr-brand)" />
      <path d="M 410 158 L 410 190" class="gf-edge gf-edge-brand" marker-end="url(#gf-arr-brand)" />
      <path d="M 556 158 L 556 176 L 818 176 L 818 190" class="gf-edge gf-edge-brand" marker-end="url(#gf-arr-brand)" />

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

      <path d="M 902 158 L 902 170 L 948 170 L 948 280 L 938 280" class="gf-edge gf-edge-amber" marker-end="url(#gf-arr-amber)" />

      <rect x="24" y="318" width="912" height="28" rx="8" class="gf-bus" />
      <text x="480" y="336" text-anchor="middle" class="gf-t-bus">
        {{ en
          ? 'East-West Zero-Trust: gRPC Mutual TLS Hot Rotation (:9081–:9087) · GRPC_INTERNAL_TOKEN · Reflection Off · leader.RunSingleton HA'
          : '东西向零信任总线：内部 gRPC 双向 mTLS 热轮转 (:9081–:9087) · GRPC_INTERNAL_TOKEN · 生产禁反射 · leader.RunSingleton 选主' }}
      </text>

      <path d="M 180 346 L 180 368" class="gf-edge" marker-end="url(#gf-arr)" />
      <path d="M 480 346 L 480 368" class="gf-edge" marker-end="url(#gf-arr)" />
      <path d="M 780 346 L 780 368" class="gf-edge" marker-end="url(#gf-arr)" />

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

    <!-- 2. FreeSWITCH Call Center Topology -->
    <svg v-else-if="variant === 'cc'" viewBox="0 0 960 400" class="gf-diagram-svg" role="img" :aria-label="figureLabel">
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

      <rect x="20" y="30" width="200" height="128" rx="11" class="gf-box gf-box-brand" />
      <text x="34" y="58" class="gf-t-title">{{ en ? 'Telephony Endpoints' : '语音与坐席终端' }}</text>
      <text x="34" y="80" class="gf-t-sub">{{ en ? '· WebRTC WebPhone (sip.js)' : '· 浏览器 WebRTC 软电话' }}</text>
      <text x="34" y="100" class="gf-t-sub">{{ en ? '· Hardware SIP Phones' : '· 企业 SIP 话机 / 分机' }}</text>
      <text x="34" y="120" class="gf-t-sub">{{ en ? '· Carrier SIP Trunks (DID)' : '· 运营商 SIP 中继线' }}</text>
      <text x="34" y="144" class="gf-t-mono">SIP TLS / WSS · DTLS-SRTP</text>

      <rect x="278" y="20" width="270" height="64" rx="11" class="gf-box gf-box-amber" />
      <text x="292" y="44" class="gf-t-title">Kamailio 5.8 Edge SBC</text>
      <text x="292" y="64" class="gf-t-mono">5060/5061/7443 · topoh · dispatcher</text>

      <rect x="278" y="108" width="270" height="60" rx="11" class="gf-box gf-box-amber" />
      <text x="292" y="132" class="gf-t-title">{{ en ? 'rtpengine Media Anchor' : 'rtpengine 媒体锚定' }}</text>
      <text x="292" y="152" class="gf-t-mono">DTLS-SRTP ↔ RTP · ng :22222</text>

      <rect x="614" y="20" width="326" height="148" rx="11" class="gf-box gf-box-amber" />
      <text x="628" y="48" class="gf-t-title">{{ en ? 'Stateless FreeSWITCH Cluster' : '无状态 FreeSWITCH 媒体节点池' }}</text>
      <text x="628" y="70" class="gf-t-sub">{{ en ? '· Private subnet only (no public IP)' : '· 内网隔离部署（不直接暴露公网）' }}</text>
      <text x="628" y="90" class="gf-t-sub">· mod_xml_curl (directory / config / dialplan)</text>
      <text x="628" y="110" class="gf-t-sub">· Full-Event JSON ESL + bgapi</text>
      <text x="628" y="130" class="gf-t-sub">· mod_audio_stream (HMAC-SHA256 WS)</text>
      <text x="628" y="152" class="gf-t-mono">Stereo Recording · RFC TURN / coturn</text>

      <rect x="614" y="216" width="326" height="68" rx="11" class="gf-box" />
      <text x="628" y="242" class="gf-t-title">freeswitch-cc control-api (:8090)</text>
      <text x="628" y="264" class="gf-t-mono">{{ en ? 'Multi-Node ESL Pool · /v1/fs-xml · HMAC Webhooks' : '多节点 ESL 池 · /v1/fs-xml · HMAC 话单回调' }}</text>

      <rect x="20" y="216" width="528" height="68" rx="11" class="gf-box gf-box-brand" />
      <text x="36" y="242" class="gf-t-title">cc-service (:8089 · 2+ HA · CC_DB_SCOPE=strict)</text>
      <text x="36" y="264" class="gf-t-mono">Redis Distributed ACD · Predictive Dialer · VoiceGW/Voicebot · cc:hub:events WS</text>

      <rect x="20" y="324" width="452" height="58" rx="11" class="gf-box gf-box-emerald" />
      <text x="36" y="348" class="gf-t-title">PostgreSQL (cc_svc) · Redis 8 · MinIO / S3</text>
      <text x="36" y="368" class="gf-t-mono">gak_rt_cc FORCE RLS · ACD/Leader · Range 206 Recordings</text>

      <rect x="492" y="324" width="448" height="58" rx="11" class="gf-box" />
      <text x="508" y="348" class="gf-t-title">{{ en ? 'AI Kernel · IM Omnichannel · Ticket · Notify' : 'AI Agent Kernel · IM 全渠道 · 工单 · 通知中心' }}</text>
      <text x="508" y="368" class="gf-t-mono">{{ en ? 'SSE Copilot · KB Assist · Auto-Ticket · Click-to-Dial' : '实时话术副驾驶 · 自动建单 · 并发槽位门控 · 点击外呼' }}</text>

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

    <!-- 3. Kubernetes Dual-Mode Helm Zero-Trust Topology -->
    <svg v-else-if="variant === 'kubernetes'" viewBox="0 0 960 420" class="gf-diagram-svg" role="img" :aria-label="figureLabel">
      <defs>
        <marker id="k8-arr" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-fill" />
        </marker>
        <marker id="k8-arr-brand" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-brand" />
        </marker>
        <marker id="k8-arr-emerald" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-emerald" />
        </marker>
      </defs>

      <!-- Ingress Layer -->
      <rect x="24" y="14" width="600" height="60" rx="11" class="gf-box gf-box-brand" />
      <text x="324" y="38" text-anchor="middle" class="gf-t-title">{{ en ? 'Traefik Ingress / IngressRoute (Edge TLS + Auth Chain)' : 'Traefik Ingress / IngressRoute（边缘 TLS + 鉴权链）' }}</text>
      <text x="324" y="57" text-anchor="middle" class="gf-t-mono">auth-sanitize · auth-verify · internal-api-deny (403 on /api/v1/*/internal/*)</text>

      <rect x="644" y="14" width="292" height="60" rx="11" class="gf-box gf-box-emerald" />
      <text x="790" y="38" text-anchor="middle" class="gf-t-title">cert-manager (templates/grpc-mtls.yaml)</text>
      <text x="790" y="57" text-anchor="middle" class="gf-t-mono">{{ en ? 'Self-Bootstrapped CA · Auto-Rotating Leaf Certs' : '自举内部 CA · 90 天证书自动续期（免重启热加载）' }}</text>

      <!-- Namespace Frame -->
      <rect x="16" y="96" width="928" height="222" rx="14" class="gf-zone" />
      <text x="32" y="116" class="gf-t-mono">NAMESPACE: go-admin-kit · NetworkPolicy (HTTP from Ingress only · gRPC :9081–:9087 Intra-NS only)</text>

      <!-- Pre-upgrade Hook -->
      <rect x="32" y="130" width="206" height="82" rx="10" class="gf-box" />
      <text x="44" y="152" class="gf-t-title">migrator Job (Helm Hook)</text>
      <text x="44" y="172" class="gf-t-sub">{{ en ? 'pre-install / pre-upgrade' : 'pre-install / pre-upgrade 钩子' }}</text>
      <text x="44" y="192" class="gf-t-mono">Goose 000001–000104 · Lock</text>

      <!-- Dual-mode workloads -->
      <rect x="254" y="130" width="352" height="82" rx="10" class="gf-box gf-box-brand" />
      <rect x="255" y="140" width="3" height="62" rx="1.5" class="gf-bar-brand" />
      <text x="270" y="152" class="gf-t-title">{{ en ? 'topology.mode=allinone | microservices' : '双模切换：topology.mode=allinone | microservices' }}</text>
      <text x="270" y="172" class="gf-t-sub">{{ en ? 'allinone-core (2–10 HPA, PDB≥2) OR 6 Core Deployments' : 'allinone-core（2–10 HPA / PDB≥2）或 6 独立核心 Deployment' }}</text>
      <text x="270" y="192" class="gf-t-mono">16-Shard L1 Cache · /etc/gak/grpc-tls (mtime reload)</text>

      <!-- Business Engines + Frontend -->
      <rect x="622" y="130" width="306" height="82" rx="10" class="gf-box" />
      <text x="634" y="152" class="gf-t-title">{{ en ? '6 Engines & Frontend (2+ HA + PDB)' : '6 独立引擎与前端（2+ HA + PDB）' }}</text>
      <text x="634" y="172" class="gf-t-sub">ai · im · cc · ticket · notify · bpm · nginx web</text>
      <text x="634" y="192" class="gf-t-mono">leader.RunSingleton · HPA · Anti-Affinity</text>

      <!-- Zero-Trust & Secret Strip inside Namespace -->
      <rect x="32" y="226" width="896" height="36" rx="9" class="gf-bus" />
      <text x="480" y="249" text-anchor="middle" class="gf-t-bus">
        {{ en
          ? 'security.existingSecret (Vault / ESO) · GRPC_AUTH_REQUIRED=1 · GRPC_TLS_REQUIRED=1 · GAK_SCHEMA_MODE=verify'
          : 'security.existingSecret (Vault / ESO) · GRPC_AUTH_REQUIRED=1 · 双向 mTLS 零重启热轮转 · GAK_SCHEMA_MODE=verify' }}
      </text>

      <!-- Observability Strip -->
      <rect x="32" y="272" width="896" height="34" rx="9" class="gf-box" />
      <text x="480" y="293" text-anchor="middle" class="gf-t-mono">
        {{ en
          ? 'Observability: Prometheus ServiceMonitor (15s scrape) · OpenTelemetry OTLP (5% prod sample) · Grafana Core / CC MOS / IM SLO'
          : '可观测面：Prometheus ServiceMonitor (15s 采集) · OpenTelemetry OTLP (5% 采样) · Grafana 核心 / CC MOS / IM SLO 看板' }}
      </text>

      <!-- External Managed Data Plane -->
      <rect x="24" y="344" width="320" height="62" rx="11" class="gf-box gf-box-emerald" />
      <text x="38" y="368" class="gf-t-title">PostgreSQL 18 (SSL require)</text>
      <text x="38" y="388" class="gf-t-mono">7 × gak_rt_* Roles · 7/7 FORCE RLS strict</text>

      <rect x="360" y="344" width="280" height="62" rx="11" class="gf-box gf-box-emerald" />
      <text x="374" y="368" class="gf-t-title">Redis 8 Sentinel (3-Node)</text>
      <text x="374" y="388" class="gf-t-mono">L1 Invalidation · Leader Leases · CC Hub</text>

      <rect x="656" y="344" width="280" height="62" rx="11" class="gf-box" />
      <text x="670" y="368" class="gf-t-title">NATS JetStream · S3 / MinIO</text>
      <text x="670" y="388" class="gf-t-mono">Audit Receipts · IM Sink · Presigned S3</text>

      <!-- Edges -->
      <path d="M 324 74 L 324 128" class="gf-edge gf-edge-brand" marker-end="url(#k8-arr-brand)" />
      <path d="M 790 74 L 790 128" class="gf-edge gf-edge-emerald gf-dashed" marker-end="url(#k8-arr-emerald)" />
      <path d="M 180 318 L 180 342" class="gf-edge gf-edge-emerald" marker-end="url(#k8-arr-emerald)" />
      <path d="M 500 318 L 500 342" class="gf-edge gf-edge-emerald" marker-end="url(#k8-arr-emerald)" />
      <path d="M 796 318 L 796 342" class="gf-edge" marker-end="url(#k8-arr)" />
    </svg>

    <!-- 4. AI Agent Infra Topology -->
    <svg v-else-if="variant === 'ai'" viewBox="0 0 960 396" class="gf-diagram-svg" role="img" :aria-label="figureLabel">
      <defs>
        <marker id="ai-arr" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-fill" />
        </marker>
        <marker id="ai-arr-brand" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-brand" />
        </marker>
      </defs>

      <!-- Callers -->
      <rect x="24" y="14" width="290" height="54" rx="10" class="gf-box gf-box-brand" />
      <text x="38" y="36" class="gf-t-title">{{ en ? 'Console · Direct Agent Chat · Studio' : '控制台 · 直连 Agent · Studio 画布' }}</text>
      <text x="38" y="54" class="gf-t-mono">Traefik auth-chain · SSE Stream</text>

      <rect x="334" y="14" width="292" height="54" rx="10" class="gf-box gf-box-brand" />
      <text x="348" y="36" class="gf-t-title">{{ en ? 'External OpenAI / A2A SDKs' : '外部多协议网关与 A2A SDK' }}</text>
      <text x="348" y="54" class="gf-t-mono">/v1/* · sk-gf-* API Key · ai_quotas</text>

      <rect x="646" y="14" width="290" height="54" rx="10" class="gf-box" />
      <text x="660" y="36" class="gf-t-title">{{ en ? 'Internal Engines (bpm/im/cc/ticket)' : '内部引擎调用 (bpm / im / cc / ticket)' }}</text>
      <text x="660" y="54" class="gf-t-mono">AI_INTERNAL_TOKEN (Edge 403 Deny)</text>

      <!-- ai-service core box -->
      <rect x="24" y="96" width="912" height="194" rx="14" class="gf-zone" />
      <text x="40" y="118" class="gf-t-title">ai-service (:8087 HTTP/SSE · :9087 gRPC · 2+ HA · AI_DB_SCOPE=strict)</text>

      <rect x="40" y="132" width="280" height="92" rx="10" class="gf-box gf-box-brand" />
      <text x="52" y="154" class="gf-t-title">Model Fabric (Multi-Active)</text>
      <text x="52" y="174" class="gf-t-sub">OpenAI Responses · Anthropic · Gemini</text>
      <text x="52" y="192" class="gf-t-sub">{{ en ? 'Weighted/Latency Circuit Breaker + Rerank' : '权重/延迟熔断路由 · SSRF 防护 · 重排' }}</text>
      <text x="52" y="212" class="gf-t-mono">AES-256-GCM Keys · Platform-Only ai:model:*</text>

      <rect x="338" y="132" width="286" height="92" rx="10" class="gf-box gf-box-brand" />
      <text x="350" y="154" class="gf-t-title">Agent Kernel v4 + MCP Go SDK</text>
      <text x="350" y="174" class="gf-t-sub">{{ en ? 'Parallel Read Tools · HITL Write Barrier' : '并行只读工具 · HITL 写审批屏障 · 自愈校验' }}</text>
      <text x="350" y="192" class="gf-t-sub">{{ en ? '75% Compaction · Memory · Sub-Agents' : '75% 上下文压缩 · 长期记忆 · 子 Agent 树' }}</text>
      <text x="350" y="212" class="gf-t-mono">Embedded Worker · WorkNotifier · OTel GenAI</text>

      <rect x="642" y="132" width="278" height="92" rx="10" class="gf-box" />
      <text x="654" y="154" class="gf-t-title">RAG v2 + AI DAG Workflow</text>
      <text x="654" y="174" class="gf-t-sub">{{ en ? 'Zero-CGO CJK + 768/1024/1536 HNSW' : '零 CGO 中文分词 + 多维 HNSW 混合检索' }}</text>
      <text x="654" y="192" class="gf-t-sub">{{ en ? 'Chunk-Diff Async Ingest & Vision OCR' : 'Chunk Diff 异步入库/OCR · DAG 编排画布' }}</text>
      <text x="654" y="212" class="gf-t-mono">stable/canary/draft Channels · Eval</text>

      <rect x="40" y="238" width="880" height="36" rx="9" class="gf-bus" />
      <text x="480" y="261" text-anchor="middle" class="gf-t-bus">
        RunStreamHub (Redis Cross-Replica SSE Fan-Out · 0 B/op, 0 allocs/op · Non-Blocking Slow-Client Drop) · leader.RunSingleton
      </text>

      <!-- Data layer -->
      <rect x="24" y="320" width="444" height="60" rx="11" class="gf-box gf-box-emerald" />
      <text x="40" y="344" class="gf-t-title">PostgreSQL 18 + pgvector (ai_svc)</text>
      <text x="40" y="364" class="gf-t-mono">gak_rt_ai FORCE RLS strict · HNSW / GIN · ai_usage_logs</text>

      <rect x="492" y="320" width="444" height="60" rx="11" class="gf-box gf-box-emerald" />
      <text x="508" y="344" class="gf-t-title">Redis 8 · External LLM / Rerank / OCR</text>
      <text x="508" y="364" class="gf-t-mono">RunStreamHub Pub/Sub · WorkNotifier · User-Configured Providers</text>

      <path d="M 169 68 L 169 94" class="gf-edge gf-edge-brand" marker-end="url(#ai-arr-brand)" />
      <path d="M 480 68 L 480 94" class="gf-edge gf-edge-brand" marker-end="url(#ai-arr-brand)" />
      <path d="M 791 68 L 791 94" class="gf-edge" marker-end="url(#ai-arr)" />
      <path d="M 246 290 L 246 318" class="gf-edge" marker-end="url(#ai-arr)" />
      <path d="M 714 290 L 714 318" class="gf-edge" marker-end="url(#ai-arr)" />
    </svg>

    <!-- 5. IM Million-Scale 3-Tier Real-Time Topology -->
    <svg v-else-if="variant === 'im'" viewBox="0 0 960 404" class="gf-diagram-svg" role="img" :aria-label="figureLabel">
      <defs>
        <marker id="im-arr" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-fill" />
        </marker>
        <marker id="im-arr-brand" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-brand" />
        </marker>
      </defs>

      <!-- Clients -->
      <rect x="24" y="14" width="580" height="54" rx="10" class="gf-box gf-box-brand" />
      <text x="40" y="36" class="gf-t-title">{{ en ? '6-Platform IM SDK Monorepo (Web / React / Widget / Miniprogram / iOS / Android)' : '全端 IM SDK Monorepo（Web / React / Widget / 小程序 / iOS / Android）' }}</text>
      <text x="40" y="54" class="gf-t-mono">Protocol v2 (?v=2&amp;ticket=) · Redis Anti-Replay Ticket · sync(after_seq) Gap Recovery</text>

      <rect x="624" y="14" width="312" height="54" rx="10" class="gf-box" />
      <text x="640" y="36" class="gf-t-title">{{ en ? 'Omnichannel Webhooks' : '全渠道 Webhook 接入' }}</text>
      <text x="640" y="54" class="gf-t-mono">{{ en ? 'WeCom / DingTalk / Feishu · HMAC-SHA256' : '企微 / 公众号 / 钉钉 / 飞书 · HMAC-SHA256' }}</text>

      <!-- Edge Transport Tiers -->
      <rect x="24" y="96" width="444" height="56" rx="10" class="gf-box gf-box-brand" />
      <text x="40" y="119" class="gf-t-title">{{ en ? 'S/M Tier: Embedded /im/ws (IM_TRANSPORT=embedded)' : 'S/M 档：内置 /im/ws 网关（IM_TRANSPORT=embedded）' }}</text>
      <text x="40" y="139" class="gf-t-mono">54s Ping / 60s Pong · Slow-Consumer Resync · Graceful Drain</text>

      <rect x="492" y="96" width="444" height="56" rx="10" class="gf-box gf-box-amber" />
      <text x="508" y="119" class="gf-t-title">{{ en ? 'L Tier (1M+): Centrifugo Edge (centrifugo | hybrid)' : 'L 档（百万级）：Centrifugo 边缘集群（centrifugo | hybrid）' }}</text>
      <text x="508" y="139" class="gf-t-mono">/internal/im/centrifugo/* · Zero-Downtime Dual-Write Cutover</text>

      <!-- im-service stateless core -->
      <rect x="24" y="180" width="912" height="106" rx="12" class="gf-box gf-box-brand" />
      <rect x="25" y="190" width="3" height="86" rx="1.5" class="gf-bar-brand" />
      <text x="42" y="206" class="gf-t-title">im-service (im-logic :8088 · Stateless 2+ HA · leader.RunSingleton · IM_DB_SCOPE=strict)</text>
      <text x="42" y="228" class="gf-t-sub">{{ en ? '· Write Path: sync (S/M default) | jetstream (L-tier Redis Lua seq + R3 HotCache → imsink)' : '· 双写路径：sync 直写（S/M 默认）| jetstream 异步削峰（L 档 Redis Lua 序 + R3 热缓存 → imsink）' }}</text>
      <text x="42" y="248" class="gf-t-sub">{{ en ? '· Rich Messaging (reply/edit/reactions/@mentions/delivered cursors) · WebRTC Call Upgrade · Offline Push' : '· 企业富消息（引用/编辑/表情/@提及/双端送达游标）· WebRTC 音视频升级 · APNs/FCM 离线推送' }}</text>
      <text x="42" y="270" class="gf-t-mono">Per-Tenant Lua Rate/Conn Quotas · Cell Directory · 1s Supervisor Coalescing · XSS-Safe Attachment Sandbox</text>

      <!-- Bottom Infra & Integrations -->
      <rect x="24" y="318" width="296" height="68" rx="10" class="gf-box gf-box-emerald" />
      <text x="38" y="342" class="gf-t-title">PostgreSQL (im_svc) + Redis 8</text>
      <text x="38" y="362" class="gf-t-mono">gak_rt_im FORCE RLS · HotCache</text>
      <text x="38" y="378" class="gf-t-mono">Anti-Replay Tickets · Quotas</text>

      <rect x="336" y="318" width="292" height="68" rx="10" class="gf-box" />
      <text x="350" y="342" class="gf-t-title">NATS JetStream → imsink</text>
      <text x="350" y="362" class="gf-t-mono">{{ en ? 'Batch PG Writes · OpenSearch' : 'PG 批量落库 · OpenSearch 检索' }}</text>
      <text x="350" y="378" class="gf-t-mono">ClickHouse Analytics (Opt-In)</text>

      <rect x="644" y="318" width="292" height="68" rx="10" class="gf-box" />
      <text x="658" y="342" class="gf-t-title">AI · Ticket · CC · Notify</text>
      <text x="658" y="362" class="gf-t-mono">Hybrid RAG · TicketDetailDrawer</text>
      <text x="658" y="378" class="gf-t-mono">{{ en ? 'Omnichannel Slot Gate · Softphone' : '全渠道并发门控 · 软电话外呼' }}</text>

      <path d="M 246 68 L 246 94" class="gf-edge gf-edge-brand" marker-end="url(#im-arr-brand)" />
      <path d="M 520 68 L 520 94" class="gf-edge gf-edge-brand" marker-end="url(#im-arr-brand)" />
      <path d="M 780 68 L 780 94" class="gf-edge" marker-end="url(#im-arr)" />
      <path d="M 246 152 L 246 178" class="gf-edge gf-edge-brand" marker-end="url(#im-arr-brand)" />
      <path d="M 714 152 L 714 178" class="gf-edge gf-edge-brand" marker-end="url(#im-arr-brand)" />
      <path d="M 172 286 L 172 316" class="gf-edge" marker-end="url(#im-arr)" />
      <path d="M 482 286 L 482 316" class="gf-edge" marker-end="url(#im-arr)" />
      <path d="M 790 286 L 790 316" class="gf-edge gf-edge-brand" marker-start="url(#im-arr-brand)" marker-end="url(#im-arr-brand)" />
    </svg>

    <!-- 6. Security, ForwardAuth & East-West mTLS Chain -->
    <svg v-else-if="variant === 'security'" viewBox="0 0 960 390" class="gf-diagram-svg" role="img" :aria-label="figureLabel">
      <defs>
        <marker id="sec-arr" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-fill" />
        </marker>
        <marker id="sec-arr-brand" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-brand" />
        </marker>
        <marker id="sec-arr-amber" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-amber" />
        </marker>
      </defs>

      <!-- Callers -->
      <rect x="24" y="14" width="292" height="54" rx="10" class="gf-box gf-box-brand" />
      <text x="38" y="36" class="gf-t-title">{{ en ? 'Web Console / Mobile PWA' : 'Web 管理台 / 移动端 PWA' }}</text>
      <text x="38" y="54" class="gf-t-mono">HttpOnly Cookie · Bearer JWT · Passkey</text>

      <rect x="334" y="14" width="292" height="54" rx="10" class="gf-box gf-box-brand" />
      <text x="348" y="36" class="gf-t-title">{{ en ? 'Programmatic API & OAuth2' : 'API 自动化与 OAuth2 接入' }}</text>
      <text x="348" y="54" class="gf-t-mono">Scoped PAT (gf_pat_*) · OIDC / SSO PKCE</text>

      <rect x="644" y="14" width="292" height="54" rx="10" class="gf-box gf-box-amber" />
      <text x="658" y="36" class="gf-t-title">{{ en ? 'Untrusted / Forged Traffic' : '不可信公网与伪造头探测' }}</text>
      <text x="658" y="54" class="gf-t-mono">Forged X-Auth-* · /api/v1/*/internal/*</text>

      <!-- Gateway Layer -->
      <rect x="24" y="96" width="602" height="68" rx="11" class="gf-box gf-box-brand" />
      <rect x="25" y="106" width="3" height="48" rx="1.5" class="gf-bar-brand" />
      <text x="42" y="120" class="gf-t-title">{{ en ? 'Traefik v3 auth-chain (auth-sanitize → auth-verify ForwardAuth)' : 'Traefik v3 auth-chain（auth-sanitize 清头 → auth-verify 鉴权）' }}</text>
      <text x="42" y="139" class="gf-t-sub">{{ en ? 'Verifies via auth-service (:8082/internal/verify) or in-process allinone-core L1 cache' : '经 auth-service (:8082/internal/verify) 或双模 allinone-core 16 分片 L1 缓存验签' }}</text>
      <text x="42" y="156" class="gf-t-mono">Injects X-Auth-User-ID · Tenant-ID · Platform-Admin · Permissions · Token-Type</text>

      <rect x="644" y="96" width="292" height="68" rx="11" class="gf-box gf-box-amber" />
      <text x="658" y="122" class="gf-t-title">{{ en ? 'internal-api-deny (Edge 403)' : 'internal-api-deny（边缘 403 硬阻断）' }}</text>
      <text x="658" y="141" class="gf-t-sub">{{ en ? 'Blocks external /api/v1/*/internal/*' : '拦截一切公网直达内部管理端点' }}</text>
      <text x="658" y="157" class="gf-t-mono">SERVICES_BIND_IP=127.0.0.1 Default</text>

      <!-- 3 Enforcement Pillars -->
      <rect x="24" y="194" width="292" height="96" rx="11" class="gf-box" />
      <text x="38" y="218" class="gf-t-title">{{ en ? 'Auth v2 Session Defense' : 'Auth v2 会话与二次核验' }}</text>
      <text x="38" y="238" class="gf-t-sub">{{ en ? '· Refresh Family (fid) Replay Revoke' : '· Refresh 令牌族（fid）重放全族吊销' }}</text>
      <text x="38" y="256" class="gf-t-sub">{{ en ? '· Step-Up X-Step-Up-Token (120s GETDEL)' : '· 敏感操作 Step-Up（120s 原子核销）' }}</text>
      <text x="38" y="276" class="gf-t-mono">TOTP AES-256-GCM · 90s SETNX Guard</text>

      <rect x="334" y="194" width="292" height="96" rx="11" class="gf-box" />
      <text x="348" y="218" class="gf-t-title">{{ en ? 'Downstream Privilege Boundary' : '下游服务最小权限边界' }}</text>
      <text x="348" y="238" class="gf-t-sub">{{ en ? '· gatewayauth / PlatformAdminMiddleware' : '· gatewayauth / 平台管理员中间件' }}</text>
      <text x="348" y="256" class="gf-t-sub">{{ en ? '· RejectPATMiddleware on Account Routes' : '· RejectPATMiddleware 阻断高危账户操作' }}</text>
      <text x="348" y="276" class="gf-t-mono">11 platformOnlyPermissionPrefixes</text>

      <rect x="644" y="194" width="292" height="96" rx="11" class="gf-box" />
      <text x="658" y="218" class="gf-t-title">{{ en ? 'Outbound, Media & Audit Chain' : '出站、附件与防篡改审计链' }}</text>
      <text x="658" y="238" class="gf-t-sub">{{ en ? '· webhookx SSRF + DNS Rebind Guard' : '· webhookx 防 SSRF 与 DNS Rebinding' }}</text>
      <text x="658" y="256" class="gf-t-sub">{{ en ? '· Safe Attachment Sandbox Headers' : '· 安全附件沙箱与 XSS 阻断响应头' }}</text>
      <text x="658" y="276" class="gf-t-mono">SHA-256 Hash-Chained Audit Ledger</text>

      <!-- East-West mTLS Bus -->
      <rect x="24" y="318" width="912" height="56" rx="11" class="gf-box gf-box-emerald" />
      <text x="480" y="342" text-anchor="middle" class="gf-t-title">{{ en ? 'East-West Internal gRPC Zero-Trust (:9081–:9087) & PostgreSQL 7/7 FORCE RLS' : '东西向内部 gRPC 零信任（:9081–:9087）与 PostgreSQL 7/7 FORCE RLS' }}</text>
      <text x="480" y="362" text-anchor="middle" class="gf-t-mono">GRPC_INTERNAL_TOKEN (Constant-Time) · Mutual TLS Hot Rotation (cert-manager / tlsutil) · Reflection Off</text>

      <path d="M 170 68 L 170 94" class="gf-edge gf-edge-brand" marker-end="url(#sec-arr-brand)" />
      <path d="M 480 68 L 480 94" class="gf-edge gf-edge-brand" marker-end="url(#sec-arr-brand)" />
      <path d="M 790 68 L 790 94" class="gf-edge gf-edge-amber gf-dashed" marker-end="url(#sec-arr-amber)" />
      <path d="M 170 164 L 170 192" class="gf-edge gf-edge-brand" marker-end="url(#sec-arr-brand)" />
      <path d="M 480 164 L 480 192" class="gf-edge gf-edge-brand" marker-end="url(#sec-arr-brand)" />
      <path d="M 590 164 L 590 178 L 790 178 L 790 192" class="gf-edge" marker-end="url(#sec-arr)" />
      <path d="M 170 290 L 170 316" class="gf-edge" marker-end="url(#sec-arr)" />
      <path d="M 480 290 L 480 316" class="gf-edge" marker-end="url(#sec-arr)" />
      <path d="M 790 290 L 790 316" class="gf-edge" marker-end="url(#sec-arr)" />
    </svg>

    <!-- 7. 3-Layer Fail-Closed Multi-Tenant Isolation & 7/7 RLS -->
    <svg v-else-if="variant === 'rls'" viewBox="0 0 960 398" class="gf-diagram-svg" role="img" :aria-label="figureLabel">
      <defs>
        <marker id="rls-arr" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-fill" />
        </marker>
        <marker id="rls-arr-brand" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-brand" />
        </marker>
        <marker id="rls-arr-emerald" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-emerald" />
        </marker>
      </defs>

      <!-- Layer 1 -->
      <rect x="24" y="14" width="600" height="64" rx="11" class="gf-box gf-box-brand" />
      <rect x="25" y="24" width="3" height="44" rx="1.5" class="gf-bar-brand" />
      <text x="42" y="38" class="gf-t-title">{{ en ? 'Layer 1 · Explicit Request Scoping: dbscope.Tenant(db, tenantID)' : '第一层 · 请求入口显式绑定：dbscope.Tenant(db, tenantID)' }}</text>
      <text x="42" y="57" class="gf-t-mono">tenantID == 0 → ErrTenantRequired (0 SQL) · Mismatch → ErrTenantConflict (0 SQL)</text>

      <rect x="642" y="14" width="294" height="64" rx="11" class="gf-box gf-box-amber" />
      <text x="656" y="38" class="gf-t-title">{{ en ? 'Auditable Opt-In: Worker / System' : '可审计逃生口：Worker / System' }}</text>
      <text x="656" y="57" class="gf-t-mono">Cron / Outbox / Pre-Auth → gak.scope='worker'</text>

      <!-- Layer 2 -->
      <rect x="24" y="102" width="912" height="58" rx="11" class="gf-box" />
      <text x="40" y="126" class="gf-t-title">{{ en ? 'Layer 2 · GORM Tenant Plugin (shared/pkg/tenant) + fullread.All[T] Bounded Cursor (256 rows/batch)' : '第二层 · GORM 租户插件（shared/pkg/tenant）+ fullread.All[T] 有界游标读取（256 行/批）' }}</text>
      <text x="40" y="146" class="gf-t-mono">Auto-appends &lt;table&gt;.tenant_id = ? · Preserves ErrMissingWhereClause · ConnPool MaxOpen=10 / PrepareStmtMaxSize=256</text>

      <!-- Layer 3 -->
      <rect x="24" y="184" width="912" height="66" rx="11" class="gf-box gf-box-emerald" />
      <text x="40" y="208" class="gf-t-title">{{ en ? 'Layer 3 · Driver-Level PostgreSQL RLS (dbscope.Open · 7/7 Domains Default strict)' : '第三层 · 驱动级 PostgreSQL RLS（dbscope.Open · 全部 7/7 域默认 strict）' }}</text>
      <text x="40" y="226" class="gf-t-sub">{{ en ? 'Executes set_config(\'gak.scope\', $1, false) before Query/Exec/BeginTx · Locks tenant inside TX (anti-tamper)' : '每次 Query/Exec/BeginTx 前下发 set_config(\'gak.scope\', $1, false) · 事务内锁定租户防篡改' }}</text>
      <text x="40" y="242" class="gf-t-mono">Unmarked Call → gak.scope='deny' → FORCE ROW LEVEL SECURITY returns 0 rows &amp; blocks writes</text>

      <!-- 7 Runtime Roles + 9 Schemas Zone -->
      <rect x="24" y="274" width="912" height="108" rx="13" class="gf-zone" />
      <text x="40" y="295" class="gf-t-mono">PostgreSQL 18 + pgvector · 7 Least-Privilege Runtime Roles (NOBYPASSRLS) → 9 Isolated Schemas</text>

      <rect x="40" y="305" width="210" height="30" rx="7" class="gf-box gf-box-emerald" />
      <text x="145" y="324" text-anchor="middle" class="gf-t-mono">gak_rt_core → public/audit/monitor</text>

      <rect x="262" y="305" width="210" height="30" rx="7" class="gf-box gf-box-emerald" />
      <text x="367" y="324" text-anchor="middle" class="gf-t-mono">gak_rt_ai → ai_svc</text>

      <rect x="484" y="305" width="210" height="30" rx="7" class="gf-box gf-box-emerald" />
      <text x="589" y="324" text-anchor="middle" class="gf-t-mono">gak_rt_im → im_svc</text>

      <rect x="706" y="305" width="214" height="30" rx="7" class="gf-box gf-box-emerald" />
      <text x="813" y="324" text-anchor="middle" class="gf-t-mono">gak_rt_cc → cc_svc</text>

      <rect x="40" y="343" width="210" height="30" rx="7" class="gf-box gf-box-emerald" />
      <text x="145" y="362" text-anchor="middle" class="gf-t-mono">gak_rt_bpm → bpm_svc</text>

      <rect x="262" y="343" width="210" height="30" rx="7" class="gf-box gf-box-emerald" />
      <text x="367" y="362" text-anchor="middle" class="gf-t-mono">gak_rt_ticket → ticket_svc</text>

      <rect x="484" y="343" width="210" height="30" rx="7" class="gf-box gf-box-emerald" />
      <text x="589" y="362" text-anchor="middle" class="gf-t-mono">gak_rt_notify → notify_svc</text>

      <rect x="706" y="343" width="214" height="30" rx="7" class="gf-box" />
      <text x="813" y="362" text-anchor="middle" class="gf-t-mono">migrator → Goose 000001–000104</text>

      <path d="M 324 78 L 324 100" class="gf-edge gf-edge-brand" marker-end="url(#rls-arr-brand)" />
      <path d="M 789 78 L 789 100" class="gf-edge" marker-end="url(#rls-arr)" />
      <path d="M 480 160 L 480 182" class="gf-edge gf-edge-emerald" marker-end="url(#rls-arr-emerald)" />
      <path d="M 480 250 L 480 272" class="gf-edge gf-edge-emerald" marker-end="url(#rls-arr-emerald)" />
    </svg>

    <!-- 8. Ticket & SLA Escalation Engine Topology -->
    <svg v-else-if="variant === 'ticket'" viewBox="0 0 960 390" class="gf-diagram-svg" role="img" :aria-label="figureLabel">
      <defs>
        <marker id="tk-arr" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-fill" />
        </marker>
        <marker id="tk-arr-brand" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-brand" />
        </marker>
      </defs>

      <rect x="24" y="14" width="912" height="52" rx="10" class="gf-box gf-box-brand" />
      <text x="480" y="36" text-anchor="middle" class="gf-t-title">{{ en ? 'Omnichannel Ticket Intake: Console · Mobile /m/tickets · ⌘K · IM Desk · CC Screen-Pop' : '全渠道建单与协同入口：控制台 · 移动端 /m/tickets · ⌘K · IM 工作台 · CC 来电弹屏' }}</text>
      <text x="480" y="54" text-anchor="middle" class="gf-t-mono">Soft Cross-Domain References (conversation_public_id / contact_phone · Zero Cross-Schema FKs)</text>

      <rect x="140" y="88" width="680" height="36" rx="9" class="gf-bus" />
      <text x="480" y="110" text-anchor="middle" class="gf-t-bus">Traefik auth-chain (ticket:read / ticket:write) · internal-api-deny (403)</text>

      <rect x="24" y="148" width="912" height="134" rx="14" class="gf-zone" />
      <text x="40" y="170" class="gf-t-title">ticket-service (:8094 · Stateless 2+ HA · leader.RunSingleton · TICKET_DB_SCOPE=strict)</text>

      <rect x="40" y="184" width="282" height="84" rx="10" class="gf-box gf-box-brand" />
      <text x="52" y="206" class="gf-t-title">{{ en ? 'Auto-Routing & Lifecycle' : '自动分单与四态流转' }}</text>
      <text x="52" y="226" class="gf-t-sub">open → in_progress → resolved → closed</text>
      <text x="52" y="244" class="gf-t-sub">{{ en ? 'Batch · Parent/Child · Merge · CSAT' : '批量操作 · 父子工单 · 合并 · CSAT 评价' }}</text>
      <text x="52" y="260" class="gf-t-mono">ticket_routing_rules (sort ASC)</text>

      <rect x="338" y="184" width="284" height="84" rx="10" class="gf-box gf-box-amber" />
      <text x="350" y="206" class="gf-t-title">{{ en ? 'SLA Engine & 2-Min Escalation' : 'SLA 引擎与 2 分钟锁安全升级' }}</text>
      <text x="350" y="226" class="gf-t-sub">{{ en ? 'Per-Priority FRT · Business Hours' : '分优先级 FRT · 工作日历（09:00–18:00）' }}</text>
      <text x="350" y="244" class="gf-t-sub">{{ en ? 'Single Prefetch + Lock-Safe Recheck' : '单次策略预取 + 事务锁安全重检' }}</text>
      <text x="350" y="260" class="gf-t-mono">leader.RunSingleton (No Double Escalate)</text>

      <rect x="638" y="184" width="282" height="84" rx="10" class="gf-box" />
      <text x="650" y="206" class="gf-t-title">{{ en ? 'Macros, Timeline & Analytics' : '模板宏、事件流与 SQL 分析' }}</text>
      <text x="650" y="226" class="gf-t-sub">{{ en ? 'Team/Personal Macros & Templates' : '团队/个人一键宏与创建模板' }}</text>
      <text x="650" y="244" class="gf-t-sub">{{ en ? 'Append-Only ticket_events + fullread' : '追加式时间线 + fullread.All 有界读' }}</text>
      <text x="650" y="260" class="gf-t-mono">SQL GROUP BY · Partial Active-Due Index</text>

      <rect x="24" y="312" width="292" height="62" rx="11" class="gf-box gf-box-emerald" />
      <text x="38" y="336" class="gf-t-title">PostgreSQL (ticket_svc) + Redis</text>
      <text x="38" y="356" class="gf-t-mono">gak_rt_ticket FORCE RLS · Leader Lease</text>

      <rect x="334" y="312" width="292" height="62" rx="11" class="gf-box" />
      <text x="348" y="336" class="gf-t-title">ai-service (AI_INTERNAL_TOKEN)</text>
      <text x="348" y="356" class="gf-t-mono">{{ en ? 'Triage · Timeline Summary · Draft Reply' : '智能分流 · 时间线摘要 · 草拟回复' }}</text>

      <rect x="644" y="312" width="292" height="62" rx="11" class="gf-box" />
      <text x="658" y="336" class="gf-t-title">notify-service (NOTIFY_INTERNAL_TOKEN)</text>
      <text x="658" y="356" class="gf-t-mono">ticket_notification_jobs (dedupe_key)</text>

      <path d="M 480 66 L 480 86" class="gf-edge gf-edge-brand" marker-end="url(#tk-arr-brand)" />
      <path d="M 480 124 L 480 146" class="gf-edge gf-edge-brand" marker-end="url(#tk-arr-brand)" />
      <path d="M 170 282 L 170 310" class="gf-edge" marker-end="url(#tk-arr)" />
      <path d="M 480 282 L 480 310" class="gf-edge gf-edge-brand" marker-end="url(#tk-arr-brand)" />
      <path d="M 790 282 L 790 310" class="gf-edge gf-edge-brand" marker-end="url(#tk-arr-brand)" />
    </svg>

    <!-- 9. Notification Hub Transactional Outbox Pipeline -->
    <svg v-else-if="variant === 'notify'" viewBox="0 0 960 400" class="gf-diagram-svg" role="img" :aria-label="figureLabel">
      <defs>
        <marker id="nf-arr" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-fill" />
        </marker>
        <marker id="nf-arr-brand" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-brand" />
        </marker>
      </defs>

      <rect x="24" y="14" width="912" height="52" rx="10" class="gf-box" />
      <text x="480" y="36" text-anchor="middle" class="gf-t-title">{{ en ? 'Upstream Producers: audit · bpm · ticket · im · cc · Prometheus Alertmanager' : '上游事件源：audit · bpm · ticket · im · cc · Prometheus Alertmanager' }}</text>
      <text x="480" y="54" text-anchor="middle" class="gf-t-mono">POST /api/v1/notify/internal/{send,alerts} (X-Internal-Token · Edge 403) · Internal gRPC :9085 (mTLS)</text>

      <rect x="24" y="92" width="912" height="104" rx="14" class="gf-zone" />
      <text x="40" y="114" class="gf-t-title">notify-service (:8095 HTTP · :9085 gRPC · 2+ HA · NOTIFY_DB_SCOPE=strict)</text>

      <rect x="40" y="126" width="276" height="56" rx="9" class="gf-box gf-box-brand" />
      <text x="52" y="148" class="gf-t-title">{{ en ? '1. Template & DND Filter' : '1. 模板渲染与免打扰过滤' }}</text>
      <text x="52" y="168" class="gf-t-mono">{{ en ? '&#123;&#123;var&#125;&#125; + link_tpl · 24h Dedupe · DND' : '&#123;&#123;var&#125;&#125; + 深链 · 24h 幂等补漏 · DND' }}</text>

      <rect x="342" y="126" width="276" height="56" rx="9" class="gf-box gf-box-brand" />
      <text x="354" y="148" class="gf-t-title">{{ en ? '2. Single-TX Atomic Commit' : '2. 单事务原子提交' }}</text>
      <text x="354" y="168" class="gf-t-mono">notify_messages + notify_outbox_jobs</text>

      <rect x="644" y="126" width="276" height="56" rx="9" class="gf-box gf-box-brand" />
      <text x="656" y="148" class="gf-t-title">{{ en ? '3. Real-Time Inbox Push' : '3. 站内信实时推送' }}</text>
      <text x="656" y="168" class="gf-t-mono">system-service WS → NotificationBell</text>

      <rect x="24" y="218" width="912" height="34" rx="9" class="gf-bus" />
      <text x="480" y="239" text-anchor="middle" class="gf-t-bus">
        {{ en
          ? 'Outbox Worker Pool (dbscope.Worker · FOR UPDATE SKIP LOCKED + Lease · Exponential Retry · Dead-Letter Replay)'
          : '事务外发箱 Worker 池（dbscope.Worker · FOR UPDATE SKIP LOCKED + 悲观续租 · 指数退避 · 死信重放）' }}
      </text>

      <rect x="24" y="274" width="212" height="56" rx="10" class="gf-box" />
      <text x="130" y="297" text-anchor="middle" class="gf-t-title">Email (SMTP)</text>
      <text x="130" y="316" text-anchor="middle" class="gf-t-mono">{{ en ? 'DB Hot Config / Env' : 'DB 热配置 / Env 兜底' }}</text>

      <rect x="252" y="274" width="212" height="56" rx="10" class="gf-box" />
      <text x="358" y="297" text-anchor="middle" class="gf-t-title">SMS (system-service)</text>
      <text x="358" y="316" text-anchor="middle" class="gf-t-mono">{{ en ? 'Tenant SMS · Prod No Stub' : '租户短信 · 生产禁 Stub' }}</text>

      <rect x="480" y="274" width="234" height="56" rx="10" class="gf-box gf-box-amber" />
      <text x="597" y="297" text-anchor="middle" class="gf-t-title">{{ en ? 'IM Bots & Webhooks' : 'IM 机器人与 Webhook' }}</text>
      <text x="597" y="316" text-anchor="middle" class="gf-t-mono">Feishu/WeCom/Ding/Slack · SSRF</text>

      <rect x="730" y="274" width="206" height="56" rx="10" class="gf-box" />
      <text x="833" y="297" text-anchor="middle" class="gf-t-title">{{ en ? 'Voice (cc-service)' : '语音外呼 (cc-service)' }}</text>
      <text x="833" y="316" text-anchor="middle" class="gf-t-mono">/internal/voice-notify</text>

      <rect x="24" y="352" width="912" height="34" rx="9" class="gf-box gf-box-emerald" />
      <text x="480" y="373" text-anchor="middle" class="gf-t-mono">
        PostgreSQL (notify_svc · gak_rt_notify FORCE RLS) → notify_delivery_logs · SQL GROUP BY Analytics
      </text>

      <path d="M 480 66 L 480 90" class="gf-edge gf-edge-brand" marker-end="url(#nf-arr-brand)" />
      <path d="M 316 154 L 340 154" class="gf-edge gf-edge-brand" marker-end="url(#nf-arr-brand)" />
      <path d="M 618 154 L 642 154" class="gf-edge gf-edge-brand" marker-end="url(#nf-arr-brand)" />
      <path d="M 480 196 L 480 216" class="gf-edge gf-edge-brand" marker-end="url(#nf-arr-brand)" />
      <path d="M 130 252 L 130 272" class="gf-edge" marker-end="url(#nf-arr)" />
      <path d="M 358 252 L 358 272" class="gf-edge" marker-end="url(#nf-arr)" />
      <path d="M 597 252 L 597 272" class="gf-edge" marker-end="url(#nf-arr)" />
      <path d="M 833 252 L 833 272" class="gf-edge" marker-end="url(#nf-arr)" />
      <path d="M 480 330 L 480 350" class="gf-edge" marker-end="url(#nf-arr)" />
    </svg>

    <!-- 10. BPM Native Go Approval Engine -->
    <svg v-else-if="variant === 'bpm'" viewBox="0 0 960 392" class="gf-diagram-svg" role="img" :aria-label="figureLabel">
      <defs>
        <marker id="bpm-arr" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-fill" />
        </marker>
        <marker id="bpm-arr-brand" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-brand" />
        </marker>
      </defs>

      <rect x="24" y="14" width="444" height="54" rx="10" class="gf-box gf-box-brand" />
      <text x="40" y="36" class="gf-t-title">{{ en ? 'No-Code Flow Forms (Traefik auth-chain)' : '流程表单（零代码 · Traefik auth-chain）' }}</text>
      <text x="40" y="54" class="gf-t-mono">Dynamic Subtables · visibleWhen · Server Schema Check</text>

      <rect x="492" y="14" width="444" height="54" rx="10" class="gf-box gf-box-amber" />
      <text x="508" y="36" class="gf-t-title">{{ en ? 'Business Forms (Internal Integration)' : '业务表单（内网系统深度集成）' }}</text>
      <text x="508" y="54" class="gf-t-mono">POST /internal/instances (X-Internal-Token · Edge 403)</text>

      <rect x="24" y="96" width="912" height="192" rx="14" class="gf-zone" />
      <text x="40" y="118" class="gf-t-title">bpm-service (:8096 HTTP · :9086 gRPC · 2+ HA · leader.RunSingleton · BPM_DB_SCOPE=strict)</text>

      <rect x="40" y="132" width="282" height="94" rx="10" class="gf-box gf-box-brand" />
      <text x="52" y="154" class="gf-t-title">{{ en ? 'Node-Tree Cursor Engine' : '节点树游标引擎' }}</text>
      <text x="52" y="174" class="gf-t-sub">{{ en ? '· Start / Approval / CC / Condition' : '· 发起 / 审批 / 抄送 / 条件分支' }}</text>
      <text x="52" y="192" class="gf-t-sub">{{ en ? '· Parallel Gateway (Fork / Join)' : '· 并行网关（会合分叉）' }}</text>
      <text x="52" y="212" class="gf-t-mono">Async Webhook · AI Pre-Review Node</text>

      <rect x="338" y="132" width="284" height="94" rx="10" class="gf-box gf-box-brand" />
      <text x="350" y="154" class="gf-t-title">{{ en ? 'Tasks, Actions & Field ACL' : '任务展开与三态字段权限' }}</text>
      <text x="350" y="174" class="gf-t-sub">{{ en ? '· AND / OR / SEQ · Batch · Add-Sign' : '· 会签 / 或签 / 依次 · 批量 · 加签委派' }}</text>
      <text x="350" y="192" class="gf-t-sub">{{ en ? '· Return Prev/Start · A4 Print Sheet' : '· 退回上一节点 / 发起人 · A4 打印单' }}</text>
      <text x="350" y="212" class="gf-t-mono">Server-Enforced hidden / readonly / editable</text>

      <rect x="638" y="132" width="282" height="94" rx="10" class="gf-box gf-box-amber" />
      <text x="650" y="154" class="gf-t-title">{{ en ? 'Delegation & Timeout HA' : '外出代理与超时升级' }}</text>
      <text x="650" y="174" class="gf-t-sub">{{ en ? '· bpm_delegation_rule Time Windows' : '· 个人级外出代理规则与留痕' }}</text>
      <text x="650" y="192" class="gf-t-sub">{{ en ? '· Remind / Auto-Pass / Escalate' : '· 提醒 / 自动通过 / 拒绝 / 超时升级' }}</text>
      <text x="650" y="212" class="gf-t-mono">leader.RunSingleton (5m Scanner)</text>

      <rect x="40" y="240" width="880" height="34" rx="9" class="gf-bus" />
      <text x="480" y="261" text-anchor="middle" class="gf-t-bus">
        Versioned Definitions (In-Flight Freeze) · Partial Unique (tenant_id, biz_type, biz_id) · Bottleneck Top10 Stats
      </text>

      <rect x="24" y="316" width="292" height="60" rx="11" class="gf-box gf-box-emerald" />
      <text x="38" y="340" class="gf-t-title">PostgreSQL (bpm_svc) + Redis</text>
      <text x="38" y="360" class="gf-t-mono">gak_rt_bpm FORCE RLS · Leader Lease</text>

      <rect x="334" y="316" width="292" height="60" rx="11" class="gf-box" />
      <text x="348" y="340" class="gf-t-title">notify-service &amp; ai-service</text>
      <text x="348" y="360" class="gf-t-mono">{{ en ? 'Todo/CC/Escalate · AI Pre-Review' : '待办/抄送/升级提醒 · AI 预审节点' }}</text>

      <rect x="644" y="316" width="292" height="60" rx="11" class="gf-box" />
      <text x="658" y="340" class="gf-t-title">BPM_CALLBACK_&lt;BIZTYPE&gt;</text>
      <text x="658" y="360" class="gf-t-mono">{{ en ? 'Idempotent Terminal Webhook (3× Retry)' : '终态幂等回写业务系统（三次重试）' }}</text>

      <path d="M 246 68 L 246 94" class="gf-edge gf-edge-brand" marker-end="url(#bpm-arr-brand)" />
      <path d="M 714 68 L 714 94" class="gf-edge" marker-end="url(#bpm-arr)" />
      <path d="M 170 288 L 170 314" class="gf-edge" marker-end="url(#bpm-arr)" />
      <path d="M 480 288 L 480 314" class="gf-edge gf-edge-brand" marker-end="url(#bpm-arr-brand)" />
      <path d="M 790 288 L 790 314" class="gf-edge gf-edge-brand" marker-end="url(#bpm-arr-brand)" />
    </svg>

    <!-- 11. System Config Hot-Reload, Edge ACME TLS & Webhook Ops -->
    <svg v-else-if="variant === 'system'" viewBox="0 0 960 392" class="gf-diagram-svg" role="img" :aria-label="figureLabel">
      <defs>
        <marker id="sys-arr" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-fill" />
        </marker>
        <marker id="sys-arr-brand" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-brand" />
        </marker>
        <marker id="sys-arr-amber" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-amber" />
        </marker>
      </defs>

      <rect x="24" y="14" width="912" height="52" rx="10" class="gf-box gf-box-brand" />
      <text x="480" y="36" text-anchor="middle" class="gf-t-title">{{ en ? 'Console Ops Plane: Settings · Snapshots · Dicts · Notices · SMS · Online Users · Edge Certs · /system/api-docs' : '控制台系统运营面：系统设置 · 配置快照 · 字典 · 公告 · 短信 · 在线用户 · 边缘证书 · /system/api-docs' }}</text>
      <text x="480" y="54" text-anchor="middle" class="gf-t-mono">Traefik auth-chain · PlatformAdminMiddleware · 697 Paths Built-In OpenAPI 3.1 Explorer</text>

      <!-- Left: system-service -->
      <rect x="24" y="94" width="612" height="184" rx="14" class="gf-zone" />
      <text x="40" y="116" class="gf-t-title">system-service (:8084 · Swarm 2-Replica start-first HA · CORE_DB_SCOPE=strict)</text>

      <rect x="40" y="128" width="284" height="64" rx="9" class="gf-box gf-box-brand" />
      <text x="52" y="149" class="gf-t-title">{{ en ? 'DB Hot Settings & Snapshots' : 'DB 热配置与无损快照回滚' }}</text>
      <text x="52" y="167" class="gf-t-sub">runtimeconfig 30s TTL + Ref-Counted Bus</text>
      <text x="52" y="183" class="gf-t-mono">maskSnapshotPayload · Lossless Rollback</text>

      <rect x="338" y="128" width="282" height="64" rx="9" class="gf-box" />
      <text x="350" y="149" class="gf-t-title">{{ en ? 'Dicts · Notices · Errors · SMS' : '字典 · 公告 · 错误码 · 短信' }}</text>
      <text x="350" y="167" class="gf-t-sub">{{ en ? '30s Hot Error Copy · Aliyun/Tencent' : '30s 错误文案热生效 · 阿里云/腾讯云短信' }}</text>
      <text x="350" y="183" class="gf-t-mono">POST /internal/v1/sms/send (503 Fail-Closed)</text>

      <rect x="40" y="202" width="284" height="62" rx="9" class="gf-box" />
      <text x="52" y="223" class="gf-t-title">{{ en ? 'Online Users & WS Push' : '租户在线用户与通知 WS' }}</text>
      <text x="52" y="241" class="gf-t-sub">online_users:tenant:&lt;id&gt; Sliding ZSet</text>
      <text x="52" y="256" class="gf-t-mono">/api/v1/ws/notifications (wsticket)</text>

      <rect x="338" y="202" width="282" height="62" rx="9" class="gf-box gf-box-amber" />
      <text x="350" y="223" class="gf-t-title">ACME HTTP-01 (/api/v1/edge-certs)</text>
      <text x="350" y="241" class="gf-t-sub">AES-256-GCM Keys · Step-Up Export</text>
      <text x="350" y="256" class="gf-t-mono">Multi-Replica edge_acme_challenges</text>

      <!-- Right: audit-service ops surface -->
      <rect x="654" y="94" width="282" height="184" rx="14" class="gf-zone" />
      <text x="670" y="116" class="gf-t-title">audit-service (:8085 · Ops)</text>

      <rect x="670" y="128" width="250" height="64" rx="9" class="gf-box gf-box-brand" />
      <text x="682" y="149" class="gf-t-title">{{ en ? 'SSRF-Safe Webhooks' : 'Webhook SSRF 防护传输' }}</text>
      <text x="682" y="167" class="gf-t-sub">/api/v1/webhooks* · webhookx</text>
      <text x="682" y="183" class="gf-t-mono">Private CIDR &amp; DNS Rebind Guard</text>

      <rect x="670" y="202" width="250" height="62" rx="9" class="gf-box" />
      <text x="682" y="223" class="gf-t-title">{{ en ? 'HMAC Verifier & Redeliver' : 'HMAC 验签器与重投' }}</text>
      <text x="682" y="241" class="gf-t-sub">POST /webhooks/verify-signature</text>
      <text x="682" y="256" class="gf-t-mono">Secret Rotation · Delivery Logs</text>

      <!-- Bottom targets -->
      <rect x="24" y="310" width="292" height="66" rx="11" class="gf-box gf-box-emerald" />
      <text x="38" y="335" class="gf-t-title">PostgreSQL (public · gak_rt_core)</text>
      <text x="38" y="356" class="gf-t-mono">system_settings · edge_tls_certificates</text>

      <rect x="334" y="310" width="292" height="66" rx="11" class="gf-box gf-box-emerald" />
      <text x="348" y="335" class="gf-t-title">{{ en ? 'Redis 8 Single Shared Pub/Sub' : 'Redis 8 单连接共享失效总线' }}</text>
      <text x="348" y="356" class="gf-t-mono">{{ en ? '6 allinone Modules · Millisecond Sync' : '6 个 allinone 模块共用 · 毫秒广播' }}</text>

      <rect x="644" y="310" width="292" height="66" rx="11" class="gf-box gf-box-amber" />
      <text x="658" y="335" class="gf-t-title">{{ en ? 'Traefik File Provider (:443 TLS)' : 'Traefik 动态配置目录 (:443 TLS)' }}</text>
      <text x="658" y="356" class="gf-t-mono">{{ en ? 'Atomic Write · Zero-Restart Reload' : '原子写入 · 边缘证书零重启热重载' }}</text>

      <path d="M 330 66 L 330 92" class="gf-edge gf-edge-brand" marker-end="url(#sys-arr-brand)" />
      <path d="M 795 66 L 795 92" class="gf-edge gf-edge-brand" marker-end="url(#sys-arr-brand)" />
      <path d="M 170 278 L 170 308" class="gf-edge" marker-end="url(#sys-arr)" />
      <path d="M 480 278 L 480 308" class="gf-edge gf-edge-brand" marker-end="url(#sys-arr-brand)" />
      <path d="M 590 278 L 590 294 L 790 294 L 790 308" class="gf-edge gf-edge-amber" marker-end="url(#sys-arr-amber)" />
    </svg>

    <!-- 12. File Service 5MB Resumable Chunked Upload & Storage -->
    <svg v-else-if="variant === 'file'" viewBox="0 0 960 392" class="gf-diagram-svg" role="img" :aria-label="figureLabel">
      <defs>
        <marker id="fl-arr" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-fill" />
        </marker>
        <marker id="fl-arr-brand" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-brand" />
        </marker>
      </defs>

      <rect x="24" y="14" width="292" height="54" rx="10" class="gf-box gf-box-brand" />
      <text x="38" y="36" class="gf-t-title">{{ en ? '1. Standard Multipart Upload' : '1. 普通单/多文件上传' }}</text>
      <text x="38" y="54" class="gf-t-mono">POST /api/v1/files/upload{,/multiple}</text>

      <rect x="334" y="14" width="292" height="54" rx="10" class="gf-box gf-box-brand" />
      <text x="348" y="36" class="gf-t-title">{{ en ? '2. Presigned Direct Upload' : '2. 对象存储直传预签名' }}</text>
      <text x="348" y="54" class="gf-t-mono">presign-upload → Store → presign-confirm</text>

      <rect x="644" y="14" width="292" height="54" rx="10" class="gf-box gf-box-amber" />
      <text x="658" y="36" class="gf-t-title">{{ en ? '3. 5MB Resumable Chunked' : '3. 5MB 分片断点续传与秒传' }}</text>
      <text x="658" y="54" class="gf-t-mono">WebCrypto SHA-256 → init / part / complete</text>

      <rect x="24" y="96" width="912" height="188" rx="14" class="gf-zone" />
      <text x="40" y="118" class="gf-t-title">file-service (:8086 · 2+ Stateless HA · CORE_DB_SCOPE=strict · English-Only Go)</text>

      <rect x="40" y="132" width="282" height="92" rx="10" class="gf-box gf-box-brand" />
      <text x="52" y="154" class="gf-t-title">{{ en ? 'Quota & Content Guard' : '租户配额与安全防线' }}</text>
      <text x="52" y="174" class="gf-t-sub">enforceStorageQuota (Tenant Pkg)</text>
      <text x="52" y="192" class="gf-t-sub">{{ en ? 'MIME/Ext Allowlist · Path Sanitizer' : 'MIME/扩展名白名单 · 防目录穿越' }}</text>
      <text x="52" y="210" class="gf-t-mono">Safe Inline Image Preview vs Download</text>

      <rect x="338" y="132" width="284" height="92" rx="10" class="gf-box gf-box-amber" />
      <text x="350" y="154" class="gf-t-title">{{ en ? 'Instant Dedup & DoS Cap' : '秒传查重与单分片 DoS 封顶' }}</text>
      <text x="350" y="174" class="gf-t-sub">SHA-256 Hit → alreadyExists=true</text>
      <text x="350" y="192" class="gf-t-sub">upload_sessions 24h Part Bitmap</text>
      <text x="350" y="210" class="gf-t-mono">io.LimitReader(body, 5MB + 1) Guard</text>

      <rect x="638" y="132" width="282" height="92" rx="10" class="gf-box" />
      <text x="650" y="154" class="gf-t-title">{{ en ? 'HMAC Links & Orphan Sweep' : 'HMAC 短链与跨租户孤儿清理' }}</text>
      <text x="650" y="174" class="gf-t-sub">urlsign /uploads &amp; presign-download</text>
      <text x="650" y="192" class="gf-t-sub">{{ en ? 'Capability-Token Public Avatars' : '不可猜测能力令牌公开头像 URL' }}</text>
      <text x="650" y="210" class="gf-t-mono">PlatformAdmin + dbscope.Worker Sweep</text>

      <rect x="40" y="238" width="880" height="34" rx="9" class="gf-bus" />
      <text x="480" y="259" text-anchor="middle" class="gf-t-bus">
        dbscope.Tenant (All Uploads, Dedup &amp; Lists) · dbscope.Worker (Platform-Admin-Gated Orphan Cleanup Only)
      </text>

      <rect x="24" y="314" width="444" height="62" rx="11" class="gf-box gf-box-emerald" />
      <text x="40" y="338" class="gf-t-title">PostgreSQL (public · gak_rt_core FORCE RLS)</text>
      <text x="40" y="358" class="gf-t-mono">files (SHA-256 dedup) · upload_sessions (24h TTL)</text>

      <rect x="492" y="314" width="444" height="62" rx="11" class="gf-box" />
      <text x="508" y="338" class="gf-t-title">Storage Adapter (UPLOAD_STORAGE_TYPE)</text>
      <text x="508" y="358" class="gf-t-mono">local (Zero Deps) | minio (Self-Hosted) | s3 (AWS/OSS/COS)</text>

      <path d="M 170 68 L 170 94" class="gf-edge gf-edge-brand" marker-end="url(#fl-arr-brand)" />
      <path d="M 480 68 L 480 94" class="gf-edge gf-edge-brand" marker-end="url(#fl-arr-brand)" />
      <path d="M 790 68 L 790 94" class="gf-edge" marker-end="url(#fl-arr)" />
      <path d="M 246 284 L 246 312" class="gf-edge" marker-end="url(#fl-arr)" />
      <path d="M 714 284 L 714 312" class="gf-edge gf-edge-brand" marker-end="url(#fl-arr-brand)" />
    </svg>

    <!-- 13. Excel / CSV Bounded Streaming Export & Partial-Success Import -->
    <svg v-else-if="variant === 'excel'" viewBox="0 0 960 388" class="gf-diagram-svg" role="img" :aria-label="figureLabel">
      <defs>
        <marker id="xl-arr" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-fill" />
        </marker>
        <marker id="xl-arr-brand" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-brand" />
        </marker>
      </defs>

      <!-- Export Pipeline -->
      <rect x="24" y="14" width="912" height="166" rx="14" class="gf-zone" />
      <text x="40" y="36" class="gf-t-title">{{ en ? 'Export Pipeline · Bounded Streaming (O(1) Heap) & Formula-Injection Defense' : '导出链路 · 有界分页流式写出（O(1) 内存）与公式注入防护' }}</text>

      <rect x="40" y="50" width="272" height="114" rx="10" class="gf-box gf-box-brand" />
      <text x="52" y="72" class="gf-t-title">{{ en ? '1. Auth, RBAC & DataScope' : '1. 筛选条件与权限范围' }}</text>
      <text x="52" y="92" class="gf-t-sub">{{ en ? '· Active list filters preserved' : '· 继承列表筛选条件与租户上下文' }}</text>
      <text x="52" y="110" class="gf-t-sub">{{ en ? '· Users · Ticket · IM · CC Bills' : '· 用户 / 工单 / IM / 话单 / 审计日志' }}</text>
      <text x="52" y="130" class="gf-t-mono">RBAC + DataScope + Tenant RLS</text>
      <text x="52" y="148" class="gf-t-mono">Zero Silent Cross-Dept Leakage</text>

      <rect x="344" y="50" width="272" height="114" rx="10" class="gf-box gf-box-brand" />
      <text x="356" y="72" class="gf-t-title">{{ en ? '2. StreamWriter & CSV Guard' : '2. 流式写出与安全转义' }}</text>
      <text x="356" y="92" class="gf-t-sub">XLSX: shared/pkg/excel StreamWriter</text>
      <text x="356" y="110" class="gf-t-sub">{{ en ? '· 10,000-row cap + explicit notice' : '· 10,000 行上限与末行明示截断' }}</text>
      <text x="356" y="130" class="gf-t-mono">CSV: UTF-8 BOM + csvSafe / exportCsv</text>
      <text x="356" y="148" class="gf-t-mono">Escapes Leading = + - @ \t \r</text>

      <rect x="648" y="50" width="272" height="114" rx="10" class="gf-box gf-box-emerald" />
      <text x="660" y="72" class="gf-t-title">{{ en ? '3. Browser Attachment Stream' : '3. 浏览器安全附件下载' }}</text>
      <text x="660" y="92" class="gf-t-sub">RFC 5987 Content-Disposition</text>
      <text x="660" y="110" class="gf-t-sub">{{ en ? '· Clean CJK filenames in Excel' : '· 中文文件名与 Excel 无乱码渲染' }}</text>
      <text x="660" y="130" class="gf-t-mono">Single-Page Resident RAM Only</text>
      <text x="660" y="148" class="gf-t-mono">Audit Compliance JSON + CSV</text>

      <path d="M 312 107 L 342 107" class="gf-edge gf-edge-brand" marker-end="url(#xl-arr-brand)" />
      <path d="M 616 107 L 646 107" class="gf-edge gf-edge-brand" marker-end="url(#xl-arr-brand)" />

      <!-- Import Pipeline -->
      <rect x="24" y="206" width="912" height="166" rx="14" class="gf-zone" />
      <text x="40" y="228" class="gf-t-title">{{ en ? 'Import Pipeline · Template Validation & Partial-Success Semantics' : '导入链路 · 标准模板校验与部分成功逐行定位语义' }}</text>

      <rect x="40" y="242" width="272" height="114" rx="10" class="gf-box" />
      <text x="52" y="264" class="gf-t-title">{{ en ? '1. Template & Upload UI' : '1. 模板下载与弹窗上传' }}</text>
      <text x="52" y="284" class="gf-t-sub">GET /api/v1/users/import-template</text>
      <text x="52" y="302" class="gf-t-sub">{{ en ? '· Sample row + instructions row' : '· 内置示例行与字段填写说明行' }}</text>
      <text x="52" y="322" class="gf-t-mono">ExcelImportModal Drag &amp; Drop</text>
      <text x="52" y="340" class="gf-t-mono">Multipart file ≤ 5 MB</text>

      <rect x="344" y="242" width="272" height="114" rx="10" class="gf-box gf-box-amber" />
      <text x="356" y="264" class="gf-t-title">{{ en ? '2. Bounded Read & Invariants' : '2. 有界读取与逐行不变式校验' }}</text>
      <text x="356" y="284" class="gf-t-sub">excel.ReadFirstSheet(r, maxRows)</text>
      <text x="356" y="302" class="gf-t-sub">{{ en ? '· Rejects > maxRows + 1 upfront' : '· 超行直接拒绝，杜绝静默截断' }}</text>
      <text x="356" y="322" class="gf-t-mono">Header · Dept DataScope · Quota</text>
      <text x="356" y="340" class="gf-t-mono">Unique Username · Password Rules</text>

      <rect x="648" y="242" width="272" height="114" rx="10" class="gf-box gf-box-brand" />
      <text x="660" y="264" class="gf-t-title">{{ en ? '3. Partial-Success Report' : '3. 部分成功汇总与行级报错' }}</text>
      <text x="660" y="284" class="gf-t-sub">{ total, success, failed, errors }</text>
      <text x="660" y="302" class="gf-t-sub">{{ en ? '· Valid rows commit independently' : '· 合法行正常落库，错误行互不阻断' }}</text>
      <text x="660" y="322" class="gf-t-mono">Sorted by Exact Excel Row Number</text>
      <text x="660" y="340" class="gf-t-mono">Rendered in ExcelImportModal Table</text>

      <path d="M 312 299 L 342 299" class="gf-edge" marker-end="url(#xl-arr)" />
      <path d="M 616 299 L 646 299" class="gf-edge gf-edge-brand" marker-end="url(#xl-arr-brand)" />
    </svg>

    <!-- 14. Auth v2 Identity, OAuth2/OIDC, Step-Up & ForwardAuth Chain -->
    <svg v-else-if="variant === 'auth'" viewBox="0 0 960 404" class="gf-diagram-svg" role="img" :aria-label="figureLabel">
      <defs>
        <marker id="au-arr" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-fill" />
        </marker>
        <marker id="au-arr-brand" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-brand" />
        </marker>
        <marker id="au-arr-amber" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-amber" />
        </marker>
        <marker id="au-arr-emerald" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-emerald" />
        </marker>
      </defs>

      <!-- Row 1: Identity Clients & Auth Methods -->
      <rect x="24" y="14" width="292" height="54" rx="10" class="gf-box gf-box-brand" />
      <text x="38" y="36" class="gf-t-title">{{ en ? 'Interactive Login & MFA' : '交互登录与多因子认证' }}</text>
      <text x="38" y="54" class="gf-t-mono">Password · OTP · Passkey · TOTP</text>

      <rect x="334" y="14" width="292" height="54" rx="10" class="gf-box gf-box-brand" />
      <text x="348" y="36" class="gf-t-title">{{ en ? 'Enterprise SSO & OAuth2 Server' : '企业 SSO 与 OAuth2/OIDC 服务端' }}</text>
      <text x="348" y="54" class="gf-t-mono">OIDC / PKCE · Device Flow · JWKS</text>

      <rect x="644" y="14" width="292" height="54" rx="10" class="gf-box gf-box-amber" />
      <text x="658" y="36" class="gf-t-title">{{ en ? 'Programmatic Tokens & Cookies' : '自动化凭据与控制台会话' }}</text>
      <text x="658" y="54" class="gf-t-mono">PAT (gf_pat_*) · HttpOnly Cookie</text>

      <!-- Row 2: Gateway Auth-Chain & Dual-Mode L1 Cache -->
      <rect x="24" y="94" width="592" height="58" rx="11" class="gf-box gf-box-brand" />
      <rect x="25" y="104" width="3" height="38" rx="1.5" class="gf-bar-brand" />
      <text x="42" y="116" class="gf-t-title">{{ en ? 'Traefik v3 auth-chain (auth-sanitize → auth-verify ForwardAuth)' : 'Traefik v3 auth-chain（auth-sanitize 清头 → auth-verify 鉴权）' }}</text>
      <text x="42" y="137" class="gf-t-mono">Injects X-Auth-{User-ID,Tenant-ID,Platform-Admin,Permissions,Token-Type}</text>

      <rect x="632" y="94" width="304" height="58" rx="11" class="gf-box gf-box-emerald" />
      <text x="646" y="116" class="gf-t-title">{{ en ? 'allinone-core Zero-Hop L1 Cache' : 'allinone-core 零跳 16 分片 L1 缓存' }}</text>
      <text x="646" y="137" class="gf-t-mono">In-Process Verify · Redis Pub/Sub Sync</text>

      <!-- Row 3: auth-service Zone -->
      <rect x="24" y="178" width="912" height="134" rx="14" class="gf-zone" />
      <text x="40" y="199" class="gf-t-title">auth-service (:8082 · 2+ HA · CORE_DB_SCOPE=strict · internal-api-deny 403)</text>

      <rect x="40" y="211" width="282" height="88" rx="10" class="gf-box gf-box-brand" />
      <text x="52" y="232" class="gf-t-title">{{ en ? 'JWT Rotation & Family Guard' : '双 JWT 轮转与令牌族防护' }}</text>
      <text x="52" y="251" class="gf-t-sub">{{ en ? 'Argon2id Auto-Upgrade (8–128B)' : 'Argon2id 自动升级（8–128 字节）' }}</text>
      <text x="52" y="269" class="gf-t-sub">{{ en ? 'JWT_PREVIOUS_SECRETS Rotation' : 'JWT_PREVIOUS_SECRETS 零停机轮转' }}</text>
      <text x="52" y="287" class="gf-t-mono">fid Replay → Full-Family Revoke</text>

      <rect x="338" y="211" width="284" height="88" rx="10" class="gf-box gf-box-amber" />
      <text x="350" y="232" class="gf-t-title">{{ en ? 'Step-Up & MFA Replay Shield' : 'Step-Up 二次确认与防重放' }}</text>
      <text x="350" y="251" class="gf-t-sub">{{ en ? 'X-Step-Up-Token (120s Single-Use)' : 'X-Step-Up-Token（120s 一次性核销）' }}</text>
      <text x="350" y="269" class="gf-t-sub">{{ en ? 'Passkey SignCount Clone Detect' : 'Passkey SignCount 克隆计数检测' }}</text>
      <text x="350" y="287" class="gf-t-mono">TOTP AES-256-GCM · 90s SETNX Guard</text>

      <rect x="638" y="211" width="282" height="88" rx="10" class="gf-box" />
      <text x="650" y="232" class="gf-t-title">{{ en ? 'PAT Scope & OIDC RS256' : 'PAT 作用域隔离与 OIDC 签发' }}</text>
      <text x="650" y="251" class="gf-t-sub">{{ en ? 'RejectPAT on Security Routes' : '双层拦截 PAT 触达高危账户接口' }}</text>
      <text x="650" y="269" class="gf-t-sub">{{ en ? 'Multi-kid JWKS · PKCE + state' : '多 kid RS256 轮转 · PKCE + state' }}</text>
      <text x="650" y="287" class="gf-t-mono">authsecret AES-256-GCM At Rest</text>

      <!-- Row 4: Backing Stores -->
      <rect x="24" y="336" width="292" height="54" rx="11" class="gf-box gf-box-emerald" />
      <text x="38" y="358" class="gf-t-title">PostgreSQL (public · gak_rt_core)</text>
      <text x="38" y="377" class="gf-t-mono">users · console_sessions · oauth2</text>

      <rect x="334" y="336" width="292" height="54" rx="11" class="gf-box gf-box-emerald" />
      <text x="348" y="358" class="gf-t-title">Redis 8 (Atomic Auth State)</text>
      <text x="348" y="377" class="gf-t-mono">fid Family · Step-Up GETDEL · OTP</text>

      <rect x="644" y="336" width="292" height="54" rx="11" class="gf-box" />
      <text x="658" y="358" class="gf-t-title">NATS JetStream → audit-service</text>
      <text x="658" y="377" class="gf-t-mono">{{ en ? 'Durable Login & Security Events' : '登录/安全事件事务回执持久化' }}</text>

      <!-- Edges -->
      <path d="M 170 68 L 170 92" class="gf-edge gf-edge-brand" marker-end="url(#au-arr-brand)" />
      <path d="M 480 68 L 480 92" class="gf-edge gf-edge-brand" marker-end="url(#au-arr-brand)" />
      <path d="M 790 68 L 790 92" class="gf-edge gf-edge-amber" marker-end="url(#au-arr-amber)" />
      <path d="M 320 152 L 320 176" class="gf-edge gf-edge-brand" marker-end="url(#au-arr-brand)" />
      <path d="M 784 152 L 784 176" class="gf-edge gf-edge-emerald" marker-end="url(#au-arr-emerald)" />
      <path d="M 170 312 L 170 334" class="gf-edge gf-edge-emerald" marker-end="url(#au-arr-emerald)" />
      <path d="M 480 312 L 480 334" class="gf-edge gf-edge-emerald" marker-end="url(#au-arr-emerald)" />
      <path d="M 790 312 L 790 334" class="gf-edge" marker-end="url(#au-arr)" />
    </svg>

    <!-- 15. RBAC, 6-Tier DataScope, HR Org Chart & Permission Trace -->
    <svg v-else-if="variant === 'rbac'" viewBox="0 0 960 404" class="gf-diagram-svg" role="img" :aria-label="figureLabel">
      <defs>
        <marker id="rb-arr" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-fill" />
        </marker>
        <marker id="rb-arr-brand" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-brand" />
        </marker>
        <marker id="rb-arr-emerald" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-emerald" />
        </marker>
      </defs>

      <!-- Row 1: Console & Visual Diagnostics -->
      <rect x="24" y="14" width="444" height="52" rx="10" class="gf-box gf-box-brand" />
      <text x="40" y="36" class="gf-t-title">{{ en ? 'Console RBAC & Button Guard (usePermission)' : '控制台菜单、按钮权限（usePermission）与批量导入' }}</text>
      <text x="40" y="54" class="gf-t-mono">Menu Tree · Users / Roles / Depts · /users/import</text>

      <rect x="492" y="14" width="444" height="52" rx="10" class="gf-box gf-box-brand" />
      <text x="508" y="36" class="gf-t-title">{{ en ? 'Visual Org Chart & Permission Trace Canvas' : '可视化 HR 组织架构图与权限追踪诊断画布' }}</text>
      <text x="508" y="54" class="gf-t-mono">/departments/org-chart · /system/permission-diagnostics</text>

      <!-- Row 2: identity-service Zone -->
      <rect x="24" y="92" width="912" height="202" rx="14" class="gf-zone" />
      <text x="40" y="114" class="gf-t-title">identity-service (:8083 HTTP · :9083 gRPC mTLS · 2+ HA · CORE_DB_SCOPE=strict)</text>

      <rect x="40" y="128" width="282" height="102" rx="10" class="gf-box gf-box-brand" />
      <text x="52" y="149" class="gf-t-title">{{ en ? 'User–Role–Permission Model' : '用户—角色—权限三级模型' }}</text>
      <text x="52" y="168" class="gf-t-sub">{{ en ? 'Code: {domain}:{resource}:{action}' : '权限码：{domain}:{resource}:{action}' }}</text>
      <text x="52" y="186" class="gf-t-sub">{{ en ? 'super_admin / * Fast-Path Bypass' : 'super_admin 与 * 通配符快速直通' }}</text>
      <text x="52" y="204" class="gf-t-sub">{{ en ? 'Active Cache Bust on Role Update' : '改角色权限主动清缓存即时生效' }}</text>
      <text x="52" y="221" class="gf-t-mono">Redis Set (1h TTL) + DB Fallback</text>

      <rect x="338" y="128" width="284" height="102" rx="10" class="gf-box gf-box-amber" />
      <text x="350" y="149" class="gf-t-title">{{ en ? '6-Tier DataScope GORM Plugin' : '6 档数据范围 GORM 自动过滤' }}</text>
      <text x="350" y="168" class="gf-t-sub">all · department · department_tree</text>
      <text x="350" y="186" class="gf-t-sub">self (default) · custom · none</text>
      <text x="350" y="204" class="gf-t-sub">{{ en ? 'Scoped: Users / Files / Logs' : '已接入用户、文件、操作与登录日志' }}</text>
      <text x="350" y="221" class="gf-t-mono">role_data_scope_departments · Cache</text>

      <rect x="638" y="128" width="282" height="102" rx="10" class="gf-box" />
      <text x="650" y="149" class="gf-t-title">{{ en ? 'HR Multi-Dept & Headcount' : 'HR 多部门任职与编制树' }}</text>
      <text x="650" y="168" class="gf-t-sub">{{ en ? 'Primary / Secondary Depts' : '主/兼职部门 (user_departments)' }}</text>
      <text x="650" y="186" class="gf-t-sub">{{ en ? 'Dept Headcount & Leader ID' : '编制 (dept_headcounts) 与部门主管' }}</text>
      <text x="650" y="204" class="gf-t-sub">{{ en ? 'BPM Leader Rule & Posts M2M' : '支撑 BPM 部门主管审批与多岗位' }}</text>
      <text x="650" y="221" class="gf-t-mono">GraphCanvas Interactive Org Tree</text>

      <!-- Effective Permission Formula Bus -->
      <rect x="40" y="244" width="880" height="36" rx="9" class="gf-bus" />
      <text x="480" y="266" text-anchor="middle" class="gf-t-bus">
        {{ en
          ? 'Effective Perms = (Role Grants ∩ Tenant Package) \\ 11 platformOnlyPermissionPrefixes → PermissionTraceGraph'
          : '最终生效权限 =（角色授权 ∩ 租户套餐上限）\\ 11 类平台保留前缀 → PermissionTraceGraph 可视化溯源' }}
      </text>

      <!-- Row 3: Persistence, Cache & Internal gRPC -->
      <rect x="24" y="322" width="292" height="64" rx="11" class="gf-box gf-box-emerald" />
      <text x="38" y="346" class="gf-t-title">PostgreSQL (public · gak_rt_core)</text>
      <text x="38" y="366" class="gf-t-mono">users · roles · permissions · depts</text>

      <rect x="334" y="322" width="292" height="64" rx="11" class="gf-box gf-box-emerald" />
      <text x="348" y="346" class="gf-t-title">{{ en ? 'Redis 8 Permission & Tree Cache' : 'Redis 8 权限集合与部门树缓存' }}</text>
      <text x="348" y="366" class="gf-t-mono">user:permissions:&lt;id&gt; · Dept Tree</text>

      <rect x="644" y="322" width="292" height="64" rx="11" class="gf-box" />
      <text x="658" y="346" class="gf-t-title">{{ en ? 'gRPC :9083 → Core & Engines' : '内部 gRPC :9083 → 鉴权与业务引擎' }}</text>
      <text x="658" y="366" class="gf-t-mono">auth · system · bpm · audit (mTLS)</text>

      <!-- Edges -->
      <path d="M 246 66 L 246 90" class="gf-edge gf-edge-brand" marker-end="url(#rb-arr-brand)" />
      <path d="M 714 66 L 714 90" class="gf-edge gf-edge-brand" marker-end="url(#rb-arr-brand)" />
      <path d="M 170 294 L 170 320" class="gf-edge gf-edge-emerald" marker-end="url(#rb-arr-emerald)" />
      <path d="M 480 294 L 480 320" class="gf-edge gf-edge-emerald" marker-end="url(#rb-arr-emerald)" />
      <path d="M 790 294 L 790 320" class="gf-edge" marker-end="url(#rb-arr)" />
    </svg>

    <!-- 16. Multi-Tenant Lifecycle, Package Quota Ceiling & 7/7 FORCE RLS -->
    <svg v-else-if="variant === 'tenant'" viewBox="0 0 960 406" class="gf-diagram-svg" role="img" :aria-label="figureLabel">
      <defs>
        <marker id="tn-arr" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-fill" />
        </marker>
        <marker id="tn-arr-brand" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-brand" />
        </marker>
        <marker id="tn-arr-amber" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-amber" />
        </marker>
        <marker id="tn-arr-emerald" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-emerald" />
        </marker>
      </defs>

      <!-- Row 1: Tenant Context Resolution -->
      <rect x="24" y="14" width="588" height="56" rx="11" class="gf-box gf-box-brand" />
      <rect x="25" y="24" width="3" height="36" rx="1.5" class="gf-bar-brand" />
      <text x="42" y="36" class="gf-t-title">{{ en ? 'Tenant Context Resolution: tenant_code → Subdomain → default' : '租户上下文解析：显式 tenant_code → 子域名提取 → default 租户' }}</text>
      <text x="42" y="55" class="gf-t-mono">Traefik auth-sanitize (Strip Spoofed Headers) → JWT Claims → X-Auth-Tenant-ID</text>

      <rect x="628" y="14" width="308" height="56" rx="11" class="gf-box gf-box-amber" />
      <text x="642" y="36" class="gf-t-title">{{ en ? 'Platform Admin Tenant Acting' : '平台管理员跨租户代管' }}</text>
      <text x="642" y="55" class="gf-t-mono">X-Act-Tenant-ID · /system/tenant*</text>

      <!-- Row 2: 3 SaaS Governance Pillars -->
      <rect x="24" y="96" width="292" height="132" rx="11" class="gf-box gf-box-brand" />
      <text x="38" y="120" class="gf-t-title">{{ en ? '1. Tenant Lifecycle & Quotas' : '1. 租户生命周期与配额上限' }}</text>
      <text x="38" y="142" class="gf-t-sub">{{ en ? 'Create / Enable / Disable Tenant' : '租户创建 / 启停（禁用即拒登）' }}</text>
      <text x="38" y="162" class="gf-t-sub">{{ en ? 'User Count & Storage Ceilings' : '用户人数上限与文件存储配额' }}</text>
      <text x="38" y="182" class="gf-t-sub">{{ en ? 'AI Token / IM / CC Concurrency' : '联动 AI 额度 / IM / 呼叫并发门控' }}</text>
      <text x="38" y="210" class="gf-t-mono">GET/POST/PUT /api/v1/tenants</text>

      <rect x="334" y="96" width="292" height="132" rx="11" class="gf-box gf-box-amber" />
      <text x="348" y="120" class="gf-t-title">{{ en ? '2. Tenant Package Ceiling' : '2. 租户套餐权限上限' }}</text>
      <text x="348" y="142" class="gf-t-sub">{{ en ? 'Role Assign: grants ⊆ package' : '分配校验：角色权限 ⊆ 套餐集合' }}</text>
      <text x="348" y="162" class="gf-t-sub">{{ en ? 'Out-of-Bounds Codes Listed' : '越界权限码逐项明示拒绝' }}</text>
      <text x="348" y="182" class="gf-t-sub">{{ en ? 'Shrink Does Not Break Existing' : '缩容不回收存量，仅拦截新增' }}</text>
      <text x="348" y="210" class="gf-t-mono">Delete Blocked While Bound</text>

      <rect x="644" y="96" width="292" height="132" rx="11" class="gf-box gf-box-amber" />
      <text x="658" y="120" class="gf-t-title">{{ en ? '3. Platform-Only Hard Wall' : '3. 11 类平台保留权限硬隔离' }}</text>
      <text x="658" y="142" class="gf-t-sub">system:{tenant,setting,codegen}:*</text>
      <text x="658" y="162" class="gf-t-sub">system:{edge-cert,gateway,job}:*</text>
      <text x="658" y="182" class="gf-t-sub">monitor:gateway:* · ai:model:*</text>
      <text x="658" y="210" class="gf-t-mono">{{ en ? 'Blocked Even Without Package' : '无套餐普通租户亦强制拒发' }}</text>

      <!-- Row 3: 3-Layer Isolation & 7/7 FORCE RLS Zone -->
      <rect x="24" y="254" width="912" height="138" rx="14" class="gf-zone" />
      <text x="40" y="276" class="gf-t-title">{{ en ? '3-Layer Fail-Closed Tenant Isolation · 7/7 Domains Default *_DB_SCOPE=strict' : '三层 Fail-Closed 租户数据隔离 · 全部 7/7 运行域默认 *_DB_SCOPE=strict' }}</text>

      <rect x="40" y="288" width="282" height="52" rx="9" class="gf-box gf-box-brand" />
      <text x="52" y="309" class="gf-t-title">L1: dbscope.Tenant(db, tid)</text>
      <text x="52" y="328" class="gf-t-mono">tid==0 / Mismatch → 0 SQL Reject</text>

      <rect x="338" y="288" width="284" height="52" rx="9" class="gf-box" />
      <text x="350" y="309" class="gf-t-title">{{ en ? 'L2: GORM Tenant Plugin' : 'L2: shared/pkg/tenant 插件' }}</text>
      <text x="350" y="328" class="gf-t-mono">Auto tenant_id=? (Schema-Driven)</text>

      <rect x="638" y="288" width="282" height="52" rx="9" class="gf-box gf-box-emerald" />
      <text x="650" y="309" class="gf-t-title">{{ en ? 'L3: PG FORCE RLS (7/7 strict)' : 'L3: PG FORCE RLS（7/7 strict）' }}</text>
      <text x="650" y="328" class="gf-t-mono">set_config(gak.scope) · Unmarked=deny</text>

      <rect x="40" y="352" width="880" height="28" rx="8" class="gf-bus" />
      <text x="480" y="370" text-anchor="middle" class="gf-t-bus">
        7 NOBYPASSRLS Roles (gak_rt_{core,ai,im,cc,bpm,ticket,notify}) → 9 Schemas · Opt-In: dbscope.Worker / System
      </text>

      <!-- Edges -->
      <path d="M 170 70 L 170 94" class="gf-edge gf-edge-brand" marker-end="url(#tn-arr-brand)" />
      <path d="M 480 70 L 480 94" class="gf-edge gf-edge-brand" marker-end="url(#tn-arr-brand)" />
      <path d="M 790 70 L 790 94" class="gf-edge gf-edge-amber" marker-end="url(#tn-arr-amber)" />
      <path d="M 170 228 L 170 252" class="gf-edge gf-edge-emerald" marker-end="url(#tn-arr-emerald)" />
      <path d="M 480 228 L 480 252" class="gf-edge gf-edge-emerald" marker-end="url(#tn-arr-emerald)" />
      <path d="M 790 228 L 790 252" class="gf-edge gf-edge-emerald" marker-end="url(#tn-arr-emerald)" />
      <path d="M 322 314 L 336 314" class="gf-edge" marker-end="url(#tn-arr)" />
      <path d="M 622 314 L 636 314" class="gf-edge gf-edge-emerald" marker-end="url(#tn-arr-emerald)" />
    </svg>

    <!-- 17. Audit Service Outbox, SHA-256 Hash Chain, Webhooks & Compliance Export -->
    <svg v-else-if="variant === 'audit'" viewBox="0 0 960 406" class="gf-diagram-svg" role="img" :aria-label="figureLabel">
      <defs>
        <marker id="ad-arr" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-fill" />
        </marker>
        <marker id="ad-arr-brand" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-brand" />
        </marker>
        <marker id="ad-arr-emerald" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-emerald" />
        </marker>
      </defs>

      <!-- Row 1: Ingestion Producers -->
      <rect x="24" y="14" width="292" height="54" rx="10" class="gf-box gf-box-brand" />
      <text x="38" y="36" class="gf-t-title">{{ en ? 'HTTP OperationLog Middleware' : 'HTTP 操作日志异步中间件' }}</text>
      <text x="38" y="54" class="gf-t-mono">1000 Buffer · Masked · 2s Timeout</text>

      <rect x="334" y="14" width="292" height="54" rx="10" class="gf-box gf-box-brand" />
      <text x="348" y="36" class="gf-t-title">{{ en ? 'Auth Login & Security Events' : '登录事件与安全异常上报' }}</text>
      <text x="348" y="54" class="gf-t-mono">NATS JetStream (7d MaxAge Stream)</text>

      <rect x="644" y="14" width="292" height="54" rx="10" class="gf-box gf-box-emerald" />
      <text x="658" y="36" class="gf-t-title">{{ en ? 'Transactional audittrail Outbox' : '同事务核心表审计 Outbox' }}</text>
      <text x="658" y="54" class="gf-t-mono">public.outbox_events (Fail-Closed TX)</text>

      <!-- Row 2: audit-service Zone -->
      <rect x="24" y="94" width="912" height="198" rx="14" class="gf-zone" />
      <text x="40" y="116" class="gf-t-title">audit-service (:8085 HTTP · :9082 gRPC mTLS · 2+ HA · CORE_DB_SCOPE=strict)</text>

      <rect x="40" y="130" width="282" height="100" rx="10" class="gf-box gf-box-brand" />
      <text x="52" y="151" class="gf-t-title">{{ en ? 'Idempotent Ingest & 3 Logs' : '幂等消费与三类日志落库' }}</text>
      <text x="52" y="170" class="gf-t-sub">{{ en ? 'audit_event_receipts Dedupe TX' : '事务回执 ON CONFLICT 零重复' }}</text>
      <text x="52" y="188" class="gf-t-sub">{{ en ? 'operation_logs · login_logs' : '操作日志 · 登录日志 (ip2region)' }}</text>
      <text x="52" y="206" class="gf-t-sub">{{ en ? 'audit_logs (Before/After Diff)' : '业务审计（脱敏前后 JSON Diff）' }}</text>
      <text x="52" y="222" class="gf-t-mono">Security Anomaly Detector</text>

      <rect x="338" y="130" width="284" height="100" rx="10" class="gf-box gf-box-emerald" />
      <text x="350" y="151" class="gf-t-title">{{ en ? 'SHA-256 Tamper-Evident Chain' : '租户级 SHA-256 防篡改哈希链' }}</text>
      <text x="350" y="170" class="gf-t-sub">{{ en ? 'POST /seal-chain (Advisory Lock)' : 'seal-chain 事务锁按租户串行封存' }}</text>
      <text x="350" y="188" class="gf-t-sub">{{ en ? 'prev_hash → entry_hash (id ASC)' : 'prev_hash → entry_hash 链式摘要' }}</text>
      <text x="350" y="206" class="gf-t-sub">{{ en ? 'GET /verify-chain → broken_ids' : 'verify-chain 逐行核验篡改定位' }}</text>
      <text x="350" y="222" class="gf-t-mono">audit_logs Exempt From Auto-Prune</text>

      <rect x="638" y="130" width="282" height="100" rx="10" class="gf-box gf-box-amber" />
      <text x="650" y="151" class="gf-t-title">{{ en ? 'SSRF-Safe Outbound Webhooks' : 'SSRF 防护 Webhook 与验签' }}</text>
      <text x="650" y="170" class="gf-t-sub">{{ en ? 'webhookx Private CIDR / DNS Guard' : 'webhookx 拦截私网与 DNS 重绑定' }}</text>
      <text x="650" y="188" class="gf-t-sub">{{ en ? 'HMAC-SHA256 v1 Sign & Verify' : 'HMAC-SHA256 签名与在线验签器' }}</text>
      <text x="650" y="206" class="gf-t-sub">{{ en ? 'Secret Rotation & Redeliver' : '密钥轮换、投递日志与失败重投' }}</text>
      <text x="650" y="222" class="gf-t-mono">/api/v1/webhooks* · /deliveries</text>

      <rect x="40" y="244" width="880" height="34" rx="9" class="gf-bus" />
      <text x="480" y="265" text-anchor="middle" class="gf-t-bus">
        {{ en
          ? 'leader.RunSingleton HA: Retention Pruning (AUDIT_LOG_RETENTION_DAYS) + Security Detector + jobbeat Heartbeat'
          : 'leader.RunSingleton 多副本选主：操作/登录日志留存清理（默认关闭）+ 安全异常检测 + jobbeat 心跳' }}
      </text>

      <!-- Row 3: Storage, Compliance Export & Downstream -->
      <rect x="24" y="320" width="292" height="68" rx="11" class="gf-box gf-box-emerald" />
      <text x="38" y="346" class="gf-t-title">PostgreSQL (audit_svc · public)</text>
      <text x="38" y="368" class="gf-t-mono">gak_rt_core FORCE RLS · Receipts</text>

      <rect x="334" y="320" width="292" height="68" rx="11" class="gf-box gf-box-brand" />
      <text x="348" y="346" class="gf-t-title">{{ en ? 'Compliance CSV / JSON Export' : '合规 CSV / JSON 导出与审计台' }}</text>
      <text x="348" y="368" class="gf-t-mono">X-Audit-Export-SHA256 · DataScope</text>

      <rect x="644" y="320" width="292" height="68" rx="11" class="gf-box" />
      <text x="658" y="346" class="gf-t-title">{{ en ? 'notify-service & External Hooks' : 'notify-service 告警与外部 Webhook' }}</text>
      <text x="658" y="368" class="gf-t-mono">Risk Alerts · HTTPS Verified Targets</text>

      <!-- Edges -->
      <path d="M 170 68 L 170 92" class="gf-edge gf-edge-brand" marker-end="url(#ad-arr-brand)" />
      <path d="M 480 68 L 480 92" class="gf-edge gf-edge-brand" marker-end="url(#ad-arr-brand)" />
      <path d="M 790 68 L 790 92" class="gf-edge gf-edge-emerald" marker-end="url(#ad-arr-emerald)" />
      <path d="M 170 292 L 170 318" class="gf-edge gf-edge-emerald" marker-end="url(#ad-arr-emerald)" />
      <path d="M 480 292 L 480 318" class="gf-edge gf-edge-brand" marker-end="url(#ad-arr-brand)" />
      <path d="M 790 292 L 790 318" class="gf-edge" marker-end="url(#ad-arr)" />
    </svg>

    <!-- 18. Observability Stack, Gateway Governance & OTel Topology -->
    <svg v-else-if="variant === 'observability'" viewBox="0 0 960 406" class="gf-diagram-svg" role="img" :aria-label="figureLabel">
      <defs>
        <marker id="ob-arr" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-fill" />
        </marker>
        <marker id="ob-arr-brand" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-brand" />
        </marker>
        <marker id="ob-arr-amber" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-amber" />
        </marker>
        <marker id="ob-arr-emerald" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-emerald" />
        </marker>
      </defs>

      <!-- Row 1: Telemetry & Edge Sources -->
      <rect x="24" y="14" width="444" height="54" rx="10" class="gf-box gf-box-brand" />
      <text x="40" y="36" class="gf-t-title">{{ en ? '12 Go Services & allinone-core Telemetry' : '12 微服务与 allinone-core 遥测埋点' }}</text>
      <text x="40" y="54" class="gf-t-mono">/health/{live,ready} · shared/pkg/metrics · jobbeat · OTel</text>

      <rect x="492" y="14" width="444" height="54" rx="10" class="gf-box gf-box-amber" />
      <text x="508" y="36" class="gf-t-title">{{ en ? 'Traefik v3 Gateway + Host / PG / Redis' : 'Traefik v3 边缘网关 + 主机 / PG / Redis 指标源' }}</text>
      <text x="508" y="54" class="gf-t-mono">Traefik API &amp; File Provider · node_exporter · DB Probes</text>

      <!-- Row 2 Left: monitor-service Zone -->
      <rect x="24" y="94" width="566" height="194" rx="14" class="gf-zone" />
      <text x="40" y="116" class="gf-t-title">monitor-service (:8081/:9081 · 2+ HA · leader.RunSingleton)</text>

      <rect x="40" y="130" width="260" height="74" rx="9" class="gf-box gf-box-brand" />
      <text x="52" y="151" class="gf-t-title">{{ en ? 'Health, Jobs & DB/Redis' : '服务健康、任务心跳与设施' }}</text>
      <text x="52" y="170" class="gf-t-sub">{{ en ? '/monitor/services (10s Poll)' : '/monitor/services 并发探活' }}</text>
      <text x="52" y="189" class="gf-t-mono">ops_job_heartbeats (&gt;2× Stale)</text>

      <rect x="314" y="130" width="260" height="74" rx="9" class="gf-box gf-box-amber" />
      <text x="326" y="151" class="gf-t-title">{{ en ? 'Gateway Governance' : 'Traefik 网关治理与回放' }}</text>
      <text x="326" y="170" class="gf-t-sub">{{ en ? '/monitor/gateway · Diagnostics' : '/monitor/gateway 路由诊断与策略' }}</text>
      <text x="326" y="189" class="gf-t-mono">gateway_revisions Rollback (409)</text>

      <rect x="40" y="214" width="534" height="60" rx="9" class="gf-box" />
      <text x="52" y="236" class="gf-t-title">{{ en ? 'Built-In Alert Engine (monitor_svc · SMTP · Ack · Silences)' : '内置告警规则引擎（monitor_svc · SMTP 邮件 · 认领 · 静默窗）' }}</text>
      <text x="52" y="257" class="gf-t-mono">ok → pending → firing · 6 Host/PG/Redis Metrics · CORE_DB_SCOPE=strict</text>

      <!-- Row 2 Right: Cloud-Native Telemetry Stack -->
      <rect x="616" y="94" width="320" height="194" rx="14" class="gf-zone" />
      <text x="632" y="116" class="gf-t-title">{{ en ? 'Cloud-Native Telemetry Stack' : '云原生指标与链路追踪栈' }}</text>

      <rect x="632" y="130" width="288" height="66" rx="9" class="gf-box gf-box-emerald" />
      <text x="644" y="152" class="gf-t-title">{{ en ? 'Prometheus + ServiceMonitor' : 'Prometheus + Helm ServiceMonitor' }}</text>
      <text x="644" y="174" class="gf-t-mono">15s Scrape · rules/ · allinone-fscc</text>

      <rect x="632" y="208" width="288" height="66" rx="9" class="gf-box gf-box-brand" />
      <text x="644" y="230" class="gf-t-title">{{ en ? 'OpenTelemetry OTLP Tracing' : 'OpenTelemetry OTLP 分布式链路' }}</text>
      <text x="644" y="252" class="gf-t-mono">OTLP (:4317) · request_id Trace</text>

      <!-- Row 3: Storage, Alert Delivery & Visualization -->
      <rect x="24" y="318" width="292" height="70" rx="11" class="gf-box gf-box-emerald" />
      <text x="38" y="344" class="gf-t-title">PostgreSQL (monitor_svc) + Redis</text>
      <text x="38" y="366" class="gf-t-mono">gak_rt_core FORCE RLS · Leader</text>

      <rect x="334" y="318" width="292" height="70" rx="11" class="gf-box gf-box-amber" />
      <text x="348" y="344" class="gf-t-title">Alertmanager → notify-service</text>
      <text x="348" y="366" class="gf-t-mono">/internal/alerts (403 Edge) · SMTP</text>

      <rect x="644" y="318" width="292" height="70" rx="11" class="gf-box gf-box-brand" />
      <text x="658" y="344" class="gf-t-title">{{ en ? 'Grafana Dashboards & Jaeger' : 'Grafana 预置看板与 Jaeger 追踪' }}</text>
      <text x="658" y="366" class="gf-t-mono">Core · fscc.json · im-realtime.json</text>

      <!-- Edges -->
      <path d="M 246 68 L 246 92" class="gf-edge gf-edge-brand" marker-end="url(#ob-arr-brand)" />
      <path d="M 540 68 L 540 92" class="gf-edge gf-edge-amber" marker-end="url(#ob-arr-amber)" />
      <path d="M 776 68 L 776 92" class="gf-edge gf-edge-emerald" marker-end="url(#ob-arr-emerald)" />
      <path d="M 616 164 L 592 164" class="gf-edge gf-edge-emerald" marker-end="url(#ob-arr-emerald)" />
      <path d="M 170 288 L 170 316" class="gf-edge gf-edge-emerald" marker-end="url(#ob-arr-emerald)" />
      <path d="M 480 288 L 480 316" class="gf-edge gf-edge-amber" marker-end="url(#ob-arr-amber)" />
      <path d="M 700 288 L 700 302 L 560 302 L 560 316" class="gf-edge gf-edge-amber" marker-end="url(#ob-arr-amber)" />
      <path d="M 790 288 L 790 316" class="gf-edge gf-edge-brand" marker-end="url(#ob-arr-brand)" />
    </svg>

    <!-- 19. Code Generator Schema Introspection & Full-Stack Output Pipeline -->
    <svg v-else viewBox="0 0 960 404" class="gf-diagram-svg" role="img" :aria-label="figureLabel">
      <defs>
        <marker id="cg-arr" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-fill" />
        </marker>
        <marker id="cg-arr-brand" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-brand" />
        </marker>
        <marker id="cg-arr-emerald" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M 1 2 L 8 5 L 1 8 z" class="gf-arrow-emerald" />
        </marker>
      </defs>

      <!-- Row 1: Introspection -> Wizard -->
      <rect x="24" y="14" width="432" height="58" rx="10" class="gf-box gf-box-emerald" />
      <text x="40" y="37" class="gf-t-title">{{ en ? '1. PostgreSQL Schema Introspection' : '1. PostgreSQL 表结构反射（SchemaInspector）' }}</text>
      <text x="40" y="56" class="gf-t-mono">dbscope.System(db) · PK/Columns/FKs · Skip Audit Cols</text>

      <rect x="500" y="14" width="436" height="58" rx="10" class="gf-box gf-box-brand" />
      <text x="516" y="37" class="gf-t-title">{{ en ? '2. 3-Step Wizard & Relations (/system/codegen)' : '2. 三步向导与关系配置（/system/codegen）' }}</text>
      <text x="516" y="56" class="gf-t-mono">Single/Tree/Sub · M2O/M2M/Dict · TargetService</text>

      <!-- Row 2: Codegen Engine & Delivery Gate -->
      <rect x="24" y="98" width="912" height="126" rx="14" class="gf-zone" />
      <text x="40" y="120" class="gf-t-title">system-service (:8084 · 2+ HA · CORE_DB_SCOPE=strict) · Codegen Engine &amp; Delivery Gate</text>

      <rect x="40" y="132" width="282" height="76" rx="10" class="gf-box gf-box-brand" />
      <text x="52" y="153" class="gf-t-title">{{ en ? 'Template Planner & Diffs' : '计划构建与四处接线差异' }}</text>
      <text x="52" y="172" class="gf-t-sub">{{ en ? 'BuildPlan + Baked Repo Snapshot' : '内置仓库快照 · 预览零挂载可用' }}</text>
      <text x="52" y="191" class="gf-t-mono">Routes · Frontend · Sidebar · Menu</text>

      <rect x="338" y="132" width="284" height="76" rx="10" class="gf-box" />
      <text x="350" y="153" class="gf-t-title">{{ en ? 'Safe Preview & ZIP Export' : '在线预览与 ZIP 离线交付' }}</text>
      <text x="350" y="172" class="gf-t-sub">{{ en ? 'Per-File Content & Patch Diff' : '逐文件查看代码与接线变更差异' }}</text>
      <text x="350" y="191" class="gf-t-mono">POST /preview · /download (.zip)</text>

      <rect x="638" y="132" width="282" height="76" rx="10" class="gf-box gf-box-amber" />
      <text x="650" y="153" class="gf-t-title">{{ en ? 'Guarded Repo Write (Off Default)' : '仓库安全落盘（默认全关）' }}</text>
      <text x="650" y="172" class="gf-t-sub">{{ en ? '4 Gates: Env + Root + Admin + Perm' : '四重门禁：双开关 + 平台管理员 + 权限' }}</text>
      <text x="650" y="191" class="gf-t-mono">Symlink Jail · Stage + Backup + Lock</text>

      <!-- Row 3: 10-11 Full-Stack Artifacts -->
      <rect x="24" y="252" width="292" height="136" rx="11" class="gf-box gf-box-brand" />
      <text x="38" y="276" class="gf-t-title">{{ en ? 'Go Layered Backend (5 Files)' : 'Go 分层后端产物（5 文件）' }}</text>
      <text x="38" y="298" class="gf-t-sub">Model · DAO · Service · API</text>
      <text x="38" y="318" class="gf-t-sub">{{ en ? 'Unit Test Scaffold (*_test.go)' : 'Go 单元测试骨架（*_test.go）' }}</text>
      <text x="38" y="338" class="gf-t-sub">{{ en ? 'tenant_id + dbscope + DataScope' : 'tenant_id + dbscope + 可选数据范围' }}</text>
      <text x="38" y="366" class="gf-t-mono">Bounded .Limit() · Fullread Safe</text>

      <rect x="334" y="252" width="292" height="136" rx="11" class="gf-box gf-box-brand" />
      <text x="348" y="276" class="gf-t-title">{{ en ? 'React 19 + AntD 6 UI (4 Files)' : 'React 19 + AntD 6 前端（4 文件）' }}</text>
      <text x="348" y="298" class="gf-t-sub">{{ en ? 'Axios API + CRUD index.tsx' : 'Axios 封装 + 列表/弹窗 index.tsx' }}</text>
      <text x="348" y="318" class="gf-t-sub">{{ en ? 'useTranslation() + i18n JSON' : 'useTranslation() + i18n 词条片段' }}</text>
      <text x="348" y="338" class="gf-t-sub">{{ en ? 'Playwright E2E Flow Spec' : 'Playwright E2E 冒烟测试用例' }}</text>
      <text x="348" y="366" class="gf-t-mono">Input / Select / Switch / Subtable</text>

      <rect x="644" y="252" width="292" height="136" rx="11" class="gf-box gf-box-emerald" />
      <text x="658" y="276" class="gf-t-title">{{ en ? 'SQL Seed & Routing (1–2 Files)' : '权限迁移与网关片段（1–2 文件）' }}</text>
      <text x="658" y="298" class="gf-t-sub">{{ en ? 'Goose Permission & Menu SQL' : 'Goose 权限点 + 菜单种子迁移 SQL' }}</text>
      <text x="658" y="318" class="gf-t-sub">{{ en ? 'Grants to super_admin Role' : '自动挂载至 super_admin 角色' }}</text>
      <text x="658" y="338" class="gf-t-sub">{{ en ? 'Optional .traefik.yml Snippet' : '跨服务自动生成 .traefik.yml 路由' }}</text>
      <text x="658" y="366" class="gf-t-mono">000000_codegen_&lt;module&gt;.sql</text>

      <!-- Edges -->
      <path d="M 456 43 L 498 43" class="gf-edge gf-edge-emerald" marker-end="url(#cg-arr-emerald)" />
      <path d="M 240 72 L 240 96" class="gf-edge gf-edge-emerald" marker-end="url(#cg-arr-emerald)" />
      <path d="M 718 72 L 718 96" class="gf-edge gf-edge-brand" marker-end="url(#cg-arr-brand)" />
      <path d="M 170 224 L 170 250" class="gf-edge gf-edge-brand" marker-end="url(#cg-arr-brand)" />
      <path d="M 480 224 L 480 250" class="gf-edge gf-edge-brand" marker-end="url(#cg-arr-brand)" />
      <path d="M 790 224 L 790 250" class="gf-edge gf-edge-emerald" marker-end="url(#cg-arr-emerald)" />
    </svg>

    <figcaption class="gf-diagram-caption">
      <span>{{ figureLabel }}</span>
      <span class="gf-diagram-badge">v2.5.0</span>
    </figcaption>
  </figure>
</template>

<style scoped>
.gf-diagram-card {
  margin: 20px 0 24px;
  padding: 14px 14px 10px;
  border-radius: 14px;
  border: 1px solid var(--vp-c-divider);
  background: var(--vp-c-bg-soft);
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.06);
  overflow: hidden;
}
.gf-diagram-caption {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-top: 10px;
  padding-top: 8px;
  border-top: 1px solid var(--vp-c-divider);
  font-size: 12px;
  font-weight: 500;
  color: var(--vp-c-text-3);
}
.gf-diagram-badge {
  flex-shrink: 0;
  padding: 1px 7px;
  border-radius: 999px;
  background: var(--vp-c-brand-soft);
  color: var(--vp-c-brand-1);
  font: 650 11px/1.6 var(--vp-font-family-mono);
  font-variant-numeric: tabular-nums;
}
.gf-diagram-svg {
  display: block;
  width: 100%;
  height: auto;
  font-family: var(--vp-font-family-base);
  font-variant-numeric: tabular-nums;
}
.gf-zone {
  fill: color-mix(in srgb, var(--vp-c-bg) 72%, var(--vp-c-bg-soft));
  stroke: var(--vp-c-divider);
  stroke-width: 1.1;
  stroke-dasharray: 5 4;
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
.gf-edge-emerald { stroke: #059669; }
:global(.dark) .gf-edge-amber { stroke: #fbbf24; }
:global(.dark) .gf-edge-emerald { stroke: #34d399; }
.gf-dashed { stroke-dasharray: 5 4; }
.gf-arrow-fill { fill: var(--vp-c-text-3); }
.gf-arrow-brand { fill: var(--vp-c-brand-1); }
.gf-arrow-amber { fill: #d97706; }
.gf-arrow-emerald { fill: #059669; }
:global(.dark) .gf-arrow-amber { fill: #fbbf24; }
:global(.dark) .gf-arrow-emerald { fill: #34d399; }
</style>
