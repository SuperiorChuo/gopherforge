<p align="center">
  <a href="https://superiorchuo.github.io/gopherforge/docs/">
    <img src="docs/screenshots/hero-banner.png" alt="GopherForge — Enterprise Go Microservices & Operations Platform" width="100%" />
  </a>
</p>

<p align="center">
  <strong>开源企业级 Go 微服务管理与运营中台</strong><br/>
  双模架构（经典 16 微服务 / 高密度 <code>allinone-core</code>）· React 19 + Ant Design 6 液态玻璃 · Traefik 零停机治理 · 底座与可插拔业务域一体
</p>

<p align="center">
  <a href="https://github.com/SuperiorChuo/gopherforge/releases/latest"><img src="https://img.shields.io/github/v/release/SuperiorChuo/gopherforge?style=flat-square&label=Release&color=4f46e5" alt="Latest Release" /></a>
  <a href="https://github.com/SuperiorChuo/gopherforge/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/SuperiorChuo/gopherforge/ci.yml?style=flat-square&label=CI" alt="CI" /></a>
  <img src="https://img.shields.io/badge/Go-1.27.4-0891b2?style=flat-square" alt="Go 1.27.4" />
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
| **双模架构与真·零停机** | 同一套代码支持两种运行形态：经典 16 独立微服务，或将 6 个高频核心底座合一为双副本高可用 `allinone-core`（核心容器 **-80%**、内存 **-65%**、零 ForwardAuth 网络跳）；配合 5s 优雅排空与 Traefik 1s 主动探活实现 `start-first` 零停机滚动更新。 |
| **现代 React 液态玻璃多端统一** | React 19 + TypeScript + Vite 8 + Ant Design 6，全站升级 Dinggao 液态玻璃光学质感与微交互、深空暗色 / 白蓝亮色双主题、中英文 i18n、静态 9 级预压缩与 PWA / Capacitor 移动端工作台。 |
| **高吞吐底座开箱即用** | 内置 16 分片进程内 L1 鉴权缓存（Pub/Sub 跨副本失效，Redis 鉴权命令 **-99%**）、原生 `dns:///` 无 Consul gRPC 发现、RBAC 数据范围、多租户套餐、OAuth2/OIDC 服务端、BPM 审批流、Traefik 网关策略治理与告警回放、边缘 TLS 自动签发与可视化代码生成器。 |
| **底座与业务域清晰分层** | 平台底座与 AI / IM 客服 / FreeSWITCH 呼叫中心 / CRM / 公众号与自媒体 / 工单 / AI 可见度松耦合解耦，按需保留或裁剪；与同类项目差异见 [同类对比](docs/comparison.md)。 |

---

## 快速开始

依赖 **Docker Desktop / Docker Engine 24+**。克隆仓库后一条命令拉起共享网络、有状态数据栈与应用栈（数据栈与应用栈分离，重建应用不会触碰数据库与缓存卷）：

```bash
git clone --branch v1.1.0 https://github.com/SuperiorChuo/gopherforge.git
cd gopherforge/microservices && cp .env.example .env
cd .. && make compose-up
```

<details>
<summary>使用 GHCR 官方多架构镜像直接启动（linux/amd64 · linux/arm64，共 19 个镜像）</summary>

```bash
cd microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v1.1.0
docker compose pull && docker compose up -d --no-build
```

</details>

<details>
<summary>高密度生产模式：Swarm 双模 allinone-core（6 核合一 2×HA + 10 独立业务微服务）</summary>

```bash
cd microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v1.1.0
# 核心 6 域（auth/identity/system/audit/file/monitor）以 2 副本零跳模式运行，
# 内置 8081–8086 兼容端口与 9081–9083 gRPC，其余 10 个业务微服务无缝互通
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

    subgraph Core["Core Platform · 基础底座"]
        AUTH["auth · JWT / OIDC"]
        IDT["identity · RBAC / Tenant"]
        SYS["system · Config / Codegen / TLS"]
        AUD["audit · Outbox / Logs"]
        FILE["file · MinIO / Local"]
        MON["monitor · Gateway / Alerts"]
        MIG["migrator · Goose Runner"]
        BPM["bpm · Workflow Engine"]
        NTF["notify · Inbox / Channels"]
        AI["ai · Models / KB / Agent"]
        PAY["pay · Mock Channel"]
    end

    subgraph Domains["Pluggable Business Domains · 实验业务线"]
        IM["im · Support"]
        CC["cc · Call Center"]
        CRM["crm · Sales"]
        MP["mp · Social / OA"]
        TKT["ticket · SLA"]
        VIS["visibility · SEO / GEO"]
    end

    GW -. "ForwardAuth" .-> AUTH
    GW --> Core
    GW --> Domains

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

- **双模统一边界鉴权**：经典拆分模式下，网关经 `ForwardAuth` 集中校验令牌，下游服务信任网关注入的 `X-Auth-*` 头；高密度 `allinone-core` 模式下，6 个核心域在进程内经 16 分片 L1 缓存直接验签（免除跨容器 `ForwardAuth` 跳），同时继续在 `:8082/internal/verify` 为外部 10 个独立业务微服务提供零改动鉴权兼容。
- **原生 DNS gRPC 服务发现**：内部跨服务 gRPC（`:9081` monitor、`:9082` audit、`:9083` identity）默认走原生 `dns:///` 发现，不再强依赖 Consul 进程。
- **独立迁移执行**：`monitor/migrations/` 持有版本化 goose SQL 真源，`migrator` 作为独立迁移器进程/镜像执行升级与演练；公开升级严格遵循前向追加，禁止对生产库执行 down/reset。
- **媒体面解耦**：呼叫媒体栈位于独立目录 `freeswitch-cc/`（FreeSWITCH + Go `control-api`），通过 HTTP 控制与 HMAC Webhook 回传话单，不污染业务服务镜像。

<details>
<summary>展开查看仓库目录结构</summary>

```text
gopherforge/
├── microservices/
│   ├── services/
│   │   ├── auth/ identity/ system/ audit/ file/   # 基础认证、RBAC、系统、审计与存储
│   │   ├── monitor/ migrator/ cmd/allinone/       # 监控告警、独立迁移器与双模 6 核合一入口
│   │   ├── ai/ notify/ bpm/ pay/                  # AI 平台、通知中心、审批流与支付（mock）
│   │   ├── im/ cc/ crm/ mp/ visibility/ ticket/   # 可插拔实验业务域
│   │   ├── api/                                   # Protobuf / gRPC 契约与生成代码
│   │   └── shared/                                # 跨服务公共库（启动/鉴权/L1缓存/指标/审计）
│   ├── web/                                       # React 19 + Ant Design 6 液态玻璃 + PWA/Capacitor + 静态 Demo
│   ├── docker-compose.yml                         # 单机 Compose 应用栈
│   ├── docker-compose.infra.yml                   # 独立有状态数据栈（PG / Redis / NATS / MinIO）
│   ├── docker-stack.yml                           # Docker Swarm 经典 16 微服务滚动栈
│   └── docker-stack.allinone.yml                  # Docker Swarm 双模高密度核心栈（allinone-core 2×HA）
├── website/                                       # VitePress 中英文文档站（自动部署至 /docs/）
├── freeswitch-cc/                                 # FreeSWITCH 媒体服务与 control-api（独立部署）
├── clients/hermes-manager/                        # 跨平台终端 Go 管理守护程序
├── platform/deploy/                               # Prometheus / Grafana / Alertmanager / Loki / OTel
└── docs/                                          # 架构设计、部署与安全文档
```

</details>

---

## 能力全景

### 核心平台底座

| 模块 | 核心能力 |
|---|---|
| **认证与 OAuth2/OIDC** | 邀请制注册、JWT 刷新与黑名单轮转、图形验证码、TOTP 双因素、登录防爆破与安全事件；完整 OAuth2（PKCE / `client_credentials`）与 OIDC（RS256 `id_token` / JWKS）授权服务端。 |
| **RBAC 与多租户 SaaS** | 用户、角色、权限（树/表视图 + 权限诊断）、部门、岗位、菜单与数据范围隔离；共享库 `tenant_id` 多租户、租户套餐越界拦截与租户级热配置覆盖。 |
| **系统治理与边缘 TLS** | 字典、公告、DB 热配置、在线用户管理、短信通道/模板/日志、敏感词、错误码、出站 Webhook；ACME HTTP-01 边缘 TLS 证书自动签发、续期与 Traefik 热加载。 |
| **代码生成与文件存储** | 可视化代码生成器（表选择、字段/树表/主子表/多对多关联、计划预览、ZIP 导出）；MinIO S3 / 本地文件上传、通用 Excel 导入导出。 |
| **审批流引擎（BPM）** | 仿钉钉流程设计器、零代码表单构建器（字段级权限）、会签/或签/依次、条件分支、加签委派、超时自动动作、统计报表与业务终态回调。 |
| **网关治理与可观测** | Traefik 路由/服务探活、QPS/5xx/P99 监控、按路由发布 IP 黑白名单/限流/维护策略与告警回放；内置告警规则引擎、分布式任务心跳中心、Prometheus / Grafana / Loki / OTel 集成。 |
| **AI 平台与通知中心** | 多模型 AES-GCM 加密热切换、pgvector 知识库、内嵌 Agent Worker、Token 用量与配额治理；站内信、邮件/短信模板与多通道告警触达。 |

### 可插拔业务域与成熟度边界

| 业务域 | 能力概要 | 状态 |
|---|---|---|
| **IM 智能客服** | 埋码访客组件、坐席工作台、知识库 RAG 预答、客户 360、质检与敏感词 | `Experimental` |
| **呼叫中心（CC）** | WebPhone 软电话、IVR、队列/响铃组、录音与 ASR 质检、外呼风控与计费（完整运行需部署 `freeswitch-cc` 与 `CC_FS_API_BASE`） | `Experimental` |
| **销售 CRM** | 线索三级分配、客户公海自动回收、六阶段拖拽商机管道、合同回款接入 BPM 审批、IM/来电联动 | `Experimental` |
| **公众号与自媒体** | 多账号管理、AI 文章生成、粉丝/菜单/消息管理、多平台内容发布导出 | `Experimental` |
| **工单系统** | 状态机、派单、评论、默认 SLA 超时追踪、IM 会话一键转工单 | `Experimental` |
| **搜索与 AI 可见度** | 品牌竞品管理、SEO 排名监测、GEO 大模型提及分析与批次对比 | `Experimental` |
| **支付中心** | 订单/退款状态机、幂等建单、独立收银台与回调重推（**仅内置 mock 渠道，微信/支付宝适配器尚未实现**） | `Mock only` |

> **v1.x 兼容边界**：核心平台底座与稳定 API 自 `1.0.0` 起遵循 SemVer 向后兼容约定（`1.1.0` 全量兼容既有契约与独立 16 服务部署形态）；上表 `Experimental` 业务域及 `Mock only` 支付渠道仍可能随版本演进，上线生产前请单独评估并按 [升级指南](https://superiorchuo.github.io/gopherforge/docs/reference/upgrade) 完成隔离演练。

---

## 界面预览

以下截图均来自真实运行界面，自动适配你的 GitHub 暗色 / 亮色主题：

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

<details>
<summary>查看更多监控界面（Redis 实时监控）</summary>
<br/>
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
