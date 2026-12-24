# Changelog

本项目提交信息为全中文 Conventional 风格；版本号遵循 [SemVer](https://semver.org/lang/zh-CN/)。
自 `1.0.0` 起进入 SemVer `1.x`：核心平台底座与公开稳定接口保持向后兼容，数据库迁移遵循 forward-only 原则；`Experimental` / `Mock only` 业务域的成熟度边界见项目 README 与文档站。

版本段记录对应源码的变更，不证明镜像、Release 或 Pages 已发布；实际发行状态以对应发布记录为准。

## [Unreleased]

## [2.5.0] - 2026-12-24

### 新增

- **企业级 Kubernetes Helm 部署包、cert-manager 双向 mTLS 与全栈多副本高可用解锁（`platform/deploy/helm/go-admin-kit/`）**：新增支持 `allinone`（六核合一高密度 2+ 副本 HA）与 `microservices`（12 独立微服务全量 2+ 副本 HA）双模拓扑的官方 Helm Chart、内部 gRPC `cert-manager` CA 与工作负载双向 mTLS 自动签发/续期清单（`templates/grpc-mtls.yaml`）及 `values-prod.yaml` 生产加固配置；为 `cc-service` 新增基于 Redis Pub/Sub 的跨副本 WebSocket 坐席弹屏广播（防回环重发）与跨副本单次票据防重放，并为 `monitor`、`audit`、`cc`、`ticket`、`bpm` 后台周期任务全面接入 `leader.RunSingleton`（PostgreSQL 会话级咨询锁 / Redis 选主），解锁 Swarm 与 Helm 下全部 12 个微服务的双副本零停机滚动与 PDB/HPA 扩缩；同步在 Docker Compose、Swarm 与 Helm Traefik 网关补齐边缘内部接口（`/api/v1/*/internal/*`）`noop@internal` 阻断规则。

### 安全与修复

- **内部 gRPC 双向 mTLS 热轮转、零信任鉴权与 7/7 全域多租户 RLS `strict` 收口**：`tlsutil`/`grpcx` 补齐客户端双向证书呈递（`GetClientCertificate`）与服务端/客户端基于文件 `mtime` 的 X.509 + CA 证书零停机热重载（`GetConfigForClient`），配合 `GRPC_INTERNAL_TOKEN` 恒定时间元数据鉴权拦截器、`GRPC_AUTH_REQUIRED` 缺失即拒绝启动及生产环境默认关闭 gRPC Server Reflection 实现东西向双重零信任防护；全面收口 `core` 核心六服务（`auth`、`identity`、`system`、`audit`、`file`、`monitor`）及 `shared` 公共组件在未登录鉴权链路（密码/TOTP/通行密钥/SSO/OAuth2/OIDC 含 `tenant_id=0` 全局客户端/PAT/邀请注册/找回密码）、平台管理员跨租户代管（`X-Act-Tenant-ID`）与后台定时任务中的 `dbscope` 显式作用域绑定，将 `core`、`ticket`、`bpm`、`notify`、`cc`、`im`、`ai` **全部 7/7 数据库运行域**升级为默认 `GAK_DB_SCOPE=strict`（PostgreSQL `FORCE ROW LEVEL SECURITY` DefaultDeny）；修复 `ai-service` 内置健康探测与审批工具的默认服务域名与端口，并修正 `docs/deploy-k8s.md` 配置示例。
- **前端可视化画布渲染稳定与供应链镜像安全基线加固**：修复 `GraphCanvas` 与 AI 工作流画布在 `@xyflow/react` v13 下父状态重渲染时因缺少 `initialWidth`/`initialHeight` 导致节点滞留 `visibility: hidden` 的问题；前端运行时镜像升级至 `nginx:1.31-alpine` 并为全部 Alpine 运行镜像增加 `apk upgrade --no-cache`，同步收敛前端与文档站 `npm audit` 至 0 漏洞，并消除 Swarm 滚动收敛后 `UpdateStatus` 异步落盘竞态。

## [2.4.0] - 2026-12-18

### 新增

- **呼叫中心全面架构升级（FreeSWITCH Phase 0–4，迁移 `000098`–`000101`、`000103`）**：
  - **控制面与通话质量加固（迁移 `000098`）**：升级全事件 JSON ESL 与异步 `BgAPI` 控制通道，引入 `Core-UUID` 重启对账与全量无状态 `mod_xml_curl` 动态配置；新增逐通话 MOS、抖动、丢包与 PDD 质量指标采集、中继通话质量报表与低 MOS 告警；统一双声道录音并支持隐私暂停/恢复、MinIO/S3 异步合规归档与 HTTP `Range` 拖动播放；新增临时 `coturn` TURN 凭据签发并接入 WebPhone。
  - **实时 AI 语音流与副驾驶（迁移 `000099`）**：接入 `mod_audio_stream` 签名实时音频流及隐私暂停联动；落地 `voicegw` 实时语音网关（实时分轨/VAD 与三家可插拔流式 ASR）、坐席实时 AI 语音副驾驶与知识库话术推荐、实时合规与情绪告警流（含组长监控视图），以及亚秒级流式 AMD 人声/语音信箱识别。
  - **自研分布式 ACD 与预测式外呼（迁移 `000100`）**：新增基于 Go + Redis 分布式队列与选主的 ACD 路由引擎，打通电话与 IM 全渠道统一坐席并发门控；支持技能矩阵、VIP 优先、熟客路由、溢出策略与实时 SLA 看板；上线预览/渐进/预测三模式外呼（含 3% 放弃率红线自动降速）及加权 LRU 外显号码池治理。
  - **AI 语音机器人与无缝转人工（迁移 `000101`）**：新增 FreeSWITCH 播报、打断与转人工执行原语及拨号计划；AI 语音机器人接入 Agent Kernel 流式工具调用与分句流式 TTS，实现 `<50ms` 客户打断抢占；提供机器人管理、会话工具调用日志、在线模拟器及工作台交接卡片，转人工时自动生成对话摘要并创建工单，携完整上下文转入 ACD 人工工作台。
  - **SBC 边缘、无状态多节点媒体集群与多租户 SIP 域（迁移 `000103`）**：落地 Kamailio 5.8 SBC（防扫号、拓扑隐藏、`dispatcher` 健康探测与故障转移）及 `rtpengine` 媒体锚定与 WebRTC/SIP 互通；补齐多节点无状态集群编排、节点排空控制与演练脚本、多节点 ESL 连接池，并支持租户独立 SIP 域隔离与并发配额限流。
- **AI Agent 基座全面升级（Wave 1–4，迁移 `000102`）**：
  - **Model Fabric 多厂商协议与路由**：新增 OpenAI Responses、Gemini 原生与 Anthropic Prompt Cache / Extended Thinking 协议适配，支持流式 `ToolCallDelta` 与深度思考输出；强化熔断重试与权重/延迟多活路由，扩展外部 AI 网关 `/v1/{responses,messages,rerank}`，收敛 BPM/IM 推理链路与多维配额治理。
  - **Agent Kernel v4 与官方 MCP SDK**：支持只读工具并行批执行与写工具 HITL 审批屏障、递归 JSON Schema 校验与参数自愈重试、75% 窗口自动上下文压缩（上下文引擎）、`user`/`agent`/`tenant` 分域持久化长期记忆与记忆工具、可恢复子 Agent Run Tree（`delegate_agent` / `handoff_agent`）、发布通道（`stable`/`canary`/`draft` 灰度路由）、官方 MCP Go SDK（Streamable HTTP / SSE / OAuth2 / Resources / Prompts）、OpenTelemetry GenAI 语义链路追踪与 `WorkNotifier` 低延迟唤醒。
  - **RAG v2 混合检索与异步入库**：新增零 CGO 中文分词 `search_tokens` + GIN 索引、多维度 pgvector HNSW 索引（768 / 1024 / 1536 维）、Markdown/标题感知分块与 Contextual Retrieval；支持 Chunk 级 Diff 增量更新、可恢复异步入库与跨模型向量迁移队列（`ai_kb_ingest_jobs`）、外置文档解析 Sidecar + Vision OCR 兜底、RAG 不可信内容隔离与统一引用编号，以及多跳 Agentic RAG 与检索评测。
  - **可视化工作流画布与直连 Agent 对话/模板体验**：新增独立 AI DAG 工作流引擎（`ai_workflows` / `ai_workflow_runs`，支持 Agent / 工具 / 条件 / 人工审批 / 子流程节点）与前端可视化画布；AI 助手新增深度思考流、赞踩反馈、编辑重发、附件上传与直连已发布智能体切换对话；Agent Studio 新增场景模板一步创建并发布首版、结构化版本 Diff、无副作用 Prompt Playground、5 位 Cron 与事件触发器、Dry-Run 写工具拦截与 LLM-as-Judge 评测对比，以及 A2A Agent Card 与 JSON-RPC 2.0 端点。
- **IM 百万级实时底座与全端 SDK（迁移 `000104`）**：
  - **协议 v2、无状态高可用与三档扩展架构**：升级 WebSocket Protocol v2 信封与断线 `sync(after_seq)` 零丢消息补偿，新增基于 Redis 的一次性票据防重放、跨副本在线计数与单实例选主；支持 `embedded`（S/M 档内置 WS）、`centrifugo`（L 档百万级边缘接入）与 `hybrid`（双写零停机平滑切流）三档传输，以及 `IM_WRITE_MODE=jetstream`（Redis Lua 原子 `seq` + NATS JetStream R3 + 热缓存防重连风暴 + 独立 `imsink` 异步批量落库与 OpenSearch/ClickHouse 同步）；同步补齐三档部署编排、多租户配额、大租户 Cell 路由目录、主管 1s 合帧指标以及 Prometheus `im_realtime_slo` 告警与 Grafana 看板。
  - **企业富消息、全渠道与离线推送**：新增引用回复、消息编辑、表情回应、`@`提及、消息送达游标（`agent_last_delivered_seq` / `visitor_last_delivered_seq`）、WebRTC 语音/视频通话升级信令、全渠道 Webhook（企微/公众号/钉钉/飞书/通用回调）及离线推送设备管理表 `im_push_devices`（APNs / FCM / Harmony / Webhook）。
  - **全端 IM SDK Monorepo**：新建六端统一 SDK（Core / React / Widget / 小程序 / iOS Swift / Android Kotlin），共享 Protocol v2、幂等发件箱与双传输透明切换，坐席工作台与访客组件全面接入统一 SDK。
- **OpenAPI 3.1 规范扩展与双语文档完善**：
  - 全平台聚合 OpenAPI 3.1 规范扩展至 **697 条路径 / 864 个端点 / 13 个分组 / 1,452 个组件 Schema**（100% 强类型响应与请求体、零悬空引用），同步更新前端类型定义（`schema.d.ts`）与静态演示模拟器。
  - 全面补齐中英文开发指南、核心模块文档与生产运维参考，新增基准压测与实测 SLO 基线文档。

### 优化与修复

- **平台租户隔离收口与底座安全加固**：全服务严格收口 `dbscope` 租户隔离（无租户查询默认拒绝并显式化跨租户后台任务入口）与受限运行账号边界；AI 与系统配置完成防密钥外泄、Webhook 凭证脱敏、网关白名单校验、Agent Owner 隔离、幂等键冲突防护与评测/索引重建原子化加固。
- **高可用灾备实战验证与性能基准建设**：修复发布标签快照校验并完成 PostgreSQL 全量恢复、物理备库提升、Redis Sentinel 故障切换与 PITR 时间点恢复四项隔离演练；补齐 8 组热点微基准与 HTTP/k6 压测套件，输出关键接口实测 SLO 基线。
- **前端构建性能、认证恢复与交互细节修复**：生产构建启用 React Compiler 优化界面渲染性能；恢复跨标签页令牌刷新锁并优化首次强制改密首屏优先加载，收窄登录提交交互以兼容通行密钥登录；统一英文监控菜单标题，适配 IM WebSocket Protocol v2 连接鉴权参数，并补齐工单、审批与呼叫中心分页及审计回归校验。

## [2.3.0] - 2026-12-16

### 新增

- **高可用灾备、多节点 Swarm 与受限运行账号隔离（迁移 `000093`–`000097`）**：
  - **PostgreSQL 物理备库、PITR 与隔离演练**：新增 PostgreSQL 异机物理备库初始化、WAL 重放检查与受控提升工具，支持独立部署时间点恢复（PITR），应用、迁移器与运行账号授权统一指定数据库写入端；新增容器资源采样、监控组件 CPU 配额与恢复原配额工具；PostgreSQL 全量恢复演练严格核对主库与呼叫中心归档且 SQL 失败即停止。
  - **异地加密备份拉取与多介质隔离恢复**：新增覆盖 PostgreSQL 备份、本地上传文件、MinIO 对象与 NATS JetStream 快照的异地加密拉取、归档校验与隔离恢复工具，远端清理时保留接收端历史副本。
  - **Redis Sentinel 与 Swarm 双栈多节点运维**：Redis 支持可选 Sentinel 与受限发现账号；新增隔离故障演练以及 Swarm 双栈多节点渲染、发布前检查、真实入口与路由校验、自动回滚/更新停滞识别、发布后验收及按完整发布包回退工具（单机更新脚本拒绝覆盖已标记的多节点发布，默认单机拓扑不变）；新增双模 Swarm 与呼叫中心监控组合配置。
  - **核心服务就绪/存活探针分离与按模块选主**：核心服务与 `allinone-core` 拆分启动就绪（readiness）与存活（liveness）探针，后台任务按模块独立选主并逐副本滚动替换；审计写入与 JetStream 消费回执同事务提交（`000094`），AI 定时任务按计划时刻去重且失败可重试（`000095`），操作日志补齐事件 ID 去重。
  - **7 组受限数据库账号与租户隔离收口**：Swarm 支持启用 7 组受限数据库运行账号，新增 `dbscope`/`dbschema` 租户隔离能力（工单与审批默认拒绝无租户查询，其余域保留兼容后台路径）；增量迁移 `000096`、`000097` 统一运行时表结构并补齐历史库的知识库同步、告警确认、静默窗口、配置快照及审计链字段。
- **OpenAPI 3.1 100% 强类型化与内置 API 文档菜单**：
  - 补齐 11 个非监控业务域强类型 DTO Schema 与全量路由鉴权标记，全平台聚合 OpenAPI 3.1 规范达 **615 条路径 / 767 个端点 / 13 个分组 / 1,251 个组件 Schema**（0 悬空引用、100% 强类型 200 响应、0 未类型化请求体），全量重生成前端 `microservices/web/src/api/generated/schema.d.ts`。
  - 平台菜单内置交互式 `/system/api-docs` 入口，支持在线浏览与调试聚合 OpenAPI 3.1 契约。
- **OpenTelemetry 全链路追踪**：
  - 为 `allinone-core` 接入链路追踪中间件，统一全平台 OTel 采样配置并贯通 W3C `traceparent` 跨服务上下文透传。
- **静态 Demo 按域模块化与全路由自动巡检**：
  - 按业务域模块化拆分前端静态 Demo 模拟器，完整覆盖 **648 个后端端点**；新增覆盖 **114 条前后端路由** 的全量 Playwright 自动化巡检用例集。
- **`⌘K` 权限门控实体检索、全渠道闭环与双语品牌文档焕新**：
  - 桌面端 `⌘K` 命令面板升级支持 **7 类权限门控静默实体检索**（无权限域静默跳过，消除非管理员 403 刷屏）。
  - 补齐通知中心实时分类双向同步、呼叫中心↔工单↔IM 全渠道闭环，并将 IM 知识检索统一收口至 AI 内部接口。
  - 统一中英文 README、Wiki 与 VitePress 文档站品牌横幅与导航；重排中文 README，新增桌面/手机封面、管理台与网关拓扑预览、深浅色系统架构图并将 10 张界面截图收进可展开图集；文档站首页新增按服务查文档入口，阅读页全面适配移动端与深色模式，补齐高可用运维、认证安全、通知与工单等中英文文档。

### 优化与性能

- **后端热点路径异步解耦、索引恢复与 SQL 下推**：
  - BPM 外部 Webhook 与 AI 预审节点异步解耦，避免外部慢调用阻塞主事务；AI RAG 恢复 pgvector HNSW 向量索引与全文检索 GIN 索引；CC 呼叫中心报表改为有界流式查询并约束最大查询时间窗。
  - Ticket / Notify / BPM 补齐热点复合索引、SLA 预取与统计 SQL `GROUP BY` 下推；站内信与外发任务原子提交（重复请求仅补缺失渠道）；工单按可升级条件选取逾期记录并在锁内复检，避免跨租户工单阻塞升级。
  - IM 会话查询改用 PostgreSQL `DISTINCT ON` 消除 SLA 截断，异步 AI 机器人与自动质检引入信号量并发限流；AI Agent Eval 改用订阅 `RunStreamHub` 替代轮询。
  - 共享底座限制 GORM `PrepareStmt` 缓存上限（256 条 / 15m TTL），`runtimeconfig` 复用单 Redis Pub/Sub 连接，消除长连接与内存慢泄漏。
- **前端首屏减重、英文词包按路由分包与视觉工艺打磨**：
  - 桌面端主壳首屏减重并将 `@xyflow/react` 拓扑画布等重型依赖切换为按需懒加载。
  - 将全量英文词包拆分为 **9 个路由按需分包**（`en/core` 首包体积下降 **85.5%**，中文界面保持 **0 kB** 额外加载开销）。
  - 全面提升 WCAG 2.1 AA 对比度、优化移动端触控热区与无障碍语义、落地 WebGL2 `<GlassLens>` GPU 工艺，并修复呼叫中心重复弹屏联动。
  - 全仓清零 `oxlint` 告警（**0 error / 0 warning**，清理历史豁免）；IM、网关治理与呼叫计费页面统一接入 `useUserNameMap()`，消除裸数字用户 ID 展示。
- **发版流水线、Swarm 零停机与可观测告警修复**：
  - Release 工作流 Go 门禁升级为 **4 分片并行执行**，统一各 Dockerfile 构建代理参数，为 `migrator` 增加 PostgreSQL 咨询锁防止并发迁移冲突；单机热更新核对源码摘要、镜像与网关版本并在发布前自动运行前端单元与登录回归测试。
  - 加固 Swarm 零停机滚动发布与 Prometheus/Grafana 告警规则及大盘指标修复（按任务采集、检查副本数与 ESL 指标缺失），补齐监控库启动 DDL 适配。

### 安全与修复

- **权限边界、密钥隔离与认证/通信安全加固**：
  - 补齐平台级权限隔离前缀；封堵 AI 模型 API Key 外泄与探测/同步 SSRF 漏洞；修复 IM 匿名附件 XSS、文件服务跨租户孤儿文件误删与 BPM 流程定义 RBAC 缺失；收口 Jaeger 匿名访问暴露；修复 Auth v2 PAT 个人访问令牌 3 处边界绕过。
  - 加固 IM WebSocket 鉴权与心跳保活、企业 SSO `email_verified`/OIDC 声明校验、OTP Redis Lua 原子校验、OAuth2 租户边界与共享 HTTP Transport 复用；强化 AI 预览工作台沙箱 CSP；为审计日志防篡改哈希链补齐并发锁。
- **呼叫计费、登录恢复、缓存泄漏、运维脚本与国际化修复**：
  - 修复两通外呼间的并发额度误释放，实现话单与结算任务原子入库、失败重试并按通话 ID 去重（迁移 `000093`）。
  - 修复桌面端与移动端登录恢复重试（慢菜单不再阻塞已获授权页面），首次改密与个人中心密码策略改为严格按 **8–128 个 UTF-8 字节**及英文大小写、数字校验。
  - 停写无界全局 `online_users` Redis ZSet 并为在线会话增加滑动 TTL；修复 WebSocket 与多标签栏状态竞态及 Redis Sentinel 错误文案 `staticcheck` 告警。
  - 修复 `pg-backup.sh` 失败时覆写既有备份的问题，加固 `rollback.sh`、`restore-drill.sh` 并适配 Auth v2 冒烟测试。
  - 修复 Demo 模式 5 处运行时崩溃、14 处子路径部署链接与移动端 PWA Service Worker；全站清扫 **132 处英文漏译**并彻底退役 i18n `MIGRATED` 过渡白名单。

### 升级注意

- **增量迁移 `000093`–`000097`（5 份前向 SQL）**：继续冻结 `000001`–`000018` 的 `v2.2.0` 迁移基线原文不变，保留 `19`–`92` 历史兼容迁移号段；升级前请先完成数据库备份并在隔离副本演练。
- **呼叫中心升级顺序（关键）**：执行 `000093_cc_call_settlement.sql` 前，**务必先升级 FreeSWITCH `control-api`，再运行增量迁移 `000093`–`000097` 与升级 `cc-service`**；历史已完成话单保持版本 `0`，不会重复回扣。
- **默认拓扑与可选增强**：PostgreSQL 异机备库/PITR、Redis Sentinel、Swarm 双栈多节点与 7 组受限数据库账号均为 opt-in 能力，现有单机 Compose / Swarm 部署零改动平滑升级；工单（`ticket`）与审批（`bpm`）已默认拒绝无租户查询，升级前请核对自定义后台调用。

## [2.2.0] - 2026-12-11

### 新增

- **AI 助手工作台、知识库混合召回调试与 Agent Studio 升级（迁移 `000010_ai_generated_images.sql`、`000014_ai_kb_agent_studio.sql`）**：
  - **多模态生图与代码沙箱预览工作台**：新增 AI 生图持久化与受控图片预览端点（`GET /api/v1/ai/images/:id`）、前端安全沙箱预览工作台（`AiPreviewWorkbench`、`AiCodeBlock`、`AiImageCard`，支持 SVG / HTML / JS / CSV 安全渲染与缩放下载）以及模型发现拉取接口（`POST /api/v1/ai/models/discover`），支持上游模型列表一键拉取与混合状态管理。
  - **知识库 RAG 三路召回调试与网页同步**：新增 RAG 向量 / 关键词 / RRF 混合召回调试台（`RagDebugDrawer`，逐条展示评分构成与关键词高亮）与网页 URL 增量抓取同步任务；支持从 IM/工单场景一键调用内部 AI 机器人问答（`internal_bot`）。
  - **Agent Studio 编排观测与评测回归**：新增 Agent Run Trace 瀑布图（`run-trace.tsx`）、定时/事件触发器面板（`triggers-panel.tsx`）与自动化评测集回归（`evals-panel.tsx`），全链路追踪工具调用、耗时与模型消耗。
- **智能客服（`im`）二期全链路升级（迁移 `000011_im_upgrade.sql`、`000012_im_phase2.sql`）**：
  - **坐席工作台与客户 360 画像**：新增坐席内部协同备注、结构化富媒体卡片消息、多行输入快捷发送、访客标签管理、右侧客户 360 画像（历史会话/关联工单/访客轨迹）、消息实时翻译与会话导出。
  - **AI 自动质检与知识盲区闭环**：新增 AI 会话自动质检评分卡与低分告警、主管实时监控大盘、统计趋势看板，以及「待补充知识」支持 AI 一键起草标准答复并直接入库目标知识集。
- **工单中心（`ticket`）二期升级（迁移 `000013_ticket_upgrade.sql`）**：
  - **看板流转与治理规则**：新增拖拽式工单看板视图（`TicketKanbanBoard`）、工单模板一键套用、服务端批量指派/改状态/关单操作与快捷宏回复。
  - **AI 副驾驶、CSAT 满意度与效能大盘**：接通 `ai-service` 内部接口实现工单 AI 智能定级与摘要/答复起草建议；新增工单解决后 CSAT 满意度评分采集与多维度工单统计分析面板（`TicketAnalyticsPanel`）。
- **审批中心（`bpm`）企业级升级（迁移 `000015_bpm_upgrade.sql`）**：
  - **外出审批代理与节点超时升级**：新增时间窗审批代理人规则（`bpm_delegation_rule`，休假/出差自动改派并保留原审批人审计轨迹）与节点超时自动升级（`timeoutAction: "escalate"` + `timeoutEscalateUserId`）。
  - **批量审批、A4 打印归档与瓶颈分析**：新增待办批量同意/拒绝（`POST /api/v1/bpm/tasks/batch`，单次最多 50 条）、A4 标准化审批回执打印模态框（`BpmPrintModal`）以及流程耗时瓶颈与审批人效率统计（`GET /api/v1/bpm/stats`）。
- **呼叫中心（`cc`）企业级升级（迁移 `000016_cc_upgrade.sql`）**：
  - **话后小结与外呼线索池**：新增通话话后小结/标签/预约回访记录（`PUT /api/v1/cc/calls/:call_id/wrap-up`）与外呼任务批次管理（`cc_campaigns`、`cc_campaign_leads`，基于 PostgreSQL `FOR UPDATE SKIP LOCKED` 原子领号拨打、结果回写与自动完结）。
  - **4 维人工质检复核与坐席状态报表**：新增 4 维质检人工复核打分卡与坐席申诉闭环（`POST /api/v1/cc/qc/results/:call_id/{review,appeal}`），以及坐席在线/通话/小休状态时长追踪（`cc_agent_status_logs`）并汇入综合效能报表。
- **消息中心（`notify`）与监控告警（`monitor`）治理升级（迁移 `000017_notify_monitor_upgrade.sql`）**：
  - **个人通知偏好、夜间免打扰与投递分析**：新增用户级通知偏好表 `notify_user_preferences`（按类别静音、按渠道关闭、跨夜 DND 免打扰时段与时区配置，系统运维告警 `ops_alert` 默认穿透 DND 保障触达）及多渠道投递效能统计看板（`GET /api/v1/notify/analytics`）。
  - **值班告警认领、一键静默与维护静默窗**：为告警事件新增值班认领/处理中/已解决闭环（`POST /api/v1/monitor/alert-events/:id/ack`）；为告警规则新增一键静默（`POST /api/v1/monitor/alert-rules/:id/silence`）；新增全局计划维护静默窗口（`monitor_alert_silences`），规则评估阶段自动抑制维护期内告警噪音。
- **日志审计、系统配置治理、文件存储、移动端与代码生成器全面打磨（迁移 `000018_audit_system_file_upgrade.sql`）**：
  - **审计日志防篡改哈希链与合规导出**：为 `public.audit_logs` 新增 `prev_hash` / `entry_hash` 链式 SHA-256 存证字段，提供完整性校验（`GET /api/v1/logs/audit/verify-chain`）与历史记录一键补签（`POST /api/v1/logs/audit/seal-chain`）；`/api/v1/logs/audit/export` 支持服务端全量 CSV / JSON 合规导出并附带 `X-Audit-Export-SHA256` 校验头；前端审计详情新增字段级结构化 Before/After Diff 对比视图。
  - **系统配置版本快照与 Webhook HMAC 调试**：新增平台配置快照表 `public.system_setting_snapshots` 与快照创建/脱敏查看/无损一键回滚接口（自动排除受保护私钥并热广播运行时刷新）；Webhook 新增 `POST /api/v1/webhooks/verify-signature` 验签调试器与 `POST /api/v1/webhook-deliveries/:id/redeliver` 失败投递重试。
  - **文件存储分片断点续传与孤儿清理治理**：新增 `GET /api/v1/files/upload-sessions` 与 `POST /api/v1/files/cleanup-orphans`（联动清理过期上传会话与磁盘无主 `chunks/*` 孤儿目录），增强配额占用百分比统计与图片/PDF/音视频安全内嵌预览；前端接入 5MB 分片断点续传（WebCrypto SHA-256 秒传、暂停/继续/中止）与存储治理抽屉。
  - **移动端 `/m` 值班处置、批量审批与 PWA 离线壳**：移动端告警页升级为值班处置中心（规则 1h/4h/24h 一键静默 + 事件认领/解决）；移动端审批页新增待办批量同意/拒绝模式；移动首页新增「我的工单」态势卡；`MobileLayout` 新增断网离线提示与 PWA 一键安装引导，`sw.js` 升级至 `gak-m-v2` 支持 SPA 导航网络优先与离线壳回退。
  - **代码生成器现代化升级**：DAO 模板全面改为显式 `.Limit(...)` 有界查询；单表/树表/主子表前端模板全面升级为 Ant Design v6（`variant="borderless"`、`destroyOnHidden`）并内置 `useTranslation()` 国际化包装；每次代码生成同步自动产出 Playwright E2E 测试脚手架（`e2e/<module>-flow.spec.ts`）与 i18n 词条包（`<module>.codegen.json`），向导页开放「目标微服务」与「行级数据权限」配置并支持一键复制代码。
- **Auth v2 现代化认证全栈升级（安全硬化 + 企业 SSO / OTP / OIDC 补齐 + Passkey / 通用 Step-Up，迁移 `000008_auth_sso_otp_oidc.sql`、`000009_auth_passkey_stepup.sql`）**：
  - **密钥静态加密与零停机轮转**：OIDC RS256 私钥、`users.totp_secret` 与外部 SSO IdP `client_secret_enc` 统一经 `authsecret`（AES-256-GCM `secretbox`）静态加密存储并透明兼容历史明文；新增 OIDC 多 `kid` 零停机密钥轮转（旧公钥保留在 JWKS 供平滑验签）与 JWT 多密钥无缝轮转（`JWT_PREVIOUS_SECRETS`）。
  - **重放防护、令牌族吊销与 Argon2id 自动升级**：TOTP 校验记录 30s 时间步防窗口内重放（Redis 90s TTL）；Refresh Token 携带 `family_id`，检测已轮转旧令牌重放即整族吊销活跃会话；密码上限放宽至 128 字符，新密码切换为 Argon2id 哈希并在登录成功时对历史 bcrypt 哈希透明自动升级，改密时自动吊销其他设备会话并保留当前会话。
  - **PAT 个人访问令牌热路径加速与权限隔离**：新增 `gf_pat_*` 进程内 L1 + Redis 缓存与 Pub/Sub 跨副本毫秒级失效、异步节流 `last_used_at` 回写、创建/吊销审计日志，并在网关 ForwardAuth 与 `auth` 路由双层拦截 PAT 访问高敏账号安全接口。
  - **多租户企业 SSO（OIDC / OAuth2）与邮箱/短信 OTP 无密码登录**：新增租户级 `auth_identity_providers` 管理与 8 类主流预设（通用 OIDC / 企业微信 / 飞书 / 钉钉 / GitHub / Google / Keycloak / Okta）、防 SSRF 的 OIDC Discovery 自动发现、PKCE + 一次性 `state` 回调与 JIT 自动建号/角色映射；新增邮箱/短信 6 位 CSPRNG OTP 登录与重置密码（HMAC/SHA-256 哈希存储、5 次试错上限、IP + 目标双层限流与 60s 冷却）。
  - **OIDC 完整度补齐**：新增 `end_session_endpoint`（`/oauth2/logout`，多 `kid` 校验 `id_token_hint` 与严格回调白名单防开放重定向）、RFC 8628 设备授权流（`POST /oauth2/device_authorization`、`grant_type=urn:ietf:params:oauth:grant-type:device_code` 与前端 `/oauth/device` 授权页）及个人安全中心「已授权第三方应用」查看与一键撤销。
  - **Passkey / WebAuthn 无密码登录与硬件 2FA**：基于 `github.com/go-webauthn/webauthn` 与 `public.user_webauthn_credentials` 落地多设备 Passkey 注册/重命名/删除、无用户名 Discoverable 无密码登录、登录态 Passkey 硬件 2FA（与 TOTP 互补）及 SignCount 克隆异常检测（拒绝登录、落库告警并写安全审计日志）；支持在后台「系统设置 → 安全设置」（`security.webauthn`，兼容 `auth.webauthn`）即时热配与 `WEBAUTHN_RP_*` 环境变量兜底；前端采用零外部依赖原生 WebAuthn 封装（含 `webauthn.test.mjs` 单测）。
  - **全平台通用 Step-Up 二次确认（`X-Step-Up-Token`）**：在 100% 兼容既有 `edge-cert-export` 流程的基础上，扩展通用 Step-Up 端点（`/api/v1/auth/step-up/methods`、`verify`、`passkey/begin`、`passkey/finish`）签发 120s 一次性作用域凭证，并在「禁用 2FA」「重置 OAuth2 客户端密钥」「创建高权限 PAT」「增删改企业 SSO 身份源」全面强制校验，前端统一接入 `<StepUpModal />`（优先 Passkey 一键确认，回退密码 + TOTP），同步补齐中英文 i18n 与 Demo 模式模拟。

### 契约、国际化与质量验证

- **OpenAPI 3.1 契约与国际化全同步**：OpenAPI 规范由 514 条路径扩展至 **614 条路径 / 13 个分组**，前端生成类型（`schema.d.ts`）与中英文词典全同步（`en.json` 共 **5,927 条 key**，0 空值、0 展示位中文泄露）。
- **端到端自动化回归覆盖**：新增 7 份 Chrome Playwright E2E 回归用例集（共 18 条核心场景，覆盖 AI Studio、IM 客服、工单、BPM 审批、呼叫中心、消息与告警、审计/配置/文件/移动端/代码生成器），全量并行验证 18/18 通过。

## [2.1.0] - 2026-12-10

### 新增

- **AI Agent Infra 生产化升级（Wave 2，迁移 `000006_ai_wave2_infra.sql`）**：
  - **多模型路由与容错治理**：支持按优先级与健康状态自动路由、故障转移与熔断冷却，新增实时模型连通性探针（`POST /api/v1/ai/models/:id/test`）。
  - **OpenAI 兼容 API 网关**：新增 `POST /v1/chat/completions` 与 `GET /v1/models` 兼容端点，支持租户级 `sk-gf-*` API Key 签发、吊销、限额与用量审计闭环。
  - **企业级 Hybrid RAG 知识库**：新增文档数据集（Collections）管理、PDF / DOCX / Markdown / TXT 文件上传解析与分块策略、混合检索（pgvector + 全文检索 RRF）与结构化引用溯源。
  - **MCP 协议与自定义工具 + Agent 审批台**：新增 MCP Server 接入（Streamable HTTP / SSE）、自定义 HTTP Webhook 工具注册、HITL 人工审批收件箱与多轮会话管理工作台。
- **四大横向引擎深度闭环（Wave 3）**：
  - **工单引擎（`ticket`）**：新增数据库级多租户 SLA 策略（首次响应 FRT、解决时限、仅工作日历 09:00–18:00 与超时自动升级）、条件自动分单规则、工单内部协同备注（不计入首次公开响应）与多文件附件上传。
  - **IM 在线客服（`im`）**：新增站点悬浮窗主题色/位置/文案/留资表单/快捷提问可视化配置并实时下发至 `widget.js`；坐席工作台支持 `/` 斜杠话术快捷匹配、话术行内编辑、AI 辅助回复建议（`POST /api/v1/im/agent/conversations/:public_id/suggest-reply`）及访客侧栏关联工单直查；全面接通 NATS 多副本实时广播与 MinIO 附件存储。
  - **FreeSWITCH 呼叫中心（`cc` + `freeswitch-cc`）**：重构跨页不断线全局单例 WebPhone 软电话（动态懒加载 `sip.js`、一键免密上线 `GET /api/v1/cc/webphone/config`、跨页顶部悬浮通话条）；录音/留言/彩铃/提示音全链路透传 HTTP `Range` / `206` 支持进度条任意拖动；新增非平台租户监控与录音隔离、多租户复合唯一质检词典、ASR 话者分离与 LLM 语义质检/人工重评（`POST /api/v1/cc/qc/results/:call_id/re-evaluate`）；消除 `freeswitch-cc/docker-compose.yml` 硬编码 IP 与录音只读卷限制。
  - **BPM 审批流与表单引擎（`bpm`）**：新增并行网关（Fork/Join）、SSRF 安全 Webhook 自动化节点与 AI 智能预审节点；动态表单扩展多选框、日期时间、附件、选人/选部门、明细子表（Subtable）、字段条件显隐联动（`visibleWhen`）与节点三态字段权限（只读 / 可编辑回写 / 隐藏）；新增审批编辑回写、退回任意历史节点、一键防骚扰催办（5 分钟冷却）、挂起实例人工恢复指派与草稿删除。
- **HR 组织架构图、全站可视化画布与核心底座完善（Wave 1 + OrgChart/GraphCanvas）**：
  - 新增个人访问令牌 PAT（迁移 `000005_personal_access_tokens.sql`）、租户与代码生成器增强。
  - 新增 HR 组织架构图与编制扩展（迁移 `000007_hr_org_chart.sql`）：支持部门节点类型、职级字典、虚线汇报/兼职关系（`user_departments`）与招聘编制坑位（`dept_headcounts`）。
  - 基于 `@xyflow/react` 构建全站统一 `GraphCanvas` 拓扑画布组件，落地 **HR 混合布局组织架构图**、**Traefik 网关路由拓扑**、**IVR 语音导航流程图**、**菜单站点地图** 与 **权限裁决溯源图**（支持缩放、自适应视口与高清 PNG 导出）。
- **桌面效率与移动端 `/m` 旗舰体验**：
  - 桌面端 `Cmd/Ctrl + K` 命令面板升级支持拼音首字母模糊检索、全局快捷指令（主题/语言/多标签/表格密度）与工单/用户实时实体搜索；新增可选顶部多标签页栏，仪表盘新增个人待办汇总条、新租户快速上手清单与可点击公告详情。
  - 移动端 `/m` 完整补齐工单中心（列表/搜索/建单/详情/接单/公开与内部回复）、发起审批、我的申请、待办/已办/抄送多 Tab 审批操作、桌面→移动深链自动翻译、界面语言切换、Capacitor 原生返回键/深链/状态栏主题同步与 `GopherForge` PWA 快捷入口。

### 修复与体验优化

- **权限诊断空切片防护**：修复 `identity` 权限诊断接口在无角色或无部门范围时返回 JSON `null` 切片导致 `PermissionTraceGraph` 读取 `.length` 崩溃的问题，前后端双向兜底并补充回归单测。
- **呼叫中心建连快失败与下拉定位**：为 `cc-service` `fsclient` 增加 1.5s TCP 建连超时避免后端不可达时前端长时间转圈；修复 Ant Design v6 `.ant-select-dropdown` Portal 容器定位被样式覆写的问题。
- **OpenAPI 契约与文档同步**：OpenAPI 3.1 规范更新至 **514 条路径 / 13 个分组**，中英文词典全覆盖（3,936 条 key），同步焕新双语 README、VitePress 文档站与暗/亮双主题最新高清截图。

## [2.0.0] - 2026-12-09

### 破坏性变更（Breaking Changes）

- **聚焦通用微服务脚手架（12 微服务架构收口）**：
  - 将仓库定位正式收口为纯净的 **企业级 Go 微服务平台底座 + 5 大横向基础设施引擎脚手架**，保留 **7 个平台核心服务**（`auth`、`identity`、`system`、`audit`、`file`、`monitor`、`notify`）+ **5 个横向引擎服务**（`ai` Agent Infra、`bpm` 审批与表单引擎、`cc` + `freeswitch-cc` 呼叫中心、`im` 实时消息、`ticket` 工单与 SLA 参考模板）+ 独立 `migrator` 与可选双模高密度 `allinone-core`。
  - 彻底移除 **4 个垂直行业业务域**（`crm` 销售管理、`mp` / `social` 公众号与社媒中台、`pay` / `cashier` Mock 支付中心、`visibility` SEO/GEO 可见度监测）及 `api/proto/crm`、`api/gen/crm` 与其前后端页面、路由、菜单、权限与 Demo 模拟数据。
  - 彻底清理已软下线的 **legacy Hermes** 遗留资产：`clients/hermes-manager`、`.github/workflows/hermes-e2e.yml`、`services/ai` 内全部 `hermes*` 死代码、前端 `pages/hermes/` 与 6 个 Three.js/React-Three 依赖包（精简 60 个 npm 传递包）。
  - 历史完整业务版本永久保留在 [`v1.1.0`](https://github.com/SuperiorChuo/gopherforge/releases/tag/v1.1.0) 标签，供需要垂直业务参考的团队按需检出。
- **v2.0.0 干净数据库基线重置**：
  - 将 `microservices/services/monitor/migrations/` 历史 89 份演化 SQL 归并重置为 **4 份干净的 v2.0.0 基线 SQL**（`000001_init_core_schema.sql`、`000002_init_audit_monitor_schema.sql`、`000003_init_ai_agent_schema.sql`、`000004_init_seed_data.sql`），完整覆盖全部 9 个 PostgreSQL schema（`public` + 8 个 `*_svc`）与 73 张表并纳入 SHA-256 冻结门禁；`v2.0.0` 面向全新数据库部署，不提供从 `v1.x` 既有业务库原地迁移路径。

### 解耦与精简

- **横向引擎彻底去垂直耦合**：
  - `cc-service` 移除 `crmclient`、`CC_CRM_*` 配置与挂机回写 CRM 逻辑，号码识客与全局来电弹屏（`CcCallNotifier`）完全收敛至本地 `cc_contacts` 与近期话单。
  - `im` 坐席工作台移除 CRM 转线索与 `Customer360Panel`，保留完整的访客卡片、技能组排队与「一键转工单」闭环；`ticket` 详情抽屉移除 CRM 跳转链接；`bpm` 移除 CRM 合同反查代理；`notify-service` 补齐 `DB_SEARCH_PATH=notify_svc,public` 支持并收敛默认通知模板至平台与 5 大引擎。
  - 精简前端国际化词典 `en.json`（移除 1,457 条下线页面死词条）、清理 `dashboard.css` / `dinggao-craft.css` 遗留垂直样式。
- **编排、监控、CI 与文档同步**：
  - 同步更新 `docker-compose.yml`、`docker-stack.yml`、`docker-stack.allinone.yml`、Prometheus（Compose & Swarm 双配置）与 CI/Release/Dependabot 矩阵，官方 GHCR 多架构发布镜像精简为 **15 个**（12 API + `migrate` + `frontend` + `allinone`）。
  - 同步更新中英文 README、VitePress 双语文档站（移除 4 个下线模块页、重塑「横向基础引擎」导航与 `v2.0.0` 升级说明）。

## [1.1.0] - 2026-12-09

### 新增

- **双模模块化单体 `allinone-core`（零停机高密度部署模式）**：
  - 新增 `microservices/services/cmd/allinone` 组合入口、`microservices/services/Dockerfile.allinone` 与 `microservices/docker-stack.allinone.yml`，支持将 6 个高频核心平台服务（`auth`、`identity`、`system`、`audit`、`file`、`monitor`）按需合入单一进程以双副本 HA 运行，同时 100% 保留原有 16 独立微服务架构与代码边界守卫。
  - 核心域路由直接由 Traefik 转发至 `allinone-core:8080` 并执行进程内零跳鉴权（微秒级 L1 缓存命中，免去外部 `ForwardAuth` HTTP 子请求）；内置兼容监听端口（`8081`–`8086`）、内部 gRPC 服务（`9081`–`9083`）及 Redis 分布式 Leader 租约（`gak:allinone:workers:leader`），保证其余 10 个独立业务微服务（`ai`/`im`/`cc`/`crm`/`mp`/`visibility`/`ticket`/`notify`/`bpm`/`pay`）、Traefik `auth-verify` 与 Prometheus 抓取零改动无缝互通。
  - 新增 5 秒优雅排空机制（`SHUTDOWN_DRAIN_SECONDS` + `/internal/lb-health` 零日志探针）与 Traefik 1 秒主动健康检查，配合 `start-first` 双副本滚动实现真·零停机发版（连续高频压测验证 0 失败）；`fast-deploy.sh` 与 `swarm-redeploy.sh` 原生接入 `allinone-core` 并内置防误拉起旧核心服务守卫。
  - GHCR 多架构发版矩阵（`release.yml`）新增 `go-admin-kit-allinone` 镜像（共 19 个官方多架构镜像）。
- **全站 Dinggao 液态玻璃视觉体系与交互升级**：
  - 全量升级管理台与官网文档站视觉规范（`DESIGN.md`、`components/dinggao/`、`components/liquid-glass/`、`GlassSegmented`、`TabbedPageShell` 及全业务页面与样式令牌），落地 WebGL2 光学质感表面、细腻高光边框与物理阻尼微交互，并对离屏/后台标签页自动暂停 `requestAnimationFrame` 动画渲染。
- **核心读路径聚合接口**：
  - 新增 `GET /api/v1/users/summary`（单条 SQL 聚合替代用户页 3 次列表查询）与 `GET /api/v1/notices/dashboard-summary`（单次请求聚合菜单数、在线人数与有效公告，替代首页 3 次串联/并发调用，网关 P50 降低 2.2×–4.3×）。

### 性能优化

- **认证与网关热路径**：
  - `auth-service` 将 `/internal/verify` 挂载至限流器与访问日志之前，避免与下游服务重复消耗全局限流配额并消除双倍访问日志；限流器升级为单次原子 Redis Lua 脚本（P99 显著下降）。
  - 新增 16 分片进程内 L1 认证与黑名单缓存（`shared/pkg/cache/l1_auth.go`、`shared/pkg/jwt/blacklist_l1.go`），通过 Redis Pub/Sub（`gak:auth:invalidate`）实现跨副本毫秒级主动失效，高频鉴权 Redis 命令量降低 **99%+**。
  - `shared/pkg/grpcx` 新增原生无 Consul 的 `dns:///` 服务发现并设为默认模式（`CONSUL_ADDR=disabled`、`GRPC_DISCOVERY_MODE=dns`），彻底移除对常驻 Consul 容器的硬依赖；补齐跨服务客户端熔断回退守卫。
- **数据库、异步管线与可观测**：
  - 新增 forward-only 迁移 `000091_perf_hot_path_indexes.sql`（补齐热点业务查询复合索引）与 `000092_perf_dedup_indexes.sql`（清理历史 SQL 与 GORM 自动迁移叠加产生的 225 个精确重复索引，并新增 `pay_svc.pay_callback_jobs` 待处理部分索引）。
  - 修复 `audit` NATS JetStream 批量消费（`BatchSize=100` + `CreateInBatches`）；升级事务 Outbox 为 16 并发投递与租约自动回收；`notify` Outbox 升级为 8×16 并发批处理 + 空闲自适应退避（最高 30s）；`ai` Agent Worker 并发提升至 8 路并消除空轮询事务回滚。
  - 容器环境默认关闭冗余文件日志双写（`LOG_FILE_ENABLED=false`），热路径访问日志启用 `InfoNoCaller` 消除每次请求栈回溯；修复容器退出时 `/dev/stdout` 同步 `EINVAL`/`ENOTTY` 误报；收敛操作日志默认只记录写操作（`OPLOG_RECORD_READ_METHODS=false`）；精简 `redis-exporter` / `postgres-exporter` 指标采集开销。
- **前端构建、首屏与 CI/镜像交付**：
  - 前端构建启用 Vite 9 级静态 `.gz` 预压缩 + Nginx `gzip_static` 零 CPU 直出；入口 HTML 内联 `window.__GAK_RUNTIME_CONFIG__` 消除运行时配置请求瀑布；登录与首屏初始化改为并行非阻塞加载。
  - 按需懒拆分 `ErrorBoundaryFallback`、`glass-popup`、`glass-sweep`、`dom-snapshot`（仅 `material="clear"` 按需加载）与英文语言包，`liquid-glass` 分包体积减少 **33.6%**。
  - 全部 Go/前端 Dockerfile 升级为 `FROM --platform=$BUILDPLATFORM` 原生交叉编译与 `-ldflags="-s -w"` 裁切（镜像与二进制体积显著缩小）；CI 接入 `golangci-lint-action@v7`、BuildKit 并发、Playwright 缓存与 `govulncheck` 工具链缓存；`scan-unbounded-find.py` 全仓扫描提速 200×；单测默认启用低成本 bcrypt 加速。

## [1.0.0] - 2026-12-07

### 新增

- **Agent Kernel v3（混合检索 RRF 与结构化引用溯源）**：
  - 升级知识库检索架构（迁移 `000090_agent_kernel_hybrid_rag`）：为 `ai_svc.ai_document_chunks` 新增生成列 `tsv tsvector` 与 GIN 全文索引；在 DAO 层实现中英文混合分词（含 CJK 二元切片、通配符 `LIKE/ILIKE` 安全转义）与 Reciprocal Rank Fusion（`FuseHybridMatches` RRF），在保留既有 `SearchChunksContext` 余弦查询契约不变的前提下融合语义召回与关键词精确召回。
  - 新增混合检索服务 `KnowledgeService.SearchWithOptions` 与结构化引用（`KBCitation` / `Snippet` / `MatchedTerms`）：保持 `knowledge_search` 工具 `ToolDefinition` 与 `ToolSpecSHA256` 哈希字节不变，向模型输出平铺结构化 `citations`、`effective_mode` 与高亮摘录；当全局 Embedding 未配置或提供商不支持（如 Anthropic）时自动无缝降级为关键词检索并上报 `degraded` 原因；修复并统一 `POST /api/v1/ai/kb/search` 返回 `{ list, mode, effective_mode, degraded, degraded_reason, terms, citations }` 契约。
  - 升级前端知识库检索与 Agent 运行抽屉：知识库「检索测试」新增检索模式切换（混合召回 RRF / 向量语义 / 关键词）、自动降级提示条、提取词标签、引用标识与高亮摘要/完整分块切换；`RunDrawer` 新增 `AgentCitationsPanel`（「知识库引用溯源」），自动汇聚 `knowledge_search` / `kb_get_document` / `kb_save_document` 结果与输出 `[Doc#...]` 引用关联、展示相关性与关键词高亮片段。
- **Agent Kernel v2（HITL 人工审批门控、工具容错自愈与调用观测）**：
  - 新增人工审批（Human-in-the-Loop）闭环（迁移 `000089_agent_kernel_hitl`）：新增 `agent_tool_approvals` 表与 `waiting_approval` 状态，写操作工具强制声明 `requires_approval: true`；触发时 Worker 自动释放租约挂起，`paused_ms` 精确扣除审批等待时间以免误杀执行超时，支持批准继续（携带工具幂等键 `ToolExecutionMeta`）或拒绝并将拒因回传模型继续收敛。
  - 新增需审批写工具示例 `kb_save_document`（按租户身份入库知识库文档），并新增 `GET /agent-kernel/approvals`、`POST /agent-kernel/runs/:id/approve` 与 `/reject` 接口。
  - 新增工具容错自愈（`RecoverableToolError`）：入参格式错、文档未找到、除零/语法错或审批拒绝不再直接终止整个 Run，而是以结构化 JSON 观测回传模型触发下一轮参数自修正。
  - 升级前端 `/ai/agents` 与 `RunDrawer`：新增运行状态筛选、待审批参数预览与批准/拒绝交互、以及「工具调用明细」折叠面板（展示每次调用的入参、返回观测、耗时与重试次数）。
- **Agent Kernel v1（内置只读工具包、多轮会话与增量流式输出）**：
  - 扩展内置只读工具包：在保留既有 `knowledge_search` 契约哈希不变的前提下，新增租户隔离只读工具 `kb_list_documents`、`kb_get_document`、`ai_usage_summary`、`current_time` 与安全确定性表达式计算器 `calculate`。
  - 新增多轮会话上下文（迁移 `000088_agent_kernel_sessions`）：新增 `ai_svc.agent_sessions` 表及 `agent_runs.session_id` / `parent_run_id`，支持同会话单活跃 Run 互斥、有界历史窗口裁剪（20 轮 / 128 KiB）、幂等键重放防冲突，以及 `/agent-kernel/sessions` 与 `/agent-kernel/sessions/:id` 接口。
  - 新增增量 Token 流式输出：为 OpenAI 兼容与 Anthropic Provider 补齐 `StreamTools` 流式结构化工具调用，经 `ModelPort.CompleteStream` + 进程内非阻塞 `RunStreamHub` 向 `/agent-kernel/runs/:id/events` 实时推送无游标 `model.delta` 帧（不增加 PostgreSQL 逐 token 写入），并在前端 `RunDrawer` 中支持实时流式预览、会话轮次切换与多轮追问。

### 架构与工程

- **独立迁移器 `migrator`**：将 goose 数据库迁移与演练执行从 `monitor` 拆分为独立的 `microservices/services/migrator` 服务与镜像（SQL 迁移真源仍保留在 `monitor/migrations/`），发布镜像增至 18 个。
- **底座收敛与高可用**：抽离共享 `shared/pkg/bootstrap` 与 `shared/pkg/middleware` 统一服务启动与网关 ForwardAuth 鉴权（全受保护业务路由含 `bpm` 统一接入 `auth-chain`）；`system-service` 启用双副本高可用与 `start-first` 零停机滚动更新。
- **AI 服务收拢（Hermes 软下线）**：抽离通用模型、用量与配额治理并对齐 `ai/cmd/main.go` 装配入口；关闭 `/ai/hermes/*` 接口与前端 `/hermes/*` 菜单入口，新增迁移 `000087_decommission_hermes_menus_permissions` 清理菜单权限并保留既有表数据。
- **单仓文档与演示收口**：将 VitePress 中英文文档站（`website/`）、GitHub Pages 静态 Demo 演示模式与双语 README 收归单一微服务主仓维护，退役旧单体与旧脚手架下游仓；重制品牌海报风格双语 README 与曜石极光分享图，并同步更新文档站首页多视图截图切换、架构边界与模块说明。

### 修复与工程安全

- **资源趋势图**：修复单采样点渲染异常，并保持加载态容器尺寸测量稳定。
- **AI 会话与审计翻页优化**：AI 对话切换会话及组件销毁时丢弃迟到的历史、分页与流式响应，避免旧轮次串入；审计日志桌面端按筛选条件复用选项，移动端仅请求列表与总数。
- **发版镜像矩阵与测试确定性**：移除 `.github/workflows/release.yml` 遗留的 `SKIP = {"migrate"}`，确保每个正式版完整构建并推送 18 个唯一镜像；为 `agentcore.Worker` 注入可测时钟 `Now`（默认复用 `repository.now`），修复跨日运行时的误报超时。
- **前端依赖安全清零**：将文档站（`website`）纳入 `security-scan.yml` 的 `npm audit` 矩阵；升级 `microservices/web` 的 `minimatch` 至 `11.0.10` 并覆盖 `@capacitor/cli` 传递依赖 `tar` 至 `^8.1.4`，前后端依赖高危漏洞清零。
- **公开升级与成熟度口径**：保留全部既有公开 SQL 原路径与字节，新增迁移按 `release-map.json` 顺延追加（forward-only 且 `Down` 明确拒绝）；支付中心当前仅包含 `mock` 渠道，微信/支付宝渠道及未收尾域改进按 `1.1.0` 规划。

## [0.9.0]

### 新增

- **网关管理**：新增路由与服务健康总览、趋势、请求诊断和轻量策略发布/回退；平台权限保护策略操作，动态配置通过 Traefik 热加载生效。新增网关告警目标、无数据状态、通知重试和事件回放。
- **公开升级契约**：保留 v0.8.0 的 84 份 monitor 历史迁移及其他公开 SQL，网关迁移追加为 `000114`–`000116`；继续拒绝数据库 down，升级前须备份并验证恢复方案。迁移身份门禁覆盖全部已发布历史。

### 可靠性与验证

- **Hermes 生命周期**：升级回滚持久化旧版本与恢复意图，进程中断后优先恢复未决事务；停用/吊销仍优先执行，临时读取失败保留事务与失败目标隔离。普通回归不启动真实 OS 服务，真实安装须单独显式验收。
- **通知、工单与任务**：收紧批量写入事务、通知认领和失败处理；NATS 消费关闭时取消处理，死信发送失败不确认源消息；支付内部鉴权与请求校验保留明确失败语义，支付渠道仍仅支持 mock。
- **前端状态与请求**：改密状态防止旧请求回写，列表查询和异步错误处理共用入口，保留公开跨标签刷新锁、cookie 与 WebSocket ticket；IM 工作台组件拆分保留 Demo 禁用真实连接的边界。
- **部署事务**：源码同步、构建、滚动更新和验证共用进程持有锁；查询、传输、更新或指纹检查失败均传播非零结果，公开入口使用可配置的部署目标。
- **严格验收入口**：新增 Agent 浏览器组件 18 项完整性检查、附属 Go 原生平台矩阵与 Hermes 生命周期必需测试；认证、对象存储、PostgreSQL/JetStream 使用独立严格入口，缺席或跳过不算验收通过。具体范围和外部依赖见 `docs/verification-checks.md`。
- **可观测默认值**：默认关闭可选 OpenTelemetry 导出；部署需要追踪时显式启用并配置 collector，monitor 保留独立服务名。

### 安全

- Web 前端的 React Router 升至 `7.18.5`，修复服务端渲染、反序列化和重定向相关安全问题。构建工具的 `cross-spawn` 升至 `7.1.2`，修复 Windows 批处理调用的命令注入风险。
- **文档站依赖与审计**：既有 Vite 6 override 更新至 6.4.6，修复开发服务器依赖告警，并将文档站纳入持续 npm 审计。
- **Go 依赖与扫描覆盖（同步自主项目）**：Go 工具链升级至 1.27.4，CI lint 升至兼容导出格式的 2.14.0，修复 compress、x/crypto 与独立 control-api 的 QUIC 漏洞。安全扫描自动覆盖全部已跟踪的 Go 模块，补齐 control-api、Hermes manager；模块缺失或发现失败会阻断。
- **前端依赖（同步自主项目）**：兼容更新 Capacitor core/android/ios、Axios、xmldom、brace-expansion 与 source-map-js，并将 Capacitor CLI 升至 8.6.3、更新 rimraf/glob/minimatch 依赖链，修复此前剩余的中危告警；未使用强制降级或放宽审计阈值。

### 修复

- 个人页启用 TOTP 后，桌面和移动端立即显示已启用状态，较早发起的请求也不会覆盖当前会话。
- 网关策略回退生效后，管理页会显示已生效的版本。若有更新的发布尝试失败，页面仍会保留该失败状态。
- BPM 的发起实例列表会在请求取消时中止数据库查询，避免在客户端断开后继续读取分页数据。
- 可选对象存储从 MinIO 的官方版本构建，按平台校验服务端和 `mc` 的 SHA-256。新安装和存储集成测试使用同一份构建文件。
- **验证可信度（同步自主项目）**：Go CI 测试开启 race detector；目录检查遇到工具缺失、搜索或枚举错误时阻断，并在 CI 运行正负控回归。漏洞扫描与本地共用目标模块工具链和固定版本分析器，保留失败退出码；详见 `docs/verification-checks.md`。
- **缓存与监控（同步自主项目）**：分批清理 Redis 失效索引成员，避免长期运行后累积过期会话和权限记录；全量失效改为原子分批删除，并补齐生命周期与共享实例回归验证。新增 Redis 内存接近上限、OOM 拒绝和不可达告警。权限索引闲置过期需在所有实例升级后启用，回滚前先执行 prepare，详见 `microservices/services/shared/pkg/cache/README.md`。
- **品牌与竞品（同步自主项目）**：窄屏工具栏正常换行，不再撑宽页面；保留所有操作，新增 390px/1280px 布局与新增弹窗回归。
- **E2E 验证**：将六个依赖 Vite 的 Agent 组件用例归入持续执行的组件测试，不再误放到静态网关环境；更新 Hermes 标题与主题/语言/重试按钮定位，认证页语言扫描不再等待不存在的主框架按钮。保留原有全部用例，并上传实际生成的 E2E 截图和 trace。
- **Demo 功能回归**：采用页面已有的“减少动效”系统偏好，避免登录卡片持续浮动使点击稳定性检查超时；继续验证真实点击、守卫回跳和无后端请求，不改产品默认动效，不增加重试或强制点击。
- **CI 构建与失败诊断**：集成及 E2E 的 BuildKit worker 并行度限制为 2，避免在同一 runner 同时冷编译全部 Go 服务；保留完整镜像矩阵与验收。保留前端失败截图与 trace；镜像构建设置独立时限并为日志回收、清理预留时间，构建超时仍是失败，不跳过后续验收标准。
- **Proto CI（同步自主项目）**：按 PR 目标提交或 push 前一提交检查破坏性变更，不再从 proto 子目录错误查找 Git 仓库，也不与当前 main 自比。仅导出基线 proto，避免克隆完整历史，并补真实 Buf 的兼容、破坏性变更和 linked worktree 回归。
- **AI 可见度（同步自主项目）**：品牌、关键词和检测问题的批量新增将去重读取、业务写入与审计纳入同一事务；失败不再留下部分新增记录，同批品牌别名参与去重。
- **检测任务与报告**：GEO/SERP 结果、排名或进度保存失败时停止后续处理，不再误报完成；报告读取故障如实返回错误，同题多条结果按命中合并，避免行顺序改变比较结果。
- **请求与 AI 建议**：在启动任务前拒绝畸形 JSON、尾随垃圾或多个 JSON 值；无效结构化建议不覆盖已有正文和勾选状态，保留普通 Markdown 及链接兼容。补充租户隔离、审计回滚、取消与任务失败回归测试；PostgreSQL 用例需显式配置专用测试库。

## [0.8.0]

### 完整产品发行范围

- 交付 16 个 Go API 服务、AI 服务内嵌 worker、完整 React 管理台、独立 Hermes 客户端与 FreeSWITCH 媒体/control-api。新增公开 AI、CRM、IM、支付、公众号、通知、工单、呼叫中心和可视化业务源码；外部供应商需另行配置，Demo 仅用假数据。
- 保留全仓 53 份公开历史 SQL 原路径及字节；monitor 的 52 份历史迁移后追加 32 份 forward-only 迁移，禁止覆盖历史与生产 down/reset。升级须备份并在隔离副本验证，回退须匹配数据库与应用版本。
- 完整集合查询采用事务快照与分批读取，不用任意硬上限截断结果；修复聚合分页、菜单权限分批回填及 prepared-statement cache 兼容问题。严格查询检查器按公开基线判断新增，存量并非全部清零。
- 统一 workspace、独立模块与完整镜像矩阵校验；所有 Release job 绑定同一公开候选完整 SHA，并检查迁移身份、公开内容与待推送历史。
- 更新中英文产品、部署、升级和文档站口径，修复文档依赖安全问题；基础设施与完整业务验收分别记录，不以单元测试或静态检查代替运行验收。

- 支付能力边界：Pay 当前只提供 mock 渠道用于隔离测试/演示，微信/支付宝适配器尚未实现；不因源码交付或商户凭据配置而具备真实收款能力。

### 修复

- **monitor**：补 `edge_acme_challenges.certificate_id` 外键索引（同步自主项目）——证书级联删除时挑战表由顺序扫描回到索引查找（迁移 000081）。

## [0.7.0] - 2026-08-24

### 文档

- **Go 1.27 升级指南与公开事实同步**：中英文上手文档、技术栈事实源、README 与升级说明统一至 Go 1.27.0；明确 generic methods、`strings.CutLast`、新版 `encoding/json` 后端及 `goroutineleak` profile 的实际采用边界。
- **文档站曜石极光玻璃视觉升级**：中文与英文首页采用与控制台一致的靛蓝、紫色和青色品牌体系，新增架构状态 Hero、交付路径与终端视觉；导航、搜索、侧栏、功能卡、正文、代码块、表格和提示块统一为明暗双主题液态玻璃，并适配 390px 窄屏与减少动效偏好。
- **文档站细节打磨**：亮暗切换改为渐变双层交叉淡化不再跳变；新增全站自定义滚动条、代码块 hover 亮边与玻璃化复制按钮、引用块玻璃卡、渐变分割线与列表标记、表格渐变表头、正文标题品牌标记与目录指示条、页脚渐变线；首页“找到你需要的答案”升级为三列玻璃卡、截图展示升级为玻璃卡片表格，Hero 增加版本徽章、终端增加闪烁光标、能力卡 hover 图标发光；补充 Open Graph 分享元信息。
- **文档站可读性与玻璃质感强化**：修复亮色主题代码块深字深底看不清的问题（两主题统一亮色终端文字，纯文本对比度 15.65:1、语法高亮 7.6:1 以上）；代码块升级为深色玻璃材质（半透明底、背景模糊、顶部渐变高光线）；aurora 光斑浓度与尺寸提升、网格加密、玻璃容器高光强化；Hero/能力卡/交付路径/正文间距节奏重排并同步移动端。
- **文档站可信度与工程化优化**：建立版本、服务数、镜像数、端口、Compose profile 与首页命令的单一事实源，修复 React Router、Vite 端口、monitoring profile、arm64 版本等公开文档漂移；Hero 模拟状态改为真实仓库事实，版本和 Demo 数据边界前置，上手路径与资源入口合并，截图跟随站点主题；补齐中英文 canonical/hreflang/Open Graph/JSON-LD 与 1200×630 分享图，降低长文和移动端滤镜负担，新增事实、SEO 与 7 档浏览器回归门禁。

### 变更

- **Go 1.27.0 工具链与新特性**：模块语言基线、GitHub Actions 和 Go builder 镜像统一升级；shared 弹性调用采用 `Options.DoResult[T]` generic method 并保留兼容入口，auth 邮箱解析改用 `strings.CutLast`；golangci-lint 升至 2.13.1 以支持 Go 1.27 AST 与 generic methods。
- **公共指标卡样式组件化（同步自主项目）**：`StatsGrid` / `MetricCard` 自带按需 CSS 与 390px 两列响应式，不再依赖日志路由样式的加载历史。
- **列表工具栏预设拆分（同步自主项目）**：标题图标、渐变和说明预设移至独立模块，组件只保留渲染与覆盖逻辑。
- **短信管理页面拆分（同步自主项目）**：渠道、模板与发送日志三个 Tab 独立成组件，页面入口仅负责组装导航。
- **BPM 设计器职责拆分（同步自主项目）**：卡片链、表单编辑器、分支配置与节点配置抽为独立组件，保留既有流程状态模型。
- **前端路由 CSS 分包（同步自主项目）**：认证、仪表盘、监控、日志与文件样式随路由并行加载，入口 CSS 从 202054B 降至 106977B；公共动效不再依赖业务样式。
- **shared 大文件职责拆分（同步自主项目）**：审计插件按变更生命周期、主键边界和快照持久化拆分，数据权限按解析入口、部门树缓存与角色持久化拆分。
- **服务配置职责拆分（同步自主项目）**：六个基础服务的配置类型、默认值、环境覆盖和安全校验拆为独立同包文件，保留全部配置键、加载顺序与校验语义。
- **BPM 引擎职责拆分（同步自主项目）**：审批引擎按发起幂等、任务动作、实例生命周期、节点推进、审批人解析和持久化辅助拆分，保持事务与状态机语义不变。
- **短信管理列表状态统一（同步自主项目）**：短信渠道、模板与发送日志统一使用公共筛选表单、查询状态、刷新动作和实体编辑弹窗，保留权限控制、测试发送与发送详情。
- **系统管理列表骨架收敛（同步自主项目）**：字典、菜单、权限与租户页面补齐公共列表骨架；部门、错误码、文件、公告、岗位、租户套餐与 Webhook 操作列在窄屏统一收进更多菜单。
- **authz 收敛（同步自主项目）**：新增 `shared/pkg/authz` 与 `shared/pkg/tenantctx`，system/audit/monitor/file/identity 删除本地 authz 拷贝并统一装配数据范围插件。
- **生效公告查询上限（同步自主项目）**：前台生效公告列表加 50 条硬上限，避免异常写入把首页一次拉爆。
- **无界 Find 机检（同步自主项目）**：新增 `scripts/scan-unbounded-find.sh`，存量只列、暂存区相对 HEAD 新增才阻断；pre-commit 已接入。
- **健康检查收敛（同步自主项目）**：六服务删除本地 `health.go`，统一使用 `shared/pkg/health`；monitor 的 `/metrics` 仍留本服务。
- **tracing 收敛（同步自主项目）**：六服务删除本地 `observability` 包，统一使用 `shared/pkg/observability.InitTracer`。
- **Redis 收敛（同步自主项目）**：六服务删除本地 `redis` 包，统一使用 `shared/pkg/redis`。
- **数据库客户端收敛（同步自主项目）**：六服务删除本地 `database` 包，统一使用 `shared/pkg/database`；DSN / search_path 仍由各服务计算。
- **验证码收敛（同步自主项目）**：登录验证码收进 `shared/pkg/captcha`，删除无消费者的本地拷贝。
- **缓存收敛（同步自主项目）**：六服务删除本地 `cache` 包，统一使用 `shared/pkg/cache`。
- **运行时配置失效管线收敛（同步自主项目）**：六服务复用 `shared/pkg/runtimeconfig` 的 Redis 发布/订阅生命周期，保留各自配置键和刷新逻辑。
- **运行时配置缓存收敛（同步自主项目）**：抽取 `shared/pkg/runtimeconfig` 泛型 TTL/刷新/过期回退状态机，保留各服务配置结构与解析逻辑。
- **运行时配置数值解析收敛（同步自主项目）**：统一 security policy 的整数、正数和非负数解析 helpers，保留配置字段语义。
- **运行时配置读取器收敛（同步自主项目）**：system 天气 reader 复用 shared `CachedSettingReader`，保留租户覆盖、字段解析和 fallback。
- **邮件运行时配置读取器收敛（同步自主项目）**：system/monitor 复用 shared `CachedSettingReader`，保留租户覆盖、安全策略、模板和收件人语义。
- **IP 地理位置客户端收敛（同步自主项目）**：audit 与 monitor 统一使用 `shared/pkg/ipinfo`。
- **system_settings DAO 收敛（同步自主项目）**：六服务统一使用 `shared/pkg/setting`，保留本地 alias 兼容既有 import。

## [0.6.0] - 2026-08-13

### 新增

- **边缘证书生命周期 V2**：控制台支持持久化异步签发、续期、部署与指纹探测；Compose 网关由 system-service 唯一接管 HTTP-01，并通过 Traefik file provider 热加载证书。
- **微服务发现与契约**：引入 Consul 服务发现、gRPC 契约与生成代码、连接池和重试策略；BPM 发起支持幂等键，服务具备优雅关停与健康状态聚合能力。
- **韧性与事务一致性底座**：新增 `graceful`、`idempotency`、`outbox`、`health`、`auditevents`、`identityclient` 与 `natsx` 共享能力，事务审计可自动写入 Outbox。
- **前端底座完善**：权限管理支持树形/列表双视图，补充 Jaeger 入口与主题 cssVar，并将认证页、布局、监控和表格样式拆分为按页面加载的 CSS 模块。

### 变更

- **服务边界收敛**：BPM 不再直查用户表，公共 model、DAO、JWT、middleware、连接池与 API 依赖统一下沉到 `shared/pkg`。
- **数据与运行时升级**：基础设施基线升级至 PostgreSQL 18、Redis 8、NATS 2.12、Traefik 3.7、Prometheus 3.13、Grafana 13、Loki 3.7 与 Jaeger v2；前端升级 Vite 8、Axios 1.19 和 Ant Design 6.5。
- **迁移发布门禁**：增加 schema 拆分、fresh DB 迁移演练、Compose 编排合同和 gRPC buf lint/breaking 检查。

### 修复

- **列表查询重复重载**：`useTableQuery` 稳定等值参数对象与错误回调引用，避免页面传对象字面量或内联失败通知时无限重载、旧响应持续失效。
- **监控服务优雅关停与前端国际化**：恢复可注入上下文的 HTTP 排空路径并补齐公开词典，解除 CI 门禁阻断。
- **边缘证书菜单初始化**：菜单改由迁移单点写入并增加固定菜单 ID 唯一性测试，避免新环境因重复主键启动失败。
- **公开迁移边界**：迁移仅保留公开 BPM/Monitor 基础设施 schema，阻止业务域结构进入脚手架。
- **后台任务与事务审计**：修复任务心跳表兼容和 Outbox 回调污染 GORM Statement 导致的事务写入失败。
- **构建与发布链**：修复 monitor 镜像上下文、前端上传目录、国际化门禁和文档站构建依赖问题。

### 安全

- **边缘证书私钥保护**：ACME 账户密钥与证书私钥采用 AES-256-GCM envelope 加密；导出要求独立权限、密码+TOTP 二次验证、单次短时 proof 与同步审计，并禁止网关头伪造平台管理员身份。
- **生产密钥与服务通信**：增加容器密钥文件读取、密钥强度检查、Consul ACL 与可强制的 gRPC mTLS 策略，附带生产安全自检和 SLO 探针。
- **供应链加固**：升级 Vite、esbuild、PostCSS、nanoid 与 `golang.org/x/text`；Dependabot、Code Scanning 和 Secret Scanning 开放告警清零。

### 文档

- **版本与部署口径**：文档、示例与部署页统一指向 `v0.6.0`，并补齐迁移演练、生产安全与边缘证书部署说明。

## [0.5.0] - 2026-08-09

### 新增

- **功能完善六批同步**（2026-08-06 同步自主项目）：
  - **shared 收敛**：`mailer` / `pagination` / `tenant` / `notifyclient` 四包下沉
    `shared/pkg`，monitor/system/audit/file/identity/bpm 等服务的本地副本删除改引
    （pagination/tenant 各 5 份逐字节副本归一；notifyclient 统一走 internalhttp
    连接池 + 5xx/429 退避）。
  - **忘记密码邮件链路**：`POST /password/forgot`（防枚举 + IP 限频）与
    `/password/reset`（token sha256 存库、30 分钟过期、原子消费防重放），邮件配置
    复用 system_settings `notification.email`；迁移 `000060`；前端 login 页「忘记
    密码」入口 + forgot/reset 两页。
  - **审计收尾**：`bpm_process_definition` 接入事务审计（管理面五个写方法补 ctx +
    事务化）；`GET /logs/audit/export` CSV 导出（UTF-8 BOM，上限 5 万行）。
  - **网关加固**：entrypoint 级全局限流（average=100/s burst=200，env 可调）；
    `websecure:443` TLS-ready（无证书自签兜底，ACME_EMAIL 配了即启用 LE）；
    Dashboard 保持 loopback-only。
  - **文件存储配额**：`tenant_packages.storage_quota_mb`（迁移 `000061`，0=不限），
    上传前校验租户已用存储 + 本次大小；`UPLOAD_MAX_SIZE` env 化。
  - **杂项修复**：identity 重置/创建密码 binding min=8 对齐服务端强度校验；
    auth failed-login 事件按请求租户归因；`/monitor/mysql` 页 slow_queries 接真值
    （pg_stat_activity >10s 活跃查询计数）。

- **登录安全批**（2026-08-07 同步自主项目）：
  - **设备指纹采集**：`login_logs.device_id`（首次登录/新设备识别），前端 `X-Device-ID`
    持久化到 localStorage（跨标签页/重启保持一致）。
  - **新设备/新 IP 登录提醒**：audit 服务检测新设备→notify 站内信推送给用户。
  - **IP 级登录失败护盾**：同一 IP 连续失败超阈值触发临时封禁（auth 服务）。
  - **风控修复**：DeviceID JSON tag 缺失致新设备检测失效、IPv6 护盾、OAuth
    device_id 补全、隐私模式告警刷新修复、告警失败标注已提醒、落库失败吞告警修复、
    console 护盾失效修复、数据范围泄漏修复。
  - **IP 归因安全收窄**：forwardedHeaders + TRUSTED_PROXIES 补全（gwbridge
    172.22 收窄到 /32）。

- **基础设施加固**（2026-08-08/09 同步自主项目）：
  - **登录事件 Redis Streams**：auth→audit 登录事件从 Redis pub/sub 迁移到
    Streams，拿回 at-least-once 语义（消费确认 + 持久化）。
  - **观测栈安全**：各服务 metrics/pprof 端口绑 127.0.0.1（不暴露到容器外）；
    nginx frontend 容器降权为非 root 运行。
  - **日志↔追踪联动**：`X-Request-ID` 贯穿 gin context → logger → OpenTelemetry
    span attribute，观测栈资源限制（mem_limit）。
  - **构建收敛**：Dockerfile 参数化统一 + bpm service 追踪补全 `InitTracerFromEnv`。

- **前端依赖更新**（2026-08-07/08 同步自主项目）：
  - react-router-dom 6.30.4→7.18.2（消除 2 moderate 安全告警）
  - npm update 12 个 patch/minor 依赖

- **前端 i18n 国际化**（2026-08-05/06 同步自主项目）：
  - 全站 133 文件硬编码中文迁入 `t()` 层（react-i18next + key=中文原文
    message-as-key，零 zh.json，en.json 渐进词典回落中文）
  - 语言切换机制：antd/dayjs locale、头部按钮、localStorage 持久
  - 门禁 `lint:i18n` 扫描展示位中文不在词典即漏网；extract/check 工具链
  - micro en.json 子集多次重生成（同步主仓新 key，裁剪避业务域禁词）

- **文档**（2026-08-07 同步自主项目）：
  - `docs/CODE_MAP.md`：全项目代码图谱——按模块索引服务/路由/页面/关键文件/依赖关系

## [0.4.0] - 2026-08-04

### 新增

- **监控历史趋势**（2026-08-04 同步自主项目）：monitor 每 60s 用告警同源采集器落
  `monitor_metric_samples`（保留 7 天），新增 `/monitor/metrics/trends`（1h/24h/7d
  降采样）；服务器/数据库/Redis 监控页新增自绘 SVG 趋势图（无第三方图表库），
  服务器页聚合告警摘要与最近事件成监控总览。
- **告警引擎多通道通知 + 静默期**（2026-08-04 同步自主项目）：通知从单一邮件重构为
  `MultiChannelNotifier`——邮件 / 站内信（复用 notify 内部告警端点，micro 不配 env
  自动跳过）/ 企业微信机器人，规则级 `notify_channels` 选择；规则新增
  `silence_until` 静默期（到期前不评估不通知）。
- **告警指标扩展**（同进程）：新增 PostgreSQL 慢查询、Redis 逐出/过期（每秒增量）、
  磁盘 IO 与网络吞吐；迁移 `000055` 同步 metric 白名单 CHECK 约束。

### 修复

- **邀请注册用户名查重按邀请租户**（2026-08-04 同步自主项目）：注册查重此前硬编码
  默认租户，邀请指向其他租户时同名用户漏判（撞租户级唯一索引报 500）或误拒；
  现按邀请所属租户查重，补跨租户用例。
- **邀请注册错误文案回归英文源文**（2026-08-04 同步自主项目）：邀请 token 无效/已用
  时的注册错误信息改为英文，跟随脚手架英文源文约定（此前为中文，会触发源文语言
  守卫测试失败）；同批把 CI 长红的 Auth 测试跟进邀请制语义、补交监控趋势 API 的
  OpenAPI 与前端类型生成物，CI 恢复全绿。
- **告警工作台状态与窄屏布局**（2026-08-04 同步自主项目）：告警概览区分首次加载、
  请求中断和旧数据保留，接口失败不再显示四项真实 `0`；规则与事件列表补刷新失败
  提示和重试入口，并在窄屏将关键指标合并展示、行操作收进更多菜单。
- **服务器监控状态反馈**（2026-08-04 同步自主项目）：主机指标、服务健康与告警概览
  区分首次加载、请求中断、旧数据保留和局部采集不可用；缺失指标显示 `--`，不再
  伪装成绿色健康的 `0% / 0 B`，并补齐窄屏标题、统计与事件布局。
- **异步可靠性收敛**（2026-08-02 同步自主项目）：BPM 终态回调在目标暂未配置时
  保留任务并按退避重试，HTTP 投递跟随 worker 生命周期取消；文件对象或缩略图删除
  失败时保留数据库记录，避免产生失去管理入口的孤儿对象；认证事件发布增加固定并发
  上限，阻塞的 NATS transport 不再导致 goroutine 无界增长。

### 新增

- **服务间短信发送契约**（2026-08-01 同步自主项目）：system-service 新增仅供
  容器内服务调用的租户级短信入口，复用既有渠道、模板、参数校验和发送日志；
  `SYSTEM_INTERNAL_TOKEN` 留空时端点 fail closed，生产环境拒绝弱占位值。

### 安全

- **核心账号与权限表事务审计**（2026-08-01 同步自主项目）：`users`、`roles`、
  `departments` 与 `menus` 四张表本体的单行增删改接入通用 GORM 审计，记录
  actor、tenant 与前后快照，审计写入失败时与业务变更一并回滚；密码、TOTP 与
  恢复码等敏感字段递归脱敏，缺失归因、租户、事务或无法证明写入范围有界时
  fail closed。关联表与 Raw SQL 仍不在本批审计覆盖范围。

- **审计日志租户归属与隔离修复**（2026-08-01 同步自主项目）：auth、identity、
  system、file、monitor 五个基础服务补齐审计模型的 `tenant_id` 映射；创建记录时
  使用请求租户，列表、汇总和筛选统一限制在当前租户，避免审计事件误归默认租户 1
  或管理端读取到其他租户的审计数据。

- **PostCSS 构建链高危公告补修**（2026-07-30 同步自主项目）：Vite 间接依赖
  `postcss` 从 8.5.17 升至 8.5.25，修复 GHSA-r28c-9q8g-f849；CI 与定时安全
  扫描改为审计包含 devDependencies 的完整依赖树，避免漏掉构建供应链漏洞。
- **密钥回显、操作日志与网关身份头加固**（2026-07-30 同步自主项目）：系统设置
  对嵌套敏感字段统一掩码，保存回传掩码时恢复旧值，避免密钥回显或把占位符写入
  数据库；5 个基础服务的操作日志改为共享递归脱敏，非法/截断 JSON 按整段隐藏；
  ForwardAuth 注入去重排序的权限头（super_admin 压缩为 `*`），Traefik 在鉴权前
  清除客户端伪造的全部 `X-Auth-*` 头，并限制权限头最大 16KB。
- **前端路由依赖高危公告处置**（2026-07-30 同步自主项目）：管理端锁定
  `react-router-dom 6.30.4`，避开当前 `7.x` RSC 动作处理的高危 CSRF 公告；本项目
  仅使用 BrowserRouter SPA 的稳定 Library API，构建与 lint 通过，生产依赖审计
  high/critical 清零；CI 与定时安全扫描统一按 high 阻断，并删除旧公告的 npm/Trivy
  临时放行规则。

- **多租户隔离与无鉴权下载修复**（2026-07-29 同步自主项目）：部门树缓存键补租户
  维度（原全局单键会跨租户串数据）；角色删除后按受影响用户失效角色码缓存；在线
  用户按租户建索引且索引键补 TTL（volatile-lru 下原永不淘汰）；file `/uploads`
  直链收口——对象 key 补 crypto/rand 随机段、访问改 HMAC-SHA256 签名 URL（新增
  `UPLOAD_URL_SIGN_SECRET` / `UPLOAD_URL_SIGN_TTL_SECONDS`，留空回退 JWT_SECRET）；
  tenant 兜底插件补注册 system/audit/file。**行为变更**：`/uploads` 裸直链一律
  404，须经 API 下发的签名 URL 访问。

### 性能

- **会话鉴权缓存与请求路径收敛**（2026-07-29 同步自主项目）：console_session 改
  Redis 缓存 + last_seen 写节流（命中后每请求 0 次 DB 查询，原 3 查 1 写）；
  admin/super_admin 数据范围短路复用角色码缓存；monitor 操作日志批量写；identity
  用户导出 keyset 分页流式 xlsx；system 字典去 N+1 加缓存；users/sms_logs 补列表
  复合索引（迁移 000031）；前端轮询接后台标签页停表与可见性暂停。
- **构建提速**（2026-07-29 同步自主项目）：7 个服务 Dockerfile 依赖层只拷
  go.mod/go.sum + BuildKit cache mount，增量构建分钟级降到秒级；`ARG MAIN_SRC`
  双源支持本机交叉编译产物直接打包（缺省行为不变）。

### 变更

- **shared 下沉**（2026-07-29 同步自主项目）：monitor 删 5 个本地包改引
  shared/pkg 并补回漂移丢失的错误码；bpm 删 metrics/jobbeat 副本改引 shared
  （构建上下文随之拓宽为 services/）；服务间内部 HTTP 统一走
  shared/pkg/internalhttp（连接池复用 + 5xx/429 退避重试）。

- **系统管理菜单拆组**（2026-07-29 同步自主项目）：原 19 个子菜单全堆在「系统管理」
  下，拆为 系统管理（组织+权限）/ 消息中心 / 日志审计 / 系统工具 四个一级分组。
  子菜单 path/组件/ID/权限码全部不变，仅调整挂载与排序；迁移 000030 幂等重挂已有
  库，seed 与迁移用同一组显式分组 ID（134-136）互相去重，OAuth2 菜单按 path 定位挂入
  系统工具。前端侧栏展开与面包屑分组由「路径首段推断」改为菜单树驱动的祖先链查找，
  分组 key 不再要求是子路径前缀。

### 文档

- **交互式系统架构图**（2026-07-28 同步自主项目）：架构总览中英文页面新增
  Archify 演示，覆盖 React Admin、Traefik、7 个 Go 基础服务、状态层、NATS
  JetStream 与可观测组件，并提供主题切换、导览、链路追踪和全屏查看。

### 样式

- **主题语义颜色变量层**（2026-07-28 同步自主项目）：新增明暗两套
  `--c-*`、文字层级与容器背景变量；BPM 时间线、统计卡和流程设计器不再写死
  Ant Design 旧默认色，亮色主题下自动使用更深的高对比度色值。登录页同步收紧
  表单玻璃底色、输入框边界和辅助文字对比度，桌面与移动端信息层级更稳定。

### 修复

- **BPM 终态回调不再因重启丢失**（2026-08-01 同步自主项目）：审批终态与
  回调任务在同一数据库事务提交，后台 worker 通过 `SKIP LOCKED` 支持多副本安全
  抢占，并具备租约恢复、指数退避和失败耗尽留痕；移除原进程内 goroutine 长时间
  等待，服务滚动更新后未完成的回调仍可继续投递。

- **CI 全链路门禁恢复**（2026-07-30 同步自主项目）：重新生成 monitor 的 OpenAPI
  与 TypeScript 契约，补齐任务日志和调度目标接口；修正 monitor 静态检查问题；菜单
  拆组迁移改用未被 identity sequence 占用的分组 ID 并重置序列，避免全新数据库在
  迁移阶段因主键冲突退出。

- **数据范围 SQL 的 MySQL 反引号**（2026-07-27 同步自主项目）：`ApplyOwnerScope`
  生成的子查询写作 ``user_id IN (SELECT `id` FROM `users` ...)``，而全部服务都是
  postgres 驱动——反引号在 PG 是标识符语法错误，数据范围为部门/部门树/自定义档的
  用户查操作日志列表会直接失败。改为裸列名，各服务 sql/plugin/cache/dao 测试期望同步。

### 性能

- **一批后端性能同步**（2026-07-27 同步自主项目）：
  - 连接池收敛：6 个配置服务默认 `MaxOpenConns 100→10 / MaxIdleConns 10→5` 并新增
    `DB_MAX_OPEN_CONNS` / `DB_MAX_IDLE_CONNS` 环境变量覆盖（`.env.example` 已记）；
    bpm 裸 `gorm.Open` 补 `connpool.go` 护栏（database/sql 默认 MaxOpen 无上限）
  - GORM 全线开 `PrepareStmt`（语句按连接预编译复用）；`SkipDefaultTransaction`
    刻意不开——取消关联写入隐式事务属语义变更
  - 角色码缓存补齐到 system/audit/file/monitor/auth（此前只有 identity 有，
    这些服务的 super_admin 前置判定仍每请求查库）；`role_cache_test.go` 守卫随行
  - 登录趋势由按天循环 2×COUNT 改整窗一条 GROUP BY；角色/菜单分配权限改批量
    INSERT；operation_logs 列表 `Omit` 掉两个 4KB text 列；操作日志中间件
    GET/HEAD 跳过请求体读取、脱敏挪到响应写出后
  - Redis 增加 `maxmemory 512mb` + `volatile-lru` 护栏（JWT 黑名单等安全键无 TTL
    不受驱逐；AOF 保留）

- **一批前端性能同步**（2026-07-27 同步自主项目）：
  - nginx 开启 gzip（此前产物全量原文传输，JS 体积为压缩后 3-4 倍）
  - `@ant-design/icons` 并成单个长缓存 chunk（此前拆成数十个 1-3KB 碎片，
    进管理台一次触发几十个请求）
  - BPM 流程设计器改 `lazy()` 懒加载，定义列表路由包不再背整个设计器
  - 租户套餐权限 Tree 传 `height` 启用虚拟滚动；角色授权弹窗权限全集模块级缓存
  - 新增 `useVisibilityInterval`：后台标签页暂停轮询（monitor/server 接入）

### 新增

- **监控告警规则闭环**（2026-07-31 同步自主项目）：新增真实 CPU、内存、磁盘、
  PostgreSQL 与 Redis 指标的周期评估，支持 `pending/firing/resolved/error` 状态、
  告警事件留痕、SMTP 通知结果、手动评估 API 及管理页面；迁移 `000032` 同步权限
  与菜单，邮件未启用或无收件人时明确记录为 `skipped`。

- **代码生成器补齐到主项目当前形态**（同步自主项目，补此前遗漏的整代升级）。
  此前本仓的生成器停留在早期版本，缺失分层模板、schema 内省、多对多、字典绑定、
  变更计划与仓库写入。本次整体对齐（约 4200 行新代码 + 1600 行测试）：
  - **产物改为与本仓一致的分层结构**（model / dao / service / api + 前端 api 与
    页面 + 权限迁移共 7 个文件），并会改写四处接线（服务路由、前端路由表、
    侧栏布局、菜单种子）。
  - **新增「写入仓库」交付方式**（`POST /codegen/write`，权限 `system:codegen:write`，
    迁移 `000028`）——**默认全关**：需 `CODEGEN_WRITE_ENABLED=true` 与
    `CODEGEN_REPO_ROOT` 同时显式配置，且调用者为平台管理员。路径侧绝对化 +
    符号链接解析 + 越界一律拒绝，写入走暂存 + 备份 + 加锁。仅建议开发环境启用。
  - **预览/下载改为对着仓库快照算变更计划**，镜像内固化了一份只含接入源文件的
    快照，故开箱即用、无需挂载宿主仓库。为此 system 服务的构建上下文提到
    `microservices` 根（Dockerfile 要拷 web 与迁移目录下的接入文件），并补
    `.dockerignore` 控制上下文体积。
  - 新增多对多关系与字典绑定；文档站代码生成器页（中英）按新形态重写——旧文档
    的「不写入仓库」「产物为 `server/<module>/` 四文件」「不支持字典」等描述均已失实。

- **OAuth2 服务端 B② 收尾：per-client 限流与 JWT 形态 access token**（同步自主项目）。
  客户端两个新字段都有默认值，存量行为不变。
  - **JWT access token（RFC 9068）**：客户端可选 `access_token_format=jwt`，签发
    `typ=at+jwt` 的 RS256 自包含令牌，复用 OIDC 同一把 RSA 密钥与 JWKS——资源
    服务器只需一个密钥源。**两种形态都照旧在库里留行**，introspect 与吊销走
    完全同一条路径；JWT 只是多给了离线验签的选项。代价明说：离线验签方在
    过期前看不到吊销，故 opaque 仍是默认、jwt 客户端应配短 TTL。签名密钥不可用
    时拒绝签发而非静默退回 opaque。
  - **per-client 限流**：token 与 introspect 按 `client_id` 计每分钟配额
    （`token_rate_per_minute`，0=服务端默认 120/min），Redis 滑动窗口，超限返
    429 + `slow_down` + `Retry-After`。落点在客户端认证之后（认证前按请求里的
    client_id 计数等于给了任何人耗尽他人配额的手段，认证前泛洪由服务级 IP 限流
    兜底）；**revoke 刻意不限流**——吊销是安全止损动作；Redis 故障放行。
  - 管理页可视配置两项，迁移 `000027` 两列均带默认值。

### 变更

- **TypeScript 6 → 7**（前端工具链，原生化大版本）。适配面只有
  `tsconfig.app.json`：移除已删除的 `baseUrl`（TS5102）与配套的
  `ignoreDeprecations: "6.0"`，`paths` 的 `@/*` 补前导 `./`（TS5090 起
  非相对路径不再允许）。别名解析行为不变，vite 侧 alias 独立配置不受影响；
  二开者若自定义过 `paths`，升级时需同样补前导 `./`。

### 文档

- **文档站新增「API 参考」页**（中英，参考区首位入口）：调用总则（网关入口 /
  Bearer 认证 / 响应信封 / 分页）+ 六个模块端点速查的汇总跳转 + OpenAPI 3.1
  契约在线浏览（Scalar 交互式页面直读仓库 main 的 `openapi.json`，与代码
  永远同步；Scalar 版本钉死不追 latest）。如实标注契约当前覆盖
  monitor + common，其余服务以模块页端点表为准。

- **README 顶部新增微信交流群入口**：放回群二维码（新增
  `docs/screenshots/wechat-group.png`），欢迎扫码加群交流使用与开发。

- **文档站与演示站补齐近期能力说明**：`observability` / `audit` 模块（中英）新增
  monitor 内置告警规则引擎（阈值规则、状态机、SMTP 邮件通知、规则与事件管理页）
  与核心权限表事务审计 + 租户隔离说明；在线 Demo 补「告警管理」菜单与规则/事件
  假数据（覆盖 ok/pending/firing/error 状态）；README 功能矩阵扩充告警与短信条目。

- **文档站新增「前端开发」分组**（中英各 7 页）：架构总览、请求层与 API 封装
  （信封解包 / 401 单飞无感刷新 / silent）、路由与权限（lazyLoad / usePermission /
  route-permissions）、页面开发规范（列表页三件套 / 公共组件）、状态管理、主题与
  样式、演示模式（假数据 adapter 与补数据步骤）；架构与二次开发指南加交叉链接。

## [0.3.0] - 2026-07-26

### 新增

- **官方镜像双架构**（同步自主项目）：`release.yml` 补 QEMU，`platforms` 加
  `linux/arm64`——arm64 云机与 Apple Silicon 自本版起可直接拉官方镜像部署，
  不再被迫本地构建（代价是发版构建时长约翻倍）。
- **审计日志保留策略**（同步自主项目）：`AUDIT_LOG_RETENTION_DAYS` 按天数周期
  自动清理操作/登录日志（默认 0=关闭，绝不隐式删数据；`audit_logs` 是合规取证
  面，刻意不在自动清理范围）。后台任务没有租户上下文，直接走既有清理链路会
  回落默认租户漏删其余租户——DAO 为此新增显式命名的跨租户方法（保留策略专用，
  租户闸门本身不动）；每轮经 jobbeat 上报任务中心心跳（`audit.log_retention`），
  失败标 error。

### 安全

- **grpc 升至 1.82.1**（同步自主项目）：消除 GHSA-hrxh-6v49-42gf（HIGH，xDS
  RBAC 与 HTTP/2 漏洞），6 个模块的 indirect 依赖统一升级。govulncheck 判定
  漏洞符号不可达，但 trivy 门禁按设计拦截"有修复版的 HIGH"，升级后 PR 的
  CI 全部解堵。
- **bpm 依赖升级：x/crypto 0.54、x/net 0.56**（同步自主项目）：消除 2026-07-25
  当天新披露的 ssh/agent/knownhosts（CVE-2026-39828 等，含未授权命令执行）与
  x/net html/idna 系列 HIGH——bpm 是仓内唯一低于修复线的模块，其余本就 ≥0.52/0.55。
- **bpm 弱凭据名单对齐 auth/monitor 口径**（同步自主项目）：补齐 aws/access-key
  系 8 个条目与 `minioadmin`/`secret-key`/`secretkey`，并新增 `dev-` 前缀兜底
  ——生产环境下 dev-xxx 形态的 token 一律视为占位符，经 sanitize 归零后由
  使用点 fail closed（此前只逐个枚举，换个名字就漏）。

### 文档

- **文档站充实**：RBAC / 多租户 / 审批流 / 代码生成器四个模块页扩写为操作走查级
  ——接口与权限码速查表、数据范围六档、任务动作约束、Excel 导入导出、套餐约束
  语义、类型映射等，事实均自代码提取；顺带修正两处与实现不符的旧描述（代码
  生成器并无「组件类型」可配，控件按列类型自动推断；产物为 model/store/handlers/
  routes，无独立 service 层）。新增「审计日志」模块页、「常见问题 FAQ」与
  「版本升级」（含 0.1.0→0.2.0 注意事项）三个页面。中英两条线同步更新。
- **部署文档跟上 v0.2.0**：生产部署页（website 与 `docs/deployment.md` 同源）新增
  「方式 A · 拉官方 ghcr 镜像」（`IMAGE_PREFIX`/`IMAGE_TAG` 用法、amd64-only 说明），
  升级/回滚章节改为镜像版本切换优先；中英首页与部署页版本口径更新为 `v0.2.0`。

## [0.2.0] - 2026-07-26

### 新增（工程化）

- **发布流程与供应链扫描**（同步自主项目）：新增 `release.yml`（tag `v*` 触发 →
  SemVer 与 CHANGELOG 门禁 → Go/前端/契约三条门禁 → 8 个镜像推 ghcr.io →
  建 GitHub Release；镜像双 tag `vX.Y.Z` + `sha-<7位>`，`latest` 仅非预发布时更新，
  服务清单由 `docker compose config --format json` 现算而非硬编码）、
  `security-scan.yml`（govulncheck 按模块跑，第三方符号级可达才阻断、stdlib 与
  非符号级只告警；trivy 只对 HIGH/CRITICAL 且上游已有修复版本阻断）、
  `dependabot.yml`（gomod / npm / github-actions / docker，weekly）。
  trivy 刻意不用 `aquasecurity/trivy-action`——2026-03 该 action 的 76 个 tag 曾被
  强推为窃取 runner secret 的恶意版本，改跑固定版本官方镜像。
- **镜像名版本化**：compose 里每个可构建服务显式声明
  `${IMAGE_PREFIX:-go-admin-kit}-<服务名>:${IMAGE_TAG:-latest}`，两变量都不设时
  与旧推导名完全一致（本机开发 / CI bake / ops 脚本零改动）。
- **CI 补 `shared-module` 与 `bpm-service` 两个门禁**：`shared` 是 8 个服务共用的
  公共库（metrics/logger/response/jobbeat/mask/iploc），改坏了全线崩却一直没有门禁。
- **CI 的 Go 版本抽成顶层 `env.GO_VERSION`**，升版本只改一处；`setup-buildx-action`
  与 `upload-artifact` 同步升到当前主版本（后者 v4 已是 Node 20 弃用线）。

### 安全

- **Go 工具链升 1.26.5**（同步自主项目）：`go.work` 与 9 个模块加 `toolchain go1.26.5`。
  刻意不抬高 `go` 语言版本指令——那是使用者的最低要求，抬高会强迫下游全部升级，
  而消除 stdlib 漏洞只需用新工具链编译。实测 govulncheck 在 `services/shared` 上
  由 3 条 stdlib 符号级可达降为 0 条（`crypto/tls` 需 1.26.5，1.26.4 不够）。
- **bpm 生产配置强校验**：`APP_ENV=production` 下 `JWT_SECRET`（<32 位或占位符）与
  `DB_PASSWORD`（空/弱值）拒绝启动；其余内部 token 不阻断启动，改为在使用点
  fail closed 并打 WARNING——`BPM_INTERNAL_TOKEN` 缺失或为占位符时 `/internal`
  端点一律 503，绝不拿公开的开发占位符当真凭据校验。占位符判定用 `dev-` 前缀兜底。
- 清掉 compose 中 alertmanager 的 `NOTIFY_INTERNAL_TOKEN` 开发占位符默认值，
  让"没配"就是没配，不再静默注入一个人尽皆知的 token。

### 修复

- 认证与监控契约：加固刷新协调并完善 OpenAPI 生成链路（即 `v0.2.0-rc.2` 的候选期修复）。

### 文档

- 文档站新增「更新日志」页（中英各一个导航入口），经 `@include` 直读仓库根
  `CHANGELOG.md`——与 `release.yml` 抽取的 Release notes 同一来源，发版后
  GitHub Release、文档站、仓库三处日志天然一致，无需维护第二份。
- `CONTRIBUTING.md` 技术栈订正 Go + Vue → **React**；启动流程改为 `make compose-up`
  （数据栈在独立 infra compose，只起应用栈会失败）；移除仓库内不存在的 `monolith/` 引用。
- `SECURITY.md`：`MYSQL_ROOT_PASSWORD` → `DB_PASSWORD`、MySQL → PostgreSQL；
  新增「已知边界」显式声明**未实现 CSRF 防护**（纯 Bearer + SPA，改用 cookie 承载
  token 需自行补齐）；补生产自校验的分服务准确口径。
- 新增 `CODE_OF_CONDUCT.md`（Contributor Covenant v2.1 中文版）。
- README 中英两版：服务数订正为 7 个 Go 服务进程，补行为准则与收录范围链接。

0.2.0 正式版相对 0.1.0 的完整范围 = 本段落 + 下方 [0.2.0-rc.1] 段落。

## [0.2.0-rc.1] - 2026-07-24

### 新增（运维管理面）

- **运维管理面：任务中心 + 服务健康总览 + 告警闭环**（同步自主项目）：
  ① 任务中心——新表 `ops_job_heartbeats`（迁移 `000026`）+ `shared/pkg/jobbeat`
  上报包（无侵入嵌入现有循环）+ monitor `/monitor/jobs/heartbeats` 聚合读取
  （`stale = 超 2 倍间隔`）+ 定时任务页新增「服务任务心跳」卡片，本进程 cron
  与进程外分布式任务同页可见。
  ② 服务健康总览——monitor `/monitor/services` 并发探测底座服务 `ready`
  (3s 超时，`MONITOR_HEALTH_EXTRA` 可加网外目标)，服务器监控页新增「微服务
  健康」卡 10s 自刷。
  ③ 告警闭环——`node_exporter` 主机指标 + Prometheus 告警规则（服务 down /
  磁盘 <15% / 内存 >92% / 5xx 陡增，`for 3m` 吸收滚动更新）+ Alertmanager
  分组去抖/恢复通知/宕机抑制错误率告警（`webhook` 通道，token 启动时 sed
  注入模板不进 git）；Demo 侧补三端点假数据含超期示例，方便无后端也能预览。

- **审批引擎加签 / 委派（M3+ 收尾）**（同步自主项目）：待办详情增加「加签」
  与「委派」两个动作——加签在当前节点动态插入前置或后置审批人（不改流程
  定义），委派把待办转派给他人代办（原受理人可撤回、可见性覆盖发起人/受理人/
  委派方三视角）。BPM 侧持久化 `bpm_task_delegations`（迁移 `000027`），
  identity 侧无变更；前端待办中心加两个操作条目、列表加委派标记。

### 安全

- **登录态并发刷新加固**：前端在同一页面内复用刷新请求，优先通过 Web Locks 非阻塞获取跨标签页锁；
  不支持 Web Locks 时使用 IndexedDB 原子租约，只有 IndexedDB 不可用才降级到 `localStorage` 最佳努力租约，
  避免并发消费同一个 refresh token。服务端用 Redis 原子消费令牌 ID，只有一个并发请求能成功轮转，
  另一个明确收到已吊销错误；刷新请求增加 15 秒超时。补充跨请求回归测试与 Playwright 场景测试。
- **OAuth2/OIDC 安全评审修复**（同步自主项目）：三方对抗性审查后的一批加固——① OIDC 签名
  私钥（RSA）禁止经通用 `system-settings` API 读出/改删（新增保护名单，list 读取遮蔽为
  `{protected:true}`），杜绝拿到私钥后伪造任意用户 id_token 的"通杀"面；② `introspect`
  限定只能内省调用方自己签发的 token（`token.client_id != caller` 返回 `{active:false}`），
  堵住跨 client/跨租户元数据泄漏；③ refresh 旋转检查 `RowsAffected` 防并发双花，检测到已吊销
  refresh 被复用即吊销整个令牌族（OAuth Security BCP）；④ `redirect_uri` 注册加 scheme 白名单
  （拒 `javascript:`/`data:`）；⑤ `invalid_client` 错误文案统一 + dummy bcrypt 抹平 client
  存在性时序 oracle。附 14 条 service 层安全单测。

### 新增

- **OAuth2 服务端 OIDC（M2）**（同步自主项目）：在 OAuth2 服务端上补齐 OpenID Connect——
  `openid` scope 签发 RS256 `id_token` + `/.well-known/openid-configuration` 发现文档 +
  `/oauth2/jwks` 公钥端点，第三方用现成 OIDC 客户端库即可对接 SSO。`id_token` 用独立
  RSA-2048 密钥（不碰 console 的 HS256），私钥自动生成后持久化在 `system_settings`
  （多副本共享、`kid` 稳定），第三方靠 JWKS 验签无需共享密钥；`nonce` 透传绑定；走路径式
  issuer（`${OIDC_ISSUER_URL}/api/v1/oauth2`）故网关零改动。设计见 `docs/design/oauth2-server.md` §10。

- **全服务 /metrics 可观测**（同步自主项目）：`shared/pkg/metrics` 零依赖 Prometheus
  指标包（HTTP 计数/错误/延迟直方图 + Go runtime + DB 连接池），auth/identity/system/
  audit/file 一行接入，bpm（独立构建上下文）持 `internal/metrics` 同源副本；Prometheus
  新增 `go-admin-kit-services` 抓取任务（service 标签聚合），Grafana 预置「服务概览」
  看板（QPS/错误率/P95/在途/goroutine/内存/连接池）。`/metrics` 仅容器网络内可达，
  网关不路由；`METRICS_ENABLED=false` 可关。

- **部门主管选人**（同步自主项目，补齐 BPM M2 缺腿）：部门管理支持指定主管用户
  （`departments.leader_user_id`，迁移 `000025`），审批流「部门主管」规则据此解析
  审批人——此前引擎已读该列但 identity 侧未建列，全新部署走 dept_leader 规则会
  解析报错，本次补齐迁移 + 模型 + 接口 + 前端选人表单。

- **Compose 双栈拆分**（同步自主项目）：有状态服务（PG/Redis/NATS/MinIO）独立为
  `docker-compose.infra.yml`（project `go-admin-kit-infra`），应用栈任意 down/up/rebuild
  不再触碰数据；两栈经外部网络 `go-admin-kit-net` 互通。新增 `make infra-up/infra-down`，
  `make compose-up` 自动先起数据栈；migrate job 改有界重试（跨栈无法 depends_on PG 健康）。
  升级注意：首次切换需先创建共享网络（`make compose-up` 已内置），volume 名不变、数据零迁移。
- **file-service 对象存储直链**（同步自主项目）：`/uploads` 在 `UPLOAD_STORAGE_TYPE=minio/s3`
  下由 file-service 动态回源（对象存储优先、本地磁盘兜底存量），URL 形态不变、桶无需公开——
  多副本/多节点部署的前置能力，默认 `local` 行为不变。
- **Kubernetes 部署指南**（`docs/deploy-k8s.md`）：Compose→K8s 映射表、Service 命名沿用
  容器名实现环境变量零改动、migrate Job、Deployment/probes 模板、Traefik
  IngressRoute+ForwardAuth 平移、k3s 起步与迁移实操顺序。

- **OAuth2 授权服务端**（同步自主项目）：应用管理 + `authorization_code`（公开客户端强制
  PKCE S256）/`refresh_token`（旋转）/`client_credentials` 三种授权模式 +
  `/oauth2/{authorize,token,introspect,userinfo,revoke}` 协议端点 + 授权确认页。令牌以
  SHA-256 哈希入库、`redirect_uri` 精确匹配、`client_secret` 一次性回显；协议端点走 RFC
  裸 JSON、授权与管理面走仓内封装。落在 auth-service，迁移 `000024`，权限码
  `system:oauth2-*`，设计见 `docs/design/oauth2-server.md`。

### 修复

- **在线 Demo**：仪表盘因假数据返回形状不符崩进错误边界（`/notices/active` 应返回裸数组而非
  `{list}` 包装；`menus/tree`、`departments/tree` 一并修正）；GitHub Pages 部署改为按路由
  预渲染 `index.html`，深链接直接返回 200，`404.html` 仅兜未知路径

### 新增

- **同步自主项目：IP 归属地 + 代码生成器树表/主子表 + 租户套餐 + 审批流 M1**：
  IP 归属地（cbd253f）——`shared/pkg/iploc` 离线库（ip2region.xdb 运行时下载、
  不进 git），登录日志与在线用户两处接入解析归属地，`scripts/download-ip2region.sh` 配套；
  代码生成器树表/主子表（3d74003）——在单表基础上新增「树表 / 主子表」两种生成模式，
  单表逐字节回归测试保持通过；
  租户套餐（0bb7fd4）——套餐＝权限包，租户绑定套餐后租户内角色分配权限必须 ⊆ 套餐，
  越界分配拦截；`tenant_packages` 表与 `tenants.package_id`（迁移 000022），菜单 29、
  权限点 `system:tenant-package:*`、web 路由 / 侧栏 / 面包屑补齐；
  审批流 M1（31d8942）——新增 **bpm-service**（流程定义版本化、实例单游标推进、
  会签 / 或签、行锁防并发、空候选人三兜底、终态 HTTP 回调、AutoMigrate 自管五表），
  审批中心前端（仿钉钉纵向卡片流设计器、流程定义、待办中心、我发起的、可复用时间线组件），
  菜单 35-38（审批中心分组）、权限点 `bpm:definition:*`（迁移 000023）、compose 新增
  bpm-service 与网关规则；四模块均接入在线 Demo 假数据。
  下游适配：bpm 走 Bearer JWT 自校验（不挂 ForwardAuth，与其它业务路由一致），
  notify 中性化（`NOTIFY_API_BASE` 默认空、未配则静默跳过），剥除全部 CRM / 合同接入与
  业务词引用（发起 / 反查 / 预置类型改为通用示例 `demo_expense`）
- **同步自主项目：短信管理 + 错误码管理 + 岗位管理**：
  短信管理（system）——渠道 / 模板 / 发送日志三 Tab，发送器可插拔（debug 联调直通 /
  阿里云 / 腾讯云，均无 SDK 依赖），密钥读时脱敏、更新占位保留，权限点
  `system:sms-*`（迁移 000019/000020）；
  错误码管理（system）——错误码 → 对外文案在线改，30s TTL 热生效，字典 / 公告两处
  接入示例，权限点 `system:errcode:*`（迁移 000018）；
  岗位管理（identity）——`sys_posts` / `sys_user_posts` 表（迁移 000021），岗位 CRUD
  （code 租户内唯一、有用户关联拒删），用户建改可带 `post_ids`、列表 / 详情带岗位摘要，
  权限点 `system:post:*`；网关按新路径分发（sms / error-codes → system，posts → identity），
  三页面均接入在线 Demo 假数据
- **代码生成器**（同步自上游完整版）：系统管理 → 代码生成，选表配字段一键生成
  CRUD 前后端起步包（Go model/store/handlers/routes + React 列表页 + axios api + 菜单 SQL），
  支持分文件预览与 zip 下载；权限点 `system:codegen:list|generate`（迁移 000017）

### 文档

- **审批流引擎设计方案**：`docs/design/bpm-approval-flow.md` 随引擎同步自上游
  （置顶脚手架适配说明：本仓只含引擎本体，文中 CRM 场景为上游叙事参考、不在本仓；
  notify 未配置时站内信静默跳过）；服务清单（PRODUCT_LINES / README 中英）补
  bpm-service 与「7 个 Go 服务 + shared 公共库」口径；部署指南补 IP 归属地离线库（ip2region.xdb）下载步骤

### 清理

- 剔除脚手架残留的 AI/IM/CC 引用与业务迁移（`ai_*` 表迁移、AiMarkdown、imContact、
  设置页 AI/呼叫分组、仪表盘业务快捷入口）

## [0.1.0] - 2026-07-18

微服务脚手架首个版本，只含平台无关的基础设施服务。

### 基础设施

- **认证鉴权**：登录（验证码 / TOTP 两步）、JWT Access/Refresh 轮转与吊销、OAuth（GitHub / 微信）、登录限流
- **RBAC**：用户 / 角色 / 权限 / 部门 / 菜单，角色数据范围（全部 / 部门及以下 / 仅本人）
- **多租户**：共享库 + `tenant_id`，登录带租户码，租户 CRUD 与网关头透传
- **系统管理**：字典、公告、系统设置（数据库热配置，控制台改完即生效）、在线用户、文件上传（MinIO / 本地）
- **审计**：登录日志 / 操作日志 / 审计日志，NATS 登录事件持久消费
- **监控**：服务器 / PostgreSQL / Redis / 定时任务监控，健康检查，Prometheus metrics，可选 OTel + Jaeger 链路
- **微服务架构**：Traefik 网关 + ForwardAuth 统一验签（业务服务只信任网关注入的 `X-Auth-*` 头），
  auth / identity / system / audit / file / monitor + shared 按域拆分，goose 版本化迁移，
  OpenAPI 3.1 契约（CI 漂移校验）
- **前端**：React 19 + Ant Design 6，深空暗色 / 白蓝亮色双主题，玻璃拟态视觉

### 工程化

- GitHub Actions：各服务独立 test+vet、前端 lint+build+audit、OpenAPI 契约漂移校验、
  迁移彩排、compose 集成冒烟（API smoke + Playwright E2E 经网关）
- pre-commit 密钥扫描钩子（`scripts/install-git-hooks.sh` 启用）
- 运维脚本（`scripts/ops/`）：PG 每日备份、磁盘清理、日志轮转、镜像回滚，`install-ops-cron.sh` 一键装 cron
- Docker Compose 一键启动全栈；宿主机端口默认只绑 loopback

[0.1.0]: https://github.com/SuperiorChuo/gopherforge/releases/tag/v0.1.0
[0.2.0-rc.1]: https://github.com/SuperiorChuo/gopherforge/releases/tag/v0.2.0-rc.1
