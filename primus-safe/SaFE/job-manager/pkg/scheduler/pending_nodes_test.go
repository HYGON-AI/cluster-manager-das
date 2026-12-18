// SPDX-License-Identifier: Apache-2.0

/*
 * Copyright (C) 2026 Hygon Information Technology Co., Ltd.
 * See LICENSE for license information.
 */

package scheduler

import (
	"context"
	"testing"

	"gotest.tools/assert"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
)

func TestCanScheduleWorkloadPendingNodeReasons(t *testing.T) {
	const workspace = "k8s-zxc"
	const flavor = "k8s"
	node := func(name string, taints ...corev1.Taint) *v1.Node {
		return &v1.Node{
			ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{
				v1.ClusterIdLabel:    "k8s",
				v1.WorkspaceIdLabel:  workspace,
				v1.NodeFlavorIdLabel: flavor,
			}},
			Status: v1.NodeStatus{
				MachineStatus: v1.MachineStatus{Phase: v1.NodeReady, HostName: name},
				ClusterStatus: v1.NodeClusterStatus{Phase: v1.NodeManaged},
				Taints:        taints,
			},
		}
	}
	taint := corev1.Taint{Key: "primus-safe.211", Effect: corev1.TaintEffectNoSchedule}
	notSchedulable := node("m09r2n10")
	notSchedulable.Status.Unschedulable = true
	otherTaint := corev1.Taint{Key: "example.com/maintenance", Value: "planned", Effect: corev1.TaintEffectNoSchedule}
	sticky := corev1.Taint{Key: v1.PrimusSafePrefix + v1.StickyNodesMonitorId, Effect: corev1.TaintEffectNoSchedule}
	lowMemory := corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("1Gi")}
	request := corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("2Gi")}
	const noNodes = "工作空间 k8s-zxc 没有可调度节点。"
	const taintReason = "m09r2n09 有任务未容忍的 taint primus-safe.211:NoSchedule。"

	tests := []struct {
		name           string
		nodes          []client.Object
		customerLabels map[string]string
		left           corev1.ResourceList
		tolerateAll    bool
		wantReason     string
	}{
		{
			name:       "sole node has a fault taint",
			nodes:      []client.Object{node("m09r2n09", taint)},
			wantReason: noNodes + taintReason,
		},
		{
			name:  "multiple nodes have distinct blockers",
			nodes: []client.Object{notSchedulable, node("m09r2n09", taint, sticky, otherTaint)},
			wantReason: noNodes + "m09r2n09 有任务未容忍的 taint example.com/maintenance=planned:NoSchedule, primus-safe.211:NoSchedule。" +
				"m09r2n10 node is unschedulable。",
		},
		{
			name:       "eligible nodes have insufficient memory",
			nodes:      []client.Object{node("m09r2n09", taint), node("m09r2n10")},
			left:       lowMemory,
			wantReason: InsufficientReason + ", no memory available",
		},
		{
			name:        "tolerating taints leaves the resource reason",
			nodes:       []client.Object{node("m09r2n09", taint)},
			left:        lowMemory,
			tolerateAll: true,
			wantReason:  InsufficientReason + ", no memory available",
		},
		{
			name:           "required hostname filters a healthy node",
			nodes:          []client.Object{node("m09r2n09", taint), node("m09r2n10")},
			customerLabels: map[string]string{v1.K8sHostName: "m09r2n09"},
			wantReason:     noNodes + taintReason,
		},
		{
			name:           "excluded hostname filters a healthy node",
			nodes:          []client.Object{node("m09r2n09", taint), node("m09r2n10")},
			customerLabels: map[string]string{common.ExcludedNodes: "m09r2n10"},
			wantReason:     noNodes + taintReason,
		},
		{
			name:           "no matching node",
			nodes:          []client.Object{node("m09r2n09")},
			customerLabels: map[string]string{v1.K8sHostName: "m09r2n10"},
			wantReason:     noNodes + "没有符合任务节点约束的候选节点。",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cl := ctrlfake.NewClientBuilder().WithScheme(ttlScheme(t)).WithObjects(tt.nodes...).Build()
			r := &SchedulerReconciler{Client: cl}
			ws := &v1.Workspace{ObjectMeta: metav1.ObjectMeta{Name: workspace}}
			ws.Spec.NodeFlavor = flavor
			ws.Spec.Cluster = "k8s"
			w := &v1.Workload{ObjectMeta: metav1.ObjectMeta{Name: "queued-rayjob"}}
			w.Spec.CustomerLabels = tt.customerLabels
			w.Spec.IsTolerateAll = tt.tolerateAll
			ok, reason, err := r.canScheduleWorkload(context.Background(), w, ws, nil, request, tt.left)
			assert.NilError(t, err)
			assert.Assert(t, !ok)
			assert.Equal(t, reason, tt.wantReason)
		})
	}
}
