# PostgreSQL 备份恢复演练

`restore-drill.sh` 从 `pg-backup.sh` 产生的 gzip 格式 `pg_dumpall` 全量归档恢复一个临时集群。主库和 FSCC 使用各自的容器、镜像和随机数据库管理员，依次恢复。每个容器验证并删除后才开始下一份。退出码 0 表示所选归档全部通过，并已清理本次容器。

## 运行

在 Linux 演练宿主上准备 Bash、Python 3.8+、gzip、使用本地 Unix socket 的 Docker，以及与源数据库兼容的本地镜像。将 `restore-drill.sh` 与 `restore-verify.py` 放到同一受信任目录，定时任务可以继续调用原脚本路径。默认目录为 `/var/backups/pgsql`。

```sh
SKIP_JOBBEAT=1 DRILL_REQUIRE_FSCC=1 bash scripts/ops/restore-drill.sh \
  --backup-dir /var/backups/pgsql --stamp 20261212-2226
```

不传 `--stamp` 时按归档名取最新的 `main-YYYYMMDD-HHMM.sql.gz`；显式指定 `--stamp`（或 `BACKUP_STAMP`）时也支持带前缀标签的发布快照（如 `pre-v2.3.0-20261216-1354`）。目录曾归档 FSCC，或设置了 `DRILL_REQUIRE_FSCC=1` 时，必须具有相同标识的 `fscc-<stamp>.sql.gz`。主库单独部署可保留默认设置。归档必须为普通文件。导出未完成的临时文件不参与选择。两份归档均先通过 gzip CRC、解压大小、集群头尾标记校验，才创建容器。

| 配置 | 默认值 | 用途 |
| --- | --- | --- |
| `DRILL_IMAGE`、`DRILL_DB` | `pgvector/pgvector:0.8.7-pg18`、`go_admin_kit` | 主库镜像和业务库名 |
| `DRILL_FSCC_IMAGE`、`DRILL_FSCC_DB` | `postgres:16-alpine`、`fs_cc` | FSCC 镜像和业务库名 |
| `DRILL_MIN_MIGRATION` | `1` | 要求 Goose 当前已应用版本中的最大值达到该下限。演练特定发布时填写该发布的预期最低版本 |
| `DRILL_EXTRA_SCHEMAS` | 空 | 附加主库 schema，用逗号分隔，如 `crm_svc,mp_svc,pay_svc,vis_svc` |
| `DRILL_DATA_MB`、`DRILL_MEMORY_MB` | `512`、`1024` | 单个 PGDATA 的 tmpfs 大小与容器总内存上限。总内存须高于 PGDATA 上限，为共享缓冲、连接、索引重建留空间 |
| `DRILL_MAX_SQL_BYTES` | `1073741824` | 每份归档最大解压字节数 |
| `DRILL_READY_SECONDS` | `180` | 每个容器的 PostgreSQL 就绪总窗口。单次 Docker 探测超时会在窗口内重试 |
| `DRILL_TIMEOUT_SECONDS` | `600` | 每份归档的 psql 恢复超时 |
| `SKIP_JOBBEAT` | `0` | 设为 `1` 关闭任务中心写入。默认仅在同目录存在 `jobbeat.sh` 时尝试上报 |

## 核验范围

主库要求 public、audit_svc、monitor_svc、ai_svc、bpm_svc、cc_svc、im_svc、notify_svc、ticket_svc 九个 schema，逐项核对各域关键表、vector 扩展与 Goose 记录。租户、用户、角色、权限、菜单五张种子表分别检查有记录。通知消息表兼容历史的 public 与 notify_svc 布局。FSCC 检查 public 下的通话、分机、网关表，包括主键和各自的业务标识列；允许业务空表。校验输出只含数量、固定对象名与阶段状态。该结果验证所选快照的可恢复性。需要核对业务行数或恢复时间点时，应另对照源库在备份时产生的独立清单。

两套目标使用本地已存在的镜像 ID，PostgreSQL 通过容器内 Unix socket 监听，Docker 使用 none 网络，无端口映射、宿主目录挂载。容器以 postgres 操作系统用户启动，根文件系统只读；默认 1 CPU、96 个进程和 1 GiB 内存。导入集群级角色与授权需要的随机数据库超级用户仅存在于临时集群。仅处理受信任的内部 `pg_dumpall` 归档。归档可能包含口令散列和业务数据，请使用受限备份目录，避免将归档或恢复输出放入工单。

psql 首个 SQL 错误终止恢复，错误诊断即使伴随零退出码也会判失败。脚本不会在宿主落盘解压 SQL 或原始 psql 输出。常见失败原因包括镜像缺失、归档配对错误、目标版本不支持源扩展、容量不足和缺少关键对象。修正原因后可以原样重跑。每次运行使用新的随机标签与容器，禁止传入 `DRILL_CTR` 指定容器。

## 中断与证据

正常退出、恢复失败和可捕获的中断都会按本次全部标签和完整容器 ID 清理。断电、SIGKILL 或 Docker daemon 不可用时，用输出的随机标签查看本次遗留资源。先核对完整 ID 与容器所有权，再按本机运维流程处理。

```sh
docker ps -a --no-trunc --filter 'label=gak.restore-drill=<运行输出的随机标签>'
```

退出码和每个库的 `restored, checks=..., scratch removed` 是本次演练证据。已启用心跳时，`jobbeat.sh` 仅向源主库写入固定的任务执行状态。需要完全只读访问源库的验证，使用 `SKIP_JOBBEAT=1`。

## 离线回归

以下测试使用临时的 Docker 命令替身和合成归档，在无 Docker daemon 环境中测试入口、隔离参数、错误处理、所有权清理与心跳。

```sh
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s scripts/tests -p test_restore_drill.py -v
```
