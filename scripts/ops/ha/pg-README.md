# PostgreSQL 异机流复制

本目录提供首次建立物理备库、检查只读与复制进度、记录主库 WAL 位置和人工切换工具。脚本在备机的 PostgreSQL 容器内以 postgres 系统用户执行，也可作为独立 Docker 宿主的一次性初始化任务。当前仓库的基础设施镜像为 `pgvector/pgvector:0.8.7-pg18`，数据卷挂载到 `/var/lib/postgresql/18/docker`，主库通过命令行设置 `max_connections=300`。[基础设施配置](../../../microservices/docker-compose.infra.yml)

## 先在隔离容器演练

在持有上述镜像的 Docker 宿主上，将 `pg-standby.sh` 与 `pg-docker-drill.sh` 放在同一目录，执行：

```sh
PGHA_DRILL_WAIT_SECONDS=480 bash ./pg-docker-drill.sh
```

脚本使用本机镜像 ID，建立随机命名的 `--internal` 网络、两个数据卷和一个凭据卷。无宿主端口映射，每个容器限制为 0.5 CPU、640 MiB。主库安装 vector，备库从流复制读到写入的向量行，并检查只读拒写、连接上限、缺少隔离凭证、旧主仍在运行和超前 LSN。仅在演练主容器停止并经 Docker 确认后提升，向新主写入并读回第二行。清理仅针对带有本轮随机标签的资源。新环境需提前准备与生产相同的镜像。

如本机已有 PostgreSQL 16–18 的完整同版服务端与客户端工具，可直接运行 `./pg-native-test.sh`。该脚本在私有临时目录创建两个数据库及随机端口，复测完成时停止两者并清理；需要 `python3` 和 `openssl`。

## 部署一台备机

1. 在独立宿主或故障域准备空卷，用对应镜像中的 postgres 用户持有根目录并设置模式 0700。固定与主库相同的镜像摘要、架构、扩展二进制和预加载库。两端的 PGDATA 容器内路径可同名，宿主卷必须独立。无压缩 tar 建备期间需同时容纳备份和解包后的副本，预留两份数据量及同期 WAL。
2. 在主库配置一个专用 `LOGIN REPLICATION` 账户，仅放行备机的内网地址及数据库/复制连接。该账户需要对普通数据库（默认 `postgres`）的 `CONNECT` 和 `pg_control_system()` 的执行权限，以读取源端元数据。也可通过 `PGHA_SOURCE_SQL_USER` 指定单独的元数据账户。复制和普通连接都必须通过 HBA。异机部署使用独立、可验证身份且始终指向当前旧主的地址；Docker Compose 现有的宿主环回监听只能由本机访问，需另行准备受限的跨机网络入口。
3. 将密码挂载为 postgres 用户持有的 0600 或 0400 常规文件。libpq passfile 至少包含上游的 `replication` 和普通数据库两种匹配项，可将库名写成 `*`。如使用独立元数据账户，加上对应项。由秘密管理系统写入文件，保持与备库运行时完全相同的绝对路径。可信 CA 证书也应持续挂载。默认 `PGHA_SSLMODE=verify-full`。
4. 在备机一次性容器中运行下面的命令，替换名称和路径。将空的 PGDATA 卷、脚本和秘密文件挂载进容器，初始化使用的用户、镜像、网络和路径与后续服务保持一致。

```sh
export PGDATA=/var/lib/postgresql/18/docker
export PGHA_SOURCE_HOST=pg-primary.internal PGHA_SOURCE_PORT=5432
export PGHA_REPL_USER=gak_standby PGHA_APPLICATION_NAME=gak_standby_b
export PGPASSFILE=/run/secrets/standby.pgpass PGHA_SSLROOTCERT=/run/secrets/pg-ca.crt
bash /opt/pg-ha/pg-standby.sh init
```

`init` 要求目标为空，拒绝本机地址、正在使用或未完成的目标、自定义 tablespace 和版本不匹配。初始快照通过 `pg_basebackup` 流式取得 WAL，解包后用 `pg_verifybackup` 校验清单和 WAL，并核对控制文件的集群标识。失败目标保留供检查，再试时另备空卷。备库会记录上游实际的 `max_connections`、`max_worker_processes`、`max_locks_per_transaction`、`max_wal_senders` 和 `max_prepared_transactions`；备机启动命令中的同名参数优先级更高，配置需与主库相符。主库日后升高这些参数，按 PostgreSQL 要求先调整备库。[PostgreSQL 热备要求](https://www.postgresql.org/docs/18/hot-standby.html)

默认运行期使用上游的 WAL 保留策略。若使用物理复制槽，先在主库创建专用的未占用槽，设置 `PGHA_SLOT` 后初始化，并监测保留 WAL 和磁盘。未使用槽时需设置适当的 `wal_keep_size` 或可恢复的 WAL 归档。上游 WAL 已回收且无可用归档时，需要重新建库。跨地域异步流复制的恢复点取决于备库实际重放进度。[PostgreSQL 流复制](https://www.postgresql.org/docs/18/warm-standby.html)

5. 用上述固定镜像及已初始化的卷启动 PostgreSQL，保持 `PGPASSFILE` 路径、网络、证书和扩展库一致。在备机中执行：

```sh
PGDATA=/var/lib/postgresql/18/docker bash /opt/pg-ha/pg-standby.sh status
```

默认本地管理连接使用 Unix socket `/var/run/postgresql`、5432、用户 `postgres` 和数据库 `postgres`，可用 `PGHA_LOCAL_SOCKET`、`PGHA_LOCAL_PORT`、`PGHA_LOCAL_USER`、`PGHA_DB` 调整。脚本核对本地连接报告的数据目录。正常备机应显示 `in_recovery=t`、`transaction_read_only=on`、`receiver=streaming`。比较已接收与已重放 LSN，并结合最后一个上游报告的位置；断连时上游位置为空。空闲期间最近重放事务的年龄会自行增长，不能据此判断积压，应结合 LSN 与接收状态。

## 受控切换

1. 在现有运维控制面暂停所有写入口及后台写入，等待在途写事务结束，并维持写入冻结。在备机用初始化时的源端连接配置记录原主的系统标识、当前时间线和已经插入的 WAL 位置。选择备机 postgres 用户持有的私有目录保存凭证：

```sh
umask 077
export PGHA_FENCE_FILE=/run/pg-ha-operator/fence
bash /opt/pg-ha/pg-standby.sh source-position > "$PGHA_FENCE_FILE"
```

2. 外部控制面停止并隔离旧主，阻止自动拉起和旧主接收任意客户端写入；从管理侧验证隔离完成。把实际证据编号附入文件。下例读入运维记录编号：

```sh
read -r -p '旧主已隔离，输入可查证的隔离记录编号：' fence_reference
printf 'WRITES_QUIESCED=yes\nOLD_PRIMARY_FENCED=yes\nFENCE_REFERENCE=%s\n' "$fence_reference" >> "$PGHA_FENCE_FILE"
bash /opt/pg-ha/pg-standby.sh promote
```

脚本要求源名称及端口与建库记录匹配、系统标识和时间线一致、旧端点无响应、WAL receiver 已退出、备库未暂停重放且重放 LSN 已达到凭证位置，随后才调用 `pg_promote` 并检查新主可写。运维凭证是人工隔离的确认，网络不通本身无法证明旧主已断电或禁止写入。主机意外消失、无法证明最终 WAL 位置时，这个受控流程会停下，需要单独判断恢复点与允许的数据损失。

3. 验证新主后，更新数据库地址并逐步恢复写流量。保留旧主隔离，重新加入前将其作为备库从新主重新建立或按独立的 `pg_rewind` 流程重建一致性。本工具不切换应用流量，不会重新启动旧主。物理副本也会重放误删等操作，应继续维护独立备份。
