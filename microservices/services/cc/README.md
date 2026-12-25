# `cc-service`（云呼叫中心、实时语音 AI 与预测外呼引擎 · `v2.5.0`）

> 完整呼叫中心文档见文档站：[云呼叫中心](https://superiorchuo.github.io/gopherforge/docs/modules/cc.html) · [English Guide](https://superiorchuo.github.io/gopherforge/docs/en/modules/cc.html) · [API 参考](https://superiorchuo.github.io/gopherforge/docs/reference/api.html)。

**`cc-service`**（HTTP `:8089`，Schema `cc_svc,public`；下游配套 `freeswitch-cc` `control-api` 为 `:8090`）是 GopherForge 的多租户云呼叫中心、分布式 ACD、预测式外呼与实时语音 AI 业务引擎。该服务不合入 `allinone-core`，在 `allinone` 与 `microservices` 两种拓扑下均独立以 `replicas: 2+` 运行（经 Redis Pub/Sub 跨副本广播来电弹屏与同步分布式 ACD 状态），生产启用 **`CC_DB_SCOPE=strict`**（映射为 `GAK_DB_SCOPE=strict`，配合 `gak_rt_cc` PostgreSQL `FORCE RLS` DefaultDeny）。

## 核心能力（`v2.5.0`）

- **FreeSWITCH 话务控制与 WebRTC 软电话**：通过 `CC_FS_API_BASE` 对接独立伴生线 `freeswitch-cc`（`control-api :8090`），统一管理分机、SIP 网关与 LCR 选路预览、IVR、队列、营业时间路由、响铃组、会议室、语音信箱与班长监听/耳语/强插；支持 WebPhone SIP/WSS 配置与 RFC TURN 临时凭据下发，并提供基于 `wsticket` 一次性票据的 `/api/v1/cc/ws` 实时来电弹屏。
- **分布式 ACD、全渠道槽位与预测式外呼**：支持技能组队列、坐席状态与全渠道并发槽位（与 `im-service` 联动）、外显号码池与多模式外呼任务（支持 AMD 应答机识别、呼叫时段控制、失败重试及监控墙 `/api/v1/cc/acd/wallboard`）。
- **实时语音 AI 网关与 AI 语音机器人**：提供流式 ASR 语音接入网关（`/api/v1/cc/internal/voice-stream`，支持 `CC_VOICE_MAX_STREAMS` 并发护栏）、实时转写与合规情绪告警、联动 `ai-service` 知识库坐席辅助（KB Assist），以及支持多轮打断、工具调用、转人工交接与 `ticket-service` 自动建单的 AI VoiceBot（迁移 `000099`–`000101`）。
- **录音合规、离线质检、预付费计费与 SIP 集群编排**：支持通话中暂停/恢复录音、MinIO/S3 合规归档与保留期管理、流式 ASR 离线转写与 LLM 语义质检复核/申诉；内置多租户预付费原子计费结算（迁移 `000093`）、外呼频控与黑白名单风控（`/api/v1/cc/internal/risk-check`），余额预警/欠费冻结/自动出账/语音通知队列经 `leader.RunSingleton`（LockID `221`）单活执行；支持 Kamailio SBC / rtpengine 集群拓扑与多租户 SIP 域名编排（迁移 `000103`）。

## 关键环境变量

| 变量 | 默认值 | 说明 |
|------|--------|------|
| `APP_PORT` | `8089` | HTTP/WS 端口，探针 `/api/v1/cc/health/{live,ready}`，指标 `/metrics`（含 VoiceGW/ACD/Dialer/VoiceBot 指标） |
| `DB_SEARCH_PATH` | `cc_svc,public` | PostgreSQL Schema 搜索路径 |
| `CC_DB_SCOPE` / `GAK_DB_SCOPE` | `strict`（生产） | 强制启用 PostgreSQL `FORCE RLS` DefaultDeny（配合 `gak_rt_cc` 角色） |
| `CC_FS_API_BASE` / `CC_FS_TOKEN` | 空 | 下游 `freeswitch-cc` `control-api` 基址（默认 `:8090`）与 `X-CC-Token` 令牌 |
| `CC_WEBHOOK_SECRET` / `CC_CDR_AUTH` / `CC_CID_AUTH` | 空 | FreeSWITCH 事件 HMAC-SHA256 签名、CDR Basic 认证与来显反查凭据（生产空值 fail-closed `503`） |
| `CC_INTERNAL_TOKEN` / `AUTH_API_BASE` | 空 | 语音通知入队鉴权令牌与 `auth-service` 内网 JWT 核验基址 |
| `CC_AI_BASE_URL` / `CC_AI_INTERNAL_TOKEN` | 空 | 接入 `ai-service` 实时知识库辅助与 VoiceBot 对话 |
| `REDIS_HOST` / `CC_RECORDING_MINIO_*` | 空 | 多副本弹屏扇出、分布式 ACD 状态、一次性 WS 票据与录音归档对象存储 |

## 本地运行

先在 `microservices/` 目录启动独立数据栈并完成迁移，再启动本服务：

```bash
export DB_HOST=127.0.0.1 DB_PASSWORD=123456 DB_SEARCH_PATH=cc_svc,public JWT_SECRET=local-dev-secret-change-me-32-chars
cd microservices/services/cc && go run ./cmd/main.go
```

Traefik 路由前缀：`/api/v1/cc`（边缘默认拦截 `/api/v1/cc/internal/voice-notify` 返回 `403`）；FreeSWITCH 伴生线文档见 `freeswitch-cc/README.md` 与 `freeswitch-cc/docs/deploy-and-debug.md`。
