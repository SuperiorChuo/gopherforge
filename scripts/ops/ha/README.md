# 异机部署工具与隔离故障演练

默认拓扑仍然是一台主机上的 Compose 基础设施和两个 Swarm 应用栈。单机可以演练进程故障、验证配置和检查拦截条件。只有在独立宿主上完成实际断机、重连、恢复和数据核对后，才能给出跨机恢复时间与数据损失范围。

| 目标 | 入口 | 切换前提 |
| --- | --- | --- |
| PostgreSQL 物理备库 | [建库、追平和受控提升](pg-README.md) | 独立空卷、同版本镜像、专用复制账号。停写、隔离原主、核对系统 ID、时间线和 WAL 重放位置后人工提升。 |
| Redis Sentinel | 下文的 `redis-ha.py` | 三台独立 Linux 主机，各有一个数据节点和一个 Sentinel。数据连接、Sentinel 管理、应用发现分别使用不同密码。 |
| Swarm 应用多节点 | [私有仓库、双栈发布与验收](swarm-README.md) | 至少两个有效应用节点、可信镜像摘要、共享存储和节点报告。工具生成并核验发布包，运维显式部署。 |

## 先用临时数据演练

从仓库根目录执行。容器演练需要 Linux Docker 主机预先缓存 `pgvector/pgvector:0.8.7-pg18` 和 `redis:8-alpine`。按顺序运行可减少资源占用。它们创建随机命名的内部网络，使用临时卷或内存盘，不映射宿主端口，不读取项目的生产配置。结束后检查下列命令输出是否仍有演练资源。若机器异常重启，先核实标记值和创建时间，只处理本次运行的资源。

```sh
PGHA_DRILL_WAIT_SECONDS=480 bash scripts/ops/ha/pg-docker-drill.sh
python3 scripts/ops/ha/redis-ha.py drill --failure process
python3 scripts/ops/ha/redis-ha.py drill --failure host
docker ps -a --filter label=io.gak.pg-ha-drill
docker network ls --filter label=io.gak.pg-ha-drill
docker volume ls --filter label=io.gak.pg-ha-drill
docker ps -a --filter label=gak.ha.drill
docker network ls --filter label=gak.ha.drill
```

- PostgreSQL 演练复制一条 pgvector 记录，验证备库只读、重放追平和提升保护，最后在新主写入第二条记录。
- Redis 的 `process` 仅停止初始主进程。`host` 同时停止与旧主配对的 Sentinel，模拟一台机器上的两个进程退出。先要求两个副本读到旧值，再要求所有存活的 Sentinel 一致确认新主、受限发现用户不能修改配置、新主可读写且剩余副本读到新值。计时包含停止容器和复核的开销。实验检测阈值为 5 秒，部署模板为 15 秒。
- 单机执行 `python3 scripts/ops/ha/swarm-ha.py preflight` 应看到 `ready=false` 并返回 1。发布包使用真实 Docker CLI 和 Compose 插件解析，运行 `python3 -B scripts/tests/test_ha_swarm.py -v` 可用离线样本复测。测试中的双节点状态为模拟输入。

本地不启动 Docker 的验证方式如下。Go 用临时环回端口启动 5 个 Redis 进程，二进制路径须指向可执行的 redis-server。另可用同版原生 PostgreSQL 工具运行 `bash scripts/ops/ha/pg-native-test.sh`。

```sh
python3 -B -m unittest scripts.tests.test_ha_redis scripts.tests.test_runtime_roles scripts.tests.test_deploy_reliability
(cd microservices/services && GAK_TEST_REDIS_SERVER="$(command -v redis-server)" \
  go test -race -count=1 -v ./shared/pkg/redis -run TestAuthenticatedSentinelFailover)
```

## 初始化三台新的 Redis 节点

只在预留的新主机上使用。先确认私网地址属于本机，回环和私网的 6379、26379 均空闲。模板使用 Linux host 网络，未启用 TLS。只允许授权节点和应用通过隔离、受保护的内网连接，其他网络应先配置加密通道。各节点都要能直接访问彼此公告的地址。准备持久磁盘、AOF 空间及内存余量，并核对镜像和 Redis 运行用户的 UID/GID。

1. 用秘密管理系统在三台主机提供同一组凭据。每个文件只含一个独立生成的 32–256 字符强密码（如 32 随机字节的十六进制编码），属主为执行渲染的用户，权限 0600。禁止将其置于仓库内。管理员凭据用于 Sentinel 之间的认证。应用只取得数据密码和受限发现账号的密码。
2. 分别执行以下渲染命令。示例首节点为 `10.20.0.11`，其余主机仅把 `--ip` 改成各自地址，`--primary` 都指向首节点。目标目录必须尚不存在。默认容器 UID/GID 为 999:1000，可通过 `--uid`、`--gid` 覆盖。以 root 或相同 UID/GID 运行。

```sh
umask 077
python3 scripts/ops/ha/redis-ha.py render \
  --ip 10.20.0.11 --primary 10.20.0.11 --name gak-primary \
  --password-file /run/keys/redis-data \
  --sentinel-admin-password-file /run/keys/sentinel-admin \
  --sentinel-password-file /run/keys/sentinel-discovery \
  --out /srv/gak-redis
docker compose -p gak-redis-ha -f /srv/gak-redis/compose.json config --quiet
```

3. 渲染只写文件。确认是空白环境后，先在首节点、再在两个副本分别用同一 Compose 参数运行 `up -d`。两个目录均需允许相应进程持久写入，重启保留重写后的配置与数据，避免重新套用最初的主从关系。初始主节点至少要有一个健康副本才接受写入。
4. 在授权的管理连接上核对 `INFO replication`、`SENTINEL CKQUORUM gak-primary` 和 `SENTINEL GET-MASTER-ADDR-BY-NAME gak-primary`。要求主节点有两个在线副本，三个 Sentinel 均可相互发现并指向同一主节点，探针写入可从两个副本读回。按上节的两种故障复测，恢复故障节点后确认其作为副本追平。异步复制仍可能丢失刚确认的写入，详见 [Redis Sentinel 运维说明](https://redis.io/docs/latest/operate/oss_and_stack/management/sentinel/)。

**迁移既有 Redis 时先保留现有数据。** 原 infra 可能已占用回环 6379，不能直接同机启动新模板。空白主节点没有旧库的会话、令牌吊销记录和限流状态。安排停写窗口，保留可恢复备份，按已验证的复制或恢复方案迁入现有数据，核对复制位置、各逻辑库键数量、关键记录和过期时间后再切流。切换后隔离旧写端。已发生新写入时，先核对数据再决定如何回退。此工具不自动迁移既有数据。

## 应用切换

- PostgreSQL 主库提升后，在部署环境统一设置 `GAK_DB_HOST`、`GAK_DB_PORT`、`DB_SSLMODE` 以及必要的证书信任。先确认目标是唯一可写主库，管理员和运行账号可以登录。迁移器和启用 `GAK_RUNTIME_ROLES=1` 的授权脚本需使用同一写入端。后者在外部写入端模式通过 `docker-compose.role-client.yml` 临时运行 psql。另行同步备份、监控和其他独立任务的目标，核验第一份新主备份可恢复。
- Redis 数据密码使用 `REDIS_PASSWORD`。下列非敏感设置示例适用于 Swarm，提前从发现账号的密码文件创建版本化外部 secret。多节点计划中还需设 `"sentinel": true`。若用 Compose 回退模式，将 `docker-compose.sentinel.yml` 与应用配置合并，改用本机私有文件 `REDIS_SENTINEL_PASSWORD_FILE`。应用需能读取该挂载文件。新模板的 `gak-discovery` 只能发现节点和订阅切换事件。兼容现有 requirepass 模式时可省略用户名。

```dotenv
REDIS_SENTINEL_ADDRS=10.20.0.11:26379,10.20.0.12:26379,10.20.0.13:26379
REDIS_SENTINEL_MASTER=gak-primary
REDIS_SENTINEL_USERNAME=gak-discovery
REDIS_SENTINEL_SECRET_NAME=gak-sentinel-discovery-v1
```

- 在同一次受控切换中更新所有使用这些依赖的服务。单机应用发布脚本选中外部依赖后会保留旧数据节点的隔离状态，不会自动启动旧主。已带 `gak.ha.release` 标签的服务需要按多节点手册更新。多节点发布前先独立完成迁移与账号授权。入口网关、NATS、对象存储和监控仍需独立规划，备份继续保留。Swarm 管理节点的容错要求见 [Docker 管理指南](https://docs.docker.com/engine/swarm/admin_guide/)。
