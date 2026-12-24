---
description: GopherForge Go hot-path micro-benchmarks, measured read-only HTTP concurrency baselines, production SLO budgets, and k6/Node reproduction commands.
---

# Benchmarks & SLO Baseline

This page documents GopherForge's **Go hot-path micro-benchmarks**, **measured read-only HTTP concurrency baselines**, **production SLO budgets**, and reproducible zero-dependency Node + k6 load-testing workflows.

::: warning Measurement Context
- **Go micro-benchmarks** isolate pure in-process CPU and heap behavior (`ns/op`, `B/op`, `allocs/op`) on an Apple M2 Pro workstation (`go1.27.5`, `darwin/arm64`) with zero network RTT.
- **Live HTTP baselines** were captured on a shared 8-core staging host (45+ containers across multiple projects, Docker Swarm overlay, and Traefik's 100 req/s per-IP rate limiter). Use them for same-environment regression comparison and edge rate-limit validation; dedicated production nodes with CPU reservations achieve significantly tighter tail latency.
:::

## Production SLO Budget Table

Recommended production SLO targets on dedicated nodes (4–8 vCPU / 8–16 GiB RAM, low-latency LAN PostgreSQL + Redis, `allinone-core` or standard microservice deployment):

| Tier | Workload / Endpoint Class | Availability | Error Rate (`5xx`) | P50 Target | P95 Target | P99 Target | Notes |
|---|---|---:|---:|---:|---:|---:|---|
| **T0 Edge Static** | Nginx static entry & hashed bundles (`gzip`) | 99.95% | < 0.05% | ≤ 15 ms | ≤ 60 ms | ≤ 120 ms | Immutable cached chunks; HTML gzip ~1 KiB |
| **T1 Gateway & Health** | `/api/v1/health/live`, `/api/v1/health/ready`, `/.well-known/openid-configuration` | 99.95% | < 0.10% | ≤ 20 ms | ≤ 100 ms | ≤ 200 ms | Guarded by Traefik per-IP rate limit (100 req/s avg, burst 200) |
| **T2 Core Read APIs** | Authenticated list/detail GET (`identity`, `ticket`, `bpm`, `im`, `cc`, `notify`, `ai`) | 99.90% | < 0.50% | ≤ 40 ms | ≤ 150 ms | ≤ 300 ms | 16-shard L1 auth cache in `allinone-core` + composite index pagination |
| **T3 Analytics & Reports** | Ticket/Notify SQL `GROUP BY` pushdown, CC bounded streaming `ReportOverview` | 99.90% | < 0.50% | ≤ 80 ms | ≤ 250 ms | ≤ 500 ms | `fullread.BatchSize=256` streaming & SQL pushdown (`O(1)` live heap) |
| **T4 Mutations & Workflow** | BPM `Start`/`Approve`, ticket transitions, IM message persistence | 99.90% | < 0.50% | ≤ 50 ms | ≤ 200 ms | ≤ 400 ms | Single-TX optimistic concurrency; async post-commit side effects |
| **T5 Realtime Streams** | `RunStreamHub` AI SSE delta fan-out, IM / Notify WebSocket delivery | 99.90% | < 1.00% | ≤ 5 ms fan-out | ≤ 25 ms fan-out | ≤ 50 ms fan-out | Non-blocking drop shields workers from slow SSE/WS clients |

## Go Hot-Path Micro-Benchmarks

Captured across 8 optimized core paths (`go test -run='^$' -bench=. -benchmem -benchtime=1s`, `Apple M2 Pro / arm64`):

| Package | Benchmark | Latency (`ns/op`) | Heap (`B/op`) | Allocs (`allocs/op`) | Engineering Takeaway |
|---|---|---:|---:|---:|---|
| `runtimeconfig` | `InvalidationHubDispatch/subs=1` | 61.69 ns | 0 B | 0 | Single-subscriber dispatch is zero-allocation |
| `runtimeconfig` | `InvalidationHubDispatch/subs=6` | 122.7 ns | 48 B | 1 | `allinone-core` 6 modules share 1 Redis Pub/Sub conn |
| `runtimeconfig` | `InvalidationHubDispatch/subs=32` | 630.4 ns | 256 B | 1 | Linear fan-out with a single slice snapshot |
| `runtimeconfig` | `InvalidationHubDispatchParallel` | 306.6 ns | 48 B | 1 | Thread-safe concurrent dispatch across 6 subscribers |
| `observability` | `InjectTraceContext` | 300.6 ns | 128 B | 6 | Pure W3C `traceparent` + `baggage` header injection |
| `observability` | `WrapHTTPTransport/noop_baseline` | 2.03 ns | 0 B | 0 | Raw `RoundTripper` control baseline |
| `observability` | `WrapHTTPTransport/traced_unsampled` | 1.24 µs | 1,856 B | 20 | Unsampled span + race-free `req.Clone(ctx)` |
| `observability` | `WrapHTTPTransport/traced_sampled` | 2.08 µs | 3,456 B | 25 | Full client span + W3C propagation (~2 µs vs ms RTT) |
| `ticket` | `TicketAnalyticsSQLPushdown/rows=200` | 6.96 ms | 154,556 B | 1,764 | In-memory SQLite SQL `GROUP BY` pushdown |
| `ticket` | `TicketAnalyticsSQLPushdown/rows=2000` | 26.30 ms | 168,570 B | 2,105 | **10× rows -> only +9.1% heap** (zero full entity hydration) |
| `notify` | `NotifyDeliveryAnalyticsSQLPushdown/rows=500` | 1.28 ms | 38,854 B | 661 | Delivery log SQL `GROUP BY` + outbox counts |
| `notify` | `NotifyDeliveryAnalyticsSQLPushdown/rows=5000` | 11.02 ms | 39,519 B | 669 | **10× logs -> only +1.7% heap (+665 B)** |
| `im` | `IMLastVisitorWaitingTimes/convs=50_msgs=20` | 1.25 ms | 39,577 B | 966 | `ROW_NUMBER()` SLA query across 1,000 messages |
| `im` | `IMLastVisitorWaitingTimes/convs=200_msgs=25` | 6.33 ms | 153,541 B | 3,876 | 5,000 messages / 200 conversations, zero `LIMIT` truncation |
| `cc` | `CCReportOverviewBoundedStreaming/calls=600` | 3.83 ms | 1,146,534 B | 38,674 | 3 bounded pages (`BatchSize=256`) + SQL QC aggregation |
| `cc` | `CCReportOverviewBoundedStreaming/calls=2500` | 17.93 ms | 3,729,273 B | 129,847 | 10 bounded pages; live resident heap capped at O(256 rows) |
| `bpm` | `BPMGraphTraversal` | 259.5 ns | 64 B | 6 | Pure in-memory `EvalExpr` + `BranchSuccessor` |
| `bpm` | `BPMStartAndApproveLinear` | 694.1 µs | 154,812 B | 1,959 | Full TX: `Start` -> `Approve` -> `CC` -> `approved` |
| `bpm` | `BPMStartAndApproveConditionalParallel` | 1.24 ms | 295,971 B | 3,657 | `Condition` -> 2-branch `Parallel` -> 2× `Approve` + Join -> `CC` |
| `ai` | `RunStreamHubPublishDelta/subs=1` | 133.4 ns | 0 B | 0 | Zero-allocation SSE delta fan-out |
| `ai` | `RunStreamHubPublishDelta/subs=8` | 759.3 ns | 0 B | 0 | 8 concurrent SSE subscribers, **0 B/op, 0 allocs/op** |
| `ai` | `RunStreamHubPublishDelta/subs=32` | 2.29 µs | 0 B | 0 | 32 concurrent SSE subscribers, **0 B/op, 0 allocs/op** |
| `ai` | `RunStreamHubPublishDeltaSaturatedDrop` | 179.6 ns | 0 B | 0 | 16 saturated slow clients dropped non-blocking, 0 allocs |
| `ai` | `RunStreamHubConcurrentFanOut` | 153.9 ns | 0 B | 0 | Parallel publishers (`8 runs × 4 subs`), **0 allocs/op** |

## Measured Live Read-Only HTTP Baseline

Executed safely against the shared 8-core staging environment using the zero-dependency `scripts/bench/http-bench.mjs` runner (`warmup=0.5s`, `duration=5s`, keep-alive sockets). Across all sweeps: **0 `5xx` responses** and **0 transport/timeout failures**.

### Frontend Static Gzip Delivery (Nginx `/`, 1,051 B compressed)

| Endpoint | Concurrency | QPS | P50 (ms) | P95 (ms) | P99 (ms) | Max (ms) | Throughput | Status | SLO |
|---|---:|---:|---:|---:|---:|---:|---:|---|---|
| `/` | 20 | 818.8 | 14.87 | 88.79 | 148.49 | 311.87 | 840.4 KiB/s | `200:4097` | PASS |
| `/` | 50 | 1,159.4 | 24.81 | 137.18 | 226.66 | 387.77 | 1.16 MiB/s | `200:5905` | PASS |
| `/` | 100 | 2,731.3 | 24.56 | 104.61 | 203.96 | 499.79 | 2.74 MiB/s | `200:13719` | PASS |

### Gateway Saturation & Per-IP Rate-Limit Shedding (Unthrottled C=20 / 50 / 100)

Traefik enforces a default per-IP ceiling of **100 req/s average (burst 200)**. Unthrottled concurrency sweeps confirm steady ~100–130 req/s admission (`502–668` `200 OK` per 5 s window) with clean `HTTP 429` shedding and **zero `5xx`**:

| Endpoint | Concurrency | Total QPS | P50 (ms) | P95 (ms) | P99 (ms) | Max (ms) | Status Breakdown |
|---|---:|---:|---:|---:|---:|---:|---|
| `/api/v1/health/live` | 20 | 396.3 | 22.65 | 199.66 | 373.33 | 635.56 | `200:668`, `429:1458` |
| `/api/v1/health/live` | 50 | 368.3 | 86.52 | 415.45 | 597.26 | 773.43 | `200:525`, `429:1345` |
| `/api/v1/health/live` | 100 | 826.1 | 86.45 | 314.26 | 411.13 | 675.16 | `200:520`, `429:3713` |
| `/api/v1/health/ready` | 20 | 475.3 | 19.93 | 156.73 | 307.71 | 432.35 | `200:502`, `429:1884` |
| `/api/v1/health/ready` | 50 | 517.9 | 57.51 | 245.98 | 629.95 | 686.16 | `200:537`, `429:2252` |
| `/api/v1/health/ready` | 100 | 516.9 | 100.78 | 634.90 | 1,789.00 | 2,014.62 | `200:519`, `429:2631` |
| `/.well-known/openid-configuration` | 20 | 47.9 | 256.82 | 1,215.88 | 1,544.36 | 1,802.56 | `200:244` |
| `/.well-known/openid-configuration` | 50 | 821.9 | 34.42 | 201.50 | 375.62 | 471.65 | `200:660`, `429:3507` |
| `/.well-known/openid-configuration` | 100 | 258.0 | 180.45 | 1,777.67 | 3,289.20 | 3,306.11 | `200:417`, `429:1202` |

### Gateway Steady-State Paced Run (`--concurrency 20 --rps 75`, Below 100 RPS/IP Gate)

| Endpoint | Concurrency | Measured QPS | P50 (ms) | P95 (ms) | P99 (ms) | Status Breakdown |
|---|---:|---:|---:|---:|---:|---|
| `/api/v1/health/live` | 20 | 16.0 | 140.95 | 4,384.22\* | 4,840.85\* | `200:92` (0 errors) |
| `/api/v1/health/ready` | 20 | 55.3 | 65.13 | 719.41 | 1,103.09 | `200:307` (0 errors) |
| `/.well-known/openid-configuration` | 20 | 57.0 | 130.15 | 779.39 | 888.25 | `200:286` (0 errors) |

\* That 5 s window overlapped with concurrent isolated HA drill work on the shared staging host, illustrating shared-host tail jitter.

### OpenAPI 3.1 Contract Delivery (`/api/v1/openapi.json`, Identity vs Gzip)

The table below reflects the `v2.3.0` measurement window (**2.14 MiB** raw vs **92.9 KiB** gzip, **95.8% reduction / 23.6× compression**). In `v2.5.0` (expanded to 697 paths / 864 operations), the full contract is ~**2.47 MiB** uncompressed and ~**96.4 KiB** with `Accept-Encoding: gzip` (> 96% compression):

| Transfer Mode | Concurrency | QPS | P50 (ms) | P95 (ms) | P99 (ms) | Bandwidth | Status |
|---|---:|---:|---:|---:|---:|---:|---|
| Identity (`2.14 MiB`) | 20 | 4.8 | 3,625.98 | 5,321.65 | 5,800.07 | 10.29 MiB/s | `200:38` |
| Identity (`2.14 MiB`) | 50 | 4.4 | 10,597.62 | 11,598.70 | 11,668.88 | 9.52 MiB/s | `200:52` |
| Identity (`2.14 MiB`) | 100 | 4.0 | 22,822.97 | 24,907.53 | 25,055.37 | 8.49 MiB/s | `200:100` |
| Gzip (`92.9 KiB`) | 20 | 3.0 | 6,450.84 | 7,161.82 | 7,215.17 | 283.3 KiB/s | `200:22` |
| Gzip (`92.9 KiB`) | 50 | 6.4 | 6,750.45 | 8,810.01 | 8,973.91 | 598.3 KiB/s | `200:58` |
| Gzip (`92.9 KiB`) | 100 | 6.6 | 15,243.56 | 16,236.14 | 16,364.73 | 610.7 KiB/s | `200:108` |

## Reproducing Locally & in CI

```bash
# 1. Run all 8 Go hot-path micro-benchmarks (override BENCHTIME=200ms for fast smoke)
./scripts/bench/run-bench.sh go

# 2. Verify the zero-dependency HTTP load runner & SLO gate unit tests
node --test scripts/bench/http-bench.test.mjs

# 3. Run a paced read-only SLO gate below the 100 RPS/IP gateway threshold
node scripts/bench/http-bench.mjs \
  --base-url http://127.0.0.1:18100 \
  --concurrency 20 --rps 75 --duration 10 \
  --endpoints /api/v1/health/live,/api/v1/health/ready,/.well-known/openid-configuration \
  --p95-slo-ms 150 --error-rate-max 0.01

# 4. Run the k6 suite (supplying GAK_TOKEN enables authenticated read mix + WS/SSE smoke)
k6 run \
  -e GAK_BASE_URL=http://127.0.0.1:18100 \
  -e GAK_WEB_URL=http://127.0.0.1:13100 \
  -e GAK_TOKEN="<bearer-jwt>" \
  scripts/bench/k6-suite.js
```

See [Production Deployment](/en/reference/deployment) and [Monitoring & Observability](/en/modules/observability) for topology sizing and alert wiring.
