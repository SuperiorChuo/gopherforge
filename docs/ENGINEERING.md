# 工程说明（索引）

本页只做**导航**。此前它重复维护了一份服务清单和验证命令，结果两处都不同步、内容过时——现在具体内容各归其位，本页只负责指路。

## 我想知道……

| 问题 | 去哪看 |
|------|--------|
| 有哪些微服务、各自负责什么？ | [`PRODUCT_LINES.md` · 微服务进程一览](./PRODUCT_LINES.md#微服务进程一览)（唯一真源：`services/` 下 17 个目录 = 16 个 Go 服务进程 + `shared/` 公共库） |
| 两条产品线的边界与硬规则？ | [`PRODUCT_LINES.md`](./PRODUCT_LINES.md) |
| 怎么搭开发环境、怎么起本地栈？ | [`../CONTRIBUTING.md` · 开发环境 / 本地启动](../CONTRIBUTING.md) · [`../LOCAL_SETUP.md`](../LOCAL_SETUP.md) |
| 提交信息怎么写（全中文规范）？ | [`../CONTRIBUTING.md` · 提交信息规范](../CONTRIBUTING.md) |
| 提交前要跑哪些验证命令？ | [`../CONTRIBUTING.md` · 提交前验证](../CONTRIBUTING.md)（也可直接 `cd microservices && make test`） |
| 数据库迁移怎么加、真源在哪？ | [`development/MIGRATIONS.md`](./development/MIGRATIONS.md) · 真源 `microservices/services/monitor/migrations/` |
| 数据表结构？ | [`database-schema.md`](./database-schema.md) |
| 生产怎么部署？ | 单机 Compose：[`deployment.md`](./deployment.md) · Kubernetes 迁移指南：[`deploy-k8s.md`](./deploy-k8s.md) · Swarm 形态见 `microservices/docker-stack.yml` 与 `scripts/swarm-redeploy.sh` |
| 安全加固与已启用的默认防护？ | [`SECURITY.md`](./SECURITY.md) · 漏洞上报与已知边界：[`../SECURITY.md`](../SECURITY.md) |
| 各业务域的设计方案？ | [`design/`](./design/)：IM、FreeSWITCH 呼叫、多租户、审批流、表单构建器、OAuth2 服务端、支付中心、数据分层边界 |
| 路线图与产品愿景？ | [`EXPANSION_PLAN.md`](./EXPANSION_PLAN.md) · [`../CHANGELOG.md`](../CHANGELOG.md) |

## 不重复的两条约定

- 提交信息**标题与正文均须中文**，细则在 `../CONTRIBUTING.md`。
- 新增接口必须同步新增权限码与授权 SQL，API 侧是最终权限边界（前端按钮权限只是体验层隐藏），细则在 [`SECURITY.md`](./SECURITY.md)。
