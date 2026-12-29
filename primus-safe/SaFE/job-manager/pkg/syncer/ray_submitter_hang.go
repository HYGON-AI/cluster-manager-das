// Copyright (C) 2026, Hygon Information Technology Co., Ltd. All rights reserved.
package syncer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	jobutils "github.com/HYGON-AI-DAS/SAFE/job-manager/pkg/utils"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
)

type raySubmitterHang struct {
	Version          int       `json:"version"`
	PodUID           string    `json:"podUid"`
	PodName          string    `json:"podName"`
	ContainerName    string    `json:"containerName"`
	ContainerID      string    `json:"containerId"`
	BatchJobUID      string    `json:"batchJobUid"`
	SubmissionID     string    `json:"submissionId"`
	RayClusterName   string    `json:"rayClusterName"`
	NativeRetries    int64     `json:"nativeRetries"`
	ThresholdSeconds int64     `json:"thresholdSeconds"`
	Since            time.Time `json:"since"`
	LastLogAt        time.Time `json:"lastLogAt"`
	CheckedAt        time.Time `json:"checkedAt"`
	EventEpoch       int64     `json:"eventEpoch"`
}

// Session's root epoch is the visibility commit for both this bounded decision
// and its corresponding Hang Event. Never act on a merely staged observation.
func raySubmitterHangDecision(w *v1.Workload, obj, session *unstructured.Unstructured, dispatch int, now time.Time) *raySubmitterHang {
	if session.GetDeletionTimestamp() != nil {
		return nil
	}
	for key, want := range map[string]string{"workloadID": w.Name, "workloadUID": string(w.UID), "dispatch": strconv.Itoa(dispatch), "pytorchJobUID": string(obj.GetUID()), "jobKind": "RayJob", "mode": "Analysis"} {
		got, _, _ := unstructured.NestedString(session.Object, "spec", key)
		if got != want {
			return nil
		}
	}
	phase, _, _ := unstructured.NestedString(session.Object, "status", "state", "phase")
	pending, _, _ := unstructured.NestedFieldNoCopy(session.Object, "status", "state", "pendingTransaction")
	if phase != "Running" || pending != nil {
		return nil
	}
	value, found, _ := unstructured.NestedMap(session.Object, "status", "state", "raySubmitterHang")
	if !found {
		return nil
	}
	raw, err := json.Marshal(value)
	var h raySubmitterHang
	if err != nil || json.Unmarshal(raw, &h) != nil {
		return nil
	}
	epoch, _, _ := unstructured.NestedInt64(session.Object, "status", "state", "committedEpoch")
	current, _, _ := unstructured.NestedString(session.Object, "status", "state", "currentSubmitterAttemptUid")
	if h.Version != 1 || h.ThresholdSeconds != 1200 || h.EventEpoch <= 0 || h.EventEpoch > epoch ||
		h.PodUID == "" || h.PodUID != current || h.PodName == "" || h.ContainerName == "" || h.ContainerID == "" || h.BatchJobUID == "" ||
		h.Since.IsZero() || h.CheckedAt.IsZero() || h.CheckedAt.After(now.Add(5*time.Second)) || now.Sub(h.CheckedAt) > time.Minute {
		return nil
	}
	app, _, _ := unstructured.NestedString(obj.Object, "status", "jobStatus")
	deployment, _, _ := unstructured.NestedString(obj.Object, "status", "jobDeploymentStatus")
	submission, _, _ := unstructured.NestedString(obj.Object, "status", "jobId")
	cluster, _, _ := unstructured.NestedString(obj.Object, "status", "rayClusterName")
	failures, _, _ := unstructured.NestedInt64(obj.Object, "status", "failed")
	if app != "RUNNING" || deployment != "Running" || submission == "" || cluster == "" ||
		h.SubmissionID != submission || h.RayClusterName != cluster || h.NativeRetries != failures {
		return nil
	}
	base := h.Since
	if h.LastLogAt.After(base) {
		base = h.LastLogAt
	}
	if now.Sub(base) < 20*time.Minute {
		return nil
	}
	return &h
}

func rayContainerEpoch(id string) string {
	if i := strings.Index(id, "://"); i >= 0 {
		return id[i+3:]
	}
	return id
}

func hangSubmitterMatches(w *v1.Workload, h *raySubmitterHang, pod *corev1.Pod, dispatch int) bool {
	if string(pod.UID) != h.PodUID || pod.DeletionTimestamp != nil || pod.Status.Phase != corev1.PodRunning ||
		pod.Labels[v1.WorkloadIdLabel] != w.Name || pod.Labels["primus-safe.workload.uid"] != string(w.UID) ||
		pod.Labels[v1.WorkloadDispatchCntLabel] != strconv.Itoa(dispatch) || pod.Annotations["primus-safe.main.container"] != h.ContainerName {
		return false
	}
	owned := false
	for _, ref := range pod.OwnerReferences {
		if ref.APIVersion == "batch/v1" && ref.Kind == "Job" && string(ref.UID) == h.BatchJobUID && ref.Controller != nil && *ref.Controller {
			owned = true
		}
	}
	if !owned {
		return false
	}
	for _, s := range pod.Status.ContainerStatuses {
		if s.Name == h.ContainerName && s.Ready && s.State.Running != nil && rayContainerEpoch(s.ContainerID) == h.ContainerID {
			return true
		}
	}
	return false
}

func (r *SyncerReconciler) reviewRaySubmitterHang(ctx context.Context, sets *ClusterClientSets, m *resourceMessage, w *v1.Workload, obj *unstructured.Unstructured, status *jobutils.K8sObjectStatus) error {
	if m.gvk.Group != "ray.io" || m.gvk.Kind != "RayJob" || w.IsEnd() || w.GetDeletionTimestamp() != nil ||
		obj.GetUID() != m.uid || obj.GetDeletionTimestamp() != nil || m.dispatchCount != v1.GetWorkloadDispatchCnt(w) ||
		w.Annotations["analysis.primus-safe.io/cleanup-generation"] != "" {
		return nil
	}
	app, _, _ := unstructured.NestedString(obj.Object, "status", "jobStatus")
	deployment, _, _ := unstructured.NestedString(obj.Object, "status", "jobDeploymentStatus")
	mode, _, _ := unstructured.NestedString(obj.Object, "spec", "submissionMode")
	if app != "RUNNING" || deployment != "Running" || (mode != "" && mode != "K8sJobMode") {
		return nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	hash := sha256.Sum256([]byte(string(w.UID) + "\x00" + strconv.Itoa(m.dispatchCount) + "\x00" + string(obj.GetUID())))
	sessionName := "ta-" + hex.EncodeToString(hash[:10])
	sessions := sets.ClientFactory().DynamicClient().Resource(rayAnalysisSessions).Namespace(m.namespace)
	session, err := sessions.Get(probeCtx, sessionName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	h := raySubmitterHangDecision(w, obj, session, m.dispatchCount, now)
	if h == nil {
		return nil
	}
	core := sets.ClientFactory().ClientSet()
	pod, err := core.CoreV1().Pods(m.namespace).Get(probeCtx, h.PodName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !hangSubmitterMatches(w, h, pod, m.dispatchCount) {
		return nil
	}
	var batchName string
	for _, ref := range pod.OwnerReferences {
		if string(ref.UID) == h.BatchJobUID && ref.Kind == "Job" {
			batchName = ref.Name
		}
	}
	batch, err := core.BatchV1().Jobs(m.namespace).Get(probeCtx, batchName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if batch.UID != types.UID(h.BatchJobUID) || batch.DeletionTimestamp != nil || !ownedByRayUID(batch, obj.GetUID()) {
		return nil
	}
	// A healthy OpenSearch query cannot prove this individual log forwarder is
	// healthy. Confirm silence against the current container's live Kubernetes log.
	since := metav1.NewTime(now.Add(-20 * time.Minute))
	tail, limit := int64(1), int64(16*1024)
	logs, err := core.CoreV1().Pods(m.namespace).GetLogs(h.PodName, &corev1.PodLogOptions{Container: h.ContainerName, SinceTime: &since, TailLines: &tail, LimitBytes: &limit}).DoRaw(probeCtx)
	if err != nil {
		return err
	}
	if len(logs) != 0 {
		return nil
	}
	// Both a newer analyzer observation and a new native application supersede
	// the event. Recheck after the live-log probe before authorizing recovery.
	latest, err := sessions.Get(probeCtx, sessionName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	newDecision := raySubmitterHangDecision(w, obj, latest, m.dispatchCount, time.Now().UTC())
	if newDecision == nil || newDecision.PodUID != h.PodUID || newDecision.ContainerID != h.ContainerID ||
		newDecision.EventEpoch != h.EventEpoch || !newDecision.LastLogAt.Equal(h.LastLogAt) || !newDecision.Since.Equal(h.Since) {
		return nil
	}
	jobs := sets.ClientFactory().DynamicClient().Resource(schema.GroupVersionResource{Group: "ray.io", Version: "v1", Resource: "rayjobs"}).Namespace(m.namespace)
	fresh, err := jobs.Get(probeCtx, obj.GetName(), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if fresh.GetUID() != obj.GetUID() || fresh.GetDeletionTimestamp() != nil || raySubmitterHangDecision(w, fresh, latest, m.dispatchCount, time.Now().UTC()) == nil {
		return nil
	}
	if !v1.IsWorkloadDisableFailover(w) {
		if err := jobutils.AuthorizeRayFallback(ctx, r.Client, w, fresh, m.dispatchCount); err != nil {
			return err
		}
	}
	status.Phase = string(v1.K8sFailed)
	status.Message = fmt.Sprintf("%ssubmitter %s (uid %s) produced no new stdout/stderr for 1200 seconds; committed event epoch %d", jobutils.RaySubmitterHangFailure, h.PodName, h.PodUID, h.EventEpoch)
	if !jobutils.RayFallbackAllowed(w) {
		status.Message += "; no available restart budget or recovery disabled"
	}
	return nil
}
