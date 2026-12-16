---
title: "AI Agent 基座"
description: "GopherForge ai-service 架构指南：AI 助手与安全沙箱预览、pgvector HNSW + FTS Hybrid RAG 知识库、多模型加密治理与防密钥泄露、OpenAI 兼容网关、Agent Kernel 与 RunStreamHub 事件驱动评测。"
---

# AI Agent 基座

**`ai-service`**（独立数据库 schema `ai_svc`）是 GopherForge 的企业级 AI Agent 基础设施微服务，统一整合**多模型加密治理与路由、配额与用量审计、pgvector Hybrid RAG 知识库、OpenAI 兼容外部网关**以及**内置 Worker 的 Agent Kernel 与 Studio**。

## 架构与数据流

```text
  控制台 (AI 助手 / 知识库 / Agent Studio)   外部 SDK (/v1/* · sk-gf-*)   im/ticket (X-Internal-Token)
                    │                                   │                             │
                    └───────────────────────────────────┼─────────────────────────────┘
                                                        ▼
              ┌────────────────────────────────────────────────────────────────────────┐
              │  ai-service (schema: ai_svc · 内嵌 Agent Worker，无独立 worker 容器)     │
              │  · 多模型路由器：AES-256-GCM 密钥存储 + SSRF 防护 + 故障转移/连通性探针  │
              │  · Hybrid RAG：pgvector HNSW (vector_dims=1536) + FTS GIN + 检索调试器  │
              │  · Agent Kernel：版本化定义 / 工具与 MCP / HITL 审批 / Session / Run    │
              │  · Studio：定时触发去重 (000095) + Eval 套件 (并发上限 4)               │
              │  · RunStreamHub：Redis 跨副本扇出，0 B/op 零分配增量推送                │
              └───────────────────────────────┬───────────────────────────────┬────────┘
                                              │                               │
                                     PostgreSQL (pgvector)               Redis Pub/Sub
                                     ai_svc.* + HNSW / GIN            RunStreamHub 跨副本同步
```

| 架构要点 | 实现方式 | 价值 |
|----------|----------|------|
| 进程内嵌 Worker | `agentcore` Worker 随 `ai-service` 同进程启动，**无独立 worker 容器** | 简化部署拓扑，运行请求统一以 `agent-run-<id>` 写入用量审计 |
| 零分配流式扇出 | `RunStreamHub`（支持 `NewRunStreamHubWithRedis` 跨副本广播） | 实时推送模型增量 token 与终态唤醒，压测 `0 B/op, 0 allocs/op`（见[性能基线与 SLO](/reference/benchmarks)） |
| 密钥安全隔离 | AES-256-GCM 密文与 nonce 分离落库 + 变更端点强制重填密钥 | 列表/详情恒定掩码 `********`，杜绝篡改 `base_url` 窃取上游密钥 |
| 严格租户边界 | 模型目录限平台管理员维护；Agent/KB/用量/配额按租户强隔离 | 平台租户专属 `ai:model:*` 前缀，普通租户仅通过 `/models/enabled` 读取可用模型 |

## 核心能力

### 1. AI 助手与安全沙箱预览

- **多模型对话与创作**：支持上下文多轮对话（`/api/v1/ai/chat`、`/conversations`）、工具调用清单（`/chat/tools`）、日志洞察（`/logs/insight`）、文案生成（`/compose`）与图像生成及持久化预览（`/image`、`/images/:id`）。
- **代码 / HTML / SVG 沙箱预览**：前端 `aiPreviewUtils.ts` 在渲染 AI 生成的 HTML/SVG 预览 iframe 时，强制注入严格 `<meta http-equiv="Content-Security-Policy" ...>` 策略并默认采用**点击运行（click-to-run）**机制，隔离不信任脚本与外链请求。

### 2. Hybrid RAG 知识库与检索调试器

- **数据集、多格式解析与 URL 自动同步**：按 `ai_kb_collections` 组织文档，支持直接录入、文件上传解析（PDF / DOCX / Markdown / TXT 切片入库 `ai_document_chunks`）与网页导入（`import-url`）及基于 **SHA-256 变更检测**的定时/手工增量同步（`/:id/sync`，内容未变跳过重复向量化）。
- **pgvector HNSW + FTS GIN 混合检索**：检索路径使用 PostgreSQL **pgvector HNSW 部分表达式索引** `((embedding::vector(1536)) vector_cosine_ops) WHERE vector_dims(embedding) = 1536` 搭配全文检索 **GIN 索引**执行混合召回（`/kb/search`），并提供可视化**检索调试器**（`/kb/debug-retrieval`）查看向量/全文分项得分与命中片段。
- **内部跨服务检索**：通过 `/api/v1/ai/internal/{kb/search,bot/complete}`（`AI_INTERNAL_TOKEN` 鉴权）向 `im-service` 等模块统一输出知识检索与机器人补全能力。

### 3. 模型治理、防密钥泄露与 OpenAI 兼容网关

- **平台独占权限与防窃密校验**：在 `identity` 权限体系中 `ai:model:` 前缀被列为平台独占权限，`/api/v1/ai/models*`（除 `/models/enabled`）叠加 `PlatformAdminMiddleware`；更新模型时若修改 `base_url` 或 `provider`，服务端强制要求显式提交新 `api_key`（`ErrAPIKeyRequiredOnEndpointChange`），阻止通过修改端点将库中明文密钥导向外部服务器；上游模型发现（`/models/discover`）与所有外部模型请求统一经 SSRF 防护 HTTP 客户端（`outbound.go`）发出。
- **配额、用量统计与外部 AI 网关**：支持按租户/模型统计调用成本与延迟（`ai_usage_logs`）、配额限额控制（`ai_quotas`），并通过标准 `/v1/*` 与 `/api/v1/ai/gateway/v1/*` 暴露 OpenAI 兼容网关（`models` / `chat/completions` / `embeddings` / `agents/:id/runs`），使用可吊销的租户 `sk-gf-*` API Key 鉴权。

### 4. Agent Kernel 与 Studio（版本化、工具、触发器与评测）

- **版本化定义与幂等 Run**：每个 Agent 定义以 `agent_key`（正则 `^[a-z][a-z0-9_-]{1,63}$`）标识，发布不可变版本（`agent_versions`：指令、模型、工具集、最大步数、超时）。创建运行支持 `Idempotency-Key`（同键同输入复用原 Run，同键异输入返回 `409`），完整持久化 `agent_runs`、`agent_steps`、`agent_tool_calls` 与 `agent_run_events`。
- **内置工具、自定义工具、MCP 与 HITL 审批**：统一注册内置工具（知识库、计算、图像等）、租户自定义 HTTP Webhook 工具（`/custom-tools`）及外部 MCP Server（`/mcp-servers` + `/sync`）；高风险工具自动暂停执行进入人工审批收件箱（`agent_tool_approvals`），待审批通过（`/approve`）或驳回（`/reject`）后继续状态机；支持多轮持久化 `agent_sessions`。
- **定时与 Webhook 触发器（迁移 `000095`）**：支持 Cron 定时触发与公开令牌 Webhook 触发（`POST /api/v1/ai/gateway/webhooks/triggers/:token`）。迁移 `000095_ai_schedule_occurrences.sql` 引入 `ai_agent_schedule_occurrences`，以 `UNIQUE (trigger_id, scheduled_at)` 按计划时刻精确去重，配合部分索引 `(next_attempt_at, id) WHERE run_id = 0` 实现失败可重试且多副本不重复触发。
- **事件驱动 Eval 评测套件**：`AgentStudioService` 执行批量回归评测时，直接订阅 `RunStreamHub` 零轮询即时接收 Run 终态事件（保留 `5s` 兜底安全定时），并通过信号量严格限制最大并发评测数为 **`4`**（`defaultMaxConcurrentEvalRuns = 4`，超限返回并发受限错误），单用例超时 `90s`。

```text
Agent Run 状态流：
queued ─► running ─► [高风险工具] ─► waiting_approval ─┬─► approve ─► running ─► completed
                                                      └─► reject  ─► rejected / failed
```

## 数据模型

| 数据表（`ai_svc` schema） | 用途 | 关键特性 |
|---------------------------|------|----------|
| `ai_models` / `ai_usage_logs` / `ai_quotas` / `ai_api_keys` | 模型目录、调用日志、配额与网关 Key | API Key 分离存储 AES-256-GCM 密文与 nonce；`sk-gf-*` Key 哈希存储 |
| `ai_conversations` / `ai_messages` / `ai_generated_images` | 助手会话、消息与生成图片 | 租户与用户隔离 |
| `ai_kb_collections` / `ai_documents` / `ai_document_chunks` | 知识库集合、文档与向量切片 | pgvector HNSW (`vector_dims=1536`) + FTS GIN 索引、URL SHA-256 增量同步 |
| `agent_definitions` / `agent_versions` / `agent_version_tools` | Agent Kernel 定义与不可变版本 | `agent_key` 唯一约束、版本冻结 |
| `agent_sessions` / `agent_runs` / `agent_steps` / `agent_tool_calls` / `agent_run_events` / `agent_tool_approvals` | 会话、运行轨迹与 HITL 审批 | 全事件持久化、SSE 增量与断线续传 |
| `ai_mcp_servers` / `ai_custom_tools` | MCP 服务与自定义 HTTP 工具 | 租户级工具扩展 |
| `ai_agent_triggers` / `ai_agent_schedule_occurrences` / `ai_agent_eval_suites` / `ai_agent_eval_runs` | 触发器、时刻去重表与评测套件 | `000095` `UNIQUE (trigger_id, scheduled_at)` 去重 + 失败重试 |

## 核心接口与 RBAC 权限

| 分组 | 代表端点 | 权限 / 鉴权 |
|------|----------|-------------|
| 助手与创作 | `POST /api/v1/ai/{chat,logs/insight,compose,image}` · `GET /api/v1/ai/{status,chat/tools,conversations,images/:id}` | 已登录用户（租户隔离） |
| 知识库 RAG | `/api/v1/ai/kb/{collections,documents}` · `POST /kb/documents/{upload,import-url,:id/reindex,:id/sync}` · `POST /kb/{search,debug-retrieval}` | 写操作需 `ai:kb:write` |
| 模型与网关 Key | `/api/v1/ai/models`（CRUD · `/discover` · `/batch` · `/:id/test`）· `GET /models/enabled` · `/api/v1/ai/api-keys` | `ai:model:{list,create,update,delete}`（`/models*` 另需平台管理员） |
| 用量与配额 | `GET /api/v1/ai/usage/{logs,stats/daily,stats/top-users,stats/summary}` · `/api/v1/ai/quotas` | `ai:usage:list` / `ai:quota:{list,update,delete}` |
| Agent Kernel & Studio | `/api/v1/ai/agent-kernel/{tools,agents,sessions,approvals,runs,triggers,eval-suites,eval-runs}` · `/mcp-servers` · `/custom-tools` | `ai:agent:{list,write,run,approve}`；SSE `/runs/:id/events` 另挂每分钟 30 次建连限流 |
| OpenAI 网关与内部接口 | `/v1/{models,chat/completions,embeddings,agents/:id/runs}` · `/api/v1/ai/gateway/webhooks/triggers/:token` · `/api/v1/ai/internal/{kb/search,bot/complete}` | `sk-gf-*` Key / Trigger Token / `X-Internal-Token` |

## 跨模块集成与 Agent 运行示例

- **IM 与工单共享 AI 底座**：[IM 实时消息](/modules/im)经 `AI_INTERNAL_TOKEN` 复用统一 Hybrid RAG 检索与机器人/质检补全；[工单](/modules/ticket)调用 AI 分流、时间线摘要与草拟回复。
- **OpenAI SDK 无缝接入**：在控制台生成租户级 `sk-gf-*` API Key 后，任何 OpenAI SDK 将 `baseURL` 指向 `/v1` 或 `/api/v1/ai/gateway/v1` 即可直调模型并受配额与用量审计管控。
- **幂等创建 Agent Run 与 SSE 订阅**：

```text
1. POST /api/v1/ai/agent-kernel/agents/:id/runs
   Header: Idempotency-Key: order-audit-2026-001
   Body:   { "input": "核查近 24 小时异常登录并汇总建议" }
   → 同键同输入返回原 Run；同键异输入返回 409 Conflict
2. GET  /api/v1/ai/agent-kernel/runs/:run_id/events (SSE · RunStreamHub 0 B/op 扇出)
   → 实时接收增量 delta、工具调用、waiting_approval（等待人工审批）与终态事件
```

## 配置与运维要点

| 环境变量 | 说明 |
|----------|------|
| `ENCRYPTION_KEY` | 模型 API Key 静态加密主密钥（AES-256-GCM 密文与 nonce 分离落库） |
| `AI_INTERNAL_TOKEN` | 内部跨服务接口 `/api/v1/ai/internal/*` 鉴权密钥，空值即 fail-closed 禁用 |
| `AI_PROVIDER` / `AI_BASE_URL` / `AI_API_KEY` | 平台默认模型供应商环境变量兜底（优先级低于控制台模型目录与 `system_settings`） |
| `AI_CHAT_MODEL` / `AI_EMBED_MODEL` / `AI_IMAGE_MODEL` | 默认对话、向量化（1536 维适配 HNSW 索引）与生图模型 |
| `AI_EMBED_PROVIDER` / `AI_EMBED_BASE_URL` / `AI_EMBED_API_KEY` | 可选独立 Embedding 供应商配置 |
| `REDIS_HOST` / `REDIS_PORT` | 配置后自动启用 `NewRunStreamHubWithRedis` 跨副本 SSE 与 Eval 终态事件扇出 |

::: tip 安全与边界
- 仓库不内置、不代管任何外部模型供应商凭据；隔离验收使用本地协议 fixture，真实模型需由平台管理员在控制台加密录入。
- 修改已有模型的 `base_url` 或 `provider` 必须同步提交新 `api_key`，避免将库中历史密钥发送至未经授权的上游端点。
:::
