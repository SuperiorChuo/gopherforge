---
title: "FreeSWITCH Call Center"
description: "Architecture guide for GopherForge cc-service and freeswitch-cc: decoupled control and media planes, SIP WebPhone & screen-pop, visual IVR builder, outbound campaigns & risk policy, streaming AI QC, atomic prepaid settlement (000093), and bounded streaming reports."
---

# FreeSWITCH Call Center

GopherForge's Call Center splits cleanly into the control plane **`cc-service`** (default port `8089`, isolated in `cc_svc` schema) and the independently deployable media plane **`freeswitch-cc/`** (FreeSWITCH media engine + Go `control-api`). The control plane manages orchestration, prepaid billing, and AI quality control, while the media plane executes SIP/WSS telephony and reports events back via HMAC-signed webhooks and `mod_json_cdr`.

## Architecture & Signaling Flow

```text
  Agent Browser (GlobalWebPhoneBar / ccSocket WS / Screen-Pop)
        │  SIP over WSS (media)           │  REST + /api/v1/cc/ws (60s ticket)
        ▼                                 ▼
  ┌───────────────────────────┐   HTTP (X-CC-Token)   ┌───────────────────────────────┐
  │ freeswitch-cc Media Stack │ ◄──────────────────── │ cc-service Control Plane :8089│
  │ · FreeSWITCH (SIP/ESL/IVR)│                       │ · Extensions/Trunks/IVR/Queues│
  │ · control-api (:8090)     │ ──HMAC X-CC-Signature─► · Prepaid holds & 000093 settle│
  │ · mod_json_cdr / cidlookup│ ──Basic CDR / CID─────► · Bounded reports / Risk / Dial│
  └───────────────────────────┘                       │ · Streaming AI ASR & QC worker│
                                                      └──────────┬──────────┬─────────┘
                                                                 │          │
                                                           notify-service  ticket / im
                                                           Balance / Voice Screen-pop / Ticket
```

| Boundary | Security & Decoupling | Details |
|----------|-----------------------|---------|
| Control → Media | `CC_FS_API_BASE` + `X-CC-Token` | Media runs in its own Compose stack for independent upgrades; unset `CC_FS_API_BASE` fails closed with no synthetic data |
| Media → Control | `X-CC-Signature` (HMAC-SHA256) + `CC_CDR_AUTH` / `CC_CID_AUTH` | Webhook, `/cdr`, and `/cid` reject requests (`503`) in production if credentials are missing or weak |
| Screen-Pop WS | `POST /api/v1/cc/ws/ticket` (60s single-use ticket) | Keeps long-lived JWTs out of URLs; `ccSocket` listens to `visibilitychange` and `online` for automatic recovery |
| Tenant Scoping | `dbscope.Tenant` (requests) vs `dbscope.Worker` (background) | Settlement retries, transcription workers, voice notify, risk pruning, and billing runs explicitly use `dbscope.Worker` while preserving row-level `tenant_id` |

## Key Capabilities

### 1. Agent Workbench, SIP WebPhone & Call Routing

- **Global WebPhone & Repeat Screen-Pop**: `GlobalWebPhoneBar` remains docked in the console header (configured via `GET /api/v1/cc/webphone/config`). `CcCallNotifier` subscribes to `ccSocket` ringing events, re-triggers screen-pop even on **repeat incoming calls** from the same caller, enriches caller identity via `GET /api/v1/cc/lookup` (`cc_contacts` + ticket history), and enables click-to-dial directly from Ticket and IM drawers.
- **Live Call Control & Supervisor Monitor**: Supports `originate`, `hangup`, `transfer`, `hold`, `park` / `parked`, `dtmf`, and post-call `wrap-up`. The supervisor monitor (`/fs/monitor`) provides live **listen / whisper / barge** (`/fs/supervise`) and on-demand mid-call recording (`/fs/uuid-record`).
- **Extensions, SIP Trunks & LCR Preview**: Manages extensions, SIP gateways (`gateways`), and in-memory Least-Cost Routing previews (`GET /api/v1/cc/fs/lcr-preview`).
- **Visual IVR Graph & Media Resources**: Lazily loads `@xyflow/react` (`IvrFlowGraph.tsx`) to edit IVR menus visually, alongside call queues (`queues` + agent memberships), ring groups (`ring-groups`), business-hour `time-routes`, `conferences`, Music-on-Hold (`moh`), audio prompts (upload + OpenAI-compatible TTS generation), recordings, and `voicemails`.

### 2. Outbound Campaigns, Risk Policy & TTS Voice Alerts

- **Campaigns & Lead Dialer Pool**: Create outbound campaigns (`cc_campaigns`), bulk-import lead lists (`leads/import`), atomically claim the next dialable lead (`next-lead`), and record call outcomes (`outcome`).
- **Outbound Risk & Blacklist Enforcement**: Tenant risk policies (`cc_risk_policies`) and allow/block lists (`cc_risk_list_entries`) are enforced on every `originate` and `/api/v1/cc/internal/risk-check`, complemented by `/api/v1/cc/internal/early-media/classify` and FreeSWITCH number blacklists (`/fs/blacklist`).
- **TTS Voice Notifications**: Available both from the console (`/api/v1/cc/voice`) and via `POST /api/v1/cc/internal/voice-notify` for urgent alert playback from `notify-service`.

### 3. Streaming AI Transcription & Quality Control

- **Zero-Buffer Streaming ASR**: `POST /api/v1/cc/qc/transcribe` enqueues jobs (`202 Accepted`) processed by background workers that stream audio via **`io.Pipe`** to an OpenAI-compatible ASR endpoint (`/v1/audio/transcriptions`) without buffering whole recordings in RAM, bounded by `CC_TRANSCRIBE_CONCURRENCY` (default `1`).
- **Keyword + LLM QC, Review & Appeal**: Supports optional auto-QC on hangup (`CC_AUTO_QC_ENABLED`), keyword rule evaluation (`cc_qc_keywords`), optional LLM semantic scoring, re-evaluation (`re-evaluate`), supervisor `review`, and agent `appeal`.

### 4. Atomic Prepaid Settlement (Migration `000093`) & Bounded Streaming Reports

- **Atomic CDR + Settlement Persistence**: Migration `000093_cc_call_settlement.sql` introduces `cc_prepaid_holds`, `cc_call_settlements`, `cc_rate_versions`, and `cc_calls.settlement_version`:
  - Every outbound call uses a distinct `call_id` linking prepaid quota holds (`cc_prepaid_holds`), hangup, and debit, eliminating concurrent quota double-release;
  - CDR rows and settlement jobs commit atomically; failed debits retry with backoff while duplicate callbacks deduplicate cleanly by `call_id`;
  - Versioned tariff intervals (`cc_rate_versions`) prevent mid-call rate edits from corrupting in-flight charges; hourly low-balance checks push alerts when balance drops below `CC_BALANCE_WARN_FEN` (with optional `CC_AUTO_FREEZE`).
- **Billing Ledger UX**: Billing views use `useUserNameMap` to render human-readable operator/agent names, and monthly bills export as formula-injection-safe CSV (`/billing/bills/:id/export`).
- **OOM-Safe Bounded Streaming Reports**: `GET /api/v1/cc/reports/overview` enforces **`MaxReportRange = 90 days`** and streams calls in bounded batches via `streamReportCalls` in **O(1) memory** to compute inbound/outbound totals, answer rates, 24-hour `Asia/Shanghai` buckets, and queue/agent leaderboards safely inside a 256 MB container.

::: warning Upgrade Ordering Requirement
When rolling out migration `000093_cc_call_settlement.sql`, **upgrade `freeswitch-cc/control-api` first, then upgrade `cc-service`** so prepaid hold call IDs and `settlement_version` semantics stay consistent across media and control planes.
:::

## Data Model

| Tables (`cc_svc` schema) | Purpose | Key Columns & Constraints |
|--------------------------|---------|---------------------------|
| `cc_calls` / `cc_webhook_logs` | CDR records & webhook audit logs | `call_id`, `tenant_id`, `direction`, `bill_sec`, `settlement_version`; webhook logs pruned after `CC_WEBHOOK_LOG_KEEP_DAYS` (default 30) |
| `cc_agents` / `cc_agent_status_logs` / `cc_contacts` | Agent bindings, status logs & local directory | `user_id` ↔ extension mapping, availability log, caller-ID contact names |
| `cc_prepaid_holds` / `cc_call_settlements` / `cc_rate_versions` | Prepaid holds, atomic settlement queue & tariff history | PK `(tenant_id, call_id)`, settlement PK `call_id` for deduplication, tariff interval `(tenant_id, valid_until)` |
| `cc_rates` / `cc_billing_accounts` / `cc_call_charges` / `cc_account_txns` / `cc_bills` | Prefix rates, prepaid wallets, charges, ledger & monthly bills | Amounts stored in integer **fen** (`int64`); platform recharge, freeze, and billing generation |
| `cc_campaigns` / `cc_campaign_leads` | Outbound campaigns & lead dialer pool | Atomic lead claiming and disposition outcomes |
| `cc_risk_policies` / `cc_risk_list_entries` / `cc_risk_attempts` | Risk rules, allow/block lists & attempt history | Enforced before every outbound dial |
| `cc_transcribe_jobs` / `cc_transcripts` / `cc_qc_keywords` / `cc_qc_results` / `cc_voice_notifies` | ASR queue, transcripts, QC rules/results & voice alerts | Async state machine, review, and appeal workflow |

## Core API Endpoints & RBAC Permissions

Admin routes are guarded by `gatewayauth.RequireReadWritePermissions("cc:read", "cc:write")`; platform billing endpoints (`/billing/admin/*`) additionally restrict access to platform tenant (`tenant_id = 1`):

| Group | Representative Endpoints | Permission / Auth |
|-------|--------------------------|-------------------|
| Calls & Agents | `GET /api/v1/cc/calls` · `PUT /calls/:call_id/wrap-up` · `GET /lookup` · `GET /webphone/config` · `GET/PUT/DELETE /agents` | `cc:read` / `cc:write` |
| Live Call Control | `POST /api/v1/cc/fs/{originate,hangup,transfer,hold,park,dtmf,supervise,uuid-record}` · `GET /fs/{monitor,channels,registrations}` | `cc:read` / `cc:write` |
| Media & Routing | `/api/v1/cc/fs/{extensions,gateways,lcr-preview,ivrs,queues,time-routes,ring-groups,conferences,recordings,voicemails,moh,prompts,blacklist}` | `cc:read` / `cc:write` |
| Campaigns & Risk | `/api/v1/cc/campaigns` · `/:id/leads/import` · `/:id/next-lead` · `/risk/{policy,lists}` · `/voice` | `cc:read` / `cc:write` |
| Billing & Reports | `GET /api/v1/cc/reports/overview` · `/billing/{rates,account,recharge,charges,txns,bills}` · `/billing/bills/:id/export` · `/billing/admin/*` | `cc:read` / `cc:write` (`admin/*` platform-only) |
| ASR & AI QC | `POST /api/v1/cc/qc/transcribe` · `GET /qc/{transcribe/jobs,transcripts,results,keywords}` · `POST /qc/results/:call_id/{re-evaluate,review,appeal}` | `cc:read` / `cc:write` |
| Media & Internal | `POST /api/v1/cc/{webhook,cdr}` · `GET /api/v1/cc/cid` · `GET /api/v1/cc/ws` · `POST /api/v1/cc/internal/{voice-notify,risk-check,early-media/classify}` | HMAC / Basic / 60s ticket / `X-Internal-Token` |

## Prepaid Outbound & Atomic Settlement Flow (`000093`)

```text
1. Pre-Dial Hold: originate → risk/blacklist check → calculate reserve from prefix tariff → insert cc_prepaid_holds(tenant_id, call_id)
2. Media Execution: dispatch to control-api with unique call_id correlating ringing, answer, and hangup events
3. Atomic Persist: on hangup/CDR → single TX writes cc_calls (settlement_version>0) + cc_call_settlements + releases hold once
4. Idempotent Debit: Settlement worker (dbscope.Worker) bills against cc_rate_versions interval, debits cc_billing_accounts,
                     and records cc_call_charges + cc_account_txns; duplicate callbacks for the same call_id never double-charge
```

## Cross-Module Integrations

- **Ticket & IM Omnichannel Loop**: On incoming calls, `CcCallNotifier` surfaces caller context and opens `TicketDetailDrawer` for immediate triage; clicking any phone number inside [Tickets](/en/modules/ticket) or [IM Real-Time Messaging](/en/modules/im) dials via `GlobalWebPhoneBar`.
- **Notifications Bidirectional Link**: Hourly balance checks push deduplicated low-balance alerts into [Notifications](/en/modules/notify), while `/api/v1/cc/internal/voice-notify` serves urgent TTS phone alerts triggered by `notify-service`.
- **AI Speech & QC**: ASR and semantic QC honor hot-reloaded `system_settings` (`ai.provider`) plus dedicated `CC_TTS_*` / `CC_ASR_*` settings, degrading safely when external providers are unset.

## Configuration & Operations

| Environment Variable | Default | Purpose |
|----------------------|---------|---------|
| `APP_PORT` | `8089` | Control-plane port; exposes `/api/v1/cc/health/{live,ready}` |
| `CC_FS_API_BASE` / `CC_FS_TOKEN` | empty | `freeswitch-cc` `control-api` base URL and auth token |
| `CC_WEBHOOK_SECRET` / `CC_CDR_AUTH` / `CC_CID_AUTH` | empty | Media callback HMAC & Basic credentials; fail-closed (`503`) if missing in production |
| `CC_SIP_DOMAIN` / `CC_SIP_WSS_URL` / `CC_ICE_SERVERS_JSON` | empty | SIP domain, WSS endpoint, and ICE/STUN servers sent to WebPhone |
| `CC_TTS_*` / `CC_ASR_*` / `CC_TRANSCRIBE_CONCURRENCY` | `tts-1` / `whisper-1` / `1` | Prompt TTS and streaming ASR settings (hot-overridable via `system_settings`) |
| `CC_AUTO_QC_ENABLED` / `CC_QC_LLM_*` | `false` / empty | Automatic post-call QC toggle and optional semantic LLM model |
| `CC_BALANCE_WARN_FEN` / `CC_AUTO_FREEZE` / `CC_NOTIFY_API_BASE` | `1000` / `false` / empty | Low-balance threshold (fen), auto-freeze toggle, and notify endpoint |
