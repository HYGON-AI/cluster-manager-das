package controller

import (
	"encoding/json"
	"fmt"
	"testing"
	"training-analysis/internal/kube"
	"training-analysis/internal/model"
)

func TestRayReviewDeduplicatesNodesRulesAndReplay(t *testing.T) {
	id := model.WorkloadIdentity{JobKind: "RayJob", RaySubmissionID: "submission-1", RayClusterName: "cluster-1"}
	state := kube.SessionState{}
	c := &Controller{}
	slots := map[string]kube.SlotRecord{}
	observations := []model.Observation{}
	for i := 0; i < 200; i++ {
		uid := fmt.Sprint(i)
		slots[uid] = kube.SlotRecord{Identity: model.PodIdentity{UID: uid, Role: "worker", RayClusterName: "cluster-1"}}
		observations = append(observations, model.Observation{PodUID: uid, Rule: fmt.Sprintf("fault-%d", i%4)})
	}
	got := c.consumeParserResults(id, &state, observations, slots)
	if len(got) != 200 || state.RaySuccessReview == nil || !state.RaySuccessReview.HasFault {
		t.Fatal("fault notifications or shared verdict lost")
	}
	// A controller restart and duplicate log batches preserve one bounded verdict.
	data, _ := json.Marshal(state)
	var restored kube.SessionState
	_ = json.Unmarshal(data, &restored)
	c.consumeParserResults(id, &restored, observations, slots)
	if !restored.RaySuccessReview.HasFault || restored.RaySuccessReview.Complete {
		t.Fatal(restored.RaySuccessReview)
	}
	id.RaySubmissionID = "submission-2"
	id.RayClusterName = "cluster-2"
	id.RayNativeRetries = 1
	prepareRaySuccessReview(id, &restored)
	c.consumeParserResults(id, &restored, observations, slots)
	if restored.RaySuccessReview.HasFault || restored.RaySuccessReview.NativeRetries != 1 {
		t.Fatal("old native attempt poisoned new attempt")
	}
	recordRayReviewFault(id, &restored, model.PodIdentity{Role: "submitter", RaySubmissionID: "submission-1"})
	if restored.RaySuccessReview.HasFault {
		t.Fatal("delayed submitter fault crossed attempts")
	}
	recordRayReviewFault(id, &restored, model.PodIdentity{Role: "submitter", RaySubmissionID: "submission-2"})
	if !restored.RaySuccessReview.HasFault {
		t.Fatal("new attempt fault ignored")
	}
}

func TestRayReviewRequiresExactPodAttribution(t *testing.T) {
	id := model.WorkloadIdentity{JobKind: "RayJob", RaySubmissionID: "new", RayClusterName: "new-cluster"}
	state := kube.SessionState{}
	for _, p := range []model.PodIdentity{{Role: "worker"}, {Role: "submitter"}, {Role: "worker", RayClusterName: "old"}, {Role: "submitter", RaySubmissionID: "old"}} {
		recordRayReviewFault(id, &state, p)
		if state.RaySuccessReview.HasFault {
			t.Fatal("unattributed fault accepted")
		}
	}
	for _, p := range []model.PodIdentity{{Role: "master", RayClusterName: "new-cluster"}, {Role: "worker", RayClusterName: "new-cluster"}, {Role: "submitter", RaySubmissionID: "new"}} {
		state.RaySuccessReview.HasFault = false
		recordRayReviewFault(id, &state, p)
		if !state.RaySuccessReview.HasFault {
			t.Fatal("current fault ignored")
		}
	}
}
