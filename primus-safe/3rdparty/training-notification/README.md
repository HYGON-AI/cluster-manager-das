# Training notification

Consumes existing TrainingNotificationSubscriptions and analysis sessions,
using the configured Lanxin/Feishu webhook Secret and delivery retry behavior.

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
