/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package rdma

import (
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"gotest.tools/v3/assert"
)

func readyNode(name string, observed time.Time, resources map[string]string) v1.Node {
	allocatable := make(corev1.ResourceList, len(resources))
	for name, value := range resources {
		allocatable[corev1.ResourceName(name)] = resource.MustParse(value)
	}
	return v1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: name, UID: types.UID(name + "-uid"), Labels: map[string]string{
			v1.ClusterIdLabel: "cluster-1", v1.WorkspaceIdLabel: "workspace-1", v1.NodeFlavorIdLabel: "hcu-8",
		}},
		Status: v1.NodeStatus{
			MachineStatus: v1.MachineStatus{Phase: v1.NodeReady, HostName: name},
			ClusterStatus: v1.NodeClusterStatus{Phase: v1.NodeManaged},
			RdmaSnapshot: &v1.RdmaResourceSnapshot{
				SchemaVersion: v1.RdmaSchemaVersionV1, Cluster: "cluster-1",
				AdminNodeName: name, AdminNodeUID: name + "-uid",
				KubernetesNodeName: name, KubernetesNodeUID: name + "-k8s-uid",
				KubernetesResourceVersion: "100", ObservedAt: &metav1.Time{Time: observed},
				Labels: map[string]string{"rack": "a"}, Allocatable: allocatable,
			},
		},
	}
}

func TestDiscoverIntersectsDynamicRdmaResources(t *testing.T) {
	now := time.Now()
	nodes := []v1.Node{
		readyNode("node-a", now, map[string]string{
			"rdma/hca_shared_devices_0": "1000", "rdma/hca_shared_devices_1": "500", "example.com/other": "9",
		}),
		readyNode("node-b", now, map[string]string{
			"rdma/hca_shared_devices_0": "800", "rdma/hca_shared_devices_1": "600", "rdma/only_on_b": "1",
		}),
	}
	discovery, err := Discover(nodes, CandidateOptions{
		Cluster: "cluster-1", Workspace: "workspace-1", NodeFlavor: "hcu-8", Now: now,
	})
	assert.NilError(t, err)
	assert.DeepEqual(t, discovery.ResourceNames, []string{"rdma/hca_shared_devices_0", "rdma/hca_shared_devices_1"})
	minimum0 := discovery.MinAllocatable["rdma/hca_shared_devices_0"]
	minimum1 := discovery.MinAllocatable["rdma/hca_shared_devices_1"]
	assert.Equal(t, minimum0.String(), "800")
	assert.Equal(t, minimum1.String(), "500")
}

func TestDiscoverHonorsRequiredNodesAndRejectsStaleSnapshot(t *testing.T) {
	now := time.Now()
	nodes := []v1.Node{
		readyNode("node-a", now.Add(-20*time.Minute), map[string]string{"rdma/shca0": "1"}),
		readyNode("node-b", now, map[string]string{"rdma/shca0": "1", "rdma/shca1": "1"}),
	}
	discovery, err := Discover(nodes, CandidateOptions{
		Cluster: "cluster-1", Workspace: "workspace-1", NodeFlavor: "hcu-8",
		NodesAffinity: "required", SpecifiedNodes: []string{"node-b"}, Now: now,
	})
	assert.NilError(t, err)
	assert.DeepEqual(t, discovery.ResourceNames, []string{"rdma/shca0", "rdma/shca1"})

	_, err = Discover(nodes, CandidateOptions{
		Cluster: "cluster-1", Workspace: "workspace-1", NodeFlavor: "hcu-8", Now: now,
	})
	discoveryErr, ok := err.(*DiscoveryError)
	assert.Assert(t, ok)
	assert.Equal(t, discoveryErr.Code, CodeRdmaSnapshotStale)
}

func TestValidateSelectedRequiresExactDiscoveredSetMembership(t *testing.T) {
	discovery := &Discovery{ResourceNames: []string{"rdma/shca0", "rdma/shca1"}}
	selected, err := ValidateSelected([]string{"rdma/shca1", "rdma/shca0"}, discovery)
	assert.NilError(t, err)
	assert.DeepEqual(t, selected, []string{"rdma/shca0", "rdma/shca1"})

	_, err = ValidateSelected([]string{"rdma/shca0", "rdma/missing"}, discovery)
	discoveryErr, ok := err.(*DiscoveryError)
	assert.Assert(t, ok)
	assert.Equal(t, discoveryErr.Code, CodeInvalidRdmaSelection)
	assert.DeepEqual(t, discoveryErr.Resources, []string{"rdma/missing"})

	_, err = ValidateSelected([]string{"rdma/invalid/nested-name"}, discovery)
	discoveryErr, ok = err.(*DiscoveryError)
	assert.Assert(t, ok)
	assert.Equal(t, discoveryErr.Code, CodeInvalidRdmaSelection)
}
