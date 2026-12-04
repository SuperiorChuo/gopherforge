# 双产品线说明

本仓库包含两个**互不调用**的独立交付物。开发时只进入其中一条线。

| 产品线 | 目录 | 启动 |
|--------|------|------|
| 微服务 | `microservices/` | `cd microservices && make compose-up`（自动准备共享网络、infra 和应用栈） |
| 单体 | 下游仓 `../go-admin-kit-monolith/` | `cd ../go-admin-kit-monolith && docker compose up -d --build`（本仓内的 `monolith/` 是已废弃的 gitignored 副本） |
| 呼叫媒体 | `freeswitch-cc/` | `cd freeswitch-cc && docker compose up -d --build` |

## 能力对照

| 能力 | 微服务 | 单体 |
|------|:------:|:----:|
| 登录 / JWT / 刷新 / 吊销 | ✅ auth-service | ✅ 进程内 |
| RBAC 用户角色权限部门 | ✅ identity-service | ✅ 进程内 |
| 菜单字典公告设置在线用户 | ✅ system-service | ✅ 进程内 |
| 登录/操作/审计日志 | ✅ audit-service | ✅ 进程内 |
| 文件上传 | ✅ file-service | ✅ 进程内 |
| 服务器 / DB / Redis / 任务监控 | ✅ monitor-service | ✅ 进程内 |
| 健康检查 / metrics | ✅ monitor-service（兜底路由） | ✅ |
| Traefik 网关 + ForwardAuth | ✅ | ❌ |
| NATS 登录事件 | ✅ | ❌（不需要） |
| AI 对话 / 知识库 | ✅ ai-service + web | ❌（前端 stub，不启服务） |
| IM / 智能客服 | 🧪 实验：`im-service`（可演示，非生产承诺） | ❌ |
| 多租户 SaaS | 🧪 实验：`tenant_id` + 租户管理（可演示，非生产承诺） | ❌ |
| 呼叫媒体 FreeSWITCH | 🧪 实验：`freeswitch-cc/` 独立 compose | ❌ |
| 前端技术栈 | React + Ant Design | React + Ant Design |
| 默认前端端口 | 3000 / 网关 8000 | 3001 |
| 默认 API 端口 | 经 8000 | 18081 |
| 默认 DB/Redis 宿主机端口 | 5432 / 6379 | 5433 / 6380 |

## 硬规则

1. **禁止**单体线 import 或 HTTP 依赖 `microservices/services/*`。
2. **禁止** `microservices` 依赖单体线的 `server/`。
3. 共享仅限：`platform/` 监控模板、仓库级规范（`CONTRIBUTING.md`）。
4. 前端各自目录演进，不要做成运行时「模式开关」连两套后端。
5. 微服务线是**唯一真源**，单体线只接收单向同步的底座改动，禁止反向同步，也不承载业务域。

## 微服务进程一览

`microservices/services/` 下共 **17 个目录** = **16 个独立 Go 服务进程** + 1 个公共库（`shared/`，被各服务以模块方式引用，不单独启动）。

| 服务 | 目录 | 主要职责 |
|------|------|----------|
| auth-service | `services/auth` | 登录注册、令牌、验证码、OAuth、TOTP、网关验签、OAuth2/OIDC 授权服务端 |
| identity-service | `services/identity` | 用户角色权限部门、岗位、租户与租户套餐 |
| system-service | `services/system` | 菜单字典公告设置在线用户、短信、错误码、敏感词、代码生成器 |
| audit-service | `services/audit` | 日志查询与登录事件消费 |
| file-service | `services/file` | 文件与 uploads（本地 / MinIO / S3） |
| ai-service | `services/ai` | 对话、知识库（pgvector）、模型配置、用量与配额 |
| notify-service | `services/notify` | 站内信、邮件（SMTP）、短信、告警接收端 |
| bpm-service | `services/bpm` | 审批流引擎、表单构建器、审批中心 |
| pay-service | `services/pay` | 支付中心（渠道抽象、订单/退款状态机、收银台；M1 mock 闭环） |
| im-service | `services/im` | 🧪 实验：会话、坐席、埋码 Widget、机器人预答 |
| cc-service | `services/cc` | 🧪 实验：呼叫中心（话单、呼控台、IVR、录音、计费），经 control-api 控制 FreeSWITCH |
| crm-service | `services/crm` | 🧪 实验：销售管道（名片 → 客户公海 → 商机 → 合同 → 回款） |
| mp-service | `services/mp` | 🧪 实验：公众号与社媒中台（账号、AI 文章、粉丝、自定义菜单） |
| visibility-service | `services/visibility` | 🧪 实验：SEO 三引擎排名采集、GEO · LLM 提及分析 |
| ticket-service | `services/ticket` | 🧪 实验：工单状态机、派单、评论时间线、SLA |
| monitor-service | `services/monitor` | 监控、健康、metrics、**共享 goose 迁移**、网关 `/api` 兜底 |
| *(公共库)* | `services/shared` | 跨服务共享包：日志、响应、脱敏、指标、jobbeat、iploc、excel（**不是独立进程**） |

## 迁移真源

- 微服务栈：`microservices/services/monitor/migrations/`（monitor 容器启动时执行）
- 单体栈：下游仓 `../go-admin-kit-monolith/server/migrations/`
