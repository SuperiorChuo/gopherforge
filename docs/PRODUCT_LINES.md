# 产品范围与服务边界说明

本仓库交付 **GopherForge 单仓微服务产品**（原旧单体与脚手架下游仓已退役归档，仅保留单一微服务主仓演进与发布）。

| 交付面 | 目录 | 启动 |
|--------|------|------|
| 主应用微服务 | `microservices/` | `cd microservices && make compose-up`（自动准备共享网络、infra 和应用栈） |
| 呼叫媒体栈 | `freeswitch-cc/` | `cd freeswitch-cc && docker compose up -d --build` |
| 独立客户端 | `clients/hermes-manager/` | 按需单独编译运行（`ai-service` 内置 Hermes 控制面已软下线） |

## 能力与成熟度边界

| 能力 | 服务 | 成熟度 |
|------|------|--------|
| 登录 / JWT / 刷新 / 吊销 / OAuth2 / OIDC | `auth-service` | Core GA |
| RBAC 用户角色权限部门 / 多租户套餐 | `identity-service` | Core GA |
| 菜单字典公告设置、ACME 边缘 TLS 与代码生成 | `system-service` | Core GA |
| 登录/操作/审计日志与 Outbox 消费 | `audit-service` | Core GA |
| 文件上传（本地 / MinIO / S3） | `file-service` | Core GA |
| 网关治理 / 告警 / 监控 / 健康检查 / metrics | `monitor-service` | Core GA |
| 独立 goose 数据库迁移与演练 | `migrator` | Core GA |
| 站内信 / 邮件 / 短信与告警触达 | `notify-service` | Core GA（需外部通道配置） |
| 审批流引擎与表单构建器 | `bpm-service` | Core GA |
| AI 模型治理 / 知识库 / 内嵌 Agent Kernel | `ai-service` | Core GA（需模型凭据） |
| 支付中心（状态机、幂等收银台、回调重推） | `pay-service` | Mock only（微信/支付宝适配器未实现） |
| IM / 智能客服 | `im-service` | Experimental |
| 呼叫中心（话单 / IVR / 录音 / 计费） | `cc-service` + `freeswitch-cc/` | Experimental（需 `CC_FS_API_BASE`） |
| 销售 CRM | `crm-service` | Experimental |
| 公众号与自媒体 | `mp-service` | Experimental |
| 搜索与 AI 可见度 | `visibility-service` | Experimental |
| 工单系统 | `ticket-service` | Experimental |

> `microservices/services/` 下包含 **16 个 API 服务进程**、**1 个独立迁移器 `migrator`**，以及跨服务公共库 `shared/`（非独立进程）。数据库迁移 SQL 真源位于 `microservices/services/monitor/migrations/`，由 `migrator` 容器幂等执行 `up`。
