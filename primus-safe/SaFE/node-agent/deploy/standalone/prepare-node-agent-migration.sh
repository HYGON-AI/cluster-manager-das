#!/usr/bin/env bash

# Explicit two-phase legacy-state migration. Fault deletion must be reconciled
# by a live resource-manager before that controller is stopped; Conditions are
# removed only in the second phase after every producer/consumer Pod is gone.

# BEGIN PRIMUS HCU DISPLAY ADAPTER
# Explicit platform selection preserves legacy output; automatic mode detects vendor tools.
_primus_hcu_display() {
    case "${PRIMUS_SAFE_PLATFORM:-auto}" in
        hcu|HCU|hygon) return 0 ;;
        amd|AMD) return 1 ;;
    esac
    if command -v hy-smi >/dev/null 2>&1 || [ -d /opt/hyhal ] || [ -d /opt/dtk ]; then return 0; fi
    if [ -d /sys/module/amdgpu ]; then return 1; fi
    return 0
}
_primus_platform_text() {
    if _primus_hcu_display; then printf '%s' "$2"; else printf '%s' "$1"; fi
}
display_fault_inventory() {
  if _primus_hcu_display; then
    jq 'map(.resource = "legacy Fault API")' <<< "$1"
  else
    jq . <<< "$1"
  fi
}
# END PRIMUS HCU DISPLAY ADAPTER
set -Eeuo pipefail
umask 0027
readonly HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
# shellcheck source=lib/common.sh
source "${HERE}/lib/common.sh"

CONFIRM_UID=''
DRY_RUN=false
PHASE=inventory
while (($#)); do
  case "$1" in
    --phase) [[ $# -ge 2 ]] || die '--phase requires inventory, faults, or finalize'; PHASE=$2; shift 2 ;;
    --confirm) [[ $# -ge 2 ]] || die '--confirm 后必须填写 kube-system UID'; CONFIRM_UID=$2; shift 2 ;;
    --dry-run) DRY_RUN=true; shift ;;
    -h|--help)
      printf 'Usage: %s [--phase inventory|faults|finalize] [--dry-run] [--confirm KUBE_SYSTEM_UID]\n' "$0"
      exit 0
      ;;
    *) die "unknown argument: $1" ;;
  esac
done
[[ "${PHASE}" == inventory || "${PHASE}" == faults || "${PHASE}" == finalize ]] || die '--phase must be inventory, faults, or finalize'
require_commands kubectl jq sha256sum python3 grep
uid=$(cluster_uid)
readonly FAULT_RESOURCE='faults.amd.com'
readonly FAULT_GUARD="${MODULE_DIR}/hack/fault_ownership_guard.py"
readonly UID_DELETE_HELPER="${MODULE_DIR}/hack/kubectl_delete_uid.py"
[[ -r "${UID_DELETE_HELPER}" && ! -L "${UID_DELETE_HELPER}" ]] || \
  die "UID/resourceVersion delete helper is missing, unreadable, or a symlink: ${UID_DELETE_HELPER}"

# Migration may alter state only after every possible Node Agent writer has
# stopped.  Keep this identity set aligned with cleanup/release: canonical
# names and labels, either managed-by value, or DEPLOYMENT_MODE together with
# the Node Agent image/binary signature.  A copied manifest therefore cannot
# bypass the gate merely by changing its workload or ServiceAccount name.
collect_agent_workloads() {
  {
    kubectl get daemonsets.apps -A --request-timeout=30s -o json || exit 1
    kubectl get pods -A --request-timeout=30s -o json || exit 1
  } | jq -sc --arg name "${RESOURCE_NAME}" '
    def deployment_modes($containers):
      [$containers[]? | (.env // [])[]? |
       select(.name=="DEPLOYMENT_MODE" and (.value=="standalone" or .value=="integrated")) |
       .value];
    def is_agent_container:
      ((.image // "") | test("(^|[/_-])node-agent([:@_-]|$)")) or
      (([(.command // [])[]?, (.args // [])[]?] | join(" ")) |
       contains("/opt/primus-safe/node-agent"));
    .[0] as $daemonsets | .[1] as $pods |
    {daemonSets:
      [($daemonsets.items // [])[] |
       (.spec.template.spec.containers // []) as $containers |
       deployment_modes($containers) as $modes |
       select(.metadata.name==$name or
              (.metadata.labels["app.kubernetes.io/name"] // "")==$name or
              (.metadata.labels["app.kubernetes.io/managed-by"] // "")=="primus-node-agent-standalone" or
              (.metadata.labels["app.kubernetes.io/managed-by"] // "")=="primus-node-agent-integrated" or
              (($modes|length)>0 and any($containers[]?; is_agent_container))) |
       {kind:"DaemonSet", namespace:(.metadata.namespace // ""), name:.metadata.name,
        uid:(.metadata.uid // ""), deletionTimestamp:(.metadata.deletionTimestamp // null), modes:$modes}],
     pods:
      [($pods.items // [])[] |
       (.spec.containers // []) as $containers |
       deployment_modes($containers) as $modes |
       select((.spec.serviceAccountName // "")==$name or
              (.metadata.labels["app.kubernetes.io/name"] // "")==$name or
              (.metadata.labels["app.kubernetes.io/managed-by"] // "")=="primus-node-agent-standalone" or
              (.metadata.labels["app.kubernetes.io/managed-by"] // "")=="primus-node-agent-integrated" or
              (($modes|length)>0 and any($containers[]?; is_agent_container))) |
       {kind:"Pod", namespace:(.metadata.namespace // ""), name:.metadata.name,
        uid:(.metadata.uid // ""), phase:(.status.phase // ""),
        deletionTimestamp:(.metadata.deletionTimestamp // null), modes:$modes}]}
  '
}

# The resource-manager is the Fault consumer during the first phase and must
# be completely quiescent during finalize.  Names are deliberately not an
# identity boundary.  Discover the controller from chart ownership labels or
# its container image/command, then follow Deployment -> ReplicaSet -> Pod
# owner UIDs.  Direct Pod container/identity signals also catch orphaned or
# copied consumers whose original owner has already disappeared.
collect_resource_manager_workloads() {
  {
    kubectl get deployments.apps -A --request-timeout=30s -o json || exit 1
    kubectl get replicasets.apps -A --request-timeout=30s -o json || exit 1
    kubectl get pods -A --request-timeout=30s -o json || exit 1
  } | jq -sc '
    def command_line:
      ([(.command // [])[]?, (.args // [])[]?] | map(tostring) | join(" "));
    def is_resource_manager_container:
      ((.name // "") | test("(^|[-_])resource[-_]manager($|[-_])"; "i")) or
      ((.image // "") | test("(^|[/_-])resource[-_]manager([:@_-]|$)"; "i")) or
      (command_line | contains("/opt/primus-safe/resource-manager")) or
      (command_line | test("(^|[ /])resource_manager([[:space:]/]|$)"; "i"));
    def has_resource_manager_container($containers):
      any($containers[]?; is_resource_manager_container);
    def is_resource_manager_template:
      (.spec.template.spec.containers // []) as $containers |
      ((.metadata.labels["primus-safe-app-name"] // "")=="resource-manager") or
      (((.metadata.labels["app.kubernetes.io/managed-by"] // "")=="Helm") and
       ((.metadata.annotations["meta.helm.sh/release-name"] // "")!="") and
       ((.metadata.annotations["meta.helm.sh/release-namespace"] // "")!="") and
       ((.metadata.labels.app // "") | test("(^|-)resource-manager$"))) or
      has_resource_manager_container($containers);
    def is_resource_manager_pod:
      ((.metadata.labels["primus-safe-app-name"] // "")=="resource-manager") or
      ((.metadata.labels.app // "") | test("(^|-)resource-manager$")) or
      has_resource_manager_container((.spec.containers // []));
    .[0] as $deployments | .[1] as $replicaSets | .[2] as $pods |
    [($deployments.items // [])[] | select(is_resource_manager_template)] as $managerDeployments |
    ($managerDeployments | map(.metadata.uid // empty)) as $deploymentUids |
    [($replicaSets.items // [])[] |
     select(
       any((.metadata.ownerReferences // [])[]?;
         ((.kind // "")=="Deployment") and
         ((.uid // "") as $ownerUid | ($deploymentUids | index($ownerUid))!=null)) or
       is_resource_manager_template
     )] as $managerReplicaSets |
    ($managerReplicaSets | map(.metadata.uid // empty)) as $replicaSetUids |
    [($pods.items // [])[] |
     select(
       any((.metadata.ownerReferences // [])[]?;
         (((.kind // "")=="ReplicaSet") and
          ((.uid // "") as $ownerUid | ($replicaSetUids | index($ownerUid))!=null)) or
         (((.kind // "")=="Deployment") and
          ((.uid // "") as $ownerUid | ($deploymentUids | index($ownerUid))!=null))) or
       is_resource_manager_pod
     )] as $managerPods |
    {deployments:
      [$managerDeployments[] |
       {namespace:(.metadata.namespace // ""), name:.metadata.name, uid:(.metadata.uid // ""),
        availableReplicas:(.status.availableReplicas // 0),
        deletionTimestamp:(.metadata.deletionTimestamp // null)}],
     replicaSets:
      [$managerReplicaSets[] |
       {namespace:(.metadata.namespace // ""), name:.metadata.name, uid:(.metadata.uid // ""),
        deletionTimestamp:(.metadata.deletionTimestamp // null)}],
     pods:
      [$managerPods[] |
       {namespace:(.metadata.namespace // ""), name:.metadata.name, uid:(.metadata.uid // ""),
        phase:(.status.phase // ""), deletionTimestamp:(.metadata.deletionTimestamp // null)}]}
  '
}

collect_primus_faults() {
  if kubectl get crd "${FAULT_RESOURCE}" --ignore-not-found -o name | grep -qx "customresourcedefinition.apiextensions.k8s.io/${FAULT_RESOURCE}"; then
    kubectl get "${FAULT_RESOURCE}" --request-timeout=30s -o json
  else
    printf '{"apiVersion":"amd.com/v1","items":[],"kind":"FaultList"}\n'
  fi
}

classify_primus_faults() {
  local node_json=$1 fault_json=$2
  jq -cn --argjson nodes "${node_json}" --argjson faults "${fault_json}" \
    '{nodes:$nodes,faults:$faults}' |
    python3 "${FAULT_GUARD}" --policy "${CONFIG_DIR}/fault-policy.yaml" --mode migration
}

nodes=$(latest_nodes_json)
candidate_ids=$(python3 "${FAULT_GUARD}" --policy "${CONFIG_DIR}/fault-policy.yaml" \
  --mode migration --print-candidate-ids)
# Explicit migration inventories every primus-safe state entry. A same-mode
# reinstall does not need this command; invoking migration is the operator's
# confirmation that all displayed old/current Node Agent state is to be reset.
selected_conditions=$(jq --argjson ids "${candidate_ids}" '[.items[] as $n | ($n.status.conditions//[])[] |
  select(.type|startswith("primus-safe.")) |
  (.type|ltrimstr("primus-safe.")) as $id | select(($ids|index($id))!=null) |
  {node:$n.metadata.name,type,reason:(.reason//""),status:(.status//"")} ]' <<< "${nodes}")
selected_taints=$(jq --argjson ids "${candidate_ids}" --arg value "${TAINT_VALUE}" '[.items[] as $n | ($n.spec.taints//[])[] |
  select(.key|startswith("primus-safe.")) |
  (.key|ltrimstr("primus-safe.")) as $id | select(($ids|index($id))!=null) |
  select((.value//"")=="" or (.value//"")==$value) |
  {node:$n.metadata.name,key,value:(.value//""),effect}]' <<< "${nodes}")
ambiguous_taints=$(jq --argjson ids "${candidate_ids}" --arg value "${TAINT_VALUE}" '[.items[] as $n | ($n.spec.taints//[])[] |
  select(.key|startswith("primus-safe.")) |
  (.key|ltrimstr("primus-safe.")) as $id | select(($ids|index($id))!=null) |
  select(((.value//"")!="" and (.value//"")!=$value) or .effect!="NoSchedule") |
  {node:$n.metadata.name,key,value:(.value//""),effect}]' <<< "${nodes}")

backup_dir="${HERE}/.backups/migration-${PHASE}-$(date +%Y%m%dT%H%M%S%z)-${uid}"
mkdir -p "${backup_dir}/faults"
chmod 0750 "${backup_dir}" "${backup_dir}/faults"
printf '%s\n' "${nodes}" > "${backup_dir}/nodes-before.json"
printf '%s\n' "${selected_conditions}" > "${backup_dir}/selected-conditions.json"
printf '%s\n' "${selected_taints}" > "${backup_dir}/selected-taints.json"
fault_objects=$(collect_primus_faults)
printf '%s\n' "${fault_objects}" > "${backup_dir}/faults/faults.amd.com.json"
fault_classification=$(classify_primus_faults "${nodes}" "${fault_objects}")
fault_index=$(jq -c '.owned' <<< "${fault_classification}")
ignored_faults=$(jq -c '.ignored' <<< "${fault_classification}")
ambiguous_faults=$(jq -c '.ambiguous' <<< "${fault_classification}")
printf '%s\n' "${fault_index}" > "${backup_dir}/selected-faults.json"
printf '%s\n' "${ignored_faults}" > "${backup_dir}/ignored-faults.json"
printf '%s\n' "${ambiguous_faults}" > "${backup_dir}/ambiguous-faults.json"
(cd "${backup_dir}" && find . -type f ! -name SHA256SUMS -print0 | sort -z | xargs -0 sha256sum > SHA256SUMS)

printf 'Migration phase: %s\n' "${PHASE}"
printf 'primus-safe Conditions inventoried:\n%s\n' "$(jq . <<< "${selected_conditions}")"
printf 'primus-safe taints inventoried:\n%s\n' "$(jq . <<< "${selected_taints}")"
printf "$(_primus_platform_text 'Owned Node Agent Fault objects (amd.com/v1 only):\n%s\n' 'Owned Node Agent Fault objects (legacy API only):\n%s\n')" "$(display_fault_inventory "${fault_index}")"
printf 'Retained non-Node-Agent Fault objects:\n%s\n' "$(display_fault_inventory "${ignored_faults}")"
printf 'Ambiguous Fault objects (block every mutation):\n%s\n' "$(display_fault_inventory "${ambiguous_faults}")"
log "audit backup: ${backup_dir}"

if [[ "${PHASE}" == inventory || "${DRY_RUN}" == true || -z "${CONFIRM_UID}" ]]; then
  log "当前仅完成预览，未执行修改。操作顺序：先停止 Node Agent；resource-manager 可用时执行 --phase faults --confirm ${uid}；再停止 resource-manager 并等待 Pod 数为 0；最后执行 --phase finalize --confirm ${uid}。"
  exit 0
fi
assert_cluster_uid "${CONFIRM_UID}"
[[ $(jq 'length' <<< "${ambiguous_faults}") -eq 0 ]] || die "$(_primus_platform_text "ambiguous faults.amd.com objects have no provable Node Agent ownership: ${ambiguous_faults}" "ambiguous legacy Fault objects have no provable Node Agent ownership: $(display_fault_inventory "${ambiguous_faults}")")"
[[ $(jq 'length' <<< "${ambiguous_taints}") -eq 0 ]] || die "candidate taints have unknown ownership/effect: ${ambiguous_taints}"

if ! agent_workloads=$(collect_agent_workloads); then
  die 'cannot inventory all Node Agent DaemonSets and Pods; refusing migration'
fi
agent_ds=$(jq '.daemonSets|length' <<< "${agent_workloads}")
agent_pods=$(jq '.pods|length' <<< "${agent_workloads}")
(( agent_ds == 0 && agent_pods == 0 )) || \
  die "stop/uninstall every possible Node Agent writer and wait for all Agent Pods, including renamed or Terminating copies: ${agent_workloads}"

if [[ "${PHASE}" == faults ]]; then
  if [[ $(jq 'length' <<< "${fault_index}") -gt 0 ]]; then
    if ! resource_manager_workloads=$(collect_resource_manager_workloads); then
      die 'cannot inventory every possible resource-manager consumer; refusing migration'
    fi
    rm_available=$(jq '[.deployments[]|select(.deletionTimestamp==null and .availableReplicas>0)]|length' <<< "${resource_manager_workloads}")
    rm_pods=$(jq '[.pods[]|select(.phase!="Succeeded" and .phase!="Failed")]|length' <<< "${resource_manager_workloads}")
    (( rm_available > 0 && rm_pods > 0 )) || \
      die "Fault phase requires an owned/container-identified resource-manager to remain Available so finalizers and taints can converge: ${resource_manager_workloads}"
  fi
  while IFS= read -r item; do
    name=$(jq -r '.name' <<< "${item}"); object_uid=$(jq -r '.uid' <<< "${item}")
    current=$(kubectl get "${FAULT_RESOURCE}" "${name}" -o json)
    current_uid=$(jq -r '.metadata.uid' <<< "${current}")
    current_rv=$(jq -er '.metadata.resourceVersion' <<< "${current}")
    [[ "${current_uid}" == "${object_uid}" ]] || die "Fault ownership changed: ${FAULT_RESOURCE}/${name}"
    current_classification=$(classify_primus_faults "$(latest_nodes_json)" "$(jq -cn --argjson item "${current}" '{items:[$item]}')")
    [[ $(jq '.owned|length' <<< "${current_classification}") -eq 1 && $(jq '.ambiguous|length' <<< "${current_classification}") -eq 0 ]] || \
      die "Fault no longer has provable Node Agent ownership: ${FAULT_RESOURCE}/${name}"
    delete_result=$(python3 "${UID_DELETE_HELPER}" --resource "${FAULT_RESOURCE}" \
      --api-version amd.com/v1 --kind Fault --name "${name}" --uid "${object_uid}" \
      --resource-version "${current_rv}" --propagation-policy Foreground --timeout-seconds 30) || \
      die "Fault UID/resourceVersion-preconditioned deletion failed; finalizers were not forced: ${FAULT_RESOURCE}/${name}"
    [[ "${delete_result}" == deleted ]] || \
      die "Fault was not deleted by this exact request (${delete_result}): ${FAULT_RESOURCE}/${name}"
    delete_deadline=$((SECONDS + 180))
    while :; do
      current=$(kubectl get "${FAULT_RESOURCE}" "${name}" --ignore-not-found --request-timeout=15s -o json) || \
        die "cannot verify Fault deletion: ${FAULT_RESOURCE}/${name}"
      [[ -n "${current}" ]] || break
      current_uid=$(jq -er '.metadata.uid' <<< "${current}")
      [[ "${current_uid}" == "${object_uid}" ]] || \
        die "a replacement Fault appeared after exact deletion; it was preserved: ${FAULT_RESOURCE}/${name}"
      (( SECONDS < delete_deadline )) || \
        die "Fault deletion/finalizer convergence timed out; finalizers were not forced: ${FAULT_RESOURCE}/${name}"
      sleep 2
    done
  done < <(jq -c '.[]' <<< "${fault_index}")

  # The existing resource-manager owns integrated taints with an empty value.
  # Prove those exact Fault-derived keys have converged before asking the
  # operator to stop the controller. Foreign and standalone-owned values are
  # intentionally left for the separately confirmed finalize inventory.
  fault_taint_keys=$(jq -c '[.[]|select(.monitorId!=null)|"primus-safe."+(.monitorId|tostring)]|unique' <<< "${fault_index}")
  deadline=$((SECONDS + 180))
  while :; do
    current_nodes=$(latest_nodes_json)
    remaining_fault_taints=$(jq --argjson keys "${fault_taint_keys}" '[.items[] as $n | ($n.spec.taints//[])[] as $taint |
      select(($keys|index($taint.key))!=null and ($taint.value//"")=="" and $taint.effect=="NoSchedule") |
      {node:$n.metadata.name,key:$taint.key,value:($taint.value//""),effect:$taint.effect}]' <<< "${current_nodes}")
    [[ $(jq 'length' <<< "${remaining_fault_taints}") -eq 0 ]] && break
    (( SECONDS < deadline )) || die "resource-manager did not converge Fault taints within 180s: ${remaining_fault_taints}"
    sleep 2
  done

  # Conditions are deliberately retained in this phase. If resource-manager
  # recreates a Fault before it is stopped, finalize will fail closed.
  current_faults=$(collect_primus_faults)
  remaining_classification=$(classify_primus_faults "$(latest_nodes_json)" "${current_faults}")
  [[ $(jq '.owned|length' <<< "${remaining_classification}") -eq 0 && $(jq '.ambiguous|length' <<< "${remaining_classification}") -eq 0 ]] || \
    die "resource-manager recreated an owned/ambiguous Node Agent Fault: ${remaining_classification}"
  log 'Faults and their finalizers converged with resource-manager running. Now stop resource-manager, wait for every Pod (including Terminating) to disappear, then run the finalize phase.'
  exit 0
fi

# Finalize phase: resource-manager must already be fully stopped, and a fresh
# scan must prove no Fault was recreated in the hand-off window.
if ! resource_manager_workloads=$(collect_resource_manager_workloads); then
  die 'cannot inventory every possible resource-manager consumer; refusing migration'
fi
rm_available=$(jq '[.deployments[]|select(.deletionTimestamp==null and .availableReplicas>0)]|length' <<< "${resource_manager_workloads}")
rm_pods=$(jq '[.pods[]|select(.phase!="Succeeded" and .phase!="Failed")]|length' <<< "${resource_manager_workloads}")
(( rm_available == 0 && rm_pods == 0 )) || \
  die "finalize requires every possible resource-manager consumer stopped and every active or Terminating Pod gone: ${resource_manager_workloads}"
[[ $(jq 'length' <<< "${fault_index}") -eq 0 && $(jq 'length' <<< "${ambiguous_faults}") -eq 0 ]] || \
  die 'owned/ambiguous Node Agent Fault objects remain or were recreated; restart resource-manager and repeat the Fault phase'

# Recovery-safe order is taint first, Condition second. Each helper re-GETs the
# Node and tests resourceVersion plus exact object content before removal.
while IFS= read -r item; do
  cas_remove_taint_exact "$(jq -r '.node' <<< "${item}")" "$(jq -r '.key' <<< "${item}")" "$(jq -r '.value' <<< "${item}")" "$(jq -r '.effect' <<< "${item}")"
done < <(jq -c '.[]' <<< "${selected_taints}")
while IFS= read -r item; do
  cas_remove_condition_exact "$(jq -r '.node' <<< "${item}")" "$(jq -r '.type' <<< "${item}")" "$(jq -r '.reason' <<< "${item}")"
done < <(jq -c '.[]' <<< "${selected_conditions}")

log 'migration finalize completed. Fault CRDs, namespaces, logs, data, fencing, and unrelated Kubernetes state were not removed.'
