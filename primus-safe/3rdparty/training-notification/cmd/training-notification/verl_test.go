package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	corefake "k8s.io/client-go/kubernetes/fake"
)

type verlRoundTrip func(*http.Request) (*http.Response, error)

func (f verlRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func verlTestMetric(kind string, step int64) map[string]interface{} {
	return map[string]interface{}{"framework": "verl", "metricKind": kind, "podUid": "pod-a", "containerId": "container-a", "pod": "submitter-a", "role": "submitter", "attemptUid": "pod-a", "component": "TaskRunnerV1", "process": "pid=1", "eventTime": time.Now().UTC().Format(time.RFC3339Nano), "evidenceId": "evidence-a", "values": map[string]interface{}{"step": step, "actor/loss": 0.25}}
}

func verlTestObjects(metrics map[string]interface{}) (*unstructured.Unstructured, *unstructured.Unstructured) {
	sub := &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "notifications.primus-safe.io/v1alpha1", "kind": "TrainingNotificationSubscription", "metadata": map[string]interface{}{"name": "test-verl"}, "spec": map[string]interface{}{"enabledAt": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano), "intervalMinutes": int64(20), "workload": map[string]interface{}{"name": "verl-job"}, "channel": map[string]interface{}{"secretRef": map[string]interface{}{"namespace": "test", "name": "hook", "key": "url"}}}}}
	session := &unstructured.Unstructured{Object: map[string]interface{}{"metadata": map[string]interface{}{"name": "session-a"}, "status": map[string]interface{}{"state": map[string]interface{}{"currentSubmitterAttemptUid": "pod-a", "metrics": metrics}}}}
	session.SetUID(types.UID("session-a"))
	return sub, session
}

func verlTestController(t *testing.T, sub *unstructured.Unstructured, handler http.HandlerFunc) *controller {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	target, _ := url.Parse(server.URL)
	httpClient := &http.Client{Transport: verlRoundTrip(func(req *http.Request) (*http.Response, error) {
		copy := req.Clone(req.Context())
		u := *req.URL
		copy.URL = &u
		copy.URL.Scheme = target.Scheme
		copy.URL.Host = target.Host
		return http.DefaultTransport.RoundTrip(copy)
	})}
	return &controller{dynamic: dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), sub), core: corefake.NewSimpleClientset(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "hook"}, Data: map[string][]byte{"url": []byte("http://notification.example.invalid/webhook")}}), http: httpClient}
}

func reloadVerlSub(t *testing.T, c *controller) *unstructured.Unstructured {
	t.Helper()
	sub, err := c.dynamic.Resource(subscriptionGVR).Get(context.Background(), "test-verl", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return sub
}

func TestVerlDeliveryDedupeIntervalEvaluationAndAttempt(t *testing.T) {
	train := verlTestMetric("train", 713)
	eval := verlTestMetric("eval", 700)
	eval["values"] = map[string]interface{}{"step": int64(700), "val-core/custom/acc/mean@8": 0.0}
	sub, session := verlTestObjects(map[string]interface{}{"train": train, "eval": eval})
	var messages []string
	c := verlTestController(t, sub, func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		messages = append(messages, string(data))
		_, _ = w.Write([]byte(`{"code":0}`))
	})
	if err := c.sendVerlSignals(context.Background(), sub, session, false); err != nil {
		t.Fatal(err)
	}
	if len(messages) != 2 {
		t.Fatalf("initial messages=%d", len(messages))
	}
	sub = reloadVerlSub(t, c)
	if err := c.sendVerlSignals(context.Background(), sub, session, false); err != nil {
		t.Fatal(err)
	}
	if len(messages) != 2 {
		t.Fatal("duplicate delivery")
	}
	train["values"].(map[string]interface{})["step"] = int64(714)
	eval["values"].(map[string]interface{})["step"] = int64(710)
	if err := c.sendVerlSignals(context.Background(), sub, session, false); err != nil {
		t.Fatal(err)
	}
	if len(messages) != 3 || !strings.Contains(messages[2], "mean@8: 0") {
		t.Fatalf("new eval should bypass train interval: %v", messages)
	}
	// New execution resets counters, and stale submitter metrics are excluded.
	sub = reloadVerlSub(t, c)
	session.SetUID(types.UID("session-b"))
	_ = unstructured.SetNestedField(session.Object, "pod-b", "status", "state", "currentSubmitterAttemptUid")
	if err := c.sendVerlSignals(context.Background(), sub, session, false); err != nil {
		t.Fatal(err)
	}
	if len(messages) != 3 {
		t.Fatal("old attempt delivered")
	}
	train["attemptUid"] = "pod-b"
	train["values"].(map[string]interface{})["step"] = int64(1)
	if err := c.sendVerlSignals(context.Background(), sub, session, false); err != nil {
		t.Fatal(err)
	}
	if len(messages) != 4 {
		t.Fatal("new attempt step 1 blocked")
	}
}

func TestVerlOperationsGroupedAndCheckpointWording(t *testing.T) {
	a := verlTestMetric("storage_operation", 0)
	b := verlTestMetric("storage_operation", 0)
	a["operation"] = "PUT_DATA"
	b["operation"] = "GET_DATA"
	a["values"] = map[string]interface{}{"req_count": int64(675), "avg_time": 0.009896}
	b["values"] = map[string]interface{}{"req_count": int64(272), "avg_time": 0.016442}
	cp := verlTestMetric("checkpoint", 713)
	cp["checkpointPath"] = "/checkpoints/global_step_713"
	cp["values"] = map[string]interface{}{"step": int64(713), "timing_s/save_checkpoint": 1.25}
	sub, session := verlTestObjects(map[string]interface{}{"a": a, "b": b, "cp": cp})
	groups := verlGroups(sub, session, false)
	if len(groups) != 2 {
		t.Fatalf("groups=%d", len(groups))
	}
	var all string
	for _, g := range groups {
		all += verlGroupText("job", g)
	}
	for _, want := range []string{"PUT_DATA:", "GET_DATA:", "avg_time: 0.009896s", "Saving checkpoint to: /checkpoints/global_step_713", "timing_s/save_checkpoint: 1.25"} {
		if !strings.Contains(all, want) {
			t.Fatalf("missing %s", want)
		}
	}
	if strings.Contains(all, "已成功保存") {
		t.Fatal("must not claim checkpoint success")
	}
	if len(verlGroups(sub, session, true)) != 1 {
		t.Fatal("terminal should retain checkpoint only")
	}
}

func TestVerlPartialWebhookFailureResumesAtUndeliveredPart(t *testing.T) {
	m := verlTestMetric("train", 1)
	values := m["values"].(map[string]interface{})
	for i := 0; i < 150; i++ {
		values[strings.Repeat("long_metric_", 5)+string(rune(0x4e00+i))] = 0.12345
	}
	sub, session := verlTestObjects(map[string]interface{}{"m": m})
	calls := 0
	fail := true
	var successful []string
	c := verlTestController(t, sub, func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		if calls == 2 && fail {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"code":1}`))
			return
		}
		successful = append(successful, string(body))
		_, _ = w.Write([]byte(`{"code":0}`))
	})
	if err := c.sendVerlSignals(context.Background(), sub, session, false); err == nil {
		t.Fatal("expected webhook failure")
	}
	if len(successful) != 1 {
		t.Fatal("first part not recorded")
	}
	sub = reloadVerlSub(t, c)
	fail = false
	if err := c.sendVerlSignals(context.Background(), sub, session, false); err != nil {
		t.Fatal(err)
	}
	if len(successful) < 3 {
		t.Fatal("remaining chunks not delivered")
	}
	for i := 1; i < len(successful); i++ {
		if successful[i] == successful[0] {
			t.Fatal("first part replayed")
		}
	}
	for _, message := range successful {
		if !json.Valid([]byte(message)) {
			t.Fatal("invalid JSON")
		}
	}
}

func TestVerlUnicodeChunksAreBounded(t *testing.T) {
	text := strings.Repeat("训练指标🙂", 3000)
	parts := splitVerlText(text)
	if strings.Join(parts, "") != text {
		t.Fatal("lost content")
	}
	for _, p := range parts {
		if len(p) > 2800 || !utf8.ValidString(p) {
			t.Fatal("invalid chunk")
		}
	}
}
