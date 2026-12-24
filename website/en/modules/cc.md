---
title: "FreeSWITCH Call Center"
description: "GopherForge v2.5.0 Call Center architecture guide: Kamailio SBC + rtpengine + stateless multi-node FreeSWITCH cluster, cc-service Redis Pub/Sub cross-replica WS hub & leader election HA, MOS hardening (000098), real-time VoiceGW & AI copilot (000099), distributed ACD & predictive dialer (000100), AI Voicebot (000101), and multi-tenant SIP domains (000103)."
---

# FreeSWITCH Call Center

GopherForge's Call Center combines the control plane **`cc-service`** (default port `8089`, isolated in `cc_svc` schema) with the independently deployable media & edge stack **`freeswitch-cc/`** (Kamailio 5.8 SBC + `rtpengine` + stateless FreeSWITCH media nodes + Go `control-api`). In `v2.4.0`, the module completed its **5-phase architecture upgrade (Phase 0–4)** spanning control-plane hardening, real-time streaming Voice AI, Redis-backed distributed ACD & predictive dialing, AI Voicebots, and stateless multi-node SBC clustering — while keeping single-node deployments 100% backward-compatible.

## Architecture & Signaling / Media Flow

```mermaid
flowchart LR
  Clients["WebRTC WebPhone / SIP Endpoints / Carrier SIP Trunks"]
  SBC["Kamailio 5.8 Edge SBC (UDP/TCP 5060 · TLS 5061 · WSS 7443)"]
  RTP["rtpengine Media Anchor (DTLS-SRTP ↔ RTP · NAT Traversal)"]
  FS["Stateless FS Cluster (mod_xml_curl · JSON ESL · mod_audio_stream)"]
  CtrlAPI["freeswitch-cc control-api (:8090 · Multi-Node ESL Pool)"]
  CC["cc-service Control Plane (:8089 · ACD / Dialer / VoiceGW / VoiceBot)"]
  Infra["Redis (ACD Queues/State/Leader) · PostgreSQL (cc_svc) · MinIO/S3 (Recordings)"]
  Kernel["AI Agent Kernel / KB / Ticket / Notify"]

  Clients -->|"SIP / WSS Signaling"| SBC
  Clients -.->|"SRTP / RTP Media"| RTP
  SBC -->|"dispatcher Probing & Failover"| FS
  SBC <-->|"ng Protocol :22222"| RTP
  RTP -.->|"RTP Media"| FS
  FS <-->|"xml_curl / JSON ESL / bgapi"| CtrlAPI
  FS -->|"mod_audio_stream (HMAC-SHA256 WS)"| CC
  CtrlAPI <-->|"REST (X-CC-Token) / Webhook (HMAC)"| CC
  CC --> Infra
  CC <-->|"SSE Tool Calls / KB Assist / Auto-Ticket"| Kernel
```

| Boundary | Security & Decoupling | Details |
|----------|-----------------------|---------|
| Edge Ingress → Media Cluster | Kamailio `pike` + `htable` + `topoh` + `dispatcher` + `rtpengine` | Blocks SIP scanners and flood traffic, hides internal FreeSWITCH topology, actively probes/fails over media nodes, and transcodes WebRTC DTLS-SRTP ↔ SIP RTP |
| Control → Media | `CC_FS_API_BASE` + `X-CC-Token` | Media runs in its own Compose/Swarm stack for independent upgrades; unset `CC_FS_API_BASE` fails closed with no synthetic data |
| Media → Control | `X-CC-Signature` (HMAC-SHA256) + `CC_CDR_AUTH` / `CC_CID_AUTH` | Webhook, `/cdr`, and `/cid` reject requests (`503`) in production when credentials are missing or weak |
| Live Audio Stream WS | `GET /api/v1/cc/internal/voice-stream` (HMAC-SHA256 signed) | FreeSWITCH `mod_audio_stream` streams audio into `cc/internal/voicegw`, strictly verifying signatures and bounding concurrency via `CC_VOICE_MAX_STREAMS` |
| Screen-Pop WS & Multi-Replica HA | `POST /api/v1/cc/ws/ticket` (Redis cross-replica 60s single-use anti-replay ticket) + Redis Pub/Sub `cc:hub:events` | Keeps long-lived JWTs out of URLs; since `v2.5.0`, `cc/internal/hub` fans out screen-pop & status events across replicas over Redis Pub/Sub (with `instanceID` loop suppression) and `leader.RunSingleton` guards background loops, unlocking `replicas: 2+` HA |
| Edge Deny & Tenant Scoping | `internal-api-deny` + `CC_DB_SCOPE=strict` (`dbscope.Tenant` vs `dbscope.Worker`) | Edge Traefik blocks external `/api/v1/cc/internal/voice-notify*`; `gak_rt_cc` enforces PostgreSQL `FORCE RLS` DefaultDeny while settlement, archive, dialer, and billing loops explicitly run under `dbscope.Worker` |

## v2.4.0 Five-Phase Architecture Upgrade (Phase 0–4)

### Phase 0: Control-Plane & Call-Quality Hardening (Migration `000098`)

- **Full-Event JSON ESL, Restart Reconciliation & `bgapi`**: `control-api` subscribes to full FreeSWITCH events in JSON format and tracks `Core-UUID`; whenever a FreeSWITCH node restarts and changes `Core-UUID`, in-flight calls are reconciled automatically to eliminate ghost channels. Heavy ESL commands execute asynchronously via `bgapi`, backed by `FreeSWITCHESLEventsDropped` drop counters.
- **Fully Stateless `mod_xml_curl`**: `xml_curl.conf.xml` serves **`directory`** (SIP auth), **`configuration`** (gateways/IVRs/queues/conferences/ring-groups), and **`dialplan`** (dynamic routing and time-routes) over BasicAuth HTTP POST to `POST /v1/fs-xml`. SIP secrets never touch disk XML, while misses gracefully fall back to static defaults.
- **Per-Call RTP Telemetry & Carrier Quality Reports**: Migration `000098_cc_quality_recording_compliance.sql` adds `mos`, `jitter_ms`, `packet_loss_pct`, `pdd_ms`, `hangup_disposition`, and `gateway_name` (plus composite index `idx_cc_calls_tenant_gw_started`) to `cc_calls`. Exposes per-gateway quality analytics (`GET /api/v1/cc/reports/quality`), CDR MOS badges, and Prometheus/Grafana alerts (`FreeSWITCHLowCallMOS` `< 3.5`, `FreeSWITCHHighPacketLoss` `> 5%`).
- **Unified Stereo Recording, Privacy Pause & S3/MinIO Archival**: Standardized stereo recording (`RECORD_STEREO=true`) with mid-call PCI/PII privacy pause/resume (`POST /api/v1/cc/calls/:uuid/recording/pause` and `resume`, recording `recording_paused`). Background workers asynchronously archive recordings to MinIO/S3 (`recording_storage_key`, `recording_sha256`, `recording_size_bytes`, default 90-day `recording_expires_at`), with full HTTP **`Range` / `206 Partial Content`** seekable playback.
- **RFC Ephemeral TURN Credentials & Aligned RTP Ranges**: `GET /api/v1/cc/webphone/config` mints RFC TURN REST HMAC-SHA1 ephemeral `coturn` credentials from `CC_TURN_SECRET` (default TTL `3600s`) for 4G and strict symmetric NAT traversal. `switch.conf.xml` aligns `CC_RTP_START_PORT`–`CC_RTP_END_PORT` with container/host port mappings (`16384–16484` bridge, `16384–32768` hostnet).

### Phase 1: Real-Time Voice AI Stream & Agent Copilot (Migration `000099`)

- **`mod_audio_stream` Stereo Streaming & Privacy Sync**: Optionally compiled into the FreeSWITCH image (`ENABLE_AUDIO_STREAM=1`), streaming stereo PCM16LE audio (`stereo`, L=customer / R=agent, `8k` or `16k`) via an **HMAC-SHA256 signed WebSocket** to `GET /api/v1/cc/internal/voice-stream` (`POST /api/v1/cc/calls/:uuid/voice-stream/{start,stop}`). Automatically pauses and resumes in lockstep with `recording/pause|resume` to uphold compliance.
- **`cc/internal/voicegw` De-Interleaving, 20ms RMS VAD & 3 Pluggable Streaming ASRs**:
  - De-interleaves stereo tracks and segments speech with **20ms RMS energy VAD** (with pre-roll frame preservation and silence hangover), bounded by `CC_VOICE_MAX_STREAMS` (default `64`);
  - Supports three pluggable `StreamingASR` adapters: `chunked_http` (OpenAI-compatible HTTP chunked fallback), `funasr` (FunASR WebSocket), and `openai_realtime` (OpenAI Realtime WebSocket), hot-overridable via `system_settings`; persists live transcript segments in `cc_live_transcript_segments` (`GET /api/v1/cc/calls/:uuid/live-transcript`) and pushes live captions over `ccSocket`.
- **Real-Time KB Agent Assist**: `voicegw/kbclient.go` queries `ai-service` knowledge bases on customer utterances to push recommended script cards to the agent console and increment `ai_assist_count`.
- **Live Compliance / Sentiment Alerts & Sub-Second Streaming AMD**: `voicegw/compliance.go` flags compliance keywords and negative sentiment into `cc_live_alerts` for live supervisor acknowledgment (`GET /api/v1/cc/live-alerts`, `POST /api/v1/cc/live-alerts/:id/ack`). When `CC_STREAMING_AMD_ENABLED=true`, `voicegw/amd.go` classifies human vs. voicemail/machine early media in sub-second latency (`amd_result`, `amd_latency_ms`) and hangs up automated answers automatically.

### Phase 2: Distributed ACD & Predictive Dialer (Migration `000100`)

- **Go + Redis Distributed ACD Engine**: Uses Redis **ZSet priority queues + Hash state + Lua atomic leader leases** (with transparent in-memory single-node fallback) orchestrated against FreeSWITCH `park-moh`, `broadcast`, and `bridge-agent` execution primitives.
- **Skill-Matrix Routing, Overflow & SLA Wallboard**: Supports skill proficiency/priority weights (`cc_acd_skills`, `cc_acd_agent_skills`), VIP prioritization, sticky-agent affinity (`sticky_agent_days`), `longest_idle`, round-robin, and `max_wait_sec` overflow fallback (voicemail or alternate queue). `cc_acd_queue_events` powers **SL%, Abandon Rate, and ASA** telemetry on `GET /api/v1/cc/acd/wallboard` and `/queues/:id/stats`, paired with `CCACDHighAbandonRate` and `CCACDHighQueueWait` alerts.
- **Omnichannel Unified Voice + IM Concurrency Gate**: `cc_acd_agent_capacity` tracks unified agent availability (`PUT /api/v1/cc/acd/agents/me/state`), voice slots (`max_voice_slots`), IM slots (`max_im_slots`), and `voice_blocks_im` mutual exclusion. Slot acquisition (`POST /api/v1/cc/acd/omnichannel/slot`) returns **`HTTP 409 Conflict`** on overload or cross-channel conflict.
- **3-Mode Dialer & 3% Abandon-Rate Redline**: Migration `000100` extends `cc_campaigns` with **`preview`**, **`progressive` (`1.0x`)**, and **`predictive`** dialing (`POST /api/v1/cc/campaigns/:id/dialer/{start,pause}`, `GET .../dialer/stats`):
  - Predictive pacing scales outbound concurrency from idle agents, answer rate (with `0.15` floor), and `pacing_ratio`, and **automatically throttles down to `1.0x` progressive** whenever live abandon rate reaches the **`3.0%` redline** (`target_abandon_rate`);
  - Integrates streaming AMD hangup, daily calling windows (`call_window_start`–`call_window_end`), retry intervals, and `cc_risk` allow/block enforcement.
- **Weighted LRU Outbound Caller-ID Pool**: `cc_caller_id_pool` (`/api/v1/cc/caller-ids`) rotates outbound numbers by `weight`, `daily_limit` (reset daily in `Asia/Shanghai`), and `cooldown_sec` to reduce carrier spam flagging.

### Phase 4: AI Voicebot & Seamless Human Handoff (Migration `000101`)

- **FreeSWITCH Voicebot Primitives & Dialplan**: `control-api` exposes `/v1/calls/:uuid/bot/{speak,interrupt,handoff}`, paired with `freeswitch-cc/freeswitch/conf/dialplan/default/27_ai_voicebot.xml` matching `ai_bot_<id>` to enable stereo recording, set `cc_audio_stream_mode=bot`, answer, and park for `cc-service` orchestration.
- **Agent Kernel Streaming Tool Calls & Sentence-Chunked TTS**: `cc/internal/voicebot/agentclient.go` streams SSE responses and tool invocations from `ai-service` Agent Kernel while `tts.go` splits Chinese/English responses at sentence boundaries for low-TTFA streaming TTS playback via `bot/speak`.
- **`<50ms` Customer Barge-In Preemption**: When the customer speaks mid-prompt, `OnCustomerAudioActivity` cancels the in-flight LLM/TTS turn without waiting on the turn mutex, immediately fires `bot/interrupt` to flush media playback, and broadcasts `voicebot.barge_in` (with `200ms` debounce and persisted `barge_in_count`).
- **Auto-Summary, Ticket Creation & Seamless ACD Handoff**: On handoff keywords (e.g., `"agent"`, `"human"`, `"转人工"`), max-turn limits, or `POST /api/v1/cc/calls/:uuid/voicebot/handoff`, the engine summarizes the conversation, optionally creates a linked ticket via `ticket-service` (`CC_TICKET_BASE_URL`), and transfers the call seamlessly into the Phase 2 ACD queue. The agent console screen-pop displays the structured handoff summary, tool-call trace, transcript turns, and direct ticket link. Includes a turn simulator (`POST /api/v1/cc/calls/:uuid/voicebot/turn`) and alerts (`CCVoicebotHighHandoffRate > 60%`, `CCVoicebotHighTurnLatency > 3000ms`).

### Phase 3: Edge SBC, Stateless Multi-Node Cluster & Multi-Tenant SIP Domains (Migration `000103`)

- **Kamailio 5.8 Edge SBC**: `freeswitch-cc/sbc/kamailio/kamailio.cfg` terminates SIP UDP/TCP `5060`, TLS `5061`, WS `5066`, and WSS `7443`:
  - **Edge Hardening**: Combines `pike` flood detection, `htable` IP bans (`300s`), and scanner `User-Agent` blocking (`friendly-scanner`, `sipcli`, `sipvicious`, etc.);
  - **Topology Hiding & Active Failover**: Masks internal FreeSWITCH IPs via `topoh` and monitors media nodes with `dispatcher` `OPTIONS` probing, automatically failing over on `500/503/408`.
- **`rtpengine` Media Anchoring & NAT Traversal**: `freeswitch-cc/sbc/rtpengine/rtpengine.conf` (`listen-ng :22222`, UDP media pool `20000–30000`) handles DTLS-SRTP/ICE ↔ SIP RTP transcoding and cloud NAT traversal so FreeSWITCH nodes stay private.
- **Stateless Multi-Node Orchestration, ESL Pool & Automated Drain Drill**:
  - Ships multi-node Compose (`freeswitch-cc/docker-compose.cluster.yml`) and Swarm (`freeswitch-cc/docker-stack.cluster.yml`) stacks;
  - `control-api` manages a multi-node ESL pool via `CC_FS_NODES` (`name@host:port,...`), falling back transparently to single-node mode when unset;
  - Exposes node CRUD, one-click drain/resume (`POST /api/v1/cc/cluster/nodes/:id/drain`), and topology APIs (`GET /api/v1/cc/cluster/topology`), backed by the automated drill script `freeswitch-cc/scripts/cluster-drill.sh` (`--dry-run` config validation plus live drain, `dispatcher` verification, traffic failover, and resume) and alerts (`CCClusterNoActiveFSNodes`, `CCClusterHighCapacityUtilization`).
- **Multi-Tenant SIP Domains & Dual-Layer Concurrency Limits**: Migration `000103_cc_sip_cluster_domains.sql` adds `cc_sip_domains` and `cc_fs_nodes`:
  - Each tenant can own a dedicated SIP domain, SBC WSS endpoint, and max concurrent call/registration quotas (`GET/PUT /api/v1/cc/sip-domain`, platform listing `GET /api/v1/cc/cluster/sip-domains`);
  - `GET /api/v1/cc/webphone/config` automatically overrides the SIP domain and WSS URL per tenant;
  - **Media + API Quota Enforcement**: Kamailio propagates `X-Tenant-Domain`, FreeSWITCH `28_tenant_limit.xml` enforces per-tenant `mod_hash` concurrency limits (`!USER_BUSY`), and `cc-service` enforces API-level **`HTTP 429 Too Many Requests`** limits on `originate`.

## Core Telephony, AI QC & Atomic Prepaid Billing

- **Global WebPhone & Repeat Screen-Pop**: `GlobalWebPhoneBar` stays docked in the console header (configured via `GET /api/v1/cc/webphone/config` with tenant SIP overrides and ephemeral TURN credentials); `CcCallNotifier` re-triggers screen-pop even on repeat incoming calls from the same caller, enriches caller identity via `GET /api/v1/cc/lookup`, and supports click-to-dial from Ticket and IM drawers.
- **Live Call Control & Supervisor Monitor**: Supports `originate`, `hangup`, `transfer`, `hold`, `park` / `parked`, `dtmf`, and post-call `wrap-up`; supervisor monitor (`/fs/monitor`) provides live **listen / whisper / barge** (`/fs/supervise`) and on-demand mid-call recording (`/fs/uuid-record`).
- **Visual IVR, LCR & Routing Assets**: Lazily loads `@xyflow/react` (`IvrFlowGraph.tsx`) to edit IVR trees, alongside extensions, SIP trunks (`gateways`), in-memory LCR preview (`/fs/lcr-preview`), `ring-groups`, `time-routes`, `conferences`, `moh`, `prompts` (upload + OpenAI-compatible TTS), `voicemails`, and `blacklist`.
- **Offline Streaming AI Transcription & 4D QC**: `POST /api/v1/cc/qc/transcribe` enqueues jobs (`202 Accepted`) streamed via **`io.Pipe`** to OpenAI-compatible ASR (bounded by `CC_TRANSCRIBE_CONCURRENCY`, zero whole-file RAM buffering); combines `cc_qc_keywords` and optional LLM scoring into `cc_qc_results` with `re-evaluate`, supervisor `review`, and agent `appeal`.
- **Atomic Prepaid Settlement (`000093`) & Bounded Streaming Reports**:
  - `cc_prepaid_holds`, `cc_call_settlements`, `cc_rate_versions`, and `cc_calls.settlement_version` correlate every outbound hold, hangup, and idempotent debit by unique `call_id` without retroactive tariff corruption; includes hourly low-balance alerts, optional `CC_AUTO_FREEZE`, and formula-safe CSV export (`/billing/bills/:id/export`).
  - `GET /api/v1/cc/reports/overview` and `/reports/quality` enforce **`MaxReportRange = 90 days`** and aggregate in **O(1) memory** via `streamReportCalls` for 256 MB containers.

::: warning Upgrade Ordering Requirement
When rolling out `000093` (atomic settlement) or `v2.4.0` Phase 0–4 (`000098`–`000101`, `000103`), **upgrade `freeswitch-cc/control-api` (and SBC/media stack configs) first, then apply incremental migrations and upgrade `cc-service`** so prepaid `call_id`, `mod_xml_curl`, `mod_audio_stream`, ACD/Voicebot media primitives, and multi-node ESL contracts remain strictly aligned.
:::

## Data Model (`cc_svc` Schema)

| Tables (`cc_svc` schema) | Migration | Purpose & Key Constraints |
|--------------------------|-----------|---------------------------|
| `cc_calls` / `cc_webhook_logs` | Baseline + `000093` / `000098` / `000099` | CDRs (`settlement_version`, `mos`/`jitter_ms`/`packet_loss_pct`/`pdd_ms`, S3/MinIO archive key/SHA-256/expiry, streaming `amd_result`/`amd_latency_ms`, live AI/alert counters) & webhook audit logs |
| `cc_live_transcript_segments` / `cc_live_alerts` | `000099` (Phase 1) | Real-time stereo ASR transcript segments (indexed by `tenant_id, call_id, seq`) & compliance/sentiment alerts with supervisor ack tracking |
| `cc_acd_queues` / `cc_acd_skills` / `cc_acd_agent_skills` / `cc_acd_agent_capacity` / `cc_acd_queue_events` / `cc_caller_id_pool` | `000100` (Phase 2) | Distributed ACD queues, skill matrix, unified Voice+IM agent capacity slots, SL%/ASA/abandonment telemetry events & weighted LRU caller-ID pool |
| `cc_voicebots` / `cc_voicebot_sessions` | `000101` (Phase 4) | AI Voicebot profiles (bound Agent, voice, handoff keywords, max turns, target ACD queue) & multi-turn session, barge-in, tool-call, and ticket handoff records |
| `cc_sip_domains` / `cc_fs_nodes` | `000103` (Phase 3) | Multi-tenant SIP domains & concurrency/registration quotas (unique per tenant & domain) and stateless FreeSWITCH cluster node registry |
| `cc_agents` / `cc_agent_status_logs` / `cc_contacts` | Baseline | Agent extension bindings, availability history & caller-ID contact directory |
| `cc_prepaid_holds` / `cc_call_settlements` / `cc_rate_versions` / `cc_rates` / `cc_billing_accounts` / `cc_call_charges` / `cc_account_txns` / `cc_bills` | Baseline + `000093` | Prepaid holds, idempotent settlement queue, versioned tariffs, wallets, ledger & monthly bills (amounts in integer **fen**, `int64`) |
| `cc_campaigns` / `cc_campaign_leads` / `cc_risk_policies` / `cc_risk_list_entries` / `cc_risk_attempts` | Baseline + `000100` | Outbound campaigns (`dial_mode`, `pacing_ratio`, `target_abandon_rate`, `enable_amd`, call windows), lead pool & risk rules/lists |
| `cc_transcribe_jobs` / `cc_transcripts` / `cc_qc_keywords` / `cc_qc_results` / `cc_voice_notifies` | Baseline | Offline ASR queue, transcripts, QC rules/reviews/appeals & TTS voice alerts |

## Core API Endpoints & RBAC Permissions

Admin routes are guarded by `gatewayauth.RequireReadWritePermissions("cc:read", "cc:write")`; platform billing (`/billing/admin/*`) and platform-wide cluster/SIP-domain administration enforce platform-tenant checks:

| Group | Representative Endpoints | Permission / Auth |
|-------|--------------------------|-------------------|
| Calls, Quality & Recording | `GET /api/v1/cc/calls` · `PUT /calls/:call_id/wrap-up` · `GET /reports/{overview,quality}` · `POST /calls/:uuid/recording/{pause,resume}` · `GET /webphone/config` | `cc:read` / `cc:write` |
| Live Voice Stream & Copilot | `POST /api/v1/cc/calls/:uuid/voice-stream/{start,stop}` · `GET /calls/:uuid/live-transcript` · `GET /live-alerts` · `POST /live-alerts/:id/ack` | `cc:read` / `cc:write` |
| Distributed ACD & Omnichannel | `/api/v1/cc/acd/{queues,queues/:id/stats,skills,agents/skills,agents/:user_id/skills,agents/capacity,agents/me/state,omnichannel/slot,wallboard,enqueue}` | `cc:read` / `cc:write` |
| Predictive Dialer & Caller IDs | `/api/v1/cc/campaigns` · `/:id/dialer/{start,pause,stats}` · `/:id/leads/import` · `/:id/next-lead` · `/caller-ids` · `/risk/{policy,lists}` · `/voice` | `cc:read` / `cc:write` |
| AI Voicebot | `/api/v1/cc/voicebots` · `POST /calls/:uuid/voicebot/{start,stop,handoff,turn}` · `GET /calls/:uuid/voicebot/session` · `GET /voicebot/sessions` | `cc:read` / `cc:write` |
| Media Cluster & SIP Domains | `/api/v1/cc/cluster/{nodes,nodes/:id/drain,topology,sip-domains}` · `GET/PUT /api/v1/cc/sip-domain` | `cc:read` / `cc:write` |
| Live Call Control & Media | `POST /api/v1/cc/fs/{originate,hangup,transfer,hold,park,dtmf,supervise,uuid-record}` · `/fs/{monitor,channels,registrations,extensions,gateways,lcr-preview,ivrs,queues,time-routes,ring-groups,conferences,recordings,voicemails,moh,prompts,blacklist}` | `cc:read` / `cc:write` |
| Billing & Offline AI QC | `/api/v1/cc/billing/{rates,account,recharge,charges,txns,bills,admin/*}` · `/qc/{transcribe,transcripts,results,keywords}` | `cc:read` / `cc:write` (`admin/*` platform-only) |
| Media, Audio Stream & Internal | `POST /api/v1/cc/{webhook,cdr}` · `GET /api/v1/cc/cid` · `GET /api/v1/cc/ws` · `GET /api/v1/cc/internal/voice-stream` · `POST /api/v1/cc/internal/{voice-notify,risk-check,early-media/classify}` | HMAC / Basic / 60s ticket / `X-Internal-Token` |

## Cross-Module Integrations

- **AI Agent Kernel & Knowledge Base**: AI Voicebots invoke [AI Agent Infra](/en/modules/ai) streaming SSE Agent runs for multi-turn reasoning and tool execution; live VoiceGW copilot queries KB retrieval for agent script suggestions; offline QC honors hot-reloaded `system_settings` (`ai.provider`).
- **Ticket & IM Omnichannel Loop**: Incoming calls pop `TicketDetailDrawer` via `CcCallNotifier`; AI Voicebot handoff auto-creates tickets and attaches context cards to the receiving agent; [IM Messaging](/en/modules/im) shares unified ACD omnichannel concurrency slots, and both [Tickets](/en/modules/ticket) and IM support click-to-dial via `GlobalWebPhoneBar`.
- **Notifications & Observability**: Low-balance alerts push deduplicated messages to [Notifications](/en/modules/notify), while `/api/v1/cc/internal/voice-notify` serves urgent TTS phone alerts; MOS, packet loss, voice stream, ACD abandon rate, voicebot latency, and cluster capacity alerts are integrated into [Observability & Gateway](/en/modules/observability).

## Configuration & Operations

| Environment Variable | Default | Purpose |
|----------------------|---------|---------|
| `APP_PORT` | `8089` | Control-plane port; exposes `/api/v1/cc/health/{live,ready}` |
| `CC_FS_API_BASE` / `CC_FS_TOKEN` | empty | `freeswitch-cc` `control-api` base URL and auth token; multi-node stacks set `CC_FS_NODES` on `control-api` |
| `CC_WEBHOOK_SECRET` / `CC_CDR_AUTH` / `CC_CID_AUTH` | empty | Media callback HMAC & Basic credentials; fail-closed (`503`) if missing in production |
| `CC_SIP_DOMAIN` / `CC_SIP_WSS_URL` / `CC_ICE_SERVERS_JSON` | empty | Default SIP domain, WSS endpoint, and ICE/STUN servers (auto-overridden by tenant `cc_sip_domains`) |
| `CC_TURN_URLS` / `CC_TURN_SECRET` / `CC_TURN_TTL_SECONDS` | empty / `3600` | RFC TURN REST HMAC-SHA1 ephemeral `coturn` credentials |
| `CC_RECORDING_ARCHIVE_ENABLED` / `CC_RECORDING_MINIO_*` / `CC_RECORDING_RETENTION_DAYS` | auto / `90` | Async recording archival to MinIO/S3 and retention window (falls back to `UPLOAD_MINIO_*`) |
| `CC_STREAM_ASR_PROVIDER` / `CC_STREAM_ASR_WS_URL` / `CC_STREAM_ASR_API_KEY` / `CC_VOICE_MAX_STREAMS` | `chunked_http` / empty / `64` | Pluggable streaming ASR (`chunked_http` / `funasr` / `openai_realtime`) & stream cap; media side sets `CC_AUDIO_STREAM_*` & `CC_STREAMING_AMD_ENABLED` |
| `CC_AI_BASE_URL` / `CC_AI_INTERNAL_TOKEN` / `CC_TICKET_BASE_URL` | empty | Internal endpoints for KB copilot, Voicebot Agent Kernel SSE, and handoff auto-ticketing |
| `CC_REDIS_HOST` / `CC_REDIS_PORT` / `CC_REDIS_PASSWORD` / `CC_REDIS_DB` | fallback `REDIS_*` | Redis backend for distributed ACD queues, presence, and Lua leader leases (in-memory fallback when unset) |
| `CC_SBC_ENABLED` / `CC_SBC_HOST` / `CC_SBC_WSS_URL` / `CC_RTPENGINE_ENABLED` / `CC_RTPENGINE_HOST` | `false` / empty | Kamailio SBC & `rtpengine` topology metadata; pair with `freeswitch-cc/docker-compose.cluster.yml`, `docker-stack.cluster.yml`, and `scripts/cluster-drill.sh` |
| `CC_TTS_*` / `CC_ASR_*` / `CC_TRANSCRIBE_CONCURRENCY` / `CC_AUTO_QC_ENABLED` | `tts-1` / `whisper-1` / `1` / `false` | Prompt/Voicebot TTS, offline streaming ASR, and post-call auto-QC (hot-overridable via `system_settings`) |
| `CC_BALANCE_WARN_FEN` / `CC_AUTO_FREEZE` / `CC_NOTIFY_API_BASE` | `1000` / `false` / empty | Low-balance threshold (fen), auto-freeze toggle, and notify endpoint |
