# 公开范围与同步策略

本仓库交付 **GopherForge v2.5.0 企业级微服务脚手架与横向引擎底座**（原单体线、旧脚手架拆分线与垂直业务域已退役或留存在 `v1.1.0` 快照，主线统一演进与发布）。具体功能边界见[产品说明](PRODUCT_LINES.md)。

## 公开范围

- `microservices/`：12 个全栈多副本 HA API 服务（7 核心平台 + 5 横向引擎）+ 独立 `migrator` 迁移服务 + 可选双模核心合一入口（`cmd/allinone` / `docker-stack.allinone.yml`）、`ai-service` 内嵌 agent worker、Protobuf/gRPC 契约（`api/`）、共享库（`shared/` 55 个包）及完整 React 19 管理台（含液态玻璃视觉体系、静态 Demo 模式与 PWA/Capacitor 移动壳）。
- `website/`：VitePress 中英文文档站（含 `v2.5.0` 交互式架构图与 Scalar OpenAPI 3.1 浏览器），随 `main` 分支自动构建部署至 GitHub Pages `/docs/`。
- `freeswitch-cc/`：独立部署的 Kamailio 5.8 SBC + `rtpengine` + 无状态 FreeSWITCH 媒体栈与 `control-api`。
- `platform/`：官方双模 Kubernetes Helm Chart（`platform/deploy/helm/go-admin-kit/`，含 `cert-manager` 双向 mTLS 模板）与 Prometheus / Grafana / Alertmanager / Loki / OTel 可观测配置；另包含构建工具、测试、工作流与产品文档。
- 横向引擎包含 AI Agent Infra、BPM 审批流、FreeSWITCH 呼叫中心、IM 即时通讯与 Ticket 工单；包含代码不代表外部供应商已配置或链路已通过生产验收。

## 同步与发行

- 从主仓按白名单导出公开快照，自动排除内部治理目录、个人开发环境、内网地址及凭据；提交前强制通过 `release-hygiene.py` 与 `release-migrations.py` 双门禁。
- `scripts/release-migrations.py` 冻结 `v2.2.0` 基线共 18 份历史 SQL（`000001`–`000018`）的 SHA-256 摘要，当前 `v2.5.0` 已顺延至 `000104`，未来 `2.x` 新迁移继续向前追加，生产数据库禁止执行 down/reset。
- 升级前请备份并在隔离的带数据副本演练；数据库恢复与应用版本须相互匹配，不把切换旧镜像等同数据库回滚。
- 批次变更记在根目录 `CHANGELOG.md`（与文档站「更新日志」同源）。

欢迎通过 Issue / PR 反馈产品缺陷、工程化改进与文档问题。
