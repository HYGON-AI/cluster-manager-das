package failover

import (
	"context"
	"encoding/json"
	"testing"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	commonworkload "github.com/HYGON-AI-DAS/SAFE/common/pkg/workload"
	jobutils "github.com/HYGON-AI-DAS/SAFE/job-manager/pkg/utils"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestHangCleanupPreservesWorkloadAndFencesRayJobUID(t *testing.T) {
	for _, uid := range []string{"ray-uid", "replacement-uid"} {
		t.Run(uid, func(t *testing.T) {
			w := jobutils.TestRayWorkloadData.DeepCopy()
			w.Spec.Workspace = "ns"
			w.Spec.MaxRetry = 5
			w.Labels[v1.WorkloadDispatchCntLabel] = "1"
			v1.SetAnnotation(w, v1.WorkloadDispatchedAnnotation, "now")
			w.Status.Phase = v1.WorkloadRunning
			ledger := jobutils.RayRetryBudget{Version: 1, Limit: 5, Attempts: []jobutils.RayRetryAttempt{{Dispatch: 1, UID: "ray-uid", NativeLimit: 5, NativeRetries: 1, Fallback: true}}}
			raw, _ := json.Marshal(ledger)
			v1.SetAnnotation(w, jobutils.RayRetryAnnotation, string(raw))
			w.Status.Conditions = []metav1.Condition{{Type: string(v1.K8sFailed), Reason: commonworkload.GenerateDispatchReason(1), Message: jobutils.RaySubmitterHangFailure + "test"}}
			if isDisableFailover(w) {
				t.Fatal("Hang authorization ignored")
			}
			obj := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "ray.io/v1", "kind": "RayJob", "metadata": map[string]any{"name": w.Name, "namespace": "ns", "uid": uid}}}
			cli := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), obj)
			handled, err := deleteRayHangAttempt(context.Background(), cli, w)
			if !handled || err != nil {
				t.Fatal(handled, err)
			}
			deletes := 0
			for _, action := range cli.Actions() {
				if action.GetVerb() == "delete" {
					deletes++
					options := action.(ktesting.DeleteAction).GetDeleteOptions()
					if action.GetResource().Resource != "rayjobs" || options.Preconditions == nil || options.Preconditions.UID == nil || *options.Preconditions.UID != "ray-uid" || options.PropagationPolicy == nil || *options.PropagationPolicy != metav1.DeletePropagationForeground {
						t.Fatal("unsafe deletion", action)
					}
				}
			}
			if (deletes == 1) != (uid == "ray-uid") {
				t.Fatal("replacement deleted or current execution leaked", deletes)
			}
			after, _ := jobutils.ReadRayRetryBudget(w)
			if after.Remaining() != 4 || len(after.Attempts) != 1 {
				t.Fatal("cleanup changed budget before settlement", after)
			}
		})
	}
}
