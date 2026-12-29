// Modified by Hygon Information Technology Co., Ltd., 2026.

/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package webhooks

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	admissionv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/utils/pointer"
	ctrlruntime "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/webhook"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
	commonerrors "github.com/HYGON-AI-DAS/SAFE/common/pkg/errors"
	"github.com/HYGON-AI-DAS/SAFE/utils/pkg/sets"
	"github.com/HYGON-AI-DAS/SAFE/utils/pkg/slice"
	"github.com/HYGON-AI-DAS/SAFE/utils/pkg/stringutil"
)

// AddClusterWebhook registers the cluster validation and mutation webhooks.
func AddClusterWebhook(mgr ctrlruntime.Manager, server *webhook.Server, decoder admission.Decoder) {
	(*server).Register(generateMutatePath(v1.ClusterKind), &webhook.Admission{Handler: &ClusterMutator{
		Client:  mgr.GetClient(),
		decoder: decoder,
	}})
	(*server).Register(generateValidatePath(v1.ClusterKind), &webhook.Admission{Handler: &ClusterValidator{
		Client:  mgr.GetClient(),
		decoder: decoder,
	}})
}

// ClusterMutator handles mutation logic for Cluster resources on creation.
type ClusterMutator struct {
	client.Client
	decoder admission.Decoder
}

// Handle processes cluster creation requests and applies default network plugin and finalizer.
func (m *ClusterMutator) Handle(ctx context.Context, req admission.Request) admission.Response {
	if req.Operation != admissionv1.Create {
		return admission.Allowed("")
	}

	cluster := &v1.Cluster{}
	if err := m.decoder.Decode(req, cluster); err != nil {
		return handleError(v1.ClusterKind, err)
	}
	m.mutateOnCreation(ctx, cluster)
	data, err := json.Marshal(cluster)
	if err != nil {
		return handleError(v1.ClusterKind, err)
	}
	return admission.PatchResponseFromRaw(req.Object.Raw, data)
}

// mutateOnCreation applies default values and normalizations to the cluster during creation.
func (m *ClusterMutator) mutateOnCreation(_ context.Context, cluster *v1.Cluster) {
	cluster.Name = stringutil.NormalizeName(cluster.Name)
	controllerutil.AddFinalizer(cluster, v1.ClusterFinalizer)
	if cluster.Spec.ManagementMode == "" {
		cluster.Spec.ManagementMode = v1.ClusterManagementModeProvisioned
	}
	if !cluster.IsImported() &&
		(cluster.Spec.ControlPlane.KubeNetworkPlugin == nil || *cluster.Spec.ControlPlane.KubeNetworkPlugin == "") {
		cluster.Spec.ControlPlane.KubeNetworkPlugin = pointer.String(v1.FlannelNetworkPlugin)
	}
}

// ClusterValidator validates Cluster resources on create, update, and delete operations.
type ClusterValidator struct {
	client.Client
	decoder admission.Decoder
}

// Handle validates cluster resources on create, update, and delete operations.
func (v *ClusterValidator) Handle(ctx context.Context, req admission.Request) admission.Response {
	cluster := &v1.Cluster{}
	var err error
	switch req.Operation {
	case admissionv1.Create:
		if err = v.decoder.Decode(req, cluster); err != nil {
			break
		}
		if !cluster.GetDeletionTimestamp().IsZero() {
			return admission.Allowed("")
		}
		err = v.validateOnCreation(ctx, cluster)
	case admissionv1.Update:
		if err = v.decoder.Decode(req, cluster); err != nil {
			break
		}
		if !cluster.GetDeletionTimestamp().IsZero() {
			return admission.Allowed("")
		}
		oldCluster := &v1.Cluster{}
		if err = v.decoder.DecodeRaw(req.OldObject, oldCluster); err == nil {
			err = v.validateOnUpdate(cluster, oldCluster)
		}
	default:
	}
	if err != nil {
		return handleError(v1.ClusterKind, err)
	}
	return admission.Allowed("")
}

// validateOnCreation validates cluster display name and control plane configuration on creation.
func (v *ClusterValidator) validateOnCreation(ctx context.Context, cluster *v1.Cluster) error {
	if err := validateDisplayName(v1.GetDisplayName(cluster), ""); err != nil {
		return err
	}
	if cluster.IsImported() {
		if cluster.Spec.KubeconfigSecretRef == nil || cluster.Spec.KubeconfigSecretRef.Name == "" {
			return fmt.Errorf("the kubeconfig secret reference of an imported cluster is empty")
		}
		namespace := cluster.Spec.KubeconfigSecretRef.Namespace
		if namespace == "" {
			namespace = common.PrimusSafeNamespace
		}
		if namespace != common.PrimusSafeNamespace {
			return fmt.Errorf("the imported kubeconfig secret must be in namespace %s", common.PrimusSafeNamespace)
		}
		key := cluster.Spec.KubeconfigSecretRef.Key
		if key == "" {
			key = "config"
		}
		secret := &corev1.Secret{}
		if err := v.Get(ctx, types.NamespacedName{Namespace: namespace, Name: cluster.Spec.KubeconfigSecretRef.Name}, secret); err != nil {
			return fmt.Errorf("get imported kubeconfig secret: %w", err)
		}
		if len(secret.Data[key]) == 0 {
			return fmt.Errorf("the imported kubeconfig secret does not contain key %q", key)
		}
		if cluster.Spec.ImportPolicy != nil && cluster.Spec.ImportPolicy.AutoDiscoverNodes {
			if cluster.Spec.ImportPolicy.NodeFlavor == "" || cluster.Spec.ImportPolicy.NodeTemplate == "" {
				return fmt.Errorf("nodeFlavor and nodeTemplate are required for automatic node discovery")
			}
			if err := v.Get(ctx, types.NamespacedName{Name: cluster.Spec.ImportPolicy.NodeFlavor}, &v1.NodeFlavor{}); err != nil {
				return fmt.Errorf("get imported node flavor: %w", err)
			}
			if err := v.Get(ctx, types.NamespacedName{Name: cluster.Spec.ImportPolicy.NodeTemplate}, &v1.NodeTemplate{}); err != nil {
				return fmt.Errorf("get imported node template: %w", err)
			}
		}
		if cluster.Spec.ImportPolicy != nil && cluster.Spec.ImportPolicy.ManageAddons &&
			!cluster.Spec.ImportPolicy.AllowClusterResourceMutation {
			return fmt.Errorf("manageAddons requires allowClusterResourceMutation")
		}
	} else {
		if err := v.validateControlPlane(ctx, cluster); err != nil {
			return err
		}
	}
	if err := validateLabels(cluster.GetLabels()); err != nil {
		return err
	}
	return nil
}

// validateControlPlane validates control plane nodes and network configuration.
func (v *ClusterValidator) validateControlPlane(ctx context.Context, cluster *v1.Cluster) error {
	if len(cluster.Spec.ControlPlane.Nodes) == 0 {
		return fmt.Errorf("the KubeControlPlane nodes of spec are empty")
	}
	if err := v.validateNodesInUse(ctx, cluster); err != nil {
		return err
	}
	if err := v.validateNodesReady(ctx, cluster); err != nil {
		return err
	}
	if cluster.Spec.ControlPlane.KubePodsSubnet == nil || *cluster.Spec.ControlPlane.KubePodsSubnet == "" {
		return fmt.Errorf("the KubePodsSubnet of spec is empty")
	}
	if cluster.Spec.ControlPlane.KubeServiceAddress == nil || *cluster.Spec.ControlPlane.KubeServiceAddress == "" {
		return fmt.Errorf("the KubeServiceAddress of spec is empty")
	}
	if cluster.Spec.ControlPlane.NodeLocalDNSIP == nil || *cluster.Spec.ControlPlane.NodeLocalDNSIP == "" {
		return fmt.Errorf("the NodeLocalDNSIP of spec is empty")
	}
	if cluster.Spec.ControlPlane.KubeSprayImage == nil || *cluster.Spec.ControlPlane.KubeSprayImage == "" {
		return fmt.Errorf("the KubeSprayImage of spec is empty")
	}
	return nil
}

// validateNodesInUse ensures the nodes are not already used by other clusters.
func (v *ClusterValidator) validateNodesInUse(ctx context.Context, cluster *v1.Cluster) error {
	clusterList := &v1.ClusterList{}
	if err := v.List(ctx, clusterList); err != nil {
		return err
	}
	currentNodesSet := sets.NewSet()
	for _, cl := range clusterList.Items {
		for _, n := range cl.Spec.ControlPlane.Nodes {
			currentNodesSet.Insert(n)
		}
	}
	for _, n := range cluster.Spec.ControlPlane.Nodes {
		if currentNodesSet.Has(n) {
			return commonerrors.NewAlreadyExist(fmt.Sprintf("the node(%s) is already in use", n))
		}
	}
	return nil
}

// validateNodesReady ensures all control plane nodes are in ready state.
func (v *ClusterValidator) validateNodesReady(ctx context.Context, cluster *v1.Cluster) error {
	for _, n := range cluster.Spec.ControlPlane.Nodes {
		adminNode, err := getNode(ctx, v.Client, n)
		if err != nil {
			return err
		}
		if !adminNode.IsMachineReady() {
			return commonerrors.NewConflict(fmt.Sprintf("the node(%s) is not ready", n))
		}
	}
	return nil
}

// validateOnUpdate validates immutable fields are not changed during cluster update.
func (v *ClusterValidator) validateOnUpdate(newCluster, oldCluster *v1.Cluster) error {
	if err := v.validateImmutableFields(newCluster, oldCluster); err != nil {
		return err
	}
	if err := validateLabels(newCluster.GetLabels()); err != nil {
		return err
	}
	return nil
}

// validateImmutableFields ensures control plane nodes cannot be modified.
func (v *ClusterValidator) validateImmutableFields(newCluster, oldCluster *v1.Cluster) error {
	if newCluster.Spec.ManagementMode != oldCluster.Spec.ManagementMode {
		return field.Forbidden(field.NewPath("spec").Key("managementMode"), "immutable")
	}
	if !reflect.DeepEqual(newCluster.Spec.KubeconfigSecretRef, oldCluster.Spec.KubeconfigSecretRef) {
		return field.Forbidden(field.NewPath("spec").Key("kubeconfigSecretRef"), "immutable")
	}
	if !reflect.DeepEqual(newCluster.Spec.ImportPolicy, oldCluster.Spec.ImportPolicy) {
		if !newCluster.IsImported() || newCluster.Spec.ImportPolicy == nil || oldCluster.Spec.ImportPolicy == nil {
			return field.Forbidden(field.NewPath("spec").Key("importPolicy"), "immutable except for imported capability toggles")
		}
		oldPolicy := oldCluster.Spec.ImportPolicy.DeepCopy()
		oldPolicy.AllowClusterResourceMutation = newCluster.Spec.ImportPolicy.AllowClusterResourceMutation
		oldPolicy.ManageAddons = newCluster.Spec.ImportPolicy.ManageAddons
		if !reflect.DeepEqual(newCluster.Spec.ImportPolicy, oldPolicy) {
			return field.Forbidden(field.NewPath("spec").Key("importPolicy"), "node discovery and mapping fields are immutable")
		}
		if newCluster.Spec.ImportPolicy.ManageAddons && !newCluster.Spec.ImportPolicy.AllowClusterResourceMutation {
			return field.Forbidden(field.NewPath("spec").Key("importPolicy").Key("manageAddons"),
				"requires allowClusterResourceMutation")
		}
	}
	if !slice.EqualIgnoreOrder(newCluster.Spec.ControlPlane.Nodes, oldCluster.Spec.ControlPlane.Nodes) {
		return field.Forbidden(field.NewPath("spec").Key("controlPlane").
			Key("nodes"), "immutable")
	}
	return nil
}

// getCluster retrieves the requested information.
func getCluster(ctx context.Context, cli client.Client, clusterId string) (*v1.Cluster, error) {
	if clusterId == "" {
		return nil, nil
	}
	cluster := &v1.Cluster{}
	if err := cli.Get(ctx, client.ObjectKey{Name: clusterId}, cluster); err != nil {
		return nil, err
	}
	return cluster, nil
}
