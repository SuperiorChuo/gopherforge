# 部署事务与失败处理

`fast-deploy.sh`、`deploy.sh`、`swarm-redeploy.sh` 和同步核心共用进程持有的文件锁。需要本机及远端均有 Python 3.9+、rsync 和 Bash；运行环境为 macOS/Linux。业务服务（12 个微服务或双模 `allinone-core` + 6 个业务服务）与 `frontend` 通过 Swarm 更新，`gateway` / 监控与持久化 `infra` 保持独立 Compose 栈职责。

同步、指纹更新和互斥代码位于公开的 `scripts/dev-sync-core.sh` 与 `scripts/deploy-lock.py`。干净 checkout 可直接配置并调用核心；部署入口默认示例地址可在执行前按实际环境覆盖：

```bash
export REMOTE=deploy-user@deploy-host.example
export REMOTE_SRC=/opt/go-admin-kit/src
REMOTE_DIR="$REMOTE_SRC" bash scripts/dev-sync-core.sh once
# 常驻同步：省略 once
REMOTE_DIR="$REMOTE_SRC" bash scripts/dev-sync-core.sh
# 常用部署入口（支持双模 allinone-core、单个/多个微服务与 frontend）
bash scripts/fast-deploy.sh frontend
bash scripts/fast-deploy.sh allinone-core
bash scripts/deploy.sh identity-service
```

本地锁按源码目录的真实路径区分，覆盖指纹生成、快速构建、传输及等待远端事务的全过程。同一工作区的两次 fast、once 或 daemon 同步不能并行改写/读取产物。daemon 另有单实例锁，但在两轮同步之间释放同步锁，允许手动部署进入；锁忙时本轮失败并重试，不打印同步成功。

远端默认使用 `/tmp/go-admin-kit-deploy.lock`，同一主机上不同工作树/调用端共享。rsync 的接收进程在写入源码前取得锁，传输成功后才执行部署命令，并持锁到滚动更新和相应验证结束。直接调用 `swarm-redeploy.sh` 也会取得同一把锁。嵌套入口验证实际继承的文件描述符和锁文件身份，不依赖一个可伪造的“已持锁”布尔值。

首次同步通过 SSH 传入同版本的锁实现，不要求服务器预先安装新辅助脚本。远端命令按参数数组传递，经专用 SSH 适配层引用一次，兼容 GNU rsync 和 macOS openrsync 的参数拆分差异；部署输出走 stderr，不混入 rsync 协议。配置 `REMOTE_SRC` 时，部署和源码同步使用同一目录。`SSH_KEY` 仍可覆盖 SSH 私钥路径。

锁忙时显式失败（锁工具退出码 75；rsync 可能按自身协议映射为非零），不会无声跳过后报告完成。文件锁随最后一个持有描述符的进程退出自动释放；锁文件本身可以长期存在，不用按 PID/TTL 删除。SSH 中断时，远端子进程可能仍在执行；其锁会继续保护实际工作，重试前应检查原部署状态，不能删除锁文件来抢占。

可通过 `GAK_DEPLOY_LOCK_FILE` 指定远端锁文件，但必须是绝对路径，且所有操作同一部署环境的入口必须使用同一个值。`GAK_LOCAL_LOCK_DIR` 仅用于改变本地锁目录，也必须是绝对路径；相对路径会被拒绝，以免不同工作目录得到不同的锁。远端锁必须位于同步目标之外，本地锁目录必须位于源码/构建目录之外；否则 `rsync --delete` 或构建清理可能删除仍被持有的锁文件，这类配置会被阻断。测试另使用 `GAK_SSH_CONTROL_DIR` 隔离 SSH socket 目录。部署事务的 rsync 不设置空闲超时，避免远端构建期间被误判为传输挂起；SSH 的 keepalive 仍启用。纯同步保留 30 秒 rsync 超时。

`swarm-redeploy.sh` 在任何网络/infra/镜像变更前查询带 stack namespace 标签的服务列表。查询成功且为空，才表示首次部署；查询非零、包括输出部分数据后失败，均保留诊断并立即阻断。已有目标服务继续执行精确的 `service update --image … --force`，镜像名称由 `IMAGE_PREFIX` 和 `IMAGE_TAG` 共同确定。本次滚动目标若期望副本为 0，会明确失败；未参与本次滚动的 0/0 服务仅告警。前端部署若存在 `BUILD_INFO.json`，`scripts/verify-deployment.py` 会校验线上 `version.json` 与其完全一致，否则返回非零且不记录部署成功。`deploy.sh` 在部署后校验 Swarm 副本就绪与网关入口探测（失败返回非零；更新已异常的 `gateway` 需显式传 `--repair-gateway`）；`--no-verify` 显式跳过包装入口的额外检查，Swarm 自身检查不受影响。

升级时先停止旧版常驻同步进程，再使用当前版本的 `scripts/dev-sync-core.sh` 启动。旧脚本进程和手写 rsync/Docker 命令不属于本协议；不能让这些入口在受保护部署期间并行写同一远端目录。本仓库为单一微服务主仓（`v2.5.0`），Compose / Swarm 双模部署事务统一由上述脚本与锁协议承载；Kubernetes 场景请使用 `platform/deploy/helm/go-admin-kit/` Helm Chart 声明式发布。

验证命令为 `bash scripts/verify-checks.sh`（专项测试见 `scripts/tests/test_deploy_reliability.py`）。测试运行真实入口进程，在严格 PATH 下替换 Docker、SSH、HTTP、构建等命令，使用 FIFO 屏障验证互斥及释放；另有真实本地 rsync 的文件传输、参数引用和后续命令失败回归，全程无需 Docker 或网络。隔离测试不等同于服务器运行验收。
