#!/usr/bin/env bash

# Shared fencing contract for standalone and integrated installers. This file is
# a library: callers remain responsible for their attempt journal and rollback.

readonly MODE_LOCK_ANN_PREFIX='primus-safe.node-agent'
readonly MODE_LOCK_ANN_MODE="${MODE_LOCK_ANN_PREFIX}/mode"
readonly MODE_LOCK_ANN_TOKEN="${MODE_LOCK_ANN_PREFIX}/lock-token"
readonly MODE_LOCK_ANN_CLUSTER_UID="${MODE_LOCK_ANN_PREFIX}/cluster-uid"
readonly MODE_LOCK_ANN_ANCHOR_MODE="${MODE_LOCK_ANN_PREFIX}/anchor-mode"
readonly MODE_LOCK_ANN_ANCHOR_TOKEN="${MODE_LOCK_ANN_PREFIX}/anchor-lock-token"
readonly MODE_LOCK_ANN_ANCHOR_CLUSTER_UID="${MODE_LOCK_ANN_PREFIX}/anchor-cluster-uid"
readonly MODE_LOCK_ANN_ANCHOR_NODE_UID="${MODE_LOCK_ANN_PREFIX}/anchor-node-uid"
readonly MODE_LOCK_ANN_ANCHOR_PHASE="${MODE_LOCK_ANN_PREFIX}/anchor-phase"

# Return every Node carrying any anchor field. A valid installed cluster has
# exactly one complete entry. Using any-field matching makes torn/manual state
# fail closed instead of silently electing a second anchor.
mode_lock_anchor_records() {
  jq -c \
    --arg am "${MODE_LOCK_ANN_ANCHOR_MODE}" \
    --arg at "${MODE_LOCK_ANN_ANCHOR_TOKEN}" \
    --arg ac "${MODE_LOCK_ANN_ANCHOR_CLUSTER_UID}" \
    --arg au "${MODE_LOCK_ANN_ANCHOR_NODE_UID}" \
    --arg ap "${MODE_LOCK_ANN_ANCHOR_PHASE}" '
      [.items[] as $n |
       select(any([$am,$at,$ac,$au,$ap][]; . as $k | ($n.metadata.annotations[$k] // null) != null)) |
       {name:$n.metadata.name,uid:$n.metadata.uid,resourceVersion:$n.metadata.resourceVersion,
        mode:($n.metadata.annotations[$am] // null),
        token:($n.metadata.annotations[$at] // null),
        clusterUid:($n.metadata.annotations[$ac] // null),
        anchorNodeUid:($n.metadata.annotations[$au] // null),
        phase:($n.metadata.annotations[$ap] // null)}]
    '
}

mode_lock_local_records() {
  jq -c \
    --arg m "${MODE_LOCK_ANN_MODE}" \
    --arg t "${MODE_LOCK_ANN_TOKEN}" \
    --arg c "${MODE_LOCK_ANN_CLUSTER_UID}" '
      [.items[] as $n |
       select(any([$m,$t,$c][]; . as $k | ($n.metadata.annotations[$k] // null) != null)) |
       {name:$n.metadata.name,uid:$n.metadata.uid,resourceVersion:$n.metadata.resourceVersion,
        mode:($n.metadata.annotations[$m] // null),
        token:($n.metadata.annotations[$t] // null),
        clusterUid:($n.metadata.annotations[$c] // null)}]
    '
}

mode_lock_assert_single_anchor() {
  local nodes_json=$1 expected_mode=$2 expected_uid=$3 expected_token=${4:-} records count
  records=$(mode_lock_anchor_records <<< "${nodes_json}")
  count=$(jq 'length' <<< "${records}")
  [[ "${count}" -eq 1 ]] || return 1
  jq -e --arg mode "${expected_mode}" --arg uid "${expected_uid}" --arg token "${expected_token}" '
    .[0] | .mode==$mode and .clusterUid==$uid and .uid==.anchorNodeUid and .phase==null and
    ($token=="" or .token==$token) and (.token|type=="string" and length>0)
  ' <<< "${records}" >/dev/null
}

mode_lock_assert_targets() {
  local nodes_json=$1 targets_json=$2 expected_mode=$3 expected_uid=$4 expected_token=$5
  jq -e \
    --argjson targets "${targets_json}" \
    --arg mode "${expected_mode}" --arg uid "${expected_uid}" --arg token "${expected_token}" \
    --arg m "${MODE_LOCK_ANN_MODE}" --arg t "${MODE_LOCK_ANN_TOKEN}" --arg c "${MODE_LOCK_ANN_CLUSTER_UID}" '
      ([.items[] | select(.metadata.name as $n | $targets | index($n)) |
        select(.metadata.annotations[$m] != $mode or
               .metadata.annotations[$t] != $token or
               .metadata.annotations[$c] != $uid)] | length) == 0 and
      ([.items[] | select(.metadata.name as $n | $targets | index($n))] | length) == ($targets|length)
    ' <<< "${nodes_json}" >/dev/null
}

# Build the exact annotation maps used by both deployment shapes. Callers pass
# these to their CAS+journal primitive; no kubectl mutation occurs here.
mode_lock_anchor_annotation_map() {
  local mode=$1 token=$2 cluster_uid=$3 anchor_uid=$4 phase=${5:-}
  jq -cn \
    --arg am "${MODE_LOCK_ANN_ANCHOR_MODE}" --arg at "${MODE_LOCK_ANN_ANCHOR_TOKEN}" \
    --arg ac "${MODE_LOCK_ANN_ANCHOR_CLUSTER_UID}" --arg au "${MODE_LOCK_ANN_ANCHOR_NODE_UID}" \
    --arg ap "${MODE_LOCK_ANN_ANCHOR_PHASE}" \
    --arg mode "${mode}" --arg token "${token}" --arg uid "${cluster_uid}" --arg anchorUid "${anchor_uid}" --arg phase "${phase}" \
    '{($am):$mode,($at):$token,($ac):$uid,($au):$anchorUid} + (if $phase=="" then {} else {($ap):$phase} end)'
}

mode_lock_local_annotation_map() {
  local mode=$1 token=$2 cluster_uid=$3
  jq -cn \
    --arg m "${MODE_LOCK_ANN_MODE}" --arg t "${MODE_LOCK_ANN_TOKEN}" --arg c "${MODE_LOCK_ANN_CLUSTER_UID}" \
    --arg mode "${mode}" --arg token "${token}" --arg uid "${cluster_uid}" \
    '{($m):$mode,($t):$token,($c):$uid}'
}

# The following primitives intentionally use MODE_LOCK_ATTEMPT_ID and
# MODE_LOCK_JOURNAL
# supplied by the caller. Every successful CAS is fsynced before another Node
# is touched. Rollback restores only keys actually changed by this attempt and
# only while their current values still exactly match the attempted values.
mode_lock_fsync_json_line() {
  local path=$1
  python3 -c 'import os,sys
p=os.path.abspath(sys.argv[1]); d=sys.stdin.buffer.read()
d=d if d.endswith(b"\n") else d+b"\n"
os.makedirs(os.path.dirname(p),mode=0o750,exist_ok=True)
f=os.open(p,os.O_WRONLY|os.O_CREAT|os.O_APPEND,0o640)
try:
 v=memoryview(d)
 while v:
  n=os.write(f,v)
  if n<=0: raise OSError("short journal write")
  v=v[n:]
 os.fsync(f)
finally: os.close(f)
q=os.open(os.path.dirname(p),os.O_RDONLY)
try: os.fsync(q)
finally: os.close(q)' "${path}"
}

mode_lock_new_token() { python3 -c 'import uuid; print(uuid.uuid4())'; }

_mode_lock_append_journal() {
  local payload=$1
  : "${MODE_LOCK_ATTEMPT_ID:?MODE_LOCK_ATTEMPT_ID is required}"
  : "${MODE_LOCK_JOURNAL:?MODE_LOCK_JOURNAL is required}"
  printf '%s\n' "${payload}" | mode_lock_fsync_json_line "${MODE_LOCK_JOURNAL}"
}

mode_lock_warn() {
  if declare -F warn >/dev/null 2>&1; then warn "$@"; else printf 'mode-lock WARNING: %s\n' "$*" >&2; fi
}

mode_lock_cas_set_annotations() {
  local node=$1 planned_json=$2 logical_scope=$3 expected_prior_json=${4:-} expected_node_uid=${5:-} node_json rv node_uid old_json owned_json result patch response annotations_missing reconciled live_old patch_rv cas_attempt
  node_json=$(kubectl get node "${node}" --request-timeout=15s -o json)
  rv=$(jq -er '.metadata.resourceVersion' <<< "${node_json}")
  node_uid=$(jq -er '.metadata.uid' <<< "${node_json}")
  if [[ -n "${expected_node_uid}" && "${node_uid}" != "${expected_node_uid}" ]]; then
    _mode_lock_append_journal "$(jq -cn --arg attempt "${MODE_LOCK_ATTEMPT_ID}" --arg phase rejected --arg scope "${logical_scope}" --arg node "${node}" --arg nodeUid "${node_uid}" --arg expectedNodeUid "${expected_node_uid}" --arg rv "${rv}" --arg result node-uid-conflict --argjson planned "${planned_json}" '{attemptId:$attempt,phase:$phase,scope:$scope,node:$node,nodeUid:$nodeUid,expectedNodeUid:$expectedNodeUid,preResourceVersion:$rv,result:$result,plannedAnnotations:$planned,ownedKeys:[]}')"
    return 1
  fi
  annotations_missing=$(jq -r '(.metadata.annotations // null) == null' <<< "${node_json}")
  old_json=$(jq -c --argjson planned "${planned_json}" '
    . as $node | reduce ($planned|keys[]) as $k ({}; .[$k] = ($node.metadata.annotations[$k] // null))
  ' <<< "${node_json}")
  if [[ -n "${expected_prior_json}" ]]; then
    if ! jq -e --argjson old "${old_json}" --argjson expected "${expected_prior_json}" '
      all($expected|keys[]; . as $k | $old[$k] == $expected[$k])
    ' <<< '{}' >/dev/null; then
      _mode_lock_append_journal "$(jq -cn --arg attempt "${MODE_LOCK_ATTEMPT_ID}" --arg phase rejected --arg scope "${logical_scope}" --arg node "${node}" --arg nodeUid "${node_uid}" --arg rv "${rv}" --arg result prior-conflict --argjson prior "${old_json}" --argjson planned "${planned_json}" --argjson expected "${expected_prior_json}" '{attemptId:$attempt,phase:$phase,scope:$scope,node:$node,nodeUid:$nodeUid,preResourceVersion:$rv,result:$result,priorAnnotations:$prior,plannedAnnotations:$planned,expectedPriorAnnotations:$expected,ownedKeys:[]}')"
      return 1
    fi
  elif jq -e --argjson old "${old_json}" --argjson planned "${planned_json}" '
    any($planned|keys[]; . as $k | $old[$k] != null and $old[$k] != $planned[$k])
  ' <<< '{}' >/dev/null; then
    _mode_lock_append_journal "$(jq -cn --arg attempt "${MODE_LOCK_ATTEMPT_ID}" --arg phase rejected --arg scope "${logical_scope}" --arg node "${node}" --arg nodeUid "${node_uid}" --arg rv "${rv}" --arg result prior-conflict --argjson prior "${old_json}" --argjson planned "${planned_json}" '{attemptId:$attempt,phase:$phase,scope:$scope,node:$node,nodeUid:$nodeUid,preResourceVersion:$rv,result:$result,priorAnnotations:$prior,plannedAnnotations:$planned,ownedKeys:[]}')"
    return 1
  fi
  owned_json=$(jq -cn --argjson old "${old_json}" --argjson planned "${planned_json}" '
    [$planned|keys[] as $k | select($old[$k] != $planned[$k]) | $k]
  ')
  if [[ $(jq 'length' <<< "${owned_json}") -eq 0 ]]; then
    _mode_lock_append_journal "$(jq -cn --arg attempt "${MODE_LOCK_ATTEMPT_ID}" --arg phase applied --arg scope "${logical_scope}" --arg node "${node}" --arg nodeUid "${node_uid}" --arg rv "${rv}" --arg result reused --argjson prior "${old_json}" --argjson planned "${planned_json}" --argjson ownedKeys '[]' '{attemptId:$attempt,phase:$phase,scope:$scope,node:$node,nodeUid:$nodeUid,preResourceVersion:$rv,result:$result,priorAnnotations:$prior,plannedAnnotations:$planned,ownedKeys:$ownedKeys}')"
    return 0
  fi
  result=changed
  if [[ $(jq '[.[] | select(. != null)] | length' <<< "${old_json}") -eq 0 ]]; then result=created; fi
  _mode_lock_append_journal "$(jq -cn --arg attempt "${MODE_LOCK_ATTEMPT_ID}" --arg phase planned --arg scope "${logical_scope}" --arg node "${node}" --arg nodeUid "${node_uid}" --arg rv "${rv}" --arg result "${result}" --argjson prior "${old_json}" --argjson planned "${planned_json}" --argjson ownedKeys "${owned_json}" '{attemptId:$attempt,phase:$phase,scope:$scope,node:$node,nodeUid:$nodeUid,preResourceVersion:$rv,result:$result,priorAnnotations:$prior,plannedAnnotations:$planned,ownedKeys:$ownedKeys}')"
  patch_rv=${rv}
  cas_attempt=1
  while :; do
    if [[ "${annotations_missing}" == true ]]; then
      patch=$(jq -cn --arg rv "${patch_rv}" --argjson planned "${planned_json}" '[
        {op:"test",path:"/metadata/resourceVersion",value:$rv},
        {op:"add",path:"/metadata/annotations",value:$planned}]
      ')
    else
      patch=$(jq -cn --arg rv "${patch_rv}" --argjson planned "${planned_json}" --argjson owned "${owned_json}" '
        [{op:"test",path:"/metadata/resourceVersion",value:$rv}] +
        [$owned[] as $k | {op:"add",path:("/metadata/annotations/" + ($k|gsub("~";"~0")|gsub("/";"~1"))),value:$planned[$k]}]
      ')
    fi
    if response=$(kubectl patch node "${node}" --type=json -p "${patch}" --request-timeout=15s -o json 2>&1); then
      break
    fi
    # A transport timeout is not proof that the API server rejected the
    # mutation. A Node status heartbeat can also advance resourceVersion while
    # the durable planned journal is being fsynced. Re-read the exact Node/UID
    # and classify all owned keys before recording an outcome. Retry only when
    # every target annotation still equals the original prior value; an
    # annotation writer conflict remains fail-closed.
    if reconciled=$(kubectl get node "${node}" --request-timeout=15s -o json 2>/dev/null) &&
       [[ $(jq -r '.metadata.uid' <<< "${reconciled}") == "${node_uid}" ]]; then
      live_old=$(jq -c --argjson planned "${planned_json}" '. as $node | reduce ($planned|keys[]) as $k ({}; .[$k] = ($node.metadata.annotations[$k] // null))' <<< "${reconciled}")
      if jq -e --argjson live "${live_old}" --argjson planned "${planned_json}" 'all($planned|keys[]; . as $k | $live[$k] == $planned[$k])' <<< '{}' >/dev/null; then
        _mode_lock_append_journal "$(jq -cn --arg attempt "${MODE_LOCK_ATTEMPT_ID}" --arg phase applied --arg scope "${logical_scope}" --arg node "${node}" --arg nodeUid "${node_uid}" --arg rv "${rv}" --arg newRv "$(jq -r '.metadata.resourceVersion' <<< "${reconciled}")" --arg result reconciled-after-error --argjson prior "${old_json}" --argjson planned "${planned_json}" --argjson ownedKeys "${owned_json}" '{attemptId:$attempt,phase:$phase,scope:$scope,node:$node,nodeUid:$nodeUid,preResourceVersion:$rv,newResourceVersion:$newRv,result:$result,priorAnnotations:$prior,plannedAnnotations:$planned,ownedKeys:$ownedKeys}')"
        return 0
      fi
      if jq -e --argjson live "${live_old}" --argjson prior "${old_json}" 'all($prior|keys[]; . as $k | $live[$k] == $prior[$k])' <<< '{}' >/dev/null; then
        if (( cas_attempt < 8 )); then
          patch_rv=$(jq -er '.metadata.resourceVersion' <<< "${reconciled}")
          annotations_missing=$(jq -r '(.metadata.annotations // null) == null' <<< "${reconciled}")
          cas_attempt=$((cas_attempt + 1))
          continue
        fi
        mode_lock_warn "annotation CAS for ${node} exhausted ${cas_attempt} exact-prior retries: ${response}"
        _mode_lock_append_journal "$(jq -cn --arg attempt "${MODE_LOCK_ATTEMPT_ID}" --arg phase failed --arg scope "${logical_scope}" --arg node "${node}" --arg nodeUid "${node_uid}" --arg rv "${rv}" --arg result not-applied-after-error --argjson prior "${old_json}" --argjson planned "${planned_json}" --argjson ownedKeys "${owned_json}" '{attemptId:$attempt,phase:$phase,scope:$scope,node:$node,nodeUid:$nodeUid,preResourceVersion:$rv,result:$result,priorAnnotations:$prior,plannedAnnotations:$planned,ownedKeys:$ownedKeys}')"
        return 1
      fi
    fi
    _mode_lock_append_journal "$(jq -cn --arg attempt "${MODE_LOCK_ATTEMPT_ID}" --arg phase outcome-unknown --arg scope "${logical_scope}" --arg node "${node}" --arg nodeUid "${node_uid}" --arg rv "${rv}" --arg result "${result}" --argjson prior "${old_json}" --argjson planned "${planned_json}" --argjson ownedKeys "${owned_json}" '{attemptId:$attempt,phase:$phase,scope:$scope,node:$node,nodeUid:$nodeUid,preResourceVersion:$rv,result:$result,priorAnnotations:$prior,plannedAnnotations:$planned,ownedKeys:$ownedKeys}')"
    return 1
  done
  if [[ $(jq -r '.metadata.uid // empty' <<< "${response}") != "${node_uid}" ]] ||
     [[ -z $(jq -r '.metadata.resourceVersion // empty' <<< "${response}") ]] ||
     ! jq -e --argjson planned "${planned_json}" '
       . as $node |
       all($planned|keys[]; . as $k | ($node.metadata.annotations[$k] // null) == $planned[$k])
     ' <<< "${response}" >/dev/null; then
    _mode_lock_append_journal "$(jq -cn --arg attempt "${MODE_LOCK_ATTEMPT_ID}" --arg phase outcome-unknown --arg scope "${logical_scope}" --arg node "${node}" --arg nodeUid "${node_uid}" --arg rv "${rv}" --arg result invalid-api-response --argjson prior "${old_json}" --argjson planned "${planned_json}" --argjson ownedKeys "${owned_json}" '{attemptId:$attempt,phase:$phase,scope:$scope,node:$node,nodeUid:$nodeUid,preResourceVersion:$rv,result:$result,priorAnnotations:$prior,plannedAnnotations:$planned,ownedKeys:$ownedKeys}')"
    return 1
  fi
  _mode_lock_append_journal "$(jq -cn --arg attempt "${MODE_LOCK_ATTEMPT_ID}" --arg phase applied --arg scope "${logical_scope}" --arg node "${node}" --arg nodeUid "${node_uid}" --arg rv "${rv}" --arg newRv "$(jq -r '.metadata.resourceVersion' <<< "${response}")" --arg result "${result}" --argjson prior "${old_json}" --argjson planned "${planned_json}" --argjson ownedKeys "${owned_json}" '{attemptId:$attempt,phase:$phase,scope:$scope,node:$node,nodeUid:$nodeUid,preResourceVersion:$rv,newResourceVersion:$newRv,result:$result,priorAnnotations:$prior,plannedAnnotations:$planned,ownedKeys:$ownedKeys}')"
}

mode_lock_rollback_attempt() {
  [[ -n "${MODE_LOCK_JOURNAL:-}" && -f "${MODE_LOCK_JOURNAL}" ]] || return 0
  mode_lock_warn "rolling back only annotations written by attempt ${MODE_LOCK_ATTEMPT_ID}"
  local entry node node_uid current current_uid rv owned planned prior patch mismatch key expected actual
  while IFS= read -r entry; do
    node=$(jq -r '.node' <<< "${entry}")
    node_uid=$(jq -r '.nodeUid' <<< "${entry}")
    if ! current=$(kubectl get node "${node}" --request-timeout=15s -o json 2>/dev/null); then
      mode_lock_warn "cannot roll back ${node}: Node no longer exists"
      continue
    fi
    current_uid=$(jq -r '.metadata.uid' <<< "${current}")
    [[ "${current_uid}" == "${node_uid}" ]] || { mode_lock_warn "cannot roll back ${node}: UID changed"; continue; }
    rv=$(jq -r '.metadata.resourceVersion' <<< "${current}")
    owned=$(jq -c '.ownedKeys' <<< "${entry}")
    planned=$(jq -c '.plannedAnnotations' <<< "${entry}")
    prior=$(jq -c '.priorAnnotations' <<< "${entry}")
    mismatch=false
    while IFS= read -r key; do
      expected=$(jq -r --arg k "${key}" '.[$k]' <<< "${planned}")
      actual=$(jq -r --arg k "${key}" '.metadata.annotations[$k] // empty' <<< "${current}")
      [[ "${actual}" == "${expected}" ]] || mismatch=true
    done < <(jq -r '.[]' <<< "${owned}")
    if [[ "${mismatch}" == true ]]; then
      mode_lock_warn "not rolling back ${node}: a later writer changed an owned value"
      continue
    fi
    patch=$(jq -cn --arg rv "${rv}" --argjson owned "${owned}" --argjson planned "${planned}" --argjson prior "${prior}" '
      [{op:"test",path:"/metadata/resourceVersion",value:$rv}] +
      [$owned[] as $k | {op:"test",path:("/metadata/annotations/"+($k|gsub("~";"~0")|gsub("/";"~1"))),value:$planned[$k]}] +
      [$owned[] as $k | if $prior[$k] == null then {op:"remove",path:("/metadata/annotations/"+($k|gsub("~";"~0")|gsub("/";"~1")))} else {op:"add",path:("/metadata/annotations/"+($k|gsub("~";"~0")|gsub("/";"~1"))),value:$prior[$k]} end]
    ')
    kubectl patch node "${node}" --type=json -p "${patch}" --request-timeout=15s >/dev/null || mode_lock_warn "CAS rollback failed for ${node}; inspect ${MODE_LOCK_JOURNAL}"
  done < <(jq -cs '
    . as $all |
    reverse[] as $entry |
    select(
      $entry.phase=="applied" or
      ($entry.phase=="planned" and
       (($all | any(.[];
          .scope==$entry.scope and .node==$entry.node and
          (.phase=="applied" or .phase=="failed"))) | not))
    ) |
    select($entry.result=="created" or $entry.result=="changed") |
    $entry
  ' "${MODE_LOCK_JOURNAL}")
}
