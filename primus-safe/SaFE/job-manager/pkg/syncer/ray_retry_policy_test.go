/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */
package syncer

import (
	"encoding/json"
	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	jobutils "github.com/HYGON-AI-DAS/SAFE/job-manager/pkg/utils"
	"testing"
)

func TestRayNativeTerminalNeverGetsOuterBudget(t *testing.T) {
	w := jobutils.TestRayWorkloadData.DeepCopy()
	w.Spec.MaxRetry = 3
	for _, phase := range []v1.WorkloadConditionType{v1.K8sFailed, v1.K8sDeleted} {
		if !shouldTerminateWorkload(w, &jobutils.K8sObjectStatus{Phase: string(phase)}, 1) {
			t.Fatal("native failure got independent outer budget")
		}
	}
	s := &jobutils.RayRetryBudget{Version: 1, Limit: 3, Attempts: []jobutils.RayRetryAttempt{{Dispatch: 1, UID: "uid", NativeLimit: 3, NativeRetries: 1, Fallback: true}}}
	b, _ := json.Marshal(s)
	w.Annotations = map[string]string{jobutils.RayRetryAnnotation: string(b)}
	w.Labels = map[string]string{v1.WorkloadDispatchCntLabel: "1"}
	status := &jobutils.K8sObjectStatus{Phase: string(v1.K8sFailed), Message: jobutils.RayRecoveryStalled + "test"}
	if shouldTerminateWorkload(w, status, 1) {
		t.Fatal("remaining credit could not fall back")
	}
	s.Attempts[0].NativeRetries = 3
	b, _ = json.Marshal(s)
	w.Annotations[jobutils.RayRetryAnnotation] = string(b)
	if !shouldTerminateWorkload(w, status, 1) {
		t.Fatal("exhausted total allowed fallback")
	}
}
