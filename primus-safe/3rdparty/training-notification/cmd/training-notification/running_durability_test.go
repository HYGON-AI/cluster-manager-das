package main

import (
	"context"
	"errors"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	clienttesting "k8s.io/client-go/testing"
)

func TestRunningHistoryMustPersistBeforeWebhook(t *testing.T) {
	c, sub, w, sink := runningFixture(t)
	_ = unstructured.SetNestedField(w.Object, "Running", "status", "phase")
	if _, err := c.dynamic.Resource(workloadGVR).Update(context.Background(), w, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	c.dynamic.(*dynamicfake.FakeDynamicClient).PrependReactor("update", subscriptionGVR.Resource, func(action clienttesting.Action) (bool, runtime.Object, error) {
		if action.GetSubresource() == "status" {
			return true, nil, errors.New("status storage unavailable")
		}
		return false, nil, nil
	})
	if err := c.reconcileActive(context.Background(), sub); err == nil {
		t.Fatal("must fail when durable history cannot be saved")
	}
	if len(sink.bodies) != 0 {
		t.Fatal("webhook sent before durable state")
	}
}

func TestRunningHistoryRetriesCASWithoutDoubleTransition(t *testing.T) {
	c, sub, w, _ := runningFixture(t)
	conflicted := false
	c.dynamic.(*dynamicfake.FakeDynamicClient).PrependReactor("update", subscriptionGVR.Resource, func(action clienttesting.Action) (bool, runtime.Object, error) {
		if action.GetSubresource() == "status" && !conflicted {
			conflicted = true
			return true, nil, apierrors.NewConflict(schema.GroupResource{Group: subscriptionGVR.Group, Resource: subscriptionGVR.Resource}, sub.GetName(), errors.New("concurrent status update"))
		}
		return false, nil, nil
	})
	sub = observed(t, c, sub, w, "Running")
	state := assertRunningState(t, c, sub)
	if !conflicted || state.TransitionCount != 1 || len(state.Pending) != 1 {
		t.Fatalf("state=%+v", state)
	}
}
