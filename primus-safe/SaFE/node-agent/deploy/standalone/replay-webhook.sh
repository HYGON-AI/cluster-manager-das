#!/usr/bin/env bash

set -Eeuo pipefail
umask 0027
readonly HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
# shellcheck source=lib/common.sh
source "${HERE}/lib/common.sh"

ENV_FILE="${HERE}/node-agent.env"
CONFIRM_UID=''
FILTER_NODE=''
DRY_RUN=false
while (($#)); do
  case "$1" in
    --env) [[ $# -ge 2 ]] || die '--env requires a path'; ENV_FILE=$2; shift 2 ;;
    --node) [[ $# -ge 2 ]] || die '--node requires a name'; FILTER_NODE=$2; shift 2 ;;
    --confirm) [[ $# -ge 2 ]] || die '--confirm 后必须填写 kube-system UID'; CONFIRM_UID=$2; shift 2 ;;
    --dry-run) DRY_RUN=true; shift ;;
    -h|--help) printf 'Usage: %s [--env PATH] [--node NAME] [--dry-run] [--confirm KUBE_SYSTEM_UID]\n' "$0"; exit 0 ;;
    *) die "unknown argument: $1" ;;
  esac
done
require_commands kubectl jq python3 sha256sum
load_env_file "${ENV_FILE}" node
uid=$(cluster_uid)
[[ -d "${HOST_STATE_ROOT}" ]] || die "shared state root not found: ${HOST_STATE_ROOT}"

# Offline file surgery requires a single writer: the DaemonSet must be absent.
ds=$(kubectl get daemonsets.apps -A -o json | jq --arg name "${RESOURCE_NAME}" '[.items[]|select(.metadata.name==$name)]|length')
(( ds == 0 )) || die 'uninstall/stop the Node Agent DaemonSet before replaying dead-letter files'
pods=$(kubectl get pods -A -o json | jq --arg sa "${RESOURCE_NAME}" '[.items[]|select(.spec.serviceAccountName==$sa)]|length')
(( pods == 0 )) || die 'Node Agent Pods still exist, including possibly Terminating Pods'

selected='[]'
while IFS= read -r node_dir; do
  node=$(basename -- "${node_dir}")
  [[ -z "${FILTER_NODE}" || "${node}" == "${FILTER_NODE}" ]] || continue
  count=0
  for suffix in .5 .4 .3 .2 .1 ''; do
    file="${node_dir}/webhook-dead-letter.jsonl${suffix}"
    [[ -f "${file}" ]] && count=$((count + $(wc -l < "${file}")))
  done
  (( count == 0 )) || selected=$(jq -cn --argjson a "${selected}" --arg node "${node}" --arg dir "${node_dir}" --argjson count "${count}" '$a+[{node:$node,dir:$dir,events:$count}]')
done < <(find "${HOST_STATE_ROOT}" -mindepth 1 -maxdepth 1 -type d | sort)
printf 'Dead-letter replay targets (eventId/order preserved):\n%s\n' "$(jq . <<< "${selected}")"

if [[ "${DRY_RUN}" == true || -z "${CONFIRM_UID}" ]]; then
  log "预览完成，尚未重放告警。请在原命令中去掉 --dry-run，并追加：--confirm ${uid}；完成后使用相同 standalone mode/token 重新安装以继续发送。"
  exit 0
fi
assert_cluster_uid "${CONFIRM_UID}"

backup="${HERE}/.backups/webhook-replay-$(date +%Y%m%dT%H%M%S%z)-${uid}"
mkdir -p "${backup}"
chmod 0750 "${backup}"
while IFS= read -r item; do
  node=$(jq -r '.node' <<< "${item}"); dir=$(jq -r '.dir' <<< "${item}")
  mkdir -p "${backup}/${node}"
  for f in "${dir}"/webhook-dead-letter.jsonl* "${dir}/webhook-outbox.jsonl"; do [[ -f "${f}" ]] && cp -- "${f}" "${backup}/${node}/"; done
  python3 - "${dir}" <<'PY'
import json,os,stat,sys,tempfile
d=sys.argv[1]
dead=[os.path.join(d,"webhook-dead-letter.jsonl"+s) for s in (".5",".4",".3",".2",".1","")]
out=os.path.join(d,"webhook-outbox.jsonl")
records=[]; seen=set()
for path in dead+([out] if os.path.isfile(out) else []):
    if not os.path.isfile(path): continue
    with open(path,encoding="utf-8") as f:
        for line in f:
            if not line.strip(): continue
            obj=json.loads(line)
            event=obj.get("eventId") or (obj.get("event") or {}).get("eventId")
            if not event: raise SystemExit("record missing eventId: "+path)
            if event in seen: continue
            seen.add(event); records.append(json.dumps(obj,separators=(",",":"))+"\n")
mode=stat.S_IMODE(os.stat(out).st_mode) if os.path.isfile(out) else 0o640
fd,tmp=tempfile.mkstemp(prefix=".outbox-replay-",dir=d)
try:
    os.fchmod(fd,mode)
    with os.fdopen(fd,"w",encoding="utf-8") as f:
        f.writelines(records); f.flush(); os.fsync(f.fileno())
    os.replace(tmp,out)
    for path in dead:
        if os.path.isfile(path): os.unlink(path)
    q=os.open(d,os.O_RDONLY); os.fsync(q); os.close(q)
finally:
    if os.path.exists(tmp): os.unlink(tmp)
PY
done < <(jq -c '.[]' <<< "${selected}")
(cd "${backup}" && find . -type f -print0 | sort -z | xargs -0 sha256sum > SHA256SUMS)
log "replay staged in durable outboxes; original files backed up at ${backup}. Reinstall the same mode/token/revision to send."
