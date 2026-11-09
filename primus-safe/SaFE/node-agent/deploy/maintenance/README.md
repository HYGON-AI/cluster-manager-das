# Maintenance boundary

`cleanup-existing-primus-safe.sh` is a cluster-owner command. The Node Agent
installer never invokes it automatically, and the script never installs
standalone after cleanup.

The cleanup is intentionally split into two commands.

## 1. Generate and review a read-only plan

```bash
cd /path/to/code/primus-safe/SaFE/node-agent/deploy/maintenance

bash cleanup-existing-primus-safe.sh \
  --namespace primus-safe \
  --output-dir /path/to/node-agent-cleanup-audit
```

This phase does not delete or patch Kubernetes objects. It intersects the
current Helm manifest and hooks with live Helm ownership, inventories
owner-reference descendants across all namespaces, and applies an explicit
delete/preserve GVK classification. An unknown GVK, incomplete/changed
ownership, an unaccounted live Helm-owned object, an external owner, or nested
manifest deletion roots block the plan.

The printed audit directory contains:

- `plan.json`: the only execution authority, including object UID and
  `resourceVersion`, Helm release revision, Helm Secret UID, and owner graph;
- `delete.tsv`, `preserve.tsv`, and `blocked.tsv` (real tab-separated files);
- Helm manifests/hooks and per-object backups;
- `checksums.sha256` and `SEALED.json` for accidental-change detection;
- a reinstall checklist.

The audit can contain Helm release data and credential-bearing preserved
Secret backups, so files are created mode `0400` and directories mode `0500`.
Store it as sensitive operational evidence.

Do not execute a plan with `executable=false` or any `blocked.tsv` entry. Fix
the cause and generate a new plan; do not edit or re-seal an old plan.

## 2. Execute exactly the reviewed plan

Use the exact path and `kube-system` UID printed by Phase 1:

```bash
bash cleanup-existing-primus-safe.sh \
  --plan /path/to/node-agent-cleanup-audit/<uid>/<timestamp-pid> \
  --confirm '<kube-system UID>'
```

`--confirm` is rejected without `--plan`. A confirm run does not regenerate a
deletion list. Before the first mutation it verifies every checksum, cluster
UID, Helm release/revision, complete Helm release-Secret set, and every planned
delete/preserve object's UID, `resourceVersion`, name and ownership. Objects
recorded as absent must still be absent. It also repeats cluster-wide API
discovery, rebuilds the complete transitive `ownerReference` graph and requires
every selected root and descendant to match the sealed GVK, UID,
`resourceVersion`, owner edges, finalizers, classification and Helm ownership.
Thus a Secret, PVC, replacement object or unknown child created after Phase 1
blocks execution even when the planned parent UID itself did not change. Any
drift requires a new read-only plan.

Deletion order is safety-oriented:

1. admission webhook configurations;
2. chart-owned Grafana runtime CRs while their operator is still available;
3. workload controllers using foreground propagation;
4. an explicit zero-Pod check for the frozen owner-reference closure;
5. a second live owner-graph gate after controller/Pod quiescence, then
   services, configuration and RBAC;
6. only the exact Helm release Secrets sealed in the plan.

The graph gate also runs between destructive phases. After a foreground phase,
already sealed descendants may legitimately be absent; this residual mode
allows absence only. A surviving descendant must retain its exact identity,
version, owner edges, finalizers, classification and ownership, while every
new or replacement descendant remains a blocker. Do not run Helm upgrades,
operators' manual reconcile commands, or another cleanup concurrently. The
Kubernetes API cannot make discovery LISTs and subsequent DELETE requests one
transaction, so administrative serialization remains required around this
explicit maintenance window.

The command stops on an API error, ownership/UID drift, a stuck finalizer,
deletion timeout, or remaining Pod. It never force-removes finalizers.

Always preserved:

- namespaces and CRDs;
- PVCs, PVs, storage objects and underlying data;
- credential/application Secrets (only Helm's own `helm.sh/release.v1`
  metadata Secrets are deleted, by sealed name and UID);
- `PostgresCluster` and related database data CRs;
- Primus-SaFE `amd.com` data CRs, including Fault/Node/Cluster/Workspace;
- certificate credential Secrets (chart-owned Certificate/Issuer runtime
  intent is deleted only when the owner graph proves no Secret will cascade);
- Node labels, Conditions, taints, Node Agent logs/FSM/WAL;
- public infrastructure such as Volcano, HCU/GPU/network operators,
  cert-manager, ingress controllers, CNI, CSI and storage provisioners.

## 3. Hand off from cleaned integrated mode to standalone

Cleanup deliberately preserves every Node Agent mode-lock annotation. If the
removed Node Agent used integrated mode, standalone therefore must not be
installed until the old integrated writer is gone and its lock is explicitly
released by the cluster operator.

First confirm that every Node Agent DaemonSet and Pod is absent, including
renamed and `Terminating` copies. Set `NODE_AGENT_STATE_ROOT` to the exact
absolute shared state directory used by the removed integrated Agent; do not
create a new empty directory to bypass its durable WAL, outbox, or
pending-observation gates. Then run:

```bash
cd /path/to/code/primus-safe/SaFE/node-agent

NODE_AGENT_STATE_ROOT='/path/to/code/primus-safe/SaFE/node-agent/logs'

bash deploy/integrated/release-mode-lock.sh \
  --namespace primus-safe \
  --state-root "${NODE_AGENT_STATE_ROOT}" \
  --dry-run

bash deploy/integrated/release-mode-lock.sh \
  --namespace primus-safe \
  --state-root "${NODE_AGENT_STATE_ROOT}" \
  --confirm '<kube-system UID printed by the cleanup plan>'
```

Run the confirmation command only when dry-run reports exactly one valid
integrated anchor and no durable-state blocker. If it reports pending work,
resolve that work or restore integrated mode so it can converge; never edit
the state files or Node annotations to bypass the gate. If no integrated
anchor exists, do not run the confirmation command.

After the release succeeds, resolve any separately reported legacy
Condition/taint/Fault state, load and attest the immutable image on all target
Nodes, and perform a zero-change standalone validation:

```bash
bash deploy/standalone/install.sh \
  --env deploy/standalone/node-agent.env \
  --dry-run
```

Only run the standalone installer without `--dry-run` after this validation
succeeds. Neither cleanup nor standalone dry-run auto-releases a mode lock.

If execution stops after a partial deletion, do not weaken checks or reuse the
now-stale plan. Inspect the preserved audit, resolve the reported cause, and
generate a new plan from current cluster state.
