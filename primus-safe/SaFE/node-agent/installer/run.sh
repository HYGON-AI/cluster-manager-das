#!/usr/bin/env bash
# Modified by Hygon Information Technology Co., Ltd., 2026.


# Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
# See LICENSE for license information.

set -Eeuo pipefail
umask 0027
export TZ=Asia/Shanghai

readonly WORK_PATH=/opt/primus-safe/node-agent
readonly CONFIG_PATH=${NODE_AGENT_CONFIG_PATH:-${WORK_PATH}/config}
readonly SCRIPT_PATH=${NODE_AGENT_SCRIPT_PATH:-${WORK_PATH}/scripts}
readonly STATE_ROOT=${NODE_AGENT_STATE_ROOT:-/var/lib/primus-node-agent}
readonly HEALTH_ADDR=${NODE_AGENT_HEALTH_ADDR:-:18080}

die() {
  printf 'node-agent startup error: %s\n' "$*" >&2
  exit 2
}

case "${DEPLOYMENT_MODE:-}" in
  standalone|integrated) ;;
  '') die 'DEPLOYMENT_MODE is required (standalone or integrated)' ;;
  *) die "invalid DEPLOYMENT_MODE=${DEPLOYMENT_MODE}" ;;
esac

for required_name in NODE_NAME EXPECTED_CLUSTER_UID EXPECTED_LOCK_TOKEN EXPECTED_ANCHOR_NODE_NAME EXPECTED_ANCHOR_NODE_UID EXPECTED_SCRIPT_POLICY_DIGEST; do
  [[ -n "${!required_name:-}" ]] || die "${required_name} is required"
done

[[ "${NODE_NAME}" =~ ^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$ ]] || die 'NODE_NAME is invalid'
[[ -d "${CONFIG_PATH}" ]] || die "configuration directory is missing: ${CONFIG_PATH}"
[[ -r "${CONFIG_PATH}/monitors.yaml" ]] || die 'monitors.yaml is missing or unreadable'
[[ -r "${CONFIG_PATH}/fault-policy.yaml" ]] || die 'fault-policy.yaml is missing or unreadable'
[[ -d "${SCRIPT_PATH}" ]] || die "script directory is missing: ${SCRIPT_PATH}"

readonly NODE_STATE_PATH="${STATE_ROOT}/${NODE_NAME}"
command -v stat >/dev/null 2>&1 || die 'stat command is required to validate the state/log path'
command -v find >/dev/null 2>&1 || die 'find command is required to validate the state/log path'
if [[ -L "${NODE_STATE_PATH}" ]]; then
  die "state/log path must not be a symbolic link: ${NODE_STATE_PATH}"
fi
if [[ -e "${NODE_STATE_PATH}" && ! -d "${NODE_STATE_PATH}" ]]; then
  die "state/log path is not a directory: ${NODE_STATE_PATH}"
fi
if ! mkdir -p "${NODE_STATE_PATH}"; then
  die "state/log path cannot be created; prepare the host path without changing it from this Pod: ${NODE_STATE_PATH}"
fi
if [[ -L "${NODE_STATE_PATH}" || ! -d "${NODE_STATE_PATH}" ]]; then
  die "state/log path changed type while it was being prepared: ${NODE_STATE_PATH}"
fi
node_state_owner=$(stat -c '%u' -- "${NODE_STATE_PATH}") || die "cannot read state/log path owner: ${NODE_STATE_PATH}"
node_state_mode=$(stat -c '%a' -- "${NODE_STATE_PATH}") || die "cannot read state/log path mode: ${NODE_STATE_PATH}"
[[ "${node_state_owner}" == "${EUID}" ]] || \
  die "state/log path must be owned by the Node Agent uid ${EUID}, found uid ${node_state_owner}: ${NODE_STATE_PATH}"
(( (8#${node_state_mode} & 0022) == 0 )) || \
  die "state/log path must not be group/other-writable before permission migration: ${NODE_STATE_PATH}"
# Operators and subsequent installer runs must be able to inspect and copy the
# complete per-node durable state without root. Validate the whole bounded node
# subtree before changing any mode, then revalidate each path immediately
# before chmod. No recursive permission command is used: links, special files,
# foreign owners, hard-linked files and group/other-writable directories fail
# closed instead of being followed or modified.
declare -a readable_state_dirs=("${NODE_STATE_PATH}")
declare -a readable_state_files=()
while IFS= read -r -d '' candidate; do
  [[ ! -L "${candidate}" ]] || die "refusing symbolic link in state tree: ${candidate}"
  owner=$(stat -c '%u' -- "${candidate}") || die "cannot read state owner: ${candidate}"
  [[ "${owner}" == "${EUID}" ]] || die "state path must be owned by the Node Agent uid ${EUID}: ${candidate}"
  if [[ -d "${candidate}" ]]; then
    candidate_mode=$(stat -c '%a' -- "${candidate}") || die "cannot read state directory mode: ${candidate}"
    (( (8#${candidate_mode} & 0022) == 0 )) || \
      die "state directory must not be group/other-writable: ${candidate}"
    readable_state_dirs+=("${candidate}")
  elif [[ -f "${candidate}" ]]; then
    links=$(stat -c '%h' -- "${candidate}") || die "cannot read state file link count: ${candidate}"
    [[ "${links}" == 1 ]] || die "hard-linked state file is unsafe: ${candidate}"
    readable_state_files+=("${candidate}")
  else
    die "unsupported state path type: ${candidate}"
  fi
done < <(find -P "${NODE_STATE_PATH}" -mindepth 1 -print0)

for candidate in "${readable_state_dirs[@]}"; do
  [[ ! -L "${candidate}" && -d "${candidate}" ]] || die "state directory changed type during permission migration: ${candidate}"
  owner=$(stat -c '%u' -- "${candidate}") || die "cannot re-read state directory owner: ${candidate}"
  [[ "${owner}" == "${EUID}" ]] || die "state directory owner changed during permission migration: ${candidate}"
  chmod 0755 -- "${candidate}" || die "state directory mode cannot be set to 0755: ${candidate}"
done
for candidate in "${readable_state_files[@]}"; do
  [[ ! -L "${candidate}" && -f "${candidate}" ]] || die "state file changed type during permission migration: ${candidate}"
  owner=$(stat -c '%u' -- "${candidate}") || die "cannot re-read state file owner: ${candidate}"
  links=$(stat -c '%h' -- "${candidate}") || die "cannot re-read state file link count: ${candidate}"
  [[ "${owner}" == "${EUID}" && "${links}" == 1 ]] || die "state file identity changed during permission migration: ${candidate}"
  chmod 0644 -- "${candidate}" || die "state file mode cannot be set to 0644: ${candidate}"
done

probe_file="${NODE_STATE_PATH}/.write-probe.$$"
if ! ( : > "${probe_file}" && rm -f "${probe_file}" ); then
  die "state/log path is not writable: ${NODE_STATE_PATH}"
fi

webhook_file=${WEBHOOK_CONFIG_FILE:-/etc/primus-node-agent/webhook/webhook.env}
if [[ "${DEPLOYMENT_MODE}" == integrated ]]; then
  unset WEBHOOK_CONFIG_FILE
elif [[ -e "${webhook_file}" ]]; then
  [[ -f "${webhook_file}" && -r "${webhook_file}" ]] || die "webhook file is not a readable regular file: ${webhook_file}"
  export WEBHOOK_CONFIG_FILE="${webhook_file}"
else
  unset WEBHOOK_CONFIG_FILE
fi

exec "${WORK_PATH}/node_agent" \
  -node_name="${NODE_NAME}" \
  -log_file_path="${NODE_STATE_PATH}/node-agent.log" \
  -log_file_size=10 \
  -configmap_path="${CONFIG_PATH}" \
  -fault_policy_path="${CONFIG_PATH}/fault-policy.yaml" \
  -script_path="${SCRIPT_PATH}" \
  -state_path="${NODE_STATE_PATH}" \
  -execution_log_path="${NODE_STATE_PATH}/execution-errors.jsonl" \
  -health_addr="${HEALTH_ADDR}"
