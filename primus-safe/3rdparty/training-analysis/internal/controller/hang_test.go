package controller

import (
	"testing"
	"time"

	"training-analysis/internal/kube"
	"training-analysis/internal/model"
)

func TestHangAtTwentyMinutesForMasterAndLastWorkerOnly(t *testing.T) {
	now := time.Date(2026, 8, 27, 12, 0, 0, 0, time.UTC)
	ready := now.Add(-21 * time.Minute)
	identity := model.WorkloadIdentity{PyTorchJobUID: "job", Dispatch: "1", DispatchStart: ready, Pods: []model.PodIdentity{
		{Name: "master-0", UID: "master-uid", Role: "master", Ready: true, ReadySince: ready, ContainerID: "m"},
		{Name: "worker-0", UID: "worker-0-uid", Role: "worker", ReplicaIndex: 0, Ready: true, ReadySince: ready, ContainerID: "w0"},
		{Name: "worker-1", UID: "worker-1-uid", Role: "worker", ReplicaIndex: 1, Ready: true, ReadySince: ready, ContainerID: "w1"},
	}}
	state := kube.SessionState{LastActivityAt: map[string]time.Time{}, HangEmitted: map[string]bool{}}
	got := evaluateHang(identity, state, now, 20*time.Minute)
	if len(got) != 2 || got[0].Pod != "master-0" || got[1].Pod != "worker-1" {
		t.Fatalf("unexpected targets: %#v", got)
	}
}

func TestNewActivityPreventsHang(t *testing.T) {
	now := time.Date(2026, 8, 27, 12, 0, 0, 0, time.UTC)
	identity := model.WorkloadIdentity{PyTorchJobUID: "job", Dispatch: "1", DispatchStart: now.Add(-time.Hour), Pods: []model.PodIdentity{{Name: "master-0", UID: "master-uid", Role: "master", Ready: true, ReadySince: now.Add(-time.Hour), ContainerID: "m"}}}
	state := kube.SessionState{LastActivityAt: map[string]time.Time{"master-uid": now.Add(-19 * time.Minute)}, HangEmitted: map[string]bool{}}
	if got := evaluateHang(identity, state, now, 20*time.Minute); len(got) != 0 {
		t.Fatalf("unexpected hang: %#v", got)
	}
}

func hex64(value string) string {
	const digits = "0123456789abcdef"
	result := make([]byte, 64)
	for i := range result {
		result[i] = digits[(int(value[0])+i)%len(digits)]
	}
	return string(result)
}
