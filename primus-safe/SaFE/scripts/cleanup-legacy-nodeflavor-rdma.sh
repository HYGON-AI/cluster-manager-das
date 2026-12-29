#!/usr/bin/env bash
set -Eeuo pipefail

usage() {
  cat <<'EOF'
Inventory (read-only):
  bash cleanup-legacy-nodeflavor-rdma.sh --plan-out /absolute/path/plan.json

Apply the sealed plan:
  bash cleanup-legacy-nodeflavor-rdma.sh --plan /absolute/path/plan.json \
    --confirm-cluster-uid <kube-system-uid> --confirm-plan-sha256 <sha256>

Only rdma/* entries under NodeFlavor.spec.extendedResources are removed. CPU,
GPU, memory, disks and every nonmatching extended resource are untouched.
EOF
}

plan_out=""
plan=""
confirm_cluster_uid=""
confirm_plan_sha256=""
while (($#)); do
  case "$1" in
    --plan-out) plan_out="${2:?missing --plan-out value}"; shift 2 ;;
    --plan) plan="${2:?missing --plan value}"; shift 2 ;;
    --confirm-cluster-uid) confirm_cluster_uid="${2:?missing cluster UID}"; shift 2 ;;
    --confirm-plan-sha256) confirm_plan_sha256="${2:?missing plan SHA256}"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown argument: $1" >&2; usage >&2; exit 2 ;;
  esac
done

for command in kubectl jq sha256sum; do
  command -v "$command" >/dev/null || { echo "missing command: $command" >&2; exit 1; }
done

cluster_uid="$(kubectl get namespace kube-system -o jsonpath='{.metadata.uid}')"
[[ -n "$cluster_uid" ]] || { echo "failed to resolve cluster UID" >&2; exit 1; }

if [[ -n "$plan_out" ]]; then
  [[ -z "$plan" && "$plan_out" = /* ]] || { echo "--plan-out must be an absolute path and cannot be combined with --plan" >&2; exit 2; }
  parent="$(dirname -- "$plan_out")"
  [[ -d "$parent" && ! -L "$parent" ]] || { echo "plan parent must be an existing non-symlink directory" >&2; exit 1; }
  snapshot="$(mktemp)"
  trap 'rm -f -- "$snapshot"' EXIT
  kubectl get nodeflavors.hygon.com -o json >"$snapshot"
  jq -e --arg clusterUID "$cluster_uid" '
    {
      schemaVersion:"primus-safe.nodeflavor-rdma-cleanup/v1",
      clusterUID:$clusterUID,
      generatedAt:(now|todateiso8601),
      prefix:"rdma/",
      nodeFlavors:[
        .items[]
        | ([.spec.extendedResources // {} | to_entries[] | select(.key|startswith("rdma/"))]
           | sort_by(.key)) as $resources
        | select($resources|length>0)
        | {name:.metadata.name,uid:.metadata.uid,resourceVersion:.metadata.resourceVersion,resources:$resources}
      ] | sort_by(.name)
    }
  ' "$snapshot" >"$plan_out"
  chmod 0640 "$plan_out"
  plan_sha="$(sha256sum "$plan_out" | awk '{print $1}')"
  echo "Plan written: $plan_out"
  echo "Cluster UID: $cluster_uid"
  echo "Plan SHA256: $plan_sha"
  jq '.nodeFlavors' "$plan_out"
  echo "No Kubernetes resource was changed."
  exit 0
fi

[[ -n "$plan" ]] || { echo "--plan is required" >&2; exit 2; }
[[ "$plan" == /* ]] || { echo "--plan must be an absolute path" >&2; exit 2; }
[[ -f "$plan" ]] || { echo "--plan must name a regular file" >&2; exit 2; }
[[ ! -L "$plan" ]] || { echo "--plan must not be a symbolic link" >&2; exit 2; }
[[ "$confirm_cluster_uid" == "$cluster_uid" ]] || { echo "cluster UID confirmation does not match" >&2; exit 1; }
actual_plan_sha="$(sha256sum "$plan" | awk '{print $1}')"
[[ "$confirm_plan_sha256" == "$actual_plan_sha" ]] || { echo "plan SHA256 confirmation does not match" >&2; exit 1; }
jq -e --arg clusterUID "$cluster_uid" '
  .schemaVersion=="primus-safe.nodeflavor-rdma-cleanup/v1"
  and .clusterUID==$clusterUID
  and .prefix=="rdma/"
  and (.nodeFlavors|type=="array")
' "$plan" >/dev/null || { echo "invalid cleanup plan" >&2; exit 1; }

count="$(jq '.nodeFlavors|length' "$plan")"
for ((index=0; index<count; index++)); do
  entry="$(jq -c ".nodeFlavors[$index]" "$plan")"
  name="$(jq -er '.name' <<<"$entry")"
  uid="$(jq -er '.uid' <<<"$entry")"
  resource_version="$(jq -er '.resourceVersion' <<<"$entry")"
  live="$(kubectl get nodeflavors.hygon.com "$name" -o json)"
  jq -e --arg uid "$uid" --arg rv "$resource_version" --argjson resources "$(jq -c '.resources' <<<"$entry")" '
    .metadata.uid==$uid
    and .metadata.resourceVersion==$rv
    and ([.spec.extendedResources // {} | to_entries[] | select(.key|startswith("rdma/"))] | sort_by(.key))==$resources
  ' <<<"$live" >/dev/null || { echo "NodeFlavor $name changed after plan creation; refusing cleanup" >&2; exit 1; }

  annotations_exist="$(jq -r '.metadata.annotations != null' <<<"$live")"
  patch_json="$(jq -nc --arg uid "$uid" --arg rv "$resource_version" --argjson annotationsExist "$annotations_exist" --argjson resources "$(jq -c '.resources' <<<"$entry")" '
    def pointer: gsub("~";"~0") | gsub("/";"~1");
    [
      {op:"test",path:"/metadata/uid",value:$uid},
      {op:"test",path:"/metadata/resourceVersion",value:$rv}
    ] + (if $annotationsExist then
      [{op:"add",path:"/metadata/annotations/primus-safe.hygon.com~1cleanup-legacy-rdma",value:"true"}]
    else
      [{op:"add",path:"/metadata/annotations",value:{"primus-safe.hygon.com/cleanup-legacy-rdma":"true"}}]
    end) + ($resources | map(
      {op:"test",path:("/spec/extendedResources/"+(.key|pointer)),value:.value},
      {op:"remove",path:("/spec/extendedResources/"+(.key|pointer))}
    ))
  ')"
  kubectl patch nodeflavors.hygon.com "$name" --type=json -p "$patch_json" >/dev/null
  echo "Cleaned legacy RDMA entries from NodeFlavor: $name"
done

echo "Cleanup complete: $count NodeFlavor object(s). The sealed plan remains the backup/audit record."
