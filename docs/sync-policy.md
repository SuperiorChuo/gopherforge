# 公开范围与同步策略

本仓库交付 **GopherForge 完整微服务产品**（原单体线与旧脚手架拆分线已退役停止维护，统一由单一微服务主仓演进与发布）。具体功能边界见[产品说明](PRODUCT_LINES.md)。

## 公开范围

- `microservices/`：16 个 API 服务 + 独立 `migrator` 迁移服务 + 可选双模核心合一入口（`cmd/allinone` / `docker-stack.allinone.yml`）、`ai-service` 内嵌 agent worker、Protobuf/gRPC 契约（`api/`）、共享库（`shared/`）及完整 React 管理台（含液态玻璃视觉体系、静态 Demo 模式与 PWA/Capacitor 移动壳）。
- `website/`：VitePress 中英文文档站，随 `main` 分支自动构建部署至 GitHub Pages `/docs/`。
- `clients/`：Hermes 员工终端管理守护程序。
- `freeswitch-cc/`：独立部署的 FreeSWITCH 媒体栈与 control-api。
- `platform/`：Prometheus / Grafana / Alertmanager / Loki / OTel 可观测配置；另包含构建工具、测试、工作流与产品文档。
- AI、CRM、IM、支付、公众号与自媒体、通知、工单、呼叫中心和 AI 可见度业务均在产品范围内。包含代码不代表外部供应商已配置或链路已通过生产验收。

## 同步与发行

- 从单一微服务主仓按白名单导出公开快照，自动排除内部治理目录、个人开发环境、内网地址及凭据；提交前强制通过 `release-hygiene.py` 与 `release-migrations.py` 双门禁。
- 保留已公开历史 SQL 的原路径和原文不变，新增迁移通过 `release-map.json` 向前顺延追加，生产数据库禁止执行 down/reset。
- 升级前请备份并在隔离的带数据副本演练；数据库恢复与应用版本须相互匹配，不把切换旧镜像等同数据库回滚。
- 批次变更记在根目录 `CHANGELOG.md`（与文档站「更新日志」同源）。

欢迎通过 Issue / PR 反馈产品缺陷、工程化改进与文档问题。
