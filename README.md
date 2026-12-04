<!-- <p align="center">
  <img src="docs/screenshots/wechat-group.png" alt="GopherForge 微信交流群二维码" width="400" /><br/>
  <strong>📱 欢迎加群 · 加我拉群，一起交流使用与开发</strong>
</p> -->

# 🚀 GopherForge · Go 微服务管理与业务平台

**GopherForge**（曾用名 `go-admin-kit`）是一套**开源的企业级 Go 微服务管理与业务平台**：后端 Go + Gin 按域拆分 **16 个业务/基础 API 服务 + 1 个独立迁移器（`migrator`）**（认证 / RBAC / 系统 / 审计 / 文件 / 监控 / 通知 / AI / BPM / 支付等底座，以及 IM 客服、呼叫中心、CRM、公众号与自媒体、工单、AI 可见度业务线），前端 React 19 + Ant Design 6（支持中英文双语与 PWA / Capacitor 移动端壳），Traefik 网关统一鉴权与治理，`make compose-up` 一条命令拉起全栈（数据栈与应用栈分离，重建应用不触碰数据）。

> 0.x 阶段项目：API、数据库表结构和生成代码格式仍可能调整。最新正式版见下方 **Release 徽章** 与 [CHANGELOG](CHANGELOG.md)，升级注意事项见[文档站 · 版本升级](https://superiorchuo.github.io/gopherforge/docs/reference/upgrade)；上线前请按部署文档完成密钥替换、迁移备份和回滚演练。
>
> 本仓库为**单一微服务主仓**（统一承载后端服务、React 前端与 Demo、FreeSWITCH 呼叫媒体与 `website/` 文档站；历史单体与旧脚手架拆分线已退役不再维护）。最新主线已拆分独立 `migrator` 迁移服务、增强网关管理/告警回放，并支持 `system` 双副本高可用与 `start-first` 零停机滚动更新。查看 [v0.9.0 发行说明](https://github.com/SuperiorChuo/gopherforge/releases/tag/v0.9.0)。

- **适合谁**：需要快速搭建企业内部管理平台 / SaaS 管理后台的 Go 团队；前端更熟 React 而不想用 Vue 的团队；想要真微服务架构（而非单体）作为起点、又不想背业务包袱的项目。
- **和同类有何不同**：底座与业务域分层、业务线可按需裁剪——对比 gin-vue-admin、go-admin、RuoYi 系见 [同类项目对比](docs/comparison.md)。
- **多快能跑起来**：克隆后 `make compose-up`，拉起网关 + 16 服务 + 前端 + PostgreSQL/Redis/NATS（所需时间取决于机器资源与镜像下载）；或先玩 [在线 Demo](https://superiorchuo.github.io/gopherforge/)（纯前端假数据，任意账号可登录）。

<p align="center">
  <strong>✨ 企业级微服务中台 · 底座 + 业务域一体 · 开箱即用 ✨</strong><br/>
  🐹 Go + Gin &nbsp;·&nbsp; ⚛️ React 19 + Ant Design 6 &nbsp;·&nbsp; 🧩 Traefik 网关 + 16 API 服务 + 独立 Migrator
</p>

<p align="center">
  <a href="https://superiorchuo.github.io/gopherforge/"><strong>🖥️ 在线体验 Demo →</strong></a> · <a href="https://superiorchuo.github.io/gopherforge/docs/"><strong>📖 文档站</strong></a> · <a href="README.en.md">English</a><br/>
  <sub>纯前端演示模式（假数据，任意账号可登录）；完整功能克隆后 <code>make compose-up</code> 一键启动，或直接拉 ghcr 官方多架构镜像；版本说明见 <a href="CHANGELOG.md">CHANGELOG</a></sub>
</p>

<p align="center">
  <a href="https://github.com/SuperiorChuo/gopherforge/releases/latest"><img src="https://img.shields.io/github/v/release/SuperiorChuo/gopherforge?logo=github&label=Release&color=2ea44f" alt="Latest Release" /></a>
  <a href="https://github.com/SuperiorChuo/gopherforge/actions/workflows/ci.yml"><img src="https://github.com/SuperiorChuo/gopherforge/actions/workflows/ci.yml/badge.svg" alt="CI" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue.svg?logo=open-source-initiative&logoColor=white" alt="License" /></a>
  <a href="https://github.com/SuperiorChuo/gopherforge"><img src="https://img.shields.io/github/stars/SuperiorChuo/gopherforge?style=flat&logo=github" alt="Stars" /></a>
  <a href="https://github.com/SuperiorChuo/gopherforge/network/members"><img src="https://img.shields.io/github/forks/SuperiorChuo/gopherforge?style=flat&logo=github" alt="Forks" /></a>
  <a href="https://github.com/SuperiorChuo/gopherforge/issues"><img src="https://img.shields.io/github/issues/SuperiorChuo/gopherforge?logo=github" alt="Issues" /></a>
  <img src="https://img.shields.io/badge/PRs-Welcome-brightgreen.svg?logo=git&logoColor=white" alt="PRs Welcome" />
</p>

<p align="center">
  <img src="https://img.shields.io/badge/🐹_Go-1.27.4-00ADD8?logo=go&logoColor=white" alt="Go" />
  <img src="https://img.shields.io/badge/Gin-1.12-08A4E0?logo=go&logoColor=white" alt="Gin" />
  <img src="https://img.shields.io/badge/GORM-1.31-00ADD8?logo=go&logoColor=white" alt="GORM" />
  <img src="https://img.shields.io/badge/🔐_JWT-v5-000000?logo=jsonwebtokens&logoColor=white" alt="JWT" />
  <img src="https://img.shields.io/badge/🐘_PostgreSQL-18-4169E1?logo=postgresql&logoColor=white" alt="PostgreSQL" />
  <img src="https://img.shields.io/badge/🔴_Redis-8-DC382D?logo=redis&logoColor=white" alt="Redis" />
  <img src="https://img.shields.io/badge/goose-migrations-2E8B57?logo=databricks&logoColor=white" alt="goose" />
</p>

<p align="center">
  <img src="https://img.shields.io/badge/⚛️_React-19-61DAFB?logo=react&logoColor=black" alt="React" />
  <img src="https://img.shields.io/badge/📘_TypeScript-5%2B-3178C6?logo=typescript&logoColor=white" alt="TypeScript" />
  <img src="https://img.shields.io/badge/⚡_Vite-8-646CFF?logo=vite&logoColor=white" alt="Vite" />
  <img src="https://img.shields.io/badge/🎨_Ant%20Design-6-0170FE?logo=antdesign&logoColor=white" alt="Ant Design" />
  <img src="https://img.shields.io/badge/Redux%20Toolkit-2-764ABC?logo=redux&logoColor=white" alt="Redux Toolkit" />
  <img src="https://img.shields.io/badge/React%20Router-7-CA4245?logo=reactrouter&logoColor=white" alt="React Router" />
  <img src="https://img.shields.io/badge/Axios-HTTP-5A29E4?logo=axios&logoColor=white" alt="Axios" />
</p>

<p align="center">
  <img src="https://img.shields.io/badge/🚪_Traefik-Gateway-24A1C1?logo=traefikproxy&logoColor=white" alt="Traefik" />
  <img src="https://img.shields.io/badge/📡_NATS-JetStream-27AAE1?logo=natsdotio&logoColor=white" alt="NATS" />
  <img src="https://img.shields.io/badge/🐳_Docker-Compose-2496ED?logo=docker&logoColor=white" alt="Docker" />
  <img src="https://img.shields.io/badge/📜_OpenAPI-3.1-6BA539?logo=openapiinitiative&logoColor=white" alt="OpenAPI" />
  <img src="https://img.shields.io/badge/📈_Prometheus-E6522C?logo=prometheus&logoColor=white" alt="Prometheus" />
  <img src="https://img.shields.io/badge/📊_Grafana-F46800?logo=grafana&logoColor=white" alt="Grafana" />
  <img src="https://img.shields.io/badge/⚙️_GitHub%20Actions-2088FF?logo=githubactions&logoColor=white" alt="GitHub Actions" />
</p>

---

## ✨ 为什么选 GopherForge

| 亮点 | 说明 |
|:-----|:-----|
| 🧩 **单仓微服务一体** | 基础设施服务（认证/RBAC/系统/审计/文件/监控/迁移/通知/审批）与业务域（IM/呼叫/CRM/公众号/AI/工单/可见度）统一在单仓演进，按需裁剪；同时内置 `website/` 文档站与静态 Demo。 |
| ⚠️ **边界清晰** | IM / 呼叫 / CRM / 公众号 / 工单 / 可见度为实验业务线（API 与表结构可能调整）；支付当前仅 mock 渠道，微信/支付宝适配器尚未实现。 |
| ⚛️ **多端统一体验** | React 19 + Ant Design 6 深空/亮色双主题、中英文 i18n、PWA / Capacitor 移动端壳，全模块统一液态玻璃视觉语言。 |
| 🐳 **开箱即用 & 零停机** | Docker Compose 一键拉起（数据栈与应用栈分离）；内置 Docker Swarm 滚动零停机配置（`start-first` + `system` 双副本高可用）。 |
| 🏗️ **工程与可观测完备** | CI、OpenAPI 3.1、gRPC 契约、边缘 TLS 自动签发、Traefik 网关策略治理、Prometheus/Grafana/Loki/OTel 与对象存储。 |
| 🛠️ **易扩展** | 加业务能力 = 加一个微服务 + 网关标签，不污染底座；内置可视化代码生成器加速二开。 |

---

## 🖼️ 项目截图

| 页面 | 🌌 深空暗色 | ☁️ 白蓝亮色 |
| --- | --- | --- |
| 🔐 登录页 | ![深空暗色登录页](docs/screenshots/login.png) | ![白蓝亮色登录页](docs/screenshots/login-light.png) |
| 📊 系统概览 | ![深空暗色系统概览](docs/screenshots/dashboard.png) | ![白蓝亮色系统概览](docs/screenshots/dashboard-light.png) |
| 👥 用户管理 | ![深空暗色用户管理](docs/screenshots/users.png) | ![白蓝亮色用户管理](docs/screenshots/users-light.png) |
| 🛡️ 角色管理 | ![深空暗色角色管理](docs/screenshots/roles.png) | ![白蓝亮色角色管理](docs/screenshots/roles-light.png) |
| 🐘 数据库监控 | ![深空暗色数据库监控](docs/screenshots/mysql.png) | ![白蓝亮色数据库监控](docs/screenshots/mysql-light.png) |
| 🔴 Redis 监控 | ![深空暗色 Redis 监控](docs/screenshots/redis.png) | ![白蓝亮色 Redis 监控](docs/screenshots/redis-light.png) |

> 截图来自真实运行界面，统一使用桌面视口。

---

## 🧰 技术栈全景

### 🐹 后端

| 层级 | 技术 | 说明 |
|------|------|------|
| 语言 | **Go 1.27** | 高性能、强类型；采用 generic methods 与新版标准库 |
| HTTP | **Gin** | 路由与中间件 |
| ORM | **GORM** + **pgx** | PostgreSQL 访问 |
| 迁移 | **goose** | 版本化 SQL 迁移 |
| 认证 | **JWT v5** | Access / Refresh、吊销与轮转 |
| 缓存 | **Redis 8** | 限流、在线用户、黑名单等 |
| 数据库 | **PostgreSQL 18** | 主存储（pgvector 镜像便于扩展） |

### ⚛️ 前端

| 层级 | 技术 | 说明 |
|------|------|------|
| 框架 | **React 19** | 现代并发渲染 |
| 语言 | **TypeScript** | 类型安全 |
| 构建 | **Vite 8** | 极速开发与构建 |
| UI | **Ant Design 6** | 企业级组件库 |
| 状态 | **Redux Toolkit** | 可预测状态 |
| 路由 | **React Router 7** | 客户端路由 |
| 请求 | **Axios** | 拦截器 / Token 刷新 |

### 🧩 微服务架构（`microservices/`）

| 组件 | 技术 | 说明 |
|------|------|------|
| 网关 | **Traefik** | 路由、ForwardAuth 统一验签 |
| 消息 | **NATS JetStream** | 登录事件解耦 |
| 服务 | 底座 auth / identity / system / audit / file / monitor / migrator / ai / notify / bpm / pay · 业务线 im / cc / crm / mp / visibility / ticket | 共 **16 个 API 服务 + 1 个独立迁移器 `migrator`**（AI 服务内嵌 agent worker；`services/api` 提供 gRPC/Protobuf 契约，`services/shared` 为跨服务公共库） |
| 契约 | **OpenAPI 3.1** | 从路由生成 + 前端类型 |

### 🔭 可观测与存储（可选）

| 组件 | 技术 |
|------|------|
| 指标 | **Prometheus** 📈（+ node_exporter 主机指标） |
| 看板 | **Grafana** 📊 |
| 告警 | **Alertmanager** 🚨（分组去抖 → 站内信闭环） |
| 链路 | **OpenTelemetry** + Jaeger 🔭 |
| 对象存储 | **MinIO**（S3 兼容） 📦 |

### ⚙️ 工程化

| 项 | 技术 |
|----|------|
| 容器 | **Docker Compose** 🐳 |
| CI | **GitHub Actions** ⚙️ |
| 提交规范 | **全中文** Conventional 风格（见 `CONTRIBUTING.md`） |

---

## ✅ 功能矩阵

| 能力 | 状态 |
|------|:----:|
| 🔐 登录 / 邀请制注册 / JWT 刷新与撤销 / 验证码 / TOTP / OAuth | ✅ |
| 🪪 OAuth2 授权服务端 + OIDC（authorization_code+PKCE / client_credentials / id_token / JWKS / 发现文档，控制台管理应用与令牌） | ✅ |
| 🛡️ RBAC（用户、角色、权限、部门、菜单） | ✅ |
| 🏢 多租户（共享库 + tenant_id，登录带租户码；租户开通自动建初始管理员、级联删除、租户级设置覆盖） | ✅ |
| 📚 字典、公告、系统设置（DB 热配置）、在线用户 | ✅ |
| 📝 登录日志 / 操作日志 / 审计日志（可选按保留天数自动清理） | ✅ |
| 📁 文件上传（MinIO / 本地） | ✅ |
| 📨 短信管理（渠道 provider 可插拔 + 模板 + 发送日志；服务间内部发送契约 `SYSTEM_INTERNAL_TOKEN` 门控） | ✅ |
| 🖥️ 服务器 / PostgreSQL / Redis / 定时任务监控（60s 采样历史趋势 1h/24h/7d） | ✅ |
| ❤️ 健康检查、Prometheus metrics、微服务健康总览（并发探测各服务 ready） | ✅ |
| 🚨 告警（Prometheus 规则 + Alertmanager → 站内信；monitor 内置告警规则引擎：阈值规则 / 状态机 / 多通道通知（邮件 · 站内信 · 企业微信）+ 静默期 / 规则与事件管理页） | ✅ |
| 💓 任务中心（分布式任务心跳上报 `shared/pkg/jobbeat`，超期即亮红） | ✅ |
| 📋 审批流引擎（仿钉钉设计器 / 流程表单零代码发起 / 会签或签依次 / 条件分支 / 超时自动动作 / 加签委派 / 审批统计 / 终态回调） | ✅ |
| 🚪 Traefik 网关治理 + ForwardAuth（路由/服务探活、QPS/5xx/P99 趋势、按路由发布 IP 黑白名单/限流/维护模式、告警回放与版本回滚） | ✅ |
| 🔐 边缘 TLS 证书管理（ACME HTTP-01 自动签发/续期、指纹探测、Traefik 热加载） | ✅ |
| 🛠️ 可视化代码生成器（选表、字段与树表/主子表/多对多关联配置、计划预览、ZIP 下载） | ✅ |
| 📱 移动端工作台（PWA / Capacitor 8，涵盖审批待办、站内信、运维告警与安全日志）与 🌍 中英文双语（i18n） | ✅ |
| 📡 NATS JetStream 事件总线（登录事件解耦 / IM 跨实例广播）与服务间 gRPC 契约 | ✅ |
| 🤖 AI 平台与 Agent 内核（多模型 AES-GCM 加密与热切换 / pgvector 知识库 / 内嵌 Agent Worker / 用量统计与配额限流） | ✅ |
| 🔔 通知中心（站内信 / 模板 / 多渠道） | ✅ |
| 💬 IM 智能客服（访客组件 / 坐席工作台 / 知识库 RAG / 客户 360 / 质检与敏感词） | 🧪 |
| ☎️ 呼叫中心（FreeSWITCH 媒体 + control-api / WebPhone 软电话 / IVR / 录音质检 / 外呼风控与计费；完整验收需部署侧 `CC_FS_API_BASE` 与媒体环境） | 🧪 |
| 🤝 CRM（线索分级分配 / 客户公海回收引擎 / 拖拽商机管道 / 合同回款接入 BPM 审批） | 🧪 |
| 📱 公众号与自媒体运营（多账号 / AI 文章生成 / 粉丝与菜单 / 多平台发布导出） | 🧪 |
| 🎫 工单（状态机 / 派单 / 评论 / SLA 超时追踪 / IM 一键转单） | 🧪 |
| 👁️ 搜索与 AI 可见度（SEO 排名监测 + GEO 大模型品牌提及分析与对比） | 🧪 |
| 💳 支付中心（**仅 mock 渠道**：独立收银台与状态机演示；微信/支付宝适配器尚未实现，配商户凭据不能真实收款） | ⚠️ |
| 🐳 官方多架构镜像（amd64/arm64）/ Compose 一键启动 / Swarm 滚动零停机（`docker-stack.yml`） | ✅ |

> 🧪 = 实验业务线：API 与表结构可能调整，生产采用前请单独评估；⚠️ = 能力边界，随版本一并知悉。

---

## 🗺️ 架构总览

```mermaid
flowchart LR
    B["🌐 浏览器"] --> GW["🚪 Traefik 网关 :8000"]

    subgraph MS["🧩 microservices/"]
        AUTH["🔐 auth"]
        IDT["👥 identity"]
        SYS["📚 system"]
        AUD["📝 audit"]
        FILE["📁 file"]
        MON["📈 monitor · 监控/兜底"]
        MIG["🧬 migrator · 独立迁移"]
        AI["🤖 ai · 模型/worker"]
        NTF["🔔 notify"]
        BPM["✅ bpm · 审批流"]
        PAY["💳 pay · mock 渠道"]
    end

    subgraph BIZ["🧪 业务线（实验）"]
        IMS["💬 im 客服"]
        CCS["☎️ cc 呼叫"]
        CRMS["🤝 crm"]
        MPS["📱 mp 公众号"]
        VIS["👁️ visibility"]
        TKT["🎫 ticket"]
    end

    GW -. "ForwardAuth 统一验签" .-> AUTH
    GW --> AUTH & IDT & SYS & AUD & FILE & MON & AI & NTF & BPM & PAY
    GW --> BIZ

    subgraph INFRA["🗄️ 共享基础设施"]
        PG[("🐘 PostgreSQL 18 + pgvector")]
        RD[("🔴 Redis 8")]
        NATS["📡 NATS JetStream"]
        MC["📦 MinIO"]
    end

    MS --- PG & RD
    AUTH -- "登录事件" --> NATS -- "持久消费" --> AUD
    FILE --- MC
```

- 业务服务只信任网关注入的 `X-Auth-*` 头（共享 `shared/pkg/middleware` 与 `shared/pkg/bootstrap` 收敛鉴权与启动），宿主机端口默认只绑 loopback，外部流量一律经网关。
- `monitor` 持有 `PathPrefix(/api)` 兜底路由（priority 1）与迁移 SQL 真源，`migrator` 作为独立迁移器进程/镜像执行 goose 迁移与演练。
- 呼叫媒体面 `freeswitch-cc/` 独立 compose（FreeSWITCH + control-api），由中台 `cc` 服务控制、事件 HMAC 回传；AI worker 内嵌于 `ai` 服务。

---

## 📂 仓库结构

```text
gopherforge/
├── microservices/                 # 🧩 微服务中台
│   ├── services/
│   │   ├── auth/                  # 🔐 认证、令牌、网关验签
│   │   ├── identity/              # 👥 用户 / 角色 / 权限 / 部门
│   │   ├── system/                # 📚 菜单 / 字典 / 公告 / 设置
│   │   ├── audit/                 # 📝 日志与事件消费
│   │   ├── file/                  # 📁 文件与 uploads
│   │   ├── monitor/               # 📈 监控、健康、网关治理、兜底与 SQL 迁移真源
│   │   ├── migrator/              # 🧬 独立 goose 数据库迁移与演练服务
│   │   ├── ai/                    # 🤖 模型管理 / 知识库 / 内嵌 agent worker
│   │   ├── notify/                # 🔔 站内信 / 模板 / 渠道
│   │   ├── bpm/                   # ✅ 轻量审批流引擎
│   │   ├── pay/                   # 💳 支付中心（仅 mock 渠道）
│   │   ├── im/  cc/  crm/         # 🧪 实验业务线：客服 / 呼叫 / CRM
│   │   ├── mp/  visibility/  ticket/  # 🧪 公众号与自媒体 / AI 可见度 / 工单
│   │   ├── api/                   # 📐 Protobuf / gRPC 契约与生成码
│   │   └── shared/                # 🧰 跨服务共享包（启动/鉴权/日志/脱敏/指标）
│   ├── web/                       # ⚛️ React 19 + Ant Design 6 + PWA/Capacitor + 静态 Demo
│   ├── docker-compose.yml         # 🐳 单机 Compose 应用栈
│   ├── docker-compose.infra.yml   # 🗄️ 独立有状态数据栈（PG/Redis/NATS/MinIO）
│   ├── docker-stack.yml           # 🐝 Docker Swarm 滚动零停机定义
│   └── README.md
├── website/                       # 📖 VitePress 中英文文档站（同步部署至 GitHub Pages /docs/）
├── freeswitch-cc/                 # ☎️ FreeSWITCH 媒体 + control-api（独立 compose）
├── clients/hermes-manager/        # 🖥️ 员工终端 Go 管理守护程序
├── platform/deploy/               # 🔭 Prometheus / Grafana / Alertmanager / Loki / OTel
├── docs/                          # 📖 工程文档
│   ├── PRODUCT_LINES.md
│   └── design/                    # 数据边界 / 多租户等专项设计
├── CONTRIBUTING.md                # 🤝 贡献与提交规范
└── LOCAL_SETUP.md                 # 💻 本地联调摘要
```

---

## 🚀 快速开始

### 📋 环境要求

- 🐳 [Docker Desktop](https://www.docker.com/products/docker-desktop/)
- 可选本地开发：🐹 Go **1.27.4+**、📦 Node.js **20.19+ / 22.12+**（推荐 24）、npm

### 🧩 微服务版

```bash
git clone --branch v0.9.0 https://github.com/SuperiorChuo/gopherforge.git
cd gopherforge/microservices
cp .env.example .env
cd .. && make compose-up      # 自动：共享网络 → infra 数据栈 → 应用栈
```

也可以从 GHCR 拉取 `v0.9.0` 官方镜像，支持 `linux/amd64` 和 `linux/arm64`。

```bash
cd microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v0.9.0
docker compose pull && docker compose up -d --no-build
```

> 生产部署（Nginx/HTTPS、密钥、备份、升级回滚）见 [文档站 · 生产部署](https://superiorchuo.github.io/gopherforge/docs/reference/deployment)。

不用 make 的话，等价的三条命令（数据栈与应用栈分离，重建应用不碰数据）：

```bash
cd microservices
docker network inspect go-admin-kit-net >/dev/null 2>&1 || \
  docker network create --subnet 172.28.0.0/16 go-admin-kit-net
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml up -d
docker compose --profile compose-fallback up -d --build
```

| 入口 | 地址 |
|------|------|
| 🚪 统一网关（推荐） | http://localhost:8000 |
| ⚛️ 前端直连 | http://localhost:3000 |
| ❤️ 健康检查 | http://localhost:8000/api/v1/health/ready |
| 🔐 认证服务调试 | http://localhost:8082 |

更多 👉 [microservices/README.md](microservices/README.md)

### 🔑 默认账号（仅本地开发）

| 用户名 | 密码 |
|--------|------|
| `admin` | `admin123` |

> ⚠️ 生产环境请立即修改密码，并替换 `.env` 中的 `JWT_SECRET`、数据库与中间件密钥。

---

## 🔌 端口一览

| 用途 | 端口 |
|------|------|
| 前端 | `3000`（推荐走网关 `8000`） |
| API | 经网关 `8000` / 各服务调试 `8081+` |
| PostgreSQL | `5432` |
| Redis | `6379` |

冲突时在 `microservices/.env` 中修改 `*_PORT` 即可。

---

## 💻 本地开发（可选）

下面的长时间运行命令请分别放在三个终端执行：

```bash
# 终端 1：只起数据栈（PG/Redis/NATS）
cd microservices
make -C .. infra-up

# 终端 2：启动要调试的 Go 服务（以 auth 为例）
cd microservices/services/auth
go run ./cmd

# 终端 3：启动前端 HMR
cd microservices/web
npm ci
npm run dev
```

完整联调说明 👉 [LOCAL_SETUP.md](LOCAL_SETUP.md)

---

## 🧪 验证

```bash
cd microservices
(cd services/monitor && go test ./... && go vet ./...)
(cd web && npm run lint && npm run build)
npm run test:smoke:unit && npm run test:contract
API_BASE_URL=http://127.0.0.1:8000/api/v1 npm run smoke:api
```

OpenAPI：

```bash
cd microservices
npm run api:contract
git diff --exit-code -- services/monitor/docs/openapi.json
```

---

## 📁 配置与文档

| 说明 | 路径 |
|------|------|
| 环境变量 | [`microservices/.env.example`](microservices/.env.example) |
| 迁移 / OpenAPI | `microservices/services/monitor/migrations/`、`docs/openapi.json` |
| 📖 **文档站（教程/模块文档/二开指南）** | https://superiorchuo.github.io/gopherforge/docs/ |
| 📜 更新日志（与 Release notes 同源） | [文档站 · 更新日志](https://superiorchuo.github.io/gopherforge/docs/changelog) |
| ❓ 常见问题 FAQ | [文档站 · FAQ](https://superiorchuo.github.io/gopherforge/docs/reference/faq) |
| ⬆️ 版本升级指南 | [文档站 · 版本升级](https://superiorchuo.github.io/gopherforge/docs/reference/upgrade) |
| 同类项目对比 | [`docs/comparison.md`](docs/comparison.md) |
| 产品线对照 | [`docs/PRODUCT_LINES.md`](docs/PRODUCT_LINES.md) |
| 安全说明 | [`docs/SECURITY.md`](docs/SECURITY.md) · [`SECURITY.md`](SECURITY.md) |
| 工程说明 | [`docs/ENGINEERING.md`](docs/ENGINEERING.md) |

---

## 🔒 安全提示

上线前请至少替换：

- 🔑 `JWT_SECRET`
- 🐘 PostgreSQL / 🔴 Redis / 📦 MinIO / 📊 Grafana 等密码与密钥
- 👤 默认管理员密码策略
- 🌐 `CORS_ALLOW_ORIGINS`

---

## 🛠️ 如何扩展业务

底座与业务域分层。要新增业务能力或裁剪实验业务线，推荐：

1. 在 `microservices/services/` 下新建一个业务微服务，加入 `go.work`。
2. 在 `docker-compose.yml` 补一个服务块 + Traefik 路由标签（`PathPrefix` + 可选 ForwardAuth）。
3. 迁移落到 `monitor/migrations/`（共享 goose 真源）。
4. 前端在 `web/src/pages/` 加页面、`api/` 加接口、菜单种子补条目。

> 原则：底座保持通用，业务域以「新微服务 + 网关标签」接入，避免把脚手架做成巨石。

---

## 🤝 开源协作

<p>
  <a href="CONTRIBUTING.md"><img src="https://img.shields.io/badge/Contributing-欢迎贡献-brightgreen?logo=git&logoColor=white" alt="Contributing" /></a>
  <a href="CODE_OF_CONDUCT.md"><img src="https://img.shields.io/badge/Code%20of%20Conduct-Contributor%20Covenant%202.1-5e5e5e?logo=contributorcovenant&logoColor=white" alt="Code of Conduct" /></a>
  <a href="https://github.com/SuperiorChuo/gopherforge/issues"><img src="https://img.shields.io/badge/Issues-反馈问题-red?logo=github" alt="Issues" /></a>
</p>

- 贡献指南 👉 [CONTRIBUTING.md](CONTRIBUTING.md)（**提交标题与正文须全中文**）
- 行为准则 👉 [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md)（Contributor Covenant v2.1）
- 收录范围 👉 [docs/sync-policy.md](docs/sync-policy.md)（公开产品范围与内部资料边界）
- CI 👉 https://github.com/SuperiorChuo/gopherforge/actions

---

## 📄 License

本项目基于 [MIT License](LICENSE) 开源。

如果这个项目对你有帮助，欢迎 ⭐ **Star** · 🍴 **Fork** · 🔧 **PR**，一起把它打造成更好用的企业级微服务平台！
