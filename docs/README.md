# GopherForge 仓库文档索引（`v2.5.0`）

> 面向在线阅读、搜索（Algolia ⌘K）与交互式架构图，建议直接访问 **[双语官方文档站](https://superiorchuo.github.io/gopherforge/docs/)** · **[Scalar OpenAPI 3.1 文档](https://superiorchuo.github.io/gopherforge/docs/api-reference.html)** · **[GitHub Wiki](https://github.com/SuperiorChuo/gopherforge/wiki)**。本索引用于快速定位仓库内各份工程与运维源文档。

## 一、入门与产品边界

| 文档 | 说明 |
|------|------|
| [README.md](../README.md) / [README.en.md](../README.en.md) | 项目全景、架构矩阵、快速开始与开源生态 |
| [LOCAL_SETUP.md](../LOCAL_SETUP.md) | 本地双栈启动、单服务与前端 HMR 联调 |
| [PRODUCT_LINES.md](PRODUCT_LINES.md) | `v2.5.0` 单一微服务主仓范围与 FreeSWITCH 媒体栈边界 |
| [comparison.md](comparison.md) | 与同类开源 Go 后台 / 微服务脚手架的定位与边界对比 |
| [go-admin-kit-system-architecture.html](go-admin-kit-system-architecture.html) / [archify.json](go-admin-kit-system-architecture.archify.json) | `v2.5.0` 离线零外链交互式全栈架构图与结构化元数据（支持经典 12 服务 / 双模 `allinone-core` 切换） |
| [CONTRIBUTING.md](../CONTRIBUTING.md) | 贡献规范、全中文提交约定与提交前验证命令 |

## 二、部署、云原生与高可用

| 文档 | 说明 |
|------|------|
| [deployment.md](deployment.md) | Linux Docker Compose / Swarm 双模（`allinone-core`）生产部署与 HTTPS 反代 |
| [deploy-k8s.md](deploy-k8s.md) | Kubernetes（k3s / EKS / ACK / TKE）迁移指南与 Service 命名约定 |
| [Helm Chart README](../platform/deploy/helm/go-admin-kit/README.md) | 企业级双模 Helm Chart（`topology.mode`、`values-prod.yaml`、`security.grpcMtls.enabled`） |
| [deployment-transactions.md](deployment-transactions.md) | 部署事务、文件锁互斥与失败处理协议 |
| [ha-drill-report.md](ha-drill-report.md) | 多副本高可用、选主故障转移与恢复演练记录 |
| [benchmarks.md](benchmarks.md) | 性能基线、压测口径与 SLO 指标参考 |

## 三、安全、数据库与契约开发

| 文档 | 说明 |
|------|------|
| [SECURITY.md](SECURITY.md) / [根 SECURITY.md](../SECURITY.md) | 安全策略、漏洞报告、7/7 RLS `strict`、gRPC 双向 mTLS 与边缘防护基线 |
| [database-schema.md](database-schema.md) | PostgreSQL 18（`public` + 8 服务 Schema）全量表结构与索引手册（`dbdoc` 生成） |
| [development/MIGRATIONS.md](development/MIGRATIONS.md) | Goose Forward-Only 迁移规范、独立 `migrator` 与 `000001`–`000018` SHA-256 冻结基线 |
| [development/API_CONTRACT.md](development/API_CONTRACT.md) | 全平台 12 服务 OpenAPI 3.1 聚合规范（697 路径 / 864 操作 / 1,452 Schema） |
| [frontend-openapi-types.md](frontend-openapi-types.md) | 前端 OpenAPI TypeScript 类型生成与零漂移契约流水线 |

## 四、验证、发版与同步治理

| 文档 | 说明 |
|------|------|
| [verification-checks.md](verification-checks.md) | 本地与 CI 全套验证入口（`all-go` / `ancillary-go` / `frontend` / 组件验收 / 集成 / 安全扫描） |
| [microservices/tests/e2e/README.md](../microservices/tests/e2e/README.md) | API 冒烟、契约测试与 Playwright 组件 / 全栈 E2E 命令速查 |
| [release-validation.md](release-validation.md) | 发行验收清单、证据绑定与 `v2.5.0` 验证流程 |
| [sync-policy.md](sync-policy.md) | 主仓发布至公开仓的脱敏、迁移冻结与增量同步门禁策略 |

## 五、子模块与专题设计文档

| 文档 | 说明 |
|------|------|
| [microservices/README.md](../microservices/README.md) | 12 微服务端口、gRPC、Schema、受限角色与 Makefile 命令总览 |
| [microservices/web/README.md](../microservices/web/README.md) | React 19 + Ant Design 6 + Vite 8 控制台、移动端 `/m` PWA 与 Playwright 组件验收 |
| [monitor-service README](../microservices/services/monitor/README.md) | 可观测、网关治理、OpenAPI 3.1 真源与迁移基线入口 |
| [im-service README](../microservices/services/im/README.md) | 百万级三档 IM 实时消息、Protocol v2、Centrifugo 与全端 SDK |
| [microservices/sdk/im/README.md](../microservices/sdk/im/README.md) | 六端官方 IM SDK Monorepo（Core / React / Widget / 小程序 / iOS / Android） |
| [platform/README.md](../platform/README.md) | `platform/` 下 Helm Chart、Prometheus 告警规则与 Grafana 看板资产 |
| [Prometheus 采集与告警 README](../platform/deploy/prometheus/README.md) | Compose / Swarm / K8s ServiceMonitor 采集配置、告警规则与 `promtool` 验证 |
| [freeswitch-cc/README.md](../freeswitch-cc/README.md) / [deploy-and-debug.md](../freeswitch-cc/docs/deploy-and-debug.md) | FreeSWITCH 媒体栈（Kamailio SBC / `rtpengine` / `control-api` / `mod_xml_curl`）与部署调试指南 |
| [design/bpm-approval-flow.md](design/bpm-approval-flow.md) | 自研 Go BPM 审批流引擎设计文档 |
| [design/oauth2-server.md](design/oauth2-server.md) | 企业级 OAuth2 / OIDC 授权服务端设计 |

> 提示：自 `v2.5.0` 起，`microservices/services/<svc>/README.md` 下的全部 12 个业务/平台微服务（`auth`、`identity`、`system`、`audit`、`file`、`monitor`、`notify`、`ai`、`bpm`、`cc`、`im`、`ticket`）以及 `shared`、`migrator` 均配有独立的 `v2.5.0` 服务说明文档，可直接进入对应目录查阅端口、Schema、`*_DB_SCOPE=strict` 与环境变量详情。
