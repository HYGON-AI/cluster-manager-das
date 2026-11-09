#!/usr/bin/env bash

# Reconstructs the exact installed parent release, substitutes only the
# canonical fault-policy template, and seals a hookless upgrade package.

set -Eeuo pipefail
umask 0077
readonly HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
readonly MODULE_DIR="$(cd -- "${HERE}/../.." && pwd -P)"
NAMESPACE=primus-safe; RELEASE=primus-safe; OUTPUT_DIR="${MODULE_DIR}/journals-integrated"; CONFIRM_UID=''; DRY_RUN=false
log() { printf '[node-agent parent prepare] %s\n' "$*" >&2; }
die() { printf '[node-agent parent prepare] ERROR: %s\n' "$*" >&2; exit 1; }
while (($#)); do
  case "$1" in
    --namespace) NAMESPACE=${2:?}; shift 2 ;;
    --release) RELEASE=${2:?}; shift 2 ;;
    --output-dir) OUTPUT_DIR=${2:?}; shift 2 ;;
    --confirm) CONFIRM_UID=${2:?}; shift 2 ;;
    --dry-run) DRY_RUN=true; shift ;;
    -h|--help) printf 'Usage: %s [--namespace primus-safe] [--release primus-safe] [--output-dir DIR] --confirm KUBE_SYSTEM_UID [--dry-run]\n' "$0"; exit 0 ;;
    *) die "unknown argument: $1" ;;
  esac
done
for command_name in kubectl helm jq python3 sha256sum tar base64 gzip; do command -v "${command_name}" >/dev/null || die "required command missing: ${command_name}"; done
[[ -d "${OUTPUT_DIR}" && ! -L "${OUTPUT_DIR}" && -w "${OUTPUT_DIR}" ]] || die 'output directory must be an existing writable non-symlink directory'
OUTPUT_DIR=$(cd -- "${OUTPUT_DIR}" && pwd -P)
cluster_uid=$(kubectl get namespace kube-system -o json | jq -er '.metadata.uid')
[[ "${CONFIRM_UID}" == "${cluster_uid}" ]] || die "confirmation required: --confirm ${cluster_uid}"
release_json=$(helm list -n "${NAMESPACE}" -o json | jq -c --arg release "${RELEASE}" '[.[]|select(.name==$release)]')
[[ $(jq 'length' <<< "${release_json}") -eq 1 && $(jq -r '.[0].status' <<< "${release_json}") == deployed ]] || die 'parent release is not uniquely Deployed'
revision=$(jq -er '.[0].revision|tostring' <<< "${release_json}")
secret=$(kubectl get secret -n "${NAMESPACE}" -l owner=helm,name="${RELEASE}" -o json | jq -er --arg revision "${revision}" \
  '[.items[]|select(.metadata.labels.version==$revision and .metadata.labels.status=="deployed")]|if length==1 then .[0] else error("release Secret is not unique") end')
secret_uid=$(jq -er '.metadata.uid' <<< "${secret}")
attempt="parent-r${revision}-$(date +%Y%m%dT%H%M%S%z)-$RANDOM"
archive="${OUTPUT_DIR}/${attempt}"
[[ ! -e "${archive}" ]] || die 'attempt archive already exists'
mkdir -m 0700 "${archive}"
tmp=$(mktemp -d /dev/shm/primus-parent.XXXXXX)
cleanup() { [[ -n "${tmp:-}" && -d "${tmp}" && "${tmp}" == /dev/shm/primus-parent.* ]] && rm -rf -- "${tmp}"; }
trap cleanup EXIT
printf '%s\n' "${secret}" > "${tmp}/secret.json"; chmod 0600 "${tmp}/secret.json"
python3 "${MODULE_DIR}/hack/reconstruct_helm_release.py" --secret-json "${tmp}/secret.json" --chart-out "${tmp}/chart" \
  --config-out "${tmp}/config.yaml" --manifest-out "${tmp}/stored-manifest.yaml" --hooks-out "${tmp}/hooks.json" > "${archive}/reconstruction-summary.json"
[[ -f "${tmp}/chart/templates/configmap/fault.yaml" ]] || die 'stored parent chart has no templates/configmap/fault.yaml'
# The installed parent release can carry an older AMD-era fault template.  The
# Node Agent bundle is the sole authority for the current 59 HCU checks, so
# generate the replacement inside the reconstructed temporary chart.  This
# deliberately does not edit SaFE/charts or any other parent source file.
python3 "${MODULE_DIR}/hack/config_tool.py" --module-root "${MODULE_DIR}" \
  --write-parent-fault "${tmp}/chart/templates/configmap/fault.yaml" >/dev/null || \
  die 'cannot generate the parent fault template from the Node Agent policy'
python3 - "${tmp}/chart/Chart.yaml" "${attempt}" <<'PY'
import sys,yaml
path,attempt=sys.argv[1:]
value=yaml.safe_load(open(path,encoding='utf-8'))
value['version']='0.0.0-'+attempt.lower().replace('+','-')
with open(path,'w',encoding='utf-8') as stream: yaml.safe_dump(value,stream,sort_keys=False,allow_unicode=True)
PY
chart_package=$(helm package "${tmp}/chart" -d "${archive}" | sed -n 's/^Successfully packaged chart and saved it to: //p')
[[ -f "${chart_package}" ]] || die 'Helm did not produce the reconstructed parent package'
chmod 0640 "${chart_package}"
package_sha=$(sha256sum "${chart_package}" | awk '{print $1}')

helm template "${RELEASE}" "${chart_package}" -n "${NAMESPACE}" -f "${tmp}/config.yaml" --no-hooks > "${tmp}/candidate.yaml"
helm template "${RELEASE}" "${tmp}/chart" -n "${NAMESPACE}" -f "${tmp}/config.yaml" --no-hooks > "${tmp}/candidate-from-dir.yaml"
cmp -s "${tmp}/candidate.yaml" "${tmp}/candidate-from-dir.yaml" || die 'packaged and directory candidate renders differ'
python3 - "${tmp}/stored-manifest.yaml" "${tmp}/candidate.yaml" "${MODULE_DIR}" <<'PY'
import copy,sys,yaml
stored,candidate,module=sys.argv[1:]
def docs(path): return [x for x in yaml.safe_load_all(open(path,encoding='utf-8')) if isinstance(x,dict)]
def key(x): return (x.get('apiVersion',''),x.get('kind',''),x.get('metadata',{}).get('namespace',''),x.get('metadata',{}).get('name',''))
def normalize(x):
    x=copy.deepcopy(x); meta=x.setdefault('metadata',{}); meta.pop('creationTimestamp',None)
    labels=meta.get('labels') or {}; labels.pop('helm.sh/chart',None)
    if labels: meta['labels']=labels
    return x
old={key(x):normalize(x) for x in docs(stored)}; new={key(x):normalize(x) for x in docs(candidate)}
if set(old)!=set(new): raise SystemExit('candidate object identity set differs from stored manifest')
allowed=('v1','ConfigMap','primus-safe','primus-safe-fault')
diff=[k for k in old if old[k]!=new[k]]
if diff!=[allowed]: raise SystemExit('candidate has changes outside the fault ConfigMap: '+repr(diff))
PY
helm upgrade "${RELEASE}" "${chart_package}" -n "${NAMESPACE}" -f "${tmp}/config.yaml" --no-hooks --dry-run=client >/dev/null
helm upgrade "${RELEASE}" "${chart_package}" -n "${NAMESPACE}" -f "${tmp}/config.yaml" --no-hooks --dry-run=server >/dev/null

# Keep unredacted stored Config and rendered manifests in tmpfs only. Persist a
# schema-preserving redaction for audit; never persist Secret values or their
# unredacted hashes.
python3 - "${tmp}/config.yaml" "${archive}/stored-config.redacted.json" <<'PY'
import json,re,sys,yaml
source,target=sys.argv[1:]
value=yaml.safe_load(open(source,encoding='utf-8'))
secret=re.compile(r'(password|passwd|secret|token|access.?key|private.?key|credential)',re.I)
def redact(v,key=''):
    if secret.search(str(key)): return '<redacted>'
    if isinstance(v,dict): return {k:redact(x,k) for k,x in v.items()}
    if isinstance(v,list): return [redact(x,key) for x in v]
    return v
with open(target,'w',encoding='utf-8') as stream: json.dump(redact(value),stream,ensure_ascii=False,sort_keys=True);stream.write('\n')
PY
chmod 0640 "${archive}/stored-config.redacted.json"
pvc_before=$(kubectl get pvc -n "${NAMESPACE}" -o json | jq -cS \
  '[.items[]|select(.metadata.name|test("primus-safe-(db|repo)"))|{name:.metadata.name,uid:.metadata.uid}]|sort_by(.name)')
plan=$(jq -cn --arg schema 'primus-safe.node-agent.parent-release-plan/v1' --arg attempt "${attempt}" --arg clusterUID "${cluster_uid}" \
  --arg namespace "${NAMESPACE}" --arg release "${RELEASE}" --arg revision "${revision}" --arg secretUID "${secret_uid}" \
  --arg chartPackage "${chart_package}" --arg packageSha256 "${package_sha}" --arg redactedConfig "${archive}/stored-config.redacted.json" \
  --argjson pvcBefore "${pvc_before}" \
  '{schemaVersion:$schema,attemptId:$attempt,clusterUID:$clusterUID,namespace:$namespace,release:$release,baseRevision:$revision,
    releaseSecretUID:$secretUID,chartPackage:$chartPackage,packageSha256:$packageSha256,redactedStoredConfig:$redactedConfig,
    pvcBefore:$pvcBefore,hooksAllowed:false,semanticChange:["v1/ConfigMap/primus-safe/primus-safe-fault"]}')
printf '%s\n' "${plan}" > "${archive}/plan.json"; chmod 0640 "${archive}/plan.json"; sync -f "${archive}/plan.json"; sync -d "${archive}"

if [[ "${DRY_RUN}" == true ]]; then
  log "纯预演完成：未修改任何 Kubernetes 资源；审计计划=${archive}/plan.json"
  log "确认计划后，去掉 --dry-run 并再次执行同一命令。"
  exit 0
fi

# Final live barriers immediately before the only parent mutation.
[[ "$(kubectl get namespace kube-system -o json | jq -er '.metadata.uid')" == "${cluster_uid}" ]] || die 'cluster UID changed before parent upgrade'
current_secret=$(kubectl get secret "sh.helm.release.v1.${RELEASE}.v${revision}" -n "${NAMESPACE}" -o json)
[[ $(jq -er '.metadata.uid' <<< "${current_secret}") == "${secret_uid}" ]] || die 'base Helm release Secret UID changed before parent upgrade'
for deployment in primus-safe-apiserver primus-safe-job-manager primus-safe-resource-manager primus-safe-webhooks primus-safe-web; do
  kubectl rollout status deployment/"${deployment}" -n "${NAMESPACE}" --timeout=2m >/dev/null || die "workload is not healthy before parent upgrade: ${deployment}"
done
if ! helm upgrade "${RELEASE}" "${chart_package}" -n "${NAMESPACE}" -f "${tmp}/config.yaml" \
    --no-hooks --atomic --wait --timeout 15m >"${archive}/helm-upgrade.log" 2>&1; then
  chmod 0640 "${archive}/helm-upgrade.log"
  die "hookless parent Helm upgrade failed; Helm atomic restoration was requested; log=${archive}/helm-upgrade.log"
fi
chmod 0640 "${archive}/helm-upgrade.log"

post_ok=true
new_revision=''
if ! new_revision=$(helm list -n "${NAMESPACE}" -o json | jq -er --arg release "${RELEASE}" \
    '[.[]|select(.name==$release and .status=="deployed")][0].revision|tostring'); then
  post_ok=false
fi
if [[ "${post_ok}" == true ]]; then
  new_secret_name="sh.helm.release.v1.${RELEASE}.v${new_revision}"
  kubectl get secret "${new_secret_name}" -n "${NAMESPACE}" -o json > "${tmp}/new-secret.json" || post_ok=false
fi
if [[ "${post_ok}" == true ]]; then
  python3 "${MODULE_DIR}/hack/reconstruct_helm_release.py" --secret-json "${tmp}/new-secret.json" --chart-out "${tmp}/new-chart" \
    --config-out "${tmp}/new-config.yaml" --manifest-out "${tmp}/new-manifest.yaml" --hooks-out "${tmp}/new-hooks.json" >/dev/null || post_ok=false
fi
if [[ "${post_ok}" == true ]]; then
python3 - "${tmp}/config.yaml" "${tmp}/new-config.yaml" <<'PY' || post_ok=false
import sys,yaml
a=yaml.safe_load(open(sys.argv[1],encoding='utf-8'));b=yaml.safe_load(open(sys.argv[2],encoding='utf-8'))
raise SystemExit(0 if a==b else 1)
PY
fi
[[ "${post_ok}" != true ]] || cmp -s "${tmp}/candidate.yaml" "${tmp}/new-manifest.yaml" || post_ok=false
if [[ "${post_ok}" == true ]]; then
  pvc_after=$(kubectl get pvc -n "${NAMESPACE}" -o json | jq -cS \
    '[.items[]|select(.metadata.name|test("primus-safe-(db|repo)"))|{name:.metadata.name,uid:.metadata.uid}]|sort_by(.name)') || post_ok=false
  [[ "${post_ok}" != true || "${pvc_after}" == "${pvc_before}" ]] || post_ok=false
fi
for deployment in primus-safe-apiserver primus-safe-job-manager primus-safe-resource-manager primus-safe-webhooks primus-safe-web; do
  [[ "${post_ok}" != true ]] || kubectl rollout status deployment/"${deployment}" -n "${NAMESPACE}" --timeout=5m >/dev/null || post_ok=false
done
if [[ "${post_ok}" != true ]]; then
  log 'parent postcondition failed; invoking bounded hookless rollback to the sealed base revision'
  helm rollback "${RELEASE}" "${revision}" -n "${NAMESPACE}" --no-hooks --wait --timeout 15m >"${archive}/helm-rollback.log" 2>&1 || \
    die "parent postcondition and hookless rollback both failed; log=${archive}/helm-rollback.log"
  chmod 0640 "${archive}/helm-rollback.log"
  die 'parent postcondition failed; sealed base revision was restored without hooks'
fi
kubectl get configmap primus-safe-fault -n "${NAMESPACE}" -o json | jq -c \
  '{uid:.metadata.uid,resourceVersion:.metadata.resourceVersion,policyDigest:.metadata.annotations["primus-safe.hygon.com/script-policy-digest"],entryCount:(.data|length)}' \
  > "${archive}/parent-policy-postcondition.json"
chmod 0640 "${archive}/parent-policy-postcondition.json"
log "hookless parent release upgrade committed: revision ${revision} -> ${new_revision}"
log "sealed audit plan: ${archive}/plan.json; package SHA-256: ${package_sha}"
