#!/usr/bin/env bash
# 产品源码验证入口：仅依赖仓库产品文件与标准 Go/Node/Python 工具链。
# all 不启动容器；compose 只解析示例配置，部署/数据库演练另行执行。
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TARGET="${1:-all}"

run_go() {
  local path="$1"
  echo "== ${path}: build / vet / test -race =="
  (cd "$ROOT/$path" && go build ./... && go vet ./... && python3 -B "$ROOT/scripts/verify-go-tests.py" ./...)
}

release_tools() {
  bash -n "$ROOT/scripts/verify-product.sh"
  python3 -B -m unittest discover -s "$ROOT/scripts/tests" -p 'test_release_*.py' -v
  # The snapshot exporter is source-only; the public snapshot ships generated SQL.
  if [[ -f "$ROOT/scripts/release-product-migrations.py" ]]; then
    python3 -B -m unittest discover -s "$ROOT/scripts/tests" -p 'test_product_migration_export.py' -v
  fi
}

all_go() {
  local modules module
  # 先取得清单再循环：进程替换中的解析失败不能被 while 吞掉。
  modules="$(python3 -B "$ROOT/scripts/release-workspace.py" --workspace "$ROOT/microservices" --lines)"
  while IFS= read -r module; do
    (export GOWORK="$ROOT/microservices/go.work"; run_go "microservices/$module")
  done <<< "$modules"
  # 与 CI 共用模块清单及精确 skip/无测试包策略。
  ancillary_go
}

ancillary_go() {
  python3 -B "$ROOT/scripts/verify-ancillary-go.py"
}

integration() {
  local variable
  local output=()
  for variable in NATS_TEST_URL NOTIFY_TEST_POSTGRES_DSN TICKET_TEST_POSTGRES_DSN VISIBILITY_TEST_POSTGRES_DSN; do
    if [[ -z "${!variable:-}" ]]; then
      echo "integration requires an isolated test dependency: $variable" >&2
      return 2
    fi
  done
  if [[ -n "${GO_TEST_JSON_OUTPUT:-}" ]]; then
    output=(--json-output "$GO_TEST_JSON_OUTPUT")
  fi
  (cd "$ROOT/microservices/services" && GOWORK=off python3 -B "$ROOT/scripts/verify-go-tests.py" --strict ${output[@]+"${output[@]}"} \
    --require-test github.com/go-admin-kit/services/shared/pkg/natsx::TestConsumerProcessesMessage \
    --require-test github.com/go-admin-kit/services/shared/pkg/natsx::TestConsumerDLQ \
    --require-test github.com/go-admin-kit/services/shared/pkg/natsx::TestConsumerShortAckWaitHasLiveContext \
    --require-test github.com/go-admin-kit/services/shared/pkg/natsx::TestConsumerCleanupCancelsProcessing \
    --require-test github.com/go-admin-kit/services/shared/pkg/natsx::TestConsumerDLQFailureDoesNotAcknowledgeSource \
    --require-test github.com/go-admin-kit/services/notify/internal/store/notify::TestPostgresConcurrentTemplateEditsAndAudit \
    --require-test github.com/go-admin-kit/services/notify/internal/store/notify::TestPostgresUnicodeTemplateAndDeliveryDetail \
    --require-test github.com/go-admin-kit/services/ticket/internal/store/ticket::TestPostgresConcurrentTicketMutations \
    --require-test github.com/go-admin-kit/services/ticket/internal/store/ticket::TestPostgresNotificationClaimsAndFencing \
    --require-test github.com/go-admin-kit/services/ticket/internal/store/ticket::TestPostgresNotificationFailureRollsBack \
    --require-test github.com/go-admin-kit/services/visibility/internal/store/visibility::TestPostgresAuditCancellationRollsBack \
    --require-test github.com/go-admin-kit/services/visibility/internal/store/visibility::TestPostgresBatchAtomicityAndAudit \
    ./shared/pkg/natsx ./notify/internal/store/notify ./ticket/internal/store/ticket ./visibility/internal/store/visibility)
}

auth_api() {
  local output=()
  if [[ -n "${GO_TEST_JSON_OUTPUT:-}" ]]; then
    output=(--json-output "$GO_TEST_JSON_OUTPUT")
  fi
  (cd "$ROOT/microservices/services" && GOWORK=off python3 -B "$ROOT/scripts/verify-go-tests.py" --strict ${output[@]+"${output[@]}"} \
    --require-test github.com/go-admin-kit/services/auth/internal/api/auth::TestUserAPI_Register \
    --require-test github.com/go-admin-kit/services/auth/internal/api/auth::TestUserAPI_Login \
    ./auth/internal/api/auth)
}

object_storage() {
  local variable
  local output=()
  if [[ "${BLACK8_OBJECT_STORAGE_SMOKE:-}" != "1" ]]; then
    echo 'object-storage requires BLACK8_OBJECT_STORAGE_SMOKE=1 and an isolated test bucket' >&2
    return 2
  fi
  for variable in BLACK8_OBJECT_STORAGE_ENDPOINT BLACK8_OBJECT_STORAGE_BUCKET BLACK8_OBJECT_STORAGE_ACCESS_KEY BLACK8_OBJECT_STORAGE_SECRET_KEY; do
    if [[ -z "${!variable:-}" ]]; then
      echo "object-storage requires an isolated test dependency: $variable" >&2
      return 2
    fi
  done
  if [[ -n "${GO_TEST_JSON_OUTPUT:-}" ]]; then
    output=(--json-output "$GO_TEST_JSON_OUTPUT")
  fi
  (cd "$ROOT/microservices/services" && GOWORK=off python3 -B "$ROOT/scripts/verify-go-tests.py" --strict ${output[@]+"${output[@]}"} \
    --require-test github.com/go-admin-kit/services/file/internal/pkg/upload::TestObjectStorageSmokeOpenReadsRealEndpoint \
    ./file/internal/pkg/upload)
}

hermes_e2e() {
  local output=()
  if [[ "${GAK_HERMES_E2E:-}" != "1" ]]; then
    echo 'hermes-e2e requires GAK_HERMES_E2E=1 (network access and an isolated real installation)' >&2
    return 2
  fi
  if [[ "$(uname -s)" != Darwin ]]; then
    echo 'hermes-e2e currently requires macOS with a pinned uv bootstrap' >&2
    return 2
  fi
  if [[ -n "${GO_TEST_JSON_OUTPUT:-}" ]]; then
    output=(--json-output "$GO_TEST_JSON_OUTPUT")
  fi
  (cd "$ROOT/clients/hermes-manager" && GOWORK=off python3 -B "$ROOT/scripts/verify-go-tests.py" --strict --timeout-minutes 60 ${output[@]+"${output[@]}"} \
    --require-test github.com/go-admin-kit/clients/hermes-manager/internal/adapter::TestE2EInstallRealArtifact \
    --require-test github.com/go-admin-kit/clients/hermes-manager/internal/adapter::TestE2EManagedProfileAcceptedByHermes \
    --require-test github.com/go-admin-kit/clients/hermes-manager/internal/adapter::TestE2EModelTokenActuallyResolves \
    ./internal/adapter)
}

security_go() {
  local modules module
  modules="$(python3 -B "$ROOT/scripts/scan-go-modules.py" --root "$ROOT" --lines)"
  while IFS= read -r module; do
    bash "$ROOT/scripts/govulncheck.sh" "$ROOT/$module"
  done <<< "$modules"
}

frontend() {
  (cd "$ROOT/microservices/web" && npm run lint:i18n && npm run lint && npm test && npm run build)
}

frontend_components() {
  (cd "$ROOT/microservices/web" && npm run test:agent-components)
}

contract() {
  (
    cd "$ROOT/microservices"
    npm run api:contract
    # 对暂存版本核对，兼容尚未提交的开发批次；生成物漂移必须失败。
    git diff --exit-code -- services/monitor/docs/openapi.json web/src/api/generated/schema.d.ts
    npm run test:contract
    npm run test:codegen:contract
    npm run test:smoke:unit
    npm run test:frontend-runtime-config
    node --test tests/monitoring-config.test.mjs
    npm run test:cc-wss
    # 缺工具不能伪装成契约通过；breaking 以当前已提交 proto 为基线。
    cd services/api/proto
    buf lint
    buf breaking --against "$ROOT/.git#ref=HEAD,subdir=microservices/services/api/proto"
  )
}

case "$TARGET" in
  checks) bash "$ROOT/scripts/verify-checks.sh" ;;
  release-tools) release_tools ;;
  # 私有开发历史与公开历史不同；此目标只在公开候选执行，不混入源码 all。
  public-migrations) python3 -B "$ROOT/scripts/release-migrations.py" ;;
  public-hygiene) python3 -B "$ROOT/scripts/release-hygiene.py" ;;
  all-go) all_go ;;
  ancillary-go) ancillary_go ;;
  auth-api) auth_api ;;
  object-storage) object_storage ;;
  hermes-e2e) hermes_e2e ;;
  hermes-lifecycle) python3 -B "$ROOT/scripts/verify-ancillary-go.py" --module clients/hermes-manager ;;
  integration) integration ;;
  security-go) security_go ;;
  frontend) frontend ;;
  frontend-components) frontend_components ;;
  contract) contract ;;
  compose) (cd "$ROOT/microservices" && npm run test:compose:config) ;;
  all) bash "$ROOT/scripts/verify-checks.sh"; release_tools; all_go; auth_api; frontend; contract ;;
  -h|--help)
    echo '用法: bash scripts/verify-product.sh [checks|release-tools|public-migrations|public-hygiene|all-go|ancillary-go|auth-api|object-storage|hermes-e2e|hermes-lifecycle|integration|security-go|frontend|frontend-components|contract|compose|all]'
    echo 'all 不启动 Docker，也不替代远程部署与带数据升级验收。'
    exit 0
    ;;
  *) echo "未知产品验证目标: $TARGET" >&2; exit 2 ;;
esac
printf '✓ product %s 执行完成\n' "$TARGET"
