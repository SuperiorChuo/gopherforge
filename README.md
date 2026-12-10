<p align="center">
  <a href="https://superiorchuo.github.io/gopherforge/docs/">
    <img src="docs/screenshots/hero-banner.png" alt="GopherForge — Enterprise Go Microservices & Operations Platform" width="100%" />
  </a>
</p>

<p align="center">
  <strong>开源企业级 Go 微服务与横向引擎脚手架</strong><br/>
  12 个独立微服务（7 基础底座 + 5 横向引擎，可选高密度 <code>allinone-core</code>）· React 19 + Ant Design 6 液态玻璃 · Traefik 零停机治理
</p>

<p align="center">
  <a href="https://github.com/SuperiorChuo/gopherforge/releases/latest"><img src="https://img.shields.io/github/v/release/SuperiorChuo/gopherforge?style=flat-square&label=Release&color=4f46e5" alt="Latest Release" /></a>
  <a href="https://github.com/SuperiorChuo/gopherforge/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/SuperiorChuo/gopherforge/ci.yml?style=flat-square&label=CI" alt="CI" /></a>
  <img src="https://img.shields.io/badge/Go-1.27.5-0891b2?style=flat-square" alt="Go 1.27.5" />
  <img src="https://img.shields.io/badge/React-19-2563eb?style=flat-square" alt="React 19" />
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-334155?style=flat-square" alt="MIT License" /></a>
</p>

<p align="center">
  <a href="https://superiorchuo.github.io/gopherforge/"><strong>在线体验 Demo</strong></a>
  &nbsp;·&nbsp;
  <a href="https://superiorchuo.github.io/gopherforge/docs/"><strong>完整文档站</strong></a>
  &nbsp;·&nbsp;
  <a href="#快速开始"><strong>快速开始</strong></a>
  &nbsp;·&nbsp;
  <a href="CHANGELOG.md"><strong>更新日志</strong></a>
  &nbsp;·&nbsp;
  <a href="README.en.md"><strong>English</strong></a>
</p>

<br/>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dashboard.png" />
    <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/dashboard-light.png" />
    <img alt="GopherForge 控制台概览" src="docs/screenshots/dashboard.png" width="100%" />
  </picture>
  <sub>截图自动跟随你的 GitHub 深色 / 亮色主题 · 在线 Demo 为纯前端模拟数据，任意账号即可登录体验</sub>
</p>

---

## 为什么选择 GopherForge

多数 Go 后台脚手架仍停留在单体应用与 Vue 前端。**GopherForge**（曾用名 `go-admin-kit`）面向需要长期演进的企业中台与 SaaS 控制台，提供一套从第一天就按真实微服务落地的单仓全栈底座：

| 维度 | 设计取舍 |
|---|---|
| **微服务优先 + 可选高密度双模** | 默认 12 个独立 Go 微服务（7 平台核心底座 + 5 横向基础引擎），边界清晰、独立演进；同时可选将 6 个高频核心底座合一为双副本高可用 `allinone-core`（核心容器 **-80%**、内存 **-65%**、零 ForwardAuth 网络跳），配合 5s 优雅排空与 Traefik 1s 主动探活实现 `start-first` 零停机滚动更新。 |
| **现代 React 液态玻璃多端统一** | React 19 + TypeScript + Vite 8 + Ant Design 6，全站升级 Dinggao 液态玻璃光学质感与微交互、深空暗色 / 白蓝亮色双主题、中英文 i18n、静态 9 级预压缩与 PWA / Capacitor 移动端工作台。 |
| **高吞吐底座开箱即用** | 内置 16 分片进程内 L1 鉴权缓存（Pub/Sub 跨副本失效，Redis 鉴权命令 **-99%**）、原生 `dns:///` 无 Consul gRPC 发现、RBAC 数据范围、多租户套餐、OAuth2/OIDC 服务端、Traefik 网关策略治理与告警回放、边缘 TLS 自动签发与可视化代码生成器。 |
| **5 大横向基础设施引擎** | 开箱即用的通用横向引擎（**AI Agent Infra**、**BPM 审批流与表单引擎**、**FreeSWITCH 呼叫中心**、**IM 实时消息**、**工单与 SLA 引擎**），零垂直行业业务耦合，按需裁剪或直接作为业务参考模板二开；差异见 [同类对比](docs/comparison.md)。 |

---

## 快速开始

依赖 **Docker Desktop / Docker Engine 24+**。克隆仓库后一条命令拉起共享网络、有状态数据栈与应用栈（数据栈与应用栈分离，重建应用不会触碰数据库与缓存卷）：

```bash
git clone --branch v2.1.0 https://github.com/SuperiorChuo/gopherforge.git
cd gopherforge/microservices && cp .env.example .env
cd .. && make compose-up
```

<details>
<summary>使用 GHCR 官方多架构镜像直接启动（linux/amd64 · linux/arm64，共 15 个镜像）</summary>

```bash
cd microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v2.1.0
docker compose pull && docker compose up -d --no-build
```

</details>

<details>
<summary>可选高密度生产模式：Swarm 双模 allinone-core（6 核合一 2×HA + 6 独立微服务）</summary>

```bash
cd microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v2.1.0
# 核心 6 域（auth/identity/system/audit/file/monitor）以 2 副本零跳模式运行，
# 内置 8081–8086 兼容端口与 9081–9083 gRPC，其余 6 个独立服务（notify/ai/bpm/cc/im/ticket）无缝互通
docker compose -f docker-stack.allinone.yml config \
  | sed -e '/^name:/d' -e 's/\(cpus: \)\([0-9][0-9.]*\)$/\1"\2"/' \
  | docker stack deploy --resolve-image never -c - gak-core
```

详见 [docs/deployment.md](docs/deployment.md) 与 [文档站 · 生产部署指南](https://superiorchuo.github.io/gopherforge/docs/reference/deployment)。

</details>

<details>
<summary>不使用 make：等价的三条 Docker Compose 命令</summary>

```bash
cd microservices
docker network inspect go-admin-kit-net >/dev/null 2>&1 || \
  docker network create --subnet 172.28.0.0/16 go-admin-kit-net
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml up -d
docker compose --profile compose-fallback up -d --build
```

</details>

<details>
<summary>本地源码联调（数据栈容器化 + 本机 Go / Vite HMR）</summary>

```bash
# 终端 1：只启动 PG / Redis / NATS
make infra-up

# 终端 2：按需启动调试中的 Go 服务（如 auth）
cd microservices/services/auth && go run ./cmd

# 终端 3：启动前端 HMR（默认端口 5174）
cd microservices/web && npm ci && npm run dev
```

完整联调步骤见 [LOCAL_SETUP.md](LOCAL_SETUP.md)。

</details>

| 入口 | 默认地址 | 说明 |
|---|---|---|
| **统一网关（推荐）** | `http://localhost:8000` | 默认开发账号 `admin` / `admin123` |
| **前端直连** | `http://localhost:3000` | 静态构建入口（生产建议统一经网关） |
| **健康探针** | `http://localhost:8000/api/v1/health/ready` | 服务与依赖就绪检查 |

> 生产部署（HTTPS、密钥轮换、备份与回滚演练）见 [文档站 · 生产部署指南](https://superiorchuo.github.io/gopherforge/docs/reference/deployment)。

---

## 系统架构

```mermaid
flowchart LR
    Client["Web / Mobile / Widget"] --> GW["Traefik Gateway :8000"]

    subgraph Core["Core Platform · 7 核心平台底座"]
        AUTH["auth · JWT / OIDC"]
        IDT["identity · RBAC / Tenant"]
        SYS["system · Config / Codegen / TLS"]
        AUD["audit · Outbox / Logs"]
        FILE["file · MinIO / Local"]
        MON["monitor · Gateway / Alerts"]
        NTF["notify · Inbox / Channels"]
        MIG["migrator · Goose Runner"]
    end

    subgraph Engines["Horizontal Engines · 5 横向基础引擎"]
        AI["ai · Agent Infra / Hybrid RAG"]
        BPM["bpm · Workflow / Form Builder"]
        CC["cc · FreeSWITCH Telephony"]
        IM["im · Realtime WS Messaging"]
        TKT["ticket · Ticket & SLA Engine"]
    end

    GW -. "ForwardAuth" .-> AUTH
    GW --> Core
    GW --> Engines

    subgraph Infra["Shared Data & Media"]
        PG[("PostgreSQL 18 + pgvector")]
        RD[("Redis 8")]
        NATS["NATS JetStream"]
        S3["MinIO S3"]
        FS["freeswitch-cc · Independent Compose"]
    end

    Core --- PG & RD
    AUTH -- "Events" --> NATS --> AUD
    FILE --- S3
    CC <--> FS
```

- **双模统一边界鉴权**：经典 12 微服务拆分模式下，网关经 `ForwardAuth` 集中校验令牌，下游服务信任网关注入的 `X-Auth-*` 头；可选的高密度 `allinone-core` 模式下，6 个高频核心域在进程内经 16 分片 L1 缓存直接验签（免除跨容器 `ForwardAuth` 跳），同时继续在 `:8082/internal/verify` 为外部 6 个独立服务（`notify`/`ai`/`bpm`/`cc`/`im`/`ticket`）提供零改动鉴权兼容。
- **原生 DNS gRPC 服务发现**：内部跨服务 gRPC（`:9081` monitor、`:9082` audit、`:9083` identity）默认走原生 `dns:///` 发现，不再强依赖 Consul 进程。
- **独立迁移执行与 v2.x 前向演进**：`monitor/migrations/` 基于 `000001`–`000004` 四份干净的 v2.0.0 基线 SQL（覆盖全部 9 个 schema 与 73 张表）与 `000005`–`000007` 增量演进（PAT 令牌、AI Wave 2 基座、HR 组织架构与编制），由独立 `migrator` 服务执行升级与演练；后续严格遵循前向追加。
- **媒体面解耦**：呼叫媒体栈位于独立目录 `freeswitch-cc/`（FreeSWITCH + Go `control-api`），通过 HTTP 控制与 HMAC Webhook 回传话单，不污染业务服务镜像。

<details>
<summary>展开查看仓库目录结构</summary>

```text
gopherforge/
├── microservices/
│   ├── services/
│   │   ├── auth/ identity/ system/ audit/ file/   # 基础认证、RBAC、系统、审计与存储
│   │   ├── monitor/ notify/ migrator/             # 监控告警、通知中心与独立迁移器
│   │   ├── cmd/allinone/                          # 可选双模高密度核心入口（6 核合一）
│   │   ├── ai/ bpm/ cc/ im/ ticket/               # 5 大横向基础引擎（AI Agent / BPM / CC / IM / Ticket）
│   │   ├── api/                                   # Protobuf / gRPC 契约与生成代码
│   │   └── shared/                                # 跨服务公共库（启动/鉴权/L1缓存/指标/审计）
│   ├── web/                                       # React 19 + Ant Design 6 液态玻璃 + PWA/Capacitor + 静态 Demo
│   ├── docker-compose.yml                         # 单机 Compose 应用栈（12 API + migrate + frontend）
│   ├── docker-compose.infra.yml                   # 独立有状态数据栈（PG / Redis / NATS / MinIO）
│   ├── docker-stack.yml                           # Docker Swarm 经典 12 微服务滚动栈
│   └── docker-stack.allinone.yml                  # Docker Swarm 可选高密度核心栈（allinone-core 2×HA）
├── website/                                       # VitePress 中英文文档站（自动部署至 /docs/）
├── freeswitch-cc/                                 # FreeSWITCH 媒体服务与 control-api（独立部署）
├── platform/deploy/                               # Prometheus / Grafana / Alertmanager / Loki / OTel
└── docs/                                          # 架构设计、部署与安全文档
```

</details>

---

## 能力全景

### 核心平台底座（7 微服务 + 独立迁移器）

| 模块 | 核心能力 |
|---|---|
| **认证与 OAuth2/OIDC（`auth`）** | 邀请制注册、JWT 刷新与黑名单轮转、图形验证码、TOTP 双因素、登录防爆破、个人访问令牌 PAT（`sk-gf-*`）；完整 OAuth2（PKCE / `client_credentials`）与 OIDC（RS256 `id_token` / JWKS）授权服务端。 |
| **RBAC、组织架构图与多租户（`identity`）** | 用户、角色、权限（可视化裁决溯源图）、部门与 **HR 混合布局组织架构图（虚线汇报/编制 HC 坑位）**、岗位、菜单站点图与数据范围隔离；共享库 `tenant_id` 多租户、租户套餐越界拦截与热配置覆盖。 |
| **系统治理、代码生成与边缘 TLS（`system`）** | 字典、公告、DB 热配置、在线用户管理、短信通道/模板/日志、错误码、可视化 CRUD/关联代码生成器；ACME HTTP-01 边缘 TLS 证书自动签发、续期与 Traefik 热加载。 |
| **审计与事件总线（`audit`）** | NATS JetStream 批量消费、事务 Outbox 并发投递、出站 Webhook 签名派发、操作/登录/业务审计日志与留存治理。 |
| **文件存储与导入导出（`file`）** | MinIO S3 / 兼容云对象存储 / 本地存储抽象、HMAC 签名短链与通用 Excel 导入导出。 |
| **网关治理与可观测（`monitor`）** | Traefik 路由/服务探活、QPS/5xx/P99 监控、按路由发布 IP 黑白名单/限流/维护策略与告警回放；内置告警规则引擎、分布式任务心跳中心、Prometheus / Grafana / Loki / OTel 集成。 |
| **通知中心（`notify`）** | 站内信、邮件/短信/语音模板引擎、8×16 并发 Outbox 投递、重试与多通道告警触达。 |

### 横向基础设施引擎（5 微服务）

| 引擎 | 能力概要 |
|---|---|
| **AI Agent Infra（`ai`）** | 多模型 AES-GCM 加密热切换、故障转移熔断与探活、**OpenAI 兼容 API 网关（`/v1/chat/completions` + `sk-gf-*` 密钥）**、企业级 Hybrid RAG 知识库（文件上传分块 + RRF + 引用溯源）、**MCP 协议与自定义 HTTP 工具**、Agent Kernel（多轮会话/流式输出/HITL 审批台）与配额审计。 |
| **审批流与表单引擎（`bpm`）** | 可视化流程设计器（会签/或签/依次/条件分支/**并行网关 Fork-Join**/**SSRF 安全 Webhook 与 AI 预审节点**）、零代码动态表单（明细子表/`visibleWhen` 联动/三态字段权限）、审批编辑回写、任意节点退回、一键催办与挂起恢复。 |
| **FreeSWITCH 呼叫中心（`cc` + `freeswitch-cc`）** | **跨页不断线 WebPhone 软电话（一键免密上线 + 全局悬浮通话条）**、IVR 流程图、队列/响铃组、录音 `Range/206` 拖动、多租户隔离、**ASR 话者分离与 LLM 语义质检/重评**、语音通知与外呼风控。 |
| **IM 实时消息引擎（`im`）** | **可定制主题/位置/留资悬浮窗**、坐席工作台（`/` 话术快捷匹配 + **AI 辅助回复建议** + 关联工单直查）、WebSocket + NATS 多副本实时路由、技能组排队、向量知识库 RAG 预答与 MinIO 存储。 |
| **工单与 SLA 引擎（`ticket`）** | 工单状态机、**多租户工作日历 SLA（FRT 首次响应 + 解决时限 + 超时自动升级）**、条件自动分单规则、内部协同备注、多文件附件、IM 一键转工单；同时作为最小可读的独立业务微服务参考模板。 |

> **v2.0.0 主版本定位说明**：`v2.0.0` 将仓库全面收口为纯净的 **12 微服务通用平台底座 + 横向基础设施引擎脚手架**，移除 4 个垂直业务域（`crm`/`mp`/`pay`/`visibility`）与历史下线的 legacy Hermes，并将数据库迁移重置为 4 份干净的 v2.0.0 基线 SQL（支持全新初始化部署）。如需历史全业务版本，请检出 [`v1.1.0`](https://github.com/SuperiorChuo/gopherforge/releases/tag/v1.1.0) 标签；详见 [升级与迁移说明](https://superiorchuo.github.io/gopherforge/docs/reference/upgrade)。

---

## 界面预览

以下截图均来自真实运行界面，自动适配你的 GitHub 暗色 / 亮色主题：

<table>
  <tr>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/org-chart.png" />
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/org-chart-light.png" />
        <img alt="HR 组织架构图" src="docs/screenshots/org-chart.png" />
      </picture>
      <p align="center"><sub>HR 混合布局组织架构图（GraphCanvas）</sub></p>
    </td>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/gateway-topology.png" />
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/gateway-topology-light.png" />
        <img alt="Traefik 网关拓扑" src="docs/screenshots/gateway-topology.png" />
      </picture>
      <p align="center"><sub>Traefik 网关路由拓扑与双模健康监控</sub></p>
    </td>
  </tr>
  <tr>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/ai-agents.png" />
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/ai-agents-light.png" />
        <img alt="AI Agent 工作台" src="docs/screenshots/ai-agents.png" />
      </picture>
      <p align="center"><sub>AI Agent 基座 · 审批收件箱 / 会话 / MCP 工具</sub></p>
    </td>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/perm-trace.png" />
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/perm-trace-light.png" />
        <img alt="权限裁决溯源图" src="docs/screenshots/perm-trace.png" />
      </picture>
      <p align="center"><sub>权限诊断可视化裁决溯源图</sub></p>
    </td>
  </tr>
</table>

<details>
<summary>查看更多控制台界面（登录 / 用户 / 角色 / PostgreSQL / Redis）</summary>
<br/>
<table>
  <tr>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/login.png" />
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/login-light.png" />
        <img alt="登录页" src="docs/screenshots/login.png" />
      </picture>
      <p align="center"><sub>登录与租户 / 二步验证</sub></p>
    </td>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/users.png" />
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/users-light.png" />
        <img alt="用户管理" src="docs/screenshots/users.png" />
      </picture>
      <p align="center"><sub>用户与组织权限管理</sub></p>
    </td>
  </tr>
  <tr>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/roles.png" />
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/roles-light.png" />
        <img alt="角色与数据范围" src="docs/screenshots/roles.png" />
      </picture>
      <p align="center"><sub>角色与数据范围控制</sub></p>
    </td>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/mysql.png" />
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/mysql-light.png" />
        <img alt="数据库监控" src="docs/screenshots/mysql.png" />
      </picture>
      <p align="center"><sub>PostgreSQL 与资源监控</sub></p>
    </td>
  </tr>
</table>
<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/redis.png" />
    <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/redis-light.png" />
    <img alt="Redis 监控" src="docs/screenshots/redis.png" width="85%" />
  </picture>
</p>
</details>

---

## 技术栈一览

| 层级 | 核心技术 |
|---|---|
| **后端与数据** | Go 1.27 · Gin 1.12 · GORM 1.31 / pgx · PostgreSQL 18（pgvector）· Redis 8 · goose |
| **前端与多端** | React 19 · TypeScript · Vite 8 · Ant Design 6 · Redux Toolkit · React Router 7 · i18next · Capacitor 8 |
| **网关与通信** | Traefik（ForwardAuth & 动态策略）· NATS JetStream · gRPC / Protobuf · OpenAPI 3.1 · SIP.js |
| **可观测与存储** | Prometheus · Grafana · Alertmanager · Loki / Promtail · OpenTelemetry / Jaeger · MinIO S3 |
| **交付与工程** | Docker Compose · Docker Swarm（`start-first`）· GitHub Actions · Playwright E2E · 全中文 Conventional Commits |

---

## 文档与协作

- **文档站**：[快速上手](https://superiorchuo.github.io/gopherforge/docs/guide/getting-started) · [架构总览](https://superiorchuo.github.io/gopherforge/docs/guide/architecture) · [生产部署](https://superiorchuo.github.io/gopherforge/docs/reference/deployment) · [版本升级](https://superiorchuo.github.io/gopherforge/docs/reference/upgrade) · [常见问题 FAQ](https://superiorchuo.github.io/gopherforge/docs/reference/faq)
- **项目规范**：[贡献指南](CONTRIBUTING.md)（提交标题与正文均须使用中文）· [行为准则](CODE_OF_CONDUCT.md) · [安全说明](SECURITY.md) · [公开范围说明](docs/sync-policy.md)
- **安全提醒**：生产上线前请务必替换默认管理员密码、`JWT_SECRET`、数据库/Redis/MinIO 密钥并收敛 `CORS_ALLOW_ORIGINS`。

## License

基于 [MIT License](LICENSE) 开源。
