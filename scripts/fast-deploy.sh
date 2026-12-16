#!/usr/bin/env bash
# 快路径部署：本机交叉编译（Go）/ 本机 npm build（前端）→ dev-sync 推送 →
# 109 上瘦镜像打包（秒级）+ swarm 滚动。产物自包含，go.mod 变更也走得了快路径；
# 想在容器内完整编译（如排查工具链差异）用原 swarm-redeploy.sh 不带 --prebuilt。
#
# 用法：
#   ./scripts/fast-deploy.sh allinone-core             # 核心 6 域合一服务（双模零停机滚动）
#   ./scripts/fast-deploy.sh im-service ai-service     # 独立业务微服务（可多个）
#   ./scripts/fast-deploy.sh frontend                  # 前端
#   ./scripts/fast-deploy.sh frontend allinone-core    # 混合
set -euo pipefail

REMOTE="${REMOTE:-deploy@deploy-host.example}"
REMOTE_SRC="${REMOTE_SRC:-${REMOTE_DIR:-/opt/go-admin-kit/src}}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
MS="$ROOT/microservices"
IMAGE_GO_BASELINE="1.27" # 与各 Dockerfile 的 golang:1.27-alpine 对齐

[ $# -ge 1 ] || {
  echo "用法：$0 <服务名...>（如 auth-service frontend；服务名同 swarm-redeploy.sh）" >&2
  exit 2
}

local_go=$(go version 2>/dev/null | sed -E 's/.*go([0-9]+\.[0-9]+).*/\1/' || true)
if [ "$local_go" != "$IMAGE_GO_BASELINE" ]; then
  echo "[fast] 警告：本机 go ${local_go:-未安装} ≠ 镜像基线 ${IMAGE_GO_BASELINE}，静态二进制通常无碍，但请留意行为差异"
fi

BACKENDS=()
WANT_FRONTEND=0
for svc in "$@"; do
  case "$svc" in
    frontend) WANT_FRONTEND=1 ;;
    allinone-core|*-service) BACKENDS+=("$svc") ;;
    *)
      echo "[fast] 不认识的服务：${svc}（后端用 allinone-core 或 xxx-service，前端用 frontend）" >&2
      exit 2
      ;;
  esac
done

build_backend() {
  local svc="$1"
  if [ "$svc" = migrate ]; then
    local dir="$MS/services/migrator"
    [ -d "$dir" ] || { echo "[fast] 目录不存在：$dir" >&2; exit 2; }
    echo "[fast] 交叉编译 migrate（linux/amd64 静态 stripped）"
    mkdir -p "$dir/.bin"
    (cd "$dir" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 \
      go build -trimpath -ldflags="-s -w" -o .bin/migrate ./cmd/migrate)
    return 0
  fi
  if [ "$svc" = allinone-core ]; then
    local dir="$MS/services/cmd/allinone"
    [ -d "$dir" ] || { echo "[fast] 目录不存在：$dir" >&2; exit 2; }
    echo "[fast] 交叉编译 allinone-core（linux/amd64 静态 stripped）"
    mkdir -p "$dir/.bin"
    (cd "$MS/services" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 \
      go build -trimpath -ldflags="-s -w" -o cmd/allinone/.bin/allinone ./cmd/allinone)
    return 0
  fi
  local dir="$MS/services/${1%-service}"
  [ -d "$dir" ] || { echo "[fast] 目录不存在：$dir" >&2; exit 2; }
  echo "[fast] 交叉编译 ${svc}（linux/amd64 静态 stripped）"
  mkdir -p "$dir/.bin"
  (cd "$dir" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 \
    go build -trimpath -ldflags="-s -w" -o .bin/main ./cmd/main.go)
}

source "$ROOT/scripts/deploy-lock.sh"
gak_require_lock local "$@"

# 构建前统一刷新一次指纹，供前端 dist/version.json 与后端 deploy-log.jsonl 共用同一时间戳；
# 随后同步时跳过二次生成，避免 BUILD_INFO.json 比已打进前端产物的 version.json 晚几秒而触发上线校验误报。
bash "$ROOT/scripts/build-info.sh"

if [ ${#BACKENDS[@]} -gt 0 ]; then
  # 先编译首个后端以单次预热 linux/amd64 共享依赖缓存（~400 包），避免多进程同时冷编译
  # 重复构建共享依赖并争抢 Go build cache 锁；剩余后端与 migrate 再并发链接。
  build_backend "${BACKENDS[0]}"
  build_pids=()
  for svc in "${BACKENDS[@]:1}"; do
    build_backend "$svc" &
    build_pids+=($!)
  done
  build_backend migrate &
  build_pids+=($!)
  build_status=0
  for pid in "${build_pids[@]}"; do
    wait "$pid" || { [ "$build_status" -eq 0 ] && build_status=$?; }
  done
  [ "$build_status" -eq 0 ] || exit "$build_status"
fi

if [ "$WANT_FRONTEND" = 1 ]; then
  echo "[fast] 前端本机构建（tsc -b + vite）"
  (cd "$MS/web" && npm test && npm run build && GAK_ACCOUNT_PREVIEW=1 npm run test:account)
  # rsync/dockerignore 都排除 dist 这个名字，产物同步走 .bin/html
  rm -rf "$MS/web/.bin/html"
  mkdir -p "$MS/web/.bin"
  cp -R "$MS/web/dist" "$MS/web/.bin/html"
fi

echo "[fast] 同步源码与产物，并在同一远端事务内完成 Swarm 滚动更新"
REMOTE="$REMOTE" REMOTE_DIR="$REMOTE_SRC" SKIP_BUILD_INFO=1 \
  bash "$ROOT/scripts/dev-sync-core.sh" once -- \
  env "MS=$REMOTE_SRC/microservices" bash "$REMOTE_SRC/scripts/swarm-redeploy.sh" --prebuilt "$@"
