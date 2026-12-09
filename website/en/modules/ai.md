# AI Agent Infra

The **ai service** is a standalone AI Agent infrastructure microservice (isolated in the `ai_svc` schema) providing multi-model governance, usage & quotas, pgvector Hybrid RAG knowledge bases, the Agent Kernel runtime, and an embedded worker: encrypted model keys, full run traces, and tenant-scoped quota enforcement.

## Capabilities

- **Chat & generation**: conversational sessions (`/ai/chat`, `/ai/conversations`), log insight (`/ai/logs/insight`), compose and image endpoints.
- **Knowledge-base Hybrid RAG**: PostgreSQL **pgvector** + full-text document ingestion, chunking and semantic search (`/ai/kb/documents`, `/ai/kb/search`), plus `/ai/internal/kb/search` (`X-Internal-Token`) consumed by `im-service`.
- **Model management**: provider / base_url / model / capabilities; API keys are stored with **AES-256-GCM** (ciphertext and nonce separated), every list/detail response masks them as `********`.
- **Duplicate-name protection**: model names are unique; create/rename check for conflicts and propagate lookup failures (only `not found` counts as free).
- **Agent Kernel**: definitions (agent_key `^[a-z][a-z0-9_-]{1,63}$`) → versions (instructions / model / tools / max_steps / timeout) → runs (run / steps / events persisted).
- **Idempotent runs**: `Idempotency-Key` reuses the original run for the same input and answers 409 for conflicting input.
- **Embedded worker**: the worker runs inside the ai-service process — there is **no standalone worker container**; run requests are logged as `agent-run-<id>` with token/cost/latency usage.
- **Usage & quotas**: `ai_usage_logs` / `ai_quotas` per model and tenant; platform admins see all tenants, regular users are pinned to their own.

## Auth & data scope

Model and run APIs go through the gateway (`ai:agent:*` permissions) with strict tenant scoping. Plaintext keys never leave the service.

## Boundaries

- 🧪 External model vendors are user-configured; the repository stores no vendor credentials.
- Isolated verification uses a local protocol fixture — **not** external vendor qualification.
- `v2.0.0` completely removed the legacy Hermes control plane and 3D office assets so `ai-service` focuses purely on AI Agent infrastructure.
