---
title: "AI Agent Infra"
description: "Architecture guide for GopherForge ai-service: Model Fabric multi-provider routing, Agent Kernel v4 (context compaction, sub-agents, long-term memory, release channels, OTel), RAG v2 hybrid search & async ingestion, visual AI DAG workflows, and direct agent chat."
---

# AI Agent Infra

**`ai-service`** (isolated in the `ai_svc` schema) is GopherForge's enterprise AI Agent infrastructure microservice. Upgraded across Waves 1–4 in `v2.4.0` (migration `000102`), it unifies **Model Fabric multi-provider routing & gateway APIs, RAG v2 hybrid retrieval & async ingestion, Agent Kernel v4 with the official MCP Go SDK, an independent AI DAG workflow engine, A2A interoperability**, and a **streamlined direct-agent chat & template-driven Studio**.

## Architecture & Data Flow

```text
  Console (Direct Agent Chat / KB / Studio & Workflows)   External SDK (/v1/* · A2A · sk-gf-*)   bpm/im/ticket/cc
                          │                                               │                          │
                          └───────────────────────────────────────────────┼──────────────────────────┘
                                                                          ▼
          ┌────────────────────────────────────────────────────────────────────────────────────────┐
          │  ai-service (schema: ai_svc · embedded Agent/KB/Workflow workers, no extra container)  │
          │  · Model Fabric: OpenAI Responses / Gemini / Anthropic Cache & Thinking + smart router │
          │  · RAG v2: zero-CGO search_tokens + multi-dim HNSW (768/1024/1536) + async ingest/OCR  │
          │  · Agent Kernel v4: parallel read tools / HITL write barrier / JSON Schema self-heal / │
          │    75% context compaction / long-term memory / sub-agent Run Tree / MCP SDK / OTel     │
          │  · Studio v2 & Workflows: templates / stable·canary·draft / Playground / AI DAG Canvas │
          │  · RunStreamHub: Redis cross-replica fan-out, 0 B/op live token & reasoning deltas     │
          └────────────────────────────────────┬──────────────────────────────────┬────────────────┘
                                               │                                  │
                                     PostgreSQL (pgvector)                  Redis Pub/Sub
                                     ai_svc.* + HNSW / GIN            RunStreamHub / WorkNotifier
```

| Pillar | Implementation | Benefit |
|--------|----------------|---------|
| Embedded Workers | `agentcore`, KB ingestion, and workflow workers run in-process with `WorkNotifier` low-latency wakeups | Lean deployment with no extra worker fleet; every run logs cost and latency under `agent-run-<id>` |
| Zero-Alloc Fan-Out | `RunStreamHub` (`NewRunStreamHubWithRedis` for multi-replica sync) | Streams reasoning/token deltas and terminal wakeups at **`0 B/op, 0 allocs/op`** (see [Benchmarks & SLO](/en/reference/benchmarks)) |
| Key & Owner Safety | AES-256-GCM split ciphertext/nonce + re-key on endpoint change + redacted webhooks + Agent owner isolation | Responses mask keys as `********`; prevents `base_url` exfiltration and cross-user access |
| Strict Isolation | Platform-only `ai:model:*` governance; tenant- and scope-isolated KB, agents, workflows, memory, and quotas | Regular tenants read enabled selectors strictly via `/models/enabled` |

## Key Capabilities

### 1. Model Fabric, Smart Routing & Multi-Protocol Gateway

- **Multi-Provider Protocols & Reasoning Streams**: Native adapters for OpenAI Chat Completions, **OpenAI Responses API**, **Google Gemini**, and **Anthropic Prompt Caching & Extended Thinking**, unifying streaming `ToolCallDelta` and reasoning traces.
- **Weighted/Latency Circuit-Breaker Routing & Hardening**: Routes traffic across healthy providers with weighted/latency failover and retries while converging `bpm`, `im`, and `cc` LLM traffic onto one control plane. Platform-only `ai:model:*` middleware, mandatory `api_key` re-entry on `base_url`/`provider` changes (`ErrAPIKeyRequiredOnEndpointChange`), and an SSRF-hardened outbound client protect all upstream calls.
- **Multi-Protocol External Gateway & Quotas**: Exposes `/v1/*` and `/api/v1/ai/gateway/v1/*` for `models`, `chat/completions`, `responses`, `messages`, `embeddings`, `rerank`, `agents/:id/runs`, and A2A endpoints authenticated by revocable tenant `sk-gf-*` keys with multi-dimensional budgets (`ai_quotas`) and usage analytics (`ai_usage_logs`).

### 2. Agent Kernel v4 & Official MCP Go SDK

- **Parallel Read-Only Batches & HITL Write Barriers**: Executes read-only tool calls in parallel within a turn while gating write tools behind `waiting_approval` (`agent_tool_approvals`). Approval wait time is excluded from execution timeouts via `paused_ms`, and `AGENT_FORBID_SELF_APPROVAL=true` prevents self-approval.
- **Recursive JSON Schema Validation & Self-Heal**: Tool inputs undergo recursive JSON Schema validation; schema errors or recoverable tool failures feed structured observations back to the model for automated self-correction.
- **Context Engine & Persistent Long-Term Memory**: Uses CJK-aware token estimation to automatically summarize and compact conversation history at **75%** context-window utilization (preserving recent tail messages). Adds `agent_memories` and built-in memory tools scoped by `user`, `agent`, or `tenant`.
- **Resumable Sub-Agent Run Trees & OTel GenAI**: Supports nested multi-agent delegation via `delegate_agent` and `handoff_agent` (up to depth 3) with durable state recovery, OpenTelemetry GenAI semantic conventions tracing, and `Idempotency-Key` deduplication.
- **Official MCP Go SDK (`v1.9.1`)**: Connects external MCP servers over Streamable HTTP or SSE with OAuth2 support, tool discovery (`/sync`), **Resources** (`/resources`, `/resources/read`), and **Prompts** (`/prompts`, `/prompts/get`).

```text
Agent Run Lifecycle:
queued ─► running ─► [parallel read tools / sub-agents] ─► [gated write tool] ─► waiting_approval ─┬─► approve ─► running ─► completed
                                                                                                   └─► reject  ─► rejected / failed
```

### 3. RAG v2 Hybrid Retrieval & Async Ingestion

- **Zero-CGO CJK Tokenization & Multi-Dim HNSW**: Migration `000102` adds `search_tokens` with a GIN index for zero-CGO Chinese/mixed tokenization alongside partial pgvector HNSW indexes for **768, 1024, and 1536** dimensions.
- **Markdown/Heading-Aware Chunking & Contextual Retrieval**: Preserves `heading_path` and generates `context_prefix` headers during chunking, supports optional external reranking (`AI_RERANK_URL`), isolates retrieved text as untrusted data, and standardizes `[Doc#...]` citations.
- **Chunk-Level Diff & Resumable Async Ingest/Migration**: Deduplicates unchanged chunks by `content_hash` to avoid redundant re-embedding. Durable `ai_kb_ingest_jobs` handles leased background ingestion, retries, and cross-model embedding migrations (`/kb/migrate-embeddings`), with optional external parser sidecar (`AI_DOC_PARSER_URL`) and Vision OCR fallback.
- **Multi-Hop Agentic RAG & Retrieval Evaluation**: Provides `/kb/agentic-search`, the visual Retrieval Debugger (`/kb/debug-retrieval`), and `/kb/eval` quality benchmarks.

### 4. Visual AI DAG Workflows, Studio v2, A2A & Direct Agent Chat

- **Independent AI DAG Workflow Engine**: Adds `ai_workflows` and `ai_workflow_runs` (up to 64 nodes, 50 steps, 3 subflow levels) supporting `start`, `agent`, `tool`, `condition`, `hitl` (human pause & `/resume`), `subflow`, and `end` nodes, paired with a visual `GraphCanvas` editor and node-level trace playback.
- **Direct Agent Chat & Sandboxed Preview**: The AI Assistant supports switching directly into any published custom agent (Dedicated Agent Mode) alongside collapsible reasoning streams, message feedback (`ai_message_feedbacks`), edit-and-resend (`/edit`), regenerate (`/regenerate`), and attachments. HTML/SVG/JS previews enforce strict iframe CSP with **click-to-run** gating (`aiPreviewUtils.ts`).
- **Streamlined Studio v2 & Release Governance**:
  - **One-Step Scene Templates**: Built-in templates (KB Q&A, Ops Inspector, Analysis & Reporting, Blank) auto-generate valid `agent_key` slugs and create + publish the initial version in one click, with a direct **Chat** action in the list;
  - **Release Channels & Version Diff**: `agent_release_channels` routes traffic across `stable`, weighted `canary`, and `draft` versions with structured `/versions/diff` inspection and a side-effect-free Prompt `/playground`;
  - **5-Field Cron/Event Triggers & Eval v2**: Extends `000095` deduplicated schedules with 5-field Cron expressions and event triggers (`/triggers/dispatch-event`); Eval suites add **Dry-Run write-tool interception**, **LLM-as-Judge** scoring, and run comparison (`/eval-runs/compare`) over event-driven `RunStreamHub` execution (concurrency cap `4`);
  - **A2A Interoperability**: Publishes standard Agent Cards (`/a2a/agents/:id/agent-card.json`) and JSON-RPC 2.0 endpoints (`/v1/a2a/agents/:id`).

## Data Model

| Tables (`ai_svc` schema) | Purpose | Key Properties |
|--------------------------|---------|----------------|
| `ai_models` / `ai_usage_logs` / `ai_quotas` / `ai_api_keys` | Model catalog, usage audit, quotas & gateway keys | AES-256-GCM split ciphertext/nonce; hashed `sk-gf-*` keys |
| `ai_conversations` / `ai_messages` / `ai_message_feedbacks` / `ai_generated_images` | Assistant chats, messages, feedback & images | `000102` adds `ai_message_feedbacks` (unique per `message_id + user_id`) |
| `ai_kb_collections` / `ai_documents` / `ai_document_chunks` / `ai_kb_ingest_jobs` | RAG collections, docs, chunks & async ingest jobs | `000102` adds `search_tokens` GIN, 768/1024/1536 HNSW, `content_hash` diff & migration queue |
| `agent_definitions` / `agent_versions` / `agent_version_tools` / `agent_release_channels` | Agent specs, immutable versions & release channels | Unique `agent_key`, `stable/canary/draft` routing (`000102`) |
| `agent_sessions` / `agent_runs` / `agent_steps` / `agent_tool_calls` / `agent_run_events` / `agent_tool_approvals` / `agent_memories` | Execution trace, HITL approvals & long-term memory | `paused_ms` tracking, sub-agent trees, scoped memories (`000102`) |
| `ai_workflows` / `ai_workflow_runs` | Independent AI DAG workflow definitions & runs | Persisted node traces, HITL pause/resume & subflows (`000102`) |
| `ai_mcp_servers` / `ai_custom_tools` | MCP integrations & HTTP tools | Official MCP SDK (Tools / Resources / Prompts / OAuth2) |
| `ai_agent_triggers` / `ai_agent_schedule_occurrences` / `ai_agent_eval_suites` / `ai_agent_eval_runs` | Triggers, dedup occurrences & eval suites | `000095` dedup/retry + `000102` Cron/events, Dry-Run & LLM-as-Judge |

## Core API Endpoints & RBAC Permissions

| Group | Representative Endpoints | Permission / Auth |
|-------|--------------------------|-------------------|
| Assistant & Direct Chat | `POST /api/v1/ai/{chat,logs/insight,compose,image}` · `/conversations/:id/messages/:msg_id/{feedback,edit}` · `/conversations/:id/regenerate` · `GET /images/:id` | Authenticated user (tenant-scoped) |
| RAG v2 Knowledge Base | `/api/v1/ai/kb/{collections,documents}` · `/kb/documents/{upload,import-url,:id/reindex,:id/sync}` · `/kb/{search,agentic-search,debug-retrieval,eval,ingest-jobs,migrate-embeddings}` | Writes, migrations & evals require `ai:kb:write` |
| Models & API Keys | `/api/v1/ai/models` (CRUD · `/discover` · `/batch` · `/:id/test`) · `GET /models/enabled` · `/api/v1/ai/api-keys` | `ai:model:{list,create,update,delete}` (`/models*` platform admin) |
| Usage & Quotas | `GET /api/v1/ai/usage/{logs,stats/daily,stats/top-users,stats/summary}` · `/api/v1/ai/quotas` | `ai:usage:list` / `ai:quota:{list,update,delete}` |
| Agent Kernel & Studio v2 | `/api/v1/ai/agent-kernel/{tools,agents,agents/:id/versions/diff,agents/:id/channels,playground,sessions,approvals,runs,memories,triggers,triggers/dispatch-event,eval-suites,eval-runs,eval-runs/compare}` · `/mcp-servers/:id/{sync,resources,prompts}` · `/custom-tools` · `/a2a/agents/:id/agent-card.json` | `ai:agent:{list,write,run,approve}`; SSE `/runs/:id/events` rate-limited to 30/min |
| AI DAG Workflows | `/api/v1/ai/workflows` (CRUD · `/:id/runs`) · `/api/v1/ai/workflow-runs` (list/detail/`/:run_id/resume`/`/:run_id/cancel`) | `ai:agent:{list,write,run,approve}` |
| Gateway & Internal | `/v1/{models,chat/completions,responses,messages,embeddings,rerank,agents/:id/runs,a2a/agents/:id}` · `/api/v1/ai/gateway/webhooks/triggers/:token` · `/api/v1/ai/internal/{kb/search,bot/complete}` | `sk-gf-*` key / Trigger token / `X-Internal-Token` |

## Cross-Module Integrations & Agent Run Contract

- **Unified AI Core Across Engines**: [IM Real-Time Messaging](/en/modules/im), [FreeSWITCH Call Center](/en/modules/cc) live voice copilot & AI voicebots, [Tickets](/en/modules/ticket) triage/summaries, and [Workflow Approvals](/en/modules/bpm) AI pre-review nodes all share `ai-service`'s Model Fabric, Hybrid RAG, and Agent Kernel.
- **Drop-In Multi-Protocol Gateway**: Mint a tenant `sk-gf-*` key and point OpenAI SDKs (`/v1/chat/completions`, `/v1/responses`), Anthropic SDKs (`/v1/messages`), Rerank clients (`/v1/rerank`), or A2A clients directly at the gateway with full quota and audit controls.
- **Idempotent Agent Run & SSE Streaming**:

```text
1. POST /api/v1/ai/agent-kernel/agents/:id/runs
   Header: Idempotency-Key: order-audit-2026-001
   Body:   { "input": "Summarize suspicious logins over the past 24 hours" }
   → Routes via release channel (stable/canary); reuses run on identical input, 409 Conflict otherwise
2. GET  /api/v1/ai/agent-kernel/runs/:run_id/events (SSE · RunStreamHub 0 B/op fan-out)
   → Streams reasoning/token deltas, parallel tool calls, sub-agent progress, waiting_approval, and completion
```

## Configuration & Operations

| Environment Variable | Purpose |
|----------------------|---------|
| `ENCRYPTION_KEY` | Master key for AES-256-GCM model API key encryption (split ciphertext + nonce) |
| `AI_INTERNAL_TOKEN` | Secret gating `/api/v1/ai/internal/*`; empty value disables internal endpoints (fail-closed) |
| `AI_PROVIDER` / `AI_BASE_URL` / `AI_API_KEY` | Fallback provider settings (overridden by console model catalog and `system_settings`) |
| `AI_CHAT_MODEL` / `AI_EMBED_MODEL` / `AI_IMAGE_MODEL` | Default chat, embedding (768/1024/1536-dim HNSW indexes), and image generation models |
| `AI_RERANK_URL` / `AI_RERANK_API_KEY` / `AI_RERANK_MODEL` | Optional external reranker for RAG v2 retrieval and `/v1/rerank` |
| `AI_DOC_PARSER_URL` / `AI_DOC_PARSER_TOKEN` | Optional document parser sidecar (falls back to built-in parsers and Vision OCR) |
| `AGENT_FORBID_SELF_APPROVAL` / `AI_WEBHOOK_REQUIRE_SIGNATURE` | Security switches blocking self-approval on HITL gates and enforcing HMAC trigger signatures |
| `REDIS_HOST` / `REDIS_PORT` | Enables `NewRunStreamHubWithRedis` for multi-replica SSE, eval wakeups, and `WorkNotifier` |

::: tip Security & Boundaries
- No external vendor credentials are bundled in the repository; isolated verification uses a local protocol fixture while production keys are added encrypted in the console.
- Changing an existing model's `base_url` or `provider` always requires supplying a new `api_key`, preventing stored credentials from leaking to unauthorized endpoints.
:::
