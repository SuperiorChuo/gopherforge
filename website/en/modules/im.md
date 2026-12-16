---
title: "IM Real-Time Messaging"
description: "Architecture guide for GopherForge im-service: embeddable visitor widget & site auth, agent WebSocket with heartbeats, skill-group routing, XSS-safe attachment sandbox, unified AI KB search with bounded concurrency semaphores, exact SLA timers, and omnichannel workflows."
---

# IM Real-Time Messaging

**`im-service`** (default port `8088`) powers GopherForge's live customer support engine, shipping an embeddable visitor widget (`/im/widget`), standalone visitor page (`/im/visitor`), and real-time agent desk (`/im/desk`) with site onboarding, skill-group routing, XSS-hardened attachments, unified AI knowledge search, and quality assurance.

## Architecture & Real-Time Pipeline

```text
  External Site (widget.js / /im/visitor)         Console Agent (/im/desk · ⌘K)
     │ Guest token + Origin allowlist               │ 60s one-time WS ticket + auth /internal/verify
     └──────────────┬───────────────────────────────┘
                    ▼
        ┌───────────────────────────────────────────────────┐
        │  im-service (:8088)                               │
        │  · /im/ws (Ping 54s / Pong 60s + auth cache)      │
        │  · NATS multi-replica WS fan-out (NATS_URL)       │
        │  · Skill queues / transfer / takeover / words     │
        │  · Safe attachments (nosniff + sandbox CSP)       │
        │  · Bounded async pools: Bot/QA cap=16, 45s timeout│
        └──────────┬─────────────────────┬──────────────────┘
                   │                     │
      ai-service (AI_INTERNAL_TOKEN)   notify-service / ticket / cc
      KBVector hybrid search & LLM      Deep-link handoff / TicketDetailDrawer / Dial
```

| Boundary | Security & Resilience | Details |
|----------|-----------------------|---------|
| Visitor Auth | Site `app_key` + HMAC secret + `allowed_origins` allowlist | Visitors receive IM-scoped guest tokens (never console JWTs) restricted to their own conversations; public writes/uploads are rate-limited |
| Agent Auth | 60s single-use `wsticket` + `auth-service /internal/verify` | Verifies revocation and `im:agent:access` / `im:admin:manage` fail-closed in production; forged `X-Auth-*` headers are rejected |
| WS Heartbeat & Fan-Out | `wsPongWait=60s` / `wsPingPeriod=54s` + NATS broadcast | Drops dead sockets and updates agent online presence; setting `NATS_URL` syncs live events across replicas |
| Tenant Scoping | `dbscope.Tenant` vs `dbscope.Worker` | Visitor and agent queries are strictly tenant-scoped; idle auto-close and retention pruning run on controlled worker loops |

## Key Capabilities

### 1. Site Management & Embeddable Visitor Widget

- **Plug-and-Play Embedding**: Admins manage `im_sites` (`app_key`, on-demand HMAC secret lookup via `GET /api/v1/im/admin/sites/:id/secret`, allowed origin whitelist, welcome text, widget theme/position/quick prompts/pre-chat form, bot toggle, and business hours) and copy a ready-to-paste embed snippet.
- **Visitor Cards, History & Ban**: Agents maintain visitor notes (`visitor-note`), contact details (`visitor-contact`), and tags (`visitor-tags`), browse full cross-conversation visitor history (`visitor-history`), and mute/ban abusive visitors (`visitor-ban`).

### 2. Agent Desk, Skill Groups & Supervisor Controls

- **Skill Groups & Routing**: Admins assign agents to skill groups (`im_skill_groups`, `im_agent_skills`) using a searchable user `<Select>` powered by `useUserNameMap`, enabling auto-assignment, queue acceptance (`accept`), agent/group `transfer`, live supervisor overview (`supervisor/overview`), and forced supervisor `takeover`.
- **Rich Messaging & Internal Notes**: Supports text, image, and file messages with `client_msg_id` idempotency, read receipts, message recall, agent-only internal notes (`visibility=internal`), `/` slash quick replies (`im_quick_replies`), and on-demand message translation (`POST /api/v1/im/agent/translate`).
- **WebSocket Frame & Heartbeat Contract**: `/im/ws` exchanges structured JSON envelopes (`type`, `request_id`, `payload`) carrying `conversation_public_id`, `client_msg_id`, `msg_type`, `visibility`, and `content`, plus live `typing` previews. The server sends Ping frames every `54s` and disconnects unresponsive peers after `60s`, reclaiming session auth caches and presence counters.
- **Hot-Reload Sensitive Word Filter**: `im_sensitive_words` supports per-tenant `mask` and `block` rules with an online test endpoint (`/sensitive-words/test`) and hot-reloaded in-memory caching.

```json
{
  "type": "send",
  "request_id": "req-1001",
  "payload": {
    "conversation_public_id": "conv_9f2a1c",
    "client_msg_id": "cli-8841a",
    "msg_type": "text",
    "visibility": "internal",
    "content": { "text": "Verified order status; escalating via linked support ticket." }
  }
}
```

### 3. Attachment Security Against Stored XSS

`GET /im/uploads/*key` enforces defense-in-depth headers on every downloaded attachment (`attachments.go`):

- Always sets `X-Content-Type-Options: nosniff` and **`Content-Security-Policy: default-src 'none'; sandbox`**;
- Derives MIME types strictly from an extension allowlist: **only safe raster images and audio/video serve `inline`**, while HTML, SVG, scripts, and documents force **`Content-Disposition: attachment`** to prevent stored XSS;
- Supports local disk or MinIO (`IM_STORAGE_TYPE=minio`) with seamless read fallback to legacy local paths.

### 4. Unified AI Integration, Bounded Semaphores & Exact SLA Timers

- **Unified `KBVector` Search & Completion**: IM delegates vector+FTS retrieval, bot replies, agent `suggest-reply`, conversation `summary`, and AI `qa` to `ai-service` via `/api/v1/ai/internal/{kb/search,bot/complete}` (`AI_INTERNAL_TOKEN`). Unmatched queries automatically record into `im_kb_misses` for knowledge curation.
- **Bounded Async Semaphores & Vision Cap**: Background bot replies, auto-QA, and handoff notifications each enforce a **concurrency cap of `16`** and a **`45s` worker timeout** (gracefully dropping overflow instead of exhausting goroutines). Multimodal Vision inputs cap images at **`2 MiB`** (`maxBotVisionImageBytes = 2 << 20`).
- **Low-Rating & AI QA Center**: Aggregates low CSAT sessions (`/low-ratings`) and automated AI QA reports (`/qa-reports`), escalating high-risk chats via notifications.
- **Zero-Truncation SLA Wait Timers**: `LastVisitorWaitingTimes` uses PostgreSQL **`SELECT DISTINCT ON (conversation_id)`** (and SQLite **`ROW_NUMBER() OVER (PARTITION BY conversation_id ORDER BY seq DESC)`**) to fetch each conversation's latest unanswered visitor timestamp accurately, eliminating SLA truncation caused by global row caps.

## Data Model

| Table | Purpose | Key Columns & Behavior |
|-------|---------|------------------------|
| `im_sites` | Embedded site configuration | `tenant_id`, `app_key`, HMAC secret, `allowed_origins`, bot & widget settings |
| `im_visitors` | Visitor profile & moderation | Anonymous identity, contact info, notes, tags, ban status |
| `im_skill_groups` / `im_agent_skills` / `im_agent_presence` | Routing & online presence | Skill group weights; active WS connection counts maintain online/offline state |
| `im_conversations` / `im_messages` | Conversations & message log | `public_id`, queue/active/closed state, CSAT rating, `client_msg_id` idempotency, monotonic `seq`, `visibility` |
| `im_quick_replies` / `im_sensitive_words` | Canned replies & word filters | Team/personal shortcuts, hot-reloaded `mask` / `block` rules |
| `im_kb_misses` / `im_kb_daily_stats` | KB miss feedback & daily hits | Tracks unanswered topics and RAG hit rates |

## Core API Endpoints & RBAC Permissions

| Group | Representative Endpoints | Permission / Auth |
|-------|--------------------------|-------------------|
| Visitor & Widget | `GET /api/v1/im/widget/config` · `POST /visitor/session` · `POST /conversations` · `GET/POST /conversations/:public_id/messages` · `POST /attachments` · `POST /conversations/:public_id/{transfer_human,read,rating}` | Site origin allowlist + Guest token + Rate limit |
| Agent Desk & WS | `POST /api/v1/im/ws/ticket` · `GET /im/ws` · `GET /api/v1/im/agent/{me,conversations,queue,online}` · `POST /conversations/:public_id/{accept,transfer,takeover,close,read}` | `im:agent:access` or `im:admin:manage` |
| AI & Customer 360 | `POST /api/v1/im/agent/conversations/:public_id/{summary,qa,suggest-reply}` · `GET/PUT /conversations/:public_id/{visitor,visitor-note,visitor-contact,visitor-tags,visitor-ban,visitor-history}` · `GET /messages/search` | `im:agent:access` or `im:admin:manage` |
| Stats, QA & KB Misses | `GET /api/v1/im/agent/{stats,stats/export,low-ratings,qa-reports,supervisor/overview,kb-misses,kb-stats}` · `/quick-replies` | `im:agent:access` or `im:admin:manage` |
| Admin Controls | `/api/v1/im/admin/sites` (incl. `/:id/secret`) · `/admin/sensitive-words` (incl. `/test`) · `/admin/skill-groups` · `/admin/agent-skills` | `im:admin:manage` |

## Site Onboarding & Go-Live Walkthrough

1. **Create Site & Origin Allowlist**: In **IM Support → Sites**, register your site domain in `allowed_origins` and configure welcome copy, bot toggle, business hours, and widget theme.
2. **Paste the One-Line Embed Snippet**: Drop the generated script tag into your host site (the widget isolates chat UI inside an iframe so host CSS stays untouched):

```html
<script src="https://your-gateway/im/widget/widget.js" data-app-key="your-app-key" async></script>
```

3. **Bind Skill Groups & Open Agent Desk**: Assign agents to skill groups; opening `/im/desk` exchanges auth headers for a 60-second single-use ticket via `POST /api/v1/im/ws/ticket` and upgrades `/im/ws`. Disconnecting an agent's last socket automatically flips presence offline.
4. **Bot-to-Human & QA Loop**: Visitor queries first hit `ai-service` Hybrid RAG; human handoffs queue by skill group, closed conversations queue into bounded async AI QA, and unanswered queries land in `im_kb_misses` for continuous KB improvement.

## Cross-Module Loop

- **Customer 360 ↔ Tickets ↔ Call Center**: From `/im/desk`, agents open the embedded `TicketDetailDrawer` to inspect or file linked tickets (`conversation_public_id` + `im_visitor_id`) and click-to-dial visitor phone numbers through the [FreeSWITCH Call Center](/en/modules/cc) WebPhone.
- **Notification Deep Links**: Human handoffs dispatch `im.transfer_human` notifications via `NOTIFY_INTERNAL_TOKEN` carrying `/im/desk?cid={{public_id}}` deep links (see [Notifications](/en/modules/notify)).
- **`⌘K` Conversation Search**: Agents holding `im:agent:access` can search active conversations straight from the desktop `⌘K` Command Palette.

## Configuration & Operations

| Environment Variable | Default | Purpose |
|----------------------|---------|---------|
| `APP_PORT` | `8088` | HTTP & WebSocket port; exposes `/api/v1/im/health/{live,ready}` |
| `AUTH_API_BASE` | empty | Internal `auth-service` URL for JWT revocation and RBAC verification on `/im/ws` (required in production) |
| `NATS_URL` | empty | Enables multi-replica WebSocket event broadcasting |
| `IM_STORAGE_TYPE` / `UPLOAD_MINIO_*` | `local` | Attachment storage backend (`minio` recommended in production with custom credentials) |
| `AI_SERVICE_URL` / `AI_INTERNAL_TOKEN` | `http://ai-service:8087` / empty | Enables unified Hybrid RAG search and bot/QA LLM completion |
| `IM_IDLE_CLOSE_MINUTES` / `IM_RETENTION_DAYS` | `30` / `180` | Idle auto-close timeout (minutes) and hard-delete retention window (`0` disables) |
