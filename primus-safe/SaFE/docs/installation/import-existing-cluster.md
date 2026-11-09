# Import an existing Kubernetes cluster

Imported mode connects SaFE to a Kubernetes cluster whose control plane
already exists. It is separate from the default `Provisioned` mode:

- `Provisioned`: SaFE owns the control-plane lifecycle and can run Kubespray.
- `Imported`: SaFE reads kubeconfig from a management-cluster Secret and never
  runs Kubespray, resets a machine, or deletes a real Kubernetes Node.

## API workflow

Both Safe Web and `bootstrap/import-existing-cluster.sh` use the same API:

1. `POST /api/v1/clusters/import/validate` parses kubeconfig, checks the
   Kubernetes server version, and lists Nodes. It does not create resources.
2. `POST /api/v1/clusters/import` stores uploaded kubeconfig in a Secret and
   creates a `Cluster` with `spec.managementMode: Imported`.
3. Resource Manager reads the Secret, establishes the target client, marks the
   Cluster Ready, discovers Kubernetes Nodes, creates matching SaFE Node CRs,
   and continuously synchronizes allocatable resources, taints and conditions.

Kubeconfig is limited to 1 MiB and is removed from API audit bodies. Uploaded
kubeconfig Secrets are deleted on detach; a pre-existing Secret selected by the
user is retained.

## Required preparation

- Install/upgrade the `hygon.com` CRDs before rolling out the new services.
- Install `primus-safe-cr` so `existing-cluster-noop` exists.
- Create a NodeFlavor matching the imported hardware, for example one whose
  accelerator resource is `hygon.com/hcu`.
- Make the Kubernetes API endpoint in kubeconfig reachable from API Server,
  Resource Manager, and Job Manager Pods.

The target kubeconfig needs `get`, `list`, and `watch` on Nodes for inventory.
When node mapping labels are enabled it also needs `patch`/`update` on Nodes.
Workspace, Workload, and Addon use requires the corresponding target-cluster
permissions and `allowClusterResourceMutation: true`.

## Safe defaults

The import policy defaults to no data-plane mutation:

```yaml
autoDiscoverNodes: true
labelNodes: true
allowClusterResourceMutation: false
manageAddons: false
nodeTemplate: existing-cluster-noop
```

With read-only policy, SaFE displays cluster/node inventory but API requests
that would create Workspace, Workload, Addon, or manually manage Nodes are
rejected. Enable mutation explicitly only after validating the inventory and
RBAC scope.

## CLI example

Validation only:

```bash
SAFE_PASSWORD='<password>' bash bootstrap/import-existing-cluster.sh \
  --cluster-id validation \
  --kubeconfig /public/home/zhaoyu/.kube/config \
  --node-flavor hygon-bw-8x64g
```

Create the imported Cluster after review:

```bash
SAFE_PASSWORD='<password>' bash bootstrap/import-existing-cluster.sh \
  --cluster-id validation \
  --kubeconfig /public/home/zhaoyu/.kube/config \
  --node-flavor hygon-bw-8x64g \
  --apply
```

To create Workspace/Workload resources in the imported cluster, add
`--allow-cluster-mutation`. Addon reconciliation is a separate opt-in with
`--manage-addons` (which implies cluster mutation). Keep both flags disabled
for the first inventory-only validation. An administrator can later change
these two capability toggles through the Cluster PATCH API or Safe Web; node
discovery, label mapping, NodeFlavor and NodeTemplate remain immutable.

The same operation is available in Safe Web under **System > Clusters > Import
Existing Cluster**.

## Verification

```bash
kubectl get clusters.hygon.com validation -o yaml
kubectl get nodes.hygon.com -l primus-safe.cluster.id=validation
kubectl get nodes -l primus-safe.cluster.id=validation \
  -L primus-safe.cluster.id,primus-safe.node.id
kubectl -n primus-safe logs deployment/primus-safe-resource-manager --tail=200
```

Detaching the Cluster removes only SaFE mapping labels and management metadata.
It does not delete or reset the imported Kubernetes control plane.
