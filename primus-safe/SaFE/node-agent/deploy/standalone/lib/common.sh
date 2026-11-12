#!/usr/bin/env bash

# Shared, trusted implementation for the standalone lifecycle commands. User
# supplied *.env files are parsed as data and are never sourced or evaluated.

set -Eeuo pipefail
umask 0027
export TZ=Asia/Shanghai

readonly LIB_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
readonly STANDALONE_DIR="$(cd -- "${LIB_DIR}/.." && pwd -P)"
readonly MODULE_DIR="$(cd -- "${STANDALONE_DIR}/../.." && pwd -P)"
readonly CONFIG_DIR="${MODULE_DIR}/config"
readonly SCRIPTS_DIR="${MODULE_DIR}/pkg/monitors/scripts"

# shellcheck source=../../lib/mode-lock.sh
source "${MODULE_DIR}/deploy/lib/mode-lock.sh"

readonly RESOURCE_NAME=primus-safe-node-agent
readonly MANAGED_BY=primus-node-agent-standalone
readonly CONDITION_REASON=PrimusNodeAgentCheckFailed
readonly TAINT_VALUE=primus-node-agent

readonly ANN_PREFIX="${MODE_LOCK_ANN_PREFIX}"
readonly ANN_MODE="${MODE_LOCK_ANN_MODE}"
readonly ANN_TOKEN="${MODE_LOCK_ANN_TOKEN}"
readonly ANN_CLUSTER_UID="${MODE_LOCK_ANN_CLUSTER_UID}"
readonly ANN_ANCHOR_MODE="${MODE_LOCK_ANN_ANCHOR_MODE}"
readonly ANN_ANCHOR_TOKEN="${MODE_LOCK_ANN_ANCHOR_TOKEN}"
readonly ANN_ANCHOR_CLUSTER_UID="${MODE_LOCK_ANN_ANCHOR_CLUSTER_UID}"
readonly ANN_ANCHOR_NODE_UID="${MODE_LOCK_ANN_ANCHOR_NODE_UID}"
readonly ANN_ANCHOR_PHASE="${MODE_LOCK_ANN_ANCHOR_PHASE}"

log() { printf '[node-agent] %s\n' "$*" >&2; }
warn() { printf '[node-agent] WARNING: %s\n' "$*" >&2; }
die() { printf '[node-agent] ERROR: %s\n' "$*" >&2; exit 1; }

require_commands() {
  local command_name
  for command_name in "$@"; do
    command -v "${command_name}" >/dev/null 2>&1 || die "required command is missing: ${command_name}"
  done
}

trim_cr() { printf '%s' "${1%$'\r'}"; }

is_allowed_env_key() {
  case "$1" in
    NAMESPACE|NODE_SELECTOR_KEY|NODE_SELECTOR_VALUE|IMAGE_MODE|IMAGE|IMAGE_PULL_POLICY|IMAGE_PULL_SECRET|HOST_STATE_ROOT|RDMA_NAME) return 0 ;;
    WEBHOOK_URL|WEBHOOK_TOKEN|WEBHOOK_PROVIDER|WEBHOOK_NOTIFY_UNKNOWN_NODE|WEBHOOK_NOTIFY_UNKNOWN_MONITOR_ID|WEBHOOK_ALLOW_INSECURE_HTTP|WEBHOOK_TIMEOUT_SECONDS|WEBHOOK_OUTBOX_MAX_BYTES) return 0 ;;
    *) return 1 ;;
  esac
}

load_env_file() {
  local env_file=$1 scope=${2:-node} raw line key value line_number=0
  local -A seen_keys=()
  [[ -f "${env_file}" ]] || die "configuration file not found: ${env_file}"
  while IFS= read -r raw || [[ -n "${raw}" ]]; do
    line_number=$((line_number + 1))
    line=$(trim_cr "${raw}")
    [[ "${line}" =~ ^[[:space:]]*$ || "${line}" =~ ^[[:space:]]*# ]] && continue
    [[ "${line}" =~ ^([A-Z][A-Z0-9_]*)=(.*)$ ]] || die "${env_file}:${line_number}: expected KEY=VALUE"
    key=${BASH_REMATCH[1]}
    value=${BASH_REMATCH[2]}
    is_allowed_env_key "${key}" || die "${env_file}:${line_number}: unsupported key ${key}"
    [[ -z "${seen_keys[${key}]+x}" ]] || die "${env_file}:${line_number}: duplicate key ${key}"
    seen_keys[${key}]=1
    if [[ "${scope}" == node && "${key}" == WEBHOOK_* ]]; then
      die "${env_file}:${line_number}: webhook key belongs in webhook.env"
    fi
    if [[ "${scope}" == webhook && "${key}" != WEBHOOK_* ]]; then
      die "${env_file}:${line_number}: non-webhook key is not allowed"
    fi
    if [[ "${value}" == \"*\" && "${value}" == *\" && ${#value} -ge 2 ]]; then
      value=${value:1:${#value}-2}
    elif [[ "${value}" == \'*\' && "${value}" == *\' && ${#value} -ge 2 ]]; then
      value=${value:1:${#value}-2}
    fi
    [[ "${value}" != *$'\n'* && "${value}" != *$'\r'* ]] || die "${env_file}:${line_number}: multiline values are forbidden"
    printf -v "${key}" '%s' "${value}"
    export "${key}"
  done < "${env_file}"
}

validate_node_env() {
  : "${NAMESPACE:=primus-safe}"
  : "${NODE_SELECTOR_KEY:=hygon.com/hcu}"
  : "${NODE_SELECTOR_VALUE:=true}"
  : "${IMAGE_MODE:=offline}"
  : "${IMAGE_PULL_POLICY:=IfNotPresent}"
  : "${IMAGE_PULL_SECRET:=}"
  : "${HOST_STATE_ROOT:=${MODULE_DIR}/logs-standalong}"
  : "${RDMA_NAME:=rdma/hca}"

  [[ "${NAMESPACE}" =~ ^[a-z0-9]([-a-z0-9]*[a-z0-9])?$ ]] || die "invalid namespace: ${NAMESPACE}"
  [[ "${NODE_SELECTOR_KEY}" =~ ^([a-z0-9]([-.a-z0-9]*[a-z0-9])?/)?[A-Za-z0-9]([_.A-Za-z0-9-]*[A-Za-z0-9])?$ ]] || die "invalid selector key"
  [[ "${NODE_SELECTOR_VALUE}" =~ ^[A-Za-z0-9]([_.A-Za-z0-9-]*[A-Za-z0-9])?$ ]] || die "invalid selector value"
  [[ "${IMAGE:-}" =~ ^[A-Za-z0-9][A-Za-z0-9._/:@-]+$ ]] || die 'IMAGE must be an exact, nonempty image reference'
  [[ "${IMAGE_PULL_POLICY}" == IfNotPresent || "${IMAGE_PULL_POLICY}" == Always || "${IMAGE_PULL_POLICY}" == Never ]] || die 'invalid IMAGE_PULL_POLICY'
  [[ -z "${IMAGE_PULL_SECRET}" || "${IMAGE_PULL_SECRET}" =~ ^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$ ]] || die 'invalid IMAGE_PULL_SECRET'
  [[ "${HOST_STATE_ROOT:-}" =~ ^/[A-Za-z0-9_./@+-]+$ ]] || die 'HOST_STATE_ROOT must be an absolute path without whitespace'
  [[ "${RDMA_NAME}" =~ ^[A-Za-z0-9_./:-]+$ ]] || die 'invalid RDMA_NAME'
  case "${IMAGE_MODE}" in
    offline)
      [[ "${IMAGE_PULL_POLICY}" == IfNotPresent || "${IMAGE_PULL_POLICY}" == Never ]] || die 'offline mode requires IfNotPresent or Never'
      [[ "${IMAGE}" =~ :sha256-[0-9a-f]{12,64}$ ]] || die 'offline IMAGE must end in :sha256-<12..64 lowercase hex>'
      ;;
    registry)
      [[ "${IMAGE}" =~ @sha256:[0-9a-f]{64}$ ]] || die 'registry mode requires IMAGE qualified by @sha256 digest'
      [[ "${IMAGE_PULL_POLICY}" == IfNotPresent || "${IMAGE_PULL_POLICY}" == Always ]] || die 'registry mode requires IfNotPresent or Always'
      ;;
    *) die 'IMAGE_MODE must be offline or registry' ;;
  esac
}

validate_webhook_env() {
  local env_file=$1 mode=${2:-optional}
  if [[ ! -e "${env_file}" ]]; then
    [[ "${mode}" == optional ]] && return 1
    die "webhook configuration not found: ${env_file}"
  fi
  [[ -f "${env_file}" && ! -L "${env_file}" ]] || die 'webhook.env must be a regular, non-symlink file'
  local permission
  permission=$(stat -c '%a' "${env_file}")
  [[ "${permission}" == 600 || "${permission}" == 400 ]] || die "webhook.env permissions must be 0600 or 0400 (found ${permission})"
  load_env_file "${env_file}" webhook
  [[ -n "${WEBHOOK_URL:-}" ]] || die 'WEBHOOK_URL is required when webhook.env exists'
  : "${WEBHOOK_PROVIDER:=generic}"
  # Feishu carries its credential in WEBHOOK_URL and does not require a
  # separate bearer token.  Normalize the optional key so callers using
  # `set -u` can always serialize the validated configuration safely.
  : "${WEBHOOK_TOKEN:=}"
  [[ "${WEBHOOK_PROVIDER}" == generic || "${WEBHOOK_PROVIDER}" == feishu ]] || die 'WEBHOOK_PROVIDER must be generic or feishu'
  if [[ "${WEBHOOK_PROVIDER}" == generic ]]; then
    [[ -n "${WEBHOOK_TOKEN:-}" ]] || die 'WEBHOOK_TOKEN is required for a generic webhook'
  fi
  : "${WEBHOOK_NOTIFY_UNKNOWN_NODE:=}"
  : "${WEBHOOK_NOTIFY_UNKNOWN_MONITOR_ID:=}"
  [[ -z "${WEBHOOK_NOTIFY_UNKNOWN_NODE}" && -z "${WEBHOOK_NOTIFY_UNKNOWN_MONITOR_ID}" ||
     -n "${WEBHOOK_NOTIFY_UNKNOWN_NODE}" && -n "${WEBHOOK_NOTIFY_UNKNOWN_MONITOR_ID}" ]] || \
    die 'WEBHOOK_NOTIFY_UNKNOWN_NODE and WEBHOOK_NOTIFY_UNKNOWN_MONITOR_ID must be configured together'
  if [[ -n "${WEBHOOK_NOTIFY_UNKNOWN_NODE}" ]]; then
    [[ "${WEBHOOK_NOTIFY_UNKNOWN_NODE}" =~ ^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$ ]] || die 'invalid WEBHOOK_NOTIFY_UNKNOWN_NODE'
    [[ "${WEBHOOK_NOTIFY_UNKNOWN_MONITOR_ID}" =~ ^[0-9]{3}$ ]] || die 'invalid WEBHOOK_NOTIFY_UNKNOWN_MONITOR_ID'
  fi
  : "${WEBHOOK_ALLOW_INSECURE_HTTP:=false}"
  case "${WEBHOOK_URL}" in
    https://*) ;;
    http://*) [[ "${WEBHOOK_ALLOW_INSECURE_HTTP}" == true ]] || die 'HTTP webhook requires WEBHOOK_ALLOW_INSECURE_HTTP=true' ;;
    *) die 'WEBHOOK_URL must use https:// (or explicit unsafe http:// opt-in)' ;;
  esac
  [[ "${WEBHOOK_URL}" != *$'\n'* && "${WEBHOOK_URL}" != *$'\r'* ]] || die 'invalid WEBHOOK_URL'
  [[ "${WEBHOOK_ALLOW_INSECURE_HTTP}" == true || "${WEBHOOK_ALLOW_INSECURE_HTTP}" == false ]] || die 'WEBHOOK_ALLOW_INSECURE_HTTP must be true or false'
  : "${WEBHOOK_TIMEOUT_SECONDS:=15}"
  [[ "${WEBHOOK_TIMEOUT_SECONDS}" =~ ^[1-9][0-9]*$ ]] || die 'WEBHOOK_TIMEOUT_SECONDS must be an integer from 1 to 60'
  (( WEBHOOK_TIMEOUT_SECONDS <= 60 )) || die 'WEBHOOK_TIMEOUT_SECONDS must be an integer from 1 to 60'
  : "${WEBHOOK_OUTBOX_MAX_BYTES:=10485760}"
  [[ "${WEBHOOK_OUTBOX_MAX_BYTES}" =~ ^[1-9][0-9]*$ ]] || die 'WEBHOOK_OUTBOX_MAX_BYTES must be an integer from 1048576 to 1073741824'
  (( WEBHOOK_OUTBOX_MAX_BYTES >= 1048576 && WEBHOOK_OUTBOX_MAX_BYTES <= 1073741824 )) || \
    die 'WEBHOOK_OUTBOX_MAX_BYTES must be between 1048576 and 1073741824'
  return 0
}

cluster_uid() {
  kubectl get namespace kube-system -o json | jq -er '.metadata.uid'
}

assert_cluster_uid() {
  local expected=$1 actual
  actual=$(cluster_uid)
  [[ "${actual}" == "${expected}" ]] || die "集群 UID 不匹配：填写的是 ${expected}，当前 kube-system UID 是 ${actual}"
}

selector_string() { printf '%s=%s' "${NODE_SELECTOR_KEY}" "${NODE_SELECTOR_VALUE}"; }

latest_nodes_json() {
  kubectl get nodes --request-timeout=30s -o json
}

target_nodes_json() {
  kubectl get nodes --request-timeout=30s -l "$(selector_string)" -o json
}

validate_config_bundle() {
  require_commands jq sha256sum python3
  local monitors=${CONFIG_DIR}/monitors.yaml policy=${CONFIG_DIR}/fault-policy.yaml
  [[ -r "${monitors}" && -r "${policy}" ]] || die "canonical config files are missing under ${CONFIG_DIR}"
  python3 "${MODULE_DIR}/hack/config_tool.py" --module-root "${MODULE_DIR}" >/dev/null || die 'authoritative config_tool.py validation failed'
  jq -e '
    .schemaVersion == "primus-safe.node-agent.config/v1" and
    (.revision | test("^sha256:[0-9a-f]{64}$")) and
    (.scriptPolicyDigest | test("^sha256:[0-9a-f]{64}$")) and
    (.monitors | type == "object" and length == 60) and
    ([.monitors[] | (.id|test("^(00[1-9]|01[0-5]|1(0[1-9]|1[0-9]|2[0-5])|20[1-9]|21[01]|30[1-9])$")) and
      (.script == ((.script|sub("_[0-9]{3}\\.sh$";"")) + "_" + .id + ".sh")) and
      (.toggle == "on" or .toggle == "off") and
      (.cronjob|test("^@every [1-9][0-9]*(ms|s|m|h)$")) and
      (.timeoutSecond|type == "number" and . > 0) and
      (.argumentSensitivity|type == "array")] | all)
  ' "${monitors}" >/dev/null || die 'monitors.yaml failed schema validation'
  jq -e '
    .schemaVersion == "primus-safe.node-agent.config/v1" and
    (.revision | test("^sha256:[0-9a-f]{64}$")) and
    (.scriptPolicyDigest | test("^sha256:[0-9a-f]{64}$")) and
    (.policies | type == "object" and length == 60) and
    ([.policies[] | (.id|test("^(00[1-9]|01[0-5]|1(0[1-9]|1[0-9]|2[0-5])|20[1-9]|21[01]|30[1-9])$")) and
      (.toggle == "on" or .toggle == "off") and
      ((.action // "") == "" or .action == "taint")] | all)
  ' "${policy}" >/dev/null || die 'fault-policy.yaml failed schema validation'

  local monitor_revision policy_revision monitor_digest policy_digest monitor_ids policy_ids script_ids
  monitor_revision=$(jq -er '.revision' "${monitors}")
  policy_revision=$(jq -er '.revision' "${policy}")
  monitor_digest=$(jq -er '.scriptPolicyDigest' "${monitors}")
  policy_digest=$(jq -er '.scriptPolicyDigest' "${policy}")
  [[ "${monitor_revision}" == "${policy_revision}" ]] || die 'config files have different revisions'
  [[ "${monitor_digest}" == "${policy_digest}" ]] || die 'config files have different policy digests'
  monitor_ids=$(jq -r '.monitors[].id' "${monitors}" | sort | paste -sd, -)
  policy_ids=$(jq -r '.policies[].id' "${policy}" | sort | paste -sd, -)
  [[ "${monitor_ids}" == "${policy_ids}" ]] || die 'monitor and policy IDs differ'
  script_ids=$(find "${SCRIPTS_DIR}" -maxdepth 1 -type f -name '*_[0-9][0-9][0-9].sh' -printf '%f\n' | sed -E 's/.*_([0-9]{3})\.sh/\1/' | sort | paste -sd, -)
  [[ "${monitor_ids}" == "${script_ids}" ]] || die 'canonical config and script IDs differ'
  while IFS=$'\t' read -r key script id; do
    [[ -x "${SCRIPTS_DIR}/${script}" || -f "${SCRIPTS_DIR}/${script}" ]] || die "script missing for ${key}: ${script}"
    [[ "${script}" == *_"${id}".sh ]] || die "script suffix does not match ID ${id}: ${script}"
  done < <(jq -r '.monitors | to_entries[] | [.key,.value.script,.value.id] | @tsv' "${monitors}")
  CONFIG_REVISION=${monitor_revision}
  SCRIPT_POLICY_DIGEST=${monitor_digest}
  export CONFIG_REVISION SCRIPT_POLICY_DIGEST
}

make_configmap_yaml() {
  local output=$1 temp_dir
  temp_dir=$(mktemp -d)
  trap 'rm -rf -- "${temp_dir}"' RETURN
  cp -- "${CONFIG_DIR}/monitors.yaml" "${temp_dir}/monitors.yaml"
  cp -- "${CONFIG_DIR}/fault-policy.yaml" "${temp_dir}/fault-policy.yaml"
  printf 'revision: "%s"\nscriptPolicyDigest: "%s"\nnet:\n  rdma_name: "%s"\n' \
    "${CONFIG_REVISION}" "${SCRIPT_POLICY_DIGEST}" "${RDMA_NAME}" > "${temp_dir}/config.yaml"
  printf '%s\n' "${CONFIG_REVISION}" > "${temp_dir}/bundle-revision"
  printf '%s\n' "${SCRIPT_POLICY_DIGEST}" > "${temp_dir}/bundle-digest"
  kubectl create configmap "${RESOURCE_NAME}" -n "${NAMESPACE}" \
    --from-file="${temp_dir}/monitors.yaml" \
    --from-file="${temp_dir}/fault-policy.yaml" \
    --from-file="${temp_dir}/config.yaml" \
    --from-file="${temp_dir}/bundle-revision" \
    --from-file="${temp_dir}/bundle-digest" \
    --dry-run=client -o yaml |
    kubectl label --local -f - -o yaml \
      app.kubernetes.io/name="${RESOURCE_NAME}" \
      app.kubernetes.io/managed-by="${MANAGED_BY}" |
    kubectl annotate --local -f - -o yaml \
      "${ANN_PREFIX}/config-revision=${CONFIG_REVISION}" \
      "${ANN_PREFIX}/script-policy-digest=${SCRIPT_POLICY_DIGEST}" > "${output}"
  trap - RETURN
  rm -rf -- "${temp_dir}"
}

render_manifest() {
  local template=$1 configmap_yaml=$2 output=$3 pull_block='' line
  if [[ -n "${IMAGE_PULL_SECRET}" ]]; then
    pull_block=$(printf '      imagePullSecrets:\n        - name: %s' "${IMAGE_PULL_SECRET}")
  fi
  : > "${output}"
  while IFS= read -r line || [[ -n "${line}" ]]; do
    if [[ "${line}" == '__CONFIGMAP_DOCUMENT__' ]]; then
      cat -- "${configmap_yaml}" >> "${output}"
      continue
    fi
    if [[ "${line}" == '      # __IMAGE_PULL_SECRET_BLOCK__' ]]; then
      [[ -n "${pull_block}" ]] && printf '%s\n' "${pull_block}" >> "${output}"
      continue
    fi
    line=${line//__NAMESPACE__/${NAMESPACE}}
    line=${line//__NODE_SELECTOR_KEY__/${NODE_SELECTOR_KEY}}
    line=${line//__NODE_SELECTOR_VALUE__/${NODE_SELECTOR_VALUE}}
    line=${line//__IMAGE__/${IMAGE}}
    line=${line//__IMAGE_PULL_POLICY__/${IMAGE_PULL_POLICY}}
    line=${line//__HOST_STATE_ROOT__/${HOST_STATE_ROOT}}
    line=${line//__CONFIG_REVISION__/${CONFIG_REVISION}}
    line=${line//__CLUSTER_UID__/${EXPECTED_CLUSTER_UID}}
    line=${line//__LOCK_TOKEN__/${EXPECTED_LOCK_TOKEN}}
    line=${line//__ANCHOR_NODE_NAME__/${EXPECTED_ANCHOR_NODE_NAME}}
    line=${line//__ANCHOR_NODE_UID__/${EXPECTED_ANCHOR_NODE_UID}}
    line=${line//__SCRIPT_POLICY_DIGEST__/${SCRIPT_POLICY_DIGEST}}
    printf '%s\n' "${line}" >> "${output}"
  done < "${template}"
  ! grep -q '__[A-Z_][A-Z_]*__' "${output}" || die 'rendered manifest still contains placeholders'
}

# Backward-compatible local names. The shared library's public contract uses
# MODE_LOCK_* globals so integrated and standalone callers have identical
# attempt ownership semantics.
fsync_json_line() { mode_lock_fsync_json_line "$@"; }
new_uuid() { mode_lock_new_token; }
append_journal() {
  MODE_LOCK_ATTEMPT_ID=${ATTEMPT_ID:?ATTEMPT_ID is required}
  MODE_LOCK_JOURNAL=${ATTEMPT_JOURNAL:?ATTEMPT_JOURNAL is required}
  export MODE_LOCK_ATTEMPT_ID MODE_LOCK_JOURNAL
  _mode_lock_append_journal "$@"
}
cas_set_node_annotations() {
  MODE_LOCK_ATTEMPT_ID=${ATTEMPT_ID:?ATTEMPT_ID is required}
  MODE_LOCK_JOURNAL=${ATTEMPT_JOURNAL:?ATTEMPT_JOURNAL is required}
  export MODE_LOCK_ATTEMPT_ID MODE_LOCK_JOURNAL
  mode_lock_cas_set_annotations "$@"
}
rollback_attempt() {
  MODE_LOCK_ATTEMPT_ID=${ATTEMPT_ID:?ATTEMPT_ID is required}
  MODE_LOCK_JOURNAL=${ATTEMPT_JOURNAL:?ATTEMPT_JOURNAL is required}
  export MODE_LOCK_ATTEMPT_ID MODE_LOCK_JOURNAL
  mode_lock_rollback_attempt
}

active_conditions_json() {
  latest_nodes_json | jq '[.items[] as $n | ($n.status.conditions // [])[] | select(.type|startswith("primus-safe.")) | {node:$n.metadata.name,type,status,reason,message}]'
}

owned_taints_json() {
  latest_nodes_json | jq --arg value "${TAINT_VALUE}" '[.items[] as $n | ($n.spec.taints // [])[] | select(.key|startswith("primus-safe.")) | select(.value==$value and .effect=="NoSchedule") | {node:$n.metadata.name,key,value,effect}]'
}

cas_remove_taint_exact() {
  local node=$1 key=$2 value=$3 effect=$4 attempt current rv index object patch
  for attempt in 1 2 3 4 5; do
    current=$(kubectl get node "${node}" --request-timeout=15s -o json)
    rv=$(jq -r '.metadata.resourceVersion' <<< "${current}")
    index=$(jq -r --arg key "${key}" --arg value "${value}" --arg effect "${effect}" '
      [.spec.taints // [] | to_entries[] | select(.value.key==$key and (.value.value//"")==$value and .value.effect==$effect) | .key] |
      if length==0 then "absent" elif length==1 then .[0] else "duplicate" end
    ' <<< "${current}")
    [[ "${index}" != absent ]] || return 0
    [[ "${index}" != duplicate ]] || die "duplicate exact taints on ${node}: ${key}=${value}:${effect}"
    object=$(jq -c --argjson i "${index}" '.spec.taints[$i]' <<< "${current}")
    patch=$(jq -cn --arg rv "${rv}" --argjson i "${index}" --argjson object "${object}" '[
      {op:"test",path:"/metadata/resourceVersion",value:$rv},
      {op:"test",path:("/spec/taints/"+($i|tostring)),value:$object},
      {op:"remove",path:("/spec/taints/"+($i|tostring))}]')
    kubectl patch node "${node}" --type=json -p "${patch}" --request-timeout=15s >/dev/null && return 0
    sleep "${attempt}"
  done
  die "could not remove exact taint after conflict retries: ${node} ${key}=${value}:${effect}"
}

cas_remove_condition_exact() {
  local node=$1 type=$2 reason=$3 attempt current rv index object patch
  for attempt in 1 2 3 4 5; do
    current=$(kubectl get node "${node}" --request-timeout=15s -o json)
    rv=$(jq -r '.metadata.resourceVersion' <<< "${current}")
    index=$(jq -r --arg type "${type}" --arg reason "${reason}" '
      [.status.conditions // [] | to_entries[] | select(.value.type==$type and (.value.reason//"")==$reason) | .key] |
      if length==0 then "absent" elif length==1 then .[0] else "duplicate" end
    ' <<< "${current}")
    [[ "${index}" != absent ]] || return 0
    [[ "${index}" != duplicate ]] || die "duplicate exact Conditions on ${node}: ${type}/${reason}"
    object=$(jq -c --argjson i "${index}" '.status.conditions[$i]' <<< "${current}")
    patch=$(jq -cn --arg rv "${rv}" --argjson i "${index}" --argjson object "${object}" '[
      {op:"test",path:"/metadata/resourceVersion",value:$rv},
      {op:"test",path:("/status/conditions/"+($i|tostring)),value:$object},
      {op:"remove",path:("/status/conditions/"+($i|tostring))}]')
    kubectl patch node "${node}" --subresource=status --type=json -p "${patch}" --request-timeout=15s >/dev/null && return 0
    sleep "${attempt}"
  done
  die "could not remove exact Condition after conflict retries: ${node} ${type}/${reason}"
}

wait_for_zero_pods() {
  local namespace=$1 timeout_seconds=${2:-180} deadline now count
  deadline=$((SECONDS + timeout_seconds))
  while :; do
    count=$(kubectl get pods -n "${namespace}" -l app.kubernetes.io/name="${RESOURCE_NAME}" --no-headers 2>/dev/null | wc -l | tr -d ' ')
    [[ "${count}" == 0 ]] && return 0
    now=$SECONDS
    (( now < deadline )) || die "timed out waiting for all Node Agent Pods (including Terminating) to disappear"
    sleep 2
  done
}

confirm_or_dry_run() {
  local expected_uid=$1 confirm_uid=${2:-} dry_run=${3:-false}
  assert_cluster_uid "${expected_uid}"
  if [[ "${dry_run}" == true ]]; then
    log '当前为预览模式，不会执行任何修改'
    return 1
  fi
  [[ "${confirm_uid}" == "${expected_uid}" ]] || die "该操作需要再次执行并填写：--confirm ${expected_uid}"
  return 0
}
