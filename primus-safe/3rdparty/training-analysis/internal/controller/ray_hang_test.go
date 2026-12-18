package controller

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
	"training-analysis/internal/config"
	"training-analysis/internal/kube"
	"training-analysis/internal/logsource"
	"training-analysis/internal/model"
)

func hangFixture(now time.Time) (model.WorkloadIdentity, kube.SessionState, model.SourceSummary) {
	pod := model.PodIdentity{Name: "submit", UID: "pod-1", Role: "submitter", ContainerName: "main", ContainerID: "docker://container-1", BatchJobUID: "batch-1", RaySubmissionID: "submission-1", Ready: true, PodPhase: "Running"}
	id := model.WorkloadIdentity{Namespace: "ns", JobName: "ray", PyTorchJobUID: "ray-1", JobKind: "RayJob", SubmissionMode: "K8sJobMode", RayRunning: true, RaySubmissionID: "submission-1", RayClusterName: "cluster-1", WorkloadID: "work", WorkloadUID: "work-1", Dispatch: "1", Pods: []model.PodIdentity{pod}}
	s := kube.SessionState{CurrentSubmitterAttemptUID: pod.UID, Phase: "Running"}
	s.EnsureMaps()
	syncRaySubmitterHang(id, &s, now)
	summary := model.SourceSummary{Partitions: 1, Capabilities: model.SourceCapabilities{SeqNoCursor: true, PrimaryRouting: true, StableSnapshot: true, IdentityFields: true}}
	return id, s, summary
}

func TestRayHangTwentyMinuteBoundaryAndDurableDedup(t *testing.T) {
	now := time.Date(2026, 11, 18, 8, 0, 0, 0, time.UTC)
	id, s, summary := hangFixture(now)
	if got := evaluateRaySubmitterHang(id, &s, summary, false, now.Add(20*time.Minute-time.Nanosecond)); len(got) != 0 {
		t.Fatal(got)
	}
	got := evaluateRaySubmitterHang(id, &s, summary, false, now.Add(20*time.Minute))
	if len(got) != 1 || got[0].Role != "submitter" || got[0].Category != "Hang" {
		t.Fatal(got)
	}
	s.RaySubmitterHang.EventEpoch = 8
	raw, _ := json.Marshal(s)
	var restored kube.SessionState
	_ = json.Unmarshal(raw, &restored)
	syncRaySubmitterHang(id, &restored, now.Add(21*time.Minute))
	if got := evaluateRaySubmitterHang(id, &restored, summary, false, now.Add(21*time.Minute)); len(got) != 0 {
		t.Fatal("replayed Hang", got)
	}
	if !restored.RaySubmitterHang.Since.Equal(now) {
		t.Fatal("restart reset timer")
	}
}

func TestRayHangOnlyCurrentContainerLogsResetTimer(t *testing.T) {
	now := time.Date(2026, 11, 18, 8, 0, 0, 0, time.UTC)
	id, s, summary := hangFixture(now)
	for _, r := range []model.LogRecord{
		{Role: "master", PodUID: "head", ContainerID: "h", EventTime: now.Add(19 * time.Minute)},
		{Role: "worker", PodUID: "worker", ContainerID: "w", EventTime: now.Add(19 * time.Minute)},
		{Role: "submitter", PodUID: "old-pod", ContainerID: "container-1", EventTime: now.Add(19 * time.Minute)},
		{Role: "submitter", PodUID: "pod-1", ContainerID: "old-container", EventTime: now.Add(19 * time.Minute)},
		{Role: "submitter", PodUID: "pod-1", ContainerID: "container-1", EventTime: now.Add(-time.Hour)},
	} {
		recordRaySubmitterHangActivity(&s, r, now.Add(19*time.Minute))
	}
	if got := evaluateRaySubmitterHang(id, &s, summary, false, now.Add(20*time.Minute)); len(got) != 1 {
		t.Fatal("unrelated logs hid Hang", got)
	}
	s.RaySubmitterHang.EventEpoch = 7
	recordRaySubmitterHangActivity(&s, model.LogRecord{Role: "submitter", PodUID: "pod-1", ContainerID: "container-1", EventTime: now.Add(20 * time.Minute)}, now.Add(20*time.Minute))
	if s.RaySubmitterHang.EventEpoch != 0 {
		t.Fatal("resumed logs kept stale action")
	}
	if got := evaluateRaySubmitterHang(id, &s, summary, false, now.Add(39*time.Minute)); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestRayHangResetsForReplacementAndSkipsInactiveJobs(t *testing.T) {
	now := time.Now().UTC()
	id, s, _ := hangFixture(now)
	id.Pods[0].ContainerID = "container-2"
	syncRaySubmitterHang(id, &s, now.Add(time.Minute))
	if !s.RaySubmitterHang.Since.Equal(now.Add(time.Minute)) {
		t.Fatal("container replacement inherited timer")
	}
	id.Pods[0].UID = "pod-2"
	s.CurrentSubmitterAttemptUID = "pod-2"
	syncRaySubmitterHang(id, &s, now.Add(2*time.Minute))
	if s.RaySubmitterHang.PodUID != "pod-2" {
		t.Fatal(s.RaySubmitterHang)
	}
	for _, kind := range []string{"retrying", "terminated", "orphan", "cleanup", "pytorch", "pending-pod"} {
		id, s, _ := hangFixture(now)
		switch kind {
		case "retrying":
			id.RayRunning = false
		case "terminated":
			id.Terminal = true
		case "orphan":
			id.Orphan = true
		case "cleanup":
			id.CleanupGeneration = "delete"
		case "pytorch":
			id.JobKind = "PyTorchJob"
		case "pending-pod":
			id.Pods[0].PodPhase = "Pending"
		}
		syncRaySubmitterHang(id, &s, now)
		if s.RaySubmitterHang != nil {
			t.Fatal(kind)
		}
	}
}

func TestRayHangPausesOnUnhealthyOrIncompleteSource(t *testing.T) {
	for _, kind := range []string{"capability", "backlog", "no-partitions", "rejected", "pending"} {
		now := time.Now().UTC()
		id, s, summary := hangFixture(now)
		degraded := false
		switch kind {
		case "capability":
			summary.Capabilities.IdentityFields = false
		case "backlog":
			summary.Backlog = true
		case "no-partitions":
			summary.Partitions = 0
		case "rejected":
			degraded = true
		case "pending":
			s.Pending = &kube.PendingTransaction{Epoch: 1}
		}
		later := now.Add(time.Hour)
		if got := evaluateRaySubmitterHang(id, &s, summary, degraded, later); len(got) != 0 || !s.RaySubmitterHang.CheckedAt.IsZero() || !s.RaySubmitterHang.Since.Equal(later) {
			t.Fatal(kind, got)
		}
	}
}

type hangRecordingStore struct {
	*submitterTestStore
	faults        []model.Observation
	invalidCommit bool
}

func (s *hangRecordingStore) CommitPage(_ context.Context, req kube.CommitRequest) (kube.SessionState, error) {
	for _, obs := range req.Observations {
		if obs.Rule == raySubmitterHangRule && req.State.RaySubmitterHang.EventEpoch != 0 {
			s.invalidCommit = true
		}
	}
	s.faults = append(s.faults, req.Observations...)
	state := req.ProposedState
	state.CommittedEpoch = req.State.CommittedEpoch + 1
	return state, nil
}

type hangSource struct {
	LogSource
	fail bool
}

func (s *hangSource) Consume(context.Context, model.WorkloadIdentity, map[string]model.PartitionCursor, logsource.PageSink) (model.SourceSummary, error) {
	if s.fail {
		return model.SourceSummary{}, errors.New("source unavailable")
	}
	_, _, summary := hangFixture(time.Now())
	return summary, nil
}
func TestRayHangControllerCommitsOneEventAndRecoversSourceSafely(t *testing.T) {
	now := time.Date(2026, 11, 18, 8, 0, 0, 0, time.UTC)
	id, _, _ := hangFixture(now)
	pod := id.Pods[0]
	pod.CreatedAt = now
	store := &hangRecordingStore{submitterTestStore: &submitterTestStore{identity: id, submitters: []model.PodIdentity{pod}, slots: map[string]kube.SlotRecord{pod.UID: {Identity: pod}}}}
	source := &hangSource{}
	c := New(config.Config{MaxPodIncarnations: 1000, DrainSilence: time.Minute}, store, source, submitterTestParser{}, "test")
	c.now = func() time.Time { return now }
	if err := c.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	now = now.Add(20 * time.Minute)
	if err := c.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.faults) != 1 || store.state.RaySubmitterHang.EventEpoch == 0 || store.state.RaySubmitterHang.EventEpoch > store.state.CommittedEpoch {
		t.Fatalf("faults=%v state=%+v", store.faults, store.state)
	}
	if store.invalidCommit {
		t.Fatal("uncommitted decision leaked into the rollback baseline")
	}
	now = now.Add(time.Minute)
	if err := c.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.faults) != 1 {
		t.Fatal("duplicate Hang", store.faults)
	}
	source.fail = true
	now = now.Add(time.Minute)
	_ = c.Tick(context.Background())
	if store.state.RaySubmitterHang.EventEpoch != 0 || !store.state.RaySubmitterHang.CheckedAt.IsZero() {
		t.Fatal("outage left actionable Hang")
	}
}
