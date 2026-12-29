#!/usr/bin/env bash

# Release only an integrated Node Agent fence. Workloads and durable
# transitions must already be quiescent; Node state itself is preserved.

set -Eeuo pipefail
umask 0027
readonly HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
readonly MODULE_DIR="$(cd -- "${HERE}/../.." && pwd -P)"
# shellcheck source=../lib/mode-lock.sh
source "${MODULE_DIR}/deploy/lib/mode-lock.sh"

readonly RESOURCE_NAME=primus-safe-node-agent
readonly MODE=integrated
NAMESPACE=primus-safe
STATE_ROOT="${MODULE_DIR}/logs-integrated"
CONFIRM_UID=''
DRY_RUN=false

log() { printf '[node-agent integrated release] %s\n' "$*" >&2; }
warn() { printf '[node-agent integrated release] WARNING: %s\n' "$*" >&2; }
die() { printf '[node-agent integrated release] ERROR: %s\n' "$*" >&2; exit 1; }

while (($#)); do
  case "$1" in
    --namespace) [[ $# -ge 2 ]] || die '--namespace requires a name'; NAMESPACE=$2; shift 2 ;;
    --state-root) [[ $# -ge 2 ]] || die '--state-root requires a path'; STATE_ROOT=$2; shift 2 ;;
    --confirm) [[ $# -ge 2 ]] || die '--confirm requires UID'; CONFIRM_UID=$2; shift 2 ;;
    --dry-run) DRY_RUN=true; shift ;;
    -h|--help) printf 'Usage: %s [--namespace NAME] [--state-root PATH] [--dry-run] [--confirm KUBE_SYSTEM_UID]\n' "$0"; exit 0 ;;
    *) die "unknown argument: $1" ;;
  esac
done
[[ "${NAMESPACE}" =~ ^[a-z0-9]([-a-z0-9]*[a-z0-9])?$ ]] || die 'invalid namespace'
[[ "${STATE_ROOT}" == /* && -d "${STATE_ROOT}" && -r "${STATE_ROOT}" ]] || die 'state root must be an existing readable absolute directory'
for command_name in kubectl jq python3; do command -v "${command_name}" >/dev/null 2>&1 || die "required command missing: ${command_name}"; done

uid=$(kubectl get namespace kube-system -o json | jq -er '.metadata.uid')
[[ -z "${CONFIRM_UID}" || "${CONFIRM_UID}" == "${uid}" ]] || die 'confirmation UID differs from the current cluster'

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
  die "delete every Node Agent DaemonSet, including renamed copies: ${candidate_ds}"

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
  die "wait for every Node Agent Pod, including renamed or Terminating copies: ${candidate_pods}"

state_blockers=0
while IFS= read -r node_dir; do
  if [[ -L "${node_dir}" ]]; then
    warn "symlink below shared state root blocks release: ${node_dir}"
    state_blockers=$((state_blockers+1))
    continue
  fi
  [[ -d "${node_dir}" ]] || continue
  pending_dir="${node_dir}/pending-observation"
  if [[ -e "${pending_dir}" || -L "${pending_dir}" ]]; then
    if [[ -L "${pending_dir}" || ! -d "${pending_dir}" ]]; then
      warn "unsafe pending-observation path blocks release: ${pending_dir}"
      state_blockers=$((state_blockers+1))
    else
      while IFS= read -r pending_file; do
        if [[ -L "${pending_file}" || ! -f "${pending_file}" ]]; then
          warn "unsafe pending-observation entry blocks release: node=$(basename -- "${node_dir}") file=${pending_file}"
          state_blockers=$((state_blockers+1))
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
        state_blockers=$((state_blockers+1))
      done < <(find "${pending_dir}" -mindepth 1 -maxdepth 1 -print | sort)
    fi
  fi
  wal="${node_dir}/state-transition.wal"
  if [[ -s "${wal}" ]]; then
    if ! latest_wal=$(jq -cs 'sort_by([.transitionId,.updatedAt])|group_by(.transitionId)|map(last)' "${wal}"); then
      warn "invalid transition WAL: ${wal}"; state_blockers=$((state_blockers+1)); continue
    fi
    if jq -e 'any(.[]; (.notificationRequired==true and .phase!="notification-acked") or
      (.notificationRequired!=true and (.phase!="committed" and .phase!="notification-acked")))' <<< "${latest_wal}" >/dev/null; then
      warn "unfinished transition WAL: ${wal}"; state_blockers=$((state_blockers+1))
    fi
  fi
  [[ ! -s "${node_dir}/webhook-outbox.jsonl" ]] || { warn "nonempty inherited webhook outbox: ${node_dir}"; state_blockers=$((state_blockers+1)); }
  if [[ -s "${node_dir}/webhook-pending.json" ]]; then
    if ! jq empty "${node_dir}/webhook-pending.json" >/dev/null 2>&1; then
      warn "invalid inherited webhook pending file: ${node_dir}"; state_blockers=$((state_blockers+1))
    elif jq -e 'if type=="object" then length>0 elif type=="array" then length>0 else true end' "${node_dir}/webhook-pending.json" >/dev/null; then
      warn "nonempty inherited webhook pending file: ${node_dir}"; state_blockers=$((state_blockers+1))
    fi
  fi
done < <(find "${STATE_ROOT}" -mindepth 1 -maxdepth 1 -print | sort)
(( state_blockers == 0 )) || die "${state_blockers} durable-state gate(s) block release"

nodes=$(kubectl get nodes --request-timeout=30s -o json)
anchors=$(mode_lock_anchor_records <<< "${nodes}")
jq -e --arg mode "${MODE}" --arg uid "${uid}" '
  length==1 and .[0].mode==$mode and .[0].clusterUid==$uid and
  .[0].uid==.[0].anchorNodeUid and (. [0].token|type=="string" and length>0) and
  (. [0].phase==null or .[0].phase=="releasing")
' <<< "${anchors}" >/dev/null || die 'a single active/releasing integrated anchor was not found'
anchor_name=$(jq -r '.[0].name' <<< "${anchors}")
anchor_uid=$(jq -r '.[0].anchorNodeUid' <<< "${anchors}")
token=$(jq -r '.[0].token' <<< "${anchors}")
anchor_phase=$(jq -r '.[0].phase // "active"' <<< "${anchors}")
locals=$(mode_lock_local_records <<< "${nodes}")
jq -e --arg mode "${MODE}" --arg uid "${uid}" --arg token "${token}" 'all(.[]; .mode==$mode and .clusterUid==$uid and .token==$token)' <<< "${locals}" >/dev/null || die 'conflicting/partial local fences exist; use recovery instead of release'
printf 'Integrated anchor to release last: %s uid=%s token=%s phase=%s\n' "${anchor_name}" "${anchor_uid}" "${token}" "${anchor_phase}"
printf 'Full-cluster local fences to remove (selector intentionally ignored):\n%s\n' "$(jq . <<< "${locals}")"

if [[ "${DRY_RUN}" == true || -z "${CONFIRM_UID}" ]]; then
  log "no mutation performed; rerun with --confirm ${uid}"
  exit 0
fi

current=$(kubectl get node "${anchor_name}" --request-timeout=15s -o json)
[[ $(jq -r '.metadata.uid' <<< "${current}") == "${anchor_uid}" ]] || die 'anchor Node UID changed'
current_phase=$(jq -r --arg key "${MODE_LOCK_ANN_ANCHOR_PHASE}" '.metadata.annotations[$key] // "active"' <<< "${current}")
if [[ "${current_phase}" == active ]]; then
  rv=$(jq -r '.metadata.resourceVersion' <<< "${current}")
  patch=$(jq -cn --arg rv "${rv}" --arg am "${MODE_LOCK_ANN_ANCHOR_MODE}" --arg at "${MODE_LOCK_ANN_ANCHOR_TOKEN}" \
    --arg ac "${MODE_LOCK_ANN_ANCHOR_CLUSTER_UID}" --arg au "${MODE_LOCK_ANN_ANCHOR_NODE_UID}" \
    --arg ap "${MODE_LOCK_ANN_ANCHOR_PHASE}" --arg mode "${MODE}" --arg token "${token}" \
    --arg uid "${uid}" --arg anchorUid "${anchor_uid}" '
    def p($k): "/metadata/annotations/"+($k|gsub("~";"~0")|gsub("/";"~1"));
    [{op:"test",path:"/metadata/resourceVersion",value:$rv},{op:"test",path:p($am),value:$mode},
     {op:"test",path:p($at),value:$token},{op:"test",path:p($ac),value:$uid},
     {op:"test",path:p($au),value:$anchorUid},{op:"add",path:p($ap),value:"releasing"}]')
  kubectl patch node "${anchor_name}" --type=json -p "${patch}" --request-timeout=15s >/dev/null || \
    die 'failed to mark anchor releasing; no local fence was removed'
elif [[ "${current_phase}" != releasing ]]; then
  die "anchor has an unsupported phase: ${current_phase}"
fi

nodes=$(kubectl get nodes --request-timeout=30s -o json)
anchors=$(mode_lock_anchor_records <<< "${nodes}")
jq -e --arg mode "${MODE}" --arg uid "${uid}" --arg token "${token}" '
  length==1 and .[0].mode==$mode and .[0].clusterUid==$uid and
  .[0].token==$token and .[0].uid==.[0].anchorNodeUid and .[0].phase=="releasing"
' <<< "${anchors}" >/dev/null || die 'releasing anchor verification failed'
locals=$(mode_lock_local_records <<< "${nodes}")
jq -e --arg mode "${MODE}" --arg uid "${uid}" --arg token "${token}" \
  'all(.[]; .mode==$mode and .clusterUid==$uid and .token==$token)' <<< "${locals}" >/dev/null || \
  die 'conflicting local fences appeared after release linearization'

while IFS= read -r record; do
  node=$(jq -r '.name' <<< "${record}"); node_uid=$(jq -r '.uid' <<< "${record}")
  current=$(kubectl get node "${node}" --request-timeout=15s -o json)
  [[ $(jq -r '.metadata.uid' <<< "${current}") == "${node_uid}" ]] || die "Node UID changed during release: ${node}"
  rv=$(jq -r '.metadata.resourceVersion' <<< "${current}")
  patch=$(jq -cn --arg rv "${rv}" --arg m "${MODE_LOCK_ANN_MODE}" --arg t "${MODE_LOCK_ANN_TOKEN}" --arg c "${MODE_LOCK_ANN_CLUSTER_UID}" --arg mode "${MODE}" --arg token "${token}" --arg uid "${uid}" '
    def p($k): "/metadata/annotations/"+($k|gsub("~";"~0")|gsub("/";"~1"));
    [{op:"test",path:"/metadata/resourceVersion",value:$rv},{op:"test",path:p($m),value:$mode},
     {op:"test",path:p($t),value:$token},{op:"test",path:p($c),value:$uid},
     {op:"remove",path:p($m)},{op:"remove",path:p($t)},{op:"remove",path:p($c)}]')
  kubectl patch node "${node}" --type=json -p "${patch}" --request-timeout=15s >/dev/null || die "local fence CAS failed for ${node}; anchor retained"
done < <(jq -c '.[]' <<< "${locals}")

after_local=$(kubectl get nodes --request-timeout=30s -o json)
remaining=$(mode_lock_local_records <<< "${after_local}" | jq --arg mode "${MODE}" --arg uid "${uid}" --arg token "${token}" '[.[]|select(.mode==$mode or .clusterUid==$uid or .token==$token)]|length')
(( remaining == 0 )) || die 'a local fence remains; anchor deliberately retained'

current=$(kubectl get node "${anchor_name}" --request-timeout=15s -o json)
[[ $(jq -r '.metadata.uid' <<< "${current}") == "${anchor_uid}" ]] || die 'anchor Node UID changed'
rv=$(jq -r '.metadata.resourceVersion' <<< "${current}")
patch=$(jq -cn --arg rv "${rv}" --arg am "${MODE_LOCK_ANN_ANCHOR_MODE}" --arg at "${MODE_LOCK_ANN_ANCHOR_TOKEN}" --arg ac "${MODE_LOCK_ANN_ANCHOR_CLUSTER_UID}" --arg au "${MODE_LOCK_ANN_ANCHOR_NODE_UID}" --arg ap "${MODE_LOCK_ANN_ANCHOR_PHASE}" --arg mode "${MODE}" --arg token "${token}" --arg uid "${uid}" --arg anchorUid "${anchor_uid}" '
  def p($k): "/metadata/annotations/"+($k|gsub("~";"~0")|gsub("/";"~1"));
  [{op:"test",path:"/metadata/resourceVersion",value:$rv},{op:"test",path:p($am),value:$mode},
   {op:"test",path:p($at),value:$token},{op:"test",path:p($ac),value:$uid},{op:"test",path:p($au),value:$anchorUid},{op:"test",path:p($ap),value:"releasing"},
   {op:"remove",path:p($am)},{op:"remove",path:p($at)},{op:"remove",path:p($ac)},{op:"remove",path:p($au)},{op:"remove",path:p($ap)}]')
kubectl patch node "${anchor_name}" --type=json -p "${patch}" --request-timeout=15s >/dev/null
final_nodes=$(kubectl get nodes --request-timeout=30s -o json)
[[ $(mode_lock_anchor_records <<< "${final_nodes}" | jq 'length') -eq 0 ]] || die 'anchor removal did not converge'
log 'integrated mode lock released; Conditions, taints, Faults, files, namespace, CRDs, and all workload resources remain untouched.'
