# KubeRay 1.4.2 native head-loss recovery patch

Upstream: https://github.com/ray-project/kuberay
Tag: v1.4.2
Commit: 34ea80e0f51f80fb092cdc17ca75d4139449edef
Upstream license: Apache-2.0 (LICENSE.kuberay).
Local changes: 2026-10-30, confirm loss of a previously registered K8sJobMode submission and enter KubeRay native Failed/Retrying; release the hanging submitter if native retries are exhausted.

Apply head-loss-native-recovery.patch from the upstream repository root (patch -p1). Build ray-operator/main.go with Go1.25.5, CGO_ENABLED=1 and -tags strictfipsruntime. Copy the manager binary into quay.io/kuberay/operator:v1.4.2 at /manager, preserving UID65532 and its entrypoint.

SaFE maps the UI Workload.spec.maxRetry to the first RayJob.spec.backoffLimit. Native Retrying is not an exhausted RayJob. Native counters remain RayJob.status.failed/succeeded; SaFE dispatch counts newly created RayJob objects. A persistent Workload annotation (primus-safe.hygon.com/ray-retry-budget) accounts for both layers under the same total limit. Native terminal failure ends the Workload. Only the five-minute stalled-recovery watchdog can authorize an outer restart, which consumes one credit; the replacement RayJob receives only the remaining native budget. A RayJob finalizer settles the old UID before a replacement is allocated. See INSTALL_SOURCE.md section 20.

Current node image: primus-safe/kuberay-operator:v1.4.2-head-recovery-20261030-v1. Publish/distribute this image before using other operator nodes. Install with the existing Helm release and --reuse-values, overriding image.repository/image.tag only. Keep the original feature gates, resources and scheduling settings.

Evidence, tests, binaries, source manifest and real8HCU regression: /path/to/code/job_record/raynative-20261030-1356.

The SaFE integration must also defer FAILED/Running while the submitter is finishing. The first real regression caught this window; v2 covers it and times out unchanged native recovery only after five minutes. Preserve the live nodeSelector/resources/env in Helm values, because --reuse-values alone does not preserve imperative Deployment patches.
