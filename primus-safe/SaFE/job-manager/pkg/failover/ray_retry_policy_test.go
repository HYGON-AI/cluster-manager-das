/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */
package failover

import (
	"encoding/json"
	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	commonworkload "github.com/HYGON-AI-DAS/SAFE/common/pkg/workload"
	jobutils "github.com/HYGON-AI-DAS/SAFE/job-manager/pkg/utils"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"testing"
)

func TestRayFailoverOnlyForAuthorizedStall(t *testing.T) {
	w := jobutils.TestRayWorkloadData.DeepCopy()
	w.Spec.MaxRetry = 3
	w.Labels[v1.WorkloadDispatchCntLabel] = "1"
	v1.SetAnnotation(w, v1.WorkloadDispatchedAnnotation, "now")
	if !isDisableFailover(w) {
		t.Fatal("plain native failure allowed outer retry")
	}
	s := &jobutils.RayRetryBudget{Version: 1, Limit: 3, Attempts: []jobutils.RayRetryAttempt{{Dispatch: 1, UID: "uid", NativeLimit: 3, NativeRetries: 1, Fallback: true}}}
	b, _ := json.Marshal(s)
	w.Annotations[jobutils.RayRetryAnnotation] = string(b)
	w.Status.Conditions = []metav1.Condition{{Type: string(v1.K8sFailed), Reason: commonworkload.GenerateDispatchReason(1), Message: jobutils.RayRecoveryStalled + "test"}}
	if isDisableFailover(w) {
		t.Fatal("authorized stalled recovery could not fall back")
	}
	w.Status.Conditions[0].Message = "native budget exhausted"
	if !isDisableFailover(w) {
		t.Fatal("ordinary failure borrowed stall authorization")
	}
}
