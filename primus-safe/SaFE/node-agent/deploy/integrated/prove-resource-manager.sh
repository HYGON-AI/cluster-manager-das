#!/usr/bin/env bash

# Live no-action Condition -> Fault -> recovery canary. All mutations are
# receipt-owned and use UID/resourceVersion/value tests.

set -Eeuo pipefail
umask 0027
readonly HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
NAMESPACE=primus-safe; SELECTOR='hygon.com/hcu=true'; OUTPUT=''; CONFIRM_UID=''; MONITOR_ID=990
log() { printf '[node-agent RM canary] %s\n' "$*" >&2; }
die() { printf '[node-agent RM canary] ERROR: %s\n' "$*" >&2; exit 1; }
while (($#)); do
  case "$1" in
    --namespace) NAMESPACE=${2:?}; shift 2 ;;
    --selector) SELECTOR=${2:?}; shift 2 ;;
    --output) OUTPUT=${2:?}; shift 2 ;;
    --confirm) CONFIRM_UID=${2:?}; shift 2 ;;
    --monitor-id) MONITOR_ID=${2:?}; shift 2 ;;
    -h|--help) printf 'Usage: %s --output FILE --confirm KUBE_SYSTEM_UID [--namespace NAME] [--selector KEY=VALUE] [--monitor-id 990]\n' "$0"; exit 0 ;;
    *) die "unknown argument: $1" ;;
  esac
done
for command_name in kubectl jq sha256sum python3; do command -v "${command_name}" >/dev/null || die "required command missing: ${command_name}"; done
[[ "${MONITOR_ID}" =~ ^[0-9]{3}$ ]] || die 'canary monitor ID must contain exactly three digits'
[[ -n "${OUTPUT}" && "${OUTPUT}" == /* && ! -e "${OUTPUT}" ]] || die 'a new absolute --output path is required'
output_parent=$(dirname -- "${OUTPUT}")
[[ -d "${output_parent}" && ! -L "${output_parent}" && -w "${output_parent}" ]] || die 'receipt output parent must be a writable non-symlink directory'
cluster_uid=$(kubectl get namespace kube-system -o json | jq -er '.metadata.uid')
[[ "${CONFIRM_UID}" == "${cluster_uid}" ]] || die "confirmation required: --confirm ${cluster_uid}"
node=$(kubectl get nodes -l "${SELECTOR}" -o json | jq -er '[.items[]|select(any(.status.conditions[]?;.type=="Ready" and .status=="True"))|.metadata.name]|sort|first')
[[ -n "${node}" ]] || die 'no Ready target Node is available for the RM canary'
# Check the exact selected Node before creating any temporary policy/Condition.
auth_deadline=$((SECONDS+${PRIMUS_SAFE_CANARY_AUTH_WAIT_SECONDS:-30}))
while :; do
  if kubectl auth can-i get "nodes/${node}" --subresource=status --quiet && kubectl auth can-i patch "nodes/${node}" --subresource=status --quiet; then break; fi
  (( SECONDS < auth_deadline )) || die "canary authorization for ${node} is not synchronized; check SaFE installation membership and the resource-manager scope syncer"
  sleep 1
done
condition_type="primus-safe.${MONITOR_ID}"
config_key="node_agent_consumer_canary_${MONITOR_ID}"
fault_name="${node}-${MONITOR_ID}"
reason="PrimusNodeAgentConsumerCanary"
attempt="rm-canary-$(date +%Y%m%dT%H%M%S%z)-$RANDOM"
message="${attempt} no-action consumer proof"
policy_added=false; condition_added=false; fault_uid=''

patch_condition_absent() {
  local current rv conditions patch
  current=$(kubectl get node "${node}" -o json)
  rv=$(jq -er '.metadata.resourceVersion' <<< "${current}")
  conditions=$(jq -c --arg type "${condition_type}" --arg reason "${reason}" --arg message "${message}" \
    '[.status.conditions[]?|select(.type!=$type or .reason!=$reason or .message!=$message)]' <<< "${current}")
  [[ $(jq 'length' <<< "${conditions}") -lt $(jq '.status.conditions|length' <<< "${current}") ]] || return 0
  patch=$(jq -cn --arg rv "${rv}" --argjson conditions "${conditions}" '
    [{op:"test",path:"/metadata/resourceVersion",value:$rv},{op:"replace",path:"/status/conditions",value:$conditions}]')
  kubectl patch node "${node}" --subresource=status --type=json -p "${patch}" --request-timeout=15s >/dev/null
}

remove_policy_key() {
  local cm uid rv value path patch
  cm=$(kubectl get configmap primus-safe-fault -n "${NAMESPACE}" -o json) || return 1
  value=$(jq -r --arg key "${config_key}" '.data[$key] // empty' <<< "${cm}")
  [[ -n "${value}" ]] || return 0
  [[ "${value}" == "{\"action\":\"\",\"id\":\"${MONITOR_ID}\",\"isAutoRepair\":true,\"toggle\":\"on\"}" ]] || return 1
  uid=$(jq -er '.metadata.uid' <<< "${cm}"); rv=$(jq -er '.metadata.resourceVersion' <<< "${cm}")
  path="/data/${config_key}"
  patch=$(jq -cn --arg uid "${uid}" --arg rv "${rv}" --arg path "${path}" --arg value "${value}" '
    [{op:"test",path:"/metadata/uid",value:$uid},{op:"test",path:"/metadata/resourceVersion",value:$rv},
     {op:"test",path:$path,value:$value},{op:"remove",path:$path}]')
  kubectl patch configmap primus-safe-fault -n "${NAMESPACE}" --type=json -p "${patch}" --request-timeout=15s >/dev/null
}

cleanup() {
  local status=$?
  set +e
  [[ "${condition_added}" == false ]] || patch_condition_absent
  [[ "${policy_added}" == false ]] || remove_policy_key
  if ((status != 0)); then
    log 'canary failed; exact cleanup was attempted and the deployment must remain stopped'
  fi
}
trap cleanup EXIT

cm=$(kubectl get configmap primus-safe-fault -n "${NAMESPACE}" -o json)
jq -e --arg id "${MONITOR_ID}" --arg key "${config_key}" '
  .metadata.deletionTimestamp==null and (.data[$key] // null)==null and
  all(.data[]; ((fromjson?).id // "") != $id)
' <<< "${cm}" >/dev/null || die 'reserved canary ID/key is already present in the live fault policy'
nodes=$(kubectl get nodes -o json)
jq -e --arg type "${condition_type}" --arg id "${MONITOR_ID}" '
  all(.items[]; all(.status.conditions[]?;.type!=$type) and all(.spec.taints[]?;.key!=$type))
' <<< "${nodes}" >/dev/null || die 'reserved canary Condition/taint already exists'
faults=$(kubectl get faults.hygon.com -o json)
jq -e --arg id "${MONITOR_ID}" 'all(.items[];(.spec.monitorId // "")!=$id)' <<< "${faults}" >/dev/null || die 'reserved canary Fault already exists'

uid=$(jq -er '.metadata.uid' <<< "${cm}"); rv=$(jq -er '.metadata.resourceVersion' <<< "${cm}")
policy_value="{\"action\":\"\",\"id\":\"${MONITOR_ID}\",\"isAutoRepair\":true,\"toggle\":\"on\"}"
patch=$(jq -cn --arg uid "${uid}" --arg rv "${rv}" --arg path "/data/${config_key}" --arg value "${policy_value}" '
  [{op:"test",path:"/metadata/uid",value:$uid},{op:"test",path:"/metadata/resourceVersion",value:$rv},
   {op:"add",path:$path,value:$value}]')
kubectl patch configmap primus-safe-fault -n "${NAMESPACE}" --type=json -p "${patch}" --request-timeout=15s >/dev/null || die 'canary policy CAS failed'
policy_added=true

current=$(kubectl get node "${node}" -o json); rv=$(jq -er '.metadata.resourceVersion' <<< "${current}")
jq -e --arg type "${condition_type}" 'all(.status.conditions[]?;.type!=$type)' <<< "${current}" >/dev/null || die 'canary Condition appeared concurrently'
transition_time=$(date +%Y-%m-%dT%H:%M:%S%:z)
conditions=$(jq -c --arg type "${condition_type}" --arg reason "${reason}" --arg message "${message}" --arg time "${transition_time}" \
  '.status.conditions + [{type:$type,status:"True",reason:$reason,message:$message,lastHeartbeatTime:$time,lastTransitionTime:$time}]' <<< "${current}")
patch=$(jq -cn --arg rv "${rv}" --argjson conditions "${conditions}" '
  [{op:"test",path:"/metadata/resourceVersion",value:$rv},{op:"replace",path:"/status/conditions",value:$conditions}]')
kubectl patch node "${node}" --subresource=status --type=json -p "${patch}" --request-timeout=15s >/dev/null || die 'canary Condition CAS failed'
condition_added=true

deadline=$((SECONDS+180))
while :; do
  fault=$(kubectl get fault.hygon.com "${fault_name}" --ignore-not-found -o json)
  if [[ -n "${fault}" ]] && jq -e --arg id "${MONITOR_ID}" --arg node "${node}" --arg message "${message}" '
      .spec.monitorId==$id and .spec.node.adminName==$node and .spec.message==$message and (.spec.action // "")=="" and .metadata.deletionTimestamp==null
    ' <<< "${fault}" >/dev/null; then
    fault_uid=$(jq -er '.metadata.uid' <<< "${fault}"); break
  fi
  ((SECONDS < deadline)) || die 'resource-manager did not create the exact no-action canary Fault'
  sleep 2
done
jq -e --arg type "${condition_type}" 'all(.spec.taints[]?;.key!=$type)' < <(kubectl get node "${node}" -o json) >/dev/null || die 'no-action canary unexpectedly created a taint'
patch_condition_absent || die 'canary Condition recovery CAS failed'
condition_added=false
deadline=$((SECONDS+180))
while kubectl get fault.hygon.com "${fault_name}" >/dev/null 2>&1; do
  ((SECONDS < deadline)) || die 'resource-manager did not recover the exact canary Fault'
  sleep 2
done
remove_policy_key || die 'canary policy cleanup CAS failed'
policy_added=false
jq -e --arg type "${condition_type}" 'all(.status.conditions[]?;.type!=$type) and all(.spec.taints[]?;.key!=$type)' \
  < <(kubectl get node "${node}" -o json) >/dev/null || die 'canary Condition/taint residue remains'

rm_deployment=$(kubectl get deployment primus-safe-resource-manager -n "${NAMESPACE}" -o json)
receipt=$(jq -cn --arg schema 'primus-safe.node-agent.rm-canary/v1' --arg attempt "${attempt}" --arg clusterUID "${cluster_uid}" \
  --arg node "${node}" --arg monitorID "${MONITOR_ID}" --arg conditionType "${condition_type}" --arg faultUID "${fault_uid}" \
  --arg rmUID "$(jq -er .metadata.uid <<< "${rm_deployment}")" --arg rmGeneration "$(jq -er '.metadata.generation|tostring' <<< "${rm_deployment}")" \
  '{schemaVersion:$schema,attemptId:$attempt,clusterUID:$clusterUID,node:$node,monitorId:$monitorID,conditionType:$conditionType,
    createdFaultUID:$faultUID,action:"",taintObserved:false,conditionRecovered:true,faultRecovered:true,
    resourceManager:{uid:$rmUID,generation:$rmGeneration}}')
tmp=$(mktemp "${output_parent}/.rm-canary.XXXXXX")
printf '%s\n' "${receipt}" > "${tmp}"; chmod 0640 "${tmp}"; sync -f "${tmp}"; mv -- "${tmp}" "${OUTPUT}"; sync -d "${output_parent}"
digest="sha256:$(sha256sum "${OUTPUT}" | awk '{print $1}')"
log "live resource-manager consumer canary passed; receipt=${OUTPUT} digest=${digest}"
