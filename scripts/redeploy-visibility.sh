#!/usr/bin/env bash
# 同步、Swarm 滚动及 visibility readiness 检查共用一份远端事务锁。
# 用法：scripts/redeploy-visibility.sh [service...]；默认 visibility-service frontend。
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
ON_SERVER=0
if [ "${1:-}" = --on-server ]; then ON_SERVER=1; shift; fi
REMOTE="${REMOTE:-deploy-user@deploy-host.example}"
SSH_KEY="${SSH_KEY:-$HOME/.ssh/id_ed25519}"
REMOTE_SRC="${REMOTE_SRC:-${REMOTE_DIR:-/opt/go-admin-kit/src}}"
SERVICES=("$@")
[ ${#SERVICES[@]} -gt 0 ] || SERVICES=(visibility-service frontend)
if [ "$ON_SERVER" = 0 ]; then
  REMOTE="$REMOTE" REMOTE_DIR="$REMOTE_SRC" SSH_KEY="$SSH_KEY" \
    bash "$ROOT/scripts/dev-sync-core.sh" once -- \
    bash "$REMOTE_SRC/scripts/redeploy-visibility.sh" --on-server "${SERVICES[@]}"
  exit 0
fi
source "$ROOT/scripts/deploy-lock.sh"
gak_require_lock remote --on-server "$@"
MS="$ROOT/microservices" bash "$ROOT/scripts/swarm-redeploy.sh" "${SERVICES[@]}"
for i in $(seq 1 30); do
  if curl -fsS --max-time 3 "http://127.0.0.1:18100/api/v1/visibility/health/ready" >/dev/null 2>&1; then
    echo "[redeploy-vis] ready"
    exit 0
  fi
  sleep 2
done
echo "[redeploy-vis] 健康检查超时" >&2
exit 1
