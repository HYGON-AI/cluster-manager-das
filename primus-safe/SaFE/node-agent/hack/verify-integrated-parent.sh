#!/usr/bin/env bash

# Optional parent-repository compatibility check. The normal verify.sh never
# resolves or reads outside the self-contained Node Agent module.

set -Eeuo pipefail

MODULE_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
PARENT_FAULT=''

while (($#)); do
  case "$1" in
    --parent-fault) [[ $# -ge 2 ]] || { printf '%s\n' '--parent-fault requires a path' >&2; exit 2; }; PARENT_FAULT=$2; shift 2 ;;
    -h|--help) printf 'Usage: %s --parent-fault PATH\n' "$0"; exit 0 ;;
    *) printf 'unknown argument: %s\n' "$1" >&2; exit 2 ;;
  esac
done

[[ -n "${PARENT_FAULT}" && -f "${PARENT_FAULT}" ]] || {
  printf 'a readable --parent-fault PATH is required\n' >&2
  exit 2
}

if command -v python3 >/dev/null 2>&1; then PYTHON=python3; else PYTHON=python; fi
"${PYTHON}" "${MODULE_DIR}/hack/config_tool.py" \
  --module-root "${MODULE_DIR}" \
  --check-chart-config "${MODULE_DIR}/charts/node-agent/files/monitors.yaml" \
  --check-chart-policy "${MODULE_DIR}/charts/node-agent/files/fault-policy.yaml" \
  --check-parent-fault "${PARENT_FAULT}"
printf 'verify-integrated-parent: parent fault policy matches the module contract\n'
