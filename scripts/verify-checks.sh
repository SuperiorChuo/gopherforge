#!/usr/bin/env bash
# 工程验证脚本的正负控及真实目录检查；不依赖本地治理配置。
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
for script in check-code-layout govulncheck verify-checks verify-product \
  deploy-lock dev-sync-core build-info fast-deploy swarm-redeploy deploy redeploy-visibility; do
  bash -n "scripts/$script.sh"
done
python3 -B -m unittest -v scripts/tests/test_code_layout.py scripts/tests/test_govulncheck.py scripts/tests/test_scan_go_modules.py scripts/tests/test_verify_go_tests.py scripts/tests/test_ancillary_go.py scripts/tests/test_security_npm.py scripts/tests/test_deploy_reliability.py
bash scripts/check-code-layout.sh
python3 -B scripts/scan-go-modules.py
