package tensorboard

import (
	"context"
	"testing"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
)

func TestManagedResourcesAreIsolatedAndReadOnly(t *testing.T) {
	s := &v1.TensorBoardSession{ObjectMeta: metav1.ObjectMeta{Name: "tb-job-abc", UID: types.UID("session-uid")}, Spec: v1.TensorBoardSessionSpec{
		WorkloadUID: "workload-uid", Workspace: "ws", Image: "registry/train:v1", LogDir: "/data/tb", PathPrefix: "/sessions/session-uid",
		Storage: v1.TensorBoardStorageSpec{VolumeName: "pfs-1", Type: v1.PFS, ClaimName: "pfs-1", MountPath: "/data"}, ImagePullSecrets: []string{"regcred"},
	}}
	cs := fake.NewSimpleClientset()
	dep, err := reconcileDeployment(context.Background(), cs.AppsV1().Deployments("ws"), s)
	if err != nil {
		t.Fatal(err)
	}
	pod := dep.Spec.Template.Spec
	if pod.AutomountServiceAccountToken == nil || *pod.AutomountServiceAccountToken {
		t.Fatal("service account token must not be mounted")
	}
	if len(pod.Containers) != 1 || len(pod.Containers[0].VolumeMounts) < 1 || !pod.Containers[0].VolumeMounts[0].ReadOnly {
		t.Fatal("log mount must be read-only")
	}
	if len(pod.InitContainers) != 0 || len(pod.Containers[0].Command) != 1 || pod.Containers[0].Command[0] != "tensorboard" {
		t.Fatalf("TensorBoard must start directly without a shell: %#v", pod.Containers[0].Command)
	}
	if pod.Volumes[0].PersistentVolumeClaim == nil || pod.Volumes[0].PersistentVolumeClaim.ClaimName != "pfs-1" || !pod.Volumes[0].PersistentVolumeClaim.ReadOnly {
		t.Fatal("PFS log volume must use the read-only workspace PVC")
	}
	if _, ok := pod.Containers[0].Resources.Requests["hygon.com/hcu"]; ok {
		t.Fatal("viewer must not request a HCU")
	}
	svc, err := reconcileService(context.Background(), cs.CoreV1().Services("ws"), s)
	if err != nil {
		t.Fatal(err)
	}
	if svc.Spec.Selector[sessionUIDLabel] != "session-uid" {
		t.Fatal("service selector must bind immutable session UID")
	}
	policy, err := reconcileNetworkPolicy(context.Background(), cs.NetworkingV1().NetworkPolicies("ws"), s)
	if err != nil {
		t.Fatal(err)
	}
	if len(policy.Spec.PolicyTypes) != 1 || policy.Spec.PolicyTypes[0] != "Egress" || len(policy.Spec.Egress) != 0 || policy.Spec.PodSelector.MatchLabels[componentLabel] != "tensorboard" {
		t.Fatalf("unexpected TensorBoard-only egress policy: %#v", policy.Spec)
	}

	s.Status.UsePythonModule = true
	dep, err = reconcileDeployment(context.Background(), cs.AppsV1().Deployments("ws"), s)
	if err != nil {
		t.Fatal(err)
	}
	if got := dep.Spec.Template.Spec.Containers[0].Command; len(got) != 3 || got[0] != "python" || got[1] != "-m" || got[2] != "tensorboard.main" {
		t.Fatalf("unexpected Python fallback command: %#v", got)
	}
}

func TestHostPathStorageUsesConfiguredReadOnlyWorkspaceVolume(t *testing.T) {
	s := &v1.TensorBoardSession{ObjectMeta: metav1.ObjectMeta{Name: "tb-job-hostpath", UID: types.UID("session-hostpath")}, Spec: v1.TensorBoardSessionSpec{
		WorkloadUID: "workload-uid", Workspace: "ws", Image: "registry/train:v1", LogDir: "/data/tb", PathPrefix: "/sessions/session-hostpath",
		Storage: v1.TensorBoardStorageSpec{VolumeName: "hostpath-1", Type: v1.HOSTPATH, HostPath: "/public/shared", MountPath: "/data"},
	}}
	cs := fake.NewSimpleClientset()
	dep, err := reconcileDeployment(context.Background(), cs.AppsV1().Deployments("ws"), s)
	if err != nil {
		t.Fatal(err)
	}
	logs := dep.Spec.Template.Spec.Volumes[0]
	if logs.HostPath == nil || logs.HostPath.Path != "/public/shared" || logs.HostPath.Type == nil || *logs.HostPath.Type != corev1.HostPathDirectory {
		t.Fatalf("unexpected hostPath volume: %#v", logs.VolumeSource)
	}
	for _, container := range append(dep.Spec.Template.Spec.InitContainers, dep.Spec.Template.Spec.Containers...) {
		if len(container.VolumeMounts) == 0 || !container.VolumeMounts[0].ReadOnly {
			t.Fatalf("%s log mount must be read-only", container.Name)
		}
	}
}
