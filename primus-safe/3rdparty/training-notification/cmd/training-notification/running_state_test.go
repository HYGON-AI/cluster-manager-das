package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubernetesfake "k8s.io/client-go/kubernetes/fake"
)

type runningSink struct {
	bodies []string
	fail   bool
}

func (s *runningSink) RoundTrip(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	s.bodies = append(s.bodies, string(body))
	code := http.StatusOK
	if s.fail {
		code = http.StatusBadRequest
	}
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(`{"code":0}`)), Header: make(http.Header)}, nil
}

func runningFixture(t *testing.T) (*controller, *unstructured.Unstructured, *unstructured.Unstructured, *runningSink) {
	t.Helper()
	sub := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "notifications.primus-safe.io/v1alpha1", "kind": "TrainingNotificationSubscription",
		"metadata": map[string]interface{}{"name": "running-test", "uid": "subscription-uid"},
		"spec":     map[string]interface{}{"enabled": true, "workload": map[string]interface{}{"name": "job", "workspace": "aaa", "cluster": "k8s"}, "channel": map[string]interface{}{"secretRef": map[string]interface{}{"namespace": "test", "name": "hook", "key": "url"}}},
	}}
	w := &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "hygon.com/v1", "kind": "Workload", "metadata": map[string]interface{}{"name": "job", "uid": "workload-uid"}, "status": map[string]interface{}{"phase": "Pending"}}}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{subscriptionGVR: "TrainingNotificationSubscriptionList", workloadGVR: "WorkloadList", sessionGVR: "TrainingAnalysisSessionList", eventGVR: "TrainingAnalysisEventList"}, sub, w)
	core := kubernetesfake.NewSimpleClientset(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "hook", Namespace: "test"}, Data: map[string][]byte{"url": []byte("http://unit-test.invalid/hook")}})
	sink := &runningSink{}
	return &controller{dynamic: dyn, core: core, http: &http.Client{Transport: sink}}, sub, w, sink
}

func observed(t *testing.T, c *controller, sub, w *unstructured.Unstructured, phase string) *unstructured.Unstructured {
	t.Helper()
	_ = unstructured.SetNestedField(w.Object, phase, "status", "phase")
	latest, err := c.observeRunningHistory(context.Background(), sub, w)
	if err != nil {
		t.Fatal(err)
	}
	return latest
}

func assertRunningState(t *testing.T, c *controller, sub *unstructured.Unstructured) runningHistory {
	t.Helper()
	latest, err := c.dynamic.Resource(subscriptionGVR).Get(context.Background(), sub.GetName(), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	state, err := readRunningHistory(latest)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func TestFirstRunningAfterPendingOrCreating(t *testing.T) {
	for _, previous := range []string{"", "Pending", "Creating", "Scheduling"} {
		t.Run(previous, func(t *testing.T) {
			c, sub, w, sink := runningFixture(t)
			sub = observed(t, c, sub, w, previous)
			sub = observed(t, c, sub, w, "Running")
			if err := c.deliverRunningTransitions(context.Background(), sub, w); err != nil {
				t.Fatal(err)
			}
			if len(sink.bodies) != 1 || !strings.Contains(sink.bodies[0], "已开始运行。") {
				t.Fatalf("messages=%v", sink.bodies)
			}
			state := assertRunningState(t, c, sub)
			if !state.HasEverRunning || state.TransitionCount != 1 || state.DeliveredSequence != 1 || state.FirstRunningAt == "" {
				t.Fatalf("state=%+v", state)
			}
		})
	}
}

func TestRunningHistorySurvivesControllerRestartAndRepeatedReentry(t *testing.T) {
	c, sub, w, sink := runningFixture(t)
	sub = observed(t, c, sub, w, "Running")
	if err := c.deliverRunningTransitions(context.Background(), sub, w); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		c = &controller{dynamic: c.dynamic, core: c.core, http: c.http}
		sub = observed(t, c, sub, w, "Running")
		if err := c.deliverRunningTransitions(context.Background(), sub, w); err != nil {
			t.Fatal(err)
		}
		sub = observed(t, c, sub, w, "Pending")
		c = &controller{dynamic: c.dynamic, core: c.core, http: c.http}
		sub = observed(t, c, sub, w, "Running")
		if err := c.deliverRunningTransitions(context.Background(), sub, w); err != nil {
			t.Fatal(err)
		}
	}
	if len(sink.bodies) != 4 {
		t.Fatalf("messages=%v", sink.bodies)
	}
	for _, body := range sink.bodies[1:] {
		if !strings.Contains(body, "已重新进入运行状态。") {
			t.Fatal(body)
		}
	}
}

func TestRestartBeforeDeliveryKeepsFirstStartAndOutboxOrder(t *testing.T) {
	c, sub, w, sink := runningFixture(t)
	sub = observed(t, c, sub, w, "Pending")
	sub = observed(t, c, sub, w, "Running")
	c = &controller{dynamic: c.dynamic, core: c.core, http: c.http}
	sub = observed(t, c, sub, w, "Pending")
	sub = observed(t, c, sub, w, "Running")
	if err := c.deliverRunningTransitions(context.Background(), sub, w); err != nil {
		t.Fatal(err)
	}
	if len(sink.bodies) != 2 || !strings.Contains(sink.bodies[0], "已开始运行。") || !strings.Contains(sink.bodies[1], "已重新进入运行状态。") {
		t.Fatalf("messages=%v", sink.bodies)
	}
}

func TestFailedDeliveryRetriesSameFirstStart(t *testing.T) {
	c, sub, w, sink := runningFixture(t)
	sub = observed(t, c, sub, w, "Running")
	sink.fail = true
	_ = c.deliverRunningTransitions(context.Background(), sub, w)
	state := assertRunningState(t, c, sub)
	if len(state.Pending) != 1 || state.Claim != nil || state.Pending[0].Kind != "Running" {
		t.Fatalf("state=%+v", state)
	}
	c = &controller{dynamic: c.dynamic, core: c.core, http: c.http}
	sink.fail = false
	sub = observed(t, c, sub, w, "Running")
	if err := c.deliverRunningTransitions(context.Background(), sub, w); err != nil {
		t.Fatal(err)
	}
	if len(sink.bodies) != 2 || !strings.Contains(sink.bodies[1], "已开始运行。") {
		t.Fatalf("messages=%v", sink.bodies)
	}
}

func TestWorkloadUIDReuseDoesNotInheritRunningHistory(t *testing.T) {
	c, sub, w, sink := runningFixture(t)
	sub = observed(t, c, sub, w, "Running")
	if err := c.deliverRunningTransitions(context.Background(), sub, w); err != nil {
		t.Fatal(err)
	}
	w.SetUID(types.UID("new-workload-uid"))
	sub = observed(t, c, sub, w, "Running")
	if err := c.deliverRunningTransitions(context.Background(), sub, w); err != nil {
		t.Fatal(err)
	}
	if len(sink.bodies) != 2 || !strings.Contains(sink.bodies[1], "已开始运行。") {
		t.Fatal(sink.bodies)
	}
}

func TestLegacyRunningHistoryMigration(t *testing.T) {
	for _, test := range []struct {
		phase, last string
		want        int
		restart     bool
	}{{"Running", "Running", 0, false}, {"Pending", "Running", 1, true}, {"Pending", "RunningRestarted", 1, true}, {"Creating", "", 1, false}} {
		c, sub, w, sink := runningFixture(t)
		if err := c.setStatus(context.Background(), sub, map[string]interface{}{"workloadPhase": test.phase, "lastDelivery": test.last}); err != nil {
			t.Fatal(err)
		}
		sub = observed(t, c, sub, w, "Running")
		if err := c.deliverRunningTransitions(context.Background(), sub, w); err != nil {
			t.Fatal(err)
		}
		if len(sink.bodies) != test.want {
			t.Fatalf("case=%+v messages=%v", test, sink.bodies)
		}
		if test.want > 0 && strings.Contains(sink.bodies[0], "已重新进入运行状态。") != test.restart {
			t.Fatal(sink.bodies)
		}
	}
}

func TestDeliveryLeaseSurvivesRestartAndRecoversAfterExpiry(t *testing.T) {
	c, sub, w, _ := runningFixture(t)
	sub = observed(t, c, sub, w, "Running")
	latest, transition, token, err := c.claimRunningTransition(context.Background(), sub)
	if err != nil || token == "" {
		t.Fatalf("claim=%s err=%v", token, err)
	}
	c = &controller{dynamic: c.dynamic, core: c.core, http: c.http}
	_, _, second, err := c.claimRunningTransition(context.Background(), sub)
	if err != nil || second != "" {
		t.Fatalf("duplicate claim=%s err=%v", second, err)
	}
	_, err = c.updateRunningHistory(context.Background(), latest, func(s *runningHistory, _ *unstructured.Unstructured) (bool, error) {
		s.Claim.ClaimedAt = time.Now().Add(-eventClaimLease - time.Second).UTC().Format(time.RFC3339Nano)
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_, next, second, err := c.claimRunningTransition(context.Background(), sub)
	if err != nil || second == "" || second == token || next != transition {
		t.Fatalf("next=%+v token=%s err=%v", next, second, err)
	}
}

func TestReconcileWiresDurableFirstRunning(t *testing.T) {
	c, sub, w, sink := runningFixture(t)
	for _, phase := range []string{"Pending", "Creating", "Running", "Running"} {
		_ = unstructured.SetNestedField(w.Object, phase, "status", "phase")
		if _, err := c.dynamic.Resource(workloadGVR).Update(context.Background(), w, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		latest, err := c.dynamic.Resource(subscriptionGVR).Get(context.Background(), sub.GetName(), metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.reconcileActive(context.Background(), latest); err != nil {
			t.Fatal(err)
		}
	}
	if len(sink.bodies) != 1 || !strings.Contains(sink.bodies[0], "已开始运行。") {
		t.Fatal(sink.bodies)
	}
}
