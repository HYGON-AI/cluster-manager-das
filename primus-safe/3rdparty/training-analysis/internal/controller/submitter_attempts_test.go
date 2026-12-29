package controller

import (
	"testing"
	"time"

	"training-analysis/internal/config"
	"training-analysis/internal/kube"
	"training-analysis/internal/model"
)

func TestSubmitterAttemptGraceDoesNotCloseRunningPodAndExtendsAfterLogs(t *testing.T) {
	started := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	attempt := newSubmitterAttempt(model.PodIdentity{UID: "pod-a", Role: "submitter", PodPhase: "Running"}, started, nil)
	state := kube.SessionState{SubmitterAttempts: []kube.SubmitterAttempt{attempt}}
	closeExpiredSubmitterAttempts(&state, started.Add(10*time.Minute))
	if state.SubmitterAttempts[0].LogCollectionClosed {
		t.Fatal("running Pod quiet period must not close collection")
	}

	markSubmitterTerminated(&state.SubmitterAttempts[0], started, started)
	recordSubmitterLogActivity(&state, "pod-a", started.Add(90*time.Second))
	if got, want := state.SubmitterAttempts[0].QuietDeadline, started.Add(210*time.Second); got == nil || !got.Equal(want) {
		t.Fatalf("quiet deadline should extend after a consumed log: got=%v want=%v", got, want)
	}
	recordSubmitterLogActivity(&state, "pod-a", started.Add(4*time.Minute+40*time.Second))
	if got, want := state.SubmitterAttempts[0].QuietDeadline, started.Add(5*time.Minute); got == nil || !got.Equal(want) {
		t.Fatalf("quiet deadline must not exceed hard deadline: got=%v want=%v", got, want)
	}
	closeExpiredSubmitterAttempts(&state, started.Add(5*time.Minute))
	if !state.SubmitterAttempts[0].LogCollectionClosed {
		t.Fatal("hard deadline should close the attempt")
	}
}

func TestSubmitterMetricBelongsOnlyToCurrentAttempt(t *testing.T) {
	if isCurrentSubmitterMetric("submitter", "pod-a", "pod-b") {
		t.Fatal("old attempt metric must not overwrite current attempt")
	}
	if !isCurrentSubmitterMetric("submitter", "pod-b", "pod-b") {
		t.Fatal("current attempt metric should be accepted")
	}
	if !isCurrentSubmitterMetric("worker", "pod-worker", "pod-b") {
		t.Fatal("non-submitter metric should not be gated by submitter UID")
	}
}

func TestNewSubmitterMetricTakesOwnershipEvenIfItsEventTimeIsEarlier(t *testing.T) {
	now := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	pod := model.PodIdentity{Name: "submitter-b", UID: "pod-b", Role: "submitter", ContainerID: "containerd://b"}
	state := kube.SessionState{CurrentSubmitterAttemptUID: "pod-b", Metrics: map[string]model.MetricSnapshot{
		"submitter-0": {Pod: "submitter-a", PodUID: "pod-a", AttemptUID: "pod-a", EventTime: now.Add(time.Hour)},
	}}
	identity := model.WorkloadIdentity{JobKind: "RayJob", SubmissionMode: "K8sJobMode", Pods: []model.PodIdentity{pod}}
	observations := []model.Observation{{Rule: "training-metrics", EventTime: now, Pod: pod.Name, PodUID: pod.UID, ContainerID: pod.ContainerID, Role: "submitter", Metrics: map[string]float64{"train/step": 1}}}
	controller := &Controller{}
	faults := controller.consumeParserResults(identity, &state, observations, map[string]kube.SlotRecord{pod.UID: {Identity: pod}})
	if len(faults) != 0 {
		t.Fatalf("metric observation must not become a fault: %v", faults)
	}
	got := state.Metrics["submitter-0"]
	if got.AttemptUID != pod.UID || got.PodUID != pod.UID || got.Values["train/step"] != 1 {
		t.Fatalf("new attempt did not take metric ownership: %+v", got)
	}
}

func TestSubmitterAttemptLimitUsesNestedRetryBudgetsAndGlobalCap(t *testing.T) {
	pod := model.PodIdentity{BatchJobBackoffLimit: 6}
	if got := submitterAttemptLimit(pod, 2, 50); got != 21 {
		t.Fatalf("got %d, want 21", got)
	}
	if got := submitterAttemptLimit(pod, 20, 50); got != 50 {
		t.Fatalf("got %d, want global cap 50", got)
	}
}

func TestClosedSubmitterAttemptCompactsAndRejectsLateLogs(t *testing.T) {
	state := kube.SessionState{SubmitterAttempts: []kube.SubmitterAttempt{{
		Pod: model.PodIdentity{UID: "pod-a", Name: "submitter-a"}, Phase: "Terminated", LogCollectionClosed: true,
	}}}
	compactClosedSubmitterAttempts(&state)
	if len(state.SubmitterAttempts) != 0 || len(state.SubmitterAttemptHistory) != 1 {
		t.Fatalf("closed attempt was not compacted: attempts=%d history=%d", len(state.SubmitterAttempts), len(state.SubmitterAttemptHistory))
	}
	if !submitterAttemptClosed(state, "pod-a") {
		t.Fatal("compacted UID must remain closed to late logs")
	}
}

func TestNewAttemptCanReplaceOldTerminalAttemptAtDynamicLimit(t *testing.T) {
	now := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	podA := model.PodIdentity{Name: "submitter-a", UID: "pod-a", Role: "submitter", PodPhase: "Running", BatchJobBackoffLimit: 0, CreatedAt: now}
	podB := model.PodIdentity{Name: "submitter-b", UID: "pod-b", Role: "submitter", PodPhase: "Running", BatchJobBackoffLimit: 0, CreatedAt: now.Add(time.Minute)}
	state := kube.SessionState{CurrentSubmitterAttemptUID: "pod-a", SubmitterAttempts: []kube.SubmitterAttempt{{Pod: podA, Phase: "Running"}}}
	state.EnsureMaps()
	controller := &Controller{config: config.Config{MaxSubmitterAttempts: 1}}
	identity := model.WorkloadIdentity{RayJobBackoffLimit: 0}
	if err := controller.syncSubmitterAttempts(&state, identity, []model.PodIdentity{podA, podB}, []model.PodIdentity{podA, podB}, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if state.CurrentSubmitterAttemptUID != "pod-b" || len(state.SubmitterAttempts) != 1 || state.SubmitterAttempts[0].Pod.UID != "pod-b" {
		t.Fatalf("new attempt was not accepted at cap: current=%q attempts=%+v", state.CurrentSubmitterAttemptUID, state.SubmitterAttempts)
	}
	if len(state.SubmitterAttemptHistory) != 1 || state.SubmitterAttemptHistory[0].PodUID != "pod-a" {
		t.Fatalf("evicted terminal attempt summary missing: %+v", state.SubmitterAttemptHistory)
	}
}

func TestInferredTerminationCanBeReplacedByPodTerminationTime(t *testing.T) {
	now := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	attempt := kube.SubmitterAttempt{Pod: model.PodIdentity{UID: "pod-a", Role: "submitter"}}
	markSubmitterTerminatedAt(&attempt, now, now, true)
	actualTermination := now.Add(-time.Minute)
	markSubmitterTerminatedAt(&attempt, actualTermination, now.Add(10*time.Second), false)
	if attempt.TerminationTimeInferred || attempt.TerminatedAt == nil || !attempt.TerminatedAt.Equal(actualTermination) {
		t.Fatalf("exact Pod termination time did not replace inference: %+v", attempt)
	}
	if want := actualTermination.Add(submitterHardGrace); attempt.HardDeadline == nil || !attempt.HardDeadline.Equal(want) {
		t.Fatalf("hard deadline must use exact termination time: got=%v want=%v", attempt.HardDeadline, want)
	}
}

func TestLegacyCurrentMetricGetsAttemptUIDOnlyForMatchingPod(t *testing.T) {
	now := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	pod := model.PodIdentity{Name: "submitter-a", UID: "pod-a", Role: "submitter", ContainerName: "submitter", ContainerID: "containerd://a", CreatedAt: now}
	state := kube.SessionState{
		SubmitterBackfillPodUID: "pod-a",
		Metrics: map[string]model.MetricSnapshot{
			"submitter-0": {Pod: pod.Name, PodUID: pod.UID, Role: "submitter", EventTime: now},
		},
	}
	state.EnsureMaps()
	controller := &Controller{config: config.Config{MaxSubmitterAttempts: 50}}
	if err := controller.syncSubmitterAttempts(&state, model.WorkloadIdentity{}, []model.PodIdentity{pod}, []model.PodIdentity{pod}, now); err != nil {
		t.Fatal(err)
	}
	if got := state.Metrics["submitter-0"].AttemptUID; got != pod.UID {
		t.Fatalf("legacy current metric attribution = %q, want %q", got, pod.UID)
	}
}
