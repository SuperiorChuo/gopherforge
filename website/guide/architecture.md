---
aside: false
description: GopherForge 的 16 个 API 服务、独立 migrator、shared 公共底座、Traefik auth-chain ForwardAuth 与可插拔业务域总览。
---

<script setup lang="ts">
import { computed } from 'vue'
import { useData, withBase } from 'vitepress'

const { isDark } = useData()
const baseArchitectureUrl = withBase('/architecture/gopherforge-system-architecture.html')
const architectureDemoUrl = computed(
  () => `${baseArchitectureUrl}?theme=${isDark.value ? 'dark' : 'light'}&embed=1`,
)
const architectureFullUrl = computed(
  () => `${baseArchitectureUrl}?theme=${isDark.value ? 'dark' : 'light'}`,
)
</script>

# 架构总览

GopherForge 后端按域拆分为 16 个 API 服务，AI worker 内嵌在 `ai-service` 进程中，数据库迁移与演练由独立的 `migrator` 服务执行，另有 `shared` 公共库（包含统一的 `bootstrap` 启动引导、`middleware` 鉴权中间件、16 分片 L1 鉴权缓存与原生 `dns:///` 无 Consul gRPC 发现）。自 **v1.1.0** 起还提供可选的**双模核心单体入口 `cmd/allinone`**，可将 6 个高频核心平台服务（`auth`/`identity`/`system`/`audit`/`file`/`monitor`）合并为双副本高可用进程运行，同时 100% 保持各领域代码隔离与剩余 10 个独立业务微服务的兼容互通。FreeSWITCH 媒体栈（`freeswitch-cc/`）独立启动；`ai-service` 中的 Hermes 控制面接口已软下线（`clients/hermes-manager` 仅保留独立客户端源码），外部供应商需用户自行配置。

## 交互式基础平台子图

下图保留基础平台的 7 服务示意，不包含新增业务域；完整服务范围以本页表格为准。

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

## 服务清单

| 服务 | 职责 |
|------|------|
| **auth** | 登录注册、JWT Access/Refresh 签发与吊销、验证码、TOTP 两步验证、OAuth 三方登录、网关 ForwardAuth 统一验签 |
| **identity** | 用户、角色、权限、部门、岗位、租户与套餐 CRUD，数据范围（数据权限），租户隔离 GORM 插件 |
| **system** | 菜单、字典、公告、系统设置与租户级热配置、在线用户、WebSocket 实时通知、短信、错误码、代码生成器、ACME HTTP-01 边缘 TLS 证书生命周期 |
| **audit** | 登录日志、操作日志、审计日志查询、安全与风险事件、出站 Webhook；经 NATS 持久消费登录事件 |
| **file** | 文件上传下载（本地 / MinIO / S3 兼容云） |
| **monitor** | 服务器/PostgreSQL/Redis 监控、Traefik 网关治理与告警回放、定时任务、健康检查、Prometheus metrics；持有共享 goose 迁移 SQL 真源与网关兜底路由 |
| **migrator** | 独立数据库迁移与演练服务（`services/migrator`），在应用启动前执行 `monitor/migrations/` 的版本化 goose SQL |
| **allinone-core**（可选双模） | 双模高密度核心组合进程（`services/cmd/allinone`），将 `auth`/`identity`/`system`/`audit`/`file`/`monitor` 合并为 2×HA 零跳服务，内置 8081–8086 兼容端口、9081–9083 gRPC 与 Redis 分布式 Leader 选举 |
| **bpm** | 轻量审批流引擎（详见[审批流](/modules/bpm)） |
| **ai** | AI 对话、pgvector 知识库 RAG、多模型 AES-GCM 热切换、Agent Kernel 与内嵌 worker、用量与配额治理（Hermes 控制面已软下线） |
| **crm** | 客户、线索、分配与跟进 |
| **im** | 即时消息、会话、访客与词库 |
| **pay** | 支付配置、订单与回调（当前仅内置 mock 渠道） |
| **mp** | 公众号内容与消息 |
| **notify** | 通知渠道、模板与投递 |
| **ticket** | 工单、事件与参与者 |
| **cc** | 坐席、话单、计费、报表与语音配置 |
| **visibility** | SEO 排名与 GEO AI 可见度分析看板 |
| **shared** | 同一 Go module 内的共享包（`bootstrap` / `middleware` / `audittrail` / `tenant` / `metrics` 等），不是独立服务 |

## 请求链路

```
浏览器
  └─▶ Traefik 网关 :8000
        ├─ 入口清洗 auth-sanitize（无条件剥离外部伪造 X-Auth-* 头）
        ├─ auth-chain（auth-verify ForwardAuth ─▶ auth 验签并注入 X-Auth-* 头）
        └─ 按 PathPrefix 路由 ─▶ 16 个 API 服务
                                   └─ 经 shared/pkg/middleware 信任网关注入的
                                      X-Auth-User-ID / X-Auth-Tenant-ID 等头
```

三条安全约定：

1. **服务不裸奔**：宿主机端口默认只绑 loopback，外部流量一律经网关。
2. **鉴权集中（经典 & 双模）**：经典拆分模式下，全部受保护业务路由（含 `bpm`）在网关挂 `auth-chain`（`auth-sanitize` + `auth-verify` ForwardAuth）；双模 `allinone-core` 模式下，6 个核心域在进程内通过 16 分片 L1 缓存（经 Redis Pub/Sub `gak:auth:invalidate` 跨副本失效）零跳验签，并继续在 `:8082/internal/verify` 服务外部 10 个业务微服务。
3. **服务间内部调用**用 `X-Internal-Token` 共享密钥与原生 `dns:///` gRPC 发现（默认关闭 Consul），不复用用户态凭证。

## 数据层

- **PostgreSQL 18**（pgvector 镜像）单实例共享库，各服务表按前缀隔离。
- **迁移单一真源**：goose 版本化 SQL 统一放在 `services/monitor/migrations/`，由独立 `migrator` 服务（`migrate` 容器）在启动时执行；实验线服务（如 bpm）的自管表走 GORM AutoMigrate（详见 [MIGRATIONS 约定](https://github.com/SuperiorChuo/gopherforge/blob/main/docs/development/MIGRATIONS.md)）。
- **Redis 8**：限流、在线用户、令牌黑名单、权限缓存。
- **NATS JetStream**：登录事件从 auth 解耦到 audit（持久消费，服务重启不丢）。

## 前端

React 19 + TypeScript + Vite 8 + Ant Design 6，Redux Toolkit 状态管理，Axios 拦截器统一解包 `{code, message, data}` 响应与无感刷新 Token。深空暗色 / 白蓝亮色双主题。

菜单与路由：菜单由后端种子数据下发（RBAC 过滤），前端静态路由表映射组件；新增页面需要同时补路由与菜单种子（见[二次开发](/guide/extend)）。

前端的技术栈、目录结构、请求层、路由权限、页面规范、状态与主题、演示模式的**专门文档**见导航「[前端开发](/frontend/overview)」分组。**写新页面之前请先读[页面开发规范](/frontend/page-dev)**——统一列表页三件套与组件约定，能省很多返工。

## 可观测（可选开启）

Prometheus 指标 + Grafana 看板配置在 `platform/deploy/`；OpenTelemetry + Jaeger 链路追踪按 env 开关接入。每个服务暴露 `/api/v1/health/live` 与 `/ready`。

## 工程门禁

CI（GitHub Actions）对每个服务独立跑 `go test` + `go vet`，前端 lint + build + 依赖审计，外加三道特色门禁：

- **OpenAPI 契约漂移检测**：路由改了但 `openapi.json` 没更新会红。
- **迁移彩排**：migration-rehearsal 在干净库上预演全部迁移。
- **集成冒烟**：全栈 compose 拉起后 API 冒烟 + Playwright E2E。

<style scoped>
.architecture-demo {
  margin: 24px 0 40px;
  overflow: hidden;
  border: 1px solid var(--gf-glass-border);
  border-radius: 16px;
  background: var(--vp-c-bg-soft);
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
