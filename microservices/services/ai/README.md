# `ai-service`（企业 AI 中台、Hybrid RAG 与 Agent/DAG 引擎 · `v2.5.0`）

> 完整 AI 中台文档见文档站：[AI 平台与 Agent](https://superiorchuo.github.io/gopherforge/docs/modules/ai.html) · [English Guide](https://superiorchuo.github.io/gopherforge/docs/en/modules/ai.html) · [API 参考](https://superiorchuo.github.io/gopherforge/docs/reference/api.html)。

**`ai-service`**（HTTP `:8087` / 内部 gRPC `:9087`，Schema `ai_svc,public`）是 GopherForge 的统一大模型网关、Hybrid RAG 知识库、模型中立 Agent Kernel 与 DAG 工作流编排引擎。该服务不合入 `allinone-core`，在 `allinone` 与 `microservices` 两种拓扑下均独立以 `replicas: 2+`（Helm 启用 `headlessGrpc` 与 HPA）运行，生产启用 **`AI_DB_SCOPE=strict`**（映射为 `GAK_DB_SCOPE=strict`，配合 `gak_rt_ai` PostgreSQL `FORCE RLS` DefaultDeny）。

## 核心能力（`v2.5.0`）

- **多供应商模型路由与统一兼容网关**：统一纳管 OpenAI / Anthropic / Azure 及兼容模型（API Key 经 `ENCRYPTION_KEY` 加密存储），提供热配置路由、连通性测试、Token/成本统计与租户/用户配额守卫；对外暴露统一 API Key 网关（`/v1/chat/completions`、`/v1/responses`、`/v1/messages`、`/v1/embeddings`、`/v1/rerank`、`/v1/models`、`/v1/agents/*` 及 A2A 协议 `/v1/a2a/agents/:id`）。
- **Hybrid RAG 知识库与异步入库引擎**：基于 PostgreSQL 18 `pgvector` 与混合检索提供集合/文档管理、文件上传、URL 周期增量同步（每 5 分钟）、持久化切片与向量迁移 Worker（`kb/ingest-jobs`、`kb/migrate-embeddings`）、多跳 Agentic Search、检索调试与质量评测；内部暴露 `/api/v1/ai/internal/{kb/search,bot/complete}` 与 gRPC `ai.v1.AiService/InternalKBSearch`（`:9087`）供 `im`/`cc`/`ticket`/`bpm` 联动。
- **模型中立 Agent Kernel 与 Agent Studio**：`internal/agentcore` 严守供应商/协议中立边界（由 `shared/arch_guard_test.go` 强制守护），支持多副本可恢复并发 Worker 池（`AGENT_WORKER_CONCURRENCY`，默认 8）、Redis 实时事件流推送、版本对比与 Release Channels、定时与 Webhook 触发器、评测集回归对比、分层持久化长期记忆（`user`/`agent`/`tenant`）、Human-in-the-Loop 审批恢复，以及 MCP Server 工具/资源/Prompt 动态发现与调用。
- **独立 AI DAG 工作流与智能助手**：提供多节点 DAG 工作流编排（`/api/v1/ai/workflows`，支持挂起审批恢复与取消），同时覆盖多轮对话、日志智能洞察（`/logs/insight`）、内容撰写（`/compose`）与文生图持久化（`/image`）。

## 关键环境变量

| 变量 | 默认值 | 说明 |
|------|--------|------|
| `APP_PORT` / `GRPC_PORT` | `8087` / `9087` | HTTP 与内部 gRPC 端口，探针 `/api/v1/health/{live,ready}`，指标 `/metrics` |
| `DB_SEARCH_PATH` | `ai_svc,public` | PostgreSQL Schema 搜索路径 |
| `AI_DB_SCOPE` / `GAK_DB_SCOPE` | `strict`（生产） | 强制启用 PostgreSQL `FORCE RLS` DefaultDeny（配合 `gak_rt_ai` 角色） |
| `ENCRYPTION_KEY` | — | 模型与工具凭据静态加密主密钥（32 字节） |
| `AI_INTERNAL_TOKEN` / `GRPC_INTERNAL_TOKEN` | 空 | 内部 RAG/Bot HTTP 与 gRPC 鉴权令牌 |
| `AI_PROVIDER` / `AI_BASE_URL` / `AI_API_KEY` | `openai` / 空 | 默认模型供应商环境变量兜底（控制台 `ai.provider` 热配置优先） |
| `AGENT_WORKER_CONCURRENCY` | `8` | 进程内 Agent 异步执行 Worker 并发数（范围 `1`–`64`） |
| `REDIS_HOST` / `IDENTITY_API_BASE` | — | Agent 实时流、模型路由缓存与内部身份查询 |

## 本地运行

先在 `microservices/` 目录启动独立数据栈并完成迁移，再启动本服务：

```bash
export DB_HOST=127.0.0.1 DB_PASSWORD=123456 DB_SEARCH_PATH=ai_svc,public JWT_SECRET=local-dev-secret-change-me-32-chars
cd microservices/services/ai && go run ./cmd/main.go
```

Traefik 路由前缀：`/api/v1/ai/` 及外部网关 `/v1/{chat/completions,responses,messages,embeddings,rerank,models,agents/}`（边缘默认拦截 `/api/v1/ai/internal/*` 返回 `403`）。
