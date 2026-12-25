---
title: Workflow (BPM)
description: GopherForge v2.5.0 native Go approval workflow engine with parallel gateways, async webhooks, AI pre-review, delegation rules, timeout escalation, batch actions, A4 printing, leader.RunSingleton HA, and strict RLS.
---

# Workflow (BPM)

A **native Go lightweight approval engine** (`bpm-service`, HTTP `:8096` / gRPC `:9086`, isolated in `bpm_svc` schema) — no Flowable/BPMN runtime needed. Enforces **`BPM_DB_SCOPE=strict`** PostgreSQL RLS isolation by default and runs multi-replica HA (`replicas: 2+`) with `leader.RunSingleton`.

<TopologyDiagram variant="bpm" />

## Capability Matrix

| Dimension | Support |
|-----------|---------|
| Node types | Start / approval / CC / conditional branch (exclusive, nestable) / **parallel gateway (fork/join)** / **async Webhook node** / **AI pre-review node** |
| Assignee rules | Users / roles / department leader (initiator's or form-field department) / initiator-selected |
| Multi-approver | AND (all) / OR (any approves, all must reject) / sequential |
| Actions | Approve / reject / **batch approve & reject** / transfer / return-to-initiator (edit & resubmit) / return-to-previous (runtime-path aware) / add-sign / delegate / cancel |
| Out-of-office delegation | Personal delegation rules (`bpm_delegation_rule`) automatically rerouting tasks during active windows with full audit trail |
| Admin | Force terminate (incl. suspended instances), all-instances view, approval analytics, **A4 printable approval sheet** |
| Timeout & escalation | Per-node hours + expiry action: remind / **auto-approve** / **auto-reject** / **escalate (`escalate` to manager or fallback)**; background scanner guarded by `leader.RunSingleton` (`BPM_TIMEOUT_SCAN_INTERVAL`, default 5m) |
| Fallbacks | Empty-assignee strategies (auto-pass / fallback users / suspend); condition evaluation failure suspends instead of mis-routing |
| Versioning | Multi-version definitions; in-flight instances freeze their version |

## Walkthrough: Ship a Leave-Request Flow

1. **Create a definition** (Approvals → Process Definitions): declare form fields (leave type select, start/end date, required reason textarea).
2. **Design nodes**: click `+` on the vertical flow to insert an approval node (e.g. *department leader*), add an HR node by *role*, and optionally branch via conditions, parallel gateways, or AI pre-review.
3. **Publish**: runs full-tree client + server validation and activates a new version (old version archived; in-flight instances continue unaffected).
4. **Start request**: employees submit via "Start Request"; form snapshots are validated authoritatively server-side (required/type/options/range; undeclared keys stripped).
5. **Approve**: approvers act individually or via batch approve/reject, or configure out-of-office delegation rules; available actions are computed **server-side** per node/state/actor.
6. **Review & print**: initiators view timelines, annotated diagrams, and export A4 print views; platform admins monitor analytics and terminate stuck runs.

## DingTalk-Style Vertical Designer

Vertical card-flow editor (instead of an unconstrained freeform graph): click `+` between nodes to insert approval, CC, conditional branch, parallel gateway, Webhook, or AI pre-review steps. Conditional branches split horizontally with a guaranteed default branch on the right, using typed form-field predicates (AND/OR combinations + 7 operators, currency evaluated in cents).

## Two Form Modes

**Flow forms (no-code)**: declare fields in the definition and publish — leave/expense flows without writing code. Supports extended field types, **dynamic subtables**, and conditional field visibility (`visibleWhen`):

| Field Type | Storage & Behavior | Validation |
|------------|--------------------|------------|
| `input` / `textarea` | String | ≤ 2000 chars |
| `number` | Float | Optional min/max |
| `amount` | **int64 cents** | Entered in major units, stored in integer cents, optional min/max |
| `select` / `radio` / `checkbox` / `multi_select` | String / string array | Values must match declared options |
| `date` / `date_range` | `YYYY-MM-DD` / range | Date format and range checks |
| `switch` / `file` / `user` / `department` / `subtable` | Boolean / file / user / dept / line-item table | Supports `visibleWhen` rules and server-side schema checks |

**Business forms (deep integration)**: the business backend starts instances via internal endpoints and receives terminal-state HTTP callbacks.

### Business Form Integration Contract

```text
1. Start:    POST /api/v1/bpm/internal/instances   (X-Internal-Token; internal only, blocked with 403 at edge by internal-api-deny)
   body: { definition_key, title, biz_type, biz_id, form_snapshot, initiator_id }
2. Callback: register BPM_CALLBACK_<BIZTYPE>=<callback URL>
   terminal payload: { instance_id, biz_type, biz_id, result: approved|rejected|canceled, ... }
   handle idempotently by (biz_type, biz_id, instance_id); failed retries alert without rolling back approval facts
3. Lookup:   GET /api/v1/bpm/internal/instances/by-biz?biz_type=&biz_id=
```

The user-facing start endpoint only accepts flow-form definitions (business anchors are server-generated), so business approvals cannot be forged. With `BPM_INTERNAL_TOKEN` unset, internal endpoints return **503** (fail-closed) with constant-time comparison, and edge Traefik `internal-api-deny` blocks external access to `/api/v1/bpm/internal/*`.

## Task Actions & Constraints

| Action | Constraint |
|--------|------------|
| Approve / Batch approve | Comment optional; batch returns per-task status |
| Reject / Batch reject | **Comment required**; per-node on-reject routing (terminal / back to initiator) |
| Transfer | Task stays pending under the new assignee; original assignee recorded |
| Return to initiator | Initiator edits snapshot and resubmits |
| Return to previous | Requires node `allowBackPrev` + actual approval history |
| Add-sign | Adds approvers to the current node, joins its multi-approver rule; **not available in sequential mode** |
| Delegate | Hand to a delegatee (not yourself); on resolve the task **returns to the delegator** |
| Cancel | Initiator only, before the first approval acts |

CC records (`GET /api/v1/bpm/cc/my`) support unread filtering and idempotent read marks.

## Three-State Field Permissions

Approval nodes configure per-field permissions as **`hidden` / `readonly` / `editable`** (e.g. hiding salary fields from non-HR approvers or letting reviewers fill in approval-stage fields) — enforced **server-side** across task detail, instance detail, diagram views, and submission payloads.

## Endpoint Quick Reference

| Group | Representative Endpoints |
|-------|--------------------------|
| Definitions | `GET/POST /api/v1/bpm/definitions` · `POST /definitions/:id/publish` · `/new-version` · `/suspend` |
| Start | `GET /api/v1/bpm/startable` · `POST /api/v1/bpm/instances` (flow forms only; supports idempotency keys) |
| Instances | `GET /instances/my` · `GET /instances/:id` (with `/timeline`, `/diagram`) · `POST /instances/:id/cancel` / `resubmit` |
| Tasks | `GET /tasks/todo` · `/tasks/done` · `POST /tasks/:id/approve\|reject\|transfer\|return\|add-sign\|delegate` · `POST /tasks/batch-approve\|batch-reject` |
| Delegations | `GET/POST/PUT/DELETE /api/v1/bpm/delegations` |
| Admin | `GET /instances` (all) · `POST /instances/:id/terminate` · `GET /stats` — platform admins only |
| Internal | `POST /internal/instances` · `GET /internal/instances/by-biz` — internal `X-Internal-Token` only (403 at edge) |

BPM uses the same Traefik `auth-chain` (`auth-sanitize` + ForwardAuth) as other protected services, with Bearer JWT fallback on direct internal calls; menu visibility uses `bpm:definition:*` permission codes.

## Approval Analytics

Platform admins access built-in analytics from Process Definitions: status distribution, 30-day submission trend, per-definition approval rate & average duration, and **Top-10 node bottlenecks** by average handling time.

## Data Model (`bpm_svc` Schema)

Managed by standalone Goose `migrator` under `bpm_svc` with mandatory `tenant_id` and `BPM_DB_SCOPE=strict` RLS: `bpm_process_definition` (node tree + form schema JSONB), `bpm_process_instance` (snapshot + partial unique index on active `(tenant_id, biz_type, biz_id)`), `bpm_task` (rounds, parallel branches, add-sign/delegate), `bpm_cc_record`, `bpm_process_log` (`operator_id=0` for system actions), and `bpm_delegation_rule`.

## Notifications

Todo, CC, timeout reminder, escalation, and terminal-state notifications route through notification templates — silently skipped until `NOTIFY_API_BASE` + token are configured.
