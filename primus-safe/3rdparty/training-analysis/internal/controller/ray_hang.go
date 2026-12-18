package controller

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"training-analysis/internal/displaytime"
	"training-analysis/internal/kube"
	"training-analysis/internal/model"
)

const raySubmitterHangRule = "ray-submitter-log-hang"
const raySubmitterHangThreshold = 20 * time.Minute

func containerEpoch(id string) string {
	id = strings.TrimSpace(id)
	if i := strings.Index(id, "://"); i >= 0 {
		return id[i+3:]
	}
	return id
}

func syncRaySubmitterHang(identity model.WorkloadIdentity, state *kube.SessionState, now time.Time) {
	if identity.JobKind != "RayJob" || identity.SubmissionMode != "K8sJobMode" || !identity.RayRunning ||
		identity.Terminal || identity.Orphan || identity.CleanupGeneration != "" {
		state.RaySubmitterHang = nil
		return
	}
	var pod *model.PodIdentity
	for i := range identity.Pods {
		p := &identity.Pods[i]
		if p.UID == state.CurrentSubmitterAttemptUID && p.Role == "submitter" && p.PodPhase == "Running" &&
			p.TerminatedAt == nil && p.Ready && p.ContainerName != "" && p.ContainerID != "" &&
			p.BatchJobUID != "" && p.RaySubmissionID == identity.RaySubmissionID {
			pod = p
			break
		}
	}
	if pod == nil {
		state.RaySubmitterHang = nil
		return
	}
	h := state.RaySubmitterHang
	if h == nil || h.PodUID != pod.UID || h.ContainerID != containerEpoch(pod.ContainerID) ||
		h.SubmissionID != identity.RaySubmissionID || h.RayClusterName != identity.RayClusterName || h.NativeRetries != identity.RayNativeRetries {
		state.RaySubmitterHang = &kube.RaySubmitterHangState{
			Version: 1, PodUID: pod.UID, PodName: pod.Name, ContainerName: pod.ContainerName,
			ContainerID: containerEpoch(pod.ContainerID), BatchJobUID: pod.BatchJobUID,
			SubmissionID: identity.RaySubmissionID, RayClusterName: identity.RayClusterName,
			NativeRetries: identity.RayNativeRetries, ThresholdSeconds: 1200, Since: now,
		}
	}
}

func recordRaySubmitterHangActivity(state *kube.SessionState, record model.LogRecord, now time.Time) {
	h := state.RaySubmitterHang
	if h == nil || record.Role != "submitter" || record.PodUID != h.PodUID ||
		containerEpoch(record.ContainerID) != h.ContainerID || record.EventTime.After(now.Add(time.Minute)) {
		return
	}
	// Historical backfill and replay must not turn an old log into fresh activity.
	if record.EventTime.After(h.LastLogAt) {
		h.LastLogAt = record.EventTime
		if !record.EventTime.Before(h.Since) {
			h.EventEpoch = 0
		}
	}
}

func suppressRaySubmitterHang(state *kube.SessionState, now time.Time) {
	if h := state.RaySubmitterHang; h != nil {
		h.Since, h.CheckedAt, h.EventEpoch = now, time.Time{}, 0
	}
}

func evaluateRaySubmitterHang(identity model.WorkloadIdentity, state *kube.SessionState, summary model.SourceSummary, degraded bool, now time.Time) []model.Observation {
	h := state.RaySubmitterHang
	if h == nil {
		return nil
	}
	if !summary.Capabilities.CursorReady() || summary.Backlog || summary.Partitions == 0 || degraded || state.Pending != nil {
		suppressRaySubmitterHang(state, now)
		return nil
	}
	h.CheckedAt = now
	base := h.Since
	if h.LastLogAt.After(base) {
		base = h.LastLogAt
	}
	if base.IsZero() || now.Sub(base) < raySubmitterHangThreshold || h.EventEpoch != 0 {
		return nil
	}
	var pod *model.PodIdentity
	for i := range identity.Pods {
		if identity.Pods[i].UID == h.PodUID {
			pod = &identity.Pods[i]
			break
		}
	}
	if pod == nil {
		return nil
	}
	eventTime := base.Add(raySubmitterHangThreshold)
	digest := sha256.Sum256([]byte(identity.WorkloadUID + "\x00" + identity.Dispatch + "\x00" + identity.PyTorchJobUID + "\x00" + h.PodUID + "\x00" + h.ContainerID + "\x00" + base.Format(time.RFC3339Nano)))
	return []model.Observation{{
		EvidenceID: hex.EncodeToString(digest[:]), Rule: raySubmitterHangRule, Category: "Hang", Severity: "Critical",
		EventTime: eventTime, Message: fmt.Sprintf("RayJobHangTimeout: current submitter %s has no new stdout/stderr for 1200 seconds; last activity %s", h.PodName, displaytime.Format(base)),
		Pod: h.PodName, PodUID: h.PodUID, ContainerID: h.ContainerID, Node: pod.Node, Role: "submitter", ReplicaIndex: pod.ReplicaIndex,
	}}
}

func rejectedTotal(state kube.SessionState) int {
	total := 0
	for _, count := range state.RejectedDocuments {
		total += count
	}
	return total
}
