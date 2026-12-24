# 产品发布验证

`bash scripts/verify-product.sh <目标>` 是独立的产品验证入口。仅需要 Git、Go、Node.js/npm、Python 3.9+ 与 Buf，不依赖任何编辑器或 Agent。

- Go 版本以 `microservices/services/go.mod` 为准，Node.js 使用 24。
- 前端先在 `microservices/web` 执行 `npm ci`。
- `all` 不启动 Docker，不读真实环境配置，不执行部署。

| 目标 | 检查内容 |
| --- | --- |
| `release-tools` | 发布矩阵与 SHA/tag 绑定的真实 Git 调用链、workspace 解析、迁移身份与公开内容正负例、依赖缓存路径 |
| `public-migrations` | 仅公开候选：已公开 SQL 的完整文件名、编号、原文不变；拒绝旧缺号补填与编号冲突 |
| `public-hygiene` | 仅公开候选：检查已提交 Git 对象中的内部资料、敏感路径与密钥形态；不读取真实环境文件 |
| `all-go` | workspace 全部 12 个微服务、migrator、cmd/allinone 及公共库、dbdoc、媒体 control-api 的 build / vet / test -race |
| `frontend` | i18n、lint、单元测试、TypeScript 与生产构建 |
| `contract` | OpenAPI 与类型重生成无漂移、代码生成编译、冒烟工具、运行配置、WSS 工具、Buf lint / breaking |
| `compose` | 使用示例配置解析 Compose 并核对服务与部署入口；需要 Docker Compose CLI，不启动容器 |
| `checks` | 目录、扫描和部署事务的正负控；使用隔离命令替身，不执行真实部署 |
| `ancillary-go` | 附属 Go 模块（`freeswitch-cc/control-api`、`microservices/tools/dbdoc`）严格构建/vet/race 验收 |
| `frontend-components` | 独立 Agent 浏览器组件，18 项均须实际通过 |
| `auth-api` | 独立 SQLite/miniredis 夹具的注册与登录 API 严格验收 |
| `integration` / `object-storage` | 预先配置独占 PostgreSQL/JetStream / 对象存储的严格验收 |
| `all`（默认） | `checks` + `release-tools` + `all-go` + `auth-api` + `frontend` + `contract` |

```bash
bash scripts/verify-product.sh all
bash scripts/verify-product.sh compose
# 显式安装 Chromium 后运行独立的浏览器回归，不使用真实后端：
(cd microservices/web && npx playwright install chromium && npm run test:components && npm run test:demo)
```

`test:components` 使用明确的 HTTP/WebSocket fixture 验证真实 React 通知组件；它不属于静态 Demo 或真实 API 验收。`test:demo` 则拒绝意外的 API/IM 请求与 WebSocket，不以成功 mock 掩盖后端依赖。

任何子步骤失败、工具缺失或目标拼写错误都会返回非零，不会静默跳过。契约检查比较暂存版本，重生成产生差异时需审阅并同步提交生成物。Buf breaking 比较当前 HEAD，不替代跨版本兼容评审。

## Release 的源码身份

手动运行 `.github/workflows/release.yml` 时，必须提供版本 `tag` 和已验收公开候选的完整 40 位 `expected_sha`，`dry_run` 默认 `true`。`expected_sha` 是实际 checkout 的候选 commit，不是工作流所在分支、短 SHA、annotated tag 对象或工作项指纹。若候选由另一源码仓生成，源仓提交与公开候选提交须经完整快照清单另行关联，不能混用两个 SHA。

所有测试、镜像和 Release job 都 checkout 同一 `source_sha` 并核对实际 HEAD；镜像的 OCI revision 与 Release target 也使用它。手动触发的工作流源码 SHA、事件 SHA 可能与候选不同，运行摘要分别记录三者，以及 tree、run ID/attempt。必须核对这些证据，不能只看绿色图标或版本名。

- 演练允许 tag 尚未创建；已有 tag 必须解引用到候选 commit，错误 tag 不因演练而放行。
- 非演练要求已有且匹配的 tag；推镜像前、调用 Release API 前都会重新读取远端 tag，拒绝缺失或漂移。创建 Release 带 `--verify-tag`，不允许从默认分支隐式补 tag。
- tag push 使用事件 commit，同样核对 tag 和实际 checkout；手动触发不能因漏填 SHA 而退化为默认分支。
- 这些读取不是跨 GitHub/GHCR 的原子事务，仍须限制版本 tag 的移动/删除；运行期间出现外部修改时须检查已写入的镜像，不能把后续失败视作“完全没有发布影响”。

`dry_run=false` 会写入版本镜像（正式版本还会更新 `latest`），随后才创建默认草稿 Release；草稿不等于没有外部写入，人工转正是另一步。演练仍实际构建并使用构建缓存。手动触发定义须先存在于公共默认分支；本地回归仅执行工作流 shell、临时真实 Git 和隔离的 Release CLI 替身，不证明 GitHub-hosted 工作流、registry 或发布已运行。

## Go 模块发现

Release 使用 `scripts/release-workspace.py`，由 `go work edit -json` 解析 `microservices/go.work`；安全扫描通过 `scripts/scan-go-modules.py` 独立枚举所有已跟踪模块。当前 workspace 包含 `services` 与 `tools/dbdoc`。所有微服务和 `shared` 都属于 `services`，不能再把每个服务目录当成独立 go.mod/go.sum；在 `microservices/tools/dbdoc` 中可直接运行 `go run .`，无需关闭 workspace。

模块目录必须位于 workspace 内，必须存在 go.mod；空模块清单、无效语法、重复模块、越界路径及符号链接逃逸均阻止生成矩阵。媒体 control-api 等附属模块不属于 workspace，产品全量验证显式以 `GOWORK=off` 单独验证，Dependabot 也单独追踪。

## 公开迁移历史身份

公开候选必须额外执行：

```bash
bash scripts/verify-product.sh public-migrations
```

`scripts/release-migrations.py` 冻结 `v2.2.0` 公开基线全部 18 份历史 SQL（`000001_init_core_schema.sql` ~ `000018_*.sql`，`baseline=v2.2.0-frozen-baseline`）的精确文件名与 SHA-256 摘要，不依赖可移动的 tag；当前 `v2.5.0` 已顺延演进至 `000104`。基线对象缺失或被篡改会直接失败，检查器不会自动下载或改写任何文件。

基线文件删除、改名、原文变化、重用版本号、补填低于当前最高版本的缺号、SQL 软链均被拒绝；未来 `2.x` 新迁移只能追加更高的唯一编号。检查另一目录可用 `python3 -B scripts/release-migrations.py --directory <候选迁移目录>`。

此检查不解析新 SQL 的业务语义、不核对运行中数据库的版本表，也不证明数据安全；仍须执行下面的真实演练。不要以身份通过替代升级测试。

## 公开内容与推送历史

`bash scripts/verify-product.sh public-hygiene` 检查 **HEAD 的原始 Git 对象**，不是尚未提交的工作区或 index。可用 `python3 -B scripts/release-hygiene.py --revision <完整对象ID>` 检查另一提交。内部开发仓预期拒绝，因此该目标不混入开发源码的 `all`。

CI 的 `Repo Hygiene` job、`scripts/git-hooks/pre-push` 和调用该 hook 的发版预检共用一个检查器。完整产品允许全部业务名与业务 schema，不再把它们当泄漏；公开迁移身份仍由独立目标检查。公开候选须安装 Git hook（`git config core.hooksPath scripts/git-hooks`），不能跳过 hook。

Git 真正调用 hook 时，以 stdin 的待推送对象为准，并检查固定公开基线之后的 **每个提交**。不能靠清理工作区、切换到干净分支、在最后一条提交删除文件来掩盖中间历史泄漏；不源于公开基线的历史也不能 merge 进来。直接无参数调用 hook 时，只检查 HEAD，供发版预检复用。是否允许某个仓库、分支、删除或推送动作仍由发布权限边界决定，卫生通过不授予权限。

检查器拒绝内部记录、真实环境及私钥路径、凭据形态文件名、符号链接和 submodule；敏感路径在读取内容之前拒绝。其他 blob 包括二进制也参与检查，诊断只输出类别和转义路径，不回显命中值。单文件 16MiB、单 tree 256MiB / 20000 路径（含空目录）、一次 push 64 条引用 / 500 条新增提交；缺对象、非法 UTF-8 路径、超限或响应不完整均失败，不自动联网或截断通过。

自动检查范围是提交 tree 中的路径和 blob；提交说明、作者字段、标签说明与引用名称仍须另行审计。密钥形态检测是启发式门禁，不是完整脱敏证明；仍须逐路径白名单与内容审计。测试文件、工作流、示例和检查器自身也不整体豁免密钥检测。静态卫生通过不能替代构建、数据库升级或发布资产验收。

## 完整发布还需要哪些证据

源码验证通过不等于发布成功。正式发布之前，还必须在隔离环境中完成：

1. **全新安装**：从空库迁移、初始化、经网关真实登录与业务冒烟；页面和 API 均可达。
2. **带数据升级**：从上一公开版本建立含用户、权限和业务哨兵数据的数据库，再使用候选迁移升级；核对数据值、租户归属、约束、ID 序列和重复执行。
3. **历史迁移不改写**：已公开的版本号与 SQL 内容是升级契约；不覆盖同号不同义迁移，不通过修改迁移版本表伪造升级完成。
4. **发布资产**：镜像构建、文档站构建、完整服务矩阵及源代码包内容审查；源码验证不会推送镜像或创建 Release。

远程部署入口和数据库备份/恢复要求见 [部署指南](./deployment.md)。运行时验证不得复用开发数据库做破坏性试验。
