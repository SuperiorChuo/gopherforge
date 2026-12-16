# 单机监控资源治理

在 Linux Docker 宿主上使用 Python 3.10 或更高版本运行。只读采样要求 cgroup v2，按服务汇总 CPU、受限次数、工作集和 Swap。100% CPU 表示一个逻辑核。统计覆盖采样开始时存在且能匹配 cgroup 的容器，主机进程、短时任务和存储等待需要另外分析。不能仅根据整机负载或 Swap 已用量推断业务瓶颈。

```sh
python3 scripts/ops/resource-report.py --samples 45 --interval 2
python3 scripts/ops/monitor-quota.py
```

默认只预览。目标为 Promtail 0.25 核、Grafana 1 核、OTel Collector 0.5 核、Jaeger 0.5 核和 node-exporter 0.25 核。将节点采集器从 0.10 提高到 0.25 是为了给短时采集留出余量。其他四项限制并发峰值。业务服务和存储容器不在范围内。先确认监控采集正常及目标项目一致，避开并发部署，在私有目录中记录原状态。

```sh
umask 077
python3 scripts/ops/monitor-quota.py --apply /private/path/limits-before.json
python3 scripts/ops/resource-report.py --samples 45 --interval 2
```

检查采集目标、应用入口与资源受限情况。若采集恶化，在同一批容器上执行 `python3 scripts/ops/monitor-quota.py --undo /private/path/limits-before.json`。工具核对容器 ID、启动时间、Compose 项目、服务名和当前配额，遇到变化停止。更新失败会尝试恢复已变更项。原本没有上限的容器通过 CFS quota -1 恢复。重建后的容器应使用对应版本的 Compose 设置。参考 [Docker 容器在线资源调整](https://docs.docker.com/reference/cli/docker/container/update/)。
