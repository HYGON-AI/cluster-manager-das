package tensorboard

import (
	"testing"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func testWorkload(logDir string) *v1.Workload {
	return &v1.Workload{ObjectMeta: metav1.ObjectMeta{
		Name: "Train_A", UID: "uid-1", Labels: map[string]string{v1.UserIdLabel: "u1"},
		Annotations: map[string]string{v1.UseWorkspaceStorageAnnotation: v1.TrueStr},
	}, Spec: v1.WorkloadSpec{
		GroupVersionKind: v1.GroupVersionKind{Kind: PyTorchJobKind}, Images: []string{"registry/train:v1", "registry/train:v1"},
		TensorBoard: &v1.TensorBoardSpec{Enabled: true, LogDir: logDir},
	}}
}

func TestResolveMostSpecificPFS(t *testing.T) {
	w := testWorkload("/data/project/tb")
	ws := &v1.Workspace{Spec: v1.WorkspaceSpec{Volumes: []v1.WorkspaceVolume{
		{Id: 1, Type: v1.PFS, MountPath: "/data"}, {Id: 2, Type: v1.PFS, MountPath: "/data/project"},
	}}}
	got, err := Resolve(w, ws)
	if err != nil {
		t.Fatal(err)
	}
	if got.Storage.ClaimName != "pfs-2" {
		t.Fatalf("claim=%s", got.Storage.ClaimName)
	}
	if got.Storage.Type != v1.PFS || got.Storage.HostPath != "" {
		t.Fatalf("unexpected PFS storage: %#v", got.Storage)
	}
}

func TestResolveSupportsConfiguredHostPath(t *testing.T) {
	w := testWorkload("/data/tb")
	ws := &v1.Workspace{Spec: v1.WorkspaceSpec{Volumes: []v1.WorkspaceVolume{{Id: 1, Type: v1.HOSTPATH, MountPath: "/data", HostPath: "/public/shared"}}}}
	got, err := Resolve(w, ws)
	if err != nil {
		t.Fatal(err)
	}
	if got.Storage.Type != v1.HOSTPATH || got.Storage.HostPath != "/public/shared" || got.Storage.ClaimName != "" || got.Storage.MountPath != "/data" {
		t.Fatalf("unexpected hostPath storage: %#v", got.Storage)
	}
}

func TestResolveRejectsMixedImages(t *testing.T) {
	w := testWorkload("/data/tb")
	w.Spec.Images[1] = "other:v1"
	ws := &v1.Workspace{Spec: v1.WorkspaceSpec{Volumes: []v1.WorkspaceVolume{{Id: 1, Type: v1.PFS, MountPath: "/data"}}}}
	if _, err := Resolve(w, ws); err == nil {
		t.Fatal("expected mixed image error")
	}
}

func TestSessionNameUsesUID(t *testing.T) {
	a, b := SessionName("Train_A", "uid-1"), SessionName("Train_A", "uid-2")
	if a == b || len(a) > 63 || len(b) > 63 {
		t.Fatalf("invalid names %q %q", a, b)
	}
}
