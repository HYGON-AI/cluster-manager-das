package controller

import (
	"fmt"
	"testing"
	"time"
	"training-analysis/internal/kube"
	"training-analysis/internal/model"
)

func verlObservation(kind, process string, step float64, at time.Time) model.Observation {
	return model.Observation{MetricContext: model.MetricContext{Framework: "verl", MetricKind: kind, Component: "TaskRunnerV1", Process: process}, PodUID: "pod", ContainerID: "container", Role: "submitter", EventTime: at, Metrics: map[string]float64{"step": step}, EvidenceID: fmt.Sprint(step)}
}

func TestVerlSnapshotsSeparateKindsAndProcesses(t *testing.T) {
	state := kube.SessionState{}
	now := time.Now()
	for _, kind := range []string{"train", "eval", "queue_operation", "storage_operation"} {
		storeVerlMetric(&state, verlObservation(kind, "pid=1", 7, now))
	}
	storeVerlMetric(&state, verlObservation("storage_operation", "pid=2", 7, now))
	storeVerlMetric(&state, verlObservation("train", "pid=1", 8, now.Add(time.Second)))
	storeVerlMetric(&state, verlObservation("train", "pid=1", 6, now.Add(2*time.Second)))
	if len(state.Metrics) != 5 {
		t.Fatalf("snapshots=%d", len(state.Metrics))
	}
	for _, m := range state.Metrics {
		if m.MetricKind == "train" && m.Values["step"] != 8 {
			t.Fatal("train regressed")
		}
		if m.MetricKind == "eval" && m.Values["step"] != 7 {
			t.Fatal("eval overwritten")
		}
	}
}

func TestVerlCheckpointMergesEitherOrderAndNeverAcrossSteps(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		state := kube.SessionState{}
		start := verlObservation("checkpoint", "pid=1", 713, time.Now())
		start.CheckpointPath = "/ckpts/global_step_713"
		duration := verlObservation("checkpoint", "pid=1", 713, start.EventTime.Add(time.Second))
		duration.Metrics["timing_s/save_checkpoint"] = 1.2
		if reverse {
			storeVerlMetric(&state, duration)
			storeVerlMetric(&state, start)
		} else {
			storeVerlMetric(&state, start)
			storeVerlMetric(&state, duration)
		}
		for _, m := range state.Metrics {
			if m.CheckpointPath != start.CheckpointPath || m.Values["timing_s/save_checkpoint"] != 1.2 {
				t.Fatalf("bad merge: %+v", m)
			}
		}
		storeVerlMetric(&state, verlObservation("checkpoint", "pid=1", 714, start.EventTime.Add(2*time.Second)))
		for _, m := range state.Metrics {
			if m.CheckpointPath != "" || len(m.Values) != 1 {
				t.Fatalf("cross-step contamination: %+v", m)
			}
		}
	}
}

func TestVerlSnapshotsBoundedAndLegacyPreserved(t *testing.T) {
	state := kube.SessionState{Metrics: map[string]model.MetricSnapshot{"master-0": {Values: map[string]float64{"iteration": 1}}}}
	for i := 0; i < 100; i++ {
		storeVerlMetric(&state, verlObservation("queue_operation", fmt.Sprint(i), 1, time.Now()))
	}
	if len(state.Metrics) > maxVerlSnapshots+1 {
		t.Fatal("unbounded snapshots")
	}
	if _, ok := state.Metrics["master-0"]; !ok {
		t.Fatal("legacy removed")
	}
}
