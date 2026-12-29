#!/usr/bin/env bash

# Two-phase, user-gated removal of Primus-SaFE runtime components.
#
# Phase 1 (default) is read-only and creates a sealed audit plan. Phase 2 must
# consume that exact plan with --plan and --confirm; it never rebuilds a fresh
# deletion list. Namespaces, CRDs, PVC/PV data, database CRs, credentials,
# Node state, and public infrastructure are never deleted.

set -Eeuo pipefail
umask 0077
export TZ=Asia/Shanghai

readonly HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
readonly MODULE_DIR="$(cd -- "${HERE}/../.." && pwd -P)"
readonly UID_DELETE_HELPER="${MODULE_DIR}/hack/kubectl_delete_uid.py"
readonly OWNER_GRAPH_GUARD="${MODULE_DIR}/hack/cleanup_owner_graph_guard.py"
readonly PLAN_SCHEMA="primus-safe.node-agent.cleanup-plan/v2"
readonly TOOL_VERSION="cleanup-existing-primus-safe/v2"

NAMESPACE=primus-safe
CONFIRM_UID=''
OUTPUT_ROOT="${PWD}/primus-safe-cleanup-audit"
PLAN_DIR=''
DRY_RUN=true
EXPLICIT_DRY_RUN=false
INVENTORY_OPTIONS=false
declare -a RELEASE_SPECS=()

log() { printf '[cleanup-existing-primus-safe] %s\n' "$*" >&2; }
warn() { printf '[cleanup-existing-primus-safe] WARNING: %s\n' "$*" >&2; }
die() { printf '[cleanup-existing-primus-safe] ERROR: %s\n' "$*" >&2; exit 1; }

usage() {
  cat <<'EOF'
Usage:
  # Phase 1: read-only inventory and sealed plan
  cleanup-existing-primus-safe.sh [--namespace NAME] [--release NAME[:NS]] \
      [--output-dir ABSOLUTE_DIR] [--dry-run]

  # Phase 2: execute only the already-reviewed immutable plan
  cleanup-existing-primus-safe.sh --plan ABSOLUTE_AUDIT_DIR \
      --confirm KUBE_SYSTEM_UID

Options:
  --namespace NAME          Inventory default namespace (primus-safe)
  --release NAME[:NS]       Exact Helm release to inventory; repeatable
  --output-dir DIR          Existing/creatable absolute audit root
  --dry-run                 Inventory only (default; retained for clarity)
  --plan DIR                Verify/consume a sealed Phase-1 audit directory
  --confirm UID             Execute --plan; forbidden without --plan

Default releases are primus-safe, node-agent, primus-pgo, pgo, and grafana in
--namespace. A confirm run does not accept inventory options and does not
enumerate a replacement deletion list.
EOF
}

while (($#)); do
  case "$1" in
    --namespace) [[ $# -ge 2 ]] || die '--namespace requires a value'; NAMESPACE=$2; INVENTORY_OPTIONS=true; shift 2 ;;
    --release) [[ $# -ge 2 ]] || die '--release requires a value'; RELEASE_SPECS+=("$2"); INVENTORY_OPTIONS=true; shift 2 ;;
    --output-dir) [[ $# -ge 2 ]] || die '--output-dir requires a value'; OUTPUT_ROOT=$2; INVENTORY_OPTIONS=true; shift 2 ;;
    --dry-run) DRY_RUN=true; EXPLICIT_DRY_RUN=true; shift ;;
    --plan) [[ $# -ge 2 ]] || die '--plan requires a value'; PLAN_DIR=$2; shift 2 ;;
    --confirm) [[ $# -ge 2 ]] || die '--confirm requires a UID'; CONFIRM_UID=$2; DRY_RUN=false; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown argument: $1" ;;
  esac
done

for command_name in kubectl helm jq sha256sum awk sort find python3 grep xargs mktemp chmod mkdir rm cat; do
  command -v "${command_name}" >/dev/null 2>&1 || die "required command is missing: ${command_name}"
done
[[ -r "${UID_DELETE_HELPER}" && ! -L "${UID_DELETE_HELPER}" ]] || \
  die "UID/resourceVersion delete helper is missing, unreadable, or a symlink: ${UID_DELETE_HELPER}"
[[ -r "${OWNER_GRAPH_GUARD}" && ! -L "${OWNER_GRAPH_GUARD}" ]] || \
  die "live owner graph guard is missing, unreadable, or a symlink: ${OWNER_GRAPH_GUARD}"

is_allowed_release() {
  case "$1" in primus-safe|node-agent|primus-pgo|pgo|grafana) return 0 ;; *) return 1 ;; esac
}

# The classification is deliberately exhaustive for the current Primus-SaFE,
# PGO and Grafana charts. Both kubectl's singular output names and discovery's
# plural resource names are accepted. Anything else is an execution blocker.
classify_type() {
  local type=${1,,}
  case "${type}" in
    namespace|namespaces|secret|secrets|persistentvolumeclaim|persistentvolumeclaims|persistentvolumeclaim.*|persistentvolumeclaims.*|persistentvolume|persistentvolumes|persistentvolume.*|persistentvolumes.*|customresourcedefinition.apiextensions.k8s.io|customresourcedefinitions.apiextensions.k8s.io|storageclass.storage.k8s.io|storageclasses.storage.k8s.io|volumeattachment.storage.k8s.io|volumeattachments.storage.k8s.io|csidriver.storage.k8s.io|csidrivers.storage.k8s.io|csinode.storage.k8s.io|csinodes.storage.k8s.io|csistoragecapacity.storage.k8s.io|csistoragecapacities.storage.k8s.io)
      printf 'preserve\n' ;;
    postgrescluster.postgres-operator.crunchydata.com|postgresclusters.postgres-operator.crunchydata.com|crunchybridgecluster.postgres-operator.crunchydata.com|crunchybridgeclusters.postgres-operator.crunchydata.com|pgadmin.postgres-operator.crunchydata.com|pgadmins.postgres-operator.crunchydata.com|pgupgrade.postgres-operator.crunchydata.com|pgupgrades.postgres-operator.crunchydata.com)
      printf 'preserve\n' ;;
    *.amd.com)
      # Primus-SaFE data-plane CRs (Cluster, Node, Fault, Workspace, etc.).
      printf 'preserve\n' ;;

    deployment|deployments|deployment.apps|deployments.apps|statefulset|statefulsets|statefulset.apps|statefulsets.apps|daemonset|daemonsets|daemonset.apps|daemonsets.apps|replicaset|replicasets|replicaset.apps|replicasets.apps|controllerrevision.apps|controllerrevisions.apps|job.batch|jobs.batch|cronjob.batch|cronjobs.batch|pod|pods)
      printf 'delete\n' ;;
    service|services|endpoints|endpoint|endpointslice.discovery.k8s.io|endpointslices.discovery.k8s.io|configmap|configmaps|serviceaccount|serviceaccounts|resourcequota|resourcequotas|limitrange|limitranges|poddisruptionbudget.policy|poddisruptionbudgets.policy|horizontalpodautoscaler.autoscaling|horizontalpodautoscalers.autoscaling|networkpolicy.networking.k8s.io|networkpolicies.networking.k8s.io)
      printf 'delete\n' ;;
    role.rbac.authorization.k8s.io|roles.rbac.authorization.k8s.io|rolebinding.rbac.authorization.k8s.io|rolebindings.rbac.authorization.k8s.io|clusterrole.rbac.authorization.k8s.io|clusterroles.rbac.authorization.k8s.io|clusterrolebinding.rbac.authorization.k8s.io|clusterrolebindings.rbac.authorization.k8s.io)
      printf 'delete\n' ;;
    mutatingwebhookconfiguration.admissionregistration.k8s.io|mutatingwebhookconfigurations.admissionregistration.k8s.io|validatingwebhookconfiguration.admissionregistration.k8s.io|validatingwebhookconfigurations.admissionregistration.k8s.io|validatingadmissionpolicy.admissionregistration.k8s.io|validatingadmissionpolicies.admissionregistration.k8s.io|validatingadmissionpolicybinding.admissionregistration.k8s.io|validatingadmissionpolicybindings.admissionregistration.k8s.io)
      printf 'delete\n' ;;
    ingress.networking.k8s.io|ingresses.networking.k8s.io|gateway.gateway.networking.k8s.io|gateways.gateway.networking.k8s.io|httproute.gateway.networking.k8s.io|httproutes.gateway.networking.k8s.io|tcproute.gateway.networking.k8s.io|tcproutes.gateway.networking.k8s.io|grpcroute.gateway.networking.k8s.io|grpcroutes.gateway.networking.k8s.io)
      printf 'delete\n' ;;
    issuer.cert-manager.io|issuers.cert-manager.io|clusterissuer.cert-manager.io|clusterissuers.cert-manager.io|certificate.cert-manager.io|certificates.cert-manager.io|certificaterequest.cert-manager.io|certificaterequests.cert-manager.io|order.acme.cert-manager.io|orders.acme.cert-manager.io|challenge.acme.cert-manager.io|challenges.acme.cert-manager.io)
      # These are chart-owned runtime intent, not certificate credential data.
      # If foreground deletion would cascade a Secret, owner-graph validation
      # blocks the plan instead of sacrificing the preserved Secret.
      printf 'delete\n' ;;
    servicemonitor.monitoring.coreos.com|servicemonitors.monitoring.coreos.com|podmonitor.monitoring.coreos.com|podmonitors.monitoring.coreos.com|prometheusrule.monitoring.coreos.com|prometheusrules.monitoring.coreos.com)
      printf 'delete\n' ;;
    grafana.grafana.integreatly.org|grafanas.grafana.integreatly.org|grafanadashboard.grafana.integreatly.org|grafanadashboards.grafana.integreatly.org|grafanadatasource.grafana.integreatly.org|grafanadatasources.grafana.integreatly.org|grafanafolder.grafana.integreatly.org|grafanafolders.grafana.integreatly.org|grafanaalertrulegroup.grafana.integreatly.org|grafanaalertrulegroups.grafana.integreatly.org|grafanacontactpoint.grafana.integreatly.org|grafanacontactpoints.grafana.integreatly.org|grafanalibrarypanel.grafana.integreatly.org|grafanalibrarypanels.grafana.integreatly.org|grafanamutetiming.grafana.integreatly.org|grafanamutetimings.grafana.integreatly.org|grafananotificationpolicy.grafana.integreatly.org|grafananotificationpolicies.grafana.integreatly.org|grafananotificationpolicyroute.grafana.integreatly.org|grafananotificationpolicyroutes.grafana.integreatly.org|grafananotificationtemplate.grafana.integreatly.org|grafananotificationtemplates.grafana.integreatly.org|grafanaserviceaccount.grafana.integreatly.org|grafanaserviceaccounts.grafana.integreatly.org)
      printf 'delete\n' ;;
    *) printf 'unknown\n' ;;
  esac
}

delete_phase() {
  local type=${1,,}
  case "${type}" in
    *webhookconfiguration.admissionregistration.k8s.io|*admissionpolic*.admissionregistration.k8s.io) printf 'admission\n' ;;
    *.grafana.integreatly.org) printf 'custom-runtime\n' ;;
    deployment*|statefulset*|daemonset*|replicaset*|controllerrevision*|job.batch|jobs.batch|cronjob.batch|cronjobs.batch|pod|pods) printf 'controller\n' ;;
    *) printf 'remaining\n' ;;
  esac
}

expected_pair() {
  local wanted_release=$1 wanted_namespace=$2 spec release release_ns
  for spec in "${RELEASE_SPECS[@]}"; do
    release=${spec%%:*}; release_ns=${spec#*:}; [[ "${release_ns}" != "${spec}" ]] || release_ns=${NAMESPACE}
    [[ "${release}" == "${wanted_release}" && "${release_ns}" == "${wanted_namespace}" ]] && return 0
  done
  return 1
}

expected_release_name() {
  local wanted=$1 spec release
  for spec in "${RELEASE_SPECS[@]}"; do
    release=${spec%%:*}
    [[ "${release}" == "${wanted}" ]] && return 0
  done
  return 1
}

cluster_uid() {
  kubectl get namespace kube-system --request-timeout=15s -o json | jq -er '.metadata.uid'
}

verify_plan_semantics() {
  local dir=$1 plan="${dir}/plan.json" record release namespace resource phase expected_phase file expected_sha actual_sha uid rv api_version kind name object_ns type
  [[ -f "${dir}/blocked.tsv" && ! -L "${dir}/blocked.tsv" && ! -s "${dir}/blocked.tsv" ]] || die 'sealed executable plan has a non-empty or invalid blocked.tsv'
  jq -e '
    (.releases|type)=="array" and (.deleteObjects|type)=="array" and
    (.preserveObjects|type)=="array" and (.absentObjects|type)=="array" and
    (.ownerReferenceClosure|type)=="array" and (.helmSecrets|type)=="array" and
    .safety.namespaceDeletion==false and .safety.crdDeletion==false and
    .safety.persistentVolumeDeletion==false and .safety.credentialSecretDeletion==false and
    .safety.nodeStateDeletion==false and .safety.helmSecretDeletionIsSnapshotBound==true and
    (([.releases[]|[.name,.namespace]|@json]|length)==([.releases[]|[.name,.namespace]|@json]|unique|length)) and
    (([(.deleteObjects[]|.uid),(.preserveObjects[]|.uid),(.ownerReferenceClosure[]|.uid)]|length)==
     ([(.deleteObjects[]|.uid),(.preserveObjects[]|.uid),(.ownerReferenceClosure[]|.uid)]|unique|length)) and
    (([.helmSecrets[]|[.namespace,.name]|@json]|length)==([.helmSecrets[]|[.namespace,.name]|@json]|unique|length))
  ' "${plan}" >/dev/null || die 'plan structure, safety assertions, or identities are inconsistent'

  while IFS= read -r record; do
    release=$(jq -er '.release' <<< "${record}"); namespace=$(jq -er '.releaseNamespace' <<< "${record}")
    resource=$(jq -er '.resource' <<< "${record}"); phase=$(jq -er '.phase' <<< "${record}")
    is_allowed_release "${release}" || die "plan contains unsupported release: ${release}"
    jq -e --arg release "${release}" --arg namespace "${namespace}" 'any(.releases[]; .name==$release and .namespace==$namespace)' "${plan}" >/dev/null || \
      die "planned object has no matching release snapshot: ${namespace}/${release}"
    [[ "$(classify_type "${resource}")" == delete ]] || die "delete plan contains non-delete GVK: ${resource}"
    [[ "$(jq -er '.classification' <<< "${record}")" == delete ]] || die "delete classification was altered for ${resource}"
    expected_phase=$(delete_phase "${resource}")
    [[ "${phase}" == "${expected_phase}" ]] || die "delete phase was altered for ${resource}: expected ${expected_phase}"
    file=$(jq -er '.objectFile' <<< "${record}"); expected_sha=$(jq -er '.objectSha256' <<< "${record}")
    [[ "${file}" == objects/* && "${file}" != *..* && -f "${dir}/${file}" && ! -L "${dir}/${file}" ]] || die "invalid delete-object backup path: ${file}"
    actual_sha=$(sha256sum "${dir}/${file}" | awk '{print $1}')
    [[ "${actual_sha}" == "${expected_sha}" ]] || die "delete-object backup hash mismatch: ${file}"
    uid=$(jq -er '.uid' <<< "${record}"); rv=$(jq -er '.resourceVersion' <<< "${record}")
    api_version=$(jq -er '.apiVersion' <<< "${record}"); kind=$(jq -er '.kind' <<< "${record}")
    name=$(jq -er '.name' <<< "${record}"); object_ns=$(jq -r '.namespace // ""' <<< "${record}")
    jq -e --arg uid "${uid}" --arg rv "${rv}" --arg api "${api_version}" --arg kind "${kind}" --arg name "${name}" \
      --arg namespace "${object_ns}" --arg release "${release}" --arg releaseNs "${namespace}" '
      .metadata.uid==$uid and .metadata.resourceVersion==$rv and .apiVersion==$api and .kind==$kind and
      .metadata.name==$name and (.metadata.namespace // "")==$namespace and
      .metadata.annotations["meta.helm.sh/release-name"]==$release and
      .metadata.annotations["meta.helm.sh/release-namespace"]==$releaseNs and
      .metadata.labels["app.kubernetes.io/managed-by"]=="Helm"
    ' "${dir}/${file}" >/dev/null || die "delete-object backup identity mismatch: ${file}"
  done < <(jq -c '.deleteObjects[]' "${plan}")

  while IFS= read -r record; do
    release=$(jq -er '.release' <<< "${record}"); namespace=$(jq -er '.releaseNamespace' <<< "${record}")
    resource=$(jq -er '.resource' <<< "${record}")
    is_allowed_release "${release}" || die "plan contains unsupported release: ${release}"
    jq -e --arg release "${release}" --arg namespace "${namespace}" 'any(.releases[]; .name==$release and .namespace==$namespace)' "${plan}" >/dev/null || \
      die "preserved object has no matching release snapshot: ${namespace}/${release}"
    [[ "$(classify_type "${resource}")" == preserve ]] || die "preserve plan contains non-preserve GVK: ${resource}"
    [[ "$(jq -er '.classification' <<< "${record}")" == preserve ]] || die "preserve classification was altered for ${resource}"
    file=$(jq -er '.objectFile' <<< "${record}"); expected_sha=$(jq -er '.objectSha256' <<< "${record}")
    [[ "${file}" == objects/* && "${file}" != *..* && -f "${dir}/${file}" && ! -L "${dir}/${file}" ]] || die "invalid preserved-object backup path: ${file}"
    actual_sha=$(sha256sum "${dir}/${file}" | awk '{print $1}')
    [[ "${actual_sha}" == "${expected_sha}" ]] || die "preserved-object backup hash mismatch: ${file}"
    uid=$(jq -er '.uid' <<< "${record}"); rv=$(jq -er '.resourceVersion' <<< "${record}")
    api_version=$(jq -er '.apiVersion' <<< "${record}"); kind=$(jq -er '.kind' <<< "${record}")
    name=$(jq -er '.name' <<< "${record}"); object_ns=$(jq -r '.namespace // ""' <<< "${record}")
    jq -e --arg uid "${uid}" --arg rv "${rv}" --arg api "${api_version}" --arg kind "${kind}" --arg name "${name}" \
      --arg namespace "${object_ns}" --arg release "${release}" --arg releaseNs "${namespace}" '
      .metadata.uid==$uid and .metadata.resourceVersion==$rv and .apiVersion==$api and .kind==$kind and
      .metadata.name==$name and (.metadata.namespace // "")==$namespace and
      .metadata.annotations["meta.helm.sh/release-name"]==$release and
      .metadata.annotations["meta.helm.sh/release-namespace"]==$releaseNs and
      .metadata.labels["app.kubernetes.io/managed-by"]=="Helm"
    ' "${dir}/${file}" >/dev/null || die "preserved-object backup identity mismatch: ${file}"
  done < <(jq -c '.preserveObjects[]' "${plan}")

  while IFS= read -r record; do
    release=$(jq -er '.release' <<< "${record}"); namespace=$(jq -er '.namespace' <<< "${record}")
    name=$(jq -er '.name' <<< "${record}"); uid=$(jq -er '.uid' <<< "${record}")
    rv=$(jq -er '.resourceVersion' <<< "${record}"); type=$(jq -er '.type' <<< "${record}")
    [[ "${type}" == helm.sh/release.v1 ]] || die "non-Helm Secret entered Helm deletion snapshot: ${namespace}/${name}"
    is_allowed_release "${release}" || die "Helm Secret belongs to unsupported release: ${release}"
    jq -e --arg release "${release}" --arg namespace "${namespace}" 'any(.releases[]; .name==$release and .namespace==$namespace)' "${plan}" >/dev/null || \
      die "Helm Secret has no matching release snapshot: ${namespace}/${release}"
    file=$(jq -er '.objectFile' <<< "${record}"); expected_sha=$(jq -er '.objectSha256' <<< "${record}")
    [[ "${file}" == helm-records/* && "${file}" != *..* && -f "${dir}/${file}" && ! -L "${dir}/${file}" ]] || die "invalid Helm Secret backup path: ${file}"
    actual_sha=$(sha256sum "${dir}/${file}" | awk '{print $1}')
    [[ "${actual_sha}" == "${expected_sha}" ]] || die "Helm Secret backup hash mismatch: ${file}"
    jq -e --arg uid "${uid}" --arg rv "${rv}" --arg type "${type}" --arg release "${release}" --arg name "${name}" '
      .metadata.uid==$uid and .metadata.resourceVersion==$rv and .metadata.name==$name and .type==$type and
      .metadata.labels.owner=="helm" and .metadata.labels.name==$release
    ' "${dir}/${file}" >/dev/null || die "Helm Secret backup identity mismatch: ${file}"
  done < <(jq -c '.helmSecrets[]' "${plan}")
}

verify_plan_seal() {
  local dir=$1 seal checksums_sha actual
  [[ "${dir}" == /* && -d "${dir}" && ! -L "${dir}" ]] || die '--plan must be an absolute, existing, non-symlink directory'
  [[ -f "${dir}/plan.json" && ! -L "${dir}/plan.json" && -f "${dir}/checksums.sha256" && ! -L "${dir}/checksums.sha256" && -f "${dir}/SEALED.json" && ! -L "${dir}/SEALED.json" ]] || die 'plan.json, checksums.sha256 and SEALED.json are required regular files'
  if find "${dir}" -type l -print -quit | grep -q .; then
    die 'sealed plan contains a symlink'
  fi
  seal=$(jq -e . "${dir}/SEALED.json") || die 'invalid SEALED.json'
  checksums_sha=$(jq -er '.checksumsSha256' <<< "${seal}")
  actual=$(sha256sum "${dir}/checksums.sha256" | awk '{print $1}')
  [[ "${actual}" == "${checksums_sha}" ]] || die 'checksums.sha256 does not match SEALED.json'
  (cd "${dir}" && sha256sum -c checksums.sha256 >/dev/null) || die 'one or more sealed plan artifacts changed'
  actual=$(sha256sum "${dir}/plan.json" | awk '{print $1}')
  [[ "${actual}" == "$(jq -er '.planSha256' <<< "${seal}")" ]] || die 'plan.json hash does not match SEALED.json'
  jq -e --arg schema "${PLAN_SCHEMA}" '.schemaVersion==$schema and .executable==true and .blockedCount==0' "${dir}/plan.json" >/dev/null || die 'plan is blocked, non-executable, or has the wrong schema'
  verify_plan_semantics "${dir}"
}

get_planned_object() {
  local record=$1 resource name namespace
  resource=$(jq -er '.resource' <<< "${record}")
  name=$(jq -er '.name' <<< "${record}")
  namespace=$(jq -r '.namespace // ""' <<< "${record}")
  local -a args=(kubectl get "${resource}/${name}" --request-timeout=15s -o json)
  [[ -z "${namespace}" ]] || args+=(-n "${namespace}")
  "${args[@]}"
}

validate_planned_object() {
  local record=$1 current uid rv api_version kind name namespace release release_ns
  current=$(get_planned_object "${record}") || return 1
  uid=$(jq -er '.uid' <<< "${record}")
  rv=$(jq -er '.resourceVersion' <<< "${record}")
  api_version=$(jq -er '.apiVersion' <<< "${record}")
  kind=$(jq -er '.kind' <<< "${record}")
  name=$(jq -er '.name' <<< "${record}")
  namespace=$(jq -r '.namespace // ""' <<< "${record}")
  release=$(jq -er '.release' <<< "${record}")
  release_ns=$(jq -er '.releaseNamespace' <<< "${record}")
  jq -e --arg uid "${uid}" --arg rv "${rv}" --arg api "${api_version}" --arg kind "${kind}" \
    --arg name "${name}" --arg namespace "${namespace}" --arg release "${release}" --arg releaseNs "${release_ns}" '
      .metadata.uid==$uid and .metadata.resourceVersion==$rv and .apiVersion==$api and .kind==$kind and
      .metadata.name==$name and (.metadata.namespace // "")==$namespace and
      .metadata.deletionTimestamp==null and
      .metadata.annotations["meta.helm.sh/release-name"]==$release and
      .metadata.annotations["meta.helm.sh/release-namespace"]==$releaseNs and
      .metadata.labels["app.kubernetes.io/managed-by"]=="Helm"
    ' <<< "${current}" >/dev/null
}

validate_planned_absence() {
  local record=$1 ref namespace current
  ref=$(jq -er '.ref' <<< "${record}")
  namespace=$(jq -er '.releaseNamespace' <<< "${record}")
  local -a args=(kubectl get "${ref}" --ignore-not-found --request-timeout=15s -o name)
  [[ -z "${namespace}" ]] || args+=(-n "${namespace}")
  if ! current=$("${args[@]}" 2>/dev/null); then
    return 1
  fi
  [[ -z "${current}" ]]
}

verify_release_snapshots() {
  local plan=$1 release namespace planned_status planned_revision current current_count current_status current_revision planned_secrets live_secrets
  while IFS=$'\t' read -r release namespace planned_status planned_revision; do
    current=$(helm list --all -n "${namespace}" --filter "^${release}$" -o json) || die "cannot verify Helm release ${namespace}/${release}"
    current_count=$(jq --arg release "${release}" '[.[]|select(.name==$release)]|length' <<< "${current}")
    if [[ "${current_count}" -eq 1 ]]; then
      current_status=$(jq -er --arg release "${release}" '.[]|select(.name==$release)|.status' <<< "${current}")
      current_revision=$(jq -r --arg release "${release}" '.[]|select(.name==$release)|(.revision|tostring)' <<< "${current}")
      [[ "${planned_status}" != absent && "${current_status}" == "${planned_status}" && "${current_revision}" == "${planned_revision}" ]] || \
        die "Helm release changed since plan: ${namespace}/${release}"
    elif [[ "${current_count}" -eq 0 ]]; then
      [[ "${planned_status}" == absent ]] || die "Helm release disappeared since plan: ${namespace}/${release}"
    else
      die "Helm returned duplicate exact release records for ${namespace}/${release}"
    fi
    planned_secrets=$(jq -c --arg release "${release}" --arg namespace "${namespace}" '
      [.helmSecrets[] | select(.release==$release and .namespace==$namespace) |
       {name,uid,resourceVersion,type}] | sort_by(.name)
    ' "${plan}")
    live_secrets=$(kubectl get secrets -n "${namespace}" -l "owner=helm,name=${release}" --request-timeout=30s -o json | jq -c '
      [.items[] | {name:.metadata.name,uid:.metadata.uid,resourceVersion:.metadata.resourceVersion,type:.type}] | sort_by(.name)
    ') || die "cannot verify Helm release records for ${namespace}/${release}"
    [[ "${live_secrets}" == "${planned_secrets}" ]] || die "Helm release Secret set/UID/resourceVersion changed: ${namespace}/${release}"
  done < <(jq -r '.releases[] | [.name,.namespace,.status,(.revision|tostring)] | @tsv' "${plan}")
}

preflight_execution_plan() {
  local plan=$1 record
  verify_release_snapshots "${plan}"
  while IFS= read -r record; do
    validate_planned_object "${record}" || die "planned object changed or lost ownership: $(jq -r '.resource+"/"+.name' <<< "${record}")"
  done < <(jq -c '.deleteObjects[]' "${plan}")
  while IFS= read -r record; do
    validate_planned_object "${record}" || die "preserved object changed or lost ownership: $(jq -r '.resource+"/"+.name' <<< "${record}")"
  done < <(jq -c '.preserveObjects[]' "${plan}")
  while IFS= read -r record; do
    validate_planned_absence "${record}" || die "an object recorded as absent now exists or cannot be checked: $(jq -r '.ref' <<< "${record}")"
  done < <(jq -c '.absentObjects[]' "${plan}")
  # Recheck release records after object reads so no Helm revision can slip
  # through the complete preflight window unnoticed.
  verify_release_snapshots "${plan}"
}

skip_execution_discovery_resource() {
  case "$1" in
    events|events.events.k8s.io|nodes.metrics.k8s.io|pods.metrics.k8s.io|componentstatuses|bindings|tokenreviews.authentication.k8s.io|subjectaccessreviews.authorization.k8s.io|selfsubjectaccessreviews.authorization.k8s.io|selfsubjectrulesreviews.authorization.k8s.io|localsubjectaccessreviews.authorization.k8s.io|evictions.policy)
      return 0 ;;
    *) return 1 ;;
  esac
}

# Rebuild a metadata-only, cluster-wide ownership snapshot.  Protected data is
# never serialized here: Secret data/spec/status are discarded by jq.  Any API
# discovery or LIST failure makes the destructive phase fail closed.
collect_live_owner_graph() {
  local output=$1 scratch=$2 resource classification rows
  local -a resources=() args=()
  : > "${scratch}/records.jsonl"
  if ! kubectl api-resources --verbs=list --namespaced=true -o name --request-timeout=30s > "${scratch}/namespaced"; then
    warn 'cannot discover namespaced resources for the live owner graph gate'
    return 1
  fi
  mapfile -t resources < <(LC_ALL=C sort -u "${scratch}/namespaced")
  for resource in "${resources[@]}"; do
    skip_execution_discovery_resource "${resource}" && continue
    classification=$(classify_type "${resource}")
    rows="${scratch}/rows.jsonl"
    args=(kubectl get "${resource}" --all-namespaces --request-timeout=30s -o json)
    if ! "${args[@]}" | jq -c --arg resource "${resource}" --arg classification "${classification}" '
      .items[] |
      {resource:$resource,classification:$classification,apiVersion:.apiVersion,kind:.kind,
       name:.metadata.name,namespace:(.metadata.namespace // ""),uid:.metadata.uid,
       resourceVersion:.metadata.resourceVersion,ownerReferences:(.metadata.ownerReferences // []),
       finalizers:(.metadata.finalizers // []),
       helmRelease:(.metadata.annotations["meta.helm.sh/release-name"] // ""),
       helmNamespace:(.metadata.annotations["meta.helm.sh/release-namespace"] // ""),
       managedBy:(.metadata.labels["app.kubernetes.io/managed-by"] // ""),
       instance:(.metadata.labels["app.kubernetes.io/instance"] // "")}
    ' > "${rows}"; then
      warn "cannot list ${resource} for the live owner graph gate"
      return 1
    fi
    cat "${rows}" >> "${scratch}/records.jsonl"
  done

  if ! kubectl api-resources --verbs=list --namespaced=false -o name --request-timeout=30s > "${scratch}/cluster"; then
    warn 'cannot discover cluster-scoped resources for the live owner graph gate'
    return 1
  fi
  mapfile -t resources < <(LC_ALL=C sort -u "${scratch}/cluster")
  for resource in "${resources[@]}"; do
    skip_execution_discovery_resource "${resource}" && continue
    classification=$(classify_type "${resource}")
    rows="${scratch}/rows.jsonl"
    args=(kubectl get "${resource}" --request-timeout=30s -o json)
    if ! "${args[@]}" | jq -c --arg resource "${resource}" --arg classification "${classification}" '
      .items[] |
      {resource:$resource,classification:$classification,apiVersion:.apiVersion,kind:.kind,
       name:.metadata.name,namespace:"",uid:.metadata.uid,
       resourceVersion:.metadata.resourceVersion,ownerReferences:(.metadata.ownerReferences // []),
       finalizers:(.metadata.finalizers // []),
       helmRelease:(.metadata.annotations["meta.helm.sh/release-name"] // ""),
       helmNamespace:(.metadata.annotations["meta.helm.sh/release-namespace"] // ""),
       managedBy:(.metadata.labels["app.kubernetes.io/managed-by"] // ""),
       instance:(.metadata.labels["app.kubernetes.io/instance"] // "")}
    ' > "${rows}"; then
      warn "cannot list ${resource} for the live owner graph gate"
      return 1
    fi
    cat "${rows}" >> "${scratch}/records.jsonl"
  done
  jq -s '.' "${scratch}/records.jsonl" > "${output}"
}

verify_live_owner_graph() {
  local plan=$1 gate=$2 comparison=$3 phase scratch result code=0
  shift 3
  [[ "${comparison}" == exact || "${comparison}" == residual ]] || \
    die "live owner graph gate ${gate} has an invalid comparison mode"
  (($# > 0)) || die "live owner graph gate ${gate} has no phases"
  scratch=$(mktemp -d /tmp/primus-safe-owner-graph.XXXXXXXX)
  [[ -d "${scratch}" && ! -L "${scratch}" && "${scratch}" == /tmp/primus-safe-owner-graph.* ]] || \
    die 'live owner graph scratch directory is unsafe'
  if ! collect_live_owner_graph "${scratch}/live.json" "${scratch}"; then
    code=1
  else
    local -a guard_args=(python3 "${OWNER_GRAPH_GUARD}" --plan "${plan}" --live "${scratch}/live.json")
    for phase in "$@"; do guard_args+=(--phase "${phase}"); done
    [[ "${comparison}" == exact ]] || guard_args+=(--allow-missing-descendants)
    if ! result=$("${guard_args[@]}"); then code=1; fi
  fi
  rm -rf -- "${scratch}"
  (( code == 0 )) || die "live ownerReference closure gate failed (${gate}); no further object was deleted"
  log "live ownerReference closure gate passed (${gate}): ${result}"
}

delete_planned_object() {
  local record=$1 resource name namespace uid rv api_version kind current current_uid result deadline
  resource=$(jq -er '.resource' <<< "${record}")
  name=$(jq -er '.name' <<< "${record}")
  namespace=$(jq -r '.namespace // ""' <<< "${record}")
  uid=$(jq -er '.uid' <<< "${record}")
  rv=$(jq -er '.resourceVersion' <<< "${record}")
  api_version=$(jq -er '.apiVersion' <<< "${record}")
  kind=$(jq -er '.kind' <<< "${record}")
  validate_planned_object "${record}" || die "object failed immediate UID/resourceVersion/ownership check: ${resource}/${name}"
  local -a delete_args=(python3 "${UID_DELETE_HELPER}" --resource "${resource}" \
    --api-version "${api_version}" --kind "${kind}" --name "${name}" \
    --uid "${uid}" --resource-version "${rv}" --propagation-policy Foreground \
    --timeout-seconds 30)
  [[ -z "${namespace}" ]] || delete_args+=(--namespace "${namespace}")
  result=$("${delete_args[@]}") || \
    die "UID/resourceVersion-preconditioned foreground deletion failed: ${resource}/${name}"
  [[ "${result}" == deleted ]] || \
    die "planned object was not deleted by this exact request (${result}): ${resource}/${name}"

  local -a get_args=(kubectl get "${resource}/${name}" --request-timeout=15s -o json)
  [[ -z "${namespace}" ]] || get_args+=(-n "${namespace}")
  deadline=$((SECONDS + 180))
  while :; do
    if ! current=$("${get_args[@]}" --ignore-not-found 2>/dev/null); then
      die "could not verify deletion result for ${resource}/${name}"
    fi
    [[ -n "${current}" ]] || break
    current_uid=$(jq -er '.metadata.uid' <<< "${current}")
    [[ "${current_uid}" == "${uid}" ]] || \
      die "a replacement object appeared after deleting planned UID ${uid}; it was preserved: ${resource}/${name}"
    (( SECONDS < deadline )) || \
      die "planned object still exists after UID/resourceVersion-preconditioned foreground deletion: ${resource}/${name}"
    sleep 2
  done
}

delete_phase_objects() {
  local plan=$1 phase=$2 record
  while IFS= read -r record; do
    delete_planned_object "${record}"
  done < <(jq -c --arg phase "${phase}" '.deleteObjects[] | select(.phase==$phase)' "${plan}")
}

wait_for_plan_pods() {
  local plan=$1 deadline namespace pods blockers owned
  owned=$(jq -c '.podIdentity.ownedUids' "${plan}")
  deadline=$((SECONDS + 180))
  while :; do
    blockers='[]'
    while IFS= read -r namespace; do
      pods=$(kubectl get pods -n "${namespace}" --request-timeout=30s -o json) || die "cannot verify Pods in ${namespace}"
      blockers=$(jq -cn --argjson old "${blockers}" --argjson pods "${pods}" --argjson owned "${owned}" '
        $old + [$pods.items[] |
          select((.metadata.uid as $uid | $owned | index($uid)) != null or
                 any(.metadata.ownerReferences // []; .uid as $uid | $owned | index($uid) != null)) |
          {namespace:.metadata.namespace,name:.metadata.name,uid:.metadata.uid,phase:(.status.phase // ""),deletionTimestamp:.metadata.deletionTimestamp}]
      ')
    done < <(jq -r '.podIdentity.namespaces[]' "${plan}")
    [[ "$(jq 'length' <<< "${blockers}")" -eq 0 ]] && return 0
    (( SECONDS < deadline )) || die "Pods owned by planned controllers did not reach zero: ${blockers}"
    sleep 2
  done
}

delete_helm_secrets() {
  local plan=$1 record release namespace name uid rv type current current_uid remaining result deadline
  # A second whole-set comparison happens immediately before release metadata
  # is touched. Only names and UIDs sealed in the plan are ever deleted.
  verify_release_snapshots "${plan}"
  while IFS= read -r record; do
    release=$(jq -er '.release' <<< "${record}")
    namespace=$(jq -er '.namespace' <<< "${record}")
    name=$(jq -er '.name' <<< "${record}")
    uid=$(jq -er '.uid' <<< "${record}")
    rv=$(jq -er '.resourceVersion' <<< "${record}")
    type=$(jq -er '.type' <<< "${record}")
    current=$(kubectl get secret "${name}" -n "${namespace}" --request-timeout=15s -o json) || die "planned Helm Secret disappeared: ${namespace}/${name}"
    jq -e --arg uid "${uid}" --arg rv "${rv}" --arg type "${type}" --arg release "${release}" '
      .metadata.uid==$uid and .metadata.resourceVersion==$rv and .type==$type and
      .metadata.labels.owner=="helm" and .metadata.labels.name==$release
    ' <<< "${current}" >/dev/null || die "Helm Secret UID/resourceVersion/ownership changed: ${namespace}/${name}"
    result=$(python3 "${UID_DELETE_HELPER}" --resource secret --api-version v1 --kind Secret \
      --namespace "${namespace}" --name "${name}" --uid "${uid}" --resource-version "${rv}" \
      --propagation-policy Background --timeout-seconds 30) || \
      die "UID/resourceVersion-preconditioned deletion failed for Helm release Secret ${namespace}/${name}"
    [[ "${result}" == deleted ]] || \
      die "planned Helm release Secret was not deleted by this exact request (${result}): ${namespace}/${name}"
    deadline=$((SECONDS + 60))
    while :; do
      current=$(kubectl get secret "${name}" -n "${namespace}" --ignore-not-found --request-timeout=15s -o json) || \
        die "cannot verify Helm release Secret deletion: ${namespace}/${name}"
      [[ -n "${current}" ]] || break
      current_uid=$(jq -er '.metadata.uid' <<< "${current}")
      [[ "${current_uid}" == "${uid}" ]] || \
        die "a replacement Helm Secret appeared after exact deletion; it was preserved: ${namespace}/${name}"
      (( SECONDS < deadline )) || die "timed out waiting for Helm release Secret deletion: ${namespace}/${name}"
      sleep 2
    done
  done < <(jq -c '.helmSecrets[]' "${plan}")
  while IFS=$'\t' read -r release namespace; do
    remaining=$(kubectl get secrets -n "${namespace}" -l "owner=helm,name=${release}" --request-timeout=30s -o json | jq '.items|length') || \
      die "cannot verify final Helm Secret state for ${namespace}/${release}"
    [[ "${remaining}" -eq 0 ]] || die "new/unplanned Helm release records remain for ${namespace}/${release}"
  done < <(jq -r '.releases[] | [.name,.namespace] | @tsv' "${plan}")
}

execute_plan() {
  [[ "${PLAN_DIR}" == /* ]] || die '--plan must be absolute'
  [[ "${INVENTORY_OPTIONS}" == false ]] || die '--namespace/--release/--output-dir cannot be combined with --plan'
  [[ -z "${CONFIRM_UID}" || "${EXPLICIT_DRY_RUN}" == false ]] || die '--dry-run and --confirm are mutually exclusive'
  verify_plan_seal "${PLAN_DIR}"
  local plan="${PLAN_DIR}/plan.json" planned_uid live_uid
  planned_uid=$(jq -er '.clusterUid' "${plan}")
  live_uid=$(cluster_uid)
  [[ -n "${CONFIRM_UID}" ]] || {
    log "sealed executable plan verified for cluster UID ${planned_uid}; no changes made"
    log "execute only after review: $0 --plan ${PLAN_DIR} --confirm ${planned_uid}"
    return 0
  }
  [[ "${CONFIRM_UID}" == "${planned_uid}" && "${live_uid}" == "${planned_uid}" ]] || die 'confirmation/current/planned kube-system UID mismatch'

  preflight_execution_plan "${plan}"
  verify_live_owner_graph "${plan}" before-any-delete exact admission custom-runtime controller remaining
  log 'preflight passed; deleting admission hooks before their backing services'
  delete_phase_objects "${plan}" admission
  verify_live_owner_graph "${plan}" before-custom-runtime exact custom-runtime controller remaining
  log 'deleting operator-managed Grafana runtime CRs while their controller is still available'
  delete_phase_objects "${plan}" custom-runtime
  verify_live_owner_graph "${plan}" before-controller residual controller remaining
  log 'deleting workload controllers with foreground propagation'
  delete_phase_objects "${plan}" controller
  wait_for_plan_pods "${plan}"
  # Controllers and their Pods are now quiesced.  Recompute the graph again so
  # a writer-created Secret/PVC/unknown dependant can never be sacrificed by a
  # later foreground deletion merely because it was absent from the audit plan.
  verify_live_owner_graph "${plan}" after-writer-quiesce residual remaining
  log 'all planned workload Pods are gone; deleting services/config/RBAC and other runtime objects'
  delete_phase_objects "${plan}" remaining
  delete_helm_secrets "${plan}"
  log 'cleanup complete. Namespaces, CRDs, PVC/PV data, database/data CRs, credentials, Node state, Conditions and taints were not deleted.'
}

if [[ -n "${PLAN_DIR}" ]]; then
  execute_plan
  exit 0
fi
[[ -z "${CONFIRM_UID}" ]] || die '--confirm is forbidden without an explicit --plan audit directory'
[[ "${NAMESPACE}" =~ ^[a-z0-9]([-a-z0-9]*[a-z0-9])?$ ]] || die 'invalid namespace'
[[ "${OUTPUT_ROOT}" == /* ]] || die '--output-dir must be absolute'
[[ "${OUTPUT_ROOT}" != / ]] || die '--output-dir cannot be the filesystem root'

if ((${#RELEASE_SPECS[@]} == 0)); then
  RELEASE_SPECS=(
    "primus-safe:${NAMESPACE}"
    "node-agent:${NAMESPACE}"
    "primus-pgo:${NAMESPACE}"
    "pgo:${NAMESPACE}"
    "grafana:${NAMESPACE}"
  )
fi

declare -A seen_release=()
declare -a normalized_specs=()
for spec in "${RELEASE_SPECS[@]}"; do
  release=${spec%%:*}; release_ns=${spec#*:}; [[ "${release_ns}" != "${spec}" ]] || release_ns=${NAMESPACE}
  is_allowed_release "${release}" || die "unsupported release: ${release}"
  [[ "${release_ns}" =~ ^[a-z0-9]([-a-z0-9]*[a-z0-9])?$ ]] || die "invalid release namespace: ${release_ns}"
  [[ -z "${seen_release[${release_ns}/${release}]:-}" ]] || die "duplicate release specification: ${release_ns}/${release}"
  seen_release["${release_ns}/${release}"]=1
  normalized_specs+=("${release}:${release_ns}")
done
RELEASE_SPECS=("${normalized_specs[@]}")

CLUSTER_UID=$(cluster_uid)
STAMP=$(date +%Y%m%dT%H%M%S%z)
AUDIT_PARENT="${OUTPUT_ROOT%/}/${CLUSTER_UID}"
mkdir -p -- "${AUDIT_PARENT}"
[[ -d "${AUDIT_PARENT}" && ! -L "${AUDIT_PARENT}" ]] || die 'audit parent must be a real directory, not a symlink'
AUDIT_DIR="${AUDIT_PARENT}/${STAMP}-$$"
mkdir -- "${AUDIT_DIR}" || die "refusing to reuse an existing audit directory: ${AUDIT_DIR}"
mkdir -- "${AUDIT_DIR}/manifests" "${AUDIT_DIR}/objects" "${AUDIT_DIR}/helm-records" "${AUDIT_DIR}/inventory"
TMP_DIR=$(mktemp -d /tmp/primus-safe-cleanup.XXXXXXXX)
cleanup_tmp() {
  [[ -n "${TMP_DIR:-}" && -d "${TMP_DIR}" && ! -L "${TMP_DIR}" && "${TMP_DIR}" == /tmp/primus-safe-cleanup.* ]] && rm -rf -- "${TMP_DIR}"
}
trap cleanup_tmp EXIT

MANIFEST_RECORDS_JSONL="${AUDIT_DIR}/inventory/manifest-records.jsonl"
LIVE_METADATA_JSONL="${AUDIT_DIR}/inventory/live-metadata.jsonl"
LIVE_HELM_JSONL="${AUDIT_DIR}/inventory/live-helm.jsonl"
HELM_SECRETS_JSONL="${AUDIT_DIR}/inventory/helm-secrets.jsonl"
RELEASES_JSONL="${AUDIT_DIR}/inventory/releases.jsonl"
BLOCKED_LIST="${AUDIT_DIR}/blocked.tsv"
DELETE_LIST="${AUDIT_DIR}/delete.tsv"
PRESERVE_LIST="${AUDIT_DIR}/preserve.tsv"
for file in "${MANIFEST_RECORDS_JSONL}" "${LIVE_METADATA_JSONL}" "${LIVE_HELM_JSONL}" "${HELM_SECRETS_JSONL}" "${RELEASES_JSONL}" "${BLOCKED_LIST}" "${DELETE_LIST}" "${PRESERVE_LIST}"; do : > "${file}"; done

append_blocked() { printf '%s\t%s\t%s\t%s\n' "$1" "$2" "$3" "$4" >> "${BLOCKED_LIST}"; }

inventory_manifest_ref() {
  local ref=$1 source=$2 release=$3 release_ns=$4 type classification object object_ns owner_name owner_ns managed file_safe file_path object_sha phase
  [[ "${ref}" =~ ^[a-z0-9.-]+/[a-z0-9]([-a-z0-9.]*[a-z0-9])?$ ]] || { append_blocked "${release}" "${release_ns}" "${ref}" invalid-ref; return; }
  type=${ref%%/*}
  classification=$(classify_type "${type}")
  [[ "${classification}" != unknown ]] || { append_blocked "${release}" "${release_ns}" "${ref}" unknown-gvk; return; }
  if ! object=$(kubectl get "${ref}" -n "${release_ns}" --ignore-not-found --request-timeout=15s -o json 2>/dev/null); then
    append_blocked "${release}" "${release_ns}" "${ref}" object-read-failed
    return
  fi
  if [[ -z "${object}" ]]; then
    jq -cn --arg release "${release}" --arg releaseNamespace "${release_ns}" --arg ref "${ref}" --arg resource "${type}" --arg source "${source}" --arg classification "${classification}" \
      '{release:$release,releaseNamespace:$releaseNamespace,ref:$ref,resource:$resource,source:$source,classification:$classification,exists:false,reason:"already-absent"}' >> "${MANIFEST_RECORDS_JSONL}"
    return
  fi
  owner_name=$(jq -r '.metadata.annotations["meta.helm.sh/release-name"] // ""' <<< "${object}")
  owner_ns=$(jq -r '.metadata.annotations["meta.helm.sh/release-namespace"] // ""' <<< "${object}")
  managed=$(jq -r '.metadata.labels["app.kubernetes.io/managed-by"] // ""' <<< "${object}")
  object_ns=$(jq -r '.metadata.namespace // ""' <<< "${object}")
  [[ "${owner_name}" == "${release}" && "${owner_ns}" == "${release_ns}" && "${managed}" == Helm ]] || {
    append_blocked "${release}" "${release_ns}" "${ref}" ownership-mismatch; return;
  }
  [[ -z "${object_ns}" || "${object_ns}" == "${release_ns}" ]] || { append_blocked "${release}" "${release_ns}" "${ref}" namespace-mismatch; return; }
  jq -e '.metadata.deletionTimestamp==null' <<< "${object}" >/dev/null || { append_blocked "${release}" "${release_ns}" "${ref}" already-terminating; return; }
  file_safe=${ref//\//__}
  file_path="objects/${release_ns}__${release}__${file_safe}.json"
  jq . <<< "${object}" > "${AUDIT_DIR}/${file_path}"
  object_sha=$(sha256sum "${AUDIT_DIR}/${file_path}" | awk '{print $1}')
  phase=$(delete_phase "${type}")
  jq -cn --arg release "${release}" --arg releaseNamespace "${release_ns}" --arg ref "${ref}" --arg resource "${type}" \
    --arg source "${source}" --arg classification "${classification}" --arg phase "${phase}" --arg file "${file_path}" --arg fileSha256 "${object_sha}" \
    --argjson object "${object}" '
      {release:$release,releaseNamespace:$releaseNamespace,ref:$ref,resource:$resource,source:$source,
       classification:$classification,phase:$phase,exists:true,apiVersion:$object.apiVersion,kind:$object.kind,
       name:$object.metadata.name,namespace:($object.metadata.namespace // ""),uid:$object.metadata.uid,
       resourceVersion:$object.metadata.resourceVersion,ownerReferences:($object.metadata.ownerReferences // []),
       finalizers:($object.metadata.finalizers // []),objectFile:$file,objectSha256:$fileSha256}
    ' >> "${MANIFEST_RECORDS_JSONL}"
}

inventory_helm_secrets() {
  local release=$1 release_ns=$2 release_present=$3 records count row name file_path file_sha
  records=$(kubectl get secrets -n "${release_ns}" -l "owner=helm,name=${release}" --request-timeout=30s -o json) || {
    append_blocked "${release}" "${release_ns}" secret helm-record-list-failed; return;
  }
  count=$(jq '.items|length' <<< "${records}")
  if [[ "${release_present}" == true && "${count}" -eq 0 ]]; then append_blocked "${release}" "${release_ns}" secret missing-helm-release-record; fi
  if [[ "${release_present}" == false && "${count}" -gt 0 ]]; then append_blocked "${release}" "${release_ns}" secret helm-record-without-readable-release; fi
  while IFS= read -r row; do
    jq -e --arg release "${release}" '.type=="helm.sh/release.v1" and .metadata.labels.owner=="helm" and .metadata.labels.name==$release and .metadata.deletionTimestamp==null' <<< "${row}" >/dev/null || {
      append_blocked "${release}" "${release_ns}" "secret/$(jq -r '.metadata.name' <<< "${row}")" invalid-helm-release-record; continue;
    }
    name=$(jq -er '.metadata.name' <<< "${row}")
    file_path="helm-records/${release_ns}__${release}__${name}.json"
    jq . <<< "${row}" > "${AUDIT_DIR}/${file_path}"
    file_sha=$(sha256sum "${AUDIT_DIR}/${file_path}" | awk '{print $1}')
    jq -cn --arg release "${release}" --arg namespace "${release_ns}" --arg name "${name}" --arg file "${file_path}" --arg fileSha256 "${file_sha}" --argjson object "${row}" '
      {release:$release,namespace:$namespace,name:$name,uid:$object.metadata.uid,resourceVersion:$object.metadata.resourceVersion,
       type:$object.type,helmRevision:($object.metadata.labels.version // ""),objectFile:$file,objectSha256:$fileSha256}
    ' >> "${HELM_SECRETS_JSONL}"
  done < <(jq -c '.items[]' <<< "${records}")
}

for spec in "${RELEASE_SPECS[@]}"; do
  release=${spec%%:*}; release_ns=${spec#*:}
  manifest="${AUDIT_DIR}/manifests/${release_ns}__${release}.yaml"
  hooks="${AUDIT_DIR}/manifests/${release_ns}__${release}.hooks.yaml"
  refs="${TMP_DIR}/${release_ns}__${release}.refs.tsv"
  : > "${refs}"
  if ! release_list=$(helm list --all -n "${release_ns}" --filter "^${release}$" -o json); then
    append_blocked "${release}" "${release_ns}" - helm-list-failed
    release_list='[]'
  fi
  release_count=$(jq --arg release "${release}" '[.[]|select(.name==$release)]|length' <<< "${release_list}")
  if [[ "${release_count}" -eq 1 ]]; then
    release_present=true
    release_status=$(jq -er --arg release "${release}" '.[]|select(.name==$release)|.status' <<< "${release_list}")
    release_revision=$(jq -r --arg release "${release}" '.[]|select(.name==$release)|(.revision|tostring)' <<< "${release_list}")
    case "${release_status}" in pending-*|uninstalling) append_blocked "${release}" "${release_ns}" - "unsafe-helm-status-${release_status}" ;; esac
    helm get manifest "${release}" -n "${release_ns}" > "${manifest}" || append_blocked "${release}" "${release_ns}" - manifest-read-failed
    helm get hooks "${release}" -n "${release_ns}" > "${hooks}" || append_blocked "${release}" "${release_ns}" - hooks-read-failed
    for source_file in "manifest:${manifest}" "hook:${hooks}"; do
      source=${source_file%%:*}; file=${source_file#*:}
      if [[ -s "${file}" ]] && grep -Eq '^[[:space:]]*kind:' "${file}"; then
        ref_file="${TMP_DIR}/${release_ns}__${release}.${source}.refs"
        if kubectl apply --dry-run=client -f "${file}" -o name > "${ref_file}" 2>"${ref_file}.stderr"; then
          while IFS= read -r ref; do [[ -n "${ref}" ]] && printf '%s\t%s\n' "${source}" "${ref}" >> "${refs}"; done < "${ref_file}"
        else
          append_blocked "${release}" "${release_ns}" - "${source}-parse-failed"
        fi
      fi
    done
  elif [[ "${release_count}" -eq 0 ]]; then
    release_present=false; release_status=absent; release_revision=''
    printf '# release %s/%s is absent\n' "${release_ns}" "${release}" > "${manifest}"
    printf '# no hooks: release %s/%s is absent\n' "${release_ns}" "${release}" > "${hooks}"
  else
    append_blocked "${release}" "${release_ns}" - duplicate-exact-helm-release
    release_present=false; release_status=invalid; release_revision=''
    printf '# duplicate exact Helm release records were returned\n' > "${manifest}"
    printf '# hooks unavailable because release identity is ambiguous\n' > "${hooks}"
  fi
  manifest_sha=$(sha256sum "${manifest}" | awk '{print $1}')
  hooks_sha=$(sha256sum "${hooks}" | awk '{print $1}')
  jq -cn --arg name "${release}" --arg namespace "${release_ns}" --arg status "${release_status}" --arg revision "${release_revision}" \
    --arg manifestFile "manifests/$(basename "${manifest}")" --arg manifestSha256 "${manifest_sha}" --arg hooksFile "manifests/$(basename "${hooks}")" --arg hooksSha256 "${hooks_sha}" \
    '{name:$name,namespace:$namespace,status:$status,revision:$revision,manifestFile:$manifestFile,manifestSha256:$manifestSha256,hooksFile:$hooksFile,hooksSha256:$hooksSha256}' >> "${RELEASES_JSONL}"
  # Dedupe a resource that appears in both manifest and hooks without losing
  # deterministic source preference (manifest before hook).
  LC_ALL=C sort -t $'\t' -k2,2 -k1,1r "${refs}" | awk -F $'\t' '!seen[$2]++ {print $1 "\t" $2}' > "${refs}.unique"
  while IFS=$'\t' read -r source ref; do
    [[ -n "${ref}" ]] && inventory_manifest_ref "${ref}" "${source}" "${release}" "${release_ns}"
  done < "${refs}.unique"
  inventory_helm_secrets "${release}" "${release_ns}" "${release_present}"
done

skip_discovery_resource() {
  case "$1" in
    events|events.events.k8s.io|nodes.metrics.k8s.io|pods.metrics.k8s.io|componentstatuses|bindings|tokenreviews.authentication.k8s.io|subjectaccessreviews.authorization.k8s.io|selfsubjectaccessreviews.authorization.k8s.io|selfsubjectrulesreviews.authorization.k8s.io|localsubjectaccessreviews.authorization.k8s.io|evictions.policy)
      return 0 ;;
    *) return 1 ;;
  esac
}

scan_resource_scope() {
  local resource=$1 namespace=${2:-} classification rows row release_ann release_ns_ann managed instance actual_ns
  classification=$(classify_type "${resource}")
  rows="${TMP_DIR}/scan.$$.jsonl"
  local -a args=(kubectl get "${resource}" --request-timeout=30s -o json)
  if [[ "${namespace}" == '*' ]]; then
    args+=(--all-namespaces)
  elif [[ -n "${namespace}" ]]; then
    args+=(-n "${namespace}")
  fi
  if ! "${args[@]}" | jq -c --arg resource "${resource}" --arg classification "${classification}" '
      .items[] |
      {resource:$resource,classification:$classification,apiVersion:.apiVersion,kind:.kind,name:.metadata.name,
       namespace:(.metadata.namespace // ""),uid:.metadata.uid,resourceVersion:.metadata.resourceVersion,
       ownerReferences:(.metadata.ownerReferences // []),finalizers:(.metadata.finalizers // []),
       helmRelease:(.metadata.annotations["meta.helm.sh/release-name"] // ""),
       helmNamespace:(.metadata.annotations["meta.helm.sh/release-namespace"] // ""),
       managedBy:(.metadata.labels["app.kubernetes.io/managed-by"] // ""),
       instance:(.metadata.labels["app.kubernetes.io/instance"] // "")}
      | select((.ownerReferences|length)>0 or .helmRelease!="" or .managedBy=="Helm")
    ' > "${rows}"; then
    append_blocked discovery "${namespace:--}" "${resource}" list-failed
    return
  fi
  while IFS= read -r row; do
    printf '%s\n' "${row}" >> "${LIVE_METADATA_JSONL}"
    release_ann=$(jq -r '.helmRelease' <<< "${row}")
    release_ns_ann=$(jq -r '.helmNamespace' <<< "${row}")
    managed=$(jq -r '.managedBy' <<< "${row}")
    instance=$(jq -r '.instance' <<< "${row}")
    actual_ns=$(jq -r '.namespace' <<< "${row}")
    if [[ -n "${release_ann}" ]] && expected_pair "${release_ann}" "${release_ns_ann}"; then
      if [[ "${managed}" != Helm || ( -n "${actual_ns}" && "${actual_ns}" != "${release_ns_ann}" ) ]]; then
        append_blocked "${release_ann}" "${release_ns_ann}" "${resource}/$(jq -r '.name' <<< "${row}")" live-ownership-mismatch
      else
        printf '%s\n' "${row}" >> "${LIVE_HELM_JSONL}"
      fi
    elif [[ -n "${release_ann}" ]] && expected_release_name "${release_ann}"; then
      append_blocked "${release_ann}" "${release_ns_ann:--}" "${resource}/$(jq -r '.name' <<< "${row}")" release-namespace-conflict
    elif [[ "${managed}" == Helm && -n "${instance}" ]] && expected_release_name "${instance}"; then
      append_blocked "${instance}" "${actual_ns:--}" "${resource}/$(jq -r '.name' <<< "${row}")" live-ownership-incomplete
    fi
  done < "${rows}"
}

if kubectl api-resources --verbs=list --namespaced=true -o name --request-timeout=30s > "${TMP_DIR}/namespaced-resources"; then
  mapfile -t namespaced_resources < <(LC_ALL=C sort -u "${TMP_DIR}/namespaced-resources")
else
  append_blocked discovery - - namespaced-api-discovery-failed
  namespaced_resources=()
fi
for resource in "${namespaced_resources[@]}"; do
  # Scan all namespaces once. Namespaced owners cannot legally own across
  # namespaces, but cluster-scoped planned roots can have dependants anywhere.
  skip_discovery_resource "${resource}" || scan_resource_scope "${resource}" '*'
done
if kubectl api-resources --verbs=list --namespaced=false -o name --request-timeout=30s > "${TMP_DIR}/cluster-resources"; then
  mapfile -t cluster_resources < <(LC_ALL=C sort -u "${TMP_DIR}/cluster-resources")
else
  append_blocked discovery - - cluster-api-discovery-failed
  cluster_resources=()
fi
for resource in "${cluster_resources[@]}"; do
  skip_discovery_resource "${resource}" || scan_resource_scope "${resource}" ''
done

jq -s '.' "${MANIFEST_RECORDS_JSONL}" > "${AUDIT_DIR}/inventory/manifest-records.json"
jq -s '.' "${LIVE_HELM_JSONL}" > "${AUDIT_DIR}/inventory/live-helm.json"
jq -s '.' "${LIVE_METADATA_JSONL}" > "${AUDIT_DIR}/inventory/live-metadata.json"
jq -s '.' "${HELM_SECRETS_JSONL}" > "${AUDIT_DIR}/inventory/helm-secrets.json"
jq -s '.' "${RELEASES_JSONL}" > "${AUDIT_DIR}/inventory/releases.json"

# A live Helm-owned preserved object may be generated by a hook and therefore
# not appear in the current manifest. It is backed up and retained. A live-only
# deletable or unknown object blocks cleanup instead of broadening the plan.
python3 - "${AUDIT_DIR}/inventory/manifest-records.json" "${AUDIT_DIR}/inventory/live-helm.json" "${BLOCKED_LIST}" "${TMP_DIR}/live-preserve.tsv" <<'PY'
import json,sys
manifest_path,live_path,blocked_path,preserve_path=sys.argv[1:]
def load(path):
    with open(path,encoding="utf-8") as handle:
        return json.load(handle)
manifest=load(manifest_path)
live=load(live_path)
def key(x): return (x.get("apiVersion"),x.get("kind"),x.get("namespace", ""),x.get("name"))
known={key(x) for x in manifest if x.get("exists")}
seen={}
with open(blocked_path,"a",encoding="utf-8") as blocked, open(preserve_path,"w",encoding="utf-8") as out:
    for item in live:
        k=key(item)
        if k in seen and seen[k] != item.get("uid"):
            blocked.write(f"{item.get('helmRelease')}\t{item.get('helmNamespace')}\t{item.get('resource')}/{item.get('name')}\tduplicate-live-identity\n")
            continue
        seen[k]=item.get("uid")
        if k in known: continue
        classification=item.get("classification")
        if classification == "preserve":
            out.write("\t".join([item["resource"],item["name"],item.get("namespace", ""),item["helmRelease"],item["helmNamespace"],item["uid"],item["resourceVersion"]])+"\n")
        else:
            reason="unknown-live-helm-gvk" if classification=="unknown" else "live-helm-object-not-in-manifest-or-hooks"
            blocked.write(f"{item.get('helmRelease')}\t{item.get('helmNamespace')}\t{item.get('resource')}/{item.get('name')}\t{reason}\n")
PY

while IFS=$'\t' read -r resource name object_ns release release_ns expected_uid expected_rv; do
  [[ -n "${resource}" ]] || continue
  local_ref="${resource}/${name}"
  preserve_args=(kubectl get "${local_ref}" --request-timeout=15s -o json)
  [[ -z "${object_ns}" ]] || preserve_args+=(-n "${object_ns}")
  object=$("${preserve_args[@]}") || { append_blocked "${release}" "${release_ns}" "${local_ref}" live-preserve-disappeared; continue; }
  jq -e --arg uid "${expected_uid}" --arg rv "${expected_rv}" --arg release "${release}" --arg releaseNs "${release_ns}" '
    .metadata.uid==$uid and .metadata.resourceVersion==$rv and
    .metadata.annotations["meta.helm.sh/release-name"]==$release and
    .metadata.annotations["meta.helm.sh/release-namespace"]==$releaseNs and
    .metadata.labels["app.kubernetes.io/managed-by"]=="Helm"
  ' <<< "${object}" >/dev/null || { append_blocked "${release}" "${release_ns}" "${local_ref}" live-preserve-changed; continue; }
  file_safe=${local_ref//\//__}
  file_path="objects/${release_ns}__${release}__live-preserved__${file_safe}.json"
  jq . <<< "${object}" > "${AUDIT_DIR}/${file_path}"
  file_sha=$(sha256sum "${AUDIT_DIR}/${file_path}" | awk '{print $1}')
  jq -cn --arg release "${release}" --arg releaseNamespace "${release_ns}" --arg ref "${local_ref}" --arg resource "${resource}" \
    --arg file "${file_path}" --arg fileSha256 "${file_sha}" --argjson object "${object}" '
      {release:$release,releaseNamespace:$releaseNamespace,ref:$ref,resource:$resource,source:"live-helm-preserved",
       classification:"preserve",phase:"remaining",exists:true,apiVersion:$object.apiVersion,kind:$object.kind,
       name:$object.metadata.name,namespace:($object.metadata.namespace // ""),uid:$object.metadata.uid,
       resourceVersion:$object.metadata.resourceVersion,ownerReferences:($object.metadata.ownerReferences // []),
       finalizers:($object.metadata.finalizers // []),objectFile:$file,objectSha256:$fileSha256}
    ' >> "${MANIFEST_RECORDS_JSONL}"
done < "${TMP_DIR}/live-preserve.tsv"

jq -s '.' "${MANIFEST_RECORDS_JSONL}" > "${AUDIT_DIR}/inventory/manifest-records.json"
CREATED_AT=$(date +%FT%T%:z)
python3 - "${AUDIT_DIR}/inventory/manifest-records.json" "${AUDIT_DIR}/inventory/live-helm.json" \
  "${AUDIT_DIR}/inventory/live-metadata.json" "${AUDIT_DIR}/inventory/helm-secrets.json" \
  "${AUDIT_DIR}/inventory/releases.json" "${BLOCKED_LIST}" "${AUDIT_DIR}/plan.json" \
  "${PLAN_SCHEMA}" "${TOOL_VERSION}" "${CLUSTER_UID}" "${CREATED_AT}" <<'PY'
import json,sys
(records_path,live_path,metadata_path,secrets_path,releases_path,blocked_path,plan_path,
 schema,tool,cluster_uid,created_at)=sys.argv[1:]
def load(path):
    with open(path,encoding="utf-8") as handle:
        return json.load(handle)
records=load(records_path); live=load(live_path); metadata=load(metadata_path)
secrets=load(secrets_path); releases=load(releases_path)
def key(x): return (x.get("apiVersion"),x.get("kind"),x.get("namespace", ""),x.get("name"))
def append_block(release,namespace,ref,reason):
    with open(blocked_path,"a",encoding="utf-8") as f: f.write(f"{release}\t{namespace}\t{ref}\t{reason}\n")

existing=[x for x in records if x.get("exists")]
by_key={}
for item in existing:
    k=key(item)
    if k in by_key and by_key[k].get("uid") != item.get("uid"):
        append_block(item.get("release"),item.get("releaseNamespace"),item.get("ref"),"manifest-identity-collision")
    by_key[k]=item
live_by_key={}
for item in live:
    k=key(item)
    if k in live_by_key and live_by_key[k].get("uid") != item.get("uid"):
        append_block(item.get("helmRelease"),item.get("helmNamespace"),item.get("resource")+"/"+item.get("name"),"live-identity-collision")
    live_by_key[k]=item
for item in existing:
    live_item=live_by_key.get(key(item))
    if live_item is None or live_item.get("uid") != item.get("uid"):
        append_block(item.get("release"),item.get("releaseNamespace"),item.get("ref"),"manifest-live-helm-intersection-missing")

delete_roots=sorted((x for x in existing if x.get("classification")=="delete"), key=lambda x:(x.get("phase"),x.get("releaseNamespace"),x.get("resource"),x.get("name")))
preserved=sorted((x for x in existing if x.get("classification")=="preserve"), key=lambda x:(x.get("releaseNamespace"),x.get("resource"),x.get("name")))
absent=sorted((x for x in records if not x.get("exists")), key=lambda x:(x.get("releaseNamespace"),x.get("ref")))
uid_to_record={x.get("uid"):x for x in existing if x.get("uid")}
delete_uids={x["uid"] for x in delete_roots}

# A manifest deletion root controlled by an external/preserved object is not a
# safe top-level deletion candidate: that controller could recreate it.
for item in delete_roots:
    for owner in item.get("ownerReferences",[]):
        parent=uid_to_record.get(owner.get("uid"))
        if parent is None or parent.get("classification") != "delete" or parent.get("release") != item.get("release"):
            append_block(item.get("release"),item.get("releaseNamespace"),item.get("ref"),"external-or-preserved-owner-reference")
        else:
            # Explicit roots are deleted one at a time with immutable identity
            # checks. A nested root could disappear when its parent is deleted,
            # or mutate its parent during child deletion, making a partial plan
            # unavoidable. Treat it as unsupported rather than guessing order.
            append_block(item.get("release"),item.get("releaseNamespace"),item.get("ref"),"nested-manifest-delete-root")

meta_by_uid={x.get("uid"):x for x in metadata if x.get("uid")}
closure=set(delete_uids)
changed=True
while changed:
    changed=False
    for item in metadata:
        uid=item.get("uid")
        if not uid or uid in closure: continue
        if any(owner.get("uid") in closure for owner in item.get("ownerReferences",[])):
            closure.add(uid); changed=True
cascade=[]
for uid in sorted(closure-delete_uids):
    item=meta_by_uid.get(uid)
    if not item: continue
    ref=f"{item.get('resource')}/{item.get('name')}"
    if item.get("classification") == "preserve":
        append_block(item.get("helmRelease") or "ownerref",item.get("namespace") or "-",ref,"protected-resource-would-cascade")
    elif item.get("classification") == "unknown":
        append_block(item.get("helmRelease") or "ownerref",item.get("namespace") or "-",ref,"unknown-ownerref-descendant-gvk")
    external=[o for o in item.get("ownerReferences",[]) if o.get("uid") not in closure]
    if external:
        append_block(item.get("helmRelease") or "ownerref",item.get("namespace") or "-",ref,"ownerref-descendant-has-external-co-owner")
    cascade.append(item)

with open(blocked_path,encoding="utf-8") as f:
    blocked_count=sum(1 for line in f if line.strip())
owned_uids=sorted(closure)
namespaces=sorted({x.get("namespace") for x in delete_roots+cascade if x.get("namespace")})
plan={
 "schemaVersion":schema,"toolVersion":tool,"createdAt":created_at,"clusterUid":cluster_uid,
 "executable":blocked_count==0,"blockedCount":blocked_count,"releases":sorted(releases,key=lambda x:(x["namespace"],x["name"])),
 "deleteObjects":delete_roots,"preserveObjects":preserved,"absentObjects":absent,
 "ownerReferenceClosure":sorted(cascade,key=lambda x:(x.get("namespace", ""),x.get("resource", ""),x.get("name", ""))),
 "helmSecrets":sorted(secrets,key=lambda x:(x["namespace"],x["release"],x["name"])),
 "podIdentity":{"ownedUids":owned_uids,"namespaces":namespaces},
 "safety":{"namespaceDeletion":False,"crdDeletion":False,"persistentVolumeDeletion":False,
           "credentialSecretDeletion":False,"nodeStateDeletion":False,"helmSecretDeletionIsSnapshotBound":True}
}
with open(plan_path,"w",encoding="utf-8") as f: json.dump(plan,f,ensure_ascii=False,sort_keys=True,indent=2); f.write("\n")
PY

# Canonical human-readable TSVs use actual tab bytes (never the two characters
# backslash+t). The JSON plan remains the execution authority.
jq -r '.deleteObjects[] | [.release,.releaseNamespace,(.resource+"/"+.name),.uid,.resourceVersion,.phase] | @tsv' "${AUDIT_DIR}/plan.json" > "${DELETE_LIST}"
jq -r '.preserveObjects[] | [.release,.releaseNamespace,(.resource+"/"+.name),.uid,.resourceVersion,"preserve"] | @tsv' "${AUDIT_DIR}/plan.json" > "${PRESERVE_LIST}"
jq -r '.absentObjects[] | [.release,.releaseNamespace,.ref,"-","-",.reason] | @tsv' "${AUDIT_DIR}/plan.json" >> "${PRESERVE_LIST}"
LC_ALL=C sort -u -o "${DELETE_LIST}" "${DELETE_LIST}"
LC_ALL=C sort -u -o "${PRESERVE_LIST}" "${PRESERVE_LIST}"
LC_ALL=C sort -u -o "${BLOCKED_LIST}" "${BLOCKED_LIST}"

cat > "${AUDIT_DIR}/reinstall-checklist.txt" <<EOF
This directory is a sealed cleanup plan for kube-system UID ${CLUSTER_UID}.

Before execution:
  1. Review plan.json, delete.tsv, preserve.tsv, blocked.tsv and object backups.
  2. Confirm plan.json has executable=true and blockedCount=0.
  3. Run exactly:
       $0 --plan ${AUDIT_DIR} --confirm ${CLUSTER_UID}

After cleanup, before standalone install:
  1. Confirm every Node Agent DaemonSet and Pod, including renamed or
     Terminating copies, is absent. Cleanup deliberately does not release a
     Node Agent mode lock.
  2. If any Node carries primus-safe.node-agent/anchor-mode=integrated, fill in
     the exact shared state root used by the removed integrated Agent:
       NODE_AGENT_STATE_ROOT='<absolute shared Node Agent state root>'
     Then run, in this order:
       bash ${MODULE_DIR}/deploy/integrated/release-mode-lock.sh \
         --namespace ${NAMESPACE} --state-root "\${NODE_AGENT_STATE_ROOT}" --dry-run
       bash ${MODULE_DIR}/deploy/integrated/release-mode-lock.sh \
         --namespace ${NAMESPACE} --state-root "\${NODE_AGENT_STATE_ROOT}" --confirm ${CLUSTER_UID}
     Do not run the confirm command unless dry-run reports one valid integrated
     anchor and no pending-observation/WAL/outbox blocker. Never bypass a gate.
  3. Resolve any legacy Condition/taint/Fault report explicitly.
  4. Load and attest the immutable image on every selected Node.
  5. Run the configured standalone installer without mutation first:
       bash ${MODULE_DIR}/deploy/standalone/install.sh \
         --env ${MODULE_DIR}/deploy/standalone/node-agent.env --dry-run
     Only install after this succeeds. The cleanup command never auto-releases
     integrated or standalone fencing.

Before full Primus-SaFE reinstall:
  1. Reuse the original release names and namespaces.
  2. Verify retained data/Secret/PostgresCluster ownership.
  3. Run the integrated policy, resource-manager and mode-lock validation before
     Node Agent rollout. Consumer Gate is no longer part of the runtime path.
EOF

(cd "${AUDIT_DIR}" && find . -type f ! -name checksums.sha256 ! -name SEALED.json -print0 | LC_ALL=C sort -z | xargs -0 sha256sum > checksums.sha256)
PLAN_SHA=$(sha256sum "${AUDIT_DIR}/plan.json" | awk '{print $1}')
CHECKSUMS_SHA=$(sha256sum "${AUDIT_DIR}/checksums.sha256" | awk '{print $1}')
jq -n --arg schema "${PLAN_SCHEMA}" --arg planSha256 "${PLAN_SHA}" --arg checksumsSha256 "${CHECKSUMS_SHA}" --arg sealedAt "$(date +%FT%T%:z)" \
  '{schemaVersion:$schema,planSha256:$planSha256,checksumsSha256:$checksumsSha256,sealedAt:$sealedAt}' > "${AUDIT_DIR}/SEALED.json"
find "${AUDIT_DIR}" -type f -exec chmod 0400 {} +
find "${AUDIT_DIR}" -type d -exec chmod 0500 {} +

blocked_count=$(jq -r '.blockedCount' "${AUDIT_DIR}/plan.json")
delete_count=$(jq '.deleteObjects|length' "${AUDIT_DIR}/plan.json")
preserve_count=$(jq '.preserveObjects|length' "${AUDIT_DIR}/plan.json")
printf 'Cluster UID: %s\nSealed audit plan: %s\nDelete candidates: %s\nPreserved live objects: %s\nBlocked: %s\n' \
  "${CLUSTER_UID}" "${AUDIT_DIR}" "${delete_count}" "${preserve_count}" "${blocked_count}"
if (( blocked_count > 0 )); then
  printf 'Plan is non-executable. Review blocked.tsv; no deletion occurred.\n' >&2
  exit 1
fi
printf 'Read-only inventory complete. Review the sealed plan, then execute only with:\n  %s --plan %q --confirm %s\n' "$0" "${AUDIT_DIR}" "${CLUSTER_UID}"
