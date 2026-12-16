#!/usr/bin/env bash
# PG 每日全量备份：主库(go-admin-kit-postgres) + 呼叫中心库(fscc-postgres)。
# 部署在 109 的 root crontab（安装：scripts/ops/install-ops-cron.sh）。
# 产物：/var/backups/pgsql/<库>-YYYYmmdd-HHMM.sql.gz，保留 RETAIN_DAYS 天。
set -euo pipefail
umask 077

BACKUP_DIR=${BACKUP_DIR:-/var/backups/pgsql}
RETAIN_DAYS=${RETAIN_DAYS:-7}
MIN_UNCOMPRESSED_BYTES=${MIN_UNCOMPRESSED_BYTES:-64}
STAMP=${BACKUP_STAMP:-$(date +%Y%m%d-%H%M)}
mkdir -p "$BACKUP_DIR"

dump() { # dump <容器名> <标签> [required|optional]
  local ctr=$1 tag=$2 mode=${3:-optional} out running_ctrs
  out="$BACKUP_DIR/${tag}-${STAMP}.sql.gz"

  if ! running_ctrs=$(docker ps --format '{{.Names}}'); then
    echo "[pg-backup] docker ps 失败，无法检查容器 $ctr" >&2
    return 1
  fi
  if ! printf '%s\n' "$running_ctrs" | grep -qx "$ctr"; then
    if [ "$mode" = "required" ]; then
      echo "[pg-backup] 必需容器 $ctr 未运行，备份失败" >&2
      return 1
    fi
    echo "[pg-backup] 跳过 $ctr（容器未运行）" >&2
    return 0
  fi

  # 容器内 env 自带 POSTGRES_USER/POSTGRES_DB；pg_dumpall 连全局对象一起备。
  # 显式保存并检查 PIPESTATUS，避免管道上游失败时 gzip 仍写出 20B 空头而漏报。
  local had_errexit=0
  case "$-" in *e*) had_errexit=1 ;; esac
  set +e
  docker exec "$ctr" sh -c 'pg_dumpall -U "$POSTGRES_USER"' | gzip > "$out.tmp"
  local pipe_rcs=("${PIPESTATUS[@]}")
  if [ "$had_errexit" -eq 1 ]; then
    set -e
  fi

  local dump_rc=${pipe_rcs[0]:-1}
  local gzip_rc=${pipe_rcs[1]:-1}
  if [ "$dump_rc" -ne 0 ] || [ "$gzip_rc" -ne 0 ]; then
    echo "[pg-backup] $ctr 导出失败（pg_dumpall=$dump_rc, gzip=$gzip_rc）" >&2
    rm -f "$out.tmp"
    return 1
  fi

  # 校验非空且 gzip 归档完整
  if [ ! -s "$out.tmp" ] || ! gzip -t "$out.tmp" 2>/dev/null; then
    echo "[pg-backup] $ctr 产物为空或 gzip 完整性校验失败" >&2
    rm -f "$out.tmp"
    return 1
  fi

  # 校验解压后体积非空/非空壳（使用 wc -c 读完全流，避免 head 触发 SIGPIPE）
  local uncompressed_bytes
  if ! uncompressed_bytes=$(gzip -dc "$out.tmp" | wc -c | tr -d '[:space:]'); then
    echo "[pg-backup] $ctr 解压校验失败" >&2
    rm -f "$out.tmp"
    return 1
  fi
  if [ -z "$uncompressed_bytes" ] || [ "$uncompressed_bytes" -lt "$MIN_UNCOMPRESSED_BYTES" ]; then
    echo "[pg-backup] $ctr 解压后体积过小（${uncompressed_bytes:-0}B < ${MIN_UNCOMPRESSED_BYTES}B），视为损坏" >&2
    rm -f "$out.tmp"
    return 1
  fi

  if ! mv "$out.tmp" "$out"; then
    echo "[pg-backup] $ctr 原子落盘失败: $out" >&2
    rm -f "$out.tmp"
    return 1
  fi
  echo "[pg-backup] $ctr -> $out ($(du -h "$out" | cut -f1), uncompressed=${uncompressed_bytes}B)"
  return 0
}

rc=0
main_rc=0
fscc_rc=0

set +e
dump go-admin-kit-postgres main required
main_rc=$?
dump fscc-postgres fscc optional
fscc_rc=$?
set -e

if [ "$main_rc" -ne 0 ] || [ "$fscc_rc" -ne 0 ]; then
  rc=1
fi

# 仅在本次备份全部成功时清理过期备份，避免失败时误删历史健康归档
if [ "$rc" -eq 0 ]; then
  find "$BACKUP_DIR" -name '*.sql.gz' -mtime +"$RETAIN_DAYS" -delete
else
  echo "[pg-backup] 本次备份存在失败，跳过过期备份清理以保留历史归档" >&2
fi

# 离机同步（可选）：OFFSITE_RSYNC_TARGET 形如 user@host:/path，配了才同步。
# 备份与主机同盘是单点——有第二台机器/NAS 时务必配置。
if [ -n "${OFFSITE_RSYNC_TARGET:-}" ]; then
  if [ "$rc" -ne 0 ]; then
    echo "[pg-backup] 本次备份存在失败，跳过离机同步" >&2
  elif rsync -az --exclude='*.tmp' "$BACKUP_DIR/" "$OFFSITE_RSYNC_TARGET/"; then
    echo "[pg-backup] 离机同步完成"
  else
    echo "[pg-backup] 离机同步失败（本地备份不受影响）" >&2
    rc=1
  fi
else
  echo "[pg-backup] 提示：未开启主动推送，拉取式离机备份请检查接收端日志"
fi

# 任务中心心跳（每日一跑=86400s；失败也上报，任务页标红可见）
if [ "${SKIP_JOBBEAT:-0}" != "1" ] && [ -f "$(dirname "$0")/jobbeat.sh" ]; then
  source "$(dirname "$0")/jobbeat.sh"
  if [ "$rc" -eq 0 ]; then
    report_beat ops.pg_backup "PG 每日全量备份（main+fscc）" 86400 ok
  else
    report_beat ops.pg_backup "PG 每日全量备份（main+fscc）" 86400 error "备份失败、校验未通过或容器缺失，见 cron 日志"
  fi
fi

exit "$rc"
