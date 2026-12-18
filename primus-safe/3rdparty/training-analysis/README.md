> 2026-11-19 合并发布：RayJob submitter 20 分钟日志静默、traceback 头部识别与原日志定位、verl 解析必须一起保留。
> 正式源码：`/public/home/zhaoyu/zhougf/code/primus-safe/3rdparty/training-analysis`。
> 发布前执行 `make verify-release-images`，检查实际 training-analysis 和 job-manager 镜像；旧镜像会被拒绝。
> Python-only 增量构建也会检查基础镜像是否包含 Hang 功能，禁止用旧 Go 程序覆盖当前控制器。

# training-analysis

`training-analysis` is an independent Helm Addon that diagnoses SaFE-managed
PyTorchJob and RayJob logs without collecting logs again and without changing workloads or
nodes.

The first-version data path is:

```text
training Pod -> existing Fluent Bit -> existing OpenSearch
             -> existing Robust Analyzer /api/v1/logs/raw
             -> training-analysis -> TrainingAnalysisSession/Event CRDs
```

The controller watches every Master/Worker Pod of a current PyTorchJob
dispatch or the Head/Worker Pod of a RayJob, reads only the main training container logs, and sends bounded batches
to one persistent Python parser child. Explicit errors are parsed on every Pod.
The no-new-log Hang rule is evaluated only for Master and the highest-index
Worker and defaults to 20 minutes.

The Addon never taints/cordons nodes, deletes Pods, or restarts training. Its
Kubernetes write permission is limited to its own Session/Event CRDs and Lease.

RayJob analysis starts draining only when KubeRay's `jobDeploymentStatus` is
`Complete`, `Failed`, or `Suspended`. An application's `jobStatus=FAILED` during
`Running`, `Retrying`, or `Initializing` does not end the Session: submitter
discovery and log analysis continue across native retries. Missing or unknown
deployment states are kept open until an explicit terminal state or orphan
cleanup is observed. A SaFE replacement with a new job UID/dispatch has its own
Session. PyTorchJob retains its separate terminal policy: a `Succeeded=True` or
`Failed=True` condition starts normal draining. Existing log parsing, quiet
periods, and terminal/orphan cleanup remain in use for both job types.

## Layout

- `cmd/training-analysis`: Go PID 1.
- `internal/logsource`: Robust Analyzer/OpenSearch scroll adapter.
- `internal/parser`: supervised NDJSON client for the Python parser.
- `internal/controller`: PyTorchJob/RayJob lifecycle, cursor, Hang and CRD persistence.
- `parser`: eight rule families and golden tests.
- `charts/training-analysis`: CRDs, RBAC and single-container Deployment.

## Local checks

```bash
python3 -m unittest discover -s parser/tests -v
docker run --rm -v "$PWD:/src" -w /src golang:1.23-bookworm \
  sh -c 'go mod tidy && go test ./...'
helm lint charts/training-analysis
helm template training-analysis charts/training-analysis >/tmp/training-analysis.yaml
```

## Configuration

The default Robust Analyzer endpoint is
`http://robust-analyzer.primus-robust.svc:8085`. The parser Hang threshold is
independent of Primus-SaFE supervised Hang and is configured by
`analysis.hangThresholdSeconds` (default `1200`).


## Ray success review

For newly dispatched RayJobs, job-manager requests a success review with
`analysis.primus-safe.io/success-review=v1`. The analyzer commits one bounded
`status.state.raySuccessReview` per Ray submission and RayCluster. All fault
rules contribute; metrics and successful checkpoint observations do not.
Head/Worker faults are attributed by RayCluster and submitter faults by
`RAY_JOB_SUBMISSION_ID`. Delayed logs from a previous native retry still produce
normal diagnostic events, but cannot mark the current attempt faulty.

The review is complete only after the normal terminal log drain seals the
Session, with successful ordered source reads and no pending transaction.
job-manager holds platform success until that review arrives. Only a faulty
attempt which KubeRay reports `SUCCEEDED/Complete` can request one platform
restart, within the existing shared Ray retry budget. Native recovery remains
KubeRay's responsibility. Missing analysis, source errors, or an unreviewed
attempt never approve success while the analysis CRD is installed. Without
that optional Addon's CRD, the original Ray completion policy is retained.
Existing RayJobs without the request annotation keep their original behavior.

This Addon still does not change or delete workloads, modify Ray status,
restart jobs, or change notification events. training-notification continues to
consume the same diagnostic records. Recovery is owned by job-manager.

## Native verl metrics

The parser strips ANSI escape sequences and recognizes arbitrary `step:N`
records with native numeric keys, including negative/scientific values, slash
paths and `@` suffixes. Neither step numbers nor evaluation dataset names are
hardcoded. Existing Slime, Megatron and failure rules remain available.

`status.state.metrics` stores `framework: verl` snapshots with `metricKind`:

- `train`: native training fields and `step`.
- `eval`: `val-core/*`, `val-aux/*`, `step`, and `timing_s/testing` when present.
  This separate snapshot survives the next training-only record, including
  evaluation at step zero.
- `checkpoint`: `Saving checkpoint to` paths ending in `global_step_N` and/or
  `timing_s/save_checkpoint`, merged only for the same source and step. These
  records indicate saving activity; they do not prove durable save success.
- `queue_summary` / `storage_summary`: `Total success requests`, `Total req/min`,
  `Total avg process time`.
- `queue_operation` / `storage_operation`: operation name plus native
  `req_count`, `req/min`, `avg_time`, `max_time`, `min_time`.

Source pod/container, component, process and operation distinguish snapshots;
old submitter attempts are excluded using the existing Ray execution guards.
No training step is fabricated for queue/storage records. Ray's repeated-line
suffix is ignored instead of multiplying counters. Snapshots are bounded to
64 verl entries and 64 KiB, evicting oldest performance entries first. A step
record accepts up to 192 numeric fields. Native metric names are preserved.

Run `python3 -m unittest discover -s parser/tests -v` and `go test ./...` for
real-log fixtures, dynamic steps/datasets, source isolation and checkpoint
association regression coverage.
