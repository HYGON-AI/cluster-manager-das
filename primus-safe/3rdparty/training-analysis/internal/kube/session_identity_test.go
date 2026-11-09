package kube

import (
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"training-analysis/internal/model"
)

func testSessionIdentity(jobKind string) model.WorkloadIdentity {
	return model.WorkloadIdentity{
		Namespace:     "training",
		JobName:       "job-1",
		PyTorchJobUID: "job-uid-1",
		JobKind:       jobKind,
		WorkloadID:    "workload-1",
		WorkloadUID:   "workload-uid-1",
		Dispatch:      "1",
		DispatchStart: time.Date(2026, 9, 29, 0, 0, 0, 0, time.UTC),
	}
}

func TestRayJobSessionIdentitySurvivesLegacyCRD(t *testing.T) {
	identity := testSessionIdentity("RayJob")
	name := SessionName(identity)
	object := sessionObject(name, identity)

	if got, _, _ := unstructured.NestedString(object.Object, "spec", "jobKind"); got != "RayJob" {
		t.Fatalf("session spec jobKind=%q, want RayJob", got)
	}
	if got := object.GetLabels()[jobKindLabel]; got != "RayJob" {
		t.Fatalf("session job kind label=%q, want RayJob", got)
	}

	// Simulate the pre-RayJob CRD, which pruned spec.jobKind. The label keeps
	// the kind available to orphan-session recovery.
	delete(object.Object["spec"].(map[string]any), "jobKind")
	if err := validateSessionObject(object, identity, name); err != nil {
		t.Fatalf("legacy RayJob session rejected: %v", err)
	}
	recovered, err := identityFromSession(object)
	if err != nil {
		t.Fatalf("recover legacy RayJob identity: %v", err)
	}
	if recovered.JobKind != "RayJob" {
		t.Fatalf("recovered job kind=%q, want RayJob", recovered.JobKind)
	}

	// A legacy object may predate the fallback label as well. A live RayJob
	// identity is still accepted; LoadOrCreateSession repairs the label.
	delete(object.GetLabels(), jobKindLabel)
	if err := validateSessionObject(object, identity, name); err != nil {
		t.Fatalf("legacy RayJob without kind metadata rejected: %v", err)
	}
}

func TestPyTorchJobSessionKeepsLegacyEmptyKind(t *testing.T) {
	identity := testSessionIdentity("")
	name := SessionName(identity)
	object := sessionObject(name, identity)
	if err := validateSessionObject(object, identity, name); err != nil {
		t.Fatalf("PyTorchJob session rejected: %v", err)
	}
	if _, found := object.GetLabels()[jobKindLabel]; found {
		t.Fatal("legacy PyTorchJob should not require a job kind label")
	}
}
