---
aside: false
description: "GopherForge v2.5.0 架构总览：12 个全栈多副本高可用微服务（7 核心平台 + 5 横向引擎）、双模 allinone-core 与 Kubernetes Helm 部署包、7/7 全域 PostgreSQL RLS strict、内部 gRPC 双向 mTLS 热轮转、Kamailio SBC 呼叫中心、AI Agent Kernel v4 与 IM 百万级实时底座。"
---

<script setup lang="ts">
import { computed } from 'vue'
import { useData, withBase } from 'vitepress'

const { isDark } = useData()
const baseArchitectureUrl = withBase('/architecture/gopherforge-system-architecture.html')
const architectureDemoUrl = computed(
  () => `${baseArchitectureUrl}?theme=${isDark.value ? 'dark' : 'light'}&lang=zh&embed=1`,
)
const architectureFullUrl = computed(
  () => `${baseArchitectureUrl}?theme=${isDark.value ? 'dark' : 'light'}&lang=zh`,
)
</script>

# 架构总览

GopherForge `v2.5.0` 后端按能力域拆分为 **12 个纯净微服务**（7 个核心平台底座 + 5 个横向基础设施引擎），AI Worker 内嵌在 `ai-service` 进程中，数据库迁移与演练由独立的 `migrator` 服务执行，另有 `shared` 公共库（包含统一的 `bootstrap` 启动引导、`middleware` 鉴权中间件、16 分片 L1 鉴权缓存、Redis 防重放 WS 票据、`leader.RunSingleton` 单实例选主、7/7 全域 `dbscope` RLS 驱动、内部 gRPC 双向 mTLS 热轮转 + Token 鉴权与原生 `dns:///` 无 Consul 发现）。同时提供可选的**双模核心单体入口 `cmd/allinone`** 与官方 **Kubernetes Helm Chart（`platform/deploy/helm/go-admin-kit/`）**，支持将 6 个高频核心平台服务合并为双副本高可用进程，并全面解锁全部 12 个微服务的 `2+` 副本无单点运行。

在 `v2.4.0`–`v2.5.0` 中，平台底座与三大横向引擎均达到企业级生产拓扑：**平台底座**落地双模 Helm 部署、边缘 `/api/v1/*/internal/*` 阻断、`cert-manager` 内部 gRPC 双向 mTLS 与 7/7 全域 PostgreSQL RLS `strict` DefaultDeny；**FreeSWITCH 呼叫中心**升级至 Kamailio 5.8 SBC + `rtpengine` + 无状态多节点 FreeSWITCH 集群 + 实时 VoiceGW / AI Voicebot / Redis 分布式 ACD；**AI 基座**升级至 Model Fabric + Agent Kernel v4 + RAG v2 + 工作流画布；**IM 实时底座**升级至 WebSocket 协议 v2 + 无状态高可用网关 + 可选 Centrifugo / NATS JetStream + Sink 异步写路径与全端 SDK Monorepo。外部模型/短信/语音供应商需用户按需配置。

## v2.5.0 交互式全栈系统架构图

下图完整展示 GopherForge `v2.5.0` 的 **12 个微服务 + `migrator` + 双模 `allinone-core`** 全栈高可用拓扑。支持在顶部工具栏一键切换**经典 12 服务**与**双模 `allinone-core`**、按链路高亮（边缘鉴权与 `403` 阻断 / gRPC mTLS 零信任 / 7/7 PG RLS `strict` / SBC 语音与实时扇出）、点击任意节点查看端口、Schema、RLS 角色与多副本 HA 详情，以及导出矢量 SVG。

<div class="architecture-demo">
  <iframe
    class="architecture-demo__frame"
    :src="architectureDemoUrl"
    title="GopherForge 交互式系统架构图"
    loading="lazy"
    sandbox="allow-scripts allow-downloads allow-popups"
    allowfullscreen
  />
  <div class="architecture-demo__actions">
    <a :href="architectureFullUrl" target="_blank" rel="noopener noreferrer">在新页面全屏打开</a>
  </div>
</div>

## v2.5.0 全平台与横向引擎拓扑

```mermaid
flowchart TB
  Web["Web 控制台 / 移动端 / 全端 IM SDK / WebPhone"]
  Traefik["Traefik 网关 (:8000 · auth-chain ForwardAuth · 限流 · ACME TLS)"]
  Core["核心平台 7 服务 (auth / identity / system / audit / file / monitor / notify 或 allinone-core)"]
  AI["ai-service (Model Fabric · Agent Kernel v4 · RAG v2 · 工作流画布)"]
  IM["im-service (协议 v2 · 无状态 HA · 可选 Centrifugo · JetStream/Sink)"]
  CC["cc-service (VoiceGW · AI Voicebot · Redis 分布式 ACD · 预测式外呼)"]
  Biz["bpm-service / ticket-service (审批流与工单 SLA)"]
  SBC["Kamailio 5.8 Edge SBC + rtpengine + 无状态多节点 FreeSWITCH 集群"]
  Data["PostgreSQL 18 (pgvector · public + 8 Schema · 000001–000104) · Redis 8 · NATS JetStream · MinIO/S3"]

  Web -->|"HTTP / SSE / WS v2"| Traefik
  Web -.->|"SIP / WSS / WebRTC"| SBC
  Traefik --> Core
  Traefik --> AI
  Traefik --> IM
  Traefik --> CC
  Traefik --> Biz
  SBC <-->|"xml_curl / 多节点 ESL / audio_stream"| CC
  CC <-->|"Agent SSE / 知识库 / 自动建单 / 全渠道槽位"| AI
  CC <-->|"全渠道并发门控与点击外呼"| IM
  CC <-->|"弹屏与转人工建单"| Biz
  Core --> Data
  AI --> Data
  IM --> Data
  CC --> Data
  Biz --> Data
```

## 服务清单（12 微服务 + 独立 Migrator）

| 服务 | 分层 | 职责 |
|------|------|------|
| **auth** | 核心底座 | 登录注册、JWT Access/Refresh 签发与吊销、验证码、TOTP 两步验证、Passkey/Step-Up、PAT、OAuth2/OIDC 与企业 SSO、网关 ForwardAuth 统一验签 |
| **identity** | 核心底座 | 用户、角色、权限、部门、岗位、租户与套餐 CRUD，数据范围（数据权限），租户隔离 GORM 插件 |
| **system** | 核心底座 | 菜单、字典、公告、系统设置与租户级热配置、在线用户、WebSocket 实时通知、短信、错误码、代码生成器、ACME HTTP-01 边缘 TLS 证书生命周期 |
| **audit** | 核心底座 | 登录日志、操作日志、防篡改审计日志、安全与风险事件、出站 Webhook；经 NATS JetStream 持久消费登录事件（回执同事务提交） |
| **file** | 核心底座 | 文件上传下载（本地 / MinIO / S3 兼容云），支持分片上传与预签名直传 |
| **monitor** | 核心底座 | 服务器/PostgreSQL/Redis 监控、Traefik 网关治理与告警回放、定时任务、健康检查、Prometheus metrics；持有共享 goose 迁移 SQL 真源与聚合 OpenAPI 3.1 契约 |
| **notify** | 核心底座 | 站内信、多渠道通知模板、偏好/免打扰、Outbox 投递与告警接收端 |
| **migrator** | 独立任务 | 独立数据库迁移与演练服务（`services/migrator`），在应用启动前串行执行 `monitor/migrations/` 下的全量 forward-only goose SQL（`000001`–`000104`） |
| **allinone-core**（可选双模） | 双模部署 | 双模高密度核心组合进程（`services/cmd/allinone`），将 `auth`/`identity`/`system`/`audit`/`file`/`monitor` 合并为 2×HA 零跳服务，内置 8081–8086 兼容端口、9081–9083 gRPC 与 Redis 分布式 Leader 选举 |
| **ai** | 横向引擎 | **AI Agent 基座（Wave 1–4）**：Model Fabric（OpenAI Responses / Anthropic / Gemini / Rerank 多活熔断路由）、Agent Kernel v4（上下文引擎、子 Agent、长期记忆、发布通道、A2A、结构化校验与 OTel 追踪）、RAG v2 混合/Agentic 检索、可视化工作流画布与简化直连 Agent 对话（详见[AI Agent Infra](/modules/ai)） |
| **bpm** | 横向引擎 | 轻量审批流引擎与零代码表单（详见[审批流](/modules/bpm)） |
| **cc** | 横向引擎 | **FreeSWITCH 呼叫中心控制面（Phase 0–4）**：Kamailio 5.8 SBC + `rtpengine` + 无状态多节点 FS 集群（`mod_xml_curl` / 多节点 ESL 池）、逐通话 MOS 与 MinIO 合规录音、实时 VoiceGW 流式 ASR/副驾驶/AMD、Go+Redis 分布式 ACD 与预测式外呼、AI Voicebot（`<50ms` Barge-In 与无缝转人工）、多租户 SIP 域与原子预付费结算（详见[呼叫中心](/modules/cc)） |
| **im** | 横向引擎 | **IM 百万级实时引擎**：WebSocket 协议 v2（Redis 防重放票据）、无状态高可用网关、可选 Centrifugo 边缘扇出与 NATS JetStream + Sink 异步写路径、企业富消息 / `@` 提及 / 表情回应 / 音视频通话升级 / 送达游标 / 离线推送设备、三档部署与全端 IM SDK Monorepo（详见[智能客服 IM](/modules/im)） |
| **ticket** | 横向引擎 | 工单与 SLA 引擎（状态机、看板、宏模板、工作日历 SLA 与标准业务微服务参考模板，详见[工单与 SLA](/modules/ticket)） |
| **shared** | 公共库 | 同一 Go module 内的 55 个共享包（`bootstrap` / `middleware` / `dbscope` / `leader` / `grpcx` / `tlsutil` / `audittrail` / `tenant` / `metrics` / `wsticket` 等），不是独立服务 |

## 请求链路

```text
浏览器 / 全端 SDK
  └─▶ Traefik 网关 :8000
        ├─ 入口清洗 auth-sanitize（无条件剥离外部伪造 X-Auth-* 头）
        ├─ 边缘阻断 internal-api-deny（优先级 500，经 noop@internal 403 拒绝 /api/v1/*/internal/*）
        ├─ auth-chain（auth-verify ForwardAuth ─▶ auth 验签并注入完整 6 项 X-Auth-* 头）
        └─ 按 PathPrefix 路由 ─▶ 12 个 API 服务（及可选 Centrifugo / AI Gateway）
                                   └─ 经 shared/pkg/middleware 信任网关注入的
                                      X-Auth-User-ID / X-Auth-Tenant-ID 等头

SIP / WebRTC 媒体链路（freeswitch-cc 集群模式）
  └─▶ Kamailio 5.8 Edge SBC (:5060/:5061/:7443) ◄──ng :22222──► rtpengine (DTLS-SRTP ↔ RTP)
        └─ dispatcher 主动探测与故障转移 ─▶ 无状态 FreeSWITCH 节点池
                                               ├─ mod_xml_curl / JSON ESL ◄─► control-api (:8090)
                                               └─ mod_audio_stream (HMAC WS) ─▶ cc-service VoiceGW / VoiceBot
```

三条安全约定：

1. **服务不裸奔 + 边缘内部阻断**：宿主机端口默认只绑 loopback，外部 HTTP/WS 流量一律经 Traefik 网关；Compose / Swarm / Helm 全平台边缘网关均部署 `internal-api-deny`（`noop@internal`），外部访问 `/api/v1/internal/*` 与 `/api/v1/{ai,bpm,notify,cc}/internal/*` 直接返回 `403`；语音媒体流量在集群模式下统一收敛于 Kamailio SBC + `rtpengine`，内网 FreeSWITCH 节点通过 `topoh` 拓扑隐藏且不直接暴露公网。
2. **鉴权集中（经典 & 双模）**：经典拆分模式下，全部受保护路由（含 `bpm`）在网关挂 `auth-chain`（`auth-sanitize` + `auth-verify` ForwardAuth）；双模 `allinone-core` 模式下，6 个核心域在进程内通过 16 分片 L1 缓存（经 Redis Pub/Sub `gak:auth:invalidate` 跨副本失效）零跳验签，并继续在 `:8082/internal/verify` 服务其余 6 个独立微服务。
3. **东西向零信任（gRPC mTLS + Token）**：服务间内部调用使用 `X-Internal-Token`、HMAC-SHA256 签名（CC Webhook / `mod_audio_stream`）与原生 `dns:///` gRPC 发现（默认关闭 Consul）；内部 gRPC 支持 `GRPC_INTERNAL_TOKEN` 恒定时间元数据鉴权（`GRPC_AUTH_REQUIRED=1` 缺配即拒启）、生产默认关闭 gRPC Server Reflection，以及 `tlsutil`/`grpcx` 双向 mTLS 与证书文件 `mtime` 零停机热轮转（K8s Helm 内置 `cert-manager` 模板 `templates/grpc-mtls.yaml`）。

## 数据层

- **PostgreSQL 18**（pgvector 镜像）单实例共享库，逻辑拆分为 `public` + 8 个服务专属 Schema（`audit_svc` / `monitor_svc` / `ai_svc` / `bpm_svc` / `cc_svc` / `im_svc` / `ticket_svc` / `notify_svc`）。
- **迁移单一真源（`000001`–`000104`）**：所有 SQL 迁移统一存放在 `services/monitor/migrations/`，由独立 `migrator` 服务在启动前带 Advisory Lock 与 `lock_timeout = '5s'` 串行执行；其中 `000001`–`000018` 为 `v2.0.0`–`v2.2.0` **冻结发布基线**（由 `scripts/release-migrations.py` 锁定 SHA-256），后续严格遵循 forward-only 递增追加至 `000104`（涵盖 `000093`–`000097` 结算与运行隔离以及 `v2.4.0` 新增的 `000098`–`000104` 呼叫中心 / AI / IM 架构升级，详见[数据库表结构](/reference/database)与[数据库、迁移与租户隔离](/guide/database-tenancy)）。
- **Redis 8**：限流、在线用户、令牌黑名单、权限缓存、Step-Up 一次性消费、IM WebSocket v2 防重放票据与热消息缓存、CC 分布式 ACD ZSet 排队 / 全渠道坐席状态与 Lua 选主租约。
- **NATS JetStream**：登录事件从 `auth` 解耦到 `audit`（持久消费且回执与记录同事务提交）；在 IM 百万级高并发模式下承载可选的 `IM_WRITE_MODE=jetstream` 异步写路径与 `im-sink` 批量落库（异常时自动降级直写 PostgreSQL）。
- **MinIO / S3 对象存储**：承载 `file-service` 上传文件以及呼叫中心双声道录音的异步合规归档（SHA-256 校验、保留期管理与 HTTP `Range`/`206` 流式播放）。

## 运行与故障恢复

迁移由独立 `migrator` 统一执行至最新版本（`000104`）。生产环境在 Swarm 部署目录的 `.env` 中启用 `GAK_RUNTIME_ROLES=1` 后，发布脚本在迁移成功后创建七个不可绕过 RLS 的受限运行账号，业务进程以 `GAK_SCHEMA_MODE=verify` 校核数据库版本并禁止运行期 DDL。已有通知表保持原位置，空库使用 `notify_svc`。

| 范围 | 运行规则 |
| --- | --- |
| **全部 7/7 运行域（默认 `strict`）** | `core`、`ticket`、`bpm`、`notify`、`cc`、`im`、`ai` 全部以非特权 `NOBYPASSRLS` 账号运行并默认启用 `GAK_DB_SCOPE=strict`（PostgreSQL `FORCE ROW LEVEL SECURITY` DefaultDeny）；未标记租户上下文的查询绑定 `gak.scope='deny'` 返回 0 行并拒绝未授权写入，登录前公开查询与后台扫描须显式声明 `dbscope.System` / `dbscope.Worker`。 |
| 全栈 12 服务多副本 HA | `cc-service` 通过 Redis Pub/Sub 广播跨副本坐席弹屏与单次票据防重放，`monitor`/`audit`/`cc`/`ticket`/`bpm` 周期任务统一接入 `leader.RunSingleton`（PG 咨询锁 / Redis 租约），全部 12 服务在 Swarm 与 Helm 下均支持 `replicas: 2+` 无单点滚动。 |
| IM 知识库与 CC 副驾驶 | 通过 `ai-service` 内部接口执行租户隔离的 Hybrid RAG / 关键词检索；IM 仅在两种检索均确认无结果时登记知识缺口。 |

核心服务在依赖和监听器就绪后才接流量；各模块使用 PostgreSQL 会话锁或 Redis Lua 租约选主；审计回执与写入同一事务提交；AI 定时调度按触发器和计划时刻记录执行状态，重启后复用原运行编号避免重复触发。

异地灾备主机可通过仓库备份工具拉取经 `age` 公钥加密的 PostgreSQL 归档与业务资产快照：每份归档在验证解密 SHA-256 校验和后发布，私钥应独立离线保管；异地接收端不会跟随源端删除旧归档，需按保留策略定期核对磁盘空间。

### 异机部署与切换演练

默认部署在单台主机运行 PostgreSQL 和 Redis。仓库的 `scripts/ops/ha/README.md` 汇总了多机高可用部署步骤和隔离演练命令（已完成全量恢复、PG 备库提升、Redis Sentinel 与 PITR 四项隔离演练验证）。

| 组件 | 启用方式与验收条件 |
| --- | --- |
| PostgreSQL | 在独立主机的空卷建立物理备库。暂停写入、隔离旧主并确认备库重放到指定 WAL 位置后，人工提升备库。通过 `GAK_DB_HOST` 和 `GAK_DB_PORT` 统一切换应用、迁移器及授权工具。 |
| Redis | 在三台独立主机各放一个数据节点和一个 Sentinel。应用使用发现账号定位当前主节点，数据连接另用 Redis 密码。切换前先迁移仍有效的会话和令牌吊销记录。 |
| Swarm | `swarm-ha.py` 渲染固定镜像摘要的核心栈和业务栈。至少两台合格节点、共享存储及逐节点检查报告通过预检后，再由运维发布。验收时核对真实任务分布和健康状态。 |
| FreeSWITCH 媒体集群 | 通过 `freeswitch-cc/docker-compose.cluster.yml` 或 `docker-stack.cluster.yml` 部署 Kamailio SBC + `rtpengine` + 多节点无状态 FS，并使用 `freeswitch-cc/scripts/cluster-drill.sh` 执行节点排空、切流与恢复演练。 |

入口网关、消息队列和对象存储仍需各自准备冗余方案。物理复制会同步误删除，继续保留异地加密备份。

### 单机恢复和发布保护

| 运维目标 | 工具和限制 |
| --- | --- |
| 容器资源 | `scripts/ops/resource-report.py` 按服务采样，CPU 100% 表示一个逻辑核。`monitor-quota.py` 默认预览，仅调整五个监控组件，可凭原始记录恢复。 |
| 数据恢复 | `scripts/ops/restore-drill.sh` 在独立容器中恢复主库和同批呼叫中心归档，遇到 SQL 错误立即失败。时间点恢复需另配物理基线、连续 WAL、复制槽空间上限和受信任的连接，详见 `scripts/ops/pitr/README.md`。 |
| 异地资产与消息备份 | 复用数据库备份的 `age` 加密密钥，将上传文件、MinIO 对象与 JetStream 快照加密拉取至异地存储；各来源独立采集，跨系统一致性需安排停写窗口。 |
| 发布回退 | 单机发布前后检查真实网关响应，滚动超时或自动回滚会停止后续更新。受管双栈使用 `swarm-ha.py rollback`，先预览并核对两个版本与节点报告，再显式执行。回退不会逆转数据库迁移。 |

## 前端

React 19 + TypeScript + Vite 8 + Ant Design 6，Redux Toolkit 状态管理，生产构建启用 React Compiler，Axios 拦截器统一解包 `{code, message, data}` 响应与无感刷新 Token。深空暗色 / 白蓝亮色双主题，英文词典按 9 个路由分包按需加载。

菜单与路由：菜单由后端种子数据下发（RBAC 过滤），前端静态路由表映射组件；新增页面需要同时补路由与菜单种子（见[二次开发](/guide/extend)）。

前端的技术栈、目录结构、请求层、路由权限、页面规范、状态与主题、演示模式的**专门文档**见导航「[前端开发](/frontend/overview)」分组。**写新页面之前请先读[页面开发规范](/frontend/page-dev)**——统一列表页三件套与组件约定，能省很多返工。

## 可观测（可选开启）

Prometheus 指标 + Grafana 看板配置在 `platform/deploy/`（覆盖核心网关、主机/DB/Redis、FreeSWITCH MOS/VoiceGW/ACD/Voicebot/集群与 IM 实时 SLO 告警）；OpenTelemetry + Jaeger 链路追踪按 env 开关接入。每个服务暴露 `/api/v1/health/live` 与 `/ready`。

## 工程门禁

CI（GitHub Actions）对每个服务独立跑 `go test` + `go vet` + 零 lint 门禁，前端 lint + build + 依赖审计，外加三道特色门禁：

- **OpenAPI 契约漂移检测**：路由改了但 `openapi.json` / `schema.d.ts` 没更新即阻断合并（当前覆盖 697 路径 / 864 操作 / 1,452 Schema）。
- **迁移彩排与基线校验**：`migration-rehearsal` 在干净库上预演全部 `000001`–`000104` 迁移，`release-migrations.py` 校验 `000001`–`000018` 冻结基线未改动。
- **集成冒烟与 E2E**：全栈 compose 拉起后执行 API 冒烟与全链路 UI 端到端回归测试。

<style scoped>
.architecture-demo {
  margin: 24px 0 40px;
  overflow: hidden;
  border: 1px solid var(--vp-c-divider);
  border-radius: 16px;
  background: var(--vp-c-bg-soft);
  box-shadow: var(--gf-shadow), inset 0 1px 0 rgba(255, 255, 255, 0.06);
}

.architecture-demo__frame {
  display: block;
  width: 100%;
  height: min(74vh, 760px);
  min-height: 620px;
  border: 0;
  color-scheme: light dark;
}

.architecture-demo__actions {
  display: flex;
  justify-content: flex-end;
  padding: 10px 14px;
  border-top: 1px solid var(--vp-c-divider);
}

.architecture-demo__actions a {
  color: var(--vp-c-brand-1);
  font-size: 14px;
  font-weight: 600;
  text-decoration: none;
}

.architecture-demo__actions a:hover {
  color: var(--vp-c-brand-2);
}

@media (max-width: 639px) {
  .architecture-demo {
    margin-right: -20px;
    margin-left: -20px;
    border-right: 0;
    border-left: 0;
    border-radius: 0;
  }

  .architecture-demo__frame {
    height: 540px;
    min-height: 540px;
  }
}
</style>
