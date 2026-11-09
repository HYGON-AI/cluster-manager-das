#!/usr/bin/env bash

set -Eeuo pipefail
umask 0027

readonly HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
# shellcheck source=lib/common.sh
source "${HERE}/lib/common.sh"

ENV_FILE="${HERE}/node-agent.env"
WEBHOOK_ENV_FILE=''
DRY_RUN=false
MAINTENANCE_RECEIPT=''
CONFIRM_UID=''

usage() {
  cat <<'EOF'
Usage: ./install.sh [--env PATH] [--webhook-env PATH] [--dry-run]
                    [--maintenance-receipt PATH --confirm KUBE_SYSTEM_UID]

The installer never creates a Namespace or host directory. --dry-run performs
all read-only checks and manifest validation but does not acquire fencing or
apply Kubernetes objects.
Webhook delivery is disabled unless --webhook-env PATH is explicitly supplied.
EOF
}

while (($#)); do
  case "$1" in
    --env) [[ $# -ge 2 ]] || die '--env requires a path'; ENV_FILE=$2; shift 2 ;;
    --webhook-env) [[ $# -ge 2 ]] || die '--webhook-env requires a path'; WEBHOOK_ENV_FILE=$2; shift 2 ;;
    --maintenance-receipt) [[ $# -ge 2 ]] || die '--maintenance-receipt requires a path'; MAINTENANCE_RECEIPT=$2; shift 2 ;;
    --confirm) [[ $# -ge 2 ]] || die '--confirm 后必须填写 kube-system UID'; CONFIRM_UID=$2; shift 2 ;;
    --dry-run) DRY_RUN=true; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown argument: $1" ;;
  esac
done

require_commands kubectl jq sha256sum python3 sort paste sed awk stat grep
load_env_file "${ENV_FILE}" node
validate_node_env
validate_config_bundle

[[ -n "$(kubectl config current-context 2>/dev/null)" ]] || die 'kubectl has no current context'
kubectl get namespace "${NAMESPACE}" --request-timeout=15s >/dev/null 2>&1 || die "namespace does not exist: ${NAMESPACE}"
EXPECTED_CLUSTER_UID=$(cluster_uid)
export EXPECTED_CLUSTER_UID
log "context=$(kubectl config current-context), clusterUID=${EXPECTED_CLUSTER_UID}, namespace=${NAMESPACE}"

for check in 'get nodes' 'patch nodes' 'update nodes' 'update nodes/status'; do
  verb=${check%% *}; resource=${check#* }
  [[ $(kubectl auth can-i "${verb}" "${resource}" --all-namespaces) == yes ]] || die "current identity cannot ${verb} ${resource}"
done

[[ -d "${HOST_STATE_ROOT}" ]] || die "shared state/log directory does not exist: ${HOST_STATE_ROOT}"
[[ -w "${HOST_STATE_ROOT}" ]] || die "shared state/log directory is not writable; prepare it manually: ${HOST_STATE_ROOT}"

all_nodes=$(latest_nodes_json)
targets=$(target_nodes_json)
target_count=$(jq '.items|length' <<< "${targets}")
(( target_count > 0 )) || die "selector $(selector_string) matches no Nodes"
target_names=$(jq -c '[.items[].metadata.name] | sort' <<< "${targets}")
log "selected ${target_count} Node(s): $(jq -r 'join(", ")' <<< "${target_names}")"

anchor_records=$(mode_lock_anchor_records <<< "${all_nodes}")
anchor_count=$(jq 'length' <<< "${anchor_records}")
local_records=$(mode_lock_local_records <<< "${all_nodes}")
anchor_is_new=false
case "${anchor_count}" in
  0)
    [[ $(jq 'length' <<< "${local_records}") -eq 0 ]] || die 'orphan local fences exist without an anchor; run recover-mode-lock.sh'
    EXPECTED_ANCHOR_NODE_NAME=$(jq -er '[.items[].metadata.name] | sort | .[0]' <<< "${all_nodes}")
    EXPECTED_ANCHOR_NODE_UID=$(jq -er --arg n "${EXPECTED_ANCHOR_NODE_NAME}" '.items[]|select(.metadata.name==$n)|.metadata.uid' <<< "${all_nodes}")
    EXPECTED_LOCK_TOKEN=$(new_uuid)
    anchor_is_new=true
    ;;
  1)
    mode_lock_assert_single_anchor "${all_nodes}" standalone "${EXPECTED_CLUSTER_UID}" || die 'the existing anchor is incomplete, belongs to another mode/cluster, or has an invalid UID'
    EXPECTED_ANCHOR_NODE_NAME=$(jq -r '.[0].name' <<< "${anchor_records}")
    EXPECTED_ANCHOR_NODE_UID=$(jq -r '.[0].anchorNodeUid' <<< "${anchor_records}")
    EXPECTED_LOCK_TOKEN=$(jq -r '.[0].token' <<< "${anchor_records}")
    jq -e --arg mode standalone --arg uid "${EXPECTED_CLUSTER_UID}" --arg token "${EXPECTED_LOCK_TOKEN}" '
      all(.[]; .mode==$mode and .clusterUid==$uid and .token==$token)
    ' <<< "${local_records}" >/dev/null || die 'local fencing annotations conflict with the reusable anchor; run recovery/migration'
    ;;
  *) die "multiple anchor records exist (${anchor_count}); no mutation was made" ;;
esac
export EXPECTED_ANCHOR_NODE_NAME EXPECTED_ANCHOR_NODE_UID EXPECTED_LOCK_TOKEN
log "fence candidate: anchor=${EXPECTED_ANCHOR_NODE_NAME}/${EXPECTED_ANCHOR_NODE_UID}, token=${EXPECTED_LOCK_TOKEN}, new=${anchor_is_new}"

# Block Helm/integrated/renamed copies before any mutation.
daemonsets=$(kubectl get daemonsets.apps -A --request-timeout=30s -o json)
conflicting_ds=$(jq -c --arg name "${RESOURCE_NAME}" --arg ns "${NAMESPACE}" --arg manager "${MANAGED_BY}" '
  [.items[] |
   ([.spec.template.spec.containers[]?.env[]? |
      select(.name=="DEPLOYMENT_MODE" and (.value=="standalone" or .value=="integrated")) | .value]) as $modes |
   select(.metadata.name==$name or
          .metadata.labels["app.kubernetes.io/name"]==$name or
          .metadata.labels["app.kubernetes.io/managed-by"]==$manager or
          (($modes|length)>0 and any(.spec.template.spec.containers[]?;
            (.image|test("(^|[/_-])node-agent([:@_-]|$)")) or
            (([.command[]?,.args[]?]|join(" "))|contains("/opt/primus-safe/node-agent"))))) |
   select(.metadata.name!=$name or .metadata.namespace!=$ns or
          .metadata.labels["app.kubernetes.io/managed-by"]!=$manager or
          .metadata.labels["app.kubernetes.io/name"]!=$name or
          $modes!=["standalone"]) |
   {namespace:.metadata.namespace,name:.metadata.name,
    managedBy:(.metadata.labels["app.kubernetes.io/managed-by"]//""),modes:$modes}]
' <<< "${daemonsets}")
[[ $(jq 'length' <<< "${conflicting_ds}") -eq 0 ]] || die "conflicting Node Agent DaemonSet found: ${conflicting_ds}"

for descriptor in \
  "configmap/${RESOURCE_NAME} ${NAMESPACE}" \
  "secret/${RESOURCE_NAME}-webhook ${NAMESPACE}" \
  "serviceaccount/${RESOURCE_NAME} ${NAMESPACE}" \
  "clusterrole.rbac.authorization.k8s.io/${RESOURCE_NAME} _cluster" \
  "clusterrolebinding.rbac.authorization.k8s.io/${RESOURCE_NAME} _cluster"; do
  object=${descriptor% *}; object_ns=${descriptor#* }
  args=(get "${object}" --ignore-not-found -o json)
  [[ "${object_ns}" == _cluster ]] || args+=(-n "${object_ns}")
  existing=$(kubectl "${args[@]}")
  if [[ -n "${existing}" ]]; then
    [[ $(jq -r '.metadata.labels["app.kubernetes.io/managed-by"] // ""' <<< "${existing}") == "${MANAGED_BY}" ]] || die "refusing to adopt non-standalone object ${object}"
  fi
done

live_configmap=$(kubectl get configmap "${RESOURCE_NAME}" -n "${NAMESPACE}" --ignore-not-found -o json)
if [[ -n "${live_configmap}" ]]; then
  live_revision=$(jq -r '.data["bundle-revision"] // empty' <<< "${live_configmap}" | tr -d '\r\n')
  [[ -n "${live_revision}" ]] || die 'installed standalone ConfigMap has no bundle revision'
  [[ "${live_revision}" == "${CONFIG_REVISION}" ]] || \
    die "installed config revision ${live_revision} differs from source ${CONFIG_REVISION}; use update-config.sh, never install.sh, for transitions"
fi

legacy_conditions=$(jq --arg reason "${CONDITION_REASON}" '[.items[] as $n | ($n.status.conditions // [])[] | select(.type|startswith("primus-safe.")) | select((.reason // "") != $reason) | {node:$n.metadata.name,type,reason:(.reason//"")}]' <<< "${all_nodes}")
[[ $(jq 'length' <<< "${legacy_conditions}") -eq 0 ]] || die "legacy/foreign primus-safe Conditions require explicit migration: ${legacy_conditions}"
legacy_taints=$(jq --arg value "${TAINT_VALUE}" '[.items[] as $n | ($n.spec.taints // [])[] | select(.key|startswith("primus-safe.")) | select(.value!=$value or .effect!="NoSchedule") | {node:$n.metadata.name,key,value:(.value//""),effect}]' <<< "${all_nodes}")
[[ $(jq 'length' <<< "${legacy_taints}") -eq 0 ]] || die "legacy/foreign primus-safe taints require explicit migration: ${legacy_taints}"
configured_ids=$(jq -c '[.policies[].id] | unique' "${CONFIG_DIR}/fault-policy.yaml")
taint_ids=$(jq -c '[.policies[] | select(.toggle=="on" and .action=="taint") | .id] | unique' "${CONFIG_DIR}/fault-policy.yaml")
unknown_owned_conditions=$(jq --arg reason "${CONDITION_REASON}" --argjson ids "${configured_ids}" '[.items[] as $n | ($n.status.conditions // [])[] | select(.type|startswith("primus-safe.")) | select(.reason==$reason) | (.type|ltrimstr("primus-safe.")) as $id | select(($ids|index($id))==null) | {node:$n.metadata.name,type,reason}]' <<< "${all_nodes}")
[[ $(jq 'length' <<< "${unknown_owned_conditions}") -eq 0 ]] || die "owned Conditions reference IDs absent from the current 59-item config: ${unknown_owned_conditions}"
invalid_owned_taints=$(jq --arg value "${TAINT_VALUE}" --argjson ids "${taint_ids}" '[.items[] as $n | ($n.spec.taints // [])[] | select(.value==$value and .effect=="NoSchedule") | select(.key|startswith("primus-safe.")) | (.key|ltrimstr("primus-safe.")) as $id | select(($ids|index($id))==null) | {node:$n.metadata.name,key,value,effect}]' <<< "${all_nodes}")
[[ $(jq 'length' <<< "${invalid_owned_taints}") -eq 0 ]] || die "owned taints reference an absent/non-taint policy ID: ${invalid_owned_taints}"

receipt_valid=false
destructive_ids='[]'
if [[ -n "${MAINTENANCE_RECEIPT}" ]]; then
  [[ -n "${CONFIRM_UID}" ]] || die "使用 --maintenance-receipt 时必须再次执行并填写：--confirm ${EXPECTED_CLUSTER_UID}"
  assert_cluster_uid "${CONFIRM_UID}"
  [[ -f "${MAINTENANCE_RECEIPT}" && ! -L "${MAINTENANCE_RECEIPT}" ]] || die 'maintenance receipt must be a regular non-symlink file'
  destructive_ids=$(python3 "${MODULE_DIR}/hack/config_transition_guard.py" validate-receipt \
    --receipt "${MAINTENANCE_RECEIPT}" --cluster-uid "${EXPECTED_CLUSTER_UID}" --namespace "${NAMESPACE}" \
    --new-monitors "${CONFIG_DIR}/monitors.yaml" --new-policy "${CONFIG_DIR}/fault-policy.yaml") || \
    die 'maintenance receipt validation failed'
  if [[ -n "${live_configmap}" ]]; then
    receipt_id=$(jq -r '.transitionId' "${MAINTENANCE_RECEIPT}")
    live_receipt_id=$(jq -r --arg key "${ANN_PREFIX}/config-transition-id" '.metadata.annotations[$key] // empty' <<< "${live_configmap}")
    [[ "${live_receipt_id}" == "${receipt_id}" ]] || die 'live ConfigMap is not the object published by the maintenance receipt'
  fi
  active_destructive=$(jq --arg reason "${CONDITION_REASON}" --argjson ids "${destructive_ids}" '[.items[] as $n | ($n.status.conditions//[])[] | select(.reason==$reason and .status=="True") | select((.type|ltrimstr("primus-safe.")) as $id | $ids|index($id)) | {node:$n.metadata.name,type}]' <<< "${all_nodes}")
  tainted_destructive=$(jq --arg value "${TAINT_VALUE}" --argjson ids "${destructive_ids}" '[.items[] as $n | ($n.spec.taints//[])[] | select(.value==$value and .effect=="NoSchedule") | select((.key|ltrimstr("primus-safe.")) as $id | $ids|index($id)) | {node:$n.metadata.name,key}]' <<< "${all_nodes}")
  [[ $(jq 'length' <<< "${active_destructive}") -eq 0 && $(jq 'length' <<< "${tainted_destructive}") -eq 0 ]] || \
    die "maintenance receipt IDs regained active state: conditions=${active_destructive}, taints=${tainted_destructive}"
  receipt_valid=true
elif [[ -n "${CONFIRM_UID}" ]]; then
  die '--confirm 只能与 --maintenance-receipt 一起使用'
fi

state_args=(validate-state --state-root "${HOST_STATE_ROOT}" --target-nodes-json "${target_names}" \
  --revision "${CONFIG_REVISION}" --configured-ids-json "${configured_ids}" \
  --destructive-ids-json "${destructive_ids}" --include-all-state-dirs)
[[ "${receipt_valid}" == false ]] || state_args+=(--receipt-valid)

run_state_transition_guard() {
  local canonical_ds_list canonical_ds ds_uid state_pods guard_pod
  local snapshot_base snapshot_dir snapshot_archive snapshot_root temp_prefix guard_rc
  canonical_ds_list=$(jq -c --arg name "${RESOURCE_NAME}" --arg ns "${NAMESPACE}" \
    '[.items[] | select(.metadata.name==$name and .metadata.namespace==$ns)]' <<< "${daemonsets}")
  case "$(jq 'length' <<< "${canonical_ds_list}")" in
    0)
      # A first install has no trusted in-cluster reader. Its empty or
      # operator-readable retained state is checked directly. Current Agents
      # persist the complete per-node state as 0755/0644 for this path.
      python3 "${MODULE_DIR}/hack/config_transition_guard.py" "${state_args[@]}" >/dev/null
      return
      ;;
    1) canonical_ds=$(jq -c '.[0]' <<< "${canonical_ds_list}") ;;
    *) die 'multiple canonical standalone DaemonSets block the state gate' ;;
  esac

  # Keep the trusted-Pod snapshot path for upgrades from legacy 0700/0600
  # state. Export only the three state families consumed by the gate, validate
  # the tar member graph locally, then run the unchanged local Python guard.
  jq -e --arg host "${HOST_STATE_ROOT}" --arg mount /var/lib/primus-node-agent '
    (.spec.template.spec.volumes // []) as $volumes |
    (.spec.template.spec.containers // []) as $containers |
    ([ $volumes[] | select(.name=="node-agent-state" and .hostPath.path==$host and .hostPath.type=="Directory") ] | length)==1 and
    ([ $containers[] | select(.name=="node-agent" and .securityContext.runAsUser==0 and
       ([.volumeMounts[]? | select(.name=="node-agent-state" and .mountPath==$mount and ((.readOnly//false)==false))] | length)==1) ] | length)==1
  ' <<< "${canonical_ds}" >/dev/null || die 'live standalone DaemonSet does not expose the expected root-owned state-reader contract'
  [[ $(kubectl auth can-i create pods/exec -n "${NAMESPACE}") == yes ]] || \
    die "current identity cannot create pods/exec in ${NAMESPACE}; legacy or live FSM/WAL cannot be validated"

  ds_uid=$(jq -er '.metadata.uid' <<< "${canonical_ds}")
  state_pods=$(kubectl get pods -n "${NAMESPACE}" --request-timeout=30s -o json)
  guard_pod=$(jq -er --arg uid "${ds_uid}" --arg name "${RESOURCE_NAME}" '
    [.items[] |
      select((.metadata.deletionTimestamp//null)==null and .status.phase=="Running") |
      ([.metadata.ownerReferences[]? | select(.controller==true)]) as $owners |
      select(($owners|length)==1 and $owners[0].apiVersion=="apps/v1" and
             $owners[0].kind=="DaemonSet" and $owners[0].name==$name and $owners[0].uid==$uid) |
      select(any(.status.containerStatuses[]?; .name=="node-agent" and (.state.running//null)!=null)) |
      .metadata.name] | sort | .[0]
  ' <<< "${state_pods}") || die 'no running Pod owned by the exact standalone DaemonSet can read retained FSM/WAL state'

  snapshot_base=${TMPDIR:-/tmp}
  [[ -d "${snapshot_base}" && ! -L "${snapshot_base}" ]] || die "unsafe temporary directory root: ${snapshot_base}"
  snapshot_dir=$(mktemp -d "${snapshot_base%/}/primus-node-agent-state-gate.XXXXXX")
  chmod 0700 "${snapshot_dir}"
  snapshot_archive="${snapshot_dir}/state.tar"
  snapshot_root="${snapshot_dir}/root"
  cleanup_state_snapshot() {
    temp_prefix="${snapshot_base%/}/primus-node-agent-state-gate."
    if [[ -n "${snapshot_dir:-}" && "${snapshot_dir}" == "${temp_prefix}"* &&
          -d "${snapshot_dir}" && ! -L "${snapshot_dir}" ]]; then
      rm -rf -- "${snapshot_dir}"
    fi
  }
  trap cleanup_state_snapshot RETURN

  kubectl exec -n "${NAMESPACE}" "${guard_pod}" -c node-agent -- sh -ceu '
    root=$1
    [ -d "$root" ] && [ ! -L "$root" ]
    cd -P -- "$root"
    for entry in ./* ./.[!.]* ./..?*; do
      [ -e "$entry" ] || [ -L "$entry" ] || continue
      [ ! -L "$entry" ] || { echo "symlink below state root: $entry" >&2; exit 41; }
      name=${entry#./}
      case "$name" in ""|*[!A-Za-z0-9._-]*) echo "unsafe state entry: $name" >&2; exit 42;; esac
    done
    {
      find -P . -mindepth 1 -maxdepth 1 -type d -print0
      find -P . -mindepth 2 -maxdepth 3 \( \
        -path "./*/fsm" -o -path "./*/fsm/*.json" -o \
        -path "./*/pending-observation" -o -path "./*/pending-observation/*" -o \
        -path "./*/state-transition.wal" \
      \) -print0
    } | sort -zu | tar --null --verbatim-files-from --no-recursion -cf - -T -
  ' state-snapshot /var/lib/primus-node-agent > "${snapshot_archive}" || \
    die 'could not obtain a bounded read-only FSM/WAL snapshot from the trusted Node Agent Pod'
  chmod 0600 "${snapshot_archive}"
  mkdir -m 0700 "${snapshot_root}"
  python3 "${MODULE_DIR}/hack/state_snapshot_guard.py" extract \
    --archive "${snapshot_archive}" --destination "${snapshot_root}" || \
    die 'private state snapshot contains an unsafe or unexpected archive member'
  state_args[2]="${snapshot_root}"
  if python3 "${MODULE_DIR}/hack/config_transition_guard.py" "${state_args[@]}" >/dev/null; then
    guard_rc=0
  else
    guard_rc=$?
  fi
  trap - RETURN
  cleanup_state_snapshot
  return "${guard_rc}"
}

run_state_transition_guard || \
  die 'persistent FSM/WAL config-transition gate failed; use update-config.sh and its maintenance receipt'

# Kind alone is not ownership. Only the Primus-SaFE API resource is inspected;
# unrelated products and parent-only 501/502/Kubernetes Faults are retained.
if kubectl get crd faults.amd.com --ignore-not-found -o name | grep -qx 'customresourcedefinition.apiextensions.k8s.io/faults.amd.com'; then
  fault_objects=$(kubectl get faults.amd.com --request-timeout=30s -o json)
  fault_classification=$(jq -cn --argjson nodes "${all_nodes}" --argjson faults "${fault_objects}" \
    '{nodes:$nodes,faults:$faults}' |
    python3 "${MODULE_DIR}/hack/fault_ownership_guard.py" \
      --policy "${CONFIG_DIR}/fault-policy.yaml" --mode standalone-install)
  fault_blockers=$(jq -c '.owned + .ambiguous' <<< "${fault_classification}")
  [[ $(jq 'length' <<< "${fault_blockers}") -eq 0 ]] || \
    die "owned/ambiguous Node Agent Faults require explicit migration: ${fault_blockers}"
fi

if [[ -n "${IMAGE_PULL_SECRET}" ]]; then
  kubectl get secret "${IMAGE_PULL_SECRET}" -n "${NAMESPACE}" >/dev/null 2>&1 || die "IMAGE_PULL_SECRET does not exist in ${NAMESPACE}: ${IMAGE_PULL_SECRET}"
fi

webhook_enabled=false
if [[ -n "${WEBHOOK_ENV_FILE}" ]]; then
  validate_webhook_env "${WEBHOOK_ENV_FILE}" required
  webhook_enabled=true
else
  existing_webhook_secret=$(kubectl get secret "${RESOURCE_NAME}-webhook" -n "${NAMESPACE}" --ignore-not-found -o name)
  [[ -z "${existing_webhook_secret}" ]] || die '--webhook-env was not supplied but an old webhook Secret remains; remove it explicitly after reviewing pending notifications'
fi

render_dir="${HERE}/.rendered"
mkdir -p "${render_dir}"
chmod 0750 "${render_dir}"
configmap_yaml="${render_dir}/configmap-${EXPECTED_CLUSTER_UID}.yaml"
manifest="${render_dir}/node-agent-${EXPECTED_CLUSTER_UID}.yaml"
make_configmap_yaml "${configmap_yaml}"
render_manifest "${HERE}/node-agent.yaml" "${configmap_yaml}" "${manifest}"
kubectl apply --dry-run=client -f "${manifest}" >/dev/null
kubectl apply --dry-run=server -f "${manifest}" >/dev/null

webhook_manifest=''
secret_tmp_dir=''
cleanup_secret_tmp() {
  [[ -z "${secret_tmp_dir}" || ! -d "${secret_tmp_dir}" ]] || rm -rf -- "${secret_tmp_dir}"
}
trap cleanup_secret_tmp EXIT
if [[ "${webhook_enabled}" == true ]]; then
  secret_tmp_dir=$(mktemp -d)
  chmod 0700 "${secret_tmp_dir}"
  webhook_manifest="${secret_tmp_dir}/webhook.yaml"
  normalized_webhook_env="${secret_tmp_dir}/webhook.env"
  {
    printf 'WEBHOOK_URL=%s\n' "${WEBHOOK_URL}"
    printf 'WEBHOOK_TOKEN=%s\n' "${WEBHOOK_TOKEN}"
    printf 'WEBHOOK_PROVIDER=%s\n' "${WEBHOOK_PROVIDER}"
    printf 'WEBHOOK_NOTIFY_UNKNOWN_NODE=%s\n' "${WEBHOOK_NOTIFY_UNKNOWN_NODE}"
    printf 'WEBHOOK_NOTIFY_UNKNOWN_MONITOR_ID=%s\n' "${WEBHOOK_NOTIFY_UNKNOWN_MONITOR_ID}"
    printf 'WEBHOOK_ALLOW_INSECURE_HTTP=%s\n' "${WEBHOOK_ALLOW_INSECURE_HTTP}"
    printf 'WEBHOOK_TIMEOUT_SECONDS=%s\n' "${WEBHOOK_TIMEOUT_SECONDS}"
    printf 'WEBHOOK_OUTBOX_MAX_BYTES=%s\n' "${WEBHOOK_OUTBOX_MAX_BYTES}"
  } > "${normalized_webhook_env}"
  chmod 0600 "${normalized_webhook_env}"
  kubectl create secret generic "${RESOURCE_NAME}-webhook" -n "${NAMESPACE}" \
    --from-file="webhook.env=${normalized_webhook_env}" --dry-run=client -o yaml |
    kubectl label --local -f - -o yaml \
      app.kubernetes.io/name="${RESOURCE_NAME}" \
      app.kubernetes.io/managed-by="${MANAGED_BY}" > "${webhook_manifest}"
  chmod 0600 "${webhook_manifest}"
  kubectl apply --dry-run=server -f "${webhook_manifest}" >/dev/null
fi

if [[ "${DRY_RUN}" == true ]]; then
  cleanup_secret_tmp
  secret_tmp_dir=''
  log "preflight passed; rendered manifest: ${manifest}"
  log 'dry-run complete: no fence, Secret, ConfigMap, RBAC, or workload was changed'
  exit 0
fi

ATTEMPT_ID=$(new_uuid)
attempt_dir="${HERE}/.attempts"
mkdir -p "${attempt_dir}"
chmod 0750 "${attempt_dir}"
ATTEMPT_JOURNAL="${attempt_dir}/${ATTEMPT_ID}.jsonl"
export ATTEMPT_ID ATTEMPT_JOURNAL
append_journal "$(jq -cn --arg attempt "${ATTEMPT_ID}" --arg phase initialized --arg mode standalone --arg clusterUid "${EXPECTED_CLUSTER_UID}" --arg token "${EXPECTED_LOCK_TOKEN}" --arg timestamp "$(date +%FT%T%:z)" '{attemptId:$attempt,phase:$phase,mode:$mode,clusterUid:$clusterUid,lockToken:$token,timestamp:$timestamp}')"
acquiring=true
on_error() {
  code=$?
  if [[ "${acquiring}" == true ]]; then rollback_attempt; fi
  warn "install failed with exit code ${code}; journal=${ATTEMPT_JOURNAL}"
  exit "${code}"
}
trap on_error ERR INT TERM

anchor_map=$(mode_lock_anchor_annotation_map standalone "${EXPECTED_LOCK_TOKEN}" "${EXPECTED_CLUSTER_UID}" "${EXPECTED_ANCHOR_NODE_UID}")
# Reused anchors still pass through the CAS helper so the attempt journal has
# an explicit result=reused proof; ownedKeys remains empty and rollback never
# acquires ownership of an existing healthy fence.
cas_set_node_annotations "${EXPECTED_ANCHOR_NODE_NAME}" "${anchor_map}" anchor

post_anchor_nodes=$(latest_nodes_json)
mode_lock_assert_single_anchor "${post_anchor_nodes}" standalone "${EXPECTED_CLUSTER_UID}" "${EXPECTED_LOCK_TOKEN}" || die 'post-CAS anchor uniqueness check failed'

local_map=$(mode_lock_local_annotation_map standalone "${EXPECTED_LOCK_TOKEN}" "${EXPECTED_CLUSTER_UID}")
while IFS= read -r node; do
  current=$(kubectl get node "${node}" -o json)
  conflicting=$(jq --arg m "${ANN_MODE}" --arg t "${ANN_TOKEN}" --arg c "${ANN_CLUSTER_UID}" --arg mode standalone --arg token "${EXPECTED_LOCK_TOKEN}" --arg uid "${EXPECTED_CLUSTER_UID}" '
    . as $node | [[$m,$t,$c][] as $k | select(($node.metadata.annotations[$k] // null) != null) |
     select(($k==$m and $node.metadata.annotations[$k]!=$mode) or ($k==$t and $node.metadata.annotations[$k]!=$token) or ($k==$c and $node.metadata.annotations[$k]!=$uid))] | length
  ' <<< "${current}")
  [[ "${conflicting}" -eq 0 ]] || die "target Node ${node} has a conflicting local fence"
  cas_set_node_annotations "${node}" "${local_map}" target
done < <(jq -r '.[]' <<< "${target_names}")

post_lock_nodes=$(latest_nodes_json)
mode_lock_assert_single_anchor "${post_lock_nodes}" standalone "${EXPECTED_CLUSTER_UID}" "${EXPECTED_LOCK_TOKEN}" || die 'anchor changed during target acquisition'
mode_lock_assert_targets "${post_lock_nodes}" "${target_names}" standalone "${EXPECTED_CLUSTER_UID}" "${EXPECTED_LOCK_TOKEN}" || die 'post-CAS target fence verification failed'
acquiring=false
trap - ERR INT TERM

if [[ "${webhook_enabled}" == true ]]; then
  kubectl apply -f "${webhook_manifest}"
  cleanup_secret_tmp
  secret_tmp_dir=''
fi
kubectl apply -f "${manifest}"
if ! kubectl rollout status daemonset/"${RESOURCE_NAME}" -n "${NAMESPACE}" --timeout=10m; then
  warn 'rollout failed; fencing and applied resources are deliberately retained for diagnosis/retry'
  kubectl get daemonset,pods -n "${NAMESPACE}" -l app.kubernetes.io/name="${RESOURCE_NAME}" -o wide || true
  exit 1
fi

pods=$(kubectl get pods -n "${NAMESPACE}" -l app.kubernetes.io/name="${RESOURCE_NAME}" -o json)
actual_pods=$(jq '.items|length' <<< "${pods}")
[[ "${actual_pods}" -eq "${target_count}" ]] || die "rollout completed but Pod count ${actual_pods} != selected Node count ${target_count}"
actual_node_names=$(jq -c '[.items[].spec.nodeName] | sort' <<< "${pods}")
[[ "${actual_node_names}" == "${target_names}" ]] || \
  die "rollout Pod Node set differs from the preflight target set: expected=${target_names}, actual=${actual_node_names}"
observed_version=''
while IFS= read -r pod; do
  version_output=$(kubectl exec -n "${NAMESPACE}" "${pod}" -- /opt/primus-safe/node-agent/node_agent --version 2>/dev/null) || die "cannot read binary version from ${pod}"
  [[ -n "${version_output}" ]] || die "${pod} returned an empty binary version"
  if [[ -z "${observed_version}" ]]; then
    observed_version=${version_output}
  else
    [[ "${version_output}" == "${observed_version}" ]] || \
      die "Node Agent Pods run different binary versions: expected=${observed_version}, ${pod}=${version_output}"
  fi
done < <(jq -r '.items[].metadata.name' <<< "${pods}")

log "standalone Node Agent installed successfully; config=${CONFIG_REVISION}, policy=${SCRIPT_POLICY_DIGEST}"
log "all Node Agent Pods report the same binary version: ${observed_version}"
log "attempt journal retained for audit: ${ATTEMPT_JOURNAL}"
