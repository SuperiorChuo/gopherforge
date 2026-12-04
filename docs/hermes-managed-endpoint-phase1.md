# Hermes 员工本地助手 · P1 受控安装与管理实施设计

> **交付目标**：管理员在 go-admin-kit 中为员工开通 Hermes；员工从系统下载安装后，Hermes 在员工自己的电脑上运行，系统负责注册、策略、版本、状态、停用和吊销。
> **已确认架构**：go-admin-kit 是控制面，员工电脑是运行面；不在 109 上为每个员工运行 Hermes 容器。
> **产品入口**：P1 使用 Hermes 本地 Desktop/CLI，不选择、不接入任何消息平台。
> **隐私默认值**：对话、memory、sessions、SOUL 和工作文件留在员工本机，不默认回传服务端。
> **控制边界**：系统下发结构化策略，不提供任意远程 shell、远程文件读取或远程桌面能力。
> **当前状态（2026-07-28）**：基础控制闭环已部署到 109，并通过权益、device-code、一次性消费、设备上限、签名期望状态、心跳、防重放和吊销 API 冒烟；管理页面已完成生产构建和静态资源部署验证。正式安装器、OS 进程适配、Hermes 安装/启停/更新、企业模型代理和代码签名尚未实现。当前仍是开发预览，不得按“完整 P1 已上线”或“员工可安装使用”验收。
>
> **第二期（多 Agent 协作任务，控制面编排）**：见 [`hermes-multi-agent-phase2.md`](hermes-multi-agent-phase2.md) 与 [`hermes-multi-agent-phase2-threat-model.md`](hermes-multi-agent-phase2-threat-model.md)。
>
> 上游仓库：`https://github.com/NousResearch/hermes-agent`
> 调研基线：commit `1cd8f8c`（2026-07-28）
> 首个待审版本：tag `v2026.7.20`

---

## 0. 结论先行

以下旧方向废弃：

```text
109 服务器
├── 员工 A 的 Hermes 容器
├── 员工 B 的 Hermes 容器
└── 员工 C 的 Hermes 容器
```

P1 采用以下方向：

```text
管理员 / 员工自助页面
          |
          v
go-admin-kit Web + ai-service Hermes 控制面（基础闭环已实现）
          |
          | HTTPS：设备注册、策略拉取、状态上报
          | 企业模型代理仍待实现
          | 员工电脑主动向外连接；电脑不开放入站端口
          v
员工电脑上的 gak-hermes-manager（通用协议核心已实现）
          |
          | OS 适配层后续负责安装、配置、启动、停止、更新
          v
官方 Hermes Agent · company profile
          |
          v
员工本机 ~/.hermes 数据
```

Hermes 上游没有 go-admin-kit 的设备注册和企业策略控制能力，因此必须增加一个轻量的本地管理程序。该程序只负责生命周期和策略，不进入 Hermes 对话循环，也不读取聊天内容。当前 manager 已能注册设备、签名请求、验签策略、保存期望状态和上报心跳；尚未调用或管理 Hermes 进程，遇到需要执行的期望状态会明确上报 `PROCESS_ADAPTER_NOT_CONFIGURED`。

### 0.1 当前实施快照

| 能力 | 当前状态 |
|---|---|
| 权益、device-code、设备上限和一次性消费 | 已部署 109，API 冒烟通过 |
| Ed25519 设备请求签名、时间窗和 nonce 防重放 | 已部署 109，验签与重放拒绝冒烟通过 |
| 签名期望状态、策略、制品目录、心跳、事件和吊销 | 已部署 109，基础闭环冒烟通过 |
| 管理员“AI / Hermes 终端”和员工“我的 Hermes”页面 | 已部署 109，生产构建与静态资源验证通过；登录后页面点击待人工验证 |
| `gak-hermes-manager` 注册、同步、心跳、常驻循环和状态查看 | 已实现通用核心 |
| Hermes 安装、受管 profile、启停、更新、回滚和漂移纠正 | 未实现，等待 OS 适配器与制品方案 |
| manager 正式安装器、OS 安全存储、平台代码签名 | 未实现，生产准入项 |
| 企业模型代理和短期模型令牌 | 未实现，当前不能依靠它强制停用模型访问 |
| 制品录入/发布流水线 | 未实现；当前仅有查询与审批已有记录的能力 |
| `retry-update` 管理动作 | 未实现；仅保留为后续契约 |

---

## 1. P1 范围

### 1.1 P1 要完成

1. 管理员可以按员工开通、停用 Hermes 权益。
2. 已开通员工可以在系统中下载通用安装程序并绑定自己的电脑。
3. 本地管理程序可以安装审核过的官方 Hermes 版本，并创建受管的 `company` profile。
4. 系统可以下发期望状态：启用/停用、Hermes 版本、模型、企业助手模板、工具白名单、策略版本和更新窗口。
5. 本地管理程序可以上报实际状态：设备平台、程序版本、Hermes 版本、策略版本、健康状态和错误码。
6. 系统可以吊销设备凭据，使该设备立即失去企业模型和后续策略访问权。
7. Hermes 使用企业模型代理时，供应商 API key 只保存在服务端，员工电脑只拿短期、可吊销的设备访问令牌。
8. P1 默认每员工只允许一台活跃设备；额外设备需要管理员批准。

### 1.2 P1 明确不做

- 不在 109 上运行员工 Hermes 实例。
- 不接入任何聊天或消息平台。
- 不 fork、不修改 Hermes 上游源码。
- 不提供远程 shell、远程文件浏览、远程桌面、任意脚本下发。
- 不默认上传 prompt、response、memory、sessions、SOUL 或本机文件。
- 不做静默批量安装；企业 MDM/软件分发放到后续阶段。
- 不承诺远程删除离线电脑上的本地数据。
- 不做 3D 办公室可视化；P1 的设备状态 API 可作为其后续数据源。

---

## 2. 组件与职责

| 组件 | 所在位置 | P1 职责 | 禁止承担 |
|---|---|---|---|
| Hermes 管理页面 | `microservices/web` | 员工开通、下载、设备、策略、状态和吊销；基础页面已实现 | 不展示员工对话内容 |
| Hermes 控制面 | `ai-service` | 权益、设备、注册、策略、版本目录、状态和审计；基础 API 已实现 | 不直接连接员工电脑执行命令 |
| 企业模型代理 | `ai-service` 或独立 AI proxy | 规划中：保管供应商 key，按员工/设备鉴权、配额和审计 | 不记录 prompt/response 正文 |
| 安装制品存储 | go-admin-kit 文件服务或受控制品仓 | 规划中：提供签名的 manager 安装包和审核过的 Hermes 制品 | 不代理未审核的 `main/latest` |
| `gak-hermes-manager` | 员工电脑 | 通用核心已实现注册、验签、心跳；company profile、启停和更新待 OS 适配 | 不读取聊天数据库，不执行任意服务端命令 |
| 官方 Hermes Agent | 员工电脑 | 本地 Desktop/CLI、推理循环、memory 和 sessions | 不承担企业设备注册协议 |

### 2.1 为什么必须有本地管理程序

只让员工运行官方安装命令，系统无法可靠知道以下信息：

- 安装绑定的是哪名员工、哪台设备。
- 当前运行的具体 Hermes 版本和策略版本。
- 员工是否应用了工具白名单或是否发生配置漂移。
- 停用后如何撤销企业模型访问。
- 更新失败时如何回滚并上报原因。

因此 P1 需要新建 `gak-hermes-manager`。建议使用 Go 编写单文件核心程序，平台安装层分别适配 Windows、macOS 和 Linux；首期只实现最终选定的一个操作系统。

### 2.2 进程权限

本地管理程序与 Hermes 都以当前员工的普通 OS 用户运行，管理该用户的 `company` profile，不要求 root/Administrator 常驻权限。启动方式按平台适配：

- Windows：当前用户登录启动项或计划任务。
- macOS：`LaunchAgent`，不是系统级 `LaunchDaemon`。
- Linux：`systemd --user`。

这能减少安装权限和系统级影响，但也意味着拥有本机管理员权限的员工可以停止 manager 或修改本地文件。P1 必须如实把这类情况标记为“不合规/离线”，不能宣称本地策略不可绕过。

---

## 3. 信任边界与安全模型

### 3.1 员工之间的隔离

员工之间的安全边界来自不同电脑或不同 OS 用户：

- 每名员工的数据只写入自己的本机用户目录。
- 系统不给员工 A 签发员工 B 的设备凭据或模型身份。
- 服务端所有设备记录、策略和配额都绑定 `tenant_id + user_id + device_id`。
- 同一台电脑多人使用时，必须使用不同 OS 账户；Hermes profile 只是逻辑状态隔离，不是安全沙箱。

### 3.2 “系统可以控制”的准确含义

系统采用期望状态模型，而不是实时远程控制：

| 控制项 | P1 行为 | 强制性 |
|---|---|---|
| 开通 | 允许员工进行设备绑定 | 服务端强制 |
| 停用 | 停止签发企业模型 token，manager 下次在线后停止受管实例 | 模型访问强制；本地进程为尽力执行 |
| 策略 | 下发签名的模型、工具、版本和隐私配置 | manager 应用并上报；本机管理员可篡改 |
| 更新 | 指定不可变版本和制品摘要，manager 验证后更新 | manager 在线时执行 |
| 状态 | 心跳上报版本、策略和健康状态 | 可观测，不等于不可绕过 |
| 吊销 | 撤销设备凭据和刷新能力 | 服务端立即强制 |
| 删除本地数据 | P1 不远程执行 | 不承诺 |

如果需要不可绕过的本地策略、静默安装或远程擦除，必须引入企业 MDM、设备证书和 OS 管理权限，不能靠普通用户进程实现。

### 3.3 禁止通用命令通道

控制面不能发送 shell 字符串、脚本正文或任意可执行参数。manager 只接受固定 schema 的期望状态，并把状态收敛到预定义动作：

- `install`
- `start`
- `stop`
- `update`
- `rollback`
- `apply_policy`
- `revoke`

动作参数必须经过严格枚举和格式校验；路径由 manager 自己计算，服务端不能指定任意本地路径。

---

## 4. 开通与设备注册流程

### 4.1 推荐流程

1. 管理员在“AI / Hermes 终端”中为员工开启 Hermes 权益，并分配策略。
2. 员工登录 go-admin-kit，在“我的 Hermes”中看到下载入口。
3. 员工下载**通用且已签名**的 manager 安装包；安装包不包含员工 token、模型 key 或固定设备身份。
4. manager 首次启动时在本机生成设备密钥对，私钥进入 OS 安全存储。
5. manager 向控制面申请短期 device code，显示验证地址和一次性代码。
6. manager 打开系统验证页；员工使用现有 go-admin-kit 登录态确认绑定。
7. 控制面校验员工权益、租户和设备数量，将 device code 一次性消费，并保存设备公钥指纹。
8. manager 轮询取得设备身份和首份签名策略；device code 过期后不可重放。
9. manager 下载并校验审核过的 Hermes 制品，安装官方版本，创建 `company` profile。
10. manager 应用最小工具策略，启动 Hermes Desktop/CLI，并上报安装结果。

这个流程类似 OAuth device authorization：员工身份确认发生在浏览器登录页，不把长期凭据放进命令行、安装包、二维码截图或下载 URL。

### 4.2 注册安全要求

- device code 单次使用、短时有效，只在服务端保存哈希。
- 申请、轮询、确认接口分别限流，失败不能暴露员工是否存在。
- 员工只能确认绑定到自己的账户；管理员代绑定必须有单独权限和审计。
- 注册成功后使用设备密钥换取短期 access token，不能长期复用 device code。
- 每个请求包含时间戳和 nonce，服务端拒绝超窗和重放。
- 私钥优先存入 Windows Credential Manager、macOS Keychain 或 Linux Secret Service。
- 设备显示名称由员工确认，系统不默认采集完整主机名、序列号、MAC 地址等高敏硬件标识。

---

## 5. 期望状态与状态上报

### 5.1 签名策略示例

控制面返回 JSON，manager 只解析已知字段。以下是结构示意，不含任何真实地址或凭据：

```json
{
  "schema_version": 1,
  "revision": 12,
  "desired_state": "active",
  "lease_expires_at": "2026-07-29T12:00:00Z",
  "profile": "company",
  "assistant": {
    "template_id": "<approved-template-id>",
    "template_revision": 3
  },
  "hermes": {
    "version": "v2026.7.20",
    "commit": "<approved-commit>",
    "artifact_id": "<approved-artifact-id>",
    "sha256": "<approved-sha256>"
  },
  "model": {
    "mode": "company_proxy",
    "base_url": "https://<company-host>/api/v1/ai/hermes/proxy/v1",
    "model": "<approved-model>"
  },
  "toolsets": [
    "clarify",
    "memory",
    "no_mcp",
    "todo"
  ],
  "privacy": {
    "upload_conversations": false,
    "upload_memory": false,
    "upload_local_files": false
  },
  "signature": "<control-plane-signature>"
}
```

策略中不包含供应商 API key、设备私钥或长期 bearer token。签名覆盖除 `signature` 外的全部规范化字段；manager 内置或首次注册时固定控制面公钥。

控制面可以保存并下发审核过的企业助手模板，manager 将其写入受管 profile；本机后续产生的 SOUL 修改或个性化内容不反向上传，只上报受管模板 ID、revision 和摘要。

### 5.2 P1 默认工具策略

受管 `company` profile 的 `platform_toolsets.cli` 显式限制为：

```text
clarify
memory
todo
no_mcp
```

P1 禁用 terminal、file、browser、code execution、delegation、cron、skills 管理和 MCP。后续每开放一项能力，都需要单独威胁建模、策略版本和验收用例。

**已知例外 `kanban`**：v2026.7.20 实测 `hermes tools --summary` 报 `CLI (4/25)`，除上面三项外强制包含 `kanban`，不受 `platform_toolsets` 控制（上游标注 "runtime-gated; loaded only for dispatcher-spawned workers"，即仅在 dispatcher 派生的 worker 中加载）。白名单机制本身有效，但**验收标准不能写「严格限制为四项」**——实际生效集合是白名单 ∪ {kanban}。若判定 kanban 不可接受，需另做上游层面的处置，不是改 `platform_toolsets` 能解决的。

**受管 config.yaml 必须带 `_config_version`**（当前钉定版本为 33）。缺失会被上游判成 v0，`hermes doctor` 报 "Config version outdated" 并引导员工执行 `hermes doctor --fix` / `hermes setup`，而该迁移会重写整个 `config.yaml`——那是 manager 全权受管的文件，重写结果会被下轮 sync 判成漂移再覆盖回去，形成反复打架。换 Hermes 制品版本时同步核对上游 `hermes_cli/config.py` 的 `DEFAULT_CONFIG["_config_version"]`。

manager 需要计算受管配置摘要并上报。如果员工修改配置：

1. manager 标记 `policy_drift`。
2. manager 按最新签名策略重新应用受管字段。
3. 控制面记录漂移事件，但不上传整个配置文件。
4. 连续漂移可暂停企业模型 token，避免只靠本地文件权限宣称强制控制。

### 5.3 状态上报最小集合

允许上报：

- `device_id`、OS 类型和 CPU 架构。
- manager 版本、Hermes 版本和上游 commit。
- 期望策略 revision、已应用 revision 和配置摘要。
- `installing/active/stopped/updating/revoked/error` 状态。
- 最后心跳时间、最近一次成功更新时间和结构化错误码。
- 企业模型代理的成功/失败计数与 token 用量。

禁止默认上报：

- prompt、response、memory、session 内容或 SOUL 正文。
- API key、token、环境变量值或完整配置文件。
- 本机文件名、目录树、浏览记录、剪贴板或进程列表。
- 任意 terminal 输出和工具调用参数。

---

## 6. 模型访问与真正可强制的停用

### 6.1 推荐：企业模型代理

本仓现有 ai-service 已有模型配置、加密 key、用量和配额能力，但当前没有供 Hermes 直接使用的完整 OpenAI-compatible 入站接口。本次基础闭环也尚未实现该代理。P1 后续需要补一层兼容代理，至少支持 Hermes 所需的流式 chat completions；在此之前，策略里的 `model_base_url` 只是契约字段，不能按可用模型通道验收。

推荐链路：

```text
本地 Hermes
  -> 短期设备 token
  -> ai-service Hermes 模型代理
  -> 服务端保存的供应商 API key
  -> 审核过的模型后端
```

这样可以做到：

- 员工电脑不持有供应商主 key。
- 按 `tenant_id/user_id/device_id` 做额度、速率和模型授权。
- 员工停用或设备吊销后，服务端立即拒绝新请求。
- 本地策略被篡改时，可以停止为不合规设备刷新 token。
- 系统只记录模型、token 数、耗时、状态和费用，不记录正文。

### 6.2 不推荐：把供应商 key 下发到本机

一旦把长期供应商 key 写进本机 `.env`：

- 本地管理员必然可以读取和复制。
- 系统停用员工后不能立即阻止绕过 manager 的直接调用。
- 配额、审计和模型白名单都可以被绕过。

因此“本地直接持有企业主 key”不属于受管模式。员工自带个人 key 可以作为个人 Hermes 行为存在，但不纳入企业权益、支持和合规承诺。

---

## 7. 控制面数据模型

建议由 ai-service 管理以下业务表，迁移真源仍在 `microservices/services/monitor/migrations/`：

| 表 | 关键字段 | 用途 |
|---|---|---|
| `hermes_entitlements` | tenant/user、enabled、policy_id、device_limit | 员工是否有权安装和使用 |
| `hermes_device_codes` | code_hash、expires_at、consumed_at | 一次性设备授权流程 |
| `hermes_devices` | device_id、tenant/user、public_key、platform、versions、last_seen、revoked_at | 设备身份与实际状态 |
| `hermes_policies` | revision、desired_state、artifact_id、model_id、assistant_template_id、toolsets、privacy、signature | 不可变策略版本 |
| `hermes_artifacts` | kind、platform、arch、version、source、sha256、signature、status | manager/Hermes 审核制品目录 |
| `hermes_device_events` | device_id、event_type、result、error_code、created_at | 不含对话内容的生命周期审计 |

约束：

- 所有业务记录都带 `tenant_id`，唯一约束至少覆盖租户维度。
- device code 只存哈希，不存明文。
- 策略发布后不可原地修改，只能创建新 revision。
- 设备私钥永不进入数据库；服务端只存公钥或证书指纹。
- 事件表拒绝自由文本日志直接入库，只收结构化、长度受限字段。
- P1 不创建 conversations、messages、memory 或文件索引表。

---

## 8. API 边界

以下是 P1 目标契约。当前已实现的接口已经同步前端类型、权限码和操作日志；`retry-update` 与模型代理接口仍是后续契约。现有 monitor OpenAPI 只描述 monitor 服务，并不覆盖 AI 业务服务，因此本次没有把 Hermes 接口错误地写入该生成物；后续若建立 ai-service OpenAPI 真源，再同步维护。

### 8.1 管理员接口：现有 JWT + RBAC

```text
GET    /api/v1/ai/hermes/entitlements
PUT    /api/v1/ai/hermes/users/:user_id/entitlement
GET    /api/v1/ai/hermes/devices
GET    /api/v1/ai/hermes/devices/:device_id
POST   /api/v1/ai/hermes/devices/:device_id/revoke
POST   /api/v1/ai/hermes/devices/:device_id/retry-update  # 未实现
GET    /api/v1/ai/hermes/policies
POST   /api/v1/ai/hermes/policies
GET    /api/v1/ai/hermes/artifacts
POST   /api/v1/ai/hermes/artifacts/:id/approve
```

建议权限码：

```text
ai:hermes:entitlement
ai:hermes:device:list
ai:hermes:device:revoke
ai:hermes:policy:read
ai:hermes:policy:write
ai:hermes:artifact:approve
```

### 8.2 员工自助接口：现有登录态

```text
GET    /api/v1/ai/hermes/me
GET    /api/v1/ai/hermes/downloads
GET    /api/v1/ai/hermes/me/devices
POST   /api/v1/ai/hermes/device-authorizations/approve  # JSON: {"user_code":"XXXX-XXXX"}
POST   /api/v1/ai/hermes/me/devices/:device_id/revoke
```

员工只能读取和操作自己的设备，不能在请求体中指定其他 `user_id`。短时 `user_code` 必须放在 JSON 请求体中，禁止放入 URL，避免被 access log、代理日志或浏览器历史记录。

### 8.3 设备接口：独立设备鉴权

```text
POST   /api/v1/ai/hermes/device-authorizations
POST   /api/v1/ai/hermes/device-authorizations/token
GET    /api/v1/ai/hermes/device/desired-state
POST   /api/v1/ai/hermes/device/heartbeat
POST   /api/v1/ai/hermes/device/events
POST   /api/v1/ai/hermes/proxy/v1/chat/completions         # 未实现
```

设备接口不能复用管理员 JWT middleware。注册前接口只允许 device-code 流程并严格限流；注册后接口从设备凭据解析 tenant/user/device，忽略客户端提交的身份字段。

---

## 9. 本地安装、更新与回滚

### 9.1 安装包从系统下载

系统提供的是通用 `gak-hermes-manager` 安装包，不是为每名员工临时构建一个安装包。员工身份在浏览器设备授权流程中绑定，避免安装包缓存、转发或杀毒软件日志泄露注册凭据。

安装包要求：

- 平台代码签名；没有签名时只能做明确标注的内测，不得冒充生产安装包。
- 下载页展示版本、发布时间、平台、架构和 SHA-256。
- manager 自身支持独立更新，不与 Hermes 版本混为一个版本号。
- 安装在当前用户目录，不覆盖员工已有的个人 Hermes profile。

### 9.2 Hermes 版本固定

P1 不允许 manager 直接追踪上游 `main/latest`。控制面发布制品前必须固定：

- 上游 tag。
- 对应 commit。
- 下载来源。
- SHA-256。
- 内部审核状态。

上游 `hermes update` 面向分支更新，不足以表达企业不可变版本策略。受管更新应由 manager 按策略中的制品摘要执行；不得让员工终端在无人值守模式下自行跟随移动分支。

### 9.3 原子更新与失败回滚

以下是 OS 适配器应实现的更新流程，当前 manager 通用核心尚未执行这些动作：

1. 检查磁盘空间和当前会话状态。
2. 备份受管 profile 的配置元数据，不读取或上传对话内容。
3. 下载到临时版本目录并校验摘要/签名。
4. 停止受管 Hermes 进程。
5. 切换到新版本，运行 `hermes version` 和 `hermes doctor` 的非敏感检查。
6. 检查失败则切回旧版本，保留失败目录供本机诊断。
7. 上报结构化成功或错误码，不上传完整本地日志。

版本回滚只回滚程序和受管配置，不自动删除或回滚员工对话数据。若上游升级包含不可逆数据迁移，必须在制品审批阶段阻止自动发布，另做迁移方案。

---

## 10. 管理页面

### 10.1 管理员：AI / Hermes 终端

P1 目标页面应支持：

- 按员工查看权益状态、绑定设备、在线状态、平台、manager/Hermes 版本和策略 revision。当前已实现已有权益记录和设备的查看。
- 开通/停用、批准额外设备、吊销设备、要求更新和查看生命周期事件。当前已实现权益更新、设备吊销和事件查看；额外设备审批与要求重试更新未实现。
- 发布策略和批准制品；高风险操作需要二次确认并写操作日志。当前已实现策略发布和已有制品记录审批，制品录入/发布流水线未实现。
- 区分“服务端已停用”“设备已收到停用”“设备离线未确认”，不能把期望状态当实际状态。

### 10.2 员工：我的 Hermes

P1 目标页面应支持：

- 查看是否已开通以及当前分配策略的公开摘要。当前已实现权益状态，策略公开摘要待补。
- 按已支持的 OS/架构下载安装包并核对摘要。当前可展示已批准制品，但尚无正式安装包和发布流水线。
- 完成 device code 确认。已实现。
- 查看自己的设备、最后在线时间、版本和健康状态。已实现。
- 主动解绑丢失或不再使用的设备。已实现。

P1 不在 go-admin-kit 页面中嵌入 Hermes 对话框；员工使用本地 Hermes Desktop/CLI。

---

## 11. 代码落点与同步分诊

建议代码边界：

```text
go-admin-kit/
├── clients/hermes-manager/                    # 新增：本地 Go 管理程序
├── microservices/services/ai/                 # 权益、设备、策略、模型代理
├── microservices/services/monitor/migrations/ # Hermes 业务表、权限与菜单迁移
├── microservices/services/monitor/docs/       # OpenAPI 真源生成物
├── microservices/services/file/               # 可选：受控安装制品下载
└── microservices/web/src/                     # 管理员与员工自助页面
```

Hermes 属 AI 业务域，所有开发均在主仓微服务中完成。

---

## 12. P1 实施顺序

1. **决策门**：确定首个支持 OS、员工是否必须连接 VPN、安装包签名方式、企业模型代理地址。
2. **协议先行**：确定 policy schema、device-code 状态机和错误码。基础协议已实现；ai-service OpenAPI 真源尚未建立。
3. **控制面**：实现迁移、权限、权益、设备、策略、制品和审计 API。基础 API 已实现，制品录入/发布与 `retry-update` 待补。
4. **模型代理**：实现 Hermes 所需的流式兼容接口、设备鉴权、配额和正文零日志。
5. **manager 最小闭环**：注册、策略拉取和心跳已实现；安装固定版本、启停、更新、回滚、漂移纠正和吊销收敛待 OS 适配器实现。
6. **员工自助页**：授权、设备状态和自助解绑已实现；正式安装包下载待制品流水线。
7. **管理员页**：员工选择开通、权益、策略、设备、吊销和事件基础操作已实现；制品录入和重试更新待补。
8. **单人 canary**：先在一台非生产电脑完成安装、停用、离线、更新和回滚。
9. **小批量试点**：扩大到 3-5 人，观察安装失败、代理用量和配置漂移。
10. **生产准入**：安装包签名、审计、告警、备份和离职流程全部通过后再开放全员。

---

## 13. P1 验收标准

### 13.1 身份与开通

- [ ] 未开通员工无法确认 device code 或取得企业模型 token。
- [ ] device code 单次使用、短时有效，重放和跨员工确认均失败。
- [ ] 默认一名员工只能绑定一台活跃设备，额外设备需要审批。
- [ ] 设备私钥只在本地生成，服务端仅保存公钥/指纹。

### 13.2 安装与版本

- [ ] 员工从系统下载通用、签名且有 SHA-256 的 manager 安装包。
- [ ] manager 安装固定 tag + commit + digest 的官方 Hermes，不追踪 `main/latest`。
- [ ] manager 只管理 `company` profile，不覆盖个人 profile。
- [ ] 更新失败能自动切回旧版本，员工本地数据不被删除。

### 13.3 控制与安全

- [ ] 控制协议只有固定 schema，不存在 shell/script/任意路径字段。
- [ ] 停用或吊销后，企业模型代理立即拒绝该员工/设备的新请求。
- [ ] manager 在线时能停止受管实例、应用新策略并上报 revision。
- [ ] 企业助手模板只下发到受管 profile，本地个性化内容不反向上传。
- [ ] 策略漂移能被检测、纠正和审计；文档未声称普通用户进程不可绕过。
- [ ] P1 工具集严格限制为 `clarify/memory/todo/no_mcp`。

### 13.4 隐私与可观测

- [ ] 服务端无 prompt、response、memory、sessions、SOUL 或本机文件表。
- [ ] API、日志、事件和错误上报中没有密钥、token、环境变量值或对话正文。
- [ ] 管理员能区分期望状态、实际状态、离线状态和已吊销状态。
- [ ] 员工电脑不开放管理入站端口，所有控制流量由 manager 主动发起。

### 13.5 生命周期

- [ ] canary 实测开通、安装、首启、停用、恢复、更新、失败回滚和设备吊销。
- [ ] 设备离线期间执行停用后，一恢复联网即无法刷新企业模型 token 并收敛到 stopped/revoked。
- [ ] 离职流程先服务端吊销，再等待设备确认；无法触达的离线设备不会被错误标记为已清除。

---

## 14. 尚待用户确认的决策

这些决策不改变“控制面 + 本地运行”的总体架构，但会改变 P1 的具体实现：

1. **首个操作系统**：Windows、macOS 或 Linux。建议只选一个完成闭环后再扩平台。
2. **网络可达性**：员工电脑通过公司内网/VPN访问 109，还是控制面需要安全发布到公网。
3. **安装方式**：P1 员工手动下载确认；后续是否接企业 MDM 静默分发。
4. **企业模型代理**：是否允许 ai-service 接收员工 prompt 但不落正文日志；若不允许，模型必须部署在同一终端或另选数据路径。
5. **离线策略**：策略租约到期后停止企业 profile，还是允许有限离线宽限期。
6. **本地数据处置**：离职时只撤销企业访问，还是后续通过 MDM 实施可审计的远程擦除。

在这些事项确认前，可以开发协议和控制面骨架，但不能发布生产安装包。

---

## 附录 · 上游依据与本方案判断

| 结论 | 来源或判断 |
|---|---|
| Hermes 支持本地安装 | 上游 README 提供 Linux/macOS/WSL2/Termux 安装脚本和 Windows 原生 PowerShell 安装 |
| Hermes 提供 Desktop/CLI | 上游 README、`apps/desktop/`、`apps/bootstrap-installer/` |
| profile 不是安全沙箱 | `website/docs/user-guide/profiles.md` 的 Profiles vs workspaces vs sandboxing |
| 本地状态位于用户 Hermes 目录 | 上游安装脚本、配置与 profile 文档 |
| 工具可按 CLI platform 收敛 | `hermes_cli/tools_config.py`、`toolsets.py` |
| 上游更新面向分支而非企业制品审批 | `hermes_cli/main.py` 的 `hermes update --branch` 实现 |
| 设备注册、策略签名和企业控制面需要自研 | 上游没有 go-admin-kit enrollment/control-plane 协议；由 `gak-hermes-manager` 补齐 |
| 普通用户本地 agent 不能形成不可绕过控制 | OS 权限边界决定；强制停用依赖服务端模型代理和凭据吊销 |
