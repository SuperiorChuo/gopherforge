# 高可用、灾备与恢复演练报告（`v2.3.0` · `2026-12-16`）

> **结论**：4 项全链路隔离演练（全量备份恢复、PG18/pgvector 物理流复制与受控提升、Redis 8 Sentinel 自动故障切换、PG18/pgvector 时间点恢复 PITR）在 `deploy-host.example` 真实 Docker 环境 **4/4 全部 PASS**。演练全程仅使用 `--pull=never`、随机标签、`--network=none`/`--internal` 隔离容器与临时卷/tmpfs，演练后遗留资源为 **0**，生产 8/8 Swarm 服务与 18 个基础设施容器零重启、零影响。

## 1. 演练环境与安全隔离边界

| 项目 | 实测信息 |
| --- | --- |
| 演练日期 | `2026-12-16`（UTC+8 15:15–15:32） |
| 对应版本 / Commit | `v2.3.0` / `1ac29a09` |
| 演练宿主 | `deploy-host.example`（`chou`，Linux amd64，39 GiB 内存，154 GiB 可用磁盘，混跑多项目，演练结束时 load average `24.61 / 25.75 / 32.02`） |
| 本地镜像固定摘要（`--pull=never`） | `pgvector/pgvector:0.8.7-pg18`（`sha256:6bc26b78...`）、`postgres:16-alpine`（`sha256:6a2e324e...`）、`redis:8-alpine`（`sha256:55563f45...`） |
| 隔离与零破坏原则 | 所有演练脚本在执行前经只读审计：均使用 `--network=none` 或 `--internal` 独立网络、无宿主端口映射、无生产数据卷挂载、`SKIP_JOBBEAT=1` 不写生产库、退出 `trap` 按本轮随机 label 精确回收 |

> **共享宿主口径说明**：`deploy-host.example` 为混跑多项目的共享宿主（load > 20），本次实测 RTO 包含单机资源争抢开销，适合作为同环境基线与演练有效性证据，独立专有宿主的切换耗时通常更短。

---

## 2. 四项演练总览表

| 演练项 | 入口脚本 | 目标 / 归档规模 | 实测耗时 / RTO | RPO 语义 | 核心校验结果 | 隔离清理 |
| --- | --- | --- | --- | --- | --- | --- |
| **Drill 1：全量备份恢复** | `scripts/ops/restore-drill.sh`（`restore-verify.py`） | `pre-v2.3.0-20261216-1354`：`main` `16.00 MiB`（解压 `50.84 MB`）+ `fscc` `13.52 KiB`（解压 `58.80 KB`） | 总计 **`93.90s`**（分项实测：`main` 容器就绪 `12.64–17.10s` + SQL 恢复 `26.46–30.03s`；`fscc` 就绪 `16.02s` + 恢复 `7.50s`） | 备份时间点快照（每日 03:17 定时 + 发版前手工快照） | **PASS**：`main` `30/30` 项 + `fscc` `10/10` 项全通过；0 SQL 错误；`goose_db_version == 97`；13 schema / 202 表；种子与业务行数核验通过 | 容器 `0` / 网络 `0` / 卷 `0` |
| **Drill 2：PG 流复制备库与受控提升** | `scripts/ops/ha/pg-docker-drill.sh`（`pg-standby.sh`） | PG 18.7 + `pgvector 0.8.7` 隔离主备（`max_connections=300`） | 全链路演练 **`177.98s`**（含建主、`pg_basebackup`、`pg_verifybackup`、备库追平、4 项防护负测、停主与 `pg_promote`） | 受控切换 **`0 B`**（`received_not_replayed_bytes=0`，`last_reported_primary_minus_replay_bytes=0`，精确追平 `0/30408E0`） | **PASS**：流复制 `streaming`、备库只读拒写、缺凭证/旧主存活/超前 LSN 3 类误提升拦截均生效、停主后提升成功且新主向量写入读回 `count=2` | 容器 `0` / 网络 `0` / 卷 `0` |
| **Drill 3：Redis Sentinel 自动切换** | `scripts/ops/ha/redis-ha.py drill` | Redis 8.x 1 主 2 从 + 3 Sentinel（`down-after-milliseconds=5000`，`quorum=2`，最小权限发现账号 `gak-discovery`） | `--failure process`：切换+校验 **`71.6s`**（总 `98.98s`）；`--failure host`（主节点+同机 Sentinel 同停）：切换+校验 **`8.7s`**（总 `36.18s`） | 异步复制（`min-replicas-to-write 1`，演练内 `WAIT 2 5000` 确认 2 副本同步，演练键零丢失） | **PASS**：两种故障均自动选主（`quorum=3` / `quorum=2`），`old_value=ok`、`new_write=ok`、`replica_read=ok`、`discovery_admin_denied=yes` | 容器 `0` / 网络 `0` / 卷 `0` |
| **Drill 4：PG 时间点恢复（PITR）** | `scripts/ops/pitr/docker-drill.sh`（`drill.sh` / `pitr.sh`） | PG 18.7 + `pgvector 0.8.7` + 有界复制槽（`max_slot_wal_keep_size=256MB`）+ 同步 WAL 归档 | 全链路演练 **`88.09s`**（含基线备份、WAL 封段、导出/导入、目标时间恢复与 4 项安全防护核验） | 精确至已封段 WAL 内的微秒级 UTC 提交边界（本次恢复点 `2026-12-16T07:30:52.258864Z`） | **PASS**：源库 `before,after` → 恢复库仅含 `before`（剔除误操作后提交），`vector` 完整，恢复态 `paused` + 只读 + `max_connections=300`，未来不可达时间点/活跃槽删槽/覆盖写拦截均通过 | 容器 `0` / 网络 `0` / 卷 `0` |

---

## 3. 各演练执行明细与实测证据

### 3.1 Drill 1 — 全量备份恢复演练（`restore-drill.sh`）

**执行命令**：
```bash
SKIP_JOBBEAT=1 DRILL_REQUIRE_FSCC=1 DRILL_MIN_MIGRATION=97 \
  bash /opt/go-admin-kit/src/scripts/ops/restore-drill.sh \
  --backup-dir /var/backups/pgsql --stamp pre-v2.3.0-20261216-1354
```

**官方脚本实测输出**（`exit_code=0`，`elapsed_seconds=93.90`）：
```text
[restore-drill] generation=pre-v2.3.0-20261216-1354 archives=main,fscc
[restore-drill] main scratch label gak.restore-drill=fd0f08842abf7ff622054450410b88c6
[restore-drill] main restored, checks=30, scratch removed
[restore-drill] fscc scratch label gak.restore-drill=c632836ce16135733f5668e574f84069
[restore-drill] fscc restored, checks=10, scratch removed
[restore-drill] verified
```

**归档体积与隔离只读复核明细**（同样在 `--network=none --read-only --tmpfs` 临时容器内核对并即时销毁）：

| 目标库 | 归档文件 | 压缩体积 | 解压 SQL 体积 | 引擎 / 扩展 | 容器就绪 / SQL 恢复耗时 | Schema 与表结构统计 |
| --- | --- | ---: | ---: | --- | --- | --- |
| 主库 (`go_admin_kit`) | `main-pre-v2.3.0-20261216-1354.sql.gz` | `16,771,075 B` (`16.00 MiB`) | `50,835,909 B` (`48.48 MiB`) | PostgreSQL `18.7` + `vector 0.8.7` | `12.64–17.10s` / `26.46–30.03s` | **13 个用户 Schema / 202 张表**：`public=59, ai_svc=45, cc_svc=23, crm_svc=13, im_svc=11, mp_svc=10, bpm_svc=8, monitor_svc=8, ticket_svc=7, vis_svc=7, audit_svc=6, pay_svc=5, notify_svc=0` |
| 呼叫中心库 (`fs_cc`) | `fscc-pre-v2.3.0-20261216-1354.sql.gz` | `13,846 B` (`13.52 KiB`) | `58,801 B` (`57.42 KiB`) | PostgreSQL `16.15` | `16.02s` / `7.50s` | **1 个用户 Schema / 10 张表**：`public=10` |

**关键表行数与迁移版本核对**：
- **Goose 迁移版本**：`max(version_id) = 97`，`applied_count = 97`（与 `v2.3.0` 预期版本 `97` 严格一致）。
- **主库核心表行数**：`public.tenants=1`、`public.users=19`、`public.roles=3`、`public.permissions=141`、`public.menus=91`、`public.goose_db_version=97`、`public.notify_messages=1586`、`ai_svc.ai_models=3`、`bpm_svc.bpm_process_instance=5`、`cc_svc.cc_calls=135`、`im_svc.im_conversations=17`、`ticket_svc.ticket_tickets=4`、`audit_svc.security_events=0`、`monitor_svc.scheduled_jobs=0`。
- **FSCC 核心表行数**：`public.cc_calls=146`、`public.cc_extensions=7`、`public.cc_gateways=0`（三张表主键及关键列 `call_id`/`ext`/`name` 均校验通过）。
- **SQL 错误数**：`0`（`ON_ERROR_STOP=on` 且独立扫描 `stderr` 确认无掩盖错误）。

---

### 3.2 Drill 2 — PG18/pgvector 物理流复制与受控提升（`pg-docker-drill.sh`）

**执行命令**：
```bash
PGHA_DRILL_WAIT_SECONDS=480 bash /opt/go-admin-kit/src/scripts/ops/ha/pg-docker-drill.sh
```

**关键实测输出**（`exit_code=0`，`elapsed_seconds=177.98`）：
```text
backup successfully verified
Verified PG18 standby is ready to start; upstream max_connections=300.
in_recovery                              | t
transaction_read_only                    | on
max_connections                          | 300
system_id                                | 7719799453577953329
receiver                                 | streaming
last_reported_primary_lsn                | 0/30408E0
received_lsn                             | 0/30408E0
replayed_lsn                             | 0/30408E0
received_not_replayed_bytes              | 0
last_reported_primary_minus_replay_bytes | 0
Standby promoted after replay through 0/30408E0 (fence gak-pgha-drill-71b040e2a53d9fc10b-primary). Keep the former primary isolated.
PASS: PG18/pgvector physical replication, protected promotion and post-promotion writes verified in isolated containers
```

**已验证断言**：
1. `pg_basebackup --format=tar --wal-method=stream` + `pg_verifybackup` 清单与 WAL 校验通过，`system_id` 一致，`max_connections=300` 自动承接。
2. 备库流复制状态 `streaming`，主库写入的 `pgvector` 记录 `[3,4]` 零字节延迟重放至备库（`0/30408E0`）。
3. 4 项安全守卫全部生效：备库只读拒写；缺少 fencing 凭证拒升；旧主仍可响应时伪造凭证被 `pg_isready` 否决；要求超前未重放 LSN（`FFFFFFFF/FFFFFFFE`）拒升。
4. 停止旧主并确认隔离后，`pg_promote(true, 60)` 成功将备库提升为可写主库，新写入第二条向量记录 `[0,1]` 后 `SELECT count(*) == 2`。

---

### 3.3 Drill 3 — Redis 8 Sentinel 自动故障切换（`redis-ha.py`）

**执行命令**：
```bash
python3 /opt/go-admin-kit/src/scripts/ops/ha/redis-ha.py drill --failure process
python3 /opt/go-admin-kit/src/scripts/ops/ha/redis-ha.py drill --failure host
```

**实测输出**：
- **模式 A（`--failure process`，仅停止主库 Redis 进程）**：
  - `before quorum=3 synced_replicas=2 discovery_admin_denied=yes`
  - `after quorum=3 old_value=ok new_write=ok replica_read=ok discovery_admin_denied=yes`
  - `stop and verification elapsed 71.6s`（总耗时 `98.98s`；共享宿主高负载下首轮触发了 1 个 60s `failover-timeout` 重试窗口后稳定收敛），`removed isolated Redis lab`
- **模式 B（`--failure host`，同时停止主库 Redis 与同机 Sentinel，模拟整机宕机）**：
  - `before quorum=3 synced_replicas=2 discovery_admin_denied=yes`
  - `after quorum=2 old_value=ok new_write=ok replica_read=ok discovery_admin_denied=yes`
  - `stop and verification elapsed 8.7s`（总耗时 `36.18s`），`removed isolated Redis lab`

**已验证断言**：
1. 故障前 `WAIT 2 5000` 确认测试键同步到 2 个副本；3 个 Sentinel 达成一致且 `gak-discovery` 受限用户执行 `SENTINEL SET` 返回 `NOPERM`。
2. 故障后存活 Sentinel 形成法定人数（3/3 或 2/3）自动选出新主；旧值 `ha-drill=before` 完整保留；新主可写 `ha-recovered=yes` 且剩余副本可读回。

---

### 3.4 Drill 4 — PG18/pgvector 时间点恢复 PITR（`pitr/docker-drill.sh`）

**执行命令**：
```bash
bash /opt/go-admin-kit/src/scripts/ops/pitr/docker-drill.sh
```

**关键实测输出**（`exit_code=0`，`elapsed_seconds=88.09`）：
```text
Registered source 7719800910848552993 (PG18); primary unchanged.
Created dedicated bounded slot gak_pitr_drill.
backup successfully verified
system=7719800910848552993 slot=gak_pitr_drill status=reserved active=t receiver=gak_pitr_receivewal retained=15 MB safe_wal_bytes=268435456 free_mib=157511 sealed_wal=000000010000000000000003 sealed_age_seconds=4 verified_bases=1
Prepared isolated recovery to 2026-12-16T07:30:52.258864Z; start only this directory and verify paused recovery and business rows.
PASS: source=before,after; PITR UTC=2026-12-16T07:30:52.258864Z; restored=before; recovery=paused/read-only, max_connections=300; complete export/import, unreachable-target, live-slot and overwrite guards verified
```

**已验证断言**：
1. 有界物理复制槽 `gak_pitr_drill`（`max_slot_wal_keep_size=256MB`）与 `pg_receivewal --synchronous` 持续封段归档正常（`sealed_wal=000000010000000000000003`）。
2. 自包含导出/导入后的隔离归档成功恢复至 `before` 与 `after` 两次提交之间的 UTC 时刻 `2026-12-16T07:30:52.258864Z`：恢复库仅存在 `before`（误操作后的 `after` 已排除），`pitr_vec` 向量表完整，处于 `paused` + 只读状态（拒写），`max_connections=300`。
3. 4 项防护守卫全通过：拒绝向非空或源目录恢复、拒绝早于基线的时间点、未来不可达目标 `2099-01-01T00:00:00.000000Z` 终止恢复而不开放写入、活跃接收器运行时拒绝删槽；接收器停止后 `slot-drop` 清理干净。

---

## 4. 演练中发现的真实脚本缺陷与修复

在执行 Drill 1 时复现了 1 处真实运维脚本缺陷并已完成修复与回归：

- **问题现象**：执行 `restore-drill.sh --backup-dir /var/backups/pgsql --stamp pre-v2.3.0-20261216-1354` 时，脚本报错 `[restore-drill] FAILED: requested main archive generation is missing or invalid`（exit 1）。
- **根因**：`scripts/ops/pg-backup.sh` 支持通过 `BACKUP_STAMP` 生成带发布标签的发版前全量快照（如 `main-pre-v2.3.0-20261216-1354.sql.gz` / `fscc-pre-v2.3.0-20261216-1354.sql.gz`），但 `scripts/ops/restore-verify.py` 的正则 `STAMP` 仅匹配纯 `YYYYMMDD-HHMM`，拒绝所有带前缀标签的合法归档。
- **修复内容**：
  - [restore-verify.py](../scripts/ops/restore-verify.py)：新增安全标签正则 `TAGGED_STAMP`（仅允许 `[A-Za-z0-9]+(?:[._-][A-Za-z0-9]+)*-YYYYMMDD-HHMM` 且长度 `<= 80`，严格杜绝路径穿越与 `..`），显式传入 `--stamp`/`BACKUP_STAMP` 时支持发布快照及对应 FSCC 配对；同时**保持默认不传 `--stamp` 时优先选择最新定时备份 `YYYYMMDD-HHMM`**，避免词法序更大的 `pre-v*` 遮蔽日常定时备份。
  - [restore-drill.md](../scripts/ops/restore-drill.md)：补充带前缀标签快照的 `--stamp` 说明。
- **验证与同步**：已同步更新至 `deploy-host.example:/opt/go-admin-kit/src/scripts/ops/`；离线单元测试 `scripts/tests/test_restore_drill.py`（11/11）+ 边界/穿越负测全部通过；`deploy-host.example` 实机复跑 Drill 1 一次通过（93.90s）。

---

## 5. 演练后清理与生产健康核验（`deploy-host.example`）

### 5.1 演练残留资源检查（全部为 0）

| Label / 名称过滤 | 残留容器数 | 残留网络数 | 残留卷数 |
| --- | ---: | ---: | ---: |
| `label=gak.restore-drill` | `0` | `0` | `0` |
| `label=io.gak.pg-ha-drill` | `0` | `0` | `0` |
| `label=gak.ha.drill` | `0` | `0` | `0` |
| `label=io.gak.pg-pitr-drill` | `0` | `0` | `0` |
| 名称正则 `gak-(restore\|pgha\|redis\|pitr)` | `0` | `0` | `0` |

### 5.2 生产服务与接口健康确认

- **Swarm 业务栈（8/8 满副本，演练全程零重启）**：
  - `gak-core_allinone-core`: `2/2`
  - `gak_ai-service`: `2/2`
  - `gak_frontend`: `2/2` (`*:13100->80/tcp`)
  - `gak_bpm-service` / `gak_cc-service` / `gak_im-service` / `gak_notify-service` / `gak_ticket-service`: 均 `1/1`
- **基础设施容器（18/18 运行健康，零变更）**：`go-admin-kit-postgres` (`Up 6 days (healthy)`)、`go-admin-kit-redis` (`Up 2 weeks (healthy)`)、`fscc-postgres` (`Up 5 days (healthy)`)、`go-admin-kit-nats` (`Up 6 days (healthy)`)、`go-admin-kit-minio` (`Up 12 days (healthy)`)、`go-admin-kit-gateway` (`Up About an hour (healthy)`) 及监控栈全部正常。
- **在线探针实测**：
  - `GET http://deploy-host.example:18100/api/v1/health/ready` → **`HTTP 200`**（`18.3 ms`，`status=ok`，`database.ping_latency_ms=1.67ms`，`redis.ping_latency_ms=8.27ms`，`go1.27.5`）
  - `GET http://deploy-host.example:13100/` → **`HTTP 200`**（`17.4 ms`，`2,538 B`）
