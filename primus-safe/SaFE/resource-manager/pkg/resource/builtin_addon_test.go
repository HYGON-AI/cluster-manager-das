package resource

import (
	"context"
	commonutils "github.com/HYGON-AI-DAS/SAFE/common/pkg/utils"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kfake "k8s.io/client-go/kubernetes/fake"
	"testing"
)

func TestBuiltinNoConflictReadOnly(t *testing.T) {
	b, _ := commonutils.LookupBuiltinAddon("builtin://training-analysis")
	for _, tc := range []struct {
		name     string
		conflict bool
	}{{"empty", false}, {"other-namespace", true}, {"unmanaged", true}} {
		t.Run(tc.name, func(t *testing.T) {
			k := kfake.NewSimpleClientset()
			if tc.name == "other-namespace" {
				_, _ = k.CoreV1().Secrets("other").Create(context.Background(), &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "release", Labels: map[string]string{"owner": "helm", "name": "training-analysis"}}}, metav1.CreateOptions{})
			}
			if tc.name == "unmanaged" {
				_, _ = k.AppsV1().Deployments("primus-safe").Create(context.Background(), &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "training-analysis"}}, metav1.CreateOptions{})
			}
			k.ClearActions()
			err := builtinNoConflict(context.Background(), k, b)
			if (err != nil) != tc.conflict {
				t.Fatalf("conflict=%v err=%v", tc.conflict, err)
			}
			for _, a := range k.Actions() {
				if a.GetVerb() != "list" && a.GetVerb() != "get" {
					t.Fatal("mutating conflict check", a)
				}
			}
		})
	}
}
func TestBuiltinReadyRequiresCurrentRollout(t *testing.T) {
	one := int32(1)
	dep := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "training-analysis", Namespace: "primus-safe", Generation: 2}, Spec: appsv1.DeploymentSpec{Replicas: &one}, Status: appsv1.DeploymentStatus{ReadyReplicas: 1, UpdatedReplicas: 1, ObservedGeneration: 1}}
	k := kfake.NewSimpleClientset(dep)
	if builtinReady(context.Background(), k, "training-analysis", "primus-safe") == nil {
		t.Fatal("stale generation is not ready")
	}
	dep.Status.ObservedGeneration = 2
	_, _ = k.AppsV1().Deployments("primus-safe").UpdateStatus(context.Background(), dep, metav1.UpdateOptions{})
	if e := builtinReady(context.Background(), k, "training-analysis", "primus-safe"); e != nil {
		t.Fatal(e)
	}
}
func TestBuiltinRuntimeRoot(t *testing.T) {
	for _, p := range []string{"/public/home/u/node-agent", "/mnt/share/node-agent", "/srv/state/node-agent"} {
		if !validBuiltinRuntimeRoot(p) {
			t.Fatal(p)
		}
	}
	for _, p := range []string{"/", "/public", "/etc/node-agent", "/public/x/../node-agent", "relative/node-agent", "/mnt/share"} {
		if validBuiltinRuntimeRoot(p) {
			t.Fatal(p)
		}
	}
}

func TestBuiltinManualInstallAuthorization(t *testing.T) {
	cases := []struct {
		name                                          string
		imported, mutation, defaults, manual, allowed bool
	}{
		{"explicit-single-component", true, true, false, true, true},
		{"missing-manual-intent", true, true, false, false, false},
		{"readonly-even-with-manual-intent", true, false, false, true, false},
		{"readonly-even-with-default-management", true, false, true, true, false},
		{"default-management-enabled", true, true, true, false, true},
		{"provisioned-cluster", false, false, false, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := builtinInstallAuthorized(tc.imported, tc.mutation, tc.defaults, tc.manual); got != tc.allowed {
				t.Fatalf("authorized=%v want=%v", got, tc.allowed)
			}
		})
	}
}
