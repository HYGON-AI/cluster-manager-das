package node

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"testing"
)

func TestHCUDetectionAndQuantity(t *testing.T) {
	for _, tc := range []struct {
		name      string
		resources corev1.ResourceList
		labels    map[string]string
		count     int64
	}{
		{"hcu-only", corev1.ResourceList{"hygon.com/hcu": resource.MustParse("8")}, nil, 8},
		{"prefer-hcu-when-both-plugins-advertise", corev1.ResourceList{
			"hygon.com/hcu": resource.MustParse("8"), "hygon.com/dcu": resource.MustParse("16"),
			"amd.com/gpu": resource.MustParse("4"),
		}, nil, 8},
		{"hcu-label-without-device-registration", nil, map[string]string{"hygon.com/hcu": "true"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := &Node{}
			n.cache(&corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: tc.labels},
				Status: corev1.NodeStatus{Allocatable: tc.resources}})
			if !n.IsMatchGpuChip("hcu") || !n.IsMatchGpuChip("hygon") {
				t.Fatal("HCU hardware was not recognized")
			}
			got := n.GetGpuQuantity()
			if got.Value() != tc.count {
				t.Fatalf("count=%d, want %d", got.Value(), tc.count)
			}
			if n.IsMatchGpuChip("amd") || n.IsMatchGpuChip("rocm") {
				t.Fatal("HCU must retain its own accelerator classification")
			}
		})
	}
}
