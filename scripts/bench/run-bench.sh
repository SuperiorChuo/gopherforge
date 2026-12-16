#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
MODE="${1:-help}"
shift || true

GO_BENCH_PKGS=(
  ./shared/pkg/runtimeconfig
  ./shared/pkg/observability
  ./ticket/internal/store/ticket
  ./bpm/internal/engine
  ./im/internal/store/im
  ./cc/internal/store/cc
  ./notify/internal/store/notify
  ./ai/internal/agentcore
)

run_go_bench() {
  local benchtime="${BENCHTIME:-1s}"
  echo "==> Running Go hot-path micro-benchmarks (benchtime=${benchtime})..."
  (
    cd "${ROOT_DIR}/microservices/services"
    go test -run='^$' -bench=. -benchmem -benchtime="${benchtime}" "${GO_BENCH_PKGS[@]}" "$@"
  )
}

run_http_bench() {
  echo "==> Running zero-dep Node HTTP read-only benchmark..."
  node "${ROOT_DIR}/scripts/bench/http-bench.mjs" "$@"
}

run_k6_bench() {
  if ! command -v k6 >/dev/null 2>&1; then
    echo "k6 is not installed. Install via 'brew install k6' or https://grafana.com/docs/k6/latest/set-up/install-k6/" >&2
    exit 1
  fi
  echo "==> Running k6 load-test suite..."
  k6 run "${ROOT_DIR}/scripts/bench/k6-suite.js" "$@"
}

run_unit_tests() {
  echo "==> Running HTTP benchmark harness unit tests..."
  node --test "${ROOT_DIR}/scripts/bench/http-bench.test.mjs"
}

case "${MODE}" in
  go)
    run_go_bench "$@"
    ;;
  http)
    run_http_bench "$@"
    ;;
  k6)
    run_k6_bench "$@"
    ;;
  test)
    run_unit_tests
    ;;
  all)
    run_unit_tests
    run_go_bench "$@"
    ;;
  *)
    cat <<'EOF'
Usage: scripts/bench/run-bench.sh <go|http|k6|test|all> [args...]

Modes:
  go    Run all 8 Go hot-path micro-benchmarks with -benchmem (set BENCHTIME=1s)
  http  Run scripts/bench/http-bench.mjs with forwarded CLI flags
  k6    Run scripts/bench/k6-suite.js via k6 CLI
  test  Run node --test scripts/bench/http-bench.test.mjs
  all   Run harness unit tests + all 8 Go micro-benchmarks
EOF
    exit 0
    ;;
esac
