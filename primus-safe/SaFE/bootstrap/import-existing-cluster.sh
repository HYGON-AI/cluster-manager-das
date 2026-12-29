#!/usr/bin/env bash

set -euo pipefail

api_base="${SAFE_API_BASE:-}"
cluster_id=""
kubeconfig_path=""
username="${SAFE_USERNAME:-root}"
node_flavor=""
node_template="existing-cluster-noop"
apply=false
allow_cluster_mutation=false
manage_addons=false

usage() {
  cat <<'EOF'
Usage: import-existing-cluster.sh --cluster-id ID --kubeconfig FILE [options]

Options:
  --api-base URL       SaFE API base (otherwise discover the API NodePort)
  --username NAME      SaFE username (default: root)
  --node-flavor NAME   SaFE NodeFlavor assigned to discovered nodes
  --node-template NAME SaFE NodeTemplate (default: existing-cluster-noop)
  --allow-cluster-mutation
                        Allow Workspace/Workload and target-cluster writes
  --manage-addons       Allow SaFE Addon reconciliation (also enables mutation)
  --apply              Create the Imported Cluster after validation

The password is read from SAFE_PASSWORD or from a hidden prompt. Without
--apply the command performs a read-only validation only.
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --api-base) api_base="$2"; shift 2 ;;
    --cluster-id) cluster_id="$2"; shift 2 ;;
    --kubeconfig) kubeconfig_path="$2"; shift 2 ;;
    --username) username="$2"; shift 2 ;;
    --node-flavor) node_flavor="$2"; shift 2 ;;
    --node-template) node_template="$2"; shift 2 ;;
    --allow-cluster-mutation) allow_cluster_mutation=true; shift ;;
    --manage-addons)
      manage_addons=true
      allow_cluster_mutation=true
      shift
      ;;
    --apply) apply=true; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "Unknown argument: $1" >&2; usage; exit 1 ;;
  esac
done

[[ -n "$cluster_id" ]] || { echo "--cluster-id is required" >&2; exit 1; }
[[ -f "$kubeconfig_path" ]] || { echo "kubeconfig not found: $kubeconfig_path" >&2; exit 1; }
command -v curl >/dev/null || { echo "curl is required" >&2; exit 1; }
command -v jq >/dev/null || { echo "jq is required" >&2; exit 1; }

if [[ -z "$api_base" ]] && command -v kubectl >/dev/null; then
  api_node_port="$(kubectl -n primus-safe get service primus-safe-apiserver \
    -o jsonpath='{.spec.ports[0].nodePort}' 2>/dev/null || true)"
  api_node_ip="$(kubectl get nodes -o json 2>/dev/null | jq -r \
    '.items[0].status.addresses[] | select(.type == "InternalIP") | .address' | head -n1)"
  if [[ -n "$api_node_port" && -n "$api_node_ip" ]]; then
    api_base="http://${api_node_ip}:${api_node_port}/api/v1"
  fi
fi
[[ -n "$api_base" ]] || {
  echo "Unable to discover the SaFE API. Set SAFE_API_BASE or pass --api-base." >&2
  exit 1
}
echo "Using SaFE API: ${api_base}"

password="${SAFE_PASSWORD:-}"
if [[ -z "$password" ]]; then
  read -rsp "SaFE password for ${username}: " password
  echo
fi

cookie_jar="$(mktemp)"
trap 'rm -f "$cookie_jar"' EXIT

login_payload="$(jq -n --arg name "$username" --arg password "$password" \
  '{type:"default",name:$name,password:$password}')"
curl --fail-with-body -sS -c "$cookie_jar" -H 'Content-Type: application/json' \
  -d "$login_payload" "${api_base}/login" >/dev/null

connection_payload="$(jq -n --rawfile kubeconfig "$kubeconfig_path" '{kubeconfig:$kubeconfig}')"
echo "Validating Kubernetes connection (read-only)..."
validation="$(curl --fail-with-body -sS -b "$cookie_jar" -H 'Content-Type: application/json' \
  -d "$connection_payload" "${api_base}/clusters/import/validate")"
echo "$validation" | jq '{endpoint,currentContext,kubernetesVersion,nodes}'

if [[ "$apply" != true ]]; then
  echo "Validation completed. Re-run with --apply to create the Imported Cluster."
  exit 0
fi

[[ -n "$node_flavor" ]] || { echo "--node-flavor is required with --apply" >&2; exit 1; }

import_payload="$(jq -n --rawfile kubeconfig "$kubeconfig_path" --arg name "$cluster_id" \
  --arg nodeFlavor "$node_flavor" --arg nodeTemplate "$node_template" \
  --argjson manageAddons "$manage_addons" \
  --argjson allowClusterResourceMutation "$allow_cluster_mutation" '{
  name:$name,
  kubeconfig:$kubeconfig,
  isProtected:true,
  autoDiscoverNodes:true,
  labelNodes:true,
  manageAddons:$manageAddons,
  allowClusterResourceMutation:$allowClusterResourceMutation,
  nodeFlavor:$nodeFlavor,
  nodeTemplate:$nodeTemplate
}')"
echo "Creating Imported Cluster ${cluster_id}..."
curl --fail-with-body -sS -b "$cookie_jar" -H 'Content-Type: application/json' \
  -d "$import_payload" "${api_base}/clusters/import" | jq .
echo "Imported Cluster submitted. Resource Manager will validate the Secret and set phase Ready."
