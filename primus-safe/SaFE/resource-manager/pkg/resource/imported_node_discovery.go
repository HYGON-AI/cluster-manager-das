// SPDX-License-Identifier: Apache-2.0

/*
 * Copyright (C) 2026 Hygon Information Technology Co., Ltd.
 * See LICENSE for license information.
 */

package resource

import (
	"context"
	"fmt"
	"reflect"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	commonnodes "github.com/HYGON-AI-DAS/SAFE/common/pkg/nodes"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/quantity"
	commonutils "github.com/HYGON-AI-DAS/SAFE/common/pkg/utils"
	"github.com/HYGON-AI-DAS/SAFE/resource-manager/pkg/utils"
)

func importedNodeClusterID(node *v1.Node) string {
	if node == nil {
		return ""
	}
	if clusterID := node.GetSpecCluster(); clusterID != "" {
		return clusterID
	}
	if clusterID := v1.GetClusterId(node); clusterID != "" {
		return clusterID
	}
	if node.Status.ClusterStatus.Cluster != nil {
		return *node.Status.ClusterStatus.Cluster
	}
	return ""
}

// guaranteeImportedNodes discovers existing Kubernetes Nodes and creates the
// corresponding SaFE Node resources. It never joins, drains, resets or reboots
// a machine. Existing SaFE Node resources are not overwritten.
func (r *ClusterReconciler) guaranteeImportedNodes(ctx context.Context, cluster *v1.Cluster) error {
	policy := cluster.Spec.ImportPolicy
	if policy == nil || !policy.AutoDiscoverNodes {
		return nil
	}
	if policy.NodeFlavor == "" {
		return fmt.Errorf("imported cluster %s has automatic node discovery enabled but no nodeFlavor", cluster.Name)
	}
	if policy.NodeTemplate == "" {
		return fmt.Errorf("imported cluster %s has automatic node discovery enabled but no nodeTemplate", cluster.Name)
	}
	if err := r.Get(ctx, types.NamespacedName{Name: policy.NodeFlavor}, &v1.NodeFlavor{}); err != nil {
		return fmt.Errorf("get imported node flavor %s: %w", policy.NodeFlavor, err)
	}
	if err := r.Get(ctx, types.NamespacedName{Name: policy.NodeTemplate}, &v1.NodeTemplate{}); err != nil {
		return fmt.Errorf("get imported node template %s: %w", policy.NodeTemplate, err)
	}

	k8sClients, err := utils.GetK8sClientFactory(r.clientManager, cluster.Name)
	if err != nil {
		return fmt.Errorf("the imported cluster(%s) client is not ready: %w", cluster.Name, err)
	}
	if !k8sClients.IsValid() {
		return fmt.Errorf("the imported cluster(%s) client is not valid", cluster.Name)
	}
	nodes, err := k8sClients.ClientSet().CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("list nodes in imported cluster %s: %w", cluster.Name, err)
	}
	for i := range nodes.Items {
		if err = r.guaranteeImportedNode(ctx, cluster, &nodes.Items[i]); err != nil {
			return err
		}
	}
	return nil
}

func (r *ClusterReconciler) guaranteeImportedNode(
	ctx context.Context, cluster *v1.Cluster, k8sNode *corev1.Node,
) error {
	policy := cluster.Spec.ImportPolicy
	adminNode := &v1.Node{}
	err := r.Get(ctx, types.NamespacedName{Name: k8sNode.Name}, adminNode)
	if err == nil {
		clusterID := importedNodeClusterID(adminNode)
		if clusterID != "" && clusterID != cluster.Name {
			return fmt.Errorf("SaFE Node %s already belongs to cluster %s", adminNode.Name, clusterID)
		}
		if clusterID == "" && v1.GetAnnotation(adminNode, v1.NodeImportedAnnotation) != v1.TrueStr {
			return fmt.Errorf("SaFE Node %s already exists and is not an imported inventory record", adminNode.Name)
		}
		if adminNode.GetSpecCluster() == "" {
			before := adminNode.DeepCopy()
			clusterName := cluster.Name
			adminNode.Spec.Cluster = &clusterName
			if err = r.Patch(ctx, adminNode, client.MergeFrom(before)); err != nil {
				return err
			}
		}
		if policy.LabelNodes {
			if err = labelImportedK8sNode(ctx, cluster.Name, k8sNode.Name,
				r.clientManager, false); err != nil {
				return err
			}
		}
		return syncImportedAdminNode(ctx, r.Client, cluster, adminNode, k8sNode)
	}
	if !apierrors.IsNotFound(err) {
		return err
	}

	// Validate management-plane ownership before modifying the real Kubernetes
	// Node. This avoids leaving mapping labels behind when a conflicting SaFE
	// Node record already exists.
	if policy.LabelNodes {
		if err := labelImportedK8sNode(ctx, cluster.Name, k8sNode.Name,
			r.clientManager, false); err != nil {
			return err
		}
	}

	clusterName := cluster.Name
	hostname := k8sNode.Name
	port := int32(22)
	adminNode = &v1.Node{
		TypeMeta: metav1.TypeMeta{APIVersion: v1.SchemeGroupVersion.String(), Kind: v1.NodeKind},
		ObjectMeta: metav1.ObjectMeta{
			Name: k8sNode.Name,
			Labels: map[string]string{
				v1.DisplayNameLabel:  k8sNode.Name,
				v1.ClusterIdLabel:    cluster.Name,
				v1.NodeIdLabel:       k8sNode.Name,
				v1.NodeFlavorIdLabel: policy.NodeFlavor,
			},
			Annotations: map[string]string{
				v1.NodeTemplateInstalledAnnotation: v1.TrueStr,
				v1.NodeImportedAnnotation:          v1.TrueStr,
			},
		},
		Spec: v1.NodeSpec{
			Cluster:   &clusterName,
			Hostname:  &hostname,
			PrivateIP: commonnodes.GetInternalIp(k8sNode),
			Port:      &port,
			NodeFlavor: &corev1.ObjectReference{
				APIVersion: v1.SchemeGroupVersion.String(), Kind: v1.NodeFlavorKind, Name: policy.NodeFlavor,
			},
			NodeTemplate: &corev1.ObjectReference{
				APIVersion: v1.SchemeGroupVersion.String(), Kind: v1.NodeTemplateKind, Name: policy.NodeTemplate,
			},
		},
	}
	if _, ok := k8sNode.Labels[v1.KubernetesControlPlane]; ok {
		adminNode.Labels[v1.KubernetesControlPlane] = ""
	}
	if err = r.Create(ctx, adminNode); err != nil {
		if policy.LabelNodes {
			_ = labelImportedK8sNode(ctx, cluster.Name, k8sNode.Name, r.clientManager, true)
		}
		return fmt.Errorf("create imported SaFE Node %s: %w", adminNode.Name, err)
	}
	if err = syncImportedAdminNode(ctx, r.Client, cluster, adminNode, k8sNode); err != nil {
		return err
	}
	klog.Infof("discovered Kubernetes Node %s for imported cluster %s", k8sNode.Name, cluster.Name)
	return nil
}

func syncImportedAdminNode(
	ctx context.Context, managementClient client.Client, cluster *v1.Cluster, adminNode *v1.Node, k8sNode *corev1.Node,
) error {
	metadataBefore := adminNode.DeepCopy()
	v1.SetLabel(adminNode, v1.ClusterIdLabel, cluster.Name)
	v1.SetLabel(adminNode, v1.NodeIdLabel, k8sNode.Name)
	if workspace := v1.GetWorkspaceId(k8sNode); workspace != "" {
		v1.SetLabel(adminNode, v1.WorkspaceIdLabel, workspace)
	} else {
		v1.RemoveLabel(adminNode, v1.WorkspaceIdLabel)
	}
	if cluster.Spec.ImportPolicy != nil && cluster.Spec.ImportPolicy.NodeFlavor != "" {
		v1.SetLabel(adminNode, v1.NodeFlavorIdLabel, cluster.Spec.ImportPolicy.NodeFlavor)
	}
	v1.SetAnnotation(adminNode, v1.NodeTemplateInstalledAnnotation, v1.TrueStr)
	v1.SetAnnotation(adminNode, v1.NodeImportedAnnotation, v1.TrueStr)
	if !reflect.DeepEqual(metadataBefore.ObjectMeta, adminNode.ObjectMeta) {
		if err := managementClient.Patch(ctx, adminNode, client.MergeFrom(metadataBefore)); err != nil {
			return err
		}
		if err := managementClient.Get(ctx, types.NamespacedName{Name: adminNode.Name}, adminNode); err != nil {
			return err
		}
	}

	statusBefore := adminNode.DeepCopy()
	now := metav1.NewTime(time.Now().UTC())
	clusterName := cluster.Name
	adminNode.Status.MachineStatus = v1.MachineStatus{
		HostName: k8sNode.Name, PrivateIP: commonnodes.GetInternalIp(k8sNode), Phase: v1.NodeReady, UpdateTime: &now,
	}
	adminNode.Status.ClusterStatus.Cluster = &clusterName
	adminNode.Status.ClusterStatus.Phase = v1.NodeManaged
	adminNode.Status.Unschedulable = k8sNode.Spec.Unschedulable
	adminNode.Status.Taints = append([]corev1.Taint(nil), k8sNode.Spec.Taints...)
	adminNode.Status.Conditions = append([]corev1.NodeCondition(nil), k8sNode.Status.Conditions...)
	adminNode.Status.Resources = quantity.GetConcernedResources(k8sNode.Status.Allocatable)
	if reflect.DeepEqual(statusBefore.Status, adminNode.Status) {
		return nil
	}
	return managementClient.Status().Patch(ctx, adminNode, client.MergeFrom(statusBefore))
}

func (r *ClusterReconciler) detachImportedClusterNodes(ctx context.Context, cluster *v1.Cluster) {
	if cluster.Spec.ImportPolicy == nil || !cluster.Spec.ImportPolicy.LabelNodes {
		return
	}
	k8sClients, err := utils.GetK8sClientFactory(r.clientManager, cluster.Name)
	if err != nil || !k8sClients.IsValid() {
		klog.Warningf("cannot remove SaFE mapping labels while detaching imported cluster %s: %v", cluster.Name, err)
		return
	}
	nodes, err := k8sClients.ClientSet().CoreV1().Nodes().List(ctx, metav1.ListOptions{
		LabelSelector: fmt.Sprintf("%s=%s", v1.ClusterIdLabel, cluster.Name),
	})
	if err != nil {
		klog.Warningf("cannot list nodes while detaching imported cluster %s: %v", cluster.Name, err)
		return
	}
	for i := range nodes.Items {
		if err = labelImportedK8sNode(ctx, cluster.Name, nodes.Items[i].Name, r.clientManager, true); err != nil {
			klog.Warningf("cannot remove SaFE mapping labels from Kubernetes Node %s: %v", nodes.Items[i].Name, err)
		}
	}
}

// labelImportedK8sNode adds or removes only SaFE's two mapping labels. A
// conflicting owner is rejected instead of being overwritten.
func labelImportedK8sNode(
	ctx context.Context, clusterName, nodeName string, clientManager *commonutils.ObjectManager, detach bool,
) error {
	k8sClients, err := utils.GetK8sClientFactory(clientManager, clusterName)
	if err != nil {
		return fmt.Errorf("the imported cluster(%s) client is not ready: %w", clusterName, err)
	}
	if !k8sClients.IsValid() {
		return fmt.Errorf("the imported cluster(%s) client is not valid", clusterName)
	}
	node, err := k8sClients.ClientSet().CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	before := node.DeepCopy()
	if node.Labels == nil {
		node.Labels = make(map[string]string)
	}
	if detach {
		if node.Labels[v1.ClusterIdLabel] == clusterName {
			delete(node.Labels, v1.ClusterIdLabel)
		}
		if node.Labels[v1.NodeIdLabel] == nodeName {
			delete(node.Labels, v1.NodeIdLabel)
		}
	} else {
		if owner := node.Labels[v1.ClusterIdLabel]; owner != "" && owner != clusterName {
			return fmt.Errorf("Kubernetes Node %s already belongs to SaFE cluster %s", nodeName, owner)
		}
		if owner := node.Labels[v1.NodeIdLabel]; owner != "" && owner != nodeName {
			return fmt.Errorf("Kubernetes Node %s already maps to SaFE Node %s", nodeName, owner)
		}
		node.Labels[v1.ClusterIdLabel] = clusterName
		node.Labels[v1.NodeIdLabel] = nodeName
	}
	if reflect.DeepEqual(before.Labels, node.Labels) {
		return nil
	}
	_, err = k8sClients.ClientSet().CoreV1().Nodes().Update(ctx, node, metav1.UpdateOptions{})
	return err
}
