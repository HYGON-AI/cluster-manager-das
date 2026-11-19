// Copyright (C) 2026, Hygon Information Technology Co., Ltd. All rights reserved.
package failover

import (
	"context"
	"fmt"
	"strings"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	commonworkload "github.com/HYGON-AI-DAS/SAFE/common/pkg/workload"
	jobutils "github.com/HYGON-AI-DAS/SAFE/job-manager/pkg/utils"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
)

// A Hang event belongs to one immutable RayJob UID. Delete that execution,
// retaining the Workload and its ledger. KubeRay and the existing retry
// finalizer own child cleanup and final counter settlement before re-dispatch.
func deleteRayHangAttempt(ctx context.Context, cli dynamic.Interface, w *v1.Workload) (bool, error) {
	if !commonworkload.IsRayJob(w) {
		return false, nil
	}
	current := commonworkload.GenerateDispatchReason(v1.GetWorkloadDispatchCnt(w))
	hang := false
	for _, c := range w.Status.Conditions {
		if c.Type == string(v1.K8sFailed) && c.Reason == current && strings.HasPrefix(c.Message, jobutils.RaySubmitterHangFailure) {
			hang = true
		}
	}
	if !hang {
		return false, nil
	}
	ledger, err := jobutils.ReadRayRetryBudget(w)
	if err != nil {
		return true, err
	}
	if ledger == nil || len(ledger.Attempts) != v1.GetWorkloadDispatchCnt(w) || ledger.Attempts[len(ledger.Attempts)-1].UID == "" {
		return true, fmt.Errorf("cannot delete Hang execution without immutable retry ledger UID")
	}
	uid := types.UID(ledger.Attempts[len(ledger.Attempts)-1].UID)
	jobs := cli.Resource(schema.GroupVersionResource{Group: "ray.io", Version: "v1", Resource: "rayjobs"}).Namespace(w.Spec.Workspace)
	obj, err := jobs.Get(ctx, w.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return true, nil
	}
	if err != nil {
		return true, err
	}
	if obj.GetUID() != uid {
		return true, nil
	}
	policy := metav1.DeletePropagationForeground
	err = jobs.Delete(ctx, w.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}, PropagationPolicy: &policy})
	if apierrors.IsNotFound(err) {
		err = nil
	}
	return true, err
}
