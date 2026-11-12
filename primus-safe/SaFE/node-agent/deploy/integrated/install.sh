#!/usr/bin/env bash

# Supported integrated-mode entrypoint. It deliberately separates the parent
# policy phase from the Node Agent phase so a new Condition contract can never
# run ahead of resource-manager's live policy.

set -Eeuo pipefail
umask 0027

readonly HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
readonly MODULE_DIR="$(cd -- "${HERE}/../.." && pwd -P)"
# shellcheck source=../lib/mode-lock.sh
source "${MODULE_DIR}/deploy/lib/mode-lock.sh"

readonly RESOURCE_NAME=primus-safe-node-agent
readonly CONDITION_REASON=PrimusNodeAgentCheckFailed
readonly MODE=integrated

log() { printf '[node-agent integrated] %s\n' "$*" >&2; }
warn() { printf '[node-agent integrated] WARNING: %s\n' "$*" >&2; }
die() { printf '[node-agent integrated] ERROR: %s\n' "$*" >&2; exit 1; }

usage() {
  cat <<'EOF'
Usage:
  install.sh preflight [options]
  install.sh prepare-policy --parent-chart DIR --parent-values FILE [options]
  install.sh install --chart DIR --values FILE --image IMAGE [options]
  install.sh node-agent-only --chart DIR --values FILE --image IMAGE [options]

prepare-policy quiesces a compatible existing Agent, acquires/reuses the
integrated mode lock, and applies only the parent fault ConfigMap with the same
Helm ownership. The caller must then install/upgrade the parent release.

install waits for resource-manager and rolls out the Agent. node-agent-only
never changes parent policy and performs all policy/RM/image checks before its
first mutation. Runtime writes remain protected by the standalone/integrated
mode lock; there is no consumer gate in the Agent execution path.

Options:
  --namespace NAME                 Existing namespace (default: primus-safe)
  --selector KEY=VALUE             Target selector (default: hygon.com/hcu=true)
  --kubeconfig FILE                Optional kubeconfig
  --journal-dir DIR                Existing writable journal root
  --state-root DIR                 Shared persistent Node Agent root
  --parent-release NAME            Parent release (default: primus-safe)
  --node-agent-release NAME        Agent release (default: node-agent)
  --resource-manager NAME          Deployment name (default: <parent>-resource-manager)
  --image-pull-policy POLICY       Default IfNotPresent
  --image-pull-secret NAME         Optional
  --image-mode MODE                offline (default) or registry
  --rdma-name RESOURCE             Default rdma/hca
  --canary-receipt FILE            Sealed output from prove-resource-manager.sh
  --canary-receipt-digest SHA256   Successful live RM canary receipt digest
  --attempt-id ID                  Deployment attempt identity
  --maintenance                    Authorize a destructive config transition
  --confirm KUBE_SYSTEM_UID        Required with --maintenance on first attempt
EOF
}

COMMAND=${1:-}
[[ -n "${COMMAND}" ]] || { usage; exit 2; }
shift

NAMESPACE=primus-safe
SELECTOR='hygon.com/hcu=true'
KUBECONFIG_FILE=''
JOURNAL_DIR="${MODULE_DIR}/journals-integrated"
STATE_ROOT="${MODULE_DIR}/logs-integrated"
PARENT_RELEASE=primus-safe
NODE_AGENT_RELEASE=node-agent
RESOURCE_MANAGER=''
PARENT_CHART=''
PARENT_VALUES=''
NODE_AGENT_CHART=''
NODE_AGENT_VALUES=''
IMAGE=''
IMAGE_PULL_POLICY=IfNotPresent
IMAGE_PULL_SECRET=''
IMAGE_MODE=offline
RDMA_NAME='rdma/hca'
MAINTENANCE=false
CONFIRM_UID=''
RUNTIME_PROOF=''
AUTO_RUNTIME_PROOF=''
CANARY_RECEIPT_DIGEST=''
CANARY_RECEIPT=''
ATTEMPT_ID=''

while (($#)); do
  case "$1" in
    --namespace) NAMESPACE=${2:?}; shift 2 ;;
    --selector) SELECTOR=${2:?}; shift 2 ;;
    --kubeconfig) KUBECONFIG_FILE=${2:?}; shift 2 ;;
    --journal-dir) JOURNAL_DIR=${2:?}; shift 2 ;;
    --state-root) STATE_ROOT=${2:?}; shift 2 ;;
    --parent-release) PARENT_RELEASE=${2:?}; shift 2 ;;
    --node-agent-release) NODE_AGENT_RELEASE=${2:?}; shift 2 ;;
    --resource-manager) RESOURCE_MANAGER=${2:?}; shift 2 ;;
    --parent-chart) PARENT_CHART=${2:?}; shift 2 ;;
    --parent-values) PARENT_VALUES=${2:?}; shift 2 ;;
    --chart) NODE_AGENT_CHART=${2:?}; shift 2 ;;
    --values) NODE_AGENT_VALUES=${2:?}; shift 2 ;;
    --image) IMAGE=${2:?}; shift 2 ;;
    --image-pull-policy) IMAGE_PULL_POLICY=${2:?}; shift 2 ;;
    --image-pull-secret) IMAGE_PULL_SECRET=${2-}; shift 2 ;;
    --image-mode) IMAGE_MODE=${2:?}; shift 2 ;;
    --rdma-name) RDMA_NAME=${2:?}; shift 2 ;;
    --runtime-proof) RUNTIME_PROOF=${2:?}; shift 2 ;;
    --canary-receipt) CANARY_RECEIPT=${2:?}; shift 2 ;;
    --canary-receipt-digest) CANARY_RECEIPT_DIGEST=${2:?}; shift 2 ;;
    --attempt-id) ATTEMPT_ID=${2:?}; shift 2 ;;
    # Compatibility alias for callers created before the consumer gate was
    # removed. It has exactly the same non-gating attempt-id meaning.
    --gate-attempt-id) ATTEMPT_ID=${2:?}; shift 2 ;;
    --maintenance) MAINTENANCE=true; shift ;;
    --confirm) CONFIRM_UID=${2:?}; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown argument: $1" ;;
  esac
done

if [[ -z "${ATTEMPT_ID}" ]]; then
  ATTEMPT_TIMESTAMP=$(date +%Y%m%dT%H%M%S%z)
  ATTEMPT_TIMESTAMP=${ATTEMPT_TIMESTAMP/+/-}
  ATTEMPT_ID="integrated-${ATTEMPT_TIMESTAMP}-$RANDOM"
fi
[[ "${ATTEMPT_ID}" =~ ^[A-Za-z0-9][A-Za-z0-9._-]{7,127}$ ]] || die '--attempt-id is invalid'

[[ "${NAMESPACE}" =~ ^[a-z0-9]([-a-z0-9]*[a-z0-9])?$ ]] || die 'invalid namespace'
[[ "${SELECTOR}" =~ ^[^=[:space:]]+=[^=[:space:]]+$ ]] || die 'selector must be KEY=VALUE'
[[ "${IMAGE_PULL_POLICY}" == IfNotPresent || "${IMAGE_PULL_POLICY}" == Never || "${IMAGE_PULL_POLICY}" == Always ]] || die 'invalid image pull policy'
[[ "${STATE_ROOT}" == /* && "${JOURNAL_DIR}" == /* ]] || die 'state and journal roots must be absolute'
RESOURCE_MANAGER=${RESOURCE_MANAGER:-${PARENT_RELEASE}-resource-manager}
if [[ -n "${KUBECONFIG_FILE}" ]]; then
  [[ -r "${KUBECONFIG_FILE}" ]] || die "kubeconfig is not readable: ${KUBECONFIG_FILE}"
  export KUBECONFIG="${KUBECONFIG_FILE}"
fi

for required in kubectl jq python3 sha256sum grep realpath; do
  command -v "${required}" >/dev/null 2>&1 || die "required command is missing: ${required}"
done

STATE_ROOT=$(realpath -e -- "${STATE_ROOT}") || die "state root does not exist: ${STATE_ROOT}"
JOURNAL_DIR=$(realpath -e -- "${JOURNAL_DIR}") || die "journal root does not exist: ${JOURNAL_DIR}"
[[ ! -L "${STATE_ROOT}" && ! -L "${JOURNAL_DIR}" ]] || die 'state and journal roots must not be symbolic links'
case "${STATE_ROOT}/" in
  "${JOURNAL_DIR}/"*) die 'journal root must not contain the privileged Agent state root' ;;
esac
case "${JOURNAL_DIR}/" in
  "${STATE_ROOT}/"*) die 'privileged Agent state root must not contain installer journals' ;;
esac

validate_image_reference() {
  [[ -n "${IMAGE}" ]] || die '--image is required for an Agent rollout'
  case "${IMAGE_MODE}" in
    offline)
      [[ "${IMAGE_PULL_POLICY}" == IfNotPresent || "${IMAGE_PULL_POLICY}" == Never ]] || die 'offline mode requires IfNotPresent or Never'
      [[ "${IMAGE}" =~ ^sha256:[0-9a-f]{64}$ || "${IMAGE}" =~ @sha256:[0-9a-f]{64}$ || "${IMAGE}" =~ :sha256-[0-9a-f]{12,64}$ ]] || \
        die 'offline mode requires a proven local sha256:<config-id>, @sha256:<manifest>, or content-derived tag'
      ;;
    registry)
      [[ "${IMAGE}" =~ @sha256:[0-9a-f]{64}$ ]] || die 'registry mode requires an image qualified by @sha256 digest'
      [[ "${IMAGE_PULL_POLICY}" == Always || "${IMAGE_PULL_POLICY}" == IfNotPresent ]] || die 'registry mode requires Always or IfNotPresent'
      ;;
    *) die '--image-mode must be offline or registry' ;;
  esac
}

# A mutable offline tag is only a lookup input. It never reaches rollout:
# every target must attest it, then prepare_runtime_proof replaces IMAGE with
# the observed immutable CRI identity and invokes the strict validator again.
validate_image_lookup_reference() {
  if [[ "${IMAGE_MODE}" == offline && -z "${RUNTIME_PROOF}" &&
        "${IMAGE}" != sha256:* && "${IMAGE}" != *@* &&
        "${IMAGE}" =~ ^[a-zA-Z0-9][a-zA-Z0-9._/:-]*$ ]]; then
    [[ "${IMAGE_PULL_POLICY}" == IfNotPresent || "${IMAGE_PULL_POLICY}" == Never ]] || die 'offline mode requires IfNotPresent or Never'
    return 0
  fi
  validate_image_reference
}

prepare_runtime_proof() {
  [[ -z "${RUNTIME_PROOF}" ]] || return 0
  local lookup_image=${IMAGE} candidate immutable
  local -a proof_args
  candidate=$(mktemp "${JOURNAL_DIR}/.runtime-proof-auto.XXXXXX") || \
    die 'cannot reserve an automatic runtime proof path'
  rm -f -- "${candidate}"
  log "automatically verifying image on every target Node: ${lookup_image}"
  proof_args=(
    --image "${lookup_image}"
    --image-pull-policy "${IMAGE_PULL_POLICY}"
    --namespace "${NAMESPACE}"
    --selector "${SELECTOR}"
    --output "${candidate}"
    --confirm "${CLUSTER_UID}"
  )
  [[ -z "${IMAGE_PULL_SECRET}" ]] || proof_args+=(--image-pull-secret "${IMAGE_PULL_SECRET}")
  if ! "${HERE}/prove-runtime-image.sh" "${proof_args[@]}"; then
    rm -f -- "${candidate}"
    die 'automatic image verification failed; offline Nodes must preload IMAGE, registry Nodes must be able to pull IMAGE'
  fi
  immutable=$(jq -er '.immutableImage' "${candidate}") || {
    rm -f -- "${candidate}"
    die 'automatic runtime proof did not contain an image reference'
  }
  RUNTIME_PROOF=${candidate}
  AUTO_RUNTIME_PROOF=${candidate}
  IMAGE=${immutable}
  validate_image_reference
  log "automatic runtime proof passed for $(jq -r '.targetNodes|join(",")' "${candidate}")"
}

validate_rollout_inputs() {
  [[ -f "${RUNTIME_PROOF}" && ! -L "${RUNTIME_PROOF}" ]] || die '--runtime-proof must be a regular non-symlink file'
  jq -e --arg cluster "${CLUSTER_UID}" --arg image "${IMAGE}" --argjson targets "${FROZEN_TARGETS}" '
    .schemaVersion=="primus-safe.node-agent.runtime-image-proof/v1" and .clusterUID==$cluster and
    .immutableImage==$image and (.targetNodes|sort)==($targets|sort) and
    (.buildDigest|test("^sha256:[0-9a-f]{64}$")) and (.sourceDigest|test("^sha256:[0-9a-f]{64}$")) and
    (.runtimeImageIDs|type)=="object" and (.runtimeImageIDs|keys|sort)==($targets|sort) and all(.runtimeImageIDs[];type=="string" and length>0)
  ' "${RUNTIME_PROOF}" >/dev/null || die 'runtime proof does not match this cluster/image/frozen target set'
  [[ "${CANARY_RECEIPT_DIGEST}" =~ ^sha256:[0-9a-f]{64}$ ]] || die '--canary-receipt-digest must be sha256:<64 lowercase hex>'
  [[ -f "${CANARY_RECEIPT}" && ! -L "${CANARY_RECEIPT}" ]] || die '--canary-receipt must be a regular non-symlink file'
  [[ "sha256:$(sha256sum "${CANARY_RECEIPT}" | awk '{print $1}')" == "${CANARY_RECEIPT_DIGEST}" ]] || \
    die 'canary receipt digest does not match --canary-receipt'
  jq -e --arg cluster "${CLUSTER_UID}" --arg rmUID "${RM_UID}" --arg rmGeneration "${RM_GENERATION}" \
    --argjson targets "${FROZEN_TARGETS}" '
    .schemaVersion=="primus-safe.node-agent.rm-canary/v1" and .clusterUID==$cluster and
    (.node as $node | $targets|index($node))!=null and
    (.monitorId|test("^[0-9]{3}$")) and (.createdFaultUID|type)=="string" and (.createdFaultUID|length)>0 and
    .action=="" and .taintObserved==false and .conditionRecovered==true and .faultRecovered==true and
    .resourceManager.uid==$rmUID and (.resourceManager.generation|tostring)==$rmGeneration
  ' "${CANARY_RECEIPT}" >/dev/null || \
    die 'resource-manager canary receipt does not match the current cluster/targets/resource-manager identity'
}

validate_image_pull_secret() {
  [[ -n "${IMAGE_PULL_SECRET}" ]] || return 0
  kubectl get secret "${IMAGE_PULL_SECRET}" -n "${NAMESPACE}" \
    --request-timeout=15s -o json | jq -e --arg name "${IMAGE_PULL_SECRET}" --arg namespace "${NAMESPACE}" '
      .metadata.name==$name and .metadata.namespace==$namespace and
      .metadata.deletionTimestamp==null
    ' >/dev/null || \
    die "imagePullSecret ${NAMESPACE}/${IMAGE_PULL_SECRET} does not exist or is terminating"
}

kubectl get namespace "${NAMESPACE}" --request-timeout=15s >/dev/null || die "namespace ${NAMESPACE} must already exist"
python3 "${MODULE_DIR}/hack/config_tool.py" \
  --check-chart-config "${MODULE_DIR}/charts/node-agent/files/monitors.yaml" \
  --check-chart-policy "${MODULE_DIR}/charts/node-agent/files/fault-policy.yaml" >/dev/null || \
  die 'canonical config bundle or integrated chart payload is invalid'
CLUSTER_UID=$(kubectl get namespace kube-system -o json | jq -er '.metadata.uid')
POLICY_DIGEST=$(jq -er '.scriptPolicyDigest' "${MODULE_DIR}/config/fault-policy.yaml")
CONFIG_REVISION=$(jq -er '.revision' "${MODULE_DIR}/config/fault-policy.yaml")
CAN_ROLLBACK=false
MANAGED_UPGRADE_AUTHORIZED=false
CONFIG_MAINTENANCE_AUTHORIZED=false
QUIESCED_DAEMONSET_UID=''
QUIESCED_DAEMONSET_GENERATION=''
LIVE_AGENT_CONFIGMAP=''
LIVE_CONFIG_REVISION=''
CONFIG_CHANGED=false
DESTRUCTIVE_IDS='[]'
NEW_CONFIGURED_IDS=$(jq -c '[.policies[].id]|unique|sort' "${MODULE_DIR}/config/fault-policy.yaml")
CONFIGURED_IDS=${NEW_CONFIGURED_IDS}
RETIRED_IDS='[]'
CONFIG_TRANSITION_JSON='null'
CONFIG_TRANSITION_ID=''
CONFIG_ARCHIVE_DIR=''
readonly MANAGED_UPGRADE_RECEIPT="${JOURNAL_DIR}/integrated-managed-upgrade.json"

latest_nodes() { kubectl get nodes --request-timeout=30s -o json; }
target_nodes() { kubectl get nodes --request-timeout=30s -l "${SELECTOR}" -o json; }

target_names() {
  if [[ -n "${FROZEN_TARGETS:-}" ]]; then
    printf '%s\n' "${FROZEN_TARGETS}"
  else
    target_nodes | jq -c '[.items[].metadata.name] | sort'
  fi
}

load_live_agent_config() {
  local old_monitors old_policy new_monitors new_policy old_monitors_file old_policy_file
  LIVE_AGENT_CONFIGMAP=$(kubectl get configmap "${RESOURCE_NAME}" -n "${NAMESPACE}" --ignore-not-found -o json)
  if [[ -z "${LIVE_AGENT_CONFIGMAP}" ]]; then
    LIVE_CONFIG_REVISION=''
    CONFIG_CHANGED=false
    DESTRUCTIVE_IDS='[]'
    CONFIG_TRANSITION_ID=''
    CONFIGURED_IDS=${NEW_CONFIGURED_IDS}
    RETIRED_IDS='[]'
    return 0
  fi
  jq -e '
    .metadata.labels["app.kubernetes.io/managed-by"]=="Helm" and
    .metadata.labels["primus-safe.hygon.com/deployment-mode"]=="integrated" and
    (.data["monitors.yaml"]|type)=="string" and
    (.data["fault-policy.yaml"]|type)=="string"
  ' <<< "${LIVE_AGENT_CONFIGMAP}" >/dev/null || \
    die 'live Node Agent ConfigMap is not an integrated Helm-owned config bundle'
  old_monitors=$(jq -er '.data["monitors.yaml"]|fromjson' <<< "${LIVE_AGENT_CONFIGMAP}") || \
    die 'live integrated monitors.yaml is not valid JSON'
  old_policy=$(jq -er '.data["fault-policy.yaml"]|fromjson' <<< "${LIVE_AGENT_CONFIGMAP}") || \
    die 'live integrated fault-policy.yaml is not valid JSON'
  jq -e '
    (.revision|type)=="string" and (.monitors|type)=="object"
  ' <<< "${old_monitors}" >/dev/null || die 'live integrated monitor catalog is invalid'
  jq -e --arg revision "$(jq -r '.revision' <<< "${old_monitors}")" '
    .revision==$revision and (.policies|type)=="object"
  ' <<< "${old_policy}" >/dev/null || die 'live integrated policy/revision is invalid'
  LIVE_CONFIG_REVISION=$(jq -r '.revision' <<< "${old_monitors}")
  CONFIG_TRANSITION_ID=$(jq -r '.metadata.annotations["primus-safe.hygon.com/config-transition-id"] // empty' <<< "${LIVE_AGENT_CONFIGMAP}")
  [[ -z "${CONFIG_TRANSITION_ID}" || "${CONFIG_TRANSITION_ID}" =~ ^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$ ]] || \
    die 'live integrated ConfigMap has an invalid config-transition-id'
  new_monitors=$(jq -cS . "${MODULE_DIR}/config/monitors.yaml")
  new_policy=$(jq -cS . "${MODULE_DIR}/config/fault-policy.yaml")
  if [[ "$(jq -cS . <<< "${old_monitors}")" == "${new_monitors}" && \
        "$(jq -cS . <<< "${old_policy}")" == "${new_policy}" ]]; then
    CONFIG_CHANGED=false
    DESTRUCTIVE_IDS='[]'
    CONFIGURED_IDS=${NEW_CONFIGURED_IDS}
    RETIRED_IDS='[]'
  else
    CONFIG_CHANGED=true
    old_monitors_file=$(mktemp "${JOURNAL_DIR}/.old-monitors.XXXXXX")
    old_policy_file=$(mktemp "${JOURNAL_DIR}/.old-policy.XXXXXX")
    printf '%s\n' "${old_monitors}" > "${old_monitors_file}"
    printf '%s\n' "${old_policy}" > "${old_policy_file}"
    DESTRUCTIVE_IDS=$(python3 "${MODULE_DIR}/hack/config_transition_guard.py" classify \
      --deployment-mode integrated \
      --old-monitors "${old_monitors_file}" --old-policy "${old_policy_file}" \
      --new-monitors "${MODULE_DIR}/config/monitors.yaml" \
      --new-policy "${MODULE_DIR}/config/fault-policy.yaml") || {
        rm -f -- "${old_monitors_file}" "${old_policy_file}"
        die 'cannot classify the integrated config transition'
      }
    rm -f -- "${old_monitors_file}" "${old_policy_file}"
    CONFIGURED_IDS=$(jq -cn --argjson old "$(jq -c '[.monitors[].id]' <<< "${old_monitors}")" \
      --argjson new "${NEW_CONFIGURED_IDS}" '$old+$new|unique|sort')
    RETIRED_IDS=$(jq -cn --argjson destructive "${DESTRUCTIVE_IDS}" \
      --argjson retained "${NEW_CONFIGURED_IDS}" '[$destructive[]|select(($retained|index(.))==null)]|unique|sort')
  fi
}

initialize_config_transition() {
  [[ "${CONFIG_CHANGED}" == true ]] || return 0
  [[ "${CONFIG_TRANSITION_JSON}" == null ]] || return 0
  CONFIG_TRANSITION_ID=$(mode_lock_new_token)
  CONFIG_ARCHIVE_DIR="${JOURNAL_DIR}/config-migration-${CONFIG_TRANSITION_ID}"
  local old_monitors old_policy new_monitors new_policy maintenance_confirmed=false
  old_monitors=$(jq -c '.data["monitors.yaml"]|fromjson' <<< "${LIVE_AGENT_CONFIGMAP}")
  old_policy=$(jq -c '.data["fault-policy.yaml"]|fromjson' <<< "${LIVE_AGENT_CONFIGMAP}")
  new_monitors=$(jq -c . "${MODULE_DIR}/config/monitors.yaml")
  new_policy=$(jq -c . "${MODULE_DIR}/config/fault-policy.yaml")
  [[ $(jq 'length' <<< "${DESTRUCTIVE_IDS}") -eq 0 ]] || maintenance_confirmed=true
  CONFIG_TRANSITION_JSON=$(jq -cn \
    --arg transitionId "${CONFIG_TRANSITION_ID}" --arg clusterUid "${CLUSTER_UID}" \
    --arg namespace "${NAMESPACE}" --arg oldRevision "${LIVE_CONFIG_REVISION}" \
    --arg newRevision "${CONFIG_REVISION}" --arg archiveDir "${CONFIG_ARCHIVE_DIR}" \
    --argjson destructive "${DESTRUCTIVE_IDS}" --argjson retired "${RETIRED_IDS}" \
    --argjson oldMonitors "${old_monitors}" \
    --argjson oldPolicy "${old_policy}" --argjson newMonitors "${new_monitors}" \
    --argjson newPolicy "${new_policy}" --argjson maintenanceConfirmed "${maintenance_confirmed}" '
    {schemaVersion:"primus-safe.node-agent.config-transition/v1",phase:"planned",
     transitionId:$transitionId,clusterUid:$clusterUid,confirmedClusterUid:$clusterUid,
     namespace:$namespace,resourceName:"primus-safe-node-agent",
     oldRevision:$oldRevision,newRevision:$newRevision,destructiveIds:$destructive,
     retiredIds:$retired,
     oldMonitors:$oldMonitors,oldPolicy:$oldPolicy,newMonitors:$newMonitors,newPolicy:$newPolicy,
     archiveDir:$archiveDir,maintenanceConfirmed:$maintenanceConfirmed,migrationResult:null}'
  )
}

assert_no_active_destructive_state() {
  [[ $(jq 'length' <<< "${DESTRUCTIVE_IDS}") -gt 0 ]] || return 0
  local nodes active_conditions active_taints fault_objects classification ambiguous active_faults
  nodes=$(latest_nodes)
  active_conditions=$(jq -c --arg reason "${CONDITION_REASON}" --argjson ids "${DESTRUCTIVE_IDS}" '
    [.items[] as $n | ($n.status.conditions // [])[] |
     select(.status=="True" and (.reason // "")==$reason) |
     (.type|ltrimstr("primus-safe.")) as $id | select($ids|index($id)) |
     {node:$n.metadata.name,type:.type}]
  ' <<< "${nodes}")
  active_taints=$(jq -c --argjson ids "${DESTRUCTIVE_IDS}" '
    [.items[] as $n | ($n.spec.taints // [])[] |
     (.key|ltrimstr("primus-safe.")) as $id | select($ids|index($id)) |
     {node:$n.metadata.name,key:.key,value:(.value // ""),effect:.effect}]
  ' <<< "${nodes}")
  [[ $(jq 'length' <<< "${active_conditions}") -eq 0 && $(jq 'length' <<< "${active_taints}") -eq 0 ]] || \
    die "destructive config IDs still have active Condition/taint: conditions=${active_conditions}, taints=${active_taints}"
  fault_objects=$(python3 "${MODULE_DIR}/hack/fault_api.py") || die 'could not inventory Fault objects'
  if [[ $(jq '.items | length' <<< "${fault_objects}") -gt 0 ]]; then
    classification=$(jq -cn --argjson nodes "${nodes}" --argjson faults "${fault_objects}" \
      '{nodes:$nodes,faults:$faults}' |
      python3 "${MODULE_DIR}/hack/fault_ownership_guard.py" \
        --policy "${MODULE_DIR}/config/fault-policy.yaml" --mode integrated-prepare \
        --condition-reason "${CONDITION_REASON}") || die 'Fault ownership scan failed during config migration'
    ambiguous=$(jq -c '.ambiguous' <<< "${classification}")
    [[ $(jq 'length' <<< "${ambiguous}") -eq 0 ]] || \
      die "ambiguous Node Agent Fault blocks config migration: ${ambiguous}"
    active_faults=$(jq -c --argjson ids "${DESTRUCTIVE_IDS}" '[.owned[]|select($ids|index(.monitorId))]' <<< "${classification}")
    [[ $(jq 'length' <<< "${active_faults}") -eq 0 ]] || \
      die "destructive config IDs still have active Faults: ${active_faults}"
  fi
}

prepare_config_transition_state() {
  [[ "${CONFIG_CHANGED}" == true ]] || return 0
  local args migration_result
  args=(--state-root "${STATE_ROOT}" --transition-id "${CONFIG_TRANSITION_ID}"
    --old-revision "${LIVE_CONFIG_REVISION}" --new-revision "${CONFIG_REVISION}"
    --destructive-ids-json "${DESTRUCTIVE_IDS}" --configured-ids-json "${CONFIGURED_IDS}"
    --retained-ids-json "${NEW_CONFIGURED_IDS}")
  assert_no_active_destructive_state
  python3 "${MODULE_DIR}/hack/config_state_migration.py" plan "${args[@]}" >/dev/null || \
    die 'integrated persistent WAL/FSM migration plan was rejected'
  if [[ $(jq 'length' <<< "${DESTRUCTIVE_IDS}") -gt 0 ]]; then
    migration_result=$(python3 "${MODULE_DIR}/hack/config_state_migration.py" apply \
      "${args[@]}" --archive-dir "${CONFIG_ARCHIVE_DIR}") || \
      die 'integrated persistent FSM archive/reset failed'
    CONFIG_TRANSITION_JSON=$(jq -c --argjson result "${migration_result}" '.phase="applied" | .migrationResult=$result' <<< "${CONFIG_TRANSITION_JSON}")
  else
    CONFIG_TRANSITION_JSON=$(jq -c '.phase="applied"' <<< "${CONFIG_TRANSITION_JSON}")
  fi
  assert_no_active_destructive_state
}

validate_config_state_for_rollout() {
  local state_args receipt_valid=false envelope_proof='' live_transition_id=''
  state_args=(validate-state --state-root "${STATE_ROOT}" --target-nodes-json "${FROZEN_TARGETS}"
    --revision "${CONFIG_REVISION}" --configured-ids-json "${NEW_CONFIGURED_IDS}"
    --destructive-ids-json "${DESTRUCTIVE_IDS}" --retired-ids-json "${RETIRED_IDS}"
    --include-all-state-dirs)

  if [[ "${CONFIG_CHANGED}" == true ]]; then
    [[ "${MANAGED_UPGRADE_AUTHORIZED}" == true && "${CONFIG_TRANSITION_JSON}" != null ]] || \
      die 'config revision differs: run prepare-policy; node-agent-only/install cannot bypass the staged transition'
    [[ $(jq -r '.phase' <<< "${CONFIG_TRANSITION_JSON}") == applied ]] || \
      die 'staged config transition has not completed its WAL/FSM gate'
    receipt_valid=true
  elif python3 "${MODULE_DIR}/hack/config_transition_guard.py" "${state_args[@]}" >/dev/null 2>&1; then
    return 0
  elif [[ -f "${MANAGED_UPGRADE_RECEIPT}" && ! -L "${MANAGED_UPGRADE_RECEIPT}" && -n "${LIVE_AGENT_CONFIGMAP}" ]]; then
    live_transition_id=$(jq -r '.metadata.annotations["primus-safe.hygon.com/config-transition-id"] // empty' <<< "${LIVE_AGENT_CONFIGMAP}")
    envelope_proof=$(python3 "${MODULE_DIR}/hack/config_transition_guard.py" validate-integrated-envelope \
      --receipt "${MANAGED_UPGRADE_RECEIPT}" --cluster-uid "${CLUSTER_UID}" --namespace "${NAMESPACE}" \
      --new-monitors "${MODULE_DIR}/config/monitors.yaml" \
      --new-policy "${MODULE_DIR}/config/fault-policy.yaml") || \
      die 'persistent state is stale and no valid integrated config-transition envelope remains'
    [[ -n "${live_transition_id}" && "${live_transition_id}" == "$(jq -r '.transitionId' <<< "${envelope_proof}")" ]] || \
      die 'live ConfigMap is not tied to the durable config-transition envelope'
    DESTRUCTIVE_IDS=$(jq -c '.destructiveIds' <<< "${envelope_proof}")
    RETIRED_IDS=$(jq -c '.retiredIds // []' <<< "${envelope_proof}")
    state_args=(validate-state --state-root "${STATE_ROOT}" --target-nodes-json "${FROZEN_TARGETS}"
      --revision "${CONFIG_REVISION}" --configured-ids-json "${NEW_CONFIGURED_IDS}"
      --destructive-ids-json "${DESTRUCTIVE_IDS}" --retired-ids-json "${RETIRED_IDS}"
      --include-all-state-dirs)
    receipt_valid=true
    CONFIG_TRANSITION_ID=${live_transition_id}
  fi

  [[ "${receipt_valid}" == true ]] || \
    die 'persistent FSM/WAL config-transition gate failed; run prepare-policy for this revision'
  python3 "${MODULE_DIR}/hack/config_transition_guard.py" "${state_args[@]}" --receipt-valid >/dev/null || \
    die 'persistent FSM/WAL state is incompatible with the staged integrated transition'
}

assert_no_legacy_state() {
  local nodes bad_conditions bad_taints ds_json='' fault_objects fault_classification fault_blockers owned_fault_count=0 classifier_mode receipt_phase='' daemonsets unexpected_ds
  nodes=$(latest_nodes)
  daemonsets=$(kubectl get daemonsets.apps -A --request-timeout=30s -o json)
  unexpected_ds=$(jq -c --arg name "${RESOURCE_NAME}" --arg namespace "${NAMESPACE}" '
    [.items[] |
     ([.spec.template.spec.containers[]?.env[]? |
       select(.name=="DEPLOYMENT_MODE" and (.value=="standalone" or .value=="integrated")) | .value]) as $modes |
     select(.metadata.name==$name or .metadata.labels["app.kubernetes.io/name"]==$name or
            .metadata.labels["app.kubernetes.io/managed-by"]=="primus-node-agent-standalone" or
            .metadata.labels["app.kubernetes.io/managed-by"]=="primus-node-agent-integrated" or
            (($modes|length)>0 and any(.spec.template.spec.containers[]?;
              ((.image // "")|test("(^|[/_-])node-agent([:@_-]|$)")) or
              (([(.command // [])[]?,(.args // [])[]?]|join(" "))|contains("/opt/primus-safe/node-agent"))))) |
     select(.metadata.name!=$name or .metadata.namespace!=$namespace) |
     {namespace:.metadata.namespace,name:.metadata.name,modes:$modes}]
  ' <<< "${daemonsets}")
  [[ $(jq 'length' <<< "${unexpected_ds}") -eq 0 ]] || \
    die "renamed/parallel Node Agent DaemonSet blocks integrated lifecycle: ${unexpected_ds}"
  bad_conditions=$(jq -c --arg reason "${CONDITION_REASON}" '
    [.items[] as $n | ($n.status.conditions // [])[] |
     select(.type|startswith("primus-safe.")) |
     select((.reason // "") != $reason) |
     {node:$n.metadata.name,type,reason:(.reason // "")}]
  ' <<< "${nodes}")
  [[ $(jq 'length' <<< "${bad_conditions}") -eq 0 ]] || die "legacy/unowned Conditions block install: ${bad_conditions}"

  bad_taints=$(jq -c --arg reason "${CONDITION_REASON}" --arg standaloneValue "primus-node-agent" '
    [.items[] as $n | ($n.spec.taints // [])[] as $t |
     select($t.key|startswith("primus-safe.")) |
     select(($t.value // "") == $standaloneValue or
       (([$n.status.conditions[]? |
         select(.type==$t.key and (.reason // "")==$reason)] | length) == 0)) |
     {node:$n.metadata.name,key:$t.key,value:($t.value // ""),effect:$t.effect}]
  ' <<< "${nodes}")
  [[ $(jq 'length' <<< "${bad_taints}") -eq 0 ]] || die "standalone-owned or unassociated legacy taints block integrated install: ${bad_taints}"

  if ds_json=$(kubectl get daemonset "${RESOURCE_NAME}" -n "${NAMESPACE}" -o json 2>/dev/null); then
    jq -e '
      .metadata.labels["primus-safe.hygon.com/deployment-mode"]=="integrated" and
      .spec.template.metadata.labels["primus-safe.hygon.com/deployment-mode"]=="integrated" and
      any(.spec.template.spec.containers[]?.env[]?;
          .name=="DEPLOYMENT_MODE" and .value=="integrated")
    ' <<< "${ds_json}" >/dev/null || die 'existing Node Agent is old or belongs to another deployment mode'
    QUIESCED_DAEMONSET_UID=$(jq -er '.metadata.uid' <<< "${ds_json}")
    QUIESCED_DAEMONSET_GENERATION=$(jq -er '.metadata.generation|tostring' <<< "${ds_json}")
  fi

  fault_objects=$(python3 "${MODULE_DIR}/hack/fault_api.py") || die 'could not inventory Fault objects'

  if [[ $(jq '.items | length' <<< "${fault_objects}") -gt 0 ]]; then
    classifier_mode=integrated-upgrade
    [[ "${COMMAND}" != prepare-policy ]] || classifier_mode=integrated-prepare
    fault_classification=$(jq -cn --argjson nodes "${nodes}" --argjson faults "${fault_objects}" \
      '{nodes:$nodes,faults:$faults}' |
      python3 "${MODULE_DIR}/hack/fault_ownership_guard.py" \
        --policy "${MODULE_DIR}/config/fault-policy.yaml" --mode "${classifier_mode}" \
        --condition-reason "${CONDITION_REASON}")
    fault_blockers=$(jq -c '.ambiguous' <<< "${fault_classification}")
    [[ $(jq 'length' <<< "${fault_blockers}") -eq 0 ]] || \
      die "legacy/unowned/incompatible Node Agent Faults block integrated install: ${fault_blockers}"
    owned_fault_count=$(jq '.owned|length' <<< "${fault_classification}")
  fi
  if [[ -f "${MANAGED_UPGRADE_RECEIPT}" && ! -L "${MANAGED_UPGRADE_RECEIPT}" ]]; then
    receipt_phase=$(jq -r '.phase // empty' "${MANAGED_UPGRADE_RECEIPT}" 2>/dev/null || true)
  fi
  if [[ -z "${ds_json}" ]] && \
     { ((owned_fault_count > 0)) || [[ "${CONFIG_CHANGED}" == true || "${receipt_phase}" == intent || "${receipt_phase}" == ready ]]; }; then
    authorize_managed_upgrade_receipt "${nodes}"
  fi
}

authorize_managed_upgrade_receipt() {
  local nodes=$1 attempt journal targets proof allowed_phases=ready verify_archive=()
  [[ -f "${MANAGED_UPGRADE_RECEIPT}" && ! -L "${MANAGED_UPGRADE_RECEIPT}" ]] || \
    die 'active compatible Faults with no DaemonSet require a prepare-policy managed-upgrade receipt'
  attempt=$(jq -er '.attemptId' "${MANAGED_UPGRADE_RECEIPT}")
  [[ "${attempt}" =~ ^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$ ]] || \
    die 'managed-upgrade receipt has an invalid attempt ID'
  journal="${JOURNAL_DIR}/integrated-${attempt}.jsonl"
  targets=$(target_names)
  [[ "${COMMAND}" != prepare-policy ]] || allowed_phases=intent,ready
  [[ $(jq -r '.phase' "${MANAGED_UPGRADE_RECEIPT}") != ready ]] || verify_archive=(--verify-migration-archive)
  proof=$(python3 "${MODULE_DIR}/hack/integrated_upgrade_guard.py" \
    --receipt "${MANAGED_UPGRADE_RECEIPT}" --journal "${journal}" \
    --cluster-uid "${CLUSTER_UID}" --namespace "${NAMESPACE}" \
    --policy-digest "${POLICY_DIGEST}" --config-revision "${CONFIG_REVISION}" \
    --resource-name "${RESOURCE_NAME}" --target-nodes-json "${targets}" \
    --allowed-phases "${allowed_phases}" --installed-revision "${LIVE_CONFIG_REVISION}" \
    --new-monitors "${MODULE_DIR}/config/monitors.yaml" \
    --new-policy "${MODULE_DIR}/config/fault-policy.yaml" "${verify_archive[@]}" <<< "${nodes}") || \
    die 'managed-upgrade receipt/journal/current-fence proof failed'
  QUIESCED_DAEMONSET_UID=$(jq -er '.daemonSetUid' <<< "${proof}")
  QUIESCED_DAEMONSET_GENERATION=$(jq -er '.daemonSetGeneration' <<< "${proof}")
  CONFIG_TRANSITION_JSON=$(jq -c '.configTransition // null' <<< "${proof}")
  if [[ "${CONFIG_TRANSITION_JSON}" != null ]]; then
    CONFIG_TRANSITION_ID=$(jq -er '.transitionId' <<< "${CONFIG_TRANSITION_JSON}")
    CONFIG_ARCHIVE_DIR=$(jq -r '.archiveDir // empty' <<< "${CONFIG_TRANSITION_JSON}")
    CONFIG_MAINTENANCE_AUTHORIZED=true
    DESTRUCTIVE_IDS=$(jq -c '.destructiveIds' <<< "${CONFIG_TRANSITION_JSON}")
    RETIRED_IDS=$(jq -c '.retiredIds // []' <<< "${CONFIG_TRANSITION_JSON}")
  fi
  MANAGED_UPGRADE_AUTHORIZED=true
  log "resuming prepare-policy transaction ${attempt} for quiesced DaemonSet ${QUIESCED_DAEMONSET_UID}"
}

assert_no_conflicting_fences() {
  local nodes=$1 anchors locals
  anchors=$(mode_lock_anchor_records <<< "${nodes}")
  locals=$(mode_lock_local_records <<< "${nodes}")
  if [[ $(jq 'length' <<< "${anchors}") -gt 0 ]]; then
    jq -e --arg mode "${MODE}" --arg uid "${CLUSTER_UID}" '
      length==1 and .[0].mode==$mode and .[0].clusterUid==$uid and .[0].phase==null and
      (. [0].token|type=="string" and length>0) and .[0].uid==.[0].anchorNodeUid
    ' <<< "${anchors}" >/dev/null || die "conflicting or torn cluster anchor: ${anchors}"
    local token
    token=$(jq -r '.[0].token' <<< "${anchors}")
    jq -e --arg mode "${MODE}" --arg uid "${CLUSTER_UID}" --arg token "${token}" '
      all(.[]; .mode==$mode and .clusterUid==$uid and .token==$token)
    ' <<< "${locals}" >/dev/null || die "conflicting or partial local fences: ${locals}"
  elif [[ $(jq 'length' <<< "${locals}") -ne 0 ]]; then
    die "local fences exist without a cluster anchor: ${locals}"
  fi
}

acquire_mode_lock() {
  local nodes anchors targets anchor_name anchor_uid token anchor_map local_map name
  [[ -d "${JOURNAL_DIR}" && -w "${JOURNAL_DIR}" ]] || die "journal directory must already exist and be writable: ${JOURNAL_DIR}"
  MODE_LOCK_ATTEMPT_ID=$(mode_lock_new_token)
  MODE_LOCK_JOURNAL="${JOURNAL_DIR}/integrated-${MODE_LOCK_ATTEMPT_ID}.jsonl"
  export MODE_LOCK_ATTEMPT_ID MODE_LOCK_JOURNAL
  : > "${MODE_LOCK_JOURNAL}"
  chmod 0640 "${MODE_LOCK_JOURNAL}" 2>/dev/null || true
  CAN_ROLLBACK=true

  nodes=$(latest_nodes)
  assert_no_conflicting_fences "${nodes}"
  targets=$(target_names)
  [[ $(jq 'length' <<< "${targets}") -gt 0 ]] || die "selector ${SELECTOR} matches no Nodes"
  anchors=$(mode_lock_anchor_records <<< "${nodes}")
  if [[ $(jq 'length' <<< "${anchors}") -eq 0 ]]; then
    token=$(mode_lock_new_token)
    anchor_name=$(jq -r '.[0]' <<< "${targets}")
    anchor_uid=$(jq -er --arg name "${anchor_name}" '.items[] | select(.metadata.name==$name) | .metadata.uid' <<< "${nodes}")
    anchor_map=$(mode_lock_anchor_annotation_map "${MODE}" "${token}" "${CLUSTER_UID}" "${anchor_uid}")
    mode_lock_cas_set_annotations "${anchor_name}" "${anchor_map}" anchor
  else
    token=$(jq -r '.[0].token' <<< "${anchors}")
    anchor_name=$(jq -r '.[0].name' <<< "${anchors}")
    anchor_uid=$(jq -r '.[0].uid' <<< "${anchors}")
    mode_lock_cas_set_annotations "${anchor_name}" \
      "$(mode_lock_anchor_annotation_map "${MODE}" "${token}" "${CLUSTER_UID}" "${anchor_uid}")" anchor
  fi

  nodes=$(latest_nodes)
  mode_lock_assert_single_anchor "${nodes}" "${MODE}" "${CLUSTER_UID}" "${token}" || die 'post-CAS anchor uniqueness check failed'
  local_map=$(mode_lock_local_annotation_map "${MODE}" "${token}" "${CLUSTER_UID}")
  while IFS= read -r name; do
    mode_lock_cas_set_annotations "${name}" "${local_map}" target
  done < <(jq -r '.[]' <<< "${targets}")
  nodes=$(latest_nodes)
  mode_lock_assert_single_anchor "${nodes}" "${MODE}" "${CLUSTER_UID}" "${token}" || die 'anchor changed during target fencing'
  mode_lock_assert_targets "${nodes}" "${targets}" "${MODE}" "${CLUSTER_UID}" "${token}" || die 'target fence verification failed'

  EXPECTED_LOCK_TOKEN=${token}
  EXPECTED_ANCHOR_NAME=${anchor_name}
  EXPECTED_ANCHOR_UID=${anchor_uid}
  export EXPECTED_LOCK_TOKEN EXPECTED_ANCHOR_NAME EXPECTED_ANCHOR_UID
  LOCKED_TARGETS=${targets}
  export LOCKED_TARGETS
  log "mode lock verified: anchor=${anchor_name} targets=$(jq -r 'join(",")' <<< "${targets}")"
}

on_exit() {
  local status=$?
  if ((status != 0)) && [[ "${CAN_ROLLBACK}" == true ]]; then
    set +e
    mode_lock_rollback_attempt
  fi
  if [[ -n "${AUTO_RUNTIME_PROOF:-}" ]]; then
    rm -f -- "${AUTO_RUNTIME_PROOF}"
  fi
  return "${status}"
}
trap on_exit EXIT

verify_live_policy() {
  local cm live canonical annotation
  cm=$(kubectl get configmap primus-safe-fault -n "${NAMESPACE}" --request-timeout=15s -o json) || die 'live primus-safe-fault ConfigMap is missing'
  annotation=$(jq -r '.metadata.annotations["primus-safe.hygon.com/script-policy-digest"] // empty' <<< "${cm}")
  [[ "${annotation}" == "${POLICY_DIGEST}" ]] || die "live policy annotation mismatch: ${annotation:-missing}"
  canonical=$(jq -cS '.policies' "${MODULE_DIR}/config/fault-policy.yaml")
  live=$(jq -cS '
    .data | with_entries(.value |= fromjson) |
    with_entries(select((.value.id|type)=="string" and (.value.id|test("^(00[1-9]|01[0-5]|1(0[1-9]|1[0-9]|2[0-5])|20[1-9]|21[01]|30[1-9])$"))))
  ' <<< "${cm}")
  [[ "${live}" == "${canonical}" ]] || die 'live flat 60-entry policy differs from the canonical Node Agent policy'
}

verify_resource_manager() {
  kubectl rollout status deployment/"${RESOURCE_MANAGER}" -n "${NAMESPACE}" --timeout=5m >/dev/null
  local deployment
  deployment=$(kubectl get deployment "${RESOURCE_MANAGER}" -n "${NAMESPACE}" -o json)
  jq -e '
    (.status.observedGeneration // 0) >= .metadata.generation and
    (.status.availableReplicas // 0) >= (.spec.replicas // 1)
  ' <<< "${deployment}" >/dev/null || die "resource-manager ${RESOURCE_MANAGER} is not Available at its current generation"
  RM_UID=$(jq -er '.metadata.uid' <<< "${deployment}")
  RM_GENERATION=$(jq -er '.metadata.generation|tostring' <<< "${deployment}")
  export RM_UID RM_GENERATION
}

quiesce_agent() {
  local daemonset daemonset_rv deadline count pods delete_result current current_uid
  if ! daemonset=$(kubectl get daemonset "${RESOURCE_NAME}" -n "${NAMESPACE}" -o json 2>/dev/null); then
    [[ "${MANAGED_UPGRADE_AUTHORIZED}" == true || -z "${QUIESCED_DAEMONSET_UID}" ]] || \
      die 'the compatible DaemonSet disappeared outside this prepare-policy attempt'
  else
    QUIESCED_DAEMONSET_UID=$(jq -er '.metadata.uid' <<< "${daemonset}")
    QUIESCED_DAEMONSET_GENERATION=$(jq -er '.metadata.generation|tostring' <<< "${daemonset}")
    daemonset_rv=$(jq -er '.metadata.resourceVersion' <<< "${daemonset}")
    log 'quiescing the old integrated Node Agent before policy publication'
    delete_result=$(python3 "${MODULE_DIR}/hack/kubectl_delete_uid.py" \
      --resource daemonset --namespace "${NAMESPACE}" --name "${RESOURCE_NAME}" \
      --uid "${QUIESCED_DAEMONSET_UID}" --resource-version "${daemonset_rv}" \
      --propagation-policy Foreground --timeout-seconds 30) || \
      die 'the integrated DaemonSet changed UID or resourceVersion before preconditioned deletion'
    log "UID/resourceVersion-preconditioned DaemonSet delete result: ${delete_result}"
    deadline=$((SECONDS+180))
    while :; do
      current=$(kubectl get daemonset "${RESOURCE_NAME}" -n "${NAMESPACE}" --ignore-not-found -o json)
      [[ -n "${current}" ]] || break
      current_uid=$(jq -er '.metadata.uid' <<< "${current}")
      [[ "${current_uid}" == "${QUIESCED_DAEMONSET_UID}" ]] || \
        die 'a replacement integrated DaemonSet appeared while the captured UID was being deleted; it was preserved'
      ((SECONDS < deadline)) || die 'timed out waiting for the UID-preconditioned DaemonSet deletion'
      sleep 2
    done
  fi
  deadline=$((SECONDS+180))
  while :; do
    pods=$(kubectl get pods -A --request-timeout=30s -o json)
    count=$(jq --arg name "${RESOURCE_NAME}" '
      [.items[] |
       ([.spec.containers[]?.env[]? |
         select(.name=="DEPLOYMENT_MODE" and (.value=="standalone" or .value=="integrated")) | .value]) as $modes |
       select(.spec.serviceAccountName==$name or .metadata.labels["app.kubernetes.io/name"]==$name or
              .metadata.labels["app.kubernetes.io/managed-by"]=="primus-node-agent-standalone" or
              .metadata.labels["app.kubernetes.io/managed-by"]=="primus-node-agent-integrated" or
              (($modes|length)>0 and any(.spec.containers[]?;
                ((.image // "")|test("(^|[/_-])node-agent([:@_-]|$)")) or
                (([(.command // [])[]?,(.args // [])[]?]|join(" "))|contains("/opt/primus-safe/node-agent")))))] | length
    ' <<< "${pods}")
    [[ "${count}" == 0 ]] && break
    ((SECONDS < deadline)) || die 'timed out waiting for old Node Agent Pods, including Terminating Pods'
    sleep 2
  done
}

write_managed_upgrade_receipt() {
  local phase=$1
  python3 - "${MANAGED_UPGRADE_RECEIPT}" "${phase}" "${MODE_LOCK_ATTEMPT_ID}" \
    "${CLUSTER_UID}" "${NAMESPACE}" "${POLICY_DIGEST}" "${CONFIG_REVISION}" \
    "${RESOURCE_NAME}" "${EXPECTED_LOCK_TOKEN}" "${EXPECTED_ANCHOR_NAME}" \
    "${EXPECTED_ANCHOR_UID}" "${QUIESCED_DAEMONSET_UID}" \
    "${QUIESCED_DAEMONSET_GENERATION}" "${LOCKED_TARGETS}" \
    "${CONFIG_TRANSITION_JSON}" <<'PY'
import json, os, sys, tempfile
(path, phase, attempt, cluster_uid, namespace, policy, revision, resource,
 token, anchor, anchor_uid, ds_uid, ds_generation, targets_raw, config_transition_raw) = sys.argv[1:]
value = {
    "schemaVersion": "primus-safe.node-agent.integrated-upgrade/v1",
    "phase": phase,
    "attemptId": attempt,
    "clusterUid": cluster_uid,
    "namespace": namespace,
    "policyDigest": policy,
    "configRevision": revision,
    "resourceName": resource,
    "lockToken": token,
    "anchorName": anchor,
    "anchorUid": anchor_uid,
    "quiescedDaemonSetUid": ds_uid,
    "quiescedDaemonSetGeneration": ds_generation,
    "targetNodes": json.loads(targets_raw),
    "configTransition": json.loads(config_transition_raw),
}
directory = os.path.dirname(os.path.abspath(path))
fd, temporary = tempfile.mkstemp(prefix=".integrated-upgrade-", dir=directory)
try:
    os.fchmod(fd, 0o640)
    with os.fdopen(fd, "w", encoding="utf-8") as stream:
        json.dump(value, stream, sort_keys=True, separators=(",", ":"))
        stream.write("\n"); stream.flush(); os.fsync(stream.fileno())
    os.replace(temporary, path)
    descriptor = os.open(directory, os.O_RDONLY)
    try: os.fsync(descriptor)
    finally: os.close(descriptor)
finally:
    if os.path.exists(temporary): os.unlink(temporary)
PY
}

consume_managed_upgrade_receipt() {
  [[ -f "${MANAGED_UPGRADE_RECEIPT}" && ! -L "${MANAGED_UPGRADE_RECEIPT}" ]] || return 0
  python3 - "${MANAGED_UPGRADE_RECEIPT}" "${CLUSTER_UID}" <<'PY'
import json, os, sys, tempfile
path, uid = sys.argv[1:]
with open(path, encoding="utf-8") as stream: value=json.load(stream)
if value.get("phase") != "ready": raise SystemExit(0)
if value.get("clusterUid") != uid: raise SystemExit("receipt cluster UID changed")
value["phase"]="consumed"
directory=os.path.dirname(os.path.abspath(path)); fd,tmp=tempfile.mkstemp(prefix=".integrated-upgrade-",dir=directory)
try:
    os.fchmod(fd,0o640)
    with os.fdopen(fd,"w",encoding="utf-8") as stream:
        json.dump(value,stream,sort_keys=True,separators=(",",":")); stream.write("\n"); stream.flush(); os.fsync(stream.fileno())
    os.replace(tmp,path)
    descriptor=os.open(directory,os.O_RDONLY)
    try: os.fsync(descriptor)
    finally: os.close(descriptor)
finally:
    if os.path.exists(tmp): os.unlink(tmp)
PY
}

apply_policy_only() {
  command -v helm >/dev/null 2>&1 || die 'helm is required for prepare-policy'
  [[ -d "${PARENT_CHART}" && -r "${PARENT_VALUES}" ]] || die 'prepare-policy requires readable --parent-chart and --parent-values'
  local rendered existing desired uid rv patch digest_path
  existing=$(kubectl get configmap primus-safe-fault -n "${NAMESPACE}" --ignore-not-found -o json)
  [[ -n "${existing}" ]] || die 'parent Helm-owned primus-safe-fault ConfigMap must already exist'
  jq -e --arg release "${PARENT_RELEASE}" --arg namespace "${NAMESPACE}" '
    .metadata.labels["app.kubernetes.io/managed-by"]=="Helm" and
    .metadata.annotations["meta.helm.sh/release-name"]==$release and
    .metadata.annotations["meta.helm.sh/release-namespace"]==$namespace and .metadata.deletionTimestamp==null
  ' <<< "${existing}" >/dev/null || die 'refusing to overwrite primus-safe-fault without exact parent Helm ownership'
  rendered=$(mktemp)
  helm template "${PARENT_RELEASE}" "${PARENT_CHART}" -n "${NAMESPACE}" -f "${PARENT_VALUES}" \
    --show-only templates/configmap/fault.yaml > "${rendered}"
  grep -q "${POLICY_DIGEST}" "${rendered}" || die 'rendered parent policy does not carry the canonical digest'
  desired=$(kubectl create --dry-run=client -f "${rendered}" -o json) || die 'cannot decode the rendered parent policy ConfigMap'
  [[ $(jq -r '.kind+"/"+.metadata.name' <<< "${desired}") == ConfigMap/primus-safe-fault ]] || die 'parent policy render produced an unexpected object'
  uid=$(jq -er '.metadata.uid' <<< "${existing}")
  rv=$(jq -er '.metadata.resourceVersion' <<< "${existing}")
  digest_path='/metadata/annotations/primus-safe.hygon.com~1script-policy-digest'
  patch=$(jq -cn --arg uid "${uid}" --arg rv "${rv}" --arg path "${digest_path}" --arg digest "${POLICY_DIGEST}" \
    --argjson data "$(jq -c '.data' <<< "${desired}")" '
    [{op:"test",path:"/metadata/uid",value:$uid},{op:"test",path:"/metadata/resourceVersion",value:$rv},
     {op:"replace",path:"/data",value:$data},{op:"add",path:$path,value:$digest}]')
  kubectl patch configmap primus-safe-fault -n "${NAMESPACE}" --type=json -p "${patch}" --request-timeout=15s >/dev/null || \
    die 'parent policy ConfigMap UID/resourceVersion CAS failed'
  rm -f -- "${rendered}"
  verify_live_policy
}

render_override_values() {
  local output=$1 selector_key=${SELECTOR%%=*} selector_value=${SELECTOR#*=}
  python3 - "${output}" "${selector_key}" "${selector_value}" <<'PY'
import json, os, sys
path, selector_key, selector_value = sys.argv[1:]
value = {"node_agent": {
    "deployment_mode": "integrated",
    "expected_cluster_uid": os.environ["CLUSTER_UID"],
    "lock_token": os.environ["EXPECTED_LOCK_TOKEN"],
    "anchor_name": os.environ["EXPECTED_ANCHOR_NAME"],
    "anchor_uid": os.environ["EXPECTED_ANCHOR_UID"],
    "script_policy_digest": os.environ["POLICY_DIGEST"],
    "config_transition_id": os.environ.get("CONFIG_TRANSITION_ID", ""),
    "node_selector": {selector_key: selector_value},
    "image_reference": os.environ["IMAGE"],
    "image_pull_policy": os.environ["IMAGE_PULL_POLICY"],
    "image_pull_secret": os.environ.get("IMAGE_PULL_SECRET", ""),
    "rdma_name": os.environ["RDMA_NAME"],
    "state_root": os.environ["STATE_ROOT"],
    "log_root": os.environ["STATE_ROOT"],
}}
with open(path, "x", encoding="utf-8") as stream:
    json.dump(value, stream, sort_keys=True)
    stream.write("\n")
PY
}

rollout_agent() {
  command -v helm >/dev/null 2>&1 || die 'helm is required to install the integrated chart'
  [[ -d "${NODE_AGENT_CHART}" && -r "${NODE_AGENT_VALUES}" ]] || die 'install requires --chart and --values'
  validate_rollout_inputs
  local overrides live_config installed_revision installed_transition helm_log
  local pods actual_nodes actual_count expected_count pod version_output observed_version=''
  overrides=$(mktemp)
  rm -f -- "${overrides}"
  export CLUSTER_UID POLICY_DIGEST CONFIG_TRANSITION_ID IMAGE IMAGE_PULL_POLICY IMAGE_PULL_SECRET RDMA_NAME STATE_ROOT
  render_override_values "${overrides}"
  CAN_ROLLBACK=false
  # Recheck immediately before Helm can create Pods. The earlier command-level
  # check prevents any lock, quiesce, policy, or workload mutation when the
  # configured Secret is missing; this closes replacement/deletion races.
  validate_image_pull_secret
  helm_log="${JOURNAL_DIR}/helm-node-agent-${ATTEMPT_ID}.log"
  : > "${helm_log}"
  chmod 0640 "${helm_log}"
  if ! helm upgrade --install "${NODE_AGENT_RELEASE}" "${NODE_AGENT_CHART}" -n "${NAMESPACE}" \
      -f "${NODE_AGENT_VALUES}" -f "${overrides}" --atomic --wait --timeout 25m >"${helm_log}" 2>&1; then
    die "integrated Helm rollout failed; log=${helm_log}"
  fi
  rm -f -- "${overrides}"
  verify_agent_rollout
}

agent_pod_projection() {
  jq -cS '[.items[] | {name:.metadata.name,uid:.metadata.uid,node:.spec.nodeName,start:.status.startTime,
    container:(.status.containerStatuses[] | select(.name=="node-agent") | {containerID,imageID,restartCount})}] | sort_by(.node)'
}

verify_agent_rollout() {
  local live_config installed_revision installed_transition pods actual_nodes actual_count expected_count pod version_output observed_version=''
  live_config=$(kubectl get configmap "${RESOURCE_NAME}" -n "${NAMESPACE}" -o json)
  installed_revision=$(jq -r '.metadata.annotations["primus-safe.hygon.com/config-revision"] // empty' <<< "${live_config}")
  [[ "${installed_revision}" == "${CONFIG_REVISION}" ]] || die 'Helm rollout published the wrong config revision'
  installed_transition=$(jq -r '.metadata.annotations["primus-safe.hygon.com/config-transition-id"] // empty' <<< "${live_config}")
  [[ "${installed_transition}" == "${CONFIG_TRANSITION_ID}" ]] || \
    die 'Helm rollout did not preserve the staged config-transition identity'
  kubectl rollout status daemonset/"${RESOURCE_NAME}" -n "${NAMESPACE}" --timeout=2m
  pods=$(kubectl get pods -n "${NAMESPACE}" -l app.kubernetes.io/name="${RESOURCE_NAME}" -o json)
  actual_nodes=$(jq -c '[.items[].spec.nodeName] | sort' <<< "${pods}")
  actual_count=$(jq '.items|length' <<< "${pods}")
  expected_count=$(jq 'length' <<< "${FROZEN_TARGETS}")
  [[ "${actual_count}" -eq "${expected_count}" && "${actual_nodes}" == "${FROZEN_TARGETS}" ]] || \
    die "rollout Pod Node set differs from frozen preflight targets: expected=${FROZEN_TARGETS}, actual=${actual_nodes}"
  # The runtime probe executes --version on every selected node. Bind each
  # running container to that exact image ID before trusting its binary proof.
  python3 "${MODULE_DIR}/hack/verify_rollout_image.py" "${RUNTIME_PROOF}" <<< "${pods}" || \
    die 'running container image differs from verified per-node binary probe'
  if kubectl auth can-i create pods --subresource=exec -n "${NAMESPACE}" --quiet; then
  while IFS= read -r pod; do
    version_output=$(kubectl exec -n "${NAMESPACE}" "${pod}" -- \
      /opt/primus-safe/node-agent/node_agent --version 2>/dev/null) || \
      die "cannot read Node Agent binary version from ${pod}"
    [[ -n "${version_output}" ]] || die "${pod} returned an empty Node Agent binary version"
    if [[ -z "${observed_version}" ]]; then
      observed_version=${version_output}
    else
      [[ "${version_output}" == "${observed_version}" ]] || \
        die "Node Agent Pods run different binary versions: expected=${observed_version}, ${pod}=${version_output}"
    fi
  done < <(jq -r '.items[].metadata.name' <<< "${pods}")
  log "all Node Agent Pods report the same binary version: ${observed_version}"

  else
    log 'binary versions verified by per-node probes and exact running image IDs; pods/exec permission is not required'
  fi

  local pods_file first_sample second_sample first_time freshness_window poll_deadline
  local second_deadline current_projection sealed_projection
  pods_file=$(mktemp "${JOURNAL_DIR}/.pods.XXXXXX")
  printf '%s\n' "${pods}" > "${pods_file}"
  poll_deadline=$((SECONDS+900))
  while ! first_sample=$(python3 "${MODULE_DIR}/hack/monitor_freshness.py" --state-root "${STATE_ROOT}" \
      --nodes-json "${FROZEN_TARGETS}" --pods-json "${pods_file}" --monitors "${MODULE_DIR}/config/monitors.yaml" \
      --revision "${CONFIG_REVISION}" 2>/dev/null); do
    ((SECONDS < poll_deadline)) || die 'timed out waiting for every enabled monitor to produce a fresh explicit result'
    sleep 10
    pods=$(kubectl get pods -n "${NAMESPACE}" -l app.kubernetes.io/name="${RESOURCE_NAME}" -o json)
    printf '%s\n' "${pods}" > "${pods_file}"
  done
  first_time=$(date +%Y-%m-%dT%H:%M:%S%:z)
  sealed_projection=$(agent_pod_projection <<< "${pods}")
  freshness_window=$(python3 - "${MODULE_DIR}/config/monitors.yaml" <<'PYFRESH'
import json,re,sys
with open(sys.argv[1], encoding='utf-8') as source:
    monitors=json.load(source)['monitors']
window=0
for monitor in monitors.values():
    if monitor.get('toggle') != 'on':
        continue
    schedule=re.fullmatch(r'@every ([0-9]+)s', monitor['cronjob'])
    if not schedule:
        raise SystemExit('unsupported freshness schedule: '+monitor['cronjob'])
    window=max(window,int(schedule[1])+int(monitor.get('timeoutSecond',300))+30)
print(window)
PYFRESH
  ) || die 'cannot derive monitor freshness window'
  log "first monitor sample passed; waiting ${freshness_window}s for independent results"
  sleep "${freshness_window}"
  second_deadline=$((SECONDS+300))
  while :; do
    pods=$(kubectl get pods -n "${NAMESPACE}" -l app.kubernetes.io/name="${RESOURCE_NAME}" -o json)
    current_projection=$(agent_pod_projection <<< "${pods}")
    [[ "${current_projection}" == "${sealed_projection}" ]] || die 'a Pod restarted or changed runtime identity between monitor samples'
    printf '%s\n' "${pods}" > "${pods_file}"
    if second_sample=$(python3 "${MODULE_DIR}/hack/monitor_freshness.py" --state-root "${STATE_ROOT}" \
        --nodes-json "${FROZEN_TARGETS}" --pods-json "${pods_file}" --monitors "${MODULE_DIR}/config/monitors.yaml" \
        --revision "${CONFIG_REVISION}" --since "${first_time}" 2>/dev/null); then
      break
    fi
    ((SECONDS < second_deadline)) || die 'timed out waiting for the second monitor sample to become transactionally quiescent'
    sleep 5
  done
  rm -f -- "${pods_file}"
  log "monitor samples passed: first=$(jq -r .sampleSha256 <<< "${first_sample}") second=$(jq -r .sampleSha256 <<< "${second_sample}")"

  log 'integrated rollout completed; execution and Condition writes are protected only by the mode lock'
}

[[ -d "${STATE_ROOT}" && -w "${STATE_ROOT}" && ! -L "${STATE_ROOT}" ]] || \
  die "state root must be an existing writable non-symlink shared directory: ${STATE_ROOT}"
[[ -d "${JOURNAL_DIR}" && -w "${JOURNAL_DIR}" && ! -L "${JOURNAL_DIR}" ]] || \
  die "journal root must be an existing writable non-symlink directory: ${JOURNAL_DIR}"
FROZEN_TARGETS=$(target_nodes | jq -c '[.items[].metadata.name] | sort')
[[ $(jq 'length' <<< "${FROZEN_TARGETS}") -gt 0 ]] || die "selector ${SELECTOR} matches no Nodes"
export FROZEN_TARGETS
load_live_agent_config

case "${COMMAND}" in
  verify-existing)
    assert_no_legacy_state
    nodes=$(latest_nodes)
    assert_no_conflicting_fences "${nodes}"
    anchors=$(mode_lock_anchor_records <<< "${nodes}")
    [[ $(jq 'length' <<< "${anchors}") == 1 ]] || die 'existing rollout requires one mode-lock anchor'
    token=$(jq -er '.[0].token' <<< "${anchors}")
    mode_lock_assert_single_anchor "${nodes}" "${MODE}" "${CLUSTER_UID}" "${token}" || die 'existing anchor verification failed'
    mode_lock_assert_targets "${nodes}" "${FROZEN_TARGETS}" "${MODE}" "${CLUSTER_UID}" "${token}" || die 'existing target fence verification failed'
    verify_live_policy
    verify_resource_manager
    validate_image_lookup_reference
    prepare_runtime_proof
    validate_rollout_inputs
    validate_image_pull_secret
    validate_config_state_for_rollout
    verify_agent_rollout
    ;;
  preflight)
    validate_image_pull_secret
    assert_no_legacy_state
    assert_no_conflicting_fences "$(latest_nodes)"
    verify_live_policy
    verify_resource_manager
    log "preflight passed for cluster UID ${CLUSTER_UID}; no changes made"
    ;;
  prepare-policy)
    # The policy phase is mutating (it can quiesce the old Agent and update the
    # parent policy), so validate the eventual image before acquiring a lock or
    # touching either workload.
    validate_image_reference
    validate_image_pull_secret
    assert_no_legacy_state
    assert_no_conflicting_fences "$(latest_nodes)"
    if [[ $(jq 'length' <<< "${DESTRUCTIVE_IDS}") -gt 0 && "${CONFIG_MAINTENANCE_AUTHORIZED}" != true ]]; then
      [[ "${MAINTENANCE}" == true && -n "${CONFIRM_UID}" ]] || \
        die "destructive integrated config IDs $(jq -r 'join(",")' <<< "${DESTRUCTIVE_IDS}") require --maintenance --confirm ${CLUSTER_UID}"
      [[ "${CONFIRM_UID}" == "${CLUSTER_UID}" ]] || die 'maintenance confirmation UID differs from kube-system UID'
    elif [[ "${MAINTENANCE}" == true || -n "${CONFIRM_UID}" ]]; then
      [[ "${CONFIG_MAINTENANCE_AUTHORIZED}" == true ]] || \
        die '--maintenance/--confirm are accepted only for a destructive config transition'
    fi
    acquire_mode_lock
    initialize_config_transition
    if [[ -n "${QUIESCED_DAEMONSET_UID}" ]]; then
      # Durable intent is written before deleting the DaemonSet. If deletion,
      # policy apply, or the final receipt write fails, a rerun can prove and
      # resume this exact attempt instead of deadlocking on retained Faults.
      write_managed_upgrade_receipt intent
    fi
    # From this point the exact lock/targets/old DaemonSet are durable. A
    # failure is resumed from the receipt instead of rolling back its fence.
    CAN_ROLLBACK=false
    quiesce_agent
    prepare_config_transition_state
    if [[ -n "${QUIESCED_DAEMONSET_UID}" && "${CONFIG_CHANGED}" == true ]]; then
      # Advance the same durable intent only after every persistent-state gate
      # and reset has completed. A crash here remains resumable as intent.
      write_managed_upgrade_receipt intent
    fi
    apply_policy_only
    if [[ -n "${QUIESCED_DAEMONSET_UID}" ]]; then
      write_managed_upgrade_receipt ready
    else
      write_managed_upgrade_receipt invalidated
    fi
    log 'policy phase complete; install/upgrade the parent release before running install'
    ;;
  node-agent-only)
    # Required zero-change rejection barrier: all parent-side checks happen
    # before lock acquisition or Helm operations.
    assert_no_legacy_state
    assert_no_conflicting_fences "$(latest_nodes)"
    verify_live_policy
    verify_resource_manager
    validate_image_lookup_reference
    prepare_runtime_proof
    validate_rollout_inputs
    validate_image_pull_secret
    validate_config_state_for_rollout
    acquire_mode_lock
    # The preflight observations are not a write fence. Refresh every parent
    # dependency after the cluster-wide lock is held so a policy rollout or a
    # resource-manager replacement cannot slip between validation and Helm.
    verify_live_policy
    verify_resource_manager
    validate_rollout_inputs
    validate_config_state_for_rollout
    rollout_agent
    consume_managed_upgrade_receipt
    ;;
  install)
    assert_no_legacy_state
    assert_no_conflicting_fences "$(latest_nodes)"
    verify_live_policy
    verify_resource_manager
    validate_image_lookup_reference
    prepare_runtime_proof
    validate_rollout_inputs
    validate_image_pull_secret
    validate_config_state_for_rollout
    acquire_mode_lock
    # Refresh parent and image proof after lock acquisition so a policy rollout
    # or resource-manager replacement cannot slip between validation and Helm.
    verify_live_policy
    verify_resource_manager
    validate_rollout_inputs
    validate_config_state_for_rollout
    CAN_ROLLBACK=false
    rollout_agent
    consume_managed_upgrade_receipt
    ;;
  *) usage; die "unsupported command: ${COMMAND}" ;;
esac
