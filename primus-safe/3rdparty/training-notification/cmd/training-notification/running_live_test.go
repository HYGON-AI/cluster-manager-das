package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	kubernetesfake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
)

// Explicitly gated acceptance test. Only the disabled, labelled canary CR is
// written to the real API. No Workload/Pod training job or external webhook is
// created; the HTTP transport is the in-process recording sink above.
func TestRunningHistoryLiveAPI(t *testing.T) {
	stage := os.Getenv("PRIMUS_RUNNING_ACCEPTANCE_STAGE")
	if stage == "" {
		t.Skip("explicit in-cluster acceptance only")
	}
	name := os.Getenv("PRIMUS_RUNNING_ACCEPTANCE_NAME")
	if !strings.HasPrefix(name, "running-history-canary-") {
		t.Fatal("invalid canary name")
	}
	cfg, err := rest.InClusterConfig()
	if err != nil {
		t.Fatal(err)
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	core := kubernetesfake.NewSimpleClientset(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "hook", Namespace: "test"}, Data: map[string][]byte{"url": []byte("http://unit-test.invalid/hook")}})
	sink := &runningSink{}
	c := &controller{dynamic: dyn, core: core, http: &http.Client{Transport: sink}}
	ctx := context.Background()
	w := &unstructured.Unstructured{Object: map[string]interface{}{"metadata": map[string]interface{}{"name": "running-history-canary", "uid": "canary-workload-uid"}, "status": map[string]interface{}{"phase": "Pending"}}}
	var sub *unstructured.Unstructured
	if stage == "prepare" {
		sub = &unstructured.Unstructured{Object: map[string]interface{}{
			"apiVersion": "notifications.primus-safe.io/v1alpha1", "kind": "TrainingNotificationSubscription",
			"metadata": map[string]interface{}{"name": name, "labels": map[string]interface{}{"primus-safe.acceptance": "running-history-20261028"}},
			"spec":     map[string]interface{}{"enabled": false, "mode": "Active", "workload": map[string]interface{}{"name": "running-history-canary", "workspace": "test", "cluster": "k8s"}, "channel": map[string]interface{}{"secretRef": map[string]interface{}{"namespace": "test", "name": "hook", "key": "url"}}},
		}}
		sub, err = dyn.Resource(subscriptionGVR).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for _, phase := range []string{"Pending", "Creating", "Running"} {
			sub = observed(t, c, sub, w, phase)
		}
		state := assertRunningState(t, c, sub)
		if len(state.Pending) != 1 || state.Pending[0].Kind != "Running" || state.TransitionCount != 1 || !state.HasEverRunning {
			t.Fatalf("persisted state=%+v", state)
		}
		fmt.Printf("LIVE_PREPARE_PERSISTED uid=%s transition=%d pending=%s\n", sub.GetUID(), state.TransitionCount, state.Pending[0].Kind)
		return
	}
	sub, err = dyn.Resource(subscriptionGVR).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if sub.GetLabels()["primus-safe.acceptance"] != "running-history-20261028" {
		t.Fatal("canary ownership mismatch")
	}
	if stage == "cleanup" {
		uid := sub.GetUID()
		if err := dyn.Resource(subscriptionGVR).Delete(ctx, name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}}); err != nil {
			t.Fatal(err)
		}
		fmt.Println("LIVE_CANARY_CLEANED")
		return
	}
	if stage != "verify" {
		t.Fatal("invalid stage")
	}
	state := assertRunningState(t, c, sub)
	if len(state.Pending) != 1 || state.Pending[0].Kind != "Running" {
		t.Fatalf("state lost across process restart: %+v", state)
	}
	sub = observed(t, c, sub, w, "Running")
	if err := c.deliverRunningTransitions(ctx, sub, w); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		// Also construct a new client/controller to exclude in-memory history.
		client, err := dynamic.NewForConfig(cfg)
		if err != nil {
			t.Fatal(err)
		}
		c = &controller{dynamic: client, core: core, http: c.http}
		sub = observed(t, c, sub, w, "Pending")
		sub = observed(t, c, sub, w, "Running")
		if err := c.deliverRunningTransitions(ctx, sub, w); err != nil {
			t.Fatal(err)
		}
		sub = observed(t, c, sub, w, "Running")
		if err := c.deliverRunningTransitions(ctx, sub, w); err != nil {
			t.Fatal(err)
		}
	}
	if len(sink.bodies) != 3 || !strings.Contains(sink.bodies[0], "已开始运行。") || !strings.Contains(sink.bodies[1], "已重新进入运行状态。") || !strings.Contains(sink.bodies[2], "已重新进入运行状态。") {
		t.Fatalf("messages=%v", sink.bodies)
	}
	state = assertRunningState(t, c, sub)
	if state.TransitionCount != 3 || state.DeliveredSequence != 3 || len(state.Pending) != 0 {
		t.Fatalf("final state=%+v", state)
	}
	w.SetUID(types.UID("new-canary-workload-uid"))
	sub = observed(t, c, sub, w, "Running")
	if err := c.deliverRunningTransitions(ctx, sub, w); err != nil {
		t.Fatal(err)
	}
	if len(sink.bodies) != 4 || !strings.Contains(sink.bodies[3], "已开始运行。") {
		t.Fatal("UID reuse did not reset first start")
	}
	proof, _ := json.Marshal(map[string]interface{}{"messages": sink.bodies, "reentries": 2, "samePhaseDuplicates": 0, "uidReuseFirstStart": true, "externalWebhookRequests": 0})
	fmt.Println("LIVE_RUNNING_HISTORY_VERIFIED", string(proof))
}
