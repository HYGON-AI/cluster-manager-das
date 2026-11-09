package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func TestPostFeishu(t *testing.T) {
	var body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(buf)
		body = string(buf)
		_, _ = w.Write([]byte(`{"StatusCode":0,"code":0,"msg":"success"}`))
	}))
	defer server.Close()
	c := &controller{http: server.Client()}
	if err := c.postWebhook(context.Background(), server.URL, "feishu", "测试成功"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, "测试成功") {
		t.Fatalf("payload=%s", body)
	}
}

func TestPostFeishuRejectsBusinessError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"code":19001,"msg":"bad hook"}`))
	}))
	defer server.Close()
	c := &controller{http: server.Client()}
	if err := c.postWebhook(context.Background(), server.URL, "feishu", "x"); err == nil {
		t.Fatal("expected business error")
	}
}

func TestSelectMetricPrefersMasterZeroThenLowestWorker(t *testing.T) {
	metrics := map[string]interface{}{"worker-2": map[string]interface{}{"role": "worker2"}, "worker-0": map[string]interface{}{"role": "worker0"}, "master-0": map[string]interface{}{"role": "master"}}
	if got := selectMetric(metrics)["role"]; got != "master" {
		t.Fatalf("got %v", got)
	}
	delete(metrics, "master-0")
	if got := selectMetric(metrics)["role"]; got != "worker0" {
		t.Fatalf("got %v", got)
	}
}

func TestObservedAfterEnabled(t *testing.T) {
	sub := &unstructured.Unstructured{Object: map[string]interface{}{"spec": map[string]interface{}{"enabledAt": "2026-09-02T07:00:00Z"}}}
	if observedAfterEnabled(sub, "2026-09-02T06:59:59Z") {
		t.Fatal("historical evidence must be ignored")
	}
	if !observedAfterEnabled(sub, time.Date(2026, 9, 2, 7, 0, 1, 0, time.UTC).Format(time.RFC3339Nano)) {
		t.Fatal("new evidence must be accepted")
	}
}

func TestEventDeliveryKeyIsStablePerEventAndDistinctPerDispatch(t *testing.T) {
	sub := &unstructured.Unstructured{Object: map[string]interface{}{
		"spec": map[string]interface{}{"workload": map[string]interface{}{"name": "job", "workspace": "k8s-default", "cluster": "k8s"}},
	}}
	sub.SetUID(types.UID("subscription-uid"))
	event := &unstructured.Unstructured{Object: map[string]interface{}{
		"spec": map[string]interface{}{"workloadUID": "attempt-uid", "dispatch": "1", "sessionRef": "session-1"},
	}}
	event.SetUID(types.UID("event-uid"))

	first := eventDeliveryKey(sub, event)
	if first == "" || first != eventDeliveryKey(sub, event) {
		t.Fatalf("delivery key must be stable, got %q", first)
	}
	_ = unstructured.SetNestedField(event.Object, "2", "spec", "dispatch")
	if second := eventDeliveryKey(sub, event); second == first {
		t.Fatal("different dispatches must have different delivery keys")
	}
}

func TestSubscriptionMatchesEventNamespaceAndWorkload(t *testing.T) {
	sub := &unstructured.Unstructured{Object: map[string]interface{}{
		"spec": map[string]interface{}{"workload": map[string]interface{}{"name": "test-feishu", "workspace": "default", "cluster": "k8s"}},
	}}
	event := &unstructured.Unstructured{Object: map[string]interface{}{
		"spec": map[string]interface{}{"workloadID": "test-feishu"},
	}}
	event.SetNamespace("k8s-default")
	if !subscriptionMatchesEvent(sub, event) {
		t.Fatal("expected workload and namespace to match")
	}
	event.SetNamespace("another-namespace")
	if subscriptionMatchesEvent(sub, event) {
		t.Fatal("different namespaces must not match")
	}
}

func TestCommittedEventTextTruncatesEvidence(t *testing.T) {
	for _, size := range []int{301, 8192, 8193} {
		current := map[string]interface{}{
			"rule":        "python-traceback",
			"severity":    "Error",
			"category":    "PythonException",
			"occurrences": int64(1),
			"samples": []interface{}{map[string]interface{}{
				"message": strings.Repeat("故", size),
			}},
		}
		text := committedEventText(current)
		if !strings.Contains(text, "规则=python-traceback") || strings.HasSuffix(text, "…") != (size > 8192) {
			t.Fatalf("unexpected truncation for %d runes", size)
		}
		_, evidence, found := strings.Cut(text, "\n")
		want := size
		if size > 8192 {
			want = 8193 // 8192 evidence runes plus the ellipsis.
		}
		if !found || len([]rune(evidence)) != want {
			t.Fatalf("unexpected evidence length for %d runes", size)
		}
	}
}

func TestJSONCompatibleConvertsStringMap(t *testing.T) {
	converted, ok := jsonCompatible(map[string]string{"event": "sent"}).(map[string]interface{})
	if !ok || converted["event"] != "sent" {
		t.Fatalf("unexpected conversion: %#v", converted)
	}
}

func TestEventDeliveryClaimAndCompletionArePersistent(t *testing.T) {
	sub := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "notifications.primus-safe.io/v1alpha1",
		"kind":       "TrainingNotificationSubscription",
		"metadata": map[string]interface{}{
			"name": "subscription",
			"uid":  "subscription-uid",
		},
	}}
	client := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), sub)
	c := &controller{dynamic: client}

	claimed, err := c.claimEventDelivery(context.Background(), "subscription", "delivery-key", "legacy-event-uid")
	if err != nil || !claimed {
		t.Fatalf("first claim: claimed=%v err=%v", claimed, err)
	}
	claimed, err = c.claimEventDelivery(context.Background(), "subscription", "delivery-key", "legacy-event-uid")
	if err != nil || claimed {
		t.Fatalf("second claim must be suppressed: claimed=%v err=%v", claimed, err)
	}
	if err := c.completeEventDelivery(context.Background(), "subscription", "delivery-key", "summary"); err != nil {
		t.Fatal(err)
	}
	claimed, err = c.claimEventDelivery(context.Background(), "subscription", "delivery-key", "legacy-event-uid")
	if err != nil || claimed {
		t.Fatalf("completed delivery must be suppressed: claimed=%v err=%v", claimed, err)
	}

	stored, err := client.Resource(subscriptionGVR).Get(context.Background(), "subscription", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	sent, found, err := unstructured.NestedStringMap(stored.Object, "status", "sentEvents")
	if err != nil || !found || sent["delivery-key"] == "" {
		t.Fatalf("sent delivery was not persisted: found=%v sent=%v err=%v", found, sent, err)
	}
}

func TestMetricBelongsToCurrentSubmitterAttempt(t *testing.T) {
	if metricBelongsToAttempt("pod-b", "pod-a") {
		t.Fatal("stale attempt metric must be ignored")
	}
	if !metricBelongsToAttempt("pod-b", "pod-b") {
		t.Fatal("current attempt metric must be accepted")
	}
	if !metricBelongsToAttempt("", "") {
		t.Fatal("sessions without attempt identity preserve existing behavior")
	}
}

func TestSubmitterAttemptTransitionIsDeduplicatedByUID(t *testing.T) {
	if !submitterAttemptChanged("session-1", "session-1", "pod-a", "pod-b") {
		t.Fatal("new UID must create one retry boundary")
	}
	if submitterAttemptChanged("session-1", "session-1", "pod-b", "pod-b") {
		t.Fatal("same UID must not emit another retry transition")
	}
	if submitterAttemptChanged("session-1", "session-1", "", "pod-a") {
		t.Fatal("first discovered attempt is not a retry")
	}
}

func TestSubmitterAttemptChangeAcrossSessionsIsNotARetry(t *testing.T) {
	if submitterAttemptChanged("session-a", "session-b", "pod-a", "pod-b") {
		t.Fatal("a different Session/dispatch must not be reported as a retry")
	}
}
