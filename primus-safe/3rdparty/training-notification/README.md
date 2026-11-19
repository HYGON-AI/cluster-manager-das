# Training notification

Consumes existing TrainingNotificationSubscriptions and analysis sessions,
using the configured Lanxin/Feishu webhook Secret and delivery retry behavior.

## Fault notifications and training details

Set Helm value `webBaseURL` (environment `PRIMUS_SAFE_WEB_BASE_URL`) to the
browser-facing primus-safe address, for example `http://42.228.13.157:40937`.
Notifications then include `/rayjob/detail?id=...` for RayJob or
`/training/detail?id=...` for PyTorchJob, using the subscription's workload kind.
This is a normal authenticated details-page link, not a direct log download or
an automatic log filter. Use the Pod and timestamp in the notice to find the
failed attempt in the details page. Existing subscriptions without a workload
kind need to be saved again from the training details page to populate it.

Fault notices include the event sample's Pod, Pod UID, node and original log
time (UTC+8), even if the workload has since restarted. Python tracebacks use a
short prompt; other fault excerpts are limited to 160 characters. Full stacks
remain in the logging backend. An unset base URL emits a startup warning and
omits the link; it does not block delivery. Links are also appended to running,
progress and completion notices without changing delivery cursors or retries.

## verl notifications

Snapshots explicitly marked `framework: verl` have independent notifications
for training, evaluation, checkpoint information, queue performance/operations,
and storage performance/operations. Messages retain native metric keys and
values, plus source component/process and log time. Operations from one source
are grouped; different processes are not combined. Time suffixes on native
queue/storage duration fields are shown in seconds.

Training and performance updates use the subscription's `intervalMinutes`
(default 20). Evaluation results notify on an advancing evaluation step,
including step zero; checkpoint path/duration changes notify independently of
that interval. A save-start message or duration never becomes a claim of
successful durable persistence. Evaluation and checkpoint snapshots can still
be delivered during the existing terminal drain flow.

Delivery cursors are persisted in `status.verlDelivery`, scoped to the analysis
session and submitter attempt. Performance deduplication uses source evidence
instead of a synthetic training step. Large messages split at UTF-8 boundaries;
successful fragments are recorded so retrying the same update resumes at the
next fragment. As with ordinary webhook delivery, a successful HTTP response
followed by a failed Kubernetes status write may be delivered again.

Existing subscription setup, Running history, Slime/Megatron progress and fault
notifications continue to use their existing flows. No extra webhook or new
subscription field is required. Enable a subscription for the relevant job;
only log events after its `enabledAt` are eligible.

Run `go test ./...` for regression tests, including native-key message content,
interval/deduplication, attempt changes, grouped operations and simulated
webhook fragment failures. Tests do not send to configured production webhooks.
