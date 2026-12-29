// Modified by Hygon Information Technology Co., Ltd., 2026.

/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package resource

import (
	"context"
	"errors"
	"testing"

	testifyassert "github.com/stretchr/testify/assert"

	"github.com/agiledragon/gomonkey/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"
	ctrlruntime "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
	commonclient "github.com/HYGON-AI-DAS/SAFE/common/pkg/k8sclient"
	commonutils "github.com/HYGON-AI-DAS/SAFE/common/pkg/utils"
	rmutils "github.com/HYGON-AI-DAS/SAFE/resource-manager/pkg/utils"
)

func newNodeK8sReconciler(t *testing.T, objs ...client.Object) *NodeK8sReconciler {
	t.Helper()
	scheme, err := genMockScheme()
	assert.NoError(t, err)
	cl := ctrlfake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&v1.Node{}).
		WithObjects(objs...).
		Build()
	return &NodeK8sReconciler{
		ctx:                   context.Background(),
		ClusterBaseReconciler: &ClusterBaseReconciler{Client: cl},
		clientManager:         commonutils.NewObjectManager(),
	}
}

func TestNodeK8sReconcileNoop(t *testing.T) {
	r := newNodeK8sReconciler(t)
	res, err := r.Reconcile(context.Background(), ctrlruntime.Request{})
	assert.NoError(t, err)
	assert.Equal(t, ctrlruntime.Result{}, res)
}

func TestIsConcernedLabelsEqual(t *testing.T) {
	a := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{v1.ClusterIdLabel: "c1"}}}
	b := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{v1.ClusterIdLabel: "c1"}}}
	assert.True(t, isConcernedLabelsEqual(a, b))
	c := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{v1.ClusterIdLabel: "c2"}}}
	assert.False(t, isConcernedLabelsEqual(a, c))
}

func TestGenFaultNodeByMessage(t *testing.T) {
	fn := genFaultNodeByMessage(&nodeQueueMessage{adminNodeName: "n1", clusterName: "c1"})
	assert.Equal(t, "n1", fn.AdminName)
	assert.Equal(t, "c1", fn.ClusterName)
}

func TestDeleteConcernedMeta(t *testing.T) {
	node := &v1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{v1.ClusterIdLabel: "c1"}}}
	assert.True(t, deleteConcernedMeta(node))
	// Nothing left -> false.
	assert.False(t, deleteConcernedMeta(&v1.Node{}))
}

func TestNodeK8sIsRelevantFieldChanged(t *testing.T) {
	r := newNodeK8sReconciler(t)
	old := &corev1.Node{}
	same := old.DeepCopy()
	assert.False(t, r.isRelevantFieldChanged(old, same))

	changed := old.DeepCopy()
	changed.Spec.Unschedulable = true
	assert.True(t, r.isRelevantFieldChanged(old, changed))
}

func TestNodeK8sDoMissingNode(t *testing.T) {
	r := newNodeK8sReconciler(t)
	_, err := r.Do(context.Background(), &nodeQueueMessage{adminNodeName: "missing", action: NodeUpdate})
	assert.NoError(t, err)
}

func TestNodeK8sDoUnmanaged(t *testing.T) {
	node := &v1.Node{ObjectMeta: metav1.ObjectMeta{
		Name:   "n1",
		Labels: map[string]string{v1.ClusterIdLabel: "c1"},
	}}
	r := newNodeK8sReconciler(t, node)
	_, err := r.Do(context.Background(), &nodeQueueMessage{adminNodeName: "n1", action: NodeUnmanaged})
	assert.NoError(t, err)
	updated := &v1.Node{}
	assert.NoError(t, r.Get(context.Background(), client.ObjectKey{Name: "n1"}, updated))
	assert.Equal(t, "", v1.GetClusterId(updated))
}

func TestHandleNodeUnmanaged(t *testing.T) {
	node := &v1.Node{ObjectMeta: metav1.ObjectMeta{
		Name:   "n1",
		Labels: map[string]string{v1.ClusterIdLabel: "c1", v1.WorkspaceIdLabel: "ws1"},
	}}
	r := newNodeK8sReconciler(t, node)
	err := r.handleNodeUnmanaged(context.Background(), &nodeQueueMessage{clusterName: "c1"}, node)
	assert.NoError(t, err)
	assert.True(t, node.Status.Unschedulable)
}

func TestSyncK8sMetadata(t *testing.T) {
	adminNode := &v1.Node{ObjectMeta: metav1.ObjectMeta{Name: "n1"}}
	r := newNodeK8sReconciler(t, adminNode)
	k8sNode := &corev1.Node{ObjectMeta: metav1.ObjectMeta{
		Name:   "n1",
		Labels: map[string]string{v1.ClusterIdLabel: "c1", v1.WorkspaceIdLabel: "ws1"},
	}}
	err := r.syncK8sMetadata(context.Background(), adminNode, k8sNode)
	assert.NoError(t, err)
	assert.Equal(t, "c1", v1.GetClusterId(adminNode))
}

func TestSyncK8sStatus(t *testing.T) {
	adminNode := &v1.Node{ObjectMeta: metav1.ObjectMeta{Name: "n1"}}
	r := newNodeK8sReconciler(t, adminNode)
	k8sNode := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "n1"},
		Spec:       corev1.NodeSpec{Unschedulable: true},
		Status: corev1.NodeStatus{
			Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
		},
	}
	err := r.syncK8sStatus(context.Background(), adminNode, k8sNode)
	assert.NoError(t, err)
	assert.True(t, adminNode.Status.Unschedulable)
}

func TestProcessFaultNoConfigmap(t *testing.T) {
	adminNode := &v1.Node{ObjectMeta: metav1.ObjectMeta{Name: "n1"}}
	r := newNodeK8sReconciler(t, adminNode)
	// No fault configmap -> nil.
	err := r.processFault(context.Background(), adminNode, &nodeQueueMessage{adminNodeName: "n1"})
	assert.NoError(t, err)
}

func TestProcessFaultRecreatesDeletedActiveFault(t *testing.T) {
	ctx := context.Background()
	cluster := "c1"
	node := &v1.Node{ObjectMeta: metav1.ObjectMeta{Name: "n1"}}
	node.Spec.Cluster = &cluster
	node.Status.Conditions = []corev1.NodeCondition{{
		Type: "primus-safe.211", Status: corev1.ConditionTrue, Message: "run_nhc failed",
	}}
	config := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: common.PrimusFault, Namespace: common.PrimusSafeNamespace},
		Data: map[string]string{
			"sys_run_nhc_211": `{"id":"211","toggle":"on","action":"taint"}`,
			"other":           `{"id":"212","toggle":"on"}`,
		},
	}
	r := newNodeK8sReconciler(t, node, config)
	message := &nodeQueueMessage{clusterName: cluster, adminNodeName: node.Name, action: NodeUpdate}
	key := client.ObjectKey{Name: "n1-211"}

	require.NoError(t, r.processFault(ctx, node, message))
	original := &v1.Fault{}
	require.NoError(t, r.Get(ctx, key, original))
	require.NoError(t, r.Delete(ctx, original))

	message.oldConditions = append([]corev1.NodeCondition(nil), node.Status.Conditions...)
	require.NoError(t, r.processFault(ctx, node, message))
	recreated := &v1.Fault{}
	require.NoError(t, r.Get(ctx, key, recreated))
	assert.Equal(t, "taint", recreated.Spec.Action)
	assert.Equal(t, "run_nhc failed", recreated.Spec.Message)
	assert.True(t, recreated.Spec.IsAutoRepairEnabled)
	assert.Equal(t, &v1.FaultNode{AdminName: node.Name, ClusterName: cluster}, recreated.Spec.Node)

	require.NoError(t, r.processFault(ctx, node, message))
	same := &v1.Fault{}
	require.NoError(t, r.Get(ctx, key, same))
	assert.Equal(t, recreated.ResourceVersion, same.ResourceVersion)

	node.Status.Conditions[0].Status = corev1.ConditionFalse
	require.NoError(t, r.processFault(ctx, node, message))
	assert.True(t, apierrors.IsNotFound(r.Get(ctx, key, &v1.Fault{})))
	message.oldConditions[0].Status = corev1.ConditionFalse
	require.NoError(t, r.processFault(ctx, node, message))
	assert.True(t, apierrors.IsNotFound(r.Get(ctx, key, &v1.Fault{})))

	node.Status.Conditions[0].Status = corev1.ConditionTrue
	message.oldConditions[0].Status = corev1.ConditionTrue
	config.Data["sys_run_nhc_211"] = `{"id":"211","toggle":"off","action":"taint"}`
	require.NoError(t, r.Update(ctx, config))
	require.NoError(t, r.processFault(ctx, node, message))
	assert.True(t, apierrors.IsNotFound(r.Get(ctx, key, &v1.Fault{})))
}

func TestHandleNodeUpdateViaInformer(t *testing.T) {
	adminNode := &v1.Node{ObjectMeta: metav1.ObjectMeta{Name: "n1"}}
	r := newNodeK8sReconciler(t, adminNode)

	cs := k8sfake.NewSimpleClientset(&corev1.Node{ObjectMeta: metav1.ObjectMeta{
		Name:   "k8s-n1",
		Labels: map[string]string{v1.ClusterIdLabel: "c1"},
	}})
	patches := gomonkey.ApplyFunc(rmutils.GetK8sClientFactory,
		func(_ *commonutils.ObjectManager, _ string) (*commonclient.ClientFactory, error) {
			return commonclient.NewClientFactoryWithOnlyClient(context.Background(), "c1", cs), nil
		})
	defer patches.Reset()

	msg := &nodeQueueMessage{clusterName: "c1", k8sNodeName: "k8s-n1", adminNodeName: "n1", action: NodeUpdate}
	err := r.handleNodeUpdate(context.Background(), msg, adminNode)
	assert.NoError(t, err)
}

// --- merged from node_k8s_handler_full_test.go ---

func k8sNode(name, clusterId string) *corev1.Node {
	n := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name}}
	if clusterId != "" {
		v1.SetLabel(n, v1.ClusterIdLabel, clusterId)
	}
	return n
}

func TestNodeEventHandlerFull(t *testing.T) {
	cs := k8sfake.NewSimpleClientset()
	factory := commonclient.NewClientFactoryWithOnlyClient(context.Background(), "c1", cs)
	r := &NodeK8sReconciler{
		queue: workqueue.NewTypedRateLimitingQueueWithConfig(
			workqueue.DefaultTypedControllerRateLimiter[*nodeQueueMessage](),
			workqueue.TypedRateLimitingQueueConfig[*nodeQueueMessage]{Name: "test"}),
	}
	handler := r.nodeEventHandler(factory).(cache.ResourceEventHandlerFuncs)

	// Add event for a node belonging to c1
	handler.AddFunc(k8sNode("n1", "c1"))
	// Add event for a node NOT belonging to c1 (filtered out)
	handler.AddFunc(k8sNode("other", "c2"))
	// Managed: old not in c1, new in c1
	handler.UpdateFunc(k8sNode("n2", "c2"), k8sNode("n2", "c1"))
	// Unmanaged: old in c1, new not
	handler.UpdateFunc(k8sNode("n3", "c1"), k8sNode("n3", "c2"))
	// Delete event
	handler.DeleteFunc(k8sNode("n1", "c1"))

	assert.Positive(t, r.queue.Len())
}

func TestWatchErrorHandlerFull(t *testing.T) {
	cs := k8sfake.NewSimpleClientset()
	factory := commonclient.NewClientFactoryWithOnlyClient(context.Background(), "c1", cs)
	factory.SetValid(true, "")
	h := watchErrorHandler(context.Background(), factory)
	h(&cache.Reflector{}, errors.New("boom"))
	testifyassert.False(t, factory.IsValid())
}
