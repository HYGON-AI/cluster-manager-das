package kube

import (
	"context"
	"fmt"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	corefake "k8s.io/client-go/kubernetes/fake"
)

func TestRayDeploymentStateGovernsTermination(t *testing.T) {
	end := "2026-10-30T10:00:00+08:00"
	// Even a stale endTime/jobStatus belongs to an application attempt, not
	// necessarily to the final lifecycle of its retrying RayJob.
	for _, deployment := range []string{"", "New", "Initializing", "Running", "Retrying", "Waiting", "Suspending", "FutureState", "Complete", "Failed", "Suspended"} {
		for _, job := range []string{"", "PENDING", "RUNNING", "FAILED", "SUCCEEDED", "STOPPED"} {
			t.Run(fmt.Sprintf("%s/%s", deployment, job), func(t *testing.T) {
				obj := &unstructured.Unstructured{Object: map[string]any{"status": map[string]any{"jobDeploymentStatus": deployment, "jobStatus": job, "endTime": end}}}
				got, at := rayJobTerminalState(obj)
				want := deployment == "Complete" || deployment == "Failed" || deployment == "Suspended"
				if got != want {
					t.Fatalf("terminal=%v want=%v for deployment=%q application=%q", got, want, deployment, job)
				}
				if !want && at != nil {
					t.Fatal("nonterminal attempt leaked endTime")
				}
				if want {
					expected, _ := time.Parse(time.RFC3339, end)
					if at == nil || !at.Equal(expected) || at.Location() != time.UTC {
						t.Fatalf("terminal timestamp=%v", at)
					}
				}
			})
		}
	}
	for _, end := range []string{"", "invalid"} {
		before := time.Now().UTC()
		obj := &unstructured.Unstructured{Object: map[string]any{"status": map[string]any{"jobDeploymentStatus": "Failed", "endTime": end}}}
		terminal, at := rayJobTerminalState(obj)
		if !terminal || at == nil || at.Before(before) || at.After(time.Now().UTC()) {
			t.Fatalf("fallback terminal timestamp=%v", at)
		}
	}
}

func TestPyTorchTerminalConditionsUnchanged(t *testing.T) {
	for _, tc := range []struct {
		kind, status string
		want         bool
	}{
		{"Running", "True", false}, {"Restarting", "True", false}, {"Failed", "False", false}, {"Failed", "Unknown", false}, {"Succeeded", "False", false}, {"Succeeded", "True", true}, {"Failed", "True", true},
	} {
		t.Run(tc.kind+tc.status, func(t *testing.T) {
			obj := &unstructured.Unstructured{Object: map[string]any{"status": map[string]any{"jobStatus": "FAILED", "jobDeploymentStatus": "Failed", "conditions": []any{map[string]any{"type": tc.kind, "status": tc.status, "lastTransitionTime": "2026-10-30T02:00:00Z"}}}}}
			terminal, at := terminalState(obj)
			if terminal != tc.want || (at != nil) != tc.want {
				t.Fatalf("PyTorch terminal=%v time=%v", terminal, at)
			}
		})
	}
	for _, invalid := range []any{nil, []any{"invalid", map[string]any{"type": "Failed", "status": true}}} {
		obj := &unstructured.Unstructured{Object: map[string]any{"status": map[string]any{"conditions": invalid}}}
		terminal, _ := terminalState(obj)
		if terminal {
			t.Fatal("invalid PyTorch condition became terminal")
		}
	}
}

func TestDiscoverKeepsRayAndPyTorchTerminalPoliciesSeparate(t *testing.T) {
	for _, torchFailed := range []bool{false, true} {
		t.Run(fmt.Sprint(torchFailed), func(t *testing.T) {
			labels := map[string]any{workloadIDLabel: "same-name", workloadUIDLabel: "workload-uid", dispatchLabel: "1"}
			metadata := func(uid string) map[string]any {
				return map[string]any{"namespace": "ns", "name": "same-name", "uid": uid, "labels": labels, "creationTimestamp": "2026-10-30T01:00:00Z"}
			}
			torchStatus := "False"
			if torchFailed {
				torchStatus = "True"
			}
			torch := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "kubeflow.org/v1", "kind": "PyTorchJob", "metadata": metadata("torch-uid"), "status": map[string]any{"conditions": []any{map[string]any{"type": "Failed", "status": torchStatus}}}}}
			ray := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "ray.io/v1", "kind": "RayJob", "metadata": metadata("ray-uid"), "spec": map[string]any{"submissionMode": "K8sJobMode", "backoffLimit": int64(3)}, "status": map[string]any{"jobStatus": "FAILED", "jobDeploymentStatus": "Retrying"}}}
			dc := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{PyTorchJobGVR: "PyTorchJobList", RayJobGVR: "RayJobList"}, torch, ray)
			client := &Client{dynamic: dc, core: corefake.NewSimpleClientset()}
			identities, err := client.Discover(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(identities) != 2 {
				t.Fatal(identities)
			}
			for _, id := range identities {
				switch id.PyTorchJobUID {
				case "torch-uid":
					if id.Terminal != torchFailed || id.JobKind != "" {
						t.Fatalf("PyTorch policy changed: %+v", id)
					}
				case "ray-uid":
					if id.Terminal || id.JobKind != "RayJob" {
						t.Fatalf("Ray retry treated as terminal: %+v", id)
					}
				default:
					t.Fatal(id)
				}
			}
		})
	}
}
