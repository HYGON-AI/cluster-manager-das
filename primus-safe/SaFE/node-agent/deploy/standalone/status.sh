#!/usr/bin/env bash

set -Eeuo pipefail
umask 0027
readonly HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
# shellcheck source=lib/common.sh
source "${HERE}/lib/common.sh"

ENV_FILE="${HERE}/node-agent.env"
[[ ${1:-} != --env ]] || { [[ $# -ge 2 ]] || die '--env requires a path'; ENV_FILE=$2; shift 2; }
(($# == 0)) || die "unknown argument: $1"

require_commands kubectl jq
if [[ -f "${ENV_FILE}" ]]; then load_env_file "${ENV_FILE}" node; fi
: "${NAMESPACE:=primus-safe}"
: "${HOST_STATE_ROOT:=}"

line_count_or_unreadable() {
  local path=$1 count
  if [[ -L "${path}" ]]; then
    printf 'unreadable'
  elif [[ ! -e "${path}" ]]; then
    printf '0'
  elif [[ ! -f "${path}" || ! -r "${path}" ]]; then
    printf 'unreadable'
  elif ! count=$(wc -l < "${path}" 2>/dev/null); then
    printf 'unreadable'
  else
    printf '%s' "${count//[[:space:]]/}"
  fi
}

line_family_count_or_unreadable() {
  local base=$1 keep=$2 index count path total=0
  for ((index = 0; index < keep; index++)); do
    path=${base}
    ((index == 0)) || path="${base}.${index}"
    count=$(line_count_or_unreadable "${path}")
    if [[ ${count} == unreadable ]]; then
      printf 'unreadable'
      return
    fi
    total=$((total + count))
  done
  printf '%s' "${total}"
}

bytes_or_unreadable() {
  local path=$1 count
  if [[ -L "${path}" ]]; then
    printf 'unreadable'
  elif [[ ! -e "${path}" ]]; then
    printf '0'
  elif [[ ! -f "${path}" || ! -r "${path}" ]]; then
    printf 'unreadable'
  elif ! count=$(wc -c < "${path}" 2>/dev/null); then
    printf 'unreadable'
  else
    printf '%s' "${count//[[:space:]]/}"
  fi
}

observation_pending_count() {
  local directory=$1 entry listing name total=0
  if [[ -L "${directory}" ]]; then
    printf 'unreadable'
    return
  fi
  if [[ ! -e "${directory}" ]]; then
    printf '0'
    return
  fi
  if [[ ! -d "${directory}" || ! -r "${directory}" || ! -x "${directory}" ]]; then
    printf 'unreadable'
    return
  fi
  if ! listing=$(find -P "${directory}" -mindepth 1 -maxdepth 1 -print 2>/dev/null); then
    printf 'unreadable'
    return
  fi
  while IFS= read -r entry; do
    [[ -n ${entry} ]] || continue
    name=$(basename -- "${entry}")
    if [[ -L "${entry}" || ! -f "${entry}" || ! -r "${entry}" || ${name} != *.json ]]; then
      printf 'unreadable'
      return
    fi
    total=$((total + 1))
  done <<< "${listing}"
  printf '%s' "${total}"
}

webhook_pending_state() {
  local path=$1 result
  if [[ -L "${path}" ]]; then
    printf 'unreadable'
  elif [[ ! -e "${path}" ]]; then
    printf 'no'
  elif [[ ! -f "${path}" || ! -r "${path}" ]]; then
    printf 'unreadable'
  elif ! result=$(jq -r 'if (type=="object" or type=="array") then if length>0 then "yes" else "no" end else "invalid" end' "${path}" 2>/dev/null); then
    printf 'invalid'
  else
    printf '%s' "${result}"
  fi
}

uid=$(cluster_uid)
nodes=$(latest_nodes_json)
anchors=$(mode_lock_anchor_records <<< "${nodes}")
locals=$(mode_lock_local_records <<< "${nodes}")
conditions=$(jq --arg reason "${CONDITION_REASON}" '
  [.items[] as $n | ($n.status.conditions // [])[] |
   select(.type|startswith("primus-safe.")) |
   .lastTransitionTime as $utc |
   {node:$n.metadata.name,type,status,reason:(.reason//""),owned:(.reason==$reason),
    lastTransitionTime:(try (($utc|fromdateiso8601) + 28800 | strftime("%Y-%m-%dT%H:%M:%S+08:00")) catch $utc),
    message}]
' <<< "${nodes}")
taints=$(jq --arg value "${TAINT_VALUE}" '[.items[] as $n | ($n.spec.taints // [])[] | select(.key|startswith("primus-safe.")) | {node:$n.metadata.name,key,value:(.value//""),effect,owned:(.value==$value and .effect=="NoSchedule")}]' <<< "${nodes}")
daemonset=$(kubectl get daemonset "${RESOURCE_NAME}" -n "${NAMESPACE}" --ignore-not-found -o json)
pods=$(kubectl get pods -n "${NAMESPACE}" -l app.kubernetes.io/name="${RESOURCE_NAME}" --ignore-not-found -o json)

if [[ -z "${daemonset}" ]]; then
  daemonset=null
elif ! jq -e 'type=="object" and .kind=="DaemonSet" and (.metadata|type)=="object"' <<< "${daemonset}" >/dev/null; then
  die 'kubectl returned invalid DaemonSet JSON'
fi
if [[ -z "${pods}" ]]; then
  pods='{"apiVersion":"v1","kind":"List","metadata":{},"items":[]}'
elif ! jq -e 'type=="object" and .kind=="List" and (.items|type)=="array"' <<< "${pods}" >/dev/null; then
  die 'kubectl returned invalid Pod List JSON'
fi

jq -n \
  --arg context "$(kubectl config current-context)" --arg clusterUid "${uid}" --arg namespace "${NAMESPACE}" \
  --argjson anchors "${anchors}" --argjson localFences "${locals}" \
  --argjson conditions "${conditions}" --argjson taints "${taints}" \
  --argjson daemonSet "${daemonset}" --argjson pods "${pods}" \
  '{context:$context,clusterUid:$clusterUid,namespace:$namespace,anchor:$anchors,localFences:$localFences,
    daemonSet:(if ($daemonSet|type)=="object" and ($daemonSet|has("metadata")) then {name:$daemonSet.metadata.name,desired:$daemonSet.status.desiredNumberScheduled,ready:$daemonSet.status.numberReady,updated:$daemonSet.status.updatedNumberScheduled,available:$daemonSet.status.numberAvailable} else null end),
    pods:[$pods.items[]? | {name:.metadata.name,node:.spec.nodeName,phase:.status.phase,ready:([.status.containerStatuses[]?.ready]|all)}],
    activeConditions:$conditions,primusTaints:$taints}'

if [[ -n "${HOST_STATE_ROOT}" ]]; then
  printf '\nPersistent local state summary (%s):\n' "${HOST_STATE_ROOT}"
  if [[ -L "${HOST_STATE_ROOT}" || ! -d "${HOST_STATE_ROOT}" || ! -r "${HOST_STATE_ROOT}" || ! -x "${HOST_STATE_ROOT}" ]]; then
    printf '  <state root unreadable or unavailable>\n'
    exit 0
  fi
  if ! state_entries=$(find -P "${HOST_STATE_ROOT}" -mindepth 1 -maxdepth 1 -print 2>/dev/null | sort); then
    printf '  <state root unreadable or unavailable>\n'
    exit 0
  fi
  while IFS= read -r node_dir; do
    [[ -n ${node_dir} ]] || continue
    node=$(basename -- "${node_dir}")
    if [[ -L "${node_dir}" || ! -d "${node_dir}" || ! -r "${node_dir}" || ! -x "${node_dir}" ]]; then
      printf '  %s: execution-errors(current)=unreadable observation-pending=unreadable wal-bytes=unreadable webhook-outbox=unreadable dead-letter=unreadable webhook-pending=unreadable\n' "${node}"
      continue
    fi
    errors=$(line_count_or_unreadable "${node_dir}/execution-errors.jsonl")
    observations=$(observation_pending_count "${node_dir}/pending-observation")
    wal_bytes=$(bytes_or_unreadable "${node_dir}/state-transition.wal")
    outbox=$(line_count_or_unreadable "${node_dir}/webhook-outbox.jsonl")
    dead=$(line_family_count_or_unreadable "${node_dir}/webhook-dead-letter.jsonl" 5)
    webhook_pending=$(webhook_pending_state "${node_dir}/webhook-pending.json")
    printf '  %s: execution-errors(current)=%s observation-pending=%s wal-bytes=%s webhook-outbox=%s dead-letter=%s webhook-pending=%s\n' \
      "${node}" "${errors}" "${observations}" "${wal_bytes}" "${outbox}" "${dead}" "${webhook_pending}"
    if [[ ${errors} =~ ^[0-9]+$ && ${errors} -gt 0 ]]; then
      printf '    last execution error: '
      tail -n 1 "${node_dir}/execution-errors.jsonl" | jq -c '{time,node,monitorId,script,arguments,exitCode,signal,timeoutSeconds,failureReason,outputTruncated}' 2>/dev/null || printf '<invalid JSON>\n'
    fi
  done <<< "${state_entries}"
fi
