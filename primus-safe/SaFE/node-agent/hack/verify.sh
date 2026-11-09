#!/usr/bin/env bash

set -Eeuo pipefail

MODULE_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
cd "${MODULE_DIR}"

fail() { printf 'verify: %s\n' "$*" >&2; exit 1; }

if command -v python3 >/dev/null 2>&1; then
  PYTHON=python3
elif command -v python >/dev/null 2>&1; then
  PYTHON=python
else
  fail 'Python 3 is required'
fi

if grep -R -nE 'github.com/(AMD-AIG-AIMA|HYGON-AI-DAS)/SAFE/(apis|common|utils)' \
  --include='*.go' cmd internal pkg 2>/dev/null; then
  fail 'a forbidden parent Go module dependency remains'
fi
if grep -nE '^\s*replace\s|=>\s*\.\./' go.mod; then
  fail 'go.mod contains a parent replace directive'
fi

script_count=$(find pkg/monitors/scripts -maxdepth 1 -type f -name '*_[0-9][0-9][0-9].sh' | wc -l | tr -d ' ')
[[ "${script_count}" == 59 ]] || fail "expected 59 check scripts, found ${script_count}"
[[ -f pkg/monitors/scripts/run_all.sh ]] || fail 'run_all.sh is missing'

"${PYTHON}" hack/config_tool.py \
  --check-chart-config charts/node-agent/files/monitors.yaml \
  --check-chart-policy charts/node-agent/files/fault-policy.yaml
"${PYTHON}" hack/validate_script_runtime_contract.py --module-root "${MODULE_DIR}"
"${PYTHON}" -m unittest discover -s hack -p 'test_*.py'

while IFS= read -r script; do bash -n "${script}"; done < <(find deploy installer pkg/monitors/scripts -type f -name '*.sh' | sort)

if grep -R -nE 'm09r2n(09|10)|hygon\.com/dcu:[[:space:]]*8|42\.228\.13\.' \
  --exclude='README.md' --exclude='build-bundle.sh' --exclude='build.env.example' \
  --exclude-dir='.attempts' --exclude-dir='.rendered' --exclude-dir='.backups' \
  --exclude-dir='.recoveries' --exclude-dir='.repairs' --exclude-dir='build-output' --exclude-dir='logs' \
  --exclude-dir='__pycache__' \
  charts deploy installer 2>/dev/null; then
  fail 'deployment artifacts contain a hard-coded cluster node/card/endpoint'
fi
if grep -R -ni 'webhook' charts/node-agent/templates; then
  fail 'integrated chart must not create or configure the standalone Webhook'
fi

if command -v go >/dev/null 2>&1; then
  go test ./...
  go vet ./...
else
  printf 'verify: go is unavailable; Go checks skipped locally\n' >&2
fi

if command -v helm >/dev/null 2>&1; then
  digest=$("${PYTHON}" hack/config_tool.py --render digest)
  helm lint charts/node-agent \
    --set-string node_agent.deployment_mode=integrated \
    --set-string node_agent.image_reference=primus-safe/node-agent@sha256:0000000000000000000000000000000000000000000000000000000000000000 \
    --set-string node_agent.expected_cluster_uid=test-cluster-uid \
    --set-string node_agent.lock_token=12345678-1234-1234-1234-123456789abc \
    --set-string node_agent.anchor_name=test-node \
    --set-string node_agent.anchor_uid=test-node-uid \
    --set-string node_agent.script_policy_digest="${digest}"
else
  printf 'verify: helm is unavailable; Helm lint skipped locally\n' >&2
fi

printf 'verify: static and available runtime checks passed\n'
