package webhooks

import (
	"context"
	"encoding/json"
	"testing"

	admissionv1 "k8s.io/api/admission/v1"
	batchv1 "k8s.io/api/batch/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

func TestOpenSearchSecurityJobScope(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := batchv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	key := "site.example/install"
	handler := &openSearchSecurityJobMutator{decoder: admission.NewDecoder(scheme), key: key, value: "worker-pool"}
	for _, tc := range []struct {
		name       string
		namespace  string
		jobName    string
		selector   map[string]string
		patch      bool
		wantDenied bool
	}{
		{"matching", "primus-robust", "primus-robust-logs-securityconfig-update", nil, true, false},
		{"preserve other constraint", "primus-robust", "primus-robust-logs-securityconfig-update", map[string]string{"kubernetes.io/os": "linux"}, true, false},
		{"already scoped", "primus-robust", "primus-robust-logs-securityconfig-update", map[string]string{key: "worker-pool"}, false, false},
		{"conflict", "primus-robust", "primus-robust-logs-securityconfig-update", map[string]string{key: "other"}, false, true},
		{"unrelated job", "primus-robust", "different-job", nil, false, false},
		{"other namespace", "another-namespace", "primus-robust-logs-securityconfig-update", nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			job := batchv1.Job{ObjectMeta: metav1.ObjectMeta{
				Name: tc.jobName, Namespace: tc.namespace,
				OwnerReferences: []metav1.OwnerReference{{
					APIVersion: "opensearch.opster.io/v1", Kind: "OpenSearchCluster",
					Name: "primus-robust-logs", Controller: ptr.To(true),
				}},
			}}
			job.Spec.Template.Spec.NodeSelector = tc.selector
			raw, err := json.Marshal(job)
			if err != nil {
				t.Fatal(err)
			}
			res := handler.Handle(context.Background(), admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
				Operation: admissionv1.Create, Namespace: tc.namespace,
				Resource: metav1.GroupVersionResource{Group: "batch", Version: "v1", Resource: "jobs"},
				Object:   runtime.RawExtension{Raw: raw},
			}})
			if res.Allowed == tc.wantDenied || (len(res.Patches) > 0) != tc.patch {
				t.Fatalf("unexpected admission response: %+v", res)
			}
			if tc.patch {
				patch, err := json.Marshal(res.Patches)
				if err != nil {
					t.Fatal(err)
				}
				var content any
				if err = json.Unmarshal(patch, &content); err != nil || !json.Valid(patch) {
					t.Fatalf("invalid JSON patch: %s", patch)
				}
			}
		})
	}
}
