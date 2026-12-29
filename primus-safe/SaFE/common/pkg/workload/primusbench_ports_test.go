package workload

import (
	"context"
	"testing"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestGetUsedHostPortsReleasesTerminalPrimusBenchLeases(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	active := &v1.Workload{
		ObjectMeta: metav1.ObjectMeta{Name: "active", Labels: map[string]string{v1.ClusterIdLabel: "cluster-a"}},
		Spec:       v1.WorkloadSpec{JobPort: 25000, Env: map[string]string{common.PrimusBenchModelMasterPort: "25001"}},
	}
	v1.SetAnnotation(active, v1.ForceHostNetworkAnnotation, v1.TrueStr)
	terminal := active.DeepCopy()
	terminal.Name = "terminal"
	terminal.Spec.JobPort = 26000
	terminal.Spec.Env = map[string]string{common.PrimusBenchModelMasterPort: "26001"}
	terminal.Status.Phase = v1.WorkloadSucceeded
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(active, terminal).Build()
	ports := GetUsedHostPorts(context.Background(), cli, "cluster-a")
	if _, ok := ports[25000]; !ok {
		t.Fatal("active launch port was not reserved")
	}
	if _, ok := ports[25001]; !ok {
		t.Fatal("active stage port was not reserved")
	}
	if _, ok := ports[26000]; ok {
		t.Fatal("terminal launch port was not released")
	}
	if _, ok := ports[26001]; ok {
		t.Fatal("terminal stage port was not released")
	}
}
