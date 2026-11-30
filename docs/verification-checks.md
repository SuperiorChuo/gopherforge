# 验证入口与工具链

前置工具：Go（允许按模块的 `go` / `toolchain` 指令选择版本）、Node.js 24、npm、Python 3.9+、Bash 和 rsync。目录检查还需要可从 `PATH` 找到的 `rg`（ripgrep）。交互式终端里的 shell 函数不等同于脚本可用的可执行文件。

## 本地验证

在前端目录先执行 `npm ci`，然后从仓库根目录运行：

```sh
bash scripts/verify-product.sh checks
bash scripts/verify-product.sh all-go
bash scripts/verify-product.sh frontend
```

- `checks`：执行目录门禁、扫描入口和部署事务的正负控回归，再检查当前仓库目录。部署回归使用隔离命令替身及本地 rsync，不启动 Docker 或连接开发服务器；具体范围见 [部署事务与失败处理](deployment-transactions.md)。
- `all-go`：构建、`go vet` 和 `go test -race -count=1`。需要当前平台的 C 编译器及可用的 race detector。
- `frontend`：国际化检查、lint、已有 Node 单测及生产构建。

目录门禁返回 `0` 表示通过、`1` 表示布局违规、`2` 表示工具缺失或执行失败。`rg` 的退出码 `1` 仅表示无匹配；其他错误不会再被当作通过。目录枚举与排序失败同样阻断。

CI 的各 Go 服务测试开启 race detector；Monitor 保留 atomic coverage。前端继续运行完整的既有检查，并执行 `npm test`。工程脚本回归与真实目录检查在 Workspace job 中执行。

## Agent 浏览器组件验收

在 `microservices/web` 执行 `npm ci`，并安装 Playwright Chromium（首次运行 `npx playwright install chromium`；Linux CI 使用 `--with-deps`），然后运行：

```sh
bash scripts/verify-product.sh frontend-components
# 等价：在 microservices/web 执行 npm run test:agent-components
```

入口先检查测试夹具、配置和报告器的 TypeScript 类型，再使用独立 Playwright 配置自行启动本地 Vite。默认地址为 `http://127.0.0.1:14284`，可用 `AGENT_COMPONENT_PORT` 指定其他有效端口；不复用已有服务器，结束由 Playwright 回收。专用 Vite 配置清空 API/IM 代理，浏览器拦截未声明 API、外部请求及业务 WebSocket，仅允许该 Vite 的本地资源与自身开发传输；fixture 显式返回测试数据，不加载网关登录态、不使用模型凭据。

固定验收九个场景，在 1280 与 390 两档 Chromium 视口分别执行：详情乱序与切换、详情失败重试恢复、迟到失败不污染当前详情、模型选项失败重试恢复、只读权限显隐、事件尾批刷新、分页失败同游标重试及最多200条DOM、请求隔离。报告器要求两项目共18项全部实际通过；缺席、skip、预期失败、重复身份、重试后才成功及整体失败均不接受，`test.only` 也被拒绝。Node 回归验证这些判据。

结果按运行分别保存在 `.agent-components/runs/`，包括 JSON、HTML 报告、失败截图和 trace；Vite 缓存和类型缓存单独存放。常规 CI 的 `Agent Browser Components` job 调用同一 npm 入口，失败时仍上传这些证据。原 `frontend`/`all` 的基础前端检查保留，浏览器目标需单独执行。

原网关 `agent-events.spec.ts` 的五项整页测试继续由默认 E2E 配置收集；详情组件测试和迁出的尾批组件测试只由专用配置收集。旧 `E2E_AGENT_EVENTS_LANE=component` 在默认配置中明确报错并提示新入口，避免误进入网关登录流程。组件验收不替代真实登录、服务端授权、模型调用、部署及完整网关 E2E；本地通过也不能声称线上 CI 已执行。

## 附属 Go 模块持续验证

```sh
bash scripts/verify-product.sh ancillary-go
# 留存每个模块的 build/vet 日志、原始测试 JSON 和阶段结果；每次新建目录。
GO_VALIDATION_OUTPUT_DIR=/tmp/go-validation bash scripts/verify-product.sh ancillary-go
# CI 与本地共用同一入口，也可指定一个模块。
python3 -B scripts/verify-ancillary-go.py --module clients/hermes-manager
python3 -B scripts/verify-ancillary-go.py --matrix
```

`ancillary-go` 与 `all-go` 的附属模块部分共用清单和验证规则，以 `GOWORK=off` 执行 build、vet、非缓存 race。清单复用已跟踪 `go.mod` 的发现器：`microservices/services` 沿用既有服务任务，其余模块必须明确分配验证任务；新增未分配模块、删除已分配模块、Git 枚举或文件异常均失败。未跟踪的临时模块不纳入清单。

常规 CI 有五个矩阵项：Hermes manager 在 `ubuntu-24.04`、`macos-15`、`windows-2022` 上原生测试，control-api 和 dbdoc 在 `ubuntu-24.04` 上检查。各项使用本机 C 编译器和 race detector，失败返回非零，`fail-fast: false` 保留其他平台结果；总是上传日志和原始 JSON。工作流任务失败不等同于已经配置分支保护规则。

严格普通测试仅明确允许以下情况，并在结果中分别列出，不能计成测试通过：

- Hermes 的三个具名真实安装用例未启用时允许 skip；Windows 由 build tag 排除这些用例，不产生 skip 事件。其他顶层测试或子测试 skip 均阻断。普通入口拒绝 `GAK_HERMES_E2E=1`，联网安装须使用独立 `hermes-e2e` 入口。
- control-api 的 `cmd`、`internal/config`、`internal/fullread`、`internal/store`、`internal/webhook` 五个精确包目前没有测试；其中 `internal/fullread` 是公开发行保留的查询辅助包。dbdoc 的 `github.com/go-admin-kit/tools/dbdoc` 包也没有测试。它们仍执行 build/vet/Go 包编译，无测试包不代表具有行为或竞态覆盖。

通用 Go 结果校验器的 `--allow-skip PACKAGE::TEST` 与 `--allow-empty-package PACKAGE` 只接受精确名称，需显式使用 `--strict`；不接受通配符，不允许必需用例同时被允许跳过，也不能掩盖非零退出、缺失必需用例或不完整结果。现有认证、存储、数据库/NATS 和 Hermes 真实验收入口不传这些例外，保持原来的严格判据。普通入口会把中断传给当前 build/vet/测试子进程，保留已写入的阶段日志或原始 JSON；外层清理等待长于内层，避免过早杀掉正在回收 Go 子进程的校验器。POSIX 回收进程组，Windows 使用 `taskkill /T` 回收进程树。

Linux 的普通 Hermes 单测通过不代表 Linux 进程适配或真实安装受支持；Windows 单测使用任务控制替身，不等同于真实计划任务和 uv 安装验收。非本机平台交叉编译也不能计为该平台原生测试通过。

## Hermes 升级与回滚联动验收

从仓库根目录运行：

```sh
bash scripts/verify-product.sh hermes-lifecycle
# 可选：保留每次独立的 build/vet 日志、原始 Go JSON 和阶段结果。
GO_VALIDATION_OUTPUT_DIR=/tmp/hermes-lifecycle-results bash scripts/verify-product.sh hermes-lifecycle
```

此入口复用 `verify-ancillary-go.py --module clients/hermes-manager`，执行完整 Hermes 模块 build、vet 和非缓存 race。四个生命周期顶层用例必须实际通过：升级与回滚、显式重试、回滚启动失败后的隔离恢复、子进程中断恢复。缺席、跳过或失败均阻断；同一要求自动进入 `ancillary-go`、`all-go` 及现有 Linux/macOS/Windows CI 矩阵，不另复制一套验证策略。普通模块的三个真实上游安装 opt-in 用例仍按已有规则报告跳过，不能算作本次安装验收通过。

夹具串联真实 Manager、签名期望状态、本机 HTTP 制品下载、摘要校验、解压、受管配置、版本指针和落盘状态；仅依赖安装命令与 OS 进程监管使用测试替身，不运行真实 uv 或注册 launchd/计划任务。制品均为测试生成的版本，HTTP 只能访问该夹具的 loopback origin；不使用业务账号、模型凭据或真实模型调用。新实例从同一目录恢复，另以子进程在停旧、切指针后、应用配置后和回滚启动前退出，验证真实持久状态恢复；这不等同于断电或磁盘损坏演练。

失败回滚先落盘恢复意图和旧版本标识。若配置与指针已恢复、旧进程启动失败，下轮恢复旧版本并隔离失败目标；只有显式重试或后续策略变化才重新尝试目标。回滚在恢复指针前失败也必须保留旧版本基线；旧格式事务在可信旧版本仍可识别时迁移，无法识别则拒绝推进。新 active 目标到达时先完成未决回滚，下一轮才应用新目标。停用/吊销优先停止进程，同时保留未决事务和旧已应用修订号；这种情况下虽已停止，完整策略收敛仍报告未完成，后续 active 轮次再恢复事务。临时指针读取错误保留事务及已有的失败目标隔离，回滚检查点写入失败保留旧策略修订号和配置摘要。验收同时检查旧策略修订号、配置原始字节、员工自有环境变量、memory/session 文件、终态事件和重复下载次数。上述结果不替代 README 中仍待完成的生产生命周期 canary、安装包签名、凭据库和 Windows 真机准入。

## Hermes 真实安装严格验收

在 macOS 上运行，需访问 GitHub/PyPI、至少 3 GiB 空闲空间以及数分钟安装时间：

```sh
GAK_HERMES_E2E=1 bash scripts/verify-product.sh hermes-e2e
# 可选：保存原始 JSON；父目录须存在。
GAK_HERMES_E2E=1 GO_TEST_JSON_OUTPUT=/tmp/hermes-e2e.jsonl bash scripts/verify-product.sh hermes-e2e
```

入口执行 adapter 包的非缓存 race，包超时为 60 分钟，强制真实安装、受管配置、凭据解析三个具名用例实际通过。未启用、平台不支持、安装失败、跳过、用例缺席或不完整结果均阻断。通用 Go 结果校验器仍默认 10 分钟；`--timeout-minutes` 只调整时限，不放宽结果判据。

三项用例按需共享一次真实安装，各自可单独或乱序运行。默认固定 Hermes `v2026.7.20` 及源码 SHA256，uv 使用安装器内固定摘要；版本、commit、URL、SHA256 可用 `GAK_HERMES_E2E_VERSION` / `COMMIT` / `URL` / `SHA256` 对应的完整变量名覆盖，以验收另一组明确制品。源码 pin 不意味着 Python 传递依赖完全锁定。

每次运行新建独占目录，结束时删除安装、profile、uv/Python 与缓存；`GAK_HERMES_E2E_HOME` 现在只指定临时目录的父目录，不复用、覆盖或删除其中已有安装。子进程使用独立 HOME 和最小环境，不继承模型凭据、Python 路径、uv 用户配置或代理凭据。进程控制注入测试替身，真实下载/摘要校验/venv/安装仍完整执行，不触碰用户的 launchd 服务，也不启动 Hermes gateway。

验收检查 CLI 版本探针、doctor 的退出码及必需结果、上游实际加载的配置与幂等性，以及 provider/endpoint/凭据来源和哨兵匹配。doctor 的零退出码不能独自证明健康；必须出现完整总结。可选集成缺失允许；Manager 使用 venv 绝对路径，因此仅精确允许缺少 `~/.local/bin/hermes` 用户 shell 别名的提示，其他显式失败及配置解析/版本告警均阻断。命名凭据键不在 doctor 的通用键名提示列表中，其实际有效性以独立上游解析断言为准。额外以损坏配置、缺失及错误哨兵凭据执行真实解析负控。只用测试哨兵，不调用模型推理；通过不代表真实企业凭据、模型服务连通性或后台服务启停已经验收。

默认 `all` 不包含此联网验收目标。普通 Linux/macOS Go 回归仍如实报告 3 项未启用的真实验收跳过。独立工作流 `Hermes Real Installation` 仅由 `workflow_dispatch` 显式触发，在 macOS 使用固定制品执行严格入口；总是保存日志/JSON，并清理该任务的安装与缓存。它不随 PR 或 push 自动执行；工作流配置和本地验收通过不能冒充线上执行成功。

## 对象存储严格验收

先准备测试独占的 endpoint、bucket 和凭据，设置 `BLACK8_OBJECT_STORAGE_ENDPOINT`、`BLACK8_OBJECT_STORAGE_BUCKET`、`BLACK8_OBJECT_STORAGE_ACCESS_KEY`、`BLACK8_OBJECT_STORAGE_SECRET_KEY`；凭据不进入 Git。`BLACK8_OBJECT_STORAGE_PROVIDER` 为 `minio`（默认）或 `s3`，兼容旧的 `BLACK8_OBJECT_STORAGE_TYPE`；`s3` 还要求 `BLACK8_OBJECT_STORAGE_REGION`。`BLACK8_OBJECT_STORAGE_USE_SSL` 可显式选择 TLS，`BLACK8_OBJECT_STORAGE_OBJECT_PREFIX` 可指定本次测试前缀。

```sh
# 仅连接预先准备的独占测试存储；此入口不会创建服务或 bucket。
BLACK8_OBJECT_STORAGE_SMOKE=1 bash scripts/verify-product.sh object-storage
# 可选：保存原始 JSON，目录须已存在。
BLACK8_OBJECT_STORAGE_SMOKE=1 GO_TEST_JSON_OUTPUT=/tmp/object-storage.jsonl bash scripts/verify-product.sh object-storage
```

该入口执行 upload 包的非缓存 race，强制 `TestObjectStorageSmokeOpenReadsRealEndpoint` 实际通过。未显式启用、缺配置、跳过、用例缺席和不完整结果均失败。测试使用随机对象键，上传前注册独立超时的清理，检查写入身份、读回字节/大小/路径、缺失对象、删除与删除后不存在；删除失败会使测试失败，服务不可用不能冒充不存在。

默认 `all` 不包含这个外部依赖目标；普通 Go 测试未启用时仍可跳过并如实报告。CI 使用固定镜像摘要启动一次性 MinIO，以 `minio`/`s3` 矩阵验证两条适配路径、确认桶为空、保存 JSON 并回收服务。S3 兼容路径通过不代表 AWS S3、其他云厂商、真实 TLS/IAM 或业务存储已验收。

## 认证 API 严格验收

```sh
bash scripts/verify-product.sh auth-api
# 可选：保存原始结果；目录须预先存在。
GO_TEST_JSON_OUTPUT=/tmp/auth-api.jsonl bash scripts/verify-product.sh auth-api
```

该入口使用测试独占的 SQLite、miniredis 和临时 JWT 配置，不依赖业务数据库、外部 Redis 或容器。真实 API、UserService 与 DAO 覆盖邀请注册、重复用户名/邮箱、密码规则和邀请码失效，以及登录成功、错误密码、不存在/停用账号、验证码和缺失必填字段；同时检查落库、密码哈希、JWT 身份与有效期、验证码/邀请码重放拒绝和失败响应不泄漏令牌。测试等待在线记录的异步上下文结束后再恢复配置和回收资源。

`auth-api` 对 `auth/internal/api/auth` 包执行非缓存 race，强制 `TestUserAPI_Register`、`TestUserAPI_Login` 两个完整包路径下的顶层用例实际通过；跳过、缺席或结果不完整均失败。`all` 包含此入口，Auth Service CI 单独调用并保存 JSON。SQLite 夹具不替代 PostgreSQL 迁移、部署网关或真实 Redis 集群验收，也不覆盖 OAuth/TOTP 的完整业务流程。

## Go 结果明细与严格集成验证

`all-go` 通过 `scripts/verify-go-tests.py` 解析非缓存 race 测试的 JSON 结果，分别列出通过、跳过和无测试包。命令失败、损坏或不完整的结果均返回非零；默认允许缺外部依赖的用例跳过，不能据此声称这些用例已验证。`checks` 包含结果校验器的正负控与子进程中断回归。

需要验证真实 PostgreSQL 与 JetStream 时，先准备本次测试独占的服务和数据库，再运行：

```sh
# 预先设置 NATS_TEST_URL，以及三个 *_TEST_POSTGRES_DSN；不使用应用数据库。
evidence_dir="$(mktemp -d)"
GO_TEST_JSON_OUTPUT="$evidence_dir/results.jsonl" bash scripts/verify-product.sh integration
```

- `NATS_TEST_URL` 必须指向启用 JetStream 的独立测试实例。测试不再隐式连接默认 localhost 实例；显式配置不可达时失败，测试 stream 使用随机名称并清理。
- `NOTIFY_TEST_POSTGRES_DSN`、`TICKET_TEST_POSTGRES_DSN`、`VISIBILITY_TEST_POSTGRES_DSN` 必须分别使用以 `notify_regression_`、`ticket_regression_`、`visibility_regression_` 开头的独立数据库。沿用现有 fixture 的库名校验、临时 schema 和审计表清理；数据库本身由准备环境的一方回收。
- `integration` 在启动 Go 前检查必需环境变量，并要求每个指定顶层用例实际通过。任何跳过、用例缺席或 Go 失败都会阻断；原始 JSON 可用 `GO_TEST_JSON_OUTPUT` 留存。CI 的独立 Go 集成 job 创建临时 PostgreSQL/JetStream 并保存此证据，结束后回收服务。
- 消费测试覆盖投递上限转死信、短 AckWait、关闭时取消处理和死信发布失败不确认源消息。关闭函数等待消费循环退出，处理函数须响应传入的 context；达到服务器投递上限后死信发布仍失败时，源消息保持未确认，恢复需由运维重投处理。

该入口只执行测试，不启动应用或迁移业务数据库；默认 `all` 不启动测试容器。对象存储真实 endpoint 不属于此微服务集成目标；注册/登录由独立的 `auth-api` 本地夹具验证。

## npm 依赖审计

Security Scan 审计完整依赖树（包含构建工具等 devDependencies），以 `npm audit --audit-level=high` 阻断高危及以上发现。当前发行使用目录矩阵分别审计 `microservices/web` 与 `website`，缓存绑定各目录自己的 `package-lock.json`，一项失败不取消另一项。`checks` 验证真实锁文件覆盖及审计命令的失败传播，不访问漏洞服务。

## Go 漏洞扫描

从仓库根目录运行全部已跟踪 Go 模块的扫描：

```sh
python3 -B scripts/scan-go-modules.py
bash scripts/verify-product.sh security-go
```

`scan-go-modules.py` 通过 `git ls-files -z` 枚举全部已跟踪的 `go.mod`，默认输出按路径排序的仓库根相对目录 JSON，`--lines` 用于本地循环。新增模块须先加入 Git 索引；未跟踪的临时模块不纳入扫描。Git 执行失败、空清单、缺失或非普通文件、符号链接和越界路径均明确失败，不输出部分清单。该机制独立于 `release-workspace.py`，不改变发行 workspace 的语义。

当前发行扫描 `clients/hermes-manager`、`freeswitch-cc/control-api`、`microservices/services`、`microservices/tools/dbdoc` 共 4 个模块。Security Scan 使用同一清单，工作目录、依赖缓存及报告路径均相对仓库根目录；缓存匹配模块内的 `go.*`，覆盖 `go.mod` 与存在的 `go.sum`，兼容纯标准库模块没有 `go.sum` 的情况。CI / Release / Security Scan 的 `GO_VERSION` 统一为 `1.27.4`。 Go CI 固定使用 `golangci-lint v2.14.0`，其分析器支持 Go 1.27.4 的 export data v5；保留原有 lint 规则。

`checks` 包含真实 Git 正负控、扫描退出码传播验证及当前仓库模块枚举，不下载扫描器或访问漏洞数据库。`security-go` 显式执行在线扫描，任何模块返回非零即失败；默认 `all` 不包含它。以下单模块入口仍可用于定向复查。

服务模块：

```sh
bash scripts/govulncheck.sh microservices/services
bash scripts/govulncheck.sh microservices/tools/dbdoc
```

附属模块：

```sh
bash scripts/govulncheck.sh clients/hermes-manager
bash scripts/govulncheck.sh freeswitch-cc/control-api
```

仓库内有其他独立 Go 模块时，对各模块目录执行同一入口。脚本以 `GOWORK=off` 使用指定模块的 `go.mod`，不受父级 workspace 排除或依赖覆盖影响；先在目标模块中执行 `go env GOVERSION`，再用选中的工具链隔离安装 `golang.org/x/vuln/cmd/govulncheck@v1.6.0`，完成后清理临时安装目录。它不会使用或覆盖全局安装的旧扫描器；本地和 Security Scan 工作流共用这个入口。

固定的是分析器版本，漏洞数据库仍按 govulncheck 默认机制在线更新。首次运行可能需要下载工具链或工具依赖；下载、构建、分析失败均返回非零，不能据此声称没有漏洞。

额外参数原样传给扫描器，例如：

```sh
bash scripts/govulncheck.sh microservices/services -format json ./... > govulncheck.json
```

默认文本模式发现可达漏洞时退出码为 `3`。JSON 模式可能返回 `0` 并在报告中包含发现，因此必须解析报告；Security Scan 继续使用既有的第三方依赖符号级可达阻断规则，stdlib 与未确认符号级可达的发现保留为告警。工具链对齐不等于依赖漏洞已修复。
