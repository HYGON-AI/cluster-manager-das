// Copyright (C) 2026 Hygon Information Technology Co., Ltd.
// See LICENSE for license information.

package resources

import (
	"context"
	"fmt"
	"strings"

	"github.com/HYGON-AI-DAS/SAFE/apiserver/pkg/handlers/resources/view"
	commonworkload "github.com/HYGON-AI-DAS/SAFE/common/pkg/workload"
)

func (h *Handler) getRayRetryStatus(ctx context.Context, detail *view.GetWorkloadResponse) *view.RayRetryStatus {
	// Use the persisted retry ledger while the admin Workload is available.
	if detail.WorkloadUid != "" {
		if workload, err := h.getAdminWorkload(ctx, detail.WorkloadId); err == nil && string(workload.UID) == detail.WorkloadUid {
			if ledger, err := commonworkload.ReadRayRetryBudget(workload); err == nil && ledger != nil {
				native, safe := ledger.Used()
				return &view.RayRetryStatus{KubeRay: native, SaFE: safe, Used: native + safe, Limit: ledger.Limit, Remaining: ledger.Remaining()}
			}
		}
	}
	return rayRetryFromHistory(detail)
}

func rayRetryFromHistory(detail *view.GetWorkloadResponse) *view.RayRetryStatus {
	// The DB retains the emitted summaries when a completed Workload is removed.
	var latest *view.RayRetryStatus
	for _, condition := range detail.Conditions {
		_, summary, ok := strings.Cut(condition.Message, "; Ray retries: ")
		if !ok {
			continue
		}
		status := &view.RayRetryStatus{}
		n, err := fmt.Sscanf(summary, "total=%d/%d, native=%d, SaFE=%d, remaining=%d", &status.Used, &status.Limit, &status.KubeRay, &status.SaFE, &status.Remaining)
		if err != nil || n != 5 || status.Limit != detail.MaxRetry || status.KubeRay < 0 || status.SaFE < 0 ||
			status.KubeRay > status.Limit || status.SaFE > status.Limit-status.KubeRay ||
			status.Used != status.KubeRay+status.SaFE || status.Remaining != status.Limit-status.Used {
			continue
		}
		if latest == nil || status.Used > latest.Used {
			latest = status
		}
	}
	if latest == nil && detail.DispatchCount == 0 && detail.MaxRetry >= 0 {
		return &view.RayRetryStatus{Limit: detail.MaxRetry, Remaining: detail.MaxRetry}
	}
	return latest
}
