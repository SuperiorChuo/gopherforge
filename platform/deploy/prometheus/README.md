# Prometheus 采集配置

| 部署方式 | 在 microservices/.env 设置的 PROMETHEUS_CONFIG_FILE |
|---|---|
| 默认 Compose | `../platform/deploy/prometheus/prometheus.yml` |
| 全部业务服务独立的 Swarm | `../platform/deploy/prometheus/prometheus.swarm.yml` |
| 合并核心服务的 Swarm，已接入 FreeSWITCH | `../platform/deploy/prometheus/prometheus.allinone-fscc.yml` |

## 合并核心服务与 FreeSWITCH

这个组合要求 `gak-core_allinone-core` 与 `gak_ai-service` 各两个副本，其他五个业务服务各一个副本。监控包含 19 个业务目标、4 个基础设施目标与一个呼叫控制目标。调整副本下限时同步更新 `rules/profiles/allinone-fscc.yml` 和对应测试。

1. 确保已有可挂接的 `go-admin-kit-net` 网络。在 `freeswitch-cc/` 中用 `docker compose -p go-freeswitch-cc -f docker-compose.yml -f docker-compose.gak.yml up -d --no-deps control-api` 将控制服务同时接入两个网络。保持既有项目名和媒体进程不变。先发布支持传递通话 UUID 的控制服务，确认 ESL 正常后再发布新版 cc-service。
2. 在本目录用 `promtool test rules alerts.test.yml allinone-fscc.test.yml` 验证告警。额外的副本、ESL 指标缺失规则仅由上表第三个配置加载。
3. 设置对应配置路径后，在 `microservices/` 执行 `docker compose -p go-admin-kit --profile monitoring up -d --no-deps prometheus`。已有数据卷继续使用。改回原配置并重新创建该容器即可撤销。
4. 等待目标刷新，确认 `fscc_esl_up == 1`，比较 `gak:ready_replicas` 与 `gak:required_replicas`。配置切换后旧采集样本可能在查询回看窗口中短暂保留。业务服务的每个副本应有独立的实例地址。

## 排查负载

在使用 systemd 和 cgroup v2 的单机 Swarm 主机上执行 `python3 scripts/diagnose-load.py --seconds 120`。该命令只读采样，100% 对应一个逻辑核。对照容器和系统单元的 CPU 用量、定时任务以及每个目标最近 15 分钟 HTTP P95。两秒采样间隔可能漏掉短任务，不能用负载均值给单个容器归因。Prometheus 还提供 `gak:cpu_wait_ratio:5m` 和 `gak:http_p95_seconds:5m`。没有请求的目标没有可用的延迟分位数。
