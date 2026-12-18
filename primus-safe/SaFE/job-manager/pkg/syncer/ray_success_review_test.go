package syncer

import (
	"context"
	"encoding/json"
	commonclient "github.com/HYGON-AI-DAS/SAFE/common/pkg/k8sclient"
	jobutils "github.com/HYGON-AI-DAS/SAFE/job-manager/pkg/utils"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"
	"net/http"
	"net/http/httptest"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"testing"
)

func reviewFixture() (*v1.Workload, *unstructured.Unstructured, *unstructured.Unstructured) {
	w := &v1.Workload{ObjectMeta: metav1.ObjectMeta{Name: "job", UID: "workload-uid"}}
	obj := &unstructured.Unstructured{Object: map[string]any{"metadata": map[string]any{"uid": "ray-uid"}, "status": map[string]any{"jobId": "submission-2", "rayClusterName": "cluster-2", "failed": int64(1)}}}
	session := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"mode": "Analysis", "jobKind": "RayJob", "workloadID": "job", "workloadUID": "workload-uid", "dispatch": "1", "pytorchJobUID": "ray-uid"}, "status": map[string]any{"state": map[string]any{"phase": "Sealed", "raySuccessReview": map[string]any{"version": int64(1), "submissionId": "submission-2", "rayClusterName": "cluster-2", "nativeRetries": int64(1), "complete": true, "hasFault": true}}}}}
	return w, obj, session
}
func TestRayReviewUsesFinalNativeAttemptAndCompleteDrain(t *testing.T) {
	cases := []struct {
		name            string
		path            []string
		value           any
		fault, complete bool
	}{
		{name: "currentFault", fault: true, complete: true},
		{name: "cleanRetry", path: []string{"status", "state", "raySuccessReview", "hasFault"}, value: false, complete: true},
		{name: "oldWorkload", path: []string{"spec", "workloadUID"}, value: "old"},
		{name: "oldDispatch", path: []string{"spec", "dispatch"}, value: "0"},
		{name: "oldRayUID", path: []string{"spec", "pytorchJobUID"}, value: "old"},
		{name: "oldSubmission", path: []string{"status", "state", "raySuccessReview", "submissionId"}, value: "submission-1"},
		{name: "oldCluster", path: []string{"status", "state", "raySuccessReview", "rayClusterName"}, value: "cluster-1"},
		{name: "oldCounter", path: []string{"status", "state", "raySuccessReview", "nativeRetries"}, value: int64(0)},
		{name: "stillDraining", path: []string{"status", "state", "phase"}, value: "Draining"},
		{name: "sourceIncomplete", path: []string{"status", "state", "raySuccessReview", "complete"}, value: false},
		{name: "pendingCommit", path: []string{"status", "state", "pendingTransaction"}, value: map[string]any{"epoch": int64(4)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, o, s := reviewFixture()
			if tc.path != nil {
				_ = unstructured.SetNestedField(s.Object, tc.value, tc.path...)
			}
			f, c := rayReviewDecision(w, o, s, 1)
			if f != tc.fault || c != tc.complete {
				t.Fatalf("fault=%v complete=%v", f, c)
			}
		})
	}
}

func TestRaySuccessReviewOnlySupplementsSuccessfulFaultyAttempt(t *testing.T) {
	for _, tc := range []struct {
		name, app, deployment string
		fault, complete       bool
		native, limit         int
		wantPhase             string
		wantFallback          bool
		wantReads             int
	}{
		{"falseSuccess", "SUCCEEDED", "Complete", true, true, 1, 3, string(v1.K8sFailed), true, 2},
		{"cleanAfterNativeRetry", "SUCCEEDED", "Complete", false, true, 1, 3, string(v1.K8sSucceeded), false, 2},
		{"nativeRetrying", "FAILED", "Retrying", true, true, 1, 3, string(v1.K8sSucceeded), false, 0},
		{"trainingRunning", "RUNNING", "Running", true, true, 1, 3, string(v1.K8sSucceeded), false, 0},
		{"nativeTerminalFailure", "FAILED", "Failed", true, true, 1, 1, string(v1.K8sSucceeded), false, 0},
		{"noRemaining", "SUCCEEDED", "Complete", true, true, 1, 1, string(v1.K8sFailed), false, 2},
		{"draining", "SUCCEEDED", "Complete", true, false, 1, 3, string(v1.K8sRunning), false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			w, obj, session := reviewFixture()
			w.Labels = map[string]string{v1.WorkloadDispatchCntLabel: "1"}
			w.Spec.MaxRetry = tc.limit
			w.Status.Phase = v1.WorkloadRunning
			ledger := jobutils.RayRetryBudget{Version: 1, Limit: tc.limit, Attempts: []jobutils.RayRetryAttempt{{Dispatch: 1, UID: "ray-uid", NativeLimit: tc.limit, NativeRetries: tc.native}}}
			raw, _ := json.Marshal(ledger)
			w.Annotations = map[string]string{jobutils.RayRetryAnnotation: string(raw)}
			scheme := runtime.NewScheme()
			_ = v1.AddToScheme(scheme)
			cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(w).Build()
			obj.SetAnnotations(map[string]string{jobutils.RaySuccessReviewAnnotation: "v1"})
			_ = unstructured.SetNestedField(obj.Object, tc.app, "status", "jobStatus")
			_ = unstructured.SetNestedField(obj.Object, tc.deployment, "status", "jobDeploymentStatus")
			_ = unstructured.SetNestedField(session.Object, tc.fault, "status", "state", "raySuccessReview", "hasFault")
			_ = unstructured.SetNestedField(session.Object, tc.complete, "status", "state", "raySuccessReview", "complete")
			session.SetAPIVersion("analysis.primus-safe.io/v1alpha1")
			session.SetKind("TrainingAnalysisSession")
			reads := 0
			server := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
				reads++
				resp.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(resp).Encode(session)
			}))
			defer server.Close()
			factory, err := commonclient.NewClientFactoryFromConfig(ctx, "test", &rest.Config{Host: server.URL}, commonclient.DisableInformer)
			if err != nil {
				t.Fatal(err)
			}
			m := &resourceMessage{uid: "ray-uid", namespace: "ns", dispatchCount: 1, gvk: schema.GroupVersionKind{Group: "ray.io", Version: "v1", Kind: "RayJob"}}
			r := &SyncerReconciler{Client: cli}
			status := &jobutils.K8sObjectStatus{Phase: string(v1.K8sSucceeded)}
			// Replayed diagnostics and controller sweeps must not create extra claims.
			for i := 0; i < 2; i++ {
				if err := r.reviewRaySuccess(ctx, &ClusterClientSets{dataClientFactory: factory}, m, w, obj, status); err != nil {
					t.Fatal(err)
				}
			}
			b, _ := jobutils.ReadRayRetryBudget(w)
			if status.Phase != tc.wantPhase || b.Attempts[0].Fallback != tc.wantFallback || len(b.Attempts) != 1 || b.Attempts[0].NativeRetries != tc.native || reads != tc.wantReads {
				t.Fatalf("phase=%s budget=%+v reads=%d", status.Phase, b, reads)
			}
		})
	}
}
