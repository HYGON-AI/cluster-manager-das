BASE=/path/to/images/primus-node-agent-26c5681e54d0
ATTEST=/path/to/images/node-agent-attestations
LOADER=/path/to/code/primus-safe/SaFE/node-agent/deploy/standalone/load-image.sh
CLUSTER_UID=$(kubectl get ns kube-system -o jsonpath='{.metadata.uid}')

for NODE in m09r2n09 m09r2n10 m09r2n11; do
  CRI=$(kubectl get node "$NODE" -o jsonpath='{.status.nodeInfo.containerRuntimeVersion}')
  ssh "$NODE" bash "$LOADER" \
    --tar "$BASE.tar" \
    --inventory "$BASE.inventory.json" \
    --attestation-dir "$ATTEST" \
    --cluster-uid "$CLUSTER_UID" \
    --node-name "$NODE" \
    --container-runtime-version "$CRI" \
    --runtime auto
done
