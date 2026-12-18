#!/usr/bin/env bash

# Recover a deleted standalone anchor as a durable, forward-only transaction.
# Once revocation starts this command never restores an old writer. Every
# intermediate state is deliberately rejected by the ordinary installer.

set -Eeuo pipefail
umask 0027
readonly HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
# shellcheck source=lib/common.sh
source "${HERE}/lib/common.sh"

readonly RECOVERY_TOOL="${MODULE_DIR}/hack/mode_lock_recovery.py"
ENV_FILE="${HERE}/node-agent.env"
WEBHOOK_ENV_FILE="${HERE}/webhook.env"
CONFIRM_UID=''
RESUME_DIR=''
DRY_RUN=false

usage() {
  cat <<'EOF'
Usage: recover-mode-lock.sh [--env PATH] [--webhook-env PATH] [--dry-run]
                            [--confirm KUBE_SYSTEM_UID] [--resume DIR]

A new confirmed run writes a durable transaction below HOST_STATE_ROOT before
its first Kubernetes mutation. If it stops for any reason, rerun with the exact
printed --resume DIR and --confirm UID. Never start a second recovery.
EOF
}

while (($#)); do
  case "$1" in
    --env) [[ $# -ge 2 ]] || die '--env requires a path'; ENV_FILE=$2; shift 2 ;;
    --webhook-env) [[ $# -ge 2 ]] || die '--webhook-env requires a path'; WEBHOOK_ENV_FILE=$2; shift 2 ;;
    --confirm) [[ $# -ge 2 ]] || die '--confirm 后必须填写 kube-system UID'; CONFIRM_UID=$2; shift 2 ;;
    --resume) [[ $# -ge 2 ]] || die '--resume requires an absolute transaction directory'; RESUME_DIR=$2; shift 2 ;;
    --dry-run) DRY_RUN=true; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown argument: $1" ;;
  esac
done

require_commands kubectl jq python3 sha256sum
load_env_file "${ENV_FILE}" node
validate_node_env
validate_config_bundle
[[ -x "${RECOVERY_TOOL}" || -r "${RECOVERY_TOOL}" ]] || die "recovery helper is missing: ${RECOVERY_TOOL}"
[[ -n "$(kubectl config current-context 2>/dev/null)" ]] || die 'kubectl has no current context'
kubectl get namespace "${NAMESPACE}" --request-timeout=15s >/dev/null || die "namespace does not exist: ${NAMESPACE}"
uid=$(cluster_uid)
[[ -d "${HOST_STATE_ROOT}" && -w "${HOST_STATE_ROOT}" && ! -L "${HOST_STATE_ROOT}" ]] || \
  die 'shared state root must be an existing writable non-symlink directory'
[[ -z "${RESUME_DIR}" || "${RESUME_DIR}" == /* ]] || die '--resume must be an absolute path'

scratch=$(mktemp -d)
cleanup_scratch() { rm -rf -- "${scratch}"; }
trap cleanup_scratch EXIT

candidate_daemonsets_json() {
  kubectl get daemonsets.apps -A --request-timeout=30s -o json | jq -c --arg name "${RESOURCE_NAME}" '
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
     {namespace:.metadata.namespace,name:.metadata.name,uid:.metadata.uid,
      deletionTimestamp:(.metadata.deletionTimestamp//null),
      managedBy:(.metadata.labels["app.kubernetes.io/managed-by"]//""),modes:$modes}]'
}

candidate_pods_json() {
  kubectl get pods -A --request-timeout=30s -o json | jq -c --arg name "${RESOURCE_NAME}" '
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
     {namespace:.metadata.namespace,name:.metadata.name,uid:.metadata.uid,
      phase:(.status.phase//""),deletionTimestamp:(.metadata.deletionTimestamp//null),
      ownerUids:[.metadata.ownerReferences[]?.uid],modes:$modes}]'
}

assert_only_canonical_writer() {
  local candidates conflicts pods pod_conflicts
  candidates=$(candidate_daemonsets_json)
  conflicts=$(jq -c --arg ns "${NAMESPACE}" --arg name "${RESOURCE_NAME}" --arg manager "${MANAGED_BY}" '
    [.[]|select(.namespace!=$ns or .name!=$name or .managedBy!=$manager or .modes!=["standalone"])]' <<< "${candidates}")
  [[ $(jq 'length' <<< "${conflicts}") -eq 0 ]] || die "foreign/renamed Node Agent DaemonSet blocks recovery: ${conflicts}"
  pods=$(candidate_pods_json)
  pod_conflicts=$(jq -c --arg ns "${NAMESPACE}" '
    [.[]|select(.namespace!=$ns or .modes!=["standalone"])]' <<< "${pods}")
  [[ $(jq 'length' <<< "${pod_conflicts}") -eq 0 ]] || die "foreign/renamed Node Agent Pod blocks recovery: ${pod_conflicts}"
}

wait_for_all_candidate_pods_zero() {
  local deadline=$((SECONDS + 300)) pods daemonsets ds_uid pod_conflicts ds_conflicts
  ds_uid=$(jq -r '.daemonSet.uid // empty' <<< "${PLAN}")
  while :; do
    daemonsets=$(candidate_daemonsets_json)
    pods=$(candidate_pods_json)
    ds_conflicts=$(jq -c --arg uid "${ds_uid}" '
      [.[]|select($uid=="" or .uid!=$uid or .deletionTimestamp==null)]' <<< "${daemonsets}")
    [[ $(jq 'length' <<< "${ds_conflicts}") -eq 0 ]] || die "an unplanned or non-terminating Node Agent DaemonSet appeared during quiesce: ${ds_conflicts}"
    pod_conflicts=$(jq -c --arg uid "${ds_uid}" '
      [.[]|select(if $uid=="" then .deletionTimestamp==null else ((.ownerUids|index($uid))==null) end)]' <<< "${pods}")
    [[ $(jq 'length' <<< "${pod_conflicts}") -eq 0 ]] || die "an unplanned Node Agent Pod appeared during quiesce: ${pod_conflicts}"
    [[ $(jq 'length' <<< "${daemonsets}") -eq 0 && $(jq 'length' <<< "${pods}") -eq 0 ]] && return 0
    (( SECONDS < deadline )) || die "timed out waiting for candidate Node Agent workloads to disappear: daemonsets=${daemonsets}, pods=${pods}"
    sleep 2
  done
}

canonical_configmap_json() {
  kubectl get configmap "${RESOURCE_NAME}" -n "${NAMESPACE}" --request-timeout=15s -o json
}

validate_live_configmap() {
  local plan=$1 cm cm_uid cm_revision live_docs source_docs
  cm=$(canonical_configmap_json) || die 'installed ConfigMap is required for recovery'
  cm_uid=$(jq -er '.metadata.uid' <<< "${cm}")
  cm_revision=$(jq -r '.data["bundle-revision"] // ""' <<< "${cm}" | tr -d '\r\n')
  [[ $(jq -r '.metadata.labels["app.kubernetes.io/managed-by"] // ""' <<< "${cm}") == "${MANAGED_BY}" ]] || \
    die 'installed ConfigMap is not standalone-owned'
  [[ "${cm_revision}" == "${CONFIG_REVISION}" ]] || die 'installed ConfigMap revision differs from the recovery source'
  live_docs=$(jq -cS '{monitors:(.data["monitors.yaml"]|fromjson),policy:(.data["fault-policy.yaml"]|fromjson)}' <<< "${cm}") || \
    die 'installed ConfigMap has invalid monitor/policy JSON'
  source_docs=$(jq -cnS --slurpfile monitors "${CONFIG_DIR}/monitors.yaml" --slurpfile policy "${CONFIG_DIR}/fault-policy.yaml" \
    '{monitors:$monitors[0],policy:$policy[0]}')
  [[ "${live_docs}" == "${source_docs}" ]] || die 'installed ConfigMap contents differ from the exact recovery revision'
  if [[ "${plan}" != null ]]; then
    [[ "${cm_uid}" == "$(jq -r '.configMap.uid' <<< "${plan}")" ]] || die 'ConfigMap UID changed during recovery'
  fi
  printf '%s' "${cm}"
}

phase_rank() {
  case "$1" in
    planned) echo 0 ;; old-fences-revoked) echo 1 ;; writers-stopped) echo 2 ;;
    state-prepared) echo 3 ;; state-migrated) echo 4 ;; anchor-recovering) echo 5 ;;
    targets-fenced) echo 6 ;; old-nontarget-cleared) echo 7 ;; active) echo 8 ;; completed) echo 9 ;;
    *) die "unknown recovery phase: $1" ;;
  esac
}

write_snapshot() { printf '%s\n' "$2" > "$1"; }

validate_frozen_targets() {
  local plan=$1 live expected actual
  live=$(target_nodes_json)
  expected=$(jq -c '[.targets[]|{name,uid}]|sort_by(.name)' <<< "${plan}")
  actual=$(jq -c '[.items[]|{name:.metadata.name,uid:.metadata.uid}]|sort_by(.name)' <<< "${live}")
  [[ "${actual}" == "${expected}" ]] || die "selector target name/UID set changed during recovery: planned=${expected}, live=${actual}"
}

advance() {
  PLAN=$(python3 "${RECOVERY_TOOL}" advance --transaction-dir "${TRANSACTION_DIR}" --expected "$1" --to "$2")
  PHASE=$(jq -r '.phase' <<< "${PLAN}")
}

journal_event() {
  local event=$1 payload=${2:-'{}'}
  jq -cn --arg transactionId "${TRANSACTION_ID}" --arg event "${event}" --argjson payload "${payload}" \
    '$payload + {transactionId:$transactionId,event:$event}' | mode_lock_fsync_json_line "${TRANSACTION_DIR}/journal.jsonl"
}

classify_node() {
  local operation=$1 node=$2 current_path="${scratch}/${operation}-${node}.json"
  kubectl get node "${node}" --request-timeout=15s -o json > "${current_path}"
  python3 "${RECOVERY_TOOL}" classify-node --transaction-dir "${TRANSACTION_DIR}" \
    --operation "${operation}" --node-json "${current_path}"
}

assert_anchor_recovering() {
  local records
  records=$(mode_lock_anchor_records <<< "$(latest_nodes_json)")
  jq -e --arg name "$(jq -r '.anchor.name' <<< "${PLAN}")" --arg nodeUid "$(jq -r '.anchor.uid' <<< "${PLAN}")" \
    --arg uid "${uid}" --arg token "${NEW_TOKEN}" '
    length==1 and .[0].name==$name and .[0].uid==$nodeUid and .[0].anchorNodeUid==$nodeUid and
    .[0].mode=="standalone" and .[0].clusterUid==$uid and .[0].token==$token and .[0].phase=="recovering"
  ' <<< "${records}" >/dev/null || die 'recovering anchor verification failed'
}

assert_anchor_recovering_or_active() {
  local records
  records=$(mode_lock_anchor_records <<< "$(latest_nodes_json)")
  jq -e --arg name "$(jq -r '.anchor.name' <<< "${PLAN}")" --arg nodeUid "$(jq -r '.anchor.uid' <<< "${PLAN}")" \
    --arg uid "${uid}" --arg token "${NEW_TOKEN}" '
    length==1 and .[0].name==$name and .[0].uid==$nodeUid and .[0].anchorNodeUid==$nodeUid and
    .[0].mode=="standalone" and .[0].clusterUid==$uid and .[0].token==$token and
    (.[0].phase=="recovering" or .[0].phase==null)
  ' <<< "${records}" >/dev/null || die 'recovery-owned anchor verification failed'
}

verify_local_fences() {
  local allow_revoked=$1 nodes
  nodes=$(latest_nodes_json)
  jq -e --argjson plan "${PLAN}" --arg uid "${uid}" --arg old "${OLD_TOKEN}" --arg new "${NEW_TOKEN}" \
    --arg m "${ANN_MODE}" --arg t "${ANN_TOKEN}" --arg c "${ANN_CLUSTER_UID}" --argjson allowRevoked "${allow_revoked}" '
    def target($name): first($plan.targets[]|select(.name==$name)) // null;
    def oldFence($name): first($plan.oldFences[]|select(.name==$name)) // null;
    . as $nodes |
    all($plan.targets[]; . as $want |
      any($nodes.items[]; .metadata.name==$want.name and .metadata.uid==$want.uid and
          .metadata.annotations[$m]=="standalone" and .metadata.annotations[$t]==$new and .metadata.annotations[$c]==$uid)) and
    all($nodes.items[]; . as $node |
      (target($node.metadata.name) as $target |
       oldFence($node.metadata.name) as $oldFence |
       (($node.metadata.annotations[$m]//null)!=null or ($node.metadata.annotations[$t]//null)!=null or ($node.metadata.annotations[$c]//null)!=null) as $present |
       ($present|not) or
       ($target!=null and $node.metadata.uid==$target.uid and
        $node.metadata.annotations[$m]=="standalone" and $node.metadata.annotations[$t]==$new and $node.metadata.annotations[$c]==$uid) or
       ($allowRevoked and $oldFence!=null and $target==null and $node.metadata.uid==$oldFence.uid and
        $node.metadata.annotations[$m]=="revoked" and $node.metadata.annotations[$t]==$old and $node.metadata.annotations[$c]==$uid)))
  ' <<< "${nodes}" >/dev/null || die 'local fence set differs from the exact frozen target/UID plan'
}

remove_old_nontarget_fence() {
  local node=$1 decision action rv node_uid patch response reconciled
  decision=$(classify_node cleanup "${node}")
  action=$(jq -r '.action' <<< "${decision}")
  node_uid=$(jq -r --arg node "${node}" '.oldFences[]|select(.name==$node)|.uid' <<< "${PLAN}")
  if [[ "${action}" == reused ]]; then
    journal_event cleanup-reused "$(jq -cn --arg node "${node}" --arg nodeUid "${node_uid}" '{node:$node,nodeUid:$nodeUid}')"
    return 0
  fi
  [[ "${action}" == apply ]] || die "unsupported cleanup decision for ${node}: ${decision}"
  rv=$(jq -r '.resourceVersion' <<< "${decision}")
  patch=$(jq -cn --arg rv "${rv}" --arg m "${ANN_MODE}" --arg t "${ANN_TOKEN}" --arg c "${ANN_CLUSTER_UID}" \
    --arg old "${OLD_TOKEN}" --arg uid "${uid}" '
    def p($k): "/metadata/annotations/"+($k|gsub("~";"~0")|gsub("/";"~1"));
    [{op:"test",path:"/metadata/resourceVersion",value:$rv},{op:"test",path:p($m),value:"revoked"},
     {op:"test",path:p($t),value:$old},{op:"test",path:p($c),value:$uid},
     {op:"remove",path:p($m)},{op:"remove",path:p($t)},{op:"remove",path:p($c)}]')
  journal_event cleanup-patch-planned "$(jq -cn --arg node "${node}" --arg nodeUid "${node_uid}" --arg rv "${rv}" --argjson patch "${patch}" '{node:$node,nodeUid:$nodeUid,preResourceVersion:$rv,patch:$patch}')"
  if ! response=$(kubectl patch node "${node}" --type=json -p "${patch}" --request-timeout=15s -o json); then
    if reconciled=$(classify_node cleanup "${node}" 2>/dev/null) && [[ $(jq -r '.action' <<< "${reconciled}") == reused ]]; then
      journal_event cleanup-patch-reconciled "$(jq -cn --arg node "${node}" --arg nodeUid "${node_uid}" '{node:$node,nodeUid:$nodeUid}')"
      return 0
    fi
    journal_event cleanup-patch-outcome-unknown "$(jq -cn --arg node "${node}" --arg nodeUid "${node_uid}" '{node:$node,nodeUid:$nodeUid}')"
    return 1
  fi
  [[ $(jq -r '.metadata.uid' <<< "${response}") == "${node_uid}" ]] || die "cleanup response Node UID changed: ${node}"
  reconciled=$(classify_node cleanup "${node}")
  [[ $(jq -r '.action' <<< "${reconciled}") == reused ]] || die "cleanup response did not remove exact fence: ${node}"
  journal_event cleanup-patch-applied "$(jq -cn --arg node "${node}" --arg nodeUid "${node_uid}" --arg rv "$(jq -r '.metadata.resourceVersion' <<< "${response}")" '{node:$node,nodeUid:$nodeUid,newResourceVersion:$rv}')"
}

activate_anchor() {
  local node decision action node_uid rv patch response reconciled
  node=$(jq -r '.anchor.name' <<< "${PLAN}")
  node_uid=$(jq -r '.anchor.uid' <<< "${PLAN}")
  decision=$(classify_node activate "${node}")
  action=$(jq -r '.action' <<< "${decision}")
  if [[ "${action}" == reused ]]; then
    journal_event anchor-activation-reused "$(jq -cn --arg node "${node}" --arg nodeUid "${node_uid}" '{node:$node,nodeUid:$nodeUid}')"
    return 0
  fi
  [[ "${action}" == apply ]] || die "unsupported anchor activation decision: ${decision}"
  rv=$(jq -r '.resourceVersion' <<< "${decision}")
  patch=$(jq -cn --arg rv "${rv}" --arg am "${ANN_ANCHOR_MODE}" --arg at "${ANN_ANCHOR_TOKEN}" \
    --arg ac "${ANN_ANCHOR_CLUSTER_UID}" --arg au "${ANN_ANCHOR_NODE_UID}" --arg ap "${ANN_ANCHOR_PHASE}" \
    --arg token "${NEW_TOKEN}" --arg uid "${uid}" --arg nodeUid "${node_uid}" '
    def p($k): "/metadata/annotations/"+($k|gsub("~";"~0")|gsub("/";"~1"));
    [{op:"test",path:"/metadata/resourceVersion",value:$rv},{op:"test",path:p($am),value:"standalone"},
     {op:"test",path:p($at),value:$token},{op:"test",path:p($ac),value:$uid},
     {op:"test",path:p($au),value:$nodeUid},{op:"test",path:p($ap),value:"recovering"},
     {op:"remove",path:p($ap)}]')
  journal_event anchor-activation-planned "$(jq -cn --arg node "${node}" --arg nodeUid "${node_uid}" --arg rv "${rv}" --argjson patch "${patch}" '{node:$node,nodeUid:$nodeUid,preResourceVersion:$rv,patch:$patch}')"
  if ! response=$(kubectl patch node "${node}" --type=json -p "${patch}" --request-timeout=15s -o json); then
    if reconciled=$(classify_node activate "${node}" 2>/dev/null) && [[ $(jq -r '.action' <<< "${reconciled}") == reused ]]; then
      journal_event anchor-activation-reconciled "$(jq -cn --arg node "${node}" --arg nodeUid "${node_uid}" '{node:$node,nodeUid:$nodeUid}')"
      return 0
    fi
    journal_event anchor-activation-outcome-unknown "$(jq -cn --arg node "${node}" --arg nodeUid "${node_uid}" '{node:$node,nodeUid:$nodeUid}')"
    return 1
  fi
  [[ $(jq -r '.metadata.uid' <<< "${response}") == "${node_uid}" ]] || die 'anchor activation response UID changed'
  reconciled=$(classify_node activate "${node}")
  [[ $(jq -r '.action' <<< "${reconciled}") == reused ]] || die 'anchor activation did not reach the exact active state'
  journal_event anchor-activation-applied "$(jq -cn --arg node "${node}" --arg nodeUid "${node_uid}" --arg rv "$(jq -r '.metadata.resourceVersion' <<< "${response}")" '{node:$node,nodeUid:$nodeUid,newResourceVersion:$rv}')"
}

assert_only_canonical_writer
if [[ -n "${RESUME_DIR}" ]]; then
  TRANSACTION_DIR=$(cd -- "${RESUME_DIR}" 2>/dev/null && pwd -P) || die "resume directory does not exist: ${RESUME_DIR}"
  PLAN=$(python3 "${RECOVERY_TOOL}" validate-plan --transaction-dir "${TRANSACTION_DIR}" \
    --state-root "${HOST_STATE_ROOT}" --cluster-uid "${uid}" --revision "${CONFIG_REVISION}" \
    --namespace "${NAMESPACE}" --resource-name "${RESOURCE_NAME}") || die 'resume transaction does not match this cluster/configuration'
  validate_live_configmap "${PLAN}" >/dev/null
  validate_frozen_targets "${PLAN}"
else
  nodes=$(latest_nodes_json)
  anchors=$(mode_lock_anchor_records <<< "${nodes}")
  [[ $(jq 'length' <<< "${anchors}") -eq 0 ]] || die 'ordinary/torn anchor state exists; only --resume may continue a recovery-owned anchor'
  locals=$(mode_lock_local_records <<< "${nodes}")
  [[ $(jq 'length' <<< "${locals}") -gt 0 ]] || die 'no orphan local fences were found'
  targets=$(target_nodes_json)
  [[ $(jq '.items|length' <<< "${targets}") -gt 0 ]] || die 'selector matches no Nodes'
  cm=$(validate_live_configmap null)
  ds=$(kubectl get daemonset.apps "${RESOURCE_NAME}" -n "${NAMESPACE}" --ignore-not-found -o json)
  [[ -n "${ds}" ]] || ds=null
  printf 'Deleted-anchor recovery plan:\n  cluster UID: %s\n  revision: %s\n' "${uid}" "${CONFIG_REVISION}"
  printf '  orphan Nodes: %s\n  frozen targets: %s\n' \
    "$(jq -r '[.[].name]|join(",")' <<< "${locals}")" "$(jq -r '[.items[].metadata.name]|sort|join(",")' <<< "${targets}")"
  if [[ "${DRY_RUN}" == true || -z "${CONFIRM_UID}" ]]; then
    log "预览完成，尚未执行恢复。请在原命令中去掉 --dry-run，并追加：--confirm ${uid}。脚本会先创建持久恢复事务，然后才执行第一次修改。"
    exit 0
  fi
  assert_cluster_uid "${CONFIRM_UID}"
  write_snapshot "${scratch}/nodes.json" "${nodes}"
  write_snapshot "${scratch}/targets.json" "${targets}"
  write_snapshot "${scratch}/configmap.json" "${cm}"
  write_snapshot "${scratch}/daemonset.json" "${ds}"
  TRANSACTION_DIR="${HOST_STATE_ROOT}/installer/lock-recovery-$(date +%Y%m%dT%H%M%S%z)-$(new_uuid)"
  log "persisting recovery transaction before any Kubernetes mutation: ${TRANSACTION_DIR}"
  PLAN=$(python3 "${RECOVERY_TOOL}" create-plan --transaction-dir "${TRANSACTION_DIR}" \
    --state-root "${HOST_STATE_ROOT}" --cluster-uid "${uid}" --revision "${CONFIG_REVISION}" \
    --namespace "${NAMESPACE}" --resource-name "${RESOURCE_NAME}" --nodes-json "${scratch}/nodes.json" \
    --targets-json "${scratch}/targets.json" --configmap-json "${scratch}/configmap.json" \
    --daemonset-json "${scratch}/daemonset.json") || die 'could not persist the recovery plan; no Kubernetes mutation was attempted'
fi

PHASE=$(jq -r '.phase' <<< "${PLAN}")
TRANSACTION_ID=$(jq -r '.transactionId' <<< "${PLAN}")
OLD_TOKEN=$(jq -r '.oldToken' <<< "${PLAN}")
NEW_TOKEN=$(jq -r '.newToken' <<< "${PLAN}")
MODE_LOCK_ATTEMPT_ID="${TRANSACTION_ID}"
MODE_LOCK_JOURNAL="${TRANSACTION_DIR}/journal.jsonl"
export MODE_LOCK_ATTEMPT_ID MODE_LOCK_JOURNAL
log "recovery transaction=${TRANSACTION_DIR}, phase=${PHASE}, oldToken=${OLD_TOKEN}, newToken=${NEW_TOKEN}"

if [[ "${DRY_RUN}" == true || -z "${CONFIRM_UID}" ]]; then
  log "恢复事务检查完成，尚未继续执行。请使用：$0 --env ${ENV_FILE} --webhook-env ${WEBHOOK_ENV_FILE} --resume ${TRANSACTION_DIR} --confirm ${uid}"
  exit 0
fi
assert_cluster_uid "${CONFIRM_UID}"
recovery_failed() {
  local code=$?
  warn "恢复在阶段 ${PHASE} 安全停止。只能使用以下命令继续：$0 --env ${ENV_FILE} --webhook-env ${WEBHOOK_ENV_FILE} --resume ${TRANSACTION_DIR} --confirm ${uid}"
  exit "${code}"
}
trap recovery_failed ERR INT TERM

if [[ "${PHASE}" == planned ]]; then
  while IFS= read -r record; do
    node=$(jq -r '.name' <<< "${record}")
    node_uid=$(jq -r '.uid' <<< "${record}")
    decision=$(classify_node revoke "${node}")
    mode_lock_cas_set_annotations "${node}" "$(jq -c '.planned' <<< "${decision}")" recovery-revoke \
      "$(jq -c '.expectedPrior' <<< "${decision}")" "${node_uid}" || die "could not precisely revoke old fence on ${node}"
  done < <(jq -c '.oldFences[]' <<< "${PLAN}")
  revoked_nodes=$(latest_nodes_json)
  jq -e --argjson plan "${PLAN}" --arg m "${ANN_MODE}" --arg t "${ANN_TOKEN}" --arg c "${ANN_CLUSTER_UID}" \
    --arg old "${OLD_TOKEN}" --arg uid "${uid}" '
    . as $nodes | all($plan.oldFences[]; . as $want | any($nodes.items[]; .metadata.name==$want.name and .metadata.uid==$want.uid and
      .metadata.annotations[$m]=="revoked" and .metadata.annotations[$t]==$old and .metadata.annotations[$c]==$uid))' \
    <<< "${revoked_nodes}" >/dev/null || die 'not every planned old fence reached the exact revoked state'
  [[ $(mode_lock_anchor_records <<< "${revoked_nodes}" | jq 'length') -eq 0 ]] || die 'an anchor appeared during old-fence revocation'
  advance planned old-fences-revoked
fi

if [[ "${PHASE}" == old-fences-revoked ]]; then
  ds_plan=$(jq -c '.daemonSet' <<< "${PLAN}")
  current_ds=$(kubectl get daemonset.apps "${RESOURCE_NAME}" -n "${NAMESPACE}" --ignore-not-found -o json)
  if [[ "${ds_plan}" == null ]]; then
    [[ -z "${current_ds}" ]] || die 'an unplanned DaemonSet appeared during recovery'
    journal_event daemonset-delete-reused '{}'
  elif [[ -n "${current_ds}" ]]; then
    ds_uid=$(jq -r '.uid' <<< "${ds_plan}")
    ds_rv=$(jq -r '.metadata.resourceVersion' <<< "${current_ds}")
    [[ $(jq -r '.metadata.uid' <<< "${current_ds}") == "${ds_uid}" ]] || die 'DaemonSet UID changed before quiesce'
    [[ "${ds_rv}" == "$(jq -r '.resourceVersion' <<< "${ds_plan}")" ]] || die 'DaemonSet resourceVersion changed before quiesce'
    [[ $(jq -r '.metadata.generation' <<< "${current_ds}") == "$(jq -r '.generation' <<< "${ds_plan}")" ]] || \
      die 'DaemonSet spec generation changed before quiesce'
    delete_uri="/apis/apps/v1/namespaces/${NAMESPACE}/daemonsets/${RESOURCE_NAME}"
    journal_event daemonset-delete-planned "$(jq -cn --arg uid "${ds_uid}" --arg rv "${ds_rv}" --arg uri "${delete_uri}" '{uid:$uid,resourceVersion:$rv,uri:$uri}')"
    # Normal `kubectl delete` has no portable UID/resourceVersion precondition
    # flag and `delete --raw` cannot carry a DeleteOptions body. The helper uses
    # a short-lived authenticated kubectl proxy and submits both API preconditions.
    if ! python3 "${MODULE_DIR}/hack/kubectl_delete_uid.py" \
      --resource daemonset --namespace "${NAMESPACE}" --name "${RESOURCE_NAME}" \
      --uid "${ds_uid}" --resource-version "${ds_rv}" \
      --propagation-policy Background --timeout-seconds 30 >/dev/null; then
      current_ds=$(kubectl get daemonset.apps "${RESOURCE_NAME}" -n "${NAMESPACE}" --ignore-not-found -o json)
      [[ -z "${current_ds}" ]] || { journal_event daemonset-delete-outcome-unknown '{}'; die 'DaemonSet delete outcome is unknown'; }
      journal_event daemonset-delete-reconciled '{}'
    else
      journal_event daemonset-delete-applied '{}'
    fi
  else
    journal_event daemonset-delete-reused '{}'
  fi
  wait_for_all_candidate_pods_zero
  advance old-fences-revoked writers-stopped
fi

if (( $(phase_rank "${PHASE}") >= $(phase_rank writers-stopped) && $(phase_rank "${PHASE}") < $(phase_rank active) )); then
  wait_for_all_candidate_pods_zero
fi
if [[ "${PHASE}" == writers-stopped ]]; then
  [[ $(mode_lock_anchor_records <<< "$(latest_nodes_json)" | jq 'length') -eq 0 ]] || die 'new anchor exists before state migration'
  python3 "${RECOVERY_TOOL}" prepare-state --transaction-dir "${TRANSACTION_DIR}" >/dev/null
  advance writers-stopped state-prepared
fi
if [[ "${PHASE}" == state-prepared ]]; then
  [[ $(mode_lock_anchor_records <<< "$(latest_nodes_json)" | jq 'length') -eq 0 ]] || die 'new anchor exists before state migration'
  python3 "${RECOVERY_TOOL}" migrate-state --transaction-dir "${TRANSACTION_DIR}" >/dev/null
  python3 "${RECOVERY_TOOL}" verify-state --transaction-dir "${TRANSACTION_DIR}" >/dev/null
  advance state-prepared state-migrated
fi

if [[ "${PHASE}" == state-migrated ]]; then
  python3 "${RECOVERY_TOOL}" verify-state --transaction-dir "${TRANSACTION_DIR}" >/dev/null
  validate_frozen_targets "${PLAN}"
  anchor=$(jq -r '.anchor.name' <<< "${PLAN}")
  anchor_uid=$(jq -r '.anchor.uid' <<< "${PLAN}")
  decision=$(classify_node anchor "${anchor}")
  mode_lock_cas_set_annotations "${anchor}" "$(jq -c '.planned' <<< "${decision}")" recovery-anchor \
    "$(jq -c '.expectedPrior' <<< "${decision}")" "${anchor_uid}" || die 'could not create the recovering anchor'
  assert_anchor_recovering
  advance state-migrated anchor-recovering
fi

if [[ "${PHASE}" == anchor-recovering ]]; then
  python3 "${RECOVERY_TOOL}" verify-state --transaction-dir "${TRANSACTION_DIR}" >/dev/null
  validate_frozen_targets "${PLAN}"
  assert_anchor_recovering
  while IFS= read -r record; do
    node=$(jq -r '.name' <<< "${record}")
    node_uid=$(jq -r '.uid' <<< "${record}")
    decision=$(classify_node target "${node}")
    mode_lock_cas_set_annotations "${node}" "$(jq -c '.planned' <<< "${decision}")" recovery-target \
      "$(jq -c '.expectedPrior' <<< "${decision}")" "${node_uid}" || die "could not install the new target fence on ${node}"
  done < <(jq -c '.targets[]' <<< "${PLAN}")
  verify_local_fences true
  advance anchor-recovering targets-fenced
fi

if [[ "${PHASE}" == targets-fenced ]]; then
  python3 "${RECOVERY_TOOL}" verify-state --transaction-dir "${TRANSACTION_DIR}" >/dev/null
  assert_anchor_recovering
  while IFS= read -r record; do
    node=$(jq -r '.name' <<< "${record}")
    jq -e --arg node "${node}" '[.targets[].name]|index($node)!=null' <<< "${PLAN}" >/dev/null && continue
    remove_old_nontarget_fence "${node}"
  done < <(jq -c '.oldFences[]' <<< "${PLAN}")
  verify_local_fences false
  advance targets-fenced old-nontarget-cleared
fi

if [[ "${PHASE}" == old-nontarget-cleared ]]; then
  wait_for_all_candidate_pods_zero
  validate_live_configmap "${PLAN}" >/dev/null
  validate_frozen_targets "${PLAN}"
  python3 "${RECOVERY_TOOL}" verify-state --transaction-dir "${TRANSACTION_DIR}" >/dev/null
  assert_anchor_recovering_or_active
  verify_local_fences false
  activate_anchor
  final_nodes=$(latest_nodes_json)
  mode_lock_assert_single_anchor "${final_nodes}" standalone "${uid}" "${NEW_TOKEN}" || die 'active anchor verification failed'
  verify_local_fences false
  advance old-nontarget-cleared active
fi

if [[ "${PHASE}" == active ]]; then
  log 'fencing commit is active; invoking the ordinary installer for manifest and rollout validation'
  "${HERE}/install.sh" --env "${ENV_FILE}" --webhook-env "${WEBHOOK_ENV_FILE}"
  advance active completed
fi

if [[ "${PHASE}" == completed ]]; then
  python3 "${RECOVERY_TOOL}" release-claim --transaction-dir "${TRANSACTION_DIR}"
  trap - ERR INT TERM
  log "deleted-anchor recovery completed; audit transaction retained at ${TRANSACTION_DIR}"
fi
