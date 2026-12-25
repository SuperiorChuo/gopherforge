---
title: 审计日志
description: GopherForge v2.5.0 审计日志体系：操作日志、NATS JetStream 事务回执登录日志、SHA-256 防篡改哈希链与合规导出、leader.RunSingleton 多副本留存治理与 CORE_DB_SCOPE=strict 隔离。
---

# 审计日志

`audit-service`（HTTP `:8085` / 内部 gRPC mTLS `:9082`，归属 `audit_svc` 与 `public` Schema，`replicas: 2+` 无状态高可用）集中记录三类日志：**操作日志**（默认记录写操作请求，`OPLOG_RECORD_READ_METHODS=false` 可按需开启读请求记录）、**登录日志**（认证事件）与**业务审计日志**（关键对象的结构化变更前后快照与 SHA-256 防篡改哈希链），同时托管带 SSRF 防护的出站 Webhook 治理。后台留存清理与安全异常检测通过 `leader.RunSingleton` 支持多副本无重复运行，数据库默认在 `CORE_DB_SCOPE=strict` 下受 PostgreSQL `FORCE RLS` 保护。

<TopologyDiagram variant="audit" />

## 三类日志

| 类型 | 数据表 | 记录内容 |
|------|--------|---------|
| 操作日志 | `operation_logs` | 操作人、模块/动作、方法与路径、请求/响应体（脱敏）、状态码、IP、UA、耗时、`request_id` |
| 登录日志 | `login_logs` | 用户、登录方式（密码 / OTP / Passkey / 企业 SSO / GitHub / 微信 / TOTP）、成败与失败原因、IP 与归属地、设备/OS/浏览器 |
| 业务审计 | `audit_logs` | 操作者、动作、目标类型与 ID、变更前后结构化 JSON Diff、摘要、防篡改 `prev_hash` / `entry_hash` |

## 采集链路（事务性 Outbox 与幂等回执）

- **操作日志——HTTP 中间件异步落库**：中间件默认仅采集变更类请求（`OPLOG_RECORD_READ_METHODS=false`），先对 `password`、`token` 等敏感字段脱敏，再写入进程内缓冲队列（容量 1000）由后台协程异步持久化（写库超时 2 秒）；写库失败不影响业务请求，`/api/v1/health`、`/api/v1/captcha` 等高频路径不记录。
- **登录日志与业务 Outbox——NATS JetStream + 事务回执去重**：`auth` 发布登录事件、`audittrail` 将业务审计与业务修改同事务写入 `public.outbox_events` 并由 Outbox Worker 投递至 NATS JetStream；`audit-service` 消费端在同一数据库事务内写入 **`public.audit_event_receipts (consumer, event_id) ON CONFLICT DO NOTHING`** 与目标日志行，确保崩溃重投零重复记录。

## 核心权限表事务审计与防篡改 SHA-256 哈希链

- **同事务强一致审计（默认开启）**：`users`、`roles`、`departments`、`menus` 等核心表的单行增删改经 `shared/pkg/audittrail` 在同一写事务内生成脱敏后的 `BeforeJSON` / `AfterJSON` 快照并写入 Outbox / `audit_logs`——审计写入失败则业务一并回滚（fail-closed）。
- **租户级 SHA-256 哈希链与合规导出**：
  - `POST /api/v1/logs/audit/seal-chain` 在事务内按租户获取 `pg_advisory_xact_lock`，按 `id ASC` 串行计算规范化 JSON 的 SHA-256 链式摘要（`prev_hash` → `entry_hash`）；
  - `GET /api/v1/logs/audit/verify-chain` 逐行核验已封存记录的连续性，任何篡改立即返回 `valid: false` 与损坏的 `broken_ids`；
  - 合规导出支持在响应头附带 **`X-Audit-Export-SHA256`** 完整性校验摘要。

## 租户隔离

审计记录创建时写入**请求租户**，列表 / 汇总 / 筛选 / 验链均在 **`CORE_DB_SCOPE=strict`** 下受 PostgreSQL `FORCE RLS` 强约束——管理端读不到其他租户的审计数据。自动保留策略清理与安全异常模式检测显式通过 `dbscope.Worker` 配合 `leader.RunSingleton` 按运维维度执行。

## IP 归属地

登录日志落库时解析 IP 归属地：优先走 `ip2region` 离线库（微秒级，`scripts/download-ip2region.sh` 下载 `ip2region.xdb` 约 11MB，不进 git），未部署或查不到时回退 ip-api.com 在线查询（结果缓存 1 小时）；内网/回环地址直接标记「内网」。离线库缺失不影响启动，只是降级。

## 前端页面

| 页面 | 路径 | 能力 |
|------|------|------|
| 操作日志 | `/system/operation-log` | 按用户/方法/路径/模块/状态码/时间范围筛选，详情含脱敏后的请求响应体与 CSV 导出 |
| 登录日志 | `/system/login-log` | 按用户/IP/成败/登录方式/时间筛选；**地理分布图**（省市聚合，内网/海外单列）与 **7 天登录趋势** |
| 审计日志 | `/system/audit-log` | 关键词 + 动作 + 目标类型（facets 动态生成）、结构化变更 Diff、哈希链一键封存与验链、合规导出 |

## 接口速查

| 方法 | 路径 | 权限码 | 用途 |
|------|------|--------|------|
| GET | `/api/v1/operation-logs`（含 `/:id`、`/stats`、`/export`） | `system:log:operation` | 操作日志列表、详情、统计与 CSV 导出 |
| DELETE | `/api/v1/operation-logs/clear` | `system:log:operation:clear` | 清理 N 天前记录（`days` 参数） |
| GET | `/api/v1/login-logs`（含 `/stats`、`/trend`；个人 `/my`、`/last`） | `system:log:login` | 登录日志列表、统计与趋势 |
| DELETE | `/api/v1/login-logs/clear` | `system:log:login` | 清理 N 天前记录 |
| GET | `/api/v1/logs/audit` · `/export` | `system:log:audit` | 业务审计日志（含结构化 Diff 与 facets）及合规 CSV/JSON 导出（附 `X-Audit-Export-SHA256`） |
| POST / GET | `/api/v1/logs/audit/seal-chain` · `/verify-chain` | `system:log:audit` | 租户级 SHA-256 哈希链封存与完整性校验 |
| GET / POST | `/api/v1/webhooks*` · `/webhook-deliveries*` | `system:webhook:*` | SSRF 防护出站 Webhook、HMAC-SHA256 验签器与失败重投（见[系统配置](/modules/system)） |

## 保留与清理

两条路径：

- **自动保留策略**：设 `AUDIT_LOG_RETENTION_DAYS=N`（默认 `0` = 关闭，绝不隐式删数据）后，audit 服务经 `leader.RunSingleton` 选主每天自动清理 N 天前的操作/登录日志（**跨全部租户**）；扫描周期可用 `AUDIT_LOG_RETENTION_SCAN_INTERVAL_SECONDS` 调整，每轮经 `jobbeat` 上报 `audit.log_retention` 心跳。
- **手动清理**：`DELETE …/clear?days=N`（前端日志页有入口），带租户与权限约束。

**业务审计日志（`audit_logs`）刻意不在自动清理范围**——它是合规取证面，要清只能走显式运维操作。NATS 侧事件由流的 7 天 MaxAge 自动过期，与 DB 记录互不影响。

## 给二次开发者

业务服务接入操作日志零成本——挂同一个中间件即可；要记录业务级变更（谁把订单从 A 改到 B），优先通过 `shared/pkg/audittrail` 同事务落 Outbox 或写入 `audit_logs`（`before_json`/`after_json` + 摘要），前端审计日志页与哈希链自动纳管。
