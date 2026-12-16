# 上传文件、MinIO 和 JetStream 的加密备份

服务端从正在运行的核心、IM 容器确认本机上传卷。仅支持每个服务的运行副本都挂载同一 Docker 卷。核心必须写本地上传，IM 可用本地或本机 MinIO。脚本通过本机 S3 接口列出全部桶和当前对象，流式下载并计算 SHA-256。只支持专用的非版本化桶。通过 NATS CLI 备份默认账户的文件流和消费者，前后核对序号和消费组。各来源分别校验，彼此及与数据库之间没有跨系统事务。若需一致时间点，先暂停写入，完成同一批导出再恢复流量。

**备份范围**包括上传文件内容与路径、MinIO 的桶名、区域、对象内容、用户元数据和常用内容头、JetStream 快照与消费者。文件属主、扩展属性、桶策略、标签、IAM、证书、密钥及外部存储配置需另行保护。版本化桶、缺少卷、文件变化、特殊文件或缺失的流快照都会终止本次归档。若源流已设过期时间，延迟恢复时可能有消息过期，须核对差异。

## 配置服务端

在本地仓库根目录构建针对 Linux amd64 的独立助手。只使用现有服务模块依赖。从受信渠道分发脚本和二进制并核对 SHA-256，避免将二进制提交到仓库。

```sh
out=$(mktemp -d)
(cd microservices/services && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath \
  -ldflags='-s -w' -o "$out/minio-transfer" ../../scripts/ops/assets/minio.go)
cp scripts/ops/assets/assets.py "$out/"
(cd "$out" && shasum -a 256 minio-transfer assets.py)
```

仅在确认的 Docker 宿主执行。安装到独立的 `/opt/go-admin-kit/ops/assets/`，目录和两个文件由 root 持有，模式 0700。MinIO 必须只映射到 `127.0.0.1:9000`，由专用容器提供凭据。NATS 快照客户端共享 NATS 的网络命名空间。事先验证并缓存 `natsio/nats-box:latest` 和 `alpine:3.24`，脚本只使用已存在的本地镜像 ID，禁止拉取。要求 Linux、Python 3.10+ 和可用 Docker Unix socket。

服务端临时工作目录位于助手同级，使用 0700，退出自动清理。断电后检查是否遗留 `.snapshot-*` 和带 `gak.assets.job` 标签的容器，确认归属后按本次任务清理。脚本要求宿主工作盘至少 6 GiB 可用，归档成员合计不超过 2 GiB，MinIO 对象合计不超过 1 GiB。演练容器的两块独立内存盘各为 256 MiB，超过容量前需调整限额并重做演练。

## 安装 Mac 拉取任务

先安装已有的数据库拉取任务，妥善保管独立的离线 age 私钥副本。新任务复用现有的 age 工具和私钥，只通过严格校验主机密钥的 SSH 拉取。私钥留在 Mac，Mac 磁盘仅保存密文和运行记录。首次安装先验证一次完整拉取，后续检查在用户登录时、每天本地时间 04:45 和每 6 小时触发。最新归档距今不足 20 小时则验证已有密文。Mac 离线期间不会在源端补建历史快照。

```sh
bash scripts/ops/assets/install-macos.sh user@host
launchctl print "gui/$(id -u)/com.gak.asset-pull"
root="$HOME/Library/Application Support/GoAdminKit/asset-pull"
/usr/bin/python3 -B "$root/pull.py" user@host --drill
```

`--drill` 先完整解密最新归档、验证压缩流与 SHA-256，通过后从同一文件描述符再次解密，流式送回已验证主机。远端核对文件清单，启动无网络、无宿主端口的新 MinIO 和 NATS，恢复后重新下载对象验证摘要，核对流数、消息数、首末序号和消费组。唯一的序号等价情况为从未写入的空流在重建后首序号从 0 变为 1。演练不会写入生产桶或生产消息队列。需要实际恢复时，先选定已验证的归档，在专门的空环境还原并复核后再单独切流。

查看 `$root/pull.log`、退出码和 `$root/archives` 中最新密文的时间。目标磁盘空间不足时会拒绝新增，历史归档不随源端自动清理。暂停任务可执行 `launchctl bootout "gui/$(id -u)/com.gak.asset-pull"`，保留现有归档和私钥。
