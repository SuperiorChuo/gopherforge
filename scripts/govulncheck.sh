#!/usr/bin/env bash
# 用被扫描模块实际选择的 Go 工具链构建扫描器，不使用 PATH 中的旧二进制。
set -euo pipefail

if [[ $# -lt 1 ]]; then
  printf '用法: bash scripts/govulncheck.sh <模块目录> [govulncheck 参数，默认 ./...]\n' >&2
  exit 2
fi
cd -- "$1"
shift
[[ -f go.mod ]] || { printf '扫描目录缺少 go.mod\n' >&2; exit 2; }

# 显式按模块扫描，避免父级 workspace 排除该模块或改写它的依赖选择。
export GOWORK=off
# 先在目标模块内解析 auto/toolchain，再固定给工具构建及扫描子进程。
toolchain="$(go env GOVERSION)"
govuln_ver="v1.6.0"

# 对真实 Go 工具链按 (toolchain, 版本) 持久化缓存二进制，避免多模块重复编译；
# 当 go 位于 TMPDIR 内（单元测试 mock 桩）时保持全隔离临时目录。
go_bin="$(command -v go || true)"
use_cache=1
if [[ -n "${TMPDIR:-}" && "$go_bin" == "${TMPDIR%/}"/* ]]; then
  use_cache=0
fi

scanner_bin=""
tool_dir=""
cleanup() {
  if [[ -n "$tool_dir" ]]; then
    rm -rf "$tool_dir"
  fi
}
trap cleanup EXIT

if [[ "$use_cache" == "1" ]]; then
  cache_root="${GAK_GOVULNCHECK_CACHE_DIR:-${XDG_CACHE_HOME:-$HOME/.cache}/gak-govulncheck}"
  cache_dir="${cache_root}/${toolchain}-${govuln_ver}"
  if [[ -x "${cache_dir}/govulncheck" ]]; then
    scanner_bin="${cache_dir}/govulncheck"
  fi
fi

printf 'govulncheck %s / %s\n' "$govuln_ver" "$toolchain" >&2
if [[ -z "$scanner_bin" ]]; then
  tool_dir="$(mktemp -d "${TMPDIR:-/tmp}/govulncheck.XXXXXX")"
  # 分析器版本固定，漏洞数据库仍在每次扫描时按 govulncheck 默认机制更新。
  GOTOOLCHAIN="$toolchain" GOBIN="$tool_dir" go install "golang.org/x/vuln/cmd/govulncheck@${govuln_ver}"
  scanner_bin="$tool_dir/govulncheck"
  if [[ "$use_cache" == "1" ]]; then
    mkdir -p "$cache_dir"
    tmp_dest="${cache_dir}/.govulncheck.$$"
    if cp "$scanner_bin" "$tmp_dest" 2>/dev/null && mv -f "$tmp_dest" "${cache_dir}/govulncheck" 2>/dev/null; then
      scanner_bin="${cache_dir}/govulncheck"
    else
      rm -f "$tmp_dest" 2>/dev/null || true
    fi
  fi
fi

if [[ $# -eq 0 ]]; then
  set -- ./...
fi
# 不用 go run：保留扫描器原始退出码（包括发现漏洞时的 3），并在退出后清理临时目录。
GOTOOLCHAIN="$toolchain" "$scanner_bin" "$@"
