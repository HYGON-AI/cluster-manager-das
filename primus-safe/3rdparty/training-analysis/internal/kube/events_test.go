package kube

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"training-analysis/internal/model"
)

func TestTenThousandPodsAggregateIntoOneBoundedPayload(t *testing.T) {
	const podCount = 10000
	now := time.Date(2026, 8, 31, 8, 0, 0, 0, time.UTC)
	component := make([]intervalNode, 0, podCount)
	slots := make(map[string]SlotRecord, podCount)
	for i := 0; i < podCount; i++ {
		uid := fmt.Sprintf("pod-%05d", i)
		shard := i / model.DefaultPodsPerShard
		slot := i % model.DefaultPodsPerShard
		ref := model.PodSlotRef{ShardName: fmt.Sprintf("shard-%03d", shard), ShardUID: fmt.Sprintf("shard-uid-%03d", shard), MappingUID: fmt.Sprintf("mapping-%03d", shard), MappingGeneration: 200, Slot: slot}
		observation := model.Observation{EvidenceID: fmt.Sprintf("evidence-%05d", i), Rule: "nccl-timeout", Category: "CollectiveTimeout", Severity: "Critical", EventTime: now, Message: "collective timeout", Pod: fmt.Sprintf("job-worker-%d", i), PodUID: uid, Node: fmt.Sprintf("node-%04d", i/8), Role: "worker", PodRef: &ref}
		component = append(component, intervalNode{obs: &observation, first: now, last: now})
		slots[uid] = SlotRecord{Identity: model.PodIdentity{Name: observation.Pod, UID: uid, Node: observation.Node, Role: "worker"}, Ref: ref}
	}
	payload, err := (&Client{}).mergeComponent(component, 1, slots, now)
	if err != nil {
		t.Fatal(err)
	}
	if payload.AffectedPodCount != podCount || payload.Occurrences != podCount {
		t.Fatalf("pods=%d occurrences=%d", payload.AffectedPodCount, payload.Occurrences)
	}
	if len(payload.PodBitmaps) != 50 {
		t.Fatalf("bitmap shards=%d, want 50", len(payload.PodBitmaps))
	}
	if len(payload.Samples) != model.MaxEventSamples {
		t.Fatalf("samples=%d, want %d", len(payload.Samples), model.MaxEventSamples)
	}
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) >= model.MaxObjectBytes {
		t.Fatalf("payload is %d bytes, must be below %d", len(data), model.MaxObjectBytes)
	}
}

func TestEpisodeIntervalDistanceIsRollingNotFixedBucket(t *testing.T) {
	base := time.Date(2026, 8, 31, 8, 0, 0, 0, time.UTC)
	if got := intervalDistance(base, base, base.Add(5*time.Minute), base.Add(5*time.Minute)); got != 5*time.Minute {
		t.Fatalf("distance=%s", got)
	}
	if got := intervalDistance(base, base.Add(4*time.Minute), base.Add(3*time.Minute), base.Add(7*time.Minute)); got != 0 {
		t.Fatalf("overlapping intervals distance=%s", got)
	}
}
