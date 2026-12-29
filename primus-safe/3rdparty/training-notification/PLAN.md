# Plan: Make Feishu training notifications accurate and reliable
_Locked via grill — by Codex + zhaoyu_

## Goal
Improve the standalone `training-notification` plugin so every Feishu message can be mapped to the correct training execution, progress and parser output. Preserve immediate fault delivery while producing an accurate terminal `Failed` summary, make notification delivery non-blocking and durably deduplicated, and keep the notification plugin fully decoupled from Primus-SaFE training execution and the `training-analysis` plugin. Notification failures must never affect training or log analysis.

## Approach

1. **Keep integration boundaries unchanged**
   - Change only `/path/to/code/log_analysis/training-notification` and its `TrainingNotificationSubscription` status data.
   - Do not change `training-analysis`, its rules, severity/category decisions, Event schema or Session lifecycle.
   - Do not change Primus-SaFE Web/API/UI in this iteration.
   - Continue reading `Workload`, `TrainingAnalysisSession`, and `TrainingAnalysisEvent`; continue using `TrainingNotificationSubscription` as the integration contract.

2. **Use the Workload dispatch count as the execution identity**
   - Resolve the current dispatch from the Workload dispatch-count label. The platform defines dispatch `1` as the initial run; restart count is `dispatch - 1`.
   - Render the user-facing label consistently:
     - `1` -> `运行轮次：第 1 轮（初次运行）`
     - `N > 1` -> `运行轮次：第 N 轮（第 N-1 次重启）`
     - missing/invalid -> explicitly say the run number could not be obtained; never fabricate a number.
   - Include this label in every formal notification: initial/restarted Running, progress, parser Event, Checkpoint, Succeeded, Failed and Stopped. The one-off `测试成功` message is exempt.
   - Resolve Sessions and metrics using `WorkloadUID + dispatch`, not merely the newest Session creation timestamp.

3. **Drive restart notices from dispatch changes**
   - Persist `status.lastRunningDispatch`.
   - When the Workload is Running and current dispatch exceeds the stored value, send exactly one current-state notice for the observed dispatch.
   - For dispatch 1 say the task started. For later dispatches say it entered the corresponding run/restart.
   - If the plugin was unavailable and observes a jump (for example 1 -> 3), send only the current third-run state and explicitly mention the observed jump. Do not invent a second-run state notification.
   - Repeated phase changes inside the same dispatch do not generate another restart notification.

4. **Make progress state dispatch-scoped**
   - Replace the global `lastProgressAt`/`lastIteration` behavior with dispatch-scoped progress state.
   - On a new dispatch, the first valid metrics snapshot for that exact Workload UID and dispatch is sent immediately; later snapshots use the user-configured interval.
   - Never reuse metrics, iteration high-watermarks or timing from an earlier dispatch.
   - If the current dispatch has no valid metrics yet, send only the confirmed Running/restart state. Do not emit placeholders or stale values.
   - Include run label, metrics event time in Beijing time, source role/Pod when available, and only metrics actually supplied by the parser.

5. **Represent every parser Event as a durable failure record**
   - Keep the existing stable Event delivery key based on Subscription UID, Workload UID, dispatch, SessionRef and Event UID, so one Event is notified at most once during normal reconciliation while different dispatches remain distinct.
   - Add `status.failureEvents`, keyed by Event delivery key. Each record contains Event name/UID, Workload UID, dispatch, SessionRef, rule, severity, category, detected/first/last-seen timestamps, representative sample text, sample Pod/node/role, last synchronized time, and immediate-delivery state/key.
   - Never store or render `occurrences`. It is intentionally discarded by the notification plugin.
   - Do not duplicate pod bitmaps, Elasticsearch locators or raw-log collections. Keep one parser-provided representative sample, truncated at 300 Unicode characters with an explicit ellipsis.
   - On every `currentCommitted` update, refresh the same `failureEvents` record with the latest retained fields without sending the immediate notification again.
   - Continue filtering by `enabledAt`: no Event detected before the current enablement is backfilled.

6. **Send clear immediate parser Event notifications**
   - On the first committed version of a previously unsent Event, enqueue an immediate notification containing task name, run label, rule, severity, category, Beijing detection time, sample Pod and representative fault text.
   - Remove `次数` completely.
   - When a new Event arrives after a Failed terminal summary was already sent, label it `终态后补充解析事件`; include its run label and normal Event details. An update to an already-known Event only refreshes `failureEvents` and does not emit a supplemental message.

7. **Implement a persisted 30-second Failed drain**
   - On first observing Workload `Failed`, persist a terminal-pending record with Workload UID, target dispatch, matching latest SessionRef if present, `startedAt`, and a hard `deadlineAt = startedAt + 30s`.
   - While pending, continue ingesting and immediately notifying Event objects.
   - Before finalizing, synchronously relist matching Events and refresh `failureEvents`, so terminal aggregation does not depend on asynchronous worker ordering.
   - Finalize as soon as the exact current-dispatch Session is `Sealed`; otherwise finalize at the persisted 30-second deadline. A controller restart resumes from the persisted deadline instead of restarting the window.
   - If the Workload returns to Running with a greater dispatch before the terminal delivery is claimed, cancel the pending Failed state and send the new current-run notice. A terminal delivery worker must re-read the Workload immediately before sending and cancel a stale Failed delivery if phase/UID/dispatch no longer match.
   - At finalization, atomically freeze the set of failure Event keys and cutoff time used by the terminal message. Events created after that snapshot become terminal supplemental Events, so a race cannot silently lose them.
   - If the current dispatch has no parser Event by the deadline, say so explicitly and keep earlier dispatch faults under their own headings; never present an earlier fault as the latest dispatch's cause.

8. **Build the Failed message deterministically**
   - Header: task name, final run label, whether the current Session sealed or the 30-second limit expired, and Beijing cutoff time.
   - Body: all retained Events since enablement, grouped by numeric dispatch and deterministically ordered by detection time then Event name. Each Event shows rule, severity, category, Beijing detection time, sample Pod and representative text; it never shows occurrences.
   - Cap the final Feishu text at approximately 12 KiB. Always retain every Event's compact run/rule/severity/category line; use remaining space for detailed sample text, prioritizing the latest dispatch and then walking newest to oldest.
   - If details are omitted, explicitly state `另有 N 条故障详情因消息长度限制省略`; never silently cut a UTF-8 sequence or claim the timeout snapshot is complete after an unsealed Session.

9. **Unify durable, non-blocking delivery control**
   - Give every formal message a deterministic logical delivery key:
     - start/restart: Workload UID + dispatch;
     - progress: Workload UID + dispatch + iteration;
     - Checkpoint: Workload UID + evidence ID;
     - parser fault: existing Event delivery key;
     - terminal: Workload UID + terminal phase + dispatch.
   - Persist pending/sending state before attempting the Webhook and persist the type-specific Sent marker after success. Preserve bounded type-specific high-watermarks/ledgers rather than retaining unbounded full payload histories.
   - Use at-least-once semantics. An expired Sending lease is retryable, accepting the unavoidable rare duplicate if the plugin crashes after Feishu accepts but before Sent is persisted.
   - Replace in-call sleeps with a non-blocking delivery queue. First attempt is immediate; retry network errors, HTTP 429 and HTTP 5xx after 10s, 30s and 2m. Persist attempt/next-attempt metadata so restarts resume. Mark invalid URL and explicit non-retryable Feishu rejection failed.
   - A failed or retrying delivery never blocks later notifications. Do not add `CoveredByTerminal` cancellation logic; each logical delivery remains independent.
   - Retain redaction of Webhook tokens in errors/logs and the 10-second HTTP timeout.

10. **Respect terminal boundaries and cleanup**
    - Succeeded and Stopped are sent immediately; only Failed uses the 30-second drain.
    - Once any terminal message has been sent, do not send Checkpoint notifications discovered afterward.
    - Preserve the prior policy: terminal Subscriptions remain for at most 10 minutes and are then deleted; deleting a training task immediately removes its notification resources.
    - Do not add special Succeeded/Stopped late-Event behavior; the agreed operating assumption is that such Events do not occur. Record this assumption in code tests/documentation rather than changing the parser.

11. **Handle rolling upgrade compatibility**
    - Continue honoring legacy raw Event UID entries and current composite entries in `sentEvents`, so deployment does not resend previously delivered faults.
    - For active Subscriptions, populate `failureEvents` from Events detected after `enabledAt`, including already-sent Events, but do not send them again.
    - Associate legacy global progress fields with the currently observed dispatch once, then use dispatch-scoped state, avoiding an artificial immediate duplicate solely from the upgrade.
    - Ignore the old single `failureSummary` for new terminal aggregation while leaving readers tolerant of it during rollout.

12. **Test with the real `test-feishu-vq6dv` sequence offline**
    - Read-only export its three Session and six Event objects as sanitized/static test fixtures; do not change or replay the live task.
    - Use fake Kubernetes clients, an injected clock and a local fake Webhook so the 30-second/10s/30s/2m timing tests execute instantly and deterministically.
    - Cover: dispatch formatting; three distinct retries; same-Event updates without repeat send; no occurrences in status/messages; dispatch-scoped progress reset; missing current metrics; Failed event arriving inside the drain; Session sealing before deadline; 30-second timeout; no-current-dispatch Event fallback; Failed cancellation on a newer Running dispatch; plugin restart during drain; atomic cutoff versus late Event; terminal supplemental Event; all delivery key types; non-blocking retries; non-retryable failure; sending-lease recovery; crash-window at-least-once behavior; message size/UTF-8 truncation; legacy status migration; and terminal cleanup.
    - Run `go test ./...`, `go test -race ./...`, `go vet ./...`, Helm template validation, and image build.

13. **Deploy and verify without synthetic production faults**
    - Build a new immutable notification-plugin image tag, distribute it to every schedulable node as required by the chart's image pull policy, and deploy with Helm while preserving current values.
    - Wait for rollout readiness; verify CRD/RBAC, image identity, zero unexpected restarts and clean controller logs.
    - Use the existing test mechanism to send exactly one real Chinese `测试成功` message to the authorized Feishu Webhook. Do not replay old traceback/Failed messages to the real group.
    - Observe that training and `training-analysis` remain healthy and unchanged. Keep the prior image/revision available for explicit rollback.

## Key decisions & tradeoffs

- Failed summaries include all post-enablement dispatches, grouped by run; they do not collapse semantically similar faults across retries.
- Human-facing wording uses `运行轮次` plus derived restart count instead of exposing `Dispatch` directly.
- `occurrences` is discarded everywhere in this plugin, including CR status, to eliminate ambiguous counts.
- Immediate Event alerts happen once per Event; later versions refresh terminal data without generating more immediate alerts.
- Failed waits for exact-session sealing but never longer than 30 seconds. A timeout summary is explicitly a cutoff snapshot; truly later new Events are supplemental.
- Restart state is based on dispatch changes, not sampled phase transitions, and missing intermediate observations are not fabricated.
- Progress cadence and iteration high-watermarks are dispatch-scoped, so a restarted iteration sequence is not suppressed.
- All formal notifications use durable logical delivery keys and non-blocking at-least-once delivery. A tiny crash-window duplicate risk is accepted to avoid silently losing critical notifications.
- Failed terminal success does not cancel independent older delivery retries; ordinary Feishu failures are not allowed to affect later sends.
- Feishu final text is bounded and transparent about omitted details; complete structured notification records remain in the Subscription until normal cleanup.
- No terminal-late Checkpoint notifications. No special Succeeded/Stopped late-Event logic under the agreed operational assumption.

## Risks / open questions

- A plain Feishu custom Webhook has no caller-supplied idempotency token, so exactly-once delivery cannot be guaranteed across the post-accept/pre-Sent crash window.
- A Session commonly seals later than 30 seconds (the sample sealed roughly five minutes after its last fault), so timeout summaries will be common; wording and supplemental Events must remain explicit.
- `TrainingNotificationSubscription` uses a permissive preserved-unknown-fields CRD schema. Status shape changes must be covered by tests and documented because Kubernetes will not strongly validate them.
- The operating assumption that no late parser Events occur after Succeeded/Stopped is not enforced by the parser. It is intentionally not handled in this scope.
- A manually resumed workload after a terminal summary and outside the existing 10-minute Subscription lifetime is outside this design; the user must enable a new Subscription if notification is needed.

## Out of scope

- Changes to `training-analysis`, its rule definitions, causal inference, severity or Session sealing delay.
- Cross-dispatch root-cause fingerprinting or suppression of similar Event content.
- UI/API expansion to display the new `failureEvents`; the existing Overview notification status remains unchanged.
- Editing already-sent Feishu messages, interactive cards, links to training details, or non-Feishu channels.
- Notifications for Checkpoints discovered after a terminal notification.
- Synthetic production training failures or replaying `test-feishu-vq6dv` alerts to the real Webhook.
