#!/usr/bin/env bash

set -Eeuo pipefail
umask 0027
readonly HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
# shellcheck source=lib/common.sh
source "${HERE}/lib/common.sh"

ENV_FILE="${HERE}/node-agent.env"
DRY_RUN=false
MAINTENANCE=false
CONFIRM_UID=''
while (($#)); do
  case "$1" in
    --env) [[ $# -ge 2 ]] || die '--env requires a path'; ENV_FILE=$2; shift 2 ;;
    --dry-run) DRY_RUN=true; shift ;;
    --maintenance) MAINTENANCE=true; shift ;;
    --confirm) [[ $# -ge 2 ]] || die '--confirm 后必须填写 kube-system UID'; CONFIRM_UID=$2; shift 2 ;;
    -h|--help) printf 'Usage: %s [--env PATH] [--dry-run] [--maintenance --confirm KUBE_SYSTEM_UID]\n' "$0"; exit 0 ;;
    *) die "unknown argument: $1" ;;
  esac
done

require_commands kubectl jq sha256sum python3
load_env_file "${ENV_FILE}" node
: "${NAMESPACE:=primus-safe}"
: "${RDMA_NAME:=rdma/hca}"
[[ "${NAMESPACE}" =~ ^[a-z0-9]([-a-z0-9]*[a-z0-9])?$ ]] || die 'invalid NAMESPACE'
[[ "${RDMA_NAME}" =~ ^[A-Za-z0-9_./:-]+$ ]] || die 'invalid RDMA_NAME'
validate_config_bundle
uid=$(cluster_uid)

live=$(kubectl get configmap "${RESOURCE_NAME}" -n "${NAMESPACE}" -o json) || die 'standalone ConfigMap is not installed; use install.sh'
[[ $(jq -r '.metadata.labels["app.kubernetes.io/managed-by"] // ""' <<< "${live}") == "${MANAGED_BY}" ]] || die 'refusing to update a ConfigMap not owned by standalone Node Agent'
old_monitors=$(jq -er '.data["monitors.yaml"]' <<< "${live}")
old_policy=$(jq -er '.data["fault-policy.yaml"]' <<< "${live}")
jq -e '.monitors|type=="object"' <<< "${old_monitors}" >/dev/null || die 'live monitors.yaml is invalid; no change made'
jq -e '.policies|type=="object"' <<< "${old_policy}" >/dev/null || die 'live fault-policy.yaml is invalid; no change made'
new_monitors=$(cat "${CONFIG_DIR}/monitors.yaml")
new_policy=$(cat "${CONFIG_DIR}/fault-policy.yaml")
old_revision=$(jq -er '.revision | select(type=="string" and length>0)' <<< "${old_monitors}") || \
  die 'live monitors.yaml revision is invalid'
old_configured_ids=$(jq -c '[.monitors[]?.id]|unique|sort' <<< "${old_monitors}")
[[ "${HOST_STATE_ROOT:-}" == /* && -d "${HOST_STATE_ROOT}" && -r "${HOST_STATE_ROOT}" && ! -L "${HOST_STATE_ROOT}" ]] || \
  die 'HOST_STATE_ROOT must be an existing readable absolute non-symlink directory'

assert_config_state_gate() {
  python3 "${MODULE_DIR}/hack/config_transition_guard.py" validate-state \
    --state-root "${HOST_STATE_ROOT}" --target-nodes-json '[]' \
    --revision "${old_revision}" --configured-ids-json "${old_configured_ids}" \
    --destructive-ids-json '[]' --include-all-state-dirs >/dev/null || \
    die 'persistent FSM/WAL/pending-observation gate blocks config update; let the current revision converge first'
}

# No receipt may legitimize an observation intent which the current writer has
# not acknowledged. This also protects the non-destructive hot-update path.
assert_config_state_gate

destructive_ids=$(jq -cn \
  --argjson om "${old_monitors}" --argjson nm "${new_monitors}" \
  --argjson op "${old_policy}" --argjson np "${new_policy}" '
  (($om.monitors|keys) + ($nm.monitors|keys) + ($op.policies|keys) + ($np.policies|keys) | unique) as $keys |
  [$keys[] as $k |
    select(($om.monitors[$k] != null and $nm.monitors[$k] == null) or
           ($op.policies[$k] != null and $np.policies[$k] == null) or
           ($om.monitors[$k] != null and $nm.monitors[$k] != null and
             (($om.monitors[$k].id != $nm.monitors[$k].id) or
              ($om.monitors[$k].script != $nm.monitors[$k].script) or
              ($om.monitors[$k].toggle != $nm.monitors[$k].toggle))) or
           ($op.policies[$k] != null and $np.policies[$k] != null and
             (($op.policies[$k].id != $np.policies[$k].id) or
              (($op.policies[$k].action//"") != ($np.policies[$k].action//"")) or
              ($op.policies[$k].toggle != $np.policies[$k].toggle)))) |
    ($om.monitors[$k].id // $nm.monitors[$k].id // $op.policies[$k].id // $np.policies[$k].id)] | unique | sort
')

render_dir="${HERE}/.rendered"
mkdir -p "${render_dir}"
new_cm="${render_dir}/configmap-update-${uid}.yaml"
make_configmap_yaml "${new_cm}"
transition_id=''
receipt_path=''
if [[ $(jq 'length' <<< "${destructive_ids}") -gt 0 ]]; then
  transition_id=$(new_uuid)
  kubectl annotate --local -f "${new_cm}" -o yaml \
    "${ANN_PREFIX}/config-transition-id=${transition_id}" > "${new_cm}.annotated"
  mv -- "${new_cm}.annotated" "${new_cm}"
fi
kubectl apply --dry-run=client -f "${new_cm}" >/dev/null
kubectl apply --dry-run=server -f "${new_cm}" >/dev/null
printf 'Current revision: %s\nNew revision:     %s\n' "$(jq -r '.revision' <<< "${old_monitors}")" "${CONFIG_REVISION}"
printf 'Destructive monitor IDs: %s\n' "$(jq -r 'if length==0 then "none" else join(",") end' <<< "${destructive_ids}")"
kubectl diff -f "${new_cm}" || diff_code=$?
[[ ${diff_code:-0} -le 1 ]] || die 'kubectl diff failed'

if [[ $(jq 'length' <<< "${destructive_ids}") -gt 0 ]]; then
  [[ "${MAINTENANCE}" == true ]] || die "删除、禁用或修改 ID/script/action 不能热更新；请先停止 DaemonSet，再使用 --maintenance --confirm ${uid}"
  [[ -n "${CONFIRM_UID}" ]] || die "维护更新需要再次执行并填写：--confirm ${uid}"
  assert_cluster_uid "${CONFIRM_UID}"
  kubectl get daemonset "${RESOURCE_NAME}" -n "${NAMESPACE}" >/dev/null 2>&1 && die 'maintenance update requires the DaemonSet to be deleted/stopped first'
  wait_for_zero_pods "${NAMESPACE}" 1
  assert_config_state_gate

  nodes=$(latest_nodes_json)
  active=$(jq --arg reason "${CONDITION_REASON}" --argjson ids "${destructive_ids}" '[.items[] as $n | ($n.status.conditions//[])[] | select(.reason==$reason) | select(.type|startswith("primus-safe.")) | select((.type|ltrimstr("primus-safe.")) as $id | $ids|index($id)) | {node:$n.metadata.name,type}]' <<< "${nodes}")
  tainted=$(jq --arg value "${TAINT_VALUE}" --argjson ids "${destructive_ids}" '[.items[] as $n | ($n.spec.taints//[])[] | select(.value==$value and .effect=="NoSchedule") | select((.key|ltrimstr("primus-safe.")) as $id | $ids|index($id)) | {node:$n.metadata.name,key}]' <<< "${nodes}")
  [[ $(jq 'length' <<< "${active}") -eq 0 && $(jq 'length' <<< "${tainted}") -eq 0 ]] || die "affected IDs still have active Condition/taint: conditions=${active}, taints=${tainted}"

  migration_dir="${HERE}/.backups/config-migration-$(date +%Y%m%dT%H%M%S%z)-${uid}"
  mkdir -p "${migration_dir}/fsm"
  chmod 0750 "${migration_dir}" "${migration_dir}/fsm"
  printf '%s\n' "${live}" > "${migration_dir}/configmap-before.json"
  printf '%s\n' "${destructive_ids}" > "${migration_dir}/affected-ids.json"
  reset_index='[]'
  while IFS= read -r node_dir; do
    node=$(basename -- "${node_dir}")
    wal="${node_dir}/state-transition.wal"
    if [[ -s "${wal}" ]]; then
      latest_wal=$(jq -cs 'sort_by([.transitionId,.updatedAt])|group_by(.transitionId)|map(last)' "${wal}") || die "invalid WAL blocks destructive update on ${node}: ${wal}"
      if jq -e --argjson ids "${destructive_ids}" '
        any(.[]; . as $transition |
        ($ids|index($transition.monitorId)) and
        ((.notificationRequired==true and .phase!="notification-acked") or
         (.notificationRequired!=true and (.phase!="committed" and .phase!="notification-acked"))))
      ' <<< "${latest_wal}" >/dev/null; then
        die "unfinished WAL blocks destructive update on ${node}: ${wal}"
      fi
    fi
    while IFS= read -r id; do
      fsm="${node_dir}/fsm/${id}.json"
      [[ -e "${fsm}" ]] || continue
      [[ -f "${fsm}" && ! -L "${fsm}" ]] || die "unexpected FSM file type: ${fsm}"
      jq -e --arg id "${id}" '.schemaVersion==1 and .monitorId==$id and (.active|type=="boolean") and (.streak|type=="number")' "${fsm}" >/dev/null || die "invalid FSM blocks migration: ${fsm}"
      [[ $(jq -r '.active' "${fsm}") == false ]] || die "active FSM blocks destructive update: ${fsm}"
      if [[ $(jq -r '.streak' "${fsm}") -gt 0 ]]; then
        mkdir -p "${migration_dir}/fsm/${node}"
        cp -- "${fsm}" "${migration_dir}/fsm/${node}/${id}.json"
        reset_index=$(jq -cn --argjson a "${reset_index}" --arg node "${node}" --arg id "${id}" --arg path "${fsm}" '$a+[{node:$node,id:$id,path:$path}]')
      fi
    done < <(jq -r '.[]' <<< "${destructive_ids}")
  done < <(find "${HOST_STATE_ROOT}" -mindepth 1 -maxdepth 1 -type d | sort)
  printf '%s\n' "${reset_index}" > "${migration_dir}/reset-index.json"
  (cd "${migration_dir}" && find . -type f ! -name SHA256SUMS -print0 | sort -z | xargs -0 sha256sum > SHA256SUMS)
  receipt_path="${migration_dir}/maintenance-receipt.json"
  log "migration archive prepared: ${migration_dir}"

  if [[ "${DRY_RUN}" == true ]]; then
    log 'maintenance dry-run passed; no FSM or ConfigMap was changed'
    exit 0
  fi
  while IFS= read -r item; do
    fsm=$(jq -r '.path' <<< "${item}")
    python3 - "${fsm}" "${CONFIG_REVISION}" <<'PY'
import json, os, sys, tempfile
path, generation = sys.argv[1:]
with open(path, "r", encoding="utf-8") as f: data=json.load(f)
if data.get("active") is not False or int(data.get("streak", 0)) <= 0:
    raise SystemExit("FSM changed after gate: "+path)
data["streak"]=0; data["generation"]=generation
d=os.path.dirname(path)
mode=__import__("stat").S_IMODE(os.stat(path).st_mode)
fd,tmp=tempfile.mkstemp(prefix=".fsm-migrate-",dir=d)
try:
    os.fchmod(fd,mode)
    with os.fdopen(fd,"w",encoding="utf-8") as f:
        json.dump(data,f,separators=(",",":")); f.write("\n"); f.flush(); os.fsync(f.fileno())
    os.replace(tmp,path)
    q=os.open(d,os.O_RDONLY); os.fsync(q); os.close(q)
finally:
    if os.path.exists(tmp): os.unlink(tmp)
PY
  done < <(jq -c '.[]' <<< "${reset_index}")
else
  if [[ "${DRY_RUN}" == true ]]; then
    log 'hot-update dry-run passed; no ConfigMap was changed'
    exit 0
  fi
fi

kubectl apply -f "${new_cm}"
readback=$(kubectl get configmap "${RESOURCE_NAME}" -n "${NAMESPACE}" -o json | jq -r '.data["bundle-revision"]')
[[ "${readback}" == "${CONFIG_REVISION}"$'\n' || "${readback}" == "${CONFIG_REVISION}" ]] || die 'ConfigMap readback revision mismatch'
if [[ -n "${receipt_path}" ]]; then
  python3 - "${receipt_path}" "${transition_id}" "${uid}" "${NAMESPACE}" \
    "${migration_dir}/configmap-before.json" "${CONFIG_DIR}/monitors.yaml" \
    "${CONFIG_DIR}/fault-policy.yaml" "${destructive_ids}" <<'PY'
import json, os, sys, tempfile
path, transition_id, uid, namespace, old_cm_path, new_monitors_path, new_policy_path, destructive_raw = sys.argv[1:]
with open(old_cm_path, encoding="utf-8") as stream:
    old_cm = json.load(stream)
with open(new_monitors_path, encoding="utf-8") as stream:
    new_monitors = json.load(stream)
with open(new_policy_path, encoding="utf-8") as stream:
    new_policy = json.load(stream)
value = {
    "schemaVersion": "primus-safe.node-agent.config-transition/v1",
    "phase": "applied",
    "transitionId": transition_id,
    "clusterUid": uid,
    "confirmedClusterUid": uid,
    "namespace": namespace,
    "resourceName": "primus-safe-node-agent",
    "oldRevision": json.loads(old_cm["data"]["monitors.yaml"])["revision"],
    "newRevision": new_monitors["revision"],
    "destructiveIds": json.loads(destructive_raw),
    "oldMonitors": json.loads(old_cm["data"]["monitors.yaml"]),
    "oldPolicy": json.loads(old_cm["data"]["fault-policy.yaml"]),
    "newMonitors": new_monitors,
    "newPolicy": new_policy,
}
directory = os.path.dirname(os.path.abspath(path))
fd, temporary = tempfile.mkstemp(prefix=".maintenance-receipt-", dir=directory)
try:
    os.fchmod(fd, 0o640)
    with os.fdopen(fd, "w", encoding="utf-8") as stream:
        json.dump(value, stream, sort_keys=True, separators=(",", ":"))
        stream.write("\n")
        stream.flush()
        os.fsync(stream.fileno())
    os.replace(temporary, path)
    descriptor = os.open(directory, os.O_RDONLY)
    try:
        os.fsync(descriptor)
    finally:
        os.close(descriptor)
finally:
    if os.path.exists(temporary):
        os.unlink(temporary)
PY
fi
log "configuration bundle applied atomically: ${CONFIG_REVISION}"
if [[ $(jq 'length' <<< "${destructive_ids}") -gt 0 ]]; then
  log "DaemonSet 将保持停止。审核完成后请再次执行：install.sh --maintenance-receipt ${receipt_path} --confirm ${uid}"
fi
