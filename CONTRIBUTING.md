# 贡献指南

感谢你愿意参与 Go Admin Kit。这个项目定位是干净、可复用、便于二次开发的 Go + React 后台管理脚手架，贡献时请优先保持模板的通用性。

## 开发环境

- Go 1.27.5+
- Node.js 22.12+，推荐 Node.js 24 LTS
- npm
- Docker Engine 24+ / Docker Compose v2
- uv 0.11+（可选，用于运行隔离 Python 脚本）

本仓库采用 **单一微服务主仓** 形态（`microservices/` 为唯一真源）：`services/` 包含 12 个独立 Go 微服务进程（并支持双模 `allinone-core` 与独立 `migrator` 迁移器）、`api/` 契约与 `shared/` 公共库；完整仓库文档导航见 [`docs/README.md`](docs/README.md)。架构边界与目录规范由 `microservices/services/shared/arch_guard_test.go`、`scripts/check-code-layout.sh`、`scripts/check-migrations.py` 与 `scripts/check-repo-guards.py` 自动校验。

Python 辅助工具统一使用项目内隔离环境，不要向全局 Python 安装依赖：

```powershell
uv sync
uv run python --version
```

## 本地启动（微服务）

当前是**双栈**结构：有状态服务（PostgreSQL / Redis / NATS / MinIO）在独立的 infra 栈，应用栈随便重建都不会碰到数据。两栈经外部网络 `go-admin-kit-net` 互通。

```bash
cd microservices
cp .env.example .env
# 1. 创建两栈共享的外部网络（一次性）
docker network inspect go-admin-kit-net >/dev/null 2>&1 || \
  docker network create --subnet 172.28.0.0/16 go-admin-kit-net
# 2. 启动有状态 infra 栈（project 名必须显式 -p go-admin-kit-infra）
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml up -d
# 3. 启动应用栈（compose 侧服务已 profile 门控）
docker compose --profile compose-fallback up -d --build
```

上面三步等价于 `cd microservices && make compose-up`。停应用栈用 `make compose-down`（保留 infra 数据服务）。

> 操作 infra 栈时**必须**带 `-p go-admin-kit-infra`，否则会被当成另一个 project 重建出一套空数据卷。

默认地址：

- 网关：`http://localhost:8000`
- 前端：`http://localhost:3000`
- 健康检查：`http://localhost:8000/api/v1/health/ready`

默认管理员账号仅用于本地开发：

- 用户名：`admin`
- 密码：`admin123`

## 分支和提交

建议从 `main` 创建短分支：

```powershell
git checkout -b feat/example-change
```

### 提交信息规范（全中文）

本仓库要求 **提交标题与正文均使用中文**。不要只写中文标题、英文正文。

#### 标题格式

```text
类型（可选范围）：一句话说明
```

| 类型 | 含义 |
| --- | --- |
| `功能` | 新能力 |
| `修复` | 缺陷修复 |
| `样式` | 纯 UI/视觉，不改行为逻辑 |
| `重构` | 结构整理，不改对外行为 |
| `文档` | 文档与说明 |
| `测试` | 测试补充或调整 |
| `杂项` | 工具链、依赖、杂项 |
| `性能` | 性能优化 |
| `持续集成` | CI/CD |
| `合并` | 合并类提交 |
| `构建` | 构建脚本/产物相关 |
| `回滚` | 回滚变更 |

范围示例：`（React Ant Design 前端）`、`（服务端）`、`（认证服务）`。无明确模块时可省略范围。

#### 正文要求

- 有一定改动面时，**必须写正文**：说明动机、关键改动点、影响范围；可用列表。
- 正文必须是中文。专有名词可保留原文，如 `React`、`PostgreSQL`、`Redis`、`Traefik`、`NATS`。
- 不要用纯英文段落描述实现细节。
- Git 机器可读 trailer 可保留英文格式，例如：
  `Co-Authored-By: Name <email@example.com>`

#### 示例

```text
功能：拆出认证服务微服务，接入 Traefik 网关与 NATS 事件总线

微服务拆分第一、二阶段。Traefik 成为统一入口，后续新服务只需加标签即可接入。

- 认证服务在 8082 端口提供登录/刷新/登出等路由
- 网关层转发认证校验令牌，无效令牌到不了单体
```

```text
样式（React Ant Design 前端）：标签页光条、玻璃图片预览与呼吸标志

- 标签页指示条改为发光渐变光带（与选择器激活条同一套语言）
- 图片预览：毛玻璃遮罩，操作栏变为带边缘光的玻璃胶囊
- 侧栏标志徽章每 5 秒缓慢呼吸发光；偏好减少动效时关闭
```

```text
修复（React Ant Design 前端）：修复切换天数时登录趋势图抖动

三层原因：标签行空高塌陷、布局过早按天数重排、切换无过渡遮罩。
现改为固定行高、按已加载数据回流，并加短时雾化过渡。
```

反例（不要这样）：

```text
# 错误：英文 Conventional Commits
feat: add auth service

# 错误：仅标题中文，正文仍是英文
样式（React Ant Design 前端）：标签页光条
Tabs ink bar becomes a glowing gradient strip...
```

架构边界与工程规范以可执行检查为准：`microservices/services/shared/arch_guard_test.go`、`scripts/check-migrations.py`、`scripts/check-repo-guards.py` 与 `scripts/verify-product.sh`。

## 代码约定

- 后端接口、权限码、菜单种子和 OpenAPI 契约需要同步更新。
- 前端：`microservices/web`（React 19 + Ant Design 6 + Vite 8）。
- 迁移真源：`microservices/services/monitor/migrations/`（由独立 `migrator` 一次性容器/K8s Hook Job 在应用启动前串行执行 forward-only Goose 迁移；`000001`–`000018` 为 `v2.2.0` SHA-256 冻结基线）。
- 文档站：`website/`（VitePress 1.6 中英双语；改动后运行 `cd website && npm test`）。
- 架构与路由边界由 `services/shared/arch_guard_test.go` 与 `scripts/check-repo-guards.py` 强制。
- 不提交本地运行数据、日志、上传文件、数据库卷、`.env`、构建产物和密钥。
- 文档正文默认使用中文；命令、路径、API、配置项和包名可保持原文。

## 提交前验证

在 `microservices/` 下：

```bash
cd microservices
(cd services/monitor && go test ./... && go vet ./...)
(cd services/auth && go test ./...)
(cd web && npm run lint && npm run build)
npm run test:smoke:unit && npm run test:contract
```

完整栈启动后：

```bash
cd microservices
API_BASE_URL=http://127.0.0.1:8000/api/v1 npm run smoke:api
```

API 契约：

```bash
cd microservices
npm run api:contract
npm run test:contract
```

## Pull Request

发起 PR 前请确认：

- 变更范围聚焦，没有混入无关格式化。
- 已说明变更原因、影响范围和验证命令。
- 涉及 UI 的变更附上截图或说明。
- 涉及配置、数据库、权限或迁移的变更已在 PR 中标注。
- 公开仓库中没有提交真实密钥、账号、生产地址或内部数据。
