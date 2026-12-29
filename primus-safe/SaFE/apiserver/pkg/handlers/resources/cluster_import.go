/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package resources

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/apiserver/pkg/handlers/authority"
	"github.com/HYGON-AI-DAS/SAFE/apiserver/pkg/handlers/resources/view"
	apiutils "github.com/HYGON-AI-DAS/SAFE/apiserver/pkg/utils"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
	commonerrors "github.com/HYGON-AI-DAS/SAFE/common/pkg/errors"
	"github.com/HYGON-AI-DAS/SAFE/utils/pkg/stringutil"
)

const (
	importedKubeconfigKey          = "config"
	importedKubeconfigManagedLabel = "primus-safe.cluster.kubeconfig.managed"
	maxImportedKubeconfigSize      = 1024 * 1024
)

func importedKubeconfigFingerprint(raw []byte) string {
	sum := sha256.Sum256(raw)
	return fmt.Sprintf("%x", sum[:])
}

func (h *Handler) ValidateImportedCluster(c *gin.Context) {
	handle(c, h.validateImportedCluster)
}

func (h *Handler) ImportCluster(c *gin.Context) {
	handle(c, h.importCluster)
}

// ensureImportedClusterMutationAllowed protects read-only imports at the API
// boundary. Controllers also check this policy for cluster bootstrap work, but
// rejecting user writes here avoids creating Workspace/Workload/Addon desired
// state that can never be reconciled safely.
func (h *Handler) ensureImportedClusterMutationAllowed(
	ctx context.Context, clusterID string, requireAddonManagement bool,
) error {
	cluster, err := h.getAdminCluster(ctx, clusterID)
	if err != nil {
		return err
	}
	if !cluster.IsImported() {
		return nil
	}
	policy := cluster.Spec.ImportPolicy
	if policy == nil || !policy.AllowClusterResourceMutation {
		return commonerrors.NewConflict(fmt.Sprintf(
			"imported cluster %s is read-only; enable allowClusterResourceMutation before creating data-plane resources",
			cluster.Name))
	}
	if requireAddonManagement && !policy.ManageAddons {
		return commonerrors.NewConflict(fmt.Sprintf(
			"addon management is disabled for imported cluster %s", cluster.Name))
	}
	return nil
}

func (h *Handler) ensureWorkspaceClusterMutationAllowed(ctx context.Context, workspaceID string) error {
	workspace, err := h.getAdminWorkspace(ctx, workspaceID)
	if err != nil {
		return err
	}
	return h.ensureImportedClusterMutationAllowed(ctx, workspace.Spec.Cluster, false)
}

func (h *Handler) authorizeClusterCreate(ctx context.Context, c *gin.Context) (*v1.User, error) {
	requestUser, err := h.getAndSetUsername(c)
	if err != nil {
		return nil, err
	}
	if err = h.accessController.Authorize(authority.AccessInput{
		Context: ctx, ResourceKind: v1.ClusterKind, Verb: v1.CreateVerb, User: requestUser,
	}); err != nil {
		return nil, err
	}
	return requestUser, nil
}

func (h *Handler) validateImportedCluster(c *gin.Context) (interface{}, error) {
	requestUser, err := h.authorizeClusterCreate(c.Request.Context(), c)
	if err != nil {
		return nil, err
	}
	req := &view.ValidateImportedClusterRequest{}
	if _, err = apiutils.ParseRequestBody(c.Request, req); err != nil {
		return nil, err
	}
	raw, err := h.resolveImportedKubeconfig(c.Request.Context(), req.Kubeconfig, req.SecretName, requestUser)
	if err != nil {
		return nil, err
	}
	result, _, err := inspectImportedKubeconfig(c.Request.Context(), raw)
	return result, err
}

func (h *Handler) importCluster(c *gin.Context) (interface{}, error) {
	ctx := c.Request.Context()
	requestUser, err := h.authorizeClusterCreate(ctx, c)
	if err != nil {
		return nil, err
	}
	req := &view.ImportClusterRequest{}
	if _, err = apiutils.ParseRequestBody(c.Request, req); err != nil {
		return nil, err
	}
	req.Name = stringutil.NormalizeName(req.Name)
	if req.Name == "" {
		return nil, commonerrors.NewBadRequest("cluster name is required")
	}
	if req.AutoDiscoverNodes && strings.TrimSpace(req.NodeFlavor) == "" {
		return nil, commonerrors.NewBadRequest("nodeFlavor is required when automatic node discovery is enabled")
	}
	if req.ManageAddons && !req.AllowClusterResourceMutation {
		return nil, commonerrors.NewBadRequest("manageAddons requires allowClusterResourceMutation")
	}
	if req.AutoDiscoverNodes && strings.TrimSpace(req.NodeTemplate) == "" {
		req.NodeTemplate = "existing-cluster-noop"
	}
	if req.AutoDiscoverNodes {
		if err = h.Get(ctx, client.ObjectKey{Name: strings.TrimSpace(req.NodeFlavor)}, &v1.NodeFlavor{}); err != nil {
			return nil, commonerrors.NewBadRequest(fmt.Sprintf("nodeFlavor %q is not available: %v", req.NodeFlavor, err))
		}
		if err = h.Get(ctx, client.ObjectKey{Name: strings.TrimSpace(req.NodeTemplate)}, &v1.NodeTemplate{}); err != nil {
			return nil, commonerrors.NewBadRequest(fmt.Sprintf("nodeTemplate %q is not available: %v", req.NodeTemplate, err))
		}
	}
	raw, err := h.resolveImportedKubeconfig(ctx, req.Kubeconfig, req.SecretName, requestUser)
	if err != nil {
		return nil, err
	}
	if _, _, err = inspectImportedKubeconfig(ctx, raw); err != nil {
		return nil, err
	}

	secretName := req.SecretName
	createdSecret := false
	if req.Kubeconfig != "" {
		if secretName == "" {
			secretName = fmt.Sprintf("primus-safe-cluster-%s-kubeconfig", req.Name)
		}
		secret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name: secretName, Namespace: common.PrimusSafeNamespace,
				Labels: map[string]string{
					v1.ClusterIdLabel: req.Name, importedKubeconfigManagedLabel: v1.TrueStr,
					v1.SecretTypeLabel: string(v1.SecretGeneral), v1.UserIdLabel: requestUser.Name,
				},
				Annotations: map[string]string{v1.UserNameAnnotation: v1.GetUserName(requestUser)},
			},
			Type: corev1.SecretTypeOpaque,
			Data: map[string][]byte{importedKubeconfigKey: raw},
		}
		if _, err = h.clientSet.CoreV1().Secrets(common.PrimusSafeNamespace).Create(ctx, secret, metav1.CreateOptions{}); err != nil {
			if apierrors.IsAlreadyExists(err) {
				return nil, commonerrors.NewConflict(fmt.Sprintf("kubeconfig secret %s already exists", secretName))
			}
			return nil, err
		}
		createdSecret = true
	}

	cluster := &v1.Cluster{
		ObjectMeta: metav1.ObjectMeta{
			Name: req.Name,
			Labels: map[string]string{
				v1.DisplayNameLabel: req.Name,
				v1.UserIdLabel:      requestUser.Name,
			},
		},
		Spec: v1.ClusterSpec{
			ManagementMode: v1.ClusterManagementModeImported,
			KubeconfigSecretRef: &v1.KubeconfigSecretReference{
				Name: secretName, Namespace: common.PrimusSafeNamespace, Key: importedKubeconfigKey,
			},
			ImportPolicy: &v1.ClusterImportPolicy{
				AutoDiscoverNodes:            req.AutoDiscoverNodes,
				LabelNodes:                   req.LabelNodes,
				ManageAddons:                 req.ManageAddons,
				AllowClusterResourceMutation: req.AllowClusterResourceMutation,
				NodeFlavor:                   strings.TrimSpace(req.NodeFlavor),
				NodeTemplate:                 strings.TrimSpace(req.NodeTemplate),
			},
		},
	}
	if req.Description != "" {
		v1.SetAnnotation(cluster, v1.DescriptionAnnotation, req.Description)
	}
	v1.SetAnnotation(cluster, v1.ClusterKubeconfigFingerprintAnnotation,
		importedKubeconfigFingerprint(raw))
	if req.IsProtected {
		v1.SetLabel(cluster, v1.ProtectLabel, "")
	}
	if err = h.Create(ctx, cluster); err != nil {
		if createdSecret {
			_ = h.clientSet.CoreV1().Secrets(common.PrimusSafeNamespace).Delete(ctx, secretName, metav1.DeleteOptions{})
		}
		return nil, err
	}
	return &view.CreateClusterResponse{ClusterId: cluster.Name}, nil
}

func (h *Handler) resolveImportedKubeconfig(
	ctx context.Context, raw, secretName string, requestUser *v1.User,
) ([]byte, error) {
	if raw != "" && secretName != "" {
		return nil, commonerrors.NewBadRequest("provide either kubeconfig or secretName, not both")
	}
	if raw != "" {
		if len(raw) > maxImportedKubeconfigSize {
			return nil, commonerrors.NewBadRequest("kubeconfig exceeds the 1 MiB limit")
		}
		return []byte(raw), nil
	}
	if secretName == "" {
		return nil, commonerrors.NewBadRequest("kubeconfig or secretName is required")
	}
	secret, err := h.getAndAuthorizeSecret(ctx, secretName, "", requestUser, v1.GetVerb)
	if err != nil {
		return nil, err
	}
	rawConfig := secret.Data[importedKubeconfigKey]
	if len(rawConfig) == 0 {
		return nil, commonerrors.NewBadRequest(fmt.Sprintf("secret %s does not contain key %q", secretName, importedKubeconfigKey))
	}
	if len(rawConfig) > maxImportedKubeconfigSize {
		return nil, commonerrors.NewBadRequest("kubeconfig exceeds the 1 MiB limit")
	}
	return rawConfig, nil
}

func inspectImportedKubeconfig(ctx context.Context, raw []byte) (*view.ValidateImportedClusterResponse, *rest.Config, error) {
	apiConfig, err := clientcmd.Load(raw)
	if err != nil {
		return nil, nil, commonerrors.NewBadRequest(fmt.Sprintf("invalid kubeconfig: %v", err))
	}
	if apiConfig.CurrentContext == "" {
		return nil, nil, commonerrors.NewBadRequest("kubeconfig current-context is empty")
	}
	restConfig, err := clientcmd.NewNonInteractiveClientConfig(
		*apiConfig, apiConfig.CurrentContext, &clientcmd.ConfigOverrides{}, nil).ClientConfig()
	if err != nil {
		return nil, nil, commonerrors.NewBadRequest(fmt.Sprintf("invalid kubeconfig context: %v", err))
	}
	if restConfig.Timeout == 0 {
		restConfig.Timeout = 15 * time.Second
	}
	clientSet, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		return nil, nil, err
	}
	version, err := clientSet.Discovery().ServerVersion()
	if err != nil {
		return nil, nil, commonerrors.NewBadRequest(fmt.Sprintf("unable to connect to Kubernetes API: %v", err))
	}
	nodes, err := clientSet.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, nil, commonerrors.NewBadRequest(fmt.Sprintf("unable to list Kubernetes nodes: %v", err))
	}
	response := &view.ValidateImportedClusterResponse{
		Endpoint: restConfig.Host, CurrentContext: apiConfig.CurrentContext,
		KubernetesVersion: version.GitVersion,
	}
	for i := range nodes.Items {
		node := &nodes.Items[i]
		item := view.ImportedClusterNode{Name: node.Name}
		for _, address := range node.Status.Addresses {
			if address.Type == corev1.NodeInternalIP {
				item.InternalIP = address.Address
				break
			}
		}
		for _, condition := range node.Status.Conditions {
			if condition.Type == corev1.NodeReady {
				item.Ready = condition.Status == corev1.ConditionTrue
				break
			}
		}
		item.CPU = node.Status.Allocatable.Cpu().String()
		item.Memory = node.Status.Allocatable.Memory().String()
		if q, ok := node.Status.Allocatable[corev1.ResourceName(v1.HygonHcuResourceName)]; ok {
			item.HCU = q.String()
		}
		response.Nodes = append(response.Nodes, item)
	}
	return response, restConfig, nil
}
