#!/usr/bin/env bash
# 部署快照与回滚：
#   snapshot [--tag <快照标签>]
#     —— 部署前按在跑 Swarm 服务（含 gak-core_allinone-core 与 gak_*）及本地镜像打快照标签（默认 :prev）
#   rollback [--tag <目标标签>] [--pull] [--dry-run] <服务名[=标签或镜像]...>
#     —— 支持 allinone-core (gak-core_allinone-core)、standalone Swarm 服务 (gak_<svc>) 与 Compose fallback；
#        支持回滚到 :prev 或固定版本标签（如 --tag v2.1.0 或 allinone-core=v2.1.0）
# 用法（109 上）：
#   cd /opt/go-admin-kit/src/microservices && ../scripts/ops/rollback.sh snapshot
#   cd /opt/go-admin-kit/src/microservices && ../scripts/ops/rollback.sh rollback allinone-core cc-service
#   cd /opt/go-admin-kit/src/microservices && ../scripts/ops/rollback.sh rollback --tag v2.1.0 allinone-core
set -euo pipefail

STACK=${STACK:-gak}
CORE_STACK=${CORE_STACK:-gak-core}
ROLLBACK_TAG=${ROLLBACK_TAG:-prev}

usage() {
  cat >&2 <<'EOF'
用法:
  rollback.sh snapshot [--tag <快照标签>]
  rollback.sh rollback [--tag <目标标签> | --to <目标标签>] [--pull] [--dry-run] <服务名[=标签或完整镜像]...>
示例:
  rollback.sh snapshot
  rollback.sh rollback cc-service
  rollback.sh rollback allinone-core
  rollback.sh rollback --tag v2.1.0 allinone-core cc-service
  rollback.sh rollback allinone-core=v2.1.0
EOF
}

validate_service_name() {
  [[ "$1" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]*$ ]]
}

validate_tag() {
  [[ "$1" =~ ^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$ ]]
}

# 安全剥离 @digest 与末尾 :tag（保留 registry:port 中的端口冒号）
image_repo() {
  local ref="${1%%@*}"
  local last_segment="${ref##*/}"
  if [[ "$last_segment" == *:* ]]; then
    printf '%s\n' "${ref%:*}"
  else
    printf '%s\n' "$ref"
  fi
}

image_tag() {
  local ref="${1%%@*}"
  local last_segment="${ref##*/}"
  if [[ "$last_segment" == *:* ]]; then
    printf '%s\n' "${last_segment##*:}"
  else
    printf '%s\n' ""
  fi
}

resolve_swarm_service() {
  local svc=$1
  # 已传入完整 Swarm 服务名（如 gak-core_allinone-core 或 gak_cc-service）
  if docker service inspect "$svc" >/dev/null 2>&1; then
    printf '%s\n' "$svc"
    return 0
  fi
  if [ "$svc" = "allinone-core" ] && docker service inspect "${CORE_STACK}_allinone-core" >/dev/null 2>&1; then
    printf '%s\n' "${CORE_STACK}_allinone-core"
    return 0
  fi
  if docker service inspect "${STACK}_${svc}" >/dev/null 2>&1; then
    printf '%s\n' "${STACK}_${svc}"
    return 0
  fi
  if docker service inspect "${CORE_STACK}_${svc}" >/dev/null 2>&1; then
    printf '%s\n' "${CORE_STACK}_${svc}"
    return 0
  fi
  return 1
}

resolve_target_image() {
  local current_img=$1 spec=$2 repo
  if [ -z "$spec" ]; then
    echo "[rollback] 目标标签或镜像不能为空" >&2
    return 1
  fi
  # 包含 / 或 : 视为显式完整镜像引用（如 ghcr.io/org/go-admin-kit-allinone:v2.1.0）
  if [[ "$spec" == */* || "$spec" == *:* ]]; then
    if [[ "$spec" =~ [[:space:]] ]]; then
      echo "[rollback] 非法镜像引用: $spec" >&2
      return 1
    fi
    printf '%s\n' "$spec"
    return 0
  fi
  if ! validate_tag "$spec"; then
    echo "[rollback] 非法镜像标签: $spec" >&2
    return 1
  fi
  repo=$(image_repo "$current_img")
  printf '%s:%s\n' "$repo" "$spec"
}

# The legacy :prev tag only exists on one Docker engine. A managed release
# must restore the entire pair of manifests, including environment and secrets.
if [[ ${1:-} == rollback || ${1:-} == snapshot ]]; then
  for arg in "$@"; do
    case "$arg" in -h|--help) usage; exit 0 ;; esac
  done
  root=$(cd "$(dirname "$0")/../.." && pwd)
  exec_script="$root/scripts/ops/rollback.sh"
  if ! python3 "$root/scripts/deploy-lock.py" check remote "$root"; then
    exec python3 "$root/scripts/deploy-lock.py" run remote "$root" bash "$exec_script" "$@"
  fi
  swarm_state=$(docker info --format '{{.Swarm.LocalNodeState}}')
  case "$swarm_state" in
    active)
      ha_services=$(docker service ls --filter label=gak.ha.release --format '{{.Name}}')
      while IFS= read -r name; do
        case "$name" in
          "${STACK}_"*|"${CORE_STACK}_"*)
            echo '[rollback] 多节点发布请使用 scripts/ops/ha/swarm-ha.py rollback 恢复完整双栈版本。' >&2
            exit 2 ;;
        esac
      done <<< "$ha_services" ;;
    inactive) ;; # Compose-only installation
    *) echo "[rollback] 无法确认 Swarm 状态，已停止：$swarm_state" >&2; exit 1 ;;
  esac
fi

ACTION=${1:-}
shift || true

case "$ACTION" in
snapshot)
  SNAP_TAG="$ROLLBACK_TAG"
  while [ $# -gt 0 ]; do
    case "$1" in
      --tag)
        [ $# -ge 2 ] || { echo "[rollback] --tag 缺少参数" >&2; exit 1; }
        SNAP_TAG=$2
        shift 2
        ;;
      -h|--help)
        usage
        exit 0
        ;;
      *)
        echo "[rollback] snapshot 未知参数: $1" >&2
        usage
        exit 1
        ;;
    esac
  done
  validate_tag "$SNAP_TAG" || { echo "[rollback] 非法快照标签: $SNAP_TAG" >&2; exit 1; }

  seen_repos=" "
  snap_count=0

  # 1) 优先从在跑 Swarm 服务读取实际运行镜像（覆盖 gak-core_allinone-core 与任意版本标签 IMAGE_TAG=vX.Y.Z）
  swarm_services=$(docker service ls --format '{{.Name}}' 2>/dev/null || true)
  if [ -n "$swarm_services" ]; then
    while IFS= read -r swarm_svc; do
      [ -n "$swarm_svc" ] || continue
      case "$swarm_svc" in
        "${STACK}_"*|"${CORE_STACK}_"*) ;;
        *) continue ;;
      esac
      raw_img=$(docker service inspect --format '{{.Spec.TaskTemplate.ContainerSpec.Image}}' "$swarm_svc" 2>/dev/null || true)
      [ -n "$raw_img" ] || continue
      base="${raw_img%%@*}"
      repo=$(image_repo "$raw_img")
      cur_tag=$(image_tag "$raw_img")
      case "$seen_repos" in
        *" $repo "*) continue ;;
      esac
      if [ "$cur_tag" = "$SNAP_TAG" ]; then
        echo "[rollback] 跳过 $swarm_svc（当前已运行 :$SNAP_TAG，避免覆盖快照）" >&2
        seen_repos="${seen_repos}${repo} "
        continue
      fi
      src_img=""
      if docker image inspect "$base" >/dev/null 2>&1; then
        src_img="$base"
      elif docker image inspect "$raw_img" >/dev/null 2>&1; then
        src_img="$raw_img"
      else
        echo "[rollback] 警告: $swarm_svc 运行镜像 $raw_img 不在本机缓存，跳过快照" >&2
        continue
      fi
      docker tag "$src_img" "${repo}:${SNAP_TAG}"
      echo "[rollback] snapshot $swarm_svc: $src_img -> ${repo}:${SNAP_TAG}"
      seen_repos="${seen_repos}${repo} "
      snap_count=$((snap_count + 1))
    done <<< "$swarm_services"
  fi

  # 2) 补齐本机 Compose / 非 Swarm 镜像（匹配 :latest 或当前 IMAGE_TAG）
  local_images=$(docker images --format '{{.Repository}}:{{.Tag}}' 2>/dev/null || true)
  if [ -n "$local_images" ]; then
    while IFS= read -r img; do
      [ -n "$img" ] || continue
      repo=$(image_repo "$img")
      tag=$(image_tag "$img")
      [ -n "$tag" ] && [ "$tag" != "<none>" ] && [ "$tag" != "$SNAP_TAG" ] || continue
      # 匹配项目前缀（含可选 registry/namespace 前缀）
      if ! printf '%s\n' "${repo##*/}" | grep -Eq '^(go-admin-kit|microservices|freeswitch-cc|src)[-_]'; then
        continue
      fi
      if [ "$tag" != "latest" ] && [ -z "${IMAGE_TAG:-}" -o "$tag" != "${IMAGE_TAG:-}" ]; then
        continue
      fi
      case "$seen_repos" in
        *" $repo "*) continue ;;
      esac
      docker tag "$img" "${repo}:${SNAP_TAG}"
      echo "[rollback] snapshot local: $img -> ${repo}:${SNAP_TAG}"
      seen_repos="${seen_repos}${repo} "
      snap_count=$((snap_count + 1))
    done <<< "$local_images"
  fi

  if [ "$snap_count" -eq 0 ]; then
    echo "[rollback] 未找到任何可快照的项目镜像或 Swarm 服务" >&2
    exit 1
  fi
  echo "[rollback] snapshot 完成，共标记 $snap_count 个镜像为 :$SNAP_TAG"
  ;;

rollback)
  DEFAULT_TARGET="$ROLLBACK_TAG"
  ALLOW_PULL=0
  DRY_RUN=0
  TARGETS=()

  while [ $# -gt 0 ]; do
    case "$1" in
      --tag|--to)
        [ $# -ge 2 ] || { echo "[rollback] $1 缺少参数" >&2; exit 1; }
        DEFAULT_TARGET=$2
        shift 2
        ;;
      --pull)
        ALLOW_PULL=1
        shift
        ;;
      --dry-run)
        DRY_RUN=1
        shift
        ;;
      -h|--help)
        usage
        exit 0
        ;;
      --)
        shift
        while [ $# -gt 0 ]; do
          TARGETS+=("$1")
          shift
        done
        ;;
      -*)
        echo "[rollback] rollback 未知选项: $1" >&2
        usage
        exit 1
        ;;
      *)
        TARGETS+=("$1")
        shift
        ;;
    esac
  done

  if [ ${#TARGETS[@]} -eq 0 ]; then
    usage
    exit 1
  fi

  # Full service names and Docker IDs can address a different stack even if
  # STACK was overridden. Check all resolved targets before the first pull.
  if [ -n "${ha_services:-}" ]; then
    for item in "${TARGETS[@]}"; do
      svc=${item%%=*}
      validate_service_name "$svc" || { echo "[rollback] 非法服务名: $svc" >&2; exit 1; }
      if resolved=$(resolve_swarm_service "$svc"); then
        managed=$(docker service inspect --format '{{index .Spec.Labels "gak.ha.release"}}' "$resolved")
        if [ -n "$managed" ]; then
          echo '[rollback] 目标属于受保护的双栈版本，请使用 swarm-ha.py rollback。' >&2
          exit 2
        fi
      fi
    done
  fi

  # 阶段 1：预校验全部目标服务与目标镜像，避免多服务回滚中途失败造成半回滚状态
  PLAN_MODES=()
  PLAN_NAMES=()
  PLAN_CUR_IMGS=()
  PLAN_TGT_IMGS=()

  for item in "${TARGETS[@]}"; do
    if [[ "$item" == *=* ]]; then
      svc="${item%%=*}"
      target_spec="${item#*=}"
    else
      svc="$item"
      target_spec="$DEFAULT_TARGET"
    fi

    if ! validate_service_name "$svc"; then
      echo "[rollback] 非法服务名: $svc" >&2
      exit 1
    fi

    if swarm_svc=$(resolve_swarm_service "$svc"); then
      cur_img=$(docker service inspect --format '{{.Spec.TaskTemplate.ContainerSpec.Image}}' "$swarm_svc")
      if [ -z "$cur_img" ]; then
        echo "[rollback] 无法读取 Swarm 服务 $swarm_svc 当前镜像" >&2
        exit 1
      fi
      target_img=$(resolve_target_image "$cur_img" "$target_spec")
      if ! docker image inspect "$target_img" >/dev/null 2>&1; then
        if [ "$ALLOW_PULL" -eq 1 ] && [ "$target_spec" != "prev" ]; then
          echo "[rollback] 拉取固定版本镜像: $target_img"
          docker pull "$target_img"
        else
          echo "[rollback] 目标镜像 $target_img 不在本机（可先运行 rollback.sh snapshot 或传 --pull 拉取固定版本）" >&2
          exit 1
        fi
      fi
      PLAN_MODES+=("swarm")
      PLAN_NAMES+=("$swarm_svc")
      PLAN_CUR_IMGS+=("$cur_img")
      PLAN_TGT_IMGS+=("$target_img")
      continue
    fi

    # Compose fallback：镜像命名 <project>-<service>:<tag>；校验目标镜像后再打标并 up。
    cur_img=$(docker compose --profile compose-fallback config --images "$svc" 2>/dev/null | head -1)
    if [ -z "$cur_img" ]; then
      echo "[rollback] 找不到服务 $svc 的 Swarm（${STACK}_${svc} / ${CORE_STACK}_${svc}）或 Compose 实例" >&2
      exit 1
    fi
    target_img=$(resolve_target_image "$cur_img" "$target_spec")
    if ! docker image inspect "$target_img" >/dev/null 2>&1; then
      if [ "$ALLOW_PULL" -eq 1 ] && [ "$target_spec" != "prev" ]; then
        echo "[rollback] 拉取固定版本镜像: $target_img"
        docker pull "$target_img"
      else
        echo "[rollback] 目标镜像 $target_img 不在本机（可先运行 rollback.sh snapshot 或传 --pull 拉取固定版本）" >&2
        exit 1
      fi
    fi
    PLAN_MODES+=("compose")
    PLAN_NAMES+=("$svc")
    PLAN_CUR_IMGS+=("$cur_img")
    PLAN_TGT_IMGS+=("$target_img")
  done

  # 阶段 2：按预校验计划执行回滚
  idx=0
  total=${#PLAN_NAMES[@]}
  while [ "$idx" -lt "$total" ]; do
    mode="${PLAN_MODES[$idx]}"
    name="${PLAN_NAMES[$idx]}"
    cur_img="${PLAN_CUR_IMGS[$idx]}"
    target_img="${PLAN_TGT_IMGS[$idx]}"
    idx=$((idx + 1))

    if [ "$DRY_RUN" -eq 1 ]; then
      echo "[rollback] [dry-run] ($mode) $name: $cur_img -> $target_img"
      continue
    fi

    if [ "$mode" = "swarm" ]; then
      docker service update --image "$target_img" --no-resolve-image --force --detach=false "$name"
      echo "[rollback] $name 已回滚至 $target_img"
    else
      if [ "$target_img" != "$cur_img" ]; then
        docker tag "$target_img" "$cur_img"
      fi
      docker compose --profile compose-fallback up -d --no-build "$name"
      echo "[rollback] $name 已按 Compose fallback 回滚至 $target_img"
    fi
  done
  ;;

-h|--help)
  usage
  exit 0
  ;;

*)
  usage
  exit 1
  ;;
esac
