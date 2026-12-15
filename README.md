<p align="center">
  <a href="https://superiorchuo.github.io/gopherforge/docs/">
    <picture>
      <source media="(max-width: 655px) and (prefers-color-scheme: dark)" srcset="docs/screenshots/hero-banner-mobile-dark.png" />
      <source media="(max-width: 655px)" srcset="docs/screenshots/hero-banner-mobile.png" />
      <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/hero-banner-dark.png" />
      <img src="docs/screenshots/hero-banner.png" alt="GopherForge · 开源 Go 微服务脚手架与 React 管理台" width="100%" />
    </picture>
  </a>
</p>

<p align="center">
  <a href="#快速开始"><strong>快速开始</strong></a>
  &nbsp;·&nbsp;
  <a href="https://superiorchuo.github.io/gopherforge/"><strong>在线体验</strong></a>
  &nbsp;·&nbsp;
  <a href="https://superiorchuo.github.io/gopherforge/docs/"><strong>文档站</strong></a>
  &nbsp;·&nbsp;
  <a href="https://github.com/SuperiorChuo/gopherforge/wiki"><strong>Wiki</strong></a>
  &nbsp;·&nbsp;
  <a href="README.en.md"><strong>English</strong></a>
</p>

<p align="center">
  <a href="https://github.com/SuperiorChuo/gopherforge/releases/tag/v2.2.0"><img src="https://img.shields.io/badge/release-v2.2.0-2563D8?style=flat&amp;labelColor=474E58" alt="Release v2.2.0" /></a>
  <img src="https://img.shields.io/badge/Go-1.27.5-087F98?style=flat&amp;labelColor=474E58" alt="Go 1.27.5" />
  <img src="https://img.shields.io/badge/React-19-1878B5?style=flat&amp;labelColor=474E58" alt="React 19" />
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-228053?style=flat&amp;labelColor=474E58" alt="MIT License" /></a>
</p>

**GopherForge** 为企业后台提供 7 个平台服务和 5 个业务引擎。用户、角色、租户和审计可以直接复用，审批、工单、即时通讯、呼叫中心与 AI 助手按需接入。

## 快速开始

请在独立的 Linux 测试环境中安装 Git、Make、Docker Engine 24+ 和 Docker Compose v2。使用空数据卷，首次启动时会自动创建数据库并执行迁移。

```bash
git clone --depth 1 --branch v2.2.0 https://github.com/SuperiorChuo/gopherforge.git
cd gopherforge
cp -n microservices/.env.example microservices/.env
# 核对 microservices/.env 中的端口与密钥后启动
make compose-up
```

在测试机上打开 `http://localhost:8000`，使用开发账号 `admin` / `admin123` 登录并立即修改密码。[查看完整步骤 →](https://github.com/SuperiorChuo/gopherforge/wiki/快速开始)

## 控制台预览

<p align="center">
  <a href="https://superiorchuo.github.io/gopherforge/">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dashboard.png" />
      <img src="docs/screenshots/dashboard-light.png" alt="GopherForge 控制台概览" width="100%" />
    </picture>
  </a>
  <br/>
  <sub>在线演示使用浏览器中的模拟数据。请用虚构的账号和密码体验。</sub>
</p>

## 服务一览

| 分组 | 服务 |
| --- | --- |
| [平台服务](#核心平台底座7-微服务--独立迁移器) | 认证、组织与权限、系统管理、日志审计、文件、监控、通知 |
| [业务引擎](#横向基础设施引擎5-微服务) | AI 助手、流程审批、呼叫中心、即时通讯、工单 |
| [数据库迁移](microservices/services/migrator) | 独立的 `migrator` 任务，在 Compose 中名为 `migrate` |

<details>
<summary>展开目录结构</summary>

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
│   ├── docker-compose.yml                         # 单机 Compose 应用栈（12 API + migrate + gateway + frontend）
│   ├── docker-compose.infra.yml                   # 独立有状态数据栈（PG / Redis / NATS / 可选 MinIO）
│   ├── docker-stack.yml                           # Docker Swarm 经典 12 微服务滚动栈
│   └── docker-stack.allinone.yml                  # Docker Swarm 可选高密度核心栈（allinone-core 2×HA）
├── website/                                       # VitePress 中英文文档站（自动部署至 /docs/）
├── freeswitch-cc/                                 # FreeSWITCH 媒体服务与 control-api（独立部署）
├── platform/deploy/                               # Prometheus / Grafana / Alertmanager / Loki / OTel
└── docs/                                          # 架构设计、部署与安全文档
```

</details>

## 启动方式与访问地址

`make compose-up` 会创建共享网络，先启动 PostgreSQL、Redis 和 NATS，再构建应用。`make compose-down` 只停止并移除应用栈容器，数据栈继续运行。以下替代方案从仓库根目录执行，先按[快速开始](#快速开始)准备好 `microservices/.env`。

<details>
<summary>不用 Make，直接运行 Docker Compose</summary>

```bash
cd microservices
docker network inspect go-admin-kit-net >/dev/null 2>&1 || \
  docker network create --subnet 172.28.0.0/16 go-admin-kit-net
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml up -d
docker compose --profile compose-fallback up -d --build
```

</details>

<details>
<summary>从 GHCR 拉取预构建镜像</summary>

[发布工作流](.github/workflows/release.yml)包含 15 个镜像，覆盖 `linux/amd64` 和 `linux/arm64`。单机 Compose 使用其中 14 个，另一个是 Swarm 的 `allinone`。使用前请在[发行说明](https://github.com/SuperiorChuo/gopherforge/releases/tag/v2.2.0)核对镜像与平台。

```bash
make -C microservices compose-infra
cd microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v2.2.0
docker compose --profile compose-fallback pull
docker compose --profile compose-fallback up -d --no-build
```

</details>

<details>
<summary>用 Swarm 合并部署 6 个核心服务</summary>

以下命令只部署 `allinone-core` 的两个副本。先准备好 Swarm、共享的 overlay 网络、数据栈和迁移任务。网关、前端、`notify` 及 5 个业务引擎需另行部署。避免让独立核心服务与合并服务同时接管同一路由。

```bash
cd microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v2.2.0
docker compose -f docker-stack.allinone.yml config \
  | sed -e '/^name:/d' -e 's/\(cpus: \)\([0-9][0-9.]*\)$/\1"\2"/' \
  | docker stack deploy --resolve-image never -c - gak-core
```

详见 [docs/deployment.md](docs/deployment.md) 与 [文档站 · 生产部署指南](https://superiorchuo.github.io/gopherforge/docs/reference/deployment.html)。

</details>

<details>
<summary>本地源码联调（数据栈容器化 + 本机 Go / Vite HMR）</summary>

```bash
# 终端 1 启动 PG / Redis / NATS
make -C microservices compose-infra

# 终端 2 按需启动调试中的 Go 服务（如 auth）
cd microservices/services/auth && go run ./cmd

# 终端 3 启动前端 HMR（默认端口 5174）
cd microservices/web && npm ci && npm run dev
```

完整联调步骤见 [LOCAL_SETUP.md](LOCAL_SETUP.md)。

</details>

| 入口 | 默认地址 | 说明 |
|---|---|---|
| **统一网关（推荐）** | `http://localhost:8000` | 通过 Traefik 访问管理台与 API |
| **前端直连** | `http://localhost:3000` | 静态构建入口（生产建议统一经网关） |
| **健康探针** | `http://localhost:8000/api/v1/health/ready` | 检查接收请求的服务及其依赖 |

> 生产部署（HTTPS、密钥轮换、备份与回滚演练）见 [文档站 · 生产部署指南](https://superiorchuo.github.io/gopherforge/docs/reference/deployment.html)。

---

## 为什么选择 GopherForge

GopherForge（曾用名 `go-admin-kit`）将独立的 Go 服务与桌面、移动端共用的 React 管理台放在同一仓库中。

| 维度 | 设计取舍 |
| --- | --- |
| 部署 | 12 个 API 服务可以分别部署，也可以用两个 `allinone-core` 副本合并运行其中 6 个服务。Traefik 支持主动探活，Swarm 支持 `start-first` 滚动更新。 |
| 界面 | React 19、TypeScript、Vite 8 与 Ant Design 6 提供深浅双主题、中英文界面、静态资源预压缩及 PWA / Capacitor 移动工作台。 |
| 访问控制与运维 | 16 分片进程内鉴权缓存通过 Redis Pub/Sub 同步失效。内置 gRPC DNS 发现、RBAC 数据范围、多租户套餐、OAuth2/OIDC、网关策略、告警回放、ACME 证书管理和可视化代码生成器。 |
| 扩展 | 审批、工单、即时通讯、呼叫中心和 AI 服务可按需接入。选型时可以参考[同类对比](docs/comparison.md)。 |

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

    MIG["migrator · Goose Runner"] --> PG
    Core --- PG & RD
    AUTH -- "Events" --> NATS --> AUD
    FILE --- S3
    CC <--> FS
```

- **双模统一边界鉴权**：经典 12 微服务拆分模式下，网关经 `ForwardAuth` 集中校验令牌，下游服务信任网关注入的 `X-Auth-*` 头；可选的高密度 `allinone-core` 模式下，6 个高频核心域在进程内经 16 分片 L1 缓存直接验签（免除跨容器 `ForwardAuth` 跳），同时继续在 `:8082/internal/verify` 为外部 6 个独立服务（`notify`/`ai`/`bpm`/`cc`/`im`/`ticket`）提供零改动鉴权兼容。
- **原生 DNS gRPC 服务发现**：内部跨服务 gRPC（`:9081` monitor、`:9082` audit、`:9083` identity）默认走原生 `dns:///` 发现，不再强依赖 Consul 进程。
- **独立迁移任务** 由 `migrator` 执行。[SQL 目录](microservices/services/monitor/migrations)保留 v2.0.0 的四份基线（`000001`–`000004`），v2.2.0 的增量迁移已追加至 `000018`。
- **媒体面解耦**：呼叫媒体栈位于独立目录 `freeswitch-cc/`（FreeSWITCH + Go `control-api`），通过 HTTP 控制与 HMAC Webhook 回传话单，不污染业务服务镜像。

---

## 能力全景

### 核心平台底座（7 微服务 + 独立迁移器）

| 模块 | 核心能力 |
|---|---|
| **认证与 OAuth2/OIDC（`auth`）** | 邀请制注册、JWT 刷新与黑名单轮转、图形验证码、TOTP 双因素、登录防爆破、个人访问令牌 PAT（`gf_pat_*`）；完整 OAuth2（PKCE / `client_credentials`）与 OIDC（RS256 `id_token` / JWKS）授权服务端。 |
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

> **v2.0.0 主版本定位说明**：`v2.0.0` 将仓库全面收口为纯净的 **12 微服务通用平台底座 + 横向基础设施引擎脚手架**，移除 4 个垂直业务域（`crm`/`mp`/`pay`/`visibility`）与历史下线的 legacy Hermes，并将数据库迁移重置为 4 份干净的 v2.0.0 基线 SQL（支持全新初始化部署）。如需历史全业务版本，请检出 [`v1.1.0`](https://github.com/SuperiorChuo/gopherforge/releases/tag/v1.1.0) 标签；详见 [升级与迁移说明](https://superiorchuo.github.io/gopherforge/docs/reference/upgrade.html)。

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

- [最新版本](https://github.com/SuperiorChuo/gopherforge/releases/latest) · [更新日志](CHANGELOG.md) · [持续集成](https://github.com/SuperiorChuo/gopherforge/actions/workflows/ci.yml)
- **文档站**：[快速上手](https://superiorchuo.github.io/gopherforge/docs/guide/getting-started.html) · [架构总览](https://superiorchuo.github.io/gopherforge/docs/guide/architecture.html) · [生产部署](https://superiorchuo.github.io/gopherforge/docs/reference/deployment.html) · [版本升级](https://superiorchuo.github.io/gopherforge/docs/reference/upgrade.html) · [常见问题 FAQ](https://superiorchuo.github.io/gopherforge/docs/reference/faq.html)
- **项目规范**：[贡献指南](CONTRIBUTING.md)（提交标题与正文均须使用中文）· [行为准则](CODE_OF_CONDUCT.md) · [安全说明](SECURITY.md) · [公开范围说明](docs/sync-policy.md)
- **安全提醒**：生产上线前请务必替换默认管理员密码、`JWT_SECRET`、数据库/Redis/MinIO 密钥并收敛 `CORS_ALLOW_ORIGINS`。

## License

基于 [MIT License](LICENSE) 开源。
