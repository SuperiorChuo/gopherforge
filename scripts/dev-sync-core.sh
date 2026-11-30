#!/usr/bin/env bash
# Versioned sync/transaction core. Configure REMOTE and REMOTE_DIR directly.
# REMOTE=host REMOTE_DIR=/path bash scripts/dev-sync-core.sh once [-- command args...]
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
: "${REMOTE:?请设置 REMOTE（SSH 目标）}"
: "${REMOTE_DIR:?请设置 REMOTE_DIR（远端源码目录）}"
source "$ROOT/scripts/deploy-lock.sh"

if [ $# -eq 0 ]; then
  # Only one watcher per source tree. It releases the sync lock between rounds,
  # so a foreground once/fast deployment can run while the watcher is idle.
  gak_require_lock daemon "$@"
  echo "[dev-sync] 监听模式（每 ${INTERVAL:-2}s），Ctrl+C 退出"
  failures=0
  while true; do
    if GAK_SYNC_CONTINUOUS=1 bash "$0" once; then
      failures=0
    else
      failures=$((failures + 1))
      echo "[dev-sync] 本轮未完成，稍后重试（连续失败 ${failures} 次）" >&2
    fi
    if [ "$failures" -ge 5 ]; then sleep 30; else sleep "${INTERVAL:-2}"; fi
  done
fi
[ "$1" = once ] || { echo "用法：$0 [once [-- command args...]]" >&2; exit 2; }
# Acquire before changing BUILD_INFO or reading artifacts for transmission.
gak_require_lock local "$@"
shift
if [ $# -gt 0 ]; then
  [ "$1" = -- ] || { echo "远端命令前需要 --" >&2; exit 2; }
  shift
  [ $# -gt 0 ] || { echo "-- 后需要远端命令" >&2; exit 2; }
fi

sha="$(git -C "$ROOT" rev-parse --short=12 HEAD)"
dirty="$(git -C "$ROOT" status --porcelain | wc -l | tr -d ' ')"
if [ "$dirty" != 0 ] && [ "${GAK_SYNC_CONTINUOUS:-0}" != 1 ]; then
  echo "[dev-sync] 提醒：将同步当前工作区，包含 ${dirty} 个未提交文件。"
fi
if [ "${SKIP_BUILD_INFO:-0}" != 1 ]; then
  unchanged=0
  if [ "${GAK_SYNC_CONTINUOUS:-0}" = 1 ] && python3 - "$ROOT/BUILD_INFO.json" "$sha" "$dirty" <<'PY'
import json, sys
try:
    with open(sys.argv[1]) as stream:
        info = json.load(stream)
    sys.exit(0 if info.get('sha') == sys.argv[2] and info.get('dirty') == int(sys.argv[3]) else 1)
except (OSError, ValueError, AttributeError):
    sys.exit(1)
PY
  then unchanged=1; fi
  [ "$unchanged" = 1 ] || bash "$ROOT/scripts/build-info.sh" -q
fi

echo "[dev-sync] $ROOT -> $REMOTE:$REMOTE_DIR"
python3 "$ROOT/scripts/deploy-lock.py" sync "$ROOT" "$REMOTE" "$REMOTE_DIR" "$@"
echo "[dev-sync] 同步及请求的远端操作已完成 $(date '+%H:%M:%S')"
