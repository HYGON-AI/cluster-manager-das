/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package syncer

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/klog/v2"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	commonworkload "github.com/HYGON-AI-DAS/SAFE/common/pkg/workload"
	jobutils "github.com/HYGON-AI-DAS/SAFE/job-manager/pkg/utils"
)

const rayDriverLost = jobutils.RayRecoveryStalled
const rayHealthInterval = 15 * time.Second

// KubeRay owns native retries. This longer watchdog only handles a stalled
// native recovery; every native attempt/state/head change restarts its timer.
const rayMissingGrace = 5 * time.Minute

// Persist failure before releasing resources when SaFE's retry budget is spent.
// UID preconditions prevent a delayed event from deleting the next dispatch.
func cleanupLostRayJob(ctx context.Context, sets *ClusterClientSets, message *resourceMessage, workload *v1.Workload) error {
	if message.gvk.Group != "ray.io" || message.gvk.Kind != "RayJob" || workload.Status.Phase != v1.WorkloadFailed ||
		message.uid == "" || message.dispatchCount != v1.GetWorkloadDispatchCnt(workload) {
		return nil
	}
	for _, condition := range workload.Status.Conditions {
		if condition.Type != string(v1.K8sFailed) || (!strings.HasPrefix(condition.Message, rayDriverLost) && !strings.HasPrefix(condition.Message, jobutils.RaySubmitterHangFailure)) {
			continue
		}
		// The caller only handles the current dispatch; verify the condition below.
		if condition.Reason != commonworkload.GenerateDispatchReason(message.dispatchCount) {
			continue
		}
		policy := metav1.DeletePropagationForeground
		err := sets.ClientFactory().DynamicClient().Resource(schema.GroupVersionResource{Group: "ray.io", Version: "v1", Resource: "rayjobs"}).Namespace(message.namespace).Delete(ctx, message.name, metav1.DeleteOptions{
			Preconditions: &metav1.Preconditions{UID: &message.uid}, PropagationPolicy: &policy,
		})
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	return nil
}

type rayMissingObservation struct {
	identity string
	since    time.Time
	seen     time.Time
}

type rayJobHealthTracker struct{ observations sync.Map }

// Only successful, consecutive absence observations for the same head and
// submission count. A dashboard outage is not evidence that a driver was lost.
func (t *rayJobHealthTracker) missing(key, identity string, absent bool, now time.Time) bool {
	if !absent {
		t.observations.Delete(key)
		return false
	}
	value, ok := t.observations.Load(key)
	previous, valid := value.(rayMissingObservation)
	if !ok || !valid || previous.identity != identity || now.Sub(previous.seen) > 2*rayHealthInterval {
		previous = rayMissingObservation{identity: identity, since: now}
	}
	previous.seen = now
	t.observations.Store(key, previous)
	return now.Sub(previous.since) >= rayMissingGrace
}

func rayJobAbsent(data []byte, jobID string) (bool, error) {
	var jobs []struct {
		SubmissionID string `json:"submission_id"`
		JobID        string `json:"job_id"`
	}
	if err := json.Unmarshal(data, &jobs); err != nil {
		return false, err
	}
	if jobs == nil || jobID == "" {
		return false, fmt.Errorf("invalid Ray job list or empty submission ID")
	}
	for _, job := range jobs {
		if job.SubmissionID == jobID || job.JobID == jobID {
			return false, nil
		}
	}
	return true, nil
}

func (r *SyncerReconciler) checkRayJobHealth(ctx context.Context, sets *ClusterClientSets,
	message *resourceMessage, workload *v1.Workload, obj *unstructured.Unstructured, status *jobutils.K8sObjectStatus) {
	if message.gvk.Group != "ray.io" || message.gvk.Kind != "RayJob" {
		return
	}
	key := message.cluster + "/" + message.namespace + "/" + string(obj.GetUID())
	reset := func() { r.rayHealth.observations.Delete(key) }
	if obj.GetUID() != message.uid || obj.GetDeletionTimestamp() != nil || workload.IsEnd() || message.dispatchCount != v1.GetWorkloadDispatchCnt(workload) {
		reset()
		return
	}
	jobStatus, _, _ := unstructured.NestedString(obj.Object, "status", "jobStatus")
	deployment, _, _ := unstructured.NestedString(obj.Object, "status", "jobDeploymentStatus")
	jobID, _, _ := unstructured.NestedString(obj.Object, "status", "jobId")
	cluster, _, _ := unstructured.NestedString(obj.Object, "status", "rayClusterName")
	nativeFailed, _, _ := unstructured.NestedInt64(obj.Object, "status", "failed")
	nativeLimit, _, _ := unstructured.NestedInt64(obj.Object, "spec", "backoffLimit")
	// FAILED can accompany Retrying. It is an internal attempt failure, not
	// exhaustion of the RayJob's budget. Only a stalled recovery may fall back.
	if deployment == "Retrying" || (jobStatus == "FAILED" && deployment != "Failed") {
		status.Phase = string(v1.K8sPending)
		status.Message = fmt.Sprintf("KubeRay native recovery in progress: failed=%d, backoffLimit=%d; SaFE dispatch=%d unchanged", nativeFailed, nativeLimit, message.dispatchCount)
		identity := fmt.Sprintf("native-recovery/%d/%d/%s/%s/%s", message.dispatchCount, nativeFailed, deployment, jobID, cluster)
		if r.rayHealth.missing(key, identity, true, time.Now()) {
			status.Phase = string(v1.K8sFailed)
			status.Message = fmt.Sprintf("%snative recovery state %s has made no progress for %s, failed=%d/backoffLimit=%d, SaFE dispatch=%d", rayDriverLost, deployment, rayMissingGrace, nativeFailed, nativeLimit, message.dispatchCount)
		}
		return
	}
	if jobStatus != "RUNNING" || deployment != "Running" || jobID == "" || cluster == "" {
		reset()
		return
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	pods, err := sets.ClientFactory().ClientSet().CoreV1().Pods(message.namespace).List(probeCtx, metav1.ListOptions{
		LabelSelector: "ray.io/node-type=head,ray.io/cluster=" + cluster,
	})
	if err != nil {
		reset()
		return
	}
	var head *corev1.Pod
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.DeletionTimestamp != nil || pod.Status.Phase != corev1.PodRunning ||
			v1.GetWorkloadId(pod) != workload.Name || pod.Labels[v1.WorkloadDispatchCntLabel] != obj.GetLabels()[v1.WorkloadDispatchCntLabel] {
			continue
		}
		for _, condition := range pod.Status.Conditions {
			if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue {
				if head != nil {
					reset()
					return
				}
				head = pod
			}
		}
	}
	if head == nil {
		reset()
		return
	}
	// Use the data-plane Kubernetes connection, never an untrusted dashboard URL.
	// RequestURI preserves the trailing slash required by Ray's jobs-list API.
	path := fmt.Sprintf("/api/v1/namespaces/%s/pods/%s:8265/proxy/api/jobs/", message.namespace, head.Name)
	data, err := sets.ClientFactory().ClientSet().CoreV1().RESTClient().Get().RequestURI(path).DoRaw(probeCtx)
	if err != nil {
		reset()
		return
	}
	if len(data) > 1024*1024 {
		reset()
		return
	}
	absent, err := rayJobAbsent(data, jobID)
	if err != nil {
		reset()
		return
	}
	identity := fmt.Sprintf("%d/%d/%s/%s", message.dispatchCount, nativeFailed, jobID, head.UID)
	if r.rayHealth.missing(key, identity, absent, time.Now()) {
		status.Phase = string(v1.K8sFailed)
		status.Message = fmt.Sprintf("%sno native recovery progress for %s: submission %s absent from ready head %s (uid %s), native failed=%d/backoffLimit=%d, SaFE dispatch=%d", rayDriverLost, rayMissingGrace, jobID, head.Name, head.UID, nativeFailed, nativeLimit, message.dispatchCount)
	}
}

// RayJob status can stop changing while KubeRay repeatedly fails GetJobInfo.
// Requeue independently of CR updates, through the same serialized event queue.
type rayJobHealthMonitor struct{ r *SyncerReconciler }

func (*rayJobHealthMonitor) NeedLeaderElection() bool { return true }
func (m *rayJobHealthMonitor) Start(ctx context.Context) error {
	ticker := time.NewTicker(rayHealthInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case now := <-ticker.C:
			_, values := m.r.clusterClientSets.GetAll()
			for _, value := range values {
				sets, ok := value.(*ClusterClientSets)
				if !ok {
					continue
				}
				informer, err := sets.GetResourceInformer(ctx, schema.GroupVersionKind{Group: "ray.io", Version: "v1", Kind: "RayJob"})
				if err != nil {
					continue
				}
				for _, item := range informer.Informer().GetStore().List() {
					obj, ok := item.(*unstructured.Unstructured)
					if !ok || v1.GetWorkloadId(obj) == "" {
						continue
					}
					sets.handleResource(ctx, obj, obj, ResourceUpdate)
				}
			}
			m.r.rayHealth.observations.Range(func(key, value any) bool {
				if observation, ok := value.(rayMissingObservation); !ok || now.Sub(observation.seen) > 5*time.Minute {
					m.r.rayHealth.observations.Delete(key)
				}
				return true
			})
			klog.V(5).Info("completed RayJob driver health sweep")
		}
	}
}
