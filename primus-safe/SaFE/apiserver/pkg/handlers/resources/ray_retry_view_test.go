// Copyright (C) 2026 Hygon Information Technology Co., Ltd.
// See LICENSE for license information.

package resources

import (
	"context"
	"testing"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/apiserver/pkg/handlers/resources/view"
	commonworkload "github.com/HYGON-AI-DAS/SAFE/common/pkg/workload"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestRayRetryFromHistory(t *testing.T) {
	detail := &view.GetWorkloadResponse{
		WorkloadResponseItem: view.WorkloadResponseItem{DispatchCount: 2, MaxRetry: 5},
		Conditions: []metav1.Condition{
			{Message: "Running; Ray retries: total=4/5, native=3, SaFE=1, remaining=1"},
			{Message: "Pending; Ray retries: total=3/5, native=3, SaFE=0, remaining=2"},
			{Message: "Malformed; Ray retries: total=5/5, native=2, SaFE=1, remaining=0"},
		},
	}
	require.Equal(t, &view.RayRetryStatus{KubeRay: 3, SaFE: 1, Used: 4, Limit: 5, Remaining: 1}, rayRetryFromHistory(detail))
	require.Equal(t, 2, detail.DispatchCount)
	detail.Conditions = nil
	require.Nil(t, rayRetryFromHistory(detail))
	detail.DispatchCount = 0
	require.Equal(t, &view.RayRetryStatus{Limit: 5, Remaining: 5}, rayRetryFromHistory(detail))
}

func TestRayRetryStatusFromLedger(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, v1.AddToScheme(scheme))
	workload := &v1.Workload{ObjectMeta: metav1.ObjectMeta{
		Name: "test-rayjob", UID: "ledger-uid",
		Annotations: map[string]string{commonworkload.RayRetryAnnotation: `{"version":1,"limit":5,"attempts":[{"dispatch":1,"uid":"test-ray","nativeLimit":5,"nativeRetries":3}]}`},
	}}
	handler := &Handler{Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(workload).Build()}
	detail := &view.GetWorkloadResponse{
		WorkloadResponseItem: view.WorkloadResponseItem{WorkloadId: workload.Name, WorkloadUid: string(workload.UID), DispatchCount: 1, MaxRetry: 5},
	}
	require.Equal(t, &view.RayRetryStatus{KubeRay: 3, Used: 3, Limit: 5, Remaining: 2}, handler.getRayRetryStatus(context.Background(), detail))
	require.Equal(t, 1, detail.DispatchCount)
	detail.WorkloadUid = "previous-workload"
	require.Nil(t, handler.getRayRetryStatus(context.Background(), detail))
}
