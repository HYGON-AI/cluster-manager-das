// Modified by Hygon Information Technology Co., Ltd., 2026.

// Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.

package node

import (
	"context"
	"errors"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/HYGON-AI-DAS/SAFE/node-agent/internal/health"
	agenttypes "github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/types"
)

func fencedNode() (*corev1.Node, *agenttypes.Options) {
	options := &agenttypes.Options{
		NodeName: "node-1", DeploymentMode: agenttypes.DeploymentModeStandalone,
		ExpectedClusterUID: "cluster-uid", ExpectedLockToken: "token",
		ExpectedAnchorName: "node-1", ExpectedAnchorUID: "node-uid",
	}
	annotations := map[string]string{
		agenttypes.AnchorModeAnnotation:  agenttypes.DeploymentModeStandalone,
		agenttypes.AnchorTokenAnnotation: "token", agenttypes.AnchorClusterAnnotation: "cluster-uid",
		agenttypes.AnchorUIDAnnotation: "node-uid", agenttypes.FenceModeAnnotation: agenttypes.DeploymentModeStandalone,
		agenttypes.FenceTokenAnnotation: "token", agenttypes.FenceClusterAnnotation: "cluster-uid",
	}
	return &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node-1", UID: types.UID("node-uid"), Annotations: annotations}}, options
}

func TestConditionOwnershipAndExactTaint(t *testing.T) {
	object, options := fencedNode()
	client := fake.NewClientset(object)
	n, err := NewNodeWithClientSet(context.Background(), options, client)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := n.EnsureCondition("001", "fault", time.Now())
	if err != nil || !changed {
		t.Fatalf("condition add failed changed=%t err=%v", changed, err)
	}
	condition := n.FindConditionByType("primus-safe.001")
	if condition == nil || condition.Reason != agenttypes.ConditionReason {
		t.Fatalf("owned condition missing: %#v", condition)
	}
	originalTransition := condition.LastTransitionTime
	changed, err = n.EnsureCondition("001", "dynamic detail changed", time.Now().Add(time.Minute))
	if err != nil || changed {
		t.Fatalf("stable active state caused a write: changed=%t err=%v", changed, err)
	}
	condition = n.FindConditionByType("primus-safe.001")
	if condition.Message != "fault" || !condition.LastTransitionTime.Equal(&originalTransition) {
		t.Fatalf("stable active state rewrote evidence: %#v", condition)
	}
	if _, err := n.EnsureTaint("001", true); err != nil {
		t.Fatal(err)
	}
	current := n.GetK8sNode()
	current.Spec.Taints = append(current.Spec.Taints, corev1.Taint{Key: "primus-safe.001", Value: "someone-else", Effect: corev1.TaintEffectNoSchedule})
	if _, err := client.CoreV1().Nodes().Update(context.Background(), current, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := n.EnsureTaint("001", false); err != nil {
		t.Fatal(err)
	}
	current, _ = client.CoreV1().Nodes().Get(context.Background(), "node-1", metav1.GetOptions{})
	if len(current.Spec.Taints) != 1 || current.Spec.Taints[0].Value != "someone-else" {
		t.Fatalf("foreign taint was modified: %#v", current.Spec.Taints)
	}
	if _, err := n.RemoveCondition("001"); err != nil {
		t.Fatal(err)
	}
}

func TestForeignConditionAndLostFenceFailClosed(t *testing.T) {
	object, options := fencedNode()
	object.Status.Conditions = []corev1.NodeCondition{
		{Type: "primus-safe.002", Status: corev1.ConditionTrue, Reason: agenttypes.ConditionReason},
		{Type: "primus-safe.002", Status: corev1.ConditionTrue, Reason: "OtherController"},
	}
	client := fake.NewClientset(object)
	n, _ := NewNodeWithClientSet(context.Background(), options, client)
	if _, err := n.EnsureCondition("002", "fault", time.Now()); err == nil {
		t.Fatal("foreign condition was taken over")
	}
	current, _ := client.CoreV1().Nodes().Get(context.Background(), "node-1", metav1.GetOptions{})
	delete(current.Annotations, agenttypes.FenceTokenAnnotation)
	_, _ = client.CoreV1().Nodes().Update(context.Background(), current, metav1.UpdateOptions{})
	if _, err := n.EnsureCondition("003", "fault", time.Now()); err == nil {
		t.Fatal("mutation succeeded after fence loss")
	}
}

func TestIntegratedNeverWritesDirectTaint(t *testing.T) {
	object, options := fencedNode()
	options.DeploymentMode = agenttypes.DeploymentModeIntegrated
	object.Annotations[agenttypes.AnchorModeAnnotation] = agenttypes.DeploymentModeIntegrated
	object.Annotations[agenttypes.FenceModeAnnotation] = agenttypes.DeploymentModeIntegrated
	n, _ := NewNodeWithClientSet(context.Background(), options, fake.NewClientset(object))
	changed, err := n.EnsureTaint("001", true)
	if err != nil || changed {
		t.Fatalf("integrated direct taint changed=%t err=%v", changed, err)
	}
}

func TestForeignSameKeyTaintCoexistsWithExactOwnershipTuple(t *testing.T) {
	object, options := fencedNode()
	object.Spec.Taints = []corev1.Taint{{
		Key: agenttypes.ConditionType("004"), Value: "external-owner", Effect: corev1.TaintEffectNoSchedule,
	}}
	client := fake.NewClientset(object)
	n, err := NewNodeWithClientSet(context.Background(), options, client)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.EnsureTaint("004", true); err != nil {
		t.Fatal(err)
	}
	current, _ := client.CoreV1().Nodes().Get(context.Background(), "node-1", metav1.GetOptions{})
	if len(current.Spec.Taints) != 2 || current.Spec.Taints[0].Value != "external-owner" || current.Spec.Taints[1].Value != agenttypes.TaintValue {
		t.Fatalf("foreign and owned exact taints did not coexist: %#v", current.Spec.Taints)
	}
}

func TestWatchEOFUsesStaleThresholdAndAPIFailureDropsReadiness(t *testing.T) {
	object, options := fencedNode()
	client := fake.NewClientset(object)
	registry := health.New(nil)
	registry.SetReady("configuration", true)
	registry.SetReady("state", true)
	n, err := NewNodeWithClientSetAndHealth(context.Background(), options, client, registry)
	if err != nil {
		t.Fatal(err)
	}
	if err := n.ValidateFence(context.Background()); err != nil {
		t.Fatal(err)
	}
	closed := watch.NewFake()
	closed.Stop()
	if reconnect := n.consumeWatch(closed, false); !reconnect {
		t.Fatal("normal watch EOF did not request relist")
	}
	if ready, missing := registry.Ready(); !ready {
		t.Fatalf("normal watch timeout immediately dropped readiness: %v", missing)
	}
	client.PrependReactor("get", "nodes", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("api unavailable")
	})
	if err := n.ValidateFence(context.Background()); err == nil {
		t.Fatal("API failure was ignored")
	}
	ready, missing := registry.Ready()
	if ready || !containsString(missing, "node_api") {
		t.Fatalf("API failure did not fail readiness: %v", missing)
	}
}

func containsString(values []string, expected string) bool {
	for _, value := range values {
		if value == expected {
			return true
		}
	}
	return false
}
