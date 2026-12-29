// Modified by Hygon Information Technology Co., Ltd., 2026.

/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package cluster

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
	commonclient "github.com/HYGON-AI-DAS/SAFE/common/pkg/k8sclient"
)

const DefaultImportedKubeconfigKey = "config"

// GetEndpoint retrieve the endpoint address of the given cluster.
// It first tries to get the endpoint from the Kubernetes Service associated with the cluster.
// If the Service is not found or has no ports, it falls back to using the endpoint from the cluster status.
// Returns an error if the cluster is nil, not ready, or no valid endpoint can be found.
func GetEndpoint(ctx context.Context, cli client.Client, cluster *v1.Cluster) (string, error) {
	if cluster == nil || !cluster.IsReady() {
		return "", fmt.Errorf("cluster is not ready")
	}
	// Imported clusters are not represented by SaFE's generated proxy Service;
	// their validated endpoint is recorded in status while credentials remain
	// in the referenced Secret.
	if cluster.IsImported() {
		if len(cluster.Status.ControlPlaneStatus.Endpoints) == 0 {
			return "", fmt.Errorf("imported cluster endpoint is empty")
		}
		return cluster.Status.ControlPlaneStatus.Endpoints[0], nil
	}
	service := &corev1.Service{}
	err := cli.Get(ctx, client.ObjectKey{Name: cluster.Name, Namespace: common.PrimusSafeNamespace}, service)
	if err == nil {
		if len(service.Spec.Ports) == 0 {
			return "", fmt.Errorf("service ports are empty")
		}
		// return fmt.Sprintf("https://%s.%s.svc", clusterName, common.PrimusSafeNamespace), nil
		return fmt.Sprintf("%s:%d", service.Spec.ClusterIP, service.Spec.Ports[0].Port), nil
	}
	if len(cluster.Status.ControlPlaneStatus.Endpoints) == 0 {
		return "", fmt.Errorf("either the Service address or the Endpoint is empty")
	}
	return cluster.Status.ControlPlaneStatus.Endpoints[0], nil
}

// GetRESTConfig returns the data-plane connection configuration for either a
// provisioned or imported cluster. Imported credentials are read from the
// referenced Secret and are never copied into Cluster status.
func GetRESTConfig(ctx context.Context, cli client.Client, cluster *v1.Cluster) (*rest.Config, error) {
	if cluster == nil {
		return nil, fmt.Errorf("cluster is nil")
	}
	// Imported mode must read and validate its Secret before the controller can
	// set phase=Ready. Provisioned mode still requires completed control-plane
	// status and certificate fields.
	if !cluster.IsImported() && !cluster.IsReady() {
		return nil, fmt.Errorf("cluster is not ready")
	}
	if cluster.IsImported() {
		ref := cluster.Spec.KubeconfigSecretRef
		if ref == nil || ref.Name == "" {
			return nil, fmt.Errorf("imported cluster %s has no kubeconfig secret reference", cluster.Name)
		}
		namespace := ref.Namespace
		if namespace == "" {
			namespace = common.PrimusSafeNamespace
		}
		if namespace != common.PrimusSafeNamespace {
			return nil, fmt.Errorf("imported kubeconfig secret must be in namespace %s", common.PrimusSafeNamespace)
		}
		key := ref.Key
		if key == "" {
			key = DefaultImportedKubeconfigKey
		}
		secret := &corev1.Secret{}
		if err := cli.Get(ctx, client.ObjectKey{Namespace: namespace, Name: ref.Name}, secret); err != nil {
			return nil, fmt.Errorf("get imported cluster kubeconfig secret %s/%s: %w", namespace, ref.Name, err)
		}
		raw := secret.Data[key]
		if len(raw) == 0 {
			return nil, fmt.Errorf("kubeconfig secret %s/%s does not contain key %q", namespace, ref.Name, key)
		}
		cfg, err := clientcmd.RESTConfigFromKubeConfig(raw)
		if err != nil {
			return nil, fmt.Errorf("parse imported cluster kubeconfig: %w", err)
		}
		cfg.QPS = common.DefaultQPS
		cfg.Burst = common.DefaultBurst
		if cfg.Timeout == 0 {
			cfg.Timeout = 30 * time.Second
		}
		return cfg, nil
	}

	endpoint, err := GetEndpoint(ctx, cli, cluster)
	if err != nil {
		return nil, err
	}
	controlPlane := cluster.Status.ControlPlaneStatus
	_, cfg, err := commonclient.NewClientSet(endpoint, controlPlane.CertData,
		controlPlane.KeyData, controlPlane.CAData, true)
	return cfg, err
}
