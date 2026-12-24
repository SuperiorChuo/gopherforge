---
title: "Ticket & SLA Engine"
description: "Architecture guide for GopherForge ticket-service: lifecycle, SLA policies with 2-minute lock-safe escalation, auto-routing, templates/macros, AI copilot, SQL GROUP BY analytics, and omnichannel integration."
---

# Ticket & SLA Engine

**`ticket-service`** (default port `8094`) is GopherForge's horizontal work-order and SLA engine. It covers ticket lifecycle management, conditional auto-routing, SLA tracking with lock-safe escalation, batch operations, ticket merging, CSAT ratings, AI assistance, and SQL-pushed analytics with strict tenant isolation.

## Architecture & Request Flow

Tickets can be created from the desktop console, mobile workbench, IM agent desk, or call center screen-pop using soft cross-domain references (no cross-service foreign keys), while durable notification jobs reliably dispatch assignments and SLA breach alerts:

```text
  Console / /m/tickets / ⌘K / IM Desk / CC Screen-Pop
                        │
                        ▼
        Traefik auth-chain (ticket:read / ticket:write)
                        │
                        ▼
      ┌─────────────────────────────────────────────┐
      │  ticket-service (:8094)                     │
      │  · Auto-routing rules → SLA FRT/DueAt calc  │
      │  · Status machine + append-only events      │
      │  · 2-min worker: single-prefetch escalation │
      │  · AI copilot: triage / summarize / draft   │
      └──────────┬───────────────────────┬──────────┘
                 │                       │
      ai-service (AI_INTERNAL_TOKEN)   notify-service (NOTIFY_INTERNAL_TOKEN)
      Triage / Summary / Draft Reply    ticket_notification_jobs idempotent retry
```

| Layer | Mechanism | Details |
|-------|-----------|---------|
| Gateway & Auth | `gatewayauth.RequireReadWritePermissions("ticket:read", "ticket:write")` | Traefik `auth-chain` injects identity/permission headers; direct internal calls fall back to Bearer JWT |
| Tenant Isolation | `dbscope.Tenant` + PostgreSQL `FORCE RLS` (`TICKET_DB_SCOPE=strict`) | Business queries fail closed at both app and database layers (`gak_rt_ticket` least-privilege role); only background escalation and notification workers opt into `dbscope.Worker` |
| Multi-Replica HA | `leader.RunSingleton` (Redis lease election) | Under `replicas: 2+`, the 2-minute SLA escalation loop and notification dispatcher run exclusively on the elected leader with automatic failover |
| Audit Timeline | `ticket_events` + `sharedaudit.AuditHeaderMiddleware` | Every transition, comment, macro, merge, escalation, and rating appends an event; history loads via bounded `fullread.All` |
| Durable Notify | `ticket_notification_jobs` (`dedupe_key` unique index) | Lease-backed outbox preventing duplicate alerts with exponential retry |

## Key Capabilities

### 1. Lifecycle, Batch Operations, Merge & CSAT Ratings

- **Status & Metadata**: Four-state flow (`open` → `in_progress` → `resolved` → `closed`), four priorities (`low` / `normal` / `high` / `urgent`), `category`, `source` (`manual` / `im` / `call` / `other`), and up to 12 deduplicated normalized tags (`tags_json`).
- **Comments, Internal Notes & Attachments**: The first public reply records `first_response_at` for FRT tracking; internal collaboration notes (`is_internal=true`) are **excluded** from first public response timing. Comments support multi-file attachment metadata (`attachments_json`).
- **Batch Mutations, Sub-Tickets & Merge**: `POST /api/v1/ticket/tickets/batch` updates status, priority, category, or assignee in bulk. Tickets support `parent_ticket_id` hierarchies and `POST /api/v1/ticket/tickets/:id/merge` to fold duplicates (`merged_into_id` + `merged` timeline event).
- **CSAT Ratings**: Resolved or closed tickets accept satisfaction ratings (`rating_score` and `rating_comment`) via `POST /api/v1/ticket/tickets/:id/rate`.

### 2. SLA Policy Engine & 2-Minute Lock-Safe Escalation

- **Per-Priority Tenant Policies**: Each tenant configures `frt_minutes` (defaults: 15 / 60 / 240 / 480 min for `urgent` / `high` / `normal` / `low`), `resolution_minutes`, business-hours mode (`business_hours_only`, Mon–Fri `09:00–18:00`), and an escalation target (`escalate_to_user_id`).
- **2-Minute Escalation Cron (`leader.RunSingleton` HA)**: `cmd/main.go` guards `EscalateOverdueTickets(ctx, 50)` (`2 * time.Minute` interval) behind Redis lease election so `replicas: 2+` deployments never double-escalate:
  1. **Single Policy Prefetch**: Loads enabled policies with a non-zero `escalate_to_user_id` upfront and filters overdue candidates per tenant before applying the global batch limit, preventing tenants without escalation rules from starving others.
  2. **Lock-Safe Recheck**: Inside the transaction, workers verify the ticket is still `open` or `in_progress`, not yet escalated (`escalated_at IS NULL`), and past `due_at`. Closed, postponed, or already-escalated tickets are never reassigned twice; each escalation appends an `escalated` event and enqueues a notification job.

### 3. Auto-Routing, Templates, Macros & AI Assistance

- **Conditional Auto-Routing**: Unassigned incoming tickets are evaluated against `ticket_routing_rules` ordered by `sort ASC, id ASC` (matching priority, category, source, and title/description keywords) and auto-assigned on first match.
- **Templates & One-Click Macros**: `ticket_templates` pre-populate title, body, priority, category, tags, and default assignee. `ticket_macros` (`team` or `personal` scope) combine a reply/internal note with status, priority, category, tag, and assignee updates in one action.
- **AI Copilot**: Integrates with `ai-service` for pre-creation triage (`POST /api/v1/ticket/ai/triage`), timeline summarization (`POST /api/v1/ticket/tickets/:id/ai/summarize`, cached in `ai_summary`), and contextual reply drafting (`POST /api/v1/ticket/tickets/:id/ai/draft-reply`).

### 4. SQL `GROUP BY` Analytics & Composite Indexes

`GET /api/v1/ticket/analytics` and `GET /api/v1/ticket/stats` push CSAT distributions, priority/source/category breakdowns, tag counts, daily trends, and agent leaderboards into **SQL `GROUP BY` + `LIMIT`** queries instead of scanning full rows in Go memory. Startup ensures these composite indexes exist:

- `idx_ticket_tickets_tenant_status_due (tenant_id, status, due_at)`
- `idx_ticket_tickets_tenant_assignee_status (tenant_id, assignee_user_id, status)`
- `idx_ticket_tickets_tenant_created (tenant_id, created_at)`
- `idx_ticket_tickets_tenant_merged_status (tenant_id, merged_into_id, status)`
- `idx_ticket_tickets_active_due (due_at) WHERE status IN ('open', 'in_progress') AND due_at IS NOT NULL` (partial index for SLA scans)
- `idx_ticket_events_tenant_ticket_id (tenant_id, ticket_id, id)`

## Data Model

| Table | Purpose | Key Columns & Constraints |
|-------|---------|---------------------------|
| `ticket_tickets` | Core work orders | `tenant_id`, `ticket_no` (human-readable per tenant, e.g. `TK-12`), `status`, `priority`, `due_at`, `first_response_due_at`, `escalated_at`, `merged_into_id`, `rating_score`, `ai_summary` |
| `ticket_events` | Append-only audit timeline | `kind` (`created` / `comment` / `status_change` / `assign` / `update` / `escalated` / `merged` / `macro` / `rated`), `is_internal`, `attachments_json` |
| `ticket_sla_policies` | Per-tenant priority SLA targets | Unique `uk_ticket_sla_tenant_priority (tenant_id, priority)`, `frt_minutes`, `resolution_minutes`, `business_hours_only`, `escalate_to_user_id` |
| `ticket_routing_rules` | Auto-assignment rules | `priority_filter`, `category_filter`, `source_filter`, `keyword_contains`, `assign_user_id`, `sort` |
| `ticket_templates` | Reusable creation templates | `default_title`, `default_body`, `default_priority`, `default_tags_json`, `default_assignee_id` |
| `ticket_macros` | One-click agent macros | `reply_content`, `is_internal`, `set_status`, `set_priority`, `add_tags_json`, `scope` (`team` / `personal`) |
| `ticket_notification_jobs` | Durable notification queue | Unique `dedupe_key`, `status`, `attempts`, `next_at` (`idx_ticket_notify_due`) |

## Core API Endpoints & RBAC Permissions

All business endpoints require `ticket:read` (`GET`) or `ticket:write` (`POST` / `PUT` / `DELETE`):

| Group | Method & Path | Permission | Purpose |
|-------|---------------|------------|---------|
| Ticket CRUD | `GET /api/v1/ticket/tickets` · `POST /api/v1/ticket/tickets` | `ticket:read` / `ticket:write` | Paginated listing (status/priority/assignee/search filters) and creation |
| Detail & Edit | `GET /api/v1/ticket/tickets/:id` · `PUT /api/v1/ticket/tickets/:id` | `ticket:read` / `ticket:write` | Fetch detail and edit fields |
| Workflow Actions | `POST /api/v1/ticket/tickets/:id/{status,assign,comments,apply-macro,merge,rate}` | `ticket:write` | Status transitions, assignment, comments/notes, macros, merge, CSAT rating |
| Batch & Events | `POST /api/v1/ticket/tickets/batch` · `GET /api/v1/ticket/tickets/:id/events` | `ticket:write` / `ticket:read` | Bulk ticket mutations and `fullread.All` bounded timeline history |
| SLA Policies | `GET /api/v1/ticket/sla/policies` · `PUT /api/v1/ticket/sla/policies/:priority` | `ticket:read` / `ticket:write` | List and upsert per-priority SLA targets and escalation recipients |
| Rules/Templates/Macros | `/api/v1/ticket/{routing-rules,templates,macros}` (CRUD) | `ticket:read` / `ticket:write` | Manage routing rules, templates, and macros |
| AI Assistance | `POST /api/v1/ticket/ai/triage` · `POST /api/v1/ticket/tickets/:id/ai/{summarize,draft-reply}` | `ticket:write` | Auto-triage, timeline summary, and reply drafting |
| Analytics & Export | `GET /api/v1/ticket/stats` · `/analytics` · `/export` | `ticket:read` | Dashboard counts, SQL `GROUP BY` analytics, and CSV export (see [Excel Import/Export](/en/modules/excel)) |

## Cross-Module Integrations & Entry Points

- **IM Desk ↔ Ticket Drawer**: The IM agent desk embeds the shared `TicketDetailDrawer` component to create or inspect linked tickets via `conversation_public_id` and `im_visitor_id` (see [IM Real-Time Messaging](/en/modules/im)).
- **Call Center Click-to-Dial**: Tickets carrying `contact_phone` launch outbound calls directly through the global SIP WebPhone bar (see [FreeSWITCH Call Center](/en/modules/cc)), and incoming screen-pops link back to customer tickets.
- **Notifications & Live Badge**: Assignment and SLA breach notifications flow through `ticket_notification_jobs` into [Notifications](/en/modules/notify); `NotificationBell` dispatches `ticket-stats-refresh` on incoming WebSocket events to refresh sidebar badges without polling.
- **Mobile & `⌘K` Search**: The mobile workbench ships `/m/tickets` and `/m/tickets/:id` for on-the-go triage and replies. The desktop `⌘K` `CommandPalette` silently searches tickets when the user holds `ticket:read`.

## End-to-End Walkthrough: Intake to Lock-Safe Escalation

1. **Configure SLA & Routing**: In the Ticket Governance modal, set FRT, resolution targets, business-hours mode (`09:00–18:00`), and escalation recipients per priority, then define keyword/category auto-routing rules.
2. **Omnichannel Intake**: Agents file tickets from the console, mobile `/m/tickets`, IM `TicketDetailDrawer`, or CC screen-pop—optionally applying a template. Unassigned tickets auto-route on first rule match and calculate `first_response_due_at` and `due_at`.
3. **Collaborate with AI & Macros**: Teams discuss via internal notes (without tripping FRT), summarize long timelines or draft replies via AI, and execute one-click macros to reply, update status, and tag; duplicates fold cleanly via `merge`.
4. **Escalation & Analytics Review**: Unresolved tickets past `due_at` are picked up by the 2-minute worker after a single policy prefetch and lock-safe recheck, reassigned once, and alerted via `ticket_notification_jobs`. Closed tickets collect CSAT ratings surfaced in SQL `GROUP BY` analytics.

## Configuration & Operations

| Environment Variable | Default | Purpose |
|----------------------|---------|---------|
| `APP_PORT` | `8094` | HTTP listen port; exposes `/api/v1/ticket/health/{live,ready}` |
| `DB_SEARCH_PATH` | empty | Optional schema-per-service search path (default `ticket_svc`) |
| `TICKET_DB_SCOPE` | `strict` | Enforces `v2.5.0` 7/7 PostgreSQL `FORCE RLS` DefaultDeny (paired with `gak_rt_ticket` runtime role) |
| `NOTIFY_API_BASE` / `NOTIFY_INTERNAL_TOKEN` | `http://go-admin-kit-notify:8095` / empty | Disables overdue/assignment inbox pushes silently if either is empty |
| `AI_SERVICE_URL` / `AI_INTERNAL_TOKEN` | `http://ai-service:8087` / empty | Enables AI triage, summarization, and draft-reply endpoints |
| `JWT_SECRET` / `DB_PASSWORD` | — | Strictly validated when `APP_ENV=production`; weak or placeholder values abort startup |

::: tip Operational Notes
- Tenant scoping is strictly fail-closed: any new cross-tenant background scanner must explicitly use `dbscope.Worker(db)` and re-scope writes to the target `tenant_id`.
- Soft references (`customer_id`, `conversation_public_id`, `contact_phone`) allow enabling or disabling IM and Call Center independently with zero schema coupling.
:::
