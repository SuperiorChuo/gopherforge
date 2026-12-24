---
title: "FreeSWITCH 呼叫中心"
description: "GopherForge v2.5.0 呼叫中心全栈架构指南：Kamailio SBC + rtpengine + 无状态多节点 FreeSWITCH 集群、cc-service Redis Pub/Sub 跨副本 WS 广播与选主 HA、通话质量加固（000098）、实时 AI 语音副驾驶（000099）、分布式 ACD 与预测外呼（000100）、AI 语音机器人（000101）与多租户 SIP 域（000103）。"
---

# FreeSWITCH 呼叫中心

GopherForge 呼叫中心由控制面 **`cc-service`**（默认端口 `8089`，数据表归属 `cc_svc` Schema）与独立部署的媒体边缘栈 **`freeswitch-cc/`**（Kamailio 5.8 SBC + `rtpengine` + 无状态 FreeSWITCH 媒体节点 + Go `control-api`）构成。在 `v2.4.0` 中，呼叫中心完成了覆盖控制面、实时语音 AI、自研分布式 ACD 与预测式外呼、AI 语音机器人及多节点 SBC 集群的 **Phase 0–4 五阶段全面升级**，在保持单节点零回归兼容的同时，支持多节点水平扩展与多租户 SIP 域隔离。

## 架构全景与信令/媒体流

```mermaid
flowchart LR
  Clients["WebRTC WebPhone / SIP 话机 / 运营商 SIP Trunk"]
  SBC["Kamailio 5.8 Edge SBC (UDP/TCP 5060 · TLS 5061 · WSS 7443)"]
  RTP["rtpengine 媒体锚定 (DTLS-SRTP ↔ RTP · NAT 穿透)"]
  FS["无状态 FreeSWITCH 集群 (mod_xml_curl · JSON ESL · mod_audio_stream)"]
  CtrlAPI["freeswitch-cc control-api (:8090 · 多节点 ESL 池)"]
  CC["cc-service 控制面 (:8089 · ACD / Dialer / VoiceGW / VoiceBot)"]
  Infra["Redis (ACD 队列/状态/选主) · PostgreSQL (cc_svc) · MinIO/S3 (录音归档)"]
  Kernel["AI Agent Kernel / 知识库 / 工单 / 通知中心"]

  Clients -->|"SIP / WSS 信令"| SBC
  Clients -.->|"SRTP / RTP 媒体"| RTP
  SBC -->|"dispatcher 探测与路由"| FS
  SBC <-->|"ng 协议 :22222"| RTP
  RTP -.->|"RTP 媒体"| FS
  FS <-->|"xml_curl / JSON ESL / bgapi"| CtrlAPI
  FS -->|"mod_audio_stream (HMAC-SHA256 WS)"| CC
  CtrlAPI <-->|"REST (X-CC-Token) / Webhook (HMAC)"| CC
  CC --> Infra
  CC <-->|"SSE 工具调用 / 知识库检索 / 自动建单"| Kernel
```

| 边界 | 安全与解耦机制 | 说明 |
|------|----------------|------|
| 边缘接入 → 媒体集群 | Kamailio `pike` + `htable` + `topoh` + `dispatcher` + `rtpengine` | 拦截 SIP 扫描与洪泛攻击、隐藏内网媒体节点拓扑、主动探测并故障转移，同时完成 WebRTC DTLS-SRTP 与 SIP RTP 媒体互通 |
| 控制面 → 媒体面 | `CC_FS_API_BASE` + `X-CC-Token` | 媒体栈独立 Compose/Swarm 编排、可独立升级；未配置 `CC_FS_API_BASE` 时 fail-closed，不伪造数据 |
| 媒体面 → 控制面 | `X-CC-Signature`（HMAC-SHA256）+ `CC_CDR_AUTH` / `CC_CID_AUTH` | Webhook、话单直投（`/cdr`）与来显反查（`/cid`）在生产缺密钥时一律返回 `503` |
| 实时音频流 WS | `GET /api/v1/cc/internal/voice-stream`（HMAC-SHA256 签名） | FreeSWITCH `mod_audio_stream` 推流至 `cc/internal/voicegw`，强制校验签名并受 `CC_VOICE_MAX_STREAMS` 并发上限约束 |
| 实时弹屏 WS 与多副本 HA | `POST /api/v1/cc/ws/ticket`（Redis 跨副本 60 秒一次性防重放票据）+ Redis Pub/Sub `cc:hub:events` | 避免长期 JWT 暴露在 URL；`v2.5.0` 起 `cc/internal/hub` 通过 Redis Pub/Sub 带 `instanceID` 防回声扇出跨副本坐席弹屏与状态推送，后台外呼/结算/归档任务由 `leader.RunSingleton` 选主，全面解锁 `replicas: 2+` 无单点运行 |
| 边缘阻断与租户隔离 | `internal-api-deny` + `CC_DB_SCOPE=strict`（`dbscope.Tenant` vs `dbscope.Worker`） | Traefik 边缘阻断外部探测 `/api/v1/cc/internal/voice-notify*`；数据库以 `gak_rt_cc` 强制 `FORCE RLS` DefaultDeny，后台结算重试、转写/归档、预测外呼与账单任务显式走 `dbscope.Worker` |

## v2.4.0 五阶段核心架构升级（Phase 0–4）

### Phase 0：控制面与通话质量加固（迁移 `000098`）

- **JSON ESL 全事件、重启对账与 `bgapi`**：`control-api` 升级为 JSON 格式全量 ESL 事件订阅，持续追踪 FreeSWITCH `Core-UUID`；当媒体节点重启触发 `Core-UUID` 变更时自动执行在途通话对账并关闭幽灵通道；高耗时通道操作统一经 `bgapi` 异步下发，避免阻塞 ESL 主事件循环，并暴露 `FreeSWITCHESLEventsDropped` 队列丢弃指标。
- **全量无状态 `mod_xml_curl`**：FreeSWITCH 通过 `xml_curl.conf.xml` 将 **`directory`**（分机鉴权）、**`configuration`**（网关/IVR/队列/会议室/响铃组）与 **`dialplan`**（时间路由与动态拨号计划）三类配置统一经 BasicAuth 向 `POST /v1/fs-xml` 实时拉取；SIP 密码不再落盘磁盘 XML，命中未找到时安全回退静态默认配置。
- **逐通话 RTP 质量遥测与中继报表**：迁移 `000098_cc_quality_recording_compliance.sql` 为 `cc_calls` 新增 `mos`、`jitter_ms`、`packet_loss_pct`、`pdd_ms`、`hangup_disposition` 与 `gateway_name` 字段及复合索引 `idx_cc_calls_tenant_gw_started`；提供按中继网关聚合的质量看板接口 `GET /api/v1/cc/reports/quality`、话单页 MOS 质量徽章，以及 Prometheus/Grafana 告警规则（`FreeSWITCHLowCallMOS` 平均 MOS `< 3.5`、`FreeSWITCHHighPacketLoss` 丢包率 `> 5%`）。
- **统一双声道录音、隐私暂停与合规归档**：默认启用双声道立体声录音（`RECORD_STEREO=true`），支持通话中针对敏感信息（如支付/身份证号）随时执行隐私暂停与恢复（`POST /api/v1/cc/calls/:uuid/recording/pause` 与 `resume`，记录 `recording_paused`）；挂机后由后台归档 Worker 异步上传至 MinIO/S3（落库 `recording_storage_key`、`recording_sha256`、`recording_size_bytes` 与默认 90 天保留期 `recording_expires_at`），播放接口完整支持 HTTP **`Range` / `206 Partial Content`** 拖拽流式播放。
- **WebRTC RFC 临时 TURN 凭据与 RTP 端口对齐**：`GET /api/v1/cc/webphone/config` 支持按 RFC TURN REST 规范基于 `CC_TURN_SECRET` 动态签发 HMAC-SHA1 临时 `coturn` 凭据（默认 TTL `3600s`），助 WebPhone 穿透 4G 与严格对称 NAT；`switch.conf.xml` 通过 `CC_RTP_START_PORT` / `CC_RTP_END_PORT` 与容器/宿主机 UDP 端口映射精确对齐（bridge 默认 `16384–16484`，hostnet 默认 `16384–32768`）。

### Phase 1：实时 AI 语音流与坐席副驾驶（迁移 `000099`）

- **`mod_audio_stream` 双声道推流与隐私联动**：媒体栈按需编入 `mod_audio_stream`（`ENABLE_AUDIO_STREAM=1`），在接通或手动触发时（`POST /api/v1/cc/calls/:uuid/voice-stream/{start,stop}`）将双声道 PCM16LE 音频（`stereo`，L=客户 / R=坐席，支持 `8k` / `16k`）通过 **HMAC-SHA256 签名 WebSocket** 推送至 `GET /api/v1/cc/internal/voice-stream`；当坐席触发 `recording/pause` 时，音频推流自动同步暂停并在 `recording/resume` 后恢复，确保隐私零泄漏。
- **`cc/internal/voicegw` 实时分轨、VAD 与三家可插拔流式 ASR**：
  - 实时语音网关对双声道流执行分轨去交织与 **20ms RMS 能量 VAD**（保留前滚帧并支持静音挂起与最大分片兜底），受 `CC_VOICE_MAX_STREAMS`（默认 `64`）并发流保护；
  - 内置三种可插拔 `StreamingASR` 实现：`chunked_http`（OpenAI 兼容 HTTP 分片识别，缺 WS 凭据时自动降级兜底）、`funasr`（FunASR WebSocket 流式识别）与 `openai_realtime`（OpenAI Realtime WebSocket）；实时转写片段持久化至 `cc_live_transcript_segments`（`GET /api/v1/cc/calls/:uuid/live-transcript`）并经 `ccSocket` 推送至坐席工作台。
- **实时知识库话术副驾驶**：`voicegw/kbclient.go` 基于客户最新意图增量调用 `ai-service` 知识库检索，向坐席实时推送推荐话术卡片并统计 `ai_assist_count`。
- **实时合规/情绪告警与亚秒级流式 AMD**：`voicegw/compliance.go` 逐句检测租户敏感词与客户负向情绪，生成 `cc_live_alerts` 实时推给值班班长并支持认领（`GET /api/v1/cc/live-alerts`、`POST /api/v1/cc/live-alerts/:id/ack`）；外呼早媒体开启 `CC_STREAMING_AMD_ENABLED=true` 时，由 `voicegw/amd.go` 在亚秒级内完成真人/语音信箱/空号识别（落库 `amd_result` / `amd_latency_ms`），命中机器应答自动挂断释放坐席与中继资源。

### Phase 2：自研分布式 ACD 与预测式外呼（迁移 `000100`）

- **Go + Redis 分布式 ACD 路由引擎**：基于 Redis **ZSet 优先级排队 + Hash 坐席/会话状态 + Lua 原子选主租约**构建自研分布式 ACD（未配置 Redis 时自动回落单节点内存后端），由媒体侧 `park-moh`、`broadcast`、`bridge-agent` 原语执行停泊放音与坐席桥接。
- **多维智能路由与 SLA 看板**：支持技能矩阵与熟练度权重（`cc_acd_skills`、`cc_acd_agent_skills`）、VIP 插队、熟客优先（`sticky_agent_days`）、最长空闲（`longest_idle`）、轮询等分配策略，以及超最大等待时长（`max_wait_sec`）的自动溢出降级（留言/转其他队列等）；通过 `cc_acd_queue_events` 与 `GET /api/v1/cc/acd/wallboard` / `queues/:id/stats` 实时计算 **SL%（服务水平）、放弃率、ASA（平均应答速度）** 并配套 `CCACDHighAbandonRate` 与 `CCACDHighQueueWait` 告警。
- **电话 + IM 全渠道统一坐席并发门控**：`cc_acd_agent_capacity` 统一管理坐席状态（`PUT /api/v1/cc/acd/agents/me/state`）以及语音槽位（`max_voice_slots`）与 IM 会话槽位（`max_im_slots`），支持 `voice_blocks_im` 互斥策略；语音来电或 IM 分配通过 `POST /api/v1/cc/acd/omnichannel/slot` 原子申请并发槽位，超额或冲突时严格返回 **`HTTP 409 Conflict`**，杜绝跨渠道过载。
- **三模式外呼引擎与 3% 放弃率红线**：迁移 `000100` 扩展 `cc_campaigns` 支持 **`preview`（预览式）**、**`progressive`（渐进式 `1.0x`）** 与 **`predictive`（预测式自适应拨号速率）** 三种模式（`POST /api/v1/cc/campaigns/:id/dialer/{start,pause}`、`GET .../dialer/stats`）：
  - 预测式模式按空闲坐席、接通率下限（`0.15`）与 `pacing_ratio` 动态计算并发外呼数，一旦实时放弃率触及监管红线（默认 **`3.0%`** `target_abandon_rate`），立即**自动降速至 `1.0x` 渐进模式**；
  - 深度联动流式 AMD 过滤机器应答、外呼允许时段窗口（`call_window_start`–`call_window_end`）、失败重试间隔以及 `cc_risk` 租户风控黑白名单。
- **加权 LRU 外显号码池**：`cc_caller_id_pool`（`/api/v1/cc/caller-ids`）按权重（`weight`）、每日拨打上限（`daily_limit`，按 `Asia/Shanghai` 自然日自动重置）与单号冷却时间（`cooldown_sec`）执行加权 LRU 轮换，显著降低单一外显号高频外呼被标记风险。

### Phase 4：AI 语音机器人与无缝转人工（迁移 `000101`）

- **FreeSWITCH 语音机器人原语与拨号计划**：`control-api` 新增 `/v1/calls/:uuid/bot/{speak,interrupt,handoff}` 媒体原语；拨号计划 `freeswitch-cc/freeswitch/conf/dialplan/default/27_ai_voicebot.xml` 匹配 `ai_bot_<id>` 后自动开启双声道录音、标记 `cc_audio_stream_mode=bot`、应答并停泊，将控制权移交 `cc-service` 机器人引擎。
- **Agent Kernel 流式工具调用与中英文分句流式 TTS**：`cc/internal/voicebot` 通过 `agentclient.go` 接入 `ai-service` Agent Kernel 流式 SSE 对话与工具调用（查询订单、检索知识库、核验业务状态等），同时由 `tts.go` 按中英文标点边界实时分句合成音频下发 `bot/speak`，大幅缩短首字播报延迟（TTFA）。
- **`<50ms` 客户发声 Barge-In 抢占打断**：当客户在机器人播报过程中开口，`voicegw` 的 VAD/增量转写回调 `OnCustomerAudioActivity` 不争抢轮次锁即可在毫秒级取消在途 LLM/TTS 任务、立即调用 `bot/interrupt` 清空放音队列并向前端广播 `voicebot.barge_in`（带 `200ms` 去抖与 `barge_in_count` 统计）。
- **自动摘要建单与无缝转入 ACD**：命中转人工关键词（如「转人工」「人工客服」「agent」「human」等）、达到最大轮次或 API 显式触发 `POST /api/v1/cc/calls/:uuid/voicebot/handoff` 时，引擎自动生成结构化通话摘要、调用 `ticket-service`（`CC_TICKET_BASE_URL`）自动建单并携完整上下文经 `bot/handoff` 转入 Phase 2 分布式 ACD 队列；人工坐席接起时，工作台弹屏卡片直接呈现交接摘要、工具调用明细、机器人对话记录与工单直达链接；并支持 `POST /api/v1/cc/calls/:uuid/voicebot/turn` 对话模拟器联调及 `CCVoicebotHighHandoffRate` / `CCVoicebotHighTurnLatency` 告警。

### Phase 3：SBC 边缘、无状态多节点集群与多租户 SIP 域（迁移 `000103`）

- **Kamailio 5.8 边缘 SBC**：`freeswitch-cc/sbc/kamailio/kamailio.cfg` 作为全流量边缘入口，统一监听 UDP/TCP `5060`、SIP TLS `5061`、WS `5066` 与 WSS `7443`：
  - **边缘安全防护**：集成 `pike` 洪泛检测 + `htable` 自动 IP 封禁（`300s`）+ 扫描器 `User-Agent` 拦截（`friendly-scanner`/`sipcli`/`sipvicious` 等），从入口阻断 SIP 扫号与暴力注册；
  - **拓扑隐藏与故障转移**：启用 `topoh` 隐藏内网 FreeSWITCH 节点真实 IP；通过 `dispatcher` 对后端媒体节点发起周期性 `OPTIONS` 主动探测，遇 `500/503/408` 自动无缝切换至健康节点。
- **`rtpengine` 媒体锚定与 NAT 穿透**：`freeswitch-cc/sbc/rtpengine/rtpengine.conf` 监听 `ng` 控制端口 `:22222` 并托管 `20000–30000` UDP 媒体端口池，统一执行 WebRTC DTLS-SRTP/ICE ↔ SIP RTP 协议转换与云端内外网 NAT 穿透，避免 FreeSWITCH 直接暴露公网。
- **无状态多节点编排、多节点 ESL 池与排空演练**：
  - 提供多节点 Docker Compose（`freeswitch-cc/docker-compose.cluster.yml`）与 Docker Swarm（`freeswitch-cc/docker-stack.cluster.yml`）编排模板；
  - `control-api` 支持通过 `CC_FS_NODES`（如 `fs-node-1@freeswitch-node-1:8021,fs-node-2@freeswitch-node-2:8021`）管理多节点 ESL 连接池（留空保持单节点零回归）；
  - 控制面提供节点管理、一键排空/恢复（`POST /api/v1/cc/cluster/nodes/:id/drain`）与拓扑查询（`GET /api/v1/cc/cluster/topology`），并随仓交付自动化演练脚本 `freeswitch-cc/scripts/cluster-drill.sh`（支持 `--dry-run` 预检以及真实排空 `fs-node-1`、核验 `dispatcher` 摘流、切流 `fs-node-2` 与恢复节点闭环），同时配备 `CCClusterNoActiveFSNodes` 与 `CCClusterHighCapacityUtilization` 告警。
- **多租户 SIP 域隔离与双层并发限流**：迁移 `000103_cc_sip_cluster_domains.sql` 新增 `cc_sip_domains` 与 `cc_fs_nodes`：
  - 每个租户可配置独立 SIP 域、SBC WSS 地址及最大并发通话/注册配额（`GET/PUT /api/v1/cc/sip-domain`、平台总览 `GET /api/v1/cc/cluster/sip-domains`）；
  - `GET /api/v1/cc/webphone/config` 自动按租户 SIP 域覆写软电话注册域与 WSS 地址；
  - **媒体面 + 控制面双层限流**：Kamailio 透传 `X-Tenant-Domain` 头，FreeSWITCH `28_tenant_limit.xml` 借助 `mod_hash` 对超配额呼叫返回 `!USER_BUSY`；控制面 `originate` 同步校核租户并发配额并在超限时返回 **`HTTP 429 Too Many Requests`**。

## 基础话务、质检与原子计费能力

- **全局软电话与来电弹屏**：顶栏常驻 `GlobalWebPhoneBar`（由 `GET /api/v1/cc/webphone/config` 下发租户 SIP 域、WSS、ICE/STUN 与 RFC 临时 TURN 凭据）；`CcCallNotifier` 订阅 `ccSocket` 实时振铃事件，支持同一来电号码**重复呼入**重新触发弹屏，联动 `GET /api/v1/cc/lookup` 聚合通讯录（`cc_contacts`）与工单历史；支持在工单抽屉与 IM 工作台一键点击外呼。
- **坐席通话操控与班长监控**：支持外呼（`originate`）、挂机、转移（`transfer`）、保持（`hold`）、停泊（`park` / `parked`）、DTMF 与话后小结（`wrap-up`）；班长监控台（`/fs/monitor`）支持实时**监听 / 耳语 / 强插**（`/fs/supervise`）及通话中按需启停录音（`/fs/uuid-record`）。
- **可视化 IVR、LCR 与路由资源**：前端按需懒加载 `@xyflow/react`（`IvrFlowGraph.tsx`）可视化绘制 IVR 导航树，同时管理分机、SIP 网关（`gateways`）、LCR 最小成本选路预览（`/fs/lcr-preview`）、响铃组（`ring-groups`）、营业时间路由（`time-routes`）、会议室（`conferences`）、排队音乐（`moh`）、提示音库（上传 + OpenAI 兼容 TTS 预生成）、语音信箱（`voicemails`）与黑名单（`blacklist`）。
- **AI 离线录音流式转写与四维质检**：`POST /api/v1/cc/qc/transcribe` 返回 `202` 异步入队，后台 Worker 通过 **`io.Pipe` 流式转发**至 OpenAI 兼容 ASR（受 `CC_TRANSCRIBE_CONCURRENCY` 收口，零整文件内存缓冲）；结合敏感词库（`cc_qc_keywords`）与可选 LLM 语义评分产出 `cc_qc_results`，完整闭环重新评测（`re-evaluate`）、人工复核（`review`）与坐席申诉（`appeal`）。
- **预付费原子结算（迁移 `000093`）与 OOM 安全流式报表**：
  - `cc_prepaid_holds`、`cc_call_settlements`、`cc_rate_versions` 与 `cc_calls.settlement_version` 确保每通外呼凭唯一 `call_id` 关联持仓、挂机与幂等计费，调价不影响在途通话；低余额按小时预警推送站内信，可选 `CC_AUTO_FREEZE` 欠费自动冻结；月账单支持防公式注入 CSV 导出（`/billing/bills/:id/export`）。
  - `GET /api/v1/cc/reports/overview` 与 `/reports/quality` 强制约束最大查询窗口 **`MaxReportRange = 90 天`**，底层通过 `streamReportCalls` 以 **O(1) 内存**流式聚合，在 256 MB 内存容器中稳定防 OOM。

::: warning 升级顺序约束（重要）
升级包含 `000093`（原子结算）或 `v2.4.0` Phase 0–4（`000098`–`000101`、`000103`）的版本时，请务必**先升级 `freeswitch-cc/control-api`（及集群节点/SBC 配置），再执行增量数据库迁移并升级 `cc-service`**，以确保预占 `call_id`、`mod_xml_curl`、`mod_audio_stream`、ACD/Voicebot 媒体原语与多节点 ESL 契约严格对齐。
:::

## 数据模型（`cc_svc` Schema）

| 数据表（`cc_svc` schema） | 迁移阶段 | 用途与关键约束 |
|---------------------------|----------|----------------|
| `cc_calls` / `cc_webhook_logs` | 基线 + `000093` / `000098` / `000099` | 话单主表（含 `settlement_version`、`mos`/`jitter_ms`/`packet_loss_pct`/`pdd_ms`、归档 `recording_storage_key`/`sha256`/`expires_at`、流式 `amd_result`/`amd_latency_ms`、AI 副驾驶与告警计数）与 Webhook 审计留档 |
| `cc_live_transcript_segments` / `cc_live_alerts` | `000099`（Phase 1） | 实时双声道流式转写分段（按 `tenant_id, call_id, seq` 索引）与实时合规/情绪告警及班长认领记录 |
| `cc_acd_queues` / `cc_acd_skills` / `cc_acd_agent_skills` / `cc_acd_agent_capacity` / `cc_acd_queue_events` / `cc_caller_id_pool` | `000100`（Phase 2） | 分布式 ACD 队列、技能矩阵、电话+IM 全渠道坐席并发槽位、队列 SL%/ASA/放弃率明细事件与加权 LRU 外显号码池 |
| `cc_voicebots` / `cc_voicebot_sessions` | `000101`（Phase 4） | AI 语音机器人配置（绑定 Agent、音色、转人工关键词、最大轮次、目标 ACD 队列）与多轮对话/打断/工具调用/工单交接会话明细 |
| `cc_sip_domains` / `cc_fs_nodes` | `000103`（Phase 3） | 多租户独立 SIP 域与并发/注册配额表（租户与域名双唯一索引）及无状态 FreeSWITCH 集群节点状态/权重/心跳注册表 |
| `cc_agents` / `cc_agent_status_logs` / `cc_contacts` | 基线 | 坐席分机绑定、状态轨迹与本地来显通讯录 |
| `cc_prepaid_holds` / `cc_call_settlements` / `cc_rate_versions` / `cc_rates` / `cc_billing_accounts` / `cc_call_charges` / `cc_account_txns` / `cc_bills` | 基线 + `000093` | 预付费持仓、幂等结算任务、历史费率版本、账户流水与月账单（金额统一按**分 `int64`** 存储） |
| `cc_campaigns` / `cc_campaign_leads` / `cc_risk_policies` / `cc_risk_list_entries` / `cc_risk_attempts` | 基线 + `000100` | 外呼任务批次（含 `dial_mode`、`pacing_ratio`、`target_abandon_rate`、`enable_amd`、外呼时段窗口）、线索池与外呼风控策略/黑白名单 |
| `cc_transcribe_jobs` / `cc_transcripts` / `cc_qc_keywords` / `cc_qc_results` / `cc_voice_notifies` | 基线 | 离线录音转写队列、质检词库/评审申诉结果与 TTS 语音通知 |

## 核心接口与 RBAC 权限

管理路由由 `gatewayauth.RequireReadWritePermissions("cc:read", "cc:write")` 统一门控；平台账务总览与出账端点（`/billing/admin/*`）以及全平台节点/SIP 域管理按平台租户权限控制：

| 分组 | 代表端点 | 权限 / 鉴权 |
|------|----------|-------------|
| 话单、质量与合规录音 | `GET /api/v1/cc/calls` · `PUT /calls/:call_id/wrap-up` · `GET /reports/{overview,quality}` · `POST /calls/:uuid/recording/{pause,resume}` · `GET /webphone/config` | `cc:read` / `cc:write` |
| 实时语音流与副驾驶 | `POST /api/v1/cc/calls/:uuid/voice-stream/{start,stop}` · `GET /calls/:uuid/live-transcript` · `GET /live-alerts` · `POST /live-alerts/:id/ack` | `cc:read` / `cc:write` |
| 分布式 ACD 与全渠道坐席 | `/api/v1/cc/acd/{queues,queues/:id/stats,skills,agents/skills,agents/:user_id/skills,agents/capacity,agents/me/state,omnichannel/slot,wallboard,enqueue}` | `cc:read` / `cc:write` |
| 预测式外呼与号码池 | `/api/v1/cc/campaigns` · `/:id/dialer/{start,pause,stats}` · `/:id/leads/import` · `/:id/next-lead` · `/caller-ids` · `/risk/{policy,lists}` · `/voice` | `cc:read` / `cc:write` |
| AI 语音机器人 | `/api/v1/cc/voicebots` · `POST /calls/:uuid/voicebot/{start,stop,handoff,turn}` · `GET /calls/:uuid/voicebot/session` · `GET /voicebot/sessions` | `cc:read` / `cc:write` |
| 媒体集群与多租户 SIP 域 | `/api/v1/cc/cluster/{nodes,nodes/:id/drain,topology,sip-domains}` · `GET/PUT /api/v1/cc/sip-domain` | `cc:read` / `cc:write` |
| 实时通话控制与媒体资源 | `POST /api/v1/cc/fs/{originate,hangup,transfer,hold,park,dtmf,supervise,uuid-record}` · `/fs/{monitor,channels,registrations,extensions,gateways,lcr-preview,ivrs,queues,time-routes,ring-groups,conferences,recordings,voicemails,moh,prompts,blacklist}` | `cc:read` / `cc:write` |
| 计费与离线质检 | `/api/v1/cc/billing/{rates,account,recharge,charges,txns,bills,admin/*}` · `/qc/{transcribe,transcripts,results,keywords}` | `cc:read` / `cc:write`（`admin/*` 限平台） |
| 媒体回调、音频流与内部入口 | `POST /api/v1/cc/{webhook,cdr}` · `GET /api/v1/cc/cid` · `GET /api/v1/cc/ws` · `GET /api/v1/cc/internal/voice-stream` · `POST /api/v1/cc/internal/{voice-notify,risk-check,early-media/classify}` | HMAC / Basic / 60s 票据 / `X-Internal-Token` |

## 跨模块集成

- **AI Agent Kernel 与知识库深度协同**：AI 语音机器人直接调用 [AI Agent Infra](/modules/ai) 的流式 SSE Agent 运行时执行工具调用与多轮问答；实时语音副驾驶通过内部知识库检索向坐席推送推荐话术；离线质检复用 `system_settings`（`ai.provider`）热配置。
- **工单与 IM 全渠道闭环**：来电时 `CcCallNotifier` 弹屏并直连 `TicketDetailDrawer` 建单；AI 语音机器人转人工时自动创建工单并推送摘要卡片至坐席工作台；[IM 实时消息](/modules/im)与语音共享分布式 ACD 统一并发槽位门控，并在[工单](/modules/ticket)与 IM 界面支持一键点击外呼。
- **通知中心与可观测平台**：低余额按天去重推送至[通知中心](/modules/notify)，同时开放 `/api/v1/cc/internal/voice-notify` 承接紧急 TTS 语音告警；全部 MOS、丢包、流式语音、ACD 放弃率、Voicebot 延迟与集群容量告警均已纳入[监控与网关治理](/modules/observability)的 Prometheus 规则集。

## 配置与运维要点

| 环境变量 | 默认值 | 说明 |
|----------|--------|------|
| `APP_PORT` | `8089` | 控制面端口；提供 `/api/v1/cc/health/{live,ready}` |
| `CC_FS_API_BASE` / `CC_FS_TOKEN` | 空 | 指向 `freeswitch-cc` `control-api` 地址与访问令牌；多节点媒体栈在 `control-api` 侧配置 `CC_FS_NODES` |
| `CC_WEBHOOK_SECRET` / `CC_CDR_AUTH` / `CC_CID_AUTH` | 空 | 媒体面回调验签与 Basic 凭据；生产缺失自动 fail-closed 返回 `503` |
| `CC_SIP_DOMAIN` / `CC_SIP_WSS_URL` / `CC_ICE_SERVERS_JSON` | 空 | 默认 WebPhone 注册域、WSS 与 ICE/STUN 配置（租户配置 `cc_sip_domains` 后自动按租户覆写） |
| `CC_TURN_URLS` / `CC_TURN_SECRET` / `CC_TURN_TTL_SECONDS` | 空 / `3600` | RFC TURN REST HMAC-SHA1 临时 `coturn` 凭据配置 |
| `CC_RECORDING_ARCHIVE_ENABLED` / `CC_RECORDING_MINIO_*` / `CC_RECORDING_RETENTION_DAYS` | 自动 / `90` | 录音异步归档至 MinIO/S3 及保留天数（支持回退复用 `UPLOAD_MINIO_*`） |
| `CC_STREAM_ASR_PROVIDER` / `CC_STREAM_ASR_WS_URL` / `CC_STREAM_ASR_API_KEY` / `CC_VOICE_MAX_STREAMS` | `chunked_http` / 空 / `64` | 实时流式 ASR 供应商（`chunked_http` / `funasr` / `openai_realtime`）与并发音频流上限；媒体侧配 `CC_AUDIO_STREAM_*` 与 `CC_STREAMING_AMD_ENABLED` |
| `CC_AI_BASE_URL` / `CC_AI_INTERNAL_TOKEN` / `CC_TICKET_BASE_URL` | 空 | 实时副驾驶知识库、AI 语音机器人 Agent Kernel 与转人工自动建单服务地址 |
| `CC_REDIS_HOST` / `CC_REDIS_PORT` / `CC_REDIS_PASSWORD` / `CC_REDIS_DB` | 复用 `REDIS_*` | 分布式 ACD ZSet 队列、坐席状态与 Lua 选主后端（缺省降级单节点内存模式） |
| `CC_SBC_ENABLED` / `CC_SBC_HOST` / `CC_SBC_WSS_URL` / `CC_RTPENGINE_ENABLED` / `CC_RTPENGINE_HOST` | `false` / 空 | Kamailio SBC 与 `rtpengine` 拓扑元数据；配合 `freeswitch-cc/docker-compose.cluster.yml`、`docker-stack.cluster.yml` 与 `scripts/cluster-drill.sh` 部署与演练 |
| `CC_TTS_*` / `CC_ASR_*` / `CC_TRANSCRIBE_CONCURRENCY` / `CC_AUTO_QC_ENABLED` | `tts-1` / `whisper-1` / `1` / `false` | 提示音/语音机器人 TTS、离线流式转写与自动质检配置（支持 `system_settings` 热覆盖） |
| `CC_BALANCE_WARN_FEN` / `CC_AUTO_FREEZE` / `CC_NOTIFY_API_BASE` | `1000` / `false` / 空 | 低余额预警阈值（分）、欠费自动冻结与通知中心地址 |
