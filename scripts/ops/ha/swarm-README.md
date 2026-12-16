# Swarm 应用多节点发布

`swarm-ha.py` 管理双栈的发布文件和验收。它从仓库里的 `microservices/docker-stack.allinone.yml` 选取 `gak-core_allinone-core`，从 `docker-stack.yml` 选取 `gak` 栈的 AI、IM、CC、工单、通知、BPM 和前端。当前核心、AI 和前端各保留两份副本，每个 Swarm 节点最多承载同一服务的一份副本。其他业务服务沿用源文件的副本数。滚动更新和回退每次先停止一个旧副本，两个可用节点即可完成更新。

## 盘点现有环境

在 Swarm manager 本机运行以下命令。它只读取 Docker 状态，输出 JSON。缺少节点、发布计划或节点证据时，`ready` 为 `false`，退出码为 1。

```sh
python3 scripts/ops/ha/swarm-ha.py preflight
```

发布要求至少两台 Ready、Active 的 Linux 节点，节点标签为 `gak.app=ha`。运维在确认目标主机后可以用 `docker node update --label-add gak.app=ha NODE` 设置标签。每台节点都要能加入同一 attachable 的 `go-admin-kit-net` overlay。Swarm 节点和 Linux machine-id 提供节点身份，物理宿主机、机架和可用区的独立性要从基础设施清单确认。两个节点损失其一后，双副本服务仅剩一份，第三台合格节点才能自动补足。Swarm manager 选举与故障仲裁另由控制面负责。

## 准备镜像、存储和依赖

1. 复制同目录的 `swarm-plan.example.json` 到受控目录。示例域名和全零摘要只供离线解析。把八个服务和探针换成同一个私有仓库已经发布的 `registry/path@sha256:…`。探针镜像需要提供 `/bin/sh` 和支持 `nc -z -w` 的 netcat。各节点通过其本机 Docker 凭据拉取镜像。工具还会用无登录配置确认各仓库拒绝匿名读取，并核对节点架构及实际 RepoDigest。
2. 在每个候选节点以相同的绝对路径挂载核心上传、IM 上传、证书和 Traefik 动态路由目录。前三者在计划中分别为 `core_uploads`、`im_uploads`、`edge_cert`；路由子目录为 `edge_cert/traefik-dynamic/gateway`。支持 NFS、CephFS、GlusterFS 的读写挂载。当前 Compose gateway 的实际证书挂载必须指向同一位置。为应用镜像内的运行用户设置读写权限。`data/ip2region.xdb` 可以在本地，所有节点的文件内容必须一致。
3. 从原核心和 IM 节点将使用本地存储的上传文件复制到共享目录。若仍有上传，先同步一次，再安排暂停写入、增量同步和发布。节点检查会核对现有运行任务上传目录的文件路径、长度和 SHA-256；原卷有未复制文件或符号链接会阻止切换。原上传节点应保留在本次带标签的核验范围内直到完成迁移。切换前为共享卷和旧卷保存可恢复的备份。
4. 准备生产 `.env` 和已经创建的外部 Swarm secrets。外部依赖从实际生效的环境解析，包括 PostgreSQL、Redis 或 Sentinel、NATS、对象存储、gateway、Prometheus 和启用的 FSCC、Consul、OTLP。数据库写入端通过 `GAK_DB_HOST`、`GAK_DB_PORT` 指定。启用现有 FSCC 的集群应保留实际 `CC_FS_API_BASE`；配置指向回环地址会被拒绝。网关、数据库、缓存、消息、存储服务和网络文件系统均由各自的运维流程维护。
5. 如需 Redis Sentinel，在计划中设 `"sentinel": true`。同时提供 `REDIS_SENTINEL_ADDRS`（逗号分隔的 `host:port`）、`REDIS_SENTINEL_MASTER` 和 `REDIS_SENTINEL_SECRET_NAME`。填写数据节点的 `REDIS_PASSWORD`。配合本目录 Redis 模板还需设置 `REDIS_SENTINEL_USERNAME=gak-discovery` 并用发现账号的密码创建上述 secret。工具合并仓库内对应的两个 Sentinel overlay，Redis 消费服务读取 `/run/secrets/redis_sentinel_password`。节点 TCP 检查验证地址可达，Sentinel 选主和 PostgreSQL 提升需要各自的故障演练。

## 渲染发布文件

需要 Python 3、Docker CLI 与 Compose v2 插件。渲染在工作副本运行，使用 Docker 官方 Compose 与 stack 解析器，不需要连接 Docker daemon。示例假设受控目录 `/srv/gak-release` 已存在。

```sh
umask 077
tool=scripts/ops/ha/swarm-ha.py
release=/srv/gak-release/release-01
python3 "$tool" render --plan /srv/gak-release/source.json \
  --env-file /srv/gak-release/production.env --out "$release"
```

新目录只允许属主访问。生成的 `gak-core.json`、`gak.json` 含已展开的生产配置，权限为 0600，只应在受控 manager 上保存。输出文件已保留 Docker 所需的美元符号转义，后续直接使用原文件。将 `docker stack config` 的标准输出再次交给 deploy 会多做一轮插值。每次修改源环境、源栈、挂载、镜像或秘密名称时，重新渲染一个新目录。相同输入生成相同发布标识，记录在 Swarm service 的 `gak.ha.release` 标签。

## 各节点取证与发布前门禁

复制工具和渲染出的 `plan.json` 到每个候选节点。只在这些节点的本机 shell 用本机 Docker Unix socket 运行以下命令，系统需要有 `findmnt`，且执行账号需能读取原卷和 machine-id。每个节点会拉取指定镜像，运行随后移除的挂载权限与 TCP 探针容器。报告不包含密码和文件内容，指定的输出文件名必须尚未存在。

```sh
python3 /srv/gak-release/swarm-ha.py node-check \
  --plan /srv/gak-release/plan.json --out "/srv/gak-release/$(hostname)-before.json"
```

通过已认证的运维通道，将每台节点的报告各收集一次至 manager 上同一个专用目录。报告是普通 JSON，来源可信性由收集通道和目录权限保障，默认有效期一小时。manager 需要同目录下完整的两个栈文件和计划。只有以下命令退出 0，才具备本次发布的应用层前提。

```sh
python3 "$tool" preflight --plan "$release/plan.json" --nodes /srv/gak-release/before
```

管理节点单独承载 Compose gateway 时，也可以在 manager 本机核对其健康、overlay 和证书来源。预检检查现有和目标栈名、外部 secrets、节点镜像和共享存储；对启用的依赖逐个做 DNS/TCP 连接。密码鉴权、真实交易、对象读写和上游故障切换由对应业务和基础设施验收覆盖。

## 首次发布与入口验收

首次创建这两个应用栈时，在预检通过后由运维在目标 manager 执行下列命令。已有受管版本的双栈统一使用下一节的版本切换命令，避免与其他 manager 同时操作。先保留上次生效的受保护发布目录和持久数据快照；首次迁移额外保留原有双栈的实际配置，包括环境和 secrets 映射。等待核心更新完成并确认新任务健康，再发布业务栈。Swarm 投递 registry auth 时使用 manager 当前的 Docker 登录。

```sh
docker stack deploy --detach=false --resolve-image never --with-registry-auth -c "$release/gak-core.json" gak-core
docker stack deploy --detach=false --resolve-image never --with-registry-auth -c "$release/gak.json" gak
```

所有目标服务完成滚动后，在各节点重新执行 `node-check` 并改用新的输出文件名，将报告收集到独立的 `after` 目录。验收同时检查目标镜像、环境、外部 secret、挂载与只读属性、overlay、实际 task 状态、每台节点报告的容器健康，多副本分布、所有 Traefik 路由、中间件和后端标签。随后直接访问实际网关，核对核心就绪状态、OAuth 能力字段、工单服务标识及前端 HTML 挂载节点。

```sh
python3 "$tool" verify --plan "$release/plan.json" --nodes /srv/gak-release/after \
  --gateway-url https://admin.example.org
```

当 `ready` 为 `true` 后，再从入口验收登录、业务请求、上传和异步任务。在授权的演练环境中可逐台维护节点，待任务恢复后重新收集报告并核对入口请求。首次从本地卷迁移后的回退还需处理切换后新增的上传数据。应用栈跨节点运行时，单独部署在某台主机的 Compose gateway、Redis、NATS、MinIO 等仍保留各自的可用性边界。

## 已有双栈的受保护版本切换和回退

选择当前发布包和已验收的目标包。分别用两份 `plan.json` 在各候选节点运行 `node-check`，将新鲜报告收集到独立目录。确认当前数据库模式与目标应用版本兼容。回滚工具核对持久化端点与上传目录，跳过数据库迁移、主从提升和数据恢复。基础设施已经切换时，可用旧镜像 digest 和当前写入端重新渲染并验证一个完整应用包。

以下示例使用 Bash，`--gateway-url` 应指向用户实际访问的 HTTP 或 HTTPS 入口，采用受信任的 TLS 证书。私有 CA 可通过 `CURL_CA_BUNDLE` 配置。入口探测只发送无凭据 GET，不跟随重定向。初次本机试运行也可使用已发布的本地网关地址。

```bash
umask 077
tool=scripts/ops/ha/swarm-ha.py
current=/srv/gak-release/release-02
good=/srv/gak-release/release-01
opts=(rollback --current "$current/plan.json" --current-nodes /srv/gak-release/check-current
      --plan "$good/plan.json" --nodes /srv/gak-release/check-good
      --gateway-url https://admin.example.org)
journal=/srv/gak-release/rollback-02-to-01.json
python3 "$tool" "${opts[@]}"
python3 "$tool" "${opts[@]}" --apply --journal "$journal"
```

第一条命令进行只读预览。加 `--apply` 后，工具在执行机取得发布锁，在 Swarm 创建全局唯一的操作标记，核验所有服务的版本标签和镜像摘要，再逐栈更新。先验证核心经入口可用，再切业务栈。正常回退中目标更新失败时，工具恢复原始双栈并返回非零。恢复本身失败时，日志状态为 `recovery_required`，Swarm 锁保留。先处理所报错误，再在同一 manager、用相同参数与日志恢复原始双栈。

```bash
python3 "$tool" "${opts[@]}" --apply --recover --journal "$journal"
```

若人工发布已将两栈停在两个版本，首次预览和执行可以额外指定 `--from-mixed`。八个服务的标签与摘要都必须匹配所列两个版本之一。`--plan` 指定已知可用的目标。在该模式下执行中断或目标不可用时，会保留操作日志；修复后保留 `--from-mixed` 并加 `--apply --recover` 继续收敛到目标。日志与 Swarm 标记的 owner 必须一致。同一 manager 上的文件锁防止并发恢复。若原 manager 永久损失，应先由运维隔离原执行机、确认 Swarm 标记的 owner 与两栈实际版本，再处理遗留操作。

返回 `target_converged` 或 `restored` 表示 manager 已核实服务、任务与入口。用最终生效的计划在各节点重新采集报告，然后执行 `verify`，取得各容器的最新健康证据。旧 `scripts/ops/rollback.sh` 在遇到带 `gak.ha.release` 标签的项目时会在快照、拉取或更新前停止。

## 单机入口检查和恢复

`scripts/swarm-redeploy.sh` 在构建和迁移前按已有服务探测入口；新建服务从发布后开始检查。核心滚动通过入口验收后才更新业务栈，后续逐个服务更新。Swarm 自动回滚、入口验证失败或超过单次收敛时限时，脚本停止余下步骤并返回非零。默认每次等待 900 秒，可用 `GAK_ROLLOUT_TIMEOUT` 调整。超时时 Docker manager 可能仍在收敛原请求，下一步先查看实际服务状态。`scripts/deploy.sh gateway` 更新既有 Compose 网关时同样执行前后检查。已知入口故障且本次操作就是修复时，可用 `scripts/deploy.sh --repair-gateway gateway` 或 `scripts/swarm-redeploy.sh --repair-gateway allinone-core` 跳过失败的基线，发布后检查仍须通过。已有 `deploy.sh --no-verify` 保留原有含义。单机脚本沿用本地标签镜像，报告失败后需按该环境的回滚流程处置。

```sh
python3 scripts/ops/ha/swarm-ha.py probe --gateway-url http://127.0.0.1:18100 ready oauth ticket frontend
```

## 回归测试

```sh
python3 -m unittest discover -s scripts/tests -p test_ha_swarm.py -v
python3 -m unittest discover -s scripts/tests -p test_deploy_reliability.py -v
```

安装 Docker CLI 和 Compose 插件后会运行真实的双栈解析用例；其余门禁用例采用本地模拟的节点状态。测试不拉取镜像，也不改变 Swarm 状态。
