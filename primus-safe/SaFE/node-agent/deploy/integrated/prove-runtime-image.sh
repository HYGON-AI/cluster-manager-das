#!/usr/bin/env bash

# Proves one configured image by scheduling it on every frozen target. Kubelet
# pulls it when allowed or uses the Node-local cache. The smoke Pods have no token, RBAC,
# privilege, host namespaces, hostPath, or writable host integration.

set -Eeuo pipefail
umask 0027
readonly HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
readonly MODULE_DIR="$(cd -- "${HERE}/../.." && pwd -P)"
IMAGE=''; IMAGE_PULL_POLICY=IfNotPresent; IMAGE_PULL_SECRET=''; NAMESPACE=primus-safe; SELECTOR='hygon.com/hcu=true'; OUTPUT=''; CONFIRM_UID=''
log() { printf '[node-agent runtime proof] %s\n' "$*" >&2; }
die() { printf '[node-agent runtime proof] ERROR: %s\n' "$*" >&2; exit 1; }
while (($#)); do
  case "$1" in
    --image) IMAGE=${2:?}; shift 2 ;;
    --image-pull-policy) IMAGE_PULL_POLICY=${2:?}; shift 2 ;;
    --image-pull-secret) IMAGE_PULL_SECRET=${2:?}; shift 2 ;;
    --namespace) NAMESPACE=${2:?}; shift 2 ;;
    --selector) SELECTOR=${2:?}; shift 2 ;;
    --output) OUTPUT=${2:?}; shift 2 ;;
    --confirm) CONFIRM_UID=${2:?}; shift 2 ;;
    -h|--help) printf 'Usage: %s --image IMAGE --output FILE --confirm KUBE_SYSTEM_UID [--image-pull-policy POLICY] [--image-pull-secret NAME] [--namespace NAME] [--selector KEY=VALUE]\n' "$0"; exit 0 ;;
    *) die "unknown argument: $1" ;;
  esac
done
for command_name in kubectl jq sha256sum python3; do command -v "${command_name}" >/dev/null || die "required command missing: ${command_name}"; done
[[ -n "${IMAGE}" && -n "${OUTPUT}" && "${OUTPUT}" == /* ]] || die '--image and an absolute --output are required'
[[ "${IMAGE_PULL_POLICY}" == IfNotPresent || "${IMAGE_PULL_POLICY}" == Never || "${IMAGE_PULL_POLICY}" == Always ]] || \
  die '--image-pull-policy must be IfNotPresent, Never, or Always'
[[ -z "${IMAGE_PULL_SECRET}" || "${IMAGE_PULL_SECRET}" =~ ^[a-z0-9]([-a-z0-9]*[a-z0-9])?$ ]] || die 'invalid image pull Secret name'
[[ ! -e "${OUTPUT}" ]] || die "refusing to overwrite runtime proof: ${OUTPUT}"
output_parent=$(dirname -- "${OUTPUT}")
[[ -d "${output_parent}" && ! -L "${output_parent}" && -w "${output_parent}" ]] || die 'runtime proof output parent must be a writable non-symlink directory'
cluster_uid=$(kubectl get namespace kube-system -o json | jq -er '.metadata.uid')
[[ "${CONFIRM_UID}" == "${cluster_uid}" ]] || die "confirmation required: --confirm ${cluster_uid}"
nodes=$(kubectl get nodes -l "${SELECTOR}" -o json)
targets=$(jq -c '[.items[]|select(any(.status.conditions[]?;.type=="Ready" and .status=="True"))|.metadata.name]|sort' <<< "${nodes}")
[[ $(jq 'length' <<< "${targets}") -gt 0 ]] || die 'selector has no Ready target Nodes'
attempt="runtime-$(date +%Y%m%dT%H%M%S%z)-$RANDOM"
created='[]'
cleanup() {
  local record name uid live live_uid live_rv
  while IFS= read -r record; do
    name=$(jq -er .name <<< "${record}"); uid=$(jq -er .uid <<< "${record}")
    if ! live=$(kubectl get pod "${name}" -n "${NAMESPACE}" -o json 2>/dev/null); then
      continue
    fi
    live_uid=$(jq -er '.metadata.uid' <<< "${live}")
    if [[ "${live_uid}" != "${uid}" ]]; then
      log "cleanup skipped replacement Pod: ${name}"
      continue
    fi
    if ! jq -e --arg namespace "${NAMESPACE}" --arg name "${name}" --arg uid "${uid}" --arg image "${IMAGE}" '
      .apiVersion == "v1" and .kind == "Pod" and
      .metadata.namespace == $namespace and .metadata.name == $name and .metadata.uid == $uid and
      .metadata.labels["app.kubernetes.io/name"] == "primus-node-agent-image-smoke" and
      ((.metadata.ownerReferences // []) | length) == 0 and
      .spec.restartPolicy == "Never" and .spec.automountServiceAccountToken == false and
      ([.spec.containers[] | select(.name == "proof" and .image == $image and
        .command == ["/opt/primus-safe/node-agent/node_agent", "--version"])] | length) == 1
    ' >/dev/null <<< "${live}"; then
      log "cleanup refused Pod whose identity contract drifted: ${name}"
      continue
    fi
    live_rv=$(jq -er '.metadata.resourceVersion' <<< "${live}")
    if ! python3 "${MODULE_DIR}/hack/kubectl_delete_uid.py" --resource pod --namespace "${NAMESPACE}" --name "${name}" \
      --uid "${uid}" --resource-version "${live_rv}" --propagation-policy Background --timeout-seconds 20 >/dev/null; then
      log "cleanup could not delete verified smoke Pod: ${name}"
    fi
  done < <(jq -c '.[]' <<< "${created}")
}
trap cleanup EXIT
for node in $(jq -r '.[]' <<< "${targets}"); do
  suffix=$(printf '%s' "${node}-${attempt}" | sha256sum | cut -c1-10)
  name="primus-node-agent-image-smoke-${suffix}"
  manifest=$(jq -cn --arg namespace "${NAMESPACE}" --arg name "${name}" --arg node "${node}" --arg image "${IMAGE}" \
    --arg pullPolicy "${IMAGE_PULL_POLICY}" --arg pullSecret "${IMAGE_PULL_SECRET}" '
    {apiVersion:"v1",kind:"Pod",metadata:{name:$name,namespace:$namespace,labels:{"app.kubernetes.io/name":"primus-node-agent-image-smoke"}},
     spec:{nodeName:$node,automountServiceAccountToken:false,restartPolicy:"Never",enableServiceLinks:false,
       containers:[{name:"proof",image:$image,imagePullPolicy:$pullPolicy,
         command:["/opt/primus-safe/node-agent/node_agent","--version"],
         securityContext:{allowPrivilegeEscalation:false,privileged:false,readOnlyRootFilesystem:true,runAsUser:0,
           capabilities:{drop:["ALL"]}},resources:{requests:{cpu:"10m",memory:"16Mi"},limits:{cpu:"100m",memory:"64Mi"}}}]}}
     | if $pullSecret=="" then . else .spec.imagePullSecrets=[{name:$pullSecret}] end')
  created_pod=$(printf '%s\n' "${manifest}" | kubectl create -f - -o json) || die "immutable image smoke Pod could not be created on ${node}"
  created=$(jq -cn --argjson values "${created}" --arg name "${name}" --arg uid "$(jq -er .metadata.uid <<< "${created_pod}")" \
    --arg rv "$(jq -er .metadata.resourceVersion <<< "${created_pod}")" '$values+[{name:$name,uid:$uid,resourceVersion:$rv}]')
done
deadline=$((SECONDS+300))
while :; do
  all_done=true
  for name in $(jq -r '.[].name' <<< "${created}"); do
    pod=$(kubectl get pod "${name}" -n "${NAMESPACE}" -o json)
    phase=$(jq -r '.status.phase // ""' <<< "${pod}")
    waiting_reason=$(jq -r '.status.containerStatuses[]? | select(.name=="proof") | .state.waiting.reason // empty' <<< "${pod}")
    case "${waiting_reason}" in
      ErrImageNeverPull|ImagePullBackOff|InvalidImageName)
        node=$(jq -r '.spec.nodeName' <<< "${pod}")
        die "image ${IMAGE} is unavailable on ${node} (reason=${waiting_reason}); preload it for offline mode or fix registry access"
        ;;
    esac
    [[ "${phase}" == Succeeded ]] || all_done=false
    [[ "${phase}" != Failed ]] || die "immutable image smoke Pod failed: ${name}"
  done
  [[ "${all_done}" == true ]] && break
  ((SECONDS < deadline)) || die 'timed out waiting for immutable image smoke Pods'
  sleep 2
done
image_ids='{}'; observed_version=''; label_build=''; label_source=''
for record in $(jq -c '.[]' <<< "${created}"); do
  name=$(jq -r .name <<< "${record}")
  pod=$(kubectl get pod "${name}" -n "${NAMESPACE}" -o json)
  node=$(jq -er '.spec.nodeName' <<< "${pod}")
  runtime_id=$(jq -er '.status.containerStatuses[]|select(.name=="proof")|.imageID' <<< "${pod}")
  version_output=$(kubectl logs -n "${NAMESPACE}" "${name}" -c proof)
  source_digest=$(grep -oE 'sourceDigest=sha256:[0-9a-f]{64}' <<< "${version_output}" | cut -d= -f2 | sort -u || true)
  build_digest=$(grep -oE 'buildDigest=sha256:[0-9a-f]{64}' <<< "${version_output}" | cut -d= -f2 | sort -u || true)
  [[ "${source_digest}" =~ ^sha256:[0-9a-f]{64}$ && "${build_digest}" =~ ^sha256:[0-9a-f]{64}$ && \
      "${version_output}" == *"stateCompatibility=utf8-wal-v1"* ]] || die "smoke binary identity mismatch on ${node}: ${version_output}"
  [[ -z "${observed_version}" || "${observed_version}" == "${version_output}" ]] || die 'target Nodes reported different binary capabilities'
  [[ -z "${label_source}" || "${label_source}" == "${source_digest}" ]] || die 'target Nodes reported different source digests'
  [[ -z "${label_build}" || "${label_build}" == "${build_digest}" ]] || die 'target Nodes reported different build digests'
  observed_version=${version_output}
  label_source=${source_digest}
  label_build=${build_digest}
  image_ids=$(jq -cn --argjson values "${image_ids}" --arg node "${node}" --arg value "${runtime_id}" '$values+{($node):$value}')
done
[[ $(jq -c 'keys|sort' <<< "${image_ids}") == "${targets}" ]] || die 'runtime image proof did not cover the frozen target set'
[[ $(jq '[.[]]|unique|length' <<< "${image_ids}") -eq 1 ]] || die 'target Nodes resolved IMAGE to different runtime image IDs'
immutable_image=$(python3 "${MODULE_DIR}/hack/immutable_runtime_image.py" \
  --lookup "${IMAGE}" --runtime-id "$(jq -er 'to_entries[0].value' <<< "${image_ids}")") || \
  die 'cannot pin attested image to its immutable runtime identity'
receipt=$(jq -cn --arg schema 'primus-safe.node-agent.runtime-image-proof/v1' --arg attempt "${attempt}" \
  --arg clusterUID "${cluster_uid}" --arg lookupImage "${IMAGE}" --arg immutableImage "${immutable_image}" \
  --arg buildDigest "${label_build}" --arg sourceDigest "${label_source}" --arg version "${observed_version}" \
  --argjson targets "${targets}" --argjson imageIDs "${image_ids}" \
  '{schemaVersion:$schema,attemptId:$attempt,clusterUID:$clusterUID,lookupImage:$lookupImage,immutableImage:$immutableImage,
    buildDigest:$buildDigest,sourceDigest:$sourceDigest,binaryCapability:$version,targetNodes:$targets,runtimeImageIDs:$imageIDs}')
tmp=$(mktemp "${output_parent}/.runtime-proof.XXXXXX")
printf '%s\n' "${receipt}" > "${tmp}"; chmod 0640 "${tmp}"; sync -f "${tmp}"; mv -- "${tmp}" "${OUTPUT}"; sync -d "${output_parent}"
log "runtime proof written: ${OUTPUT}"
log "verified image reference: ${immutable_image}"
