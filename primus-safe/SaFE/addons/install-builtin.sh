#!/usr/bin/env bash
# Bundled, fixed-command installer. No credentials are generated or rotated.
set -Eeuo pipefail
umask 077
# kubectl v1.31 can lose its implicit in-cluster fallback when a request
# timeout override is set. Give kubectl, Helm and all child installers the
# same explicit configuration. Keep the projected token as a tokenFile so
# rotation works; never copy credentials to the shared runtime/journal.
if [[ -z "${KUBECONFIG:-}" ]]; then
  SA_DIR=/var/run/secrets/kubernetes.io/serviceaccount
  [[ -r "$SA_DIR/token" && -r "$SA_DIR/ca.crt" ]] || {
    echo 'in-cluster ServiceAccount credentials are unavailable' >&2; exit 1;
  }
  KUBECONFIG=$(mktemp /tmp/primus-addon-kubeconfig.XXXXXXXX)
  export KUBECONFIG
  trap 'rm -f -- "$KUBECONFIG"' EXIT
  python3 - "$KUBECONFIG" "$SA_DIR" <<'PYCONFIG'
import json,sys
path,sa=sys.argv[1:]
config={'apiVersion':'v1','kind':'Config',
 'clusters':[{'name':'incluster','cluster':{'server':'https://kubernetes.default.svc','certificate-authority':sa+'/ca.crt'}}],
 'users':[{'name':'serviceaccount','user':{'tokenFile':sa+'/token'}}],
 'contexts':[{'name':'incluster','context':{'cluster':'incluster','user':'serviceaccount'}}],
 'current-context':'incluster'}
with open(path,'w') as output:json.dump(config,output)
PYCONFIG
fi
COMPONENT=${1:?component required}
case "$COMPONENT" in
  node-agent|training-analysis) NS=primus-safe ;;
  training-notification) NS=training-notification-system ;;
  *) echo 'unsupported component' >&2; exit 2 ;;
esac
ROOT=/opt/primus-safe/addons
CHART="$ROOT/charts/$COMPONENT"
# A concurrent installer may have completed after the controller's check.
EXISTING_RELEASE=false
if helm status "$COMPONENT" -n "$NS" -o json >/tmp/existing-release.json 2>/tmp/helm-status.err; then
  # helm status intentionally omits Chart metadata; use the metadata API.
  helm get metadata "$COMPONENT" -n "$NS" -o json >/tmp/existing-release-metadata.json
  jq -e --arg component "$COMPONENT" --arg namespace "$NS" \
    '.chart==$component and .name==$component and .namespace==$namespace and .status=="deployed"' \
    /tmp/existing-release-metadata.json >/dev/null || {
    echo 'existing release has a different Chart or is not deployed; retained unchanged' >&2; exit 1;
  }
  echo 'Existing release retained; no Helm install, upgrade, Secret or values changes.'
  if [[ "$COMPONENT" == node-agent ]]; then EXISTING_RELEASE=true; else exit 0; fi
else
  # Only a genuine absence may install.
  grep -qi 'release: not found' /tmp/helm-status.err || { cat /tmp/helm-status.err >&2; exit 1; }
fi
if [[ "$COMPONENT" == node-agent ]]; then
  # Load user data as argv, never interpolate it into shell commands.
  mapfile -d '' -t OPTIONS < <(python3 - <<'PY'
import yaml,sys
v=yaml.safe_load(open('/input/values.yaml')) or {}
a=v.get('installer') or {}; n=v.get('node_agent') or {}
interval=n.get('nhc_interval_minutes',20)
if type(interval) is not int or not 1 <= interval <= 153722867:
 raise ValueError('node_agent.nhc_interval_minutes must be a positive integer within the scheduling range')
values=[a.get('selector','hygon.com/hcu=true'),a.get('runtimeRoot',''),n.get('image_reference',''),n.get('image_mode','offline'),n.get('image_pull_policy','IfNotPresent'),n.get('rdma_name','rdma/hca_shared_devices_0'),n.get('image_pull_secret','')]
for value in values:
 if not isinstance(value,str) or '\0' in value:raise ValueError('installer options must be strings without NUL')
 sys.stdout.buffer.write(value.encode()+b'\0')
PY
)
  [[ ${#OPTIONS[@]} == 7 ]] || { echo 'invalid node-agent options' >&2; exit 1; }
  SELECTOR=${OPTIONS[0]}; RUNTIME=${OPTIONS[1]}; IMAGE=${OPTIONS[2]}
  [[ "$RUNTIME" == /public/*/node-agent || "$RUNTIME" == /mnt/*/node-agent || "$RUNTIME" == /srv/*/node-agent ]] || exit 1
  mkdir -p "$RUNTIME/state" "$RUNTIME/journal"
  RECEIPT="$RUNTIME/journal/addon-rm-canary-$(date +%s)-$RANDOM.json"
  CLUSTER_UID=$(kubectl get namespace kube-system -o jsonpath='{.metadata.uid}')
  AGENT="$ROOT/node-agent"
  bash "$AGENT/deploy/integrated/prove-resource-manager.sh" \
    --namespace primus-safe --selector "$SELECTOR" \
    --output "$RECEIPT" --confirm "$CLUSTER_UID"
  RECEIPT_SHA="sha256:$(sha256sum "$RECEIPT" | awk '{print $1}')"
  AGENT_COMMAND=node-agent-only
  [[ "$EXISTING_RELEASE" == false ]] || AGENT_COMMAND=verify-existing
  bash "$AGENT/deploy/integrated/install.sh" "$AGENT_COMMAND" \
    --namespace primus-safe --selector "$SELECTOR" \
    --node-agent-release node-agent \
    --chart "$CHART" --values /input/values.yaml \
    --state-root "$RUNTIME/state" --journal-dir "$RUNTIME/journal" \
    --image "$IMAGE" --image-mode "${OPTIONS[3]}" \
    --image-pull-policy "${OPTIONS[4]}" --rdma-name "${OPTIONS[5]}" \
    --image-pull-secret "${OPTIONS[6]}" \
    --canary-receipt "$RECEIPT" --canary-receipt-digest "$RECEIPT_SHA"
else
  if [[ "$COMPONENT" == training-analysis ]]; then
    kubectl -n primus-robust rollout status deployment/robust-analyzer --timeout=5m
    for f in "$CHART"/crds/*.yaml; do
      name=$(python3 -c 'import yaml,sys;print(yaml.safe_load(open(sys.argv[1]))["metadata"]["name"])' "$f")
      # Helm owns first creation of CRDs; do not force-replace existing schemas.
      if ! kubectl get crd "$name" >/dev/null 2>&1; then
        kubectl create -f "$f"
      fi
      kubectl wait "crd/$name" --for=condition=Established --timeout=2m
    done
  else
    kubectl get crd traininganalysisevents.analysis.primus-safe.io >/dev/null
    kubectl wait crd/traininganalysisevents.analysis.primus-safe.io --for=condition=Established --timeout=2m
  fi
  # Namespace is provisioned by Helm, not owned by the notification Chart.
  # Keep failed releases for diagnosis; never auto-uninstall CRs or data.
  helm install "$COMPONENT" "$CHART" -n "$NS" --create-namespace \
    -f /input/values.yaml --set createNamespace=false --wait --timeout 20m
  if [[ "$COMPONENT" == training-notification ]]; then
    kubectl wait crd/trainingnotificationsubscriptions.notifications.primus-safe.io \
      --for=condition=Established --timeout=2m
  fi
  kubectl -n "$NS" rollout status "deployment/$COMPONENT" --timeout=5m
fi
printf 'Platform component ready: %s\n' "$COMPONENT"
