#!/usr/bin/env bash
# 本地一键部署：同步 → 远程构建 → 滚动更新 → 验证，全程共用远端事务锁。
# 用法：scripts/deploy.sh [--no-verify] [frontend|auth|identity-service|gateway ...]
# 无服务参数时全量更新。应用走 Swarm；gateway/prometheus/grafana 走 Compose。
# 环境变量：REMOTE / SSH_KEY / REMOTE_SRC / GATEWAY_URL。
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
ON_SERVER=0
if [ "${1:-}" = --on-server ]; then ON_SERVER=1; shift; fi
REMOTE="${REMOTE:-deploy@deploy-host.example}"
SSH_KEY="${SSH_KEY:-$HOME/.ssh/id_ed25519}"
REMOTE_SRC="${REMOTE_SRC:-${REMOTE_DIR:-/opt/go-admin-kit/src}}"
GATEWAY_URL="${GATEWAY_URL:-http://127.0.0.1:18100}"
COMPOSE_SVCS=" gateway prometheus grafana "
VERIFY=1
REPAIR_GATEWAY=0
ARGS=()
for a in "$@"; do
  case "$a" in
    --no-verify) VERIFY=0 ;;
    --repair-gateway) REPAIR_GATEWAY=1 ;;
    -h|--help) printf '%s\n' '用法：scripts/deploy.sh [--no-verify|--repair-gateway] [service...]'; exit 0 ;;
    *)
      [[ "$a" =~ ^[a-z][a-z0-9-]*$ ]] || { echo "[deploy] 无效服务名：$a" >&2; exit 2; }
      ARGS+=("$a") ;;
  esac
done

if [ "$REPAIR_GATEWAY" = 1 ] && [ "$VERIFY" = 0 ]; then
  echo '[deploy] --repair-gateway 需要发布后的入口验证，请移除 --no-verify' >&2
  exit 2
fi
export GAK_GATEWAY_REPAIR="$REPAIR_GATEWAY"
if [ "$ON_SERVER" = 0 ]; then
  echo "[deploy] 同步、部署和验证 → $REMOTE:$REMOTE_SRC"
  REMOTE="$REMOTE" REMOTE_DIR="$REMOTE_SRC" SSH_KEY="$SSH_KEY" \
    bash "$ROOT/scripts/dev-sync-core.sh" once -- \
    env "GATEWAY_URL=$GATEWAY_URL" bash "$REMOTE_SRC/scripts/deploy.sh" --on-server "$@"
  echo "[deploy] 完成。"
  exit 0
fi

source "$ROOT/scripts/deploy-lock.sh"
gak_require_lock remote --on-server "$@"
SWARM_SVCS=()
COMPOSE_TARGETS=()
for raw in "${ARGS[@]:-}"; do
  [ -n "$raw" ] || continue
  case "$raw" in
    frontend|gateway|prometheus|grafana|*-service) svc="$raw" ;;
    *) svc="${raw}-service" ;;
  esac
  if [[ "$COMPOSE_SVCS" == *" $svc "* ]]; then
    COMPOSE_TARGETS+=("$svc")
  else
    SWARM_SVCS+=("$svc")
  fi
done
probe_gateway() {
  python3 "$ROOT/scripts/ops/ha/swarm-ha.py" probe --gateway-url "$GATEWAY_URL" \
    --attempts "${GAK_GATEWAY_PROBE_ATTEMPTS:-8}" "$@"
}
if [ "$VERIFY" = 1 ] && [[ " ${COMPOSE_TARGETS[*]:-} " == *" gateway "* ]]; then
  prior_gateway=$(docker container ls -a --filter 'name=^/go-admin-kit-gateway$' --format '{{.Names}}')
  if [ "$prior_gateway" = go-admin-kit-gateway ]; then
    if ! probe_gateway oauth; then
      if [ "$REPAIR_GATEWAY" != 1 ]; then
        echo '[deploy] 已有网关入口异常，停止更新。修复该故障时请显式加 --repair-gateway。' >&2
        exit 1
      fi
      echo '[deploy] 正在修复已有网关，更新后将重新验证入口。' >&2
    fi
  fi
fi
if [ ${#ARGS[@]} -eq 0 ]; then
  MS="$ROOT/microservices" bash "$ROOT/scripts/swarm-redeploy.sh"
elif [ ${#SWARM_SVCS[@]} -gt 0 ]; then
  MS="$ROOT/microservices" bash "$ROOT/scripts/swarm-redeploy.sh" "${SWARM_SVCS[@]}"
fi
if [ ${#COMPOSE_TARGETS[@]} -gt 0 ]; then
  install -d -m 0700 -o 10001 -g 10001 /opt/go-admin-kit/certs \
    /opt/go-admin-kit/certs/edge /opt/go-admin-kit/certs/traefik-dynamic
  (cd "$ROOT/microservices" && EDGE_CERT_HOST_DIR=/opt/go-admin-kit/certs \
    COMPOSE_PROJECT_NAME=go-admin-kit docker compose --profile compose-fallback up -d --build "${COMPOSE_TARGETS[@]}")
fi
if [ "$VERIFY" = 1 ]; then
  NOT_READY=$(docker stack services gak --format '{{.Name}} {{.Replicas}}' \
    | awk '{split($2,a,"/"); if($2 !~ /^[0-9]+\/[0-9]+$/ || a[1]!=a[2]) print $0}')
  if [ -n "$NOT_READY" ]; then
    printf '[deploy] 服务副本未就绪：\n%s\n' "$NOT_READY" >&2
    exit 1
  fi
  probe_gateway oauth
  echo "[deploy] 副本与网关验证通过。"
else
  echo "[deploy] 按 --no-verify 跳过额外验证。"
fi
