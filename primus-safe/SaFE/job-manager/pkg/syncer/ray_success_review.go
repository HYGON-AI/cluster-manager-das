// Copyright (C) 2026, Hygon Information Technology Co., Ltd. All rights reserved.
package syncer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	jobutils "github.com/HYGON-AI-DAS/SAFE/job-manager/pkg/utils"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var rayAnalysisSessions = schema.GroupVersionResource{Group: "analysis.primus-safe.io", Version: "v1alpha1", Resource: "traininganalysissessions"}

// Read the committed, bounded per-attempt review, not individual fault events.
// The regular Ray health sweep requeues success candidates while logs drain.
func (r *SyncerReconciler) reviewRaySuccess(ctx context.Context, sets *ClusterClientSets, m *resourceMessage, w *v1.Workload, obj *unstructured.Unstructured, status *jobutils.K8sObjectStatus) error {
	if m.gvk.Group != "ray.io" || m.gvk.Kind != "RayJob" || obj.GetAnnotations()[jobutils.RaySuccessReviewAnnotation] != "v1" ||
		obj.GetUID() != m.uid || obj.GetDeletionTimestamp() != nil || w.IsEnd() || m.dispatchCount != v1.GetWorkloadDispatchCnt(w) {
		return nil
	}
	app, _, _ := unstructured.NestedString(obj.Object, "status", "jobStatus")
	deployment, _, _ := unstructured.NestedString(obj.Object, "status", "jobDeploymentStatus")
	if app != "SUCCEEDED" || deployment != "Complete" {
		return nil
	}
	hash := sha256.Sum256([]byte(string(w.UID) + "\x00" + strconv.Itoa(m.dispatchCount) + "\x00" + string(obj.GetUID())))
	sessions := sets.ClientFactory().DynamicClient().Resource(rayAnalysisSessions).Namespace(m.namespace)
	session, err := sessions.Get(ctx, "ta-"+hex.EncodeToString(hash[:10]), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		// The Addon remains optional. Missing Session with an installed CRD is
		// pending; an unavailable source or forbidden API is never a clean review.
		_, probeErr := sessions.List(ctx, metav1.ListOptions{Limit: 1})
		if apierrors.IsNotFound(probeErr) {
			return nil
		}
		if probeErr != nil {
			return probeErr
		}
		status.Phase, status.Message = string(v1.K8sRunning), "Ray succeeded; waiting for training-analysis Session"
		return nil
	}
	if err != nil {
		return err
	}
	fault, complete := rayReviewDecision(w, obj, session, m.dispatchCount)
	if !complete {
		status.Phase, status.Message = string(v1.K8sRunning), "Ray succeeded; waiting for training-analysis log drain and current-attempt review"
		return nil
	}
	if !fault {
		return nil
	}
	status.Phase = string(v1.K8sFailed)
	status.Message = jobutils.RayAnalysisFailure + "training-analysis found a training fault in the successful Ray attempt"
	if !v1.IsWorkloadDisableFailover(w) {
		if err := jobutils.AuthorizeRayFallback(ctx, r.Client, w, obj, m.dispatchCount); err != nil {
			return err
		}
	}
	if !jobutils.RayFallbackAllowed(w) {
		status.Message += "; no available restart budget"
	}
	return nil
}

func rayReviewDecision(w *v1.Workload, obj, session *unstructured.Unstructured, dispatch int) (fault, complete bool) {
	for key, want := range map[string]string{"workloadID": w.Name, "workloadUID": string(w.UID), "dispatch": strconv.Itoa(dispatch), "pytorchJobUID": string(obj.GetUID()), "jobKind": "RayJob", "mode": "Analysis"} {
		got, _, _ := unstructured.NestedString(session.Object, "spec", key)
		if got != want {
			return false, false
		}
	}
	phase, _, _ := unstructured.NestedString(session.Object, "status", "state", "phase")
	if phase != "Sealed" {
		return false, false
	}
	pending, _, _ := unstructured.NestedFieldNoCopy(session.Object, "status", "state", "pendingTransaction")
	if pending != nil {
		return false, false
	}
	review, found, _ := unstructured.NestedMap(session.Object, "status", "state", "raySuccessReview")
	if !found {
		return false, false
	}
	appID, _, _ := unstructured.NestedString(obj.Object, "status", "jobId")
	cluster, _, _ := unstructured.NestedString(obj.Object, "status", "rayClusterName")
	failures, _, _ := unstructured.NestedInt64(obj.Object, "status", "failed")
	if appID == "" || cluster == "" || review["submissionId"] != appID || review["rayClusterName"] != cluster ||
		review["version"] != int64(1) || review["nativeRetries"] != failures || review["complete"] != true {
		return false, false
	}
	value, ok := review["hasFault"].(bool)
	return value, ok
}
