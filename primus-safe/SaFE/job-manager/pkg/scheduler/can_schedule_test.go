// Modified by Hygon Information Technology Co., Ltd., 2026.

/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package scheduler

import (
	"context"
	"testing"
	"time"

	"gotest.tools/assert"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
)

func rdmaPlacementNode(name string, cpu, gpu string) *v1.Node {
	cluster := "cluster-a"
	workspace := "workspace-a"
	now := metav1.NewTime(time.Now())
	return &v1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name: name,
			UID:  types.UID(name + "-uid"),
			Labels: map[string]string{
				v1.ClusterIdLabel:   cluster,
				v1.WorkspaceIdLabel: workspace,
			},
		},
		Spec: v1.NodeSpec{Cluster: &cluster, Workspace: &workspace},
		Status: v1.NodeStatus{
			MachineStatus: v1.MachineStatus{Phase: v1.NodeReady, HostName: name},
			ClusterStatus: v1.NodeClusterStatus{Phase: v1.NodeManaged, Cluster: &cluster},
			Resources: corev1.ResourceList{
				corev1.ResourceCPU: resource.MustParse(cpu),
				"hygon.com/hcu":    resource.MustParse(gpu),
				"rdma/shca_0":      resource.MustParse("1"),
			},
			RdmaSnapshot: &v1.RdmaResourceSnapshot{
				SchemaVersion:             v1.RdmaSchemaVersionV1,
				Cluster:                   cluster,
				AdminNodeName:             name,
				AdminNodeUID:              name + "-uid",
				KubernetesNodeName:        name,
				KubernetesNodeUID:         name + "-k8s-uid",
				KubernetesResourceVersion: "1",
				ObservedAt:                &now,
				Allocatable: corev1.ResourceList{
					"rdma/shca_0": resource.MustParse("1"),
				},
			},
		},
	}
}

func TestCanScheduleWorkloadEnoughQuota(t *testing.T) {
	cl := ctrlfake.NewClientBuilder().WithScheme(ttlScheme(t)).Build()
	r := &SchedulerReconciler{Client: cl}

	ws := &v1.Workspace{ObjectMeta: metav1.ObjectMeta{Name: "ws"}}
	w := &v1.Workload{ObjectMeta: metav1.ObjectMeta{Name: "w"}}
	request := corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2")}
	left := corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("10")}

	ok, reason, err := r.canScheduleWorkload(context.Background(), w, ws, nil, request, left)
	assert.NilError(t, err)
	assert.Equal(t, ok, true)
	assert.Equal(t, reason, "")
}

func TestCanScheduleWorkloadInsufficientNoPreempt(t *testing.T) {
	cl := ctrlfake.NewClientBuilder().WithScheme(ttlScheme(t)).Build()
	r := &SchedulerReconciler{Client: cl}

	ws := &v1.Workspace{ObjectMeta: metav1.ObjectMeta{Name: "ws"}}
	w := &v1.Workload{ObjectMeta: metav1.ObjectMeta{Name: "w"}}
	request := corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("20")}
	left := corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")}

	ok, reason, err := r.canScheduleWorkload(context.Background(), w, ws, nil, request, left)
	assert.NilError(t, err)
	assert.Equal(t, ok, false)
	assert.Assert(t, reason != "")
}

func TestCanScheduleWorkloadWithLegacyRequestAndHygonCapacity(t *testing.T) {
	cl := ctrlfake.NewClientBuilder().WithScheme(ttlScheme(t)).Build()
	r := &SchedulerReconciler{Client: cl}

	ws := &v1.Workspace{ObjectMeta: metav1.ObjectMeta{Name: "ws"}}
	w := &v1.Workload{ObjectMeta: metav1.ObjectMeta{Name: "w"}}
	request := corev1.ResourceList{common.LegacyGpu: resource.MustParse("4")}
	left := corev1.ResourceList{corev1.ResourceName(common.HygonHcu): resource.MustParse("8")}

	ok, reason, err := r.canScheduleWorkload(context.Background(), w, ws, nil, request, left)
	assert.NilError(t, err)
	assert.Equal(t, ok, true)
	assert.Equal(t, reason, "")
}

func TestCanPlaceRdmaWorkloadRejectsFragmentedPerNodeCapacity(t *testing.T) {
	nodeA := rdmaPlacementNode("node-a", "0", "8")
	nodeB := rdmaPlacementNode("node-b", "64", "0")
	cl := ctrlfake.NewClientBuilder().WithScheme(ttlScheme(t)).WithObjects(nodeA, nodeB).Build()
	r := &SchedulerReconciler{Client: cl}
	workload := &v1.Workload{
		ObjectMeta: metav1.ObjectMeta{Name: "w", Labels: map[string]string{
			v1.ClusterIdLabel: "cluster-a", v1.WorkspaceIdLabel: "workspace-a",
		}},
		Spec: v1.WorkloadSpec{
			Workspace: "workspace-a",
			Resources: []v1.WorkloadResource{{
				Replica: 1, CPU: "64", GPU: "8", GPUName: "hygon.com/hcu", Memory: "1Gi",
			}},
			Rdma: &v1.WorkloadRdma{
				SchemaVersion: v1.RdmaSchemaVersionV1,
				Mode:          v1.RdmaModeSelected,
				ResourceNames: []string{"rdma/shca_0"},
			},
		},
	}

	ok, reason, err := r.canPlaceRdmaWorkload(context.Background(), workload, nil)
	assert.NilError(t, err)
	assert.Equal(t, ok, false)
	assert.Assert(t, reason != "")
}

func TestCanPlaceRdmaWorkloadIgnoresExplicitlyPreemptedUsage(t *testing.T) {
	node := rdmaPlacementNode("node-a", "64", "8")
	node.Status.Resources[corev1.ResourceMemory] = resource.MustParse("2Gi")
	cl := ctrlfake.NewClientBuilder().WithScheme(ttlScheme(t)).WithObjects(node).Build()
	r := &SchedulerReconciler{Client: cl}
	request := &v1.Workload{
		ObjectMeta: metav1.ObjectMeta{Name: "request", Labels: map[string]string{
			v1.ClusterIdLabel: "cluster-a", v1.WorkspaceIdLabel: "workspace-a",
		}},
		Spec: v1.WorkloadSpec{
			Workspace: "workspace-a",
			Resources: []v1.WorkloadResource{{
				Replica: 1, CPU: "64", GPU: "8", GPUName: "hygon.com/hcu", Memory: "1Gi",
			}},
			Rdma: &v1.WorkloadRdma{
				SchemaVersion: v1.RdmaSchemaVersionV1,
				Mode:          v1.RdmaModeSelected,
				ResourceNames: []string{"rdma/shca_0"},
			},
		},
	}
	preempted := request.DeepCopy()
	preempted.Name = "preempted"
	preempted.Annotations = map[string]string{v1.WorkloadPreemptedAnnotation: time.Now().UTC().String()}
	preempted.Status.Pods = []v1.WorkloadPod{{
		PodId: "preempted-0", ResourceId: 0, AdminNodeName: "node-a", Phase: corev1.PodRunning,
	}}

	ok, reason, err := r.canPlaceRdmaWorkload(context.Background(), request, []*v1.Workload{preempted})
	assert.NilError(t, err)
	assert.Equal(t, ok, true)
	assert.Equal(t, reason, "")
}
