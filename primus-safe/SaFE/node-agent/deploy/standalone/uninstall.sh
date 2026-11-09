#!/usr/bin/env bash

set -Eeuo pipefail
umask 0027
readonly HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
# shellcheck source=lib/common.sh
source "${HERE}/lib/common.sh"

ENV_FILE="${HERE}/node-agent.env"
CONFIRM_UID=''
DRY_RUN=false
while (($#)); do
  case "$1" in
    --env) [[ $# -ge 2 ]] || die '--env requires a path'; ENV_FILE=$2; shift 2 ;;
    --confirm) [[ $# -ge 2 ]] || die '--confirm 后必须填写 kube-system UID'; CONFIRM_UID=$2; shift 2 ;;
    --dry-run) DRY_RUN=true; shift ;;
    -h|--help) printf 'Usage: %s [--env PATH] [--dry-run] [--confirm KUBE_SYSTEM_UID]\n' "$0"; exit 0 ;;
    *) die "unknown argument: $1" ;;
  esac
done

require_commands kubectl jq python3
[[ -f "${ENV_FILE}" ]] && load_env_file "${ENV_FILE}" node
: "${NAMESPACE:=primus-safe}"
uid=$(cluster_uid)

conditions=$(active_conditions_json)
taints=$(owned_taints_json)
printf 'Active primus-safe Conditions (preserved):\n%s\n' "$(jq . <<< "${conditions}")"
printf 'Node Agent owned taints (preserved):\n%s\n' "$(jq . <<< "${taints}")"

delete_inventory='[]'
for descriptor in \
  "daemonset daemonset.apps/${RESOURCE_NAME} ${NAMESPACE}" \
  "configmap configmap/${RESOURCE_NAME} ${NAMESPACE}" \
  "secret secret/${RESOURCE_NAME}-webhook ${NAMESPACE}" \
  "serviceaccount serviceaccount/${RESOURCE_NAME} ${NAMESPACE}" \
  "clusterrole clusterrole.rbac.authorization.k8s.io/${RESOURCE_NAME} _cluster" \
  "clusterrolebinding clusterrolebinding.rbac.authorization.k8s.io/${RESOURCE_NAME} _cluster"; do
  read -r resource object object_ns <<< "${descriptor}"
  args=(get "${object}" --ignore-not-found -o json)
  [[ "${object_ns}" == _cluster ]] || args+=(-n "${object_ns}")
  existing=$(kubectl "${args[@]}")
  if [[ -n "${existing}" ]]; then
    manager=$(jq -r '.metadata.labels["app.kubernetes.io/managed-by"] // ""' <<< "${existing}")
    [[ "${manager}" == "${MANAGED_BY}" ]] || die "refusing to delete foreign object ${object} (managed-by=${manager:-unset})"
    object_uid=$(jq -er '.metadata.uid' <<< "${existing}")
    object_rv=$(jq -er '.metadata.resourceVersion' <<< "${existing}")
    delete_inventory=$(jq -c --arg resource "${resource}" --arg object "${object}" \
      --arg namespace "${object_ns}" --arg uid "${object_uid}" --arg resourceVersion "${object_rv}" \
      '. + [{resource:$resource,object:$object,namespace:$namespace,uid:$uid,resourceVersion:$resourceVersion}]' <<< "${delete_inventory}")
    printf 'Will delete: %s%s uid=%s resourceVersion=%s\n' "${object}" "$([[ "${object_ns}" == _cluster ]] || printf ' namespace=%s' "${object_ns}")" "${object_uid}" "${object_rv}"
  fi
done

if [[ "${DRY_RUN}" == true || -z "${CONFIRM_UID}" ]]; then
  log "预览完成，尚未执行卸载。请复制当前集群 UID，并再次执行：$0 --env ${ENV_FILE} --confirm ${uid}"
  exit 0
fi
assert_cluster_uid "${CONFIRM_UID}"

delete_owned_record() {
  local record=$1 resource object object_ns object_name expected_uid expected_rv current current_uid current_rv manager result deadline
  resource=$(jq -er '.resource' <<< "${record}")
  object=$(jq -er '.object' <<< "${record}")
  object_ns=$(jq -er '.namespace' <<< "${record}")
  expected_uid=$(jq -er '.uid' <<< "${record}")
  expected_rv=$(jq -er '.resourceVersion' <<< "${record}")
  object_name=${object#*/}
  args=(get "${object}" --ignore-not-found -o json)
  [[ "${object_ns}" == _cluster ]] || args+=(-n "${object_ns}")
  current=$(kubectl "${args[@]}")
  if [[ -z "${current}" ]]; then
    log "already absent: ${object} uid=${expected_uid}"
    return 0
  fi
  current_uid=$(jq -er '.metadata.uid' <<< "${current}")
  [[ "${current_uid}" == "${expected_uid}" ]] || \
    die "refusing to delete replacement ${object}: inventoried UID=${expected_uid}, current UID=${current_uid}"
  current_rv=$(jq -er '.metadata.resourceVersion' <<< "${current}")
  [[ "${current_rv}" == "${expected_rv}" ]] || \
    die "refusing to delete changed ${object}: inventoried resourceVersion=${expected_rv}, current resourceVersion=${current_rv}"
  manager=$(jq -r '.metadata.labels["app.kubernetes.io/managed-by"] // ""' <<< "${current}")
  [[ "${manager}" == "${MANAGED_BY}" ]] || die "ownership changed before delete: ${object} (managed-by=${manager:-unset})"
  delete_args=(python3 "${MODULE_DIR}/hack/kubectl_delete_uid.py" --resource "${resource}" \
    --name "${object_name}" --uid "${expected_uid}" --resource-version "${expected_rv}" --timeout-seconds 30)
  [[ "${object_ns}" == _cluster ]] || delete_args+=(--namespace "${object_ns}")
  [[ "${resource}" != daemonset ]] || delete_args+=(--propagation-policy Foreground)
  result=$("${delete_args[@]}") || die "UID/resourceVersion-preconditioned delete failed for ${object}; no broader delete was attempted"
  log "UID/resourceVersion-preconditioned delete ${object} uid=${expected_uid} resourceVersion=${expected_rv}: ${result}"

  deadline=$((SECONDS+180))
  while :; do
    current=$(kubectl "${args[@]}")
    [[ -n "${current}" ]] || break
    current_uid=$(jq -er '.metadata.uid' <<< "${current}")
    [[ "${current_uid}" == "${expected_uid}" ]] || \
      die "replacement ${object} appeared after exact deletion; it was preserved"
    ((SECONDS < deadline)) || die "timed out waiting for exact deletion of ${object} uid=${expected_uid}"
    sleep 2
  done
}

daemonset_record=$(jq -c '.[] | select(.resource=="daemonset")' <<< "${delete_inventory}")
[[ -z "${daemonset_record}" ]] || delete_owned_record "${daemonset_record}"
wait_for_zero_pods "${NAMESPACE}" 300
while IFS= read -r record; do
  delete_owned_record "${record}"
done < <(jq -c '.[] | select(.resource!="daemonset")' <<< "${delete_inventory}")

log 'uninstall complete. Namespace, Node Conditions, taints, fencing annotations, CRDs, shared logs/state, and all non-Node-Agent resources were preserved.'
log 'Use release-mode-lock.sh only after WAL/outbox gates pass; use cleanup-state.sh only after separately reviewing owned Node state.'
