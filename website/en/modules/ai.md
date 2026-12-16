---
title: "AI Agent Infra"
description: "Architecture guide for GopherForge ai-service: AI Assistant with sandboxed CSP preview, pgvector HNSW + FTS Hybrid RAG, encrypted multi-model governance with anti-key-leak protection, OpenAI-compatible Gateway, Agent Kernel, and RunStreamHub event-driven evals."
---

# AI Agent Infra

**`ai-service`** (isolated in the `ai_svc` schema) is GopherForge's enterprise AI Agent infrastructure microservice, unifying **encrypted multi-model governance & routing, quotas & usage analytics, pgvector Hybrid RAG knowledge bases, an OpenAI-compatible API gateway**, and the **Agent Kernel & Studio** with an embedded in-process worker.

## Architecture & Data Flow

```text
  Console (Assistant / KB / Agent Studio)   External SDK (/v1/* · sk-gf-*)   im/ticket (X-Internal-Token)
                    │                                   │                             │
                    └───────────────────────────────────┼─────────────────────────────┘
                                                        ▼
              ┌────────────────────────────────────────────────────────────────────────┐
              │  ai-service (schema: ai_svc · embedded worker, no standalone container)│
              │  · Model Router: AES-256-GCM keys + SSRF guard + failover/probes       │
              │  · Hybrid RAG: pgvector HNSW (vector_dims=1536) + FTS GIN + debugger   │
              │  · Agent Kernel: versioned specs / tools & MCP / HITL / sessions / runs│
              │  · Studio: schedule dedup (000095) + Eval suites (concurrency cap 4)   │
              │  · RunStreamHub: Redis cross-replica fan-out, 0 B/op live deltas       │
              └───────────────────────────────┬───────────────────────────────┬────────┘
                                              │                               │
                                     PostgreSQL (pgvector)               Redis Pub/Sub
                                     ai_svc.* + HNSW / GIN            RunStreamHub cross-replica
```

| Pillar | Implementation | Benefit |
|--------|----------------|---------|
| Embedded Worker | `agentcore` worker starts in-process — **no standalone worker container** | Lean deployment; every run logs tokens, cost, and latency as `agent-run-<id>` |
| Zero-Alloc Fan-Out | `RunStreamHub` (`NewRunStreamHubWithRedis` for multi-replica sync) | Delivers live token deltas and terminal wakeups at **`0 B/op, 0 allocs/op`** (see [Benchmarks & SLO](/en/reference/benchmarks)) |
| Encrypted Key Safety | AES-256-GCM (ciphertext + nonce separated) + re-key on endpoint change | Responses always mask keys as `********`; patching `base_url` cannot exfiltrate stored keys |
| Strict Isolation | Platform-only `ai:model:*` governance; tenant-scoped KB/Agents/Quotas | Regular tenants only read enabled selectors via `/models/enabled` |

## Key Capabilities

### 1. AI Assistant & Sandboxed Preview

- **Multi-Model Chat & Creation**: Context-aware chat (`/api/v1/ai/chat`, `/conversations`), callable chat tools (`/chat/tools`), log insights (`/logs/insight`), content drafting (`/compose`), and image generation with persistent previews (`/image`, `/images/:id`).
- **Live Code / HTML / SVG Preview Sandbox**: `aiPreviewUtils.ts` injects a strict `<meta http-equiv="Content-Security-Policy" ...>` header into sandboxed preview iframes with **click-to-run** gating, isolating untrusted scripts and external network calls.

### 2. Hybrid RAG Knowledge Base & Retrieval Debugger

- **Collections, Chunking & URL Auto-Sync**: Organizes documents in `ai_kb_collections`, supports manual text, file uploads (PDF / DOCX / Markdown / TXT chunked into `ai_document_chunks`), and web URL imports (`import-url`) with **SHA-256 diff-based incremental sync** (`/:id/sync` skips re-embedding unchanged pages).
- **pgvector HNSW + FTS GIN Hybrid Search**: Executes hybrid retrieval via a PostgreSQL **pgvector HNSW partial expression index** `((embedding::vector(1536)) vector_cosine_ops) WHERE vector_dims(embedding) = 1536` combined with full-text **GIN** indexing (`/kb/search`), plus a **Retrieval Debugger** (`/kb/debug-retrieval`) inspecting vector/FTS scores and matched chunks.
- **Internal Cross-Service RAG**: Exposes `/api/v1/ai/internal/{kb/search,bot/complete}` (`AI_INTERNAL_TOKEN`) for unified knowledge lookup and completion from `im-service`.

### 3. Model Governance, Anti-Key-Leak & OpenAI Gateway

- **Platform Isolation & Anti-Key-Leak**: `identity` reserves the `ai:model:` permission prefix exclusively for the platform tenant and `ai-service` applies `PlatformAdminMiddleware` to `/models*` (except `/models/enabled`). Modifying `base_url` or `provider` requires explicitly supplying a fresh `api_key` (`ErrAPIKeyRequiredOnEndpointChange`) so stored credentials can never be redirected to an attacker-controlled endpoint. Upstream model discovery (`/models/discover`) and provider calls traverse an SSRF-hardened HTTP client (`outbound.go`).
- **Quotas, Usage & AI Gateway**: Tracks per-tenant/model usage (`ai_usage_logs`) and enforces budgets (`ai_quotas`). Serves an OpenAI-compatible gateway at `/v1/*` and `/api/v1/ai/gateway/v1/*` (`models`, `chat/completions`, `embeddings`, `agents/:id/runs`) authenticated by revocable tenant `sk-gf-*` API keys.

### 4. Agent Kernel & Studio

- **Versioned Definitions & Idempotent Runs**: Definitions use validated `agent_key` (`^[a-z][a-z0-9_-]{1,63}$`) with immutable `agent_versions` (instructions, model, tool allowlist, `max_steps`, timeout). Run creation supports `Idempotency-Key` (reuses the run for identical input; returns `409` on conflict) and persists `agent_runs`, `agent_steps`, `agent_tool_calls`, and `agent_run_events`.
- **Tools, MCP Servers, Sessions & HITL Approvals**: Combines built-in tools, tenant HTTP/Webhook `/custom-tools`, and external `/mcp-servers` (with `/sync`). High-risk tool invocations pause into `agent_tool_approvals` until human `/approve` or `/reject`. Multi-turn memory persists in `agent_sessions`.
- **Scheduled & Webhook Triggers (Migration `000095`)**: Supports scheduled triggers and public token-authenticated webhook triggers (`POST /api/v1/ai/gateway/webhooks/triggers/:token`). Migration `000095_ai_schedule_occurrences.sql` adds `ai_agent_schedule_occurrences` with `UNIQUE (trigger_id, scheduled_at)` and partial index `(next_attempt_at, id) WHERE run_id = 0` for exact schedule deduplication and retryable dispatch across replicas.
- **Event-Driven Eval Suites**: `AgentStudioService` subscribes directly to `RunStreamHub` for zero-polling terminal wakeups (with a `5s` safety fallback), enforcing a **concurrency cap of `4`** (`defaultMaxConcurrentEvalRuns = 4`) and `90s` per-case timeout.

```text
Agent Run Lifecycle:
queued ─► running ─► [gated tool] ─► waiting_approval ─┬─► approve ─► running ─► completed
                                                       └─► reject  ─► rejected / failed
```

## Data Model

| Tables (`ai_svc` schema) | Purpose | Key Properties |
|--------------------------|---------|----------------|
| `ai_models` / `ai_usage_logs` / `ai_quotas` / `ai_api_keys` | Model catalog, usage audit, quotas & gateway keys | AES-256-GCM split ciphertext/nonce; hashed `sk-gf-*` keys |
| `ai_conversations` / `ai_messages` / `ai_generated_images` | Assistant chats, messages & images | Tenant and user isolated |
| `ai_kb_collections` / `ai_documents` / `ai_document_chunks` | RAG collections, docs & chunks | pgvector HNSW (`vector_dims=1536`) + FTS GIN, URL SHA-256 sync |
| `agent_definitions` / `agent_versions` / `agent_version_tools` | Agent Kernel specs & immutable versions | Unique `agent_key`, frozen published versions |
| `agent_sessions` / `agent_runs` / `agent_steps` / `agent_tool_calls` / `agent_run_events` / `agent_tool_approvals` | Sessions, execution trace & HITL approvals | Durable event log, resumable SSE streaming |
| `ai_mcp_servers` / `ai_custom_tools` | MCP integrations & HTTP tools | Per-tenant tool registry |
| `ai_agent_triggers` / `ai_agent_schedule_occurrences` / `ai_agent_eval_suites` / `ai_agent_eval_runs` | Triggers, dedup occurrences & eval suites | `000095` `UNIQUE (trigger_id, scheduled_at)` dedup & retry |

## Core API Endpoints & RBAC Permissions

| Group | Representative Endpoints | Permission / Auth |
|-------|--------------------------|-------------------|
| Assistant & Generation | `POST /api/v1/ai/{chat,logs/insight,compose,image}` · `GET /api/v1/ai/{status,chat/tools,conversations,images/:id}` | Authenticated user (tenant-scoped) |
| Hybrid RAG KB | `/api/v1/ai/kb/{collections,documents}` · `POST /kb/documents/{upload,import-url,:id/reindex,:id/sync}` · `POST /kb/{search,debug-retrieval}` | Writes require `ai:kb:write` |
| Models & API Keys | `/api/v1/ai/models` (CRUD · `/discover` · `/batch` · `/:id/test`) · `GET /models/enabled` · `/api/v1/ai/api-keys` | `ai:model:{list,create,update,delete}` (`/models*` platform admin) |
| Usage & Quotas | `GET /api/v1/ai/usage/{logs,stats/daily,stats/top-users,stats/summary}` · `/api/v1/ai/quotas` | `ai:usage:list` / `ai:quota:{list,update,delete}` |
| Agent Kernel & Studio | `/api/v1/ai/agent-kernel/{tools,agents,sessions,approvals,runs,triggers,eval-suites,eval-runs}` · `/mcp-servers` · `/custom-tools` | `ai:agent:{list,write,run,approve}`; SSE `/runs/:id/events` rate-limited to 30/min |
| Gateway & Internal | `/v1/{models,chat/completions,embeddings,agents/:id/runs}` · `/api/v1/ai/gateway/webhooks/triggers/:token` · `/api/v1/ai/internal/{kb/search,bot/complete}` | `sk-gf-*` key / Trigger token / `X-Internal-Token` |

## Cross-Module Integrations & Agent Run Contract

- **Shared AI Core for IM & Tickets**: [IM Real-Time Messaging](/en/modules/im) consumes unified Hybrid RAG search and bot/QA completions via `AI_INTERNAL_TOKEN`, while [Tickets](/en/modules/ticket) uses AI triage, summarization, and draft replies.
- **Drop-In OpenAI SDK Gateway**: Mint a tenant `sk-gf-*` key in the console and point any OpenAI SDK `baseURL` to `/v1` or `/api/v1/ai/gateway/v1` with full quota enforcement and usage logging.
- **Idempotent Agent Run & SSE Streaming**:

```text
1. POST /api/v1/ai/agent-kernel/agents/:id/runs
   Header: Idempotency-Key: order-audit-2026-001
   Body:   { "input": "Summarize suspicious logins over the past 24 hours" }
   → Reuses original run for identical input; returns 409 Conflict on conflicting input
2. GET  /api/v1/ai/agent-kernel/runs/:run_id/events (SSE · RunStreamHub 0 B/op fan-out)
   → Streams live token deltas, tool calls, waiting_approval pauses, and terminal events
```

## Configuration & Operations

| Environment Variable | Purpose |
|----------------------|---------|
| `ENCRYPTION_KEY` | Master key for AES-256-GCM model API key encryption (split ciphertext + nonce) |
| `AI_INTERNAL_TOKEN` | Secret gating `/api/v1/ai/internal/*`; empty value disables internal endpoints (fail-closed) |
| `AI_PROVIDER` / `AI_BASE_URL` / `AI_API_KEY` | Fallback provider settings (overridden by console model catalog and `system_settings`) |
| `AI_CHAT_MODEL` / `AI_EMBED_MODEL` / `AI_IMAGE_MODEL` | Default chat, embedding (1536 dims for HNSW index), and image generation models |
| `AI_EMBED_PROVIDER` / `AI_EMBED_BASE_URL` / `AI_EMBED_API_KEY` | Optional dedicated embedding provider override |
| `REDIS_HOST` / `REDIS_PORT` | Enables `NewRunStreamHubWithRedis` for multi-replica SSE and eval wakeup fan-out |

::: tip Security & Boundaries
- No external vendor credentials are bundled in the repository; isolated verification uses a local protocol fixture while production keys are added encrypted in the console.
- Changing an existing model's `base_url` or `provider` always requires supplying a new `api_key`, preventing stored credentials from leaking to unauthorized endpoints.
:::
