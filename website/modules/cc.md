---
title: "FreeSWITCH 呼叫中心"
description: "GopherForge cc-service 与 freeswitch-cc 架构指南：控制面与媒体面解耦、SIP WebPhone 与弹屏、IVR 可视化编排、外呼任务与风控、AI 录音转写质检、预付费原子结算（000093）与有界流式报表。"
---

# FreeSWITCH 呼叫中心

GopherForge 呼叫中心由控制面 **`cc-service`**（默认端口 `8089`，数据表归属 `cc_svc` schema）与独立部署的媒体面 **`freeswitch-cc/`**（FreeSWITCH 媒体引擎 + Go `control-api`）构成：控制面统一下发业务指令、承载预付费账务与质检；媒体面执行 SIP/WSS 话路控制，并通过 HMAC 签名 Webhook 与 `mod_json_cdr` 回传事件和话单。

## 架构与信令/事件流

```text
  坐席浏览器 (GlobalWebPhoneBar / ccSocket WS / 弹屏)
        │  SIP over WSS (音视频)          │  REST + /api/v1/cc/ws (60s 票据)
        ▼                                 ▼
  ┌───────────────────────────┐   HTTP (X-CC-Token)   ┌───────────────────────────────┐
  │ freeswitch-cc 媒体栈       │ ◄──────────────────── │ cc-service 控制面 (:8089)      │
  │ · FreeSWITCH (SIP/ESL/IVR)│                       │ · 坐席/分机/线路/IVR/队列编排  │
  │ · control-api (:8090)     │ ──HMAC X-CC-Signature─► · 预付费持仓与原子结算 (000093) │
  │ · mod_json_cdr / cidlookup│ ──Basic CDR / CID─────► · 有界流式报表 / 风控 / 外呼池  │
  └───────────────────────────┘                       │ · AI 录音流式转写与质检 Worker │
                                                      └──────────┬──────────┬─────────┘
                                                                 │          │
                                                           notify-service  ticket / im
                                                           余额预警 / 语音  来电弹屏 / 建单
```

| 边界 | 安全与解耦机制 | 说明 |
|------|----------------|------|
| 控制面 → 媒体面 | `CC_FS_API_BASE` + `X-CC-Token` | 媒体栈独立 Compose 部署，可独立升级；未配置 `CC_FS_API_BASE` 时 fail-closed，不伪造数据 |
| 媒体面 → 控制面 | `X-CC-Signature`（HMAC-SHA256）+ `CC_CDR_AUTH` / `CC_CID_AUTH` | Webhook、话单直投（`/cdr`）与来显反查（`/cid`）在生产缺密钥时一律返回 `503` |
| 实时弹屏 WS | `POST /api/v1/cc/ws/ticket`（60 秒一次性票据） | 避免长期 JWT 暴露在 URL；前端 `ccSocket` 监听 `visibilitychange` 与 `online` 事件自动重连恢复 |
| 租户隔离 | `dbscope.Tenant`（业务请求）vs `dbscope.Worker`（后台任务） | 结算重试、转写 Worker、语音通知、风控清理与月账单出账显式走 `dbscope.Worker` 并保留行级 `tenant_id` |

## 核心能力

### 1. 坐席工作台、SIP WebPhone 与话务编排

- **全局软电话与来电弹屏**：顶栏常驻 `GlobalWebPhoneBar`（由 `GET /api/v1/cc/webphone/config` 下发 SIP 域、WSS 与 ICE/STUN 配置）；`CcCallNotifier` 订阅 `ccSocket` 实时振铃事件，支持同一来电号码**重复呼入**重新触发弹屏，并联动 `GET /api/v1/cc/lookup` 聚合本地通讯录（`cc_contacts`）与工单历史；支持在工单抽屉与 IM 工作台一键点击外呼。
- **坐席通话操控与班长监控**：支持外呼（`originate`）、挂机、转移（`transfer`）、保持（`hold`）、停泊（`park` / `parked`）、DTMF 发送与话后小结（`wrap-up`）；班长监控台（`/fs/monitor`）支持实时**监听 / 耳语 / 强插**（`/fs/supervise`）及通话中按需启停录音（`/fs/uuid-record`）。
- **分机、SIP 线路与 LCR 选路预览**：统一管理分机、SIP 中继网关（`gateways`），并提供纯内存最小成本选路试算（`GET /api/v1/cc/fs/lcr-preview`）。
- **IVR 可视化编排与路由资源**：前端按需懒加载 `@xyflow/react`（`IvrFlowGraph.tsx`）可视化绘制 IVR 导航树，同时管理呼叫队列（`queues` 及坐席签入）、响铃组（`ring-groups`）、营业时间路由（`time-routes`）、电话会议室（`conferences`）、排队音乐（`moh`）、提示音库（上传 + OpenAI 兼容 TTS 预生成）、录音与语音信箱（`voicemails`）。

### 2. 外呼批次、风控策略与 TTS 语音通知

- **外呼任务与名单拨号池**：支持创建外呼批次（`cc_campaigns`）、批量导入线索名单（`leads/import`）、坐席原子领取下一条待呼线索（`next-lead`）并记录拨打结果（`outcome`）。
- **外呼风控与黑名单**：租户级风控策略（`cc_risk_policies`）与黑白名单（`cc_risk_list_entries`）在 `originate` 与 `/api/v1/cc/internal/risk-check` 强制生效，配合 `/api/v1/cc/internal/early-media/classify` 识别早期媒体拦截异常呼叫；同步维护 FreeSWITCH 侧号码黑名单（`/fs/blacklist`）。
- **TTS 语音通知**：提供控制台入口（`/api/v1/cc/voice`）与内部入口（`POST /api/v1/cc/internal/voice-notify`，供 `notify-service` 触发紧急电话播报）。

### 3. AI 录音流式转写与质检闭环

- **零落盘流式转写**：`POST /api/v1/cc/qc/transcribe` 返回 `202` 异步入队，后台 Worker 通过 **`io.Pipe` 流式转发**录音到 OpenAI 兼容 ASR（`/v1/audio/transcriptions`），不在内存中缓冲整段音频，并由 `CC_TRANSCRIBE_CONCURRENCY`（默认 `1`）收口并发。
- **关键词 + LLM 语义质检与申诉**：自动或手工触发质检（支持 `CC_AUTO_QC_ENABLED` 挂机自动质检），结合租户敏感词库（`cc_qc_keywords`）与可选 LLM 语义评分产出 `cc_qc_results`，完整支持重新评测（`re-evaluate`）、人工复核（`review`）与坐席申诉（`appeal`）。

### 4. 预付费原子结算（迁移 `000093`）与 OOM 安全流式报表

- **原子话单与防重扣结算**：迁移 `000093_cc_call_settlement.sql` 引入 `cc_prepaid_holds`、`cc_call_settlements`、`cc_rate_versions` 与 `cc_calls.settlement_version`：
  - 每通外呼使用唯一 `call_id` 关联预占持仓（`cc_prepaid_holds`）、挂机与计费，彻底消除并发下额度双释放风险；
  - 话单落库与结算任务在同事务原子写入，扣费失败自动指数退避重试，同一 `call_id` 重复回调只扣一次；
  - 费率快照表 `cc_rate_versions` 保证调价不影响在途通话计费；余额低于 `CC_BALANCE_WARN_FEN` 时按小时预警推送站内信，可选开启 `CC_AUTO_FREEZE` 欠费自动冻结。
- **前端账单用户名映射**：计费与资金流水页接入 `useUserNameMap` 将操作人/坐席 ID 解析为可读姓名，月账单支持带公式注入防护的 CSV 导出（`/billing/bills/:id/export`）。
- **有界流式报表**：`GET /api/v1/cc/reports/overview` 强制约束最大查询窗口 **`MaxReportRange = 90 天`**，底层通过 `streamReportCalls` 分批以 **O(1) 内存**流式聚合呼入/呼出、接听率、24 小时分布（`Asia/Shanghai`）、队列与坐席排行，在 256 MB 内存容器中稳定防 OOM。

::: warning 升级顺序约束（重要）
升级包含迁移 `000093_cc_call_settlement.sql` 的版本时，请务必**先升级 `freeswitch-cc/control-api`，再升级 `cc-service`**，以确保预占通话 ID 与 `settlement_version` 语义在媒体面和控制面严格对齐。
:::

## 数据模型

| 数据表（`cc_svc` schema） | 用途 | 关键字段与约束 |
|---------------------------|------|----------------|
| `cc_calls` / `cc_webhook_logs` | 话单主表与 Webhook 审计留档 | `call_id`、`tenant_id`、`direction`、`bill_sec`、`settlement_version`；Webhook 日志按 `CC_WEBHOOK_LOG_KEEP_DAYS`（默认 30 天）滚动清理 |
| `cc_agents` / `cc_agent_status_logs` / `cc_contacts` | 坐席分机绑定、状态轨迹与通讯录 | `user_id` ↔ 分机映射、签入/示忙日志、号码来显姓名 |
| `cc_prepaid_holds` / `cc_call_settlements` / `cc_rate_versions` | 预付费持仓、原子结算任务与历史费率版本 | 复合主键 `(tenant_id, call_id)`、`call_id` 结算主键防重扣、费率生效区间 `(tenant_id, valid_until)` |
| `cc_rates` / `cc_billing_accounts` / `cc_call_charges` / `cc_account_txns` / `cc_bills` | 前缀费率、预付费账户、话费/资金流水与月账单 | 金额统一按**分（int64）**存储；支持平台代充值、冻结与月度出账 |
| `cc_campaigns` / `cc_campaign_leads` | 外呼任务批次与线索池 | 线索领取状态与结果回写 |
| `cc_risk_policies` / `cc_risk_list_entries` / `cc_risk_attempts` | 外呼风控策略、黑白名单与频控记录 | `originate` 前强制拦截 |
| `cc_transcribe_jobs` / `cc_transcripts` / `cc_qc_keywords` / `cc_qc_results` / `cc_voice_notifies` | 转写队列、文本、质检词库/结果与语音通知 | 异步任务状态机、人工复核与申诉轨迹 |

## 核心接口与 RBAC 权限

管理路由由 `gatewayauth.RequireReadWritePermissions("cc:read", "cc:write")` 统一门控；平台账务总览与出账端点（`/billing/admin/*`）额外限定平台租户（`tenant_id = 1`）：

| 分组 | 代表端点 | 权限 / 鉴权 |
|------|----------|-------------|
| 话单与坐席 | `GET /api/v1/cc/calls` · `PUT /calls/:call_id/wrap-up` · `GET /lookup` · `GET /webphone/config` · `GET/PUT/DELETE /agents` | `cc:read` / `cc:write` |
| 实时通话控制 | `POST /api/v1/cc/fs/{originate,hangup,transfer,hold,park,dtmf,supervise,uuid-record}` · `GET /fs/{monitor,channels,registrations}` | `cc:read` / `cc:write` |
| 媒体与路由资源 | `/api/v1/cc/fs/{extensions,gateways,lcr-preview,ivrs,queues,time-routes,ring-groups,conferences,recordings,voicemails,moh,prompts,blacklist}` | `cc:read` / `cc:write` |
| 外呼与风控 | `/api/v1/cc/campaigns` · `/:id/leads/import` · `/:id/next-lead` · `/risk/{policy,lists}` · `/voice` | `cc:read` / `cc:write` |
| 计费与报表 | `GET /api/v1/cc/reports/overview` · `/billing/{rates,account,recharge,charges,txns,bills}` · `/billing/bills/:id/export` · `/billing/admin/*` | `cc:read` / `cc:write`（`admin/*` 限平台） |
| 录音转写与质检 | `POST /api/v1/cc/qc/transcribe` · `GET /qc/{transcribe/jobs,transcripts,results,keywords}` · `POST /qc/results/:call_id/{re-evaluate,review,appeal}` | `cc:read` / `cc:write` |
| 媒体回调与内部入口 | `POST /api/v1/cc/{webhook,cdr}` · `GET /api/v1/cc/cid` · `GET /api/v1/cc/ws` · `POST /api/v1/cc/internal/{voice-notify,risk-check,early-media/classify}` | HMAC / Basic / 60s 票据 / `X-Internal-Token` |

## 预付费外呼与原子结算流程（`000093`）

```text
1. 外呼预检：originate → 风控策略/黑白名单校验 → 按前缀费率计算预占额度并写入 cc_prepaid_holds(tenant_id, call_id)
2. 媒体执行：下发 control-api 呼叫，携带唯一 call_id 贯通振铃、应答与挂机事件
3. 原子落单：收到挂机/CDR 事件 → 单事务写入 cc_calls (settlement_version>0) + cc_call_settlements + 释放持仓
4. 幂等扣费：Settlement Worker (dbscope.Worker) 按 cc_rate_versions 生效区间计费扣减 cc_billing_accounts，
            写入 cc_call_charges 与 cc_account_txns；同一 call_id 重复回调绝不重复扣款
```

## 跨模块集成

- **工单与 IM 全渠道闭环**：坐席接听来电时，`CcCallNotifier` 弹出客户摘要并直连 `TicketDetailDrawer` 建单/跟进；在[工单](/modules/ticket)与[IM 实时消息](/modules/im)页面中点击客户手机号即可唤起 `GlobalWebPhoneBar` 一键外呼。
- **通知中心双向联动**：余额低于 `CC_BALANCE_WARN_FEN` 按天去重向[通知中心](/modules/notify)发送站内预警；同时开放 `/api/v1/cc/internal/voice-notify` 承接通知中心发起的紧急 TTS 语音外呼。
- **AI 语音与质检**：录音转写与语义质检复用 `system_settings`（`ai.provider`）热配置与独立 `CC_TTS_*` / `CC_ASR_*` 配置，无外部供应商凭据时 fail-closed 不影响常规通话。

## 配置与运维要点

| 环境变量 | 默认值 | 说明 |
|----------|--------|------|
| `APP_PORT` | `8089` | 控制面端口；提供 `/api/v1/cc/health/{live,ready}` |
| `CC_FS_API_BASE` / `CC_FS_TOKEN` | 空 | 指向 `freeswitch-cc` 的 `control-api` 地址与访问令牌 |
| `CC_WEBHOOK_SECRET` / `CC_CDR_AUTH` / `CC_CID_AUTH` | 空 | 媒体面回调验签与 Basic 凭据；生产缺失自动 fail-closed 返回 `503` |
| `CC_SIP_DOMAIN` / `CC_SIP_WSS_URL` / `CC_ICE_SERVERS_JSON` | 空 | WebPhone 软电话注册域、WSS 与 ICE/STUN 配置 |
| `CC_TTS_*` / `CC_ASR_*` / `CC_TRANSCRIBE_CONCURRENCY` | `tts-1` / `whisper-1` / `1` | 提示音预生成与录音流式转写配置（支持 `system_settings` 热覆盖） |
| `CC_AUTO_QC_ENABLED` / `CC_QC_LLM_*` | `false` / 空 | 挂机自动质检开关与可选语义质检模型 |
| `CC_BALANCE_WARN_FEN` / `CC_AUTO_FREEZE` / `CC_NOTIFY_API_BASE` | `1000` / `false` / 空 | 低余额预警阈值（分）、欠费自动冻结与通知中心地址 |
