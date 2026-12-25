# `bpm-service`（低代码表单与企业审批流引擎 · `v2.5.0`）

> 完整审批流文档见文档站：[审批流与低代码表单](https://superiorchuo.github.io/gopherforge/docs/modules/bpm.html) · [API 参考](https://superiorchuo.github.io/gopherforge/docs/reference/api.html)。

**`bpm-service`**（HTTP `:8096` / 内部 gRPC `:9086`，Schema `bpm_svc,public`）是 GopherForge 的轻量企业级审批流与动态表单引擎。该服务不合入 `allinone-core`，在 `allinone` 与 `microservices` 两种拓扑下均独立以 `replicas: 2+` 部署，生产启用 **`BPM_DB_SCOPE=strict`**（映射为 `GAK_DB_SCOPE=strict`，配合 `gak_rt_bpm` PostgreSQL `FORCE RLS` DefaultDeny）。

## 核心能力（`v2.5.0`）

- **流程定义、版本治理与动态表单**：支持流程定义与表单 Schema CRUD、发布、派生新版本（`new-version`）与挂起（`suspend`），流程定义变更自动记录 `audittrail` 审计追踪，并提供统一可发起列表（`/api/v1/bpm/startable`）。
- **完备企业审批语义**：在单事务内同步推进实例与会签（AND/OR）任务，支持通过、驳回、转交（`transfer`）、退回（`return`）、加签（`add-sign`）、委派及委派办结（`delegate` / `delegate/resolve`）、代理人规则（`/api/v1/bpm/delegations`）、批量处理、撤回、重新提交、催办、抄送（`/api/v1/bpm/cc/my`）、管理员终止以及审批时间线与流程图数据（`timeline` / `diagram`）。
- **单活超时调度与持久化终态回调**：经 `leader.RunSingleton`（LockID `241`）按 `BPM_TIMEOUT_SCAN_INTERVAL`（默认 `5m`）单活扫描超时待办，按节点策略执行催办提醒、自动通过、自动拒绝或升级；实例终态写入持久化回调队列表，由后台 Worker（每 `15s` 轮询，最多重试 8 次）投递至 `BPM_CALLBACK_<BIZTYPE>` 注册的业务端点，并周期清理过期幂等键（`bpm_idempotency_key`）。
- **跨服务联动与内部 gRPC（`:9086`）**：暴露 `bpm.v1.BpmService`（`StartInstance`、`InstancesByBiz`）与 `/api/v1/bpm/internal/instances*`（受 `BPM_INTERNAL_TOKEN` / `GRPC_INTERNAL_TOKEN` 与可选 `tlsutil` mTLS 保护，缺令牌 fail-closed `503`），联动 `identity-service` 解析角色/部门审批人、`notify-service` 推送待办与超时通知，并支持接入 `ai-service` 智能审批节点。

## 关键环境变量

| 变量 | 默认值 | 说明 |
|------|--------|------|
| `APP_PORT` / `GRPC_PORT` | `8096` / `9086` | HTTP 与内部 gRPC 端口，探针 `/api/v1/bpm/health/{live,ready}`，指标 `/metrics` |
| `DB_SEARCH_PATH` | `bpm_svc,public` | PostgreSQL Schema 搜索路径 |
| `BPM_DB_SCOPE` / `GAK_DB_SCOPE` | `strict`（生产） | 强制启用 PostgreSQL `FORCE RLS` DefaultDeny（配合 `gak_rt_bpm` 角色） |
| `BPM_INTERNAL_TOKEN` / `GRPC_INTERNAL_TOKEN` | 空 | 内部发起与查询审批实例鉴权令牌（生产空值 fail-closed `503`） |
| `BPM_CALLBACK_TOKEN` / `BPM_CALLBACK_<BIZTYPE>` | 空 | 审批终态回调业务方时携带的鉴权头与按业务类型注册的回调 URL |
| `IDENTITY_API_BASE` / `INTERNAL_TOKEN` | `http://go-admin-kit-identity:8083` | 按角色/部门解析审批人 |
| `NOTIFY_API_BASE` / `NOTIFY_INTERNAL_TOKEN` | `http://go-admin-kit-notify:8095` | 待办、抄送与超时站内信通知 |
| `BPM_TIMEOUT_SCAN_INTERVAL` | `5m` | 任务超时扫描周期（支持 `time.ParseDuration` 语法） |

## 本地运行

先在 `microservices/` 目录启动独立数据栈并完成迁移，再启动本服务：

```bash
export DB_HOST=127.0.0.1 DB_PASSWORD=123456 DB_SEARCH_PATH=bpm_svc,public JWT_SECRET=local-dev-secret-change-me-32-chars
cd microservices/services/bpm && go run ./cmd/main.go
```

Traefik 路由前缀：`/api/v1/bpm`（边缘默认拦截 `/api/v1/bpm/internal/*` 返回 `403`）；架构设计归档见 `docs/design/bpm-approval-flow.md`。
