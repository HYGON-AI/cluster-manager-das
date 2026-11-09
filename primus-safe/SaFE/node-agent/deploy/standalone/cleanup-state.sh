#!/usr/bin/env bash

set -Eeuo pipefail
umask 0027
readonly HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
# shellcheck source=lib/common.sh
source "${HERE}/lib/common.sh"

readonly FAULT_RESOURCE='faults.amd.com'
readonly FAULT_GUARD="${MODULE_DIR}/hack/fault_ownership_guard.py"
readonly CLEANUP_GUARD="${MODULE_DIR}/hack/cleanup_state_guard.py"

CONFIRM_UID=''
DRY_RUN=false
FILTER_NODE=''
FILTER_ID=''
while (($#)); do
  case "$1" in
    --confirm) [[ $# -ge 2 ]] || die '--confirm 后必须填写 kube-system UID'; CONFIRM_UID=$2; shift 2 ;;
    --node) [[ $# -ge 2 ]] || die '--node requires an exact Node name'; FILTER_NODE=$2; shift 2 ;;
    --id) [[ $# -ge 2 ]] || die '--id requires an exact monitor ID'; FILTER_ID=$2; shift 2 ;;
    --dry-run) DRY_RUN=true; shift ;;
    -h|--help) printf 'Usage: %s [--node NAME] [--id ID] [--dry-run] [--confirm KUBE_SYSTEM_UID]\n' "$0"; exit 0 ;;
    *) die "unknown argument: $1" ;;
  esac
done
require_commands kubectl jq sha256sum python3 mktemp
[[ -z "${FILTER_NODE}" || "${FILTER_NODE}" =~ ^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$ ]] || die 'invalid --node'
[[ -z "${FILTER_ID}" || "${FILTER_ID}" =~ ^[0-9]{3}$ ]] || die 'invalid --id'

uid=$(cluster_uid)
[[ -r "${FAULT_GUARD}" && ! -L "${FAULT_GUARD}" ]] || \
  die "Fault ownership guard is missing, unreadable, or a symlink: ${FAULT_GUARD}"
[[ -r "${CLEANUP_GUARD}" && ! -L "${CLEANUP_GUARD}" ]] || \
  die "cleanup ownership guard is missing, unreadable, or a symlink: ${CLEANUP_GUARD}"

collect_primus_faults() {
  local crd_name
  crd_name=$(kubectl get crd "${FAULT_RESOURCE}" --ignore-not-found --request-timeout=15s -o name)
  if [[ "${crd_name}" == "customresourcedefinition.apiextensions.k8s.io/${FAULT_RESOURCE}" ]]; then
    kubectl get "${FAULT_RESOURCE}" --request-timeout=30s -o json
  elif [[ -z "${crd_name}" ]]; then
    printf '{"apiVersion":"amd.com/v1","items":[],"kind":"FaultList"}\n'
  else
    die "unexpected CRD lookup result for ${FAULT_RESOURCE}: ${crd_name}"
  fi
}

resource_manager_workloads() {
  local deployments_json=$1 replica_sets_json=$2 pods_json=$3
  # Kubernetes LIST responses can exceed the process ARG_MAX limit.  Keep
  # complete API objects off argv and pass them to jq as three JSON documents.
  printf '%s\n%s\n%s\n' "${deployments_json}" "${replica_sets_json}" "${pods_json}" | jq -cs '
    .[0] as $deployments |
    .[1] as $replicaSets |
    .[2] as $pods |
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
    {
      deployments:[$managerDeployments[] |
        {namespace:(.metadata.namespace // ""),name:.metadata.name,uid:(.metadata.uid // ""),
         desired:(.spec.replicas // 1),available:(.status.availableReplicas // 0),
         deleting:(.metadata.deletionTimestamp != null)}],
      replicaSets:[$managerReplicaSets[] |
        {namespace:(.metadata.namespace // ""),name:.metadata.name,uid:(.metadata.uid // ""),
         deleting:(.metadata.deletionTimestamp != null)}],
      pods:[$managerPods[] |
        {namespace:(.metadata.namespace // ""),name:.metadata.name,uid:(.metadata.uid // ""),
         phase:(.status.phase // ""),deleting:(.metadata.deletionTimestamp != null)}]
    }
  '
}

# Return a stable, normalized ownership identity.  The shared mode-lock
# helpers deliberately match any partially present annotation, so torn or
# foreign anchor/fence records reach the guard and fail closed.  The Fault
# classifier is the same ownership contract used by the formal migration.
cleanup_boundary_snapshot() {
  local nodes_json=$1 deployments_json=$2 replica_sets_json=$3 pods_json=$4
  local anchors local_fences resource_managers fault_objects fault_classification payload result
  anchors=$(mode_lock_anchor_records <<< "${nodes_json}")
  local_fences=$(mode_lock_local_records <<< "${nodes_json}")
  resource_managers=$(resource_manager_workloads "${deployments_json}" "${replica_sets_json}" "${pods_json}")
  fault_objects=$(collect_primus_faults)
  if ! fault_classification=$(printf '%s\n%s\n' "${nodes_json}" "${fault_objects}" | \
    jq -cs '{nodes:.[0],faults:.[1]}' | \
    python3 "${FAULT_GUARD}" --policy "${CONFIG_DIR}/fault-policy.yaml" --mode migration); then
    die 'Fault ownership could not be proved; standalone cleanup is forbidden. Run prepare-node-agent-migration.sh --phase inventory --dry-run.'
  fi
  payload=$(printf '%s\n%s\n%s\n%s\n' "${anchors}" "${local_fences}" \
    "${resource_managers}" "${fault_classification}" | jq -cs \
    '{anchors:.[0],localFences:.[1],resourceManagers:.[2],faults:.[3]}')
  if ! result=$(python3 "${CLEANUP_GUARD}" --cluster-uid "${uid}" <<< "${payload}"); then
    die 'standalone cleanup ownership was not proved. Do not bypass this gate; use prepare-node-agent-migration.sh for integrated/Fault/resource-manager state or recover-mode-lock.sh for damaged fencing.'
  fi
  printf '%s\n' "${result}"
}

agent_daemonset_candidates() {
  local daemonsets_json=$1
  jq -c --arg name "${RESOURCE_NAME}" '
  [.items[] |
   ([.spec.template.spec.containers[]?.env[]? |
      select(.name=="DEPLOYMENT_MODE" and (.value=="standalone" or .value=="integrated")) | .value]) as $modes |
   select(.metadata.name==$name or
          .metadata.labels["app.kubernetes.io/name"]==$name or
          .metadata.labels["app.kubernetes.io/managed-by"]=="primus-node-agent-standalone" or
          .metadata.labels["app.kubernetes.io/managed-by"]=="primus-node-agent-integrated" or
          (($modes|length)>0 and any(.spec.template.spec.containers[]?;
            ((.image // "")|test("(^|[/_-])node-agent([:@_-]|$)")) or
            (([(.command // [])[]?,(.args // [])[]?]|join(" "))|contains("/opt/primus-safe/node-agent"))))) |
   {namespace:.metadata.namespace,name:.metadata.name,modes:$modes}]
' <<< "${daemonsets_json}"
}

agent_pod_candidates() {
  local pods_json=$1
  jq -c --arg name "${RESOURCE_NAME}" '
  [.items[] |
   ([.spec.containers[]?.env[]? |
      select(.name=="DEPLOYMENT_MODE" and (.value=="standalone" or .value=="integrated")) | .value]) as $modes |
   select(.spec.serviceAccountName==$name or
          .metadata.labels["app.kubernetes.io/name"]==$name or
          .metadata.labels["app.kubernetes.io/managed-by"]=="primus-node-agent-standalone" or
          .metadata.labels["app.kubernetes.io/managed-by"]=="primus-node-agent-integrated" or
          (($modes|length)>0 and any(.spec.containers[]?;
            ((.image // "")|test("(^|[/_-])node-agent([:@_-]|$)")) or
            (([(.command // [])[]?,(.args // [])[]?]|join(" "))|contains("/opt/primus-safe/node-agent"))))) |
   {namespace:.metadata.namespace,name:.metadata.name,phase:(.status.phase//""),modes:$modes}]
' <<< "${pods_json}"
}

# File surgery and Node cleanup require every supported or renamed Node Agent
# writer to be gone. Names alone are not sufficient because a copied manifest
# can keep the same mode/binary under another name.
daemonsets=$(kubectl get daemonsets.apps -A --request-timeout=30s -o json)
candidate_ds=$(agent_daemonset_candidates "${daemonsets}")
pods=$(kubectl get pods -A --request-timeout=30s -o json)
candidate_pods=$(agent_pod_candidates "${pods}")

# Prove the standalone ownership domain before even constructing an audit plan.
# A running resource-manager, related/ambiguous Fault, integrated lock, damaged
# anchor, or mismatched local fence must go through the explicit migration or
# lock recovery workflow instead of sharing this standalone-only cleanup path.
deployments=$(kubectl get deployments.apps -A --request-timeout=30s -o json)
replica_sets=$(kubectl get replicasets.apps -A --request-timeout=30s -o json)
nodes=$(latest_nodes_json)
cleanup_mode_lock=$(cleanup_boundary_snapshot "${nodes}" "${deployments}" "${replica_sets}" "${pods}")
[[ $(jq 'length' <<< "${candidate_ds}") -eq 0 ]] || die "Node Agent DaemonSet still exists: ${candidate_ds}"
[[ $(jq 'length' <<< "${candidate_pods}") -eq 0 ]] || die "Node Agent Pod (including Terminating/renamed copies) still exists: ${candidate_pods}"

# This single latest-consistency snapshot is both the displayed plan and the
# exact compare-and-swap input. Complete objects, Node UIDs and resourceVersions
# are retained so a newly recreated or changed fault can never be mistaken for
# the object the operator confirmed.  The sealed plan also records the exact
# standalone mode/token/fence identity under which it was authorized.
plan=$(jq -c \
  --arg schema 'primus-safe.node-agent.state-cleanup/v1' \
  --arg clusterUid "${uid}" --arg reason "${CONDITION_REASON}" --arg value "${TAINT_VALUE}" \
  --arg node "${FILTER_NODE}" --arg id "${FILTER_ID}" --arg createdAt "$(date +%FT%T%:z)" \
  --argjson modeLock "${cleanup_mode_lock}" '
  {
    schemaVersion:$schema,clusterUid:$clusterUid,createdAt:$createdAt,
    modeLock:$modeLock,
    filter:{node:(if $node=="" then null else $node end),id:(if $id=="" then null else $id end)},
    nodes:[.items[] as $n | select($node=="" or $n.metadata.name==$node) |
      ([($n.spec.taints // []) | to_entries[] |
        select(.value.key|startswith("primus-safe.")) |
        select(.value.value==$value and .value.effect=="NoSchedule") |
        select($id=="" or .value.key==("primus-safe."+$id)) |
        {index:.key,object:.value}]) as $taints |
      ([($n.status.conditions // []) | to_entries[] |
        select(.value.type|startswith("primus-safe.")) |
        select((.value.reason // "")==$reason) |
        select($id=="" or .value.type==("primus-safe."+$id)) |
        {index:.key,object:.value}]) as $conditions |
      select(($taints|length)>0 or ($conditions|length)>0) |
      {name:$n.metadata.name,uid:$n.metadata.uid,resourceVersion:$n.metadata.resourceVersion,
       taints:$taints,conditions:$conditions}]
  }
' <<< "${nodes}")

python3 "${CLEANUP_GUARD}" --cluster-uid "${uid}" --validate-plan <<< "${plan}" >/dev/null || \
  die 'cleanup target set includes a Node without an exact standalone local fence; no plan was authorized'

printf 'Exact Node Agent state selected for cleanup:\n%s\n' "$(jq . <<< "${plan}")"
target_nodes=$(jq '.nodes|length' <<< "${plan}")
target_taints=$(jq '[.nodes[].taints[]]|length' <<< "${plan}")
target_conditions=$(jq '[.nodes[].conditions[]]|length' <<< "${plan}")
printf 'Target count: nodes=%s taints=%s conditions=%s\n' "${target_nodes}" "${target_taints}" "${target_conditions}"

mkdir -p "${HERE}/.backups"
backup_dir=$(mktemp -d "${HERE}/.backups/state-cleanup-${uid}.XXXXXX")
plan_path="${backup_dir}/cleanup-plan.json"
printf '%s\n' "${plan}" | python3 -c '
import os,sys,tempfile
path=os.path.abspath(sys.argv[1]); data=sys.stdin.buffer.read()
directory=os.path.dirname(path)
fd,tmp=tempfile.mkstemp(prefix=".cleanup-plan-",dir=directory)
try:
    os.fchmod(fd,0o440)
    with os.fdopen(fd,"wb") as stream:
        stream.write(data if data.endswith(b"\n") else data+b"\n")
        stream.flush(); os.fsync(stream.fileno())
    os.replace(tmp,path)
    descriptor=os.open(directory,os.O_RDONLY)
    try: os.fsync(descriptor)
    finally: os.close(descriptor)
finally:
    if os.path.exists(tmp): os.unlink(tmp)
' "${plan_path}"
(cd "${backup_dir}" && sha256sum cleanup-plan.json > SHA256SUMS)
python3 - "${backup_dir}" <<'PY'
import os,sys
fd=os.open(os.path.abspath(sys.argv[1]),os.O_RDONLY)
try: os.fsync(fd)
finally: os.close(fd)
PY
log "immutable cleanup audit plan: ${backup_dir}"

if [[ "${DRY_RUN}" == true || -z "${CONFIRM_UID}" ]]; then
  log "预览完成，尚未清理任何状态。请在原命令中去掉 --dry-run，并追加：--confirm ${uid}。确认执行时会重新展示并保存最新精确快照，然后才开始修改。"
  exit 0
fi
assert_cluster_uid "${CONFIRM_UID}"

# The confirmation invocation already generated a fresh plan.  Re-read every
# external producer/consumer and the complete Node set once more immediately
# before mutation, and require the normalized ownership identity to be byte-for-
# byte equivalent to the sealed plan.  A release/migration/fence change cannot
# silently inherit the operator's earlier confirmation.
live_daemonsets=$(kubectl get daemonsets.apps -A --request-timeout=30s -o json)
live_candidate_ds=$(agent_daemonset_candidates "${live_daemonsets}")
live_pods=$(kubectl get pods -A --request-timeout=30s -o json)
live_candidate_pods=$(agent_pod_candidates "${live_pods}")
[[ $(jq 'length' <<< "${live_candidate_ds}") -eq 0 ]] || \
  die "a Node Agent DaemonSet appeared after the cleanup plan was sealed: ${live_candidate_ds}"
[[ $(jq 'length' <<< "${live_candidate_pods}") -eq 0 ]] || \
  die "a Node Agent Pod appeared after the cleanup plan was sealed: ${live_candidate_pods}"
live_deployments=$(kubectl get deployments.apps -A --request-timeout=30s -o json)
live_replica_sets=$(kubectl get replicasets.apps -A --request-timeout=30s -o json)
live_nodes=$(latest_nodes_json)
live_mode_lock=$(cleanup_boundary_snapshot "${live_nodes}" "${live_deployments}" "${live_replica_sets}" "${live_pods}")
planned_mode_lock=$(jq -c '.modeLock' <<< "${plan}")
jq -e --argjson planned "${planned_mode_lock}" --argjson live "${live_mode_lock}" \
  '$planned == $live' <<< '{}' >/dev/null || \
  die 'standalone anchor/fence identity changed after the cleanup plan was sealed; no Node state was modified'

# Keep the writer check as the final read-only gate before the first Node CAS.
# The boundary scan above has to enumerate resource-manager/Fault/Node state and
# can take long enough for a same-mode installer to create a DaemonSet while
# legitimately reusing the unchanged standalone lock.  Re-list both workload
# identities after that scan so such a writer cannot inherit this cleanup
# confirmation unnoticed.
final_pods=$(kubectl get pods -A --request-timeout=30s -o json)
final_candidate_pods=$(agent_pod_candidates "${final_pods}")
[[ $(jq 'length' <<< "${final_candidate_pods}") -eq 0 ]] || \
  die "a Node Agent Pod appeared at the final cleanup gate: ${final_candidate_pods}"
final_daemonsets=$(kubectl get daemonsets.apps -A --request-timeout=30s -o json)
final_candidate_ds=$(agent_daemonset_candidates "${final_daemonsets}")
[[ $(jq 'length' <<< "${final_candidate_ds}") -eq 0 ]] || \
  die "a Node Agent DaemonSet appeared at the final cleanup gate: ${final_candidate_ds}"

processed='[]'
cleanup_failed() {
  code=$?
  warn "state cleanup stopped after a CAS/validation failure; prior exact removals are recorded by plan ${plan_path}; no broader retry was attempted"
  exit "${code}"
}
trap cleanup_failed ERR INT TERM

while IFS= read -r item; do
  node=$(jq -r '.name' <<< "${item}")
  expected_uid=$(jq -r '.uid' <<< "${item}")
  expected_rv=$(jq -r '.resourceVersion' <<< "${item}")
  current=$(kubectl get node "${node}" --request-timeout=15s -o json)
  [[ $(jq -r '.metadata.uid' <<< "${current}") == "${expected_uid}" ]] || die "Node UID changed before cleanup: ${node}"
  [[ $(jq -r '.metadata.resourceVersion' <<< "${current}") == "${expected_rv}" ]] || die "Node changed after cleanup snapshot: ${node}"

  taint_count=$(jq '.taints|length' <<< "${item}")
  if (( taint_count > 0 )); then
    patch=$(jq -cn --arg rv "${expected_rv}" --argjson items "$(jq '.taints' <<< "${item}")" '
      [{op:"test",path:"/metadata/resourceVersion",value:$rv}] +
      [$items[] | {op:"test",path:("/spec/taints/"+(.index|tostring)),value:.object}] +
      [$items | sort_by(.index) | reverse[] | {op:"remove",path:("/spec/taints/"+(.index|tostring))}]
    ')
    current=$(kubectl patch node "${node}" --type=json -p "${patch}" --request-timeout=15s -o json)
    [[ $(jq -r '.metadata.uid' <<< "${current}") == "${expected_uid}" ]] || die "Node UID changed while removing taints: ${node}"
  fi

  condition_count=$(jq '.conditions|length' <<< "${item}")
  if (( condition_count > 0 )); then
    current_rv=$(jq -r '.metadata.resourceVersion' <<< "${current}")
    patch=$(jq -cn --arg rv "${current_rv}" --argjson items "$(jq '.conditions' <<< "${item}")" '
      [{op:"test",path:"/metadata/resourceVersion",value:$rv}] +
      [$items[] | {op:"test",path:("/status/conditions/"+(.index|tostring)),value:.object}] +
      [$items | sort_by(.index) | reverse[] | {op:"remove",path:("/status/conditions/"+(.index|tostring))}]
    ')
    current=$(kubectl patch node "${node}" --subresource=status --type=json -p "${patch}" --request-timeout=15s -o json)
    [[ $(jq -r '.metadata.uid' <<< "${current}") == "${expected_uid}" ]] || die "Node UID changed while removing Conditions: ${node}"
  fi
  processed=$(jq -cn --argjson values "${processed}" --arg node "${node}" '$values+[$node]')
done < <(jq -c '.nodes[]' <<< "${plan}")

trap - ERR INT TERM
result_path="${backup_dir}/cleanup-result.json"
jq -n --arg schema 'primus-safe.node-agent.state-cleanup-result/v1' --arg uid "${uid}" \
  --arg planSha256 "$(sha256sum "${plan_path}" | awk '{print $1}')" --arg completedAt "$(date +%FT%T%:z)" \
  --argjson processed "${processed}" --argjson taints "${target_taints}" --argjson conditions "${target_conditions}" \
  '{schemaVersion:$schema,clusterUid:$uid,planSha256:$planSha256,completedAt:$completedAt,
    processedNodes:$processed,removedTaints:$taints,removedConditions:$conditions}' > "${result_path}"
chmod 0440 "${result_path}"
(cd "${backup_dir}" && sha256sum cleanup-plan.json cleanup-result.json > SHA256SUMS)
python3 - "${backup_dir}" <<'PY'
import os,sys
fd=os.open(os.path.abspath(sys.argv[1]),os.O_RDONLY)
try: os.fsync(fd)
finally: os.close(fd)
PY
log 'exact Node Agent state cleanup completed. Foreign Conditions/taints, fencing, files, workloads, namespace, CRDs, and Faults were not changed.'
log "audit result: ${result_path}"
