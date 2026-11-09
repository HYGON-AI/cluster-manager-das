/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */
package syncer

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	jobutils "github.com/HYGON-AI-DAS/SAFE/job-manager/pkg/utils"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
)

// Keep the old UID readable until KubeRay has removed its own finalizers and
// children. Its last native counter is then durable before the object vanishes.
// This closes the race between a stalled observation and native retry progress.
func (r *SyncerReconciler) settleDeletingRayJob(ctx context.Context, sets *ClusterClientSets, m *resourceMessage, w *v1.Workload) (bool, error) {
	if m.gvk.Group != "ray.io" || m.gvk.Kind != "RayJob" {
		return false, nil
	}
	if w != nil && w.Annotations[jobutils.RayRetryAnnotation] == "" {
		return false, nil
	}
	jobs := sets.ClientFactory().DynamicClient().Resource(schema.GroupVersionResource{Group: "ray.io", Version: "v1", Resource: "rayjobs"}).Namespace(m.namespace)
	obj, err := jobs.Get(ctx, m.name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	if obj.GetUID() != m.uid || obj.GetDeletionTimestamp() == nil || !slices.Contains(obj.GetFinalizers(), jobutils.RayRetryFinalizer) {
		return false, nil
	}
	if w != nil {
		if err = jobutils.ObserveRayRetryBudget(ctx, r.Client, w, obj, m.dispatchCount); err != nil {
			return true, err
		}
	}
	for _, f := range obj.GetFinalizers() {
		if f != jobutils.RayRetryFinalizer && f != "foregroundDeletion" {
			return true, nil
		}
	}
	clusters, err := sets.ClientFactory().DynamicClient().Resource(schema.GroupVersionResource{Group: "ray.io", Version: "v1", Resource: "rayclusters"}).Namespace(m.namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return true, err
	}
	for i := range clusters.Items {
		if ownedByRayUID(&clusters.Items[i], obj.GetUID()) {
			return true, nil
		}
	}
	submitters, err := sets.ClientFactory().ClientSet().BatchV1().Jobs(m.namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return true, err
	}
	for i := range submitters.Items {
		if ownedByRayUID(&submitters.Items[i], obj.GetUID()) {
			return true, nil
		}
	}
	pods, err := sets.ClientFactory().ClientSet().CoreV1().Pods(m.namespace).List(ctx, metav1.ListOptions{LabelSelector: v1.WorkloadIdLabel + "=" + m.workloadId + "," + v1.WorkloadDispatchCntLabel + "=" + fmt.Sprint(m.dispatchCount)})
	if err != nil {
		return true, err
	}
	for _, p := range pods.Items {
		if p.Status.Phase != corev1.PodSucceeded && p.Status.Phase != corev1.PodFailed {
			return true, nil
		}
	}
	if w != nil {
		s, err := jobutils.ReadRayRetryBudget(w)
		if err != nil {
			return true, err
		}
		if s != nil && m.dispatchCount == len(s.Attempts) {
			a := &s.Attempts[len(s.Attempts)-1]
			if a.UID != string(obj.GetUID()) {
				return true, fmt.Errorf("cannot settle foreign RayJob UID")
			}
			a.Closed = true
			if err = jobutils.StoreRayRetryBudget(ctx, r.Client, w, s); err != nil {
				return true, err
			}
			if a.Fallback && s.Remaining() == 0 && !w.IsEnd() {
				if err = jobutils.SetWorkloadFailed(ctx, r.Client, w, "Ray retry budget exhausted while settling old native recovery; "+jobutils.RayRetrySummary(w)); err != nil {
					return true, err
				}
			}
		}
	}
	finalizers := slices.DeleteFunc(slices.Clone(obj.GetFinalizers()), func(f string) bool { return f == jobutils.RayRetryFinalizer })
	patch, _ := json.Marshal(map[string]any{"metadata": map[string]any{"resourceVersion": obj.GetResourceVersion(), "finalizers": finalizers}})
	_, err = jobs.Patch(ctx, obj.GetName(), types.MergePatchType, patch, metav1.PatchOptions{})
	return true, err
}
func ownedByRayUID(obj metav1.Object, uid types.UID) bool {
	for _, ref := range obj.GetOwnerReferences() {
		if ref.UID == uid {
			return true
		}
	}
	return false
}
