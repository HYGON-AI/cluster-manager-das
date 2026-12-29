// Modified by Hygon Information Technology Co., Ltd., 2026.

/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package scheduler

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
	commonworkload "github.com/HYGON-AI-DAS/SAFE/common/pkg/workload"
)

const (
	CronjobReason         = "In queue - waiting for scheduled start time"
	DependencyReason      = "In queue - dependent workloads not yet complete"
	SourceWorkloadReason  = "In queue - source workload still running"
	TensorBoardGateReason = "In queue - preparing TensorBoard session"
	InsufficientReason    = "In queue - insufficient resources"
)

// formatResourceName formats resource names for display purposes.
func formatResourceName(key string) string {
	if key == common.HygonHcu {
		return "hcu"
	}
	if key == common.NvidiaGpu || key == common.LegacyGpu {
		return "gpu"
	}
	return key
}

// normalizeAcceleratorResources makes the Hygon HCU key canonical for scheduler
// arithmetic while retaining legacy plugin resource as a legacy input alias.
func normalizeAcceleratorResources(resources corev1.ResourceList) corev1.ResourceList {
	if resources == nil {
		return nil
	}
	result := resources.DeepCopy()
	if hcu, ok := result[corev1.ResourceName(common.HygonHcu)]; ok {
		result[corev1.ResourceName(common.HygonHcu)] = hcu.DeepCopy()
		delete(result, common.LegacyGpu)
		return result
	}
	if gpu, ok := result[common.LegacyGpu]; ok {
		result[corev1.ResourceName(common.HygonHcu)] = gpu.DeepCopy()
		delete(result, common.LegacyGpu)
	}
	return result
}

func getSchedulingResourceList(workload *v1.Workload) (corev1.ResourceList, error) {
	resources, err := commonworkload.GetTotalResourceList(workload)
	if err != nil {
		return nil, err
	}
	return normalizeAcceleratorResources(resources), nil
}

// acceleratorQuantity resolves the two legacy/Hygon resource aliases with the
// preferred Hygon key taking precedence. Other accelerator names are unchanged.
func acceleratorQuantity(resources corev1.ResourceList, gpuName string) (resource.Quantity, bool) {
	switch corev1.ResourceName(gpuName) {
	case corev1.ResourceName(common.HygonHcu), corev1.ResourceName(common.LegacyGpu):
		if quantity, ok := resources[corev1.ResourceName(common.HygonHcu)]; ok {
			return quantity, true
		}
		quantity, ok := resources[common.LegacyGpu]
		return quantity, ok
	default:
		quantity, ok := resources[corev1.ResourceName(gpuName)]
		return quantity, ok
	}
}

type WorkloadList []*v1.Workload

// Len implements sort.Interface by returning the length of the slice.
func (workloads WorkloadList) Len() int {
	return len(workloads)
}

// Swap implements sort.Interface by swapping elements at the given indices.
func (workloads WorkloadList) Swap(i, j int) {
	workloads[i], workloads[j] = workloads[j], workloads[i]
}

// Less implements sort.Interface for sorting.
func (workloads WorkloadList) Less(i, j int) bool {
	if isReScheduledForFailover(workloads[i]) && !isReScheduledForFailover(workloads[j]) {
		return true
	} else if !isReScheduledForFailover(workloads[i]) && isReScheduledForFailover(workloads[j]) {
		return false
	}
	if !workloads[i].IsDependenciesEnd() && workloads[j].IsDependenciesEnd() {
		return false
	}
	if workloads[i].Spec.Priority > workloads[j].Spec.Priority {
		return true
	} else if workloads[i].Spec.Priority < workloads[j].Spec.Priority {
		return false
	}
	if workloads[i].CreationTimestamp.Time.Before(workloads[j].CreationTimestamp.Time) {
		return true
	}
	if workloads[i].CreationTimestamp.Time.Equal(workloads[j].CreationTimestamp.Time) && workloads[i].Name < workloads[j].Name {
		return true
	}
	return false
}

// isReScheduledForFailover checks if a workload is rescheduled due to failover.
func isReScheduledForFailover(workload *v1.Workload) bool {
	if v1.IsWorkloadReScheduled(workload) && !v1.IsWorkloadPreempted(workload) {
		return true
	}
	return false
}
