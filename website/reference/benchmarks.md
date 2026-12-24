---
description: GopherForge Go 核心热点微基准、实时只读高并发 HTTP 压测基线、生产 SLO 延迟预算与 k6/Node 复现指南。
---

# 性能基线与 SLO

本页汇总 GopherForge 的 **Go 核心热点微基准**、**只读高并发 HTTP 实测基线**、**生产 SLO 预算表**，以及零依赖 Node 与 k6 的标准复现命令。

::: warning 测量口径说明
- **Go 微基准**在 Apple M2 Pro（`go1.27.5` / `darwin/arm64`）上隔离度量纯进程内 CPU 与堆分配开销（`ns/op`、`B/op`、`allocs/op`），不含网络往返。
- **实时 HTTP 基线**采集自共享 8 核开发测试宿主（混跑 45+ 容器、Docker Swarm overlay 网络与 Traefik 单 IP 100 req/s 限流），适合**同环境版本回归对比**与限流验证；独立生产节点配合 CPU 配额后长尾延迟会明显更低。
:::

## 生产 SLO 预算表

建议在独立生产节点（4–8 vCPU / 8–16 GiB RAM，内网低延迟 PostgreSQL + Redis，`allinone-core` 或标准微服务栈）按以下分级设定告警与压测门禁：

| 分级 | 接口 / 负载类型 | 可用性 | `5xx` 错误率 | P50 目标 | P95 目标 | P99 目标 | 说明 |
|---|---|---:|---:|---:|---:|---:|---|
| **T0 前端静态资源** | Nginx 静态入口与分块资源（`gzip`） | 99.95% | < 0.05% | ≤ 15 ms | ≤ 60 ms | ≤ 120 ms | 强缓存哈希 chunk，HTML gzip 后约 1 KiB |
| **T1 网关与健康探测** | `/api/v1/health/live`、`/api/v1/health/ready`、`/.well-known/openid-configuration` | 99.95% | < 0.10% | ≤ 20 ms | ≤ 100 ms | ≤ 200 ms | 受 Traefik 单 IP 限流保护（均速 100 req/s，突发 200） |
| **T2 核心读接口** | 鉴权列表/详情 GET（`identity`/`ticket`/`bpm`/`im`/`cc`/`notify`/`ai`） | 99.90% | < 0.50% | ≤ 40 ms | ≤ 150 ms | ≤ 300 ms | `allinone-core` 16 分片 L1 鉴权缓存 + 复合索引分页 |
| **T3 统计与聚合报表** | 工单/通知 SQL `GROUP BY` 下推、呼叫中心有界流式 `ReportOverview` | 99.90% | < 0.50% | ≤ 80 ms | ≤ 250 ms | ≤ 500 ms | `fullread.BatchSize=256` 分页流式与 SQL 下推（`O(1)` 堆内存） |
| **T4 事务写与审批推进** | BPM 发起/审批、工单流转、IM 消息落库 | 99.90% | < 0.50% | ≤ 50 ms | ≤ 200 ms | ≤ 400 ms | 单事务乐观并发保护，副作用提交后异步分发 |
| **T5 实时流式推送** | `RunStreamHub` AI SSE 增量扇出、IM / 通知 WebSocket | 99.90% | < 1.00% | ≤ 5 ms 扇出 | ≤ 25 ms 扇出 | ≤ 50 ms 扇出 | 非阻塞丢弃慢客户端，绝不阻塞 Worker 推进 |

## Go 核心热点微基准

覆盖 8 个关键优化路径（`go test -run='^$' -bench=. -benchmem -benchtime=1s`，`Apple M2 Pro / arm64`）：

| 模块 | 基准项 | 耗时 (`ns/op`) | 分配 (`B/op`) | 次数 (`allocs/op`) | 工程结论 |
|---|---|---:|---:|---:|---|
| `runtimeconfig` | `InvalidationHubDispatch/subs=1` | 61.69 ns | 0 B | 0 | 单订阅零堆分配 |
| `runtimeconfig` | `InvalidationHubDispatch/subs=6` | 122.7 ns | 48 B | 1 | `allinone-core` 6 服务复用单条 Redis Pub/Sub 连接 |
| `runtimeconfig` | `InvalidationHubDispatch/subs=32` | 630.4 ns | 256 B | 1 | 线性扇出，单次切片快照 |
| `runtimeconfig` | `InvalidationHubDispatchParallel` | 306.6 ns | 48 B | 1 | 6 订阅并发扇出线程安全 |
| `observability` | `InjectTraceContext` | 300.6 ns | 128 B | 6 | 纯 W3C `traceparent` + `baggage` 注入 |
| `observability` | `WrapHTTPTransport/noop_baseline` | 2.03 ns | 0 B | 0 | 裸 `RoundTripper` 对照基线 |
| `observability` | `WrapHTTPTransport/traced_unsampled` | 1.24 µs | 1,856 B | 20 | 未采样 Span + 无竞态 `req.Clone(ctx)` |
| `observability` | `WrapHTTPTransport/traced_sampled` | 2.08 µs | 3,456 B | 25 | 完整 Client Span + W3C 传播（相对毫秒级 RTT 可忽略） |
| `ticket` | `TicketAnalyticsSQLPushdown/rows=200` | 6.96 ms | 154,556 B | 1,764 | SQLite 内存库 SQL `GROUP BY` 下推 |
| `ticket` | `TicketAnalyticsSQLPushdown/rows=2000` | 26.30 ms | 168,570 B | 2,105 | **10 倍数据量仅增 +9.1% 堆分配**（零全量实体水合） |
| `notify` | `NotifyDeliveryAnalyticsSQLPushdown/rows=500` | 1.28 ms | 38,854 B | 661 | 投递日志 SQL `GROUP BY` + Outbox 计数 |
| `notify` | `NotifyDeliveryAnalyticsSQLPushdown/rows=5000` | 11.02 ms | 39,519 B | 669 | **10 倍日志仅增 +1.7% 堆分配（+665 B）** |
| `im` | `IMLastVisitorWaitingTimes/convs=50_msgs=20` | 1.25 ms | 39,577 B | 966 | 1,000 条消息 `ROW_NUMBER()` SLA 窗口查询 |
| `im` | `IMLastVisitorWaitingTimes/convs=200_msgs=25` | 6.33 ms | 153,541 B | 3,876 | 5,000 条消息 / 200 会话，无 `LIMIT` 静默截断 |
| `cc` | `CCReportOverviewBoundedStreaming/calls=600` | 3.83 ms | 1,146,534 B | 38,674 | 3 批有界流式读取（每批 256 行）+ QC SQL 聚合 |
| `cc` | `CCReportOverviewBoundedStreaming/calls=2500` | 17.93 ms | 3,729,273 B | 129,847 | 10 批流式扫描，常驻堆按单批 256 行封顶 |
| `bpm` | `BPMGraphTraversal` | 259.5 ns | 64 B | 6 | 纯内存条件表达式求值 + 节点后继推导 |
| `bpm` | `BPMStartAndApproveLinear` | 694.1 µs | 154,812 B | 1,959 | 完整事务：发起 → 审批 → 抄送 → `approved` |
| `bpm` | `BPMStartAndApproveConditionalParallel` | 1.24 ms | 295,971 B | 3,657 | 条件分支 → 双路并行审批汇合 → 抄送 → `approved` |
| `ai` | `RunStreamHubPublishDelta/subs=1` | 133.4 ns | 0 B | 0 | 单订阅 SSE 增量零分配扇出 |
| `ai` | `RunStreamHubPublishDelta/subs=8` | 759.3 ns | 0 B | 0 | 8 订阅并发消费，**0 B/op、0 allocs/op** |
| `ai` | `RunStreamHubPublishDelta/subs=32` | 2.29 µs | 0 B | 0 | 32 订阅并发消费，**0 B/op、0 allocs/op** |
| `ai` | `RunStreamHubPublishDeltaSaturatedDrop` | 179.6 ns | 0 B | 0 | 16 个满缓冲慢客户端非阻塞丢弃，零分配 |
| `ai` | `RunStreamHubConcurrentFanOut` | 153.9 ns | 0 B | 0 | 8 Run × 4 订阅并行发布，**0 allocs/op** |

## 只读高并发 HTTP 实测基线

使用仓库内置零依赖压测器 `scripts/bench/http-bench.mjs` 对共享 8 核测试环境执行严格只读 GET 压测（每项预热 `0.5s`、采样 `5s`、HTTP Keep-Alive 复用）。全过程 **0 次 `5xx`**、**0 次连接超时**。

### 前端静态入口（Nginx `gzip`，1,051 B）

| 端点 | 并发数 | QPS | P50 (ms) | P95 (ms) | P99 (ms) | Max (ms) | 吞吐 | 状态码 | SLO |
|---|---:|---:|---:|---:|---:|---:|---:|---|---|
| `/` | 20 | 818.8 | 14.87 | 88.79 | 148.49 | 311.87 | 840.4 KiB/s | `200:4097` | PASS |
| `/` | 50 | 1,159.4 | 24.81 | 137.18 | 226.66 | 387.77 | 1.16 MiB/s | `200:5905` | PASS |
| `/` | 100 | 2,731.3 | 24.56 | 104.61 | 203.96 | 499.79 | 2.74 MiB/s | `200:13719` | PASS |

### 网关高并发限流削峰验证（不限速并发 20 / 50 / 100）

Traefik 默认启用单 IP **100 req/s（突发 200）**限流。高并发无节流扫描验证网关每 5 秒稳定放行 ~502–668 个 `200 OK` 并以 `429` 干净削峰（全程 `0` 次 `5xx`）：

| 端点 | 并发数 | 总 QPS | P50 (ms) | P95 (ms) | P99 (ms) | Max (ms) | 状态分布 |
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

### 网关稳态限速基线（`--concurrency 20 --rps 75`，低于单 IP 100 req/s 阈值）

| 端点 | 并发数 | 实测 QPS | P50 (ms) | P95 (ms) | P99 (ms) | 状态分布 |
|---|---:|---:|---:|---:|---:|---|
| `/api/v1/health/live` | 20 | 16.0 | 140.95 | 4,384.22\* | 4,840.85\* | `200:92`（0 错误） |
| `/api/v1/health/ready` | 20 | 55.3 | 65.13 | 719.41 | 1,103.09 | `200:307`（0 错误） |
| `/.well-known/openid-configuration` | 20 | 57.0 | 130.15 | 779.39 | 888.25 | `200:286`（0 错误） |

\* 该窗口与共享宿主上的隔离演练并发重叠，体现了共享宿主的 CPU 抖动特征。

### OpenAPI 3.1 全量契约（`/api/v1/openapi.json`，原始 vs `gzip`）

以下实测数据采集自 `v2.3.0` 基线窗口（当时聚合 OpenAPI 原始体积为 **2.14 MiB**，启用 `Accept-Encoding: gzip` 后降至 **92.9 KiB**，压缩率 **95.8% / 23.6 倍**；在 `v2.5.0` 扩展至 697 路径 / 864 操作后，全量契约原始体积约 **2.47 MiB**、gzip 压缩后约 **96.4 KiB**，压缩比仍稳定在 96% 以上）：

| 传输模式 | 并发数 | QPS | P50 (ms) | P95 (ms) | P99 (ms) | 带宽 | 状态 |
|---|---:|---:|---:|---:|---:|---:|---|
| 原始 JSON (`2.14 MiB`) | 20 | 4.8 | 3,625.98 | 5,321.65 | 5,800.07 | 10.29 MiB/s | `200:38` |
| 原始 JSON (`2.14 MiB`) | 50 | 4.4 | 10,597.62 | 11,598.70 | 11,668.88 | 9.52 MiB/s | `200:52` |
| 原始 JSON (`2.14 MiB`) | 100 | 4.0 | 22,822.97 | 24,907.53 | 25,055.37 | 8.49 MiB/s | `200:100` |
| Gzip (`92.9 KiB`) | 20 | 3.0 | 6,450.84 | 7,161.82 | 7,215.17 | 283.3 KiB/s | `200:22` |
| Gzip (`92.9 KiB`) | 50 | 6.4 | 6,750.45 | 8,810.01 | 8,973.91 | 598.3 KiB/s | `200:58` |
| Gzip (`92.9 KiB`) | 100 | 6.6 | 15,243.56 | 16,236.14 | 16,364.73 | 610.7 KiB/s | `200:108` |

## 复现与集成 CI 门禁

```bash
# 1. 运行全部 8 组 Go 核心热点微基准（可通过 BENCHTIME=200ms 加速冒烟）
./scripts/bench/run-bench.sh go

# 2. 运行零依赖 Node 压测器自测（验证分位数计算与 SLO 通过/失败退出码）
node --test scripts/bench/http-bench.test.mjs

# 3. 稳态只读 SLO 门禁（低于 100 RPS/IP 网关限流）
node scripts/bench/http-bench.mjs \
  --base-url http://127.0.0.1:18100 \
  --concurrency 20 --rps 75 --duration 10 \
  --endpoints /api/v1/health/live,/api/v1/health/ready,/.well-known/openid-configuration \
  --p95-slo-ms 150 --error-rate-max 0.01

# 4. k6 全场景压测（传入 GAK_TOKEN 自动开启鉴权读混合与 WS/SSE 冒烟）
k6 run \
  -e GAK_BASE_URL=http://127.0.0.1:18100 \
  -e GAK_WEB_URL=http://127.0.0.1:13100 \
  -e GAK_TOKEN="<bearer-jwt>" \
  scripts/bench/k6-suite.js
```

更多生产拓扑与容量规划请参阅 [生产部署](/reference/deployment) 与 [监控与可观测](/modules/observability)。
