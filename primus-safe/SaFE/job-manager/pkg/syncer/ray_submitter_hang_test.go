package syncer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	commonclient "github.com/HYGON-AI-DAS/SAFE/common/pkg/k8sclient"
	commonworkload "github.com/HYGON-AI-DAS/SAFE/common/pkg/workload"
	jobutils "github.com/HYGON-AI-DAS/SAFE/job-manager/pkg/utils"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func submitterHangFixture(now time.Time) (*v1.Workload, *unstructured.Unstructured, *unstructured.Unstructured, *corev1.Pod, *batchv1.Job) {
	w, obj, session := reviewFixture()
	w.Spec.Workspace = "ns"
	w.Spec.MaxRetry = 5
	w.Status.Phase = v1.WorkloadRunning
	w.Spec.GroupVersionKind = jobutils.TestRayWorkloadData.Spec.GroupVersionKind
	session.SetAPIVersion("analysis.primus-safe.io/v1alpha1")
	session.SetKind("TrainingAnalysisSession")
	w.Labels = map[string]string{v1.WorkloadDispatchCntLabel: "1"}
	ledger := jobutils.RayRetryBudget{Version: 1, Limit: 5, Attempts: []jobutils.RayRetryAttempt{{Dispatch: 1, UID: "ray-uid", NativeLimit: 5, NativeRetries: 1}}}
	raw, _ := json.Marshal(ledger)
	w.Annotations = map[string]string{jobutils.RayRetryAnnotation: string(raw)}
	obj.SetName("job")
	obj.SetAPIVersion("ray.io/v1")
	obj.SetKind("RayJob")
	_ = unstructured.SetNestedField(obj.Object, "RUNNING", "status", "jobStatus")
	_ = unstructured.SetNestedField(obj.Object, "Running", "status", "jobDeploymentStatus")
	h := raySubmitterHang{Version: 1, PodUID: "pod-uid", PodName: "submit", ContainerName: "main", ContainerID: "container-id", BatchJobUID: "batch-uid", SubmissionID: "submission-2", RayClusterName: "cluster-2", NativeRetries: 1, ThresholdSeconds: 1200, Since: now.Add(-21 * time.Minute), LastLogAt: now.Add(-21 * time.Minute), CheckedAt: now, EventEpoch: 7}
	raw, _ = json.Marshal(h)
	var hang map[string]any
	_ = json.Unmarshal(raw, &hang)
	// Unstructured objects use int64, not JSON float64, for integer fields.
	for _, key := range []string{"version", "nativeRetries", "thresholdSeconds", "eventEpoch"} {
		hang[key] = int64(hang[key].(float64))
	}
	_ = unstructured.SetNestedField(session.Object, "Running", "status", "state", "phase")
	_ = unstructured.SetNestedField(session.Object, int64(7), "status", "state", "committedEpoch")
	_ = unstructured.SetNestedField(session.Object, "pod-uid", "status", "state", "currentSubmitterAttemptUid")
	_ = unstructured.SetNestedMap(session.Object, hang, "status", "state", "raySubmitterHang")
	controller := true
	pod := &corev1.Pod{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"}, ObjectMeta: metav1.ObjectMeta{Name: "submit", UID: "pod-uid", Labels: map[string]string{v1.WorkloadIdLabel: "job", "primus-safe.workload.uid": "workload-uid", v1.WorkloadDispatchCntLabel: "1"}, Annotations: map[string]string{"primus-safe.main.container": "main"}, OwnerReferences: []metav1.OwnerReference{{APIVersion: "batch/v1", Kind: "Job", Name: "submit-job", UID: "batch-uid", Controller: &controller}}}, Status: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{Name: "main", Ready: true, ContainerID: "docker://container-id", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}}}
	batch := &batchv1.Job{TypeMeta: metav1.TypeMeta{APIVersion: "batch/v1", Kind: "Job"}, ObjectMeta: metav1.ObjectMeta{Name: "submit-job", UID: "batch-uid", OwnerReferences: []metav1.OwnerReference{{APIVersion: "ray.io/v1", Kind: "RayJob", UID: "ray-uid", Controller: &controller}}}}
	return w, obj, session, pod, batch
}

func TestSubmitterHangRequiresCommittedFreshCurrentAttempt(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name  string
		path  []string
		value any
	}{
		{"pending", []string{"status", "state", "pendingTransaction"}, map[string]any{"epoch": int64(8)}},
		{"uncommitted", []string{"status", "state", "raySubmitterHang", "eventEpoch"}, int64(8)},
		{"oldWorkload", []string{"spec", "workloadUID"}, "old"},
		{"oldRayJob", []string{"spec", "pytorchJobUID"}, "old"},
		{"oldDispatch", []string{"spec", "dispatch"}, "0"},
		{"oldSubmitter", []string{"status", "state", "currentSubmitterAttemptUid"}, "new-pod"},
		{"oldSubmission", []string{"status", "state", "raySubmitterHang", "submissionId"}, "old"},
		{"oldNativeCount", []string{"status", "state", "raySubmitterHang", "nativeRetries"}, int64(0)},
		{"recentLog", []string{"status", "state", "raySubmitterHang", "lastLogAt"}, now.Format(time.RFC3339Nano)},
		{"staleAnalyzer", []string{"status", "state", "raySubmitterHang", "checkedAt"}, now.Add(-2 * time.Minute).Format(time.RFC3339Nano)},
		{"wrongThreshold", []string{"status", "state", "raySubmitterHang", "thresholdSeconds"}, int64(60)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, o, s, _, _ := submitterHangFixture(now)
			_ = unstructured.SetNestedField(s.Object, tc.value, tc.path...)
			if raySubmitterHangDecision(w, o, s, 1, now) != nil {
				t.Fatal("accepted", tc.name)
			}
		})
	}
	w, o, s, pod, _ := submitterHangFixture(now)
	h := raySubmitterHangDecision(w, o, s, 1, now)
	if h == nil || !hangSubmitterMatches(w, h, pod, 1) {
		t.Fatal("valid decision rejected")
	}
	pod.Status.ContainerStatuses[0].ContainerID = "docker://replacement"
	if hangSubmitterMatches(w, h, pod, 1) {
		t.Fatal("old container decision accepted")
	}
}

func TestSubmitterHangLiveProbeAndUnifiedBudget(t *testing.T) {
	for _, scenario := range []string{"silent", "recent-live-log", "recent-blank-line", "log-api-outage", "resumed-session", "new-native-attempt", "no-budget"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			w, obj, session, pod, batch := submitterHangFixture(time.Now().UTC())
			if scenario == "no-budget" {
				ledger, _ := jobutils.ReadRayRetryBudget(w)
				ledger.Limit = 1
				ledger.Attempts[0].NativeLimit = 1
				raw, _ := json.Marshal(ledger)
				w.Annotations[jobutils.RayRetryAnnotation] = string(raw)
				w.Spec.MaxRetry = 1
			}
			sessionReads, deletes := 0, 0
			server := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
				resp.Header().Set("Content-Type", "application/json")
				switch {
				case strings.Contains(req.URL.Path, "traininganalysissessions/"):
					sessionReads++
					copy := session.DeepCopy()
					if scenario == "resumed-session" && sessionReads > 1 {
						_ = unstructured.SetNestedField(copy.Object, int64(0), "status", "state", "raySubmitterHang", "eventEpoch")
					}
					_ = json.NewEncoder(resp).Encode(copy)
				case strings.HasSuffix(req.URL.Path, "/pods/submit/log"):
					if req.URL.Query().Get("sinceTime") == "" || req.URL.Query().Get("container") != "main" {
						t.Error("unbounded or wrong log probe", req.URL)
					}
					if scenario == "log-api-outage" {
						http.Error(resp, "unavailable", 503)
						return
					}
					if scenario == "recent-live-log" {
						_, _ = resp.Write([]byte("new application log\n"))
					}
					if scenario == "recent-blank-line" {
						_, _ = resp.Write([]byte("\n"))
					}
				case strings.HasSuffix(req.URL.Path, "/pods/submit"):
					_ = json.NewEncoder(resp).Encode(pod)
				case strings.HasSuffix(req.URL.Path, "/jobs/submit-job"):
					_ = json.NewEncoder(resp).Encode(batch)
				case strings.HasSuffix(req.URL.Path, "/rayjobs/job"):
					if req.Method == http.MethodDelete {
						deletes++
						var options metav1.DeleteOptions
						_ = json.NewDecoder(req.Body).Decode(&options)
						if options.Preconditions == nil || options.Preconditions.UID == nil || *options.Preconditions.UID != "ray-uid" {
							t.Error("missing immutable UID fence")
						}
						_, _ = resp.Write([]byte(`{"apiVersion":"v1","kind":"Status","status":"Success"}`))
						return
					}
					copy := obj.DeepCopy()
					if scenario == "new-native-attempt" {
						_ = unstructured.SetNestedField(copy.Object, "new-submission", "status", "jobId")
					}
					_ = json.NewEncoder(resp).Encode(copy)
				default:
					http.Error(resp, "unexpected request "+req.URL.Path, 404)
				}
			}))
			defer server.Close()
			factory, err := commonclient.NewClientFactoryFromConfig(ctx, "test", &rest.Config{Host: server.URL}, commonclient.DisableInformer)
			if err != nil {
				t.Fatal(err)
			}
			sets := &ClusterClientSets{dataClientFactory: factory}
			scheme := runtime.NewScheme()
			_ = v1.AddToScheme(scheme)
			cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(w).Build()
			r := &SyncerReconciler{Client: cli}
			m := &resourceMessage{name: "job", uid: "ray-uid", namespace: "ns", workloadId: "job", dispatchCount: 1, gvk: schema.GroupVersionKind{Group: "ray.io", Version: "v1", Kind: "RayJob"}}
			status := &jobutils.K8sObjectStatus{Phase: string(v1.K8sRunning)}
			for i := 0; i < 2; i++ {
				err = r.reviewRaySubmitterHang(ctx, sets, m, w, obj, status)
				if scenario == "log-api-outage" {
					if err == nil {
						t.Fatal("expected source failure")
					}
				} else if err != nil {
					t.Fatal(err)
				}
			}
			ledger, _ := jobutils.ReadRayRetryBudget(w)
			wantFailure := scenario == "silent" || scenario == "no-budget"
			if (status.Phase == string(v1.K8sFailed)) != wantFailure || ledger.Attempts[0].Fallback != (scenario == "silent") || len(ledger.Attempts) != 1 {
				t.Fatalf("status=%+v ledger=%+v", status, ledger)
			}
			if scenario == "silent" {
				ledger.Attempts[0].Closed = true
				if err = jobutils.StoreRayRetryBudget(ctx, cli, w, ledger); err != nil {
					t.Fatal(err)
				}
				for i := 0; i < 2; i++ {
					if err = jobutils.PrepareRayRetryDispatch(ctx, cli, w); err != nil {
						t.Fatal(err)
					}
				}
				ledger, _ = jobutils.ReadRayRetryBudget(w)
				native, safe := ledger.Used()
				if native != 1 || safe != 1 || ledger.Remaining() != 3 || len(ledger.Attempts) != 2 || ledger.Attempts[1].NativeLimit != 3 {
					t.Fatalf("budget refilled or double counted: %+v", ledger)
				}
			}
			if scenario == "no-budget" {
				w.Status.Phase = v1.WorkloadFailed
				w.Status.Conditions = []metav1.Condition{{Type: string(v1.K8sFailed), Reason: commonworkload.GenerateDispatchReason(1), Message: status.Message}}
				if err = cleanupLostRayJob(ctx, sets, m, w); err != nil {
					t.Fatal(err)
				}
				if deletes != 1 {
					t.Fatal("exhausted Hang execution was not cleaned", deletes)
				}
				retained := &v1.Workload{}
				if err = cli.Get(ctx, types.NamespacedName{Name: w.Name}, retained); err != nil {
					t.Fatal("Workload removed", err)
				}
			} else if deletes != 0 {
				t.Fatal("review deleted resources before failure persistence")
			}
		})
	}
}
