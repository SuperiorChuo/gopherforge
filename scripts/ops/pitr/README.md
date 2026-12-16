# PostgreSQL 时间点恢复

物理基础备份与持续 WAL 归档配套使用。可以在另一台机器的新数据目录内重放到指定 UTC 时刻，并在业务读写恢复前核验数据。本目录不改变既有每日 `pg_dumpall`、其保留周期或拉取任务。它与流复制备机可以并存，各用独立账户或独立复制槽。

## 隔离演练

在已有项目 PG18/pgvector 镜像的 Docker 宿主上运行以下命令。

```sh
bash scripts/ops/pitr/docker-drill.sh
```

演练使用本地固定镜像 ID，随机生成演练复制口令，只挂载当前工具目录及新卷。容器为 `--network none`，无宿主机端口。源实例和恢复实例使用私有 Unix socket，复制连接只走容器环回网。演练停止后按本次随机标签回收容器和卷。磁盘可预留 1 GiB。Mac 或 Linux 安装完整 PostgreSQL 16–18 后，也可直接用普通系统用户运行 `./drill.sh`，需要 python3 选择临时环回端口。设置 `PITR_DRILL_ENCRYPT=1` 可在原生演练中用临时 age 身份加密整套物理基线和 WAL，再从解密后的副本恢复。

验收包括两笔已提交事务 `before` 和 `after`。从导出的物理基线与已封段 WAL 恢复到两次提交之间，恢复库应为 `paused`、只读、连接上限 300，只能看到第一条；原库仍能读到两条。Docker 演练同时读回恢复后的 vector 列。超出所有归档 WAL 的未来时间会导致 PostgreSQL 终止恢复。运行 `python3 -B scripts/tests/test_pitr_archive.py -v` 还可检查 WAL 缺段、截断、保留和加密拉取；真实 age 子测试需要 `age`、`age-keygen`，或通过 `AGE_BIN`、`AGE_KEYGEN_BIN` 提供路径。

## 上线准备

- 使用分离的归档文件系统或项目卷配额；PGDATA 与归档目录不得共享生产可写空间。接收端支持同主版本的 PostgreSQL 工具，恢复端还需匹配源端的 CPU 架构、PostgreSQL/pgvector 镜像摘要、排序规则和扩展库。仓库配置的镜像为 `pgvector/pgvector:0.8.7-pg18`，原主数据目录为 `/var/lib/postgresql/18/docker`；恢复卷必须是新卷。本方案处理无外部自定义表空间的常规集群。
- 主库需有 `wal_level=replica` 或 `logical`。为 receiver、基础备份和并行 WAL 发送连接预留至少三个可用 `max_wal_senders`，及一个专用物理槽。创建账户时用现有秘密管理流程设置密码。所需权限是 `LOGIN REPLICATION`、元数据数据库（默认 `postgres`）的 `CONNECT`、`EXECUTE ON FUNCTION pg_control_system()`。若逻辑库权限不允许查询其大小，给 `base` 提供合理偏大的 `PITR_BASE_ESTIMATE_MIB`。HBA 限制具体来源，允许复制和该元数据数据库的普通连接。采用独立可验证的私网 TLS 端点，避免将此接收端加入同步提交 quorum；脚本拒绝通配符或明确包含该 receiver 的同步备机配置。
- 先检查 `SHOW max_slot_wal_keep_size`。生产常见值 `-1` 表示无上限，本工具将拒绝创建或运行接收槽。需要数据库负责人按实际峰值 WAL 速率、可容忍中断期和主机可用空间确定**有限正值**，审查它对所有物理与逻辑槽的影响。该参数可 reload，检查点会影响实际保留量；它不是文件系统硬配额。独立监控主库 `pg_wal` 空间以及归档卷剩余空间。109 本批约定维持现网配置，仅在隔离卷上验证。
- `PGPASSFILE` 使用 postgres 系统用户持有的 0600 或 0400 常规文件，包含指定主机/端口、复制连接和元数据数据库（库字段可用 `*`）。密码不出现在命令或日志中。使用与现网同一摘要和同一工具主版本。默认 `PITR_SSLMODE=verify-full`，跨机要有相应 DNS 与证书。109 的既有无 TLS 连接不满足这份异机上线配置。[PostgreSQL 主库复制设置](https://www.postgresql.org/docs/18/runtime-config-replication.html)

## 部署、停用与回退

1. 在归档宿主安装本目录，准备模式 0700 且属于镜像内 postgres UID 的独立空目录。设置 Compose 环境中的非秘密参数 `PITR_IMAGE`（固定摘要）、`PITR_HOST`、`PITR_USER`、`PITR_ARCHIVE_DIR`、`PITR_PASSFILE_HOST`、`PITR_CA_HOST`，并按需调整 `PITR_SLOT`、空间告警阈值。以下命令在本目录运行。已有目录、错误集群和已存在的槽会使初始化停止。

```sh
docker compose --profile tools run --rm admin register
# 将 register 输出的真实集群标识与已确认的槽名填入
export PITR_CONFIRM_SLOT='已核对的集群标识/gak_pitr'
docker compose --profile tools run --rm -e PITR_CONFIRM_SLOT admin slot-create
docker compose up -d receiver
docker compose --profile tools run --rm admin base
docker compose --profile tools run --rm admin status
```

`register` 仅读主库并记录集群 ID、主版本、时间线、WAL 段大小与槽名。只有 `slot-create` 和 `slot-drop` 主动修改源端槽。首次基线会等待检查点，默认使用 spread，命令标准输出返回唯一 `base-…` 标识。用定时器每天执行 `base`，每 1–5 分钟执行 `status` 并对非零状态告警。标准输出适合接入现有作业监控。检查点与备份流会在主库产生读 I/O 和 WAL，应在合适的时间排班。

2. 短暂停采使用 `docker compose stop receiver`，恢复使用 `docker compose up -d receiver`。停采期间槽仍消耗源端空间。永久回退应先停 receiver，再用管理员任务执行 `docker compose --profile tools run --rm -e PITR_CONFIRM_SLOT admin slot-drop`，核对 `pg_replication_slots`、原有逻辑备份和独立归档，最后 `docker compose down`。槽存续与目录退役分别记录。若进程在创建槽和落地所有权标记之间中断，工具拒绝自动接管，请 DBA 对照系统标识、槽名、活动连接及变更记录处置。任何已有归档和每日逻辑备份都应保留。
3. 若槽失效、WAL 缺失、主库提升到新时间线，应保留原库归档，用新的空仓库、专用槽和新基础备份建立新链，并在告警中记录中间未覆盖的时段。脚本不跨时间线拼接备份。

## RPO、空间与保留

`pg_receivewal --synchronous` 持续刷盘并反馈接收位置，`PITR_MAX_SEAL_AGE_SECONDS` 默认 900 秒。可带走的恢复点取决于最后一个**完整封段且已成功异机拉取的 WAL**；活动 `.partial` 始终排除。低写入时一个 WAL 段可能很久不闭合。如需明确 RPO，另行安排经批准的受控 `pg_switch_wal()`（有写入时按目标间隔，例如 5 分钟触发一次），结合拉取频率和真实恢复演练评估。段切换增加 WAL 归档量，默认没有源端定时切段或配置更新。[pg_receivewal](https://www.postgresql.org/docs/18/app-pgreceivewal.html)

`status` 输出槽状态、活动接收器、落后字节量、`safe_wal_size`、归档卷可用 MiB、最后封段年龄和已验证基线数，并校验最近基线的 WAL 段连续性。默认预留 2048 MiB 归档空间、64 MiB 槽余量。低于归档空间阈值，receiver 主动停止，需及时恢复容量；源端有限槽上限在检查点处理过期 WAL。基础备份预检要求可用空间大于预留加估计数据量的三倍，留出 tar 与校验副本空间，高写入速率还需额外预留。接收端磁盘容量按保留天数 × 峰值每日 WAL，加每日物理基线、验证副本和安全余量估算。

本地保留默认 14 天。保留工具额外保留窗口前最近的基线及其后 WAL，且至少保留两份经验证的基线。先运行 `python3 retention.py /归档目录 --days 14` 查看计划。删除过期数据前，须在独立归档机恢复计划中指定的 `anchor`，向运维登记回放到目标后的只读验证结果及密码文件以外的归档引用。将以下字段写入运行用户持有的 0600 JSON 文件，再执行 `python3 retention.py /归档目录 --days 14 --apply /私有目录/receipt.json`。该工具重新校验留存基线的封段连续性及文件，不删除活动 `.partial`、当前时间线以外的文件或 `.building-*`。操作中断留下的隐藏临时目录由运维核对后处置。

```json
{
  "system_id": "实测系统标识",
  "anchor": "计划中最老的保留基线ID",
  "archive_reference": "offhost/drill-20261212-01",
  "ciphertext_sha256": "对应age密文的64位十六进制摘要",
  "restored_read_only": true
}
```

## 加密异机拉取

沿用逻辑备份接收机已有的 SSH 主机密钥验证、age 程序与私有身份文件。既有 `pg-pull.py` 只解析每日 SQL 文件名；并行运行本目录的 `age-pull.sh`，可相同身份文件或独立备份身份，不修改原任务。归档主机提供一个受 SSH 权限约束的固定 wrapper，接收一个基线 ID，通过本机授权的只读方法执行 `PITR_REPO=/path/to/archive /opt/pitr/pitr.sh export "$1"`。这里的绝对路径按现场调整。导出只需要 shell、tar 和私有归档目录读权限。应以归档所属系统用户运行，接收端无需数据库密码。每轮是自包含的基线和该基线以来所有完整 WAL，会随时间增长；频繁拉取可选用最近一份新基线并保留较早密文。

```sh
./age-pull.sh backup-host /opt/pitr-export "$BASE_ID" "$AGE_IDENTITY" "$PRIVATE_DEST"
```

拉取端通过 SSH 将 tar 流直接送入 age，完成后解密核对归档目录，按密文 SHA-256 发布新文件。SSH 中断或验证失败会丢弃临时密文。恢复演练需要在权限 0700 的空目录内解包，目录和恢复目标分开，保留可信的密文摘要，并使用丢失生产系统后仍可取得的身份密钥。管道启用 `set -o pipefail`：

```sh
umask 077
set -o pipefail
mkdir -m 700 "$NEW_ARCHIVE"
age -d -i "$AGE_IDENTITY" "$CIPHERTEXT" | tar -xf - -C "$NEW_ARCHIVE"
chmod 700 "$NEW_ARCHIVE/bases" "$NEW_ARCHIVE/wal"
```

## 在独立卷恢复并验收

用相同摘要的 PostgreSQL/pgvector 镜像，在无客户端流量的隔离环境挂载归档为只读（假设路径 `/archive`），用 postgres 用户另建权限 0700 的空目标（例如 `/recovery/data`）。将 `pitr.sh` 与 `wal-fetch.sh` 放在同一目录。时间格式必须是 UTC、六位小数，并晚于所选基线完成时间。应用跨库事务也按整个 PostgreSQL 集群的提交边界恢复。

```sh
export PITR_REPO=/archive
./pitr.sh restore "$BASE_ID" '2026-12-12T15:30:00.123456Z' /recovery/data
pg_ctl -D /recovery/data -l /recovery/recovery.log -w start
psql -X -h /recovery/data/.pitr-socket -d postgres -c \
  "SELECT pg_is_in_recovery(), pg_get_wal_replay_pause_state(), current_setting('transaction_read_only'), pg_last_xact_replay_timestamp()"
```

脚本重新校验 tar 清单、WAL、集群标识和封段连续性，保留源配置作对照，运行时使用独立配置、私有本地 socket、peer 认证与固定时间线。没有源端连接或自动提升；恢复服务也不会加载源端外部钩子或预加载后台任务。连接的操作系统账户须有同名数据库角色。文件复制完成或 `pg_ctl` 启动成功都不足以作为恢复验收。需同时确认 `in_recovery=t`、状态 `paused`、只读为 `on`，再用已知业务记录核对该时刻前后的提交，保存结果与耗时。超出归档终点、文件损坏或配置点不匹配时应保留日志并换新的空卷重新选点。结束后 `pg_ctl -D /recovery/data -m fast -w stop`。业务接流、恢复写入和上线切换由独立发布决策处理。[PostgreSQL 时间目标](https://www.postgresql.org/docs/18/recovery-target-settings.html)
