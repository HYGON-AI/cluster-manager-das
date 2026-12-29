/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package resource

import (
	"context"
	"crypto/sha256"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/discovery"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	commoncluster "github.com/HYGON-AI-DAS/SAFE/common/pkg/cluster"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
	commonclient "github.com/HYGON-AI-DAS/SAFE/common/pkg/k8sclient"
)

const importedKubeconfigManagedLabel = "primus-safe.cluster.kubeconfig.managed"

func kubeconfigFingerprint(raw []byte) string {
	sum := sha256.Sum256(raw)
	return fmt.Sprintf("%x", sum[:])
}

func (r *ClusterReconciler) cleanupImportedKubeconfigSecret(ctx context.Context, cluster *v1.Cluster) error {
	ref := cluster.Spec.KubeconfigSecretRef
	if ref == nil || ref.Name == "" {
		return nil
	}
	namespace := ref.Namespace
	if namespace == "" {
		namespace = common.PrimusSafeNamespace
	}
	if namespace != common.PrimusSafeNamespace {
		return nil
	}
	secret := &corev1.Secret{}
	key := client.ObjectKey{Namespace: namespace, Name: ref.Name}
	if err := r.Get(ctx, key, secret); err != nil {
		return client.IgnoreNotFound(err)
	}
	if secret.Labels[importedKubeconfigManagedLabel] != v1.TrueStr ||
		secret.Labels[v1.ClusterIdLabel] != cluster.Name {
		return nil
	}
	return client.IgnoreNotFound(r.Delete(ctx, secret))
}

// guaranteeImportedClusterControlPlane verifies connectivity only. It never
// invokes Kubespray, changes etcd/CNI, or resets the target Kubernetes cluster.
func (r *ClusterReconciler) guaranteeImportedClusterControlPlane(ctx context.Context, cluster *v1.Cluster) error {
	if !cluster.DeletionTimestamp.IsZero() {
		if cluster.Status.ControlPlaneStatus.Phase == v1.DeletedPhase {
			return nil
		}
		before := cluster.DeepCopy()
		cluster.Status.ControlPlaneStatus.Phase = v1.DeletedPhase
		return r.Status().Patch(ctx, cluster, client.MergeFrom(before))
	}

	cfg, err := commoncluster.GetRESTConfig(ctx, r.Client, cluster)
	if err != nil {
		return err
	}
	discoveryClient, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return err
	}
	if _, err = discoveryClient.ServerVersion(); err != nil {
		return fmt.Errorf("connect to imported cluster %s: %w", cluster.Name, err)
	}
	secret := &corev1.Secret{}
	ref := cluster.Spec.KubeconfigSecretRef
	namespace := ref.Namespace
	if namespace == "" {
		namespace = common.PrimusSafeNamespace
	}
	key := ref.Key
	if key == "" {
		key = commoncluster.DefaultImportedKubeconfigKey
	}
	if err = r.Get(ctx, client.ObjectKey{Namespace: namespace, Name: ref.Name}, secret); err != nil {
		return err
	}
	fingerprint := kubeconfigFingerprint(secret.Data[key])
	storedFingerprint := v1.GetAnnotation(cluster, v1.ClusterKubeconfigFingerprintAnnotation)

	statusReady := cluster.Status.ControlPlaneStatus.Phase == v1.ReadyPhase &&
		len(cluster.Status.ControlPlaneStatus.Endpoints) == 1 &&
		cluster.Status.ControlPlaneStatus.Endpoints[0] == cfg.Host
	if statusReady && storedFingerprint == fingerprint {
		if existing, ok := r.clientManager.Get(cluster.Name); ok {
			if clients, valid := existing.(*commonclient.ClientFactory); valid && clients.RestConfig() != nil &&
				clients.RestConfig().Host == cfg.Host {
				return nil
			}
		}
	}
	factoryRecreated := false
	if existing, ok := r.clientManager.Get(cluster.Name); ok {
		if clients, valid := existing.(*commonclient.ClientFactory); valid && clients.RestConfig() != nil &&
			(clients.RestConfig().Host != cfg.Host || storedFingerprint != fingerprint) {
			_ = r.clientManager.Delete(cluster.Name)
			factoryRecreated = true
		}
	}
	if storedFingerprint != fingerprint {
		before := cluster.DeepCopy()
		v1.SetAnnotation(cluster, v1.ClusterKubeconfigFingerprintAnnotation, fingerprint)
		if err = r.Patch(ctx, cluster, client.MergeFrom(before)); err != nil {
			return err
		}
		if err = r.Get(ctx, client.ObjectKey{Name: cluster.Name}, cluster); err != nil {
			return err
		}
	}
	if !statusReady {
		before := cluster.DeepCopy()
		cluster.Status.ControlPlaneStatus.Phase = v1.ReadyPhase
		cluster.Status.ControlPlaneStatus.Endpoints = []string{cfg.Host}
		// Imported credentials stay in the referenced Secret.
		cluster.Status.ControlPlaneStatus.CertData = ""
		cluster.Status.ControlPlaneStatus.KeyData = ""
		cluster.Status.ControlPlaneStatus.CAData = ""
		if err = r.Status().Patch(ctx, cluster, client.MergeFrom(before)); err != nil {
			return err
		}
	}
	if !r.clientManager.Has(cluster.Name) {
		factory, createErr := commonclient.NewClientFactoryFromConfig(
			ctx, cluster.Name, cfg, commonclient.EnableInformer)
		if createErr != nil {
			return createErr
		}
		r.clientManager.AddOrReplace(cluster.Name, factory)
		factoryRecreated = false
	}
	if factoryRecreated {
		factory, err := commonclient.NewClientFactoryFromConfig(ctx, cluster.Name, cfg, commonclient.EnableInformer)
		if err != nil {
			return err
		}
		r.clientManager.AddOrReplace(cluster.Name, factory)
	}
	klog.Infof("imported cluster %s connection is ready, endpoint: %s", cluster.Name, cfg.Host)
	return nil
}
