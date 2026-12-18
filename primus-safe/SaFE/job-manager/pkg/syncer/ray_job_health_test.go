/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */
package syncer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	commonclient "github.com/HYGON-AI-DAS/SAFE/common/pkg/k8sclient"
	commonworkload "github.com/HYGON-AI-DAS/SAFE/common/pkg/workload"
	jobutils "github.com/HYGON-AI-DAS/SAFE/job-manager/pkg/utils"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"
)

func TestRayJobAbsent(t *testing.T) {
	for _, tc := range []struct {
		name, body      string
		absent, invalid bool
	}{
		{"empty", `[]`, true, false},
		{"submission", `[{"submission_id":"wanted","status":"RUNNING"}]`, false, false},
		{"jobID", `[{"job_id":"wanted"}]`, false, false},
		{"other", `[{"submission_id":"other"}]`, true, false},
		{"completed", `[{"submission_id":"wanted","status":"SUCCEEDED"}]`, false, false},
		{"null", `null`, false, true},
		{"error", `{"error":"not ready"}`, false, true},
		{"partial", `[{`, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			absent, err := rayJobAbsent([]byte(tc.body), "wanted")
			if (err != nil) != tc.invalid || absent != tc.absent {
				t.Fatalf("absent=%v error=%v", absent, err)
			}
		})
	}
}

func TestRayLostCleanupGuardsAndUIDPrecondition(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		phase                 v1.WorkloadPhase
		attempt               int
		oldReason, wantDelete bool
	}{
		{"currentFailed", v1.WorkloadFailed, 1, false, true},
		{"running", v1.WorkloadRunning, 1, false, false},
		{"succeeded", v1.WorkloadSucceeded, 1, false, false},
		{"staleDispatch", v1.WorkloadFailed, 2, false, false},
		{"oldFailure", v1.WorkloadFailed, 1, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deleted := false
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Method != http.MethodDelete || req.URL.Path != "/apis/ray.io/v1/namespaces/ns/rayjobs/job" {
					t.Errorf("unexpected delete %s %s", req.Method, req.URL.Path)
				}
				var opts metav1.DeleteOptions
				if err := json.NewDecoder(req.Body).Decode(&opts); err != nil {
					t.Error(err)
				}
				if opts.Preconditions == nil || opts.Preconditions.UID == nil || *opts.Preconditions.UID != "current-ray-uid" {
					t.Error("missing exact UID deletion precondition")
				}
				if opts.PropagationPolicy == nil || *opts.PropagationPolicy != metav1.DeletePropagationForeground {
					t.Error("missing foreground resource cleanup")
				}
				deleted = true
				w.Header().Set("Content-Type", "application/json")
				w.Write([]byte(`{"apiVersion":"v1","kind":"Status","status":"Success","code":200}`))
			}))
			defer server.Close()
			factory, err := commonclient.NewClientFactoryFromConfig(context.Background(), "cleanup", &rest.Config{Host: server.URL}, commonclient.DisableInformer)
			if err != nil {
				t.Fatal(err)
			}
			workload := &v1.Workload{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{v1.WorkloadDispatchCntLabel: "1"}}}
			workload.Status.Phase = tc.phase
			reason := commonworkload.GenerateDispatchReason(1)
			if tc.oldReason {
				reason = commonworkload.GenerateDispatchReason(0)
			}
			workload.Status.Conditions = []metav1.Condition{{Type: string(v1.K8sFailed), Reason: reason, Message: rayDriverLost + "test"}}
			message := &resourceMessage{name: "job", namespace: "ns", uid: "current-ray-uid", dispatchCount: tc.attempt, gvk: schema.GroupVersionKind{Group: "ray.io", Version: "v1", Kind: "RayJob"}}
			if err := cleanupLostRayJob(context.Background(), &ClusterClientSets{dataClientFactory: factory}, message, workload); err != nil {
				t.Fatal(err)
			}
			if deleted != tc.wantDelete {
				t.Fatalf("deleted=%v want=%v", deleted, tc.wantDelete)
			}
		})
	}
}

func TestRayHealthUsesCurrentHeadAndSuccessfulDashboard(t *testing.T) {
	for _, tc := range []struct {
		name, body           string
		code                 int
		ready, stale, failed bool
	}{
		{"lost", `[]`, 200, true, false, true},
		{"present", `[{"submission_id":"job"}]`, 200, true, false, false},
		{"unavailable", `[]`, 503, true, false, false},
		{"malformed", `null`, 200, true, false, false},
		{"notReady", `[]`, 200, false, false, false},
		{"staleUID", `[]`, 200, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			labels := map[string]string{v1.WorkloadIdLabel: "workload", v1.WorkloadDispatchCntLabel: "1"}
			ready := corev1.ConditionFalse
			if tc.ready {
				ready = corev1.ConditionTrue
			}
			pod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "head", Namespace: "ns", UID: "head-uid", Labels: labels}, Status: corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: ready}}}}
			probed := false
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch req.URL.Path {
				case "/api/v1/namespaces/ns/pods":
					if req.URL.Query().Get("labelSelector") != "ray.io/node-type=head,ray.io/cluster=cluster" {
						t.Error("missing head identity selector")
					}
					json.NewEncoder(w).Encode(corev1.PodList{Items: []corev1.Pod{pod}})
				case "/api/v1/namespaces/ns/pods/head:8265/proxy/api/jobs/":
					probed = true
					w.WriteHeader(tc.code)
					w.Write([]byte(tc.body))
				default:
					t.Errorf("unexpected API path %s", req.URL.Path)
					http.NotFound(w, req)
				}
			}))
			defer server.Close()
			factory, err := commonclient.NewClientFactoryFromConfig(context.Background(), "test", &rest.Config{Host: server.URL}, commonclient.DisableInformer)
			if err != nil {
				t.Fatal(err)
			}
			sets := &ClusterClientSets{dataClientFactory: factory}
			workload := &v1.Workload{ObjectMeta: metav1.ObjectMeta{Name: "workload", Labels: labels}}
			obj := &unstructured.Unstructured{Object: map[string]any{"status": map[string]any{"jobStatus": "RUNNING", "jobDeploymentStatus": "Running", "jobId": "job", "rayClusterName": "cluster"}}}
			obj.SetUID("ray-uid")
			obj.SetLabels(labels)
			message := &resourceMessage{cluster: "test", namespace: "ns", uid: "ray-uid", dispatchCount: 1, gvk: schema.GroupVersionKind{Group: "ray.io", Version: "v1", Kind: "RayJob"}}
			if tc.stale {
				message.uid = "old-uid"
			}
			r := &SyncerReconciler{}
			r.rayHealth.observations.Store("test/ns/ray-uid", rayMissingObservation{identity: "1/0/job/head-uid", since: time.Now().Add(-6 * time.Minute), seen: time.Now()})
			status := &jobutils.K8sObjectStatus{Phase: "Running"}
			r.checkRayJobHealth(context.Background(), sets, message, workload, obj, status)
			if (status.Phase == string(v1.K8sFailed)) != tc.failed {
				t.Fatalf("status=%+v", status)
			}
			if tc.ready && !tc.stale && !probed {
				t.Fatal("dashboard was not probed through Kubernetes proxy")
			}
			if (!tc.ready || tc.stale) && probed {
				t.Fatal("ineligible head/attempt was probed")
			}
		})
	}
}

func TestRayMissingConfirmationAndIdentity(t *testing.T) {
	var tracker rayJobHealthTracker
	start := time.Unix(1000, 0)
	check := func(seconds int, identity string, missing, want bool) {
		t.Helper()
		if got := tracker.missing("cluster/ns/uid", identity, missing, start.Add(time.Duration(seconds)*time.Second)); got != want {
			t.Fatalf("at %d with %s missing=%v: got %v want %v", seconds, identity, missing, got, want)
		}
	}
	for seconds := 0; seconds <= 300; seconds += 15 {
		check(seconds, "1/0/job/head1", true, seconds == 300)
	}
	check(315, "1/1/job/head1", true, false)  // native failure count progressed
	check(330, "1/1/job/head2", true, false)  // replacement head resets watchdog
	check(345, "1/1/job/head2", false, false) // found or failed probe clears evidence
	check(360, "1/1/job/head2", true, false)
	check(375, "2/0/job2/head2", true, false) // new SaFE dispatch/submission
	check(420, "2/0/job2/head2", true, false) // observation gap resets watchdog
	for seconds := 435; seconds <= 720; seconds += 15 {
		check(seconds, "2/0/job2/head2", true, seconds == 720)
	}
}

func TestRayNativeRetryDoesNotConsumeSaFEBudget(t *testing.T) {
	for _, deployment := range []string{"Running", "Retrying", "Initializing", "Waiting", "Complete", ""} {
		t.Run(deployment, func(t *testing.T) {
			workload := &v1.Workload{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{v1.WorkloadDispatchCntLabel: "1"}}}
			workload.Spec.MaxRetry = 0
			obj := &unstructured.Unstructured{Object: map[string]any{"status": map[string]any{"jobStatus": "FAILED", "jobDeploymentStatus": deployment, "failed": int64(1)}, "spec": map[string]any{"backoffLimit": int64(3)}}}
			obj.SetUID("uid")
			message := &resourceMessage{uid: "uid", dispatchCount: 1, gvk: schema.GroupVersionKind{Group: "ray.io", Version: "v1", Kind: "RayJob"}}
			status := &jobutils.K8sObjectStatus{Phase: string(v1.K8sFailed)}
			r := &SyncerReconciler{}
			r.checkRayJobHealth(context.Background(), nil, message, workload, obj, status)
			if status.Phase != string(v1.K8sPending) || shouldTerminateWorkload(workload, status, 1) {
				t.Fatalf("native retry consumed SaFE budget: %+v", status)
			}
		})
	}
}

func TestRayNativeRecoveryStallFallback(t *testing.T) {
	for _, deployment := range []string{"Running", "Retrying"} {
		t.Run(deployment, func(t *testing.T) {
			w := &v1.Workload{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{v1.WorkloadDispatchCntLabel: "1"}}}
			obj := &unstructured.Unstructured{Object: map[string]any{"status": map[string]any{"jobStatus": "FAILED", "jobDeploymentStatus": deployment, "failed": int64(1), "jobId": "job", "rayClusterName": "cluster"}, "spec": map[string]any{"backoffLimit": int64(3)}}}
			obj.SetUID("uid")
			message := &resourceMessage{uid: "uid", dispatchCount: 1, gvk: schema.GroupVersionKind{Group: "ray.io", Version: "v1", Kind: "RayJob"}}
			r := &SyncerReconciler{}
			status := &jobutils.K8sObjectStatus{Phase: string(v1.K8sFailed)}
			r.checkRayJobHealth(context.Background(), nil, message, w, obj, status)
			if status.Phase != string(v1.K8sPending) {
				t.Fatal("normal native recovery was intercepted")
			}
			identity := "native-recovery/1/1/" + deployment + "/job/cluster"
			r.rayHealth.observations.Store("//uid", rayMissingObservation{identity: identity, since: time.Now().Add(-6 * time.Minute), seen: time.Now()})
			r.checkRayJobHealth(context.Background(), nil, message, w, obj, status)
			if status.Phase != string(v1.K8sFailed) {
				t.Fatal("stalled native recovery never fell back")
			}
		})
	}
}
