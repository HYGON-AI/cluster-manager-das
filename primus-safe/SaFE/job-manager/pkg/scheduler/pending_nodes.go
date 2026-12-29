// SPDX-License-Identifier: Apache-2.0

/*
 * Copyright (C) 2026 Hygon Information Technology Co., Ltd.
 * See LICENSE for license information.
 */

package scheduler

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"k8s.io/klog/v2"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
	commonnodes "github.com/HYGON-AI-DAS/SAFE/common/pkg/nodes"
)

// pendingNodeReason refines the reason for an already rejected scheduling
// attempt. An empty result leaves the original resource reason in place.
func (r *SchedulerReconciler) pendingNodeReason(ctx context.Context, workload *v1.Workload, workspace *v1.Workspace) string {
	nodes, err := commonnodes.GetNodesOfWorkspaces(ctx, r.Client, []string{workspace.Name}, nil)
	if err != nil {
		klog.Warningf("Unable to diagnose pending workload %s: %v", workload.Name, err)
		return ""
	}

	var reasons []string
	for i := range nodes {
		node := &nodes[i]
		if workspace.Spec.NodeFlavor != "" && v1.GetNodeFlavorId(node) != workspace.Spec.NodeFlavor {
			continue
		}
		if !matchesPendingNodeConstraints(workload, node) {
			continue
		}
		available, reason := node.CheckAvailable(workload.Spec.IsTolerateAll)
		if available {
			return ""
		}
		if availableWithoutTaints, _ := node.CheckAvailable(true); availableWithoutTaints {
			var taints []string
			for _, taint := range node.Status.Taints {
				if v1.GetIdByTaintKey(taint.Key) != v1.StickyNodesMonitorId {
					taints = append(taints, taint.ToString())
				}
			}
			sort.Strings(taints)
			reason = "有任务未容忍的 taint " + strings.Join(taints, ", ")
		}

		name := node.GetK8sNodeName()
		if name == "" {
			name = node.Name
		}
		reasons = append(reasons, name+" "+reason)
	}

	summary := fmt.Sprintf("工作空间 %s 没有可调度节点。", workspace.Name)
	if len(reasons) == 0 {
		return summary + "没有符合任务节点约束的候选节点。"
	}
	sort.Strings(reasons)
	return summary + strings.Join(reasons, "。") + "。"
}

// Match the required customer-label rules used when the dispatcher builds
// node affinity. Preferred node choices do not restrict these candidates.
func matchesPendingNodeConstraints(workload *v1.Workload, node *v1.Node) bool {
	affinity, hasAffinity := workload.Annotations[v1.NodesAffinityAnnotation]
	hostname := node.GetK8sNodeName()
	snapshot := node.Status.RdmaSnapshot
	if snapshot != nil && snapshot.Labels[v1.K8sHostName] != "" {
		hostname = snapshot.Labels[v1.K8sHostName]
	}
	if hostname == "" {
		hostname = node.Name
	}
	for key, value := range workload.Spec.CustomerLabels {
		values := strings.Fields(value)
		switch key {
		case common.ExcludedNodes:
			if slices.Contains(values, hostname) {
				return false
			}
		case common.SpecifiedNodes, v1.K8sHostName:
			if (!hasAffinity || affinity == common.NodesAffinityRequired) && !slices.Contains(values, hostname) {
				return false
			}
		default:
			// Older node records may lack observed labels. Keep those nodes
			// in the diagnostic so we do not incorrectly rule them out.
			if snapshot != nil && snapshot.Labels != nil && !slices.Contains(values, snapshot.Labels[key]) {
				return false
			}
		}
	}
	return true
}
