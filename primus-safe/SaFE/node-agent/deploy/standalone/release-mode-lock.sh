#!/usr/bin/env bash

set -Eeuo pipefail
umask 0027
readonly HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
# shellcheck source=lib/common.sh
source "${HERE}/lib/common.sh"

ENV_FILE="${HERE}/node-agent.env"
CONFIRM_UID=''
DRY_RUN=false
CONFIRM_ABSENT_STATE_ROOT=''
while (($#)); do
  case "$1" in
    --env) [[ $# -ge 2 ]] || die '--env requires a path'; ENV_FILE=$2; shift 2 ;;
    --confirm) [[ $# -ge 2 ]] || die '--confirm 后必须填写 kube-system UID'; CONFIRM_UID=$2; shift 2 ;;
    --confirm-absent-state-root) [[ $# -ge 2 ]] || die '--confirm-absent-state-root requires the exact configured path'; CONFIRM_ABSENT_STATE_ROOT=$2; shift 2 ;;
    --dry-run) DRY_RUN=true; shift ;;
    -h|--help) printf 'Usage: %s [--env PATH] [--dry-run] [--confirm KUBE_SYSTEM_UID] [--confirm-absent-state-root EXACT_PATH]\n' "$0"; exit 0 ;;
    *) die "unknown argument: $1" ;;
  esac
done

require_commands kubectl jq python3
load_env_file "${ENV_FILE}" node
validate_node_env
uid=$(cluster_uid)
[[ "${uid}" == "${CONFIRM_UID}" || "${DRY_RUN}" == true || -z "${CONFIRM_UID}" ]] || die '填写的确认 UID 与当前集群 kube-system UID 不一致'

# No canonical or renamed Node Agent workload may still be alive.  Names and
# ServiceAccounts alone are insufficient because either can be changed in a
# copied manifest; retain the mode+binary/image signature as a second identity.
daemonsets=$(kubectl get daemonsets.apps -A --request-timeout=30s -o json)
candidate_ds=$(jq -c --arg name "${RESOURCE_NAME}" '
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
   {kind:"DaemonSet",namespace:.metadata.namespace,name:.metadata.name,modes:$modes}]
' <<< "${daemonsets}")
[[ $(jq 'length' <<< "${candidate_ds}") -eq 0 ]] || \
  die "Node Agent DaemonSet (including a renamed copy) still exists: ${candidate_ds}"

all_pods=$(kubectl get pods -A --request-timeout=30s -o json)
candidate_pods=$(jq -c --arg name "${RESOURCE_NAME}" '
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
   {kind:"Pod",namespace:.metadata.namespace,name:.metadata.name,phase:(.status.phase // ""),modes:$modes}]
' <<< "${all_pods}")
[[ $(jq 'length' <<< "${candidate_pods}") -eq 0 ]] || \
  die "Node Agent Pods (including renamed or Terminating copies) still exist: ${candidate_pods}"

state_root_absent=false
assert_confirmed_absent_state_root() {
  [[ -n "${CONFIRM_ABSENT_STATE_ROOT}" && "${CONFIRM_ABSENT_STATE_ROOT}" == "${HOST_STATE_ROOT}" ]] || \
    die "configured state root is absent; explicitly pass --confirm-absent-state-root ${HOST_STATE_ROOT} after verifying it was intentionally removed"
  python3 - "${HOST_STATE_ROOT}" <<'PY'
import os,sys
path=sys.argv[1]
if not os.path.isabs(path): raise SystemExit('state root is not absolute')
try:
    os.lstat(path)
except FileNotFoundError:
    raise SystemExit(0)
raise SystemExit('the confirmed-absent state root now exists')
PY
}
if [[ -e "${HOST_STATE_ROOT}" || -L "${HOST_STATE_ROOT}" ]]; then
  [[ -z "${CONFIRM_ABSENT_STATE_ROOT}" ]] || die 'the state root exists; do not use --confirm-absent-state-root'
  [[ -d "${HOST_STATE_ROOT}" && ! -L "${HOST_STATE_ROOT}" && -r "${HOST_STATE_ROOT}" ]] || \
    die "shared state root must be a readable non-symlink directory: ${HOST_STATE_ROOT}"
else
  assert_confirmed_absent_state_root
  state_root_absent=true
  warn "configured standalone state root is confirmed absent: ${HOST_STATE_ROOT}"
fi
state_blockers=0
if [[ "${state_root_absent}" == false ]]; then
while IFS= read -r node_dir; do
  if [[ -L "${node_dir}" ]]; then
    warn "symlink below shared state root blocks release: ${node_dir}"
    state_blockers=$((state_blockers + 1))
    continue
  fi
  [[ -d "${node_dir}" ]] || continue
  pending_dir="${node_dir}/pending-observation"
  if [[ -e "${pending_dir}" || -L "${pending_dir}" ]]; then
    if [[ -L "${pending_dir}" || ! -d "${pending_dir}" ]]; then
      warn "unsafe pending-observation path blocks release: ${pending_dir}"
      state_blockers=$((state_blockers + 1))
    else
      while IFS= read -r pending_file; do
        if [[ -L "${pending_file}" || ! -f "${pending_file}" ]]; then
          warn "unsafe pending-observation entry blocks release: node=$(basename -- "${node_dir}") file=${pending_file}"
          state_blockers=$((state_blockers + 1))
          continue
        fi
        if ! pending_details=$(jq -c '
          def summary($slot;$v): {slot:$slot,monitorId:($v.monitorId//null),intentId:($v.intentId//null),generation:($v.generation//null)};
          if type!="object" then [{slot:"record",error:"JSON value is not an object"}]
          else [
            (if has("current") then (if (.current|type)=="object" then summary("current";.current) else {slot:"current",error:"slot is not an object"} end) else empty end),
            (if has("successor") then (if (.successor|type)=="object" then summary("successor";.successor) else {slot:"successor",error:"slot is not an object"} end) else empty end),
            (if (has("monitorId") or has("intentId") or has("generation") or ((has("current") or has("successor"))|not)) then summary("record";.) else empty end)
          ] end
        ' "${pending_file}" 2>/dev/null); then
          pending_details='[{"slot":"record","error":"invalid JSON"}]'
        fi
        warn "unresolved pending observation blocks release: node=$(basename -- "${node_dir}") file=${pending_file} details=${pending_details}"
        state_blockers=$((state_blockers + 1))
      done < <(find "${pending_dir}" -mindepth 1 -maxdepth 1 -print | sort)
    fi
  fi
  wal="${node_dir}/state-transition.wal"
  if [[ -s "${wal}" ]]; then
    # For each transition ID, only its latest snapshot matters.
    if ! latest_wal=$(jq -cs 'sort_by([.transitionId,.updatedAt]) | group_by(.transitionId) | map(last)' "${wal}"); then
      warn "invalid state transition WAL: ${wal}"
      state_blockers=$((state_blockers + 1))
      continue
    fi
    if jq -e '
      any(.[]; (.notificationRequired==true and .phase!="notification-acked") or
                (.notificationRequired!=true and (.phase!="committed" and .phase!="notification-acked")))
    ' <<< "${latest_wal}" >/dev/null; then
      warn "unfinished state transition WAL: ${wal}"
      state_blockers=$((state_blockers + 1))
    fi
  fi
  [[ ! -s "${node_dir}/webhook-outbox.jsonl" ]] || { warn "nonempty webhook outbox: ${node_dir}"; state_blockers=$((state_blockers + 1)); }
  if [[ -s "${node_dir}/webhook-pending.json" ]]; then
    if ! jq empty "${node_dir}/webhook-pending.json" >/dev/null 2>&1; then
      warn "invalid webhook pending state: ${node_dir}"
      state_blockers=$((state_blockers + 1))
    elif jq -e 'if type=="object" then length>0 elif type=="array" then length>0 else true end' "${node_dir}/webhook-pending.json" >/dev/null; then
      warn "nonempty webhook pending state: ${node_dir}"
      state_blockers=$((state_blockers + 1))
    fi
  fi
done < <(find "${HOST_STATE_ROOT}" -mindepth 1 -maxdepth 1 -print | sort)
fi
(( state_blockers == 0 )) || die "${state_blockers} durable-state gate(s) block lock release; reinstall the same mode/token/revision and let it converge"

nodes=$(latest_nodes_json)
anchors=$(mode_lock_anchor_records <<< "${nodes}")
jq -e --arg mode standalone --arg uid "${uid}" '
  length==1 and .[0].mode==$mode and .[0].clusterUid==$uid and
  .[0].uid==.[0].anchorNodeUid and (. [0].token|type=="string" and length>0) and
  (. [0].phase==null or .[0].phase=="releasing")
' <<< "${anchors}" >/dev/null || die 'a single active/releasing standalone anchor was not found'
anchor_name=$(jq -r '.[0].name' <<< "${anchors}")
anchor_uid=$(jq -r '.[0].anchorNodeUid' <<< "${anchors}")
token=$(jq -r '.[0].token' <<< "${anchors}")
anchor_phase=$(jq -r '.[0].phase // "active"' <<< "${anchors}")
locals=$(mode_lock_local_records <<< "${nodes}")
jq -e --arg mode standalone --arg uid "${uid}" --arg token "${token}" 'all(.[]; .mode==$mode and .clusterUid==$uid and .token==$token)' <<< "${locals}" >/dev/null || die 'conflicting/partial local fences exist; use recovery instead of release'
printf 'Anchor to release last: %s uid=%s token=%s phase=%s\n' "${anchor_name}" "${anchor_uid}" "${token}" "${anchor_phase}"
printf 'Local fences to remove across the full Node list (selector is intentionally ignored):\n%s\n' "$(jq . <<< "${locals}")"

if [[ "${DRY_RUN}" == true || -z "${CONFIRM_UID}" ]]; then
  log "预览完成，尚未释放锁。请在原命令中去掉 --dry-run，并追加：--confirm ${uid}。确认后将只删除上面列出的 local fence，随后删除 anchor。"
  exit 0
fi
assert_cluster_uid "${CONFIRM_UID}"

if [[ "${state_root_absent}" == true ]]; then
  # Recheck immediately before the release linearization CAS. A path that
  # reappeared after preview may contain unresolved durable state and blocks.
  assert_confirmed_absent_state_root
fi

# Linearization point: after this CAS every supported installer rejects the
# anchor. A failed release can safely resume from phase=releasing.
current_anchor=$(kubectl get node "${anchor_name}" --request-timeout=15s -o json)
[[ $(jq -r '.metadata.uid' <<< "${current_anchor}") == "${anchor_uid}" ]] || die 'anchor Node UID changed'
current_phase=$(jq -r --arg key "${ANN_ANCHOR_PHASE}" '.metadata.annotations[$key] // "active"' <<< "${current_anchor}")
if [[ "${current_phase}" == active ]]; then
  rv=$(jq -r '.metadata.resourceVersion' <<< "${current_anchor}")
  patch=$(jq -cn --arg rv "${rv}" --arg am "${ANN_ANCHOR_MODE}" --arg at "${ANN_ANCHOR_TOKEN}" \
    --arg ac "${ANN_ANCHOR_CLUSTER_UID}" --arg au "${ANN_ANCHOR_NODE_UID}" --arg ap "${ANN_ANCHOR_PHASE}" \
    --arg mode standalone --arg token "${token}" --arg uid "${uid}" --arg anchorUid "${anchor_uid}" '
    def p($k): "/metadata/annotations/"+($k|gsub("~";"~0")|gsub("/";"~1"));
    [{op:"test",path:"/metadata/resourceVersion",value:$rv},
     {op:"test",path:p($am),value:$mode},{op:"test",path:p($at),value:$token},
     {op:"test",path:p($ac),value:$uid},{op:"test",path:p($au),value:$anchorUid},
     {op:"add",path:p($ap),value:"releasing"}]')
  kubectl patch node "${anchor_name}" --type=json -p "${patch}" --request-timeout=15s >/dev/null || \
    die 'failed to mark anchor releasing; no local fence was removed'
elif [[ "${current_phase}" != releasing ]]; then
  die "anchor has an unsupported phase: ${current_phase}"
fi

nodes=$(latest_nodes_json)
anchors=$(mode_lock_anchor_records <<< "${nodes}")
jq -e --arg mode standalone --arg uid "${uid}" --arg token "${token}" '
  length==1 and .[0].mode==$mode and .[0].clusterUid==$uid and
  .[0].token==$token and .[0].uid==.[0].anchorNodeUid and .[0].phase=="releasing"
' <<< "${anchors}" >/dev/null || die 'releasing anchor verification failed'
locals=$(mode_lock_local_records <<< "${nodes}")
jq -e --arg mode standalone --arg uid "${uid}" --arg token "${token}" \
  'all(.[]; .mode==$mode and .clusterUid==$uid and .token==$token)' <<< "${locals}" >/dev/null || \
  die 'conflicting local fences appeared after release linearization'

while IFS= read -r record; do
  node=$(jq -r '.name' <<< "${record}")
  node_uid=$(jq -r '.uid' <<< "${record}")
  current=$(kubectl get node "${node}" -o json)
  [[ $(jq -r '.metadata.uid' <<< "${current}") == "${node_uid}" ]] || die "Node UID changed during release: ${node}"
  rv=$(jq -r '.metadata.resourceVersion' <<< "${current}")
  patch=$(jq -cn --arg rv "${rv}" --arg m "${ANN_MODE}" --arg t "${ANN_TOKEN}" --arg c "${ANN_CLUSTER_UID}" --arg mode standalone --arg token "${token}" --arg uid "${uid}" '
    def p($k): "/metadata/annotations/"+($k|gsub("~";"~0")|gsub("/";"~1"));
    [{op:"test",path:"/metadata/resourceVersion",value:$rv},
     {op:"test",path:p($m),value:$mode},{op:"test",path:p($t),value:$token},{op:"test",path:p($c),value:$uid},
     {op:"remove",path:p($m)},{op:"remove",path:p($t)},{op:"remove",path:p($c)}]
  ')
  kubectl patch node "${node}" --type=json -p "${patch}" --request-timeout=15s >/dev/null || die "local fence CAS failed for ${node}; anchor was not removed"
done < <(jq -c '.[]' <<< "${locals}")

after_local=$(latest_nodes_json)
remaining=$(mode_lock_local_records <<< "${after_local}" | jq --arg mode standalone --arg uid "${uid}" --arg token "${token}" '[.[]|select(.mode==$mode or .clusterUid==$uid or .token==$token)]|length')
(( remaining == 0 )) || die 'a local fence remains; anchor was deliberately retained'

current_anchor=$(kubectl get node "${anchor_name}" -o json)
[[ $(jq -r '.metadata.uid' <<< "${current_anchor}") == "${anchor_uid}" ]] || die 'anchor Node UID changed'
rv=$(jq -r '.metadata.resourceVersion' <<< "${current_anchor}")
patch=$(jq -cn --arg rv "${rv}" --arg am "${ANN_ANCHOR_MODE}" --arg at "${ANN_ANCHOR_TOKEN}" --arg ac "${ANN_ANCHOR_CLUSTER_UID}" --arg au "${ANN_ANCHOR_NODE_UID}" --arg ap "${ANN_ANCHOR_PHASE}" --arg mode standalone --arg token "${token}" --arg uid "${uid}" --arg anchorUid "${anchor_uid}" '
  def p($k): "/metadata/annotations/"+($k|gsub("~";"~0")|gsub("/";"~1"));
  [{op:"test",path:"/metadata/resourceVersion",value:$rv},
   {op:"test",path:p($am),value:$mode},{op:"test",path:p($at),value:$token},{op:"test",path:p($ac),value:$uid},{op:"test",path:p($au),value:$anchorUid},{op:"test",path:p($ap),value:"releasing"},
   {op:"remove",path:p($am)},{op:"remove",path:p($at)},{op:"remove",path:p($ac)},{op:"remove",path:p($au)},{op:"remove",path:p($ap)}]
')
kubectl patch node "${anchor_name}" --type=json -p "${patch}" --request-timeout=15s >/dev/null
final_nodes=$(latest_nodes_json)
[[ $(mode_lock_anchor_records <<< "${final_nodes}" | jq 'length') -eq 0 ]] || die 'anchor removal did not converge'
log 'mode lock released. Condition, taint, FSM, logs, webhook files, namespace, and Kubernetes resources remain untouched.'
