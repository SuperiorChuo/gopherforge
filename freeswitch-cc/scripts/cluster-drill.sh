#!/usr/bin/env bash
# Phase 3 Automated FreeSWITCH Cluster Failover & Drain Drill
#
# Validates control-api cluster endpoints, drains fs-node-1, verifies that
# GET /v1/cluster/dispatcher excludes the drained node, verifies new calls
# route to fs-node-2, and cleanly resumes fs-node-1.
#
# Usage:
#   ./cluster-drill.sh --dry-run
#   ./cluster-drill.sh --api-url http://127.0.0.1:8090 --token dev-cc-token-change-me
#
# Environment variables:
#   CC_API_URL     control-api base URL (default: http://127.0.0.1:8090)
#   CC_API_TOKEN   control-api X-CC-Token (default: dev-cc-token-change-me)
#   DRAIN_NODE     primary node to drain during drill (default: fs-node-1)
#   BACKUP_NODE    secondary node expected to take traffic (default: fs-node-2)
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"

API_URL="${CC_API_URL:-http://127.0.0.1:8090}"
API_TOKEN="${CC_API_TOKEN:-dev-cc-token-change-me}"
DRAIN_NODE="${DRAIN_NODE:-fs-node-1}"
BACKUP_NODE="${BACKUP_NODE:-fs-node-2}"
DRY_RUN=0

usage() {
  cat <<'EOF'
Usage: cluster-drill.sh [options]
  --dry-run              Validate local SBC/cluster configs and print full drill plan without calling live API
  --api-url <url>        control-api base URL (default: http://127.0.0.1:8090)
  --token <token>        control-api X-CC-Token (default: $CC_API_TOKEN)
  --drain-node <name>    Node to drain (default: fs-node-1)
  --backup-node <name>   Active node expected to serve calls during drain (default: fs-node-2)
  -h, --help             Show this help message
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --dry-run)
      DRY_RUN=1
      shift
      ;;
    --api-url)
      API_URL="${2:?--api-url requires a value}"
      shift 2
      ;;
    --token)
      API_TOKEN="${2:?--token requires a value}"
      shift 2
      ;;
    --drain-node)
      DRAIN_NODE="${2:?--drain-node requires a value}"
      shift 2
      ;;
    --backup-node)
      BACKUP_NODE="${2:?--backup-node requires a value}"
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "[FAIL] unknown option: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

API_URL="${API_URL%/}"

log_step() {
  printf '[drill] %s\n' "$1"
}

fail() {
  printf '[FAIL] %s\n' "$1" >&2
  exit 1
}

check_local_configs() {
  local required_files=(
    "sbc/kamailio/kamailio.cfg"
    "sbc/kamailio/dispatcher.list"
    "sbc/kamailio/tls.cfg"
    "sbc/rtpengine/rtpengine.conf"
    "docker-compose.cluster.yml"
    "docker-stack.cluster.yml"
  )
  for rel in "${required_files[@]}"; do
    local full="${ROOT_DIR}/${rel}"
    [[ -f "$full" ]] || fail "missing required cluster file: ${full}"
  done

  grep -q 'RTF_DISPATCH' "${ROOT_DIR}/sbc/kamailio/kamailio.cfg" || fail "kamailio.cfg missing RTF_DISPATCH failover route"
  grep -q 'freeswitch-node-1' "${ROOT_DIR}/sbc/kamailio/dispatcher.list" || fail "dispatcher.list missing freeswitch-node-1"
  grep -q 'freeswitch-node-2' "${ROOT_DIR}/sbc/kamailio/dispatcher.list" || fail "dispatcher.list missing freeswitch-node-2"
  grep -q 'listen-ng = 0.0.0.0:22222' "${ROOT_DIR}/sbc/rtpengine/rtpengine.conf" || fail "rtpengine.conf missing listen-ng"
  log_step "Local SBC/rtpengine/compose/stack manifests validated under ${ROOT_DIR}"
}

api_call() {
  local method="$1"
  local path="$2"
  local body="${3:-}"
  local url="${API_URL}${path}"
  if [[ -n "$body" ]]; then
    curl -fsS -X "$method" \
      -H "X-CC-Token: ${API_TOKEN}" \
      -H "Content-Type: application/json" \
      -d "$body" \
      "$url"
  else
    curl -fsS -X "$method" \
      -H "X-CC-Token: ${API_TOKEN}" \
      "$url"
  fi
}

if [[ "$DRY_RUN" -eq 1 ]]; then
  log_step "Running in --dry-run mode (target=${API_URL}, drain=${DRAIN_NODE}, backup=${BACKUP_NODE})"
  check_local_configs
  log_step "Step 1/5 [DRY-RUN]: GET ${API_URL}/health & GET ${API_URL}/v1/cluster/nodes (verify ${DRAIN_NODE} and ${BACKUP_NODE} active)"
  log_step "Step 2/5 [DRY-RUN]: POST ${API_URL}/v1/cluster/nodes/${DRAIN_NODE}/drain body='{\"drain\":true}'"
  log_step "Step 3/5 [DRY-RUN]: GET ${API_URL}/v1/cluster/dispatcher (assert ${DRAIN_NODE} SIP URI excluded, ${BACKUP_NODE} SIP URI present)"
  log_step "Step 4/5 [DRY-RUN]: GET ${API_URL}/v1/cluster/nodes (assert ${DRAIN_NODE} status=draining and ${BACKUP_NODE} status=active for new calls)"
  log_step "Step 5/5 [DRY-RUN]: POST ${API_URL}/v1/cluster/nodes/${DRAIN_NODE}/drain body='{\"drain\":false}' & verify dispatcher restores ${DRAIN_NODE}"
  log_step "DRY-RUN PASS: cluster failover & drain drill plan verified."
  exit 0
fi

command -v curl >/dev/null 2>&1 || fail "curl is required for live cluster drill"
check_local_configs

# Always attempt to resume the drained node on exit so the cluster is never left half-drained
DRAINED=0
cleanup() {
  if [[ "$DRAINED" -eq 1 ]]; then
    log_step "Cleanup: resuming ${DRAIN_NODE} after unexpected exit"
    api_call POST "/v1/cluster/nodes/${DRAIN_NODE}/drain" '{"drain":false}' >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

log_step "Step 1/5: Checking control-api health and initial cluster nodes..."
curl -fsS "${API_URL}/health" >/dev/null || fail "control-api /health unreachable at ${API_URL}"
nodes_json="$(api_call GET "/v1/cluster/nodes")"
grep -q "\"name\":\"${DRAIN_NODE}\"" <<<"$nodes_json" || fail "${DRAIN_NODE} not found in /v1/cluster/nodes"
grep -q "\"name\":\"${BACKUP_NODE}\"" <<<"$nodes_json" || fail "${BACKUP_NODE} not found in /v1/cluster/nodes"

extract_sip_uri() {
  local json="$1"
  local node="$2"
  python3 -c '
import json, sys
data = json.loads(sys.argv[1])
for n in data.get("nodes", []):
    if n.get("name") == sys.argv[2]:
        print(n.get("sip_uri", ""))
        sys.exit(0)
' "$json" "$node"
}

drain_uri="$(extract_sip_uri "$nodes_json" "$DRAIN_NODE")"
backup_uri="$(extract_sip_uri "$nodes_json" "$BACKUP_NODE")"
[[ -n "$drain_uri" ]] || fail "could not determine sip_uri for ${DRAIN_NODE}"
[[ -n "$backup_uri" ]] || fail "could not determine sip_uri for ${BACKUP_NODE}"

initial_disp="$(api_call GET "/v1/cluster/dispatcher")"
grep -qF "$drain_uri" <<<"$initial_disp" || fail "initial dispatcher list missing ${drain_uri}"
grep -qF "$backup_uri" <<<"$initial_disp" || fail "initial dispatcher list missing ${backup_uri}"
log_step "Initial cluster healthy: ${DRAIN_NODE} (${drain_uri}) and ${BACKUP_NODE} (${backup_uri}) present in dispatcher"

log_step "Step 2/5: Draining ${DRAIN_NODE}..."
drain_resp="$(api_call POST "/v1/cluster/nodes/${DRAIN_NODE}/drain" '{"drain":true}')"
DRAINED=1
grep -q '"status":"draining"' <<<"$drain_resp" || fail "drain response did not report status=draining: ${drain_resp}"

log_step "Step 3/5: Verifying GET /v1/cluster/dispatcher excludes ${DRAIN_NODE} (${drain_uri})..."
drained_disp="$(api_call GET "/v1/cluster/dispatcher")"
if grep -qF "$drain_uri" <<<"$drained_disp"; then
  fail "drained node ${drain_uri} still present in dispatcher list:\n${drained_disp}"
fi
grep -qF "$backup_uri" <<<"$drained_disp" || fail "backup node ${backup_uri} missing from dispatcher list:\n${drained_disp}"
log_step "Dispatcher verified: ${drain_uri} excluded, ${backup_uri} active"

log_step "Step 4/5: Verifying new calls route exclusively to ${BACKUP_NODE}..."
post_drain_nodes="$(api_call GET "/v1/cluster/nodes")"
python3 -c '
import json, sys
data = json.loads(sys.argv[1])
drain_node, backup_node = sys.argv[2], sys.argv[3]
active = [n["name"] for n in data.get("nodes", []) if n.get("status") == "active" and n.get("healthy")]
statuses = {n["name"]: n.get("status") for n in data.get("nodes", [])}
if statuses.get(drain_node) != "draining":
    sys.exit(f"expected {drain_node} draining, got {statuses.get(drain_node)}")
if backup_node not in active:
    sys.exit(f"expected {backup_node} active+healthy, active={active}")
if drain_node in active:
    sys.exit(f"drained node {drain_node} unexpectedly in active routing set")
print(f"Active routing targets: {active}")
' "$post_drain_nodes" "$DRAIN_NODE" "$BACKUP_NODE"

log_step "Step 5/5: Resuming ${DRAIN_NODE} and verifying dispatcher restoration..."
resume_resp="$(api_call POST "/v1/cluster/nodes/${DRAIN_NODE}/drain" '{"drain":false}')"
DRAINED=0
grep -q '"status":"active"' <<<"$resume_resp" || fail "resume response did not report status=active: ${resume_resp}"

restored_disp="$(api_call GET "/v1/cluster/dispatcher")"
grep -qF "$drain_uri" <<<"$restored_disp" || fail "resumed node ${drain_uri} missing from dispatcher list"
grep -qF "$backup_uri" <<<"$restored_disp" || fail "backup node ${backup_uri} missing from dispatcher list"

log_step "PASS: Cluster drain, failover routing to ${BACKUP_NODE}, and resume of ${DRAIN_NODE} succeeded."
