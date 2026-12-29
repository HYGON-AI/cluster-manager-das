package controller

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"training-analysis/internal/kube"
	"training-analysis/internal/model"
)

const (
	submitterQuietGrace = 2 * time.Minute
	submitterHardGrace  = 5 * time.Minute
)

func submitterAttemptLimit(pod model.PodIdentity, rayJobBackoff, hardMax int) int {
	if hardMax < 1 {
		hardMax = 50
	}
	jobBackoff := pod.BatchJobBackoffLimit
	if jobBackoff < 0 {
		jobBackoff = 0
	}
	if rayJobBackoff < 0 {
		rayJobBackoff = 0
	}
	attempts := int64(jobBackoff+1) * int64(rayJobBackoff+1)
	if attempts < 1 {
		attempts = 1
	}
	if attempts > int64(hardMax) {
		return hardMax
	}
	return int(attempts)
}

func (c *Controller) syncSubmitterAttempts(state *kube.SessionState, identity model.WorkloadIdentity, discovered, known []model.PodIdentity, now time.Time) error {
	state.EnsureMaps()
	knownByUID := map[string]model.PodIdentity{}
	for _, pod := range append(append([]model.PodIdentity(nil), known...), discovered...) {
		if pod.Role == "submitter" && pod.UID != "" {
			knownByUID[pod.UID] = pod
		}
	}

	// Migrate state written by the previous single-UID backfill implementation.
	if state.SubmitterBackfillPodUID != "" {
		pod := knownByUID[state.SubmitterBackfillPodUID]
		pod.UID = state.SubmitterBackfillPodUID
		pod.Role = "submitter"
		if attemptIndex(state.SubmitterAttempts, pod.UID) < 0 {
			attempt := newSubmitterAttempt(pod, now, state.PartitionCursors)
			if len(state.SubmitterBackfill) != 0 {
				attempt.Backfill = state.SubmitterBackfill
			}
			state.SubmitterAttempts = append(state.SubmitterAttempts, attempt)
		}
		if state.CurrentSubmitterAttemptUID == "" {
			state.CurrentSubmitterAttemptUID = pod.UID
		}
		state.SubmitterBackfillPodUID = ""
		state.SubmitterBackfill = map[string]kube.SubmitterBackfillCursor{}
	}

	// Determine the newest complete candidate before capacity enforcement.
	// A replacement proves the previous submitter is no longer live even when
	// its Pod status has not yet been refreshed into the slot snapshot.
	var newest *model.PodIdentity
	for i := range discovered {
		pod := &discovered[i]
		if pod.Role != "submitter" || pod.UID == "" {
			continue
		}
		if newest == nil || podCreatedAt(*pod).After(podCreatedAt(*newest)) {
			newest = pod
		}
	}
	if newest != nil && !identity.Terminal && !identity.Orphan && state.CurrentSubmitterAttemptUID != "" && state.CurrentSubmitterAttemptUID != newest.UID {
		if previous := attemptIndex(state.SubmitterAttempts, state.CurrentSubmitterAttemptUID); previous >= 0 {
			attempt := &state.SubmitterAttempts[previous]
			if attempt.TerminatedAt == nil {
				terminatedAt := now
				inferred := true
				if previousPod, found := knownByUID[state.CurrentSubmitterAttemptUID]; found && previousPod.TerminatedAt != nil {
					terminatedAt = previousPod.TerminatedAt.UTC()
					inferred = false
				}
				markSubmitterTerminatedAt(attempt, terminatedAt, now, inferred)
			}
		}
	}

	// Seed from persisted shard slots as well as fresh Kubernetes observations.
	// This recovers attempts after a controller restart or rolling upgrade.
	candidates := make([]model.PodIdentity, 0, len(knownByUID))
	for _, pod := range knownByUID {
		candidates = append(candidates, pod)
	}
	sort.Slice(candidates, func(i, j int) bool {
		return podCreatedAt(candidates[i]).Before(podCreatedAt(candidates[j]))
	})
	for _, pod := range candidates {
		index := attemptIndex(state.SubmitterAttempts, pod.UID)
		if index < 0 && isCompactedSubmitterAttempt(*state, pod.UID) {
			continue
		}
		if index < 0 {
			if identity.Terminal || identity.Orphan {
				// A terminal Session does not discover new attempts. A slot
				// already persisted before termination is still known history.
				if !containsPodUID(known, pod.UID) {
					continue
				}
			}
			if err := c.makeRoomForAttempt(state, pod, identity.RayJobBackoffLimit, now); err != nil {
				return err
			}
			index = attemptIndex(state.SubmitterAttempts, pod.UID)
		}
		attempt := &state.SubmitterAttempts[index]
		if fresh, found := knownByUID[pod.UID]; found {
			attempt.Pod = fresh
			attempt.BatchJobUID = fresh.BatchJobUID
			attempt.BatchJobBackoffLimit = fresh.BatchJobBackoffLimit
			if attempt.TerminatedAt != nil {
				attempt.Phase = "Terminated"
			} else {
				attempt.Phase = fresh.PodPhase
			}
			if fresh.TerminatedAt != nil {
				markSubmitterTerminatedAt(attempt, *fresh.TerminatedAt, now, false)
			}
		}
	}

	if newest != nil && !identity.Terminal && !identity.Orphan {
		state.CurrentSubmitterAttemptUID = newest.UID
	}

	if state.CurrentSubmitterAttemptUID != "" {
		for key, snapshot := range state.Metrics {
			if snapshot.Role == "submitter" && snapshot.PodUID == state.CurrentSubmitterAttemptUID && snapshot.AttemptUID == "" {
				snapshot.AttemptUID = state.CurrentSubmitterAttemptUID
				state.Metrics[key] = snapshot
			}
		}
	}

	if identity.Terminal || identity.Orphan {
		terminalAt := now
		if identity.TerminalAt != nil {
			terminalAt = identity.TerminalAt.UTC()
		}
		if identity.Orphan && state.OrphanedAt != nil {
			terminalAt = state.OrphanedAt.UTC()
		}
		for i := range state.SubmitterAttempts {
			if state.SubmitterAttempts[i].TerminatedAt == nil {
				markSubmitterTerminated(&state.SubmitterAttempts[i], terminalAt, now)
			}
		}
	}
	closeExpiredSubmitterAttempts(state, now)
	compactClosedSubmitterAttempts(state)
	return nil
}

func (c *Controller) makeRoomForAttempt(state *kube.SessionState, pod model.PodIdentity, rayJobBackoff int, now time.Time) error {
	limit := submitterAttemptLimit(pod, rayJobBackoff, c.config.MaxSubmitterAttempts)
	if state.SubmitterAttemptLimit == 0 || limit > state.SubmitterAttemptLimit {
		state.SubmitterAttemptLimit = limit
	}
	hardMax := c.config.MaxSubmitterAttempts
	if hardMax < 1 {
		hardMax = 50
	}
	if state.SubmitterAttemptLimit > hardMax {
		state.SubmitterAttemptLimit = hardMax
	}
	for len(state.SubmitterAttempts) >= state.SubmitterAttemptLimit || len(state.SubmitterAttempts) >= hardMax {
		oldest := oldestTerminatedAttempt(state.SubmitterAttempts)
		if oldest < 0 {
			state.Conditions["SubmitterAttemptCapacityExceeded"] = fmt.Sprintf("cannot add Pod UID %s: all %d tracked attempts are still live", pod.UID, len(state.SubmitterAttempts))
			return fmt.Errorf("SubmitterAttemptCapacityExceeded: all tracked attempts are live")
		}
		attempt := &state.SubmitterAttempts[oldest]
		if !attempt.LogCollectionClosed {
			attempt.LogCollectionClosed = true
			attempt.Backfill = nil
			state.Conditions["SubmitterAttemptHistoryTruncated"] = "oldest terminal submitter attempt was force-closed to stay within the configured attempt limit"
		}
		appendSubmitterAttemptSummary(state, state.SubmitterAttempts[oldest], true)
		state.SubmitterAttempts = append(state.SubmitterAttempts[:oldest], state.SubmitterAttempts[oldest+1:]...)
		state.DroppedSubmitterAttempts++
	}
	candidate := newSubmitterAttempt(pod, now, state.PartitionCursors)
	state.SubmitterAttempts = append(state.SubmitterAttempts, candidate)
	for len(marshaledSessionStateSize(*state)) > model.MaxObjectBytes {
		oldest := oldestTerminatedAttemptExcept(state.SubmitterAttempts, pod.UID)
		if oldest < 0 {
			state.SubmitterAttempts = state.SubmitterAttempts[:len(state.SubmitterAttempts)-1]
			state.Conditions["SubmitterAttemptCapacityExceeded"] = "Session status byte limit reached while all previous attempts remain live"
			return fmt.Errorf("SessionObjectTooLarge: no terminal submitter attempt can be compacted")
		}
		state.SubmitterAttempts[oldest].LogCollectionClosed = true
		state.SubmitterAttempts[oldest].Backfill = nil
		appendSubmitterAttemptSummary(state, state.SubmitterAttempts[oldest], true)
		state.SubmitterAttempts = append(state.SubmitterAttempts[:oldest], state.SubmitterAttempts[oldest+1:]...)
		state.DroppedSubmitterAttempts++
		state.Conditions["SubmitterAttemptHistoryTruncated"] = "oldest terminal submitter attempt was compacted to remain within the Session status byte limit"
	}
	return nil
}

func newSubmitterAttempt(pod model.PodIdentity, now time.Time, cursors map[string]model.PartitionCursor) kube.SubmitterAttempt {
	attempt := kube.SubmitterAttempt{
		Pod: pod, BatchJobUID: pod.BatchJobUID, BatchJobBackoffLimit: pod.BatchJobBackoffLimit,
		Phase: pod.PodPhase, FirstSeenAt: now.UTC(),
		Backfill: map[string]kube.SubmitterBackfillCursor{},
	}
	for key, cursor := range cursors {
		if cursor.CommittedSeqNo < 0 || cursor.Retired {
			continue
		}
		attempt.Backfill[key] = kube.SubmitterBackfillCursor{
			Partition: cursor.Partition, UpperSeqNo: cursor.CommittedSeqNo, CommittedSeqNo: -1,
		}
	}
	if len(attempt.Backfill) == 0 {
		attempt.Backfill = nil
	}
	if pod.TerminatedAt != nil {
		markSubmitterTerminated(&attempt, *pod.TerminatedAt, now)
	}
	return attempt
}

func markSubmitterTerminated(attempt *kube.SubmitterAttempt, terminatedAt, observedAt time.Time) {
	markSubmitterTerminatedAt(attempt, terminatedAt, observedAt, false)
}

func markSubmitterTerminatedAt(attempt *kube.SubmitterAttempt, terminatedAt, observedAt time.Time, inferred bool) {
	if attempt.TerminatedAt != nil && (!attempt.TerminationTimeInferred || inferred) {
		return
	}
	terminatedAt = terminatedAt.UTC()
	attempt.TerminatedAt = &terminatedAt
	attempt.TerminationTimeInferred = inferred
	attempt.Phase = "Terminated"
	hard := terminatedAt.Add(submitterHardGrace)
	attempt.HardDeadline = &hard
	base := observedAt.UTC()
	if base.Before(terminatedAt) {
		base = terminatedAt
	}
	quiet := base.Add(submitterQuietGrace)
	if quiet.After(hard) {
		quiet = hard
	}
	attempt.QuietDeadline = &quiet
	if !observedAt.Before(hard) {
		attempt.LogCollectionClosed = true
		attempt.Backfill = nil
	}
}

func recordSubmitterLogActivity(state *kube.SessionState, podUID string, now time.Time) {
	index := attemptIndex(state.SubmitterAttempts, podUID)
	if index < 0 {
		return
	}
	attempt := &state.SubmitterAttempts[index]
	if attempt.LogCollectionClosed || attempt.TerminatedAt == nil {
		return
	}
	value := now.UTC()
	attempt.LastLogAt = &value
	if attempt.HardDeadline != nil && !value.Before(*attempt.HardDeadline) {
		return
	}
	quiet := value.Add(submitterQuietGrace)
	if attempt.HardDeadline != nil && quiet.After(*attempt.HardDeadline) {
		quiet = *attempt.HardDeadline
	}
	attempt.QuietDeadline = &quiet
}

func closeExpiredSubmitterAttempts(state *kube.SessionState, now time.Time) {
	for i := range state.SubmitterAttempts {
		attempt := &state.SubmitterAttempts[i]
		if attempt.LogCollectionClosed || attempt.TerminatedAt == nil {
			continue
		}
		if (attempt.QuietDeadline != nil && !now.Before(*attempt.QuietDeadline)) ||
			(attempt.HardDeadline != nil && !now.Before(*attempt.HardDeadline)) {
			attempt.LogCollectionClosed = true
			attempt.Backfill = nil
		}
	}
}

func hasOpenSubmitterAttempts(state kube.SessionState) bool {
	for _, attempt := range state.SubmitterAttempts {
		if !attempt.LogCollectionClosed {
			return true
		}
	}
	return false
}

func attemptIndex(attempts []kube.SubmitterAttempt, podUID string) int {
	for i := range attempts {
		if attempts[i].Pod.UID == podUID {
			return i
		}
	}
	return -1
}

func oldestTerminatedAttempt(attempts []kube.SubmitterAttempt) int {
	return oldestTerminatedAttemptExcept(attempts, "")
}

func oldestTerminatedAttemptExcept(attempts []kube.SubmitterAttempt, exceptUID string) int {
	oldest := -1
	for i := range attempts {
		if attempts[i].Pod.UID == exceptUID || attempts[i].TerminatedAt == nil {
			continue
		}
		if oldest < 0 || attempts[i].TerminatedAt.Before(*attempts[oldest].TerminatedAt) {
			oldest = i
		}
	}
	return oldest
}

func containsPodUID(pods []model.PodIdentity, uid string) bool {
	for _, pod := range pods {
		if pod.UID == uid {
			return true
		}
	}
	return false
}

func podCreatedAt(pod model.PodIdentity) time.Time {
	if !pod.CreatedAt.IsZero() {
		return pod.CreatedAt.UTC()
	}
	return pod.FirstObserved.UTC()
}

func marshaledSessionStateSize(state kube.SessionState) []byte {
	data, _ := json.Marshal(state)
	return data
}

func isCurrentSubmitterMetric(role, podUID, currentUID string) bool {
	return role != "submitter" || (podUID != "" && podUID == currentUID)
}

func compactClosedSubmitterAttempts(state *kube.SessionState) {
	retained := make([]kube.SubmitterAttempt, 0, len(state.SubmitterAttempts))
	for _, attempt := range state.SubmitterAttempts {
		if !attempt.LogCollectionClosed {
			retained = append(retained, attempt)
			continue
		}
		appendSubmitterAttemptSummary(state, attempt, false)
	}
	state.SubmitterAttempts = retained
}

func appendSubmitterAttemptSummary(state *kube.SessionState, attempt kube.SubmitterAttempt, logsTruncated bool) {
	uid := attempt.Pod.UID
	if uid == "" || isCompactedSubmitterAttempt(*state, uid) {
		return
	}
	state.SubmitterAttemptHistory = append(state.SubmitterAttemptHistory, kube.SubmitterAttemptSummary{
		PodUID: uid, PodName: attempt.Pod.Name, BatchJobUID: attempt.BatchJobUID,
		Phase: attempt.Phase, TerminatedAt: attempt.TerminatedAt, LogsTruncated: logsTruncated,
	})
	if len(state.SubmitterAttemptHistory) > 50 {
		state.SubmitterAttemptHistory = state.SubmitterAttemptHistory[len(state.SubmitterAttemptHistory)-50:]
	}
}

func isCompactedSubmitterAttempt(state kube.SessionState, uid string) bool {
	for _, summary := range state.SubmitterAttemptHistory {
		if summary.PodUID == uid {
			return true
		}
	}
	return false
}

func submitterAttemptClosed(state kube.SessionState, uid string) bool {
	if index := attemptIndex(state.SubmitterAttempts, uid); index >= 0 {
		return state.SubmitterAttempts[index].LogCollectionClosed
	}
	return isCompactedSubmitterAttempt(state, uid)
}
