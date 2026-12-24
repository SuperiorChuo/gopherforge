<p align="center">
  <a href="https://superiorchuo.github.io/gopherforge/docs/"><picture><source media="(max-width: 655px) and (prefers-color-scheme: dark)" srcset="docs/readme/cover-mobile-dark.webp" /><source media="(max-width: 655px)" srcset="docs/readme/cover-mobile.webp" /><source media="(prefers-color-scheme: dark)" srcset="docs/readme/cover-dark.webp" /><img src="docs/readme/cover.webp" alt="GopherForge · 开源 Go 微服务脚手架与 React 管理台 · v2.5.0" width="100%" /></picture></a>
</p>

<p align="center">
  <a href="https://superiorchuo.github.io/gopherforge/"><img src="docs/readme/demo.png" alt="在线体验" width="128" /></a>
  <a href="#快速开始"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/readme/start-dark.png" /><img src="docs/readme/start.png" alt="快速开始" width="126" /></picture></a>
  <a href="https://superiorchuo.github.io/gopherforge/docs/"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/readme/docs-dark.png" /><img src="docs/readme/docs.png" alt="开发文档" width="116" /></picture></a>
  <a href="https://github.com/SuperiorChuo/gopherforge/wiki"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/readme/wiki-dark.png" /><img src="docs/readme/wiki.png" alt="Wiki" width="86" /></picture></a>
  <a href="README.en.md"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/readme/english-dark.png" /><img src="docs/readme/english.png" alt="English" width="102" /></picture></a>
</p>

<p align="center">
  <strong>GopherForge</strong> 内置认证、权限与审计。审批、工单、客服和 AI 助手可按需接入。
</p>

<p align="center">
  <a name="控制台预览"></a><a href="https://superiorchuo.github.io/gopherforge/"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/readme/showcase-dark.webp" /><img src="docs/readme/showcase.webp" alt="管理台概览与 Traefik 网关拓扑，点击进入在线演示" width="100%" /></picture></a>
  <br />
  <sub>在线演示使用模拟数据，体验时请填写虚构的账号和密码。</sub>
</p>

<a name="界面预览"></a>

<details>
<summary>浏览 10 张界面截图 · 组织架构、网关拓扑、AI 助手、权限追踪等</summary>

<table>
  <tr>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/org-chart.png" />
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/org-chart-light.png" />
        <img alt="HR 组织架构图" src="docs/screenshots/org-chart.png" />
      </picture>
      <p align="center"><sub>组织架构与汇报关系</sub></p>
    </td>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/gateway-topology.png" />
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/gateway-topology-light.png" />
        <img alt="Traefik 网关拓扑" src="docs/screenshots/gateway-topology.png" />
      </picture>
      <p align="center"><sub>网关拓扑与健康监控</sub></p>
    </td>
  </tr>
  <tr>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/ai-agents.png" />
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/ai-agents-light.png" />
        <img alt="AI Agent 工作台" src="docs/screenshots/ai-agents.png" />
      </picture>
      <p align="center"><sub>AI 助手与审批收件箱</sub></p>
    </td>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/perm-trace.png" />
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/perm-trace-light.png" />
        <img alt="权限裁决溯源图" src="docs/screenshots/perm-trace.png" />
      </picture>
      <p align="center"><sub>权限来源追踪</sub></p>
    </td>
  </tr>

  <tr>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/login.png" />
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/login-light.png" />
        <img alt="登录页" src="docs/screenshots/login.png" />
      </picture>
      <p align="center"><sub>租户登录与两步验证</sub></p>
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
  <tr>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dashboard.png" />
        <img alt="管理台概览" src="docs/screenshots/dashboard-light.png" />
      </picture>
      <p align="center"><sub>管理台概览</sub></p>
    </td>
    <td width="50%">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/redis.png" />
    <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/redis-light.png" />
    <img alt="Redis 监控" src="docs/screenshots/redis.png" />
  </picture>
<p align="center"><sub>Redis 监控</sub></p>
    </td>
  </tr>
</table>

</details>

## 快速开始

在独立的 Linux 测试环境中准备 Git、Make、Docker Engine 24+ 和 Docker Compose v2。首次启动请使用空数据卷，系统会自动建库并执行迁移。

```bash
git clone --depth 1 --branch v2.5.0 https://github.com/SuperiorChuo/gopherforge.git
cd gopherforge
cp -n microservices/.env.example microservices/.env
# 核对 microservices/.env 中的端口与密钥后启动
make compose-up
```

在测试机上打开 `http://localhost:8000`，使用开发账号 `admin` / `admin123` 登录并立即修改密码。[查看完整步骤 →](https://github.com/SuperiorChuo/gopherforge/wiki/快速开始)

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

[发布工作流](.github/workflows/release.yml)包含 15 个镜像，覆盖 `linux/amd64` 和 `linux/arm64`。单机 Compose 使用其中 14 个，另一个是 Swarm 的 `allinone`。使用前请在[发行说明](https://github.com/SuperiorChuo/gopherforge/releases/tag/v2.5.0)核对镜像与平台。

```bash
make -C microservices compose-infra
cd microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v2.5.0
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
export IMAGE_TAG=v2.5.0
docker compose -f docker-stack.allinone.yml config \
  | sed -e '/^name:/d' -e 's/\(cpus: \)\([0-9][0-9.]*\)$/\1"\2"/' \
  | docker stack deploy --resolve-image never -c - gak-core
```

详见 [docs/deployment.md](docs/deployment.md) 与 [文档站 · 生产部署指南](https://superiorchuo.github.io/gopherforge/docs/reference/deployment.html)。

</details>

<details>
<summary>使用官方 Kubernetes Helm Chart 部署（双模 + cert-manager 双向 mTLS）</summary>

`platform/deploy/helm/go-admin-kit/` 提供生产级双模 Helm 部署包，原生支持 `allinone`（`allinone-core` `2+` 副本 + 6 独立引擎）与 `microservices`（12 独立微服务 `2+` 副本）一键切换，内置 `cert-manager` 内部 gRPC 双向 mTLS 自动签发/续期（`templates/grpc-mtls.yaml`）、`NetworkPolicy`、HPA、PDB、`ServiceMonitor` 与边缘 `internal-api-deny`（`403`）。

```bash
helm upgrade --install go-admin-kit platform/deploy/helm/go-admin-kit \
  -n go-admin-kit --create-namespace \
  -f platform/deploy/helm/go-admin-kit/values-prod.yaml \
  --set topology.mode=allinone \
  --set security.grpcMtls.enabled=true
```

完整安装、证书轮转与回滚步骤见 [Helm Chart README](platform/deploy/helm/go-admin-kit/README.md) 与 [文档站 · Kubernetes 与 Helm 部署指南](https://superiorchuo.github.io/gopherforge/docs/reference/kubernetes.html)。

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

> **上线前** 请替换默认管理员密码、`JWT_SECRET` 及数据库、Redis 和 MinIO 的密钥，并将 `CORS_ALLOW_ORIGINS` 限定为所需来源。HTTPS、密钥轮换、备份与回滚演练见[生产部署指南](https://superiorchuo.github.io/gopherforge/docs/reference/deployment.html)。

## 系统架构

管理台与移动端通过 Traefik 访问 12 个 API 服务，全栈支持 `2+` 副本无单点高可用（`leader.RunSingleton` 选主 + `cc` Redis Pub/Sub Hub）；独立的 `migrator` 任务负责数据库迁移。[打开 v2.5.0 交互式全栈架构图 →](https://superiorchuo.github.io/gopherforge/docs/architecture/gopherforge-system-architecture.html)

<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="docs/readme/architecture-dark.png" /><img src="docs/readme/architecture.png" alt="Traefik 将请求分发给 7 个平台服务和 5 个业务引擎，独立迁移任务写入 PostgreSQL" width="100%" /></picture>
</p>

<details>
<summary>查看零信任鉴权、7/7 RLS 隔离、内部 gRPC mTLS、数据迁移与呼叫中心实现</summary>

- **边缘零信任鉴权**：Traefik 入口强制经 `auth-sanitize` 剥离外部伪造 `X-Auth-*` 头，并在 Compose / Swarm / Helm 全平台部署 `internal-api-deny`（`noop@internal` 对 `/api/v1/*/internal/*` 返回 `403`）。经典模式经 `auth-chain`（ForwardAuth）验签；双模 `allinone-core` 在进程内通过 16 分片 L1 缓存零跳验签，并继续在 `:8082/internal/verify` 服务其余 6 个引擎。
- **东西向 gRPC 双向 mTLS 与 DNS 发现**：内部 gRPC 使用无 Consul 原生 `dns:///` 发现 `monitor`（9081）、`audit`（9082）和 `identity`（9083），内置 `GRPC_INTERNAL_TOKEN` 恒定时间鉴权、生产禁反射，以及基于文件 `mtime` 的双向 mTLS 零停机热轮转（Helm 内置 `cert-manager` 自动签发）。
- **7/7 全域 PostgreSQL RLS `strict`**：全部 7 大业务域（`core` / `ticket` / `bpm` / `notify` / `cc` / `im` / `ai`）均默认强制 `FORCE ROW LEVEL SECURITY`（DefaultDeny）并绑定最小权限非超管角色 `gak_rt_*`，数据库引擎层兜底防跨租户越权。
- **独立迁移任务**：由 `migrator` 持有 PostgreSQL Advisory Lock 串行执行升级和演练。[SQL 目录](microservices/services/monitor/migrations)保留 v2.0.0 的四份基线（`000001`–`000004`，含 `public` 在内共 9 个 schema、73 张表），增量覆盖至 `000104`（含 `000001`–`000018` 冻结基线、`000093`–`000097` 高可用结算/回执与 `000098`–`000104` `v2.4.0` CC/AI/IM 升级）。
- **呼叫中心**：通过无状态 `mod_xml_curl` 与多节点 JSON ESL 池控制独立部署的 `freeswitch-cc`（含 Kamailio 5.8 SBC、`rtpengine`、`coturn` 与 `voicegw` 实时 AI 语音网关），媒体服务通过带 HMAC 签名的 Webhook 回传话单与质量指标。

</details>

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
├── platform/deploy/                               # 双模 Kubernetes Helm Chart (helm/go-admin-kit/) 与 Prometheus / Grafana / OTel
└── docs/                                          # 架构设计、部署与安全文档
```

</details>

## 能力全景

### 核心平台底座（7 微服务 + 独立迁移器）

<details>
<summary>查看认证、组织权限、系统管理、审计、文件、监控与通知的功能</summary>

| 模块 | 核心能力 |
|---|---|
| **Auth v2 认证与 OAuth2/OIDC（`auth`）** | 邀请制注册、JWT 多密钥轮转与令牌族吊销、Argon2id 密码升级、图形验证码、登录防爆破、JWT 黑名单、TOTP 双因素防重放、**多租户企业 SSO（OIDC/OAuth2 + 8 预设）**、**邮箱/短信 OTP 无密码登录**、**Passkey / WebAuthn 无密码与硬件 2FA**、**全平台通用 Step-Up 二次确认**、个人访问令牌 PAT（`gf_pat_*`）；完整 OAuth2/OIDC（PKCE / `client_credentials` / RS256 `id_token` / 设备授权流 / `end_session` / 多 `kid` JWKS 零停机轮转）。 |
| **RBAC、组织架构图与多租户（`identity`）** | 用户、角色、权限（可视化裁决溯源图）、部门与 **HR 混合布局组织架构图（虚线汇报/编制 HC 坑位）**、岗位、菜单站点图与数据范围隔离；共享库 `tenant_id` 多租户、租户套餐越界拦截与热配置覆盖。 |
| **系统治理、代码生成与边缘 TLS（`system`）** | 字典、公告、DB 热配置与 **版本快照一键回滚**、在线用户管理、短信通道/模板/日志、Webhook HMAC 验签调试与重试、错误码、**AntD v6 + i18n + Playwright E2E 可视化 CRUD/关联代码生成器**；ACME HTTP-01 边缘 TLS 证书自动签发、续期与 Traefik 热加载。 |
| **审计与事件总线（`audit`）** | NATS JetStream 批量消费、事务 Outbox 并发投递、出站 Webhook 签名派发、**防篡改 SHA-256 哈希链存证与合规导出**、字段级 Diff 对比、操作/登录/业务审计日志与留存治理。 |
| **文件存储与导入导出（`file`）** | MinIO S3 / 兼容云对象存储 / 本地存储抽象、**5MB 分片断点续传（SHA-256 秒传）与孤儿分片治理**、HMAC 签名短链、安全内嵌预览与通用 Excel 导入导出。 |
| **网关治理与可观测（`monitor`）** | Traefik 路由/服务探活、QPS/5xx/P99 监控、按路由发布 IP 黑白名单/限流/维护策略与告警回放；内置告警规则引擎（**值班认领/一键静默/计划维护静默窗**）、分布式任务心跳中心、Prometheus / Grafana / Loki / OTel 集成。 |
| **通知中心（`notify`）** | 站内信、邮件/短信/语音/群机器人模板引擎、**个人通知偏好与跨夜 DND 免打扰**、多渠道投递分析、8×16 并发 Outbox 投递重试与多通道告警触达。 |

</details>

### 横向基础设施引擎（5 微服务）

<details>
<summary>查看 AI 助手、审批、呼叫中心、即时通讯与工单的功能</summary>

| 引擎 | 能力概要 |
|---|---|
| **AI Agent Infra（`ai`）** | **Model Fabric 多厂商路由（OpenAI Responses / Gemini / Anthropic Cache & Thinking + 熔断重试）**、多协议外部网关（`/v1/{chat/completions,responses,messages,embeddings,rerank,a2a}` + `sk-gf-*`）、**RAG v2（零 CGO 中文分词 + 多维 HNSW + Chunk Diff 异步入库/OCR + Agentic RAG）**、**Agent Kernel v4（并行只读工具 / HITL 写屏障 / JSON Schema 自愈 / 75% 上下文压缩 / 长期记忆 / 子 Agent / 官方 MCP Go SDK / OTel）**、**独立 AI DAG 工作流画布**、直连 Agent 对话与场景模板化 Studio（灰度通道 / Playground / LLM-as-Judge）。 |
| **审批流与表单引擎（`bpm`）** | 可视化流程设计器（会签/或签/依次/条件分支/**并行网关 Fork-Join**/**SSRF 安全 Webhook 与 AI 预审节点**）、零代码动态表单（明细子表/`visibleWhen` 联动/三态字段权限）、**外出时间窗代理、超时自动升级、批量审批、A4 打印归档与瓶颈分析**、审批编辑回写、任意节点退回、一键催办与挂起恢复。 |
| **FreeSWITCH 呼叫中心（`cc` + `freeswitch-cc`）** | **FreeSWITCH 五阶段架构升级**：全事件 JSON ESL / 无状态 `mod_xml_curl` / 逐通话 MOS 与 `coturn` / 双声道隐私暂停录音与 MinIO 归档；**实时 AI 语音流副驾驶（`voicegw` 分轨流式 ASR、知识库话术、合规情绪告警与亚秒级流式 AMD）**；**Go+Redis 分布式 ACD、电话+IM 全渠道坐席并发、预测式外呼与外显号码池**；**AI 语音机器人（`<50ms` 打断抢占 + 自动摘要建单转人工）**；**Kamailio 5.8 SBC / `rtpengine` 无状态多节点集群与多租户 SIP 域配额**。 |
| **IM 实时消息引擎（`im`）** | **百万级实时底座（Protocol v2 `sync(after_seq)` 补偿 + Redis 防重放票据 + S/M 内置 WS 与 L 档 Centrifugo / JetStream+Sink 三档扩展 + SLO 告警看板）**、**企业富消息（引用/编辑/表情/`@`提及/送达游标）**、**WebRTC 音视频通话升级**、全渠道 Webhook 与离线推送设备管理、**六端 IM SDK Monorepo（Core / React / Widget / 小程序 / iOS / Android）**、坐席工作台与统一 AI RAG/质检闭环。 |
| **工单与 SLA 引擎（`ticket`）** | 工单状态机、**拖拽式看板、工单模板、快捷宏与批量操作**、**AI 副驾驶定级/摘要起草、CSAT 满意度与效能大盘**、**多租户工作日历 SLA（FRT 首次响应 + 解决时限 + 超时自动升级）**、条件自动分单规则、内部协同备注、多文件附件、IM 一键转工单；同时作为最小可读的独立业务微服务参考模板。 |

</details>

<details>
<summary>从旧版本升级</summary>

从 `v2.0.0` 起，主线保留 12 个 API 服务与独立迁移任务，移除了 `crm`、`mp`、`pay`、`visibility` 和旧版 Hermes。需要早期业务模块时，请查看 [v1.1.0](https://github.com/SuperiorChuo/gopherforge/releases/tag/v1.1.0)。跨版本迁移前请先阅读[升级与迁移说明](https://superiorchuo.github.io/gopherforge/docs/reference/upgrade.html)。

</details>

## 为什么选择 GopherForge

GopherForge（原名 `go-admin-kit`）将 Go 服务和 React 管理台放在同一个仓库，桌面端和移动端共用一套前端。

| 维度 | 设计取舍 |
| --- | --- |
| 部署 | 12 个 API 服务可以分别部署，也可以用两个 `allinone-core` 副本合并运行其中 6 个服务。Swarm 使用 `start-first` 滚动更新，配置了 5 秒排空时间和 1 秒一次的 Traefik 主动探活。 |
| 界面 | React 19、TypeScript、Vite 8 与 Ant Design 6 提供 Dinggao 液态玻璃设计、深浅双主题、中英文界面、静态资源 9 级 gzip 预压缩及 PWA / Capacitor 移动工作台。 |
| 认证 | **Auth v2** 支持多租户企业 SSO、邮箱和短信 OTP 无密码登录、Passkey / WebAuthn、通用 Step-Up 二次确认、OAuth2/OIDC 设备授权流和 RP 发起的登出。 |
| 访问控制与运维 | 16 分片进程内 L1 鉴权缓存通过 Redis Pub/Sub 同步失效。内置 gRPC DNS 发现、RBAC 数据范围、多租户套餐、Traefik 网关策略、告警静默与回放、审计哈希链校验、配置快照、ACME 证书管理和可视化代码生成器。 |
| 扩展 | 审批、工单、即时通讯、呼叫中心和 AI 服务可按需接入。选型时可以参考[同类对比](docs/comparison.md)。 |

[部署文档](website/reference/deployment.md)记录了合并部署后核心容器从 10 个减至 2 个（减少 80%），核心服务内存占用下降约 65%。[更新日志](CHANGELOG.md)记录的高频鉴权场景中，Redis 命令量下降超过 99%。实际容量取决于部署环境和业务负载。

## 技术栈一览

| 层级 | 核心技术 |
|---|---|
| **后端与数据** | Go 1.27 · Gin 1.12 · GORM 1.31 / pgx · PostgreSQL 18（pgvector）· Redis 8 · goose |
| **前端与多端** | React 19 · TypeScript · Vite 8 · Ant Design 6 · Redux Toolkit · React Router 7 · i18next · Capacitor 8 |
| **网关与通信** | Traefik（ForwardAuth & 动态策略）· NATS JetStream · Centrifugo · Kamailio SBC / rtpengine · gRPC / Protobuf · OpenAPI 3.1（697 路径 / 864 端点 / 1,452 Schema）· SIP.js |
| **可观测与存储** | Prometheus · Grafana · Alertmanager · Loki / Promtail · OpenTelemetry / Jaeger · MinIO S3 |
| **交付与工程** | Docker Compose · Docker Swarm（`start-first`）· Kubernetes（Helm v3 + `cert-manager`）· GitHub Actions · Playwright E2E · 全中文 Conventional Commits |

## 文档与协作

| 目标 | 入口 |
| --- | --- |
| 了解项目 | [快速上手](https://superiorchuo.github.io/gopherforge/docs/guide/getting-started.html) · [架构总览](https://superiorchuo.github.io/gopherforge/docs/guide/architecture.html) · [交互式架构图](https://superiorchuo.github.io/gopherforge/docs/architecture/gopherforge-system-architecture.html) · [Scalar OpenAPI 3.1](https://superiorchuo.github.io/gopherforge/docs/api-reference.html) |
| 部署与维护 | [生产部署](https://superiorchuo.github.io/gopherforge/docs/reference/deployment.html) · [Kubernetes 与 Helm](https://superiorchuo.github.io/gopherforge/docs/reference/kubernetes.html) · [性能基线与 SLO](https://superiorchuo.github.io/gopherforge/docs/reference/benchmarks.html) · [版本升级](https://superiorchuo.github.io/gopherforge/docs/reference/upgrade.html) · [常见问题](https://superiorchuo.github.io/gopherforge/docs/reference/faq.html) · [安全说明](SECURITY.md) |
| 跟进版本 | [最新版本](https://github.com/SuperiorChuo/gopherforge/releases/latest) · [更新日志](CHANGELOG.md) · [持续集成](https://github.com/SuperiorChuo/gopherforge/actions/workflows/ci.yml) |
| 参与开发 | [贡献指南](CONTRIBUTING.md) · [行为准则](CODE_OF_CONDUCT.md) · [公开范围说明](docs/sync-policy.md) |

提交时请使用中文编写标题和正文。

## License

基于 [MIT License](LICENSE) 开源。
