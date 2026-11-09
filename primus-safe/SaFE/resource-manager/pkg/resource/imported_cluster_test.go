// SPDX-License-Identifier: Apache-2.0

/*
 * Copyright (C) 2026 Hygon Information Technology Co., Ltd.
 * See LICENSE for license information.
 */

package resource

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
	commonclient "github.com/HYGON-AI-DAS/SAFE/common/pkg/k8sclient"
	commonutils "github.com/HYGON-AI-DAS/SAFE/common/pkg/utils"
)

func newImportedClusterReconcilerForTest(
	t *testing.T, clusterName string, target *k8sfake.Clientset, objects ...ctrlclient.Object,
) (*ClusterReconciler, ctrlclient.Client) {
	t.Helper()
	scheme, err := genMockScheme()
	require.NoError(t, err)
	management := ctrlfake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&v1.Cluster{}, &v1.Node{}).
		WithObjects(objects...).
		Build()
	manager := commonutils.NewObjectManager()
	if target != nil {
		require.NoError(t, manager.Add(clusterName,
			commonclient.NewClientFactoryWithOnlyClient(context.Background(), clusterName, target)))
	}
	return &ClusterReconciler{
		ClusterBaseReconciler: &ClusterBaseReconciler{Client: management},
		clientManager:         manager,
	}, management
}

func importedCluster(name string, policy *v1.ClusterImportPolicy) *v1.Cluster {
	return &v1.Cluster{
		TypeMeta: metav1.TypeMeta{APIVersion: v1.SchemeGroupVersion.String(), Kind: v1.ClusterKind},
		ObjectMeta: metav1.ObjectMeta{
			Name:       name,
			Finalizers: []string{v1.ClusterFinalizer},
		},
		Spec: v1.ClusterSpec{
			ManagementMode: v1.ClusterManagementModeImported,
			ImportPolicy:   policy,
		},
	}
}

func TestImportedClusterControlPlaneDeleteDoesNotCreateKubesprayResources(t *testing.T) {
	ctx := context.Background()
	cluster := importedCluster("imported-control-plane", nil)
	now := metav1.Now()
	cluster.DeletionTimestamp = &now
	r, management := newImportedClusterReconcilerForTest(t, cluster.Name, nil, cluster)

	require.NoError(t, r.guaranteeClusterControlPlane(ctx, cluster))
	stored := &v1.Cluster{}
	require.NoError(t, management.Get(ctx, types.NamespacedName{Name: cluster.Name}, stored))
	assert.Equal(t, v1.DeletedPhase, stored.Status.ControlPlaneStatus.Phase)

	pods := &corev1.PodList{}
	require.NoError(t, management.List(ctx, pods))
	assert.Empty(t, pods.Items, "Imported mode must not create a Kubespray worker Pod")
	secrets := &corev1.SecretList{}
	require.NoError(t, management.List(ctx, secrets))
	assert.Empty(t, secrets.Items, "Imported mode must not generate an SSH Secret")
}

func TestGuaranteeImportedNodesCreatesInventoryAndSyncsRealResources(t *testing.T) {
	ctx := context.Background()
	policy := &v1.ClusterImportPolicy{
		AutoDiscoverNodes: true,
		LabelNodes:        true,
		NodeFlavor:        "hygon-bw",
		NodeTemplate:      "existing-cluster-noop",
	}
	cluster := importedCluster("imported-c1", policy)
	flavor := &v1.NodeFlavor{ObjectMeta: metav1.ObjectMeta{Name: policy.NodeFlavor}}
	template := &v1.NodeTemplate{ObjectMeta: metav1.ObjectMeta{Name: policy.NodeTemplate}}
	targetNode := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name:   "worker-1",
			Labels: map[string]string{"keep.example/label": "keep"},
		},
		Spec: corev1.NodeSpec{
			Taints: []corev1.Taint{{Key: "dedicated", Value: "training", Effect: corev1.TaintEffectNoSchedule}},
		},
		Status: corev1.NodeStatus{
			Addresses:  []corev1.NodeAddress{{Type: corev1.NodeInternalIP, Address: "10.0.0.11"}},
			Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
			Allocatable: corev1.ResourceList{
				corev1.ResourceCPU:                                resource.MustParse("128"),
				corev1.ResourceMemory:                             resource.MustParse("1Ti"),
				corev1.ResourceName(v1.HygonHcuResourceName):      resource.MustParse("8"),
				corev1.ResourceName("unrelated.example/resource"): resource.MustParse("99"),
			},
		},
	}
	target := k8sfake.NewSimpleClientset(targetNode)
	r, management := newImportedClusterReconcilerForTest(t, cluster.Name, target, cluster, flavor, template)

	require.NoError(t, r.guaranteeImportedNodes(ctx, cluster))
	adminNode := &v1.Node{}
	require.NoError(t, management.Get(ctx, types.NamespacedName{Name: targetNode.Name}, adminNode))
	assert.Equal(t, v1.TrueStr, v1.GetAnnotation(adminNode, v1.NodeImportedAnnotation))
	assert.Equal(t, cluster.Name, adminNode.GetSpecCluster())
	assert.Equal(t, v1.NodeReady, adminNode.Status.MachineStatus.Phase)
	assert.Equal(t, v1.NodeManaged, adminNode.Status.ClusterStatus.Phase)
	assert.Equal(t, "10.0.0.11", adminNode.Status.MachineStatus.PrivateIP)
	assert.Equal(t, int64(128), adminNode.Status.Resources.Cpu().Value())
	assert.Equal(t, int64(8), adminNode.Status.Resources.Name(corev1.ResourceName(v1.HygonHcuResourceName), resource.DecimalSI).Value())
	_, unrelatedCopied := adminNode.Status.Resources[corev1.ResourceName("unrelated.example/resource")]
	assert.False(t, unrelatedCopied, "only resources understood by SaFE should be copied")
	assert.Equal(t, targetNode.Spec.Taints, adminNode.Status.Taints)
	assert.Equal(t, targetNode.Status.Conditions, adminNode.Status.Conditions)

	labeled, err := target.CoreV1().Nodes().Get(ctx, targetNode.Name, metav1.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, cluster.Name, labeled.Labels[v1.ClusterIdLabel])
	assert.Equal(t, targetNode.Name, labeled.Labels[v1.NodeIdLabel])
	assert.Equal(t, "keep", labeled.Labels["keep.example/label"])
}

func TestImportedClusterDefaultPolicyDoesNotMutateTargetNodes(t *testing.T) {
	ctx := context.Background()
	cluster := importedCluster("read-only-c1", nil)
	targetNode := &corev1.Node{ObjectMeta: metav1.ObjectMeta{
		Name: "worker-1", Labels: map[string]string{"keep.example/label": "keep"},
	}}
	target := k8sfake.NewSimpleClientset(targetNode)
	r, management := newImportedClusterReconcilerForTest(t, cluster.Name, target, cluster)

	require.NoError(t, r.guaranteeImportedNodes(ctx, cluster))
	assert.True(t, errors.IsNotFound(management.Get(ctx,
		types.NamespacedName{Name: targetNode.Name}, &v1.Node{})))
	stored, err := target.CoreV1().Nodes().Get(ctx, targetNode.Name, metav1.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"keep.example/label": "keep"}, stored.Labels)
}

func TestReconcileImportedNodeSyncsWorkspaceWhenMutationAllowed(t *testing.T) {
	ctx := context.Background()
	policy := &v1.ClusterImportPolicy{
		LabelNodes:                   true,
		AllowClusterResourceMutation: true,
		NodeFlavor:                   "hygon-bw",
	}
	cluster := importedCluster("imported-workspace", policy)
	flavor := &v1.NodeFlavor{ObjectMeta: metav1.ObjectMeta{Name: policy.NodeFlavor}}
	adminNode := genMockAdminNode("worker-1", cluster.Name, flavor)
	adminNode.Annotations = map[string]string{v1.NodeImportedAnnotation: v1.TrueStr}
	adminNode.Spec.Workspace = pointerStr("workspace-1")
	targetNode := &corev1.Node{ObjectMeta: metav1.ObjectMeta{
		Name: "worker-1",
		Labels: map[string]string{
			v1.ClusterIdLabel: cluster.Name,
			v1.NodeIdLabel:    "worker-1",
		},
	}}
	target := k8sfake.NewSimpleClientset(targetNode)
	scheme, err := genMockScheme()
	require.NoError(t, err)
	management := ctrlfake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&v1.Cluster{}, &v1.Node{}).
		WithObjects(cluster, flavor, adminNode).
		Build()
	manager := commonutils.NewObjectManager()
	require.NoError(t, manager.Add(cluster.Name,
		commonclient.NewClientFactoryWithOnlyClient(ctx, cluster.Name, target)))
	r := &NodeReconciler{
		ClusterBaseReconciler: &ClusterBaseReconciler{Client: management},
		clientManager:         manager,
	}

	_, err = r.reconcileImportedNode(ctx, cluster, adminNode)
	require.NoError(t, err)
	storedTarget, err := target.CoreV1().Nodes().Get(ctx, targetNode.Name, metav1.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, "workspace-1", v1.GetWorkspaceId(storedTarget))
	storedAdmin := &v1.Node{}
	require.NoError(t, management.Get(ctx, types.NamespacedName{Name: adminNode.Name}, storedAdmin))
	assert.Equal(t, "workspace-1", v1.GetWorkspaceId(storedAdmin))
}

func TestDeleteImportedClusterDetachesWithoutDeletingRealNodeOrRunningReset(t *testing.T) {
	ctx := context.Background()
	policy := &v1.ClusterImportPolicy{LabelNodes: true}
	cluster := importedCluster("detach-c1", policy)
	cluster.Spec.KubeconfigSecretRef = &v1.KubeconfigSecretReference{
		Name: "detach-c1-kubeconfig", Namespace: common.PrimusSafeNamespace, Key: "config",
	}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      cluster.Spec.KubeconfigSecretRef.Name,
			Namespace: common.PrimusSafeNamespace,
			Labels: map[string]string{
				importedKubeconfigManagedLabel: v1.TrueStr,
				v1.ClusterIdLabel:              cluster.Name,
			},
		},
		Data: map[string][]byte{"config": []byte("sensitive")},
	}
	clusterName := cluster.Name
	adminNode := &v1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "worker-1",
			Labels:      map[string]string{v1.ClusterIdLabel: cluster.Name},
			Annotations: map[string]string{v1.NodeImportedAnnotation: v1.TrueStr},
		},
		Spec: v1.NodeSpec{Cluster: &clusterName},
	}
	targetNode := &corev1.Node{ObjectMeta: metav1.ObjectMeta{
		Name: "worker-1",
		Labels: map[string]string{
			v1.ClusterIdLabel:    cluster.Name,
			v1.NodeIdLabel:       "worker-1",
			"keep.example/label": "keep",
		},
	}}
	target := k8sfake.NewSimpleClientset(targetNode)
	r, management := newImportedClusterReconcilerForTest(
		t, cluster.Name, target, cluster, secret, adminNode)

	require.NoError(t, r.delete(ctx, cluster))
	realNode, err := target.CoreV1().Nodes().Get(ctx, targetNode.Name, metav1.GetOptions{})
	require.NoError(t, err, "detaching must not delete the real Kubernetes Node")
	assert.NotContains(t, realNode.Labels, v1.ClusterIdLabel)
	assert.NotContains(t, realNode.Labels, v1.NodeIdLabel)
	assert.Equal(t, "keep", realNode.Labels["keep.example/label"])
	for _, action := range target.Actions() {
		assert.False(t, action.GetVerb() == "delete" && action.GetResource().Resource == "nodes",
			"Imported detach must never issue a Kubernetes Node delete")
		assert.False(t, action.GetResource().Resource == "pods",
			"Imported detach must never create a Kubespray reset Pod")
	}
	assert.True(t, errors.IsNotFound(management.Get(ctx,
		types.NamespacedName{Name: adminNode.Name}, &v1.Node{})))
	assert.True(t, errors.IsNotFound(management.Get(ctx,
		types.NamespacedName{Namespace: secret.Namespace, Name: secret.Name}, &corev1.Secret{})))
	storedCluster := &v1.Cluster{}
	require.NoError(t, management.Get(ctx, types.NamespacedName{Name: cluster.Name}, storedCluster))
	assert.NotContains(t, storedCluster.Finalizers, v1.ClusterFinalizer)
}

func TestCleanupImportedKubeconfigSecretPreservesUserManagedSecret(t *testing.T) {
	ctx := context.Background()
	cluster := importedCluster("external-secret-c1", nil)
	cluster.Spec.KubeconfigSecretRef = &v1.KubeconfigSecretReference{
		Name: "user-managed-kubeconfig", Namespace: common.PrimusSafeNamespace, Key: "config",
	}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: cluster.Spec.KubeconfigSecretRef.Name, Namespace: common.PrimusSafeNamespace},
		Data:       map[string][]byte{"config": []byte("sensitive")},
	}
	r, management := newImportedClusterReconcilerForTest(t, cluster.Name, nil, cluster, secret)

	require.NoError(t, r.cleanupImportedKubeconfigSecret(ctx, cluster))
	require.NoError(t, management.Get(ctx,
		types.NamespacedName{Namespace: secret.Namespace, Name: secret.Name}, &corev1.Secret{}))
}
