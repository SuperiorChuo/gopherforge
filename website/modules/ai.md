---
title: "AI Agent 基座"
description: "GopherForge ai-service 架构指南：Model Fabric 多厂商协议与路由、Agent Kernel v4（上下文压缩/子 Agent/长期记忆/发布通道/OTel）、RAG v2 混合检索与异步入库、可视化 AI DAG 工作流画布及直连智能体对话体验。"
---

# AI Agent 基座

**`ai-service`**（独立数据库 schema `ai_svc`）是 GopherForge 的企业级 AI Agent 基础设施微服务，在 `v2.4.0`（Wave 1–4，迁移 `000102`）中全面升级为涵盖 **Model Fabric 多厂商模型网关、RAG v2 混合知识库、Agent Kernel v4 与官方 MCP SDK、独立 AI DAG 工作流引擎、A2A 互操作**以及**直连智能体对话与模板化 Studio** 的一体化平台。

## 架构与数据流

```text
  控制台 (直连 Agent 对话 / 知识库 / Studio & 工作流)   外部 SDK (/v1/* · A2A · sk-gf-*)   bpm/im/ticket/cc
                         │                                            │                          │
                         └────────────────────────────────────────────┼──────────────────────────┘
                                                                      ▼
          ┌────────────────────────────────────────────────────────────────────────────────────────┐
          │  ai-service (schema: ai_svc · 内嵌 Agent/KB/Workflow Worker，无独立 worker 容器)       │
          │  · Model Fabric：OpenAI Responses / Gemini / Anthropic Cache&Thinking + 权重/熔断路由  │
          │  · RAG v2：零 CGO 中文分词 search_tokens + 多维 HNSW (768/1024/1536) + 异步入库/OCR    │
          │  · Agent Kernel v4：并行只读工具 / HITL 写屏障 / JSON Schema 自愈 / 75% 上下文压缩     │
          │    + 长期记忆 / 子 Agent Run Tree / 官方 MCP Go SDK v1.9.1 / OTel GenAI / WorkNotifier │
          │  · Studio v2 & 工作流：场景模板 / stable·canary·draft 灰度 / Playground / AI DAG 画布   │
          │  · RunStreamHub：Redis 跨副本扇出，0 B/op 零分配增量推送                               │
          └────────────────────────────────────┬──────────────────────────────────┬────────────────┘
                                               │                                  │
                                     PostgreSQL (pgvector)                  Redis Pub/Sub
                                     ai_svc.* + HNSW / GIN            RunStreamHub / WorkNotifier
```

| 架构要点 | 实现方式 | 价值 |
|----------|----------|------|
| 进程内嵌 Worker | `agentcore`、知识库入库与工作流执行均随 `ai-service` 同进程运行，配合 `WorkNotifier` 低延迟唤醒 | 保持精简部署拓扑，免维护独立 worker 集群，运行成本按 `agent-run-<id>` 全量审计 |
| 零分配流式扇出 | `RunStreamHub`（支持 `NewRunStreamHubWithRedis` 跨副本广播） | 实时推送模型思考流、文本增量与终态唤醒，压测 `0 B/op, 0 allocs/op`（见[性能基线与 SLO](/reference/benchmarks)） |
| 密钥与安全隔离 | AES-256-GCM 密文与 nonce 分离落库 + 变更端点强制重填密钥 + Webhook 脱敏 + Agent Owner 隔离 | 列表/详情恒定掩码 `********`，封堵篡改 `base_url` 窃密与跨用户越权风险 |
| 严格租户边界 | 模型目录限平台管理员维护；Agent/KB/工作流/记忆/配额按 `tenant_id` 与作用域强隔离 | 平台租户专属 `ai:model:*` 前缀，普通租户仅通过 `/models/enabled` 读取可用模型 |

## 核心能力

### 1. Model Fabric 多厂商协议、路由与多协议网关

- **全协议模型适配与流式推理**：原生支持 OpenAI Chat Completions、**OpenAI Responses API**、**Gemini 原生协议**以及 **Anthropic Prompt Cache 与 Extended Thinking**，统一输出流式 `ToolCallDelta` 与思考链（Reasoning）。
- **权重/延迟多活路由与安全治理**：内置按权重、延迟与健康状态的熔断重试路由，并将 `bpm` / `im` / `cc` 推理调用收敛至统一底座；`ai:model:` 前缀限平台管理员专属，更新 `base_url` 或 `provider` 强制重填 `api_key`（`ErrAPIKeyRequiredOnEndpointChange`），上游发现（`/models/discover`）与全部外发调用统一经 SSRF 防护客户端执行。
- **多协议外部 AI 网关与多维配额**：在 `/v1/*` 与 `/api/v1/ai/gateway/v1/*` 同时暴露 `models`、`chat/completions`、`responses`、`messages`、`embeddings`、`rerank`、`agents/:id/runs` 与 A2A 端点，使用可吊销的租户 `sk-gf-*` API Key 鉴权并受多维配额（`ai_quotas`）与用量审计（`ai_usage_logs`）管控。

### 2. Agent Kernel v4 与官方 MCP Go SDK

- **并行工具执行与写操作 HITL 屏障**：只读工具支持同轮并行批执行，写操作工具强制进入 `waiting_approval` 人工审批屏障（`agent_tool_approvals`），期间以 `paused_ms` 精确扣除等待耗时避免误超时；支持配置 `AGENT_FORBID_SELF_APPROVAL=true` 禁止自审批。
- **递归 JSON Schema 校验与参数自愈**：工具调用参数经递归 JSON Schema 严格校验，格式偏差或可恢复错误自动生成结构化观测回传模型触发下一轮自愈重试。
- **上下文引擎与持久化长期记忆**：内置 CJK 感知 Token 估算，当上下文达到窗口 **75%** 自动触发摘要压缩（保留近期尾消息）；新增 `agent_memories` 表与内置记忆工具，按 `user` / `agent` / `tenant` 作用域持久化跨会话长期记忆。
- **可恢复子 Agent Run Tree 与 OTel 观测**：支持通过 `delegate_agent` 与 `handoff_agent` 编排多层子 Agent（嵌套深度上限 3），状态完整落库可恢复；内置 OpenTelemetry GenAI 语义规范链路追踪与 `Idempotency-Key` 防重复扣费。
- **官方 MCP Go SDK（v1.9.1）**：全面升级外部 MCP Server 接入，完整支持 Streamable HTTP / SSE 传输、OAuth2 鉴权、工具同步（`/sync`）以及 **Resources**（`/resources`、`/resources/read`）与 **Prompts**（`/prompts`、`/prompts/get`）。

```text
Agent Run 状态流：
queued ─► running ─► [只读工具并行 / 子 Agent 委派] ─► [写工具 HITL 屏障] ─► waiting_approval ─┬─► approve ─► running ─► completed
                                                                                                └─► reject  ─► rejected / failed
```

### 3. RAG v2 混合检索与异步入库引擎

- **零 CGO 中文分词与多维 HNSW 索引**：迁移 `000102` 为 `ai_document_chunks` 新增 `search_tokens` 列及 GIN 索引实现零 CGO 中文精确分词检索，并同时构建 **768 / 1024 / 1536 维** pgvector HNSW 部分表达式索引，兼容多厂商 Embedding 维度。
- **Markdown/标题感知分块与 Contextual Retrieval**：分块器保留 `heading_path` 标题层级与 `context_prefix` 上下文前缀，支持结合可选外置 Reranker（`AI_RERANK_URL`）精排，同时对检索片段实施不可信内容隔离与统一 `[Doc#...]` 引用编号。
- **Chunk 级 Diff 增量入库与跨模型迁移**：通过 `content_hash` 比对仅对变更分块重新向量化，复用的分块零额外开销；新增持久化异步任务队列 `ai_kb_ingest_jobs`（支持租约恢复、失败重试与 `/kb/migrate-embeddings` 跨模型平滑迁移），支持接入外置文档解析 Sidecar（`AI_DOC_PARSER_URL`）并以多模态 Vision OCR 兜底扫描件。
- **多跳 Agentic RAG 与检索评测**：提供 `/kb/agentic-search` 多跳主动检索、可视化检索调试器（`/kb/debug-retrieval`）及 `/kb/eval` 检索召回质量评测。

### 4. 可视化 AI 工作流、Studio v2、A2A 与简化对话体验

- **独立 AI DAG 工作流画布**：新增 `ai_workflows` 与 `ai_workflow_runs`（单图最多 64 节点 / 50 步执行 / 3 层子流程），原生编排 `start`、`agent`、`tool`、`condition`、`hitl`（人工挂起与 `/resume` 恢复）、`subflow` 与 `end` 节点，前端基于 `GraphCanvas` 提供拖拽式可视化画布与运行轨迹回放。
- **AI 助手直连智能体对话与创作**：AI 助手支持在对话页直接切换并调用已发布专属智能体（Dedicated Agent Mode），新增深度思考流折叠展示、消息赞踩反馈（`ai_message_feedbacks`）、编辑消息重发（`/edit`）、重新生成（`/regenerate`）与附件上传；HTML/SVG/JS 沙箱预览（`aiPreviewUtils.ts`）强制注入严格 CSP 并默认采用**点击运行（click-to-run）**机制。
- **Agent Studio v2 模板与发布治理**：
  - **场景模板一步发布**：内置知识库问答、运维巡检、分析汇报与空白模板，支持自动生成 `agent_key` 并一步创建发布首个可用版本，列表点击「去对话」即刻试用；
  - **灰度发布通道与版本 Diff**：通过 `agent_release_channels` 管理 `stable` / `canary`（按权重灰度）/ `draft` 通道，支持结构化版本对比（`/versions/diff`）与无副作用 Prompt Playground（`/playground`）；
  - **5 位 Cron/事件触发器与 Eval v2**：在 `000095` 计划时刻去重表基础上扩展 5 位 Cron 表达式与业务事件分发触发（`/triggers/dispatch-event`）；评测套件支持 **Dry-Run 写工具拦截**、**LLM-as-Judge** 自动评分及两次评测运行对比（`/eval-runs/compare`），延续 `RunStreamHub` 事件驱动与最大并发 `4` 门控；
  - **A2A 互操作**：暴露标准 Agent Card（`/a2a/agents/:id/agent-card.json`）与 JSON-RPC 2.0 端点（`/v1/a2a/agents/:id`）。

## 数据模型

| 数据表（`ai_svc` schema） | 用途 | 关键特性 |
|---------------------------|------|----------|
| `ai_models` / `ai_usage_logs` / `ai_quotas` / `ai_api_keys` | 模型目录、调用日志、配额与网关 Key | AES-256-GCM 密文/nonce 分离存储；`sk-gf-*` Key 哈希存储 |
| `ai_conversations` / `ai_messages` / `ai_message_feedbacks` / `ai_generated_images` | 助手会话、消息、赞踩反馈与生成图片 | `000102` 新增 `ai_message_feedbacks`（`message_id + user_id` 唯一） |
| `ai_kb_collections` / `ai_documents` / `ai_document_chunks` / `ai_kb_ingest_jobs` | 知识库集合、文档、切片与异步入库队列 | `000102` 新增 `search_tokens` GIN、768/1024/1536 多维 HNSW、`content_hash` Chunk Diff 与可恢复迁移队列 |
| `agent_definitions` / `agent_versions` / `agent_version_tools` / `agent_release_channels` | Agent 定义、不可变版本与发布通道 | `agent_key` 唯一约束、`stable/canary/draft` 灰度分流（`000102`） |
| `agent_sessions` / `agent_runs` / `agent_steps` / `agent_tool_calls` / `agent_run_events` / `agent_tool_approvals` / `agent_memories` | 运行轨迹、HITL 审批与持久化长期记忆 | `paused_ms` 精确计时、子 Agent Run Tree、分域长期记忆（`000102`） |
| `ai_workflows` / `ai_workflow_runs` | 独立 AI DAG 工作流定义与运行记录 | 节点轨迹持久化、HITL 挂起恢复与子流程嵌套（`000102`） |
| `ai_mcp_servers` / `ai_custom_tools` | MCP 服务与自定义 HTTP 工具 | 官方 MCP SDK（Tools / Resources / Prompts / OAuth2） |
| `ai_agent_triggers` / `ai_agent_schedule_occurrences` / `ai_agent_eval_suites` / `ai_agent_eval_runs` | 触发器、时刻去重与评测回归 | `000095` 去重重试 + `000102` 5 位 Cron/事件源、Dry-Run 与 LLM-as-Judge |

## 核心接口与 RBAC 权限

| 分组 | 代表端点 | 权限 / 鉴权 |
|------|----------|-------------|
| 助手与直连对话 | `POST /api/v1/ai/{chat,logs/insight,compose,image}` · `/conversations/:id/messages/:msg_id/{feedback,edit}` · `/conversations/:id/regenerate` · `GET /images/:id` | 已登录用户（租户隔离） |
| RAG v2 知识库 | `/api/v1/ai/kb/{collections,documents}` · `/kb/documents/{upload,import-url,:id/reindex,:id/sync}` · `/kb/{search,agentic-search,debug-retrieval,eval,ingest-jobs,migrate-embeddings}` | 写操作与迁移/评测需 `ai:kb:write` |
| 模型与网关 Key | `/api/v1/ai/models`（CRUD · `/discover` · `/batch` · `/:id/test`）· `GET /models/enabled` · `/api/v1/ai/api-keys` | `ai:model:{list,create,update,delete}`（`/models*` 另需平台管理员） |
| 用量与配额 | `GET /api/v1/ai/usage/{logs,stats/daily,stats/top-users,stats/summary}` · `/api/v1/ai/quotas` | `ai:usage:list` / `ai:quota:{list,update,delete}` |
| Agent Kernel & Studio v2 | `/api/v1/ai/agent-kernel/{tools,agents,agents/:id/versions/diff,agents/:id/channels,playground,sessions,approvals,runs,memories,triggers,triggers/dispatch-event,eval-suites,eval-runs,eval-runs/compare}` · `/mcp-servers/:id/{sync,resources,prompts}` · `/custom-tools` · `/a2a/agents/:id/agent-card.json` | `ai:agent:{list,write,run,approve}`；SSE `/runs/:id/events` 限每分钟 30 次建连 |
| AI DAG 工作流 | `/api/v1/ai/workflows`（CRUD · `/:id/runs`）· `/api/v1/ai/workflow-runs`（列表/详情/`/:run_id/resume`/`/:run_id/cancel`） | `ai:agent:{list,write,run,approve}` |
| 多协议网关与内部接口 | `/v1/{models,chat/completions,responses,messages,embeddings,rerank,agents/:id/runs,a2a/agents/:id}` · `/api/v1/ai/gateway/webhooks/triggers/:token` · `/api/v1/ai/internal/{kb/search,bot/complete}` | `sk-gf-*` Key / Trigger Token / `X-Internal-Token` |

## 跨模块集成与 Agent 运行示例

- **跨模块统一 AI 底座**：[IM 实时消息](/modules/im)、[呼叫中心](/modules/cc)实时语音副驾驶与 AI 语音机器人、[工单](/modules/ticket)智能定级摘要及[审批中心](/modules/bpm)AI 预审节点均复用 `ai-service` 的 Model Fabric、Hybrid RAG 与 Agent Kernel。
- **多协议外部 SDK 直连**：生成租户级 `sk-gf-*` API Key 后，可直接对接 OpenAI SDK（`/v1/chat/completions`、`/v1/responses`）、Anthropic SDK（`/v1/messages`）、Rerank 客户端（`/v1/rerank`）及 A2A Agent 客户端。
- **幂等创建 Agent Run 与 SSE 订阅**：

```text
1. POST /api/v1/ai/agent-kernel/agents/:id/runs
   Header: Idempotency-Key: order-audit-2026-001
   Body:   { "input": "核查近 24 小时异常登录并汇总建议" }
   → 自动按发布通道路由（stable/canary）；同键同输入返回原 Run，同键异输入返回 409 Conflict
2. GET  /api/v1/ai/agent-kernel/runs/:run_id/events (SSE · RunStreamHub 0 B/op 扇出)
   → 实时接收思考流/增量 delta、并行工具调用、子 Agent 进度、waiting_approval 与终态事件
```

## 配置与运维要点

| 环境变量 | 说明 |
|----------|------|
| `ENCRYPTION_KEY` | 模型 API Key 静态加密主密钥（AES-256-GCM 密文与 nonce 分离落库） |
| `AI_INTERNAL_TOKEN` | 内部跨服务接口 `/api/v1/ai/internal/*` 鉴权密钥，空值即 fail-closed 禁用 |
| `AI_PROVIDER` / `AI_BASE_URL` / `AI_API_KEY` | 平台默认模型供应商环境变量兜底（优先级低于控制台模型目录与 `system_settings`） |
| `AI_CHAT_MODEL` / `AI_EMBED_MODEL` / `AI_IMAGE_MODEL` | 默认对话、向量化（支持 768/1024/1536 维 HNSW 索引）与生图模型 |
| `AI_RERANK_URL` / `AI_RERANK_API_KEY` / `AI_RERANK_MODEL` | 可选外置重排服务配置，用于 RAG v2 混合检索二次精排与 `/v1/rerank` |
| `AI_DOC_PARSER_URL` / `AI_DOC_PARSER_TOKEN` | 可选外置文档解析 Sidecar（不可达或扫描件时自动回退本地解析与 Vision OCR） |
| `AGENT_FORBID_SELF_APPROVAL` / `AI_WEBHOOK_REQUIRE_SIGNATURE` | 安全策略开关：禁止提交者自审批 HITL 写工具；强制校验触发器 Webhook HMAC 签名 |
| `REDIS_HOST` / `REDIS_PORT` | 配置后自动启用 `NewRunStreamHubWithRedis` 跨副本 SSE、Eval 终态扇出与 `WorkNotifier` 唤醒 |

::: tip 安全与边界
- 仓库不内置、不代管任何外部模型供应商凭据；隔离验收使用本地协议 fixture，真实模型需由平台管理员在控制台加密录入。
- 修改已有模型的 `base_url` 或 `provider` 必须同步提交新 `api_key`，避免将库中历史密钥发送至未经授权的上游端点。
:::
