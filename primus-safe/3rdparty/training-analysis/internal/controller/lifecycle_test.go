package controller

import (
	"testing"
	"time"

	"training-analysis/internal/config"
	"training-analysis/internal/kube"
	"training-analysis/internal/model"
)

func TestDrainingUsesIndependentFiveMinuteSilenceTimer(t *testing.T) {
	now := time.Date(2026, 8, 31, 8, 0, 0, 0, time.UTC)
	controller := &Controller{config: config.Config{DrainSilence: 5 * time.Minute}}
	state := kube.SessionState{Phase: "Draining", PartitionCursors: map[string]model.PartitionCursor{"u/0": {CommittedSeqNo: 8}}}
	controller.maybeSeal(&state, now, false)
	if state.Phase != "Draining" || state.DrainQuietSince == nil {
		t.Fatalf("first quiet observation must start drain timer: %#v", state)
	}
	controller.maybeSeal(&state, now.Add(4*time.Minute+59*time.Second), false)
	if state.Phase != "Draining" {
		t.Fatalf("sealed before five minutes")
	}
	controller.maybeSeal(&state, now.Add(5*time.Minute), false)
	if state.Phase != "Sealed" || state.SealedAt == nil || !state.PartitionCursors["u/0"].Retired {
		t.Fatalf("drain did not seal/retire atomically: %#v", state)
	}
}

func TestNewTerminalLogResetsDrainTimer(t *testing.T) {
	now := time.Date(2026, 8, 31, 8, 0, 0, 0, time.UTC)
	controller := &Controller{config: config.Config{DrainSilence: 5 * time.Minute}}
	old := now.Add(-10 * time.Minute)
	state := kube.SessionState{Phase: "Draining", DrainQuietSince: &old, PartitionCursors: map[string]model.PartitionCursor{}}
	controller.maybeSeal(&state, now, true)
	if state.Phase != "Draining" || state.DrainQuietSince == nil || !state.DrainQuietSince.Equal(now) {
		t.Fatalf("new terminal log must reset quiet timer: %#v", state)
	}
}

func TestPodCapacityIsBoundedAndAllowsReplacement(t *testing.T) {
	if got := podCapacity(4, 20000); got != 204 {
		t.Fatalf("capacity=%d, want 204", got)
	}
	if got := podCapacity(10000, 20000); got != 20000 {
		t.Fatalf("capacity=%d, want hard max", got)
	}
}
