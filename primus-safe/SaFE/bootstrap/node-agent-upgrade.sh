#!/usr/bin/env bash
# Shared by the local upgrade and the per-cluster CD upgrade.
NODE_AGENT_SOURCE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../node-agent" && pwd -P)
NODE_AGENT_INTEGRATED="$NODE_AGENT_SOURCE/deploy/integrated/install.sh"

build_node_agent_wrapper_args() {
  local values_file=$1 options_file=$2
  local cd_tags='' cd_image=''
  if [[ "${PRIMUS_SAFE_CD_NODE_AGENT_OVERRIDE:-0}" == 1 ]]; then
    cd_tags=${PRIMUS_SAFE_CD_NODE_AGENT_TAGS-}
    cd_image=${PRIMUS_SAFE_CD_NODE_AGENT_IMAGE-}
  fi
  helm get values node-agent -n "$NAMESPACE" --all -o json > "$values_file"
  python3 - "$values_file" "$cd_tags" "$cd_image" \
    "${node_agent_rdma_name-}" "${node_agent_node_selector-}" "${node_agent_image_reference-}" \
    "${node_agent_image_mode-}" "${node_agent_image_pull_policy-}" "${node_agent_image_pull_secret-}" \
    "${node_agent_state_root-}" "${node_agent_journal_dir-}" > "$options_file" <<'PYOPTIONS'
import json
import re
import sys

path, tags, image, *overrides = sys.argv[1:]
with open(path, encoding='utf-8') as source:
    values = json.load(source)
agent = values['node_agent']
keys = ('rdma_name', 'selector', 'image_reference', 'image_mode',
        'image_pull_policy', 'image_pull_secret', 'state_root', 'journal_root')
settings = {key: agent.get(key, '') for key in keys}
selector = agent.get('node_selector', {})
if len(selector) == 1:
    key, value = next(iter(selector.items()))
    if isinstance(value, bool):
        value = str(value).lower()
    settings['selector'] = f'{key}={value}'
for key, value in zip(keys, overrides):
    if value:
        settings[key] = value
for tag in filter(None, tags.split(';')):
    key, sep, value = tag.partition('=')
    if key == 'node_selector':
        key = 'selector'
    if not sep or key not in (*keys, 'image', 'image_registry'):
        raise SystemExit(f'Unsupported node-agent override: {key}')
    settings[key] = value
if image:
    prefix, sep, _ = settings['image_reference'].rpartition('/')
    settings['image_reference'] = f'{prefix}/{image}' if sep and '/' not in image else image
elif settings.get('image'):
    registry = settings.get('image_registry', agent.get('image_registry', '')).rstrip('/')
    name = settings['image']
    if registry:
        settings['image_reference'] = f'{registry}/{name if "/" in name else "primussafe/"+name}'
    else:
        settings['image_reference'] = name

if not re.fullmatch(r'[^=\s]+=[^=\s]+', settings['selector']):
    raise SystemExit('node-agent selector must be one KEY=VALUE pair')
if not all(settings[key] for key in ('rdma_name', 'state_root', 'journal_root', 'image_reference')):
    raise SystemExit('node-agent image, RDMA resource, state root and journal root are required')
mode = settings['image_mode']
policy = settings['image_pull_policy']
if mode == 'registry' and policy not in ('IfNotPresent', 'Always'):
    raise SystemExit('registry node-agent image pull policy must be IfNotPresent or Always')
if mode == 'offline' and policy not in ('IfNotPresent', 'Never'):
    raise SystemExit('offline node-agent image pull policy must be IfNotPresent or Never')
if mode not in ('offline', 'registry'):
    raise SystemExit('node-agent image mode must be offline or registry')
for key in keys:
    value = settings[key]
    if not isinstance(value, str) or '\0' in value:
        raise SystemExit(f'invalid node-agent setting: {key}')
    sys.stdout.buffer.write(value.encode() + b'\0')
PYOPTIONS
  local -a options
  mapfile -d '' -t options < "$options_file"
  [[ ${#options[@]} == 8 ]] || { echo 'Invalid node-agent upgrade settings' >&2; return 1; }
  NODE_AGENT_SELECTOR=${options[1]}
  NODE_AGENT_JOURNAL=${options[7]}
  NODE_AGENT_WRAPPER_ARGS=(
    --namespace "$NAMESPACE" --selector "$NODE_AGENT_SELECTOR"
    --chart "$NODE_AGENT_SOURCE/charts/node-agent" --values "$values_file"
    --rdma-name "${options[0]}" --image "${options[2]}"
    --image-mode "${options[3]}" --image-pull-policy "${options[4]}"
    --image-pull-secret "${options[5]}" --state-root "${options[6]}"
    --journal-dir "$NODE_AGENT_JOURNAL"
  )
}

node_agent_prepare_policy() {
  bash "$NODE_AGENT_INTEGRATED" prepare-policy "${NODE_AGENT_WRAPPER_ARGS[@]}" \
    --parent-chart "$1" --parent-values "$2"
}

node_agent_rollout_integrated() {
  local uid receipt digest
  uid=$(kubectl get namespace kube-system -o jsonpath='{.metadata.uid}')
  receipt=$(mktemp "$NODE_AGENT_JOURNAL/cd-rm-canary.XXXXXXXX.json")
  # The canary creates its own receipt and refuses to overwrite an existing one.
  rm -f -- "$receipt"
  bash "$NODE_AGENT_SOURCE/deploy/integrated/prove-resource-manager.sh" \
    --namespace "$NAMESPACE" --selector "$NODE_AGENT_SELECTOR" --output "$receipt" --confirm "$uid"
  digest="sha256:$(sha256sum "$receipt" | awk '{print $1}')"
  bash "$NODE_AGENT_INTEGRATED" install "${NODE_AGENT_WRAPPER_ARGS[@]}" \
    --canary-receipt "$receipt" --canary-receipt-digest "$digest"
}
