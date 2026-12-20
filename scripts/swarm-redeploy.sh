#!/usr/bin/env bash
# Swarm 服务热更新（部署服务器上执行）：准备依赖 → 构建镜像 → 迁移 → stack 声明同步 → 滚动更新。
# 更新顺序以 docker-stack.yml 为准：常规服务（含 steady-state system-service 2 副本）采用 start-first；
# 仅在 EDGE_CERT_PREVIOUS_KEY_ID 非空的密钥轮换窗口通过 docker-stack.edge-cert-rotation.yml 覆盖为单副本 stop-first。
# gateway 仍由 Compose 常驻，PG/Redis/NATS/MinIO 由独立 infra Compose 栈管理。
# 用法：
#   bash scripts/swarm-redeploy.sh frontend            # 前端热更新（最常用）
#   bash scripts/swarm-redeploy.sh auth-service        # 滚动单个后端
#   bash scripts/swarm-redeploy.sh                     # 全量（构建+迁移+滚动全部）
#   bash scripts/swarm-redeploy.sh --sync-all frontend # 只重建 frontend，但把 .env
#                                                      # 改动同步给栈内所有服务
#   bash scripts/swarm-redeploy.sh --prebuilt auth-service # 快路径：产物取 fast-deploy.sh
#                                                      # 预编译同步来的 .bin/，跳过容器内编译
#
# 局部 vs 全量同步（改过 .env 时要留意）：
#   stack deploy 会按传入的声明同步服务 spec。默认只渲染本次指定的服务，
#   所以部署 A 不会顺带滚动 B、C——这是有意的：以前渲染整个栈，改一次 .env
#   再随便部署任何一个服务，都会把新 env 推给全部 17 个服务并触发全量滚动。
#   反过来，改了 .env 想让所有服务都拿到新值时，必须显式加 --sync-all
#   （不带服务名的全量部署本身就等于 --sync-all）。
#   未加 --sync-all 而 .env 比上次部署新时，脚本会告警提示。
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"

MS="${MS:-/opt/go-admin-kit/src/microservices}"
STACK="${STACK:-gak}"
CORE_STACK="${CORE_STACK:-gak-core}"
APP_PROJECT="${APP_PROJECT:-go-admin-kit}"
INFRA_PROJECT="${INFRA_PROJECT:-go-admin-kit-infra}"
NETWORK="${NETWORK:-go-admin-kit-net}"
NETWORK_SUBNET="${NETWORK_SUBNET:-172.28.0.0/16}"
GATEWAY_PORT="${GATEWAY_PORT:-18100}"
FRONTEND_PORT="${FRONTEND_PORT:-13100}"
CORE_LEGACY_SVCS=(monitor-service auth-service identity-service system-service audit-service file-service)
BIZ_SVCS=(ai-service im-service cc-service ticket-service notify-service bpm-service frontend)
ALL=("${CORE_LEGACY_SVCS[@]}" "${BIZ_SVCS[@]}")
cd "$MS"
# Preserve relative MS overrides when the lock wrapper re-executes this entry.
MS="$(pwd -P)"
export MS

# docker compose 会自动读取 .env 做 stack 插值，但本脚本的前置守卫运行在
# shell 中，不能看到其中的 key id / secret 名。这里只白名单读取非敏感 selector，
# 绝不 source 整份 .env（其中包含密码和密钥），外部显式环境变量仍优先。
EDGE_CERT_SELECTOR_KEYS="IMAGE_PREFIX IMAGE_TAG EDGE_CERT_HOST_DIR EDGE_CERT_CURRENT_KEY_ID EDGE_CERT_ENCRYPTION_SECRET_NAME EDGE_CERT_PREVIOUS_KEY_ID EDGE_CERT_PREVIOUS_ENCRYPTION_SECRET_NAME WEBHOOK_KEY_ID WEBHOOK_ENCRYPTION_SECRET_NAME GAK_DB_HOST GAK_DB_PORT REDIS_SENTINEL_ADDRS REDIS_SENTINEL_MASTER REDIS_SENTINEL_SECRET_NAME REDIS_SENTINEL_USERNAME"
load_edge_cert_selectors() {
  [ -f .env ] || return 0
  local key value ha_keys=""
  while IFS='=' read -r key value || [ -n "$key" ]; do
    # Never let Compose select a remote writer while our guards see local defaults.
    if [[ $key =~ ^[[:space:]]*(export[[:space:]]+)?(GAK_DB_HOST|GAK_DB_PORT|REDIS_SENTINEL_ADDRS|REDIS_SENTINEL_MASTER|REDIS_SENTINEL_SECRET_NAME|REDIS_SENTINEL_USERNAME)[[:space:]]*$ ]]; then
      key=${BASH_REMATCH[2]}
      if [[ " $ha_keys " == *" $key "* ]]; then
        echo "[swarm] .env 中重复的目标配置 $key" >&2
        return 1
      fi
      ha_keys="$ha_keys $key"
      value="${value#"${value%%[![:space:]]*}"}"
      value="${value%"${value##*[![:space:]]}"}"
    fi
    case " $EDGE_CERT_SELECTOR_KEYS " in
      *" $key "*) ;;
      *) continue ;;
    esac
    # 调用方显式 export 的值优先于部署目录 .env。
    declare -p "$key" >/dev/null 2>&1 && continue
    value="${value%$'\r'}"
    case "$value" in
      \"*\") value="${value#\"}"; value="${value%\"}" ;;
      \'*\') value="${value#\'}"; value="${value%\'}" ;;
    esac
    printf -v "$key" '%s' "$value"
    export "$key"
  done < .env
}
load_edge_cert_selectors
EDGE_CERT_HOST_DIR="${EDGE_CERT_HOST_DIR:-/opt/go-admin-kit/certs}"
EDGE_CERT_ENCRYPTION_SECRET_NAME="${EDGE_CERT_ENCRYPTION_SECRET_NAME:-go-admin-kit-edge-cert-encryption-key}"
EDGE_CERT_PREVIOUS_ENCRYPTION_SECRET_NAME="${EDGE_CERT_PREVIOUS_ENCRYPTION_SECRET_NAME:-}"
WEBHOOK_KEY_ID="${WEBHOOK_KEY_ID:-current}"
WEBHOOK_ENCRYPTION_SECRET_NAME="${WEBHOOK_ENCRYPTION_SECRET_NAME:-go-admin-kit-webhook-encryption-key}"
export EDGE_CERT_HOST_DIR EDGE_CERT_ENCRYPTION_SECRET_NAME EDGE_CERT_PREVIOUS_ENCRYPTION_SECRET_NAME WEBHOOK_KEY_ID WEBHOOK_ENCRYPTION_SECRET_NAME

SYNC_ALL="${SYNC_ALL:-0}"
PREBUILT="${PREBUILT:-0}"
ARGS=()
for arg in "$@"; do
  case "$arg" in
    --sync-all) SYNC_ALL=1 ;;
    --prebuilt) PREBUILT=1 ;;
    --repair-gateway) GAK_GATEWAY_REPAIR=1 ;;
    -*)
      echo "[swarm] 未知选项：$arg（仅支持 --sync-all / --prebuilt / --repair-gateway）" >&2
      exit 2
      ;;
    *) ARGS+=("$arg") ;;
  esac
done

EXPLICIT_SVCS=${#ARGS[@]}
SVCS=(${ARGS[@]+"${ARGS[@]}"})
# 不指定服务即全量部署，语义上本就包含"同步所有 spec"
[ "$EXPLICIT_SVCS" -gt 0 ] || { SVCS=("${ALL[@]}"); SYNC_ALL=1; }

contains_service() {
  local wanted="$1"
  [ "$wanted" = allinone-core ] && return 0
  local service
  for service in "${ALL[@]}"; do
    [ "$service" = "$wanted" ] && return 0
  done
  return 1
}

is_legacy_core_service() {
  local wanted="$1"
  local service
  for service in "${CORE_LEGACY_SVCS[@]}"; do
    [ "$service" = "$wanted" ] && return 0
  done
  return 1
}

for service in "${SVCS[@]}"; do
  contains_service "$service" || {
    echo "[swarm] 不支持的服务：$service" >&2
    echo "[swarm] 可用服务：allinone-core ${ALL[*]}" >&2
    exit 2
  }
done

source "$ROOT/scripts/deploy-lock.sh"
gak_require_lock remote "$@"

# A redirected writer must be used by migration AND grants. Never restart the
# original database or direct Redis container as a side effect of a cutover.
SENTINEL_ENABLED=0
REMOTE_PG=0
if [ "${GAK_DB_HOST:-go-admin-kit-postgres}" != go-admin-kit-postgres ] || [ "${GAK_DB_PORT:-5432}" != 5432 ]; then
  port=${GAK_DB_PORT:-5432}
  if ! [[ ${GAK_DB_HOST:-go-admin-kit-postgres} =~ ^[A-Za-z0-9_][A-Za-z0-9_.-]*$ && $port =~ ^[1-9][0-9]{0,4}$ ]] || ((10#$port > 65535)); then
    echo "[swarm] 请指定合法的 PostgreSQL 写入主机和端口" >&2
    exit 2
  fi
  REMOTE_PG=1
fi
if [ -n "${REDIS_SENTINEL_ADDRS:-}${REDIS_SENTINEL_MASTER:-}${REDIS_SENTINEL_SECRET_NAME:-}${REDIS_SENTINEL_USERNAME:-}" ]; then
  : "${REDIS_SENTINEL_ADDRS:?missing Redis Sentinel addresses}"
  : "${REDIS_SENTINEL_MASTER:?missing Redis Sentinel master name}"
  : "${REDIS_SENTINEL_SECRET_NAME:?missing Redis Sentinel secret name}"
  if ! [[ ${REDIS_SENTINEL_USERNAME:-default} =~ ^[A-Za-z0-9_.-]+$ && $REDIS_SENTINEL_MASTER =~ ^[A-Za-z0-9_.-]{1,64}$ && $REDIS_SENTINEL_SECRET_NAME =~ ^[A-Za-z0-9_][A-Za-z0-9_.-]*$ && $REDIS_SENTINEL_ADDRS =~ ^[A-Za-z0-9_.:,-]+$ && $REDIS_SENTINEL_ADDRS != *, ]]; then
    echo "[swarm] Redis Sentinel 配置无效" >&2
    exit 2
  fi
  IFS=',' read -r -a seeds <<< "$REDIS_SENTINEL_ADDRS"
  for seed in "${seeds[@]}"; do
    if ! [[ $seed =~ ^[A-Za-z0-9_][A-Za-z0-9_.-]*:([1-9][0-9]{0,4})$ ]] || ((10#${BASH_REMATCH[1]} > 65535)); then
      echo "[swarm] Redis Sentinel 节点必须为 host:port" >&2
      exit 2
    fi
  done
  docker secret inspect --format '{{.ID}}' "$REDIS_SENTINEL_SECRET_NAME" >/dev/null
  SENTINEL_ENABLED=1
fi

# A successful filtered service listing can be empty on first deployment.
# Daemon/permission/manager errors are failures, never evidence of a new stack.
if BEFORE=$(docker service ls --filter "label=com.docker.stack.namespace=$STACK" --format '{{.Name}}'); then
  :
else
  query_status=$?
  echo "[swarm] 无法读取既有服务，停止部署（exit=${query_status}）" >&2
  exit "$query_status"
fi

BEFORE_CORE=$(docker service ls --filter "label=com.docker.stack.namespace=$CORE_STACK" --format '{{.Name}}')
# A local :latest update would remove digest pins, shared mounts and placement.
HA_SERVICES=$(docker service ls --filter 'label=gak.ha.release' --format '{{.Name}}')
while IFS= read -r name; do
  case "$name" in
    "${STACK}_"*|"${CORE_STACK}_"*)
      echo "[swarm] 已有多节点发布，请按 scripts/ops/ha/swarm-README.md 操作" >&2
      exit 2 ;;
  esac
done <<< "$HA_SERVICES"
ALLINONE_RUNNING=0
if printf '%s\n' "$BEFORE_CORE" | grep -qx "${CORE_STACK}_allinone-core"; then
  ALLINONE_RUNNING=1
fi

# 全量无参部署在双模集群上自动替换为 allinone-core + 业务服务，防止误把已下线的旧 6 个核心服务重新拉起。
if [ "$EXPLICIT_SVCS" -eq 0 ] && [ "$ALLINONE_RUNNING" = 1 ]; then
  SVCS=(allinone-core "${BIZ_SVCS[@]}")
fi

WANT_ALLINONE=0
GAK_SVCS=()
for service in "${SVCS[@]}"; do
  if [ "$service" = allinone-core ]; then
    WANT_ALLINONE=1
  else
    if [ "$ALLINONE_RUNNING" = 1 ] && [ "${ALLOW_LEGACY_CORE_COEXIST:-0}" != 1 ] && is_legacy_core_service "$service"; then
      echo "[swarm] 当前集群运行在 allinone-core 双模模式（${CORE_STACK}_allinone-core 承载 auth/identity/system/audit/file/monitor）。" >&2
      echo "[swarm] 更新核心模块请改用：./scripts/fast-deploy.sh allinone-core（如需回退独立 6 服务，请先设 ALLOW_LEGACY_CORE_COEXIST=1）" >&2
      exit 2
    fi
    GAK_SVCS+=("$service")
  fi
done
ALLINONE_ACTIVE=0
if [ "$ALLINONE_RUNNING" = 1 ] || [ "$WANT_ALLINONE" = 1 ]; then
  ALLINONE_ACTIVE=1
fi

# 源码指纹（dev-sync 生成）：本次构建用的是哪份源码；dirty>0 = 脏树构建（先部署验证后 commit 的常规流程）
python3 - "$MS/../BUILD_INFO.json" <<'PYMETA'
import json, re, sys
with open(sys.argv[1]) as fp:
    if not re.fullmatch('[a-f0-9]{64}', json.load(fp).get('source_sha256', '')):
        sys.exit('[swarm] 构建信息缺少源码摘要，请先运行 dev-sync')
PYMETA
echo "[swarm] 源码指纹 $(cat "$MS/../BUILD_INFO.json")"

ensure_network() {
  if ! docker network inspect "$NETWORK" >/dev/null 2>&1; then
    echo "[swarm] 创建 attachable overlay 网络：$NETWORK"
    docker network create --driver overlay --attachable --subnet "$NETWORK_SUBNET" "$NETWORK" >/dev/null
  fi

  local driver scope attachable
  driver=$(docker network inspect "$NETWORK" --format '{{.Driver}}')
  scope=$(docker network inspect "$NETWORK" --format '{{.Scope}}')
  attachable=$(docker network inspect "$NETWORK" --format '{{.Attachable}}')
  if [ "$driver" != overlay ] || [ "$scope" != swarm ] || [ "$attachable" != true ]; then
    echo "[swarm] 网络 $NETWORK 必须是 attachable overlay（当前 driver=$driver scope=$scope attachable=$attachable）" >&2
    exit 1
  fi
}

ensure_edge_cert_storage() {
  case "$EDGE_CERT_HOST_DIR" in
    /opt/go-admin-kit/*) ;;
    *)
      echo "[swarm] EDGE_CERT_HOST_DIR 必须位于 /opt/go-admin-kit/ 下：$EDGE_CERT_HOST_DIR" >&2
      exit 1
      ;;
  esac
  echo "[swarm] 准备边缘证书持久目录：$EDGE_CERT_HOST_DIR"
  # 0770 + 10001:10001 同时兼容独立 system-service(uid=10001) 与 allinone-core(补充组 gid=10001)。
  install -d -m 0770 -o 10001 -g 10001 \
    "$EDGE_CERT_HOST_DIR" \
    "$EDGE_CERT_HOST_DIR/edge" \
    "$EDGE_CERT_HOST_DIR/traefik-dynamic"
  # services/Dockerfile runs monitor/allinone as Alpine app (UID 100 / GID 101).
  install -d -m 0700 -o "${GATEWAY_POLICY_UID:-100}" -g "${GATEWAY_POLICY_GID:-101}" \
    "$EDGE_CERT_HOST_DIR/traefik-dynamic/gateway"
}

require_webhook_secret() {
  local service
  local targets=(${DEPLOY_SVCS[@]+"${DEPLOY_SVCS[@]}"})
  [ "$WANT_ALLINONE" = 1 ] && targets+=(allinone-core)
  for service in ${targets[@]+"${targets[@]}"}; do
    [ "$service" = audit-service ] || [ "$service" = allinone-core ] || continue
    docker secret inspect "$WEBHOOK_ENCRYPTION_SECRET_NAME" >/dev/null 2>&1 || {
      echo "[swarm] 缺少 Swarm secret：$WEBHOOK_ENCRYPTION_SECRET_NAME" >&2
      echo "[swarm] 生成 base64(raw 32 bytes) 后执行：printf '%s' \"\$KEY\" | docker secret create $WEBHOOK_ENCRYPTION_SECRET_NAME -" >&2
      exit 1
    }
  done
}

require_edge_cert_secret() {
  local service
  local targets=(${DEPLOY_SVCS[@]+"${DEPLOY_SVCS[@]}"})
  [ "$WANT_ALLINONE" = 1 ] && targets+=(allinone-core)
  for service in ${targets[@]+"${targets[@]}"}; do
    [ "$service" = system-service ] || [ "$service" = allinone-core ] || continue
    [ -n "${EDGE_CERT_CURRENT_KEY_ID:-}" ] || {
      echo "[swarm] 部署 system-service 必须设置 EDGE_CERT_CURRENT_KEY_ID" >&2
      exit 1
    }
    docker secret inspect "$EDGE_CERT_ENCRYPTION_SECRET_NAME" >/dev/null 2>&1 || {
      echo "[swarm] 缺少 Swarm secret：$EDGE_CERT_ENCRYPTION_SECRET_NAME" >&2
      echo "[swarm] 生成 base64(raw 32 bytes) 后执行：printf '%s' \"\$KEY\" | docker secret create $EDGE_CERT_ENCRYPTION_SECRET_NAME -" >&2
      exit 1
    }
    if [ -n "${EDGE_CERT_PREVIOUS_KEY_ID:-}" ]; then
      [ -n "$EDGE_CERT_PREVIOUS_ENCRYPTION_SECRET_NAME" ] || {
        echo "[swarm] EDGE_CERT_PREVIOUS_KEY_ID 已设置，但缺少 EDGE_CERT_PREVIOUS_ENCRYPTION_SECRET_NAME" >&2
        exit 1
      }
      docker secret inspect "$EDGE_CERT_PREVIOUS_ENCRYPTION_SECRET_NAME" >/dev/null 2>&1 || {
        echo "[swarm] 缺少上一把密钥 Swarm secret：$EDGE_CERT_PREVIOUS_ENCRYPTION_SECRET_NAME" >&2
        exit 1
      }
    fi
  done
}

wait_for_container() {
  local container="$1"
  local status=""
  for _ in $(seq 1 90); do
    status=$(docker inspect -f '{{.State.Health.Status}}' "$container" 2>/dev/null || true)
    [ "$status" = healthy ] && return 0
    sleep 2
  done
  echo "[swarm] 容器未通过健康检查：$container（status=${status:-unknown}）" >&2
  docker logs --tail 80 "$container" >&2 || true
  return 1
}

containers_all_healthy() {
  local container status
  for container in "$@"; do
    status=$(docker inspect -f '{{.State.Health.Status}}' "$container" 2>/dev/null || true)
    [ "$status" = healthy ] || return 1
  done
  return 0
}

ensure_infra() {
  if [ "$REMOTE_PG" = 1 ] || [ "$SENTINEL_ENABLED" = 1 ]; then
    local deps=(go-admin-kit-nats go-admin-kit-minio)
    [ "$REMOTE_PG" = 1 ] || deps+=(go-admin-kit-postgres)
    [ "$SENTINEL_ENABLED" = 1 ] || deps+=(go-admin-kit-redis)
    if ! containers_all_healthy "${deps[@]}"; then
      echo "[swarm] HA 模式下本地依赖未就绪，已保留原数据节点的隔离状态" >&2
      return 1
    fi
    return 0
  fi
  echo "[swarm] 1/5 确保 infra 栈存在（PostgreSQL、Redis、NATS、MinIO）"
  if containers_all_healthy go-admin-kit-postgres go-admin-kit-redis go-admin-kit-nats go-admin-kit-minio; then
    return 0
  fi
  docker compose -p "$INFRA_PROJECT" -f docker-compose.infra.yml --profile storage up -d
  for container in go-admin-kit-postgres go-admin-kit-redis go-admin-kit-nats go-admin-kit-minio; do
    wait_for_container "$container"
  done
}

ensure_gateway() {
  echo "[swarm] 1/5 确保 Compose gateway 存在（业务服务不走 Compose）"
  if containers_all_healthy go-admin-kit-gateway; then
    return 0
  fi
  docker compose -p "$APP_PROJECT" --profile compose-fallback up -d gateway
  wait_for_container go-admin-kit-gateway
}

# Baseline checks apply only to routes already served by this installation.
# This preserves first deploys and updates of deliberately scaled-down services.
PROBE_ROUTES=()
add_probe() {
  local route="$1" existing
  for existing in ${PROBE_ROUTES[@]+"${PROBE_ROUTES[@]}"}; do
    [ "$existing" != "$route" ] || return 0
  done
  PROBE_ROUTES+=("$route")
}
routes_for_service() {
  case "$1" in
    allinone-core) add_probe ready; add_probe oauth ;;
    monitor-service) add_probe ready ;;
    auth-service) add_probe oauth ;;
    ticket-service) add_probe ticket ;;
    frontend) add_probe frontend ;;
  esac
}
# A detached client may leave a pending request in Swarm. On timeout, stop
# issuing further updates and leave the manager's actual outcome for inspection.
rollout_timeout="${GAK_ROLLOUT_TIMEOUT:-900}"
if ! [[ $rollout_timeout =~ ^[1-9][0-9]{0,4}$ ]]; then
  echo '[swarm] GAK_ROLLOUT_TIMEOUT 必须为正整数秒。' >&2
  exit 2
fi
bounded_rollout() {
  python3 -c '
import subprocess, sys
try:
    result = subprocess.run(sys.argv[2:], timeout=int(sys.argv[1]))
except subprocess.TimeoutExpired:
    sys.exit(124)
sys.exit(result.returncode if result.returncode >= 0 else 128 - result.returncode)
' "$rollout_timeout" "$@" || {
    local rc=$?
    if [ "$rc" = 124 ]; then
      echo '[swarm] 等待收敛超时，已停止后续操作。请核对 manager 上的实际服务与任务状态。' >&2
    fi
    return "$rc"
  }
}
check_rollout_result() {
  local name="$1" state=""
  for _ in $(seq 1 15); do
    state=$(docker service inspect --format '{{if .UpdateStatus}}{{.UpdateStatus.State}}{{end}}' "$name")
    [ "$state" = updating ] || break
    sleep 1
  done
  case "$state" in
    ''|completed) ;;
    *) echo "[swarm] $name 更新状态为 ${state}，已停止后续滚动。" >&2; return 1 ;;
  esac
}
check_gateway_routes() {
  local phase="$1"
  [ ${#PROBE_ROUTES[@]} -gt 0 ] || return 0
  echo "[swarm] 经网关验证 ${phase}：${PROBE_ROUTES[*]}"
  python3 "$ROOT/scripts/ops/ha/swarm-ha.py" probe --gateway-url "${GAK_GATEWAY_URL:-${GATEWAY_URL:-http://127.0.0.1:${GATEWAY_PORT}}}" \
    --attempts "${GAK_GATEWAY_PROBE_ATTEMPTS:-3}" "${PROBE_ROUTES[@]}"
}

ensure_network
ensure_edge_cert_storage
ensure_infra
ensure_gateway

for role in allinone-core monitor-service auth-service ticket-service frontend; do
  fq="${STACK}_${role}"; previous="$BEFORE"
  if [ "$role" = allinone-core ]; then fq="${CORE_STACK}_${role}"; previous="$BEFORE_CORE"; fi
  if printf '%s\n' "$previous" | grep -qx "$fq"; then
    replicas=$(docker service inspect --format '{{.Spec.Mode.Replicated.Replicas}}' "$fq")
    [ "$replicas" = 0 ] || routes_for_service "$role"
  fi
done
if ! check_gateway_routes "滚动前"; then
  if [ "${GAK_GATEWAY_REPAIR:-0}" != 1 ]; then
    echo '[swarm] 入口基线异常，已停止。若本次更新用于恢复入口，可显式加 --repair-gateway。' >&2
    exit 1
  fi
  echo '[swarm] 正在修复入口，滚动后的入口检查仍须通过。' >&2
fi

NEED_MIGRATE=0
for service in "${SVCS[@]}"; do
  [ "$service" != frontend ] && NEED_MIGRATE=1
done

BUILD_SVCS=(${GAK_SVCS[@]+"${GAK_SVCS[@]}"})
[ "$NEED_MIGRATE" = 1 ] && BUILD_SVCS+=(migrate)

# --prebuilt 快路径：镜像里的产物直接取 fast-deploy.sh 交叉编译并同步来的 .bin/，
# 跳过容器内编译。守卫：产物必须存在且新鲜（30 分钟内），防止把陈旧二进制滚上线。
BUILD_ARGS=()
if [ "$PREBUILT" = 1 ]; then
  check_fresh() {
    local path="$1" what="$2"
    [ -e "$path" ] || {
      echo "[swarm] --prebuilt 缺产物：${path}（${what}；先跑 scripts/fast-deploy.sh，或去掉 --prebuilt 走容器内编译）" >&2
      exit 1
    }
    local age=$(( $(date +%s) - $(stat -c %Y "$path") ))
    [ "$age" -le 1800 ] || {
      echo "[swarm] --prebuilt 产物陈旧：$path 编译于 $((age/60)) 分钟前（守卫上限 30 分钟）。重跑 scripts/fast-deploy.sh。" >&2
      exit 1
    }
  }
  [ "$WANT_ALLINONE" = 1 ] && check_fresh "services/cmd/allinone/.bin/allinone" "allinone-core 二进制"
  for service in "${BUILD_SVCS[@]}"; do
    case "$service" in
      frontend) check_fresh "web/.bin/html/index.html" "本机 npm run build 产物" ;;
      migrate)  check_fresh "services/migrator/.bin/migrate" "migrator 迁移二进制" ;;
      *)        check_fresh "services/${service%-service}/.bin/main" "$service 二进制" ;;
    esac
  done
  BUILD_ARGS+=(--build-arg MAIN_SRC=prebuilt)
  echo "[swarm] 2/5 构建镜像（--prebuilt 快路径：预编译产物直接进瘦镜像）"
else
  echo "[swarm] 2/5 构建镜像（复用 Compose build 定义，显式启用 profile）"
fi
IMAGE_PREFIX_EFF="${IMAGE_PREFIX:-go-admin-kit}"
IMAGE_TAG_EFF="${IMAGE_TAG:-latest}"
if [ "$WANT_ALLINONE" = 1 ]; then
  DOCKER_BUILDKIT=1 docker build -f services/Dockerfile.allinone ${BUILD_ARGS[@]+"${BUILD_ARGS[@]}"} \
    -t "${IMAGE_PREFIX_EFF}-allinone:${IMAGE_TAG_EFF}" .
fi
if [ ${#BUILD_SVCS[@]} -gt 0 ]; then
  docker compose -p "$APP_PROJECT" --profile compose-fallback build ${BUILD_ARGS[@]+"${BUILD_ARGS[@]}"} "${BUILD_SVCS[@]}"
fi

echo "[swarm] 3/5 数据库迁移（goose 幂等；仅纯前端更新时跳过）"
if [ "$NEED_MIGRATE" = 1 ]; then
  docker compose -p "$APP_PROJECT" --profile compose-fallback run --rm --no-deps migrate
  # Opt in once per deployment. Reconcile privileges for newly migrated tables
  # before any of the business processes can start under a restricted login.
  if [ -f .env ] && grep -qx 'GAK_RUNTIME_ROLES=1' .env; then
    if [ "$REMOTE_PG" = 1 ]; then
      python3 "$ROOT/scripts/ops/provision-db-roles.py" --env-file .env --via-compose
    else
      python3 "$ROOT/scripts/ops/provision-db-roles.py" --env-file .env
    fi
  fi
else
  echo "  本次仅更新 frontend，跳过 migrate"
fi

warn_env_drift() {
  # 局部部署不会把 .env 改动传播给未指定的服务。若 .env 比栈里最早一次更新还新，
  # 说明有服务仍在用旧 env，提示用 --sync-all（只告警，不阻断）。
  [ "$SYNC_ALL" = 1 ] && return 0
  [ -f .env ] || return 0

  local env_mtime oldest="" updated svc_epoch
  env_mtime=$(stat -c %Y .env 2>/dev/null || stat -f %m .env 2>/dev/null || echo 0)
  [ "$env_mtime" -gt 0 ] || return 0

  local service
  for service in "${ALL[@]}"; do
    updated=$(docker service inspect --format '{{.UpdatedAt}}' \
      "${STACK}_${service}" 2>/dev/null || true)
    [ -n "$updated" ] || continue
    svc_epoch=$(date -d "$updated" +%s 2>/dev/null || echo 0)
    [ "$svc_epoch" -gt 0 ] || continue
    if [ -z "$oldest" ] || [ "$svc_epoch" -lt "$oldest" ]; then
      oldest="$svc_epoch"
    fi
  done

  if [ -n "$oldest" ] && [ "$env_mtime" -gt "$oldest" ]; then
    echo "[swarm] 注意：.env 比栈内最早一次服务更新还新，但本次是局部部署。"
    echo "[swarm]       未指定的服务仍会用旧 env；要全栈同步请加 --sync-all。"
  fi
}

echo "[swarm] 4/5 同步 stack 声明（幂等；.env 插值经 Compose config 展开）"
warn_env_drift

# 只渲染本次要动的服务：stack deploy 不带 --prune 不会删除声明里缺席的服务，
# 所以局部声明只同步这些服务的 spec，不会顺带滚动其它服务。
if [ "$SYNC_ALL" = 1 ]; then
  if [ "$ALLINONE_ACTIVE" = 1 ]; then
    DEPLOY_SVCS=("${BIZ_SVCS[@]}")
    WANT_ALLINONE=1
    echo "  同步范围：allinone-core + ${#DEPLOY_SVCS[@]} 个业务服务（--sync-all 双模）"
  else
    DEPLOY_SVCS=("${ALL[@]}")
    echo "  同步范围：全部 ${#DEPLOY_SVCS[@]} 个服务（--sync-all）"
  fi
else
  DEPLOY_SVCS=(${GAK_SVCS[@]+"${GAK_SVCS[@]}"})
  echo "  同步范围：${SVCS[*]}"
fi
require_edge_cert_secret
require_webhook_secret

# compose config 会把两类标量归一成 stack deploy 不接受的形态，必须还原：
#   published: "13100" → 13100     stack deploy 要求整数
#   cpus: '2.0'        → cpus: "2.0"  stack deploy 要求字符串
# 任一不还原，stack 同步都会直接报错退出
if [ "$WANT_ALLINONE" = 1 ]; then
  CORE_CONFIG_FILES=(-f docker-stack.allinone.yml)
  [ "$SENTINEL_ENABLED" = 0 ] || CORE_CONFIG_FILES+=(-f docker-stack.allinone.sentinel.yml)
  docker compose "${CORE_CONFIG_FILES[@]}" config \
    | sed -e '/^name:/d' \
          -e 's/published: "\([0-9][0-9]*\)"/published: \1/' \
          -e 's/\(cpus: \)\([0-9][0-9.]*\)$/\1"\2"/' \
    | bounded_rollout docker stack deploy --resolve-image never --detach=false -c - "$CORE_STACK"
  if [ "$ALLINONE_RUNNING" = 1 ]; then
    bounded_rollout docker service update --no-resolve-image --image "${IMAGE_PREFIX_EFF}-allinone:${IMAGE_TAG_EFF}" --force --detach=false "${CORE_STACK}_allinone-core"
  fi
  check_rollout_result "${CORE_STACK}_allinone-core"
  routes_for_service allinone-core
  check_gateway_routes "核心滚动后"
fi

if [ ${#DEPLOY_SVCS[@]} -gt 0 ]; then
  STACK_CONFIG_FILES=(-f docker-stack.yml)
  [ "$SENTINEL_ENABLED" = 0 ] || STACK_CONFIG_FILES+=(-f docker-stack.sentinel.yml)
  if [ -n "${EDGE_CERT_PREVIOUS_KEY_ID:-}" ]; then
    STACK_CONFIG_FILES+=(-f docker-stack.edge-cert-rotation.yml)
  fi
  docker compose "${STACK_CONFIG_FILES[@]}" config "${DEPLOY_SVCS[@]}" \
    | sed -e '/^name:/d' \
          -e 's/published: "\([0-9][0-9]*\)"/published: \1/' \
          -e 's/\(cpus: \)\([0-9][0-9.]*\)$/\1"\2"/' \
    | bounded_rollout docker stack deploy --resolve-image never --detach=false -c - "$STACK"
fi

echo "[swarm] 4/5 按 stack 声明策略更新请求服务（新建服务由 stack deploy 启动）"
for service in ${GAK_SVCS[@]+"${GAK_SVCS[@]}"}; do
  if printf '%s\n' "$BEFORE" | grep -qx "${STACK}_${service}"; then
    bounded_rollout docker service update --no-resolve-image --image "${IMAGE_PREFIX_EFF}-${service}:${IMAGE_TAG_EFF}" --force --detach=false "${STACK}_${service}"
  else
    echo "  ${STACK}_${service} 为新建服务，由 stack deploy 启动"
  fi
  check_rollout_result "${STACK}_${service}"
  routes_for_service "$service"
  check_gateway_routes "$service 滚动后"
done

wait_for_service() {
  local service="$1"
  local stack_name="${2:-$STACK}"
  local full_name="${stack_name}_${service}"
  local replicas=""
  local desired=""
  for _ in $(seq 1 90); do
    replicas=$(docker service ls --format '{{.Name}} {{.Replicas}}' \
      | awk -v name="$full_name" '$1 == name {print $2}')
    desired=$(docker service inspect --format '{{.Spec.Mode.Replicated.Replicas}}' \
      "$full_name" 2>/dev/null || true)
    if [ "$desired" = "0" ]; then
      if printf '%s\n' "${SVCS[@]}" | grep -qx "$service"; then
        echo "[swarm] 错误：本次部署目标 $full_name 期望副本数为 0（0/0），请检查 stack 声明" >&2
        return 1
      fi
      echo "[swarm] 警告：$full_name 当前处于 0/0 缩容状态（未参与本次滚动；如需恢复请执行 swarm-redeploy.sh ${service}）" >&2
      return 0
    fi
    if [ -n "$desired" ] && [ "$replicas" = "$desired/$desired" ]; then
      return 0
    fi
    sleep 2
  done
  echo "[swarm] 服务副本未收敛：$full_name（${replicas:-unknown}/${desired:-unknown}）" >&2
  docker service ps --no-trunc "$full_name" >&2 || true
  return 1
}

echo "[swarm] 5/5 等待全部业务服务副本就绪"
if [ "$ALLINONE_ACTIVE" = 1 ]; then
  wait_for_service allinone-core "$CORE_STACK"
  for service in "${BIZ_SVCS[@]}"; do
    wait_for_service "$service" "$STACK"
  done
  docker stack services "$CORE_STACK"
else
  for service in "${ALL[@]}"; do
    wait_for_service "$service" "$STACK"
  done
fi

docker stack services "$STACK"
for service in ${DEPLOY_SVCS[@]+"${DEPLOY_SVCS[@]}"}; do
  check_rollout_result "${STACK}_${service}"
  routes_for_service "$service"
done
check_gateway_routes "发布完成"
curl -fsS --max-time 8 "http://127.0.0.1:${GATEWAY_PORT}/api/v1/health/ready" >/dev/null
curl -fsS --max-time 8 "http://127.0.0.1:${FRONTEND_PORT}/" >/dev/null

# 单机 Swarm 使用本地构建的镜像。核对所有副本、网关和静态入口后再留痕。
DEPLOY_LOG="${DEPLOY_LOG:-/opt/go-admin-kit/deploy-log.jsonl}"
python3 "$ROOT/scripts/verify-deployment.py" "$MS/../BUILD_INFO.json" "$DEPLOY_LOG" \
  "$STACK" "$CORE_STACK" "$IMAGE_PREFIX_EFF" "$IMAGE_TAG_EFF" "$GATEWAY_PORT" "$FRONTEND_PORT" "${SVCS[@]}"
echo "[swarm] 部署已留痕 → ${DEPLOY_LOG}"
echo "[swarm] gateway=${GATEWAY_PORT} frontend=${FRONTEND_PORT} ready"
